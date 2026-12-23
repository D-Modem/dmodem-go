// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// Osc is a sine oscillator. Its phase stays continuous when the
// frequency changes.
type Osc struct {
	phase float64 // cycles, 0 to 1
	inc   float64 // cycles a sample
}

// SetFreq sets the frequency. The phase continues from where it is.
//
//   - freq: the frequency in Hz. A negative frequency turns the other way.
//   - rate: the sample rate in samples a second.
func (o *Osc) SetFreq(freq float32, rate int) { o.inc = float64(freq) / float64(rate) }

// advance moves the phase one sample on and keeps it in 0 to 1.
func (o *Osc) advance() {
	o.phase += o.inc
	if o.phase >= 1 || o.phase < 0 {
		o.phase -= math.Floor(o.phase)
	}
}

// Next returns sin(2 pi phase), then moves one sample on.
func (o *Osc) Next() float32 {
	_, s := sincosCycles(o.phase)
	o.advance()
	return s
}

// NextCplx returns exp(j 2 pi phase), then moves one sample on.
func (o *Osc) NextCplx() Cplx {
	c, s := sincosCycles(o.phase)
	o.advance()
	return Cplx{c, s}
}
