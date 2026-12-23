// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// RRCPulse returns the root raised cosine impulse response with unit
// energy a symbol.
//
//   - t: the time in symbol periods.
//   - alpha: the roll-off.
func RRCPulse(t, alpha float32) float32 {
	a := float64(alpha)
	tt := float64(t)
	if math.Abs(tt) < 1e-6 {
		return float32(1 - a + 4*a/math.Pi)
	}
	if a > 0 && math.Abs(math.Abs(4*a*tt)-1) < 1e-6 {
		x := math.Pi / (4 * a)
		return float32(a / math.Sqrt(2) *
			((1+2/math.Pi)*math.Sin(x) + (1-2/math.Pi)*math.Cos(x)))
	}
	x := math.Pi * tt
	return float32((math.Sin(x*(1-a)) + 4*a*tt*math.Cos(x*(1+a))) /
		(x * (1 - 16*a*a*tt*tt)))
}

// DotSplit returns the sums of h[i] * xr[i] and of h[i] * xi[i]. The
// length n must be a multiple of 4. The sum uses four partial sums, in
// the same order as the vector kernels of the C++ modem.
func DotSplit(h, xr, xi []float32, n int) (re, im float32) {
	var r0, r1, r2, r3, i0, i1, i2, i3 float32
	h, xr, xi = h[:n], xr[:n], xi[:n]
	for i := 0; i+3 < n; i += 4 {
		r0 += h[i] * xr[i]
		r1 += h[i+1] * xr[i+1]
		r2 += h[i+2] * xr[i+2]
		r3 += h[i+3] * xr[i+3]
		i0 += h[i] * xi[i]
		i1 += h[i+1] * xi[i+1]
		i2 += h[i+2] * xi[i+2]
		i3 += h[i+3] * xi[i+3]
	}
	return (r0 + r1) + (r2 + r3), (i0 + i1) + (i2 + i3)
}

// LerpDotSplit is DotSplit with h[i] = a[i] + f (b[i] - a[i]).
func LerpDotSplit(a, b []float32, f float32, xr, xi []float32, n int) (re, im float32) {
	var r0, r1, r2, r3, i0, i1, i2, i3 float32
	a, b, xr, xi = a[:n], b[:n], xr[:n], xi[:n]
	for i := 0; i+3 < n; i += 4 {
		h0 := a[i] + f*(b[i]-a[i])
		h1 := a[i+1] + f*(b[i+1]-a[i+1])
		h2 := a[i+2] + f*(b[i+2]-a[i+2])
		h3 := a[i+3] + f*(b[i+3]-a[i+3])
		r0 += h0 * xr[i]
		r1 += h1 * xr[i+1]
		r2 += h2 * xr[i+2]
		r3 += h3 * xr[i+3]
		i0 += h0 * xi[i]
		i1 += h1 * xi[i+1]
		i2 += h2 * xi[i+2]
		i3 += h3 * xi[i+3]
	}
	return (r0 + r1) + (r2 + r3), (i0 + i1) + (i2 + i3)
}
