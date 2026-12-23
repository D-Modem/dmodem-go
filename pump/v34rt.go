// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// Retrains (11.5/V.34) and rate renegotiations (11.6/V.34). This is a
// port of V34Retrain of dsp/dp_v34.cpp, without V.90, modem-on-hold and
// the cleardown (11.7/V.34).
//
// A retrain: silence for 70 ms, then phase 2 again from tone A or B
// (the INFO0 frames stand), the probing, and phases 3 and 4. The other
// modem answers in the same way when it hears the tone or loses the
// data signal. The link layer goes on: there is no new Connect.
//
// A rate renegotiation: S, S-bar, TRN, then MP with the new rate that we
// can receive, MP', E and data. The equalizers stay as they are.

// The constants of retrains and renegotiations.
const (
	rtTimeouts    = 2  // retrains again after one that timed out
	info1Retrains = 4  // retrains for a lost INFO1c in a row
	rtSilenceMs   = 70 // the silence at the start of a retrain
	rtWaitMs      = 15000
	// The data mode's mse (signal point spacing 2): what a rate runs at
	// with a margin, what calls for a lower rate, and the most that the
	// next higher rate may expect.
	rnTarget = 0.12
	rnDown   = 0.2
	rnUp     = 0.08
)

// rtPart holds the state of retrains and renegotiations.
type rtPart struct {
	rtG, ownG, mateG dsp.Goertzel // the remote's tone, ours, 1800 Hz
	rtHP             [2]dsp.Biquad
	rtE              float32
	rtBlocks         int
	rtHeard          bool // the remote's tone has been there a while
	rtSince          int  // where the blocks that made it heard began
	rtInfo0          int  // the remote's INFO0a in a retrain: 1 in, 2 answered
	retraining       bool // back to data mode without a new Connect
	retrains         int
	rtTimeouts       int
	info1Retrains    int
	renegotiating    bool
	renegs           int
	rnMax            int // the most rate N that a renegotiation asks for
	rnHi, rnLo       int // data mode: samples with an mse for a lower, a higher rate
	mseGood          float32
	deadline         int // the end of a retrain or renegotiation (total; 0: none)
	// tests: our own retrain or renegotiation (to renegTo) this far
	// into the data mode, in samples
	retrainAt, renegAt, renegTo int
	renegTest                   bool
}

// rtInit sets the detectors of the remote's tone up, and the tests'
// retrain and renegotiation from hooks.
func (p *v34Pump) rtInit() {
	remote, own := float32(1200), float32(2400)
	if p.caller {
		remote, own = own, remote
	}
	p.rtG.Init(remote, v34.ProbePeriod, v34Srate)
	p.ownG.Init(own, v34.ProbePeriod, v34Srate)
	p.mateG.Init(1800, v34.ProbePeriod, v34Srate)
	p.rtHP[0].Highpass(v34.ProbeHPHz, 0.5412, v34Srate)
	p.rtHP[1].Highpass(v34.ProbeHPHz, 1.3066, v34Srate)
	p.retrainAt = p.ms(hooks.V34RetrainMs)
	if hooks.V34RenegTo > 0 {
		p.renegAt, p.renegTo = p.ms(hooks.V34RenegMs), hooks.V34RenegTo
	}
}

// rtTone takes one received sample for the detector of the remote's
// tone A or B in data mode: nearly all the power in its bin (data
// spreads over some 20 bins). The echo of our own tone and 1800 Hz (the
// Agere, Broadcom and HSF modems send it with tone A) do not count.
func (p *v34Pump) rtTone(x float32) {
	// (a strong tone under 200 Hz must not count in the energy)
	x = p.rtHP[1].Run(p.rtHP[0].Run(x))
	p.rtE += x * x
	p.ownG.Run(x)
	p.mateG.Run(x)
	if !p.rtG.Run(x) {
		return
	}
	all := p.rtE/v34.ProbePeriod - p.ownG.Power
	e := max(all-p.mateG.Power, 0)
	p.rtE = 0
	p.rtBlocks = count(all > dsp.TonePower(150) && p.rtG.Power > 0.6*e, p.rtBlocks)
	if p.rtBlocks >= 5 && !p.rtHeard {
		p.rtHeard = true
		p.rtSince = p.total - p.rtBlocks*v34.ProbePeriod
		p.logf("tone %s heard", map[bool]string{true: "A", false: "B"}[p.caller])
	}
}

// moveDeadline sets the end of a retrain or renegotiation ms
// milliseconds (and extra samples) from now. The pump checks it in
// place of the handshake's timeout.
func (p *v34Pump) moveDeadline(ms, extra int) {
	p.deadline = p.total + p.ms(ms) + extra
	p.Base.timeout = math.MaxInt
}

// probeRearm starts phase 2's probing again: the tone and probe
// detectors, and the analysis of L1 and L2.
func (p *v34Pump) probeRearm() {
	tone := float32(1200)
	if p.caller {
		tone = 2400
	}
	p.toneG.Init(tone, v34.ProbePeriod, v34Srate)
	p.toneBlocks, p.quietBlocks, p.probeBlocks = 0, 0, 0
	p.probe.Init()
	p.l1Start = 0
	p.moveDeadline(rtWaitMs, 0)
}

// retrain starts a retrain. It returns OK.
//
//   - why: the reason, for the log.
func (p *v34Pump) retrain(why string) Status {
	p.retrains++
	p.logf("retrain %d (%s)", p.retrains, why)
	p.fail = why
	p.retraining = true
	p.renegotiating = false
	p.prxOn = false
	p.setTx(v34TxSilence)
	p.ec.On = false
	// the control channel as after INFO0
	rx := float32(1200)
	if p.caller {
		rx = 2400
	}
	p.ccr.init(rx)
	p.ccr.snap = true
	p.cctx.pos = len(p.cctx.b)
	p.ccRev, p.ccMarks, p.ccSym = false, false, 0
	p.evInfo1, p.evRev = false, false
	p.rtInfo0 = 0
	p.info0Sent, p.info0Rep = 0, 0
	p.info0Rec, p.info0Recovered = false, false
	p.rtd = 0
	p.probeRearm()
	p.rtBlocks, p.rtHeard, p.rtSince = 0, false, 0
	p.lost, p.bad = 0, 0
	p.setState(rtSilence)
	return OK
}

// info1Retrain retrains for a lost INFO1c, at most info1Retrains times
// in a row: then the call ends.
//
//   - why: the reason, for the log.
func (p *v34Pump) info1Retrain(why string) Status {
	if p.info1Retrains >= info1Retrains {
		p.logf("%d retrains for INFO1c, giving up", p.info1Retrains)
		p.fail = why
		return Error
	}
	p.info1Retrains++
	return p.retrain(why)
}

// rateFloor returns the least rate N that we may receive at.
func (p *v34Pump) rateFloor() int {
	if p.prxOn {
		return v34.MinRate(p.prx.Baud)
	}
	return v34.MinRate(p.baudRx)
}

// renegRate returns the rate N to receive at after a renegotiation,
// from the data mode's mse. A step of 2400 bit/s takes about 3 dB per
// bit per symbol.
//
//   - up: < 0 lower (as many steps as the mse asks for, at least one),
//     > 0 one higher, 0 what the mse asks for (the remote started it).
func (p *v34Pump) renegRate(up int) int {
	step := 3 * 2400 / float64(v34.SymbolRate(p.prx.Baud))
	mse := float64(p.prx.MSE)
	n := p.rateRx / 2400
	if up > 0 || (up == 0 && mse*math.Pow(10, step/10) < rnUp) {
		if n < p.rnMax {
			return n + 1
		}
		return n
	}
	if up < 0 || mse > rnDown {
		k := int(math.Ceil(10 * math.Log10(mse/rnTarget) / step))
		n -= max(k, 1)
	}
	return max(n, p.rateFloor())
}

// renegotiate starts a rate renegotiation, ours or in answer to the
// remote's S.
//
//   - why: the reason, for the log.
//   - n: the most rate N that we receive from now.
func (p *v34Pump) renegotiate(why string, n int) {
	p.renegs++
	p.logf("renegotiation %d (%s): receive at most %d, mse %.3f", p.renegs, why, n*2400, p.prx.MSE)
	p.renegotiating = true
	p.maxRateRx = n
	p.ptx.Renegotiate()
	p.rnHi, p.rnLo, p.bad = 0, 0, 0
	// no E 2500 ms and the round trips after S-bar: the call ends
	p.moveDeadline(3000, 3*p.rtd)
	p.txNext(rnS, v34.TxS)
}

// rtStep runs one sample of a renegotiation's S, S-bar and TRN, and of a
// retrain's silence.
//
//   - c: the samples in the state.
func (p *v34Pump) rtStep(c int) Status {
	t, r := &p.ptx, &p.prx
	switch p.state {
	case rnS:
		if t.N >= 128 {
			p.txNext(rnSBar, v34.TxSBar)
		}
	case rnSBar:
		if t.N >= 16 {
			p.txNext(rnTRN, v34.TxTRN)
		}
	case rnTRN:
		// MP once the remote's training has been there a while (both
		// started theirs), at most 2 s
		if (t.N >= 512 && r.Stage == v34.RxTRN && r.N >= 64) || c >= p.ms(2000) {
			p.mpStart()
		}
	case rtSilence:
		if c >= p.ms(rtSilenceMs) {
			if p.caller {
				p.setState(p2cB)
			} else {
				p.setState(p2aA)
			}
			p.ccTone()
		}
	}
	return OK
}

// rtDeadline ends a retrain that does not get through (a tone on the
// line for some seconds): again, rtTimeouts times, then the call ends.
func (p *v34Pump) rtDeadline() Status {
	if p.state == v34Data {
		p.rtTimeouts = 0
		return OK
	}
	if p.deadline == 0 || p.total < p.deadline {
		return OK
	}
	p.logf("start-up timeout in state %d", p.state)
	if !p.retraining || p.rtTimeouts >= rtTimeouts {
		p.fail = "timeout"
		return Error
	}
	p.rtTimeouts++
	return p.retrain("the retrain timed out")
}

// rtInfo0Frame takes the remote's INFO0a again in a retrain (it goes
// back to phase 2 with it, as V.92 modems do, 11.5.1.1/V.34).
//
//   - h, n: a history of decisions and their count.
func (p *v34Pump) rtInfo0Frame(h *[ccHist]byte, n int) {
	const l = v34.Info0Len
	if !p.retraining || !p.caller || !p.evInfo0 || p.evInfo1 || p.rtInfo0 != 0 || n < l {
		return
	}
	var f [l]byte
	lastBits(f[:], h, n, l)
	if !v34.InfoSyncOK(f[:]) || !v34.InfoCRCOK(f[:], l-16) {
		return
	}
	p.rinfo0.Parse(f[:])
	p.rtInfo0 = 1
	p.logf("INFO0a in the retrain")
}
