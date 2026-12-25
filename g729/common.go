// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// The parts that the encoder and the decoder share: the constants, the
// LP filters, the decoder of the LSP quantiser and the gain prediction.
// The names are those of the Recommendation, so that the code reads
// beside its text.

const (
	lTotal    = 240 // the speech buffer
	lWindow   = 240 // the LP analysis window
	lNext     = 40  // its lookahead
	lFrame    = 80
	lSubfr    = 40
	m         = 10     // the LP order
	np        = 12     // the order of the autocorrelations of Annex B
	mp1       = m + 1  //
	pitMin    = 20     //
	pitMax    = 143    //
	lInterpol = 10 + 1 //
	upSamp    = 3      //
	lInter10  = 10     //
	nc        = m / 2  //
	maNp      = 4      // the order of the LSP MA predictor
	nModes    = 2      // its modes
	nc0B      = 7      // the bits of the first LSP stage
	nc1B      = 5      // the bits of the second LSP stage
	nc0       = 1 << nc0B
	nc1       = 1 << nc1B
	gridPts   = 50
	ncode1B   = 3
	ncode2B   = 4
	ncode1    = 1 << ncode1B
	ncode2    = 1 << ncode2B
	ncan1     = 4  // the candidates of the gain preselection
	ncan2     = 8  //
	lH        = 22 // the truncated response of the postfilter
	nbPos     = 8
	step      = 5
	msize     = 64
	dimRR     = 616
)

const (
	gamma1     int16 = 24576
	sharpMax   int16 = 13017
	sharpMin   int16 = 3277
	lLimit     int16 = 40
	mLimit     int16 = 25681
	gap1       int16 = 10
	gap2       int16 = 5
	gap3       int16 = 321
	pi04       int16 = 1029
	pi92       int16 = 23677
	const10    int16 = 10 * (1 << 11)
	const12    int16 = 19661
	invCoef    int16 = -17103
	gpClip     int16 = 15564
	gpClip2    int16 = 481
	gp0999     int16 = 16383
	gammaP     int16 = 16384
	invGammaP  int16 = 21845
	gammaP2    int16 = 10923
	gamma2Pst  int16 = 18022
	gamma1Pst  int16 = 22938
	mu         int16 = 26214
	agcFac     int16 = 29491
	agcFac1    int16 = 32767 - agcFac
	lThreshErr int32 = 983040000
	initSeed   int16 = 11111
)

// The LSPs at the start, of the encoder and of the decoder.
var lspInit = [m]int16{30000, 26000, 21000, 15000, 8000, 0, -8000, -15000,
	-21000, -26000}

// lspPast is the past of the MA predictor (3.2.4/G.729).
type lspPast struct {
	freqPrev [maNp][m]int16
}

// reset sets the past as at the start.
func (p *lspPast) reset() {
	init := [m]int16{2339, 4679, 7018, 9358, 11698, 14037, 16377, 18717,
		21056, 23396}
	for k := range p.freqPrev {
		p.freqPrev[k] = init
	}
}

// highPass is the memory of a second order high-pass filter (3.1 and
// 4.2.5/G.729).
type highPass struct {
	y2Hi, y2Lo, y1Hi, y1Lo, x0, x1 int16
}

// step filters one sample x through the filter (b, a), with the output
// shifted left by sh before it is kept, and returns the 32-bit result.
func (h *highPass) step(o *fx, x int16, b, a *[3]int16, sh int16) int32 {
	x2 := h.x1
	h.x1 = h.x0
	h.x0 = x
	t := o.mpy32x16(h.y1Hi, h.y1Lo, a[1])
	t = o.lAdd(t, o.mpy32x16(h.y2Hi, h.y2Lo, a[2]))
	t = o.lMac(t, h.x0, b[0])
	t = o.lMac(t, h.x1, b[1])
	t = o.lMac(t, x2, b[2])
	t = o.lShl(t, sh)
	h.y2Hi, h.y2Lo = h.y1Hi, h.y1Lo
	h.y1Hi, h.y1Lo = o.lExtract(t)
	return t
}

// pre is the filter of the encoder (140 Hz, the input halved) on sig.
func (h *highPass) pre(o *fx, sig []int16) {
	for i, x := range sig {
		sig[i] = o.round(h.step(o, x, &b140, &a140, 3))
	}
}

// post is the filter of the decoder (100 Hz, the output doubled) on
// sig.
func (h *highPass) post(o *fx, sig []int16) {
	for i, x := range sig {
		sig[i] = o.round(o.lShl(h.step(o, x, &b100, &a100, 2), 1))
	}
}

// lspPol returns F1(z) or F2(z) from every other LSP (3.2.6/G.729), in
// Q24. lsp starts at the first LSP of the polynomial.
func (o *fx) lspPol(lsp []int16, f *[6]int32) {
	f[0] = o.lMult(4096, 2048)
	f[1] = o.lMsu(0, lsp[0], 512)
	for i := 2; i <= 5; i++ {
		l := lsp[2*(i-1)]
		f[i] = f[i-2]
		for j := i; j > 1; j-- {
			hi, lo := o.lExtract(f[j-1])
			t := o.mpy32x16(hi, lo, l)
			t = o.lShl(t, 1)
			f[j] = o.lAdd(f[j], f[j-2])
			f[j] = o.lSub(f[j], t)
		}
		f[1] = o.lMsu(f[1], l, 512)
	}
}

// lspAz converts the LSPs to the LP filter a (3.2.6/G.729).
func (o *fx) lspAz(lsp, a []int16) {
	var f1, f2 [6]int32
	o.lspPol(lsp, &f1)
	o.lspPol(lsp[1:], &f2)
	for i := 5; i > 0; i-- {
		f1[i] = o.lAdd(f1[i], f1[i-1])
		f2[i] = o.lSub(f2[i], f2[i-1])
	}
	a[0] = 4096
	for i, j := 1, 10; i <= 5; i, j = i+1, j-1 {
		a[i] = extractL(o.lShrR(o.lAdd(f1[i], f2[i]), 13))
		a[j] = extractL(o.lShrR(o.lSub(f1[i], f2[i]), 13))
	}
}

// lsfLsp2 converts the LSFs to LSPs (the tables of Annex A).
func (o *fx) lsfLsp2(lsf, lsp []int16) {
	for i := 0; i < m; i++ {
		freq := o.mult(lsf[i], 20861)
		ind := o.shr(freq, 8)
		offset := freq & 0xff
		if o.sub(ind, 63) > 0 {
			ind = 63
		}
		t := o.lMult(slopeCos[ind], offset)
		lsp[i] = o.add(table2[ind], extractL(o.lShr(t, 13)))
	}
}

// lspLsf2 converts the LSPs to LSFs (see lsfLsp2).
func (o *fx) lspLsf2(lsp, lsf []int16) {
	ind := int16(63)
	for i := m - 1; i >= 0; i-- {
		for o.sub(table2[ind], lsp[i]) < 0 {
			ind = o.sub(ind, 1)
			if ind <= 0 {
				break
			}
		}
		offset := o.sub(lsp[i], table2[ind])
		t := o.lMult(slopeAcos[ind], offset)
		freq := o.add(o.shl(ind, 9), extractL(o.lShr(t, 12)))
		lsf[i] = o.mult(freq, 25736)
	}
}

// lspLsf converts the LSPs to LSFs in [0, 0.5) of the frequency, Q15,
// with the table of the VAD of Annex B.
func (o *fx) lspLsf(lsp, lsf []int16) {
	ind := int16(63)
	for i := m - 1; i >= 0; i-- {
		for o.sub(table[ind], lsp[i]) < 0 {
			ind = o.sub(ind, 1)
		}
		t := o.lMult(o.sub(lsp[i], table[ind]), slope[ind])
		lsf[i] = o.add(o.round(o.lShl(t, 3)), o.shl(ind, 8))
	}
}

// random16 returns the next pseudo-random number (4.4.4/G.729) and
// moves the seed on.
func (o *fx) random16(seed *int16) int16 {
	*seed = extractL(o.lAdd(o.lShr(o.lMult(*seed, 31821), 1), 13849))
	return *seed
}

// intQlpc returns the LP filters of the two subframes in az: from the
// mean of the old and the new LSPs, and from the new ones.
func (o *fx) intQlpc(lspOld, lspNew, az []int16) {
	var lsp [m]int16
	for i := 0; i < m; i++ {
		lsp[i] = o.add(o.shr(lspNew[i], 1), o.shr(lspOld[i], 1))
	}
	o.lspAz(lsp[:], az)
	o.lspAz(lspNew, az[mp1:])
}

// weightAz returns a(z/gamma) in ap.
func (o *fx) weightAz(a []int16, gamma int16, ap []int16) {
	ap[0] = a[0]
	fac := gamma
	for i := 1; i < m; i++ {
		ap[i] = o.round(o.lMult(a[i], fac))
		fac = o.round(o.lMult(fac, gamma))
	}
	ap[m] = o.round(o.lMult(a[m], fac))
}

// residu filters x[at:at+n] through a into y; x[at-m:at] must be
// known.
func (o *fx) residu(a, x []int16, at int, y []int16, n int) {
	for i := 0; i < n; i++ {
		s := o.lMult(x[at+i], a[0])
		for j := 1; j <= m; j++ {
			s = o.lMac(s, a[j], x[at+i-j])
		}
		y[i] = o.round(o.lShl(s, 3))
	}
}

// synFilt filters x[:n] through 1/A(z) into y (y may be x). mem holds
// the last m outputs; it is updated if update is true. The overflow
// flag is left as the filter left it.
func (o *fx) synFilt(a, x, y []int16, n int, mem []int16, update bool) {
	var tmp [m + 100]int16
	copy(tmp[:m], mem[:m])
	yy := tmp[m : m+n]
	for i := 0; i < n; i++ {
		s := o.lMult(x[i], a[0])
		for j := 1; j <= m; j++ {
			s = o.lMsu(s, a[j], tmp[m+i-j])
		}
		yy[i] = o.round(o.lShl(s, 3))
	}
	copy(y[:n], yy)
	if update {
		copy(mem[:m], y[n-m:n])
	}
}

// predLt3 puts the adaptive codebook vector at lag t0 + frac/3 into
// exc[at:at+n], with the 1/3 resolution interpolation filter. The past
// excitation is before exc[at].
func (o *fx) predLt3(exc []int16, at int, t0, frac int16, n int) {
	x0 := at - int(t0)
	frac = negate(frac)
	if frac < 0 {
		frac = o.add(frac, upSamp)
		x0--
	}
	c1 := inter3l[frac:]
	c2 := inter3l[o.sub(upSamp, frac):]
	for j := 0; j < n; j++ {
		x1 := x0
		x0++
		x2 := x0
		var s int32
		for i, k := 0, 0; i < lInter10; i, k = i+1, k+upSamp {
			s = o.lMac(s, exc[x1-i], c1[k])
			s = o.lMac(s, exc[x2+i], c2[k])
		}
		exc[at+j] = o.round(s)
	}
}

// parityPitch returns the parity of the 6 high bits of the pitch index
// of the first subframe.
func (o *fx) parityPitch(index int16) int16 {
	temp := o.shr(index, 1)
	sum := int16(1)
	for i := 0; i <= 5; i++ {
		temp = o.shr(temp, 1)
		sum = o.add(sum, temp&1)
	}
	return sum & 1
}

// lspExpand keeps the neighbours of buf at least gap apart, over
// [lo, hi).
func (o *fx) lspExpand(buf []int16, gap int16, lo, hi int) {
	for j := lo; j < hi; j++ {
		diff := o.sub(buf[j-1], buf[j])
		tmp := o.shr(o.add(diff, gap), 1)
		if tmp > 0 {
			buf[j-1] = o.sub(buf[j-1], tmp)
			buf[j] = o.add(buf[j], tmp)
		}
	}
}

// lspPrevExtract returns in lspEle the error of the MA predictor: what
// lsp would be coded as, with the predictor coefficients fgm and the
// inverse of their sums.
func (o *fx) lspPrevExtract(lsp, lspEle []int16, fgm *[maNp][m]int16,
	fgSumInvM *[m]int16, past *lspPast) {
	for j := 0; j < m; j++ {
		t := lDepositH(lsp[j])
		for k := 0; k < maNp; k++ {
			t = o.lMsu(t, past.freqPrev[k][j], fgm[k][j])
		}
		tmp := extractH(t)
		t = o.lMult(tmp, fgSumInvM[j])
		lspEle[j] = extractH(o.lShl(t, 3))
	}
}

// lspPrevCompose returns the LSFs from the error lspEle and the MA
// past.
func (o *fx) lspPrevCompose(lspEle, lsp []int16, fgm *[maNp][m]int16,
	fgSumM *[m]int16, past *lspPast) {
	for j := 0; j < m; j++ {
		t := o.lMult(lspEle[j], fgSumM[j])
		for k := 0; k < maNp; k++ {
			t = o.lMac(t, past.freqPrev[k][j], fgm[k][j])
		}
		lsp[j] = extractH(t)
	}
}

// update puts lspEle into the MA past.
func (p *lspPast) update(lspEle []int16) {
	for k := maNp - 1; k > 0; k-- {
		p.freqPrev[k] = p.freqPrev[k-1]
	}
	copy(p.freqPrev[0][:], lspEle[:m])
}

// lspStability puts the LSFs in order and apart (3.2.4/G.729).
func (o *fx) lspStability(buf []int16) {
	for j := 0; j < m-1; j++ {
		if o.lSub(int32(buf[j+1]), int32(buf[j])) < 0 {
			buf[j], buf[j+1] = buf[j+1], buf[j]
		}
	}
	if o.sub(buf[0], lLimit) < 0 {
		buf[0] = lLimit
	}
	for j := 0; j < m-1; j++ {
		if o.lSub(o.lSub(int32(buf[j+1]), int32(buf[j])), int32(gap3)) < 0 {
			buf[j+1] = o.add(buf[j], gap3)
		}
	}
	if o.sub(buf[m-1], mLimit) > 0 {
		buf[m-1] = mLimit
	}
}

// lspGetQuant returns the quantised LSFs in lspq from the stages of
// the LSP quantiser, and moves the MA past on (3.2.4/G.729).
func (o *fx) lspGetQuant(code0, code1, code2, mode int16, past *lspPast,
	lspq []int16) {
	var buf [m]int16
	for j := 0; j < nc; j++ {
		buf[j] = o.add(lspcb1[code0][j], lspcb2[code1][j])
	}
	for j := nc; j < m; j++ {
		buf[j] = o.add(lspcb1[code0][j], lspcb2[code2][j])
	}
	o.lspExpand(buf[:], gap1, 1, m)
	o.lspExpand(buf[:], gap2, 1, m)
	o.lspPrevCompose(buf[:], lspq, &fg[mode], &fgSum[mode], past)
	past.update(buf[:])
	o.lspStability(lspq)
}

// gainPredict returns the predicted gain of the fixed codebook
// (3.9.1/G.729) as gcode0 * 2^-exp.
func (o *fx) gainPredict(pastQuaEn *[4]int16, code []int16) (gcode0,
	expGcode0 int16) {
	var t int32
	for i := 0; i < lSubfr; i++ {
		t = o.lMac(t, code[i], code[i])
	}
	exp, frac := o.log2(t)
	t = o.mpy32x16(exp, frac, -24660)
	t = o.lMac(t, 32588, 32)
	t = o.lShl(t, 10)
	for i := 0; i < 4; i++ {
		t = o.lMac(t, pred[i], pastQuaEn[i])
	}
	gcode0 = extractH(t)
	t = o.lMult(gcode0, 5439)
	t = o.lShr(t, 8)
	exp, frac = o.lExtract(t)
	gcode0 = extractL(o.pow2(14, frac))
	return gcode0, o.sub(14, exp)
}

// gainUpdate moves the past of the quantised energies on with the sum
// of the chosen gains.
func (o *fx) gainUpdate(pastQuaEn *[4]int16, lGbk12 int32) {
	for i := 3; i > 0; i-- {
		pastQuaEn[i] = pastQuaEn[i-1]
	}
	exp, frac := o.log2(lGbk12)
	t := o.lComp(o.sub(exp, 13), frac)
	tmp := extractH(o.lShl(t, 13))
	pastQuaEn[0] = o.mult(tmp, 24660)
}

// gainUpdateErasure is gainUpdate for a lost frame.
func (o *fx) gainUpdateErasure(pastQuaEn *[4]int16) {
	var t int32
	for i := 0; i < 4; i++ {
		t = o.lAdd(t, int32(pastQuaEn[i]))
	}
	av := extractL(o.lShr(t, 2))
	av = o.sub(av, 4096)
	if o.sub(av, -14336) < 0 {
		av = -14336
	}
	for i := 3; i > 0; i-- {
		pastQuaEn[i] = pastQuaEn[i-1]
	}
	pastQuaEn[0] = av
}
