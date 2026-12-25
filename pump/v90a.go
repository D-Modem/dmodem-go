// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// The V.90 analogue modem (the client end) in the V.34 pump, as the
// P3V, P4V and V90A states of dsp/dp_v34.cpp. V.8 agrees on V.90 with
// us as the analogue modem when the remote is a digital modem. From
// phase 2 on the analogue modem takes the part of the V.34 answerer:
// its INFO0a, the digital modem's INFO0d (with the network's law), and
// its INFO1a (on the digital modem's INFO1d) asks for the PCM
// downstream with the Ucode of the 2 point training (UINFO).
//
// Phase 3: we send S, S-bar, PP, TRN and Ja (our DIL descriptor) until
// the digital modem's Sd-bar; silence while its TRN1d trains our PCM
// receiver; S once its Jd is in, S-bar after its Jd'; silence while its
// DIL comes, then S and S-bar. Phase 4: CPt until its Ri-bar, SCR until
// its TRN2d shows the noise, CP, CP' once its MP is in, E once its MP'
// or Ed is in. The data mode: V.34's data encoder upstream, as its MP
// asks for it; the PCM receiver downstream on CP's constellations.
//
// The PCM receiver takes the line's 8000 Hz samples, with the echo of
// what we send (also at 8000 Hz) taken away; the 9600 Hz side of the
// pump has only the detector of the digital modem's tone B.

// v90aPart is the state of the V.90 analogue modem.
type v90aPart struct {
	v90aOn  bool // V.8 agreed on V.90 with us as the analogue modem
	v90aRx  bool // the PCM receiver has the line
	v90aV34 bool // V.90 failed: V.34 after the next retrain
	v90aLaw g711.Law
	uinfo   int // the 2 point train's Ucode that we ask for
	v90rx   v34.V90Rx
	dil     v34.V90DilDesc // the DIL that our Ja asks for
	// acpt and acp are our CPt and CP.
	acpt, acp v34.V90Cp
	limit     float64 // Table 15/V.90's power limit, rms
	cptPw     float64 // CPt's power
	cpNoise   float32 // the noise that CP was designed for
	aQuiet    int     // data mode: samples without the PCM signal
	aBad      int     // data mode: samples of the error over the noise
	aGood     int     // data mode: samples of the error well under it
	rn        int     // a renegotiation: 1 the digital modem's, 2 ours
	rnTestAt  int     // test: our renegotiation this far into data mode
	rxBits    [64]byte
}

// The states of the analogue modem, in v34.go: p3vSilence to p3vSBar3
// (phase 3), p4vCPt to p4vE (phase 4), v90aData, v90aRnS and v90aRnSBar
// (a renegotiation).

// v90aInit sets the part up when the pump is made.
func (p *v34Pump) v90aInit() {
	p.v90rx.Logf = p.logf
	p.rnTestAt = p.ms(hooks.V90ARenegMs)
}

// v90aAnalogue tells that the pump is in the analogue modem's phases 3
// and 4, its data mode or a renegotiation.
func (p *v34Pump) v90aAnalogue() bool { return p.state >= p3vSilence && p.state <= p4uFData }

// pcmAnswerer starts phase 2 of the analogue modem of V.90 after it
// called: it takes the part of the V.34 answerer (9.2.2/V.90), with tone
// A, and the digital modem's tone B.
func (p *v34Pump) pcmAnswerer() {
	p.caller = false
	p.toneG.Init(1200, v34.ProbePeriod, v34Srate)
	p.rtInit()
	p.startP2(p2aInfo0, 2400)
}

// v90aChoose takes the digital modem's INFO1d (9.2.2.1.9, Table
// 10/V.90): of 3000, 3200 and 3429 baud (when INFO0d allows it) the
// upstream symbol rate that INFO1d gives the most for, on the carrier
// that it asks for if our INFO0a has it; and the 2 point train's Ucode.
// With no symbol rate V.34 runs instead (v90aOn false).
func (p *v34Pump) v90aChoose() {
	best, bestRate := -1, 0
	for b := v34.Baud3000; b <= v34.Baud3429; b++ {
		r := p.rinfo1c.R[b]
		if b == v34.Baud3429 && !p.rinfo0.Up3429 {
			continue
		}
		high := 0
		if b == v34.Baud3429 {
			high = -1
		} else if r.High {
			high = 1
		}
		if !v34.Info0Allows(p.info0Rates, b, high) {
			continue
		}
		if r.MaxRate != 0 && r.MaxRate >= bestRate {
			best, bestRate = b, r.MaxRate
		}
	}
	if best < 0 {
		p.logf("INFO1d: no upstream symbol rate for V.90, V.34")
		p.v90aOn = false
		return
	}
	p.baudTx = best
	p.v90aPickUinfo()
	p.logf("V.90 upstream %d baud (%d bit/s), UINFO %d", v34.Bauds[best].Nominal, bestRate*2400, p.uinfo)
}

// v90aPickUinfo sets the 2 point train's Ucode: the loudest within the
// digital modem's most power (INFO0d), 68 at least (Table 10/V.90).
func (p *v34Pump) v90aPickUinfo() {
	most := -0.5 - float64(p.rinfo0.MaxPower)/2
	rms0 := v34.RMS0(p.v90aLaw)
	u := 127
	for ; u > 67 && 20*math.Log10(float64(v34.V90UcodeLinear(p.v90aLaw, u))/rms0) > most; u-- {
	}
	p.uinfo = u
}

// v90aStart starts phase 3 (9.3.2/V.90): our V.34 transmitter at the
// upstream symbol rate on the carrier that INFO1d asked for, Ja with the
// DIL descriptor, the PCM receiver on the line. The DIL: every Ucode,
// from the loudest, 36 symbols each (H 5: 6 in each frame interval), no
// reference symbols (TP 1), signs SP of 12 whose second half is the
// first's opposite (each frame interval has 3 of each sign in a
// segment). hooks.V90ANoDil asks for none (N 0).
func (p *v34Pump) v90aStart() {
	sp := [12]byte{1, 0, 1, 1, 0, 0, 0, 1, 0, 0, 1, 1}
	r := p.rinfo1c.R[p.baudTx]
	p.ptx.Data.Get = p.getBits
	p.ptx.Init(p.baudTx, r.High, false)
	p.ptx.SetPreemph(r.Preemph)
	p.dil = v34.V90DilDesc{LSP: 1, LTP: 1}
	if !hooks.V90ANoDil {
		p.dil.N = 128
		// the loudest first: what clips spills over only into the
		// louder ones after it
		for i := range 128 {
			p.dil.Ucode[i] = byte(127 - i)
		}
		for i := range 8 {
			p.dil.H[i] = 5
			p.dil.Ref[i] = p.uinfo
		}
		p.dil.LSP = 12
		copy(p.dil.SP[:], sp[:])
		p.dil.TP[0] = 1
	}
	p.ptx.SetBits(p.dil.Build())
	p.setTx(v34TxPrimary)
	p.v90rx.Init(p.v90aLaw, p.uinfo, 8000)
	p.v90rx.DilSet(&p.dil)
	p.v90aRx = true
	p.setState(p3vSilence)
}

// v90aStop takes the PCM receiver off the line (a retrain: phase 2 is
// the V.34 receiver's).
func (p *v34Pump) v90aStop() {
	p.v90aRx = false
	p.rn = 0
	p.v92aStop()
}

// v90aLine takes one line sample at 8000 Hz for the PCM receiver: our
// echo (of y, what goes out with it) taken away. In the data mode the
// receiver's bits go to the link.
//
//   - x: the line sample.
//   - y: our sample on the line.
func (p *v34Pump) v90aLine(x, y float32) {
	p.ecSchedule()
	if !p.ec.Bypass {
		x = p.ec.Run(y, x)
	}
	p.v90rx.Line(x)
	if p.state == v90aData {
		for {
			n := p.v90rx.Take(p.rxBits[:])
			if n == 0 {
				break
			}
			p.putBits(p.rxBits[:n])
		}
	}
}

// v90aPhase4 starts phase 4 (9.4.2/V.90): the constellations of CPt
// from what the PCM receiver found, within the power that INFO0d
// allows (Table 15/V.90); CPt from a cleared scrambler and differential
// encoder (8.5.2/V.90), the PCM receiver waiting for Ri. It returns
// false when there are no constellations to ask for.
func (p *v34Pump) v90aPhase4() bool {
	var lv [6][128]float32
	rx := &p.v90rx
	p.limit = v34.V90Limit(p.rinfo0.MaxPower)
	rx.Levels(&lv)
	if !v34.V90ADesignCPT(&p.acpt, p.v90aLaw, &rx.Lin, &lv, p.limit, p.logf) || !rx.Phase4(&p.acpt) {
		p.logf("V.90: no CPt constellations")
		return false
	}
	var c v34.V90Con
	c.Init(&p.acpt, p.acpt.Drn+8, &lv)
	p.cptPw = c.Power(&rx.Lin)
	p.ptx.SetBits(p.acpt.Build())
	p.ptx.ClearScrambler()
	p.ptx.SetIdx(0)
	p.txNext(p4vCPt, v34.TxCP)
	return true
}

// v90aCPDesign designs CP's constellations (8.5.2/V.90) once TRN2d has
// shown the noise with our own signal going out: its echo, what the
// canceller leaves of it, is noise to the data mode as well. It returns
// false when there are none.
//
//   - fpe: not 0 in V.92's fast parameter exchange: the noise is the
//     data mode's error, and CP the data mode's next.
func (p *v34Pump) v90aCPDesign(fpe int) bool {
	var lv [6][128]float32
	rx := &p.v90rx
	nz := rx.Noise()
	// (in a renegotiation the noise as it is now: what its frames'
	// decisions show)
	if rx.Trn2Noise > nz || rx.Renegs > 0 {
		nz = rx.Trn2Noise
	}
	if fpe != 0 {
		nz = float32(math.Sqrt(float64(rx.DataMSE())))
	}
	p.cpNoise = nz
	rx.Levels(&lv)
	if !v34.V90ADesignCP(&p.acp, p.v90aLaw, &rx.Lin, &lv, float64(nz), p.limit, p.cptPw, rx.Jd.RateMask, p.logf) {
		p.logf("V.90: no CP constellations (noise %.1f)", nz)
		return false
	}
	if (fpe != 0 && !rx.DataCPNext(&p.acp)) || (fpe == 0 && !rx.DataCP(&p.acp)) {
		p.logf("V.90: no CP constellations (noise %.1f)", nz)
		return false
	}
	return true
}

// v90aDataSetup sets the upstream data mode up (9.4.2.4/V.90): the
// fastest rate that our CP enabled at or below the most that the
// digital modem's MP receives, with MP's trellis code, precoder and
// constellation; V.34's data encoder after our E. It returns false when
// there is no such rate.
func (p *v34Pump) v90aDataSetup() bool {
	mp := &p.v90rx.Mp
	mask := p.acp.RateMask & 0x1FFF
	n := mp.RateMax
	for ; n >= 2; n-- {
		if mask>>(n-2)&1 != 0 && v34.RateAllowed(p.baudTx, n) {
			break
		}
	}
	var pr v34.Params
	if n < 2 || mp.Trellis > 2 || pr.Init(p.baudTx, n, mp.Expanded, false) != nil {
		p.logf("V.90: no upstream rate (MP's most %d)", mp.RateMax*2400)
		return false
	}
	if mp.Nonlinear {
		pr.SetNonlinear(0.3125)
	}
	pr.States = 16 << mp.Trellis
	pr.SetPrecoder(mp.H)
	p.ptx.StartData(&pr)
	p.statCoding(false, Coding{States: pr.States, Nonlinear: mp.Nonlinear, Precoding: pr.Precode, Shaping: mp.Expanded})
	p.rateTx = pr.Rate
	p.rateRx = (p.acp.Drn + 20) * 8000 / 6
	p.logf("V.90 rates: up %d (%d states), down %d", p.rateTx, pr.States, p.rateRx)
	return true
}

// v90aReneg starts a rate renegotiation as the analogue modem
// (9.6.2/V.90): S 128 T, S-bar 16 T, SCR until the digital modem's
// TRN2d shows the noise, then CP (designed again), CP', E, B1 as in
// phase 4, on its Rd's frames. No Ed within 5000 ms and 2 round trips
// of our S-bar: a retrain.
//
//   - who: 1 the digital modem's (its Rd-bar is in), 2 ours.
//   - why: the reason, for the log.
func (p *v34Pump) v90aReneg(who int, why string) {
	rx := &p.v90rx
	p.logf("V.90 renegotiation %d (%d: %s), downstream error %.2f rms, CP's noise %.2f",
		rx.Renegs+1, who, why, math.Sqrt(float64(rx.DataMSE())), p.cpNoise)
	if who == 2 {
		rx.RenegWait()
	}
	p.aBad, p.aGood = 0, 0
	p.rn = who
	p.renegotiating = true
	p.moveDeadline(5000+128*1000/2400, 3*p.rtd)
	p.txNext(v90aRnS, v34.TxS)
}

// v90aFail ends V.90 when phase 3 or 4 or a renegotiation does not get
// through: a retrain (9.5.2.1/V.90: silence, tone A, phase 2). With no
// constellations or upstream rate to use, or after two retrains, the
// next INFO1a asks for V.34; after four the call ends.
//
//   - noPcm: there are no constellations or rates to use.
//   - why: the reason, for the log.
func (p *v34Pump) v90aFail(noPcm bool, why string) Status {
	p.logf("V.90: %s", why)
	if p.retrains >= 4 {
		p.logf("V.90: %d retrains, giving up", p.retrains)
		p.fail = why
		return Error
	}
	if noPcm || p.retrains >= 2 {
		p.v90aV34 = true
	}
	if p.v90aV34 {
		return p.retrain("V.90 failed, V.34 next")
	}
	return p.retrain("V.90 failed")
}

// v90aStep runs one sample of the analogue modem's phases 3 and 4, its
// data mode and its renegotiation.
//
//   - c: the samples in the state.
func (p *v34Pump) v90aStep(c int) Status {
	t, rx := &p.ptx, &p.v90rx
	// the digital modem's tone B: a retrain (9.5.2.2/V.90)
	if p.rtBlocks >= 6 {
		return p.retrain("tone B")
	}
	switch p.state {
	// phase 3 (9.3.2/V.90)
	case p3vSilence:
		if c >= p.ms(70) {
			p.txNext(p3vS, v34.TxS)
		}
	case p3vS:
		if t.N >= 128 {
			p.txNext(p3vSBar, v34.TxSBar)
		}
	case p3vSBar:
		if t.N >= 16 {
			p.txNext(p3vPP, v34.TxPP)
		}
	case p3vPP:
		if t.N >= 288 {
			p.txNext(p3vTRN, v34.TxTRN)
		}
	case p3vTRN:
		// 512 T at least: the digital modem trains on PP and TRN,
		// then takes Ja
		if t.N >= 2048 {
			p.txNext(p3vJa, v34.TxJa)
		}
	case p3vJa:
		if rx.EvSdBar {
			p.txNext(p3vWaitJd, v34.TxSilence)
			break
		}
		if c >= p.ms(3000) {
			return p.v90aFail(false, "no Sd-bar after Ja")
		}
	case p3vWaitJd:
		// S once Jd is in and the PCM receiver is ready (we may wait
		// 5 s, 9.3.2.7/V.90)
		if rx.EvJd > 0 && (rx.EvReady || c >= p.ms(4000)) {
			p.logf("V.90: Jd, PCM receiver mse %.4f", rx.MSE)
			p.txNext(p3vS2, v34.TxS)
			break
		}
		if c >= p.ms(4500) {
			return p.v90aFail(false, map[bool]string{true: "no Jd (trained)", false: "no Jd (not trained)"}[rx.EvTrained])
		}
	case p3vS2:
		if rx.EvJdp > 0 {
			p.txNext(p3vSBar2, v34.TxSBar)
			break
		}
		if c >= p.ms(5000) {
			return p.v90aFail(false, "no Jd'")
		}
	case p3vSBar2:
		if t.N < 16 {
			break
		}
		if p.dil.N == 0 {
			p.logf("V.90: phase 3 done (no DIL)")
			if !p.v90aPhase4() {
				return p.v90aFail(true, "no CPt")
			}
		} else {
			p.txNext(p3vDil, v34.TxSilence)
		}
	case p3vDil:
		// the DIL's rounds measured (within 5 s of S-bar,
		// 9.3.2.10/V.90): S, S-bar end it
		if rx.EvDil >= v34.V90rxDilRound {
			rx.DilAnalyse()
			p.txNext(p3vS3, v34.TxS)
			break
		}
		if c >= p.ms(4500) {
			return p.v90aFail(false, "the DIL did not come")
		}
	case p3vS3:
		if t.N >= 128 {
			p.txNext(p3vSBar3, v34.TxSBar)
		}
	case p3vSBar3:
		if t.N >= 16 {
			p.logf("V.90: phase 3 done")
			if !p.v90aPhase4() {
				return p.v90aFail(true, "no CPt")
			}
		}
	// phase 4 (9.4.2/V.90)
	case p4vCPt:
		// SCR (ones, as CP is sent: a frame of 2 bits) after the CPt
		// that goes out
		if rx.EvRiBar {
			t.CPNext = append(t.CPNext[:0], 1, 1)
			p.setState(p4vSCR)
			break
		}
		if c >= p.ms(5000) {
			return p.v90aFail(false, map[bool]string{true: "no Ri-bar (Ri seen)", false: "no Ri-bar"}[rx.EvRi])
		}
	case p4vSCR:
		// CP once TRN2d's known part is in (SCR for at most 4000 ms,
		// 9.4.2.2/V.90)
		if rx.EvTrn2 {
			if !p.v90aCPDesign(0) {
				return p.v90aFail(true, "no CP")
			}
			p.acp.Ack = 0
			t.CPNext = append(t.CPNext[:0], p.acp.Build()...)
			p.setState(p4vCP)
			break
		}
		if c >= p.ms(3500) {
			return p.v90aFail(false, "no TRN2d")
		}
	case p4vCP:
		// CP' after a CP has gone out whole
		if rx.EvMp > 0 && len(t.CPNext) == 0 && t.CPFrames >= 1 {
			p.acp.Ack = 1
			t.CPNext = append(t.CPNext[:0], p.acp.Build()...)
			p.setState(p4vCPAck)
			break
		}
		if c >= p.ms(4000) {
			p.logf("V.90: TRN2d %d of %d symbols wrong", rx.TrnSymErr, rx.TrnSym)
			return p.v90aFail(false, "no MP")
		}
	case p4vCPAck:
		if len(t.CPNext) == 0 && t.CPFrames >= 1 && (rx.EvMpAck > 0 || rx.EvEd) {
			// the data mode's encoder takes over after E
			if !p.v90aDataSetup() {
				return p.v90aFail(true, "no upstream rate")
			}
			t.CPToE = true
			p.setState(p4vE)
			break
		}
		if c >= p.ms(4000) {
			return p.v90aFail(false, "no MP'")
		}
	case p4vE:
		// B1d in and our E out (B1, the encoder's first frame of
		// ones, after it)
		if rx.EvB1d && t.Seg == v34.TxData {
			return p.v90aDataStart()
		}
		if c >= p.ms(4000) {
			return p.v90aFail(false, map[bool]string{true: "no B1d (Ed seen)", false: "no B1d"}[rx.EvEd])
		}
	case v90aData:
		return p.v90aDataStep(c)
	case v90aRnS:
		if t.N >= 128 {
			p.txNext(v90aRnSBar, v34.TxSBar)
		}
	case v90aRnSBar:
		// then SCR (as in phase 4: ones, as CP is sent) while TRN2d
		// comes, and CP once it shows the noise
		if t.N >= 16 {
			t.SetBits([]byte{1, 1})
			t.ClearScrambler()
			t.SetIdx(0)
			p.txNext(p4vSCR, v34.TxCP)
		}
	}
	return OK
}

// v90aDataStart goes to the data mode after B1d: a Connect after the
// start-up; after a retrain or a renegotiation the new rates, and no
// Connect.
func (p *v34Pump) v90aDataStart() Status {
	p.setState(v90aData)
	p.setRates(p.rateTx, p.rateRx)
	p.aQuiet = 0
	p.rtBlocks = 0
	p.deadline = 0
	p.mohEnd = 0
	p.mohBacked = false
	// with PCM upstream the log tells V.92, as the C++ modem's does
	ver := "V.90"
	if p.v92aUpOn {
		ver = "V.92"
	}
	switch {
	case p.rn != 0:
		p.rn = 0
		p.renegotiating = false
		p.v90rx.EvRd, p.v90rx.EvRdBar = false, false
		p.logf("%s renegotiated %d/%d (analogue modem)", ver, p.rateTx, p.rateRx)
		return OK
	case p.retraining && p.connected:
		p.retraining = false
		p.logf("%s retrained %d/%d (analogue modem)", ver, p.rateTx, p.rateRx)
		return OK
	}
	p.retraining = false
	p.connected = true
	p.logf("%s connect %d/%d (analogue modem)", ver, p.rateTx, p.rateRx)
	return p.connectAt(p.rateTx, p.rateRx)
}

// v90aDataStep runs one sample of the data mode: the PCM signal gone
// ends the call (carrier lost); the digital modem's Rd starts its
// renegotiation; the downstream's error can start one of ours.
//
//   - c: the samples in data mode.
func (p *v34Pump) v90aDataStep(c int) Status {
	rx := &p.v90rx
	p.aQuiet = count(rx.DPow < 1e-3*rx.Level*rx.Level, p.aQuiet)
	p.carrierLossTick(p.aQuiet == 0, p.ms(carrierDropMs))
	if c%p.ms(1000) == 0 {
		p.logf("V.90 data: error %.2f rms, timing %+.2f ppm, phase %+.3f",
			math.Sqrt(float64(rx.DataMSE())), rx.PPM(), rx.TPhase())
	}
	// Ours (9.6.2.1/V.90): the downstream's error 2.5 times the noise
	// that CP was designed for (8 dB worse) for a second, or under half
	// of it for 20 s with a faster CP to be had.
	er := float32(math.Sqrt(float64(rx.DataMSE())))
	settled := c >= p.ms(2000)
	p.aBad = count(settled && er > 2.5*p.cpNoise, p.aBad)
	p.aGood = count(settled && er < 0.5*p.cpNoise && p.acp.Drn < 22, p.aGood)
	// with PCM upstream, V.92's renegotiation and fast parameter
	// exchange (v92a.go)
	if p.v92aDataStep(c) {
		return OK
	}
	// the digital modem's (its Rd: no data from it on), our S after its
	// Rd-bar (9.6.2.2/V.90)
	if rx.EvRdBar {
		p.v90aReneg(1, "the digital modem's Rd")
		return OK
	}
	if rx.EvRd {
		return OK
	}
	switch {
	case p.aBad >= p.ms(1000):
		p.v90aReneg(2, "errors")
	case p.aGood >= p.ms(20000):
		p.v90aReneg(2, "margin")
	case p.rnTestAt > 0 && c >= p.rnTestAt && rx.Renegs == 0:
		p.v90aReneg(2, "test")
	case p.retrainAt > 0 && c >= p.retrainAt && p.retrains == 0:
		return p.retrain("test")
	}
	return OK
}
