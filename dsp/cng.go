// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// CngDetect finds a calling tone that an answerer hears: a fax
// machine's CNG (T.30 4.2: 1100 Hz, 0.5 s on, 3 s off), or with another
// frequency the V.25 calling tone of a data modem. It is a port of
// CngDetect (dsp/dsp_util.cpp).
//
// It works on blocks of 20 ms. A block is on when freq - 25, freq or
// freq + 25 Hz has 60 per cent of its energy, less what an answer tone
// (2100 Hz, our own in an echo) has, and that rest is not too quiet. A
// burst is a run of 0.36 to 0.8 s of blocks on (one block off is a
// dropout) that ends. A run of 0.2 to 0.36 s is a burst cut short: a
// caller that stops its tone when it hears the answer tone.
type CngDetect struct {
	g      [4]Goertzel // freq - 25, freq, freq + 25; 2100 Hz
	energy float32
	n, len int
	run    int // blocks on in the run
	drop   int // blocks off since
	// Bursts counts the bursts heard.
	Bursts int
	// Cut counts the bursts cut short.
	Cut int
}

// The block and the runs of CngDetect, in blocks of 20 ms.
const (
	cngBlockMs = 20
	cngGap     = 300 / cngBlockMs
	cngRunCut  = 200 / cngBlockMs
	cngRunMin  = 360 / cngBlockMs
	cngRunMax  = 800 / cngBlockMs
)

// Init starts the detector with nothing heard.
//
//   - rate: the sample rate.
//   - freq: the tone in Hz (0: 1100, CNG).
func (c *CngDetect) Init(rate, freq int) {
	if freq == 0 {
		freq = 1100
	}
	*c = CngDetect{len: rate * cngBlockMs / 1000, drop: cngGap}
	for k, f := range []int{freq - 25, freq, freq + 25, 2100} {
		c.g[k].Init(float32(f), c.len, rate)
	}
}

// Sample takes a sample of the line.
func (c *CngDetect) Sample(x float32) {
	c.energy += x * x
	for k := range c.g {
		c.g[k].Run(x)
	}
	if c.n++; c.n < c.len {
		return
	}
	c.block()
	c.n, c.energy = 0, 0
}

// block decides a block. A run ends on its second block off.
func (c *CngDetect) block() {
	e := c.energy / float32(c.len)
	rest := e - c.g[3].Power
	t := max(c.g[0].Power, c.g[1].Power, c.g[2].Power)
	if rest > 100*100 && t > 0.6*rest {
		if c.drop > 1 {
			c.run = 0
		}
		c.drop = 0
		c.run++
		return
	}
	if c.drop++; c.drop == 2 {
		switch {
		case c.run >= cngRunMin && c.run <= cngRunMax:
			c.Bursts++
		case c.run >= cngRunCut && c.run < cngRunMin:
			c.Cut++
		}
		c.run = 0
	}
}

// RunMs returns the ms of the tone in the run that goes on (0 when it is
// off).
func (c *CngDetect) RunMs() int {
	if c.drop > 0 {
		return 0
	}
	return c.run * cngBlockMs
}
