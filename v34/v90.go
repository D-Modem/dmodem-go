// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The V.90 digital modem: the PCM transmitter, a port of dsp/v90.cpp.
//
// From phase 3 on, the signals of the digital modem are G.711 codewords
// at 8000 Hz, given here by their linear values. These are the exact
// values of the codewords, thus the encoder of the network gives them
// back. A codeword has the name of its Ucode (Table 1/V.90): 0 is the
// smallest magnitude, 127 the largest.
//
// Phase 3:
//
//	Sd       64 times +W +0 +W -W -0 -W (W: Ucode 16 + UINFO), Sd-bar 8
//	         times the opposite. Its first symbol is data frame
//	         interval 0.
//	TRN1d    UINFO with the signs of scrambled ones (GPC, cleared first)
//	Jd, Jd'  bits scrambled and coded differentially into the signs of
//	         UINFO
//	DIL      the segments that the analogue modem asks for in Ja

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

// V90Seg is a segment of the PCM transmitter.
type V90Seg int

// The segments.
const (
	V90Silence V90Seg = iota
	V90Sd             // Sd, 384 symbols, then Sd-bar (48), then TRN1d
	V90SdBar
	V90Trn1d // until the next segment, in whole data frames
	V90Jd    // Jd frames until EndJd
	V90Jdp   // Jd', then DIL (or silence when N is 0)
	V90Dil   // until EndDil
	V90Ri    // Ri until EndRi, then Ri-bar (24)
	V90RiBar
	V90Enc // data frames from the encoder
	// V.92 short phase 1 (8.3/V.92)
	V90QTS // QTS (768), QTS-bar (48), then ANSpcm
	V90QTSBar
	V90ANSpcm // until the next segment
	// V.92 PCM upstream (8.6/V.92)
	V90SCR // SCR, in place of DIL, until EndDil
	V90Rd  // Rd (384), Rd-bar (24), then the encoder again
	V90RdBar
	V90Rf // Rf (384), Rf-bar (24): + + - - (9.9/V.92)
	V90RfBar
)

// v90JaMax is the largest DIL descriptor in bits.
const v90JaMax = 2800

// V90UcodeOctet returns the octet of a Ucode (Table 1/V.90): mu-law
// 0xFF - Ucode, A-law Ucode ^ 0xD5 for the positive codeword. The sign
// bit is the most significant bit.
//
//   - law: the G.711 law.
//   - ucode: the Ucode, 0 to 127.
//   - positive: the positive codeword (else the negative one).
func V90UcodeOctet(law g711.Law, ucode int, positive bool) byte {
	c := byte(0xFF - ucode)
	if law == g711.ALaw {
		c = byte(ucode^0x55) | 0x80
	}
	if !positive {
		c &= 0x7F
	}
	return c
}

// V90UcodeLinear returns the linear value (16-bit scale) of the
// positive codeword of a Ucode.
//
//   - law: the G.711 law.
//   - ucode: the Ucode, 0 to 127.
func V90UcodeLinear(law g711.Law, ucode int) int16 {
	return g711.DecodeOctet(law, V90UcodeOctet(law, ucode, true))
}

// V92UQTS returns the Ucode of QTS for WXYZ of QC1a or QC2a (Table
// 2/V.92). It returns -1 for 1111, a cleardown from on-hold.
func V92UQTS(wxyz int) int {
	u := [16]int8{61, 62, 63, 66, 67, 70, 71, 74, 75, 78, 79, 82, 83, 86, 87, -1}
	return int(u[wxyz&15])
}

// appendFrameCRC appends the CRC of the MP style frame b.
func appendFrameCRC(b []byte) []byte { return putBitsMSB(b, frameCRC(b, len(b)), 16) }

//
// The DIL descriptor (Table 12/V.90): 16-bit fields after start bits,
// every 17 bits from bit 17 on.
//

// V90DilDesc is the DIL descriptor in the Ja of the analogue modem: the
// segments of the DIL that the digital modem sends (8.4.1/V.90).
type V90DilDesc struct {
	N        int       // segments
	LSP, LTP int       // the lengths of SP and TP
	SP, TP   [128]byte // the sign pattern and the training pattern
	H        [8]int    // the length of a segment of each Ucode group, in data frames - 1
	Ref      [8]int    // the reference Ucode of each group
	Ucode    [255]byte // the Ucode of each segment
}

// dilPattern copies a pattern of n bits that starts at bit first of b,
// past its start bits.
func dilPattern(p []byte, b []byte, first, n int) {
	for i := 0; i < n; i++ {
		p[i] = b[first+17*(i/16)+i%16]
	}
}

// dilBeta returns the offsets from the start of SP of TP (alpha) and of
// the H fields (beta), in bits.
func dilBeta(b []byte) (alpha, beta int) {
	lsp, ltp := Field(b, 35, 7)+1, Field(b, 43, 7)+1
	alpha = (lsp + 15) / 16 * 17
	return alpha, alpha + (ltp+15)/16*17
}

// V90DilLength returns the length of a DIL descriptor up to the end of
// its CRC, from its first 50 bits (from its frame sync on). It returns
// -1 before they are in.
func V90DilLength(b []byte) int {
	if len(b) < 50 {
		return -1
	}
	_, beta := dilBeta(b)
	return 204 + beta + (Field(b, 18, 8)+1)/2*17
}

// Parse sets the descriptor from its bits b (V90DilLength of them, from
// the frame sync on). It returns ErrCRC on a bad CRC.
func (d *V90DilDesc) Parse(b []byte) error {
	if !frameCRCOK(b, len(b)-16) {
		return ErrCRC
	}
	alpha, beta := dilBeta(b)
	d.N = Field(b, 18, 8)
	d.LSP = Field(b, 35, 7) + 1
	d.LTP = Field(b, 43, 7) + 1
	dilPattern(d.SP[:], b, 52, d.LSP)
	dilPattern(d.TP[:], b, 52+alpha, d.LTP)
	for i := range 8 {
		// Two 7-bit fields in each 17-bit block.
		o := 52 + beta + 17*(i/2) + 8*(i%2)
		d.H[i] = Field(b, o, 7)
		d.Ref[i] = Field(b, o+68, 7)
	}
	for i := 0; i < d.N; i++ {
		d.Ucode[i] = byte(Field(b, 188+beta+17*(i/2)+8*(i%2), 7))
	}
	return nil
}

// Build returns the bits of the descriptor (the Ja of the analogue
// modem), an even number of them: SP and TP padded with zeros to 16
// bits, a start bit before each 16, the Ucodes two to a 16 (with their
// reserved bits), the CRC, a fill bit, and another to make it even.
func (d *V90DilDesc) Build() []byte {
	b := make([]byte, 0, v90JaMax)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(d.N), 8)
	b = putBits(b, 0, 8)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(d.LSP-1), 7)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(d.LTP-1), 7)
	b = putBits(b, 0, 1)
	for i := range 2 {
		pat, n := d.SP[:], d.LSP
		if i == 1 {
			pat, n = d.TP[:], d.LTP
		}
		for j := 0; j < (n+15)/16*16; j++ {
			if j%16 == 0 {
				b = append(b, 0)
			}
			v := byte(0)
			if j < n {
				v = pat[j]
			}
			b = append(b, v)
		}
	}
	// H1 to H8, REF1 to REF8, then the N Ucodes: two 7-bit fields
	// (each with a reserved bit) after a start bit.
	for i := 0; i < 16+d.N+d.N&1; i++ {
		v := 0
		switch {
		case i < 8:
			v = d.H[i]
		case i < 16:
			v = d.Ref[i-8]
		case i-16 < d.N:
			v = int(d.Ucode[i-16])
		}
		if i%2 == 0 {
			b = append(b, 0)
		}
		b = putBits(b, uint32(v), 7)
		b = append(b, 0)
	}
	b = append(b, 0)
	b = appendFrameCRC(b)
	b = append(b, 0)
	if len(b)&1 != 0 {
		b = append(b, 0)
	}
	return b
}

//
// CP (Table 14/V.90)
//

// The bit of the constellation index of each frame interval in CP.
var cpConBit = [6]int{103, 107, 111, 115, 120, 124}

// V90Cp is the CP or CPt of the analogue modem: its constellation
// parameters (Table 14/V.90).
type V90Cp struct {
	CP       int // 0: CPt, 1: CP
	Drn      int
	Silence  int
	SR       int // the shaping frames in a data frame (0: no shaping)
	Ack      int
	Alaw     int
	RateMask int // analogue to digital, bit 0: 4800 bit/s
	LD       int // the look-ahead of the spectral shaper
	A1, A2   int // the spectral shaping filter, Q1.6
	B1, B2   int
	Con      [6]int // the constellation of each frame interval
	NCon     int
	Mask     [6][128]byte // the points of each constellation, by Ucode
}

// cpDelta returns the bits of a CP beyond its shortest form, from the
// constellation indices and bit 128. It returns -1 when an index is
// above 5.
func cpDelta(b []byte) int {
	maxIdx := 0
	for _, at := range cpConBit {
		maxIdx = max(maxIdx, Field(b, at, 4))
	}
	if maxIdx > 5 {
		return -1
	}
	gamma := 136 * maxIdx
	if b[128] != 0 {
		return 2*gamma + 136
	}
	return gamma
}

// V90CpLength returns the length of a CP frame up to the end of its
// CRC, from its first 129 bits. It returns 0 when it cannot be a CP,
// and -1 before bit 128 is in.
func V90CpLength(b []byte) int {
	if len(b) < 129 {
		return -1
	}
	delta := cpDelta(b)
	if delta < 0 {
		return 0
	}
	return 289 + delta
}

// Parse sets the CP from its bits b (V90CpLength of them, from the
// frame sync on). On a bad CRC it returns ErrCRC and leaves the fields
// as they were.
func (c *V90Cp) Parse(b []byte) error {
	if !frameCRCOK(b, len(b)-16) {
		return ErrCRC
	}
	*c = V90Cp{
		CP: int(b[19]), Drn: Field(b, 20, 5), Silence: int(b[30]),
		SR: Field(b, 31, 2), Ack: int(b[33]), Alaw: int(b[35]),
		RateMask: Field(b, 36, 13), LD: Field(b, 49, 2),
		A1: int(int8(Field(b, 69, 8))), A2: int(int8(Field(b, 77, 8))),
		B1: int(int8(Field(b, 86, 8))), B2: int(int8(Field(b, 94, 8))),
	}
	for i, at := range cpConBit {
		c.Con[i] = Field(b, at, 4)
		c.NCon = max(c.NCon, c.Con[i]+1)
	}
	for j := 0; j < c.NCon; j++ {
		for k := range 8 {
			for i := range 16 {
				c.Mask[j][16*k+i] = b[136+136*j+17*k+1+i]
			}
		}
	}
	return nil
}

// Build returns the bits of the CP, the inverse of Parse: the TRN1d rms
// ratio is 1, and the constellations are those of the transmitter.
func (c *V90Cp) Build() []byte {
	sbit := [6]bool{false, false, false, false, true, true}
	b := make([]byte, 0, 289+3*136*6)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(c.CP), 1)
	b = putBits(b, uint32(c.Drn), 5)
	b = putBits(b, 0, 5)
	b = putBits(b, uint32(c.Silence), 1)
	b = putBits(b, uint32(c.SR), 2)
	b = putBits(b, uint32(c.Ack), 1)
	b = putBits(b, 0, 1) // 34
	b = putBits(b, uint32(c.Alaw), 1)
	b = putBits(b, uint32(c.RateMask), 13)
	b = putBits(b, uint32(c.LD), 2)
	b = putBits(b, 0, 1)     // 51
	b = putBits(b, 8192, 16) // the rms ratio of TRN1d, 1
	b = putBits(b, 0, 1)     // 68
	b = putBits(b, uint32(c.A1&0xFF), 8)
	b = putBits(b, uint32(c.A2&0xFF), 8)
	b = putBits(b, 0, 1) // 85
	b = putBits(b, uint32(c.B1&0xFF), 8)
	b = putBits(b, uint32(c.B2&0xFF), 8)
	for i := range 6 {
		// A start bit at 102 and at 119.
		if i == 0 || (sbit[i] && !sbit[i-1]) {
			b = append(b, 0)
		}
		b = putBits(b, uint32(c.Con[i]), 4)
	}
	b = putBits(b, 0, 1) // 128: no codec ones
	b = putBits(b, 0, 7)
	for j := 0; j < c.NCon; j++ {
		for k := range 8 {
			b = append(b, 0)
			for i := range 16 {
				v := byte(0)
				if c.Mask[j][16*k+i] != 0 {
					v = 1
				}
				b = append(b, v)
			}
		}
	}
	b = append(b, 0)
	b = appendFrameCRC(b)
	return putBits(b, 0, 3)
}

// Usable tells whether the constellations carry data frames of D bits,
// S of them sign bits: none is empty, there are enough points for the
// K = D - S modulus bits, and the frames fit the 48 bits of the
// encoder (a CP can pass its CRC and still ask for more).
func (c *V90Cp) Usable(D, S int) bool {
	K := D - S
	if D > 48 || K < 1 || S < 0 {
		return false
	}
	prod := 1.0
	for i := range 6 {
		if c.Con[i] < 0 || c.Con[i] >= 6 {
			return false
		}
		n := 0
		for _, m := range c.Mask[c.Con[i]] {
			if m != 0 {
				n++
			}
		}
		if n == 0 {
			return false
		}
		prod *= float64(n)
	}
	return prod >= float64(uint64(1)<<K)
}

// V90MPBuild returns the bits of the MP of the digital modem (Table
// 16/V.90), in time order. It is type 1 when h has a coefficient that
// is not 0.
//
//   - drnMax: the highest upstream rate, n * 2400 bit/s.
//   - trellis: the trellis code (0: 16 states, 1: 32, 2: 64).
//   - expanded: expanded shaping.
//   - ack: the acknowledgement bit.
//   - rateMask: the upstream rates, bit 0 for 4800 bit/s.
//   - h: the precoding coefficients, or nil.
func V90MPBuild(drnMax, trellis, expanded, ack, rateMask int, h *[6]int) []byte {
	typ := 0
	if h != nil {
		for _, v := range h {
			if v != 0 {
				typ = 1
			}
		}
	}
	b := make([]byte, 0, 200)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(typ), 1)
	b = putBits(b, 0, 5)
	b = putBits(b, uint32(drnMax), 4)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(trellis), 2)
	b = putBits(b, 0, 1) // no non-linear encoding
	b = putBits(b, uint32(expanded), 1)
	b = putBits(b, uint32(ack), 1)
	b = putBits(b, 0, 2)
	b = putBits(b, uint32(rateMask), 13) // 4800 to 33600 bit/s
	b = putBits(b, 0, 2)
	if typ != 0 {
		for _, v := range h {
			b = append(b, 0)
			b = putBits(b, uint32(v), 16)
		}
	}
	b = append(b, 0)
	b = putBits(b, 0, 16)
	b = append(b, 0)
	b = appendFrameCRC(b)
	return append(b, 0)
}

//
// The data mode encoder (5.4/V.90)
//

// v90ShQ is the shaping frames that the encoder can hold before it
// decides their signs.
const v90ShQ = 24

// v90Shf is a shaping frame that waits for the decision of its signs.
type v90Shf struct {
	fs   int      // symbols
	mag  [6]int16 // magnitudes
	p    int      // the p' bits
	last bool     // no look-ahead past it
}

// V90Encoder is the data mode encoder (5.4/V.90), for TRN2d, MP, Ed, B1d and
// data. The spectral shaper decides the signs of a shaping frame from
// the LD frames after it (5.4.5.5), thus the encoder takes data frames
// before the ones that it gives out.
type V90Encoder struct {
	K, S, SR, LD int
	M            [6]int
	Ucode        [6][128]byte // label to Ucode, the largest first
	lin          *[128]int16
	a1, a2       float64 // the spectral shaping filter
	b1, b2       float64
	x1, y1, v1   float64
	q            int // the state of the shaper's trellis
	tPrev        int // the signs of the last shaping frame
	last         int // differential sign coding
	scr          uint32
	sh           [v90ShQ]v90Shf // shaping frames not decided yet
	qn           int
	signAcc      int // the data frame that is being decided
	magAcc       [6]int16
	nsh          int
	outq         [4][6]int16 // data frames ready to go
	outn         int
}

// Init starts the encoder on the constellations of cp, for data frames
// of D = S + K bits. The scrambler, the sign coding and the shaping
// filter start from zero. It returns false when the constellations
// cannot carry the K bits: then the encoder has one point in each
// interval and no bits (silence, not a division by zero).
//
//   - cp: the constellations.
//   - D: the bits of a data frame.
//   - lin: the linear value of each Ucode.
func (e *V90Encoder) Init(cp *V90Cp, D int, lin *[128]int16) bool {
	*e = V90Encoder{lin: lin}
	for i := range e.M {
		e.M[i] = 1
	}
	if !cp.Usable(D, 6-cp.SR) {
		return false
	}
	e.SR, e.LD = cp.SR, cp.LD
	e.S = 6 - cp.SR
	e.K = D - e.S
	for i := range 6 {
		m := &cp.Mask[cp.Con[i]]
		// Label 0 is the largest code.
		e.M[i] = 0
		for u := 127; u >= 0; u-- {
			if m[u] != 0 {
				e.Ucode[i][e.M[i]] = byte(u)
				e.M[i]++
			}
		}
	}
	e.a1, e.a2 = float64(cp.A1)/64, float64(cp.A2)/64
	e.b1, e.b2 = float64(cp.B1)/64, float64(cp.B2)/64
	return true
}

// D returns the bits of a data frame.
func (e *V90Encoder) D() int { return e.S + e.K }

// shapeMetric runs the shaping filter F(z) over a frame with the given
// signs, from the state f. It returns the sum of v^2 and the new state.
// (The state goes by value: a pointer would escape in the recursion of
// bestPath.)
func (e *V90Encoder) shapeMetric(mag []int16, signs int, f [3]float64) (float64, [3]float64) {
	x1, y1, v1 := f[0], f[1], f[2]
	w := 0.0
	for i, m := range mag {
		x := float64(m)
		if signs>>i&1 == 0 {
			x = -x
		}
		y := x - e.b1*x1 + e.a1*y1
		v := y - e.b2*y1 + e.a2*v1
		w += v * v
		x1, y1, v1 = x, y, v
	}
	return w, [3]float64{x1, y1, v1}
}

// ruleMask returns the sign inversion of rule r (0 or 1) from state q:
// A and B from state 0, C and D from state 1. The next state is r.
func ruleMask(fs, q, r int) int {
	all := 1<<fs - 1
	even := 1
	switch fs {
	case 6:
		even = 0x15
	case 3:
		even = 5
	}
	if q == 0 {
		if r != 0 {
			return all
		}
		return 0
	}
	if r != 0 {
		return all &^ even
	}
	return even
}

// bestPath returns the least metric of the rule sequences for the
// frames k to depth, from a state.
func (e *V90Encoder) bestPath(k, depth, q, tPrev int, f [3]float64) float64 {
	best := math.MaxFloat64
	s := &e.sh[k]
	for r := range 2 {
		sg := (s.p ^ tPrev) ^ ruleMask(s.fs, q, r)
		w, st := e.shapeMetric(s.mag[:s.fs], sg, f)
		if k < depth {
			w += e.bestPath(k+1, depth, r, sg, st)
		}
		best = min(best, w)
	}
	return best
}

// decideFrame decides the signs of the oldest shaping frame.
func (e *V90Encoder) decideFrame(depth int) {
	s := &e.sh[0]
	f := [3]float64{e.x1, e.y1, e.v1}
	bw := math.MaxFloat64
	var bst [3]float64
	best, bsg := 0, 0
	for r := range 2 {
		sg := (s.p ^ e.tPrev) ^ ruleMask(s.fs, e.q, r)
		w, st := e.shapeMetric(s.mag[:s.fs], sg, f)
		if depth > 0 {
			w += e.bestPath(1, depth, r, sg, st)
		}
		if w < bw {
			bw, best, bsg, bst = w, r, sg, st
		}
	}
	e.q, e.tPrev = best, bsg
	e.x1, e.y1, e.v1 = bst[0], bst[1], bst[2]
	// Into the data frame.
	copy(e.magAcc[e.nsh*s.fs:], s.mag[:s.fs])
	e.signAcc |= bsg << (e.nsh * s.fs)
	if e.nsh++; e.nsh == e.SR {
		for i := range 6 {
			v := e.magAcc[i]
			if e.signAcc>>i&1 == 0 {
				v = -v
			}
			e.outq[e.outn][i] = v
		}
		e.outn++
		e.nsh, e.signAcc = 0, 0
	}
	copy(e.sh[:], e.sh[1:e.qn])
	e.qn--
}

// Push takes the next data frame of D bits (it scrambles them): the
// modulus encoder, the sign bits into shaping frames, then the
// decisions that the look-ahead allows.
//
//   - bits: the D bits, one in each byte.
//   - last: no look-ahead past this frame (the encoder starts again
//     after it).
func (e *V90Encoder) Push(bits []byte, last bool) {
	var d [48]int
	D := e.S + e.K
	for i := 0; i < D; i++ {
		d[i] = dsp.Scramble(&e.scr, dsp.ScrGPC, int(bits[i]))
	}
	var r uint64
	for i := e.K - 1; i >= 0; i-- {
		r = r<<1 | uint64(d[e.S+i])
	}
	var mag [6]int16
	for i := range 6 {
		m := uint64(e.M[i])
		mag[i] = e.lin[e.Ucode[i][r%m]]
		r /= m
	}
	if e.SR == 0 {
		// 5.4.5.1: differential, no shaping.
		l := e.last
		for i := range 6 {
			l ^= d[i]
			v := mag[i]
			if l == 0 {
				v = -v
			}
			e.outq[e.outn][i] = v
		}
		e.last = l
		e.outn++
		return
	}
	// Shaping frames of 6, 3 or 2 symbols. p' with the odd bits coded
	// differentially (Tables 3 and 4/V.90).
	fs := 6 / e.SR
	k := 0
	for f := 0; f < e.SR; f++ {
		s := &e.sh[e.qn]
		e.qn++
		*s = v90Shf{fs: fs, last: last && f == e.SR-1}
		copy(s.mag[:], mag[f*fs:(f+1)*fs])
		for i := 1; i < fs; i++ {
			bit := d[k]
			k++
			if i&1 != 0 {
				bit ^= e.last
				e.last = bit
			}
			s.p |= bit << i
		}
	}
	// Decide what the look-ahead allows.
	for e.qn > 0 {
		depth := e.LD
		for j := 0; j < e.qn && j <= e.LD; j++ {
			if e.sh[j].last {
				depth = j
				break
			}
		}
		if depth >= e.qn {
			break
		}
		e.decideFrame(depth)
	}
}

// Pop gives the oldest data frame that is ready, as 6 linear values. It
// returns false when there is none.
func (e *V90Encoder) Pop(out *[6]int16) bool {
	if e.outn == 0 {
		return false
	}
	*out = e.outq[0]
	copy(e.outq[:], e.outq[1:e.outn])
	e.outn--
	return true
}

// Drop drops the data frames that wait, and the shaping frames.
func (e *V90Encoder) Drop() { e.outn, e.qn = 0, 0 }

//
// The transmitter
//

// V90Tx is the PCM transmitter of the digital modem: phase 3, phase 4
// and the data mode, and V.92's short phase 1 and PCM upstream.
type V90Tx struct {
	Law   g711.Law
	Lin   [128]int16 // Ucode to linear value, positive
	Seg   V90Seg
	N     int // symbols of the segment so far
	sym   int // symbols since Sd: the data frame interval is sym % 6
	uinfo int
	scr   uint32 // the GPC scrambler
	sign  int    // the last sign sent, 1: positive
	bits  []byte // the Jd frame
	pos   int
	jdEnd bool // complete the Jd frame, then Jd'
	// JdFrames counts the Jd frames sent.
	JdFrames int
	// Dil is the DIL that Ja asked for.
	Dil          V90DilDesc
	dilSeg, dilK int
	dilEnd       bool
	DilRounds    int
	// Next tells, after Jd' or the DIL, that the next segment can
	// start.
	Next bool
	// Trn1dLen is the length of TRN1d in symbols; Jd follows.
	Trn1dLen int
	// V92 is the PCM upstream of V.92: EndJd goes to Jp first, and
	// after Jp' comes SCR when there is no DIL.
	V92    bool
	jp     bool  // Jp frames go out
	JpFrac int32 // Jp: the extension of Su, 1/65536 symbol
	RdReq  bool  // Rd at the next data frame
	RfReq  bool  // Rf at the next data frame
	SilReq bool  // silence after the last frame of the encoder
	rdCode [6]int
	riEnd  bool
	// Enc is the encoder of phase 4 and the data mode.
	Enc V90Encoder
	// GetFrame gives the next data frame of D bits for the encoder. It
	// returns true for a frame with no look-ahead past it.
	GetFrame func(t *V90Tx, bits []byte) bool
	out      [6]int16
	opos     int
	// V.92 short phase 1.
	UQTS   int
	anspcm [301]int16 // one period of ANSpcm, linear
	// FClock is the symbol clock of the line (the count of symbols
	// that the caller sent), nil for no QTS. From its value at the
	// start of QTS (fbase) on, the data frame interval is
	// (*FClock - fbase) % 6.
	FClock *int
	fbase  int
	fbits  [48]byte // the bits of the data frame that goes in
}

// makeJd sets the Jd frame (Table 13/V.90): all the rates from 28000 to
// 56000 bit/s, CP, E and SCR on 4 points, look-ahead up to 1.
func (t *V90Tx) makeJd() {
	b := t.bits[:0]
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 0xFFFF, 16) // 28000 to 48000
	b = putBits(b, 0, 1)
	b = putBits(b, 0x7F, 6) // 49333 to 56000
	b = putBits(b, 0, 6)
	b = putBits(b, 0, 1) // 4 points in training
	b = putBits(b, 0, 1) // and in renegotiation
	b = putBits(b, 1, 2) // look-ahead
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	t.bits = putBits(b, 0, 4)
}

// makeJp sets the Jp frame (Table 22/V.92): the extension of Su, TRN2u
// on 4 points.
func (t *V90Tx) makeJp() {
	b := t.bits[:0]
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(t.JpFrac)&0xFFFF, 16)
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 12)
	b = putBits(b, 1, 1) // Jp
	b = putBits(b, 0, 1) // 4 points in training
	b = putBits(b, 0, 1) // and in renegotiation
	b = putBits(b, 0, 2)
	b = appendFrameCRC(b)
	t.bits = putBits(b, 0, 4)
}

// JdBits returns the bits of the last Jd or Jp frame.
func (t *V90Tx) JdBits() []byte { return t.bits }

// ANSpcmInit sets ANSpcm (8.3.1/V.92): the 301 symbols of a 2100 Hz
// tone at a level of Table 6/V.92, quantized by G.711.
//
//   - level: 0 to 3, -9.5 to -18 dBm0.
func (t *V90Tx) ANSpcmInit(level int) {
	sclU := [4]float64{1334, 1000, 708, 500}
	sclA := [4]float64{667, 500, 354, 250}
	scl, mul := sclU[level&3], int32(4)
	if t.Law == g711.ALaw {
		scl, mul = sclA[level&3], 8
	}
	for k := range t.anspcm {
		x := scl*math.Sqrt(2)*math.Cos(2*math.Pi*float64(k)*79/301+0.25*math.Pi/301) + 0.5
		// v has 13 bits for A-law, 14 for mu-law.
		v := int32(math.Floor(x))
		t.anspcm[k] = g711.DecodeOctet(t.Law, g711.EncodeSM(t.Law, mul*v))
	}
}

// Init sets the transmitter, silent.
//
//   - law: the G.711 law.
//   - uinfo: the Ucode of TRN1d, Jd and Ri.
func (t *V90Tx) Init(law g711.Law, uinfo int) {
	bits := t.bits[:0]
	*t = V90Tx{Law: law, uinfo: uinfo, sign: 1, bits: bits}
	for i := range t.Lin {
		t.Lin[i] = V90UcodeLinear(law, i)
	}
}

// SetClock sets the symbol clock of the line and the start of QTS on it
// (nil: no QTS, no alignment of Sd).
func (t *V90Tx) SetClock(clock *int, base int) { t.FClock, t.fbase = clock, base }

// Clock returns the symbol clock of the line and the start of QTS on it.
func (t *V90Tx) Clock() (*int, int) { return t.FClock, t.fbase }

// Segment starts the next segment from its first symbol: Sd starts the
// count of the data frame interval again, TRN1d the scrambler, Jd
// builds its frame, the encoder takes a new data frame first.
func (t *V90Tx) Segment(seg V90Seg) {
	t.Seg = seg
	t.N = 0
	switch seg {
	case V90Sd:
		t.sym = 0
	case V90Trn1d:
		t.scr = 0
	case V90Jd:
		t.makeJd()
		t.pos = 0
		t.jdEnd = false
		t.JdFrames = 0
		t.jp = false
	case V90SCR:
		t.dilEnd = false
	case V90Jdp:
		t.pos = 0
	case V90Ri:
		t.riEnd = false
	case V90Enc:
		t.opos = 6
	case V90Dil:
		t.dilSeg, t.dilK = 0, 0
		t.dilEnd = false
		t.DilRounds = 0
	case V90QTS:
		if t.FClock != nil {
			t.fbase = *t.FClock
		}
	}
}

// EndJd ends Jd with the current frame (V.92: Jp follows first).
func (t *V90Tx) EndJd() { t.jdEnd = true }

// EndDil ends the DIL (or SCR) with its current segment (data frame).
func (t *V90Tx) EndDil() { t.dilEnd = true }

// EndRi ends Ri with the current data frame. Ri-bar follows.
func (t *V90Tx) EndRi() { t.riEnd = true }

// Symbol returns the symbols since Sd: the data frame interval is
// Symbol() % 6.
func (t *V90Tx) Symbol() int { return t.sym }

// StartRt starts Rt (9.6.1.2.6/V.90): Rd on the largest code of each
// interval of the training constellations. Call it on a data frame
// boundary; the encoder starts again after Rt-bar.
func (t *V90Tx) StartRt() {
	for k := range 6 {
		t.rdCode[k] = int(t.Enc.Ucode[k][0])
	}
	t.Segment(V90Rd)
}

// signed returns v with the sign pos (true: positive).
func signed(v int16, pos bool) int16 {
	if pos {
		return v
	}
	return -v
}

// diffBit scrambles a bit and codes it into the sign of UINFO.
func (t *V90Tx) diffBit(bit int) int16 {
	t.sign ^= dsp.Scramble(&t.scr, dsp.ScrGPC, bit)
	return signed(t.Lin[t.uinfo], t.sign != 0)
}

// scrOne sends a scrambled one in the sign of UINFO (TRN1d, SCR).
func (t *V90Tx) scrOne() int16 {
	t.sign = dsp.Scramble(&t.scr, dsp.ScrGPC, 1)
	return signed(t.Lin[t.uinfo], t.sign != 0)
}

// dilSample returns the next sample of the DIL (8.4.1/V.90): the Ucode
// of the segment or its reference by TP, the sign by SP. The segments
// repeat until EndDil, then silence.
func (t *V90Tx) dilSample() int16 {
	d := &t.Dil
	u := int(d.Ucode[t.dilSeg])
	c := u >> 4
	n := (d.H[c] + 1) * 6
	k := t.dilK
	x := t.Lin[d.Ref[c]]
	if d.TP[k%d.LTP] != 0 {
		x = t.Lin[u]
	}
	x = signed(x, d.SP[k%d.LSP] != 0)
	if t.dilK++; t.dilK >= n {
		t.dilK = 0
		if t.dilSeg++; t.dilSeg >= d.N {
			t.dilSeg = 0
			t.DilRounds++
		}
		if t.dilEnd {
			t.Seg = V90Silence
			t.Next = true
		}
	}
	return x
}

// sdSign returns the sign of symbol k of Sd and QTS (+ 0 + - 0 -): the
// sign, and whether the symbol is the large one (not the zero).
func sdSign(k int) (s int16, big bool) {
	sd := [6]int16{1, 0, 1, -1, 0, -1}
	if sd[k] != 0 {
		return sd[k], true
	}
	if k < 3 {
		return 1, false
	}
	return -1, false
}

// reversal returns the sample of a + + + - - - (or for Rf + + - -)
// segment and its bar, and goes on to the bar after n symbols, then
// to the encoder after 24 symbols of the bar.
//
//   - code: the Ucode of the interval.
//   - pos: the sign of the segment (not the bar).
//   - bar: the bar segment.
//   - n: the symbols of the segment.
func (t *V90Tx) reversal(code int, pos bool, bar V90Seg, n int) int16 {
	if t.Seg == bar {
		pos = !pos
	}
	x := signed(t.Lin[code], pos)
	if t.Seg != bar && t.N+1 == n {
		t.Segment(bar)
		t.N--
	} else if t.Seg == bar && t.N+1 == 24 {
		t.Segment(V90Enc)
		t.N--
	}
	return x
}

// Sample returns the next PCM sample (linear, 16-bit scale) of the
// current segment. It goes on to the next segment at the end of each,
// and from the encoder to Rd, Rf or silence when asked to.
func (t *V90Tx) Sample() int16 {
	var x int16
	w, z := t.Lin[(16+t.uinfo)&127], t.Lin[0]

	switch t.Seg {
	case V90Silence:
	case V90QTS, V90QTSBar:
		// As Sd, with V of Ucode UQTS: QTS 128 times, QTS-bar 8.
		s, big := sdSign(t.N % 6)
		x = z
		if big {
			x = t.Lin[t.UQTS&127]
		}
		if t.Seg != V90QTS {
			s = -s
		}
		x *= s
		switch {
		case t.Seg == V90QTS && t.N+1 == 768:
			t.Segment(V90QTSBar)
		case t.Seg == V90QTSBar && t.N+1 == 48:
			t.Segment(V90ANSpcm)
		default:
			t.N++
		}
		return x
	case V90ANSpcm:
		// A phase reversal every 3612 symbols.
		x = signed(t.anspcm[t.N%301], (t.N/3612)&1 == 0)
	case V90Sd, V90SdBar:
		// After QTS: Sd starts in data frame interval 0.
		if t.Seg == V90Sd && t.N == 0 && t.FClock != nil && (*t.FClock-t.fbase)%6 != 0 {
			return 0
		}
		s, big := sdSign(t.sym % 6)
		x = z
		if big {
			x = w
		}
		if t.Seg != V90Sd {
			s = -s
		}
		x *= s
		switch {
		case t.Seg == V90Sd && t.N+1 == 384:
			t.Segment(V90SdBar)
		case t.Seg == V90SdBar && t.N+1 == 48:
			t.Segment(V90Trn1d)
		default:
			t.N++
		}
		t.sym++
		return x
	case V90Trn1d:
		x = t.scrOne()
		if t.Trn1dLen != 0 && t.N+1 >= t.Trn1dLen && (t.sym+1)%6 == 0 {
			t.Segment(V90Jd)
			t.N--
		}
	case V90Jd:
		x = t.diffBit(int(t.bits[t.pos]))
		if t.pos++; t.pos == len(t.bits) {
			t.pos = 0
			t.JdFrames++
			switch {
			case t.jdEnd && t.V92 && !t.jp:
				// V.92: Jp until the next EndJd.
				t.makeJp()
				t.jp = true
				t.jdEnd = false
			case t.jdEnd:
				t.Segment(V90Jdp)
				t.N--
			}
		}
	case V90Jdp:
		x = t.diffBit(0)
		if t.pos++; t.pos == 12 {
			switch {
			case t.Dil.N != 0:
				t.Segment(V90Dil)
			case t.V92:
				t.Segment(V90SCR)
			default:
				t.Seg = V90Silence
				t.Next = true
			}
			t.N--
		}
	case V90Dil:
		x = t.dilSample()
	case V90SCR:
		// UINFO with the signs of scrambled ones, in whole data
		// frames.
		x = t.scrOne()
		if t.dilEnd && (t.sym+1)%6 == 0 {
			t.Seg = V90Silence
			t.Next = true
		}
	case V90Ri, V90RiBar:
		// + + + - - - of UINFO, Ri-bar the opposite.
		k := t.sym % 6
		x = signed(t.Lin[t.uinfo], (k < 3) != (t.Seg == V90RiBar))
		if t.Seg == V90Ri && t.riEnd && k == 5 {
			t.Segment(V90RiBar)
			t.N--
		} else if t.Seg == V90RiBar && t.N+1 == 24 {
			t.Segment(V90Enc)
			t.N--
		}
	case V90Rd, V90RdBar:
		// + + + - - - of the largest code of each interval (Rd: of
		// the data mode constellations, Rt: of the training ones),
		// the bar the opposite.
		k := t.sym % 6
		x = t.reversal(t.rdCode[k], k < 3, V90RdBar, 384)
	case V90Rf, V90RfBar:
		// + + - - of the largest data mode code of each interval,
		// the bar the opposite (8.8.4/V.92).
		k := t.sym % 6
		x = t.reversal(t.rdCode[k], t.N&3 < 2, V90RfBar, 384)
	case V90Enc:
		x = t.encSample()
	}
	t.N++
	t.sym++
	return x
}

// encSample returns the next sample of the encoder segment. On the
// boundary of a data frame, it starts Rf or Rd when asked to (the
// encoder starts again after them), or silence after the last frame.
func (t *V90Tx) encSample() int16 {
	if t.opos >= 6 && (t.RfReq || t.RdReq) {
		for k := range 6 {
			t.rdCode[k] = int(t.Enc.Ucode[k][0])
		}
		k := t.sym % 6
		if t.RfReq {
			// Rf (the fast parameter exchange of V.92). SUVd follows
			// Rf-bar at once: no data frames from before (GetFrame
			// starts the encoder again).
			t.RfReq = false
			t.Enc.Drop()
			t.Segment(V90Rf)
			return t.Lin[t.rdCode[k]]
		}
		// Rd (the rate renegotiation of V.92).
		t.RdReq = false
		t.Segment(V90Rd)
		return signed(t.Lin[t.rdCode[k]], k < 3)
	}
	if t.opos >= 6 && t.SilReq {
		if !t.Enc.Pop(&t.out) {
			// Silence, once the last frame (with no look-ahead past
			// it) is out.
			t.SilReq = false
			t.Segment(V90Silence)
			return 0
		}
		t.opos = 0
	}
	if t.opos >= 6 {
		// Frames go in before the decisions of the shaper. (The bits
		// are a field: a local array would escape to GetFrame.)
		bits := t.fbits[:]
		for !t.Enc.Pop(&t.out) {
			last := t.GetFrame(t, bits[:t.Enc.D()])
			t.Enc.Push(bits, last)
		}
		t.opos = 0
	}
	x := t.out[t.opos]
	t.opos++
	return x
}
