// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The transmitter and the steps of the call of V.92's PCM upstream,
// the digital modem: after Ja, Sd to Jd, Jp and Jp' at Su's reversals,
// the DIL (or SCR) until CPt, then phase 4 (TRN2d, SUVd, CPd, Ed, B1d)
// and the data through V.90's encoder; then rate renegotiations (Rd,
// 9.8/V.92) and fast parameter exchanges (Rf, 9.9/V.92).

// makeSeq puts the next sequence into the frames' Seq, in whole frames
// of D bits: CPd (a fast parameter exchange's, or ours, designed first
// when there is none yet or a new one is due), else SUVd.
//
//   - cpd: send CPd.
//   - ack: the acknowledgement bit.
func (u *V92Up) makeSeq(cpd bool, ack bool) {
	f := &u.frames
	a := b2i(ack)
	var b []byte
	switch {
	case cpd && u.fpe:
		u.cpdFpe.Ack = a
		b = u.cpdFpe.Build(f.D)
	case cpd:
		if u.Cpd.Drn == 0 || u.cpdNew {
			u.design()
		}
		u.cpdNew = false
		u.Cpd.Ack = a
		b = u.Cpd.Build(f.D)
	default:
		b = V92SuvdBuild(a, f.D)
	}
	if cpd {
		u.cpdSent++
		u.cpdAt = 0
	}
	f.Seq = append(f.Seq[:0], b...)
	f.SeqPos = 0
	f.SeqAck = ack
}

// FsReinit puts the encoder on CPt's constellations again after Rd
// (TRN2d and the rest), or on the data mode's after Rf (from cleared
// scrambler, signs and shaping filter).
func (u *V92Up) FsReinit(t *V90Tx) {
	f := &u.frames
	if u.rnTxInit {
		u.rnTxInit = false
		f.D = u.Cpt.Drn + 8
		t.Enc.Init(&u.Cpt, f.D, &t.Lin)
	}
	if u.fpeTxInit {
		u.fpeTxInit = false
		f.D = u.Cpu.Drn + 20
		t.Enc.Init(&u.Cpu, f.D, &t.Lin)
	}
}

// FsDataCP returns CPu's constellations: B1d and the data.
func (u *V92Up) FsDataCP() *V90Cp { return &u.Cpu }

// FsSeqNext makes SUVd after TRN2d; then CPd once SUVu came (again if
// its acknowledgement does not), else SUVd again.
func (u *V92Up) FsSeqNext(first bool) {
	switch {
	case first:
		u.makeSeq(false, u.gotCpu)
	case u.gotSuvu && !u.rnSilence &&
		(u.cpdSent == 0 || (!u.gotAck && u.cpdAt > 400)) &&
		// the prefilter's design wants more of TRN2u (and SUVu and
		// CPu, which come in its modulation)
		(u.cpdSent != 0 || !u.pfOk || u.rx != v92rTrn2 || u.sym-u.e2uSym > v92PfFit+32):
		u.makeSeq(true, u.gotCpu)
	default:
		// with a silent period asked for: SUVd' (no CP before it)
		u.makeSeq(false, u.rnSilence || u.gotCpu)
	}
}

// FsSeqFrame counts the frames after our last CPd.
func (u *V92Up) FsSeqFrame() { u.cpdAt++ }

// FsAcked tells that the remote acknowledged our CPd (or its E came).
func (u *V92Up) FsAcked() bool { return u.gotAck || u.gotE2u }

// FsToEd logs Ed.
func (u *V92Up) FsToEd() { u.logf("Ed") }

// FsEdEnd does nothing.
func (u *V92Up) FsEdEnd() {}

// FsSilence tells that silence follows Ed (9.8.1.1.3/V.92).
func (u *V92Up) FsSilence() bool { return u.rnSilence }

// FsData gives the link's data bits.
func (u *V92Up) FsData(b []byte) {
	if u.GetBits != nil {
		u.GetBits(b)
		return
	}
	fill(b, 1)
}

// rnStart marks a renegotiation (or fast parameter exchange) as going
// on, from now.
func (u *V92Up) rnStart() {
	if !u.rn {
		u.rn = true
		u.rnAt = u.n
	}
}

// rnTxStart sends our Rd and phase 4 again: TRN2d, SUVd, CPd, Ed, B1d.
func (u *V92Up) rnTxStart() {
	u.logf("Rd")
	u.tx.RdReq = true
	u.rnSent = true
	u.rnStart()
	u.frames.Start(PcmTRN, u.frames.D)
	u.rnTxInit = true
	u.cpdSent = 0
	u.cpdNew = true
	u.tstep = 8
	// the analogue modem's SUVu, CPu and E2u of this one are to come
	if u.rx == v92rData || u.rx == v92rRnRu || u.rx == v92rRnWait {
		u.gotSuvu, u.gotCpu, u.gotAck, u.gotE2u = false, false, false, false
	}
	u.rnRxd = false
}

// fpeTxStart starts a fast parameter exchange (9.9/V.92), ours or in
// answer to RM, RM': Rf, Rf-bar, then SUVd, CPd, SUVd', Ed and B1d in
// the data mode modulation, from cleared scrambler, signs and shaping
// filter.
func (u *V92Up) fpeTxStart() {
	u.logf("Rf")
	u.tx.RfReq = true
	u.fpe, u.fpeRf = true, true
	u.fpeAt = u.n
	u.fpeReq = false
	u.rnRxd = false
	u.rnStart()
	// (should the design fail, its CPd has the coefficients we have)
	if u.fpeSlip {
		u.pfSlipDesign()
	}
	u.fpeDesign(u.fpeDrn, false)
	u.fpeDrn = 0
	u.fpeTxInit = true
	u.frames.Start(PcmSeq, u.frames.D)
	u.cpdSent = 0
	if u.fpeRx < 3 {
		u.gotSuvu, u.gotCpu, u.gotAck, u.gotE2u = false, false, false, false
	}
	u.makeSeq(false, false)
	u.tstep = 8
}

// txStep runs the transmitter's and the call's steps once a sample. It
// returns a V92 event.
func (u *V92Up) txStep() int {
	t, f := &u.tx, &u.frames
	if u.taBlocks >= 10 {
		u.logf("tone A")
		return V92Retrain
	}
	switch u.tstep {
	case 0:
		if u.gotJa {
			u.tstep = 1
			u.tstepAt = u.n
		}
	case 1:
		// the analogue modem stops Ja when it hears Sd
		if u.n-u.tstepAt >= 400 {
			t.Dil = u.dil
			t.Trn1dLen = 8000
			t.Segment(V90Sd)
			u.tstep = 2
		}
	case 2:
		// Su, Su-bar, Su: Jp
		if u.revs >= 2 {
			t.EndJd()
			u.tstep = 3
		}
	case 3:
		// Su-bar: Jp', the DIL or SCR
		if u.revs >= 3 {
			t.EndJd()
			u.tstep = 4
		}
	case 4:
		if u.gotCpt {
			t.EndDil()
			u.tstep = 5
		}
	case 5:
		if t.Next {
			d := u.Cpt.Drn + 8
			if !t.Enc.Init(&u.Cpt, d, &t.Lin) {
				u.logf("CPt does not fit")
				return V92Fail
			}
			t.GetFrame = f.Frame
			f.Start(PcmTRN, d)
			t.Segment(V90Ri)
			u.tstep = 6
		}
	case 6:
		if u.gotE1u {
			t.EndRi()
			u.tstep = 7
		}
	case 7:
		return u.dataStep()
	case 8:
		if ev := u.rnStep(); ev != V92None {
			return ev
		}
	}
	if !u.Connected && u.n > 8000*40 {
		u.logf("start-up timeout (tx %d, rx %d)", u.tstep, u.rx)
		return V92Fail
	}
	return V92None
}

// dataStep runs the data mode's step: the connect after B1u, then the
// tests, and the renegotiations and fast parameter exchanges that the
// analogue modem or we start.
func (u *V92Up) dataStep() int {
	f := &u.frames
	if u.b1Bad {
		u.logf("B1u does not come through")
		return V92Fail
	}
	if f.Mode == PcmData && u.rx == v92rData && u.dframes > 48 && !u.Connected {
		u.Connected = true
		u.connectN, u.rnLast = u.n, u.n
		u.pfMargin()
		// tests: our own renegotiation, our own fast parameter
		// exchange, that far into data
		if u.rnTestAt == 0 && u.opts.RenegMs > 0 {
			u.rnTestAt = u.connectN + 8*u.opts.RenegMs
			u.rnDrn = u.opts.RenegDrn
		}
		if u.fpeTestAt == 0 && u.opts.FpeMs > 0 {
			u.fpeTestAt = u.connectN + 8*u.opts.FpeMs
			u.fpeDrn = u.opts.FpeDrn
		}
		u.logf("connect %d/%d", u.RateTx(), u.RateRx())
		return V92Connect
	}
	if !u.Connected {
		return u.timeout()
	}
	if u.rnTestAt > 0 && u.n >= u.rnTestAt && u.renegs == 0 && u.rx == v92rData {
		u.rnTestAt = -1
		u.RnReq = true
	}
	if u.fpeTestAt > 0 && u.n >= u.fpeTestAt && !u.fpe && !u.fpeReq && u.rx == v92rData && !u.rn {
		u.fpeTestAt = -1
		u.fpeReq = true
	}
	switch {
	// a fast parameter exchange: the analogue modem's (after RM'), or
	// ours
	case (u.fpeRx >= 2 || u.fpeReq) && !u.fpeRf && u.rx == v92rData:
		u.fpeTxStart()
	// a renegotiation: the analogue modem's (after its Ru-bar), or ours
	case u.rx == v92rRnWait || (u.RnReq && u.rx == v92rData):
		u.rnTxStart()
	}
	return V92None
}

// timeout fails the start-up after 40 s.
func (u *V92Up) timeout() int {
	if u.n > 8000*40 {
		u.logf("start-up timeout (tx %d, rx %d)", u.tstep, u.rx)
		return V92Fail
	}
	return V92None
}

// rnStep runs a renegotiation's or a fast parameter exchange's step: as
// in phase 4, with Rt after a silent period; the end (data again), and
// the timeouts.
func (u *V92Up) rnStep() int {
	t, f := &u.tx, &u.frames
	if !u.rnSent && u.rx == v92rRnWait {
		u.rnTxStart()
	}
	// after the silence: Rt (training constellations), Rt-bar, SUVd and
	// phase 4 (9.8.1.1.4/V.92)
	if f.Mode == PcmSil && u.rnSuv2 && t.Seg == V90Silence && t.Symbol()%6 == 0 {
		u.logf("Rt")
		t.StartRt()
		u.rnSilence, u.rnWaitSuv2, u.rnSuv2 = false, false, false
		u.rnTxInit = true
		f.Start(PcmSeq, f.D)
		u.cpdSent = 0
		u.cpdNew = true
		u.gotSuvu = true
		u.gotCpu, u.gotAck, u.gotE2u = false, false, false
		u.makeSeq(false, false)
	}
	if u.b1Bad {
		u.logf("B1u does not come through")
		return V92Fail
	}
	if u.fpe && !u.fpeRf && u.fpeRx >= 2 && u.rx == v92rData {
		u.fpeTxStart()
	}
	// our Rf with no RM a second after it: a renegotiation instead, and
	// from now on
	if u.fpe && u.fpeRf && u.fpeRx == 0 && u.rx == v92rData && u.n-u.fpeAt > 8000 {
		u.logf("no RM: no fast parameter exchange, a renegotiation instead")
		u.fpeNone = true
		u.fpeStop()
		u.rnTxStart()
	}
	if f.Mode == PcmData && u.rx == v92rData && u.rnRxd && u.dframes > 48 {
		if u.fpe {
			u.fpes++
			u.logf("fast parameter exchange %d done", u.fpes)
		} else {
			u.renegs++
		}
		slip := u.fpeSlip
		if slip {
			u.slips++
		}
		u.fpe, u.fpeRf, u.fpeReq, u.fpeSlip = false, false, false, false
		u.rn, u.RnReq, u.rnSent = false, false, false
		u.rnLow, u.rnHigh = 0, 0
		u.rnLast = u.n
		u.tstep = 7
		u.logf("renegotiated %d/%d", u.RateTx(), u.RateRx())
		// (after one for the slip, the margin of the design)
		if !slip {
			u.pfMargin()
		}
		return V92Reneg
	}
	// A fast parameter exchange takes half a second (a second more when
	// it is ours): one that does not end in 3 s goes to a retrain.
	if u.fpe && u.n-u.rnAt > 8000*3 {
		u.logf("fast parameter exchange timeout (rx %d, its part %d)", u.rx, u.fpeRx)
		if u.loseE2u {
			v92E2uLost.Store(true)
		}
		u.loseE2u = false
		return V92Fail
	}
	if u.n-u.rnAt > 8000*25 {
		u.logf("renegotiation timeout (rx %d)", u.rx)
		return V92Fail
	}
	return V92None
}
