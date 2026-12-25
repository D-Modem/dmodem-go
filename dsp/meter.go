// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// Goertzel measures the power of one tone over blocks of samples.
type Goertzel struct {
	coef   float32
	s1, s2 float32
	n, Len int
	// Power is the mean square of the tone in the last complete block.
	// A sine of amplitude A gives A^2 / 2.
	Power float32
}

// GoertzelCoef returns the coefficient 2 cos(2 pi freq / rate).
func GoertzelCoef(freq float32, rate int) float32 {
	return float32(2 * math.Cos(2*math.Pi*float64(freq)/float64(rate)))
}

// Init sets the tone and the block length, and clears the state.
//
//   - freq: the tone in Hz.
//   - n: the block length in samples.
//   - rate: the sample rate.
func (g *Goertzel) Init(freq float32, n, rate int) {
	*g = Goertzel{coef: GoertzelCoef(freq, rate), Len: n}
}

// Run adds one sample. It returns true at the end of a block, when
// Power has the value of that block.
func (g *Goertzel) Run(x float32) bool {
	s := x + g.coef*g.s1 - g.s2
	g.s2, g.s1 = g.s1, s
	g.n++
	if g.n < g.Len {
		return false
	}
	l := float32(g.Len)
	g.Power = (g.s1*g.s1 + g.s2*g.s2 - g.coef*g.s1*g.s2) * 2 / (l * l)
	g.s1, g.s2, g.n = 0, 0, 0
	return true
}

// PowerMeter is a single pole power tracker.
type PowerMeter struct {
	alpha float32
	// Power is the running mean of x^2.
	Power float32
}

// Init sets the time constant and sets Power to 0.
//
//   - tc: the time constant in seconds (one sample at the least).
//   - rate: the sample rate.
func (m *PowerMeter) Init(tc float32, rate int) {
	m.alpha = 1 / (tc * float32(rate))
	if m.alpha > 1 {
		m.alpha = 1
	}
	m.Power = 0
}

// Run adds one sample and returns the running mean of x^2.
func (m *PowerMeter) Run(x float32) float32 {
	m.Power += m.alpha * (x*x - m.Power)
	return m.Power
}

// CarrierDetect is a level detector with hysteresis: ON above one
// level, OFF below a lower level.
type CarrierDetect struct {
	OnLevel, OffLevel float32
	On                bool
}

// Init sets the two levels as the amplitudes of tones, and sets OFF.
func (c *CarrierDetect) Init(onAmp, offAmp float32) {
	*c = CarrierDetect{OnLevel: TonePower(onAmp), OffLevel: TonePower(offAmp)}
}

// Run takes the power now. It returns 1 as the carrier comes, -1 as it
// goes, else 0.
func (c *CarrierDetect) Run(p float32) int {
	if !c.On && p > c.OnLevel {
		c.On = true
		return 1
	}
	if c.On && p < c.OffLevel {
		c.On = false
		return -1
	}
	return 0
}

// Circuit109 is the received line signal detector of a pump: ON when a
// slow meter is above the ON level, OFF when a fast meter stays below
// the OFF level for a time. After a dropout in data it can require the
// signal for a time before ON (holdOn).
type Circuit109 struct {
	slow, fast  PowerMeter
	cd          CarrierDetect
	rate        int
	endN, backN int
}

// Init sets the levels (as tone amplitudes) and the meters.
//
//   - onAmp, offAmp: the ON and OFF levels as tone amplitudes.
//   - rate: the sample rate.
//   - slowTC, fastTC: the time constants of the meters in seconds
//     (0.03 and 0.0012 in most pumps).
func (c *Circuit109) Init(onAmp, offAmp float32, rate int, slowTC, fastTC float32) {
	*c = Circuit109{rate: rate}
	c.slow.Init(slowTC, rate)
	c.fast.Init(fastTC, rate)
	c.cd.Init(onAmp, offAmp)
}

// Run adds one sample of the band passed input.
//
//   - offMs: the time below the OFF level that turns the detector OFF.
//   - holdOn: in data after a dropout: ON only after backMs of signal.
//   - backMs: the time of signal that turns it ON again in data.
//
// It returns 1 as the detector turns ON, -1 as it turns OFF, else 0.
func (c *Circuit109) Run(x float32, offMs int, holdOn bool, backMs int) int {
	c.slow.Run(x)
	if c.fast.Run(x) < c.cd.OffLevel {
		c.endN++
	} else {
		c.endN = 0
	}
	p := c.slow.Power
	// ON to OFF on the fast meter alone.
	if c.cd.On {
		if c.endN >= offMs*c.rate/1000 {
			p = 0
		} else if p < c.cd.OffLevel {
			p = c.cd.OffLevel
		}
	}
	if c.cd.On && p == 0 {
		c.slow.Power = 0
	}
	if holdOn && !c.cd.On {
		if p > c.cd.OnLevel {
			c.backN++
		} else {
			c.backN = 0
		}
		if c.backN < backMs*c.rate/1000 {
			p = 0
		}
	} else {
		c.backN = 0
	}
	return c.cd.Run(p)
}

// On tells whether the detector is ON.
func (c *Circuit109) On() bool { return c.cd.On }

// Preset sets the detector ON and both meters at the power p: the
// start of data, with the line signal at its level.
func (c *Circuit109) Preset(p float32) {
	c.slow.Power, c.fast.Power = p, p
	c.cd.On = true
}

// DBm0Power is the mean square of a sine of 0 dBm0 in the modem's
// linear samples (DP_DBM0_POWER of the C++ modem).
const DBm0Power = 2.49e8
