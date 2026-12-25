// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package voice has the sample formats of AT+VSM (V.253 10.2.8): what
// the samples of the voice engine to and from the DTE are. It is a port
// of dsp/voice_codec.h of the C++ modem.
//
// The numbers 0 to 127 are those of Table 17/V.253. 128 to 132 are the
// numbers of the formats of Conexant's modems, so that software for
// those finds them where it looks. 133 is the ADPCM of USRobotics
// (G.726 at 32 kbit/s), 134 to 136 the ADPCM of ZyXEL with 2, 3 and 4
// bits a sample. There is no silence compression and there are no
// timing marks.
package voice

import "github.com/D-Modem/dmodem-go/g711"

// Coding is how the samples are coded.
type Coding uint8

// The codings.
const (
	Signed8   Coding = iota // 8 bits, two's complement
	Unsigned8               // 8 bits, offset by 128
	ULaw                    // G.711 mu-law
	ALaw                    // G.711 A-law
	Linear16                // 16 bits signed, the low octet first
	IMAADPCM                // IMA/DVI ADPCM, 4 bits, the first sample in the low nibble
	G726                    // G.726 at 32 kbit/s, packed as IMAADPCM
	Zyxel2                  // ZyXEL's ADPCM, 2 bits, the first code in the high bits
	Zyxel3                  // 3 bits
	Zyxel4                  // 4 bits
)

// Format is a format of +VSM=?.
type Format struct {
	CML    int    // the number of +VSM
	Label  string // the label of V.253
	Coding Coding
	Bits   int   // bits a sample
	Rates  []int // the sample rates that it runs at
}

// rates are the sample rates of the formats.
var (
	ratesLinear = []int{7200, 8000, 11025}
	rates8000   = []int{8000}
	ratesZyxel  = []int{9600, 8000, 7200}
)

// Formats are the formats in the order of +VSM=?.
var Formats = []Format{
	{0, "SIGNED PCM", Signed8, 8, ratesLinear},
	{1, "UNSIGNED PCM", Unsigned8, 8, ratesLinear},
	{4, "G.711U", ULaw, 8, rates8000},
	{5, "G.711A", ALaw, 8, rates8000},
	{128, "8-BIT LINEAR/D-Modem", Unsigned8, 8, ratesLinear},
	{129, "16-BIT LINEAR/D-Modem", Linear16, 16, ratesLinear},
	{130, "8-BIT ALAW/D-Modem", ALaw, 8, rates8000},
	{131, "8-BIT ULAW/D-Modem", ULaw, 8, rates8000},
	{132, "IMA ADPCM/D-Modem", IMAADPCM, 4, ratesLinear},
	{133, "G.726 ADPCM/D-Modem", G726, 4, rates8000},
	{134, "ZYXEL ADPCM 2/D-Modem", Zyxel2, 2, ratesZyxel},
	{135, "ZYXEL ADPCM 3/D-Modem", Zyxel3, 3, ratesZyxel},
	{136, "ZYXEL ADPCM 4/D-Modem", Zyxel4, 4, ratesZyxel},
}

// FormatOf returns the format numbered cml, nil for none.
func FormatOf(cml int) *Format {
	for i := range Formats {
		if Formats[i].CML == cml {
			return &Formats[i]
		}
	}
	return nil
}

// RunsAt tells whether the format numbered cml runs at rate samples/s.
func RunsAt(cml, rate int) bool {
	f := FormatOf(cml)
	if f == nil {
		return false
	}
	for _, r := range f.Rates {
		if r == rate {
			return true
		}
	}
	return false
}

// sat16 returns v limited to 16 bits.
func sat16(v int32) int16 { return int16(max(-32768, min(32767, v))) }

// imaSteps are the step sizes of IMA ADPCM.
var imaSteps = [89]int32{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37,
	41, 45, 50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173,
	190, 209, 230, 253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658,
	724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894,
	6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899, 15289,
	16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

// imaAdjust is the change of the step index for each magnitude.
var imaAdjust = [8]int32{-1, -1, -1, -1, 2, 4, 6, 8}

// ima is the state of one direction of IMA/DVI ADPCM.
type ima struct {
	pred, index int32
}

// decode returns the sample of code and moves the state on.
func (s *ima) decode(code byte) int16 {
	st := imaSteps[s.index]
	diff := st >> 3
	if code&4 != 0 {
		diff += st
	}
	if code&2 != 0 {
		diff += st >> 1
	}
	if code&1 != 0 {
		diff += st >> 2
	}
	if code&8 != 0 {
		diff = -diff
	}
	s.pred = int32(sat16(s.pred + diff))
	s.index = max(0, min(88, s.index+imaAdjust[code&7]))
	return int16(s.pred)
}

// encode returns the code of x and moves the state on as the decoder
// will.
func (s *ima) encode(x int16) byte {
	st, d := imaSteps[s.index], int32(x)-s.pred
	var code byte
	if d < 0 {
		code, d = 8, -d
	}
	for bit := byte(4); bit != 0; bit >>= 1 {
		if d >= st {
			code |= bit
			d -= st
		}
		st >>= 1
	}
	s.decode(code)
	return code
}

// zyxelFactors are the factors that the step takes for each magnitude:
// the tables of the firmware (the 3 bit one in the voice overlay of the
// U-1496S at A6A2C, the 4 bit one in that of the Elite 2864I at
// 140EC4).
var zyxelFactors = [3][8]int32{
	{0x3800, 0x5600},
	{0x399A, 0x3A9F, 0x4D14, 0x6607},
	{0x3556, 0x3556, 0x399A, 0x3A9F, 0x4200, 0x4D14, 0x6607, 0x6607},
}

// zyxel is the state of one direction of ZyXEL's ADPCM of bits (2, 3
// or 4) a code: a sign bit (the top of the code) and a magnitude of
// bits-1 that counts steps of d. The signal a leaks (4093/4096 a
// sample), and d adapts by the factor of the magnitude (Q14) and is 5
// at least. Its signal has 14 bits, ours 16.
type zyxel struct {
	bits int32
	a, d int32
}

// decode returns the sample of code and moves the state on.
func (z *zyxel) decode(code byte) int16 {
	top := int32(1) << (z.bits - 1)
	c := int32(code) & (1<<z.bits - 1)
	// (the 4 bit code 0 resets the step)
	if z.bits == 4 && c == 0 {
		z.d = 4
	}
	m := c & (top - 1)
	z.a = (z.a*4093 + 2048) >> 12
	v := (m<<1 + 1) * z.d
	if c&top != 0 {
		v = -v
	}
	z.a += v >> 1 // (rounded down)
	if z.d&1 != 0 {
		z.a++
	}
	z.d = max(5, (z.d*zyxelFactors[z.bits-2][m]+0x2000)>>14)
	return sat16(z.a * 4)
}

// encode returns the code of x and moves the state on as the decoder
// will.
func (z *zyxel) encode(x int16) byte {
	top := int32(1) << (z.bits - 1)
	delta := int32(x>>2) - z.a
	var code int32
	if delta < 0 {
		code, delta = top, -delta
	}
	for n := top - 1; n > 0 && delta > z.d; n-- {
		delta -= z.d
		code++
	}
	// (never the 4 bit code 0, the reset of the decoder: a 0 of the
	// other sign)
	if z.bits == 4 && code == 0 {
		code = 8
	}
	z.decode(byte(code))
	return byte(code)
}

// MaxSamples is the most samples that Codec.Decode gives for an octet.
const MaxSamples = 4

// Codec is the coder of one direction in a format: samples to octets
// (Encode) or octets to samples (Decode).
type Codec struct {
	coding Coding
	ima    ima
	g726   g726
	zyxel  zyxel
	// the bits of ZyXEL's codes that wait for an octet (the first in
	// the most significant of nbits)
	acc   uint32
	nbits int32
	// the octet that waits for its other half: the low octet of a
	// 16-bit sample, a first ADPCM nibble
	held    byte
	holding bool
}

// NewCodec returns a coder of c, its state from the start.
func NewCodec(c Coding) *Codec {
	k := &Codec{}
	k.Reset(c)
	return k
}

// Reset makes the coder one of c, its state from the start.
func (k *Codec) Reset(c Coding) {
	bits := int32(4)
	switch c {
	case Zyxel2:
		bits = 2
	case Zyxel3:
		bits = 3
	}
	*k = Codec{coding: c, g726: newG726(), zyxel: zyxel{bits: bits, d: 5}}
}

// pair packs two 4-bit codes into an octet, the first in the low
// nibble. It returns the octets: none for the first code.
func (k *Codec) pair(c byte, b []byte) int {
	if !k.holding {
		k.held, k.holding = c, true
		return 0
	}
	k.holding = false
	b[0] = k.held | c<<4
	return 1
}

// Encode puts the octets of the sample x into b (which has room for 2)
// and returns how many: 0 to 2 (0 for an ADPCM sample that waits for
// more).
func (k *Codec) Encode(x int16, b []byte) int {
	switch k.coding {
	case Signed8:
		b[0] = byte(x >> 8)
	case ULaw:
		b[0] = g711.EncodeOctet(g711.ULaw, x)
	case ALaw:
		b[0] = g711.EncodeOctet(g711.ALaw, x)
	case Linear16:
		b[0], b[1] = byte(x), byte(x>>8)
		return 2
	case IMAADPCM:
		return k.pair(k.ima.encode(x), b)
	case G726:
		return k.pair(k.g726.encode(x), b)
	case Zyxel2, Zyxel3, Zyxel4:
		k.acc = k.acc<<k.zyxel.bits | uint32(k.zyxel.encode(x))
		if k.nbits += k.zyxel.bits; k.nbits < 8 {
			return 0
		}
		k.nbits -= 8
		b[0] = byte(k.acc >> k.nbits)
		k.acc &= 1<<k.nbits - 1
	default:
		b[0] = byte(x>>8) + 128
	}
	return 1
}

// Decode puts the samples of the octet c into x (which has room for
// MaxSamples) and returns how many: 0 to 4 (0 for the low octet of a
// 16-bit sample).
func (k *Codec) Decode(c byte, x []int16) int {
	switch k.coding {
	case Signed8:
		x[0] = int16(int8(c)) * 256
	case ULaw:
		x[0] = g711.DecodeOctet(g711.ULaw, c)
	case ALaw:
		x[0] = g711.DecodeOctet(g711.ALaw, c)
	case Linear16:
		if !k.holding {
			k.held, k.holding = c, true
			return 0
		}
		k.holding = false
		x[0] = int16(uint16(k.held) | uint16(c)<<8)
	case IMAADPCM:
		x[0], x[1] = k.ima.decode(c&0x0f), k.ima.decode(c>>4)
		return 2
	case G726:
		x[0], x[1] = k.g726.decode(c&0x0f), k.g726.decode(c>>4)
		return 2
	case Zyxel2, Zyxel3, Zyxel4:
		n := 0
		k.acc = k.acc<<8 | uint32(c)
		for k.nbits += 8; k.nbits >= k.zyxel.bits; n++ {
			k.nbits -= k.zyxel.bits
			x[n] = k.zyxel.decode(byte(k.acc >> k.nbits))
		}
		k.acc &= 1<<k.nbits - 1
		return n
	default:
		x[0] = (int16(c) - 128) * 256
	}
	return 1
}
