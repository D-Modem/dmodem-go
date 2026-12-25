// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// Annex B for Annex A: the voice activity detector, the discontinuous
// transmission of the encoder (when to send a SID frame, and what), the
// quantisers of the SID frame and the comfort noise that both ends make
// in its place.

const (
	nbSumAcf  = 3
	nbCurAcf  = 2
	nbGain    = 2
	sizSumAcf = nbSumAcf * mp1
	sizAcf    = nbCurAcf * mp1
)

const (
	frSidMin    int16 = 3
	fracThresh1 int16 = 4855
	fracThresh2 int16 = 3161
	aGain0      int16 = 28672
	aGain1      int16 = 4096
	frac1       int16 = 19043
	k0          int16 = 24576
	gMax        int16 = 5000
	rLsfq             = 10
	initFrame   int16 = 32
	initCount   int16 = 20
	zcStart           = 120
	zcEnd             = 200
)

var (
	// The correlations of the low band filter of the VAD.
	lbfCorr = [np + 1]int16{7869, 7011, 4838, 2299, 321, -660, -782, -484,
		-164, 3, 39, 21, 4}
	// 1/n as a shift and a factor, for the means of the first frames.
	shiftFx = [33]int16{0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		2, 2, 2, 2, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 5, 0}
	factorFx = [33]int16{32767, 16913, 17476, 18079, 18725, 19418, 20165,
		20972, 21845, 22795, 23831, 24966, 26214, 27594, 29127, 30840, 32767,
		17476, 18725, 20165, 21845, 23831, 26214, 29127, 32767, 18725, 21845,
		26214, 32767, 21845, 32767, 32767, 0}
	// The quantiser of the SID gain.
	fact       = [nbGain + 1]int16{410, 26, 13}
	marg       = [nbGain + 1]int16{0, 0, 1}
	tabSidgain = [32]int16{2, 5, 8, 13, 20, 32, 50, 64, 80, 101, 127, 160,
		201, 253, 318, 401, 505, 635, 800, 1007, 1268, 1596, 2010, 2530, 3185,
		4009, 5048, 6355, 8000, 10071, 12679, 15962}
	// The LSF quantiser of the SID frame: its predictors and codebooks
	// (a subset of those of the speech quantiser).
	noiseFgSum = [nModes][m]int16{
		{7798, 8447, 8205, 8293, 8126, 8477, 8447, 8703, 9043, 8604},
		{10514, 12402, 12833, 11914, 11447, 11670, 11132, 11311, 11844, 11447},
	}
	noiseFgSumInv = [nModes][m]int16{
		{17210, 15888, 16357, 16183, 16516, 15833, 15888, 15421, 14840, 15597},
		{12764, 10821, 10458, 11264, 11724, 11500, 12056, 11865, 11331, 11724},
	}
	ptrTab1 = [32]int16{96, 52, 20, 54, 86, 114, 82, 68, 36, 121, 48, 92, 18,
		120, 94, 124, 50, 125, 4, 100, 28, 76, 12, 117, 81, 22, 90, 116, 127,
		21, 108, 66}
	ptrTab2 = [2][16]int16{
		{31, 21, 9, 3, 10, 2, 19, 26, 4, 3, 11, 29, 15, 27, 21, 12},
		{16, 1, 0, 0, 8, 25, 22, 20, 19, 23, 20, 31, 4, 31, 20, 31},
	}
	mp = [nModes]int16{8644, 16572}
	// The MA predictors of the SID quantiser: those of the first mode,
	// and 0.6 and 0.4 of the two speech modes.
	noiseFg [nModes][maNp][m]int16
)

// init makes noiseFg from fg.
func init() {
	var o fx
	for i := 0; i < maNp; i++ {
		for j := 0; j < m; j++ {
			noiseFg[0][i][j] = fg[0][i][j]
			acc := o.lMult(fg[0][i][j], 19660)
			acc = o.lMac(acc, fg[1][i][j], 13107)
			noiseFg[1][i][j] = extractH(acc)
		}
	}
}

// vad is the voice activity detector (B.3/G.729).
type vad struct {
	meanLSF     [m]int16
	minBuffer   [16]int16
	prevMin     int16
	nextMin     int16
	min         int16
	meanE       int16
	meanSE      int16
	meanSLE     int16
	meanSZC     int16
	prevEnergy  int16
	countSil    int16
	countUpdate int16
	countExt    int16
	flag        int16
	vFlag       int16
	lessCount   int16
}

// reset sets the detector as at the start.
func (v *vad) reset() {
	*v = vad{flag: 1, min: max16}
}

// makeDec returns the decision of the VAD from the differences between
// the parameters of the frame and their means (B.3.6/G.729): true for
// speech.
func (o *fx) makeDec(dSLE, dSE, SD, dSZC int16) bool {
	// line returns a*x + b*c, shifted right by sh, plus y << 16.
	line := func(x, a, b, c int16, sh int16, y int16) int32 {
		acc := o.lMult(x, a)
		acc = o.lMac(acc, b, c)
		acc = o.lShr(acc, sh)
		return o.lAdd(acc, lDepositH(y))
	}
	if line(dSZC, -14680, 8192, -28521, 8, SD) > 0 {
		return true
	}
	if line(dSZC, 19065, 8192, -19446, 7, SD) > 0 {
		return true
	}
	if line(dSZC, 20480, 8192, 16384, 2, dSE) < 0 {
		return true
	}
	if line(dSZC, -16384, 8192, 19660, 2, dSE) < 0 {
		return true
	}
	if o.lMac(o.lMult(dSE, 32767), 1024, 30802) < 0 {
		return true
	}
	if o.lMac(o.lMac(o.lMult(SD, -28160), 64, 19988), dSE, 512) < 0 {
		return true
	}
	if o.lMac(o.lMult(SD, 32767), 32, -30199) > 0 {
		return true
	}
	if line(dSZC, -20480, 8192, 22938, 2, dSE) < 0 {
		return true
	}
	if line(dSZC, 23831, 4096, 31576, 2, dSE) < 0 {
		return true
	}
	if o.lMac(o.lMult(dSE, 32767), 2048, 17367) < 0 {
		return true
	}
	if o.lMac(o.lMac(o.lMult(SD, -22400), 32, 25395), dSLE, 256) < 0 {
		return true
	}
	if line(dSE, -30427, 256, -29959, 0, dSLE) > 0 {
		return true
	}
	if line(dSE, -23406, 512, 28087, 0, dSLE) < 0 {
		return true
	}
	return o.lMac(o.lMac(o.lMult(dSE, 24576), 1024, 29491), dSLE, 16384) < 0
}

// vadEnergy returns an energy (r0 with the exponent expR0) in the log
// domain of the VAD.
func (o *fx) vadEnergy(r0 int32, expR0 int16) int16 {
	exp, frac := o.log2(r0)
	acc := o.mpy32x16(exp, frac, 9864)
	i := o.sub(o.sub(expR0, 1), 1)
	acc = o.lMac(acc, 9864, i)
	acc = o.lShl(acc, 11)
	return o.sub(extractH(acc), 4875)
}

// coefs are the smoothing coefficients of the means (B.3.8/G.729), by
// the count of updates.
var vadCoefs = [6][6]int16{
	{24576, 8192, 26214, 6554, 19661, 13017},
	{31130, 1638, 30147, 2621, 21299, 11469},
	{31785, 983, 30802, 1966, 22938, 9830},
	{32440, 328, 31457, 1311, 24576, 8192},
	{32604, 164, 32440, 328, 24576, 8192},
	{32604, 164, 32702, 66, 24576, 8192},
}

// decide returns the decision for this frame (true: speech) from its
// second reflection coefficient rc, its unquantised LSFs, its
// autocorrelations (with the exponent expR0 of r[0]), its preprocessed
// speech, its count (1 for the first) and the decisions of the last two
// frames (B.3/G.729).
func (v *vad) decide(o *fx, rc int16, lsf []int16, rH, rL *[np + 1]int16,
	expR0 int16, sigpp []int16, frmCount int16, prev, pprev bool) bool {
	// The parameters: the energies of the full and low bands, the
	// spectral distortion, the zero crossings.
	energy := o.vadEnergy(o.lComp(rH[0], rL[0]), expR0)
	var acc int32
	for i := 1; i <= np; i++ {
		acc = o.lMac(acc, rH[i], lbfCorr[i])
	}
	acc = o.lShl(acc, 1)
	acc = o.lMac(acc, rH[0], lbfCorr[0])
	energyLow := o.vadEnergy(acc, expR0)
	acc = 0
	for i := 0; i < m; i++ {
		j := o.sub(lsf[i], v.meanLSF[i])
		acc = o.lMac(acc, j, j)
	}
	SD := extractH(acc)
	var ZC int16
	for i := zcStart + 1; i <= zcEnd; i++ {
		if o.mult(sigpp[i-1], sigpp[i]) < 0 {
			ZC = o.add(ZC, 410)
		}
	}

	// The minimum energy over the last 128 frames.
	prevMinOf := func() {
		v.prevMin = v.minBuffer[0]
		for i := 1; i < 16; i++ {
			if o.sub(v.minBuffer[i], v.prevMin) < 0 {
				v.prevMin = v.minBuffer[i]
			}
		}
	}
	if o.sub(frmCount, 129) < 0 {
		if o.sub(energy, v.min) < 0 {
			v.min = energy
			v.prevMin = energy
		}
		if frmCount&0x0007 == 0 {
			v.minBuffer[o.sub(o.shr(frmCount, 3), 1)] = v.min
			v.min = max16
		}
	}
	if frmCount&0x0007 == 0 {
		prevMinOf()
	}
	if o.sub(frmCount, 129) >= 0 {
		if (frmCount&0x0007)^0x0001 == 0 {
			v.min = v.prevMin
			v.nextMin = max16
		}
		if o.sub(energy, v.min) < 0 {
			v.min = energy
		}
		if o.sub(energy, v.nextMin) < 0 {
			v.nextMin = energy
		}
		if frmCount&0x0007 == 0 {
			copy(v.minBuffer[:15], v.minBuffer[1:])
			v.minBuffer[15] = v.nextMin
			prevMinOf()
		}
	}

	// The first frames: the means of those above the floor.
	marker := false
	if o.sub(frmCount, initFrame) <= 0 {
		if o.sub(energy, 3072) < 0 {
			marker = false
			v.lessCount++
		} else {
			marker = true
			// mean adds x/32 to the mean.
			mean := func(mean, x int16) int16 {
				return extractH(o.lMac(lDepositH(mean), x, 1024))
			}
			v.meanE = mean(v.meanE, energy)
			v.meanSZC = mean(v.meanSZC, ZC)
			for i := 0; i < m; i++ {
				v.meanLSF[i] = mean(v.meanLSF[i], lsf[i])
			}
		}
	}

	if o.sub(frmCount, initFrame) >= 0 {
		if o.sub(frmCount, initFrame) == 0 {
			// scale divides the sum by the frames counted in it.
			scale := func(x int16) int16 {
				acc := o.lMult(x, factorFx[v.lessCount])
				return extractH(o.lShl(acc, shiftFx[v.lessCount]))
			}
			v.meanE = scale(v.meanE)
			v.meanSZC = scale(v.meanSZC)
			for i := 0; i < m; i++ {
				v.meanLSF[i] = scale(v.meanLSF[i])
			}
			v.meanSE = o.sub(v.meanE, 2048)
			v.meanSLE = o.sub(v.meanE, 2458)
		}

		dSE := o.sub(v.meanSE, energy)
		dSLE := o.sub(v.meanSLE, energyLow)
		dSZC := o.sub(v.meanSZC, ZC)
		if o.sub(energy, 3072) < 0 {
			marker = false
		} else {
			marker = o.makeDec(dSLE, dSE, SD, dSZC)
		}

		// The smoothing (B.3.7/G.729).
		v.vFlag = 0
		if prev && !marker && o.add(dSE, 410) < 0 && o.sub(energy, 3072) > 0 {
			marker = true
			v.vFlag = 1
		}
		if v.flag == 1 {
			if pprev && prev && !marker &&
				o.sub(absS(o.sub(v.prevEnergy, energy)), 614) <= 0 {
				v.countExt++
				marker = true
				v.vFlag = 1
				if o.sub(v.countExt, 4) <= 0 {
					v.flag = 1
				} else {
					v.countExt = 0
					v.flag = 0
				}
			}
		} else {
			v.flag = 1
		}
		if !marker {
			v.countSil++
		}
		if marker && o.sub(v.countSil, 10) > 0 &&
			o.sub(o.sub(energy, v.prevEnergy), 614) <= 0 {
			marker = false
			v.countSil = 0
		}
		if marker {
			v.countSil = 0
		}
		if o.sub(o.sub(energy, 614), v.meanSE) < 0 &&
			o.sub(frmCount, 128) > 0 && v.vFlag == 0 && o.sub(rc, 19661) < 0 {
			marker = false
		}

		// The means follow the background noise (B.3.8/G.729).
		if o.sub(o.sub(energy, 614), v.meanSE) < 0 && o.sub(rc, 24576) < 0 &&
			o.sub(SD, 83) < 0 {
			v.countUpdate++
			row := 5
			for r := 0; r < 5; r++ {
				if o.sub(v.countUpdate, initCount+int16(r)*10) < 0 {
					row = r
					break
				}
			}
			c := &vadCoefs[row]
			// smooth returns coef*mean + cCoef*x.
			smooth := func(coef, cCoef, mean, x int16) int16 {
				return extractH(o.lMac(o.lMult(coef, mean), cCoef, x))
			}
			v.meanSE = smooth(c[0], c[1], v.meanSE, energy)
			v.meanSLE = smooth(c[0], c[1], v.meanSLE, energyLow)
			v.meanSZC = smooth(c[2], c[3], v.meanSZC, ZC)
			for i := 0; i < m; i++ {
				v.meanLSF[i] = smooth(c[4], c[5], v.meanLSF[i], lsf[i])
			}
		}
		if o.sub(frmCount, 128) > 0 &&
			((o.sub(v.meanSE, v.min) < 0 && o.sub(SD, 83) < 0) ||
				o.sub(v.meanSE, v.min) > 2048) {
			v.meanSE = v.min
			v.countUpdate = 0
		}
	}
	v.prevEnergy = energy
	return marker
}

// calcSumAcf sums nb autocorrelations (each mp1 long, with the
// exponents shAcf) into sum, and returns the exponent of the sum.
func (o *fx) calcSumAcf(acf, shAcf, sum []int16, nb int) int16 {
	sh0 := shAcf[0]
	for i := 1; i < nb; i++ {
		if o.sub(shAcf[i], sh0) < 0 {
			sh0 = shAcf[i]
		}
	}
	sh0 = o.add(sh0, 14)
	var tab [mp1]int32
	p := 0
	for i := 0; i < nb; i++ {
		temp := o.sub(sh0, shAcf[i])
		for j := 0; j < mp1; j++ {
			tab[j] = o.lAdd(tab[j], o.lShl(int32(acf[p]), temp))
			p++
		}
	}
	temp := normL(tab[0])
	for i := 0; i <= m; i++ {
		sum[i] = extractH(o.lShl(tab[i], temp))
	}
	temp = o.sub(temp, 16)
	return o.add(sh0, temp)
}

// calcRcoeff returns in RCoeff the autocorrelation of the filter Coeff,
// for the Itakura distance, and its shift.
func (o *fx) calcRcoeff(Coeff, RCoeff []int16) int16 {
	var acc int32
	for j := 0; j <= m; j++ {
		acc = o.lMac(acc, Coeff[j], Coeff[j])
	}
	sh1 := normL(acc)
	acc = o.lShl(acc, sh1)
	RCoeff[0] = o.round(acc)
	for i := 1; i <= m; i++ {
		acc = 0
		for j := 0; j <= m-i; j++ {
			acc = o.lMac(acc, Coeff[j], Coeff[j+i])
		}
		acc = o.lShl(acc, sh1)
		RCoeff[i] = o.round(acc)
	}
	return sh1
}

// cmpFilt tells whether the filter RCoeff is far (the Itakura distance
// over the threshold) from the autocorrelation acf, whose residual
// energy is alpha.
func (o *fx) cmpFilt(RCoeff []int16, shRCoeff int16, acf []int16, alpha,
	fracThresh int16) bool {
	var sh [2]int16
	ind := 1
	var t0 int32
	for {
		o.ovf = false
		temp1 := o.shr(RCoeff[0], sh[0])
		temp2 := o.shr(acf[0], sh[1])
		t0 = o.lShr(o.lMult(temp1, temp2), 1)
		for i := 1; i <= m; i++ {
			temp1 = o.shr(RCoeff[i], sh[0])
			temp2 = o.shr(acf[i], sh[1])
			t0 = o.lMac(t0, temp1, temp2)
		}
		if !o.ovf {
			break
		}
		sh[ind] = o.add(sh[ind], 1)
		ind = 1 - ind
	}
	temp1 := o.multR(alpha, fracThresh)
	t1 := o.lAdd(int32(temp1), int32(alpha))
	temp1 = o.add(shRCoeff, 9)
	temp2 := o.add(sh[0], sh[1])
	temp1 = o.sub(temp1, temp2)
	t1 = o.lShl(t1, temp1)
	t0 = o.lSub(t0, t1)
	return t0 > 0
}

// dtx is the discontinuous transmission of the encoder (B.4/G.729).
type dtx struct {
	lspSidQ    [m]int16
	pastCoeff  [mp1]int16
	RCoeff     [mp1]int16
	shRCoeff   int16
	acf        [sizAcf]int16
	shAcf      [nbCurAcf]int16
	sumAcf     [sizSumAcf]int16
	shSumAcf   [nbSumAcf]int16
	ener       [nbGain]int16
	shEner     [nbGain]int16
	frCur      int16
	curGain    int16
	nbEner     int16
	sidGain    int16
	flagChang  int16
	prevEnergy int16
	countFr0   int16
}

// reset sets the DTX as at the start.
func (d *dtx) reset() {
	*d = dtx{}
	for i := range d.shSumAcf {
		d.shSumAcf[i] = 40
	}
	for i := range d.shAcf {
		d.shAcf[i] = 40
	}
	for i := range d.shEner {
		d.shEner[i] = 40
	}
}

// updateSumAcf moves the autocorrelations of the last nbCurAcf frames
// into the past of the sum.
func (d *dtx) updateSumAcf(o *fx) {
	copy(d.sumAcf[mp1:], d.sumAcf[:sizSumAcf-mp1])
	copy(d.shSumAcf[1:], d.shSumAcf[:nbSumAcf-1])
	d.shSumAcf[0] = o.calcSumAcf(d.acf[:], d.shAcf[:], d.sumAcf[:], nbCurAcf)
}

// update is done for every frame: rH[0..m] are its autocorrelations
// (with the exponent expR), and vad is its decision.
func (d *dtx) update(o *fx, rH []int16, expR int16, vad bool) {
	copy(d.acf[mp1:], d.acf[:sizAcf-mp1])
	copy(d.shAcf[1:], d.shAcf[:nbCurAcf-1])
	d.shAcf[0] = negate(o.add(16, expR))
	copy(d.acf[:mp1], rH[:mp1])
	d.frCur = o.add(d.frCur, 1)
	if o.sub(d.frCur, nbCurAcf) == 0 {
		d.frCur = 0
		if vad {
			d.updateSumAcf(o)
		}
	}
}

// code is done for an inactive frame (B.4.1 to B.4.3/G.729). It tells
// whether to send a SID frame (its 4 parameters in ana). It puts the
// excitation of the comfort noise into exc[at:] (the past excitation
// before it) and the LP filters of the
// frame into Aq, and moves lspOldQ, the LSF past, the seed, the error
// of taming and the last filter of levinson on.
func (d *dtx) code(o *fx, exc []int16, at int, pastVad bool, lspOldQ, Aq, ana []int16,
	past *lspPast, seed *int16, excErr *[4]int32, oldA *[mp1]int16,
	oldRc *[2]int16) bool {
	for i := nbGain - 1; i >= 1; i-- {
		d.ener[i] = d.ener[i-1]
		d.shEner[i] = d.shEner[i-1]
	}

	// The filter of the last frames and its residual energy.
	var curAcf, curCoeff, zero [mp1]int16
	var bid [m]int16
	d.shEner[0] = o.calcSumAcf(d.acf[:], d.shAcf[:], curAcf[:], nbCurAcf)
	if curAcf[0] == 0 {
		d.ener[0] = 0
	} else {
		o.levinson(curAcf[:], zero[:], curCoeff[:], bid[:], &d.ener[0], oldA,
			oldRc)
	}

	// SID or nothing.
	var sid bool
	var energyq, curIgain int16
	if pastVad {
		sid = true
		d.countFr0 = 0
		d.nbEner = 1
		curIgain, energyq = o.quaSidgain(&d.ener, &d.shEner, d.nbEner)
	} else {
		d.nbEner = o.add(d.nbEner, 1)
		if o.sub(d.nbEner, nbGain) > 0 {
			d.nbEner = nbGain
		}
		curIgain, energyq = o.quaSidgain(&d.ener, &d.shEner, d.nbEner)
		if o.cmpFilt(d.RCoeff[:], d.shRCoeff, curAcf[:], d.ener[0], fracThresh1) {
			d.flagChang = 1
		}
		temp := absS(o.sub(d.prevEnergy, energyq))
		temp = o.sub(temp, 2)
		if temp > 0 {
			d.flagChang = 1
		}
		d.countFr0 = o.add(d.countFr0, 1)
		if o.sub(d.countFr0, frSidMin) < 0 {
			sid = false
		} else {
			sid = d.flagChang != 0
			d.countFr0 = frSidMin
		}
	}

	if sid {
		d.countFr0 = 0
		d.flagChang = 0
		// The average filter of the past, or this one if they differ.
		var sSumAcf [mp1]int16
		o.calcSumAcf(d.sumAcf[:], d.shSumAcf[:], sSumAcf[:], nbSumAcf)
		if sSumAcf[0] == 0 {
			d.pastCoeff = [mp1]int16{4096}
		} else {
			o.levinson(sSumAcf[:], zero[:], d.pastCoeff[:], bid[:], nil, oldA,
				oldRc)
		}
		d.shRCoeff = o.calcRcoeff(d.pastCoeff[:], d.RCoeff[:])
		lpcCoeff := d.pastCoeff[:]
		if o.cmpFilt(d.RCoeff[:], d.shRCoeff, curAcf[:], d.ener[0], fracThresh2) {
			lpcCoeff = curCoeff[:]
			d.shRCoeff = o.calcRcoeff(curCoeff[:], d.RCoeff[:])
		}
		var lspNew [m]int16
		o.azLsp(lpcCoeff, lspNew[:], lspOldQ)
		o.lsfqNoise(lspNew[:], d.lspSidQ[:], past, ana)
		d.prevEnergy = energyq
		ana[3] = curIgain
		d.sidGain = tabSidgain[curIgain]
	}

	// The comfort noise.
	if pastVad {
		d.curGain = d.sidGain
	} else {
		d.curGain = o.multR(d.curGain, aGain0)
		d.curGain = o.add(d.curGain, o.multR(d.sidGain, aGain1))
	}
	o.calcExcRand(d.curGain, exc, at, seed, excErr)
	o.intQlpc(lspOldQ, d.lspSidQ[:], Aq)
	copy(lspOldQ[:m], d.lspSidQ[:])
	if d.frCur == 0 {
		d.updateSumAcf(o)
	}
	return sid
}

// gauss returns a Gaussian number (with a deviation of 512) from 12
// uniform ones.
func (o *fx) gauss(seed *int16) int16 {
	var acc int32
	for i := 0; i < 12; i++ {
		acc = o.lAdd(acc, int32(o.random16(seed)))
	}
	acc = o.lShr(acc, 7)
	return extractL(acc)
}

// sqrtHalf returns sqrt(num / 2).
func (o *fx) sqrtHalf(num int32) int16 {
	rez, exp := int16(0), int16(0x4000)
	for i := 0; i < 14; i++ {
		acc := o.lMult(o.add(rez, exp), o.add(rez, exp))
		if o.lSub(num, acc) >= 0 {
			rez = o.add(rez, exp)
		}
		exp = o.shr(exp, 1)
	}
	return rez
}

// calcExcRand puts the excitation of the comfort noise for a frame
// (B.4.4/G.729), at the gain curGain, into exc[at:], with the past
// excitation before it. excErr is the error of
// taming of the encoder, which it moves on (nil at the decoder).
func (o *fx) calcExcRand(curGain int16, exc []int16, at int, seed *int16,
	excErr *[4]int32) {
	if curGain == 0 {
		for i := 0; i < lFrame; i++ {
			exc[at+i] = 0
		}
		if excErr != nil {
			for iSubfr := 0; iSubfr < lFrame; iSubfr += lSubfr {
				o.updateExcErr(excErr, 0, lSubfr+1)
			}
		}
		return
	}

	for iSubfr := 0; iSubfr < lFrame; iSubfr += lSubfr {
		cur := exc[at+iSubfr : at+iSubfr+lSubfr]
		// A random adaptive and fixed codebook.
		var pos, sign [4]int16
		temp1 := o.random16(seed)
		frac := o.sub(temp1&0x0003, 1)
		if o.sub(frac, 2) == 0 {
			frac = 0
		}
		temp1 = o.shr(temp1, 2)
		t0 := o.add(temp1&0x003F, 40)
		temp1 = o.shr(temp1, 6)
		temp2 := temp1 & 0x0007
		pos[0] = o.add(o.shl(temp2, 2), temp2)
		temp1 = o.shr(temp1, 3)
		sign[0] = temp1 & 0x0001
		temp1 = o.shr(temp1, 1)
		temp2 = temp1 & 0x0007
		temp2 = o.add(o.shl(temp2, 2), temp2)
		pos[1] = o.add(temp2, 1)
		temp1 = o.shr(temp1, 3)
		sign[1] = temp1 & 0x0001
		temp1 = o.random16(seed)
		temp2 = temp1 & 0x0007
		temp2 = o.add(o.shl(temp2, 2), temp2)
		pos[2] = o.add(temp2, 2)
		temp1 = o.shr(temp1, 3)
		sign[2] = temp1 & 0x0001
		temp1 = o.shr(temp1, 1)
		temp2 = temp1 & 0x000F
		pos[3] = o.add(temp2&1, 3)
		temp2 = o.shr(temp2, 1) & 7
		temp2 = o.add(o.shl(temp2, 2), temp2)
		pos[3] = o.add(pos[3], temp2)
		temp1 = o.shr(temp1, 4)
		sign[3] = temp1 & 0x0001
		Gp := o.random16(seed) & 0x1FFF
		Gp2 := o.shl(Gp, 1)

		// The Gaussian excitation at the gain.
		var excg, excs [lSubfr]int16
		var acc int32
		for i := 0; i < lSubfr; i++ {
			temp1 = o.gauss(seed)
			acc = o.lMac(acc, temp1, temp1)
			excg[i] = temp1
		}
		acc = o.invSqrt(o.lShr(acc, 1))
		hi, lo := o.lExtract(acc)
		temp1 = o.multR(curGain, frac1)
		temp1 = o.add(curGain, temp1)
		acc = o.mpy32x16(hi, lo, temp1)
		sh := normL(acc)
		temp1 = extractH(o.lShl(acc, sh))
		sh = o.sub(sh, 14)
		for i := 0; i < lSubfr; i++ {
			temp2 = o.multR(excg[i], temp1)
			excg[i] = o.shrR(temp2, sh)
		}

		// Plus that of the adaptive codebook.
		o.predLt3(exc, at+iSubfr, t0, frac, lSubfr)
		var max int16
		for i := 0; i < lSubfr; i++ {
			temp1 = o.multR(cur[i], Gp2)
			temp1 = o.add(temp1, excg[i])
			cur[i] = temp1
			temp1 = absS(temp1)
			if o.sub(temp1, max) > 0 {
				max = temp1
			}
		}
		if max == 0 {
			sh = 0
		} else {
			sh = o.sub(3, normS(max))
			if sh <= 0 {
				sh = 0
			}
		}
		for i := 0; i < lSubfr; i++ {
			excs[i] = o.shr(cur[i], sh)
		}

		// The gain of the fixed codebook: 4x^2 + 2bx + c = 0.
		var ener int32
		for i := 0; i < lSubfr; i++ {
			ener = o.lMac(ener, excs[i], excs[i])
		}
		var interExc int16
		for i := 0; i < 4; i++ {
			if sign[i] == 0 {
				interExc = o.sub(interExc, excs[pos[i]])
			} else {
				interExc = o.add(interExc, excs[pos[i]])
			}
		}
		acc = o.lMult(curGain, lSubfr)
		acc = o.lShr(acc, 6)
		temp1 = extractL(acc)
		k := o.lMult(curGain, temp1)
		temp1 = o.add(1, o.shl(sh, 1))
		acc = o.lShr(k, temp1)
		acc = o.lSub(acc, ener)
		interExc = o.shr(interExc, 1)
		acc = o.lMac(acc, interExc, interExc)
		sh = o.add(sh, 1)
		if acc < 0 {
			// No adaptive codebook.
			copy(cur, excg[:])
			temp1 = absS(excg[pos[0]]) | absS(excg[pos[1]])
			temp2 = absS(excg[pos[2]]) | absS(excg[pos[3]])
			temp1 |= temp2
			if temp1&0x4000 == 0 {
				sh = 1
			} else {
				sh = 2
			}
			interExc = 0
			for i := 0; i < 4; i++ {
				temp1 = o.shr(excg[pos[i]], sh)
				if sign[i] == 0 {
					interExc = o.sub(interExc, temp1)
				} else {
					interExc = o.add(interExc, temp1)
				}
			}
			hi, lo = o.lExtract(k)
			acc = o.mpy32x16(hi, lo, k0)
			temp1 = o.sub(o.shl(sh, 1), 1)
			acc = o.lShr(acc, temp1)
			acc = o.lMac(acc, interExc, interExc)
			Gp = 0
		}
		temp2 = o.sqrtHalf(acc)
		x1 := o.sub(temp2, interExc)
		x2 := negate(o.add(interExc, temp2))
		if o.sub(absS(x2), absS(x1)) < 0 {
			x1 = x2
		}
		temp1 = o.sub(2, sh)
		g := o.shrR(x1, temp1)
		if g >= 0 {
			if o.sub(g, gMax) > 0 {
				g = gMax
			}
		} else if o.add(g, gMax) < 0 {
			g = negate(gMax)
		}
		for i := 0; i < 4; i++ {
			j := pos[i]
			if sign[i] != 0 {
				cur[j] = o.add(cur[j], g)
			} else {
				cur[j] = o.sub(cur[j], g)
			}
		}
		if excErr != nil {
			o.updateExcErr(excErr, Gp, t0)
		}
	}
}

// quantEnergy returns the index of the SID gain for an energy Lx (with
// the exponent sh), and its level in dB.
func (o *fx) quantEnergy(Lx int32, sh int16) (index, enerq int16) {
	exp, frac := o.log2(Lx)
	temp := o.sub(exp, sh)
	eTmp := o.shl(temp, 10)
	eTmp = o.add(eTmp, o.multR(frac, 1024))
	if o.sub(eTmp, -2721) <= 0 {
		return 0, -12
	}
	if o.sub(eTmp, 22111) > 0 {
		return 31, 66
	}
	if o.sub(eTmp, 4762) <= 0 {
		eTmp = o.add(eTmp, 3401)
		index = o.mult(eTmp, 24)
		if index < 1 {
			index = 1
		}
		return index, o.sub(o.shl(index, 2), 8)
	}
	eTmp = o.sub(eTmp, 340)
	index = o.sub(o.shr(o.mult(eTmp, 193), 2), 1)
	if index < 6 {
		index = 6
	}
	return index, o.add(o.shl(index, 1), 4)
}

// quaSidgain returns the index of the SID gain for nbEner energies (0:
// the one that the decoder kept), and its level in dB.
func (o *fx) quaSidgain(ener, shEner *[nbGain]int16, nbEner int16) (index,
	enerq int16) {
	var Lx int32
	var sh1 int16
	if nbEner == 0 {
		acc := int32(ener[0])
		acc = o.lShl(acc, shEner[0])
		hi, lo := o.lExtract(acc)
		Lx = o.mpy32x16(hi, lo, fact[0])
	} else {
		sh1 = shEner[0]
		for i := int16(1); i < nbEner; i++ {
			if shEner[i] < sh1 {
				sh1 = shEner[i]
			}
		}
		sh1 = o.add(sh1, 16-marg[nbEner])
		for i := int16(0); i < nbEner; i++ {
			temp := o.sub(sh1, shEner[i])
			Lx = o.lAdd(Lx, o.lShl(int32(ener[i]), temp))
		}
		hi, lo := o.lExtract(Lx)
		Lx = o.mpy32x16(hi, lo, fact[nbEner])
	}
	return o.quantEnergy(Lx, sh1)
}

// sidGainOf returns the quantised gain of the SID frame for an index.
func sidGainOf(index int16) int16 { return tabSidgain[index&31] }

// mlSearch1 finds the k best errors of the j predictions dData against
// the mq codewords of the first stage (ptrTab1 into lspcb1). It puts
// their errors into newDData, and which codeword and which prediction
// each is into bestIndx and ptrBack.
func (o *fx) mlSearch1(dData []int16, J int, newDData []int16, K int,
	bestIndx, ptrBack []int16, MQ int) {
	var sum [rLsfq * rLsfq]int16
	var minP, minM [rLsfq]int16
	for p := 0; p < J; p++ {
		for q := 0; q < MQ; q++ {
			var acc int32
			for l := 0; l < m; l++ {
				tmp := o.sub(dData[p*m+l], lspcb1[ptrTab1[q]][l])
				acc = o.lMac(acc, tmp, tmp)
			}
			sum[p*MQ+q] = o.mult(extractH(acc), mp[p])
		}
	}
	o.kBest(sum[:], J, K, MQ, minP[:], minM[:])
	for q := 0; q < K; q++ {
		for l := 0; l < m; l++ {
			newDData[q*m+l] = o.sub(dData[int(minP[q])*m+l],
				lspcb1[ptrTab1[minM[q]]][l])
		}
		ptrBack[q] = minP[q]
		bestIndx[q] = minM[q]
	}
}

// kBest finds the K smallest sums in turn, and puts their prediction and
// codeword into minP and minM.
func (o *fx) kBest(sum []int16, J, K, MQ int, minP, minM []int16) {
	for q := 0; q < K; q++ {
		min := int16(max16)
		minP[q], minM[q] = 0, 0
		for p := 0; p < J; p++ {
			for n := 0; n < MQ; n++ {
				if o.sub(sum[p*MQ+n], min) < 0 {
					min = sum[p*MQ+n]
					minP[q] = int16(p)
					minM[q] = int16(n)
				}
			}
		}
		sum[int(minP[q])*MQ+int(minM[q])] = max16
	}
}

// mlSearch2 is mlSearch1 for the second stage, weighted, with the
// codewords of its two halves from the two rows of ptrTab2 into lspcb2.
func (o *fx) mlSearch2(dData, weight []int16, J, K int, bestIndx,
	ptrPrd, ptrBack []int16, MQ int) {
	var sum [rLsfq * rLsfq]int16
	var minP, minM [rLsfq]int16
	for p := 0; p < J; p++ {
		for q := 0; q < MQ; q++ {
			var acc int32
			for l := 0; l < m; l++ {
				row := 0
				if l >= m/2 {
					row = 1
				}
				cb := &lspcb2[ptrTab2[row][q]]
				fs := noiseFgSum[ptrPrd[p]][l]
				tmp1 := extractH(o.lShl(o.lMult(fs, fs), 2))
				tmp1 = o.mult(tmp1, weight[l])
				tmp2 := o.sub(dData[p*m+l], cb[l])
				tmp1 = extractH(o.lShl(o.lMult(tmp1, tmp2), 3))
				acc = o.lMac(acc, tmp1, tmp2)
			}
			sum[p*MQ+q] = extractH(acc)
		}
	}
	o.kBest(sum[:], J, K, MQ, minP[:], minM[:])
	for q := 0; q < K; q++ {
		ptrBack[q] = minP[q]
		bestIndx[q] = minM[q]
	}
}

// sidCodeword puts the two stages of the SID codebooks for the indices
// cluster into qlsf.
func (o *fx) sidCodeword(cluster *[2]int16, qlsf []int16) {
	for i := 0; i < m; i++ {
		qlsf[i] = lspcb1[ptrTab1[cluster[0]]][i]
	}
	for i := 0; i < m/2; i++ {
		qlsf[i] = o.add(qlsf[i], lspcb2[ptrTab2[0][cluster[1]]][i])
	}
	for i := m / 2; i < m; i++ {
		qlsf[i] = o.add(qlsf[i], lspcb2[ptrTab2[1][cluster[1]]][i])
	}
}

// sidCompose makes the quantised error, the MA past and the LSPs
// (B.4.2.1/G.729).
func (o *fx) sidCompose(tmpbuf []int16, mode int16, lspq []int16,
	past *lspPast) {
	var lsfq [m]int16
	o.lspPrevCompose(tmpbuf, lsfq[:], &noiseFg[mode], &noiseFgSum[mode], past)
	past.update(tmpbuf)
	o.lspStability(lsfq[:])
	o.lsfLsp2(lsfq[:], lspq)
}

// lsfqNoise is the LSF quantiser of the SID frame. It puts the three
// indices of lsp into ana, and its quantised LSPs into lspq, and moves
// the MA past on.
func (o *fx) lsfqNoise(lsp, lspq []int16, past *lspPast, ana []int16) {
	var lsf, weight [m]int16
	var errlsf [m * nModes]int16
	o.lspLsf2(lsp, lsf[:])
	if lsf[0] < lLimit {
		lsf[0] = lLimit
	}
	for i := 0; i < m-1; i++ {
		if o.sub(lsf[i+1], lsf[i]) < 2*gap3 {
			lsf[i+1] = o.add(lsf[i], 2*gap3)
		}
	}
	if lsf[m-1] > mLimit {
		lsf[m-1] = mLimit
	}
	if lsf[m-1] < lsf[m-2] {
		lsf[m-2] = o.sub(lsf[m-1], gap3)
	}
	o.getWegt(lsf[:], weight[:])
	for mode := 0; mode < nModes; mode++ {
		o.lspPrevExtract(lsf[:], errlsf[mode*m:], &noiseFg[mode],
			&noiseFgSumInv[mode], past)
	}

	// Two stages, with 4 candidates after the first.
	var dData [rLsfq * m]int16
	var best0, best1, back0, back1 [rLsfq]int16
	o.mlSearch1(errlsf[:], nModes, dData[:], 4, best0[:], back0[:], 32)
	o.mlSearch2(dData[:], weight[:], 4, 1, best1[:], back0[:], back1[:], 16)
	var cluster [2]int16
	cluster[1] = best1[0]
	ptr := back1[0]
	cluster[0] = best0[ptr]
	mode := back0[ptr]
	ana[0] = mode
	ana[1] = cluster[0]
	ana[2] = cluster[1]

	var tmpbuf [m]int16
	o.sidCodeword(&cluster, tmpbuf[:])
	o.lspExpand(tmpbuf[:], 10, 1, m)
	o.sidCompose(tmpbuf[:], mode, lspq, past)
}

// sidLsfqDecode decodes the indices of a SID frame back into LSPs (see
// lsfqNoise).
func (o *fx) sidLsfqDecode(index, lspq []int16, past *lspPast) {
	var tmpbuf [m]int16
	cluster := [2]int16{index[1] & 31, index[2] & 15}
	o.sidCodeword(&cluster, tmpbuf[:])
	for j := 1; j < m; j++ {
		acc := o.lMult(tmpbuf[j-1], 16384)
		acc = o.lMac(acc, tmpbuf[j], -16384)
		acc = o.lMac(acc, 10, 16384)
		if k := extractH(acc); k > 0 {
			tmpbuf[j-1] = o.sub(tmpbuf[j-1], k)
			tmpbuf[j] = o.add(tmpbuf[j], k)
		}
	}
	o.sidCompose(tmpbuf[:], index[0]&1, lspq, past)
}
