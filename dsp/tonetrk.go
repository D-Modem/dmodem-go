// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// toneTrkLoMax is the longest oscillator table of ToneTrk in samples.
const toneTrkLoMax = 256

// ToneTrk is a narrow band tracker for a tone and its phase reversals
// (V.32's AA and AC). It is a port of ToneTrk of dsp/qam.cpp.
type ToneTrk struct {
	lo Osc
	// The oscillator's values over one period when the tone has a
	// period of loN samples (loN 0: none, lo runs).
	loTab    [toneTrkLoMax]Cplx
	loN, loI int
	lp1      Cplx
	// LP2 is the tone after the down conversion and the low pass.
	LP2  Cplx
	a    float32
	hist [256]Cplx
	pos  uint32
	lag  uint32
	// On tells that the tone is there; OnCount counts the samples with
	// (> 0) or without (< 0) the tone.
	On      bool
	OnCount int
	hold    int
}

// Init tracks a tone: a two pole low pass of 1.5 ms after the down
// conversion, its phase compared with 10 ms before.
//
//   - freq: the tone in Hz.
//   - rate: the sample rate.
func (t *ToneTrk) Init(freq float32, rate int) {
	*t = ToneTrk{}
	t.lo.SetFreq(-freq, rate)
	// A tone of a whole number of Hz comes round after rate /
	// gcd(freq, rate) samples: its values of one period in a table.
	if hz := int(freq); hz > 0 && float32(hz) == freq && rate > 0 {
		g, r := hz, rate
		for r != 0 {
			g, r = r, g%r
		}
		if rate/g <= toneTrkLoMax {
			t.loN = rate / g
			for i := range t.loN {
				t.loTab[i] = t.lo.NextCplx()
			}
		}
	}
	t.a = 1 / (0.0015 * float32(rate))
	t.lag = uint32(min(rate/100, 127))
}

// Run takes one sample. It returns true on a phase reversal. The tone
// must carry a fair part of the total input power, so that noise alone
// does not turn it on.
//
//   - x: the sample.
//   - inPower: the power of the input.
//   - rate: the sample rate.
func (t *ToneTrk) Run(x, inPower float32, rate int) bool {
	var v Cplx
	if t.loN != 0 {
		v = t.loTab[t.loI].Scale(x)
		if t.loI++; t.loI == t.loN {
			t.loI = 0
		}
	} else {
		v = t.lo.NextCplx().Scale(x)
	}
	t.lp1.Re += t.a * (v.Re - t.lp1.Re)
	t.lp1.Im += t.a * (v.Im - t.lp1.Im)
	t.LP2.Re += t.a * (t.lp1.Re - t.LP2.Re)
	t.LP2.Im += t.a * (t.lp1.Im - t.LP2.Im)
	old := t.hist[(t.pos-t.lag)&255]
	older := t.hist[(t.pos-2*t.lag)&255]
	t.hist[t.pos&255] = t.LP2
	t.pos++
	p, po := t.LP2.Pow(), old.Pow()
	// A tone of amplitude A gives |lp|^2 = A^2 / 4.
	if p > 120.0*120.0/4 && 2*p > 0.15*inPower {
		t.OnCount = max(t.OnCount, 0) + 1
	} else {
		t.OnCount = min(t.OnCount, 0) - 1
	}
	// 20 ms to switch on or off: a phase reversal dips the level.
	if t.OnCount > rate/50 {
		t.On = true
	} else if t.OnCount < -rate/50 {
		t.On = false
	}
	rev := false
	if t.hold > 0 {
		t.hold--
	} else if t.On && po > p*0.25 && p > po*0.25 {
		// Turned over against 10 ms before, steady the 10 ms before
		// that: a tone a little off frequency turns too, but all the
		// time.
		c, c2 := t.LP2.MulConj(old), old.MulConj(older)
		pe := older.Pow()
		if c.Re < -0.7*sqrt32(p*po) && c2.Re > 0.7*sqrt32(po*pe) {
			rev = true
			t.hold = rate / 20
		}
	}
	return rev
}

// ClearHold lets the next phase reversal come at once, within the hold
// after the last one.
func (t *ToneTrk) ClearHold() { t.hold = 0 }

// sqrt32 returns the square root of x, correctly rounded as sqrtf.
func sqrt32(x float32) float32 { return float32(math.Sqrt(float64(x))) }
