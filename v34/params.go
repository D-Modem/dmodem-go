// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"errors"
	"math"
)

// The limits of the shell mapper and the mapping frames.
const (
	maxRings = 18
	g2Len    = 2*maxRings - 1
	g4Len    = 4*maxRings - 3
	z8Len    = 8*maxRings - 6
	maxB     = 80
)

// ErrRate tells that a data rate is not allowed at a symbol rate.
var ErrRate = errors.New("v34: rate not allowed at this symbol rate")

// Params holds the parameters of the data mode (section 9/V.34) of one
// direction. Init sets them. SetPrecoder and SetNonlinear add the
// options that the remote asks for in its MP sequence.
type Params struct {
	Rate   int // bit/s of the primary channel
	B      int // bits in a high mapping frame
	K      int // shell mapping bits
	Q      int // uncoded bits of each 2D symbol
	M      int // rings
	J, P   int // data frames in a superframe, mapping frames in a data frame
	R      int // high mapping frames in a data frame
	Aux    bool
	W      int     // auxiliary channel bits in a data frame
	G      float32 // half the point spacing, in units of the training points
	States int     // of the trellis code: 16, 32 or 64 (V.FC: 8 or 32)
	H      [6]int  // precoding coefficients, 14 fractional bits: h(1) re, im, h(2) re, ...
	// Precode is true when H is not zero. The precoder's c(n) is a
	// multiple of 2^w.
	Precode bool
	w       int
	// Theta is 0, or 0.3125 for the non-linear encoder (9.7/V.34).
	Theta float32
	// NLGain scales the non-linear encoder's output back to the power
	// without it.
	NLGain float32
	pw     float64 // mean power of the integer points
	g2     [g2Len]uint64
	g4     [g4Len]uint64
	z8     [z8Len]uint64
	// V.FC's data mode (D-Modem's own, see VFCInit): b bits in a long
	// frame, K = 16 + vfcK of them shell mapped, and the pattern of
	// short frames.
	VFC    bool
	vfcK   int
	vfcPat int
}

// Init sets the parameters of the data mode at the symbol rate baud
// (Baud2400 .. Baud3429) and n * 2400 bit/s (Table 10/V.34): 16 states,
// no precoding, no non-linear encoder.
//
//   - baud: the index of the symbol rate.
//   - n: the data rate in units of 2400 bit/s, 1 to 14.
//   - expanded: expanded shaping (more rings).
//   - aux: the auxiliary channel's 200 bit/s on top.
//
// It returns ErrRate when the rate is not allowed at that symbol rate.
func (p *Params) Init(baud, n int, expanded, aux bool) error {
	*p = Params{}
	if baud < 0 || baud >= NBauds || n < 1 || n > 14 {
		return ErrRate
	}
	rt := rates[baud][n-1]
	if aux {
		rt = auxRates[baud][n-1]
	}
	if rt.b == 0 {
		return ErrRate
	}
	p.Rate = 2400 * n
	p.Aux = aux
	p.W = auxW(baud)
	p.States = 16
	p.NLGain = 1
	p.B = rt.b
	p.M = rt.mMin
	if expanded {
		p.M = rt.mExp
	}
	p.J, p.P = Bauds[baud].J, Bauds[baud].P
	if p.B > 12 {
		p.K = p.B - 12
		for p.K >= 32 {
			p.K -= 8
			p.Q++
		}
	}
	// The high mapping frames in a data frame (8.2/V.34), of the bits
	// of both channels.
	all := p.Rate
	if aux {
		all += 200
	}
	p.R = all*28/(p.J*100) - (p.B-1)*p.P
	if !p.shellTables() || p.M<<p.Q > 416 {
		return ErrRate
	}
	pw := p.framePower(p.K, 0, 1)
	if p.B > 12 {
		pw = (float64(p.R)*pw + float64(p.P-p.R)*p.framePower(p.K-1, 0, 1)) / float64(p.P)
	}
	// The same power as the 4 point training signals.
	p.G = float32(math.Sqrt(2 / pw))
	p.pw = pw
	p.w = 1
	if p.B >= 56 {
		p.w = 2
	}
	return nil
}

// shellTables makes the tables of the shell mapper (9.4/V.34) for M
// rings: g2 and g4, the ring pairs and quadruples of each sum, and z8,
// the ring 8-tuples with a sum below each value. It returns false when M
// is out of range.
func (p *Params) shellTables() bool {
	m := p.M
	if m < 1 || 2*m-1 > g2Len || 8*m-6 > z8Len {
		return false
	}
	p.g2 = [g2Len]uint64{}
	p.g4 = [g4Len]uint64{}
	for i := 0; i < m; i++ {
		for j := 0; j < m; j++ {
			p.g2[i+j]++
		}
	}
	for i := 0; i < 2*m-1; i++ {
		for j := 0; j < 2*m-1; j++ {
			p.g4[i+j] += p.g2[i] * p.g2[j]
		}
	}
	p.z8[0] = 0
	for i := 0; i < 8*m-7; i++ {
		var g8 uint64
		for j := 0; j <= i; j++ {
			if j < 4*m-3 && i-j < 4*m-3 {
				g8 += p.g4[j] * p.g4[i-j]
			}
		}
		p.z8[i+1] = p.z8[i] + g8
	}
	return true
}

// g2p returns g2(i), 0 outside the table.
func (p *Params) g2p(i int) uint64 {
	if i >= 0 && i < 2*p.M-1 {
		return p.g2[i]
	}
	return 0
}

// g4p returns g4(i), 0 outside the table.
func (p *Params) g4p(i int) uint64 {
	if i >= 0 && i < 4*p.M-3 {
		return p.g4[i]
	}
	return 0
}

// framePower returns the mean power of the points of a frame with k
// shell mapping bits.
//
//   - theta: 0, or the non-linear encoder's theta; then the power is
//     that of the points through it (9.7/V.34).
//   - e0: the mean power of the points before the non-linear encoder.
func (p *Params) framePower(k int, theta, e0 float64) float64 {
	var ringp [maxRings]float64
	for m := 0; m < p.M; m++ {
		s := 0.0
		for i := 0; i < 1<<p.Q; i++ {
			v := quarter[m<<p.Q+i]
			e := float64(int(v[0])*int(v[0]) + int(v[1])*int(v[1]))
			z := theta * e / e0
			z = 1 + z/6 + z*z/120
			s += e * z * z
		}
		ringp[m] = s / float64(int(1)<<p.Q)
	}
	if k == 0 {
		return ringp[0]
	}
	return p.shellPower(ringp[:], k)
}

// shellPower returns the mean power of a frame of k shell mapping bits
// whose ring m has the mean power ringp[m]. The shell mapper takes the
// 2^k ring 8-tuples of the lowest sums.
func (p *Params) shellPower(ringp []float64, k int) float64 {
	m := p.M
	left, e := math.Ldexp(1, k), 0.0
	var g7 [8 * maxRings]float64
	// The ring 7-tuples by their sum.
	for a := 0; a <= 7*(m-1); a++ {
		g7[a] = 0
		for i := 0; i <= a; i++ {
			g3 := 0.0
			for r := 0; r < m && r <= a-i; r++ {
				g3 += float64(p.g2p(a - i - r))
			}
			g7[a] += float64(p.g4p(i)) * g3
		}
	}
	for a := 0; a <= 8*(m-1) && left > 0; a++ {
		g8 := float64(p.z8[a+1] - p.z8[a])
		take, ea := math.Min(g8, left), 0.0
		for r := 0; r < m && r <= a; r++ {
			if a-r <= 7*(m-1) {
				ea += g7[a-r] * ringp[r]
			}
		}
		e += take * ea / g8
		left -= take
	}
	return e / math.Ldexp(1, k)
}

// SetNonlinear turns on the non-linear encoder (9.7/V.34) with theta
// (0.3125; 0 turns it off). The transmitter keeps its power (the note
// in 10.1.3): NLGain scales the points back.
func (p *Params) SetNonlinear(theta float64) {
	p.Theta = float32(theta)
	p.NLGain = 1
	if p.Theta <= 0 {
		return
	}
	pw := p.framePower(p.K, theta, p.pw)
	if p.B > 12 {
		pw = (float64(p.R)*pw + float64(p.P-p.R)*p.framePower(p.K-1, theta, p.pw)) / float64(p.P)
	}
	p.NLGain = float32(math.Sqrt(p.pw / pw))
}

// SetPrecoder turns on precoding (9.6.2/V.34) with the coefficients h
// of an MP sequence (14 fractional bits; all zero: no precoding). The
// point spacing becomes smaller for the same power.
func (p *Params) SetPrecoder(h [6]int) {
	pw := float64(2 / (p.G * p.G))
	p.H = h
	p.Precode = false
	for _, v := range h {
		if v != 0 {
			p.Precode = true
		}
	}
	// x(n) = u(n) + c(n) - p(n): u(n) plus a component uniform over a
	// 2^w square, at the same power as without precoding.
	if p.Precode {
		p.G = float32(math.Sqrt(2 / (pw + float64(int(1)<<(2*p.w))/6.0)))
	}
}

// roundShift returns v / 2^s rounded to the nearest integer; half way,
// to the smaller magnitude.
func roundShift(v int64, s int) int32 {
	var neg int64
	if v < 0 {
		neg = 1
	}
	return int32((v + int64(1)<<(s-1) - 1 + neg) >> s)
}

// precoder is the tap delay line of the precoder (9.6.2/V.34).
type precoder struct {
	x [3][2]int32 // x(n - 1) .. x(n - 3), in units of 2^-7
	p [2]int32    // p(n), in units of 2^-7
	c [2]int32    // c(n)
}

// cParity returns the bit of the modulo encoder (9.6.3.3/V.34) for
// c(n).
func (pc *precoder) cParity() int {
	return int((pc.c[0]+pc.c[1])>>1) & 1
}

// push puts y(n) = (yr, yi) into the precoder: x(n) = y(n) - p(n) goes
// into the delay line, and p(n + 1) and c(n + 1) come out.
func (p *Params) push(pc *precoder, yr, yi int) {
	for k := 2; k > 0; k-- {
		pc.x[k] = pc.x[k-1]
	}
	pc.x[0][0] = int32(yr)*128 - pc.p[0]
	pc.x[0][1] = int32(yi)*128 - pc.p[1]
	var qr, qi int64
	for k := 0; k < 3; k++ {
		xr, xi := int64(pc.x[k][0]), int64(pc.x[k][1])
		hr, hi := int64(p.H[2*k]), int64(p.H[2*k+1])
		qr += xr*hr - xi*hi
		qi += xr*hi + xi*hr
	}
	pc.p[0] = roundShift(qr, 14)
	pc.p[1] = roundShift(qi, 14)
	pc.c[0] = roundShift(int64(pc.p[0]), 7+p.w) << p.w
	pc.c[1] = roundShift(int64(pc.p[1]), 7+p.w) << p.w
}
