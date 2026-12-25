// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// x2 is USRobotics' x2 (1997). This file holds the server's (the
// digital modem's) downstream: its training, its records and the mapper
// of its data frames. It is a port of x2.h and x2.cpp of D-Modem C++.
//
// The downstream goes in frames of 6 PCM codes. Each frame takes MD + B
// scrambled bits (1 + x^-18 + x^-23): MD signs, then B bits that, as a
// number, select one level of each position (mixed radix, the first
// position is the lowest digit). The MD signs go to the positions of
// the smallest levels. Each one is sent as the change from the last
// sign sent that way. The sign of the other position keeps the running
// sum near zero. Before the data come a 24 code preamble, a two level
// TRN of scrambled ones, the word 09B0 again and again, ones at a
// higher level, a fixed alignment pattern, and then mapped frames of
// ones and the server's record.

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

const (
	X2Frame     = 6     // codes in a frame
	X2MaxBits   = 48    // data bits in a frame, at most
	X2MaxLevels = 128   // levels of a position, at most
	X2SyncMin   = 10002 // codes of X2Sync, at least (1667 frames)
	X2Modes     = 3     // the digital pads: none, 3 dB, 6 dB

	// x2FrameDC: in the training, the free sign is negative when the
	// other values of the frame add to more than this (K56Value units).
	x2FrameDC = 805
)

// The segments of the server's training (X2Train.Seg).
const (
	X2Sil   = iota // digital silence, until the client's J
	X2Pre          // the preamble, 363 codes
	X2Trn          // scrambled ones at two levels, 20004
	X2Js           // 09B0 99 times and 099F once, 1200
	X2Ones         // ones one level higher, 6000
	X2Align        // the frame alignment pattern, 1152
	X2Sync         // mapped frames (levels A) of ones, until the client's MP
	X2Rec          // our record again and again, until the client's E
	X2Start        // a frame of ones in levels A, then ones in the data levels, 4086
	X2Data         // the data frames (X2Map's)
	x2NSegs
)

// x2SegLen holds the length of each segment in codes (-1: held).
var x2SegLen = [x2NSegs]int{-1, 363, 20004, 1200, 6000, 1152, -1, -1, 4086, -1}

// x2Pre is the preamble: 22 codes (G.711 octets) 16 times, then its
// first 11 with their signs turned.
var x2Pre = [22]byte{
	0xab, 0xbd, 0xab, 0x2b, 0x3d, 0x2b, 0xab, 0x2b, 0x3d, 0xbd, 0x3d, 0xbd,
	0xab, 0xbd, 0x3d, 0x2b, 0x3d, 0xbd, 0x3d, 0x2b, 0xab, 0x2b,
}

const x2PreTurn = 352

// x2AlignPat is the alignment pattern: frame f is this, turned f places
// left.
var x2AlignPat = [X2Frame]byte{0x9e, 0x28, 0xa1, 0x21, 0xa8, 0x1e}

const (
	x2TrnLevel  = 0xb1   // the level of TRN and J (G.711, positive)
	x2OnesLevel = 0xc1   // the level of the ones after them
	x2J         = 0x09b0 // the word of X2Js, x2JCount times
	x2JEnd      = 0x099f // then this one
	x2JCount    = 99
)

// The levels of the start-up: A for the ones before the record, B for
// the first data rate (19 bits and 5 signs, 32000 bit/s).
var (
	x2LvA = []byte{0xa5, 0xa7, 0xad, 0xaf, 0xb7, 0xbd, 0xc5, 0xcf, 0xe5}
	x2LvB = []byte{0xa5, 0xa8, 0xab, 0xae, 0xb3, 0xb9, 0xbf, 0xcb, 0xdf}

	X2RateA = X2Rate{B: 19, MD: 5, N: [X2Frame]int{9, 9, 9, 9, 9, 9},
		Lv: [X2Frame][]byte{x2LvA, x2LvA, x2LvA, x2LvA, x2LvA, x2LvA}}
	X2RateB = X2Rate{B: 19, MD: 5, N: [X2Frame]int{9, 9, 9, 9, 9, 9},
		Lv: [X2Frame][]byte{x2LvB, x2LvB, x2LvB, x2LvB, x2LvB, x2LvB}}
)

// X2Rate holds the levels of one rate: B bits a frame select a level of
// each position, and MD bits are signs.
type X2Rate struct {
	B, MD int
	N     [X2Frame]int    // the levels of position i
	Lv    [X2Frame][]byte // as G.711 octets (positive), the largest first: the levels the client gets
	Tx    [X2Frame][]byte // the octets sent for them across a digital pad; nil: Lv's
}

// X2RateFor returns the data rate for the rate index of the client's MP
// and the digital pad it measured, or nil for an unknown pair.
//
//   - down: the rate index, 1 to 15 (32000 to 56000 bit/s).
//   - mode: the pad: 0 none, 1 3 dB, 2 6 dB.
func X2RateFor(down, mode int) *X2Rate {
	if down >= 1 && down <= 15 && mode >= 0 && mode < X2Modes {
		return &X2Rates[mode][down-1]
	}
	return nil
}

// Code returns the code (as K56Enc's, positive) sent for level d of
// position i.
//
//   - i: the position.
//   - d: the level (the digit).
func (r *X2Rate) Code(i, d int) byte {
	if r.Tx[i] != nil {
		return K56Code(r.Tx[i][d], g711.ULaw)
	}
	return K56Code(r.Lv[i][d], g711.ULaw)
}

// x2CRC returns the CRC of the bits of a record's words (from FFFF,
// 8408 reflected, not inverted).
//
//   - b: the bits, one a byte.
func x2CRC(b []byte) uint16 {
	crc := uint16(0xffff)
	for _, x := range b {
		v := crc ^ uint16(x&1)
		crc = v >> 1
		if v&1 != 0 {
			crc ^= 0x8408
		}
	}
	return crc
}

// X2Record writes the bits of a record (the client's MP, the server's
// own): 17 ones, a zero, each 16 bit word from its least significant
// bit with a zero after it, then the CRC, least significant bit first.
// It returns the length (without the zeros after it).
//
//   - w: the words (8 at most).
//   - b: the bits, one a byte; 18 + 17 len(w) + 16 at least.
func X2Record(w []uint16, b []byte) int {
	var d [16 * 8]byte
	k := 0
	for i := 0; i < 17; i++ {
		b[k] = 1
		k++
	}
	b[k] = 0
	k++
	for i, x := range w {
		for j := 0; j < 16; j++ {
			d[16*i+j] = byte(x>>j) & 1
			b[k] = d[16*i+j]
			k++
		}
		b[k] = 0
		k++
	}
	crc := x2CRC(d[:16*len(w)])
	for j := 0; j < 16; j++ {
		b[k] = byte(crc>>j) & 1
		k++
	}
	return k
}

// X2RecordParse reads the words of a record. It returns false when its
// zeros or its CRC are bad.
//
//   - b: the record's bits (its 17 ones first).
//   - w: the words, len(w) of them.
func X2RecordParse(b []byte, w []uint16) bool {
	var d [16 * 8]byte
	if b[17]&1 != 0 {
		return false
	}
	k := 18
	for i := range w {
		var v uint16
		for j := 0; j < 16; j++ {
			d[16*i+j] = b[k] & 1
			v |= uint16(b[k]&1) << j
			k++
		}
		if b[k]&1 != 0 {
			return false
		}
		k++
		w[i] = v
	}
	var crc uint16
	for j := 0; j < 16; j++ {
		crc |= uint16(b[k]&1) << j
		k++
	}
	return crc == x2CRC(d[:16*len(w)])
}

// X2Map is the mapper of the downstream: frames of MD + B data bits to
// 6 codes (as K56Enc's: bit 7 positive, bits 0 to 6 the magnitude's
// mu-law index).
type X2Map struct {
	R       X2Rate
	scr     uint32 // the scrambler, shared with X2Train
	last    int    // the last sign that carried a data bit
	rds     int    // the running sum of the sent values
	frameDC bool   // the free sign by the frame's own sum
}

// Init sets the levels of a rate. The scrambler and the signs stay.
//
//   - rate: the rate.
func (m *X2Map) Init(rate *X2Rate) { m.R = *rate }

// FrameBits returns the data bits in a frame.
func (m *X2Map) FrameBits() int { return m.R.B + m.R.MD }

// Frame maps FrameBits() data bits to 6 codes: scrambled, the digits,
// the signs, then the free sign.
//
//   - bits: the data bits, one a byte.
//   - code: the codes.
func (m *X2Map) Frame(bits []byte, code *[X2Frame]byte) {
	var s [X2MaxBits]byte
	var d [X2Frame]int
	var car [X2Frame]bool
	r := &m.R
	nb := m.FrameBits()
	for i := 0; i < nb; i++ {
		s[i] = byte(dsp.Scramble(&m.scr, dsp.ScrGPC, int(bits[i]&1)))
	}
	var x uint64
	for i := 0; i < r.B; i++ {
		x |= uint64(s[r.MD+i]) << i
	}
	for i := 0; i < X2Frame; i++ {
		d[i] = int(x % uint64(r.N[i]))
		x /= uint64(r.N[i])
	}
	// The signs: the MD positions of the smallest levels (the first of
	// equal ones), in their order. This compares the levels, not the
	// digits, where the lists of the positions are different.
	for j := 0; j < r.MD; j++ {
		best := -1
		for i := 0; i < X2Frame; i++ {
			if !car[i] && (best < 0 || r.Lv[i][d[i]] > r.Lv[best][d[best]]) {
				best = i
			}
		}
		car[best] = true
	}
	sum := 0
	for i, j := 0, 0; i < X2Frame; i++ {
		code[i] = r.Code(i, d[i])
		if car[i] {
			m.last ^= int(s[j])
			j++
			if m.last == 0 {
				code[i] &= 0x7f
			}
			sum += K56Value(code[i], g711.ULaw)
		}
	}
	m.rds += sum
	// The other sign: in the training against the frame's own sum
	// (negative above x2FrameDC); in the data against the running sum.
	for i := 0; i < X2Frame; i++ {
		if car[i] {
			continue
		}
		if (m.frameDC && sum > x2FrameDC) || (!m.frameDC && m.rds > 0) {
			code[i] &= 0x7f
		}
		m.rds += K56Value(code[i], g711.ULaw)
	}
}

// Restart clears the scrambler and sets the last sign to 1: the
// records after the marker of a rate change.
func (m *X2Map) Restart() { m.scr, m.last = 0, 1 }

// Raw adds 6 codes sent as they are to the running sum.
//
//   - code: the codes.
func (m *X2Map) Raw(code *[X2Frame]byte) {
	for _, c := range code {
		m.rds += K56Value(c, g711.ULaw)
	}
}

// X2Train makes the server's training: the codes before the data, and
// then the data frames.
type X2Train struct {
	Seg      int
	n, len   int // codes sent of the segment, its length (-1: held)
	Map      X2Map
	codes    [X2Frame]byte
	pos      int      // the next code of codes
	rec      [96]byte // our record's bits: 4 frames of them
	recPos   int
	RecN     int // records sent
	RecW     [3]uint16
	Go       bool    // a held segment goes on to the next (at a frame; X2Rec at a record's end)
	DataRate *X2Rate // the rate of X2Start and X2Data
	// Raw: in X2Data, the codes of this frame as they are (X2Map.Raw).
	Raw *[X2Frame]byte
}

// Pos returns the next code's position in its frame.
func (t *X2Train) Pos() int { return t.pos }

// Init sets silence and our record's words.
func (t *X2Train) Init() {
	*t = X2Train{RecW: [3]uint16{0xf33c, 0x7fff, 0x0000}}
	t.Segment(X2Sil)
}

// Segment starts segment s.
//
//   - s: the segment (X2Sil ... X2Data).
func (t *X2Train) Segment(s int) {
	t.Seg = s
	t.n = 0
	t.len = x2SegLen[s]
	t.Go = false
	t.pos = 0
	switch s {
	case X2Sync:
		t.Map.Init(&X2RateA)
		t.Map.last = 1
		t.Map.frameDC = true
	case X2Rec:
		// Our record, in whole frames (zeros after it).
		t.rec = [96]byte{}
		X2Record(t.RecW[:], t.rec[:])
		t.recPos = 0
		t.RecN = 0
	}
}

// Next returns the next code.
//
//   - data: in X2Data, the data bits of a frame (FrameBits() of them),
//     used when a new frame starts; nil: ones.
func (t *X2Train) Next(data []byte) byte {
	var code byte
	switch t.Seg {
	case X2Pre:
		if t.n < x2PreTurn {
			code = K56Code(x2Pre[t.n%22], g711.ULaw)
		} else {
			code = K56Code(x2Pre[t.n-x2PreTurn], g711.ULaw) ^ 0x80
		}
	case X2Trn, X2Js, X2Ones:
		b := 1
		if t.Seg == X2Js {
			w := x2J
			if t.n/12 >= x2JCount {
				w = x2JEnd
			}
			b = (w >> (t.n % 12)) & 1
		}
		// Positive for a scrambled 0.
		b = dsp.Scramble(&t.Map.scr, dsp.ScrGPC, b)
		lvl := byte(x2TrnLevel)
		if t.Seg == X2Ones {
			lvl = x2OnesLevel
		}
		code = K56Code(lvl, g711.ULaw)
		if b != 0 {
			code &= 0x7f
		}
	case X2Align:
		code = K56Code(x2AlignPat[(t.n%X2Frame+t.n/X2Frame)%X2Frame], g711.ULaw)
	case X2Sync, X2Rec, X2Start, X2Data:
		code = t.frameCode(data)
	}
	t.n++
	if t.len >= 0 && t.n >= t.len {
		t.Segment(t.Seg + 1)
	} else if t.len < 0 && t.Go {
		// A held segment ends: on a frame, a record.
		at := t.Seg < X2Sync ||
			(t.pos == 0 && (t.Seg != X2Rec || t.recPos == 0) &&
				(t.Seg != X2Sync || t.n >= X2SyncMin))
		if at && t.Seg != X2Data {
			t.Segment(t.Seg + 1)
		}
	}
	return code
}

// frameCode returns the next code of a mapped frame, and maps the next
// frame when one starts.
//
//   - data: the data bits of X2Data, or nil.
func (t *X2Train) frameCode(data []byte) byte {
	if t.pos == 0 && t.Seg == X2Start && t.n == X2Frame {
		// A frame of ones in levels A comes first.
		if t.DataRate != nil {
			t.Map.Init(t.DataRate)
		} else {
			t.Map.Init(&X2RateB)
		}
		t.Map.frameDC = false
	}
	if t.pos == 0 {
		var bits [X2MaxBits]byte
		nb := t.Map.FrameBits()
		switch {
		case t.Seg == X2Data && t.Raw != nil:
			// The codes as they are.
			t.codes = *t.Raw
			t.Map.Raw(t.Raw)
			t.Raw = nil
			nb = -1
		case t.Seg == X2Data && data != nil:
			copy(bits[:nb], data)
		case t.Seg == X2Rec:
			for i := 0; i < nb; i++ {
				bits[i] = t.rec[t.recPos]
				t.recPos++
				if t.recPos == len(t.rec) {
					t.recPos = 0
					t.RecN++
				}
			}
		default:
			for i := range bits {
				bits[i] = 1
			}
		}
		if nb >= 0 {
			t.Map.Frame(bits[:nb], &t.codes)
		}
	}
	code := t.codes[t.pos]
	t.pos = (t.pos + 1) % X2Frame
	return code
}
