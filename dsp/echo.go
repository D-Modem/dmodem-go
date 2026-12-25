// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// EchoCanceller is a line echo canceller: an NLMS filter on the real
// pass band samples that we send. It is a port of EchoCanceller of
// dsp/qam.cpp.
type EchoCanceller struct {
	w    []float32
	hist []float32 // the samples sent, twice, newest at pos
	pos  int
	// The power of the samples sent, and the powers of the input and
	// of the output while the canceller trains.
	txPower       float32
	pwRx, pwErr   float32
	training, off bool
}

// Init makes a canceller of n taps, all 0.
func (c *EchoCanceller) Init(n int) {
	*c = EchoCanceller{w: make([]float32, n), hist: make([]float32, 2*n)}
}

// Off tells that judge turned the canceller off.
func (c *EchoCanceller) Off() bool { return c.off }

// Run returns rx with the echo of tx removed (rx itself while the
// canceller is off). With mu > 0 it trains (NLMS normalized by the
// power sent) and measures the powers before and after for Judge.
//
//   - tx: the sample we send.
//   - rx: the sample received at the same time.
//   - mu: the step; 0 does not adapt.
func (c *EchoCanceller) Run(tx, rx, mu float32) float32 {
	if mu > 0 && !c.training {
		c.training = true
		c.off = false
		c.pwRx, c.pwErr = 0, 0
	}
	if c.off {
		return rx
	}
	n := len(c.w)
	if c.pos--; c.pos < 0 {
		c.pos = n - 1
	}
	c.hist[c.pos], c.hist[c.pos+n] = tx, tx
	c.txPower += 0.001 * (tx*tx - c.txPower)
	h := c.hist[c.pos : c.pos+n]
	var est float32
	for i, v := range h {
		est += c.w[i] * v
	}
	err := rx - est
	if mu > 0 {
		c.pwRx += 0.001 * (rx*rx - c.pwRx)
		c.pwErr += 0.001 * (err*err - c.pwErr)
		if c.txPower > 1 {
			g := mu * err / (float32(n) * c.txPower)
			for i, v := range h {
				c.w[i] += g * v
			}
		}
	}
	return err
}

// Judge ends the training. It returns what the canceller took away (the
// echo return loss enhancement) in dB. Below 6 dB there was no echo to
// cancel (a 4-wire network, or the remote was not silent): the taps are
// cleared and the canceller stays off rather than add noise.
func (c *EchoCanceller) Judge() float32 { return c.JudgeOut(c.pwErr) }

// JudgeOut is Judge with the power of the output given: the power after
// a second canceller (the far echo canceller) that follows this one.
// Without it, a far echo that this canceller cannot reach stays in its
// output, and it would go off with the near echo still on the line.
//
//   - pwOut: the power of the output while the canceller trained.
func (c *EchoCanceller) JudgeOut(pwOut float32) float32 {
	erle := float32(10 * math.Log10(float64((c.pwRx+1)/(pwOut+1))))
	c.training = false
	if erle < 6 {
		c.off = true
		clear(c.w)
	}
	return erle
}
