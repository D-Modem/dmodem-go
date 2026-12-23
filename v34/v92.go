// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import "math"

// The sequences of V.92's PCM upstream (V.92 clauses 8 and 9), as
// dsp/v92.cpp of the C++ modem: INFO1a's PCM upstream fields, the
// digital modem's CPd and SUVd, and the analogue modem's Ja, CPt, CPu,
// CPus and SUVu. All are MP style frames (see mp.go).

// V92DrnMax is the fastest upstream rate that the digital modem designs
// for: drn 14, 41333 bit/s, K = 62 bits a data frame. (The modulus
// encoder of other modems fails from K = 64 on.)
const V92DrnMax = 14

// V92PMax is the most taps of a precoder or prefilter section: 128,
// the smallest Lmax that an INFO1a can give.
const V92PMax = 128

// V92LcMax is the most positive points of a CPd constellation.
const V92LcMax = 128

// V92Info1a has INFO1a's fields when the analogue modem asks for PCM
// upstream (Table 18/V.92).
type V92Info1a struct {
	Sections   int // 0: p1 and z2 alone, 1 adds z1, 2 adds p2
	Ltot, Lmax int // the most coefficients: in all, and per section
	MD         int // MD, in units of 276 symbols
	UInfo      int // the Ucode of the 2 point training
}

// Parse sets the fields from the bits b of INFO1a (one bit a byte).
func (ia *V92Info1a) Parse(b []byte) {
	ia.Sections = Field(b, 12, 2)
	ia.Ltot = 192 + 64*Field(b, 14, 2)
	ia.Lmax = 128 + 64*Field(b, 16, 2)
	ia.MD = Field(b, 18, 7)
	ia.UInfo = Field(b, 25, 7)
}

// fillTo appends zeros to b up to a multiple of fill bits (none for
// fill 0).
func fillTo(b []byte, fill int) []byte {
	for fill > 0 && len(b)%fill != 0 {
		b = append(b, 0)
	}
	return b
}

// V92Cpd is CPd (Table 30/V.92): the data mode parameters of the
// analogue modem's PCM upstream, which the digital modem sends.
type V92Cpd struct {
	Drn     int // (Drn + 17) * 8000 / 6 bit/s
	Ack     int
	Trellis int     // 0: 16 states, 1: 32, 2: 64
	G       float64 // the gain after the prefilter
	// Len has LZ1, LP1, LZ2 and LP2; Coef their coefficients: z1 and
	// z2 in Q0.15, p1 and p2 in Q1.14.
	Len  [4]int
	Coef [4][V92PMax]int16
	M    [12]int // the modulus of each data frame interval
	NCon int
	Con  [6]int // the constellation of intervals i and i + 6
	Lc   [6]int // the positive points of each constellation
	// Pts has the linear values of the points, smallest first.
	Pts       [6][V92LcMax]int32
	E2uExtend int // bit 29: E2u a symbol longer
}

// Build returns the bits of CPd (one bit a byte), filled with zeros to
// whole frames of fill bits: all three parts, G as 4 G in Q0.16.
//
//   - fill: the frame length in bits (0: no fill).
func (c *V92Cpd) Build(fill int) []byte {
	g4 := min(max(int32(math.RoundToEven(4*c.G*65536)), 1), 65535)
	b := make([]byte, 0, 512)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 1) // CPd
	b = putBits(b, 7, 3) // all three parts
	b = putBits(b, uint32(c.Drn), 5)
	b = putBits(b, uint32(c.Trellis), 2)
	b = putBits(b, 0, 1) // E2u not extended
	b = putBits(b, 0, 3)
	b = putBits(b, uint32(c.Ack), 1)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(g4), 16)
	// the modulus encoder
	for i := 0; i < 12; i += 2 {
		b = putBits(b, 0, 1)
		b = putBits(b, uint32(c.M[i]), 8)
		b = putBits(b, uint32(c.M[i+1]), 8)
	}
	// the precoder and the prefilter
	for i := range 4 {
		b = putBits(b, 0, 1)
		b = putBits(b, uint32(c.Len[i]), 9)
		b = putBits(b, 0, 7)
	}
	for i := range 4 {
		for j := 0; j < c.Len[i]; j++ {
			b = putBits(b, 0, 1)
			b = putBits(b, uint32(uint16(c.Coef[i][j])), 16)
		}
	}
	// the constellations
	b = putBits(b, 0, 1)
	for i := range 4 {
		b = putBits(b, uint32(c.Con[i]), 4)
	}
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(c.Con[4]), 4)
	b = putBits(b, uint32(c.Con[5]), 4)
	b = putBits(b, 0, 8)
	lc := func(i int) uint32 {
		if i < c.NCon {
			return uint32(c.Lc[i])
		}
		return 0
	}
	for i := 0; i < 6; i += 2 {
		b = putBits(b, 0, 1)
		b = putBits(b, lc(i), 8)
		b = putBits(b, lc(i+1), 8)
	}
	for i := 0; i < c.NCon; i++ {
		for j := 0; j < c.Lc[i]; j++ {
			b = putBits(b, 0, 1)
			b = putBits(b, uint32(c.Pts[i][j]), 16)
		}
	}
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	b = putBits(b, 0, 1)
	return fillTo(b, fill)
}

// Parse sets the CPd from its bits b (V92CpdLength of them, from the
// frame sync on): the analogue modem's side. It returns false for a bad
// CRC or for more taps or points than V92Cpd keeps.
func (c *V92Cpd) Parse(b []byte) bool {
	nb := len(b)
	if nb < 68 || !frameCRCOK(b, nb-16) || b[18] != 0 {
		return false
	}
	*c = V92Cpd{
		Drn: Field(b, 22, 5), Trellis: Field(b, 27, 2),
		E2uExtend: int(b[29]), Ack: int(b[33]),
		G: float64(Field(b, 35, 16)) / 65536 / 4,
	}
	p := 51
	for i := range c.M {
		c.M[i] = 1
	}
	if b[19] != 0 {
		for i := range 12 {
			c.M[i] = Field(b, p+1+17*(i/2)+8*(i%2), 8)
		}
		p += 102
	}
	if b[20] != 0 {
		for i := range 4 {
			if c.Len[i] = Field(b, p+1+17*i, 9); c.Len[i] > V92PMax {
				return false
			}
		}
		p += 68
		for i := range 4 {
			for j := 0; j < c.Len[i]; j, p = j+1, p+17 {
				c.Coef[i][j] = int16(uint16(Field(b, p+1, 16)))
			}
		}
	}
	if b[21] != 0 {
		for i := range 4 {
			c.Con[i] = Field(b, p+1+4*i, 4)
		}
		c.Con[4] = Field(b, p+18, 4)
		c.Con[5] = Field(b, p+22, 4)
		for i := range 6 {
			if c.Lc[i] = Field(b, p+34+17*(i/2)+1+8*(i%2), 8); c.Lc[i] > V92LcMax {
				return false
			}
			if c.Lc[i] != 0 {
				c.NCon = i + 1
			}
		}
		p += 85
		for i := 0; i < c.NCon; i++ {
			for j := 0; j < c.Lc[i]; j, p = j+1, p+17 {
				c.Pts[i][j] = int32(Field(b, p+1, 16))
			}
		}
		for i := range 6 {
			if c.Con[i] >= c.NCon {
				return false
			}
		}
	}
	return true
}

// V92CpdLength returns the length of a CPd up to the end of its CRC
// from its first bits b (the lengths of its parts are in them). It
// returns 0 while more bits are needed.
func V92CpdLength(b []byte) int {
	n := len(b)
	if n < 22 {
		return 0
	}
	p := 51
	if b[19] != 0 {
		p += 102
	}
	if b[20] != 0 {
		if n < p+68 {
			return 0
		}
		l := 0
		for i := range 4 {
			l += Field(b, p+1+17*i, 9)
		}
		p += 68 + 17*l
	}
	if b[21] != 0 {
		if n < p+85 {
			return 0
		}
		l := 0
		for i := range 6 {
			l += Field(b, p+34+17*(i/2)+1+8*(i%2), 8)
		}
		p += 85 + 17*l
	}
	return p + 17
}

// V92SuvdBuild returns SUVd (Table 31/V.92): no silent period asked
// for, ack in bit 33, filled to whole frames of fill bits.
func V92SuvdBuild(ack, fill int) []byte {
	b := make([]byte, 0, 72)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 1, 1) // SUVd
	b = putBits(b, 0, 13)
	b = putBits(b, 0, 1) // no silent period
	b = putBits(b, uint32(ack), 1)
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	b = putBits(b, 0, 1)
	return fillTo(b, fill)
}

// v92DilUcodes returns where the Ucodes of a V.92 Ja end: its rate mask
// follows them.
func v92DilUcodes(b []byte) int {
	_, beta := dilBeta(b)
	return 188 + beta + (Field(b, 18, 8)+1)/2*17
}

// V92DilLength returns the length of the analogue modem's Ja (Table
// 20/V.92: V.90's DIL descriptor with its rate mask before the CRC) up
// to the end of its CRC, from its first 50 bits. It returns -1 before
// they are in.
func V92DilLength(b []byte) int {
	if len(b) < 50 {
		return -1
	}
	return v92DilUcodes(b) + 50
}

// V92DilUpMask returns the rate mask of a V.92 Ja: bit 0 is 24000
// bit/s.
func V92DilUpMask(b []byte) uint32 {
	o := v92DilUcodes(b)
	return uint32(Field(b, o, 16)) | uint32(Field(b, o+17, 3))<<16
}

// V92CpParse sets c from a CPt or CPu of V.92 (Table 23/V.92): V.90's
// CP with a two bit type at bit 19 (c.CP is 1 for CPu) and drn from bit
// 21. It returns ErrCRC on a bad CRC.
func V92CpParse(c *V90Cp, b []byte) error {
	if !frameCRCOK(b, len(b)-16) {
		return ErrCRC
	}
	*c = V90Cp{
		Drn: Field(b, 21, 5), SR: Field(b, 31, 2), Ack: int(b[33]),
		Alaw: int(b[35]), LD: Field(b, 49, 2),
		A1: int(int8(Field(b, 69, 8))), A2: int(int8(Field(b, 77, 8))),
		B1: int(int8(Field(b, 86, 8))), B2: int(int8(Field(b, 94, 8))),
	}
	if Field(b, 19, 2) == 1 {
		c.CP = 1
	}
	for i, at := range cpConBit {
		c.Con[i] = Field(b, at, 4)
		c.NCon = max(c.NCon, c.Con[i]+1)
	}
	for j := 0; j < c.NCon && j < 6; j++ {
		for k := range 8 {
			for i := range 16 {
				c.Mask[j][16*k+i] = b[136+136*j+17*k+1+i]
			}
		}
	}
	return nil
}

// V92DilBuild returns the analogue modem's Ja (Table 20/V.92): d's DIL
// descriptor up to its Ucodes, then upMask (the PCM upstream rates, bit
// 0 for 24000 bit/s) in two fields, the CRC, filled to a multiple of 12
// bits.
func V92DilBuild(d *V90DilDesc, upMask uint32) []byte {
	b := d.Build()
	b = b[:v92DilUcodes(b)]
	b = putBits(b, upMask&0xFFFF, 16)
	b = putBits(b, 0, 1)
	b = putBits(b, (upMask>>16)&7, 16)
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	b = putBits(b, 0, 1)
	return fillTo(b, 12)
}

// v92CpBuild returns CPt or CPu (type 0 or 1) in Table 23's form,
// filled to a multiple of fill bits.
func v92CpBuild(cp *V90Cp, typ, fill int) []byte {
	sbit := [6]bool{false, false, false, false, true, true}
	b := make([]byte, 0, 289+136*6)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 1) // 18: CP
	b = putBits(b, uint32(typ), 2)
	b = putBits(b, uint32(cp.Drn), 5)
	b = putBits(b, 0, 5)
	b = putBits(b, uint32(cp.SR), 2)
	b = putBits(b, uint32(cp.Ack), 1)
	b = putBits(b, 0, 1) // 34
	b = putBits(b, uint32(cp.Alaw), 1)
	b = putBits(b, 0, 13)
	b = putBits(b, uint32(cp.LD), 2)
	b = putBits(b, 0, 1)     // 51
	b = putBits(b, 8192, 16) // the rms ratio of TRN1d, 1
	b = putBits(b, 0, 1)     // 68
	b = putBits(b, uint32(cp.A1&0xFF), 8)
	b = putBits(b, uint32(cp.A2&0xFF), 8)
	b = putBits(b, 0, 1) // 85
	b = putBits(b, uint32(cp.B1&0xFF), 8)
	b = putBits(b, uint32(cp.B2&0xFF), 8)
	for i := range 6 {
		// a start bit at 102 and at 119
		if i == 0 || (sbit[i] && !sbit[i-1]) {
			b = append(b, 0)
		}
		b = putBits(b, uint32(cp.Con[i]), 4)
	}
	b = putBits(b, 0, 1) // 128: no codec ones
	b = putBits(b, 0, 7)
	for j := 0; j < cp.NCon; j++ {
		for c := range 8 {
			b = append(b, 0)
			for i := range 16 {
				b = append(b, b2u8(cp.Mask[j][16*c+i] != 0))
			}
		}
	}
	b = append(b, 0)
	b = appendFrameCRC(b)
	b = append(b, 0)
	return fillTo(b, fill)
}

// b2u8 returns 1 for true, else 0.
func b2u8(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// V92CptBuild returns the analogue modem's CPt (Table 23/V.92, type 0),
// filled to a multiple of 12 bits.
func V92CptBuild(cp *V90Cp) []byte { return v92CpBuild(cp, 0, 12) }

// V92CpuBuild returns the analogue modem's CPu (type 1: cp.Drn for
// (Drn + 20) * 8000 / 6 bit/s), filled to a multiple of fill bits.
func V92CpuBuild(cp *V90Cp, fill int) []byte { return v92CpBuild(cp, 1, fill) }

// V92SuvuBuild returns the analogue modem's SUVu (Table 27/V.92): no
// wait for CPu, no level measured, no silent period; filled to a
// multiple of fill bits.
func V92SuvuBuild(ack, fill int) []byte {
	b := make([]byte, 0, 72)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 1, 1) // SUVu
	b = putBits(b, 0, 7)
	b = putBits(b, 0, 1)  // no wait for CPu
	b = putBits(b, 16, 5) // no level measured
	b = putBits(b, 0, 1)  // no silent period
	b = putBits(b, uint32(ack), 1)
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	b = putBits(b, 0, 1)
	return fillTo(b, fill)
}

// V92CpusBuild returns the analogue modem's CPus (Table 24/V.92): the
// digital modem's rate drn and parameters as they are.
func V92CpusBuild(drn, ack, fill int) []byte {
	b := make([]byte, 0, 72)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 1) // CP
	b = putBits(b, 2, 2) // CPus
	b = putBits(b, uint32(drn), 5)
	b = putBits(b, 0, 7)
	b = putBits(b, uint32(ack), 1)
	b = putBits(b, 0, 1)
	b = appendFrameCRC(b)
	b = putBits(b, 0, 1)
	return fillTo(b, fill)
}
