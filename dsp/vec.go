// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// The complex vector kernels of the QAM receiver. Each one adds in the
// same order as the vector kernels of the C++ modem (dsp_kernels_impl.h),
// so that the adaptive filters of the two ports go the same way.

// CDot returns the sum of a[i] * b[i] for i = 0 to n - 1. Element i goes
// into partial sum i % 4 while four elements remain, then the partial
// sums are added as (s0 + s1) + (s2 + s3), then the rest one at a time.
func CDot(a, b []Cplx, n int) Cplx {
	var r [4]float32
	var m [4]float32
	a, b = a[:n], b[:n]
	i := 0
	for ; i+4 <= n; i += 4 {
		for e := range 4 {
			x, y := a[i+e], b[i+e]
			r[e] += x.Re*y.Re - x.Im*y.Im
			m[e] += x.Re*y.Im + x.Im*y.Re
		}
	}
	re, im := (r[0]+r[1])+(r[2]+r[3]), (m[0]+m[1])+(m[2]+m[3])
	for ; i < n; i++ {
		x, y := a[i], b[i]
		re += x.Re*y.Re - x.Im*y.Im
		im += x.Re*y.Im + x.Im*y.Re
	}
	return Cplx{re, im}
}

// CPowSum returns the sum of |a[i]|^2 for i = 0 to n - 1. The partial
// sums are the real parts and the imaginary parts of the even and of
// the odd elements.
func CPowSum(a []Cplx, n int) float32 {
	var s [4]float32
	a = a[:n]
	i := 0
	for ; i+2 <= n; i += 2 {
		s[0] += a[i].Re * a[i].Re
		s[1] += a[i].Im * a[i].Im
		s[2] += a[i+1].Re * a[i+1].Re
		s[3] += a[i+1].Im * a[i+1].Im
	}
	out := (s[0] + s[1]) + (s[2] + s[3])
	for ; i < n; i++ {
		out += a[i].Re*a[i].Re + a[i].Im*a[i].Im
	}
	return out
}

// CLMS is one LMS step: w[i] += mu * e * conj(x[i]) for i = 0 to n - 1.
func CLMS(w, x []Cplx, e Cplx, mu float32, n int) {
	w, x = w[:n], x[:n]
	for i := range w {
		g := e.MulConj(x[i])
		w[i].Re += mu * g.Re
		w[i].Im += mu * g.Im
	}
}

// CDotDiff returns the sum of a[i] * (b[i] - b[i+2]) for i = 0 to n - 1:
// the slope of the equalizer's output over time, from the T/2 samples
// on each side of the taps a. The partial sums are as in CDot.
func CDotDiff(a, b []Cplx, n int) Cplx {
	var r, m [4]float32
	i := 0
	for ; i+4 <= n; i += 4 {
		for e := range 4 {
			x, y := a[i+e], b[i+e].Sub(b[i+e+2])
			r[e] += x.Re*y.Re - x.Im*y.Im
			m[e] += x.Re*y.Im + x.Im*y.Re
		}
	}
	re, im := (r[0]+r[1])+(r[2]+r[3]), (m[0]+m[1])+(m[2]+m[3])
	for ; i < n; i++ {
		x, y := a[i], b[i].Sub(b[i+2])
		re += x.Re*y.Re - x.Im*y.Im
		im += x.Re*y.Im + x.Im*y.Re
	}
	return Cplx{re, im}
}
