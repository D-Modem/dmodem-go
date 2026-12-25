// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// CallToneDetect finds the call progress tones (E.180) that the voice
// mode reports after it dials (V.253 9.1.1). It is a port of
// CallToneDetect (dsp/dsp_util.cpp).
//
//   - The ringing tone: a steady 400 to 480 Hz (alone, or 440 + 480 Hz,
//     or 400 + 450 Hz), on for 0.6 s or more, off for 0.3 s or more
//     between rings. The UK's 0.4 + 0.4 s with its gap of 0.2 s is one
//     ring.
//   - The cadence of a busy or congestion tone: four rounds of 0.2 to
//     0.8 s on and off in the band of the call progress tones.
//   - An answer tone: 0.3 s of 2100 Hz (ANS, ANSam: a fax or data
//     answer) or 2225 Hz (Bell's, or the unscrambled ones of V.22: a
//     data answer).
//
// It works on blocks of 20 ms.
type CallToneDetect struct {
	g          [5]Goertzel // 400, 425, 440, 450, 480 Hz
	ans        [2]Goertzel // 2100, 2225 Hz
	ansRun     [2]int
	ansDrop    [2]int
	band       Biquad // the band of the busy tones, around 480 Hz
	energy     float32
	bandEnergy float32
	n, len     int
	seg, drop  int // the ringing tone: blocks of the segment, off since its last block
	burst      int // blocks of the segments of 0.3 s or more in the burst
	sinceRing  int // blocks since the ring sounded last
	bandOn     bool
	bandRun    int // blocks of the band's run, on or off
	rounds     int // rounds of the busy cadence
	Rings      int // rings heard
	Ringing    bool
	Busy       int    // busy cadences heard (each four rounds)
	Answer     [2]int // answer tones heard: 2100, 2225 Hz
}

// The block and the runs of CallToneDetect, in blocks of 20 ms.
const (
	ctBlockMs = 20
	ctSegMin  = 300 / ctBlockMs // a segment counts
	ctRingMin = 600 / ctBlockMs // of tone: a ring
	ctDropMax = 2               // blocks of a dropout
	ctGap     = 300 / ctBlockMs // of quiet: a ring ends
)

// Init starts the detector with nothing heard.
//
//   - rate: the sample rate.
func (d *CallToneDetect) Init(rate int) {
	*d = CallToneDetect{len: rate * ctBlockMs / 1000, drop: ctGap, ansDrop: [2]int{ctGap, ctGap}}
	for k, f := range []float32{400, 425, 440, 450, 480} {
		d.g[k].Init(f, d.len, rate)
	}
	d.ans[0].Init(2100, d.len, rate)
	d.ans[1].Init(2225, d.len, rate)
	d.band.Bandpass(480, 1.2, rate)
}

// QuietMs returns the ms since a ring sounded last (since the start if
// none did).
func (d *CallToneDetect) QuietMs() int { return d.sinceRing * ctBlockMs }

// Sample takes one sample of the line.
func (d *CallToneDetect) Sample(x float32) {
	b := d.band.Run(x)
	d.energy += x * x
	d.bandEnergy += b * b
	for k := range d.g {
		d.g[k].Run(x)
	}
	d.ans[0].Run(x)
	d.ans[1].Run(x)
	if d.n++; d.n < d.len {
		return
	}
	d.block()
	d.n, d.energy, d.bandEnergy = 0, 0, 0
}

// block decides a block. A block is of the ringing tone when it is not
// too quiet (-50 dBFS rms) and one of its frequencies, or one of its
// pairs, has 60 per cent of the energy (speech and noise spread
// theirs). It is of the busy band when that band has half of it. A
// ring is the burst of segments, each 0.3 s of the tone at least, that
// comes to 0.6 s of them. It ends after 0.3 s without. The band on and
// off in runs of 0.2 to 0.8 s, four times on, is a busy cadence. An
// answer tone is 0.3 s of blocks with 60 per cent of their energy at
// its frequency (the phase reversals of ANSam can cost a block or
// two), once until it goes.
func (d *CallToneDetect) block() {
	e := d.energy / float32(d.len)
	var t float32
	for k := range d.g {
		t = max(t, d.g[k].Power)
	}
	t = max(t, d.g[2].Power+d.g[4].Power, d.g[0].Power+d.g[3].Power)
	loud := e > 100*100
	on := loud && t > 0.6*e
	b := loud && d.bandEnergy > 0.5*d.energy

	if on {
		if d.drop > ctDropMax {
			d.seg = 0
		}
		d.drop = 0
		if d.seg++; d.seg == ctSegMin {
			d.burst += ctSegMin
		} else if d.seg > ctSegMin {
			d.burst++
		}
		if !d.Ringing && d.burst >= ctRingMin {
			d.Ringing = true
			d.Rings++
		}
	} else if d.drop++; d.drop == ctGap {
		d.seg, d.burst, d.Ringing = 0, 0, false
	}
	if d.Ringing && on {
		d.sinceRing = 0
	} else {
		d.sinceRing++
	}

	for k := range d.ans {
		if !loud || d.ans[k].Power <= 0.6*e {
			d.ansDrop[k]++
			continue
		}
		if d.ansDrop[k] > ctDropMax {
			d.ansRun[k] = 0
		}
		d.ansDrop[k] = 0
		if d.ansRun[k]++; d.ansRun[k] == ctSegMin {
			d.Answer[k]++
		}
	}

	if b == d.bandOn {
		d.bandRun++
		return
	}
	if ms := d.bandRun * ctBlockMs; ms >= 200 && ms <= 800 {
		if d.bandOn {
			d.rounds++
		}
	} else {
		d.rounds = 0
	}
	d.bandOn, d.bandRun = b, 1
	if d.rounds >= 4 {
		d.rounds = 0
		d.Busy++
	}
}
