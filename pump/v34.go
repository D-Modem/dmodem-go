// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
)

// The V.34 pump, as dsp/dp_v34.cpp of the C++ modem: V.8, then the V.34
// start-up and data mode when both modems have V.34, else a hand-over to
// the modulation that V.8 agreed on. It runs at 9600 Hz, through sample
// rate converters on an 8000 Hz line.
//
// This part of the port has V.8. The V.34 start-up comes next; until
// then our CM and JM do not offer V.34, so V.8 agrees on V.32bis or a
// slower modulation.

// The states of the V.34 pump that are ported.
const (
	// V.8 answerer
	v8aSilence = iota
	v8aAnsam
	v8aJM
	v8aGap
	// V.8 caller
	v8cAnsWait // (the call progress of the C++ modem: an answer tone)
	v8cListen  // is the answer tone ANSam?
	v8cWait
	v8cCM
	v8cCJ
	v8cGap
)

// The transmitter's modes.
const (
	v34TxSilence = iota
	v34TxAnsam
	v34TxFsk
)

// The time limits of V.8, in ms.
const (
	v8AnsWaitMs = 200  // the answerer's silence before ANSam (8.2/V.8)
	v8CMWaitMs  = 5000 // the answerer waits this long for a CM
	v8JMWaitMs  = 5000 // the caller waits this long for a JM
	v8ListenMs  = 500  // the caller looks at the answer tone this long
	v8CMStartMs = 1000 // the caller's CM starts after this much of ANSam
	v8GapMs     = 75   // the silence after CJ (8.1.2 and 8.2.3/V.8)
)

// v34Pump is the V.34 pump.
type v34Pump struct {
	Base
	v8Part
	id    ID
	state int
	count int // samples in the state, at 9600 Hz
	total int // samples since the start, at 9600 Hz
	txm   int
	txN   int // samples in the transmitter's mode
	up    dsp.Resampler
	down  dsp.Resampler
	fifo  []float32
	// ansAt is the sample (total) where the caller heard the answer
	// tone.
	ansAt int
	ansG  dsp.Goertzel
	ansN  int // 20 ms blocks of the answer tone in a row
}

func init() { Register(newV34, V8, V34) }

// newV34 makes the V.34 pump: V.8 first.
func newV34(cfg *Config) (Pump, error) {
	p := &v34Pump{id: cfg.ID}
	p.setup(cfg, "V34")
	if err := p.up.Init(6, 5); err != nil {
		return nil, err
	}
	if err := p.down.Init(5, 6); err != nil {
		return nil, err
	}
	// Two samples in the FIFO, so that it never runs dry.
	p.fifo = make([]float32, 2, 8)
	opts := v8Opts{caller: cfg.Caller, only: !p.rt.V32Automode, noV34: true}
	p.init(opts, v34Srate)
	p.adaptive = !cfg.Caller && p.rt.Adaptive
	p.ansG.Init(v8AnsHz, v34Srate/50, v34Srate)
	if cfg.Caller {
		p.state = v8cAnsWait
	} else {
		p.state = v8aSilence
	}
	p.txm = v34TxSilence
	p.logf("create %s", side(cfg.Caller))
	return p, nil
}

// Process runs a block of 8000 Hz line samples: the pump runs at 9600
// Hz in between.
func (p *v34Pump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *v34Pump) inData() bool { return false }

// sample takes one line sample and returns the sample to send: six
// samples at 9600 Hz for each five at 8000 Hz.
func (p *v34Pump) sample(x float32) (float32, Status) {
	var up, down [2]float32
	ret := OK
	n := p.up.Run(x, &up)
	for k := 0; k < n; k++ {
		y, r := p.sample9600(up[k])
		if r == ChangeDP || r == Error {
			return 0, r
		}
		if r != OK {
			ret = r
		}
		if p.down.Run(y, &down) > 0 && len(p.fifo) < 8 {
			p.fifo = append(p.fifo, down[0])
		}
	}
	var y float32
	if len(p.fifo) > 0 {
		y = p.fifo[0]
		p.fifo = append(p.fifo[:0], p.fifo[1:]...)
	}
	return y, ret
}

// sample9600 runs the pump for one sample at 9600 Hz.
func (p *v34Pump) sample9600(x float32) (float32, Status) {
	r := p.handshake()
	if r == ChangeDP || r == Error {
		return 0, r
	}
	y := float32(dsp.Clip16(p.txSample()))
	p.rxSample(x)
	p.count++
	p.total++
	return y, r
}

// ms returns the samples at 9600 Hz in ms milliseconds.
func (p *v34Pump) ms(ms int) int { return dsp.MsToSamples(ms, v34Srate) }

// setState goes to state s and counts from 0.
func (p *v34Pump) setState(s int) {
	p.logf("state %d -> %d at %d ms", p.state, s, p.total*1000/v34Srate)
	p.state = s
	p.count = 0
}

// setTx sets the transmitter's mode.
func (p *v34Pump) setTx(m int) {
	p.txm = m
	p.txN = 0
}

// txSample returns the next sample to send.
func (p *v34Pump) txSample() float32 {
	var y float32
	switch p.txm {
	case v34TxAnsam:
		y = p.ansamSample(p.txN)
	case v34TxFsk:
		y = p.fskSample()
	}
	p.txN++
	return y
}

// rxSample takes one received sample at 9600 Hz.
func (p *v34Pump) rxSample(x float32) {
	switch p.state {
	case v8cAnsWait:
		// The call progress of the C++ modem starts the pump on an
		// answer tone: 3 blocks of 20 ms of 2100 Hz.
		if p.ansG.Run(x) {
			if p.ansG.Power > v8AAMinAmp*v8AAMinAmp/2 {
				p.ansN++
			} else {
				p.ansN = 0
			}
		}
		return
	}
	p.v8Part.rxSample(x, p.state == v8cListen, p.state == v8aJM)
}

// fallback goes to another modulation when V.34 does not come: back to
// the low speed modulation that V.8 ran for, Bell 212A after a 2225 Hz
// answer tone, else V.32bis (automode).
//
//   - why: the reason, for the log.
func (p *v34Pump) fallback(why string) Status {
	if p.opts.hdx {
		p.logf("%s: no V.34 half-duplex", why)
		return Error
	}
	if p.opts.low != 0 {
		return p.v8Back(why)
	}
	if p.caller && p.rt.AnswerTone == AnsTone2225 {
		p.logf("%s, Bell answer tone: Bell 212A", why)
		return p.handOver(Bell212A, false)
	}
	p.logf("%s, falling back to V.32bis", why)
	p.rt.V32Automode = true
	return p.handOver(V32bis, !p.caller)
}

// v8Back goes back to the low speed modulation that V.8 ran for, its
// pump without V.8.
func (p *v34Pump) v8Back(why string) Status {
	p.logf("%s: back to %v without V.8", why, p.opts.low)
	return p.handOver(p.opts.low, false)
}

// v8Handover goes to the modulation that V.8 agreed on without V.34,
// 75 ms after CJ: its pump sends its first signal at once.
func (p *v34Pump) v8Handover() Status {
	p.rt.AfterV8 = !p.caller || p.dp == V21 || p.dp == V23
	switch {
	case !p.caller:
		p.rt.AnsSent = true
	case p.dp == V32bis:
		p.rt.V32Automode = true
	}
	p.logf("V.8 agreed on %v", p.dp)
	return p.handOver(p.dp, false)
}

// handshake runs the state machine for one sample at 9600 Hz.
func (p *v34Pump) handshake() Status {
	c := p.count
	switch p.state {
	// V.8 answerer
	case v8aSilence:
		// V.8's 0.2 s at least (8.2/V.8).
		if c >= p.ms(v8AnsWaitMs) {
			p.setState(v8aAnsam)
			p.setTx(v34TxAnsam)
		}
	case v8aAnsam:
		switch {
		case p.ok && p.adaptive && p.faxCall():
			p.logf("V.8: a fax call's CM")
			return Fax
		case p.ok:
			p.dp = 0
			if !p.remoteV34() || p.opts.noV34 {
				// JM (what both have), CJ, then the best of it.
				p.dp = p.choice()
				if p.dp == 0 {
					return p.fallback("no common modulation in CM")
				}
			}
			p.setState(v8aJM)
			p.makeMsg()
			p.startFsk()
			p.setTx(v34TxFsk)
		case p.aaBlocks >= 10:
			return p.fallback("V.32 caller")
		case c >= p.ms(v8CMWaitMs):
			// A caller silent through ANSam: a V.32, V.22, V.21 or
			// Bell 103 modem that waits for its own answer tone, or
			// a fax machine.
			return p.fallback("no CM")
		}
	case v8aJM:
		if p.cj {
			p.setState(v8aGap)
			p.setTx(v34TxSilence)
		}
	case v8aGap:
		if c >= p.ms(v8GapMs) && p.dp != 0 {
			return p.v8Handover()
		}
	// V.8 caller
	case v8cAnsWait:
		if p.ansN >= 3 {
			p.ansAt = p.total
			p.setState(v8cListen)
		}
	case v8cListen:
		// A forced low speed caller: a tone that ends before 500 ms
		// is ANS, and the answerer's modulation comes at once.
		if p.opts.low != 0 && p.ansGone >= p.ms(20) {
			return p.v8Back("answer tone ended")
		}
		if c >= p.ms(v8ListenMs) {
			d := p.ansAmDepth()
			p.logf("answer tone AM depth %.2f", d)
			if d < 0.1 {
				return p.fallback("answer tone is not ANSam")
			}
			p.setState(v8cWait)
		}
	case v8cWait:
		if p.total-p.ansAt >= p.ms(v8CMStartMs) {
			p.setState(v8cCM)
			p.makeMsg()
			p.startFsk()
			p.setTx(v34TxFsk)
		}
	case v8cCM:
		// Finish the octet, then CJ.
		if p.ok && p.fsk.Edge() && p.tx.pos%10 == 0 {
			p.dp = 0
			if !p.remoteV34() || p.opts.noV34 {
				p.dp = p.choice()
				if p.dp == 0 {
					return p.fallback("no common modulation in JM")
				}
			}
			p.setState(v8cCJ)
			p.tx.makeCJ()
			p.repeat = false
		} else if c >= p.ms(v8JMWaitMs) {
			return p.fallback("no JM")
		}
	case v8cCJ:
		if p.tx.done() && p.fsk.Edge() {
			p.setState(v8cGap)
			p.setTx(v34TxSilence)
		}
	case v8cGap:
		// 75 ms without signal after CJ, then the modulation
		// (8.1.2/V.8).
		if c >= p.ms(v8GapMs) && p.dp != 0 {
			return p.v8Handover()
		}
	}
	return OK
}
