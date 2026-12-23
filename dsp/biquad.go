// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// Biquad is a second order IIR filter section (RBJ cookbook designs),
// run in transposed direct form II.
type Biquad struct {
	b0, b1, b2, a1, a2 float32
	z1, z2             float32
}

// set stores the coefficients divided by a0 and clears the state.
func (q *Biquad) set(b0, b1, b2, a0, a1, a2 float64) {
	*q = Biquad{
		b0: float32(b0 / a0), b1: float32(b1 / a0), b2: float32(b2 / a0),
		a1: float32(a1 / a0), a2: float32(a2 / a0),
	}
}

// Bandpass designs a band pass filter with 0 dB peak gain.
//
//   - freq: the centre frequency in Hz.
//   - qf: the quality factor; the bandwidth is freq / qf.
//   - rate: the sample rate.
func (q *Biquad) Bandpass(freq, qf float32, rate int) {
	w := 2 * math.Pi * float64(freq) / float64(rate)
	alpha := math.Sin(w) / (2 * float64(qf))
	q.set(alpha, 0, -alpha, 1+alpha, -2*math.Cos(w), 1-alpha)
}

// Lowpass designs a low pass filter.
//
//   - freq: the corner frequency in Hz.
//   - qf: the quality factor (0.707 for Butterworth).
//   - rate: the sample rate.
func (q *Biquad) Lowpass(freq, qf float32, rate int) {
	w := 2 * math.Pi * float64(freq) / float64(rate)
	alpha := math.Sin(w) / (2 * float64(qf))
	c := math.Cos(w)
	q.set((1-c)/2, 1-c, (1-c)/2, 1+alpha, -2*c, 1-alpha)
}

// Highpass designs a high pass filter.
//
//   - freq: the corner frequency in Hz.
//   - qf: the quality factor (0.707 for Butterworth).
//   - rate: the sample rate.
func (q *Biquad) Highpass(freq, qf float32, rate int) {
	w := 2 * math.Pi * float64(freq) / float64(rate)
	alpha := math.Sin(w) / (2 * float64(qf))
	c := math.Cos(w)
	q.set((1+c)/2, -(1 + c), (1+c)/2, 1+alpha, -2*c, 1-alpha)
}

// Run filters one sample.
func (q *Biquad) Run(x float32) float32 {
	y := q.b0*x + q.z1
	q.z1 = q.b1*x - q.a1*y + q.z2
	q.z2 = q.b2*x - q.a2*y
	return y
}
