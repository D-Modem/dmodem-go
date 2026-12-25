// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// V.92's quick connect (9.2.4/V.92, a port of V34Qc in
// dsp/dp_v34.cpp). The analogue modem calls and sends QC1a in place of
// CM. As the digital modem we answer with QCA1d, then QTS, QTS-bar and
// ANSpcm, until its TONEq. When TONEq and the silence after it end,
// phase 2 starts as after V.8, with us as the V.34 caller. QTS sets the
// data frame alignment of all later PCM signals. As the analogue modem
// we send QC1a, stop CM on QCA1d, send TONEq once ANSpcm is there, and
// start phase 2 as the V.34 answerer 75 ms after ANSpcm ends.

// qcPart is the state of the quick connect.
type qcPart struct {
	qcOK        bool // we answer QC1a (hooks.V92NoQC: not)
	qcDone      bool // QC1a answered (or tried)
	qcUsed      bool // the call came up by quick connect
	toneqG      dsp.Goertzel
	toneqSpaceG dsp.Goertzel // V.21(L)'s space: CM, not TONEq
	toneqBlocks int
	// outN counts the samples sent on the 8000 Hz line: the symbol
	// clock of the PCM transmitters.
	outN int
	// the analogue modem calling: we send QC1a (hooks.V92A.QC), did,
	// the samples of ANSpcm
	qcaOK   bool
	qccSent bool
	qccAns  int
}

// qcInit sets the part up when the pump is made.
func (p *v34Pump) qcInit() {
	p.qcOK = p.v92 && !hooks.V92NoQC
	p.qcaOK = hooks.V92A.QC
}

// qccStart sends QC1a in place of CM when we call as a V.92 analogue
// modem (Table 2/V.92): bits 20:29 0 0 0 P W 0 X Y Z 1, P 0 (no LAPM
// without detection: ours always does V.42's), WXYZ 1010 for UQTS 79;
// twice. It returns false when the quick connect is not for this call.
func (p *v34Pump) qccStart() bool {
	if !p.v92a || !p.qcaOK || p.mohBacked || p.retraining {
		return false
	}
	p.tx.reset()
	for range 2 {
		p.tx.put(0x3FF, 10)
		p.tx.put(0x2AA, 10)
		p.tx.put(1<<4|1<<7|1<<9, 10)
	}
	p.repeat = false
	p.qccSent = true
	p.startFsk()
	p.setTx(v34TxFsk)
	p.setState(qccQC1a)
	p.logf("V.92 QC1a")
	return true
}

// qccAnswered goes on after the QCA1d of the digital modem: our CM
// stops, and we wait for its ANSpcm.
func (p *v34Pump) qccAnswered() {
	p.logf("V.92 QCA1d: quick connect")
	p.setTx(v34TxSilence)
	p.ansPeak, p.ansGone, p.qccAns = 0, 0, 0
	p.setState(qccWait)
}

// qccToCM sends CM after all: V.8 (the digital modem sent no ANSpcm).
func (p *v34Pump) qccToCM() {
	p.qccSent = false
	p.makeMsg()
	p.startFsk()
	p.setTx(v34TxFsk)
	p.setState(v8cCM)
}

// qcAnswer answers QC1a (Table 2/V.92) in ANSam, if it came: QCA1d
// (Table 13/V.92) on V.21's channel 2. It returns false when there is
// no QC1a to answer, and Error for a QC1a that asks for a cleardown.
func (p *v34Pump) qcAnswer() (bool, Status) {
	if !p.evQC || p.qcFrame&6 != 0 || !p.qcOK || p.qcDone || p.ok {
		return false, OK
	}
	f := int(p.qcFrame)
	// WXYZ: bits 24, 26, 27 and 28 of the frame
	wxyz := (f>>4&1)<<3 | (f>>6&1)<<2 | (f>>7&1)<<1 | f>>8&1
	p.qcDone = true
	uqts := v34.V92UQTS(wxyz)
	if uqts < 0 {
		p.fail = "QC1a: a cleardown"
		return true, Error
	}
	p.logf("V.92 quick connect, UQTS %d", uqts)
	p.v90tx.Init(p.law(), 0)
	p.v90tx.UQTS = uqts
	p.v90tx.ANSpcmInit(1) // -12 dBm0
	// QCA1d: bits 20:29 0 1 1 P 0 0 0 L M 1, LM 01 for -12 dBm0;
	// twice
	lapm := uint32(0)
	if p.qcLAPM {
		lapm = 1
	}
	p.tx.reset()
	for range 2 {
		p.tx.put(0x3FF, 10)
		p.tx.put(0x2AA, 10) // 0101010101
		p.tx.put(0x6|lapm<<3|1<<8|1<<9, 10)
	}
	p.tx.put(0x3FF, 10)
	p.repeat = false
	p.fsk.Init(v8JMLow, v8JMHigh, v34ToneAmp, v8FskBaud, v34Srate)
	p.fsk.SetPhase(1)
	p.setTx(v34TxFsk)
	p.setState(qcaQca1d)
	return true, OK
}

// qcToV8 goes back to V.8 in ANSam: the analogue modem did not take
// our quick connect.
func (p *v34Pump) qcToV8() {
	p.v90Stop()
	p.v90tx.SetClock(nil, 0)
	p.setTx(v34TxAnsam)
	p.setState(v8aAnsam)
}

// qcStep runs one sample of the states of the quick connect.
//
//   - c: the samples in the state.
func (p *v34Pump) qcStep(c int) Status {
	switch p.state {
	case qcaQca1d:
		if p.tx.done() {
			p.setTx(v34TxSilence)
			p.setState(qcaGap)
		}
	case qcaGap:
		if c >= p.ms(75) {
			// QTS from the next 8000 Hz symbol on
			p.outN++
			p.v90tx.SetClock(&p.outN, 0)
			p.v90tx.Segment(v34.V90QTS)
			p.outN--
			p.pcmTx = true
			p.refFifo = p.refFifo[:0]
			p.toneqG.Init(980, v34.ProbePeriod, v34Srate)
			p.toneqSpaceG.Init(1180, v34.ProbePeriod, v34Srate)
			p.toneqBlocks = 0
			p.setState(qcaAnspcm)
		}
	case qcaAnspcm:
		// TONEq: the analogue modem has heard ANSpcm; within 2 s of
		// QCA1d, or V.8 after all. TONEq is V.21's low channel mark,
		// so 16 blocks of it without that channel's space (CM has runs
		// of marks), and not before ANSpcm (the end of a CM has it
		// too).
		if p.v90tx.Seg != v34.V90ANSpcm {
			p.toneqBlocks = 0
		}
		switch {
		case p.ok:
			// CM: it missed our QCA1d and went on with V.8
			// (9.2.1.1/V.92); JM answers it
			p.logf("CM after QCA1d: V.8")
			p.qcToV8()
		case p.toneqBlocks >= 16:
			p.logf("TONEq heard")
			p.v90tx.Segment(v34.V90Silence)
			// (the analogue modem's INFO0a follows its 75 ms of
			// silence)
			p.ccr.init(2400)
			p.setState(qcaToneq)
		case c >= p.ms(2000-75):
			// (2 s from the end of QCA1d, our 75 ms of silence in
			// them)
			p.logf("no TONEq: V.8")
			p.ok, p.cj, p.sync = false, false, false
			p.qcToV8()
		}
	case qcaToneq:
		// The analogue modem ends TONEq when ANSpcm ends, then 75 ms
		// of silence: ours from then on, so that it hears all of
		// INFO0d.
		if p.toneqBlocks == 0 || c >= p.ms(500) {
			p.logf("TONEq ended")
			p.setState(qcaGap2)
		}
	// V.92 short phase 1, calling: QC1a, then CM (v8cCM, where a QCA1d
	// brings us to qccWait)
	case qccQC1a:
		if p.tx.done() && p.fsk.Edge() {
			p.makeMsg()
			p.setState(v8cCM)
		}
	case qccWait:
		// the digital modem's QTS, QTS-bar (not looked for: our PCM
		// receiver finds Sd later) and ANSpcm (2100 Hz): TONEq once it
		// has been there 50 ms (we heard ANSam for a second already,
		// 9.2.1.3/V.92)
		p.qccAns = count(p.ansPeak > 300 && p.ansGone == 0, p.qccAns)
		switch {
		case p.qccAns >= p.ms(50):
			p.logf("V.92 ANSpcm: TONEq")
			// (no bits: V.21's low channel mark)
			p.tx.reset()
			p.repeat = false
			p.startFsk()
			p.setTx(v34TxFsk)
			p.setState(qccToneq)
		case c >= p.ms(2000):
			p.logf("V.92 no ANSpcm: V.8")
			p.qccToCM()
		}
	case qccToneq:
		// until ANSpcm ends (50 ms at least), then 75 ms of silence
		switch {
		case c >= p.ms(50) && p.ansGone >= p.ms(20):
			p.logf("V.92 ANSpcm ended")
			p.setTx(v34TxSilence)
			p.ccr.init(1200)
			p.setState(qccGap)
		case c >= p.ms(3000):
			return p.fallback("ANSpcm did not end")
		}
	case qccGap:
		if c >= p.ms(75) {
			p.qcUsed = true
			// phase 2 as after V.8 for V.90, we the analogue modem,
			// as the V.34 answerer (9.2.2/V.90)
			p.logf("V.92 quick connect: V.90 with us as the analogue modem")
			p.pcm = false
			p.v90aOn = true
			p.pcmAnswerer()
		}
	case qcaGap2:
		if c >= p.ms(75) {
			p.qcUsed = true
			p.v90Stop()
			p.pcm = true
			p.dp = 0
			p.logf("V.90 with us as the digital modem")
			p.pcmCaller()
		}
	}
	return OK
}

// qcRxSample takes one received sample in ANSpcm and TONEq: the
// detector of TONEq.
func (p *v34Pump) qcRxSample(x float32) {
	if p.state != qcaAnspcm && p.state != qcaToneq {
		return
	}
	p.toneqSpaceG.Run(x)
	if p.toneqG.Run(x) {
		if p.toneqG.Power > dsp.TonePower(150) && p.toneqSpaceG.Power < p.toneqG.Power/10 {
			p.toneqBlocks++
		} else {
			p.toneqBlocks = 0
		}
	}
}
