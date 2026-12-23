// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// Cplx is a complex number in float32. The pumps use it for base band
// samples and constellation points.
type Cplx struct{ Re, Im float32 }

// Add returns a + b.
func (a Cplx) Add(b Cplx) Cplx { return Cplx{a.Re + b.Re, a.Im + b.Im} }

// Sub returns a - b.
func (a Cplx) Sub(b Cplx) Cplx { return Cplx{a.Re - b.Re, a.Im - b.Im} }

// Mul returns a * b.
func (a Cplx) Mul(b Cplx) Cplx {
	return Cplx{a.Re*b.Re - a.Im*b.Im, a.Re*b.Im + a.Im*b.Re}
}

// MulConj returns a times the conjugate of b.
func (a Cplx) MulConj(b Cplx) Cplx {
	return Cplx{a.Re*b.Re + a.Im*b.Im, a.Im*b.Re - a.Re*b.Im}
}

// Scale returns a times the real number s.
func (a Cplx) Scale(s float32) Cplx { return Cplx{a.Re * s, a.Im * s} }

// Pow returns the power |a|^2.
func (a Cplx) Pow() float32 { return a.Re*a.Re + a.Im*a.Im }

// Rot90 returns c turned by quad * 90 degrees counter-clockwise. Only
// the two low bits of quad are used.
func (c Cplx) Rot90(quad int) Cplx {
	switch quad & 3 {
	case 1:
		return Cplx{-c.Im, c.Re}
	case 2:
		return Cplx{-c.Re, -c.Im}
	case 3:
		return Cplx{c.Im, -c.Re}
	}
	return c
}
