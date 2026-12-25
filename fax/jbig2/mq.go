// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

// The MQ arithmetic coder (Annex E), and the integer coding of Annex A.

// qeRow is one row of Table E.1.
type qeRow struct {
	qe               uint32
	nmps, nlps, swap uint8
}

var qeTable = [47]qeRow{
	{0x5601, 1, 1, 1}, {0x3401, 2, 6, 0}, {0x1801, 3, 9, 0},
	{0x0ac1, 4, 12, 0}, {0x0521, 5, 29, 0}, {0x0221, 38, 33, 0},
	{0x5601, 7, 6, 1}, {0x5401, 8, 14, 0}, {0x4801, 9, 14, 0},
	{0x3801, 10, 14, 0}, {0x3001, 11, 17, 0}, {0x2401, 12, 18, 0},
	{0x1c01, 13, 20, 0}, {0x1601, 29, 21, 0}, {0x5601, 15, 14, 1},
	{0x5401, 16, 14, 0}, {0x5101, 17, 15, 0}, {0x4801, 18, 16, 0},
	{0x3801, 19, 17, 0}, {0x3401, 20, 18, 0}, {0x3001, 21, 19, 0},
	{0x2801, 22, 19, 0}, {0x2401, 23, 20, 0}, {0x2201, 24, 21, 0},
	{0x1c01, 25, 22, 0}, {0x1801, 26, 23, 0}, {0x1601, 27, 24, 0},
	{0x1401, 28, 25, 0}, {0x1201, 29, 26, 0}, {0x1101, 30, 27, 0},
	{0x0ac1, 31, 28, 0}, {0x09c1, 32, 29, 0}, {0x08a1, 33, 30, 0},
	{0x0521, 34, 31, 0}, {0x0441, 35, 32, 0}, {0x02a1, 36, 33, 0},
	{0x0221, 37, 34, 0}, {0x0141, 38, 35, 0}, {0x0111, 39, 36, 0},
	{0x0085, 40, 37, 0}, {0x0049, 41, 38, 0}, {0x0025, 42, 39, 0},
	{0x0015, 43, 40, 0}, {0x0009, 44, 41, 0}, {0x0005, 45, 42, 0},
	{0x0001, 45, 43, 0}, {0x5601, 46, 46, 0},
}

// mqCx is the state of a context: the index I(CX) in bits 0 to 6, MPS(CX)
// in bit 7.
type mqCx = uint8

// mqPastMax is the most octets that the decoder reads at a marker or past
// the end of its data. A valid coded segment needs only a few of them.
// Data that needs many more is not valid, and its decoding stops: data
// of a few octets can otherwise make the decoder decode the largest
// region from octets that are not there.
const mqPastMax = 64

// mqDec is the decoder (E.3, software conventions).
type mqDec struct {
	d    []byte
	pos  int
	c, a uint32
	ct   int
	past uint32 // octets read at a marker
}

// byteAt returns octet i of the data; 0xFF past its end (as a marker).
func (m *mqDec) byteAt(i int) uint32 {
	if i < len(m.d) {
		return uint32(m.d[i])
	}
	return 0xff
}

// init is INITDEC (E.3.5).
func (m *mqDec) init(d []byte) {
	*m = mqDec{d: d}
	m.c = (m.byteAt(0) ^ 0xff) << 16
	m.byteIn()
	m.c <<= 7
	m.ct -= 7
	m.a = 0x8000
}

// byteIn is BYTEIN (E.3.4): the next octet into C, with the 0xFF bit
// stuffing and markers.
func (m *mqDec) byteIn() {
	switch {
	case m.byteAt(m.pos) == 0xff && m.byteAt(m.pos+1) > 0x8f:
		// a marker: 1 bits, which add 0 to the inverted C of this
		// decoder (Figure E.19). (Not 0xFF00, as the decoder of
		// T.800 adds: then the last decisions can be wrong.)
		if m.past < 0xffffffff {
			m.past++
		}
		m.ct = 8
	case m.byteAt(m.pos) == 0xff:
		m.pos++
		m.c += 0xfe00 - m.byteAt(m.pos)<<9
		m.ct = 7
	default:
		m.pos++
		m.c += 0xff00 - m.byteAt(m.pos)<<8
		m.ct = 8
	}
}

// overrun tells that the decoder read more than mqPastMax octets at a
// marker or past the end of its data: the data is not valid.
func (m *mqDec) overrun() bool { return m.past > mqPastMax }

// renorm is RENORMD (E.3.3).
func (m *mqDec) renorm() {
	for {
		if m.ct == 0 {
			m.byteIn()
		}
		m.a <<= 1
		m.c <<= 1
		m.ct--
		if m.a&0x8000 != 0 {
			return
		}
	}
}

// decode is DECODE (E.3.2): one decision in context cx.
func (m *mqDec) decode(cx *mqCx) int {
	q := &qeTable[*cx&0x7f]
	mps := int(*cx >> 7)
	var dv int
	m.a -= q.qe
	if m.c>>16 < m.a {
		if m.a&0x8000 != 0 {
			return mps
		}
		// MPS_EXCHANGE
		if m.a < q.qe {
			dv = 1 - mps
			if q.swap != 0 {
				mps = 1 - mps
			}
			*cx = mqCx(mps<<7) | q.nlps
		} else {
			dv = mps
			*cx = mqCx(mps<<7) | q.nmps
		}
	} else {
		m.c -= m.a << 16
		// LPS_EXCHANGE
		if m.a < q.qe {
			m.a = q.qe
			dv = mps
			*cx = mqCx(mps<<7) | q.nmps
		} else {
			m.a = q.qe
			dv = 1 - mps
			if q.swap != 0 {
				mps = 1 - mps
			}
			*cx = mqCx(mps<<7) | q.nlps
		}
	}
	m.renorm()
	return dv
}

// mqEnc is the encoder (E.2).
type mqEnc struct {
	// out[0] is the octet before the first one (BPST - 1); B is the
	// last octet of out
	out  []byte
	c, a uint32
	ct   int
}

// init is INITENC (E.2.8).
func (e *mqEnc) init() {
	e.out = append(e.out[:0], 0)
	e.a, e.c, e.ct = 0x8000, 0, 12
}

// byteOut is BYTEOUT (E.2.7).
func (e *mqEnc) byteOut() {
	b := &e.out[len(e.out)-1]
	if *b != 0xff && e.c >= 0x8000000 {
		*b++
		if *b == 0xff {
			e.c &= 0x7ffffff
		}
	}
	if *b == 0xff {
		e.out = append(e.out, byte(e.c>>20))
		e.c &= 0xfffff
		e.ct = 7
	} else {
		e.out = append(e.out, byte(e.c>>19))
		e.c &= 0x7ffff
		e.ct = 8
	}
}

// renorm is RENORME (E.2.6).
func (e *mqEnc) renorm() {
	for {
		e.a <<= 1
		e.c <<= 1
		e.ct--
		if e.ct == 0 {
			e.byteOut()
		}
		if e.a&0x8000 != 0 {
			return
		}
	}
}

// encode is ENCODE (E.2.2): decision dv in context cx.
func (e *mqEnc) encode(dv int, cx *mqCx) {
	q := &qeTable[*cx&0x7f]
	mps := int(*cx >> 7)
	e.a -= q.qe
	if dv == mps {
		// CODEMPS
		if e.a&0x8000 != 0 {
			e.c += q.qe
			return
		}
		if e.a < q.qe {
			e.a = q.qe
		} else {
			e.c += q.qe
		}
		*cx = mqCx(mps<<7) | q.nmps
		e.renorm()
		return
	}
	// CODELPS
	if e.a < q.qe {
		e.c += q.qe
	} else {
		e.a = q.qe
	}
	if q.swap != 0 {
		mps = 1 - mps
	}
	*cx = mqCx(mps<<7) | q.nlps
	e.renorm()
}

// flush is FLUSH (E.2.9): it appends the coded data to o. The data ends
// with 0xFF. With marker, the marker octet 0xAC follows it (as in the
// test sequence of H.2). The T.88 sample software writes no marker
// octet, and a segment does not need one, because its data length is
// known.
func (e *mqEnc) flush(o []byte, marker bool) []byte {
	tempc := e.c + e.a
	e.c |= 0xffff
	if e.c >= tempc {
		e.c -= 0x8000
	}
	e.c <<= e.ct
	e.byteOut()
	e.c <<= e.ct
	e.byteOut()
	if e.out[len(e.out)-1] != 0xff {
		e.out = append(e.out, 0xff)
	}
	if marker {
		e.out = append(e.out, 0xac)
	}
	return append(o, e.out[1:]...)
}

// MQEncode encodes decisions for the tests: d[i] in context cx[i] (of
// ncx contexts), and the marker octet 0xAC after the data.
func MQEncode(d []byte, cx []uint32, ncx uint32) []byte {
	st := make([]mqCx, ncx)
	var e mqEnc
	e.init()
	for i := range d {
		e.encode(int(d[i]), &st[cx[i]%ncx])
	}
	return e.flush(nil, true)
}

// MQDecode decodes len(cx) decisions for the tests, decision i in
// context cx[i] (of ncx contexts).
func MQDecode(data []byte, cx []uint32, ncx uint32) []byte {
	st := make([]mqCx, ncx)
	var m mqDec
	m.init(data)
	d := make([]byte, len(cx))
	for i := range cx {
		d[i] = byte(m.decode(&st[cx[i]%ncx]))
	}
	return d
}

// iaCx is the contexts of one IAx procedure.
type iaCx [512]mqCx

// iaNext returns PREV after bit b (A.2).
func iaNext(prev uint32, b int) uint32 {
	if prev < 256 {
		return prev<<1 | uint32(b)
	}
	return (prev<<1|uint32(b))&511 | 256
}

// iaDecode decodes an IAx value (A.2), and puts it on the tape. It
// returns the value, and 0, 1 for OOB, or -1 for a value that does not
// fit in 32 bits.
func (d *dec) iaDecode(m *mqDec, ia *iaCx) (int32, int) {
	prev := uint32(1)
	bit := func() int {
		b := m.decode(&ia[prev])
		prev = iaNext(prev, b)
		return b
	}
	s := bit()
	n, off := 32, uint64(4436)
	for _, p := range [5][2]int{{2, 0}, {4, 4}, {6, 20}, {8, 84}, {12, 340}} {
		if bit() == 0 {
			n, off = p[0], uint64(p[1])
			break
		}
	}
	val := uint64(0)
	for range n {
		val = val<<1 | uint64(bit())
	}
	val += off
	var v int32
	r := 0
	switch {
	case s != 0 && val == 0:
		r = 1
	case val > 0x7fffffff:
		r = -1
	case s != 0:
		v = -int32(val)
	default:
		v = int32(val)
	}
	if d.tape != nil {
		d.tape.int(ia, v, r)
	}
	return v, r
}

// iaEncode encodes an IAx value v, or OOB (A.2).
func iaEncode(e *mqEnc, ia *iaCx, v int32, oob bool) {
	prev := uint32(1)
	put := func(b int) {
		e.encode(b, &ia[prev])
		prev = iaNext(prev, b)
	}
	s := 0
	m := uint64(0)
	if oob {
		s = 1
	} else if v < 0 {
		s, m = 1, uint64(-int64(v))
	} else {
		m = uint64(v)
	}
	pre, n, off := 5, 32, uint64(4436)
	for k, p := range [5][2]uint64{{4, 2}, {20, 4}, {84, 6}, {340, 8}, {4436, 12}} {
		if m < p[0] {
			pre, n = k, int(p[1])
			off = [5]uint64{0, 4, 20, 84, 340}[k]
			break
		}
	}
	put(s)
	for range pre {
		put(1)
	}
	if pre < 5 {
		put(0)
	}
	m -= off
	for k := n - 1; k >= 0; k-- {
		put(int(m >> k & 1))
	}
}

// iaidDecode decodes an IAID value of n bits (A.3).
func (d *dec) iaidDecode(m *mqDec, cx *[]mqCx, n uint32) uint32 {
	prev := uint32(1)
	c := *cx
	for range n {
		prev = prev<<1 | uint32(m.decode(&c[prev]))
	}
	v := prev - 1<<n
	if d.tape != nil {
		d.tape.iaid(cx, n, v)
	}
	return v
}

// iaidEncode encodes an IAID value of n bits.
func iaidEncode(e *mqEnc, cx []mqCx, n uint32, v uint32) {
	prev := uint32(1)
	for k := int(n) - 1; k >= 0; k-- {
		b := int(v >> k & 1)
		e.encode(b, &cx[prev])
		prev = prev<<1 | uint32(b)
	}
}
