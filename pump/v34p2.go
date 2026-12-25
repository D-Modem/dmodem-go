// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import "github.com/D-Modem/dmodem-go/v34"

// Phase 2 of V.34 (11.2/V.34): the INFO0 exchange, the round trip delay
// from the tone reversals, the line probing with L1 and L2, and the
// INFO1 exchange that chooses the symbol rates. This is a port of the
// phase 2 states of handshake() in dsp/dp_v34.cpp, without V.90, V.92,
// x2 and K56flex (half-duplex's phase 2 is in v34hdx.go).

// startP2 starts phase 2 after V.8 in the state s: our INFO0 on the
// control channel's carrier fc.
func (p *v34Pump) startP2(s int, fc float32) {
	p.setState(s)
	p.ccInit(fc)
	p.makeInfo0()
	p.ccSend()
}

// startProbe sends L1 from now, 6 dB up; L2 follows after 160 ms.
func (p *v34Pump) startProbe() {
	p.setTx(v34TxProbe)
	p.probePos = 0
	p.probeGain = 2
	p.probeAt = p.total
}

// l1EarlyState tells if the remote's L1 counts now as phase 2's caller
// with our tone B or B-bar on the line and the INFO0s in. An answerer
// can send L1 with no A-bar and no wait for our B-bar (a USR 5637 after
// phase 2's INFO0 recovery: about 290 ms of tone A, then L1). Its L2
// stops when it hears our tone B.
func (p *v34Pump) l1EarlyState() bool {
	return (p.state == p2cB || p.state == p2cB40 || p.state == p2cBBar10) &&
		p.evInfo0 && !p.short2 && !p.x2cOn && !(p.retraining && !p.rtHeard)
}

// p2cEarlyL1 makes the caller silent after an early L1. It measures no
// round trip from the reversals that come with the remote's L2.
func (p *v34Pump) p2cEarlyL1() {
	p.logf("the remote's L1 before its answer to our B-bar: no round trip from it")
	p.setState(p2cSilence)
	p.ccSilence()
	p.evRev = false
}

// measureRTD sets the round trip delay from our reversal and the
// remote's answer to it, 40 ms later on the remote's line.
func (p *v34Pump) measureRTD() {
	p.rtd = p.revTime - p.revSent - p.ccTxDelay() - p.ccRxDelay() - p.ms(40)
	p.statRTD(p.rtd * 1000 / v34Srate)
	p.logf("round trip %d ms", p.rtd*1000/v34Srate)
}

// phase2 runs one sample of phase 2.
//
//   - c: the samples in the state.
func (p *v34Pump) phase2(c int) Status {
	if p.caller {
		return p.phase2Caller(c)
	}
	return p.phase2Answerer(c)
}

// phase2Answerer runs one sample of the answerer's phase 2.
func (p *v34Pump) phase2Answerer(c int) Status {
	switch p.state {
	case p2aInfo0:
		if !p.ccBusy() && !p.info0More() {
			switch {
			case !p.hdxOn:
				p.setState(p2aA)
			case p.hdxSource:
				p.setState(p2hSTone)
			default:
				p.setState(p2hRTone)
			}
			if p.hdxOn {
				p.evRev = false
			}
		}
	case p2aA:
		// In a retrain: once the caller's B has been there a while,
		// and A as long (200 ms, as the original modems): the caller
		// takes a reversal only after it has heard A. V.92's analogue
		// modem waits longer: the remote's tone B may be a modem-on-hold
		// request's, its MHreq some 600 ms on (9.10.1.1/V.92).
		if p.retraining && (p.rtBlocks < 15 || c < p.ms(200) || (p.v92aOn && c < p.ms(1000))) {
			if c >= p.ms(3000) {
				p.logf("retrain: no tone B")
				p.fail = "retrain: no tone B"
				return Error
			}
			break
		}
		if p.info0Resend(c) {
			break
		}
		// symmetric x2: tone A for 400 ms, then the source, no
		// reversal
		if p.x2sOn && !p.retraining {
			if c >= p.ms(400) {
				p.x2sStart()
			}
			break
		}
		// V.92's short phase 2: the digital modem reverses B first,
		// ours 40 ms after it (9.4.2.1.3/V.92)
		if p.v92aShort2 {
			if p.evInfo0 && p.evRev && p.revTime > p.info0At {
				p.setState(p2aS240)
				p.count = p.total - p.revTime
				break
			}
			if c >= p.ms(2500) {
				p.v92aShort2 = false
				return p.retrain("short phase 2: no tone B reversal")
			}
			break
		}
		// The reversal once the caller's tone B is there
		// (11.2.1.2.3/V.34): after the recovery, its INFO0s over.
		if c >= p.ms(50) && p.evInfo0 && (!p.info0Recovered || p.total-p.info0At >= p.ms(100)) {
			// test: tone A a while, then L1 with no reversal
			if p.earlyL1 > 0 && !p.retraining {
				if p.earlyL1From == 0 {
					p.earlyL1From = p.total
				}
				if p.total-p.earlyL1From < p.earlyL1 {
					break
				}
				p.logf("test: L1 with no A-bar")
				p.earlyL1 = 0
				p.setState(p2aL1)
				p.startProbe()
				break
			}
			p.setState(p2aABar)
			p.ccRev = true
			p.evRev = false
		}
	case p2aABar:
		// (the caller's INFO0c again: it has not taken ours)
		if !p.evRev && p.info0Resend(c) {
			break
		}
		if p.evRev && p.revTime > p.revSent {
			p.measureRTD()
			p.setState(p2aABar40)
			p.count = p.total - p.revTime
		}
	case p2aS240:
		if c >= p.revWait() {
			p.setState(p2aS210)
			p.ccRev = true
		}
	case p2aS210:
		// then INFO1a: PCM upstream's (no INFO1d's bit 70 to go by: the
		// digital modem offers the short phase 2 for it)
		if p.revOnLine() >= p.ms(10) {
			p.v90aPickUinfo()
			p.v92aUpOn = true
			p.setState(p2aInfo1)
			p.cctx.b = v34.MakeInfo1aV92(p.cctx.b, p.uinfo)
			p.ccSend()
		}
	case p2aABar40:
		if c >= p.revWait() {
			p.setState(p2aA10)
			p.ccRev = true
		}
	case p2aA10:
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2aL1)
			p.startProbe()
		}
	case p2aL1:
		// x2: L1 at L2's level, then silence for the client's marker
		x2 := p.x2 && !p.pcm
		if x2 {
			p.probeGain = 1
		}
		switch {
		case c >= p.ms(l1Ms) && x2:
			p.setState(p2aX2Mark)
			p.setTx(v34TxSilence)
			p.evInfo1 = false
		case c >= p.ms(l1Ms):
			p.setState(p2aL2)
			p.probeGain = 1
		}
	case p2aL2:
		// until the caller answers with B
		if p.toneBlocks >= 3 || c >= p.ms(l2MaxMs) {
			p.setState(p2aA50)
			p.ccTone()
			p.toneBAt = p.total
		}
	case p2aA50:
		if c >= p.ms(50) {
			p.setState(p2aABar10)
			p.ccRev = true
		}
	case p2aABar10:
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2aSilence)
			p.ccSilence()
		}
	case p2aSilence:
		switch {
		case p.l1Start != 0 && p.total-p.l1Start >= p.ms(probeEndMs):
			p.setState(p2aA2)
			p.ccTone()
		case p.l1Start == 0 && c >= p.ms(p2L1WaitMs):
			return p.retrain("no L1")
		}
	case p2aA2:
		return p.p2aA2()
	case p2aInfo1:
		if !p.ccBusy() && p.v90aOn {
			p.ccSilence()
			if p.v92aUpOn {
				p.v92aUpStart()
			} else {
				p.v90aStart()
			}
			break
		}
		if !p.ccBusy() && p.k56On {
			p.ccSilence()
			p.k56Start()
			break
		}
		if !p.ccBusy() {
			p.ccSilence()
			p.logf("phase 2 done: %d/%d baud, we receive at most %d bit/s",
				v34.Bauds[p.baudTx].Nominal, v34.Bauds[p.baudRx].Nominal, p.maxRateRx*2400)
			p.setState(p3aSilence)
			p.primaryStart()
		}
	}
	return OK
}

// p2aA2 runs the answerer's tone A after the probing, until INFO1c: then
// INFO1a. Without INFO1c 2000 ms and two round trips after tone B
// (11.2.2.2.4/V.34), INFOMARKSa until it comes or the caller retrains.
func (p *v34Pump) p2aA2() Status {
	if !p.evInfo1 && !p.ccMarks && p.total-p.toneBAt >= p.ms(2000)+2*p.rtd {
		p.logf("no INFO1c, INFOMARKSa")
		p.ccMarks = true
	}
	if !p.evInfo1 && p.ccMarks && p.toneBlocks >= ccMarksToneB {
		return p.info1Retrain("tone B for INFOMARKSa")
	}
	if !p.evInfo1 {
		return OK
	}
	p.ccMarks = false
	p.info1Retrains = 0
	// the analogue modem of V.90 asks for it in INFO1a, or for V.34
	// (after V.90 failed: v90aFail)
	if p.v90aOn && p.v90aV34 {
		p.logf("V.34 this time (V.90 failed)")
		p.v90aOn = false
	}
	if p.v90aOn {
		p.v90aChoose()
	}
	if !p.v90aOn {
		p.chooseBauds()
	}
	p.k56Bauds()
	p.setState(p2aInfo1)
	// V.92's PCM upstream where INFO1d offers it (bit 70, Table
	// 17/V.92)
	p.v92aUpOn = p.v90aOn && p.v92aOn && p.v92aUp && !p.v92aNoUp && p.rinfo1c.R[v34.Baud3429].High
	switch {
	case p.v92aUpOn:
		p.cctx.b = v34.MakeInfo1aV92(p.cctx.b, p.uinfo)
	case p.v90aOn:
		p.cctx.b = v34.MakeInfo1aV90(p.cctx.b, p.uinfo, p.baudTx)
	default:
		p.cctx.b = v34.MakeInfo1a(p.cctx.b, p.highRx, p.probe.PreemphOfBaud[p.baudRx], p.maxRateRx, p.baudTx, p.baudRx, p.k56Info1a())
	}
	p.ccSend()
	return OK
}

// chooseBauds picks the answerer's symbol rates: the fastest that both
// modems allow, on a carrier that the caller can send on (11.2/V.34,
// Table 16/V.34).
func (p *v34Pump) chooseBauds() {
	p.probe.Analyse(8000)
	best, bestRate, bestHigh := v34.Baud2400, 0, false
	for b := v34.Baud2400; b <= v34.Baud3429; b++ {
		rate := p.probe.RateOfBaud[b]
		if b == v34.Baud3429 && (!p.rinfo0.Allow3429 || p.rinfo0.Rates&0x04 == 0) {
			continue
		}
		if b == v34.Baud2743 || b == v34.Baud2800 {
			continue
		}
		high := v34.CallerCarrier(p.rinfo0.Rates, b)
		if high < 0 {
			continue
		}
		// (the caller can receive at most this)
		rate = min(rate, p.rinfo1c.R[b].MaxRate)
		if rate == 0 {
			continue
		}
		if rate >= bestRate {
			best, bestRate, bestHigh = b, rate, high > 0
		}
	}
	p.baudTx, p.baudRx, p.highRx = best, best, bestHigh
	p.maxRateRx = p.probe.RateOfBaud[best]
	if p.maxRateRx == 0 {
		p.maxRateRx = v34.MinRate(best)
	}
}

// makeInfo1c puts our INFO1c in cctx: at each symbol rate the most that
// the probing allows (none at 3429 when one of us cannot do it).
func (p *v34Pump) makeInfo1c() {
	rate := p.probe.RateOfBaud
	if p.rinfo0.Rates&p.info0Rates&0x04 == 0 {
		rate[v34.Baud3429] = 0
	}
	// (V.92's INFO1d: PCM upstream offered)
	p.cctx.b = v34.MakeInfo1c(p.cctx.b, rate, p.probe.PreemphOfBaud, p.v92On && p.pcmupOK, p.k56Info1c())
}

// phase2Caller runs one sample of the caller's phase 2.
func (p *v34Pump) phase2Caller(c int) Status {
	switch p.state {
	case p2cInfo0:
		if !p.ccBusy() && !p.info0Rec {
			p.info0TxEnd = p.total
		}
		if !p.ccBusy() && !p.info0More() {
			switch {
			case !p.hdxOn:
				p.setState(p2cB)
			case p.hdxSource:
				p.setState(p2hSTone)
			default:
				p.setState(p2hRTone)
			}
			p.evRev = false
		}
	case p2cB:
		// the remote's L1 already, before its A-bar
		if p.l1Early {
			p.p2cEarlyL1()
			break
		}
		if p.info0Resend(c) {
			break
		}
		if st, done := p.p2cRetrainB(c); done {
			return st
		}
		// V.92's short phase 2 (9.4.1/V.92): we reverse B once A is
		// there and B has been for 50 ms; no probing, no INFO1d
		if p.short2 && p.toneBlocks >= 3 && c >= p.ms(50) {
			p.logf("V.92 short phase 2")
			p.setState(p2cBBar10)
			p.ccRev = true
			p.evRev = false
			break
		}
		if p.evInfo0 && p.evRev && !p.short2 {
			p.setState(p2cB40)
			p.count = p.total - p.revTime
		}
	case p2cB40:
		// (the reversal that we took was its L1 starting)
		if p.l1Early {
			p.p2cEarlyL1()
			break
		}
		if c >= p.revWait() {
			p.setState(p2cBBar10)
			p.ccRev = true
			p.evRev = false
		}
	case p2cBBar10:
		if p.l1Early {
			p.p2cEarlyL1()
			break
		}
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2cSilence)
			p.ccSilence()
		}
	case p2cSilence:
		if p.evRev && p.rtd == 0 && !p.l1Early {
			p.measureRTD()
			if p.short2 {
				// the upstream rate from phase 3's training, not
				// from probing
				p.maxRateRx = 0
				p.setState(p2cWaitInfo1)
				p.p2Gap = 0
				break
			}
		}
		// x2: the server's L1 (160 ms) over, our marker
		if p.x2cOn && p.l1Start != 0 && p.total-p.l1Start >= p.ms(170) {
			p.setState(xc2Mark)
			p.cctx.b, p.cctx.pos = p.cctx.b[:0], 0
			p.ccTone()
			break
		}
		// (after an early L1, tone B once L1 is in: the remote's L2
		// has ended at our tone B already)
		end := p.ms(probeEndMs)
		if p.l1Early {
			end = p.ms(155)
		}
		switch {
		case p.l1Start != 0 && p.total-p.l1Start >= end:
			p.maxRateRx = p.probe.Analyse(8000)
			p.logf("probe: SNR %.1f dB, rates %v", p.probe.SNR, p.probe.RateOfBaud)
			p.setState(p2cB2)
			p.ccTone()
			p.evRev = false
		case p.l1Start == 0 && c >= p.ms(p2L1WaitMs):
			return p.retrain("no L1")
		}
	case p2cB2:
		// (after an early L1: not a reversal in it or at its end)
		if p.evRev && p.l1Early && p.revTime-p.l1Start < p.ms(170) {
			p.evRev = false
		}
		if p.evRev {
			p.setState(p2cB240)
			p.count = p.total - p.revTime
		}
	case p2cB240:
		if c >= p.revWait() {
			p.setState(p2cBBar210)
			p.ccRev = true
		}
	case p2cBBar210:
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2cL1)
			p.startProbe()
		}
	case p2cL1:
		if c >= p.ms(l1Ms) {
			p.setState(p2cL2)
			p.probeGain = 1
		}
	case p2cL2:
		// After an early L1, no round trip yet: the remote's tone A
		// comes about 465 ms after our L1 reaches it (as our own
		// answerer's), and three blocks of it are in.
		if p.l1Early && p.rtd == 0 && p.toneBlocks >= 3 {
			p.rtd = max(1, p.total-3*v34.ProbePeriod-p.probeAt-p.ccTxDelay()-p.ccRxDelay()-p.ms(probeEndMs))
			p.statRTD(p.rtd * 1000 / v34Srate)
			p.logf("round trip %d ms (from the remote's tone A after our L1)", p.rtd*1000/v34Srate)
		}
		if p.toneBlocks >= 3 || c >= p.ms(l2MaxMs) {
			p.setState(p2cB3)
			p.ccTone()
			p.info1Tries = 0
			p.info1Gap = false
		}
	case p2cB3:
		// B for two symbols, INFO1c's phase reference.
		if c >= 2*ccSps {
			p.setState(p2cInfo1)
			p.makeInfo1c()
			p.ccSend()
		}
	case p2cInfo1:
		if p.info1Tries > 0 && p.quietBlocks >= 8 && !p.ccr.on {
			p.info1Gap = true
		}
		if !p.ccBusy() {
			p.ccSilence()
			p.setState(p2cWaitInfo1)
			p.p2Gap = 0
		}
	case p2cWaitInfo1:
		return p.p2cWaitInfo1(c)
	}
	return OK
}

// p2cWaitInfo1 waits for the answerer's INFO1a, and takes the symbol
// rates from it.
func (p *v34Pump) p2cWaitInfo1(c int) Status {
	if p.info1Tries > 0 && p.quietBlocks >= 8 && !p.ccr.on {
		p.info1Gap = true
	}
	// The remote takes our INFO1c again for tone B and retrains
	// (11.2.2.2.4 and 11.5.2.2/V.34).
	if !p.evInfo1 && p.info1Gap && p.toneBlocks >= 8 {
		return p.info1Retrain("tone A after INFO1c again")
	}
	// The remote retrains instead of INFO1a: silence, then tone A.
	if p.p2Gap == 0 && p.toneBlocks >= 3 {
		p.p2Gap = 1
	}
	if p.p2Gap == 1 && p.quietBlocks >= 8 {
		p.p2Gap = 2
	}
	if !p.evInfo1 && p.p2Gap == 2 && p.toneBlocks >= 15 {
		return p.retrain("the remote retrains in phase 2")
	}
	// No INFO1a 700 ms and a round trip after our INFO1c, and the
	// remote's INFOMARKSa (11.2.2.1.6/V.34): INFO1c again, 3 times.
	if !p.evInfo1 && !p.short2 && p.ccr.marks >= ccMarks && c >= p.ms(700)+p.rtd {
		if p.info1Tries < 3 {
			p.info1Tries++
			p.logf("INFOMARKSa, INFO1c again (%d)", p.info1Tries)
			p.info1Gap = false
			p.setState(p2cB3)
			p.ccTone()
			return OK
		}
		return p.info1Retrain("no INFO1a")
	}
	if !p.evInfo1 {
		return OK
	}
	p.info1Retrains = 0
	i := p.rinfo1a
	// (symbol rate 6 only for PCM: downstream for V.90, both ways for
	// V.92's PCM upstream)
	v90 := p.pcm && i.BaudCA == 6
	up := v90 && i.BaudAC == 6
	if !up && (i.BaudAC >= v34.NBauds || (i.BaudCA >= v34.NBauds && !v90)) {
		return p.retrain("INFO1a: no such symbol rate")
	}
	// PCM upstream (Table 18/V.92); without our offer: a full phase 2,
	// where INFO1d says so
	if up {
		if !p.v92On || !p.pcmupOK {
			return p.retrain("PCM upstream asked for")
		}
		return p.v92Start()
	}
	if v90 {
		return p.v90Start()
	}
	if !v34.Info0Allows(p.info0Rates, i.BaudCA, int(b2u(i.High))) || !v34.Info0Allows(p.info0Rates, i.BaudAC, -1) {
		return p.retrain("INFO1a: a symbol rate or carrier our INFO0 ruled out")
	}
	p.baudTx, p.baudRx = i.BaudCA, i.BaudAC
	p.highTx, p.preemphTx = i.High, i.Preemph
	if r := p.probe.RateOfBaud[p.baudRx]; r != 0 {
		p.maxRateRx = r
	}
	p.logf("phase 2 done: symbol rates %d/%d, we send on the high carrier %v",
		v34.Bauds[p.baudTx].Nominal, v34.Bauds[p.baudRx].Nominal, p.highTx)
	// K56flex: the digital modem's INFO1a says so (1, and bit 2 the
	// law: ours, as our INFO1c said)
	if p.k56cOn && p.k56Info1aOK(i.FreqOffset) {
		p.logf("INFO1a: K56flex (%#x)", i.FreqOffset)
		p.k56cStart()
		return OK
	}
	if p.k56cOn {
		p.logf("INFO1a: no K56flex (%#x), V.34", i.FreqOffset)
		p.k56cOn = false
	}
	p.setState(p3cWait)
	p.primaryStart()
	return OK
}

// p2cRetrainB runs the caller's tone B in a retrain. It returns done
// when the state must not go on this sample, with the status.
//
//   - c: the samples in the state.
func (p *v34Pump) p2cRetrainB(c int) (Status, bool) {
	if !p.retraining {
		return OK, false
	}
	// the remote's INFO0a in a retrain: ours, acknowledging it
	// (11.8.1/V.34)
	if p.rtInfo0 == 1 {
		p.rtInfo0 = 2
		p.info0Again = true
		p.setState(p2cInfo0)
		p.makeInfo0()
		p.ccSend()
		return OK, true
	}
	if !p.rtHeard {
		// A reversal counts when the tone is there around it (an
		// answerer may reverse A after 200 ms, heard or not);
		// without, it was the remote's data.
		if p.evRev && p.total-p.revTime > p.ms(100) {
			p.evRev = false
		}
		if c >= p.ms(3000) {
			p.logf("retrain: no tone A")
			p.fail = "retrain: no tone A"
			return Error, true
		}
		return OK, true
	}
	// Nor one before the tone, or as it began: the remote's data going
	// over to tone A can look like one.
	if p.evRev && p.revTime-p.rtSince < p.ms(20) {
		p.logf("retrain: a reversal before tone A, not its")
		p.evRev = false
	}
	return OK, false
}

// b2u returns 1 for true.
func b2u(v bool) uint32 {
	if v {
		return 1
	}
	return 0
}
