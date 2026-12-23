// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"math"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The data mode receiver of V.92's PCM upstream (8.7/V.92): the
// decisions, the trellis decoder, the modulus decoder, and the fast
// parameter exchange's sequences in the data mode modulation (9.9/V.92).

// v92Big is a number of the modulus decoder: up to 12 * 8 bits, least
// significant word first.
type v92Big [4]uint32

// mulAdd sets z to z * m + a, modulo 2^128.
func (z *v92Big) mulAdd(m, a uint32) {
	c := uint64(a)
	for i := range z {
		c += uint64(z[i]) * uint64(m)
		z[i] = uint32(c)
		c >>= 32
	}
}

// rsub sets z to a - z, modulo 2^128.
func (z *v92Big) rsub(a *v92Big) {
	var br int64
	for i := range z {
		d := int64(a[i]) - int64(z[i]) - br
		br = 0
		if d < 0 {
			br = 1
		}
		z[i] = uint32(d)
	}
}

// cmp returns -1, 0 or 1 as z is less than, equal to or more than a.
func (z *v92Big) cmp(a *v92Big) int {
	for i := 3; i >= 0; i-- {
		if z[i] != a[i] {
			if z[i] < a[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// bit returns bit k of z, 0 the least significant.
func (z *v92Big) bit(k int) int { return int(z[k>>5]>>(k&31)) & 1 }

// v92SubsetPts finds the nearest point of each 2D subset to (u, v), in
// grid units (the odd coordinates 2 eta + 1, up to lim).
func v92SubsetPts(u, v float32, lim int, dist *[8]float32, pt *[8]int32) {
	if SubsetNearestGrid(u, v, lim, dist, pt) {
		return
	}
	clamp := func(a int) int { return min(max(a, -lim), lim) }
	x0 := clamp(2*int(math.Floor(float64(u/2))) + 1)
	y0 := clamp(2*int(math.Floor(float64(v/2))) + 1)
	for i := range 8 {
		dist[i] = 1e30
		pt[i] = 0
	}
	for dx := -6; dx <= 6; dx += 2 {
		for dy := -6; dy <= 6; dy += 2 {
			x, y := x0+dx, y0+dy
			if x < -lim || x > lim || y < -lim || y > lim {
				continue
			}
			l := SubsetLabel(x, y)
			fx, fy := u-float32(x), v-float32(y)
			if dd := fx*fx + fy*fy; dd < dist[l] {
				dist[l] = dd
				pt[l] = pack(x, y)
			}
		}
	}
}

// decidedPair passes the two points of a 2D pair to decided, odd grid
// coordinates back to indices.
func (u *V92Up) decidedPair(p int32) {
	x, y := unpack(p)
	u.decided((x - 1) / 2)
	u.decided((y - 1) / 2)
}

// trellisFrame runs a trellis frame (tu) through the Viterbi decoder of
// the 16, 32 or 64 state code (6.4.4/V.92: V.34's, with the 4D symbol
// of two pairs of symbols); the decided symbols come after its delay.
func (u *V92Up) trellisFrame() {
	var da, db [8]float32
	var ca, cb [8]int32
	lim := 2*u.Cpd.Lc[0] - 1
	v92SubsetPts(u.tu[0], u.tu[1], lim, &da, &ca)
	v92SubsetPts(u.tu[2], u.tu[3], lim, &db, &cb)
	out, ok := u.vit.Step(16<<u.Cpd.Trellis, 0, &da, &ca, &db, &cb)
	if !ok {
		return
	}
	u.decidedPair(out[0])
	u.decidedPair(out[1])
}

// clampEta returns eta within the points of a constellation of lc
// positive points: -lc to lc - 1.
func clampEta(eta, lc int) int { return min(max(eta, -lc), lc-1) }

// dataSymbol takes a data mode symbol, y the equalizer's output: the
// nearest point in grid units (the equalizer's error, dmse, dmseG), a
// fast parameter exchange's CPd taken up (at B1u, or early once the
// analogue modem is on its points), the checks of the slip and of the
// margin that ask for a fast parameter exchange or a renegotiation, the
// precoder's output rebuilt (prefilter), then the decision: at once, or
// by trellis frames of 4 symbols through the Viterbi decoder.
func (u *V92Up) dataSymbol(y float32) {
	if u.fpeRx == 4 && u.dsn == u.fpeB1 {
		u.fpeB1Start(&y)
	}
	u.dsn++
	i, lc := u.sym%12, u.Cpd.Lc[0]
	g16 := 16 * u.Cpd.G
	// in grid units: a point is (2 eta + 1) * 16 * G, or with the
	// prefilter the G.711 levels, at 2 eta + 1 and linear between
	var g float32
	if u.PfOn {
		g = u.pfGrid(&u.Cpd, y)
	} else {
		g = float32(float64(y) / g16)
	}
	var pqC float32
	// The ESS modem's precoder takes its feedback to the grid unit
	// below: we receive w - (ceil(fb) - fb), a fraction of a unit in
	// from its point. Its rebuilt outputs give fb; the first 48
	// symbols' grid mse with and without tell.
	if !u.PfOn && u.bFrozen {
		fb := 0.0
		for k := 0; k < u.Cpd.Len[1] && k < V92PMax; k++ {
			fb += float64(u.Cpd.Coef[1][k]) * u.pqX[(u.dsn-1-k)&(V92PMax-1)]
		}
		fb /= 16384
		// its sum is not quite ours: near a unit, either side, the
		// one nearer a point
		c, c2 := math.Ceil(fb-0.15), math.Ceil(fb+0.15)
		ur, ur2 := g+float32(c-fb), g+float32(c2-fb)
		floor2 := func(v float32) int { return int(math.Floor(float64(v / 2))) }
		eq := clampEta(floor2(ur), lc)
		eq2 := clampEta(floor2(ur2), lc)
		ed := clampEta(floor2(g), lc)
		if c2 != c && abs32(ur2-float32(2*eq2+1)) < abs32(ur-float32(2*eq+1)) {
			c, ur, eq = c2, ur2, eq2
		}
		u.pqX[u.dsn&(V92PMax-1)] = float64(2*eq+1) - c
		if u.dsn <= 48 {
			a, b := ur-float32(2*eq+1), g-float32(2*ed+1)
			u.pqEq += a * a
			u.pqEd += b * b
		}
		if u.dsn == 48 && u.pqEq*3 < u.pqEd*2 {
			u.pqOn = true
			u.logf("the analogue modem's precoder on the grid unit below (grid mse %.3f, %.3f without)",
				u.pqEq/48, u.pqEd/48)
		}
		if u.pqOn {
			g = ur
			pqC = float32(c - fb)
		}
	}
	// The ESS modem's negative points are a step further out than its
	// positive ones' mirror: the first 24 symbols' negative ones tell.
	if !u.PfOn && !u.pqOn {
		if u.dsn <= 24 && g < -0.5 {
			fo := (g-1)/2 - float32(math.Floor(float64((g-1)/2+0.5)))
			fe := g/2 - float32(math.Floor(float64(g/2+0.5)))
			u.nsOdd += fo * fo
			u.nsEven += fe * fe
			u.nsN++
		}
		if u.dsn == 24 && u.nsN >= 6 && u.nsEven*4 < u.nsOdd {
			u.negStep = 1
			u.logf("the analogue modem's negative points a step out (grid mse %.3f on them, %.3f a step in)",
				u.nsOdd/float32(u.nsN), u.nsEven/float32(u.nsN))
		}
		if u.negStep != 0 && g < 0 {
			g++
		}
	}
	// the nearest point (for the equalizer, and without trellis
	// decoding the decision)
	eta := clampEta(int(math.Floor(float64(g/2))), lc)
	var t float32
	if u.PfOn {
		t = u.pfPoint(&u.Cpd, eta)
	} else {
		t = float32(float64(float32(2*eta+1-u.negStep*b2i(eta < 0))-pqC) * g16)
	}
	err := t - y
	eg := g - float32(2*eta+1)
	u.dmse += 0.005 * (float64(err*err) - u.dmse)
	u.dmseG += 0.005 * (float64(eg*eg) - u.dmseG)
	// with the prefilter: has the analogue modem taken up our new CPd?
	// (the grid mse on it, against the old one's)
	if u.PfOn && u.fpeRx == 3 && u.cpdSent != 0 && !u.fpeEarly {
		un := u.pfGrid(&u.cpdFpe, y)
		en := clampEta(int(math.Floor(float64(un/2))), u.cpdFpe.Lc[0])
		un -= float32(2*en + 1)
		u.fpeEo += 0.05 * (float64(eg*eg) - u.fpeEo)
		u.fpeEn += 0.05 * (float64(un*un) - u.fpeEn)
		if u.fpeEn < 0.05 && u.fpeEo > 4*u.fpeEn {
			u.logf("FPE: the analogue modem on the new CPd at symbol %d (grid mse %.3f, %.3f on the old)",
				u.sym, u.fpeEn, u.fpeEo)
			// its points, that is: the frames keep the old moduli
			// until B1u
			u.fpeEarly = true
			u.cpdOld = u.Cpd
			u.Cpd = u.cpdFpe
			u.fpeSw = true
			u.fpeB1 = math.MaxInt
		}
	}
	// decisions near the middle between two points
	if abs32(eg) > 0.6 {
		u.dfar++
	}
	u.slipCheck(eg)
	u.marginCheck()
	// faster than in training: the analogue modem's signal wanders a
	// little
	u.adapt(u.sym, err, 0.002)
	if u.PfOn {
		// the precoder's output, from the decision
		xh := float64(t)
		lim := 4.0 * float64(u.Cpd.Pts[0][u.Cpd.Lc[0]-1])
		for k := 0; k < v92PfB && u.sym-1-k >= u.pfS0; k++ {
			xh -= u.pfRb[k] * u.pfXr[(u.sym-1-k)&(v92PfXR-1)]
		}
		u.pfXr[u.sym&(v92PfXR-1)] = min(max(xh, -lim), lim)
		u.pfSlipSample()
	}
	// with precoding, the transmitter has taken the data symbols' own
	// interference away: only that of those before B1u is left
	if u.bFrozen {
		u.push(0)
	} else {
		u.push(t)
	}
	if !u.trellisOn {
		u.decided(eta)
		return
	}
	u.tu[i%4] = g
	if i%4 == 3 {
		u.trellisFrame()
	}
}

// abs32 returns |x|.
func abs32(x float32) float32 { return float32(math.Abs(float64(x))) }

// fpeB1Start takes up a fast parameter exchange's B1u on the new CPd:
// the analogue modem's scrambler, encoders and precoder start from zero
// (8.7.1/V.92).
//
//   - y: the symbol's equalizer output; the old precoder's outputs are
//     taken out of it.
func (u *V92Up) fpeB1Start(y *float32) {
	if !u.fpeEarly {
		u.cpdOld = u.Cpd
		u.Cpd = u.cpdFpe
		u.fpeSw = true
	}
	// the paths through the old code to their end, the new from state 0
	if u.trellisOn {
		for _, p := range u.vit.Flush() {
			u.decidedPair(p[0])
			u.decidedPair(p[1])
		}
		u.vit.Init(0)
	}
	// With precoding: its outputs before go on through the line, no
	// longer cancelled by its precoder; those rebuilt into the
	// feedback, and out of this symbol's output.
	if !u.PfOn && u.bFrozen && !u.pqOn && u.pqXok {
		for q := 0; q < v92EqB; q++ {
			var x float32
			if u.fpeB1-1-q >= u.pqXs0 {
				x = float32(u.pqXr[(u.fpeB1-1-q)&(V92PMax-1)])
			}
			*y -= float32(u.b[q]) * (x - u.dh[q])
			u.dh[q] = x
		}
	}
	u.pqXs0 = u.fpeB1
	u.pqXok = true
	u.logf("FPE: B1u at symbol %d", u.sym)
}

// slipCheck asks for a fast parameter exchange for the analogue modem's
// timing slip (with the prefilter): the residual's fit has the slip,
// and the grid mse is up by 0.02 on what it was 3 s into the design.
//
//   - eg: the symbol's error in grid units.
func (u *V92Up) slipCheck(eg float32) {
	if !u.PfOn {
		return
	}
	u.slGm += (float64(eg*eg) - u.slGm) / 8000
	if u.slipOk && !u.fpeNone && u.Connected && !u.rn && !u.fpeReq && !u.pfNew &&
		u.slBase > 0 && u.slGm > u.slBase+0.02 && u.slN%400 == 0 {
		if g, t, x, ok := u.pfSlipFit(); ok && math.Abs(t) >= v92SlipMin && x >= 0.1 {
			u.logf("slip %+.5f (gain %+.4f, %.0f %% of the residual), grid mse %.4f against %.4f: fast parameter exchange",
				t, g, 100*x, u.slGm, u.slBase)
			u.fpeSlip, u.fpeReq = true, true
		}
	}
}

// marginCheck compares the margin with the one our rate was chosen
// with: half of it for 0.5 s, renegotiate down; 2.5 times for 10 s (and
// a minute since the last), up (9.8/V.92).
func (u *V92Up) marginCheck() {
	if !u.Connected || u.rn || u.dframes <= 48 {
		return
	}
	var q float64
	if u.PfOn {
		q = 1 / (u.dmseG + 1e-9)
	} else {
		q = 256 * u.Cpd.G * u.Cpd.G / (u.dmse + 1e-9)
	}
	// With the prefilter the grid mse creeps up: down only when that
	// reaches the decisions (rms 0.3 of the half distance).
	lo := u.marginUsed / 2
	if u.PfOn && lo > 1/0.09 {
		lo = 1 / 0.09
	}
	u.rnLow = count(q < lo, u.rnLow)
	u.rnHigh = count(q > u.marginUsed*2.5, u.rnHigh)
	if u.rnLow < 4000 && (u.rnHigh < 80000 || u.n-u.rnLast < 8000*60 || u.Cpd.Drn >= V92DrnMax) {
		return
	}
	what := "fast parameter exchange up"
	if u.rnLow != 0 {
		what = "renegotiate down"
	}
	u.logf("margin %.1f against %.1f: %s", q, u.marginUsed, what)
	// down: the line changed, train anew; up: the same line with less
	// noise, the rate alone
	switch {
	case u.rnLow != 0 || u.fpeNone:
		u.RnReq = true
	case !u.PfOn || u.pfRate(u.Cpd.Drn+1):
		u.fpeReq = true
	}
	// and down, below this rate from now on
	u.drnCap = 0
	if u.rnLow != 0 {
		u.drnCap = u.Cpd.Drn - 1
	}
	u.rnLow, u.rnHigh = 0, 0
}

// decided takes a decided symbol eta of data frame interval vi: its
// class, and at the end of a data frame the modulus decoder, the
// descrambler, and the frame's bits for the fast parameter exchange's
// sequences, B1u or the link.
func (u *V92Up) decided(eta int) {
	idx := u.ddn
	u.ddn++
	if u.fpeSw && idx >= u.fpeB1 {
		u.fpeSw = false
	}
	// a fast parameter exchange's B1u: the analogue modem's scrambler
	// and differential encoder from zero (8.7.1/V.92)
	if u.fpeRx >= 4 && idx == u.fpeB1 {
		u.dscr = 0
		u.dprev = 0
	}
	// until B1u of a fast parameter exchange: the CPd before it
	c := &u.Cpd
	if u.fpeSw {
		c = &u.cpdOld
	}
	i := u.vi
	M := c.M[i]
	// With precoding: the analogue modem's precoder output for it, the
	// point plus its feedback (6.4.2/V.92), from the decoded points,
	// for a fast parameter exchange's B1u. Past twice the outermost
	// point, none (the rebuilt recursion runs away).
	if !u.PfOn && u.bFrozen && !u.pqOn && u.pqXok {
		x := float64(2*eta+1-u.negStep*b2i(eta < 0)) * 16.0 * c.G
		for k := 0; k < c.Len[1] && k < V92PMax && idx-1-k >= u.pqXs0; k++ {
			x += float64(c.Coef[1][k]) / 16384.0 * u.pqXr[(idx-1-k)&(V92PMax-1)]
		}
		u.pqXr[idx&(V92PMax-1)] = x
		if !(math.Abs(x) <= 2*float64(2*c.Lc[0]+1)*16.0*c.G) {
			u.pqXok = false
			u.logf("the precoder's output rebuilt runs away at symbol %d", idx)
		}
	}
	u.vi = (u.vi + 1) % 12
	// the class: eta = K + zM, and on the 4th symbol of a trellis frame
	// 2K + 2zM + parity
	var K int
	if i%4 == 3 {
		K = ((eta - (eta & 1)) / 2) % M
	} else {
		K = eta % M
	}
	if K < 0 {
		K += M
	}
	u.dk[i] = K
	if i != 11 {
		return
	}
	// RM and RM' carry no bits
	if u.fpeFrame(c) {
		return
	}
	var R, Mt, R2 v92Big
	nb := 2 * (c.Drn + 17)
	var bits [80]byte
	Mt[0] = 1
	for j := 11; j >= 0; j-- {
		R.mulAdd(uint32(c.M[j]), uint32(u.dk[j]))
	}
	for j := range 12 {
		Mt.mulAdd(uint32(c.M[j]), 0)
	}
	// Mt - 1
	R2[0] = 1
	R2.rsub(&Mt)
	if u.dprev != 0 {
		R.rsub(&R2)
	}
	// R > (Mt - 1) / 2, as 2R > Mt - 1
	tt := R
	tt.mulAdd(2, 0)
	sgn := b2i(tt.cmp(&R2) > 0)
	u.dprev ^= sgn
	for j := 0; j < nb; j++ {
		bits[j] = byte(dsp.Descramble(&u.dscr, dsp.ScrGPA, R.bit(j)))
	}
	b := bits[:nb]
	switch u.fpeRx {
	case 3:
		u.fpeSeqFrame(b, idx)
		return
	case 4:
		// FB1u: ones, at the old parameters
		z := zeros(b)
		u.derrs += z
		u.b1z[u.fpeFb] = z
		if u.fpeFb++; u.fpeFb == 48 {
			u.logf("FPE: FB1u, %d zeros in %d bits; by frame:%s", u.derrs, 48*nb, b1zString(&u.b1z))
			u.fpeRx = 5
			u.dframes, u.derrs = 0, 0
			u.rnRxd = true
		}
		return
	}
	u.dframes++
	if u.dframes <= 48 {
		// B1u: ones
		z := zeros(b)
		u.derrs += z
		u.b1z[u.dframes-1] = z
		if u.dframes == 48 {
			u.logf("B1u: %d zeros in %d bits, mse %.4f; by frame:%s", u.derrs, 48*nb, u.dmse, b1zString(&u.b1z))
			// from frame 4 on: after a renegotiation the other
			// modem's precoder starts from the data before it
			z4 := u.b1z[0] + u.b1z[1] + u.b1z[2] + u.b1z[3]
			u.b1Bad = (u.derrs-z4)*20 > 44*nb
			if u.fpeRx == 5 {
				u.fpeRx = 0
			}
		}
	} else if u.PutBits != nil {
		u.PutBits(b)
	}
	if u.dframes&1023 == 0 {
		// the feed forward taps' centre of gravity: the analogue
		// modem's symbol timing against ours
		c, w := 0.0, 0.0
		for j := range u.f {
			c += float64(j) * u.f[j] * u.f[j]
			w += u.f[j] * u.f[j]
		}
		u.logf("data frame %d, mse %.4f, %d uncertain, taps at %.3f", u.dframes, u.dmse, u.dfar, c/w)
		u.dfar = 0
	}
}

// zeros returns the zero bits of b.
func zeros(b []byte) int {
	z := 0
	for _, x := range b {
		if x == 0 {
			z++
		}
	}
	return z
}

// b1zString returns the zeros of the 48 frames of B1u, for the log.
func b1zString(z *[48]int) string {
	var s strings.Builder
	for _, v := range z {
		fmt.Fprintf(&s, " %d", v)
	}
	return s.String()
}

// fpeSeqFrame takes a frame of a fast parameter exchange's SUVu, CPu
// and SUVu' (in the data mode modulation); a frame of zeros after them
// is E2u: 48 frames of FB1u, then B1u.
//
//   - b: the frame's bits.
//   - idx: the decision of the frame's last symbol.
func (u *V92Up) fpeSeqFrame(b []byte, idx int) {
	for _, x := range b {
		u.frameBits(int(x))
	}
	if zeros(b) != len(b) || !u.gotAck || u.loseE2u {
		return
	}
	u.fpeRx = 4
	u.fpeFb = 0
	u.derrs = 0
	u.fpeB1 = idx + 1 + 48*12
	// with the prefilter: the analogue modem's transmitter anew there
	if u.PfOn {
		u.pfRst = u.sym - (u.dsn - 1 - u.fpeB1)
		u.pfNewAt = u.pfRst
	}
	u.logf("FPE: E2u")
}

// fpeFrame looks for RM and RM' in data mode (Tables 25 and 26/V.92:
// the largest and the smallest class, in pairs), and the SUVu after
// them. It returns true for a frame that carries no bits.
//
//   - c: the CPd of the frame.
func (u *V92Up) fpeFrame(c *V92Cpd) bool {
	pat := [11]bool{true, true, false, false, true, true, false, false, true, true, false}
	rm, rmp, near := 0, 0, 0
	// 9 of the 11 classes: the largest and the smallest are next to each
	// other, a decision error turns one into the other
	for j := range 11 {
		M := c.M[j]
		t, tp := 0, M-1
		if pat[j] {
			t, tp = M-1, 0
		}
		if u.dk[j] == t {
			rm++
		}
		if u.dk[j] == tp {
			rmp++
		}
		if (u.dk[j]-t+M+1)%M <= 2 {
			near++
		}
	}
	// with the prefilter: RM's line signal is a large one of period 4,
	// and the analogue modem's timing slip takes its points a whole one
	// off, the same way in every frame: all 11 within one of RM's
	// classes
	isRM := rm >= 9 || (u.PfOn && near == 11)
	isRMp := rmp >= 9
	switch u.fpeRx {
	case 0:
		if u.rx != v92rData || u.dframes <= 48 {
			return false
		}
		u.fpeRm = count(isRM, u.fpeRm)
		if u.fpeRm >= 2 {
			u.logf("RM at symbol %d", u.sym)
			// SUVu follows 384T of RM and 24T of RM' (9.9.2.2.2/V.92),
			// and the analogue modem starts its transmitter anew for
			// it
			u.fpeSuv = u.ddn - 24 + 408
			if u.PfOn {
				u.pfRst = u.sym - (u.dsn - 1 - u.fpeSuv)
			}
			u.fpeRx = 1
			u.fpe = true
			if !u.rn {
				u.rn = true
				u.rnAt = u.n
			}
		}
		return isRM
	case 1:
		// with the prefilter RM' is lost in the long precoder's
		// change: by the time
		if u.PfOn {
			if u.ddn-12 < u.fpeSuv {
				return true
			}
		} else {
			if isRMp {
				u.logf("RM' at symbol %d", u.sym)
				u.fpeRx = 2
			}
			return true
		}
	case 2:
		if isRMp {
			return true
		}
	default:
		return false
	}
	// SUVu: the analogue modem's scrambler and differential encoder
	// start from zero
	u.logf("FPE: SUVu from symbol %d", u.sym)
	u.fpeRx = 3
	u.fpeEo, u.fpeEn = 0, 0
	u.fpeEarly = false
	u.dscr = 0
	u.dprev = 0
	u.syn.Init(SyncCP92, SyncFrameMax)
	u.gotSuvu, u.gotCpu, u.gotAck, u.gotE2u = false, false, false, false
	u.frameZero = 0
	return false
}
