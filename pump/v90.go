// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/v34"
)

// The V.90 digital modem (the server end) in the V.34 pump, as the
// P3D and P4D states of dsp/dp_v34.cpp. V.8 agrees on V.90 when the
// caller is an analogue modem. From phase 2 on the digital modem takes
// the part of the V.34 caller: its INFO0d has the network's law, and the
// analogue modem's INFO1a asks for the PCM downstream (symbol rate 6)
// with the Ucode of the 2 point training (UINFO).
//
// Phase 3: the analogue modem sends S, S-bar, TRN and Ja (its DIL
// descriptor). We send Sd, Sd-bar, TRN1d and Jd until its S, then Jd'
// and the DIL until its next S-bar. Phase 4: Ri until its CPt, then the
// encoder on CPt's constellations: TRN2d, MP until CP', Ed, B1d and the
// data on CP's constellations. Upstream is V.34 at the symbol rate of
// INFO1a, as our MP asks for it.
//
// Our PCM codes go out at 8000 Hz as they are; the 9600 Hz side of the
// pump sends silence, and its echo canceller takes the PCM codes,
// converted to 9600 Hz, as its reference.

// v90Part is the state of the V.90 digital modem.
type v90Part struct {
	pcm    bool // V.8 agreed on V.90 with us as the digital modem
	pcmTx  bool // our output is the PCM transmitter's
	v90tx  v34.V90Tx
	frames v34.PcmFrames
	// cpt and cp are the analogue modem's CPt and CP.
	cpt, cp v34.V90Cp
	// refUp converts our PCM output to 9600 Hz for the echo canceller.
	refUp    dsp.Resampler
	refFifo  []float32
	sbarSeen int  // the remote's S-bar count when Jd' started
	upN      int  // the upstream rate N of the data mode (0: not set up)
	silCP    int  // the CP count when Ed ended before silence
	rnInit   bool // the encoder starts again on CPt's constellations
	rdWait   bool // our Rd once the remote's S-bar is in
	rnSbar   int  // the remote's S-bar count at its S
	mpH      [6]int
	mpHave   bool // the precoder was found for this exchange
	seqAck   bool
}

// v90Host is the host of the PCM frames of the digital modem.
type v90Host struct{ p *v34Pump }

// v90Init sets the part up when the pump is made.
func (p *v34Pump) v90Init() error {
	p.frames.Host = v90Host{p}
	p.refFifo = make([]float32, 0, 8)
	return p.refUp.Init(6, 5)
}

// law returns the G.711 law of the network.
func (p *v34Pump) law() g711.Law {
	if p.rt.ALaw {
		return g711.ALaw
	}
	return g711.ULaw
}

// v90Digital tells that the pump is in the digital modem's phases 3
// and 4.
func (p *v34Pump) v90Digital() bool { return p.state >= p3dWaitJa && p.state <= p4dTrain }

// v90Start starts phase 3 of the digital modem after INFO1a: the
// remote's V.34 signals in, our PCM signals out.
func (p *v34Pump) v90Start() Status {
	i := p.rinfo1a
	p.baudRx = i.BaudAC
	if r := p.probe.RateOfBaud[p.baudRx]; r != 0 {
		p.maxRateRx = r
	}
	p.logf("INFO1a: V.90, upstream %d baud, UINFO %d, MD %d", v34.Bauds[p.baudRx].Nominal, i.UInfo, i.MD)
	// (the low carrier that our INFO1d asked for)
	p.prxStart(false)
	p.prx.SetV90()
	p.setTx(v34TxSilence)
	// (the data frame alignment of QTS stays)
	fc, fb := p.v90tx.Clock()
	p.v90tx.Init(p.law(), i.UInfo)
	p.v90tx.SetClock(fc, fb)
	p.pcmTx = true
	p.refFifo = p.refFifo[:0]
	p.mpHave = false
	p.upN = 0
	p.setState(p3dWaitJa)
	return OK
}

// v90Stop ends the PCM output (a retrain: V.34 signals again until the
// next INFO1a).
func (p *v34Pump) v90Stop() {
	if !p.pcmTx {
		return
	}
	p.pcmTx = false
	p.refFifo = p.refFifo[:0]
	p.v90tx.Segment(v34.V90Silence)
	p.v90tx.RdReq, p.v90tx.SilReq = false, false
	p.rnInit, p.rdWait = false, false
	p.upN = 0
	p.mpHave = false
}

// pcmSample returns our PCM sample for the line, and puts it, converted
// to 9600 Hz, into refFifo for the echo canceller.
func (p *v34Pump) pcmSample() float32 {
	var x float32
	if p.k56On {
		x = float32(p.k56Sample())
	} else if p.x2On {
		x = float32(p.x2Sample())
	} else {
		x = float32(p.v90tx.Sample())
	}
	var ref [2]float32
	n := p.refUp.Run(x, &ref)
	for k := 0; k < n && len(p.refFifo) < cap(p.refFifo); k++ {
		p.refFifo = append(p.refFifo, ref[k])
	}
	return x
}

// pcmRef takes the next sample of refFifo: the echo canceller's
// reference at 9600 Hz.
func (p *v34Pump) pcmRef() float32 {
	if len(p.refFifo) == 0 {
		return 0
	}
	r := p.refFifo[0]
	p.refFifo = append(p.refFifo[:0], p.refFifo[1:]...)
	return r
}

// v90MakeMP makes our MP (Table 16/V.90), filled to whole data frames:
// the most upstream rate we receive (from the training's mse) and the
// precoder, found once for each exchange.
//
//   - ack: the acknowledgement bit.
func (p *v34Pump) v90MakeMP(ack bool) {
	r := &p.prx
	if p.maxRateRx == 0 {
		p.maxRateRx = rateOfMSE(p.baudRx, r.MSE)
		p.logf("upstream at most %d bit/s (mse %.5f)", p.maxRateRx*2400, r.MSE)
	}
	// (V.90's upstream starts at 4800 bit/s, Table 17/V.90)
	p.maxRateRx = max(p.maxRateRx, p.rateFloor())
	// The precoder once for the exchange: each MP of it asks for the
	// same (the analogue modem may take the first, or the last).
	if !p.mpHave {
		h, gain := r.Precoder()
		p.logf("V.90 precoding would gain %.2f dB: h %v", gain, h)
		p.mpH = [6]int{}
		if gain >= precodeMin {
			p.mpH = h
		}
		p.mpHave = true
	}
	f := &p.frames
	f.Seq = append(f.Seq[:0], v34.V90MPBuild(p.maxRateRx, v34Trellis, 1, int(b2u(ack)), 0x1FFF, &p.mpH)...)
	for len(f.Seq)%f.D != 0 {
		f.Seq = append(f.Seq, 0)
	}
	f.SeqPos = 0
	f.SeqAck = ack
}

// FsReinit puts the encoder back on CPt's constellations after Rd or
// Rt: TRN2d, MP and Ed from cleared scrambler and filters.
func (h v90Host) FsReinit(t *v34.V90Tx) {
	p := h.p
	if p.rnInit {
		p.rnInit = false
		p.frames.D = p.cpt.Drn + 8
		t.Enc.Init(&p.cpt, p.frames.D, &t.Lin)
	}
}

// FsDataCP returns CP's constellations: B1d and the data.
func (h v90Host) FsDataCP() *v34.V90Cp { return &h.p.cp }

// FsSeqNext makes MP again, until CP's acknowledgement (or E).
func (h v90Host) FsSeqNext(bool) { h.p.v90MakeMP(h.p.prx.EvCP) }

// FsAcked tells that the remote acknowledged our MP (or its E came).
func (h v90Host) FsAcked() bool { return h.p.prx.EvCPAck || h.p.prx.EvE }

// FsSilence tells that the remote's CPs' asked for silence after Ed
// (9.6.1.2.5/V.90).
func (h v90Host) FsSilence() bool { return h.p.prx.CPSilence }

// FsData gives the data bits.
func (h v90Host) FsData(b []byte) { h.p.getBits(b) }

// FsSeqFrame does nothing.
func (v90Host) FsSeqFrame() {}

// FsToEd does nothing.
func (v90Host) FsToEd() {}

// FsEdEnd keeps the count of the CPs received by the end of Ed.
func (h v90Host) FsEdEnd() { h.p.silCP = h.p.prx.CPCount }

// v90DataSetup sets the upstream data mode up, as our MP asked for it.
// It returns false when there is no common upstream rate.
func (p *v34Pump) v90DataSetup() bool {
	mask := p.cp.RateMask & 0x1FFF
	n := p.maxRateRx
	for ; n >= 2; n-- {
		if mask>>(n-2)&1 != 0 && v34.RateAllowed(p.baudRx, n) {
			break
		}
	}
	var pr v34.Params
	if n < 2 || pr.Init(p.baudRx, n, true, false) != nil {
		return false
	}
	pr.States = 16 << v34Trellis
	// the analogue modem precodes with what our last MP said
	pr.SetPrecoder(p.mpH)
	p.prx.StartData(&pr)
	p.statCoding(true, Coding{States: pr.States, Precoding: pr.Precode, Shaping: true})
	p.upN = n
	p.rateRx = pr.Rate
	p.rateTx = (p.cp.Drn + 20) * 8000 / 6
	p.logf("V.90 rates: down %d, up %d", p.rateTx, p.rateRx)
	return true
}

// v90Renegotiate starts a rate renegotiation of V.90 (9.6/V.90), ours or
// in answer to the analogue modem's S: Rd, Rd-bar (after its S-bar when
// it started), TRN2d, MP with the upstream rate that we can receive now,
// MP', Ed, B1d.
//
//   - why: the reason, for the log.
//   - n: the most upstream rate N.
//   - remote: the analogue modem started it.
func (p *v34Pump) v90Renegotiate(why string, n int, remote bool) {
	p.renegs++
	p.statReneg(remote)
	p.logf("V.90 renegotiation %d (%s): upstream at most %d, mse %.3f", p.renegs, why, n*2400, p.prx.MSE)
	p.renegotiating = true
	p.maxRateRx = n
	p.upN = 0
	p.mpHave = false
	p.frames.AckSent = false
	r := &p.prx
	r.EvCP, r.EvCPAck, r.EvE = false, false, false
	r.CPSilence = false
	p.rnHi, p.rnLo, p.bad = 0, 0, 0
	p.rdWait = remote
	p.rnSbar = r.SbarCount
	if !remote {
		p.v90RdStart()
	}
	// no E 5000 ms and 2 round trips after Rd-bar: a retrain
	p.moveDeadline(5500, 3*p.rtd)
	p.setState(p4dTrain)
}

// v90RdStart sends our Rd (9.6/V.90): the encoder starts again on CPt's
// constellations with TRN2d.
func (p *v34Pump) v90RdStart() {
	p.logf("V.90 Rd")
	p.v90tx.RdReq = true
	p.rnInit = true
	p.frames.Start(v34.PcmTRN, p.frames.D)
}

// v90Step runs one sample of the digital modem's phases 3 and 4.
//
//   - c: the samples in the state.
func (p *v34Pump) v90Step(c int) Status {
	t, r := &p.v90tx, &p.prx
	switch p.state {
	case p3dWaitJa:
		if r.EvJa {
			t.Dil = r.Dil
			p.logf("Ja: DIL N %d, LSP %d, LTP %d", r.Dil.N, r.Dil.LSP, r.Dil.LTP)
			p.setState(p3dPause)
		}
	case p3dPause:
		// The analogue modem stops Ja when it sees Sd.
		if c >= p.ms(50) {
			p.setState(p3dSd)
			// (the Agere modem trains on TRN1d for 0.6 s and then
			// decides on it for 0.9 s before it looks for Jd)
			t.Trn1dLen = 8000
			t.Segment(v34.V90Sd)
			r.EvS = false
		}
	case p3dSd:
		if t.Seg == v34.V90Jd {
			p.setState(p3dJd)
			r.EvS = false
		}
	case p3dJd:
		// until the remote's S
		if r.EvS {
			p.logf("V.90: S after %d Jd", t.JdFrames)
			t.EndJd()
			p.setState(p3dJdp)
			p.sbarSeen = r.SbarCount
			// (the analogue modem may send TRN1a in place of
			// silence while it takes in the DIL)
			r.SInTrn = true
		}
	case p3dJdp:
		// S-bar answers Jd'; with a DIL a second S to S-bar ends it
		switch {
		case t.Next && t.Dil.N == 0:
			p.setState(p4dStart)
		case t.Seg == v34.V90Dil && r.SbarCount >= p.sbarSeen+2:
			p.logf("V.90: the DIL ends after %d rounds", t.DilRounds)
			r.SInTrn = false
			t.EndDil()
			p.setState(p3dDilEnd)
		}
	case p3dDilEnd:
		if t.Next {
			p.setState(p4dStart)
		}
	case p4dStart:
		// Ri until CPt
		t.Segment(v34.V90Ri)
		p.setState(p4dRi)
	case p4dRi:
		if r.EvCPt && t.N >= 192 {
			if p.cpt.Parse(r.CPRaw) != nil {
				return OK
			}
			d := p.cpt.Drn + 8
			if !t.Enc.Init(&p.cpt, d, &t.Lin) {
				p.fail = "V.90: CPt does not fit"
				return Error
			}
			p.frames.Start(v34.PcmTRN, d)
			t.GetFrame = p.frames.Frame
			t.EndRi()
			p.logf("V.90 CPt: D %d, K %d, M %v, Sr %d, ld %d", d, t.Enc.K, t.Enc.M, p.cpt.SR, p.cpt.LD)
			p.setState(p4dTrain)
		}
	case p4dTrain:
		return p.v90Train()
	}
	return OK
}

// v90Train runs one sample of phase 4 from TRN2d on, and of a
// renegotiation: the analogue modem's CP sets the data mode up, its E
// starts it.
func (p *v34Pump) v90Train() Status {
	t, r, f := &p.v90tx, &p.prx, &p.frames
	// a renegotiation that the analogue modem started: Rd after its
	// S-bar
	if p.rdWait && r.SbarCount != p.rnSbar {
		p.rdWait = false
		p.v90RdStart()
	}
	// After the silence that it asked for: CP (bit 30 clear), then Rt
	// (of CPt's constellations), Rt-bar, MP (9.6.1.2.6/V.90).
	if f.Mode == v34.PcmSil && t.Seg == v34.V90Silence && r.CPCount > p.silCP && !r.CPSilence && t.Symbol()%6 == 0 {
		p.logf("V.90 Rt")
		t.StartRt()
		p.rnInit = true
		r.EvCPAck, r.EvE = false, false
		p.upN = 0
		f.Start(v34.PcmSeq, f.D)
		p.mpHave = false
		p.v90MakeMP(true)
		p.moveDeadline(5500, 3*p.rtd)
	}
	if r.EvCP && p.upN == 0 {
		if p.cp.Parse(r.CPRaw) != nil || !p.v90DataSetup() {
			// in a call: not V.32bis now
			if p.connected {
				return p.retrain("no common upstream rate")
			}
			return p.fallback("no common upstream rate")
		}
	}
	if f.Mode == v34.PcmData && r.EvE {
		return p.dataStart()
	}
	return OK
}

// v90DataStep runs one sample of the data mode with our PCM output: the
// analogue modem's tone A asks for a retrain, its S for a
// renegotiation; the upstream's quality can ask for one of ours. The
// carrier loss of the pump ends the call.
//
//   - c: the samples in data mode.
func (p *v34Pump) v90DataStep(c int) Status {
	r := &p.prx
	switch {
	case p.rtBlocks >= 6:
		return p.retrain("tone A")
	case r.EvReng:
		r.EvReng = false
		p.v90Renegotiate("the remote's S", p.renegRate(0), true)
	case p.rnHi >= p.ms(300) && c >= p.ms(2000) && p.rateRx > 2400:
		// the line got much worse: a retrain probes it anew
		if r.MSE > 4*p.mseGood || p.rateRx/2400 <= p.rateFloor() {
			return p.retrain("errors")
		}
		p.v90Renegotiate("errors", p.renegRate(-1), false)
	case p.rnLo >= p.ms(10000):
		p.v90Renegotiate("margin", p.renegRate(1), false)
	case p.renegAt > 0 && c >= p.renegAt && !p.renegTest:
		p.renegTest = true
		p.v90Renegotiate("test", p.renegTo, false)
	case p.retrainAt > 0 && c >= p.retrainAt && p.retrains == 0:
		return p.retrain("test")
	}
	return OK
}

// Name returns the name of the modulation: V90 once our PCM output runs.
func (p *v34Pump) Name() string {
	if p.state == v91Run {
		return "V91"
	}
	if p.k56Digital() || p.k56Analogue() {
		return "K56Flex"
	}
	if p.x2Server() || p.x2Client() || p.state == x2sRun {
		return "x2"
	}
	if (p.pcmTx && p.v92On) || p.state == v92Run || p.v92aUpOn {
		return "V92"
	}
	if p.pcmTx || p.v90aRx {
		return "V90"
	}
	return p.Base.Name()
}
