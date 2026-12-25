// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig

// State is the adaptive probability state of one context: the index
// into T.82 Table 24 in the low 7 bits, the more probable symbol in bit
// 7.
type State = byte

// qmEntry is one row of T.82 Table 24.
type qmEntry struct {
	lsz         uint32
	nlps, nmps  byte
	switchesMPS bool
}

// qmTable is T.82 Table 24, the probability estimation state machine.
var qmTable = [113]qmEntry{
	{0x5a1d, 1, 1, true}, {0x2586, 14, 2, false}, {0x1114, 16, 3, false}, {0x080b, 18, 4, false},
	{0x03d8, 20, 5, false}, {0x01da, 23, 6, false}, {0x00e5, 25, 7, false}, {0x006f, 28, 8, false},
	{0x0036, 30, 9, false}, {0x001a, 33, 10, false}, {0x000d, 35, 11, false}, {0x0006, 9, 12, false},
	{0x0003, 10, 13, false}, {0x0001, 12, 13, false}, {0x5a7f, 15, 15, true}, {0x3f25, 36, 16, false},
	{0x2cf2, 38, 17, false}, {0x207c, 39, 18, false}, {0x17b9, 40, 19, false}, {0x1182, 42, 20, false},
	{0x0cef, 43, 21, false}, {0x09a1, 45, 22, false}, {0x072f, 46, 23, false}, {0x055c, 48, 24, false},
	{0x0406, 49, 25, false}, {0x0303, 51, 26, false}, {0x0240, 52, 27, false}, {0x01b1, 54, 28, false},
	{0x0144, 56, 29, false}, {0x00f5, 57, 30, false}, {0x00b7, 59, 31, false}, {0x008a, 60, 32, false},
	{0x0068, 62, 33, false}, {0x004e, 63, 34, false}, {0x003b, 32, 35, false}, {0x002c, 33, 9, false},
	{0x5ae1, 37, 37, true}, {0x484c, 64, 38, false}, {0x3a0d, 65, 39, false}, {0x2ef1, 67, 40, false},
	{0x261f, 68, 41, false}, {0x1f33, 69, 42, false}, {0x19a8, 70, 43, false}, {0x1518, 72, 44, false},
	{0x1177, 73, 45, false}, {0x0e74, 74, 46, false}, {0x0bfb, 75, 47, false}, {0x09f8, 77, 48, false},
	{0x0861, 78, 49, false}, {0x0706, 79, 50, false}, {0x05cd, 48, 51, false}, {0x04de, 50, 52, false},
	{0x040f, 50, 53, false}, {0x0363, 51, 54, false}, {0x02d4, 52, 55, false}, {0x025c, 53, 56, false},
	{0x01f8, 54, 57, false}, {0x01a4, 55, 58, false}, {0x0160, 56, 59, false}, {0x0125, 57, 60, false},
	{0x00f6, 58, 61, false}, {0x00cb, 59, 62, false}, {0x00ab, 61, 63, false}, {0x008f, 61, 32, false},
	{0x5b12, 65, 65, true}, {0x4d04, 80, 66, false}, {0x412c, 81, 67, false}, {0x37d8, 82, 68, false},
	{0x2fe8, 83, 69, false}, {0x293c, 84, 70, false}, {0x2379, 86, 71, false}, {0x1edf, 87, 72, false},
	{0x1aa9, 87, 73, false}, {0x174e, 72, 74, false}, {0x1424, 72, 75, false}, {0x119c, 74, 76, false},
	{0x0f6b, 74, 77, false}, {0x0d51, 75, 78, false}, {0x0bb6, 77, 79, false}, {0x0a40, 77, 48, false},
	{0x5832, 80, 81, true}, {0x4d1c, 88, 82, false}, {0x438e, 89, 83, false}, {0x3bdd, 90, 84, false},
	{0x34ee, 91, 85, false}, {0x2eae, 92, 86, false}, {0x299a, 93, 87, false}, {0x2516, 86, 71, false},
	{0x5570, 88, 89, true}, {0x4ca9, 95, 90, false}, {0x44d9, 96, 91, false}, {0x3e22, 97, 92, false},
	{0x3824, 99, 93, false}, {0x32b4, 99, 94, false}, {0x2e17, 93, 86, false}, {0x56a8, 95, 96, true},
	{0x4f46, 101, 97, false}, {0x47e5, 102, 98, false}, {0x41cf, 103, 99, false}, {0x3c3d, 104, 100, false},
	{0x375e, 99, 93, false}, {0x5231, 105, 102, false}, {0x4c0f, 106, 103, false}, {0x4639, 107, 104, false},
	{0x415e, 103, 99, false}, {0x5627, 105, 106, true}, {0x50e7, 108, 107, false}, {0x4b85, 109, 103, false},
	{0x5597, 110, 109, false}, {0x504f, 111, 107, false}, {0x5a10, 110, 111, true}, {0x5522, 112, 109, false},
	{0x59eb, 112, 111, true},
}

// Encoder is the QM arithmetic encoder (T.82 6.8.2). Its bytes, the
// stripe coded data (SCD), are appended to Out.
type Encoder struct {
	c, a, sc uint32
	ct       int
	buffer   int // the byte held back; -1: none yet
	Out      []byte
}

// Init starts the encoder (T.82 INITENC). Out is kept.
func (e *Encoder) Init() {
	e.c, e.a, e.ct, e.sc, e.buffer = 0, 0x10000, 11, 0, -1
}

// Code codes one pixel in a context's state (T.82 ENCODE).
//
//   - st: the context's state.
//   - pix: the pixel, 0 or 1.
func (e *Encoder) Code(st *State, pix int) {
	idx, mps := int(*st&0x7f), int(*st>>7)
	t := &qmTable[idx]
	e.a -= t.lsz
	if pix != mps {
		// CODELPS
		if e.a >= t.lsz {
			e.c += e.a
			e.a = t.lsz
		}
		if t.switchesMPS {
			mps ^= 1
		}
		idx = int(t.nlps)
	} else {
		// CODEMPS; the common case returns with no renormalization
		if e.a >= 0x8000 {
			return
		}
		if e.a < t.lsz {
			e.c += e.a
			e.a = t.lsz
		}
		idx = int(t.nmps)
	}
	*st = State(idx | mps<<7)
	// RENORME with BYTEOUT
	for {
		e.a <<= 1
		e.c <<= 1
		e.ct--
		if e.ct == 0 {
			e.byteOut()
		}
		if e.a >= 0x8000 {
			return
		}
	}
}

// byteOut writes the byte above C's 19 bits, with the carry and the
// 0xff bytes held back (T.82 BYTEOUT).
func (e *Encoder) byteOut() {
	temp := e.c >> 19
	switch {
	case temp > 0xff:
		e.release(1, 0x00)
		e.buffer = int(temp & 0xff)
	case temp == 0xff:
		e.sc++
	default:
		e.release(0, 0xff)
		e.buffer = int(temp)
	}
	e.c &= 0x7ffff
	e.ct = 8
}

// release writes the byte held back plus carry, then the stacked bytes.
//
//   - carry: 1 when a carry goes into the byte held back.
//   - stacked: the value of each stacked byte (0x00 after a carry).
func (e *Encoder) release(carry int, stacked byte) {
	if e.buffer >= 0 {
		e.Out = append(e.Out, byte(e.buffer+carry))
	}
	for ; e.sc > 0; e.sc-- {
		e.Out = append(e.Out, stacked)
	}
}

// Flush writes the last bytes (T.82 FLUSH). Trailing 0x00 bytes may be
// cut: the decoder reads 0x00 past the end.
func (e *Encoder) Flush() {
	temp := (e.a - 1 + e.c) & 0xffff0000
	if temp < e.c {
		e.c = temp + 0x8000
	} else {
		e.c = temp
	}
	e.c <<= uint(e.ct)
	if e.c > 0x7ffffff {
		e.release(1, 0x00)
	} else {
		e.release(0, 0xff)
	}
	e.Out = append(e.Out, byte(e.c>>19), byte(e.c>>11))
}

// Decoder is the QM arithmetic decoder (T.82 6.8.3) on one SCD.
type Decoder struct {
	data []byte
	pos  int
	c, a uint32
	ct   int
}

// Init starts the decoder on an SCD (T.82 INITDEC).
func (d *Decoder) Init(data []byte) {
	d.data, d.pos, d.c = data, 0, 0
	for range 3 {
		d.c <<= 8
		d.c += uint32(d.next()) << 8
	}
	d.ct, d.a = 8, 0x10000
}

// next returns the next byte of the SCD, 0 past its end.
func (d *Decoder) next() byte {
	if d.pos < len(d.data) {
		d.pos++
		return d.data[d.pos-1]
	}
	return 0
}

// Decode returns one pixel decoded in a context's state (T.82 DECODE).
//
//   - st: the context's state.
func (d *Decoder) Decode(st *State) int {
	idx, mps := int(*st&0x7f), int(*st>>7)
	t := &qmTable[idx]
	var pix int
	d.a -= t.lsz
	if d.c>>16 < d.a {
		if d.a >= 0x8000 {
			return mps
		}
		// MPS_EXCHANGE
		if d.a < t.lsz {
			pix = 1 - mps
			if t.switchesMPS {
				mps ^= 1
			}
			idx = int(t.nlps)
		} else {
			pix = mps
			idx = int(t.nmps)
		}
	} else {
		// LPS_EXCHANGE
		d.c -= d.a << 16
		if d.a < t.lsz {
			pix = mps
			idx = int(t.nmps)
		} else {
			pix = 1 - mps
			if t.switchesMPS {
				mps ^= 1
			}
			idx = int(t.nlps)
		}
		d.a = t.lsz
	}
	*st = State(idx | mps<<7)
	// RENORMD with BYTEIN
	for {
		if d.ct == 0 {
			d.c += uint32(d.next()) << 8
			d.ct = 8
		}
		d.a <<= 1
		d.c <<= 1
		d.ct--
		if d.a >= 0x8000 {
			break
		}
	}
	if d.ct == 0 {
		d.c += uint32(d.next()) << 8
		d.ct = 8
	}
	return pix
}
