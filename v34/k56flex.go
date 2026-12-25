// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The data mode of K56flex: the encoder of the digital modem (data bits
// to PCM codes) and the decoder of the analogue modem. A port of
// dsp/k56flex.cpp.
//
// The downstream goes in frames of 8 symbols (8 kHz PCM codes). Each
// frame takes R / 1000 data bits (R the rate, 32000 to 56000 bit/s in
// steps of 2000), fewer on lines with robbed bits. The bits are
// scrambled (1 + x^-5 + x^-23, the least significant bit of each octet
// first). Then K of them select 8 rings through the shell mapper of
// V.34, and the rest select a point in each ring and its sign. The sign
// of each r-th symbol carries no data: it opposes the running sum of the
// values sent, which keeps the DC of the spectrum low.
//
// A code here is a byte: bit 7 set for a positive value (as in G.711),
// bits 0 to 6 the mu-law index of the magnitude (0 the smallest).

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

const (
	// K56NRates is the number of rates: 32000 to 56000 bit/s.
	K56NRates = 13
	// K56MaxBits is the most data bits of a frame.
	K56MaxBits = 56
)

// k56Rate has the parameters of the shell mapper and the shaping of a
// rate.
type k56Rate struct {
	K int    // bits through the shell mapper
	r int    // the sign of each r-th symbol is the shaping's
	u int    // u - 1 bits a symbol select in its ring
	M [3]int // rings, for a pad of 0, 3 and 6 dB
}

// K56Value returns the value of a code: mu-law codes in 14-bit units,
// A-law codes in 13-bit units.
//
//   - code: the code.
//   - law: the law.
func K56Value(code byte, law g711.Law) int {
	m := int(code & 0x7f)
	seg := m >> 4
	var v int
	switch {
	case law == g711.ALaw && seg != 0:
		v = (2*(m&15) + 33) << (seg - 1)
	case law == g711.ALaw:
		v = 2*m + 1
	default:
		v = ((2*(m&15) + 33) << seg) - 33
	}
	if code&0x80 != 0 {
		return v
	}
	return -v
}

// K56G711 returns a code as a G.711 octet of the law.
//
//   - code: the code.
//   - law: the law.
func K56G711(code byte, law g711.Law) byte {
	if law == g711.ALaw {
		return code ^ 0x55
	}
	m := code & 0x7f
	if code&0x80 != 0 {
		return 0xff - m
	}
	return 0x7f - m
}

// K56Code returns a G.711 octet of the law as a code.
//
//   - g: the octet.
//   - law: the law.
func K56Code(g byte, law g711.Law) byte {
	if law == g711.ALaw {
		return g ^ 0x55
	}
	if g&0x80 != 0 {
		return 0x80 | (0xff - g)
	}
	return 0x7f - g
}

// K56Line is the line of the codec.
type K56Line struct {
	Rate   int // bit/s
	Pad    int // the digital pad: 0, 1 (3 dB) or 2 (6 dB)
	Law    g711.Law
	Robbed byte // the robbed symbols of the 6-symbol cycle (bit k: symbol k)
}

// k56Codec is what the encoder and the decoder share.
type k56Codec struct {
	K, M, q, r int // q = u - 1
	nrob       int // robbed symbols in 6 (5 robs all 6)
	loss       int // robbed bits a frame
	law        g711.Law
	rate       int
	ring, bios []byte
	rob        [24]byte // robbed, for each symbol of 3 frames
	nrobF      [3]int   // robbed symbols in each of the 3 frames
	// the tables of the shell mapper; 0 past their ends, where the
	// mapper reads
	g2     [64]uint32
	g4, z8 [128]uint32
	f      int // the frame in the cycle of 3 frames
	rc     int // symbols since the last shaping sign
	half   int // r = 16: the frame in a pair
	rds    int // the running sum of the values sent
	scr    uint32
}

// init sets the codec up for the line l. It returns false for a rate or
// a pad that K56flex does not have.
//
//   - l: the line.
func (c *k56Codec) init(l K56Line) bool {
	*c = k56Codec{}
	if l.Rate < 32000 || l.Rate > 56000 || l.Rate%2000 != 0 || l.Pad < 0 || l.Pad > 2 {
		return false
	}
	i := (l.Rate - 32000) / 2000
	p := &k56Rates[i]
	c.rate, c.law = l.Rate, l.Law
	c.K, c.q, c.r, c.M = p.K, p.u-1, p.r, p.M[l.Pad]
	c.ring, c.bios = k56Ring[l.Pad][i], k56Bios[l.Pad][i]
	// robbed bits only above 34000 bit/s; 5 of 6 robs them all
	var rb [6]byte
	if c.rate > 34000 {
		for k := range 6 {
			rb[k] = (l.Robbed >> k) & 1
			c.nrob += int(rb[k])
		}
		if c.nrob == 5 {
			rb = [6]byte{1, 1, 1, 1, 1, 1}
		}
	}
	for k := range 24 {
		c.rob[k] = rb[k%6]
		c.nrobF[k/8] += int(c.rob[k])
	}
	c.loss = k56RbsLoss[c.nrob]
	// the shell mapping tables of 9.3/V.34: g2, g4 and z8, the
	// cumulative g8
	M := c.M
	var g8 [128]uint32
	for i := 0; i < 2*M-1; i++ {
		if i < M {
			c.g2[i] = uint32(i + 1)
		} else {
			c.g2[i] = uint32(2*M - 1 - i)
		}
	}
	for i := 0; i < 4*M-3; i++ {
		for d := 0; d <= i; d++ {
			if i-d < 2*M-1 && d < 2*M-1 {
				c.g4[i] += c.g2[i-d] * c.g2[d]
			}
		}
	}
	for i := 0; i < 8*M-7; i++ {
		for d := 0; d <= i; d++ {
			if i-d < 4*M-3 && d < 4*M-3 {
				g8[i] += c.g4[i-d] * c.g4[d]
			}
		}
	}
	for i := 1; i < 8*M-7; i++ {
		c.z8[i] = c.z8[i-1] + g8[i-1]
	}
	c.f = 2
	return true
}

// nextFrame goes on to the next frame of the cycle of 3 frames (24
// symbols, 4 cycles of robbed bits).
func (c *k56Codec) nextFrame() {
	c.f = (c.f + 1) % 3
}

// frameBits returns the data bits of the next frame.
func (c *k56Codec) frameBits() int {
	n := (c.f + 1) % 3
	if c.nrob == 3 {
		return c.rate/1000 - c.nrobF[n]
	}
	return c.rate/1000 - c.loss
}

// shellBits returns the bits that the shell mapper takes in this frame,
// and adj, the low bits of the shell index that stay 0 (so that its
// range stays the same).
func (c *k56Codec) shellBits() (k, adj int) {
	if c.nrob != 3 {
		adj = c.loss - c.nrobF[c.f]
	}
	k = c.K - adj
	if c.half == 0 && c.r == 16 {
		k--
	}
	return k, adj
}

// shapingNext tells whether the sign of the next symbol is the
// shaping's.
func (c *k56Codec) shapingNext() bool {
	if c.rc++; c.rc < c.r {
		return false
	}
	c.rc = 0
	return true
}

// K56Enc is the encoder of the digital modem.
type K56Enc struct{ k56Codec }

// Init sets the encoder up for the line l. It returns false for a rate
// or a pad that K56flex does not have.
//
//   - l: the line.
func (e *K56Enc) Init(l K56Line) bool { return e.init(l) }

// FrameBits returns the data bits that the next frame takes.
func (e *K56Enc) FrameBits() int { return e.frameBits() }

// k56RingPair returns the ring pair of the sum s and the index idx
// (9.3/V.34).
func k56RingPair(M, s int, idx uint32) (a, b int) {
	if s < M {
		a = int(idx)
		return a, s - a
	}
	b = M - 1 - int(idx)
	return s - b, b
}

// Frame encodes FrameBits data bits into 8 codes.
//
//   - bits: the data bits, one a byte, in time order.
//   - code: gets the codes.
func (e *K56Enc) Frame(bits []byte, code *[8]byte) {
	nb := e.frameBits()
	e.nextFrame()
	var w uint64
	for i := range nb {
		w |= uint64(dsp.Scramble(&e.scr, dsp.ScrGPA, int(bits[i]&1))) << i
	}
	ks, adj := e.shellBits()
	S := uint32(w&(1<<ks-1)) << adj
	U := uint32(w >> ks)
	// the shell mapper (9.3/V.34): the index to 8 rings
	g2, g4 := &e.g2, &e.g4
	A, B, C, D := 0, 0, 0, 0
	for e.z8[A+1] <= S {
		A++
	}
	r1 := S - e.z8[A]
	for t := g4[A] * g4[0]; r1 >= t; t = g4[A-B] * g4[B] {
		r1 -= t
		B++
	}
	r2, r3 := r1%g4[B], r1/g4[B]
	for t := g2[0] * g2[B]; r2 >= t; t = g2[B-C] * g2[C] {
		r2 -= t
		C++
	}
	E := A - B
	for t := g2[0] * g2[E]; r3 >= t; t = g2[E-D] * g2[D] {
		r3 -= t
		D++
	}
	var m [8]int
	m[0], m[1] = k56RingPair(e.M, C, r2%g2[C])
	m[2], m[3] = k56RingPair(e.M, B-C, r2/g2[C])
	m[4], m[5] = k56RingPair(e.M, D, r3%g2[D])
	m[6], m[7] = k56RingPair(e.M, E-D, r3/g2[D])
	// Each symbol: the group of its ring, u - 1 bits in it (the last
	// one 0 on a robbed symbol), and a sign: a data bit, or on each
	// r-th symbol against the running sum.
	q := uint(e.q)
	qm := uint32(1)<<q - 1
	for i := range 8 {
		rb := e.rob[8*e.f+i] != 0
		p := uint32(e.ring[m[i]]) << q
		var pos bool
		if e.shapingNext() {
			pos = e.rds <= 0
			if rb {
				p |= (U << 1) & qm
				U >>= q - 1
			} else {
				p |= U & qm
				U >>= q
			}
		} else {
			pos = U&1 != 0
			if rb {
				p |= U &^ 1 & qm
				U >>= q
			} else {
				p |= (U >> 1) & qm
				U >>= q + 1
			}
		}
		code[i] = e.bios[p]
		if pos {
			code[i] |= 0x80
		}
		e.rds += K56Value(code[i], e.law)
	}
	e.half ^= 1
}

// K56Dec is the decoder of the analogue modem.
type K56Dec struct {
	k56Codec
	inv     [128]byte // magnitude -> point + 1 (0: none)
	invRing [32]byte  // group -> ring
	// Errors counts the codes and the frames that cannot be.
	Errors int
}

// Init sets the decoder up for the line l. It returns false for a rate
// or a pad that K56flex does not have.
//
//   - l: the line.
func (d *K56Dec) Init(l K56Line) bool {
	*d = K56Dec{}
	if !d.init(l) {
		return false
	}
	for p := 0; p < d.M<<d.q; p++ {
		d.inv[d.bios[p]] = byte(p + 1)
	}
	for k := 0; k < d.M; k++ {
		d.invRing[d.ring[k]] = byte(k)
	}
	return true
}

// k56PairIndex returns the index in the pair of sum a + b whose first
// ring is a (9.3/V.34).
func k56PairIndex(M, a, b int) uint32 {
	if a+b < M {
		return uint32(a)
	}
	return uint32(M - 1 - b)
}

// Frame decodes 8 received codes into data bits. It returns how many.
//
//   - code: the codes, as those of K56Enc.
//   - bits: gets the bits (at least K56MaxBits).
func (d *K56Dec) Frame(code *[8]byte, bits []byte) int {
	nb := d.frameBits()
	d.nextFrame()
	ks, adj := d.shellBits()
	q := uint(d.q)
	qm := uint32(1)<<q - 1
	var m [8]int
	var U uint32
	nu := uint(0)
	for i := range 8 {
		rb := d.rob[8*d.f+i] != 0
		pos := uint32(code[i] >> 7)
		p := int(d.inv[code[i]&0x7f]) - 1
		// the point of a robbed symbol is even: the last bit of its
		// code is lost
		if rb && (p < 0 || p&1 != 0) {
			p1 := int(d.inv[(code[i]&0x7f)^1]) - 1
			if p1 >= 0 && p1&1 == 0 {
				p = p1
			} else {
				p &^= 1
			}
		}
		if p < 0 {
			d.Errors++
			p = 0
		}
		m[i] = int(d.invRing[p>>q])
		w := uint32(p) & qm
		shaping := d.shapingNext()
		switch {
		case shaping && rb:
			U |= (w >> 1) << nu
			nu += q - 1
		case shaping:
			U |= w << nu
			nu += q
		case rb:
			U |= (w | pos) << nu
			nu += q
		default:
			U |= (w<<1 | pos) << nu
			nu += q + 1
		}
		d.rds += K56Value(code[i], d.law)
	}
	// the shell index back from the rings
	g2, g4, M := &d.g2, &d.g4, d.M
	C, C2 := m[0]+m[1], m[2]+m[3]
	D, D2 := m[4]+m[5], m[6]+m[7]
	B, E := C+C2, D+D2
	A := B + E
	r2 := k56PairIndex(M, m[2], m[3])*g2[C] + k56PairIndex(M, m[0], m[1])
	for k := 0; k < C; k++ {
		r2 += g2[B-k] * g2[k]
	}
	r3 := k56PairIndex(M, m[6], m[7])*g2[D] + k56PairIndex(M, m[4], m[5])
	for k := 0; k < D; k++ {
		r3 += g2[E-k] * g2[k]
	}
	r1 := r3*g4[B] + r2
	for k := 0; k < B; k++ {
		r1 += g4[A-k] * g4[k]
	}
	S := d.z8[A] + r1
	if S&(1<<adj-1) != 0 || (S>>adj)>>ks != 0 {
		d.Errors++
	}
	w := uint64(S>>adj)&(1<<ks-1) | uint64(U)<<ks
	for i := range nb {
		bits[i] = byte(dsp.Descramble(&d.scr, dsp.ScrGPA, int(w>>i)&1))
	}
	d.half ^= 1
	return nb
}

// K56RbsValue returns what a code becomes on the way, as the linear
// value of a magnitude: the robbed-bit models of the detector of SM56
// (MOD_Det_DL_RBS).
//
//   - lin: the linear value of each index (16-bit scale, of the law).
//   - law: the law.
//   - m: the code; its index is used.
//   - pad: the pad, 0, 1 (3 dB) or 2 (6 dB): the code is encoded again
//     that much lower.
//   - a: before the pad: 1 clears the last bit of the index, 2 nothing.
//   - b: after the pad: 0 sets the last bit, 1 clears it, 2 nothing, 3
//     the mean of the two codes (a robbed bit decoded half way).
//   - neg: the sign of the code is negative (the encoder of G.711, the
//     pad's, rounds a negative value its own way).
func K56RbsValue(lin *[128]int16, law g711.Law, m byte, pad, a, b int, neg bool) float32 {
	loss := [3]float32{1, 0.70794578, 0.50118723}
	q := m & 0x7f
	if a == 1 {
		q &= 0x7e
	}
	if pad > 0 && pad < 3 {
		// encoded again by the encoder of G.711 (its decision levels
		// are not half way between two values at the end of a
		// segment, and those of a negative value are not those of a
		// positive one)
		v := float32(lin[q])
		if neg {
			v = -v
		}
		x := int16(math.RoundToEven(float64(v * loss[pad])))
		q = K56Code(g711.EncodeOctet(law, x), law) & 0x7f
	}
	switch b {
	case 0:
		return float32(lin[q|1])
	case 1:
		return float32(lin[q&0x7e])
	case 3:
		return 0.5 * (float32(lin[q&0x7e]) + float32(lin[q|1]))
	}
	return float32(lin[q])
}
