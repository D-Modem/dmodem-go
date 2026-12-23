// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"errors"
	"math"
	"sync"
)

// rsLen is the number of taps of the prototype filter at 48 kHz.
const rsLen = 480

// The prototype filters, sorted into 6, 5 and 3 phases.
var (
	rsH6, rsH5, rsH3 [rsLen]float32
	rsOnce           sync.Once
)

// besselI0 returns the modified Bessel function I0(x), from 40 terms of
// its power series, for the Kaiser window.
func besselI0(x float64) float64 {
	s, t := 1.0, 1.0
	for k := 1; k < 40; k++ {
		t *= (x / float64(2*k)) * (x / float64(2*k))
		s += t
	}
	return s
}

// rsDesign makes the low pass prototype at 48 kHz, cut off at 3870 Hz
// with a Kaiser window (beta 7: about 70 dB), sorted into l phases of
// rsLen / l taps. Its gain is l: each output sees one phase of the zero
// stuffed input.
func rsDesign(h []float32, l int) {
	const fc, beta = 3870.0 / 48000, 7.0
	taps := rsLen / l
	for n := 0; n < rsLen; n++ {
		m := float64(n) - (rsLen-1)/2.0
		r := 2 * m / (rsLen - 1)
		s := 2 * fc
		if m != 0 {
			s = math.Sin(2*math.Pi*fc*m) / (math.Pi * m)
		}
		w := besselI0(beta*math.Sqrt(1-r*r)) / besselI0(beta)
		h[(n%l)*taps+n/l] = float32(float64(l) * s * w)
	}
}

// Dot returns the sum of a[i] * b[i] for i = 0 to n - 1, n a multiple
// of 4. Element i goes into partial sum i % 4, and the partial sums are
// added as (s0 + s1) + (s2 + s3), as the vector kernel of the C++ modem
// adds.
func Dot(a, b []float32, n int) float32 {
	var s [4]float32
	a, b = a[:n], b[:n]
	for i := 0; i < n; i += 4 {
		s[0] += a[i] * b[i]
		s[1] += a[i+1] * b[i+1]
		s[2] += a[i+2] * b[i+2]
		s[3] += a[i+3] * b[i+3]
	}
	return (s[0] + s[1]) + (s[2] + s[3])
}

// ErrResampler tells that a resampler ratio is not supported.
var ErrResampler = errors.New("dsp: resampler ratio not supported")

// Resampler converts the sample rate between 8000 and 9600 Hz, or
// between 9600 and 16000 Hz, through 48 kHz with a polyphase filter.
type Resampler struct {
	l, m, taps, t int
	h             []float32
	hist          [2 * 160]float32
	pos           int
	zeros         int // inputs of 0 in a row (up to taps)
}

// Init sets up the resampler for up / down: 6/5 (8000 to 9600 Hz), 5/6
// (9600 to 8000 Hz), 5/3 (9600 to 16000 Hz) or 3/5 (16000 to 9600 Hz).
// It returns ErrResampler for other ratios.
func (r *Resampler) Init(up, down int) error {
	rsOnce.Do(func() {
		rsDesign(rsH6[:], 6)
		rsDesign(rsH5[:], 5)
		rsDesign(rsH3[:], 3)
	})
	if !((up == 6 && down == 5) || (up == 5 && down == 6) ||
		(up == 5 && down == 3) || (up == 3 && down == 5)) {
		return ErrResampler
	}
	*r = Resampler{l: up, m: down, taps: rsLen / up}
	switch up {
	case 6:
		r.h = rsH6[:]
	case 5:
		r.h = rsH5[:]
	default:
		r.h = rsH3[:]
	}
	r.zeros = r.taps // the history starts at 0
	return nil
}

// Run takes one input sample and writes the outputs due before the next
// input into out (0 to 2 of them). It returns their number.
func (r *Resampler) Run(x float32, out *[2]float32) int {
	n := 0
	// The history twice over, so that it reads as one block.
	r.pos--
	if r.pos < 0 {
		r.pos = r.taps - 1
	}
	r.hist[r.pos], r.hist[r.pos+r.taps] = x, x
	if x == 0 {
		if r.zeros < r.taps {
			r.zeros++
		}
	} else {
		r.zeros = 0
	}
	b := r.hist[r.pos : r.pos+r.taps]
	for r.t < r.l {
		if r.zeros >= r.taps {
			out[n] = 0 // each product +-0, the sum +0
		} else {
			out[n] = Dot(r.h[r.t*r.taps:], b, r.taps)
		}
		n++
		r.t += r.m
	}
	r.t -= r.l
	return n
}
