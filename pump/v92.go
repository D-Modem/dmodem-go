// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// V.92's PCM upstream in the V.34 pump, as the digital modem (the
// V92_RUN state of dsp/dp_v34.cpp). Our INFO1d offers it (bit 70), or
// our INFO0d asks for V.92's short phase 2, which goes on to it. When
// the analogue modem's INFO1a asks for it (symbol rate 6 both ways),
// phases 3 and 4 and the data mode run in v34.V92Up on the 8000 Hz line
// samples: the 9600 Hz side of the pump stops. The echo canceller runs
// on the 8000 Hz samples too.
//
// A failure before the data mode retrains to V.34 upstream (V.90), with
// no offer of PCM upstream from then on; with the prefilter and an
// INFO1a without the z1 and p2 sections, once more without the
// prefilter first.

// v92upPart is the state of the PCM upstream.
type v92upPart struct {
	pcmupOK    bool // we offer PCM upstream
	pcmupPlain bool // the next one goes without the prefilter
	short2OK   bool // we ask for the short phase 2
	short2     bool // and both asked for it
	ia92       v34.V92Info1a
	v92u       v34.V92Up
}

// v92upInit sets the part up when the pump is made.
func (p *v34Pump) v92upInit() {
	p.pcmupOK = !hooks.V92Up.NoPcmUp
	p.short2OK = !hooks.V92Up.NoShort2
	p.v92u.GetBits = p.getBits
	p.v92u.PutBits = p.putBits
	p.v92u.Logf = p.logf
}

// v92Start starts V.92's PCM upstream after its INFO1a.
func (p *v34Pump) v92Start() Status {
	h := &hooks.V92Up
	opts := v34.V92UpOpts{
		NoPrefilter: h.NoPrefilter,
		RenegMs:     h.RenegMs, RenegDrn: h.RenegDrn,
		FpeMs: h.FpeMs, FpeDrn: h.FpeDrn,
	}
	p.v92u.Init(p.law(), &p.ia92, opts)
	// (the data frame alignment of QTS)
	p.v92u.SetClock(p.v90tx.Clock())
	if p.pcmupPlain {
		p.v92u.SetPlain()
	}
	p.logf("INFO1a: V.92 PCM upstream")
	p.setTx(v34TxSilence)
	p.prxOn = false
	p.prx.On = false
	p.ec.On = false
	p.setState(v92Run)
	return OK
}

// v92Sample runs one 8000 Hz line sample of the PCM upstream: the echo
// canceller (its training while the analogue modem is silent), then
// V92Up. Its events give the connect, the new rates, or a retrain.
//
//   - x: the received sample.
func (p *v34Pump) v92Sample(x float32) (float32, Status) {
	u := &p.v92u
	// (the handshake does not run here)
	p.linkReqPoll()
	if p.mohReqTest(); p.state != v92Run {
		return 0, OK
	}
	p.ecSchedule()
	e := &p.ec
	if e.On && !e.Bypass {
		x = e.Run(p.lastTx, x)
	}
	// for the design: what the codec quantizes with the analogue
	// modem's signal, and what the canceller leaves of it
	u.PfEcho, u.PfEchoRes = 0, 0
	if e.On && !e.Bypass && e.Judged {
		u.PfEcho = math.Sqrt(float64(e.PwEst))
		u.PfEchoRes = u.PfEcho * math.Sqrt(float64(e.PwErr+1)/float64(e.PwRx+1))
	}
	y, ev := u.Sample(dsp16(x))
	p.lastTx = float32(y)
	switch ev {
	case v34.V92Connect:
		p.setRates(u.RateTx(), u.RateRx())
		p.mohEnd = 0
		p.mohBacked = false
		if p.retraining && p.connected {
			p.retraining = false
			p.logf("V.92 retrained, %d/%d", u.RateTx(), u.RateRx())
			return float32(y), OK
		}
		p.retraining = false
		p.connected = true
		return float32(y), p.connectAt(u.RateTx(), u.RateRx())
	case v34.V92Reneg:
		p.setRates(u.RateTx(), u.RateRx())
		p.logf("V.92 renegotiated, %d/%d", u.RateTx(), u.RateRx())
	case v34.V92Fail, v34.V92Retrain:
		// before data, V.34 upstream next time (with the prefilter
		// and p1 and z2 alone in INFO1a: once more without it)
		switch {
		case !u.Connected && ev == v34.V92Fail && u.PfOn && u.Ia.Sections == 0 && !p.pcmupPlain:
			p.pcmupPlain = true
			p.logf("PCM upstream once more, without the prefilter")
		case !u.Connected:
			p.pcmupOK = false
			p.logf("no PCM upstream offer from now on")
		}
		why := "V.92 PCM upstream failed"
		if ev == v34.V92Retrain {
			why = "tone A"
		}
		p.retrain(why)
		if ev == v34.V92Retrain {
			p.rtHeard = true
		}
	}
	return float32(y), OK
}

// dsp16 rounds x to a 16-bit sample.
func dsp16(x float32) int16 {
	return int16(min(max(math.RoundToEven(float64(x)), -32768), 32767))
}
