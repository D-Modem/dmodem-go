// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The PCM receiver of the K56flex analogue modem. A port of
// dsp/k56flex_rx.cpp.
//
// The receiver takes the training of the digital modem (the codes of
// K56Train, as their voltages through the codec of the network and our
// line), then its data frames (K56Dec). R repeats + + - - (2000 Hz): the
// line has x(n) close to x(n - 4) and to -x(n - 2). Its reversal, 24
// symbols before TRN1A, is where for 4 samples x(n) is -x(n - 4), and it
// gives the grid of the symbols. From there the training up to Js is
// known code for code, so the equaliser (T/2, as that of the V.90
// analogue modem) is solved on TRN1A and follows TRN1A, TRN1B and TRN1C.
// The bits of Js come from the signs. After the silence come the second
// R, TRN2A, MARK and TRN2B on the decisions; the MP and MP' frames from
// the magnitudes of TRN2B (2 bits a symbol); and the data from 12
// symbols after the last MP'.

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

const (
	k56rRMinRun  = 64
	k56rRMinRMS  = 30.0
	k56rKTrn1A   = 24 // symbols from the 265th of R: TRN1A, ...
	k56rKTrn1B   = k56rKTrn1A + 16368
	k56rKTrn1C   = k56rKTrn1B + 8448
	k56rKJs      = k56rKTrn1C + 8448
	k56rRbSkip   = 240 // symbols of TRN1B left out of its means (the equaliser settles)
	k56rKSil2    = k56rKJs + 128
	k56rSil2Min  = 12288 // the least length of the silence after Js
	k56rRefineN  = 96
	k56rRefineD  = 20
	k56rNoTrn2B  = 0x3fffffff // TRN2B not known yet (a renegotiation)
	k56rStageR   = 0          // until R and its reversal
	k56rStageTrn = 1          // R-bar, TRN1A: the solution of the equaliser
	k56rStageRun = 2          // the symbols decided
)

// k56Mag3Codes are the 6 magnitudes of TRN1B, for its means.
var k56Mag3Codes = [6]byte{0x40, 0x41, 0x4b, 0x4c, 0x50, 0x51}

// K56Rx is the PCM receiver of the analogue modem.
type K56Rx struct {
	pcmEq
	pcmLine
	Logf  func(format string, args ...any)
	law   g711.Law
	lin   [128]int16 // code magnitude -> linear value
	stage int

	// R (+ + - -, 2000 Hz): its sums over 16 samples at lag 4
	rev   reversalSums
	rRun  int
	rDip  bool
	dip   float64
	dipAt int

	// symbol k (0: the first reversed symbol of R, its 265th) is at
	// sample b + 2 k
	k       int
	refined bool
	// the training of the digital modem as it sends it, from the 265th
	// symbol of R to Js; the first values of TRN1A (refine)
	ref  K56Train
	trn0 [k56rRefineN]float32
	// Level is that of TRN1A: lin[0x4f].
	Level  float32
	errSum float64
	errN   int
	// MSE is the error of the equaliser of late, to the power of
	// Level.
	MSE  float32
	ls2N int

	// TRN1B: the mean of each of its 6 magnitudes at each symbol of the
	// cycle of 24 (from the start of TRN1B), with the equaliser held;
	// then (rbsDetect) the pad and the robbed bits that fit them best,
	// the octet of our J, the gain of the equaliser taken out, and what
	// each code comes to at each symbol (rv), either sign
	rbSum    [24][6]float64
	rbN      [24][6]int
	det      bool
	Pad      int // 0, 1 (3 dB) or 2 (6 dB)
	rbA, rbB [24]int
	Robbed   byte // bit k: symbol k in 6 robbed
	JRbs     byte // Pad << 6 | Robbed
	gain     float32
	rv       [2][24][128]float32 // [negative][symbol][magnitude]
	kSil2    int
	kR2      int // where the segments start (symbols); -1 not yet known
	kTrn2A   int
	kTrn2B   int
	kMP      int
	kData    int
	r2       K56Train // the codes of the second R
	dscr     uint32   // the descrambler
	jsSR     uint16
	jsN      int
	Js       uint16 // the 16 bits of J, the first the lowest
	ones     int    // the descrambled ones of TRN2A in a row
	zeros    int    // then zeros (MARK)
	mpw      [88]byte
	mpBits   int
	mpLast   int // the first symbol of the last MP frame
	MP       MP

	// the data mode: the decoder, the codes of its frame, the frames
	// decoded (the first 6 B1's), the bits for the caller; the power
	// of the signal and the error of the decisions of late
	dec    K56Dec
	decOn  bool
	mags   [128]byte // the magnitudes of the rate, rising
	nmags  int
	code   [8]byte
	fpos   int
	frames int
	q      [v90rxQ]byte
	qh, qn int
	// DPow and DeMSE are the power of the signal and the error of the
	// decisions in the data mode, of late.
	DPow, DeMSE float32
	gap         pcmGap // the gaps of silence of the data mode (a lost packet)
	dy          [16]float32
	r2c         [16]byte
	// Lim is the error each rate allows (as MOD_rate_det of SM56: 0
	// none).
	Lim [K56NRates]float64

	// events (cleared by the caller)
	EvR, EvTrained, EvJs, EvR2, EvTrn2A bool
	EvMP, EvMPAck, EvData               bool
	// Bad tells that the rate of the MP is not one we decode.
	Bad bool
	// EvRenegR is R in the data mode: a rate renegotiation (the
	// digital modem's, or its answer to our S); R2, TRN2A ... E
	// follow.
	EvRenegR bool
	Renegs   int
	// NoRbs leaves out the detection of the pad and the robbed bits.
	NoRbs bool
}

// logf sends a message to Logf.
func (r *K56Rx) logf(format string, args ...any) {
	if r.Logf != nil {
		r.Logf("k56rx: "+format, args...)
	}
}

// Init sets the receiver up for the line at rate (9600 or 8000 Hz) and
// the law.
func (r *K56Rx) Init(law g711.Law, rate int) {
	logf := r.Logf
	*r = K56Rx{Logf: logf, law: law}
	r.eqInit(r, v90rxTaps)
	for i := range r.lin {
		r.lin[i] = V90UcodeLinear(law, i)
	}
	r.Level = float32(r.lin[0x4f])
	r.ip.init(rate)
	r.rev = reversalSums{lag: 4, win: 16}
	r.gap = pcmGap{runN: 8, holdN: v90rxTaps/2 + 8}
	r.dip = 1
	r.kSil2 = k56rKSil2
	r.kR2, r.kTrn2A, r.kTrn2B, r.kMP, r.kData = -1, -1, -1, -1, -1
	r.mpLast = -1000
	var t K56Train
	t.Init(law)
	t.Segment(K56R2)
	for j := range r.r2c {
		r.r2c[j] = t.Next()
	}
}

// trainLevel returns the level of TRN1A (pcmEqHost).
func (r *K56Rx) trainLevel() float32 { return r.Level }

// timingLocked logs the clock's offset once it is fitted (pcmEqHost).
func (r *K56Rx) timingLocked(float64) { r.logf("timing %+.2f ppm", r.ppm()) }

// value returns the value of a code at our receiver, as the digital
// modem sends it.
func (r *K56Rx) value(code byte) float32 {
	v := float32(r.lin[code&0x7f])
	if code&0x80 != 0 {
		return v
	}
	return -v
}

// expect returns the value of a code at our receiver, as it comes after
// the pad and the robbed bits that TRN1B found (symbol kk).
func (r *K56Rx) expect(code byte, kk int) float32 {
	if !r.det {
		return r.value(code)
	}
	ng := 1
	if code&0x80 != 0 {
		ng = 0
	}
	v := r.rv[ng][(kk-k56rKTrn1B)%24][code&0x7f]
	if code&0x80 != 0 {
		return v
	}
	return -v
}

// rbsFit returns the error of the model (pp, a, b) at the symbol sym of
// the cycle against the means m, and the gain that fits it best.
func rbsFit(t *[3][3][4][6]float32, m *[24][6]float64, pp, a, b, sym int) (e, g float64) {
	mt, tt := 0.0, 0.0
	tv := &t[pp][a][b]
	for i := range 6 {
		mt += m[sym][i] * float64(tv[i])
		tt += float64(tv[i]) * float64(tv[i])
	}
	if tt > 0 {
		g = mt / tt
	}
	for i := range 6 {
		d := m[sym][i] - g*float64(tv[i])
		e += d * d
	}
	return e, g
}

// rbsAllowed tells whether SM56 has the model: no a = 1 without a pad,
// nor with b = 0.
func rbsAllowed(pp, a, b int) bool { return a == 2 || (pp > 0 && b > 0) }

// rbsDetect finds the pad and the robbed bits from the means of TRN1B,
// as MOD_Det_DL_RBS of SM56: at each symbol of the cycle the model
// (pad, a, b) whose 6 values fit the means best, each with its own gain;
// the pad that most symbols fit; then the model of each symbol with that
// pad. A symbol is robbed when its model is not (2, 2); symbol k of the
// cycle of 6 when one of its 4 in the 24 is.
func (r *K56Rx) rbsDetect() {
	var t [3][3][4][6]float32
	for pd := range 3 {
		for a := 1; a < 3; a++ {
			for bb := range 4 {
				for j := range 6 {
					t[pd][a][bb][j] = K56RbsValue(&r.lin, r.law, k56Mag3Codes[j], pd, a, bb, false)
				}
			}
		}
	}
	var m [24][6]float64
	for p := range 24 {
		for j := range 6 {
			if r.rbN[p][j] != 0 {
				m[p][j] = r.rbSum[p][j] / float64(r.rbN[p][j])
			}
		}
	}
	var votes [3]int
	for p := range 24 {
		be, bp := math.MaxFloat64, 0
		for pd := range 3 {
			for a := 1; a < 3; a++ {
				for bb := range 4 {
					if !rbsAllowed(pd, a, bb) {
						continue
					}
					if e, _ := rbsFit(&t, &m, pd, a, bb, p); e < be {
						be, bp = e, pd
					}
				}
			}
		}
		votes[bp]++
	}
	switch {
	case votes[1] > votes[0] && votes[2] > votes[1]:
		r.Pad = 2
	case votes[1] > votes[0]:
		r.Pad = 1
	case votes[2] > votes[0]:
		r.Pad = 2
	default:
		r.Pad = 0
	}
	gs := 0.0
	r.Robbed = 0
	for p := range 24 {
		be, bg := math.MaxFloat64, 1.0
		r.rbA[p], r.rbB[p] = 2, 2
		for a := 1; a < 3; a++ {
			for bb := range 4 {
				if !rbsAllowed(r.Pad, a, bb) {
					continue
				}
				e, g := rbsFit(&t, &m, r.Pad, a, bb, p)
				// (a tie goes to the clean model)
				f := 1.0
				if a == 2 && bb == 2 {
					f = 1.05
				}
				if e < be*f {
					be, bg = e, g
					r.rbA[p], r.rbB[p] = a, bb
				}
			}
		}
		gs += bg
		if r.rbA[p] != 2 || r.rbB[p] != 2 {
			r.Robbed |= 1 << (p % 6)
		}
	}
	r.gain = float32(gs / 24)
	r.JRbs = byte(r.Pad<<6) | r.Robbed
	// the output of the equaliser to the values of the codes as they
	// come
	if r.gain > 0 {
		for i := range r.c {
			r.c[i] /= r.gain
		}
	}
	for ng := range 2 {
		for p := range 24 {
			for j := range 128 {
				r.rv[ng][p][j] = K56RbsValue(&r.lin, r.law, byte(j), r.Pad, r.rbA[p], r.rbB[p], ng != 0)
			}
		}
	}
	r.det = true
	r.logf("TRN1B: pad %d dB, robbed bits %#04x (J's octet %#04x), gain %.3f", 3*r.Pad, r.Robbed, r.JRbs, r.gain)
}

// k56Units returns the unit of the code values of the law (14-bit
// mu-law, 13-bit A-law) on the 16-bit scale.
func k56Units(law g711.Law) float64 {
	if law == g711.ALaw {
		return 8
	}
	return 4
}

// dmin returns the step of the constellation of rate i (0: 32000 bit/s)
// at its closest, in the units of the law, with the pad and the robbed
// bits found. These are the values of the codes at each symbol (rv); at
// a robbed symbol a code and its last bit flipped are the same (the
// decoder takes them so).
func (r *K56Rx) dmin(i int) float64 {
	u := k56Units(r.law)
	l := K56Line{Rate: 32000 + 2000*i, Law: r.law}
	if r.det {
		l.Pad, l.Robbed = r.Pad, r.Robbed
	}
	var d K56Dec
	if !d.Init(l) {
		return 0
	}
	dm := 1e30
	nng, np := 1, 1
	if r.det {
		nng, np = 2, 24
	}
	for ng := 0; ng < nng; ng++ {
		for p := 0; p < np; p++ {
			rob := r.det && (r.Robbed>>(p%6))&1 != 0
			last, lm := float32(-1), -1
			for m := range 128 {
				if d.inv[m] == 0 {
					continue
				}
				v := float32(r.lin[m])
				if r.det {
					v = r.rv[ng][p][m]
				}
				if lm >= 0 && !(rob && lm^m == 1) {
					dm = min(dm, float64(v-last)/u)
				}
				last, lm = v, m
			}
		}
	}
	return dm
}

// DataErr returns the error of the decisions of late in the data mode,
// in the units of the limits (Lim: the steps of the code values, 14-bit
// mu-law or 13-bit A-law, squared).
func (r *K56Rx) DataErr() float64 {
	u := k56Units(r.law)
	return float64(r.DeMSE) / (u * u)
}

// k56RateOK tells whether the step dm allows a rate with the error e, as
// MOD_rate_det of SM56: 91.4 times 0.675 times the power of the error
// below the square of the step.
func k56RateOK(e, dm float64) bool { return 91.4*0.675*e < dm*dm && dm >= 2 }

// MaxRate returns the most we can take downstream (1: 32000 bit/s ..
// 13: 56000; 0: none), from the pad, the robbed bits and the error of
// late, as MOD_rate_det of SM56.
func (r *K56Rx) MaxRate() int {
	u := k56Units(r.law)
	e := float64(r.MSE) * float64(r.Level) * float64(r.Level) / (u * u)
	for i := K56NRates - 1; i >= 0; i-- {
		// (SM56: A-law with a 3 dB pad 36000 at most)
		if r.law == g711.ALaw && r.det && r.Pad == 1 && i > 2 {
			continue
		}
		if k56RateOK(e, r.dmin(i)) {
			return i + 1
		}
	}
	return 0
}

// rDetect runs the detector of R on the newest 8 kHz sample v: R there
// for k56rRMinRun samples, then its reversal (as Sd in V90Rx, at a lag
// of 4).
func (r *K56Rx) rDetect(v float32) {
	i := r.n8 - 1
	if !r.rev.add(v, i, r.at8) {
		return
	}
	there := r.rev.there(k56rRMinRMS)
	rl, q := r.rev.rLag(), r.rev.qWin()
	if r.rRun < k56rRMinRun {
		r.rRun++
		if !there {
			r.rRun = 0
		}
		if r.rRun == k56rRMinRun {
			r.logf("R at sample %d", i)
		}
		return
	}
	if !r.rDip && q < 0.8 {
		r.rDip = true
		r.dip = 1
	}
	if r.rDip && rl < r.dip {
		r.dip, r.dipAt = rl, i
	}
	if r.rDip && q > 0.9 {
		if r.dip > -0.2 {
			r.rDip = false
			r.dip = 1
			return
		}
		// the 4 samples after the reversal end at dipAt
		r.b = 2 * (r.dipAt - 3)
		r.k = 0
		r.stage = k56rStageTrn
		r.EvR = true
		r.ref.Init(r.law)
		r.ref.Segment(K56R1)
		for range 264 {
			r.ref.Next()
		}
		r.logf("R's reversal at sample %d (%.2f)", r.b, r.dip)
		return
	}
	if r.rDip {
		return
	}
	if !there {
		if r.rRun--; r.rRun < k56rRMinRun/2 {
			r.rRun = 0
			r.logf("R lost")
		}
	}
}

// refine centres the delay: the shift of b that correlates best with
// the first values of TRN1A (either polarity).
func (r *K56Rx) refine() {
	best, bd := -1.0, 0
	for d := -k56rRefineD; d <= k56rRefineD; d++ {
		cc := 0.0
		for j := range r.trn0 {
			cc += float64(r.trn0[j]) * float64(r.at(r.b+2*(k56rKTrn1A+j)+d))
		}
		if math.Abs(cc) > best {
			best, bd = math.Abs(cc), d
		}
	}
	r.b += bd
	r.refined = true
	r.logf("TRN1A's delay %+d samples", bd)
}

// mpBit takes a descrambled bit of TRN2B on: are the last 88 an MP
// frame (type 0 of V.34, its sync on the first bit of a symbol)? The
// data follow 12 symbols after the 16 frames of MP' (704 symbols), which
// follow the 16 of MP.
func (r *K56Rx) mpBit(b int) {
	copy(r.mpw[:], r.mpw[1:])
	r.mpw[87] = byte(b)
	r.mpBits++
	if r.mpBits < 88 || r.mpw[17] != 0 {
		return
	}
	for i := range 17 {
		if r.mpw[i] == 0 {
			return
		}
	}
	// (2 bits a symbol, 1 in a renegotiation: its E of 24 symbols)
	nb, eLen := 2, 12
	if r.Renegs != 0 {
		nb, eLen = 1, 24
	}
	start := r.mpBits - 88
	var m MP
	if start%nb != 0 || m.Parse(r.mpw[:]) != nil {
		return
	}
	at := r.kTrn2B + start/nb
	if r.kMP < 0 {
		r.MP = m
		r.kMP = at
		r.kData = at + 704 + 704 + eLen
		r.EvMP = true
		r.logf("MP at symbol %d: rates %d/%d, mask %#x", at-r.kTrn2B, m.RateCA, m.RateAC, m.RateMask)
		r.Bad = m.RateAC < 1 || m.RateAC > K56NRates ||
			!r.dec.Init(K56Line{Rate: 30000 + 2000*m.RateAC, Pad: r.Pad, Law: r.law, Robbed: r.Robbed})
		if !r.Bad {
			// the error each rate allows (the rule of SM56, as
			// MaxRate)
			for i := range K56NRates {
				dm := r.dmin(i)
				r.Lim[i] = 0
				if dm >= 2 && !(r.law == g711.ALaw && r.det && r.Pad == 1 && i > 2) {
					r.Lim[i] = dm * dm / (91.4 * 0.675)
				}
			}
			// the magnitudes of the rate, rising
			r.nmags = 0
			for i := range 128 {
				if r.dec.inv[i] != 0 {
					r.mags[r.nmags] = byte(i)
					r.nmags++
				}
			}
			r.decOn = true
		}
	}
	if m.Ack != 0 && !r.EvMPAck {
		r.EvMPAck = true
		// the first MP' after the last MP: the first of MP'
		if at-88/nb == r.mpLast {
			r.kData = at + 704 + eLen
		}
		r.logf("MP' at symbol %d", at-r.kTrn2B)
	}
	if m.Ack == 0 {
		r.mpLast = at
	}
}

// data takes a symbol of the data mode: the nearest code of the rate.
func (r *K56Rx) data(y float32) {
	if !r.decOn {
		r.timingFree()
		return
	}
	// (the values as they come at this symbol: the pad and the robbed
	// bits; they rise with the magnitude)
	var rl *[128]float32
	if r.det {
		ng := 1
		if y > 0 {
			ng = 0
		}
		rl = &r.rv[ng][(r.k-k56rKTrn1B)%24]
	}
	val := func(mg byte) float32 {
		if rl != nil {
			return rl[mg]
		}
		return float32(r.lin[mg])
	}
	ay := float32(math.Abs(float64(y)))
	lo, hi := 0, r.nmags-1
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if val(r.mags[mid]) <= ay {
			lo = mid
		} else {
			hi = mid
		}
	}
	i := hi
	if abs32(ay-val(r.mags[lo])) <= abs32(ay-val(r.mags[hi])) {
		i = lo
	}
	m := r.mags[i]
	a := val(m)
	if y <= 0 {
		a = -a
	}
	e := a - y
	// (a gap of silence: no training on it, no error counted)
	if !r.gap.step(y, r.DPow) {
		r.train(r.k, y, a)
		r.DeMSE += 0.001 * (e*e - r.DeMSE)
	}
	r.DPow += 0.001 * (a*a - r.DPow)
	r.dy[r.k&15] = y
	c := m
	if y > 0 {
		c |= 0x80
	}
	r.code[r.fpos] = c
	if r.fpos++; r.fpos < 8 {
		return
	}
	r.fpos = 0
	// R from the start of a frame, two frames of it: the digital modem
	// renegotiates (or answers our S)
	if r.frames >= 2 {
		s0 := r.k - 15
		j := 0
		for ; j < 16; j++ {
			ex := r.expect(r.r2c[j], s0+j)
			if abs32(r.dy[(s0+j)&15]-ex) > 0.25*abs32(ex) {
				break
			}
		}
		if j == 16 {
			r.renegR(s0)
			return
		}
	}
	var bits [K56MaxBits]byte
	nb := r.dec.Frame(&r.code, bits[:])
	// (B1: 6 frames of ones first)
	if r.frames++; r.frames <= 6 {
		return
	}
	for j := 0; j < nb && r.qn < len(r.q); j++ {
		r.q[(r.qh+r.qn)%len(r.q)] = bits[j]
		r.qn++
	}
}

// renegR takes R in the data mode from symbol s (k now): R2, TRN2A,
// MARK and TRN2B from there as after the silence, then the MP and the
// data again.
func (r *K56Rx) renegR(s int) {
	r.kR2 = s
	r.kTrn2A = r.kR2 + 288
	// (the length of TRN2A is the digital modem's: TRN2B after MARK)
	r.kTrn2B = k56rNoTrn2B
	r.zeros = 0
	r.kMP, r.kData = -1, -1
	r.r2.Init(r.law)
	r.r2.Segment(K56R2)
	for j := r.kR2; j <= r.k; j++ {
		r.r2.Next()
	}
	r.ones = 0
	r.EvTrn2A = false
	r.mpBits = 0
	r.mpLast = -1000
	r.EvMP, r.EvMPAck, r.EvData = false, false, false
	r.Bad = false
	r.decOn = false
	r.frames, r.fpos = 0, 0
	r.errSum, r.errN = 0, 0
	r.EvRenegR = true
	r.Renegs++
	r.logf("R in data mode at symbol %d (renegotiation %d), error %.2f", s, r.Renegs, r.DataErr())
}

// Take moves up to len(b) bits of the data mode into b, the oldest
// first. It returns how many.
func (r *K56Rx) Take(b []byte) int {
	m := 0
	for m < len(b) && r.qn > 0 {
		b[m] = r.q[r.qh]
		m++
		r.qh = (r.qh + 1) % len(r.q)
		r.qn--
	}
	return m
}

// K returns the next symbol to decide.
func (r *K56Rx) K() int { return r.k }

// KTrn2A returns the first symbol of TRN2A, -1 when not known.
func (r *K56Rx) KTrn2A() int { return r.kTrn2A }

// PPM returns the codec's clock against the network's.
func (r *K56Rx) PPM() float64 { return r.ppm() }

// Errors returns the codes and the frames that the decoder could not
// take.
func (r *K56Rx) Errors() int { return r.dec.Errors }

// Line takes one sample of the line.
func (r *K56Rx) Line(v float32) {
	var o [3]float32
	m := r.ip.run(v, &o)
	for i := 0; i < m; i++ {
		r.sample(o[i])
	}
}

// sample takes one sample at 16000 Hz: the detector of R, then the
// symbols.
func (r *K56Rx) sample(v float32) {
	waitR := r.stage == k56rStageR
	if r.push(v, waitR) {
		r.rDetect(v)
	}
	if waitR {
		return
	}
	for r.b+2*r.k+v90rxEqD <= r.n-1 {
		r.symbol()
		r.k++
	}
}

// symbol takes symbol k.
func (r *K56Rx) symbol() {
	k := r.k
	var a float32
	var rc byte
	hold := false
	if k < k56rKJs {
		rc = r.ref.Next()
		a = r.expect(rc, k)
		if k >= k56rKTrn1A && k < k56rKTrn1A+k56rRefineN {
			r.trn0[k-k56rKTrn1A] = a
		}
	}
	if k == k56rKTrn1A+k56rRefineN && !r.refined {
		r.refine()
	}
	if r.stage == k56rStageTrn {
		if k > k56rKTrn1A+k56rRefineN {
			r.lsAdd(k, a)
			if r.ls2N++; r.ls2N == v90rxLS {
				r.solve()
				r.ls2N = 0
				r.stage = k56rStageRun
				r.EvTrained = true
				r.tOn = true
				r.tPow = float64(r.Level) * float64(r.Level)
				r.logf("equaliser solved at symbol %d", k)
			}
		}
		return
	}
	y := r.equalize(k, 0)
	signCode := func() byte {
		if y > 0 {
			return 0x80 | 0x4f
		}
		return 0x4f
	}
	pos := 0
	if y > 0 {
		pos = 1
	}
	switch {
	case k < k56rKJs:
		// known: once the timing is locked, solved again
		if r.tN >= timLock && r.ls2N < v90rxLS {
			if r.ls2N == 0 {
				r.lsClear()
			}
			r.lsAdd(k, a)
			if r.ls2N++; r.ls2N == v90rxLS {
				r.solve()
				y = r.equalize(k, 0)
				r.logf("equaliser solved again at symbol %d, timing %+.2f ppm", k, r.ppm())
			}
		}
		// TRN1B: the means of its codes at each symbol of the cycle,
		// the equaliser held (its errors are those of the pad and
		// the robbed bits)
		if k >= k56rKTrn1B && k < k56rKTrn1C {
			hold = true
			if k >= k56rKTrn1B+k56rRbSkip {
				for j, mg := range k56Mag3Codes {
					if rc&0x7f != mg {
						continue
					}
					pp := (k - k56rKTrn1B) % 24
					if rc&0x80 != 0 {
						r.rbSum[pp][j] += float64(y)
					} else {
						r.rbSum[pp][j] -= float64(y)
					}
					r.rbN[pp][j]++
				}
			}
			if k == k56rKTrn1C-1 && !r.NoRbs {
				r.rbsDetect()
			}
		}
		if k == k56rKJs-1 {
			r.dscr = r.ref.scr
		}
	case k < r.kSil2:
		// Js: the bits of J in the signs of the even symbols
		a = r.expect(signCode(), k)
		if (k-k56rKJs)&1 == 0 {
			d := dsp.Descramble(&r.dscr, dsp.ScrGPA, pos)
			r.jsSR = r.jsSR>>1 | uint16(d)<<15
			if r.jsN++; r.jsN == 16 {
				r.Js = r.jsSR
			}
			if r.jsN == 32 {
				r.EvJs = true
				next := ""
				if r.Js != r.jsSR {
					next = " (the next one differs)"
				}
				r.logf("Js %#06x%s", r.Js, next)
			}
		}
	case r.kR2 < 0 || k < r.kR2:
		// the silence until R: R on the grid of 8 from its start
		if r.kR2 < 0 && k >= k56rKSil2+k56rSil2Min-8 && abs32(y) > 0.5*float32(r.lin[0x54]) {
			r.kR2 = k56rKSil2 + (k-k56rKSil2+4)/8*8
			r.kTrn2A = r.kR2 + 288
			r.kTrn2B = r.kTrn2A + 16336 + 32
			r.r2.Init(r.law)
			r.r2.Segment(K56R2)
			for j := r.kR2; j < k; j++ {
				r.r2.Next()
			}
			r.EvR2 = true
			r.logf("R after %d symbols of silence", r.kR2-k56rKSil2)
		}
		if r.kR2 < 0 || k < r.kR2 {
			r.timingFree()
			return
		}
	}
	switch {
	case k < k56rKSil2:
	case r.kR2 >= 0 && k >= r.kR2 && k < r.kTrn2A:
		a = r.expect(r.r2.Next(), k)
	case r.kTrn2A >= 0 && k >= r.kTrn2A && k < r.kTrn2B:
		// TRN2A and MARK: the signs of the even symbols scrambled
		// ones, then zeros
		a = r.expect(signCode(), k)
		if (k-r.kTrn2A)&1 == 0 {
			d := dsp.Descramble(&r.dscr, dsp.ScrGPA, pos)
			r.ones++
			if d == 0 {
				r.ones = 0
			}
			if r.ones == 32 && k < r.kTrn2B-32 {
				r.EvTrn2A = true
				r.logf("TRN2A")
			}
			// a renegotiation's: the 16 zeros of MARK after the
			// ones, TRN2B next
			r.zeros++
			if d != 0 || !r.EvTrn2A {
				r.zeros = 0
			}
			if r.Renegs != 0 && r.zeros == 16 && r.kTrn2B == k56rNoTrn2B {
				r.kTrn2B = k + 2
				r.logf("MARK, TRN2B at symbol %d (TRN2A %d)", r.kTrn2B, r.kTrn2B-32-r.kTrn2A)
			}
		}
	case r.kTrn2B >= 0 && k >= r.kTrn2B && (r.kData < 0 || k < r.kData):
		a = r.trn2bSymbol(k, y)
	case r.kData >= 0 && k >= r.kData:
		if !r.EvData {
			r.EvData = true
			r.logf("data from symbol %d, equaliser mse %.4f", k, r.MSE)
		}
		r.data(y)
		return
	}
	if hold {
		r.timing(k, y, a)
		return
	}
	e := a - y
	r.train(k, y, a)
	r.errSum += float64(e) * float64(e)
	if r.errN++; r.errN == 4096 {
		r.MSE = float32(r.errSum / float64(r.errN) / (float64(r.Level) * float64(r.Level)))
		r.logf("equaliser mse %.5f (%.1f dB) at symbol %d, timing %+.2f ppm",
			r.MSE, -10*math.Log10(float64(r.MSE)+1e-12), k, r.ppm())
		r.errSum, r.errN = 0, 0
	}
}

// trn2bSymbol takes a symbol of TRN2B, MP, MP' or E: 2 bits a symbol in
// 4 magnitudes; in a renegotiation MP, MP' and E 1 bit in 2 (the
// reference the nearest of all 6). It returns the reference.
//
//   - k: the symbol.
//   - y: the output of the equaliser.
func (r *K56Rx) trn2bSymbol(k int, y float32) float32 {
	// (the magnitudes of the pad, as they come)
	p := 0
	if r.det {
		p = r.Pad
	}
	m2, m1 := &k56Trn2bMag[p], &k56Trn2bMag1[p]
	ay := abs32(y)
	be, be1 := float32(1e30), float32(1e30)
	mi, mi1 := 0, 0
	for j := range 6 {
		c := byte(0)
		if j < 4 {
			c = m2[j]
		} else {
			c = m1[j-4]
		}
		d := abs32(ay - r.expect(0x80|c, k))
		if j < 4 && d < be {
			be, mi = d, j
		}
		if j >= 4 && d < be1 {
			be1, mi1 = d, j-4
		}
	}
	mg := m2[mi]
	if r.Renegs != 0 && be > be1 {
		mg = m1[mi1]
	}
	if y > 0 {
		mg |= 0x80
	}
	a := r.expect(mg, k)
	if r.Renegs != 0 {
		r.mpBit(dsp.Descramble(&r.dscr, dsp.ScrGPA, mi1))
	} else {
		r.mpBit(dsp.Descramble(&r.dscr, dsp.ScrGPA, mi&1))
		r.mpBit(dsp.Descramble(&r.dscr, dsp.ScrGPA, mi>>1))
	}
	return a
}
