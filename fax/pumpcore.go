// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// pumpCore has what the data pumps of this package share (V.29
// FastPOS, the 4-wire leased line): the configuration, the state and
// its time, the log, and the bits to and from the link. It is the
// counterpart of pump.Base for the pumps that use the fax modulations.
type pumpCore struct {
	cfg   *pump.Config
	name  string
	state int
	count int // samples in the state
	total int // samples since the start
	bit   [1]byte

	timeout     int // the end of the handshake (total, S7)
	carrierLoss int // samples without carrier that end the call (S10)
	carrierRun  int // >0 samples with carrier, <0 without
}

// setup fills the core from the configuration.
//
//   - cfg: the configuration of the pump (a rate of 0 becomes 8000).
//   - name: the name of the pump for the log.
func (c *pumpCore) setup(cfg *pump.Config, name string) {
	if cfg.Rate == 0 {
		cfg.Rate = 8000
	}
	c.cfg = cfg
	c.name = name
	s7 := cfg.Timeout
	if s7 <= 0 {
		s7 = 50
	}
	s10 := cfg.CarrierLoss
	if s10 <= 0 {
		s10 = 14
	}
	c.timeout = s7 * cfg.Rate
	c.carrierLoss = s10 * cfg.Rate / 10
}

// carrierTick counts a sample with or without the far end's carrier.
func (c *pumpCore) carrierTick(on bool) {
	switch {
	case on && c.carrierRun > 0:
		c.carrierRun++
	case on:
		c.carrierRun = 1
	case c.carrierRun < 0:
		c.carrierRun--
	default:
		c.carrierRun = -1
	}
}

// overLimit tells that the call must end: in data the carrier was lost
// for S10, else the handshake took S7.
//
//   - inData: the pump is in data.
func (c *pumpCore) overLimit(inData bool) bool {
	if inData {
		if -c.carrierRun >= c.carrierLoss {
			c.logf("carrier lost")
			return true
		}
		return false
	}
	if c.total >= c.timeout {
		c.logf("handshake timeout in state %d", c.state)
		return true
	}
	return false
}

// Name returns the name of the modulation for the log.
func (c *pumpCore) Name() string { return c.name }

// Hangup ends the call at once: there is no cleardown.
func (c *pumpCore) Hangup() int { return 0 }

// logf writes a line of the log.
func (c *pumpCore) logf(format string, args ...any) {
	if c.cfg.Log != nil {
		c.cfg.Log(c.name + ": " + fmt.Sprintf(format, args...))
	}
}

// ms returns the samples in ms milliseconds.
func (c *pumpCore) ms(ms int) int { return dsp.MsToSamples(ms, c.cfg.Rate) }

// setState goes to state s and counts from 0.
func (c *pumpCore) setState(s int) { c.state, c.count = s, 0 }

// getBit returns the next bit of the link (a one when there is none).
func (c *pumpCore) getBit() int {
	c.bit[0] = 1
	if c.cfg.Source != nil {
		c.cfg.Source.GetBits(c.bit[:])
	}
	return int(c.bit[0] & 1)
}

// putBit gives a received bit to the link.
func (c *pumpCore) putBit(bit int) {
	if c.cfg.Sink != nil {
		c.bit[0] = byte(bit & 1)
		c.cfg.Sink.PutBits(c.bit[:])
	}
}

// tick counts one sample.
func (c *pumpCore) tick() {
	c.count++
	c.total++
}
