// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"math"
	"strings"
)

// Bits read and written MSB first (the Huffman variants), and the
// Huffman tables of Annex B.

// bitIn reads bits MSB first.
type bitIn struct {
	d    []byte
	pos  int // bits
	tape *tape
}

// rawBit returns the next bit, not put on the tape; -1 past the end.
func (in *bitIn) rawBit() int {
	if in.pos >= len(in.d)*8 {
		return -1
	}
	b := int(in.d[in.pos>>3] >> (7 - in.pos&7) & 1)
	in.pos++
	return b
}

// bit returns the next bit; -1 past the end.
func (in *bitIn) bit() int {
	b := in.rawBit()
	if b >= 0 && in.tape != nil {
		in.tape.bits(1, uint32(b))
	}
	return b
}

// bits returns the next n bits (n up to 32) as a number; it sets *ok to
// false past the end.
func (in *bitIn) bits(n int, ok *bool) uint32 {
	v := uint32(0)
	for range n {
		b := in.rawBit()
		if b < 0 {
			*ok = false
			return 0
		}
		v = v<<1 | uint32(b)
	}
	if n > 0 && in.tape != nil {
		in.tape.bits(uint32(n), v)
	}
	return v
}

// align skips to the next octet boundary.
func (in *bitIn) align() {
	in.pos = (in.pos + 7) &^ 7
	if in.tape != nil {
		in.tape.align()
	}
}

// octet returns the octet that the next bit is in.
func (in *bitIn) octet() int { return in.pos >> 3 }

// bitOut writes bits MSB first.
type bitOut struct {
	buf []byte
	n   int // bits
}

// put writes the low n bits of v, the highest first.
func (o *bitOut) put(v uint32, n int) {
	for n > 0 {
		n--
		if o.n&7 == 0 {
			o.buf = append(o.buf, 0)
		}
		if v>>n&1 != 0 {
			o.buf[len(o.buf)-1] |= 0x80 >> (o.n & 7)
		}
		o.n++
	}
}

// align writes 0 bits to the next octet boundary.
func (o *bitOut) align() { o.n = (o.n + 7) &^ 7 }

// the kinds of table lines
const (
	lineNormal = iota
	lineLower
	lineUpper
	lineOOB
)

// huffLine is a table line: RANGELOW (for a lower range line, the value
// that HTOFFSET is taken away from), PREFLEN, RANGELEN and its kind.
type huffLine struct {
	low              int32
	plen, rlen, kind uint8
}

// huffTable is a table with its prefix codes (B.3).
type huffTable struct {
	lines []huffLine
	codes []uint32
	// for decoding: for each prefix length, the first code, the number
	// of codes and the index (in order) of the first of its lines
	first, count, start [33]uint32
	order               []uint32 // line indexes by length, then code
	oob                 bool
}

// build assigns the prefix codes (B.3) and makes the decoding tables. It
// returns false when the lengths are not valid.
func (t *huffTable) build() bool {
	var lencount, firstcode [33]uint32
	lenmax := uint32(0)
	t.codes = make([]uint32, len(t.lines))
	t.oob = false
	for _, l := range t.lines {
		if l.plen > 32 {
			return false
		}
		lencount[l.plen]++
		lenmax = max(lenmax, uint32(l.plen))
		if l.kind == lineOOB {
			t.oob = true
		}
	}
	lencount[0] = 0
	t.order = t.order[:0]
	for curlen := uint32(1); curlen <= lenmax; curlen++ {
		fc := (uint64(firstcode[curlen-1]) + uint64(lencount[curlen-1])) * 2
		if fc+uint64(lencount[curlen]) > uint64(1)<<curlen {
			return false // more codes than the length holds
		}
		firstcode[curlen] = uint32(fc)
		cur := firstcode[curlen]
		t.first[curlen], t.count[curlen], t.start[curlen] = cur, lencount[curlen], uint32(len(t.order))
		for i, l := range t.lines {
			if uint32(l.plen) == curlen {
				t.codes[i] = cur
				cur++
				t.order = append(t.order, uint32(i))
			}
		}
	}
	return true
}

// decode decodes a value (B.4), and puts it on the tape. It returns the
// value, and 0, 1 for OOB, -1 for no code or the end of the data.
func (t *huffTable) decode(in *bitIn) (int32, int) {
	v, r := t.decodeRaw(in)
	if in.tape != nil {
		in.tape.huff(t, v, r)
	}
	return v, r
}

// decodeRaw decodes a value (B.4), without the tape.
func (t *huffTable) decodeRaw(in *bitIn) (int32, int) {
	code := uint32(0)
	for n := 1; n <= 32; n++ {
		b := in.rawBit()
		if b < 0 {
			return 0, -1
		}
		code = code<<1 | uint32(b)
		if t.count[n] == 0 || code < t.first[n] || code-t.first[n] >= t.count[n] {
			continue
		}
		l := &t.lines[t.order[t.start[n]+code-t.first[n]]]
		if l.kind == lineOOB {
			return 0, 1
		}
		off := int64(0)
		for range l.rlen {
			rb := in.rawBit()
			if rb < 0 {
				return 0, -1
			}
			off = off<<1 | int64(rb)
		}
		if l.kind == lineLower {
			off = int64(l.low) - off
		} else {
			off += int64(l.low)
		}
		if off < math.MinInt32 || off > math.MaxInt32 {
			return 0, -1
		}
		return int32(off), 0
	}
	return 0, -1
}

// encode writes value v (or OOB) with the table. The value must be one
// that the table codes.
func (t *huffTable) encode(o *bitOut, v int32, oob bool) {
	for i, l := range t.lines {
		switch {
		case l.plen == 0:
		case oob:
			if l.kind == lineOOB {
				o.put(t.codes[i], int(l.plen))
				return
			}
		case l.kind == lineNormal && v >= l.low && int64(v) < int64(l.low)+int64(1)<<l.rlen:
			o.put(t.codes[i], int(l.plen))
			o.put(uint32(v-l.low), int(l.rlen))
			return
		case l.kind == lineUpper && v >= l.low:
			o.put(t.codes[i], int(l.plen))
			o.put(uint32(int64(v)-int64(l.low)), 32)
			return
		case l.kind == lineLower && v <= l.low:
			o.put(t.codes[i], int(l.plen))
			o.put(uint32(int64(l.low)-int64(v)), 32)
			return
		}
	}
}

// helpers for the table lines
func n_(low int32, p, r uint8) huffLine { return huffLine{low, p, r, lineNormal} }
func l_(low int32, p uint8) huffLine    { return huffLine{low, p, 32, lineLower} }
func u_(low int32, p uint8) huffLine    { return huffLine{low, p, 32, lineUpper} }
func o_(p uint8) huffLine               { return huffLine{0, p, 0, lineOOB} }

// stdLines are the lines of the standard tables B.1 to B.15, in the order
// that Annex B lists them.
var stdLines = [16][]huffLine{
	nil,
	{n_(0, 1, 4), n_(16, 2, 8), n_(272, 3, 16), u_(65808, 3)},
	{n_(0, 1, 0), n_(1, 2, 0), n_(2, 3, 0), n_(3, 4, 3), n_(11, 5, 6), u_(75, 6), o_(6)},
	{n_(-256, 8, 8), n_(0, 1, 0), n_(1, 2, 0), n_(2, 3, 0), n_(3, 4, 3), n_(11, 5, 6), l_(-257, 8), u_(75, 7), o_(6)},
	{n_(1, 1, 0), n_(2, 2, 0), n_(3, 3, 0), n_(4, 4, 3), n_(12, 5, 6), u_(76, 5)},
	{n_(-255, 7, 8), n_(1, 1, 0), n_(2, 2, 0), n_(3, 3, 0), n_(4, 4, 3), n_(12, 5, 6), l_(-256, 7), u_(76, 6)},
	{n_(-2048, 5, 10), n_(-1024, 4, 9), n_(-512, 4, 8), n_(-256, 4, 7), n_(-128, 5, 6), n_(-64, 5, 5),
		n_(-32, 4, 5), n_(0, 2, 7), n_(128, 3, 7), n_(256, 3, 8), n_(512, 4, 9), n_(1024, 4, 10),
		l_(-2049, 6), u_(2048, 6)},
	{n_(-1024, 4, 9), n_(-512, 3, 8), n_(-256, 4, 7), n_(-128, 5, 6), n_(-64, 5, 5), n_(-32, 4, 5),
		n_(0, 4, 5), n_(32, 5, 5), n_(64, 5, 6), n_(128, 4, 7), n_(256, 3, 8), n_(512, 3, 9),
		n_(1024, 3, 10), l_(-1025, 5), u_(2048, 5)},
	{n_(-15, 8, 3), n_(-7, 9, 1), n_(-5, 8, 1), n_(-3, 9, 0), n_(-2, 7, 0), n_(-1, 4, 0), n_(0, 2, 1),
		n_(2, 5, 0), n_(3, 6, 0), n_(4, 3, 4), n_(20, 6, 1), n_(22, 4, 4), n_(38, 4, 5), n_(70, 5, 6),
		n_(134, 5, 7), n_(262, 6, 7), n_(390, 7, 8), n_(646, 6, 10), l_(-16, 9), u_(1670, 9), o_(2)},
	{n_(-31, 8, 4), n_(-15, 9, 2), n_(-11, 8, 2), n_(-7, 9, 1), n_(-5, 7, 1), n_(-3, 4, 1), n_(-1, 3, 1),
		n_(1, 3, 1), n_(3, 5, 1), n_(5, 6, 1), n_(7, 3, 5), n_(39, 6, 2), n_(43, 4, 5), n_(75, 4, 6),
		n_(139, 5, 7), n_(267, 5, 8), n_(523, 6, 8), n_(779, 7, 9), n_(1291, 6, 11), l_(-32, 9),
		u_(3339, 9), o_(2)},
	{n_(-21, 7, 4), n_(-5, 8, 0), n_(-4, 7, 0), n_(-3, 5, 0), n_(-2, 2, 2), n_(2, 5, 0), n_(3, 6, 0),
		n_(4, 7, 0), n_(5, 8, 0), n_(6, 2, 6), n_(70, 5, 5), n_(102, 6, 5), n_(134, 6, 6), n_(198, 6, 7),
		n_(326, 6, 8), n_(582, 6, 9), n_(1094, 6, 10), n_(2118, 7, 11), l_(-22, 8), u_(4166, 8), o_(2)},
	{n_(1, 1, 0), n_(2, 2, 1), n_(4, 4, 0), n_(5, 4, 1), n_(7, 5, 1), n_(9, 5, 2), n_(13, 6, 2),
		n_(17, 7, 2), n_(21, 7, 3), n_(29, 7, 4), n_(45, 7, 5), n_(77, 7, 6), u_(141, 7)},
	{n_(1, 1, 0), n_(2, 2, 0), n_(3, 3, 1), n_(5, 5, 0), n_(6, 5, 1), n_(8, 6, 1), n_(10, 7, 0),
		n_(11, 7, 1), n_(13, 7, 2), n_(17, 7, 3), n_(25, 7, 4), n_(41, 8, 5), u_(73, 8)},
	{n_(1, 1, 0), n_(2, 3, 0), n_(3, 4, 0), n_(4, 5, 0), n_(5, 4, 1), n_(7, 3, 3), n_(15, 6, 1),
		n_(17, 6, 2), n_(21, 6, 3), n_(29, 6, 4), n_(45, 6, 5), n_(77, 7, 6), u_(141, 7)},
	{n_(-2, 3, 0), n_(-1, 3, 0), n_(0, 1, 0), n_(1, 3, 0), n_(2, 3, 0)},
	{n_(-24, 7, 4), n_(-8, 6, 2), n_(-4, 5, 1), n_(-2, 4, 0), n_(-1, 3, 0), n_(0, 1, 0), n_(1, 3, 0),
		n_(2, 4, 0), n_(3, 5, 1), n_(5, 6, 2), n_(9, 7, 4), l_(-25, 7), u_(25, 7)},
}

// stdTables are the standard tables, built once: stdTables[1] is Table
// B.1.
var stdTables = func() (t [16]huffTable) {
	for i := 1; i < 16; i++ {
		t[i].lines = stdLines[i]
		t[i].build()
	}
	return t
}()

// stdTable returns standard table B.n.
func stdTable(n int) *huffTable { return &stdTables[n] }

// tableParse returns a code table segment (B.2), or nil.
func tableParse(d []byte) *huffTable {
	if len(d) < 9 || d[0]&0x80 != 0 {
		return nil
	}
	htps, htrs := int(d[0]>>1&7)+1, int(d[0]>>4&7)+1
	low, high := int32(be32(d[1:])), int32(be32(d[5:]))
	if low >= high {
		return nil
	}
	in := bitIn{d: d[9:]}
	ok := true
	t := &huffTable{}
	for cur := int64(low); cur < int64(high); {
		l := huffLine{plen: uint8(in.bits(htps, &ok)), rlen: uint8(in.bits(htrs, &ok)), low: int32(cur)}
		if !ok || l.rlen > 32 || len(t.lines) > 65536 {
			return nil
		}
		t.lines = append(t.lines, l)
		cur += int64(1) << l.rlen
	}
	lo := low - 1
	if low == math.MinInt32 {
		lo = low
	}
	t.lines = append(t.lines, huffLine{lo, uint8(in.bits(htps, &ok)), 32, lineLower})
	t.lines = append(t.lines, huffLine{high, uint8(in.bits(htps, &ok)), 32, lineUpper})
	if d[0]&1 != 0 {
		t.lines = append(t.lines, huffLine{0, uint8(in.bits(htps, &ok)), 0, lineOOB})
	}
	if !ok || !t.build() {
		return nil
	}
	return t
}

// fixedCodes returns a table of equal-length codes of n bits for count
// symbols (6.5.8.2.3).
func fixedCodes(count, n uint32) *huffTable {
	t := &huffTable{lines: make([]huffLine, count)}
	for i := range count {
		t.lines[i] = huffLine{int32(i), uint8(n), 0, lineNormal}
	}
	t.build()
	return t
}

// StdCode returns the code of value (or of OOB) in standard Huffman
// table B.table (1 to 15) as a string of '0' and '1', with its range
// bits; empty if the table does not code it. (For the tests.)
func StdCode(table int, value int32, oob bool) string {
	if table < 1 || table > 15 {
		return ""
	}
	var o bitOut
	stdTable(table).encode(&o, value, oob)
	var s strings.Builder
	for i := range o.n {
		s.WriteByte('0' + o.buf[i>>3]>>(7-i&7)&1)
	}
	return s.String()
}

// StdDecode decodes one value of standard table B.table from bits (a
// string of '0' and '1'). It returns the value, and 0, 1 for OOB, or -1.
func StdDecode(table int, bits string) (int32, int) {
	if table < 1 || table > 15 {
		return 0, -1
	}
	var o bitOut
	for _, c := range bits {
		o.put(uint32(b2u(c == '1')), 1)
	}
	return stdTable(table).decodeRaw(&bitIn{d: o.buf[:(o.n+7)/8]})
}
