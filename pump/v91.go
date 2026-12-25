// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// V.91 in the V.34 pump (the V91_RUN state of dsp/dp_v34.cpp): two
// digital modems, PCM both ways. V.8 agrees on it when both offer it;
// 75 ms after CJ, v34.V91 runs on the 8000 Hz line samples and the
// 9600 Hz side of the pump stops. When the start-up of V.91 fails
// (8.3/V.91), V.34 goes on from phase 2.
//
// What offers V.91: +MS=V91 always (the caller too); +MS=V90 or V92
// only for the answerer with S117=0, as the C++ modem on a digital
// line.

// v91Part is the state of V.91.
type v91Part struct {
	v91On bool // V.8 agreed on V.91
	v91m  v34.V91
}

// v91Offer tells whether the pump offers V.91 in V.8.
//
//   - cfg: the configuration of the pump.
func v91Offer(cfg *Config) bool {
	if hooks.V91.Off {
		return false
	}
	switch cfg.ID {
	case V91:
		return true
	case V90, V92, K56, X2:
		// (K56flex and x2 offer V.90 too)
		return cfg.PcmEnd == 0 && !cfg.Caller
	}
	return false
}

// v91Init sets the part up when the pump is made.
func (p *v34Pump) v91Init() {
	p.v91m.GetBits = p.getBits
	p.v91m.PutBits = p.putBits
	p.v91m.Logf = p.logf
}

// v91Start starts V.91 after V.8.
func (p *v34Pump) v91Start() {
	h := &hooks.V91
	side := 0
	if p.caller {
		side = 1
	}
	p.logf("V.8: V.91")
	p.v91m.Init(p.law(), p.caller, h.MaxK, h.CC, false, v34.V91Opts{RetrainMs: h.RetrainMs[side], Mute: h.Mute[side]})
	p.setTx(v34TxSilence)
	p.setState(v91Run)
}

// v91Escape goes to V.34 phase 2 when V.91 does not work (8.3/V.91).
func (p *v34Pump) v91Escape() {
	p.logf("V.91 does not work, V.34")
	p.v91On = false
	if p.caller {
		p.startP2(p2cInfo0, 1200)
	} else {
		p.startP2(p2aInfo0, 2400)
	}
}

// v91Sample runs one 8000 Hz line sample of V.91. Its events give the
// connect, a cleardown, or the escape to V.34.
//
//   - x: the received sample.
func (p *v34Pump) v91Sample(x float32) (float32, Status) {
	y, ev := p.v91m.Sample(dsp16(x))
	switch ev {
	case v34.V91Connect:
		return float32(y), p.connectAt(p.v91m.RateTx(), p.v91m.RateRx())
	case v34.V91Fail:
		p.fail = "V.91 failed"
		return 0, Error
	case v34.V91Escape:
		p.v91Escape()
	}
	return float32(y), OK
}
