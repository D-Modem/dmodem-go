// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// V.92's PCM upstream as the analogue modem (the client end), as the
// P3U and P4U states of dsp/dp_v34.cpp. Our INFO0a tells V.92; when the
// digital modem's INFO0d tells it too and its INFO1d offers PCM
// upstream (bit 70, Table 17/V.92), our INFO1a asks for it (Table
// 18/V.92). Then phase 3 and 4 go as V.90's, with the PAM transmitter
// (v34.V92ATx) in place of the V.34 transmitter and Jp in place of Jd;
// in the data mode the upstream is PCM too.
//
// Phase 3 (9.5.2/V.92): Ru, Ru-bar, TRN1u and Ja until the digital
// modem's Sd-bar; silence while its TRN1d trains our PCM receiver; Su
// once its Jd is in; Su-bar of 24 T and Jp's fraction once its Jp is
// in; TRN1u while its DIL is measured; CPt until its Ri; E1u. Phase 4
// (9.6.2/V.92): TRN2u until its SUVd, then SUVu, one CPu after its SUVd
// (again when no acknowledgement comes in 100 ms and a round trip), all
// acknowledged once its CPd is in; E2u, then B1u and the data on its
// CPd. Then its rate renegotiations (Rd) and fast parameter exchanges
// (Rf), and ours (9.8/V.92, 9.9/V.92).

// v92aLU is LU (8.5.7/V.92) on the line.
const v92aLU = 3000

// v92aPart is the state of V.92's PCM upstream as the analogue modem.
type v92aPart struct {
	v92a     bool // V.92 is offered as the analogue modem
	v92aOn   bool // and the digital modem's INFO0d has it too
	v92aUp   bool // we ask for PCM upstream (hooks.V92A.NoUp: never)
	v92aNoUp bool // PCM upstream failed in this call: V.90 next
	v92aUpOn bool // this phase 3 is PCM upstream's
	// our INFO0a asks for the short phase 2 (9.4/V.92), and the INFO0d
	// of the digital modem too
	v92aS2Req, v92aShort2 bool
	pamTx                 bool // the PAM transmitter has the line
	patx                  v34.V92ATx
	// CPus or CPu queued (cpu of them, the last cpuN bits long, at
	// cpuAt); our sequences acknowledged, sent whole once the
	// transmitter's Seqs reaches ackSeqs
	cpu, cpuN, cpuAt int
	acked            bool
	ackSeqs          int
	upRenegs, fpes   int
	fpeWho           int // 1 the digital modem's fast parameter exchange, 2 ours
	fpeAt            int // test: our fast parameter exchange this far into data mode
}

// The states, in v34.go: p3uSilence to p3uE1u (phase 3), p4uTrn2 to
// p4uFData (phase 4, a renegotiation, a fast parameter exchange).

// v92aInit sets the part up when the pump is made.
//
//   - v92: the pump offers V.92.
func (p *v34Pump) v92aInit(v92 bool) {
	p.v92a = v92
	p.v92aUp = !hooks.V92A.NoUp
	p.fpeAt = p.ms(hooks.V92A.FpeMs)
}

// v92aUpStart starts PCM upstream's phase 3: V.90's PCM receiver and
// DIL (v90aStart), Jp in Jd's place, our signals from the PAM
// transmitter. Ja's DIL descriptor asks for every upstream rate (bits 0
// to 18: 24000 to 48000 bit/s).
func (p *v34Pump) v92aUpStart() {
	p.v90aStart()
	p.v90rx.V92 = true
	p.patx.Init(8000, v92aLU)
	p.patx.Bits = v34.V92DilBuild(&p.dil, 0x7FFFF)
	p.patx.Get = p.getBits
	p.pamTx = true
	p.setTx(v34TxSilence)
	p.setState(p3uSilence)
	p.logf("V.92: PCM upstream phase 3, LU %d", v92aLU)
}

// v92aStop takes the PAM transmitter off the line (a retrain).
func (p *v34Pump) v92aStop() {
	p.pamTx = false
	p.v92aUpOn = false
}

// pamSample returns the next sample of the PAM transmitter at 8000 Hz,
// on the network's clock once the PCM receiver has it.
func (p *v34Pump) pamSample() float32 {
	if p.v90rx.TimingOn() {
		p.patx.SetPPM(p.v90rx.PPM())
	}
	return p.patx.Sample()
}

// v92aCPt puts CPt's constellations (as V.90's analogue modem designs
// them) into the transmitter's bits in V.92's form; the PCM receiver
// waits for Ri. It returns false when there are none.
func (p *v34Pump) v92aCPt() bool {
	var lv [6][128]float32
	rx := &p.v90rx
	p.limit = v34.V90Limit(p.rinfo0.MaxPower)
	rx.Levels(&lv)
	if !v34.V90ADesignCPT(&p.acpt, p.v90aLaw, &rx.Lin, &lv, p.limit, p.logf) || !rx.Phase4(&p.acpt) {
		return false
	}
	var c v34.V90Con
	c.Init(&p.acpt, p.acpt.Drn+8, &lv)
	p.cptPw = c.Power(&rx.Lin)
	p.patx.Bits = v34.V92CptBuild(&p.acpt)
	p.logf("V.92: CPt, drn %d (%d bits)", p.acpt.Drn, len(p.patx.Bits))
	return true
}

// v92aNextSeq queues phase 4's next sequence after the one going out
// (9.6.2.1/V.92): CPu once SUVd is in (again when no acknowledgement
// comes 100 ms and a round trip after it went), else SUVu;
// acknowledged once CPd is in. It returns false when there are no
// constellations for CPu.
//
//   - fpe: 0 phase 4; in a fast parameter exchange the sequences are in
//     the data mode modulation, CPus in the digital modem's (1: the
//     downstream as it is), CPu in ours (2: designed on the data mode's
//     error).
func (p *v34Pump) v92aNextSeq(fpe int) bool {
	rx, t := &p.v90rx, &p.patx
	ack := 0
	if rx.EvCpd > 0 {
		ack = 1
	}
	fill := 24
	if fpe != 0 {
		fill = t.K
	}
	again := p.ms(100) + p.rtd + p.ms(1000*p.cpuN/2/8000)
	if rx.EvSuvd > 0 && rx.EvTrn2 && (p.cpu == 0 || (rx.EvMpAck == 0 && p.total-p.cpuAt > again)) {
		if fpe == 1 {
			// the downstream as it is: CPus
			t.Nxt = v34.V92CpusBuild(p.acp.Drn, ack, fill)
			if p.cpu == 0 {
				p.logf("V.92: FPE: CPus")
			}
		} else {
			if p.cpu == 0 {
				if !p.v90aCPDesign(fpe) {
					return false
				}
				p.logf("V.92: CPu, drn %d (fpe %d)", p.acp.Drn, fpe)
			}
			p.acp.Ack = ack
			t.Nxt = v34.V92CpuBuild(&p.acp, fill)
		}
		p.cpuN = len(t.Nxt)
		p.cpu++
		p.cpuAt = p.total
	} else {
		t.Nxt = v34.V92SuvuBuild(ack, fill)
	}
	if ack != 0 && !p.acked {
		// (after the one going out and this one)
		p.acked = true
		p.ackSeqs = t.Seqs + 2
	}
	return true
}

// v92aReneg starts a rate renegotiation of PCM upstream as the analogue
// modem (9.8.2/V.92): our Ru at the next data frame's start, Ru-bar,
// TRN2u, then phase 4 again (its TRN2d, SUVd, CPd, Ed, B1d on the PCM
// receiver: V.90's renegotiation frames), the data on at the new rates.
// No B1d in 25 s (the digital modem's own limit): a retrain.
//
//   - who: 1 the digital modem's (its Rd-bar is in), 2 ours.
//   - why: the reason, for the log.
func (p *v34Pump) v92aReneg(who int, why string) {
	p.upRenegs++
	p.logf("V.92 renegotiation %d (%d: %s), downstream error %.2f rms",
		p.upRenegs, who, why, math.Sqrt(float64(p.v90rx.DataMSE())))
	if who == 2 {
		p.v90rx.RenegWait()
	}
	p.aBad, p.aGood = 0, 0
	p.rn = who
	p.renegotiating = true
	p.deadline = p.total + p.ms(25000)
	p.patx.FpeReq = false
	p.patx.RuReq = true
	p.setState(p4uRn)
}

// v92aFpe starts a fast parameter exchange (9.9.2/V.92): RM at the next
// data frame's start, SUVu after RM' (p4uFSeq). With a prefilter our
// transmitter's filters start anew at SUVu, as the digital modem's
// receiver has them.
//
//   - who: 1 the digital modem's (its Rf-bar is in), 2 ours (the
//     digital modem answers our RM, RM' with Rf, Rf-bar).
//   - why: the reason, for the log.
func (p *v34Pump) v92aFpe(who int, why string) {
	d := &p.patx.Cpd
	pf := d.Coef[2][0] != 32767
	for i := 1; i < d.Len[2]; i++ {
		pf = pf || d.Coef[2][i] != 0
	}
	for i := 0; i < d.Len[3]; i++ {
		pf = pf || d.Coef[3][i] != 0
	}
	p.fpes++
	p.logf("V.92 fast parameter exchange %d (%d: %s), prefilter anew %v, downstream error %.2f rms",
		p.fpes, who, why, pf, math.Sqrt(float64(p.v90rx.DataMSE())))
	p.aBad, p.aGood = 0, 0
	p.rn = who
	p.fpeWho = who
	if who == 2 {
		p.v90rx.FpeWait()
	}
	p.renegotiating = true
	p.deadline = p.total + p.ms(25000)
	t := &p.patx
	t.FpeReset = pf
	t.Bits = v34.V92SuvuBuild(0, t.K)
	t.Nxt = nil
	t.E2uReq = false
	t.FpeReq = true
	p.cpu, p.acked = 0, false
	p.setState(p4uFSeq)
}

// v92aUpFail ends PCM upstream when it does not get through: V.90 for
// the rest of the call, after a retrain.
//
//   - why: the reason, for the log.
func (p *v34Pump) v92aUpFail(why string) Status {
	p.logf("V.92: PCM upstream: %s", why)
	p.v92aNoUp = true
	return p.v90aFail(false, why)
}

// v92aTakeCpd takes the digital modem's CPd for the data mode: our rates
// from it and our CPu. It returns false when the transmitter cannot
// take it.
func (p *v34Pump) v92aTakeCpd() bool {
	d := &p.v90rx.Cpd
	if !v34.V92ACpdOK(d) {
		return false
	}
	p.rateTx = (d.Drn + 17) * 8000 / 6
	p.rateRx = (p.acp.Drn + 20) * 8000 / 6
	return true
}

// v92aStep runs one sample of PCM upstream's phases 3 and 4, its
// renegotiation and its fast parameter exchange.
//
//   - c: the samples in the state.
func (p *v34Pump) v92aStep(c int) Status {
	t, rx := &p.patx, &p.v90rx
	// the digital modem's tone B: a retrain (9.5.2.2/V.90)
	if p.rtBlocks >= 6 {
		return p.retrain("tone B")
	}
	switch p.state {
	case p3uSilence:
		if c >= p.ms(70) {
			t.Segment(v34.V92ARu)
			p.setState(p3uJa)
		}
	case p3uJa:
		if rx.EvSdBar {
			t.JaStop = true
			p.setState(p3uWaitJd)
			break
		}
		// Ru and TRN1u, then 1500 ms of Ja (9.5.2.2.1/V.92)
		if c >= p.ms(2000) {
			return p.v92aUpFail("no Sd-bar after Ja")
		}
	case p3uWaitJd:
		// Su once Jd is in and the PCM receiver is ready (we may wait
		// 5 s, 9.5.2.1.6/V.92)
		if rx.EvJd > 0 && (rx.EvReady || c >= p.ms(4000)) {
			p.logf("V.92: Jd, PCM receiver mse %.4f", rx.MSE)
			t.Segment(v34.V92ASu)
			p.setState(p3uSu)
			break
		}
		if c >= p.ms(4500) {
			return p.v92aUpFail(map[bool]string{true: "no Jd (trained)", false: "no Jd (not trained)"}[rx.EvTrained])
		}
	case p3uSu:
		if rx.EvJp > 0 {
			t.JpFrac = rx.JpFrac
			t.JpReq = true
			p.setState(p3uTrn1)
			break
		}
		if c >= p.ms(5000) {
			return p.v92aUpFail("no Jp")
		}
	case p3uTrn1:
		// the DIL's rounds measured (within 5 s of Su-bar,
		// 9.5.2.1.11/V.92): CPt after 2040 T of TRN1u at least
		if rx.EvDil >= v34.V90rxDilRound || (p.dil.N == 0 && rx.EvJdp > 0) {
			if p.dil.N != 0 {
				rx.DilAnalyse()
			}
			if !p.v92aCPt() {
				return p.v92aUpFail("no CPt constellations")
			}
			t.TrnStop = true
			p.setState(p3uCPt)
			break
		}
		if c >= p.ms(5000) {
			return p.v92aUpFail(map[bool]string{true: "the DIL did not come", false: "no Jp'"}[rx.EvJdp > 0])
		}
	case p3uCPt:
		if rx.EvRi {
			t.RiSeen = true
			p.setState(p3uE1u)
			break
		}
		if c >= p.ms(5000) {
			return p.v92aUpFail("no Ri")
		}
	case p3uE1u:
		// TRN2u after it
		if t.Next {
			p.logf("V.92: PCM upstream phase 3 done")
			p.cpu, p.acked = 0, false
			p.setState(p4uTrn2)
			break
		}
		if c >= p.ms(1000) {
			return p.v92aUpFail("E1u did not go")
		}
	case p4uTrn2:
		// TRN2u until SUVd, or 12000 T of it, once TRN2d has shown
		// the noise (for CPu's design), then SUVu
		if rx.EvTrn2 && t.Seg == v34.V92ATrn2 && (rx.EvSuvd > 0 || t.N >= 12000) {
			t.Bits = v34.V92SuvuBuild(0, 24)
			t.Nxt = nil
			t.Trn2Stop = true
			p.setState(p4uSeq)
			break
		}
		if c >= p.ms(4000) {
			return p.v92aUpFail(map[bool]string{true: "no SUVd", false: "no TRN2d"}[rx.EvTrn2])
		}
	case p4uSeq:
		if t.Seg == v34.V92ASeq && t.Nxt == nil && !p.v92aNextSeq(0) {
			return p.v92aUpFail("no CP constellations")
		}
		if p.acked && t.Seqs >= p.ackSeqs && (rx.EvMpAck > 0 || rx.EvEd) {
			if !p.v92aTakeCpd() {
				return p.v92aUpFail("CPd we can't take")
			}
			t.Cpd = rx.Cpd
			t.E2uReq = true
			p.logf("V.92: E2u, B1u at %d bit/s", p.rateTx)
			p.setState(p4uData)
			break
		}
		if c >= p.ms(5000) {
			return p.v92aUpFail(p.v92aMissing())
		}
	case p4uFSeq:
		// The digital modem's: after its Rf-bar our RM, RM', then the
		// sequences as in phase 4 in the data mode modulation (CPus:
		// the downstream as it is), E2u, FB1u's 48 frames and B1u on
		// its new CPd, its B1d on our constellations as they were.
		// Ours: RM, RM' and SUVu until its Rf, Rf-bar and SUVd, then
		// the same with a CPu, its B1d on that. Its Rd before then:
		// its renegotiation instead (9.9.2.1.2/V.92).
		if rx.EvRdBar {
			p.v92aReneg(1, "the digital modem's Rd")
			break
		}
		if t.Dsrc == v34.V92ADSeq && t.Nxt == nil && !p.v92aNextSeq(p.fpeWho) {
			return p.v92aUpFail(map[bool]string{true: "FPE: no CPus", false: "FPE: no CPu"}[p.fpeWho == 1])
		}
		if p.acked && t.Seqs >= p.ackSeqs && (rx.EvMpAck > 0 || rx.EvEd) {
			if !p.v92aTakeCpd() {
				return p.v92aUpFail("FPE: CPd we can't take")
			}
			t.CpdNew = rx.Cpd
			t.E2uReq = true
			p.logf("V.92: FPE: E2u, FB1u, B1u at %d bit/s", p.rateTx)
			p.setState(p4uFData)
			break
		}
		if c >= p.ms(5000) {
			return p.v92aUpFail("FPE: " + p.v92aMissing())
		}
	case p4uFData:
		if rx.EvB1d && t.Dsrc == v34.V92ADLink && !t.B1uNext && t.Frames > 48 {
			return p.v92aDataStart("fast parameter exchange")
		}
		if c >= p.ms(4000) {
			return p.v92aUpFail(map[bool]string{true: "FPE: no B1d", false: "FPE: no Ed"}[rx.EvEd])
		}
	case p4uRn:
		// our Ru and Ru-bar out: TRN2u and phase 4's sequences again
		if t.Seg == v34.V92ATrn2 {
			t.Trn2Stop, t.E2uReq = false, false
			t.Nxt = nil
			p.cpu, p.acked = 0, false
			p.setState(p4uTrn2)
			break
		}
		if c >= p.ms(1000) {
			return p.v92aUpFail("Ru did not go")
		}
	case p4uData:
		// B1d in and our B1u out: a Connect (or the data on after a
		// renegotiation)
		if rx.EvB1d && t.Seg == v34.V92AData && t.Frames > 48 {
			return p.v92aDataStart("renegotiation")
		}
		if c >= p.ms(4000) {
			return p.v92aUpFail(map[bool]string{true: "no B1d (Ed seen)", false: "no B1d"}[rx.EvEd])
		}
	}
	return OK
}

// v92aMissing names what phase 4's sequences still wait for.
func (p *v34Pump) v92aMissing() string {
	switch {
	case p.v90rx.EvSuvd == 0:
		return "no SUVd"
	case p.v90rx.EvCpd == 0:
		return "no CPd"
	}
	return "no SUVd' or CPd'"
}

// v92aDataStart goes to the data mode after B1d (v90aDataStart).
//
//   - what: the name of a renegotiation, for the log.
func (p *v34Pump) v92aDataStart(what string) Status {
	if p.rn != 0 {
		p.logf("V.92 %s done", what)
	}
	p.fpeWho = 0
	p.v90rx.FpeOn = false
	return p.v90aDataStart()
}

// v92aDataStep runs the parts of the data mode that are PCM upstream's:
// the digital modem's rate renegotiation and fast parameter exchange,
// and ours. It returns true when it started one.
//
//   - c: the samples in data mode.
func (p *v34Pump) v92aDataStep(c int) bool {
	if !p.v92aUpOn {
		return false
	}
	rx := &p.v90rx
	switch {
	case rx.EvRdBar:
		p.v92aReneg(1, "the digital modem's Rd")
	case rx.FpeOn:
		p.v92aFpe(1, "the digital modem's Rf")
	case rx.EvRd:
		return false
	case p.aBad >= p.ms(1000):
		p.v92aReneg(2, "errors")
	case p.aGood >= p.ms(20000):
		// a fast parameter exchange: no training, the downstream's CPu
		// designed on the data mode's error
		p.v92aFpe(2, "margin")
	case p.fpeAt > 0 && c >= p.fpeAt && p.fpes == 0:
		p.v92aFpe(2, "test")
	case p.rnTestAt > 0 && c >= p.rnTestAt && p.upRenegs == 0:
		p.v92aReneg(2, "test")
	default:
		return false
	}
	return true
}
