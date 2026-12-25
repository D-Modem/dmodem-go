// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import "bytes"

// V.44 data compression (LZJH), a port of link/v44.cpp. One V44 is one
// direction: an encoder or a decoder, each with its own dictionary and
// history.
//
// The compressed data are tokens of bits. The first bit goes in the
// lowest bit of an octet, and each value goes lowest bit first. A token
// starts with a prefix bit:
//
//   - 1 and C2 bits: a codeword. 4 and up is a string of the
//     dictionary, 0 to 3 a control code (ETM, FLUSH, STEPUP, REINIT).
//   - 0 and C5 bits: an ordinal, a character (7 bits, 8 after a
//     STEPUP). Right after a codeword it is 0 0 and C5 bits.
//   - 0 1 and a length, right after a codeword: the string extended by
//     that many characters of the history.
//
// As the Agere modem does: the coders start in compressed mode
// (codewords from 4, 6 bits, ordinals of 7 bits). The encoder sends
// REINIT when the dictionary or the history is full, and FLUSH when the
// DTE has no more for now. Its compressibility test (7.11.5) compares
// the bits of the tokens for the last v44Window characters with 8 bits
// each. Above the upper limit it changes to transparent mode (ETM, then
// octets), below the lower limit back to compressed mode (ECM). After a
// change the mode stays for v44Hold characters.
//
// A preset dictionary (Prime): before the data, both ends take the same
// text into the dictionary and the history, and come back to that state
// at each REINIT.

// The limits of V.44.
const (
	V44MaxCodewords = 4096  // N2 that we offer
	V44MaxString    = 255   // N7
	V44MaxHistory   = 12288 // N8
	V44MinCodewords = 256
	V44MinString    = 32
	V44MinHistory   = 512
)

// The constants of the coders.
const (
	v44Hash = 4096
	// The compressibility test (7.11.5): an estimate of the bits of
	// the tokens for the last v44Window characters.
	v44Window        = 256
	v44EstStart      = v44Window * 8
	v44ToTransparent = v44EstStart + v44Window/8
	v44ToCompressed  = v44EstStart - v44Window/4
	v44Hold          = 2 * v44Window
	// The commands after the escape character (Table 9).
	v44CmdECM = 0
	v44CmdEID = 1
	// The step of the escape character (7.14).
	v44EscapeStep = 51
)

// The token types and the control codes.
const (
	v44Ord  = 0
	v44None = 1
	v44CW   = 2
	v44Ext  = 3

	v44ETM    = 0
	v44Flush  = 1
	v44Stepup = 2
	v44Reinit = 3
)

// v44Entry is a string of the dictionary.
type v44Entry struct {
	len  uint16
	last uint32 // the history position of its last character
	next int32  // the hash chain of the encoder
}

// v44State is the state that a preset dictionary keeps (Prime).
type v44State struct {
	dict     []v44Entry
	head     []int32
	hist     []byte
	c1       uint32
	c2, c5   int
	lastType int
	lastVal  uint32
}

// V44 is one direction of V.44.
type V44 struct {
	n2, n7, n8          int // agreed
	maxN2, maxN7, maxN8 int
	dict                []v44Entry
	hist                []byte
	hp                  uint32 // the history written so far
	c1                  uint32 // the next codeword
	c2, c5              int    // the codeword and ordinal sizes
	c3                  uint32 // 1 << c2
	lastType            int    // for the dictionary
	lastVal             uint32
	prevType            int // any token, controls too
	// The encoder.
	head    []int32 // the first two characters of a string: its entry
	end     uint32  // the characters in hist
	bits    uint32
	nbits   int
	tokBits uint32 // the bits of the tokens, sent or not (the test)
	est     uint32 // the estimate of the test
	hold    uint32 // the characters before the test can change the mode
	test    bool   // the test is on
	// The decoder; transparent and escapeChar are the encoder's too.
	transparent bool
	escape      bool
	escapeChar  byte
	stepup      bool
	in          []byte // the octets not decoded yet
	inPos       int
	inBit       int
	// The output.
	obuf             []byte
	ohead            int
	rawBits, cmpBits uint32
	// The preset (Prime).
	primed bool
	p      v44State
}

var _ Coder = (*V44)(nil)

// hash2 is the hash of the first two characters of a string.
func hash2(a, b byte) int { return (int(a)*263 + int(b)) & (v44Hash - 1) }

// Init makes the dictionary and the history for the largest values
// that XID can agree on, and starts the state. It returns false if a
// value is out of range.
//
//   - codewords: N2.
//   - maxString: N7, the longest string.
//   - history: N8, the octets of the history.
func (v *V44) Init(codewords, maxString, history int) bool {
	v.Exit()
	if codewords < V44MinCodewords || codewords > 65535 || maxString < V44MinString || maxString > 255 ||
		history < V44MinHistory || history < maxString {
		return false
	}
	*v = V44{maxN2: codewords, maxN7: maxString, maxN8: history, n2: codewords, n7: maxString, n8: history,
		dict: make([]v44Entry, codewords), hist: make([]byte, history), head: make([]int32, v44Hash),
		est: v44EstStart, test: true, prevType: v44None}
	v.reset()
	return true
}

// Config sets what XID agreed (no more than the values of Init): the
// dictionary and the history from the start. It returns false if a
// value is out of range.
func (v *V44) Config(codewords, maxString, history int) bool {
	if !v.Ready() || codewords < V44MinCodewords || codewords > v.maxN2 || maxString < V44MinString ||
		maxString > v.maxN7 || history < V44MinHistory || history > v.maxN8 || history < maxString {
		return false
	}
	v.n2, v.n7, v.n8 = codewords, maxString, history
	v.end = 0
	v.primed = false
	v.transparent, v.escape, v.escapeChar = false, false, 0
	v.est, v.hold = v44EstStart, 0
	v.prevType = v44None
	v.reset()
	return true
}

// CInit is C-INIT (7.5) in the call: the state from the start with the
// agreed values (that of the preset after Prime), compressed mode, the
// escape character 0, and the output that was not taken dropped.
func (v *V44) CInit() {
	if !v.Ready() {
		return
	}
	v.restart()
	v.end = v.hp
	v.bits, v.nbits = 0, 0
	v.transparent, v.escape, v.escapeChar = false, false, 0
	v.est, v.hold = v44EstStart, 0
	v.prevType = v44None
	v.in, v.inPos, v.inBit = v.in[:0], 0, 0
	v.obuf, v.ohead = v.obuf[:0], 0
}

// Exit frees the dictionary, the history and the buffers.
func (v *V44) Exit() { *v = V44{} }

// Ready tells that Init was done.
func (v *V44) Ready() bool { return v.hist != nil }

// Primed tells that Prime took a preset.
func (v *V44) Primed() bool { return v.primed }

// RawBits returns the bits of the characters (the encoder).
func (v *V44) RawBits() uint32 { return v.rawBits }

// CmpBits returns the compressed bits (the encoder).
func (v *V44) CmpBits() uint32 { return v.cmpBits }

// HasOut tells that output waits.
func (v *V44) HasOut() bool { return v.ohead < len(v.obuf) }

// reset starts the dictionary and the history.
func (v *V44) reset() {
	v.c1, v.c2, v.c3, v.c5 = 4, 6, 1<<6, 7
	v.hp = 0
	v.lastType, v.lastVal = v44None, 0
	v.stepup = false
	for i := range v.head {
		v.head[i] = -1
	}
}

// restart starts the dictionary and the history: from the preset, if
// there is one.
func (v *V44) restart() {
	if !v.primed {
		v.reset()
		return
	}
	copy(v.dict, v.p.dict)
	copy(v.head, v.p.head)
	copy(v.hist, v.p.hist)
	v.hp = uint32(len(v.p.hist))
	v.c1, v.c2, v.c5 = v.p.c1, v.p.c2, v.p.c5
	v.c3 = 1 << v.c2
	v.lastType, v.lastVal = v.p.lastType, v.p.lastVal
	v.stepup = false
}

// Prime takes a preset dictionary after Config: the first characters of
// text that the dictionary and half the history have room for go
// through an encoder of the same values, and its tokens through this
// decoder. That state is kept for REINIT. It returns the number of
// characters taken, 0 for none.
func (v *V44) Prime(text []byte) int {
	if !v.Ready() || len(text) == 0 {
		return 0
	}
	var enc V44
	if !enc.Init(v.n2, v.n7, v.n8) {
		return 0
	}
	enc.test = false
	// No more than the dictionary has room for (the strings of the
	// lookahead and the flush too), nor half the history: no REINIT.
	k := 0
	for k < len(text) && enc.c1+2*(enc.end-enc.hp+1)+4 < uint32(v.n2) && enc.end+1 < uint32(v.n8/2) {
		enc.Encode(text[k])
		k++
	}
	enc.FlushEncoder()
	if k == 0 || enc.hp != enc.end || enc.hp != uint32(k) {
		return 0
	}
	v.end, v.hp = 0, 0
	v.primed = false
	v.reset()
	v.in, v.inPos, v.inBit = v.in[:0], 0, 0
	v.transparent, v.escape = false, false
	v.prevType = v44None
	ok := true
	for _, o := range enc.obuf {
		if v.Decode(o) < 0 || v.transparent {
			ok = false
			break
		}
	}
	if !ok || v.hp != uint32(k) || len(v.in) != 0 {
		a, b, c := v.n2, v.n7, v.n8
		v.Init(v.maxN2, v.maxN7, v.maxN8)
		v.Config(a, b, c)
		return 0
	}
	// The state of the decoder is that of the encoder after its
	// FLUSH: both ends start from it.
	v.end = v.hp
	v.c3 = 1 << v.c2
	v.bits, v.nbits = 0, 0
	v.prevType = v44None
	v.obuf, v.ohead = v.obuf[:0], 0
	v.rawBits, v.cmpBits = 0, 0
	v.p = v44State{dict: append([]v44Entry(nil), v.dict[:v.c1]...), head: append([]int32(nil), v.head...),
		hist: append([]byte(nil), v.hist[:v.hp]...), c1: v.c1, c2: v.c2, c5: v.c5,
		lastType: v.lastType, lastVal: v.lastVal}
	v.primed = true
	return k
}

// add puts a new string in the dictionary.
//
//   - n: its length.
//   - last: the history position of its last character.
func (v *V44) add(n int, last uint32) {
	e := &v.dict[v.c1]
	e.len, e.last = uint16(n), last
	start := last - uint32(n) + 1
	k := hash2(v.hist[start], v.hist[start+1])
	e.next = v.head[k]
	v.head[k] = int32(v.c1)
	v.c1++
}

// afterToken updates the dictionary after an ordinal, a codeword or an
// extension, the same in the encoder and the decoder: the last string
// plus the first character of this one, or the extended string.
func (v *V44) afterToken(typ int, value uint32) {
	if v.c1 < uint32(v.n2) {
		switch {
		case typ == v44Ord || typ == v44CW:
			first := v.hp - 1
			if typ == v44CW {
				first = v.hp - uint32(v.dict[value].len)
			}
			if v.lastType == v44Ord {
				v.add(2, first)
			} else if v.lastType == v44CW {
				if l := int(v.dict[v.lastVal].len); l < v.n7 {
					v.add(l+1, first)
				}
			}
		case typ == v44Ext && v.lastType == v44CW:
			if l := int(v.dict[v.lastVal].len) + int(value); l <= v.n7 {
				v.add(l, v.hp-1)
			}
		}
	}
	v.lastType, v.lastVal = typ, value
}

// putBits puts n bits of b into the octets, the lowest first. In
// transparent mode they count for the test only.
func (v *V44) putBits(b uint32, n int) {
	v.tokBits += uint32(n)
	if v.transparent {
		return
	}
	v.bits |= b << v.nbits
	v.nbits += n
	v.cmpBits += uint32(n)
	for v.nbits >= 8 {
		v.obuf = append(v.obuf, byte(v.bits))
		v.bits >>= 8
		v.nbits -= 8
	}
}

// putControl puts a control code: prefix 1 and C2 bits.
func (v *V44) putControl(code int) {
	v.putBits(1, 1)
	v.putBits(uint32(code), v.c2)
	v.prevType = v44None
}

// putOrdinal puts a character as an ordinal (STEPUP to 8 bits first for
// one of 128 and up).
func (v *V44) putOrdinal(ch byte) {
	if ch >= 128 && v.c5 == 7 {
		v.putControl(v44Stepup)
		v.c5 = 8
	}
	n := 1
	if v.prevType == v44CW {
		n = 2
	}
	v.putBits(0, n)
	v.putBits(uint32(ch), v.c5)
	v.prevType = v44Ord
}

// putCodeword puts a codeword, after the STEPUPs that make C2 bits hold
// it.
func (v *V44) putCodeword(cw uint32) {
	for cw >= v.c3 {
		v.putControl(v44Stepup)
		v.c2++
		v.c3 <<= 1
	}
	v.putBits(1, 1)
	v.putBits(cw, v.c2)
	v.prevType = v44CW
}

// extBits returns the bits of a length of 13 and up for the longest
// string n7.
func extBits(n7 int) int {
	switch {
	case n7 <= 46:
		return 5
	case n7 <= 78:
		return 6
	case n7 <= 142:
		return 7
	}
	return 8
}

// putExtension puts the extension of the string by n characters: 0 1,
// then the length (1: 1; 2-4: 0 and 2 bits; 5-12: 0 00 0 and 3 bits;
// 13 and up: 0 00 1 and extBits bits).
func (v *V44) putExtension(n int) {
	v.putBits(2, 2)
	switch {
	case n == 1:
		v.putBits(1, 1)
	case n <= 4:
		v.putBits(0, 1)
		v.putBits(uint32(n-1), 2)
	case n <= 12:
		v.putBits(0, 4)
		v.putBits(uint32(n-5), 3)
	default:
		v.putBits(8, 4)
		v.putBits(uint32(n-13), extBits(v.n7))
	}
	v.prevType = v44Ext
}

// reinit sends REINIT and moves the characters not encoded yet to the
// start of the history (after the preset).
func (v *V44) reinit() {
	v.putControl(v44Reinit)
	rest := v.end - v.hp
	at := uint32(len(v.p.hist))
	if !v.primed {
		at = 0
	}
	copy(v.hist[at:], v.hist[v.hp:v.hp+rest])
	v.restart()
	v.end = at + rest
}

// find returns the longest string of the dictionary at pos (avail
// characters there) and its length; -1 if none.
func (v *V44) find(pos, avail uint32) (int32, int) {
	if avail < 2 {
		return -1, 0
	}
	best, bestLen := int32(-1), 0
	for e := v.head[hash2(v.hist[pos], v.hist[pos+1])]; e >= 0; e = v.dict[e].next {
		d := &v.dict[e]
		l := int(d.len)
		if l <= bestLen || uint32(l) > avail {
			continue
		}
		if bytes.Equal(v.hist[d.last-uint32(l)+1:d.last+1], v.hist[pos:pos+uint32(l)]) {
			best, bestLen = e, l
		}
	}
	return best, bestLen
}

// step makes one token (a codeword maybe extended) for the characters
// at hp. In transparent mode the characters go out as octets. The
// estimate of the test gets the bits of the token.
func (v *V44) step() {
	h0, t0 := v.hp, v.tokBits
	cw, n := v.find(v.hp, v.end-v.hp)
	if cw < 0 {
		ch := v.hist[v.hp]
		v.putOrdinal(ch)
		v.hp++
		v.afterToken(v44Ord, uint32(ch))
	} else {
		v.putCodeword(uint32(cw))
		v.hp += uint32(n)
		v.afterToken(v44CW, uint32(cw))
		// The string goes on as it did where it was: an extension,
		// to no more than the longest string.
		src := v.dict[cw].last + 1
		k, top := uint32(0), uint32(v.n7-n)
		for k < top && v.hp+k < v.end && v.hist[src+k] == v.hist[v.hp+k] {
			k++
		}
		if k > 0 {
			v.putExtension(int(k))
			v.hp += k
			v.afterToken(v44Ext, k)
		}
	}
	if v.transparent {
		for k := h0; k < v.hp; k++ {
			v.putTransparent(v.hist[k])
		}
	}
	d := v.hp - h0
	v.est = v.est + (v.tokBits - t0) - v.est*d/v44Window
	if v.hold > d {
		v.hold -= d
	} else {
		v.hold = 0
	}
	if v.c1 >= uint32(v.n2) || v.hp >= uint32(v.n8) {
		v.reinit()
	}
}

// advance makes one step, then runs the compressibility test (if it is
// on).
func (v *V44) advance() {
	v.step()
	if v.test {
		v.testMode()
	}
}

// testMode is the compressibility test (7.11.5). To transparent mode
// (6.5.1): the characters so far as tokens, ETM, and zeros to the octet
// boundary. To compressed mode (6.5.2): the characters so far as
// octets, the dictionary from the start, the escape character and ECM.
func (v *V44) testMode() {
	if v.hold != 0 {
		return
	}
	if !v.transparent {
		if v.est <= v44ToTransparent {
			return
		}
		for v.hp < v.end {
			v.step()
		}
		v.putControl(v44ETM)
		if v.nbits != 0 {
			v.putBits(0, 8-v.nbits)
		}
		v.transparent = true
		v.hold = v44Hold
		return
	}
	if v.est >= v44ToCompressed {
		return
	}
	for v.hp < v.end {
		v.step()
	}
	v.restart()
	v.end = v.hp
	v.obuf = append(v.obuf, v.escapeChar, v44CmdECM)
	v.cmpBits += 16
	v.transparent = false
	v.prevType = v44None
	v.hold = v44Hold
}

// putTransparent puts ch as an octet in transparent mode: the escape
// character as itself and EID, then the escape character moves on
// (7.14). Each EID takes 8 bits from the estimate.
func (v *V44) putTransparent(ch byte) {
	v.obuf = append(v.obuf, ch)
	v.cmpBits += 8
	if ch == v.escapeChar {
		v.obuf = append(v.obuf, v44CmdEID)
		v.cmpBits += 8
		if v.est > 8 {
			v.est -= 8
		} else {
			v.est = 0
		}
		v.escapeChar += v44EscapeStep
	}
}

// Encode takes one character of the DTE into the history. Tokens come
// for what is more than a longest string ahead (when the history is
// full: all of it, then REINIT). It returns -1 if not ready.
func (v *V44) Encode(ch byte) int {
	if !v.Ready() {
		return -1
	}
	for v.end == uint32(v.n8) {
		v.advance()
	}
	v.hist[v.end] = ch
	v.end++
	v.rawBits += 8
	for v.end-v.hp > uint32(v.n7) {
		v.advance()
	}
	return 0
}

// FlushEncoder encodes all the characters so far, then FLUSH and the
// rest of the octet. In transparent mode only the characters go
// (7.13).
func (v *V44) FlushEncoder() int {
	if !v.Ready() {
		return 0
	}
	if v.hp == v.end && (v.transparent || (v.prevType == v44None && v.nbits == 0)) {
		return 0
	}
	for v.hp < v.end {
		v.advance()
	}
	if v.transparent {
		// The test as if FLUSH (and half an octet of zeros) went too.
		v.est += uint32(1 + v.c2 + 4)
		if v.test {
			v.testMode()
		}
		return 0
	}
	if v.prevType == v44None && v.nbits == 0 {
		return 0
	}
	// FLUSH and its zeros count in the test.
	t0 := v.tokBits
	v.putControl(v44Flush)
	if v.nbits != 0 {
		v.putBits(0, 8-v.nbits)
	}
	v.est += v.tokBits - t0
	if v.test {
		v.testMode()
	}
	return 0
}

// getBits returns n bits, the lowest first, and false if they are not
// there yet.
func (v *V44) getBits(n int) (uint32, bool) {
	if n > (len(v.in)-v.inPos)*8-v.inBit {
		return 0, false
	}
	var r uint32
	for k := range n {
		r |= uint32(v.in[v.inPos]>>v.inBit&1) << k
		if v.inBit++; v.inBit == 8 {
			v.inBit = 0
			v.inPos++
		}
	}
	return r, true
}

// readToken returns the next token. ok is false if its bits are not all
// there yet; typ is -1 on an error.
func (v *V44) readToken() (typ int, value uint32, ok bool) {
	b, ok := v.getBits(1)
	if !ok {
		return -1, 0, false
	}
	if b != 0 {
		if v.stepup {
			v.stepup = false
			if 1<<v.c2 >= v.n2 {
				return -1, 0, true
			}
			v.c2++
		}
		cw, ok := v.getBits(v.c2)
		if !ok {
			return -1, 0, false
		}
		if cw > 3 {
			return v44CW, cw, true
		}
		return v44None, cw, true
	}
	if v.prevType == v44CW {
		if b, ok = v.getBits(1); !ok {
			return -1, 0, false
		}
		if b != 0 {
			n, ok := v.extLength()
			if !ok {
				return -1, 0, false
			}
			return v44Ext, n, true
		}
	}
	if v.stepup {
		v.stepup = false
		if v.c5 == 8 {
			return -1, 0, true
		}
		v.c5++
	}
	ch, ok := v.getBits(v.c5)
	if !ok {
		return -1, 0, false
	}
	return v44Ord, ch, true
}

// extLength reads the length of a string extension.
func (v *V44) extLength() (uint32, bool) {
	b, ok := v.getBits(1)
	switch {
	case !ok:
		return 0, false
	case b != 0:
		return 1, true
	}
	n, ok := v.getBits(2)
	switch {
	case !ok:
		return 0, false
	case n != 0:
		return n + 1, true
	}
	if b, ok = v.getBits(1); !ok {
		return 0, false
	}
	if b != 0 {
		n, ok = v.getBits(extBits(v.n7))
		return n + 13, ok
	}
	n, ok = v.getBits(3)
	return n + 5, ok
}

// putHist puts a decoded character into the history and the output.
// It returns false if the history is full.
func (v *V44) putHist(ch byte) bool {
	if v.hp >= uint32(v.n8) {
		return false
	}
	v.hist[v.hp] = ch
	v.hp++
	v.obuf = append(v.obuf, ch)
	return true
}

// copyHist puts n characters of the history from src again. It returns
// false if the history has no room.
func (v *V44) copyHist(src, n uint32) bool {
	if v.hp+n > uint32(v.n8) {
		return false
	}
	for k := range n {
		v.putHist(v.hist[src+k])
	}
	return true
}

// token takes one token into the history and the dictionary. The
// codeword that is defined now is the last string and its own first
// character. It returns false on an error.
func (v *V44) token(typ int, value uint32) bool {
	v.prevType = typ
	switch typ {
	case v44None:
		switch value {
		case v44ETM, v44Flush:
			v.transparent = v.transparent || value == v44ETM
			// On an octet.
			if v.inBit != 0 {
				v.inBit = 0
				v.inPos++
			}
		case v44Stepup:
			v.stepup = true
		case v44Reinit:
			v.restart()
		}
		return true
	case v44Ord:
		if !v.putHist(byte(value)) {
			return false
		}
		v.afterToken(v44Ord, value)
		return true
	case v44CW:
		if value < v.c1 {
			e := v.dict[value]
			if !v.copyHist(e.last-uint32(e.len)+1, uint32(e.len)) {
				return false
			}
			v.afterToken(v44CW, value)
			return true
		}
		if value != v.c1 || v.c1 >= uint32(v.n2) {
			return false
		}
		// The string that is defined now: the last one and its first
		// character.
		var start, l uint32
		switch {
		case v.lastType == v44Ord:
			start, l = v.hp-1, 1
		case v.lastType == v44CW && int(v.dict[v.lastVal].len) < v.n7:
			p := v.dict[v.lastVal]
			start, l = p.last-uint32(p.len)+1, uint32(p.len)
		default:
			return false
		}
		at := v.hp
		if v.hp+l+1 > uint32(v.n8) {
			return false
		}
		v.copyHist(start, l)
		v.putHist(v.hist[start])
		v.add(int(l)+1, at)
		v.lastType, v.lastVal = v44CW, value
		return true
	case v44Ext:
		if v.lastType != v44CW || !v.copyHist(v.dict[v.lastVal].last+1, value) {
			return false
		}
		v.afterToken(v44Ext, value)
		return true
	}
	return false
}

// runDecoder decodes the octets received so far: as tokens while whole
// ones are there (one cut short waits for more), or as transparent
// octets. It returns false on an error.
func (v *V44) runDecoder() bool {
	for {
		if v.transparent {
			if v.inPos >= len(v.in) {
				break
			}
			b := v.in[v.inPos]
			v.inPos++
			switch {
			case v.escape && b == v44CmdECM:
				// ECM: compressed again, from the start.
				v.escape, v.transparent = false, false
				v.prevType = v44None
				v.restart()
			case v.escape && b == v44CmdEID:
				v.escape = false
				v.obuf = append(v.obuf, v.escapeChar)
				v.escapeChar += v44EscapeStep
			case v.escape:
				// EPM (parameter mode, 7.4.2) cannot come: our C0
				// asks for XID. It and the others are procedural
				// errors.
				return false
			case b == v.escapeChar:
				v.escape = true
			default:
				v.obuf = append(v.obuf, b)
			}
			continue
		}
		// A token, if its bits are all there.
		pos, bit, c2, c5, stepup := v.inPos, v.inBit, v.c2, v.c5, v.stepup
		typ, value, ok := v.readToken()
		if !ok {
			v.inPos, v.inBit, v.c2, v.c5, v.stepup = pos, bit, c2, c5, stepup
			break
		}
		if typ < 0 || !v.token(typ, value) {
			return false
		}
	}
	if v.inPos != 0 {
		v.in = v.in[:copy(v.in, v.in[v.inPos:])]
		v.inPos = 0
	}
	return true
}

// Decode takes one octet from the line. It returns -1 on an error.
func (v *V44) Decode(octet byte) int {
	if !v.Ready() {
		return -1
	}
	v.in = append(v.in, octet)
	if !v.runDecoder() {
		return -1
	}
	return 0
}

// FlushDecoder does nothing: the decoder has nothing to flush.
func (v *V44) FlushDecoder() int { return 0 }

// Out moves output into buf and returns its length.
func (v *V44) Out(buf []byte) int {
	k := copy(buf, v.obuf[v.ohead:])
	v.ohead += k
	if v.ohead == len(v.obuf) {
		v.obuf, v.ohead = v.obuf[:0], 0
	}
	return k
}
