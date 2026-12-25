// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/dsp"
)

// sampler is what a pump gives to Base.loop: one sample in and one out.
type sampler interface {
	// sample takes one received sample and returns the sample to send.
	sample(x float32) (float32, Status)
	// inData tells that the handshake is over: the carrier is watched
	// and the time limit of the handshake no longer applies.
	inData() bool
}

// Base has the parts that all pumps share.
type Base struct {
	cfg    *Config
	name   string
	rate   int
	caller bool
	rt     *Runtime

	state int // the pump's state
	count int // samples in the state
	total int // samples since the start

	timeout     int // the end of the handshake, in samples (total)
	carrierLoss int // samples without carrier that end the call
	carrierRun  int // >0 samples with carrier, <0 without

	txRate, rxRate int
	scratch        [4]byte  // bits to and from the link layer, without allocation
	charBits       [11]byte // one character in 8N1, without allocation
	snr            float32  // the receiver's SNR in dB, for the statistics
	stats          Stats    // the rest of the statistics (stats.go)
	// drop holds the receiver through a short drop of the line signal
	// in data (the QAM pumps)
	drop dsp.LevelDropHold
}

// setup fills Base from the configuration.
//
//   - cfg: the configuration of the pump.
//   - name: the name of the pump for the log.
func (b *Base) setup(cfg *Config, name string) {
	b.cfg = cfg
	b.name = name
	b.rate = cfg.Rate
	b.caller = cfg.Caller
	b.rt = cfg.Runtime
	s7 := cfg.Timeout
	if s7 <= 0 {
		s7 = 50
	}
	s10 := cfg.CarrierLoss
	if s10 <= 0 {
		s10 = 14
	}
	b.timeout = s7 * b.rate
	b.carrierLoss = s10 * b.rate / 10
}

// Name returns the name of the pump.
func (b *Base) Name() string { return b.name }

// Rates returns the rates of the connection.
func (b *Base) Rates() (tx, rx int) { return b.txRate, b.rxRate }

// SNR returns the receiver's signal to noise ratio in dB.
func (b *Base) SNR() float32 { return b.snr }

// Hangup does nothing by default: the pump needs no time to end.
func (b *Base) Hangup() int { return 0 }

// logf writes one debug line if the configuration has a log.
func (b *Base) logf(format string, args ...any) {
	if b.cfg.Log != nil {
		b.cfg.Log("%s: %s", b.name, fmt.Sprintf(format, args...))
	}
}

// ms returns the number of samples in ms milliseconds.
func (b *Base) ms(ms int) int { return dsp.MsToSamples(ms, b.rate) }

// msInState returns the time in the state in milliseconds.
func (b *Base) msInState() int { return int(int64(b.count) * 1000 / int64(b.rate)) }

// setState goes to state s and counts from 0.
func (b *Base) setState(s int) {
	b.logf("state %d -> %d at %d ms", b.state, s, int64(b.total)*1000/int64(b.rate))
	b.state = s
	b.count = 0
}

// carrierTick counts a sample with or without carrier.
func (b *Base) carrierTick(on bool) {
	switch {
	case on && b.carrierRun > 0:
		b.carrierRun++
	case on:
		b.carrierRun = 1
	case b.carrierRun < 0:
		b.carrierRun--
	default:
		b.carrierRun = -1
	}
}

// setRates sets the rates of the connection, without a new Connect (a
// retrain or a renegotiation).
func (b *Base) setRates(tx, rx int) {
	b.txRate, b.rxRate = tx, rx
	if b.rt != nil {
		b.rt.RateSets += 2
	}
}

// rateLimit returns the highest rate in bit/s that the pump may use:
// Config.MaxRate (+MS), capped by the rate shift of MNP 10
// (Runtime.RateCap). 0 means no limit.
func (b *Base) rateLimit() int {
	r := b.cfg.MaxRate
	if b.rt != nil && b.rt.RateCap > 0 && (r <= 0 || b.rt.RateCap < r) {
		r = b.rt.RateCap
	}
	return r
}

// connectAt sets the rates of the connection and returns Connect.
func (b *Base) connectAt(tx, rx int) Status {
	b.setRates(tx, rx)
	b.logf("connect %d/%d", tx, rx)
	return Connect
}

// handOver asks for the pump id and returns ChangeDP.
//
//   - id: the next pump.
//   - ansSent: the answer tone was sent; the next pump skips it.
func (b *Base) handOver(id ID, ansSent bool) Status {
	if ansSent {
		b.rt.AnsSent = true
	}
	b.rt.Requested = id
	return ChangeDP
}

// getBits fills bits with the data bits to send (ones if there is no
// source).
func (b *Base) getBits(bits []byte) {
	if b.cfg.Source == nil {
		for i := range bits {
			bits[i] = 1
		}
		return
	}
	b.cfg.Source.GetBits(bits)
}

// putBits gives received data bits to the sink.
func (b *Base) putBits(bits []byte) {
	if b.cfg.Sink != nil {
		b.cfg.Sink.PutBits(bits)
	}
}

// toLink gives the DTE a line, one character at a time in 8N1 (the
// pumps whose calls carry plain characters: Contact ID, SMS).
//
//   - s: the line.
func (b *Base) toLink(s string) {
	c := &b.charBits
	for i := range len(s) {
		c[0], c[1], c[10] = 1, 0, 1
		for k := range 8 {
			c[2+k] = s[i] >> k & 1
		}
		b.putBits(c[:])
	}
}

// dteChar returns the next character of the DTE from the 8N1 bits of
// the link (its idle ones one at a time), -1 for none.
func (b *Base) dteChar() int {
	one := b.charBits[:1]
	b.getBits(one)
	if one[0]&1 != 0 {
		return -1
	}
	bits := b.charBits[:9]
	b.getBits(bits)
	c := 0
	for k := range 8 {
		c |= int(bits[k]&1) << k
	}
	return c
}

// loop runs s on each sample of a block. It checks the time limit of
// the handshake and the loss of the carrier in data. It returns the
// first status other than OK, at the end of the block; a ChangeDP or an
// Error ends the block at once, and the rest of out is silent.
func (b *Base) loop(s sampler, in, out []int16) Status {
	clear(out)
	ret := OK
	for i, x := range in {
		y, r := s.sample(float32(x))
		if r == ChangeDP || r == Error {
			return r
		}
		if r != OK {
			ret = r
		}
		if s.inData() {
			if -b.carrierRun >= b.carrierLoss {
				b.logf("carrier lost")
				return Error
			}
		} else if b.total >= b.timeout {
			b.logf("handshake timeout in state %d", b.state)
			return Error
		}
		out[i] = dsp.Clip16(y)
		b.count++
		b.total++
	}
	return ret
}
