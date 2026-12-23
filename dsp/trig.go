// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// oscTable is the number of table points in one cycle of an oscillator.
const oscTable = 256

// atanTable is the number of table points of the arctangent over 0 to 1.
const atanTable = 256

// sinTab and cosTab hold sin and cos of 2 pi k / oscTable, k = 0 to
// oscTable. atanTab holds atan(k / atanTable), k = 0 to atanTable.
var sinTab, cosTab [oscTable + 1]float64
var atanTab [atanTable + 1]float64

// sincosSmall returns sin(x) and cos(x) for |x| <= pi/4 from the Taylor
// series to x^15 and x^14. The error is below 1e-16.
func sincosSmall(x float64) (s, c float64) {
	x2 := x * x
	s = x * (1 + x2*(-1.0/6+x2*(1.0/120+x2*(-1.0/5040+
		x2*(1.0/362880+x2*(-1.0/39916800+
			x2*(1.0/6227020800.0+x2*(-1.0/1307674368000.0))))))))
	c = 1 + x2*(-0.5+x2*(1.0/24+x2*(-1.0/720+
		x2*(1.0/40320+x2*(-1.0/3628800+
			x2*(1.0/479001600+x2*(-1.0/87178291200.0)))))))
	return s, c
}

// atanSeries returns atan(x) for 0 <= x <= 1 from Euler's series, with
// 64 terms.
func atanSeries(x float64) float64 {
	q := x * x / (1 + x*x)
	term, sum := 1.0, 1.0
	for k := 1; k <= 64; k++ {
		term *= 2.0 * float64(k) / (2.0*float64(k) + 1) * q
		sum += term
	}
	return x / (1 + x*x) * sum
}

// init fills the tables with the same values as the C++ tables.
func init() {
	const quarter = oscTable / 4
	for k := 0; k <= oscTable; k++ {
		q, r := k/quarter, k%quarter
		var s0, c0, cs, sn float64
		if 2*r <= quarter {
			s0, c0 = sincosSmall(float64(r) * (2 * math.Pi / oscTable))
		} else {
			// Swapped: the angle from the far edge of the quadrant.
			c0, s0 = sincosSmall(float64(quarter-r) * (2 * math.Pi / oscTable))
		}
		switch q & 3 {
		case 0:
			cs, sn = c0, s0
		case 1:
			cs, sn = -s0, c0
		case 2:
			cs, sn = -c0, -s0
		default:
			cs, sn = s0, -c0
		}
		cosTab[k], sinTab[k] = cs, sn
	}
	for k := 0; k <= atanTable; k++ {
		atanTab[k] = atanSeries(float64(k) / atanTable)
	}
}

// sincosCycles returns cos(2 pi ph) and sin(2 pi ph) for ph in cycles,
// 0 <= ph < 1, from the table and a short series.
func sincosCycles(ph float64) (c, s float32) {
	t := ph * oscTable
	k := int32(t) & (oscTable - 1)
	d := (t - float64(k)) * (2 * math.Pi / oscTable)
	d2 := d * d
	sd := d * (1 - d2*(1.0/6))
	cd := 1 - d2*(0.5-d2*(1.0/24))
	a, b := sinTab[k], cosTab[k]
	return float32(b*cd - a*sd), float32(a*cd + b*sd)
}

// Atan2 returns atan2(y, x) from a table and a short series. The result
// is the same on each platform.
func Atan2(y, x float64) float64 {
	ax, ay := math.Abs(x), math.Abs(y)
	if ax == 0 && ay == 0 {
		a := 0.0
		if math.Signbit(x) {
			a = math.Pi
		}
		if math.Signbit(y) {
			return -a
		}
		return a
	}
	swap := ay > ax
	var r float64
	if swap {
		r = ax / ay
	} else {
		r = ay / ax
	}
	k := int(r*atanTable + 0.5)
	rk := float64(k) / atanTable
	t := (r - rk) / (1 + r*rk)
	t2 := t * t
	a := atanTab[k] + t*(1-t2*(1.0/3-t2*(1.0/5)))
	if swap {
		a = math.Pi/2 - a
	}
	if x < 0 {
		a = math.Pi - a
	}
	if math.Signbit(y) {
		return -a
	}
	return a
}

// Atan2f is Atan2 for float32 arguments, rounded once.
func Atan2f(y, x float32) float32 { return float32(Atan2(float64(y), float64(x))) }

// Sinf returns sin(x), calculated in float64 and rounded once.
func Sinf(x float32) float32 { return float32(math.Sin(float64(x))) }

// Cosf returns cos(x), calculated in float64 and rounded once.
func Cosf(x float32) float32 { return float32(math.Cos(float64(x))) }
