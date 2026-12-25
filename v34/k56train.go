// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The training of the K56flex digital modem (phases 3 and 4): the codes
// it sends before the data, code for code as isdn_tx of SM56 sends them.
// A port of dsp/k56flex_train.cpp.
//
// The segments have fixed lengths, and each goes on to the next unless
// held (length -1). One scrambler (1 + x^-5 + x^-23) runs through them
// all. The signs of TRN1A are its scrambled ones, its magnitudes two
// levels that the scrambled bit 24 symbols back selects. From TRN1B on,
// every other sign opposes the running sum. TRN1B sends 3 scrambled bits
// a symbol in 6 magnitudes, its other signs the scrambled bit 23 back.
// In TRN1C, TRN2A, Js and MARK the other signs are scrambled ones (TRN1C,
// TRN2A), the 16 bits of J again and again (Js), or zeros (MARK). TRN2B,
// MP, MP' and E send 2 scrambled bits a symbol in 4 magnitudes, their
// signs those of the running sum or of the scrambled bit 24 back.

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

// The segments of the training.
const (
	K56Sil1  = iota // silence, 512
	K56R1           // R: + + - - (mu-law index 84), R-bar its last 24; 288
	K56Trn1A        // 16368
	K56Trn1B        // 8448
	K56Trn1C        // 8448
	K56Js           // 128
	K56Sil2         // 12288
	K56R2           // 288
	K56Trn2A        // 16336
	K56Mark         // 32
	K56Trn2B        // 16368
	K56MP           // 704: 11 octets again and again
	K56MPP          // MP', 704
	K56E            // 12
	K56Data         // the frames that follow
	k56NSegs
)

// K56SegLen is the length of each segment in symbols (-1: no end).
var K56SegLen = [k56NSegs]int{
	512, 288, 16368, 8448, 8448, 128, 12288, 288, 16336, 32, 16368,
	704, 704, 12, -1,
}

// K56RnTrn2A is the length of TRN2A in a rate renegotiation.
const K56RnTrn2A = 2048

// k56Trn2bMag has the magnitudes of TRN2B, MP and E for a pad of 0, 3
// and 6 dB: the codes that come to the caller as the 0 dB ones (the
// positive halves of K56_TRN2B_8LVL_CONSTL of SM56), 2 bits a symbol
// (d0 + 2 d1). k56Trn2bMag1 has those of 1 bit a symbol
// (K56_TRN2B_4LVL_CONSTL).
var (
	k56Trn2bMag = [3][4]byte{
		{0x2f, 0x45, 0x51, 0x57},
		{0x35, 0x4d, 0x58, 0x60},
		{0x3d, 0x54, 0x61, 0x67},
	}
	k56Trn2bMag1 = [3][2]byte{{0x3d, 0x55}, {0x44, 0x5d}, {0x4c, 0x65}}
)

// K56Train is the training of the digital modem.
type K56Train struct {
	Seg      int
	N, Len   int // symbols sent of the segment, its length
	law      g711.Law
	scr      uint32
	hist     uint32 // the output bits of the scrambler
	rds      int
	alt      int // the sign of this symbol is the running sum's
	idx, pos int // the phase of R, the bit of J, the octet and the bit of MP
	nb       int // bits a symbol
	rcount   int // R: symbols left
	// Js is the 16 bits of J, the first sent the lowest.
	Js uint16
	// NoTrn1B leaves TRN1B out (as isdn_tx).
	NoTrn1B bool
	// AsISDN makes the first symbols of TRN2A those of isdn_tx too (not
	// + - - +, which SM56 wants).
	AsISDN bool
	// Rn is a rate renegotiation's R2 to E: MP, MP' and E of 1 bit a
	// symbol (2 magnitudes), E of 24 symbols.
	Rn bool
	// Pad is the digital pad (0, 1: 3 dB, 2: 6 dB) from the J of the
	// caller: the magnitudes of TRN2B, MP and E are its.
	Pad int
	// Total counts the codes sent since the first silence. T1B is
	// Total at the start of TRN1B (of TRN1C without TRN1B): symbol 0
	// of the robbed-bit cycle of 6 in the J of the caller.
	Total, T1B int
	// MP and MPP are the octets of MP and MP'.
	MP, MPP [11]byte
}

// Init starts the training from its first silence.
//
//   - law: the law.
func (t *K56Train) Init(law g711.Law) {
	*t = K56Train{law: law, nb: 1, Js: 0x8990}
	t.Segment(K56Sil1)
}

// Segment starts the segment s: its length, its scrambler and its sign
// state.
//
//   - s: the segment.
func (t *K56Train) Segment(s int) {
	if s == K56Trn1B && t.NoTrn1B {
		s = K56Trn1C
	}
	if s == K56Trn1B || (s == K56Trn1C && t.NoTrn1B) {
		t.T1B = t.Total
	}
	t.Seg, t.N, t.Len = s, 0, K56SegLen[s]
	switch s {
	case K56R1, K56R2:
		// the scrambler and the running sum start at R1
		if s == K56R1 {
			t.scr, t.rds = 0, 0
		}
		t.rcount, t.idx = 288, 0
	case K56Trn1A, K56Trn1B, K56Trn2A:
		t.alt = 0
	case K56Js:
		t.idx = 0
	case K56Trn2B:
		t.nb = 2
	case K56MP, K56MPP:
		t.idx, t.pos = 0, 0
		if t.Rn {
			t.nb = 1
		}
	case K56E:
		if t.Rn {
			t.Len = 24
		}
	}
}

// put takes a code that goes out: the running sum, and the sign that
// alternates. The codes are built with bit 7 negative, as in isdn_tx;
// the result has it positive, as G.711.
//
//   - code: the code.
func (t *K56Train) put(code byte) byte {
	code ^= 0x80
	t.rds += K56Value(code, t.law)
	t.alt ^= 1
	return code
}

// sumSign returns the code of magnitude 0x4f with the sign that opposes
// the running sum.
func (t *K56Train) sumSign() byte {
	if t.rds > 0 {
		return t.put(0xcf)
	}
	return t.put(0x4f)
}

// level sends nb scrambled bits of in (the lowest first). In TRN1C, Js,
// TRN2A and MARK (mag1 their magnitude) the sign is that of the
// scrambled bit (1 positive). From TRN2B on (mag1 0) one bit selects one
// of 2 magnitudes, two one of 4, and the sign is that of the scrambled
// bit 24 back. Every other sign is that of the running sum.
//
//   - in: the bits.
//   - mag1: the magnitude, or 0.
func (t *K56Train) level(in int, mag1 byte) byte {
	p := t.Pad
	if p < 0 || p > 2 {
		p = 0
	}
	var b [2]int
	for i := 0; i < t.nb; i++ {
		b[i] = dsp.Scramble(&t.scr, dsp.ScrGPA, (in>>i)&1)
		t.hist = t.hist<<1 | uint32(b[i])
	}
	mag := mag1
	switch {
	case mag1 != 0:
	case t.nb == 1:
		mag = k56Trn2bMag1[p][b[0]]
	default:
		mag = k56Trn2bMag[p][b[0]|b[1]<<1]
	}
	var neg bool
	switch {
	case t.alt != 0:
		neg = t.rds > 0
	case mag1 != 0:
		neg = b[0] == 0
	default:
		neg = (t.hist>>24)&1 != 0
	}
	if neg {
		mag |= 0x80
	}
	return t.put(mag)
}

// k56Mag3 has the magnitudes of TRN1B for its 3 bits.
var k56Mag3 = [8]byte{0x40, 0x41, 0x4b, 0x4c, 0x50, 0x51, 0x50, 0x51}

// Next returns the next code of the training, and goes on at the end of
// each segment. The codes of K56Data are not its.
func (t *K56Train) Next() byte {
	// silence: the smallest positive code
	c := byte(0x80)
	switch t.Seg {
	case K56R1, K56R2:
		c = 0xd4
		if (t.idx>>1)&1 != 0 {
			c = 0x54
		}
		if (289-t.rcount)%264 == 0 {
			t.idx += 2
		}
		t.rcount--
		t.idx = (t.idx + 1) & 3
	case K56Trn1A:
		b := dsp.Scramble(&t.scr, dsp.ScrGPA, 1)
		t.hist = t.hist<<1 | uint32(b)
		m := byte(0x4e)
		if (t.hist>>24)&1 != 0 {
			m = 0x4f
		}
		if b == 0 {
			m |= 0x80
		}
		c = t.put(m)
	case K56Trn1B:
		// 3 bits a symbol (the first the lowest); every other sign
		// that of the running sum too
		m := 0
		for i := range 3 {
			b := dsp.Scramble(&t.scr, dsp.ScrGPA, 1)
			t.hist = t.hist<<1 | uint32(b)
			m |= b << i
		}
		neg := (t.hist>>23)&1 == 0
		if t.alt != 0 {
			neg = t.rds > 0
		}
		mag := k56Mag3[m]
		if neg {
			mag |= 0x80
		}
		c = t.put(mag)
	case K56Trn1C:
		if t.alt != 0 {
			c = t.sumSign()
		} else {
			c = t.level(1, 0x4f)
		}
	case K56Trn2A:
		// (Not those of isdn_tx, unless AsISDN: the first two
		// scrambled symbols + and -, whatever the state of the
		// scrambler, their data bits chosen for it. SM56 finds TRN2A
		// by the end of the R-bar of R2, nearly a tie between two
		// symbols, and the wrong one puts TRN2A a symbol off. + - - +
		// ends the tie.)
		switch {
		case t.alt != 0:
			c = t.sumSign()
		case t.N < 4 && !t.AsISDN:
			first := 0
			if t.N == 0 {
				first = 1
			}
			c = t.level(first^int((t.scr>>(dsp.ScrGPA-1)^t.scr>>22)&1), 0x4f)
		default:
			c = t.level(1, 0x4f)
		}
	case K56Mark:
		if t.alt != 0 {
			c = t.sumSign()
		} else {
			c = t.level(0, 0x4f)
		}
	case K56Js:
		if t.alt != 0 {
			c = t.sumSign()
		} else {
			c = t.level(int(t.Js>>t.idx)&1, 0x4f)
			t.idx = (t.idx + 1) & 15
		}
	case K56Trn2B:
		c = t.level(1, 0)
	case K56MP, K56MPP:
		m := &t.MP
		if t.Seg == K56MPP {
			m = &t.MPP
		}
		in := int(m[t.idx] >> t.pos)
		if t.pos += t.nb; t.pos == 8 {
			t.pos = 0
			if t.idx++; t.idx == 11 {
				t.idx = 0
			}
		}
		c = t.level(in, 0)
	case K56E:
		c = t.level(3, 0)
	}
	t.N++
	t.Total++
	if t.Len >= 0 && t.N >= t.Len && t.Seg < K56Data {
		t.Segment(t.Seg + 1)
	}
	return c
}

// SetMP sets the octets of MP and MP' as the digital modem sends them:
// the rates both ways (the upstream rate of V.34 in the caller to
// answerer field, the downstream 1 to 13 in the answerer to caller
// field), all the rates in the mask, asymmetric; 11 octets each, the
// least significant bit first.
//
//   - up: the upstream rate (V.34's n, 1 to 14).
//   - down: the downstream rate (1: 32000 bit/s .. 13: 56000).
func (t *K56Train) SetMP(up, down int) {
	m := MP{RateCA: up, RateAC: down, RateMask: 0x3FFF, Asym: 1}
	for a, o := range []*[11]byte{&t.MP, &t.MPP} {
		m.Ack = a
		*o = [11]byte{}
		for i, b := range m.Build() {
			o[i/8] |= (b & 1) << (i % 8)
		}
	}
}
