// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// The decoder (clause 4/G.729 with the changes of Annex A): the
// parameters to the excitation and the synthesis, the concealment of
// lost frames, the postfilter of Annex A and the high-pass filter of
// the output.

// The LSPs of the comfort noise at the start.
var lspSidInit = [m]int16{31441, 27566, 21458, 13612, 4663, -4663, -13612,
	-21458, -27566, -31441}

// Decoder is a G.729 Annex A decoder with its postfilter. Use
// NewDecoder to make one.
type Decoder struct {
	fx
	oldExc    [lFrame + pitMax + lInterpol]int16
	lspOld    [m]int16
	memSyn    [m]int16
	sharp     int16
	oldT0     int16
	gainCode  int16
	gainPitch int16
	lsp       lspPast
	prevMa    int16    // the mode of the last good frame
	prevLsp   [m]int16 // the LSFs of the last good frame
	pastQuaEn [4]int16
	seedFer   int16 // the random codebook of lost frames
	// The comfort noise of Annex B.
	seed     int16
	pastFtyp Type
	sidSav   int16
	shSidSav int16
	curGain  int16
	sidGain  int16
	lspSid   [m]int16
	synthBuf [lFrame + m]int16 // the synthesis, with m samples before it
	// The postfilter.
	res2Buf     [pitMax + lSubfr]int16
	scalRes2Buf [pitMax + lSubfr]int16
	memSynPst   [m]int16
	memPre      int16
	pastGain    int16
	hp          highPass
}

// NewDecoder returns a decoder as at the start.
func NewDecoder() *Decoder {
	d := &Decoder{}
	d.Reset()
	return d
}

// Reset starts a new call: the decoder is as at the start.
func (d *Decoder) Reset() {
	*d = Decoder{}
	d.lspOld = lspInit
	d.sharp = sharpMin
	d.oldT0 = 60
	d.lsp.reset()
	d.prevLsp = d.lsp.freqPrev[0]
	for i := range d.pastQuaEn {
		d.pastQuaEn[i] = -14336
	}
	d.seedFer = 21845
	d.pastGain = 4096
	d.lspSid = lspSidInit
	d.seed = initSeed
	d.pastFtyp = Speech
	d.shSidSav = 1
	d.sidGain = sidGainOf(0)
}

// dLsp decodes the LSFs into lspQ. For a lost frame it uses the last
// ones again, and moves the MA past on with what they would be coded
// as (4.4.1/G.729).
func (d *Decoder) dLsp(prm, lspQ []int16, erase bool) {
	var lsfQ [m]int16
	if !erase {
		mode := d.shr(prm[0], nc0B) & 1
		code0 := prm[0] & (nc0 - 1)
		code1 := d.shr(prm[1], nc1B) & (nc1 - 1)
		code2 := prm[1] & (nc1 - 1)
		d.lspGetQuant(code0, code1, code2, mode, &d.lsp, lsfQ[:])
		copy(d.prevLsp[:], lsfQ[:])
		d.prevMa = mode
	} else {
		var buf [m]int16
		lsfQ = d.prevLsp
		d.lspPrevExtract(d.prevLsp[:], buf[:], &fg[d.prevMa],
			&fgSumInv[d.prevMa], &d.lsp)
		d.lsp.update(buf[:])
	}
	d.lsfLsp2(lsfQ[:], lspQ)
}

// decLag3 decodes the pitch lag from its index (4.1.3/G.729). The lag
// of the second subframe is relative to T0 of the first.
func (o *fx) decLag3(index int16, iSubfr int, T0, T0frac *int16) {
	if iSubfr == 0 {
		if o.sub(index, 197) < 0 {
			*T0 = o.add(o.mult(o.add(index, 2), 10923), 19)
			i := o.add(o.add(*T0, *T0), *T0)
			*T0frac = o.add(o.sub(index, i), 58)
		} else {
			*T0 = o.sub(index, 112)
			*T0frac = 0
		}
		return
	}
	T0min := o.sub(*T0, 5)
	if o.sub(T0min, pitMin) < 0 {
		T0min = pitMin
	}
	T0max := o.add(T0min, 9)
	if o.sub(T0max, pitMax) > 0 {
		T0min = o.sub(pitMax, 9)
	}
	i := o.sub(o.mult(o.add(index, 2), 10923), 1)
	*T0 = o.add(i, T0min)
	i = o.add(o.add(i, i), i)
	*T0frac = o.sub(o.sub(index, 2), i)
}

// decodAcelp puts the fixed codevector from the index of its positions
// and its signs into cod.
func (o *fx) decodAcelp(sign, index int16, cod []int16) {
	var pos [4]int16
	i := index & 7
	pos[0] = o.add(i, o.shl(i, 2))
	index = o.shr(index, 3)
	i = index & 7
	i = o.add(i, o.shl(i, 2))
	pos[1] = o.add(i, 1)
	index = o.shr(index, 3)
	i = index & 7
	i = o.add(i, o.shl(i, 2))
	pos[2] = o.add(i, 2)
	index = o.shr(index, 3)
	j := index & 1
	index = o.shr(index, 1)
	i = index & 7
	i = o.add(i, o.shl(i, 2))
	i = o.add(i, 3)
	pos[3] = o.add(i, j)
	for n := 0; n < lSubfr; n++ {
		cod[n] = 0
	}
	for n := 0; n < 4; n++ {
		if sign&1 != 0 {
			cod[pos[n]] = 8191
		} else {
			cod[pos[n]] = -8192
		}
		sign = o.shr(sign, 1)
	}
}

// decGain decodes the gains from their index (4.1.5/G.729). For a lost
// frame it uses the last ones, attenuated (4.4.2/G.729).
func (d *Decoder) decGain(index int16, code []int16, bfi bool) {
	if bfi {
		d.gainPitch = d.mult(d.gainPitch, 29491)
		if d.sub(d.gainPitch, 29491) > 0 {
			d.gainPitch = 29491
		}
		d.gainCode = d.mult(d.gainCode, 32111)
		d.gainUpdateErasure(&d.pastQuaEn)
		return
	}
	index1 := imap1[d.shr(index, ncode2B)]
	index2 := imap2[index&(ncode2-1)]
	d.gainPitch = d.add(gbk1[index1][0], gbk2[index2][0])
	gcode0, expGcode0 := d.gainPredict(&d.pastQuaEn, code)
	gbk12 := d.lAdd(int32(gbk1[index1][1]), int32(gbk2[index2][1]))
	tmp := extractL(d.lShr(gbk12, 1))
	t := d.lMult(tmp, gcode0)
	t = d.lShl(t, d.add(negate(expGcode0), -12-1+1+16))
	d.gainCode = extractH(t)
	d.gainUpdate(&d.pastQuaEn, gbk12)
}

// synthesis puts the excitation of a subframe through its filter Az
// into synth. On an overflow it scales the past of the excitation down
// and does it again.
func (d *Decoder) synthesis(exc, Az, synth []int16, iSubfr int) {
	d.ovf = false
	d.synFilt(Az, exc[iSubfr:], synth[iSubfr:], lSubfr, d.memSyn[:], false)
	if d.ovf {
		for i := range d.oldExc {
			d.oldExc[i] = d.shr(d.oldExc[i], 2)
		}
		d.synFilt(Az, exc[iSubfr:], synth[iSubfr:], lSubfr, d.memSyn[:], true)
	} else {
		copy(d.memSyn[:], synth[iSubfr+lSubfr-m:iSubfr+lSubfr])
	}
}

// decCng makes the comfort noise of Annex B for a SID frame (parm its
// parameters) or a frame not sent (B.4.4 and B.5/G.729).
func (d *Decoder) decCng(parm []int16, sid bool, At []int16) {
	first := d.pastFtyp == Speech
	if sid {
		d.sidGain = sidGainOf(parm[3])
		d.sidLsfqDecode(parm, d.lspSid[:], &d.lsp)
	} else if first {
		// The first SID frame is lost: use the energy of the last
		// speech.
		ener, sh := [nbGain]int16{d.sidSav}, [nbGain]int16{d.shSidSav}
		idx, _ := d.quaSidgain(&ener, &sh, 0)
		d.sidGain = sidGainOf(idx)
	}
	if first {
		d.curGain = d.sidGain
	} else {
		d.curGain = d.multR(d.curGain, 28672)
		d.curGain = d.add(d.curGain, d.multR(d.sidGain, 4096))
	}
	d.calcExcRand(d.curGain, d.oldExc[:], excAt, &d.seed, nil)
	d.intQlpc(d.lspOld[:], d.lspSid[:], At)
	d.lspOld = d.lspSid
}

// frameEnd ends a frame: it keeps the energy that a lost first SID
// frame would have (Annex B) and moves the past of the excitation on.
// It returns ftyp.
func (d *Decoder) frameEnd(exc []int16, bfi bool, ftyp Type) Type {
	if !bfi {
		var t int32
		for i := 0; i < lFrame; i++ {
			t = d.lMac(t, exc[i], exc[i])
		}
		d.shSidSav = normL(t)
		d.sidSav = d.round(d.lShl(t, d.shSidSav))
		d.shSidSav = d.sub(16, d.shSidSav)
	}
	copy(d.oldExc[:pitMax+lInterpol], d.oldExc[lFrame:])
	d.pastFtyp = ftyp
	return ftyp
}

// decodLd8a decodes one frame into its synthesis (4.1/G.729). parm has
// the parameters after the bad frame indicator, as prm[1..11] of the
// Recommendation, with the parity bit replaced by its check (non-zero:
// bad), or the parameters of a SID frame. It puts the filters and lags
// for the postfilter into At and T2, and returns the type of the frame
// (for a lost one, that of the last frame).
func (d *Decoder) decodLd8a(parm []int16, bfi bool, ftyp Type, synth,
	At, T2 []int16) Type {
	var lspNew [m]int16
	var code [lSubfr]int16
	exc := d.oldExc[excAt:]

	if bfi {
		if d.pastFtyp == Speech {
			ftyp = Speech
		} else {
			ftyp = None
		}
	}
	if ftyp != Speech {
		d.decCng(parm, ftyp == SID, At)
		for iSubfr, n := 0, 0; iSubfr < lFrame; iSubfr, n = iSubfr+lSubfr, n+1 {
			d.synthesis(exc, At[n*mp1:], synth, iSubfr)
			T2[n] = d.oldT0
		}
		d.sharp = sharpMin
		return d.frameEnd(exc, bfi, ftyp)
	}
	d.seed = initSeed

	d.dLsp(parm, lspNew[:], bfi)
	parm = parm[2:]
	d.intQlpc(d.lspOld[:], lspNew[:], At)
	d.lspOld = lspNew

	var T0, T0frac int16
	for iSubfr, n := 0, 0; iSubfr < lFrame; iSubfr, n = iSubfr+lSubfr, n+1 {
		index := parm[0]
		parm = parm[1:]
		badPitch := bfi
		if iSubfr == 0 {
			badPitch = d.add(b2i16(bfi), parm[0]) != 0
			parm = parm[1:]
		}
		if !badPitch {
			d.decLag3(index, iSubfr, &T0, &T0frac)
			d.oldT0 = T0
		} else {
			T0 = d.oldT0
			T0frac = 0
			d.oldT0 = d.add(d.oldT0, 1)
			if d.sub(d.oldT0, pitMax) > 0 {
				d.oldT0 = pitMax
			}
		}
		T2[n] = T0

		d.predLt3(d.oldExc[:], excAt+iSubfr, T0, T0frac, lSubfr)

		if bfi {
			parm[0] = d.random16(&d.seedFer) & 0x1fff
			parm[1] = d.random16(&d.seedFer) & 0x000f
		}
		d.decodAcelp(parm[1], parm[0], code[:])
		parm = parm[2:]
		j := d.shl(d.sharp, 1)
		if d.sub(T0, lSubfr) < 0 {
			for i := int(T0); i < lSubfr; i++ {
				code[i] = d.add(code[i], d.mult(code[i-int(T0)], j))
			}
		}

		d.decGain(parm[0], code[:], bfi)
		parm = parm[1:]
		d.sharp = d.gainPitch
		if d.sub(d.sharp, sharpMax) > 0 {
			d.sharp = sharpMax
		}
		if d.sub(d.sharp, sharpMin) < 0 {
			d.sharp = sharpMin
		}

		for i := 0; i < lSubfr; i++ {
			t := d.lMult(exc[i+iSubfr], d.gainPitch)
			t = d.lMac(t, code[i], d.gainCode)
			t = d.lShl(t, 1)
			exc[i+iSubfr] = d.round(t)
		}

		d.synthesis(exc, At[n*mp1:], synth, iSubfr)
	}
	return d.frameEnd(exc, bfi, Speech)
}

// b2i16 returns 1 for true and 0 for false.
func b2i16(b bool) int16 {
	if b {
		return 1
	}
	return 0
}

// pitPstFilt is the long-term postfilter (A.4.2.1/G.729). It finds the
// best integer lag of the residual about the lag of the decoder, and
// adds its harmonic if it is strong enough. signal and scalSig are the
// residual and its scaled copy, with the subframe at index at and the
// past before it.
func (o *fx) pitPstFilt(signal, scalSig []int16, at int, t0Min, t0Max int16,
	signalPst []int16) {
	corMax := int32(min32)
	t0 := t0Min
	for i := t0Min; i <= t0Max; i++ {
		var corr int32
		deb := at - int(i)
		for j := 0; j < lSubfr; j++ {
			corr = o.lMac(corr, scalSig[at+j], scalSig[deb+j])
		}
		if o.lSub(corr, corMax) > 0 {
			corMax = corr
			t0 = i
		}
	}
	ener := int32(1)
	for i := 0; i < lSubfr; i++ {
		v := scalSig[at+i-int(t0)]
		ener = o.lMac(ener, v, v)
	}
	ener0 := int32(1)
	for i := 0; i < lSubfr; i++ {
		ener0 = o.lMac(ener0, scalSig[at+i], scalSig[at+i])
	}
	if corMax < 0 {
		corMax = 0
	}
	temp := corMax
	if ener > temp {
		temp = ener
	}
	if ener0 > temp {
		temp = ener0
	}
	j := normL(temp)
	cmax := o.round(o.lShl(corMax, j))
	en := o.round(o.lShl(ener, j))
	en0 := o.round(o.lShl(ener0, j))

	temp = o.lMult(cmax, cmax)
	temp = o.lSub(temp, o.lShr(o.lMult(en, en0), 1))
	if temp < 0 {
		copy(signalPst[:lSubfr], signal[at:at+lSubfr])
		return
	}
	var g0, gain int16
	if o.sub(cmax, en) > 0 {
		g0 = invGammaP
		gain = gammaP2
	} else {
		cmax = o.shr(o.mult(cmax, gammaP), 1)
		en = o.shr(en, 1)
		if i := o.add(cmax, en); i > 0 {
			gain = o.divS(cmax, i)
			g0 = o.sub(32767, gain)
		} else {
			g0 = 32767
			gain = 0
		}
	}
	for i := 0; i < lSubfr; i++ {
		signalPst[i] = o.add(o.mult(g0, signal[at+i]),
			o.mult(gain, signal[at+i-int(t0)]))
	}
}

// preemphasis is the tilt compensation: 1 - g z^-1 on sig.
func (o *fx) preemphasis(memPre *int16, sig []int16, g int16) {
	temp := sig[lSubfr-1]
	for i := lSubfr - 1; i > 0; i-- {
		sig[i] = o.sub(sig[i], o.mult(g, sig[i-1]))
	}
	sig[0] = o.sub(sig[0], o.mult(g, *memPre))
	*memPre = temp
}

// agc is the adaptive gain control (A.4.2.4/G.729): it brings sigOut
// smoothly to the energy of sigIn.
func (o *fx) agc(pastGain *int16, sigIn, sigOut []int16) {
	// energy returns the energy of x/4.
	energy := func(x []int16) int32 {
		var s int32
		for i := 0; i < lSubfr; i++ {
			v := o.shr(x[i], 2)
			s = o.lMac(s, v, v)
		}
		return s
	}
	s := energy(sigOut)
	if s == 0 {
		*pastGain = 0
		return
	}
	exp := o.sub(normL(s), 1)
	gainOut := o.round(o.lShl(s, exp))

	s = energy(sigIn)
	var g0 int16
	if s != 0 {
		n := normL(s)
		gainIn := o.round(o.lShl(s, n))
		exp = o.sub(exp, n)
		s = int32(o.divS(gainOut, gainIn))
		s = o.lShl(s, 7)
		s = o.lShr(s, exp)
		s = o.invSqrt(s)
		g := o.round(o.lShl(s, 9))
		g0 = o.mult(g, agcFac1)
	}
	gain := *pastGain
	for i := 0; i < lSubfr; i++ {
		gain = o.mult(gain, agcFac)
		gain = o.add(gain, g0)
		sigOut[i] = extractH(o.lShl(o.lMult(sigOut[i], gain), 3))
	}
	*pastGain = gain
}

// postFilter is the postfilter of Annex A (A.4.2/G.729) on the frame of
// synthBuf (the last m samples of the last frame before it): long-term,
// short-term, tilt and gain control.
func (d *Decoder) postFilter(Az4, T []int16, vad bool) {
	var res2Pst [lSubfr]int16
	var synPst [lFrame]int16
	var Ap3, Ap4 [mp1]int16
	var h [lH]int16
	syn := d.synthBuf[m:]
	res2 := d.res2Buf[pitMax:]
	scalRes2 := d.scalRes2Buf[pitMax:]
	for iSubfr, n := 0, 0; iSubfr < lFrame; iSubfr, n = iSubfr+lSubfr, n+1 {
		Az := Az4[n*mp1:]
		t0Min := d.sub(T[n], 3)
		t0Max := d.add(t0Min, 6)
		if d.sub(t0Max, pitMax) > 0 {
			t0Max = pitMax
			t0Min = d.sub(t0Max, 6)
		}
		d.weightAz(Az, gamma2Pst, Ap3[:])
		d.weightAz(Az, gamma1Pst, Ap4[:])
		d.residu(Ap3[:], d.synthBuf[:], m+iSubfr, res2, lSubfr)
		for j := 0; j < lSubfr; j++ {
			scalRes2[j] = d.shr(res2[j], 2)
		}
		if vad {
			d.pitPstFilt(d.res2Buf[:], d.scalRes2Buf[:], pitMax, t0Min, t0Max,
				res2Pst[:])
		} else {
			copy(res2Pst[:], res2[:lSubfr])
		}

		// The tilt from the impulse response of the filter.
		copy(h[:], Ap3[:])
		for i := mp1; i < lH; i++ {
			h[i] = 0
		}
		d.synFilt(Ap4[:], h[:], h[:], lH, h[m+1:], false)
		t := d.lMult(h[0], h[0])
		for i := 1; i < lH; i++ {
			t = d.lMac(t, h[i], h[i])
		}
		temp1 := extractH(t)
		t = d.lMult(h[0], h[1])
		for i := 1; i < lH-1; i++ {
			t = d.lMac(t, h[i], h[i+1])
		}
		temp2 := extractH(t)
		if temp2 <= 0 {
			temp2 = 0
		} else {
			temp2 = d.mult(temp2, mu)
			temp2 = d.divS(temp2, temp1)
		}
		d.preemphasis(&d.memPre, res2Pst[:], temp2)

		d.synFilt(Ap4[:], res2Pst[:], synPst[iSubfr:], lSubfr, d.memSynPst[:],
			true)
		d.agc(&d.pastGain, syn[iSubfr:], synPst[iSubfr:])

		copy(d.res2Buf[:pitMax], d.res2Buf[lSubfr:])
		copy(d.scalRes2Buf[:pitMax], d.scalRes2Buf[lSubfr:])
	}
	copy(d.synthBuf[:m], d.synthBuf[lFrame:])
	copy(syn[:lFrame], synPst[:])
}

// decodeFrame puts a frame (bfi: erased; typ: its type, Annex B)
// through the decoder, the postfilter and the high-pass filter into
// pcm.
func (d *Decoder) decodeFrame(typ Type, prm []int16, bfi bool, pcm []int16) {
	var parm [Prms]int16
	var AzDec [mp1 * 2]int16
	var T2 [2]int16
	switch typ {
	case Speech:
		copy(parm[:], prm[:Prms])
		// The parity check (4.1.2/G.729): 1 when it fails.
		parm[3] = d.add(d.parityPitch(parm[2]), parm[3]) & 1
	case SID:
		copy(parm[:], prm[:SidPrms])
	}
	synth := d.synthBuf[m:]
	ftyp := d.decodLd8a(parm[:], bfi, typ, synth, AzDec[:], T2[:])
	d.postFilter(AzDec[:], T2[:], ftyp == Speech)
	d.hp.post(&d.fx, synth)
	copy(pcm[:Frame], synth)
}

// Decode decodes a frame from its parameters into speech. erased tells
// that the frame was lost or is bad (4.4/G.729: it is concealed).
func (d *Decoder) Decode(prm *[Prms]int16, erased bool, pcm []int16) {
	d.decodeFrame(Speech, prm[:], erased, pcm)
}

// DecodeType decodes a frame of a type (Annex B): Speech, SID (prm has
// its SidPrms parameters) or None (prm is not read: comfort noise).
func (d *Decoder) DecodeType(typ Type, prm []int16, erased bool, pcm []int16) {
	if typ != Speech && typ != SID {
		typ = None
	}
	d.decodeFrame(typ, prm, erased, pcm)
}

// DecodeOctets decodes a frame from its octets: FrameOctets for a
// speech frame, SidOctets for a SID frame, 0 for a frame not sent.
func (d *Decoder) DecodeOctets(in []byte, pcm []int16) {
	var prm [Prms]int16
	switch {
	case len(in) >= FrameOctets:
		Unpack(in, &prm)
		d.decodeFrame(Speech, prm[:], false, pcm)
	case len(in) >= SidOctets:
		var sid [SidPrms]int16
		UnpackSID(in, &sid)
		copy(prm[:], sid[:])
		d.decodeFrame(SID, prm[:], false, pcm)
	default:
		d.decodeFrame(None, prm[:], false, pcm)
	}
}

// Erase conceals a lost frame (see Decode): speech after speech,
// comfort noise after silence.
func (d *Decoder) Erase(pcm []int16) {
	var prm [Prms]int16
	d.decodeFrame(Speech, prm[:], true, pcm)
}
