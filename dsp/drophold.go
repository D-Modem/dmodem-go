// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// DropHold tells a receiver to hold through a short drop of the line
// signal in data: a lost packet over VoIP (20 to 40 ms of silence),
// which the carrier detector does not see. The decisions on the silence
// are not data, and the decision directed loops (the carrier loop and
// the normalized LMS equalizer, whose step grows as the input falls)
// that adapt on them lose their solution: wrong data for seconds, with
// no retrain. A drop longer than dropMaxMs is not a packet: the signal
// is gone (the carrier detector), or the level of the line fell, which
// is the reference from then on. A port of drop_hold() of
// dsp/dp_v22.cpp, for each receiver with decision directed loops.
type DropHold struct {
	fast float32 // the power now (2 ms)
	ref  float32 // the power of the line signal (100 ms)
	n    int     // samples to hold for after a drop
	low  int     // samples of the drop so far
}

const (
	dropLevel  = 0.1 // the drop: the power 10 dB under the reference
	dropMaxMs  = 60  // the longest drop that holds
	dropHoldMs = 30  // the hold after the signal is back
)

// Run takes the power p of one received sample and returns whether the
// receiver holds its adaptation (AGC, timing, carrier loop, equalizer)
// for it. Out of data it forgets the levels.
//
//   - p: the power of the received sample.
//   - srate: the sample rate.
//   - data: the receiver is in data.
func (d *DropHold) Run(p float32, srate int, data bool) bool {
	if !data {
		*d = DropHold{}
		return false
	}
	d.fast += (p - d.fast) * (1000 / (2 * float32(srate)))
	hold := d.check(srate)
	// (the reference does not follow a deep drop, 20 dB down)
	if d.fast >= 0.01*d.ref {
		d.ref += (p - d.ref) * (1000 / (100 * float32(srate)))
	}
	return hold
}

// check returns whether the receiver holds for the power d.fast.
func (d *DropHold) check(srate int) bool {
	if d.fast >= dropLevel*d.ref {
		d.low = 0
		if d.n > 0 {
			d.n--
		}
		return d.n > 0
	}
	if d.low < dropMaxMs*srate/1000 {
		d.low++
		d.n = dropHoldMs * srate / 1000
		return true
	}
	// a lasting step down: the new level
	d.n = 0
	d.ref = d.fast
	return false
}
