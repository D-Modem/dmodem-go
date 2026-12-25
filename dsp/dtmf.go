// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math"
	"strings"
)

// The DTMF keys, by row (the low tone) and column (the high tone), and
// the tones in Hz.
const dtmfKeys = "123A456B789C*0#D"

var (
	dtmfLo = [4]float32{697, 770, 852, 941}
	dtmfHi = [4]float32{1209, 1336, 1477, 1633}
)

// DtmfGen makes the dual tone of one DTMF key. A port of DtmfGen in
// dsp/dsp_util.cpp.
type DtmfGen struct {
	lo, hi       Osc
	ampLo, ampHi float32
}

// Set starts the tone of a key from phase 0. It returns false (and
// changes nothing) when the key is not 0-9, *, #, A-D or a-d.
//
//   - key: the key.
//   - rate: the sample rate.
//   - digital: the levels of a digital line (ES 201 235-2 4.2.2: -6
//     dBm0 and -4 dBm0), else -11.5 dBm0 and -9.5 dBm0.
func (g *DtmfGen) Set(key byte, rate int, digital bool) bool {
	if key >= 'a' && key <= 'd' {
		key -= 'a' - 'A'
	}
	i := strings.IndexByte(dtmfKeys, key)
	if i < 0 || key == 0 {
		return false
	}
	*g = DtmfGen{}
	g.lo.SetFreq(dtmfLo[i/4], rate)
	g.hi.SetFreq(dtmfHi[i%4], rate)
	// The high group 2 dB over the low group (the twist).
	g.ampLo, g.ampHi = 6000, 7550
	if digital {
		g.ampLo, g.ampHi = 11330, 14300
	}
	return true
}

// Next returns the next sample of the dual tone.
func (g *DtmfGen) Next() float32 { return g.ampLo*g.lo.Next() + g.ampHi*g.hi.Next() }

// DtmfEvent is what a sample did to DtmfDetect.
type DtmfEvent int

// The events of DtmfDetect.
const (
	DtmfNone DtmfEvent = iota
	DtmfOn             // a key came on (DtmfDetect.Key has it)
	DtmfOff            // the key went
)

// DtmfDetect finds DTMF keys: Goertzel filters on the eight tones over
// blocks (25.6 ms by default), two sets of them half a block apart. A
// key is on after two blocks of it in a row (ES 201 235-4 4.2.2: a
// signal of 40 ms operates it, one of less than 20 ms does not). It is
// off after two blocks in a row that do not hold it, or at a quarter of
// its level. A port of DtmfDetect in dsp/dsp_util.cpp.
type DtmfDetect struct {
	nBlock int
	coef   [8]float32
	s1, s2 [2][8]float32
	energy [2]float32
	n      [2]int // the samples of each set (< 0: not started)
	last   byte   // the key of the last block, 0 if none
	// Key is the key that is on, 0 if none.
	Key    byte
	ref    float32 // the energy of its first block
	misses int     // blocks in a row that do not hold it
}

// Init sets the detector with no key on.
//
//   - rate: the sample rate.
//   - block8k: the block in samples at 8000 Hz (as many ms at rate;
//     205 is usual).
func (d *DtmfDetect) Init(rate, block8k int) {
	*d = DtmfDetect{nBlock: (block8k*rate + 4000) / 8000}
	d.n[1] = -(d.nBlock / 2)
	for k := range 4 {
		d.coef[k] = float32(2 * math.Cos(2*math.Pi*float64(dtmfLo[k])/float64(rate)))
		d.coef[4+k] = float32(2 * math.Cos(2*math.Pi*float64(dtmfHi[k])/float64(rate)))
	}
}

// classify returns the key of a block, 0 if it has none. A block is a
// key when it is not too quiet (-50 dBFS rms), each tone is -40 dBm0 or
// more, the strongest tone of each group is 6 dB over the others of its
// group, the two have 70 per cent of the block's energy, and the high
// tone is within 10.5 dB of the low one in both directions.
//
//   - e: the energy of the block.
//   - p: the Goertzel powers of the eight tones.
//   - hold: the looser test of a key that is on (its tones 30 per
//     cent of the energy, no least level).
func (d *DtmfDetect) classify(e float32, p *[8]float32, hold bool) byte {
	// -40 dBm0 (0 dBm0: an rms of 16024), as a Goertzel power of
	// (rms n)^2 / 2.
	const rms40 = 160.24
	n := float32(d.nBlock)
	floor40 := 0.5 * rms40 * rms40 * n * n
	if !hold && e < n*100*100 {
		return 0
	}
	lo, hi := 0, 4
	for k := 1; k < 4; k++ {
		if p[k] > p[lo] {
			lo = k
		}
		if p[4+k] > p[hi] {
			hi = 4 + k
		}
	}
	for k := range 4 {
		if k != lo && p[k]*4 > p[lo] {
			return 0
		}
		if 4+k != hi && p[4+k]*4 > p[hi] {
			return 0
		}
	}
	share := float32(0.7)
	if hold {
		share = 0.3
	}
	if 2*(p[lo]+p[hi]) < share*n*e {
		return 0
	}
	if !hold && (p[lo] < floor40 || p[hi] < floor40) {
		return 0
	}
	if p[hi] < p[lo]*0.0891 || p[hi] > p[lo]*11.2 {
		return 0
	}
	return dtmfKeys[lo*4+hi-4]
}

// Sample takes one sample. It returns DtmfOn when a key comes on (Key
// has it), DtmfOff when it goes, else DtmfNone.
func (d *DtmfDetect) Sample(x float32) DtmfEvent {
	ev := DtmfNone
	for b := range 2 {
		if d.n[b] < 0 {
			d.n[b]++
			continue
		}
		s1, s2 := &d.s1[b], &d.s2[b]
		for k := range 8 {
			s := x + d.coef[k]*s1[k] - s2[k]
			s2[k], s1[k] = s1[k], s
		}
		d.energy[b] += x * x
		if d.n[b]++; d.n[b] < d.nBlock {
			continue
		}
		var p [8]float32
		for k := range 8 {
			p[k] = s1[k]*s1[k] + s2[k]*s2[k] - d.coef[k]*s1[k]*s2[k]
		}
		e := d.energy[b]
		k := d.classify(e, &p, false)
		switch {
		case d.Key != 0:
			// A block that holds it, at its level: still on.
			if d.classify(e, &p, true) == d.Key && e*4 >= d.ref {
				d.misses = 0
			} else if d.misses++; d.misses >= 2 {
				d.Key = 0
				ev = DtmfOff
			}
		case k != 0 && k == d.last:
			d.Key, d.ref, d.misses = k, e, 0
			ev = DtmfOn
		}
		d.last = k
		*s1, *s2 = [8]float32{}, [8]float32{}
		d.energy[b], d.n[b] = 0, 0
	}
	return ev
}
