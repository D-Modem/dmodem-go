// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// LsqSolve solves R w = p for w by Cholesky (n unknowns). R is
// symmetric and only its upper triangle is read (row major, n by n).
// rel * trace(R) / n + abs goes on its diagonal. L (n by n) is the work
// space; a pivot below 1e-12 counts as 1e-12, so there is always an
// answer. The PCM receivers' equalisers and the echo canceller of V.34
// use it.
func LsqSolve(R, p []float64, n int, rel, abs float64, L, w []float64) {
	tr := 0.0
	for i := 0; i < n; i++ {
		tr += R[i*n+i]
	}
	lam := rel*tr/float64(n) + abs
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			s := R[j*n+i]
			if j == i {
				s = R[i*n+i] + lam
			}
			li, lj := L[i*n:i*n+j], L[j*n:j*n+j]
			for m := range li {
				s -= li[m] * lj[m]
			}
			if i == j {
				L[i*n+i] = math.Sqrt(max(s, 1e-12))
			} else {
				L[i*n+j] = s / L[j*n+j]
			}
		}
	}
	// L z = p, then L^T w = z (in place)
	for i := 0; i < n; i++ {
		s := p[i]
		for m := 0; m < i; m++ {
			s -= L[i*n+m] * w[m]
		}
		w[i] = s / L[i*n+i]
	}
	for i := n - 1; i >= 0; i-- {
		s := w[i]
		for m := i + 1; m < n; m++ {
			s -= L[m*n+i] * w[m]
		}
		w[i] = s / L[i*n+i]
	}
}
