// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// The hold of a receiver through a short drop of the line signal in
// data: a lost packet over VoIP (20 to 60 ms of silence, or of a much
// lower level), which the carrier detector does not see. The decisions
// on the silence are not data. The decision directed loops (the carrier
// loop, the normalized LMS equalizer, whose step grows as the input
// falls, the AGC and the timing loop) that adapt on them lose their
// solution: wrong data for seconds, or a retrain. A port of
// dsp/drop_hold.h of D-Modem.
//
// A drop is a power 10 dB under the line signal's, for dropMaxMs at
// most: longer is not a lost packet (the signal is gone, or the level
// of the line fell, which is the reference from then on). The hold goes
// on for dropHoldMs after the signal is back.
const (
	dropLevel  = 0.1
	dropMaxMs  = 60
	dropHoldMs = 30
)

// dropCheck decides the hold from the power now and the line signal's.
type dropCheck struct {
	n   int // samples of the hold still to go
	low int // samples of the drop so far
}

// check returns whether the receiver holds, and whether the drop is
// longer than dropMaxMs (then fast is the new reference).
//
//   - fast: the power now (2 ms).
//   - ref: the power of the line signal.
//   - srate: the sample rate.
func (c *dropCheck) check(fast, ref float32, srate int) (hold, over bool) {
	if fast >= dropLevel*ref {
		c.low = 0
		if c.n > 0 {
			c.n--
		}
		return c.n > 0, false
	}
	if c.low < dropMaxMs*srate/1000 {
		c.low++
		c.n = dropHoldMs * srate / 1000
		return true, false
	}
	c.n = 0
	return false, true
}

// powers are the averages of the received power: now (2 ms) and the
// line signal's (100 ms).
type powers struct{ fast, ref float32 }

// follow moves the average a toward p with the time constant ms.
func follow(a *float32, p float32, ms, srate int) {
	*a += (p - *a) * (1000 / (float32(ms) * float32(srate)))
}

// DropHold is the hold of V.22bis, on the power of its matched filter
// in data: the levels start in data, and the line level follows all
// but a deep drop (20 dB down).
type DropHold struct {
	dropCheck
	powers
}

// Run takes the power p of one received sample and returns whether the
// receiver holds its adaptation for it. Out of data it forgets the
// levels.
//
//   - p: the power of the received sample.
//   - srate: the sample rate.
//   - data: the receiver is in data.
func (d *DropHold) Run(p float32, srate int, data bool) bool {
	hold, _ := d.RunLoop(p, srate, data, false, false)
	return hold
}

// RunLoop is Run for modem B of V.22's loop 2, whose drop of the line
// signal is the end of the loop (A's termination). It also returns
// whether the power is 20 dB under the line signal's.
//
//   - p, srate, data: see Run.
//   - inLoop: modem B loops; a long drop does not set the line level.
//   - off: modem B found the drop; the line level stays as it is.
func (d *DropHold) RunLoop(p float32, srate int, data, inLoop, off bool) (hold, low bool) {
	if !data {
		*d = DropHold{}
		return false, false
	}
	follow(&d.fast, p, 2, srate)
	hold, over := d.check(d.fast, d.ref, srate)
	low = d.fast < 0.01*d.ref
	switch {
	case over && !inLoop:
		d.ref = d.fast
	case !low && !off:
		follow(&d.ref, p, 100, srate)
	}
	return hold, low
}

// Back tells whether the power is again over 10 dB under the line
// signal's (after RunLoop).
func (d *DropHold) Back() bool { return d.fast > 0.1*d.ref }

// LevelDropHold is the hold of the QAM receivers, on the line samples.
// The levels follow the line also out of data. In data, the line level
// follows only while the power is from 10 dB under to 3 dB over it: not
// a drop, and not a burst of noise (whose end is no drop) or a step up
// (a lost packet's silence is still far under the old level).
type LevelDropHold struct {
	dropCheck
	powers
}

// Run takes one line sample and returns whether the receiver holds its
// adaptation for it.
//
//   - x: the line sample.
//   - srate: the sample rate.
//   - data: the receiver is in data (else there is no hold).
func (d *LevelDropHold) Run(x float32, srate int, data bool) bool {
	p := x * x
	follow(&d.fast, p, 2, srate)
	if !data {
		d.dropCheck = dropCheck{}
		follow(&d.ref, p, 100, srate)
		return false
	}
	hold, over := d.check(d.fast, d.ref, srate)
	switch {
	case over:
		d.ref = d.fast
	case d.fast >= dropLevel*d.ref && d.fast <= 2*d.ref:
		follow(&d.ref, p, 100, srate)
	}
	return hold
}
