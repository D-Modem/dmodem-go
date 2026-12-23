// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import "math"

// The design of our CPd for V.92's PCM upstream: the rate, the points,
// the precoder, and when it works out the prefilter (6.4.2/V.92).
//
// Without the prefilter, the precoder is our equalizer's feedback taps
// (the receiver keeps the feed forward taps), and the rate is the
// fastest whose uniform constellation the fit's error allows, with a
// margin.
//
// With the prefilter: the channel from the analogue modem's transmitter
// to the network's samples, ch, comes from TRN2u by least squares. The
// prefilter, G z2 = w, makes ch * w a response with its main tap 1 at a
// delay d, the precoder's taps after it, and as little as can be
// elsewhere; the precoder takes those taps away, and the network samples
// the point itself. So the points are G.711 levels, the quantizer does
// not add to them, and the receiver reads the level at d. The power
// (E (w * x)^2 <= 1, as G says) sets how far out the points go, and so
// their least gap; the rate is the highest at which a simulation
// through ch and G.711, with the noise the fit found, makes (almost) no
// errors.

// The margins of the rate without the prefilter: the half distance
// between points at least sqrt(margin) times the rms error. With
// precoding and the trellis code decoded, v92MarginCoded.
const (
	v92Margin      = 40
	v92MarginCoded = 8
	v92Fit         = 1536 // decisions of the precoder's fit
)

// v92Modulus returns the modulus M of a rate drn: the K = 2 (drn + 17)
// bits of a data frame over 12 intervals.
func v92Modulus(drn int) int {
	return int(math.Ceil(math.Pow(2, float64(2*(drn+17))/12) - 1e-9))
}

// v92Points returns the positive points that a precoder of sum |b| sb
// needs for modulus M: M (1 + sb) + 2, 2M at least, an even number.
func v92Points(M int, sb float64) int {
	lc := max(int(math.Ceil(float64(M)*(1+sb)))+2, 2*M)
	return lc + lc&1
}

// v92MeanSquare returns the mean power of the points (in grid units)
// for modulus M: with precoding uniform over M points (2M on the
// trellis frame's 4th symbol), else the least power of a class.
func v92MeanSquare(M int, pre bool) float64 {
	fm := float64(M)
	var ms0, ms3 float64
	if pre {
		ms0 = fm * fm / 3
		ms3 = 4 * fm * fm / 3
	} else {
		for k := 0; k < M; k++ {
			a, b := 2*k+1, 2*(M-k)-1
			ms0 += float64(min(a*a, b*b))
		}
		ms0 /= fm
		ms3 = (4*fm*fm - 1) / 3
	}
	return (9*ms0 + 3*ms3) / 12
}

// rateOK tells whether the analogue modem's Ja has rate drn.
func (u *V92Up) rateOK(drn int) bool { return u.upMask == 0 || (u.upMask>>(drn-1))&1 != 0 }

// trellisCode returns CPd's trellis code (0: 16 states, 1: 32, 2: 64).
func (u *V92Up) trellisCode() int {
	switch u.opts.Trellis {
	case 16:
		return 0
	case 32:
		return 1
	}
	return 2
}

// precoderFit fits the precoder of our feedback taps shrunk by gamma^j
// (bg), and the feed forward taps (fg) to the last decisions with that
// feedback, by least squares. It returns the fit's error, and false if
// there is no fit.
func (u *V92Up) precoderFit(gamma float64, bg *[v92EqB]float64, fg *[v92EqF]float64) (float64, bool) {
	A := make([]float64, v92EqF*v92EqF)
	var v, phi [v92EqF]float64
	g := 1.0
	for j := range bg {
		g *= gamma
		bg[j] = u.b[j] * g
	}
	s0 := u.sym - v92Fit
	target := func(sn int) float64 {
		t := float64(u.dring[sn&(v92DR-1)])
		for j := range bg {
			t += bg[j] * float64(u.dring[(sn-1-j)&(v92DR-1)])
		}
		return t
	}
	for sn := s0; sn < u.sym; sn++ {
		base := u.eqL + sn - v92EqPre
		t := target(sn)
		for i := range phi {
			phi[i] = float64(u.at(base + i))
		}
		for i := range phi {
			row := A[i*v92EqF : (i+1)*v92EqF]
			for j := range row {
				row[j] += phi[i] * phi[j]
			}
			v[i] += phi[i] * t
		}
	}
	for i := 0; i < v92EqF; i++ {
		A[i*v92EqF+i] *= 1 + 1e-6
	}
	if !solveLS(A, v[:], fg[:], v92EqF) {
		return 0, false
	}
	e2 := 0.0
	for sn := s0; sn < u.sym; sn++ {
		base := u.eqL + sn - v92EqPre
		y := 0.0
		for i := range fg {
			y += fg[i] * float64(u.at(base+i))
		}
		d := y - target(sn)
		e2 += d * d
	}
	return e2 / v92Fit, true
}

// fitSections leaves z1 and p2 out where the analogue modem's INFO1a
// does not have them (bits 12:13, Table 18/V.92): the ESS modem's 0
// takes no CPd with them.
func (u *V92Up) fitSections(c *V92Cpd) {
	if u.Ia.Sections&1 == 0 {
		c.Len[0] = 0
		c.Coef[0] = [V92PMax]int16{}
	}
	if u.Ia.Sections&2 == 0 {
		c.Len[3] = 0
		c.Coef[3] = [V92PMax]int16{}
	}
}

// design makes our CPd from TRN2u: with the prefilter when pfDesign has
// one; otherwise the fastest rate whose points the error (of the
// precoder's fit, or TRN1u's without precoding) allows with the margin,
// the precoder our feedback taps shrunk by one of gammas (the receiver
// keeps that fit's feed forward taps, bFrozen), and the trellis code.
func (u *V92Up) design() {
	gammas := [...]float64{1, 0.97, 0.94, 0.9, 0.85, 0.8, 0.7, 0.6, 0.5}
	const ngs = len(gammas)
	var bgs [ngs][v92EqB]float64
	var fgs [ngs][v92EqF]float64
	var e2s, sbs, gs [ngs]float64
	fix := u.opts.FixDrn
	if u.rnDrn != 0 {
		fix = u.rnDrn
		u.rnDrn = 0
	}
	pre := !u.opts.NoPrecode
	u.trellisOn = !u.Plain && u.opts.Trellis >= 0
	// the prefilter, if it works out
	if u.rx == v92rTrn2 && u.sym-u.e2uSym > v92PfFit+32 && u.pfDesign(fix) {
		return
	}
	// the precoders to choose from: our feedback taps, shrunk or not,
	// each with its fit; without precoding, the training's
	ng := 0
	if pre && u.rx == v92rTrn2 && u.sym-u.e2uSym > v92Fit+32 {
		for _, gm := range gammas {
			e2, ok := u.precoderFit(gm, &bgs[ng], &fgs[ng])
			if !ok {
				continue
			}
			e2s[ng], gs[ng] = e2, gm
			sbs[ng] = 0
			for _, x := range bgs[ng] {
				sbs[ng] += math.Abs(x)
			}
			u.logf("precoder %.2f: mse %.5f, sum |b| %.2f", gm, e2, sbs[ng])
			ng++
		}
	}
	if ng == 0 {
		pre = false
	}
	margin := float64(v92Margin)
	switch {
	case u.opts.Margin > 0:
		margin = u.opts.Margin
	case pre && u.trellisOn:
		margin = v92MarginCoded
	}
	u.marginUsed = margin
	best, lc, M := -1, 0, 8
	drn := V92DrnMax
	if fix != 0 {
		drn = 19
	}
	for ; drn >= 1 && best < 0; drn-- {
		if !u.rateOK(drn) || (u.drnCap > 0 && drn > u.drnCap && fix == 0) {
			continue
		}
		M = v92Modulus(drn)
		msa := v92MeanSquare(M, pre)
		for g := 0; g < max(ng, 1); g++ {
			e2, sb := float64(u.mseTrn), 0.0
			if pre {
				e2, sb = e2s[g], sbs[g]
			}
			l := v92Points(M, sb)
			if l > V92LcMax {
				continue
			}
			if fix != 0 && drn != fix || fix == 0 && msa*e2*margin > 1 {
				continue
			}
			if best < 0 || (pre && e2 < e2s[best]) {
				best, lc = g, l
			}
		}
	}
	drn++
	msa := v92MeanSquare(M, pre)
	if best < 0 {
		// the slowest, without precoding
		drn, M, msa, lc = 1, 8, 37, 16
		pre = false
	}
	c := &u.Cpd
	*c = V92Cpd{Drn: drn, NCon: 1}
	for i := range c.M {
		c.M[i] = M
	}
	// the precoder: our decision feedback (the receiver keeps its feed
	// forward part); 4 taps at least in each section, as other modems'
	// filters have a multiple of 4 taps (and fail on none)
	c.Len = [4]int{4, 4, 4, 4}
	if pre {
		c.Len[1] = v92EqB
	}
	u.fitSections(c)
	c.Coef[2][0] = 32767
	if pre {
		u.f = fgs[best]
		u.mseTrn = float32(e2s[best])
		for j := 0; j < v92EqB; j++ {
			q := min(max(math.RoundToEven(-bgs[best][j]*16384), -32768), 32767)
			c.Coef[1][j] = int16(q)
			u.b[j] = -q / 16384
		}
		u.bFrozen = true
	}
	c.Lc[0] = lc
	for j := 0; j < lc; j++ {
		c.Pts[0][j] = int32((2*j + 1) * 16)
	}
	c.G = 1 / (16 * math.Sqrt(msa))
	c.Trellis = u.trellisCode()
	how := ""
	if pre {
		how = ", precoding"
	}
	if !u.trellisOn {
		how += " (trellis not decoded)"
	}
	u.logf("CPd: %d bit/s, M %d, %d points, G %.5f (mse %.5f)%s, %d state trellis",
		(drn+17)*8000/6, M, 2*lc, c.G, u.mseTrn, how, 16<<c.Trellis)
	if pre {
		u.logf("precoder p1 %v (%.2f)", c.Coef[1][:v92EqB], gs[best])
	}
}

// chFit fits the channel: the received sample at eqL + n is the sum of
// ch[j + v92ChPre] x(n - j), j from -v92ChPre to v92ChPost, from TRN2u's
// decisions. It returns the fit's error and the part of it that G.711's
// quantization explains, and false when there is no fit.
func (u *V92Up) chFit() (e2, q2 float64, ok bool) {
	A := make([]float64, v92Ch*v92Ch)
	var v, phi [v92Ch]float64
	s0, s1 := u.sym-v92PfFit+v92ChPost, u.sym-1-v92ChPre
	decs := func(sn int) {
		for j := range phi {
			phi[j] = float64(u.dring[(sn+v92ChPre-j)&(v92DR-1)])
		}
	}
	for sn := s0; sn <= s1; sn++ {
		r := float64(u.at(u.eqL + sn))
		decs(sn)
		for i := range phi {
			row := A[i*v92Ch : (i+1)*v92Ch]
			for j := range row {
				row[j] += phi[i] * phi[j]
			}
			v[i] += phi[i] * r
		}
	}
	for i := 0; i < v92Ch; i++ {
		A[i*v92Ch+i] *= 1 + 1e-6
	}
	if !solveLS(A, v[:], u.ch[:], v92Ch) {
		return 0, 0, false
	}
	cnt := 0
	for sn := s0; sn <= s1; sn++ {
		r := float64(u.at(u.eqL + sn))
		decs(sn)
		y := 0.0
		for j := range phi {
			y += u.ch[j] * phi[j]
		}
		e2 += (r - y) * (r - y)
		// the level's step
		k := u.levelAbove(math.Abs(r))
		st := 0.0
		if k < 127 {
			st = float64(u.pfLev[k+1] - u.pfLev[k])
		} else {
			st = float64(u.pfLev[k] - u.pfLev[k-1])
		}
		if k > 0 {
			st = min(st, float64(u.pfLev[k]-u.pfLev[k-1]))
		}
		q2 += st * st / 12
		cnt++
	}
	return e2 / float64(cnt), q2 / float64(cnt), true
}

// levelAbove returns the first G.711 level at or above a (127 for none).
func (u *V92Up) levelAbove(a float64) int {
	lo, hi := 0, 127
	for lo < hi {
		m := (lo + hi) / 2
		if float64(u.pfLev[m]) < a {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// chAt returns ch[k] for an index k that may be out of the channel's
// taps (0 there).
func (u *V92Up) chAt(k int) float64 {
	if k >= 0 && k < v92Ch {
		return u.ch[k]
	}
	return 0
}

// pfFilter designs the prefilter for ch: pfW, the delay pfD (dfix, or
// the best of 0 to 40 for dfix < 0), and the precoder's taps pfB. It
// returns the interference left (against the main tap's power), and
// false when there is no design.
//
//   - n0: the noise's weight against the interference.
func (u *V92Up) pfFilter(n0 float64, dfix int) (float64, bool) {
	const K = v92Ch + v92PfW - 1
	G := make([]float64, v92PfW*v92PfW)
	A := make([]float64, v92PfW*v92PfW)
	var w, rhs [v92PfW]float64
	var c [K]float64
	best, hh, resid := -1.0, 0.0, 0.0
	for _, x := range u.ch {
		hh += x * x
	}
	// H(k, i) = ch[k - i]: G = H'H, Toeplitz
	for i := 0; i < v92PfW; i++ {
		for j := 0; j < v92PfW; j++ {
			l := i - j
			if l < 0 {
				l = -l
			}
			t := 0.0
			for k := 0; k+l < v92Ch; k++ {
				t += u.ch[k] * u.ch[k+l]
			}
			G[i*v92PfW+j] = t
		}
	}
	d0, d1 := 0, 40
	if dfix >= 0 {
		d0, d1 = dfix, dfix
	}
	for d := d0; d <= d1; d++ {
		kd := d + v92ChPre
		if kd+v92PfB >= K {
			break
		}
		copy(A, G)
		// the main tap and the precoder's are free
		for k := kd; k <= kd+v92PfB; k++ {
			for i := 0; i < v92PfW; i++ {
				hi := u.chAt(k - i)
				if hi == 0 {
					continue
				}
				for j := 0; j < v92PfW; j++ {
					if k-j >= 0 && k-j < v92Ch {
						A[i*v92PfW+j] -= hi * u.ch[k-j]
					}
				}
			}
		}
		for i := 0; i < v92PfW; i++ {
			A[i*v92PfW+i] += n0 * hh
			rhs[i] = u.chAt(kd - i)
		}
		if !solveLS(A, rhs[:], w[:], v92PfW) {
			continue
		}
		r := 0.0
		for i := 0; i < v92PfW; i++ {
			r += u.chAt(kd-i) * w[i]
		}
		if math.Abs(r) < 1e-12 {
			continue
		}
		ww, J := 0.0, 0.0
		for i := range w {
			w[i] /= r
			ww += w[i] * w[i]
		}
		for k := 0; k < K; k++ {
			c[k] = 0
			for i := 0; i < v92PfW; i++ {
				if k-i >= 0 && k-i < v92Ch {
					c[k] += u.ch[k-i] * w[i]
				}
			}
			if k < kd || k > kd+v92PfB {
				J += c[k] * c[k]
			}
		}
		J += n0 * hh * ww
		if best < 0 || J < best {
			best = J
			u.pfD = d
			u.pfW = w
			copy(u.pfB[:], c[kd+1:kd+1+v92PfB])
		}
	}
	if best < 0 {
		return 0, false
	}
	// what is left with the chosen one
	kd := u.pfD + v92ChPre
	for k := 0; k < K; k++ {
		t := 0.0
		for i := 0; i < v92PfW; i++ {
			if k-i >= 0 && k-i < v92Ch {
				t += u.ch[k-i] * u.pfW[i]
			}
		}
		if k < kd || k > kd+v92PfB {
			resid += t * t
		}
	}
	return resid, true
}

// pfPoints sets lc positive points: G.711 levels, each gap at least gap
// (the first from 0 at least half of it). It returns false if the
// levels run out.
func (u *V92Up) pfPoints(gap, lc int, pts []int16) bool {
	n := 0
	for k := 0; k < 128 && n < lc; k++ {
		v := int(u.pfLev[k])
		if (n == 0 && 2*v >= gap && v > 0) || (n > 0 && v-int(pts[n-1]) >= gap) {
			pts[n] = int16(v)
			n++
		}
	}
	return n == lc
}

// pfGrid returns a value r (in the points' units) in grid units: point
// eta at 2 eta + 1, linear in between.
func (u *V92Up) pfGrid(c *V92Cpd, r float32) float32 {
	p := &c.Pts[0]
	lc := c.Lc[0]
	a := abs32(r)
	var g float32
	switch {
	case a < float32(p[0]):
		g = a / float32(p[0])
	case a >= float32(p[lc-1]):
		step := p[0]
		if lc > 1 {
			step = p[lc-1] - p[lc-2]
		}
		g = float32(2*lc-1) + 2*(a-float32(p[lc-1]))/float32(step)
	default:
		lo, hi := 0, lc-1
		for hi-lo > 1 {
			m := (lo + hi) / 2
			if float32(p[m]) <= a {
				lo = m
			} else {
				hi = m
			}
		}
		g = float32(2*lo+1) + 2*(a-float32(p[lo]))/float32(p[hi]-p[lo])
	}
	if r < 0 {
		return -g
	}
	return g
}

// pfPoint returns point eta (-lc to lc - 1) in the points' units.
func (u *V92Up) pfPoint(c *V92Cpd, eta int) float32 {
	if eta >= 0 {
		return float32(c.Pts[0][eta])
	}
	return -float32(c.Pts[0][-eta-1])
}

// v92Rand is the simulation's random numbers: a linear congruential
// generator.
type v92Rand uint32

// next steps the generator.
func (r *v92Rand) next() uint32 {
	*r = *r*1103515245 + 12345
	return uint32(*r)
}

// gauss returns a Gaussian value of rms 1 (Box-Muller).
func (r *v92Rand) gauss() float64 {
	u1 := (float64(r.next()>>8) + 1) / 16777217
	u2 := (float64(r.next()>>8) + 1) / 16777217
	return math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2)
}

// pfSim runs nsym symbols of the design (modulus M, the points pts)
// through ch and G.711. It returns the transmitter's power (E (w *
// x)^2, 1 the most), the grid mse, and the symbol errors.
func (u *V92Up) pfSim(M int, pts []int16, lc, nsym int) (pw, mseg float64, errs int) {
	const ns = 4096
	nsym = min(nsym, ns)
	xs := make([]float64, nsym)
	ts := make([]float64, nsym)
	want := make([]int, nsym)
	var c V92Cpd
	rnd := v92Rand(12345)
	c.Lc[0] = lc
	for k := 0; k < lc; k++ {
		c.Pts[0][k] = int32(pts[k])
	}
	for n := 0; n < nsym; n++ {
		fb := 0.0
		for k := 0; k < v92PfB && n-1-k >= 0; k++ {
			fb += u.pfB[k] * xs[n-1-k]
		}
		K := int(rnd.next()>>8) % M
		par := int(rnd.next()>>16) & 1
		// the class's point nearest the feedback: the least output
		best, bestv, found := 0, 0.0, false
		for eta := -lc; eta < lc; eta++ {
			in := (eta-K)%M == 0
			if n%4 == 3 {
				in = (eta-2*K-par)%(2*M) == 0
			}
			v := float64(u.pfPoint(&c, eta)) - fb
			if in && (!found || math.Abs(v) < math.Abs(bestv)) {
				best, bestv, found = eta, v, true
			}
		}
		xs[n] = bestv
		want[n] = best
	}
	p := 0.0
	for n := 0; n < nsym; n++ {
		t := 0.0
		for k := 0; k < v92PfW && n-k >= 0; k++ {
			t += u.pfW[k] * xs[n-k]
		}
		ts[n] = t
		p += t * t
	}
	pw = p / float64(nsym)
	cnt := 0
	for n := 64; n < nsym-64; n++ {
		m := n + u.pfD
		r := 0.0
		for j := -v92ChPre; j <= v92ChPost; j++ {
			if m-j >= 0 && m-j < nsym {
				r += u.ch[j+v92ChPre] * ts[m-j]
			}
		}
		if u.pfNoise > 0 {
			r += u.pfNoise * rnd.gauss()
		}
		// our echo (Gaussian here) comes in before the codec and is
		// taken away after it: what is left of it is the codec's
		// quantization of the sum
		ec := 0.0
		if u.PfEcho > 0 {
			ec = u.PfEcho * rnd.gauss()
			r += ec
		}
		// G.711: the nearest level
		a := math.Abs(r)
		lo := u.levelAbove(a)
		lev := float64(u.pfLev[lo])
		if lo > 0 && a-float64(u.pfLev[lo-1]) < lev-a {
			lev = float64(u.pfLev[lo-1])
		}
		// (with what the canceller leaves of it)
		if u.PfEchoRes > 0 {
			ec -= u.PfEchoRes * rnd.gauss()
		}
		if r < 0 {
			lev = -lev
		}
		g := u.pfGrid(&c, float32((lev-ec)/u.pfCd))
		eta := clampEta(int(math.Floor(float64(g/2))), lc)
		e := float64(g - float32(2*eta+1))
		mseg += e * e
		cnt++
		if n%4 == 3 && (eta-want[n])%(2*M) != 0 || n%4 != 3 && (eta-want[n])%M != 0 {
			errs++
		}
	}
	return pw, mseg / float64(cnt), errs
}

// pfSumB returns sum |b| of the precoder's taps.
func (u *V92Up) pfSumB() float64 {
	sb := 0.0
	for _, x := range u.pfB {
		sb += math.Abs(x)
	}
	return sb
}

// pfRate tells whether rate drn can be had with the design: its points'
// least gap and the grid mse go into pfGap and pfMseg.
func (u *V92Up) pfRate(drn int) bool {
	var pts [V92LcMax]int16
	lo, hi := 8, 2048
	u.pfGap[drn] = 0
	M := v92Modulus(drn)
	// the trellis frame's 4th symbol: classes of 2M, so 2M points at
	// least
	lc := v92Points(M, u.pfSumB())
	if lc > V92LcMax {
		return false
	}
	// the widest gap within the power
	if !u.pfPoints(lo, lc, pts[:]) {
		return false
	}
	if pw, _, _ := u.pfSim(M, pts[:], lc, 1000); pw > 1 {
		return false
	}
	for hi-lo > 8 {
		m := (lo + hi) / 2
		ok := u.pfPoints(m, lc, pts[:])
		if ok {
			pw, _, _ := u.pfSim(M, pts[:], lc, 1000)
			ok = pw <= 1
		}
		if ok {
			lo = m
		} else {
			hi = m
		}
	}
	u.pfPoints(lo, lc, pts[:])
	_, mg, errs := u.pfSim(M, pts[:], lc, 4000)
	// a few in 4000 the trellis code takes care of
	if errs > 2 {
		return false
	}
	u.pfGap[drn] = lo
	u.pfMseg[drn] = mg
	return true
}

// pfSample returns the received sample of symbol k (relative to the
// channel's main tap), less what the plain channel still has of the
// symbols before B1u (in TRN2u's modulation).
func (u *V92Up) pfSample(k int) float64 {
	r := float64(u.at(u.pfEqL + k))
	for j := max(k-u.pfS0+1, -v92ChPre); j <= v92ChPost; j++ {
		r -= u.ch[j+v92ChPre] * float64(u.dring[(k-j)&(v92DR-1)])
	}
	return r
}

// pfReset starts the analogue modem's transmitter anew at symbol r: what
// the line still has of the signal before it is like TRN2u's before
// B1u, its line signal rebuilt from the decisions.
func (u *V92Up) pfReset(r int) {
	for m := r - v92ChPost - v92PfF; m < r; m++ {
		v := 0.0
		for i := 0; i < v92PfW && m-i >= u.pfS0; i++ {
			v += u.pfRw[i] * u.pfXr[(m-i)&(v92PfXR-1)]
		}
		u.dring[m&(v92DR-1)] = float32(v)
	}
	u.pfS0 = r
	u.pfRst = -1
	u.logf("the analogue modem's transmitter anew at symbol %d", r)
}

// pfRxTake makes the receiver take up the design: its prefilter,
// precoder and main tap, the few taps at the delay from the main tap,
// and the slip's fit from nothing.
func (u *V92Up) pfRxTake() {
	u.pfRw = u.pfW
	u.pfRb = u.pfB
	u.pfRcd = u.pfCd
	u.pfF = [v92PfF]float64{}
	u.pfF[v92PfF/2] = 1 / u.pfRcd
	u.pfNew = false
	// the channel's derivative: band limited, d/dt of the sinc
	// interpolation of its taps
	for j := 0; j < v92Ch; j++ {
		d := 0.0
		for m := 0; m < v92Ch; m++ {
			if m != j {
				s := 1.0
				if (j-m)&1 != 0 {
					s = -1
				}
				d += u.ch[m] * s / float64(j-m)
			}
		}
		u.pfDch[j] = d
	}
	u.slUU, u.slUD, u.slDD, u.slUE, u.slDE, u.slEE = 0, 0, 0, 0, 0, 0
	u.slN = 0
	u.slBase = 0
	u.slGm = 0.02
}

// pfSlipSample takes a decided data symbol (its precoder output in
// pfXr): the line signal (through the prefilter), and the received
// sample a channel's length back against what the channel makes of it.
// Forgetting over a second, the residual's fit to the channel's output
// (a gain) and to its derivative's (a slip of the analogue modem's
// timing).
func (u *V92Up) pfSlipSample() {
	const lam = 1 - 1.0/8000
	v := 0.0
	for k := 0; k < min(u.sym-u.pfS0+1, v92PfW); k++ {
		v += u.pfRw[k] * u.pfXr[(u.sym-k)&(v92PfXR-1)]
	}
	u.pfLn[u.sym&(v92PfXR-1)] = v
	// the line signal the sample has is all from pfS0 on, and the
	// decisions are the data's
	if u.sym-v92Ch+1 < u.pfS0 || u.rn || u.fpeRx != 0 || u.pfNew {
		return
	}
	var uu, d float64
	for k := 0; k < v92Ch; k++ {
		ln := u.pfLn[(u.sym-k)&(v92PfXR-1)]
		uu += u.ch[k] * ln
		d += u.pfDch[k] * ln
	}
	e := u.pfSample(u.sym-v92ChPre) - uu
	// the network's codec passes a small change of its input only as
	// far as the noise spreads it across its decision thresholds
	k := u.pfQslope(uu)
	uu *= k
	d *= k
	u.slUU = lam*u.slUU + uu*uu
	u.slUD = lam*u.slUD + uu*d
	u.slDD = lam*u.slDD + d*d
	u.slUE = lam*u.slUE + uu*e
	u.slDE = lam*u.slDE + d*e
	u.slEE = lam*u.slEE + e*e
	u.slN++
	switch {
	case u.slN == 16000:
		u.slG1, u.slTau1, u.slX1, _ = u.pfSlipFit()
		u.slT1 = u.sym
	case u.slN == 24000:
		u.slBase = u.slGm
	}
}

// pfQslope returns the slope of the network codec's mean output at its
// input v, with the noise (pfNoise rms, Gaussian, and our echo) before
// it: its steps at the thresholds between the levels, each in as far as
// the noise reaches it.
func (u *V92Up) pfQslope(v float64) float64 {
	a := math.Abs(v)
	sg := max(math.Sqrt(u.pfNoise*u.pfNoise+u.PfEcho*u.PfEcho), 0.5)
	thr := func(i int) float64 { return (float64(u.pfLev[i]) + float64(u.pfLev[i+1])) / 2 }
	// the first i with thr(i) >= t
	first := func(t float64) int {
		lo, hi := 0, 127
		for lo < hi {
			mid := (lo + hi) / 2
			if thr(mid) < t {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		return lo
	}
	// Only the thresholds near a (term 1) and those below 5 sigma - a
	// (term 2) can count.
	jLo, jHi, jZero := first(a-6*sg), first(a+6*sg), first(6*sg-a)
	k := 0.0
	for j := 0; j < 127; j++ {
		if j >= jZero && j < jLo {
			j = jLo - 1
			continue
		}
		if j >= jZero && j >= jHi {
			break
		}
		b := thr(j)
		step := float64(u.pfLev[j+1] - u.pfLev[j])
		if z := (b - a) / sg; math.Abs(z) < 5 {
			k += step * math.Exp(-z*z/2)
		}
		if z := (b + a) / sg; z < 5 {
			k += step * math.Exp(-z*z/2)
		}
	}
	if u.pfLev[0] > 0 && a/sg < 5 {
		k += 2 * float64(u.pfLev[0]) * math.Exp(-a*a/(2*sg*sg))
	}
	k /= sg * math.Sqrt(2*math.Pi)
	return min(k, 1.5)
}

// pfSlipFit returns the fit: the channel's gain and the slip (in
// samples), and how much of the residual's power they take away; false
// when there is none yet.
func (u *V92Up) pfSlipFit() (gain, tau, expl float64, ok bool) {
	det := u.slUU*u.slDD - u.slUD*u.slUD
	if u.slN < 8000 || det <= 0 || u.slEE <= 0 {
		return 0, 0, 0, false
	}
	gain = (u.slUE*u.slDD - u.slDE*u.slUD) / det
	tau = (u.slDE*u.slUU - u.slUE*u.slUD) / det
	expl = (gain*u.slUE + tau*u.slDE) / u.slEE
	return gain, tau, expl, true
}

// pfSlipDesign makes the design for the slip: the channel as it is now
// (the fit's gain and slip on it), the prefilter for it at the same
// delay, and its precoder. The receiver keeps the old ones until B1u.
// It returns false when there is none.
func (u *V92Up) pfSlipDesign() bool {
	g, t, x, ok := u.pfSlipFit()
	if !ok {
		return false
	}
	// the fit is a second behind, and B1u some 3000 symbols ahead: the
	// slip then, at its rate since 2 s into the design
	if u.sym-u.slT1 > 8000 {
		t += (t - u.slTau1) / float64(u.sym-u.slT1) * (8000 + 3000)
	}
	ch0 := u.ch
	hh := 0.0
	for j := range u.ch {
		u.ch[j] = (1+g)*u.ch[j] + t*u.pfDch[j]
		hh += u.ch[j] * u.ch[j]
	}
	resid, ok := u.pfFilter(1e-3+u.pfNoise*u.pfNoise/hh, u.pfD)
	if !ok || !u.pfQuant() {
		u.ch = ch0
		u.pfW = u.pfRw
		u.pfB = u.pfRb
		u.pfCd = u.pfRcd
		return false
	}
	u.pfNew = true
	u.pfNewAt = -1
	u.logf("the prefilter for a slip of %+.5f (gain %+.4f, %.0f %% of the residual): delay %d, interference %.1f dB, sum |b| %.2f, G %.6f",
		t, g, 100*x, u.pfD, 10*math.Log10(resid), u.pfSumB(), u.pfG)
	return true
}

// pfMargin sets the margin to hold the line to with the prefilter: what
// B1u and the first data had (the simulation's mse is only a guide).
func (u *V92Up) pfMargin() {
	if !u.PfOn {
		return
	}
	m := max(u.dmseG, u.pfMseg[u.Cpd.Drn])
	u.marginUsed = 1e3
	if m > 0 {
		u.marginUsed = 1 / m
	}
	u.logf("grid mse %.4f (simulated %.4f): margin %.1f", u.dmseG, u.pfMseg[u.Cpd.Drn], u.marginUsed)
}

// pfCpd sets c for rate drn with the prefilter, from pfRate(drn)'s gap
// for the precoder as it is (pfB). It returns the gap, or -1 (c as it
// was) when the points don't fit.
func (u *V92Up) pfCpd(c *V92Cpd, drn int) int {
	var pts [V92LcMax]int16
	M := v92Modulus(drn)
	lc := v92Points(M, u.pfSumB())
	gap := u.pfGap[drn]
	if lc > V92LcMax || gap == 0 || !u.pfPoints(gap, lc, pts[:]) {
		return -1
	}
	*c = V92Cpd{Ack: c.Ack, Drn: drn, NCon: 1, G: u.pfG, Trellis: u.trellisCode()}
	for j := range c.M {
		c.M[j] = M
	}
	// z1 and p2 unused, 4 taps (other modems' sections are of a
	// multiple of 4 taps, and none fails)
	c.Len = [4]int{4, v92PfB, v92PfW, 4}
	u.fitSections(c)
	copy(c.Coef[1][:], u.pfP1[:])
	copy(c.Coef[2][:], u.pfZ2[:])
	c.Lc[0] = lc
	for j := 0; j < lc; j++ {
		c.Pts[0][j] = int32(pts[j])
	}
	return gap
}

// pfQuant quantizes the prefilter and the precoder as CPd says them: G
// (4 G in Q0.16), z2 (Q0.15), p1 (Q1.14); pfW, pfB and pfCd as they come
// out of them. It returns false when G does not fit.
func (u *V92Up) pfQuant() bool {
	mx := 0.0
	for _, x := range u.pfW {
		mx = max(mx, math.Abs(x))
	}
	g4 := math.Ceil(4 * mx * 65536 * 1.0001)
	if g4 < 1 || g4 > 65535 {
		return false
	}
	u.pfG = g4 / (4 * 65536)
	for i := range u.pfW {
		q := min(max(math.RoundToEven(u.pfW[i]/u.pfG*32768), -32768), 32767)
		u.pfZ2[i] = int16(q)
		u.pfW[i] = u.pfG * q / 32768
	}
	// the response with them, and the precoder for it
	kd := u.pfD + v92ChPre
	var c [v92Ch + v92PfW]float64
	for k := 0; k < v92Ch+v92PfW-1; k++ {
		for i := 0; i < v92PfW; i++ {
			if k-i >= 0 && k-i < v92Ch {
				c[k] += u.ch[k-i] * u.pfW[i]
			}
		}
	}
	u.pfCd = c[kd]
	for j := range u.pfB {
		q := min(max(math.RoundToEven(-c[kd+1+j]/u.pfCd*16384), -32768), 32767)
		u.pfP1[j] = int16(q)
		u.pfB[j] = -q / 16384
	}
	return true
}

// pfDesign makes the design with the prefilter. It returns false if
// there is none (the receiver's feed forward taps then).
//
//   - fix: a fixed rate (test), 0 none.
func (u *V92Up) pfDesign(fix int) bool {
	u.pf = false
	if !u.pfOk || u.Ia.Lmax < v92PfW || u.Ia.Ltot < 8+v92PfB+v92PfW {
		return false
	}
	for i := range u.pfLev {
		u.pfLev[i] = V90UcodeLinear(u.law, i)
	}
	// (ascending)
	for i := 1; i < 128; i++ {
		for j := i; j > 0 && u.pfLev[j] < u.pfLev[j-1]; j-- {
			u.pfLev[j], u.pfLev[j-1] = u.pfLev[j-1], u.pfLev[j]
		}
	}
	e2, q2, ok := u.chFit()
	if !ok {
		return false
	}
	hh := 0.0
	for _, x := range u.ch {
		hh += x * x
	}
	// the noise beyond G.711's, and the channel estimate's own error
	u.pfNoise = math.Sqrt(max(e2-q2, 0) + q2*v92Ch/(v92PfFit-v92Ch))
	resid, ok := u.pfFilter(1e-3+u.pfNoise*u.pfNoise/hh, -1)
	if !ok || !u.pfQuant() {
		return false
	}
	u.logf("channel: SNR %.1f dB (G.711's alone %.1f dB, noise %.1f rms, our echo %.0f rms); prefilter delay %d, interference %.1f dB, sum |b| %.2f, G %.6f",
		10*math.Log10(hh/e2), 10*math.Log10(hh/q2), u.pfNoise, u.PfEcho, u.pfD,
		10*math.Log10(resid), u.pfSumB(), u.pfG)
	drn := V92DrnMax
	if fix != 0 {
		drn = 19
	}
	for ; drn >= 1; drn-- {
		if !u.rateOK(drn) || (fix != 0 && drn != fix) {
			continue
		}
		if u.pfRate(drn) {
			break
		}
	}
	if drn < 1 || u.pfCpd(&u.Cpd, drn) < 0 {
		return false
	}
	u.pf = true
	u.marginUsed = 1e3
	if u.pfMseg[drn] > 0 {
		u.marginUsed = 1 / u.pfMseg[drn]
	}
	c := &u.Cpd
	u.logf("CPd: %d bit/s, M %d, %d points (gap %d, to %d), G %.6f, prefilter of %d taps, precoder of %d, %d state trellis",
		(drn+17)*8000/6, c.M[0], 2*c.Lc[0], u.pfGap[drn], c.Pts[0][c.Lc[0]-1], c.G, v92PfW, v92PfB, 16<<c.Trellis)
	return true
}

// fpeDesign makes the CPd of a fast parameter exchange (cpdFpe): the
// precoder stays, the rate comes from the data mode's error.
//
//   - drn: the rate asked for (a test), 0 none.
//   - up: the step up below; the CPd as it is when that rate's points
//     don't fit.
func (u *V92Up) fpeDesign(drn int, up bool) {
	asIs := func(why string) {
		u.cpdFpe = u.Cpd
		u.cpdFpe.Ack = 0
		u.logf("FPE CPd: as it is (%d bit/s%s)", (u.Cpd.Drn+17)*8000/6, why)
	}
	if u.pf {
		u.fpeDesignPf(drn)
		return
	}
	// (the signal has unit power, as in the training's fit)
	e2, sb := u.dmse, 0.0
	if u.bFrozen {
		for j := 0; j < u.Cpd.Len[1]; j++ {
			sb += math.Abs(float64(u.Cpd.Coef[1][j])) / 16384
		}
	}
	d, M, lc := 19, 8, 0
	msa := 0.0
	for ; d >= 1; d-- {
		if !u.rateOK(d) {
			continue
		}
		M = v92Modulus(d)
		msa = v92MeanSquare(M, u.bFrozen)
		if lc = v92Points(M, sb); lc > V92LcMax {
			continue
		}
		if drn != 0 && d == drn || drn == 0 && msa*e2*u.marginUsed <= 1 {
			break
		}
	}
	if d < 1 && up {
		asIs(": the next rate's points don't fit")
		return
	}
	if d < 1 {
		d, M, msa, lc = 1, 8, 37, 16
	}
	// Up a step at most, and only with the margin a renegotiation up
	// wants (2.5 times the one the rate was chosen with): the data
	// mode's error at this rate makes the next ones look better than
	// they are. Not up: the CPd as it is.
	if drn == 0 && d > u.Cpd.Drn {
		q := 256 * u.Cpd.G * u.Cpd.G / (u.dmse + 1e-9)
		next := u.Cpd.Drn + 1
		if q >= u.marginUsed*2.5 && next <= 19 && u.rateOK(next) {
			u.fpeDesign(next, true)
			return
		}
		u.cpdFpe = u.Cpd
		u.cpdFpe.Ack = 0
		u.logf("FPE CPd: as it is (%d bit/s; margin %.1f against %.1f)", (u.Cpd.Drn+17)*8000/6, q, u.marginUsed)
		return
	}
	c := &u.cpdFpe
	*c = u.Cpd
	c.Drn = d
	for j := range c.M {
		c.M[j] = M
	}
	c.Lc[0] = lc
	for j := 0; j < lc; j++ {
		c.Pts[0][j] = int32((2*j + 1) * 16)
	}
	c.G = 1 / (16 * math.Sqrt(msa))
	c.Ack = 0
	u.logf("FPE CPd: %d bit/s, M %d, %d points (data mse %.5f)", (d+17)*8000/6, M, 2*lc, e2)
}

// fpeDesignPf makes the CPd of a fast parameter exchange with the
// prefilter: the design for the slip at the rate we have, or the next
// rate up if the design has it.
//
//   - drn: the rate asked for (a test), 0 none.
func (u *V92Up) fpeDesignPf(drn int) {
	if u.fpeSlip {
		// its prefilter and precoder at the rate and points we have
		c := &u.cpdFpe
		*c = u.Cpd
		copy(c.Coef[1][:], u.pfP1[:])
		copy(c.Coef[2][:], u.pfZ2[:])
		c.G = u.pfG
		c.Ack = 0
		u.logf("FPE CPd: %d bit/s, the prefilter for the slip", (u.Cpd.Drn+17)*8000/6)
		return
	}
	// the prefilter and precoder stay: the next rate up, if the design
	// has it (or the one asked for)
	d, top := drn, 19
	if drn == 0 {
		d, top = u.Cpd.Drn+1, V92DrnMax
	}
	if d > top || !u.rateOK(d) || !u.pfRate(d) {
		d = u.Cpd.Drn
	}
	// The analogue modem sends SUVu', E2u and FB1u on the new points
	// already, with the old moduli: not down, then (a renegotiation).
	if d < u.Cpd.Drn {
		u.logf("FPE: with the prefilter not down: at %d bit/s", (u.Cpd.Drn+17)*8000/6)
		d = u.Cpd.Drn
	}
	u.cpdFpe = u.Cpd
	u.cpdFpe.Ack = 0
	if d == u.Cpd.Drn {
		u.logf("FPE CPd: as it is (%d bit/s)", (d+17)*8000/6)
		return
	}
	gap := u.pfCpd(&u.cpdFpe, d)
	if gap < 0 {
		u.logf("FPE CPd: as it is (%d bit/s: the points don't fit)", (d+17)*8000/6)
		return
	}
	u.logf("FPE CPd: %d bit/s, M %d, %d points (gap %d)", (d+17)*8000/6, u.cpdFpe.M[0], 2*u.cpdFpe.Lc[0], gap)
}
