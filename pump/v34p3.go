// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/v34"
)

// Phases 3 and 4 of V.34 and its data mode (11.3 to 11.4/V.34): each
// modem trains the other's receiver with S, S-bar, PP and TRN, then J;
// in phase 4 TRN again, then the MP sequences, E, and the data. This is
// a port of the phase 3 and 4 states of handshake() in dsp/dp_v34.cpp,
// without K56flex and x2 (V.90 is in v90.go).

// The constants of phases 3 and 4.
const (
	trn3Len     = 5120 // TRN symbols in phase 3
	trn4Len     = 5120 // and in phase 4 (about 1.5 s)
	rxHPHz      = 180  // the high pass ahead of the primary receiver
	precodeMin  = 1.0  // dB: the least gain for which we ask for precoding
	v34Trellis  = 2    // the code that we ask the remote to send: 64 states
	retrainMSE  = 0.25 // the data's mse that calls for a retrain
	probeMargin = 2    // dB, as the probing's
)

// p34Part is the primary channel of the pump.
type p34Part struct {
	ptx       v34.Tx
	prx       v34.Rx
	prxOn     bool
	rxHP      [2]dsp.Biquad
	ec        dsp.EchoV34
	lastTx    float32 // the sample that went out last, for ec
	rateTx    int     // bit/s
	rateRx    int
	connected bool
	bad       int // data mode: samples with a poor mse
	lost      int // data mode: samples without the remote's signal
}

// primaryStart starts the primary channel after phase 2: the carriers
// and pre-emphasis that the receiving modems asked for in INFO1c (the
// answerer's transmitter) and INFO1a (the caller's).
func (p *v34Pump) primaryStart() {
	high, pe := p.highTx, p.preemphTx
	if !p.caller {
		r := p.rinfo1c.R[p.baudTx]
		high, pe = r.High, r.Preemph
	}
	p.ptx.Data.Get = p.getBits
	p.ptx.Init(p.baudTx, high, p.caller)
	p.ptx.SetPreemph(pe)
	p.prxStart(!p.caller && p.highRx)
	p.setTx(v34TxPrimary)
}

// prxStart starts the primary channel's receiver at the symbol rate
// baudRx, and its high pass.
//
//   - high: the remote sends on the high carrier.
func (p *v34Pump) prxStart(high bool) { p.prxInit(high, p.caller) }

// prxInit starts the primary channel's receiver at baudRx on the high
// or low carrier, for the remote's scrambler: an answerer's when
// caller (x2's server takes its client's so).
func (p *v34Pump) prxInit(high, caller bool) {
	p.prx.Data.Put = p.putBits
	p.prx.Init(p.baudRx, high, caller)
	p.rxHP[0].Highpass(rxHPHz, 0.5412, v34Srate)
	p.rxHP[1].Highpass(rxHPHz, 1.3066, v34Srate)
	p.prxOn = true
}

// txNext goes to the state s and starts the transmitter's segment seg.
func (p *v34Pump) txNext(s, seg int) {
	p.setState(s)
	p.ptx.Segment(seg)
}

// rateOfMSE returns the fastest rate N that the mse of the receiver's
// training allows at the symbol rate baud, as the probing asks of the
// SNR.
func rateOfMSE(baud int, mse float32) int {
	rs := float64(v34.SymbolRate(baud))
	// (the 4 point signals have twice the power of the error per
	// dimension that the mse counts)
	snr := 10 * math.Log10(1/float64(max(mse, 1e-4)))
	n := v34.MaxRateOfBaud[baud]
	for n > v34.MinRate(baud) && snr < 3*2400*float64(n)/rs+4+probeMargin {
		n--
	}
	return n
}

// mpCapByTraining limits the most that we receive to what the mse of
// phase 4's training allows: the probing of phase 2 is half-duplex and
// does not see what stays of our own echo.
func (p *v34Pump) mpCapByTraining() {
	if p.prx.Stage != v34.RxTRN {
		return
	}
	n := rateOfMSE(p.baudRx, p.prx.MSE)
	p.logf("training mse %.5f: at most %d bit/s (probing: %d)", p.prx.MSE, n*2400, p.maxRateRx*2400)
	// (one rate step is the spread of the two estimates)
	if n+1 < p.maxRateRx {
		p.maxRateRx = n
	}
}

// mpStart sends our MP (10.1.3.9/V.34): type 1 with the precoder, the
// most we receive, and anything the other way.
func (p *v34Pump) mpStart() {
	mp := &p.ptx.MP
	*mp = v34.MP{Type: 1}
	// The highest rates of the modem (+MS, MNP 10), but no less than
	// the symbol rate has: no common rate else.
	floor := v34.MinRate(p.baudRx)
	p.maxRateRx = max(min(p.maxRateRx, p.rateCap()), floor)
	txMax := max(p.rateCap(), v34.MinRate(p.baudTx))
	if p.caller {
		mp.RateCA, mp.RateAC = txMax, p.maxRateRx
	} else {
		mp.RateCA, mp.RateAC = p.maxRateRx, txMax
	}
	mp.Expanded = 1
	mp.Trellis = v34Trellis
	// the auxiliary channel, asked for in V.34 only (not with V.90)
	if p.auxReq && !p.pcm && !p.v90aOn {
		mp.Aux = 1
	}
	// the mask: no rate above the two directions' highest
	mp.RateMask = 0x3FFF >> (14 - max(txMax, p.maxRateRx))
	mp.Asym = 1
	// a cleardown: no rates either way (11.7/V.34)
	if p.clearing != 0 || p.remoteClears() {
		mp.RateCA, mp.RateAC = 0, 0
		p.txNext(p4MP, v34.TxMP)
		return
	}
	// precoding where it gains enough over the power of its dither
	h, gain := p.prx.Precoder()
	p.logf("precoding would gain %.2f dB: h %v", gain, h)
	if gain >= precodeMin {
		mp.H = h
	}
	p.txNext(p4MP, v34.TxMP)
}

// pickRate returns the fastest rate N that both MP sequences allow at
// the symbol rate baud: up to max and in the mask. When the mask leaves
// none, the fastest up to max that the symbol rate has.
func pickRate(baud, max, mask int) int {
	for n := max; n >= 1; n-- {
		if mask>>(n-1)&1 != 0 && v34.RateAllowed(baud, n) {
			return n
		}
	}
	for n := max; n >= 1; n-- {
		if v34.RateAllowed(baud, n) {
			return n
		}
	}
	return 0
}

// dataSetup sets the data mode up from both MP sequences. It returns
// false when there is no common rate.
func (p *v34Pump) dataSetup() bool {
	l, r := &p.ptx.MP, &p.prx.MP
	mask := l.RateMask & r.RateMask
	ca, ac := min(l.RateCA, r.RateCA), min(l.RateAC, r.RateAC)
	// one modem without asymmetric rates: one rate
	if l.Asym == 0 || r.Asym == 0 {
		ca = min(ca, ac)
		ac = ca
	}
	ntx, nrx := ac, ca
	if p.caller {
		ntx, nrx = ca, ac
	}
	ntx = pickRate(p.ptx.Baud, ntx, mask)
	nrx = pickRate(p.prx.Baud, nrx, mask)
	// bit 28 of both MPs: the 200 bit/s of the auxiliary channel each
	// way
	aux := l.Aux != 0 && r.Aux != 0
	var pt, pr v34.Params
	if ntx == 0 || nrx == 0 || r.Trellis > 2 || l.Trellis > 2 ||
		pt.Init(p.ptx.Baud, ntx, r.Expanded != 0, aux) != nil ||
		pr.Init(p.prx.Baud, nrx, l.Expanded != 0, aux) != nil {
		return false
	}
	p.auxOn = aux
	// Each MP asks for the code and the precoder of the other's
	// transmitter, and for its non-linear encoder.
	if r.Nonlinear != 0 {
		pt.SetNonlinear(0.3125)
	}
	pt.States = 16 << r.Trellis
	pt.SetPrecoder(r.H)
	p.ptx.StartData(&pt)
	if l.Nonlinear != 0 {
		pr.SetNonlinear(0.3125)
	}
	pr.States = 16 << l.Trellis
	pr.SetPrecoder(l.H)
	p.prx.StartData(&pr)
	p.statCoding(false, Coding{States: pt.States, Nonlinear: r.Nonlinear != 0, Precoding: pt.Precode, Shaping: r.Expanded != 0})
	p.statCoding(true, Coding{States: pr.States, Nonlinear: l.Nonlinear != 0, Precoding: pr.Precode, Shaping: l.Expanded != 0})
	p.rateTx, p.rateRx = pt.Rate, pr.Rate
	p.logf("data rates tx %d rx %d, trellis tx %d rx %d states, precoding tx %v rx %v, aux channel %v",
		p.rateTx, p.rateRx, pt.States, pr.States, pt.Precode, pr.Precode, aux)
	return true
}

// p3RxSample takes one received sample from phase 3 on: the primary
// channel's receiver, after the echo canceller and the high pass.
func (p *v34Pump) p3RxSample(x float32) {
	p.ecSchedule()
	if !p.ec.Bypass {
		x = p.ec.Run(p.lastTx, x)
	}
	x = p.rxHP[1].Run(p.rxHP[0].Run(x))
	p.prx.Sample(x)
	if p.state == v34Data || p.state == k4Data || p.renegotiating {
		p.rtTone(x)
	}
}

// ecFarLate tells that the far echo was found late in our training (a
// long round trip), and its part has not trained for 500 ms yet.
func (p *v34Pump) ecFarLate() bool {
	return p.ec.On && p.ec.FarOn && p.ec.FarSince < p.ms(500)
}

// ecSchedule sets the canceller's adaptation for one sample: it trains
// while our own phase 3 sequences go out (the remote is silent then),
// then holds its taps. The answerer sends its J until it hears the
// caller's S. The caller trains after its J only when our receiver no
// longer decodes the remote's J (or after the round trip): trained with
// the remote's J in the error, the canceller takes almost nothing away.
func (p *v34Pump) ecSchedule() {
	e := &p.ec
	ours := false
	switch p.state {
	// (V.90: Sd to Jd, the analogue modem is silent after Ja)
	case p3aS, p3aSBar, p3aPP, p3aTRN, p3cS, p3cSBar, p3cPP, p3cTRN, p3dSd, p3dJd:
		ours = true
	case k3Train:
		// K56flex: TRN1A to Js, the analogue modem silent until our Js
		ours = p.k56t.Seg >= v34.K56Trn1A && p.k56t.Seg <= v34.K56Js
	case kc3S, kc3SBar, kc3PP, kc3TRN:
		// K56flex's analogue modem: S to J, until the digital modem's R
		ours = p.k56RxOn
	case kc3J:
		ours = p.k56RxOn && !p.k56rx.EvR2
	case x3Train:
		// x2: the preamble and TRN, the client silent after its J
		// until its phase 4
		ours = p.x2On
	case xc3S, xc3SBar, xc3PP, xc3TRN:
		// x2's client: S to J, until the server's preamble
		ours = p.x2RxOn
	case xc3J:
		ours = p.x2RxOn && !p.x2rx.EvPre
	case v92Run:
		// V.92's PCM upstream: the same, until Su
		ours = p.v92u.ECTrain()
	case p3vS, p3vSBar, p3vPP, p3vTRN:
		// V.90's analogue modem: S to Ja, until the digital modem's Sd
		ours = p.v90aRx
	case p3vJa, p3uJa:
		// (and V.92's: Ru to Ja)
		ours = p.v90aRx && p.v90rx.WaitSd()
	}
	if ours && !e.On {
		e.Start(p.v90aRx || p.k56RxOn || p.x2RxOn)
		p.logf("echo canceller on")
	}
	if ours {
		e.Since++
	}
	late := e.Since > p.rtd+p.ms(150)
	pcmRx := p.k56RxOn || p.x2RxOn
	training := ours && (!p.caller || pcmRx || (late && (e.N > 0 || !p.prx.RemoteJ())))
	if ours && p.caller && !pcmRx && !training && late && !e.Waited {
		e.Waited = true
		p.logf("echo canceller: the remote's J still there, its end awaited")
	}
	if training && e.N == 0 && e.Waited {
		p.logf("echo canceller: the remote's J over after %d ms of ours", e.Since*1000/v34Srate)
	}
	switch {
	case training:
		e.TrainStep(v34Srate)
	case e.Trained:
		e.Mu = 0
		// What the training took away: with no echo to cancel (a
		// 4-wire network) the canceller would only add noise.
		if !e.Judged {
			erle := 10 * math.Log10(float64(e.PwRx+1)/float64(e.PwErr+1))
			if g := e.LsSolve(); g != 0 {
				p.logf("echo canceller: least squares %.1f dB, NLMS %.1f dB", g, erle)
				erle = max(erle, float64(g))
			}
			e.Judged = true
			// V.90: the receiver's error so far had our echo in
			// it; the precoder that our MP asks for comes from what
			// follows
			if p.v90Digital() {
				p.prx.ErrReset()
			}
			e.Bypass = erle < 6
			off := ""
			if e.Bypass {
				off = ": off"
			}
			p.logf("echo canceller took %.1f dB away%s", erle, off)
			if e.Bypass {
				e.HoldRoll()
			} else if e.FarOn {
				p.logf("the far echo's phase rolls at %.2f Hz", e.RollDecide(v34Srate))
			}
		}
	}
}

// phase34 runs one sample of phases 3 and 4 and of the data mode.
//
//   - c: the samples in the state.
func (p *v34Pump) phase34(c int) Status {
	t, r := &p.ptx, &p.prx
	switch p.state {
	// phase 3 answerer
	case p3aSilence:
		if c >= p.ms(125) {
			p.txNext(p3aS, v34.TxS)
		}
	case p3aS:
		if t.N >= 128 {
			p.txNext(p3aSBar, v34.TxSBar)
		}
	case p3aSBar:
		if t.N >= 16 {
			p.txNext(p3aPP, v34.TxPP)
		}
	case p3aPP:
		if t.N >= 288 {
			p.txNext(p3aTRN, v34.TxTRN)
		}
	case p3aTRN:
		// (longer, up to another trn3Len, while a far echo found
		// late trains)
		if t.N >= trn3Len && (!p.ecFarLate() || t.N >= 2*trn3Len) {
			p.txNext(p3aJ, v34.TxJ)
			r.EvS = false
			// The caller starts its phase 3 on our J: what the
			// receiver took for its S until now was our own echo.
			if r.Stage != v34.RxIdle || r.Phase4() {
				r.Restart()
			}
		}
	case p3aJ:
		// until the caller's S
		if r.EvS && t.N%8 == 0 {
			p.txNext(p3aWait, v34.TxSilence)
		}
	case p3aWait:
		// until the caller's J; or its MP, when its J was missed: on
		// to phase 4, our TRN on 4 points
		if r.EvJ || r.EvMP {
			p.txNext(p4aS, v34.TxS)
		}
	case p4aS:
		if t.N >= 128 {
			p.txNext(p4aSBar, v34.TxSBar)
		}
	case p4aSBar:
		if t.N >= 16 {
			t.Trn16 = r.J16
			p.txNext(p4aTRN, v34.TxTRN)
		}
	case p4aTRN:
		if t.N >= trn4Len {
			p.mpCapByTraining()
			p.mpStart()
		}
	// phase 3 caller
	case p3cWait:
		// The answerer's training trained our receiver; it listens
		// from its J on.
		if r.Stage == v34.RxTRN && r.EvJ {
			p.txNext(p3cS, v34.TxS)
		}
	case p3cS:
		if t.N >= 128 {
			p.txNext(p3cSBar, v34.TxSBar)
		}
	case p3cSBar:
		if t.N >= 16 {
			p.txNext(p3cPP, v34.TxPP)
		}
	case p3cPP:
		if t.N >= 288 {
			p.txNext(p3cTRN, v34.TxTRN)
		}
	case p3cTRN:
		// (longer, up to another trn3Len, when the canceller waited
		// for the remote's J: a second of its training; and while a
		// far echo found late trains)
		if t.N >= trn3Len && (((!p.ec.Waited || p.ec.N >= p.ms(1000)) && !p.ecFarLate()) ||
			t.N >= 2*trn3Len) {
			p.txNext(p3cJ, v34.TxJ)
			r.EvS = false
			r.ResetJ()
		}
	case p3cJ:
		// until the answerer's S of phase 4, then J' and TRN
		if r.EvS && t.N%8 == 0 {
			t.Trn16 = r.J16
			p.txNext(p4cTRN, v34.TxJDash)
		}
	case p4cTRN:
		if t.Seg == v34.TxTRN && t.N >= trn4Len {
			p.mpCapByTraining()
			p.mpStart()
		}
	case p4MP:
		// a cleardown (11.7/V.34): MP with no rates
		if p.clearing != 0 || (p.renegotiating && p.remoteClears()) {
			return p.clearStep()
		}
		if r.EvMP && !t.AckMP {
			// before the remote's E: its data follows at once
			if !p.dataSetup() {
				// in a call: not V.32bis now
				if p.connected {
					return p.retrain("no common data rate")
				}
				return p.fallback("no common data rate")
			}
			t.AckMP = true
		}
		// E after a whole MP' once the remote has acknowledged ours
		if r.EvMP && (r.MP.Ack != 0 || r.EvE) && t.MPSent >= 1 && t.MP.Ack != 0 && t.MPDone() {
			p.txNext(p4E, v34.TxE)
		}
	case p4E:
		if t.Seg == v34.TxData && r.EvE {
			return p.dataStart()
		}
	case v34Data:
		return p.dataStep(c)
	case p3dWaitJa, p3dPause, p3dSd, p3dJd, p3dJdp, p3dDilEnd, p4dStart, p4dRi, p4dTrain:
		return p.v90Step(c)
	case p3vSilence, p3vS, p3vSBar, p3vPP, p3vTRN, p3vJa, p3vWaitJd, p3vS2, p3vSBar2, p3vDil,
		p3vS3, p3vSBar3, p4vCPt, p4vSCR, p4vCP, p4vCPAck, p4vE, v90aData, v90aRnS, v90aRnSBar:
		return p.v90aStep(c)
	case p3uSilence, p3uJa, p3uWaitJd, p3uSu, p3uTrn1, p3uCPt, p3uE1u,
		p4uTrn2, p4uSeq, p4uData, p4uRn, p4uFSeq, p4uFData:
		return p.v92aStep(c)
	case mohResp, mohReq, mohHeld, mohBackState:
		return p.mohStep(c)
	default:
		return p.rtStep(c)
	}
	return OK
}

// dataStart goes to data mode after E: a Connect after the start-up;
// after a retrain or a renegotiation the new rates, and no Connect.
func (p *v34Pump) dataStart() Status {
	r := &p.prx
	p.setState(v34Data)
	p.setRates(p.rateTx, p.rateRx)
	p.mohEnd = 0
	p.mohBacked = false
	p.rtBlocks, p.lost = 0, 0
	p.deadline = 0
	rx := p.rateRx / 2400
	if p.renegotiating {
		p.renegotiating = false
		// the remote's answering S, or its own
		r.EvReng = false
		p.logf("renegotiated, %d/%d", p.rateTx, p.rateRx)
		// the remote does not let us go as high
		if rx < p.maxRateRx {
			p.rnMax = rx
		}
		return OK
	}
	// a renegotiation may go back up to this
	p.rnMax = rx
	if p.retraining && p.connected {
		// the link goes on (V.42 knows nothing of it)
		p.retraining = false
		p.logf("retrained, %d/%d", p.rateTx, p.rateRx)
		return OK
	}
	p.retraining = false
	p.connected = true
	return p.connectAt(p.rateTx, p.rateRx)
}

// dataStep runs one sample of the data mode: the remote's signal and
// tone, and the quality of the data, which can ask for a retrain or a
// renegotiation.
//
//   - c: the samples in data mode.
func (p *v34Pump) dataStep(c int) Status {
	r := &p.prx
	// ours, or the remote's S (its cleardown or its renegotiation)
	// before it: ours now, the two meet
	if p.clearing == clearOurs && (p.total >= p.clearAt || r.EvReng) {
		r.EvReng = false
		p.cleardown()
		return OK
	}
	if r.On {
		p.lost = 0
	} else {
		p.lost++
	}
	p.carrierLossTick(r.On, p.ms(carrierDropMs))
	// the data far worse than its rate needs (the mse is in units of
	// the signal points' spacing, the same for all rates)
	if r.DataOn && r.MSE > retrainMSE {
		p.bad++
	} else {
		p.bad = 0
	}
	// the mse for a lower rate, or one that leaves room for a higher one
	if r.DataOn {
		step := 3 * 2400 / float64(v34.SymbolRate(r.Baud))
		switch {
		case c < p.ms(1000):
			p.mseGood = 0
		case p.mseGood == 0:
			p.mseGood = r.MSE
		case r.MSE < rnDown:
			p.mseGood += 1e-4 * (r.MSE - p.mseGood)
		}
		p.rnHi = count(r.MSE > rnDown, p.rnHi)
		p.rnLo = count(p.rateRx/2400 < p.rnMax && float64(r.MSE)*math.Pow(10, step/10) < rnUp, p.rnLo)
		// the receiver's quality, for the call's statistics
		if p.lost == 0 && c%p.ms(100) == 0 {
			p.snr = float32(10 * math.Log10(float64(r.Sig/(r.MSE+1e-6))))
			// the mse against the points' spacing (2): 100 is an
			// error as large as the minimum distance
			p.statNMSE(r.MSE / 4)
		}
	}
	if p.pcmTx {
		return p.v90DataStep(c)
	}
	switch {
	case p.rtBlocks >= 6:
		return p.retrain(map[bool]string{true: "tone A", false: "tone B"}[p.caller])
	case r.EvReng:
		r.EvReng = false
		p.renegotiate("the remote's S", p.renegRate(0))
	case p.rnHi >= p.ms(300) && c >= p.ms(2000) && p.rateRx > 2400:
		// The line got much worse (6 dB and more): both ways, most
		// likely; a retrain probes it anew, as it does when there is
		// no lower rate at this symbol rate.
		if r.MSE > 4*p.mseGood || p.rateRx/2400 <= p.rateFloor() {
			return p.retrain("errors")
		}
		p.renegotiate("errors", p.renegRate(-1))
	case p.rnLo >= p.ms(10000):
		p.renegotiate("margin", p.renegRate(1))
	case p.renegAt > 0 && c >= p.renegAt && !p.renegTest:
		p.renegTest = true
		p.renegotiate("test", p.renegTo)
	case p.retrainAt > 0 && c >= p.retrainAt && p.retrains == 0:
		return p.retrain("test")
	case p.bad >= p.ms(1000) && c >= p.ms(5000):
		// (not in a loop on a line that stays marginal)
		return p.retrain("errors")
	case p.lost >= p.ms(30):
		return p.retrain("signal lost")
	}
	return OK
}
