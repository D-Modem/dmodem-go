// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// The encoder (clause 3/G.729 with the changes of Annex A): the LP
// analysis and the LSP quantiser, the open and closed loop pitch
// searches, the algebraic codebook search of Annex A, the gain
// quantiser and taming.

// The positions in the speech buffers.
const (
	encSpeech    = lTotal - lFrame - lNext // the current frame
	encNewSpeech = lTotal - lFrame         // the new samples
	encWsp       = pitMax                  // the weighted speech
	excAt        = pitMax + lInterpol      // the excitation
)

// Encoder is a G.729 Annex A encoder. Use NewEncoder to make one.
type Encoder struct {
	fx
	oldSpeech [lTotal]int16
	oldWsp    [lFrame + pitMax]int16
	oldExc    [lFrame + pitMax + lInterpol]int16
	lspOld    [m]int16
	lspOldQ   [m]int16
	memW0     [m]int16
	memW      [m]int16
	memZero   [m]int16
	sharp     int16
	oldA      [mp1]int16 // the last good filter of levinson
	oldRc     [2]int16
	lsp       lspPast
	pastQuaEn [4]int16
	excErr    [4]int32 // taming (3.10/G.729)
	hp        highPass
	dtxOn     bool // Annex B
	vad       vad
	dtx       dtx
	pastVad   bool
	ppastVad  bool
	seed      int16
	frame     int16
}

// NewEncoder returns an encoder as the encoder of the Recommendation
// starts, with DTX off.
func NewEncoder() *Encoder {
	e := &Encoder{}
	e.Reset()
	return e
}

// Reset starts a new call: the encoder is as at the start. DTX stays as
// it was.
func (e *Encoder) Reset() {
	dtx := e.dtxOn
	*e = Encoder{}
	e.lspOld = lspInit
	e.lspOldQ = lspInit
	e.sharp = sharpMin
	e.oldA[0] = 4096
	e.lsp.reset()
	for i := range e.pastQuaEn {
		e.pastQuaEn[i] = -14336
	}
	for i := range e.excErr {
		e.excErr[i] = 0x00004000
	}
	e.vad.reset()
	e.dtx.reset()
	e.pastVad, e.ppastVad = true, true
	e.seed = initSeed
	e.dtxOn = dtx
}

// SetDTX sets the VAD and DTX of Annex B on or off (off at first).
// From a reset, the encoder is the encoder of the reference with its
// VAD flag 1.
func (e *Encoder) SetDTX(on bool) { e.dtxOn = on }

// autocorr returns the windowed autocorrelations r[0..np] of x in
// halves, with r[0] normalised, and the exponent of r[0] (for the VAD
// of Annex B).
func (o *fx) autocorr(x []int16, rH, rL *[np + 1]int16) (expR0 int16) {
	var y [lWindow]int16
	for i := 0; i < lWindow; i++ {
		y[i] = o.multR(x[i], hamwindow[i])
	}
	var sum int32
	expR0 = 1
	// Scale the window down until the energy does not overflow.
	for {
		o.ovf = false
		sum = 1
		for i := 0; i < lWindow; i++ {
			sum = o.lMac(sum, y[i], y[i])
		}
		if !o.ovf {
			break
		}
		for i := 0; i < lWindow; i++ {
			y[i] = o.shr(y[i], 2)
		}
		expR0 = o.add(expR0, 4)
	}
	norm := normL(sum)
	sum = o.lShl(sum, norm)
	rH[0], rL[0] = o.lExtract(sum)
	expR0 = o.sub(expR0, norm)
	for i := 1; i <= np; i++ {
		sum = 0
		for j := 0; j < lWindow-i; j++ {
			sum = o.lMac(sum, y[j], y[j+i])
		}
		sum = o.lShl(sum, norm)
		rH[i], rL[i] = o.lExtract(sum)
	}
	return expR0
}

// lagWindow applies the lag window to r[1..np].
func (o *fx) lagWindow(rH, rL *[np + 1]int16) {
	for i := 1; i <= np; i++ {
		x := o.mpy32(rH[i], rL[i], lagH[i-1], lagL[i-1])
		rH[i], rL[i] = o.lExtract(x)
	}
}

// levinson converts the autocorrelations (Rh, Rl) to the LP filter A
// (Q12), the reflection coefficients rc and (if err is not nil) the
// residual energy. An unstable filter gives oldA and oldRc again and
// leaves err as it is. A stable one becomes oldA and oldRc.
func (o *fx) levinson(Rh, Rl, A, rc []int16, err *int16, oldA *[mp1]int16,
	oldRc *[2]int16) {
	var Ah, Al, Anh, Anl [mp1]int16

	t1 := o.lComp(Rh[1], Rl[1])
	t2 := lAbs(t1)
	t0 := o.div32(t2, Rh[0], Rl[0])
	if t1 > 0 {
		t0 = lNegate(t0)
	}
	Kh, Kl := o.lExtract(t0)
	rc[0] = Kh
	t0 = o.lShr(t0, 4)
	Ah[1], Al[1] = o.lExtract(t0)
	t0 = o.mpy32(Kh, Kl, Kh, Kl)
	t0 = lAbs(t0)
	t0 = o.lSub(max32, t0)
	hi, lo := o.lExtract(t0)
	t0 = o.mpy32(Rh[0], Rl[0], hi, lo)
	alpExp := normL(t0)
	t0 = o.lShl(t0, alpExp)
	alpH, alpL := o.lExtract(t0)

	for i := 2; i <= m; i++ {
		t0 = 0
		for j := 1; j < i; j++ {
			t0 = o.lAdd(t0, o.mpy32(Rh[j], Rl[j], Ah[i-j], Al[i-j]))
		}
		t0 = o.lShl(t0, 4)
		t1 = o.lComp(Rh[i], Rl[i])
		t0 = o.lAdd(t0, t1)
		t1 = lAbs(t0)
		t2 = o.div32(t1, alpH, alpL)
		if t0 > 0 {
			t2 = lNegate(t2)
		}
		t2 = o.lShl(t2, alpExp)
		Kh, Kl = o.lExtract(t2)
		rc[i-1] = Kh
		if o.sub(absS(Kh), 32750) > 0 {
			copy(A[:mp1], oldA[:])
			rc[0] = oldRc[0]
			rc[1] = oldRc[1]
			return
		}
		for j := 1; j < i; j++ {
			t0 = o.mpy32(Kh, Kl, Ah[i-j], Al[i-j])
			t0 = o.lAdd(t0, o.lComp(Ah[j], Al[j]))
			Anh[j], Anl[j] = o.lExtract(t0)
		}
		t2 = o.lShr(t2, 4)
		Anh[i], Anl[i] = o.lExtract(t2)
		t0 = o.mpy32(Kh, Kl, Kh, Kl)
		t0 = lAbs(t0)
		t0 = o.lSub(max32, t0)
		hi, lo = o.lExtract(t0)
		t0 = o.mpy32(alpH, alpL, hi, lo)
		n := normL(t0)
		t0 = o.lShl(t0, n)
		alpH, alpL = o.lExtract(t0)
		alpExp = o.add(alpExp, n)
		for j := 1; j <= i; j++ {
			Ah[j] = Anh[j]
			Al[j] = Anl[j]
		}
	}
	if err != nil {
		*err = o.shr(alpH, alpExp)
	}
	A[0] = 4096
	for i := 1; i <= m; i++ {
		t0 = o.lComp(Ah[i], Al[i])
		A[i] = o.round(o.lShl(t0, 1))
		oldA[i] = A[i]
	}
	oldRc[0] = rc[0]
	oldRc[1] = rc[1]
}

// chebps returns the Chebyshev polynomial f at x. With wide, f is in
// Q11; else it is in Q10 (after an overflow).
func (o *fx) chebps(x int16, f []int16, wide bool) int16 {
	b2h, b2l := int16(256), int16(0)
	mul, sh := int16(512), int16(6)
	if !wide {
		b2h, mul, sh = 128, 256, 7
	}
	t := o.lMult(x, mul)
	t = o.lMac(t, f[1], 4096)
	b1h, b1l := o.lExtract(t)
	i := 2
	for ; i < nc; i++ {
		t = o.mpy32x16(b1h, b1l, x)
		t = o.lShl(t, 1)
		t = o.lMac(t, b2h, min16)
		t = o.lMsu(t, b2l, 1)
		t = o.lMac(t, f[i], 4096)
		b0h, b0l := o.lExtract(t)
		b2l, b2h = b1l, b1h
		b1l, b1h = b0l, b0h
	}
	t = o.mpy32x16(b1h, b1l, x)
	t = o.lMac(t, b2h, min16)
	t = o.lMsu(t, b2l, 1)
	t = o.lMac(t, f[i], 2048)
	t = o.lShl(t, sh)
	return extractH(t)
}

// azLsp converts the LP filter a to its LSPs. It gives oldLsp if it
// does not find 10 roots.
func (o *fx) azLsp(a, lsp, oldLsp []int16) {
	var f1, f2 [nc + 1]int16
	ovf := false
	f1[0] = 2048
	f2[0] = 2048
	for i := 0; i < nc; i++ {
		o.ovf = false
		t := o.lMult(a[i+1], 16384)
		t = o.lMac(t, a[m-i], 16384)
		x := extractH(t)
		ovf = ovf || o.ovf
		o.ovf = false
		f1[i+1] = o.sub(x, f1[i])
		ovf = ovf || o.ovf
		o.ovf = false
		t = o.lMult(a[i+1], 16384)
		t = o.lMsu(t, a[m-i], 16384)
		x = extractH(t)
		ovf = ovf || o.ovf
		o.ovf = false
		f2[i+1] = o.add(x, f2[i])
		ovf = ovf || o.ovf
	}
	wide := !ovf
	if ovf {
		f1[0] = 1024
		f2[0] = 1024
		for i := 0; i < nc; i++ {
			t := o.lMult(a[i+1], 8192)
			t = o.lMac(t, a[m-i], 8192)
			f1[i+1] = o.sub(extractH(t), f1[i])
			t = o.lMult(a[i+1], 8192)
			t = o.lMsu(t, a[m-i], 8192)
			f2[i+1] = o.add(extractH(t), f2[i])
		}
	}

	var nf int16
	second := false
	fpol := f1[:]
	xlow := grid[0]
	ylow := o.chebps(xlow, fpol, wide)
	var j int16
	for nf < m && j < gridPts {
		j = o.add(j, 1)
		xhigh, yhigh := xlow, ylow
		xlow = grid[j]
		ylow = o.chebps(xlow, fpol, wide)
		if o.lMult(ylow, yhigh) > 0 {
			continue
		}
		// A sign change: two halvings, then the linear interpolation.
		for i := 0; i < 2; i++ {
			xmid := o.add(o.shr(xlow, 1), o.shr(xhigh, 1))
			ymid := o.chebps(xmid, fpol, wide)
			if o.lMult(ylow, ymid) <= 0 {
				yhigh = ymid
				xhigh = xmid
			} else {
				ylow = ymid
				xlow = xmid
			}
		}
		x := o.sub(xhigh, xlow)
		y := o.sub(yhigh, ylow)
		var xint int16
		if y == 0 {
			xint = xlow
		} else {
			sign := y
			y = absS(y)
			e := normS(y)
			y = o.shl(y, e)
			y = o.divS(16383, y)
			t := o.lMult(x, y)
			t = o.lShr(t, o.sub(20, e))
			y = extractL(t)
			if sign < 0 {
				y = negate(y)
			}
			t = o.lMult(ylow, y)
			t = o.lShr(t, 11)
			xint = o.sub(xlow, extractL(t))
		}
		lsp[nf] = xint
		xlow = xint
		nf = o.add(nf, 1)
		second = !second
		if second {
			fpol = f2[:]
		} else {
			fpol = f1[:]
		}
		ylow = o.chebps(xlow, fpol, wide)
	}
	if o.sub(nf, m) < 0 {
		copy(lsp[:m], oldLsp[:m])
	}
}

// getWegt returns the weights of the LSFs for the distance of the
// quantiser (3.2.4/G.729).
func (o *fx) getWegt(flsp, wegt []int16) {
	var buf [m]int16
	buf[0] = o.sub(flsp[1], pi04+8192)
	for i := 1; i < m-1; i++ {
		buf[i] = o.sub(o.sub(flsp[i+1], flsp[i-1]), 8192)
	}
	buf[m-1] = o.sub(pi92-8192, flsp[m-2])
	for i := 0; i < m; i++ {
		if buf[i] > 0 {
			wegt[i] = 2048
		} else {
			t := o.lMult(buf[i], buf[i])
			tmp := extractH(o.lShl(t, 2))
			t = o.lMult(tmp, const10)
			tmp = extractH(o.lShl(t, 2))
			wegt[i] = o.add(tmp, 2048)
		}
	}
	wegt[4] = extractH(o.lShl(o.lMult(wegt[4], const12), 1))
	wegt[5] = extractH(o.lShl(o.lMult(wegt[5], const12), 1))
	var tmp int16
	for i := 0; i < m; i++ {
		if o.sub(wegt[i], tmp) > 0 {
			tmp = wegt[i]
		}
	}
	sft := normS(tmp)
	for i := 0; i < m; i++ {
		wegt[i] = o.shl(wegt[i], sft)
	}
}

// lspPreSelect returns the codevector of the first stage nearest rbuf.
func (o *fx) lspPreSelect(rbuf []int16) int16 {
	var cand int16
	dmin := int32(max32)
	for i := 0; i < nc0; i++ {
		var d int32
		for j := 0; j < m; j++ {
			tmp := o.sub(rbuf[j], lspcb1[i][j])
			d = o.lMac(d, tmp, tmp)
		}
		if o.lSub(d, dmin) < 0 {
			dmin = d
			cand = int16(i)
		}
	}
	return cand
}

// lspSelect returns the codevector of the second stage nearest
// rbuf - cb1 over [lo, hi), by the weighted distance.
func (o *fx) lspSelect(rbuf []int16, cb1 *[m]int16, wegt []int16, lo,
	hi int) int16 {
	var buf [m]int16
	for j := lo; j < hi; j++ {
		buf[j] = o.sub(rbuf[j], cb1[j])
	}
	var index int16
	dmin := int32(max32)
	for k := 0; k < nc1; k++ {
		var d int32
		for j := lo; j < hi; j++ {
			tmp := o.sub(buf[j], lspcb2[k][j])
			tmp2 := o.mult(wegt[j], tmp)
			d = o.lMac(d, tmp2, tmp)
		}
		if o.lSub(d, dmin) < 0 {
			dmin = d
			index = int16(k)
		}
	}
	return index
}

// lspGetTdist returns the weighted distance of buf from rbuf, in the
// terms of a mode (its sums).
func (o *fx) lspGetTdist(wegt, buf, rbuf []int16, sum *[m]int16) int32 {
	var d int32
	for j := 0; j < m; j++ {
		tmp := o.sub(buf[j], rbuf[j])
		tmp = o.mult(tmp, sum[j])
		t := o.lMult(wegt[j], tmp)
		tmp2 := extractH(o.lShl(t, 4))
		d = o.lMac(d, tmp2, tmp)
	}
	return d
}

// quaLsp quantises the LSPs: the two parameters L0..L3 into ana, the
// quantised LSPs into lspQ.
func (o *fx) quaLsp(past *lspPast, lsp, lspQ, ana []int16) {
	var lsf, lsfQ, wegt [m]int16
	o.lspLsf2(lsp, lsf[:])
	o.getWegt(lsf[:], wegt[:])
	var cand, tindex1, tindex2 [nModes]int16
	var tdist [nModes]int32
	for mode := 0; mode < nModes; mode++ {
		var rbuf, buf [m]int16
		o.lspPrevExtract(lsf[:], rbuf[:], &fg[mode], &fgSumInv[mode], past)
		c := o.lspPreSelect(rbuf[:])
		cand[mode] = c
		tindex1[mode] = o.lspSelect(rbuf[:], &lspcb1[c], wegt[:], 0, nc)
		for j := 0; j < nc; j++ {
			buf[j] = o.add(lspcb1[c][j], lspcb2[tindex1[mode]][j])
		}
		o.lspExpand(buf[:], gap1, 1, nc)
		tindex2[mode] = o.lspSelect(rbuf[:], &lspcb1[c], wegt[:], nc, m)
		for j := nc; j < m; j++ {
			buf[j] = o.add(lspcb1[c][j], lspcb2[tindex2[mode]][j])
		}
		o.lspExpand(buf[:], gap1, nc, m)
		o.lspExpand(buf[:], gap2, 1, m)
		tdist[mode] = o.lspGetTdist(wegt[:], buf[:], rbuf[:], &fgSum[mode])
	}
	var mode int16
	if o.lSub(tdist[1], tdist[0]) < 0 {
		mode = 1
	}
	ana[0] = o.shl(mode, nc0B) | cand[mode]
	ana[1] = o.shl(tindex1[mode], nc1B) | tindex2[mode]
	o.lspGetQuant(cand[mode], tindex1[mode], tindex2[mode], mode, past,
		lsfQ[:])
	o.lsfLsp2(lsfQ[:], lspQ)
}

// pitchOlFast returns the open loop pitch: the best normalised
// correlation of the weighted speech in each of three lag ranges, with
// the shorter lags favoured (A.3.4/G.729). The frame starts at
// signal[pitMax].
func (o *fx) pitchOlFast(signal []int16) int16 {
	var scaled [lFrame + pitMax]int16
	const at = pitMax
	o.ovf = false
	var sum int32
	for i := -pitMax; i < lFrame; i += 2 {
		sum = o.lMac(sum, signal[at+i], signal[at+i])
	}
	switch {
	case o.ovf:
		for i := range scaled {
			scaled[i] = o.shr(signal[i], 3)
		}
	case o.lSub(sum, 1048576) < 0:
		for i := range scaled {
			scaled[i] = o.shl(signal[i], 3)
		}
	default:
		copy(scaled[:], signal[:lFrame+pitMax])
	}
	sig := scaled[:]

	// corr returns the correlation at lag t over every other sample.
	corr := func(t int) int32 {
		var s int32
		for j := 0; j < lFrame; j += 2 {
			s = o.lMac(s, sig[at+j], sig[at+j-t])
		}
		return s
	}
	// norm returns max normalised by the energy at lag t.
	norm := func(max int32, t int16) int16 {
		s := int32(1)
		for i := 0; i < lFrame; i += 2 {
			v := sig[at+i-int(t)]
			s = o.lMac(s, v, v)
		}
		s = o.invSqrt(s)
		maxH, maxL := o.lExtract(max)
		enH, enL := o.lExtract(s)
		return extractL(o.mpy32(maxH, maxL, enH, enL))
	}
	// best returns the lag of the best correlation in [lo, hi), by
	// steps of inc, and that correlation.
	best := func(lo, hi, inc int) (int16, int32) {
		max := int32(min32)
		t := int16(lo)
		for i := lo; i < hi; i += inc {
			if c := corr(i); o.lSub(c, max) > 0 {
				max = c
				t = int16(i)
			}
		}
		return t, max
	}

	T1, max := best(20, 40, 1)
	max1 := norm(max, T1)
	T2, max := best(40, 80, 1)
	max2 := norm(max, T2)
	T3, max := best(80, 143, 2)
	t3 := T3
	if c := corr(int(t3) + 1); o.lSub(c, max) > 0 {
		max = c
		T3 = t3 + 1
	}
	if c := corr(int(t3) - 1); o.lSub(c, max) > 0 {
		max = c
		T3 = t3 - 1
	}
	max3 := norm(max, T3)

	// The multiples.
	i := o.sub(o.shl(T2, 1), T3)
	if o.sub(absS(i), 5) < 0 {
		max2 = o.add(max2, o.shr(max3, 2))
	}
	i = o.add(i, T2)
	if o.sub(absS(i), 7) < 0 {
		max2 = o.add(max2, o.shr(max3, 2))
	}
	i = o.sub(o.shl(T1, 1), T2)
	if o.sub(absS(i), 5) < 0 {
		max1 = o.add(max1, o.mult(max2, 6554))
	}
	i = o.add(i, T1)
	if o.sub(absS(i), 7) < 0 {
		max1 = o.add(max1, o.mult(max2, 6554))
	}
	if o.sub(max1, max2) < 0 {
		max1 = max2
		T1 = T2
	}
	if o.sub(max1, max3) < 0 {
		T1 = T3
	}
	return T1
}

// dotProduct returns the dot product of x[:n] and y[:n].
func (o *fx) dotProduct(x, y []int16, n int) int32 {
	var s int32
	for i := 0; i < n; i++ {
		s = o.lMac(s, x[i], y[i])
	}
	return s
}

// corHX returns in d the backward filtered target: the correlation of h
// with x, scaled to 13 bits (3.8.1/G.729).
func (o *fx) corHX(h, x, d []int16) {
	var y32 [lSubfr]int32
	var max int32
	for i := 0; i < lSubfr; i++ {
		var s int32
		for j := i; j < lSubfr; j++ {
			s = o.lMac(s, x[j], h[j-i])
		}
		y32[i] = s
		s = lAbs(s)
		if o.lSub(s, max) > 0 {
			max = s
		}
	}
	j := normL(max)
	if o.sub(j, 16) > 0 {
		j = 16
	}
	j = o.sub(18, j)
	for i := 0; i < lSubfr; i++ {
		d[i] = extractL(o.lShr(y32[i], j))
	}
}

// pitchFr3Fast is the closed loop pitch search (A.3.7/G.729). It finds
// the integer lag in [t0Min, t0Max] best correlated with the target,
// then tries its fractions -1/3 and 1/3 (not above 84 in the first
// subframe). exc[at:] gets the chosen vector. It returns the lag and
// its fraction.
func (o *fx) pitchFr3Fast(exc []int16, at int, xn, h []int16, t0Min,
	t0Max int16, iSubfr int) (t0, pitFrac int16) {
	var Dn, excTmp [lSubfr]int16
	o.corHX(h, xn, Dn[:])
	max := int32(min32)
	t0 = t0Min
	for t := t0Min; t <= t0Max; t++ {
		corr := o.dotProduct(Dn[:], exc[at-int(t):], lSubfr)
		if o.lSub(corr, max) > 0 {
			max = corr
			t0 = t
		}
	}
	cur := exc[at : at+lSubfr]
	o.predLt3(exc, at, t0, 0, lSubfr)
	max = o.dotProduct(Dn[:], cur, lSubfr)
	if iSubfr == 0 && o.sub(t0, 84) > 0 {
		return t0, 0
	}
	copy(excTmp[:], cur)
	o.predLt3(exc, at, t0, -1, lSubfr)
	corr := o.dotProduct(Dn[:], cur, lSubfr)
	if o.lSub(corr, max) > 0 {
		max = corr
		pitFrac = -1
		copy(excTmp[:], cur)
	}
	o.predLt3(exc, at, t0, 1, lSubfr)
	corr = o.dotProduct(Dn[:], cur, lSubfr)
	if o.lSub(corr, max) > 0 {
		pitFrac = 1
	} else {
		copy(cur, excTmp[:])
	}
	return t0, pitFrac
}

// gPitch returns the adaptive codebook gain (Q14, at most 1.2), and the
// correlations that the gain quantiser needs in gCoeff.
func (o *fx) gPitch(xn, y1 []int16, gCoeff *[4]int16) int16 {
	var scaled [lSubfr]int16
	for i := 0; i < lSubfr; i++ {
		scaled[i] = o.shr(y1[i], 2)
	}

	// energy returns the normalised energy of x and y (or of their
	// scaled versions after an overflow) and its exponent.
	energy := func(x, xs []int16, init int32, back int16) (int16, int16) {
		o.ovf = false
		s := init
		for i := 0; i < lSubfr; i++ {
			s = o.lMac(s, x[i], y1[i])
		}
		if o.ovf {
			s = init
			for i := 0; i < lSubfr; i++ {
				s = o.lMac(s, xs[i], scaled[i])
			}
			e := normL(s)
			return o.round(o.lShl(s, e)), o.sub(e, back)
		}
		e := normL(s)
		return o.round(o.lShl(s, e)), e
	}
	yy, expYy := energy(y1, scaled[:], 1, 4)
	xy, expXy := energy(xn, xn, 0, 2)

	gCoeff[0] = yy
	gCoeff[1] = o.sub(15, expYy)
	gCoeff[2] = xy
	gCoeff[3] = o.sub(15, expXy)
	if xy <= 0 {
		gCoeff[3] = -15
		return 0
	}
	xy = o.shr(xy, 1)
	gain := o.divS(xy, yy)
	gain = o.shr(gain, o.sub(expXy, expYy))
	if o.sub(gain, 19661) > 0 {
		gain = 19661
	}
	return gain
}

// encLag3 returns the index of the pitch lag (3.7.1/G.729). The lag of
// the first subframe sets the range of the second.
func (o *fx) encLag3(T0, T0frac int16, T0min, T0max *int16, iSubfr int) int16 {
	var index int16
	if iSubfr == 0 {
		if o.sub(T0, 85) <= 0 {
			i := o.add(o.add(T0, T0), T0)
			index = o.add(o.sub(i, 58), T0frac)
		} else {
			index = o.add(T0, 112)
		}
		*T0min = o.sub(T0, 5)
		if o.sub(*T0min, pitMin) < 0 {
			*T0min = pitMin
		}
		*T0max = o.add(*T0min, 9)
		if o.sub(*T0max, pitMax) > 0 {
			*T0max = pitMax
			*T0min = o.sub(*T0max, 9)
		}
	} else {
		i := o.sub(T0, *T0min)
		i = o.add(o.add(i, i), i)
		index = o.add(o.add(i, 2), T0frac)
	}
	return index
}

// testErr tells whether the error of the excitation at this lag is
// above the threshold of taming (3.10/G.729).
func (o *fx) testErr(excErr *[4]int32, T0, T0frac int16) bool {
	t1 := T0
	if T0frac > 0 {
		t1 = o.add(T0, 1)
	}
	i := o.sub(t1, lSubfr+lInter10)
	if i < 0 {
		i = 0
	}
	zone1 := tabZone[i]
	zone2 := tabZone[o.add(t1, lInter10-2)]
	maxloc := int32(-1)
	for z := zone2; z >= zone1; z-- {
		if o.lSub(excErr[z], maxloc) > 0 {
			maxloc = excErr[z]
		}
	}
	return o.lSub(maxloc, lThreshErr) > 0
}

// updateExcErr moves the error of the excitation (taming, 3.10/G.729)
// on with the pitch gain and lag of a subframe.
func (o *fx) updateExcErr(excErr *[4]int32, gainPit, T0 int16) {
	worst := int32(-1)
	// errStep returns the error of one zone through the gain.
	errStep := func(e int32) int32 {
		hi, lo := o.lExtract(e)
		t := o.mpy32x16(hi, lo, gainPit)
		t = o.lShl(t, 1)
		return o.lAdd(0x00004000, t)
	}
	n := o.sub(T0, lSubfr)
	if n < 0 {
		t := errStep(excErr[0])
		if o.lSub(t, worst) > 0 {
			worst = t
		}
		t = errStep(t)
		if o.lSub(t, worst) > 0 {
			worst = t
		}
	} else {
		zone1 := tabZone[n]
		zone2 := tabZone[o.sub(T0, 1)]
		for i := zone1; i <= zone2; i++ {
			if t := errStep(excErr[i]); o.lSub(t, worst) > 0 {
				worst = t
			}
		}
	}
	for i := 3; i >= 1; i-- {
		excErr[i] = excErr[i-1]
	}
	excErr[0] = worst
}

// The parts of rr, the correlations of the codebook search.
const (
	rri0i0 = 0
	rri1i1 = rri0i0 + nbPos
	rri2i2 = rri1i1 + nbPos
	rri3i3 = rri2i2 + nbPos
	rri4i4 = rri3i3 + nbPos
	rri0i1 = rri4i4 + nbPos
	rri0i2 = rri0i1 + msize
	rri0i3 = rri0i2 + msize
	rri0i4 = rri0i3 + msize
	rri1i2 = rri0i4 + msize
	rri1i3 = rri1i2 + msize
	rri1i4 = rri1i3 + msize
	rri2i3 = rri1i4 + msize
	rri2i4 = rri2i3 + msize
)

// corH returns in rr the correlations of h (the matrix Phi) that the
// codebook search needs (A.3.8/G.729).
func (o *fx) corH(H []int16, rr *[dimRR]int16) {
	var h [lSubfr]int16
	var cor int32
	for i := 0; i < lSubfr; i++ {
		cor = o.lMac(cor, H[i], H[i])
	}
	if o.sub(extractH(cor), 32000) > 0 {
		for i := 0; i < lSubfr; i++ {
			h[i] = o.shr(H[i], 1)
		}
	} else {
		k := o.shr(normL(cor), 1)
		for i := 0; i < lSubfr; i++ {
			h[i] = o.shl(H[i], k)
		}
	}

	// The diagonals.
	p0, p1, p2, p3, p4 := rri0i0+nbPos-1, rri1i1+nbPos-1, rri2i2+nbPos-1,
		rri3i3+nbPos-1, rri4i4+nbPos-1
	h1 := 0
	cor = 0
	for i := 0; i < nbPos; i++ {
		for _, p := range [5]*int{&p4, &p3, &p2, &p1, &p0} {
			cor = o.lMac(cor, h[h1], h[h1])
			h1++
			rr[*p] = extractH(cor)
			*p--
		}
	}

	// The other correlations, for pulses d positions apart. Each of
	// the five steps of the inner sum writes one of the parts, in turn
	// (none: that step writes nothing). The last step of each row does
	// only the first "last" steps.
	type part struct {
		base int
		inf  bool // starts at inf, not sup
	}
	apart := func(d int, parts [5]part, last int) {
		hf := d
		sup := msize - 1
		inf := sup - 1
		const ldec = nbPos + 1
		for k := 0; k < nbPos; k++ {
			var ps [5]int
			for n, pt := range parts {
				if pt.base < 0 {
					continue
				}
				if pt.inf {
					ps[n] = pt.base + inf
				} else {
					ps[n] = pt.base + sup
				}
			}
			cor = 0
			a, b := 0, hf
			for i := k + 1; i < nbPos; i++ {
				for n, pt := range parts {
					cor = o.lMac(cor, h[a], h[b])
					a++
					b++
					if pt.base >= 0 {
						rr[ps[n]] = extractH(cor)
					}
				}
				for n := range ps {
					ps[n] -= ldec
				}
			}
			for n := 0; n < last; n++ {
				cor = o.lMac(cor, h[a], h[b])
				a++
				b++
				if parts[n].base >= 0 {
					rr[ps[n]] = extractH(cor)
				}
			}
			sup -= nbPos
			inf--
			hf += step
		}
	}
	none := part{base: -1}
	apart(1, [5]part{none, {rri2i3, false}, {rri1i2, false},
		{rri0i1, false}, {rri0i4, true}}, 4)
	apart(2, [5]part{{rri2i4, false}, {rri1i3, false}, {rri0i2, false},
		{rri1i4, true}, {rri0i3, true}}, 3)
	apart(3, [5]part{{rri1i4, false}, {rri0i3, false}, {rri2i4, true},
		{rri1i3, true}, {rri0i2, true}}, 2)
	apart(4, [5]part{{rri0i4, false}, none, {rri2i3, true},
		{rri1i2, true}, {rri0i1, true}}, 1)
}

const (
	q12  int16 = 16384
	q14  int16 = 8192
	q18  int16 = 4096
	q116 int16 = 2048
)

// d4i40x17Fast is the depth-first search of the 17-bit algebraic
// codebook (A.3.8/G.729). It returns the index of the positions of the
// four pulses and their signs, and puts the codevector into cod and its
// filtered version into y.
func (o *fx) d4i40x17Fast(dn []int16, rr *[dimRR]int16, h, cod, y []int16) (index, sign int16) {
	var signDn, signDnInv [lSubfr]int16
	var tmpVect [nbPos]int16

	// The signs from dn, put into dn and rr.
	for i := 0; i < lSubfr; i++ {
		if dn[i] >= 0 {
			signDn[i] = max16
			signDnInv[i] = min16
		} else {
			signDn[i] = min16
			signDnInv[i] = max16
			dn[i] = negate(dn[i])
		}
	}
	// signs applies the signs to the parts of rr for the pulse pairs
	// of track ta with tracks tb, tb+1 and on.
	signs := func(ta, tb int, parts ...int) {
		var ps [4]int
		copy(ps[:], parts)
		for ia := ta; ia < lSubfr; ia += step {
			s := signDn[:]
			if signDn[ia] < 0 {
				s = signDnInv[:]
			}
			for ib := tb; ib < lSubfr; ib += step {
				for n := range parts {
					rr[ps[n]] = o.mult(rr[ps[n]], s[ib+n])
					ps[n]++
				}
			}
		}
	}
	signs(0, 1, rri0i1, rri0i2, rri0i3, rri0i4)
	signs(1, 2, rri1i2, rri1i3, rri1i4)
	signs(2, 3, rri2i3, rri2i4)

	psk, alpk := int16(-1), int16(1)
	rri0i3i4, rri1i3i4, rri2i3i4, rri3i3i4 := rri0i3, rri1i3, rri2i3, rri3i3
	ip0, ip1, ip2, ip3 := int16(0), int16(1), int16(2), int16(3)
	var ix, iy, ps, i0, i1 int16

	for track := int16(3); track < 5; track++ {
		// i2 then i3 (track 3 or 4), then i0 and i1.
		sq, alp, prevI0 := int16(-1), int16(1), int16(-1)
		for n := 0; n < 2; n++ {
			max := int16(-1)
			for j := int16(2); j < lSubfr; j += step {
				if o.sub(dn[j], max) > 0 && o.sub(prevI0, j) != 0 {
					max = dn[j]
					i0 = j
				}
			}
			prevI0 = i0
			j := int(o.mult(i0, 6554))
			ps1 := dn[i0]
			alp1 := o.lMult(rr[rri2i2+j], q14)
			p0 := rri2i3i4 + int(o.shl(int16(j), 3))
			p1 := rri3i3i4
			for k := track; k < lSubfr; k += step {
				ps2 := o.add(ps1, dn[k])
				alp2 := o.lMac(alp1, rr[p0], q12)
				p0++
				alp2 = o.lMac(alp2, rr[p1], q14)
				p1++
				sq2 := o.mult(ps2, ps2)
				alp16 := o.round(alp2)
				if s := o.lMsu(o.lMult(alp, sq2), sq, alp16); s > 0 {
					sq, ps, alp, ix, iy = sq2, ps2, alp16, i0, k
				}
			}
		}
		i0, i1 = ix, iy
		i1Offset := int(o.shl(o.mult(i1, 6554), 3))
		ps0 := ps
		alp0 := o.lMult(alp, q14)
		sq, alp = -1, 1
		p0 := rri1i2 + int(o.mult(i0, 6554))
		p1 := rri1i3i4 + int(o.mult(i1, 6554))
		p2 := rri1i1
		for k, t := 1, 0; k < lSubfr; k, t = k+step, t+1 {
			s := o.lMult(rr[p0], q14)
			p0 += nbPos
			s = o.lMac(s, rr[p1], q14)
			p1 += nbPos
			s = o.lMac(s, rr[p2], q18)
			p2++
			tmpVect[t] = o.round(s)
		}
		p0 = rri0i2 + int(o.mult(i0, 6554))
		p1 = rri0i3i4 + int(o.mult(i1, 6554))
		p2 = rri0i0
		p3 := rri0i1
		for a := int16(0); a < lSubfr; a += step {
			ps1 := o.add(ps0, dn[a])
			alp1 := o.lMac(alp0, rr[p0], q18)
			p0 += nbPos
			alp1 = o.lMac(alp1, rr[p1], q18)
			p1 += nbPos
			alp1 = o.lMac(alp1, rr[p2], q116)
			p2++
			p4 := 0
			for b := int16(1); b < lSubfr; b += step {
				ps2 := o.add(ps1, dn[b])
				alp2 := o.lMac(alp1, rr[p3], q18)
				p3++
				alp2 = o.lMac(alp2, tmpVect[p4], q12)
				p4++
				sq2 := o.mult(ps2, ps2)
				alp16 := o.round(alp2)
				if s := o.lMsu(o.lMult(alp, sq2), sq, alp16); s > 0 {
					sq, alp, ix, iy = sq2, alp16, a, b
				}
			}
		}
		if o.lMsu(o.lMult(alpk, sq), psk, alp) > 0 {
			psk, alpk = sq, alp
			ip2, ip3, ip0, ip1 = i0, i1, ix, iy
		}

		// i3 (track 3 or 4) then i0, then i1 and i2.
		sq, alp, prevI0 = -1, 1, -1
		for n := 0; n < 2; n++ {
			max := int16(-1)
			for j := track; j < lSubfr; j += step {
				if o.sub(dn[j], max) > 0 && o.sub(prevI0, j) != 0 {
					max = dn[j]
					i0 = j
				}
			}
			prevI0 = i0
			j := int(o.mult(i0, 6554))
			ps1 := dn[i0]
			alp1 := o.lMult(rr[rri3i3i4+j], q14)
			p0 := rri0i3i4 + j
			p1 := rri0i0
			for k := int16(0); k < lSubfr; k += step {
				ps2 := o.add(ps1, dn[k])
				alp2 := o.lMac(alp1, rr[p0], q12)
				p0 += nbPos
				alp2 = o.lMac(alp2, rr[p1], q14)
				p1++
				sq2 := o.mult(ps2, ps2)
				alp16 := o.round(alp2)
				if s := o.lMsu(o.lMult(alp, sq2), sq, alp16); s > 0 {
					sq, ps, alp, ix, iy = sq2, ps2, alp16, i0, k
				}
			}
		}
		i0, i1 = ix, iy
		i1Offset = int(o.shl(o.mult(i1, 6554), 3))
		ps0 = ps
		alp0 = o.lMult(alp, q14)
		sq, alp = -1, 1
		p0 = rri2i3i4 + int(o.mult(i0, 6554))
		p1 = rri0i2 + i1Offset
		p2 = rri2i2
		for k, t := 2, 0; k < lSubfr; k, t = k+step, t+1 {
			s := o.lMult(rr[p0], q14)
			p0 += nbPos
			s = o.lMac(s, rr[p1], q14)
			p1++
			s = o.lMac(s, rr[p2], q18)
			p2++
			tmpVect[t] = o.round(s)
		}
		p0 = rri1i3i4 + int(o.mult(i0, 6554))
		p1 = rri0i1 + i1Offset
		p2 = rri1i1
		p3 = rri1i2
		for a := int16(1); a < lSubfr; a += step {
			ps1 := o.add(ps0, dn[a])
			alp1 := o.lMac(alp0, rr[p0], q18)
			p0 += nbPos
			alp1 = o.lMac(alp1, rr[p1], q18)
			p1++
			alp1 = o.lMac(alp1, rr[p2], q116)
			p2++
			p4 := 0
			for b := int16(2); b < lSubfr; b += step {
				ps2 := o.add(ps1, dn[b])
				alp2 := o.lMac(alp1, rr[p3], q18)
				p3++
				alp2 = o.lMac(alp2, tmpVect[p4], q12)
				p4++
				sq2 := o.mult(ps2, ps2)
				alp16 := o.round(alp2)
				if s := o.lMsu(o.lMult(alp, sq2), sq, alp16); s > 0 {
					sq, alp, ix, iy = sq2, alp16, a, b
				}
			}
		}
		if o.lMsu(o.lMult(alpk, sq), psk, alp) > 0 {
			psk, alpk = sq, alp
			ip3, ip0, ip1, ip2 = i0, i1, ix, iy
		}

		rri0i3i4, rri1i3i4, rri2i3i4, rri3i3i4 = rri0i4, rri1i4, rri2i4, rri4i4
	}

	// The codevector and its filtered version.
	ip := [4]int16{ip0, ip1, ip2, ip3}
	var sg [4]int16
	for n := range ip {
		sg[n] = signDn[ip[n]]
	}
	for i := 0; i < lSubfr; i++ {
		cod[i] = 0
	}
	for n := range ip {
		cod[ip[n]] = o.shr(sg[n], 2)
	}
	for i := 0; i < int(ip0); i++ {
		y[i] = 0
	}
	for i, j := int(ip0), 0; i < lSubfr; i, j = i+1, j+1 {
		if sg[0] > 0 {
			y[i] = h[j]
		} else {
			y[i] = negate(h[j])
		}
	}
	for n := 1; n < 4; n++ {
		for i, j := int(ip[n]), 0; i < lSubfr; i, j = i+1, j+1 {
			if sg[n] > 0 {
				y[i] = o.add(y[i], h[j])
			} else {
				y[i] = o.sub(y[i], h[j])
			}
		}
	}

	var i int16
	for n, bit := range [4]int16{1, 2, 4, 8} {
		if sg[n] > 0 {
			i = o.add(i, bit)
		}
	}
	sign = i

	ip0 = o.mult(ip0, 6554)
	ip1 = o.mult(ip1, 6554)
	ip2 = o.mult(ip2, 6554)
	i = o.mult(ip3, 6554)
	j := o.add(i, o.shl(i, 2))
	j = o.sub(ip3, o.add(j, 3))
	ip3 = o.add(o.shl(i, 1), j)
	i = o.add(ip0, o.shl(ip1, 3))
	i = o.add(i, o.shl(ip2, 6))
	i = o.add(i, o.shl(ip3, 9))
	return i, sign
}

// acelpCodeA is the fixed codebook search of Annex A with the pitch
// sharpening. It returns the index of the positions and the signs, and
// puts the codevector into code and its filtered version into y. It
// sharpens h in place.
func (o *fx) acelpCodeA(x, h []int16, T0, pitchSharp int16, code,
	y []int16) (index, sign int16) {
	var Dn [lSubfr]int16
	var rr [dimRR]int16
	sharp := o.shl(pitchSharp, 1)
	if T0 < lSubfr {
		for i := int(T0); i < lSubfr; i++ {
			h[i] = o.add(h[i], o.mult(h[i-int(T0)], sharp))
		}
	}
	o.corH(h, &rr)
	o.corHX(h, x, Dn[:])
	index, sign = o.d4i40x17Fast(Dn[:], &rr, h, code, y)
	if T0 < lSubfr {
		for i := int(T0); i < lSubfr; i++ {
			code[i] = o.add(code[i], o.mult(code[i-int(T0)], sharp))
		}
	}
	return index, sign
}

// corrXy2 adds the correlations with the filtered codevector y2 that
// the gain quantiser needs, beside those of gPitch.
func (o *fx) corrXy2(xn, y1, y2 []int16, gCoeff, expGCoeff *[5]int16) {
	var scaled [lSubfr]int16
	for i := 0; i < lSubfr; i++ {
		scaled[i] = o.shr(y2[i], 3)
	}
	// corr returns the normalised correlation of x with the scaled y2
	// and its exponent.
	corr := func(x []int16) (int16, int16) {
		acc := int32(1)
		for i := 0; i < lSubfr; i++ {
			acc = o.lMac(acc, x[i], scaled[i])
		}
		e := normL(acc)
		return o.round(o.lShl(acc, e)), e
	}
	v, e := corr(scaled[:])
	gCoeff[2] = v
	expGCoeff[2] = o.add(e, 19-16)
	v, e = corr(xn)
	gCoeff[3] = negate(v)
	expGCoeff[3] = o.sub(o.add(e, 10-16), 1)
	v, e = corr(y1)
	gCoeff[4] = v
	expGCoeff[4] = o.sub(o.add(e, 10-16), 1)
}

// gbkPresel preselects the candidates of the gain codebooks about the
// best unquantised gains.
func (o *fx) gbkPresel(bestGain *[2]int16, gcode0 int16) (cand1, cand2 int16) {
	cfbg := o.lMult(coef[0][0], bestGain[0])
	acc := o.lShr(lCoef[1][1], 15)
	acc = o.lAdd(cfbg, acc)
	accH := extractH(acc)
	preg := o.lMult(accH, gcode0)
	acc = o.lShl(int32(bestGain[1]), 7)
	acc = o.lSub(acc, preg)
	accH = extractH(o.lShl(acc, 2))
	tmpX := o.lMult(accH, invCoef)

	acc = o.lShr(lCoef[0][1], 10)
	acc = o.lSub(cfbg, acc)
	accH = extractH(acc)
	accH = o.mult(accH, gcode0)
	tmp := o.lMult(accH, coef[1][0])
	preg = o.lMult(coef[0][0], bestGain[1])
	acc = o.lSub(tmp, o.lShr(preg, 3))
	accH = extractH(o.lShl(acc, 2))
	tmpY := o.lMult(accH, invCoef)

	const sftY, sftX = (14 + 4 + 1) - 16, (15 + 4 + 1) - 15
	// more tells whether the candidate moves on past the threshold.
	more := func(v int32, thr, sft int16) bool {
		d := o.lSub(v, o.lShr(o.lMult(thr, gcode0), sft))
		if gcode0 > 0 {
			return d > 0
		}
		return d < 0
	}
	// Each candidate moves on to the last one at most.
	for more(tmpY, thr1[cand1], sftY) {
		cand1 = o.add(cand1, 1)
		if o.sub(cand1, ncode1-ncan1) == 0 {
			break
		}
	}
	for more(tmpX, thr2[cand2], sftX) {
		cand2 = o.add(cand2, 1)
		if o.sub(cand2, ncode2-ncan2) == 0 {
			break
		}
	}
	return cand1, cand2
}

// quaGain quantises the gains (A.3.9/G.729). It returns their index and
// the quantised pitch and code gains. With taming, the pitch gain
// stays below 1.
func (o *fx) quaGain(pastQuaEn *[4]int16, code []int16, gCoeff,
	expCoeff *[5]int16, taming bool) (index, gainPit, gainCod int16) {
	gcode0, expGcode0 := o.gainPredict(pastQuaEn, code)

	// The best gains, unquantised (A.3.9.1/G.729).
	tmp1 := o.lMult(gCoeff[0], gCoeff[2])
	exp1 := o.add(o.add(expCoeff[0], expCoeff[2]), 1-2)
	tmp2 := o.lMult(gCoeff[4], gCoeff[4])
	exp2 := o.add(o.add(expCoeff[4], expCoeff[4]), 1)
	var t int32
	var exp int16
	if o.sub(exp1, exp2) > 0 {
		t = o.lSub(o.lShr(tmp1, o.sub(exp1, exp2)), tmp2)
		exp = exp2
	} else {
		t = o.lSub(tmp1, o.lShr(tmp2, o.sub(exp2, exp1)))
		exp = exp1
	}
	sft := normL(t)
	denom := extractH(o.lShl(t, sft))
	expDenom := o.sub(o.add(exp, sft), 16)
	invDenom := negate(o.divS(16384, denom))
	expInvDenom := o.sub(14+15, expDenom)

	// numer returns the numerator a * d - b * c (or the other),
	// shifted down one, and its exponent.
	numer := func(c1, c2, c3, c4 int) (int16, int16) {
		a := o.lMult(gCoeff[c1], gCoeff[c2])
		ea := o.add(expCoeff[c1], expCoeff[c2])
		b := o.lMult(gCoeff[c3], gCoeff[c4])
		eb := o.add(o.add(expCoeff[c3], expCoeff[c4]), 1)
		var r int32
		var e int16
		if o.sub(ea, eb) > 0 {
			r = o.lSub(o.lShr(a, o.add(o.sub(ea, eb), 1)), o.lShr(b, 1))
			e = o.sub(eb, 1)
		} else {
			r = o.lSub(o.lShr(a, 1), o.lShr(b, o.add(o.sub(eb, ea), 1)))
			e = o.sub(ea, 1)
		}
		s := normL(r)
		return extractH(o.lShl(r, s)), o.sub(o.add(e, s), 16)
	}
	var bestGain [2]int16
	nume, expNume := numer(2, 1, 3, 4)
	sft = o.sub(o.add(expNume, expInvDenom), 9+16-1)
	bestGain[0] = extractH(o.lShr(o.lMult(nume, invDenom), sft))
	if taming && o.sub(bestGain[0], gpClip2) > 0 {
		bestGain[0] = gpClip2
	}
	nume, expNume = numer(0, 3, 1, 4)
	sft = o.sub(o.add(expNume, expInvDenom), 2+16-1)
	bestGain[1] = extractH(o.lShr(o.lMult(nume, invDenom), sft))

	var gcode0Org int16
	if o.sub(expGcode0, 4) >= 0 {
		gcode0Org = o.shr(gcode0, o.sub(expGcode0, 4))
	} else {
		a := o.lShl(int32(gcode0), o.sub(4+16, expGcode0))
		gcode0Org = extractH(a)
	}
	cand1, cand2 := o.gbkPresel(&bestGain, gcode0Org)

	// The candidates by the energy of the error (A.3.9.2/G.729).
	var expMin, coeff, coeffLsf [5]int16
	expMin[0] = o.add(expCoeff[0], 13)
	expMin[1] = o.add(expCoeff[1], 14)
	expMin[2] = o.add(expCoeff[2], o.sub(o.shl(expGcode0, 1), 21))
	expMin[3] = o.add(expCoeff[3], o.sub(expGcode0, 3))
	expMin[4] = o.add(expCoeff[4], o.sub(expGcode0, 4))
	eMin := expMin[0]
	for i := 1; i < 5; i++ {
		if o.sub(expMin[i], eMin) < 0 {
			eMin = expMin[i]
		}
	}
	for i := 0; i < 5; i++ {
		j := o.sub(expMin[i], eMin)
		a := lDepositH(gCoeff[i])
		a = o.lShr(a, j)
		coeff[i], coeffLsf[i] = o.lExtract(a)
	}

	distMin := int32(max32)
	index1, index2 := cand1, cand2
	for i := int16(0); i < ncan1; i++ {
		for j := int16(0); j < ncan2; j++ {
			gPitch := o.add(gbk1[cand1+i][0], gbk2[cand2+j][0])
			if taming && gPitch >= gp0999 {
				continue
			}
			a := o.lAdd(int32(gbk1[cand1+i][1]), int32(gbk2[cand2+j][1]))
			tmp := extractL(o.lShr(a, 1))
			gCode := o.mult(gcode0, tmp)
			g2Pitch := o.mult(gPitch, gPitch)
			g2Code := o.mult(gCode, gCode)
			gPitCod := o.mult(gCode, gPitch)
			a = o.mpy32x16(coeff[0], coeffLsf[0], g2Pitch)
			a = o.lAdd(a, o.mpy32x16(coeff[1], coeffLsf[1], gPitch))
			a = o.lAdd(a, o.mpy32x16(coeff[2], coeffLsf[2], g2Code))
			a = o.lAdd(a, o.mpy32x16(coeff[3], coeffLsf[3], gCode))
			a = o.lAdd(a, o.mpy32x16(coeff[4], coeffLsf[4], gPitCod))
			if o.lSub(a, distMin) < 0 {
				distMin = a
				index1 = o.add(cand1, i)
				index2 = o.add(cand2, j)
			}
		}
	}

	gainPit = o.add(gbk1[index1][0], gbk2[index2][0])
	gbk12 := o.lAdd(int32(gbk1[index1][1]), int32(gbk2[index2][1]))
	tmp := extractL(o.lShr(gbk12, 1))
	a := o.lMult(tmp, gcode0)
	a = o.lShl(a, o.add(negate(expGcode0), -12-1+1+16))
	gainCod = extractH(a)
	o.gainUpdate(pastQuaEn, gbk12)
	return o.add(map1[index1]*ncode2, map2[index2]), gainPit, gainCod
}

// weighted puts the speech through A(z/g)/(1 - 0.7z^-1) into the
// weighted speech: the residual res of the subframe at iSubfr, the
// filter Ap (A(z/g)).
func (e *Encoder) weighted(Ap, res []int16, iSubfr int) {
	var Ap1 [mp1]int16
	Ap1[0] = 4096
	for i := 1; i <= m; i++ {
		Ap1[i] = e.sub(Ap[i], e.mult(Ap[i-1], 22938))
	}
	e.synFilt(Ap1[:], res, e.oldWsp[encWsp+iSubfr:], lSubfr, e.memW[:], true)
}

// shift moves the buffers on by a frame.
func (e *Encoder) shift() {
	copy(e.oldSpeech[:], e.oldSpeech[lFrame:])
	copy(e.oldWsp[:pitMax], e.oldWsp[lFrame:])
	copy(e.oldExc[:pitMax+lInterpol], e.oldExc[lFrame:])
}

// encodeInactive codes an inactive frame (B.4/G.729): the excitation
// and filter of the comfort noise in place of those of the speech. The
// weighted speech and the memories of the filters move on as those of
// the decoder will. It tells whether a SID frame (its parameters in
// ana) is sent.
func (e *Encoder) encodeInactive(ana []int16) bool {
	exc := e.oldExc[excAt:]
	var AqT, ApT [mp1 * 2]int16
	sid := e.dtx.code(&e.fx, e.oldExc[:], excAt, e.pastVad, e.lspOldQ[:], AqT[:], ana,
		&e.lsp, &e.seed, &e.excErr, &e.oldA, &e.oldRc)
	e.ppastVad = e.pastVad
	e.pastVad = false

	for iSubfr, aq := 0, 0; iSubfr < lFrame; iSubfr, aq = iSubfr+lSubfr, aq+mp1 {
		var xn [lSubfr]int16
		Aq := AqT[aq:]
		e.residu(Aq, e.oldSpeech[:], encSpeech+iSubfr, xn[:], lSubfr)
		e.weightAz(Aq, gamma1, ApT[:])
		e.weighted(ApT[:], xn[:], iSubfr)
		for i := 0; i < lSubfr; i++ {
			xn[i] = e.sub(xn[i], exc[iSubfr+i])
		}
		e.synFilt(ApT[:], xn[:], xn[:], lSubfr, e.memW0[:], true)
	}
	e.sharp = sharpMin
	return sid
}

// Encode codes a frame of speech into its parameters. It returns the
// type of the frame: Speech (always without DTX), SID (SidPrms
// parameters) or None.
func (e *Encoder) Encode(pcm []int16, prm *[Prms]int16) Type {
	exc := e.oldExc[excAt:]
	copy(e.oldSpeech[encNewSpeech:], pcm[:Frame])
	e.hp.pre(&e.fx, e.oldSpeech[encNewSpeech:])

	var AqT, ApT [mp1 * 2]int16
	ana := prm[:]

	if e.frame == 32767 {
		e.frame = 256
	} else {
		e.frame++
	}

	// The LP analysis, the VAD (B.3/G.729), the LSPs quantised and
	// interpolated.
	{
		var rH, rL [np + 1]int16
		var rhNbe [mp1]int16
		var rc, lspNew, lspNewQ, lsfNew [m]int16
		expR0 := e.autocorr(e.oldSpeech[:], &rH, &rL)
		copy(rhNbe[:], rH[:mp1])
		e.lagWindow(&rH, &rL)
		e.levinson(rH[:], rL[:], ApT[:], rc[:], nil, &e.oldA, &e.oldRc)
		e.azLsp(ApT[:], lspNew[:], e.lspOld[:])
		active := true
		if e.dtxOn {
			e.lspLsf(lspNew[:], lsfNew[:])
			active = e.vad.decide(&e.fx, rc[1], lsfNew[:], &rH, &rL, expR0,
				e.oldSpeech[:], e.frame, e.pastVad, e.ppastVad)
			e.dtx.update(&e.fx, rhNbe[:], expR0, active)
		}
		if !active {
			t := None
			if e.encodeInactive(prm[:]) {
				t = SID
			}
			e.shift()
			return t
		}
		e.seed = initSeed
		e.ppastVad = e.pastVad
		e.pastVad = true
		e.quaLsp(&e.lsp, lspNew[:], lspNewQ[:], ana)
		ana = ana[2:]
		e.intQlpc(e.lspOldQ[:], lspNewQ[:], AqT[:])
		e.weightAz(AqT[:], gamma1, ApT[:])
		e.weightAz(AqT[mp1:], gamma1, ApT[mp1:])
		e.lspOld = lspNew
		e.lspOldQ = lspNewQ
	}

	// The weighted speech: the residual through A(z/g)/(1 - 0.7z^-1)
	// (A.3.3/G.729).
	e.residu(AqT[:], e.oldSpeech[:], encSpeech, exc, lSubfr)
	e.residu(AqT[mp1:], e.oldSpeech[:], encSpeech+lSubfr, exc[lSubfr:], lSubfr)
	e.weighted(ApT[:], exc, 0)
	e.weighted(ApT[mp1:], exc[lSubfr:], lSubfr)

	// The open loop pitch and the search range of the first subframe.
	Top := e.pitchOlFast(e.oldWsp[:])
	T0min := e.sub(Top, 3)
	if e.sub(T0min, pitMin) < 0 {
		T0min = pitMin
	}
	T0max := e.add(T0min, 6)
	if e.sub(T0max, pitMax) > 0 {
		T0max = pitMax
		T0min = e.sub(T0max, 6)
	}

	for iSubfr, ap := 0, 0; iSubfr < lFrame; iSubfr, ap = iSubfr+lSubfr, ap+mp1 {
		var h1, xn, xn2, code, y1, y2 [lSubfr]int16
		var gCoeff [4]int16
		var gCoeffCs, expGCoeffCs [5]int16
		Ap := ApT[ap:]

		// The impulse response of the weighted synthesis filter, and
		// the target.
		h1[0] = 4096
		e.synFilt(Ap, h1[:], h1[:], lSubfr, h1[1:], false)
		e.synFilt(Ap, exc[iSubfr:], xn[:], lSubfr, e.memW0[:], false)

		// The adaptive codebook.
		T0, T0frac := e.pitchFr3Fast(e.oldExc[:], excAt+iSubfr, xn[:], h1[:],
			T0min, T0max, iSubfr)
		index := e.encLag3(T0, T0frac, &T0min, &T0max, iSubfr)
		ana[0] = index
		ana = ana[1:]
		if iSubfr == 0 {
			ana[0] = e.parityPitch(index)
			ana = ana[1:]
		}
		e.synFilt(Ap, exc[iSubfr:], y1[:], lSubfr, e.memZero[:], false)
		gainPit := e.gPitch(xn[:], y1[:], &gCoeff)
		taming := e.testErr(&e.excErr, T0, T0frac)
		if taming && e.sub(gainPit, gpClip) > 0 {
			gainPit = gpClip
		}
		for i := 0; i < lSubfr; i++ {
			t := e.lShl(e.lMult(y1[i], gainPit), 1)
			xn2[i] = e.sub(xn[i], extractH(t))
		}

		// The fixed codebook.
		index, sign := e.acelpCodeA(xn2[:], h1[:], T0, e.sharp, code[:], y2[:])
		ana[0], ana[1] = index, sign
		ana = ana[2:]

		// The gains.
		gCoeffCs[0] = gCoeff[0]
		expGCoeffCs[0] = negate(gCoeff[1])
		gCoeffCs[1] = negate(gCoeff[2])
		expGCoeffCs[1] = negate(e.add(gCoeff[3], 1))
		e.corrXy2(xn[:], y1[:], y2[:], &gCoeffCs, &expGCoeffCs)
		var gainCode int16
		ana[0], gainPit, gainCode = e.quaGain(&e.pastQuaEn, code[:], &gCoeffCs,
			&expGCoeffCs, taming)
		ana = ana[1:]

		e.sharp = gainPit
		if e.sub(e.sharp, sharpMax) > 0 {
			e.sharp = sharpMax
		}
		if e.sub(e.sharp, sharpMin) < 0 {
			e.sharp = sharpMin
		}

		// The excitation and the memories of the filters.
		for i := 0; i < lSubfr; i++ {
			t := e.lMult(exc[i+iSubfr], gainPit)
			t = e.lMac(t, code[i], gainCode)
			t = e.lShl(t, 1)
			exc[i+iSubfr] = e.round(t)
		}
		e.updateExcErr(&e.excErr, gainPit, T0)
		for i, j := lSubfr-m, 0; i < lSubfr; i, j = i+1, j+1 {
			temp := extractH(e.lShl(e.lMult(y1[i], gainPit), 1))
			k := extractH(e.lShl(e.lMult(y2[i], gainCode), 2))
			e.memW0[j] = e.sub(xn[i], e.add(temp, k))
		}
	}
	e.shift()
	return Speech
}

// EncodeOctets codes a frame of speech into its octets. It returns how
// many: FrameOctets, SidOctets or 0.
func (e *Encoder) EncodeOctets(pcm []int16, out []byte) int {
	var prm [Prms]int16
	switch e.Encode(pcm, &prm) {
	case Speech:
		Pack(&prm, out)
		return FrameOctets
	case SID:
		var sid [SidPrms]int16
		copy(sid[:], prm[:SidPrms])
		PackSID(&sid, out)
		return SidOctets
	}
	return 0
}
