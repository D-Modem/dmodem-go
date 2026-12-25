// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The primary channel's receiver of phases 3 and 4 and of the data mode:
// it finds S, S-bar and PP, trains on TRN (least squares, then LMS),
// decodes J, J', MP and E, and then the data. This is a port of V34Rx of
// dsp/v34_modem.cpp, without V.90, K56flex, x2 and half-duplex.

// The stages of the receiver.
const (
	RxIdle = iota // waiting for S
	RxS           // in S, waiting for S-bar
	RxSBar
	RxPP
	RxTRN // trained on the 4 point signals
	RxData
)

// The least squares training: on a band limited line, LMS takes far
// too long to reach the accuracy of the dense constellations. Over
// lsLen symbols of TRN the normal equations are collected and solved.
const (
	lsLen = 1500
	// lsGap is the distance of the two solutions of phase 3: they
	// measure the sample clock offset.
	lsGap = 1600
)

// Rx is the primary channel's receiver.
type Rx struct {
	Qam    dsp.QamRx
	Baud   int
	tap    int  // the remote's scrambler
	phase4 bool // the next S starts phase 4 (no PP)
	// Hdx is half-duplex: PP after each S-bar, and in a
	// resynchronization (12.5/V.34, with the data mode set up) the
	// data straight after it.
	Hdx     bool
	sbarRun int // (half-duplex) reversed symbols in a row
	// Stage is the stage, N its symbols so far, Sym all symbols.
	Stage   int
	N       int
	Sym     int
	z1, z2  dsp.Cplx // the last symbols, for S
	sScore  float32
	sCount  int
	On      bool // a signal is there
	MSE     float32
	Sig     float32 // data mode: the points' power, in the units of MSE
	refPow  float32 // the input power when trained
	goodEq  [dsp.QamMaxEq]dsp.Cplx
	haveGd  bool
	ppBuf   [48]dsp.Cplx
	ppOff   int
	Fixed   bool    // the timing follows the equalizer
	c0      float32 // the trained equalizer's delay
	TFreq   float32 // the sample clock offset
	lsR     []complex128
	lsP     []complex128
	phase4L bool
	haveLS  bool
	lsD     float32
	lsSym   int
	lsN     int
	xRef    float32
	// The differential decoder of J, MP and E.
	idx     int
	scr     uint32
	sr      uint32
	bitN    int
	jCount  int
	jLast   int
	jWord   uint32
	EvJ     bool
	EvJDash bool
	EvS     bool
	EvE     bool
	J16     bool // the remote asked for 16 point TRN
	Trn16   bool // TRN, MP and E of 16 points after J' (ours asked)
	// J24 is K56flex's J: every 24 bits, its third octet (JRbs) the
	// robbed bits of the line.
	J24  bool
	JRbs byte
	// X2 is x2's server: the client's MP is a record of 4 words, X2W
	// the last good one's; x2EN and x2EOnes count the bits and ones
	// since the last MP (its E).
	X2      bool
	X2W     [4]uint16
	x2EN    int
	x2EOnes int
	i16     int
	q16     int
	mpBits  [200]byte
	mpN     int
	mpLen   int
	ones    int
	afterMP bool
	EvMP    bool
	MP      MP // the remote's
	mpEnd   int
	// Data is the data mode's decoder.
	Data   DataRx
	DataOn bool
	lastD  [3]dsp.Cplx
	errR   [8]float64
	errH   [3]dsp.Cplx
	errN   int
	nlX    [3]dsp.Cplx
	nlP    dsp.Cplx
	EvReng bool    // the remote's S in data mode: a renegotiation
	mseMid float32 // the data mode's mse 64 and 128 symbols ago
	mseOld float32
	// V.90's digital modem: Ja in place of J, then CP frames (SetV90).
	v90Rx
}

// v90Rx is the part of the receiver for the V.90 digital modem: the
// analogue modem sends Ja (its DIL descriptor) in place of J, and CPt
// and CP (its constellations) in place of MP.
type v90Rx struct {
	V90 bool
	fr  *SyncFrames
	// EvJa tells that a Ja came, Dil is its DIL descriptor.
	EvJa bool
	Dil  V90DilDesc
	// EvCPt and EvCP tell that a CPt and a CP came, EvCPAck a CP with
	// its acknowledgement bit. CPRaw has the last good frame.
	EvCPt, EvCP, EvCPAck bool
	CPRaw                []byte
	// CPCount counts the CP frames, CPSilence is the silence bit of the
	// last one (CPs).
	CPCount   int
	CPSilence bool
	// SbarCount counts the remote's S-bar signals.
	SbarCount int
	// SInTrn finds S straight after TRN (the analogue modem may send
	// TRN1a in place of silence while it takes in the DIL).
	SInTrn bool
}

// Init sets the receiver up for the remote's signal at the symbol rate
// baud on its low or high carrier, waiting for S.
//
//   - caller: we are the caller (the remote scrambles with GPA).
func (r *Rx) Init(baud int, high, caller bool) {
	put, aux, lsR, lsP, fr := r.Data.Put, r.Data.AuxPut, r.lsR, r.lsP, r.fr
	*r = Rx{Baud: baud}
	r.fr = fr
	r.Data.Put, r.Data.AuxPut = put, aux
	r.lsR, r.lsP = lsR, lsP
	if r.lsR == nil {
		r.lsR = make([]complex128, EqLen*EqLen)
		r.lsP = make([]complex128, EqLen)
	}
	r.tap = 18
	if caller {
		r.tap = 5
	}
	r.Qam.Init(Srate, Carrier(baud, high), SymbolRate(baud), alpha, span, EqLen, 2)
}

// setStage goes to the stage s, its symbols counted from 0.
func (r *Rx) setStage(s int) {
	// A line's phase jitter is for the predictor from TRN on, where
	// the decisions are the remote's points.
	was := r.Stage == RxTRN || r.Stage == RxData
	is := s == RxTRN || s == RxData
	if is != was {
		r.Qam.Jitter(is)
	}
	r.Stage = s
	r.N = 0
	r.lsN = 0
	// no Ja or CP frame across a new signal
	if r.fr != nil {
		r.fr.Drop()
	}
}

// SetV90 makes the receiver the V.90 digital modem's: Ja in place of J.
// Call it after Init.
func (r *Rx) SetV90() {
	r.V90 = true
	if r.fr == nil {
		r.fr = new(SyncFrames)
	}
}

// frameStart begins a frame after its sync: Ja until one came, then CP.
func (r *Rx) frameStart() {
	if r.EvJa {
		r.fr.Init(SyncCP90, 1800)
	} else {
		r.fr.Init(SyncDil90, V90JaMax)
	}
	r.fr.Start()
}

// jaBit takes a bit of Ja: a good frame's DIL into Dil, and EvJa.
func (r *Rx) jaBit(bit int) {
	switch r.fr.Add(bit) {
	case SyncGood:
		if r.Dil.Parse(r.fr.Frame()) == nil {
			r.EvJa = true
		}
	}
}

// cpBit takes a bit of CPt or CP (frames of a length that the number of
// their constellations gives). A CP whose constellations our encoder
// can't use is not taken: a retrain follows.
func (r *Rx) cpBit(bit int) {
	if r.fr.Add(bit) != SyncGood {
		return
	}
	var cp V90Cp
	if cp.Parse(r.fr.Frame()) != nil {
		return
	}
	s := 8
	if cp.CP != 0 {
		s = 20
	}
	if !cp.Usable(cp.Drn+s, 6-cp.SR) {
		return
	}
	r.CPRaw = append(r.CPRaw[:0], r.fr.Frame()...)
	if cp.CP != 0 {
		r.EvCP = true
		if cp.Ack != 0 {
			r.EvCPAck = true
		}
		r.CPCount++
		r.CPSilence = cp.Silence != 0
	} else {
		r.EvCPt = true
	}
	// E may follow CP' (after CPt comes SCR: ones; and after CPs' too:
	// the analogue modem trains its echo canceller)
	r.afterMP = cp.CP != 0 && cp.Silence == 0
	r.mpEnd = r.Sym
	r.ones = 0
}

// v90Bit takes a descrambled bit after S-bar in V.90: Ja, then CP
// frames and E (20 ones after CP'). It returns false when the bit is
// not V.90's.
func (r *Rx) v90Bit(bit int) bool {
	if !r.V90 || r.Stage != RxTRN {
		return false
	}
	sync := r.sr&0x3FFFF == 0x3FFFE
	switch {
	case !r.EvJa && r.fr.Busy():
		r.jaBit(bit)
	case !r.EvJa:
		if sync {
			r.frameStart()
		}
	case r.fr.Busy():
		r.cpBit(bit)
	case sync:
		r.frameStart()
		r.afterMP = false
	case r.afterMP:
		r.ones = count1(bit != 0, r.ones)
		if r.ones == 20 {
			r.EvE = true
			r.setStage(RxData)
		}
	}
	return true
}

// count1 returns n+1 when on, else 0.
func count1(on bool, n int) int {
	if on {
		return n + 1
	}
	return 0
}

// Restart waits for S again as at the start: the gain free, the
// equalizer, carrier and timing reset, no phase 4 expected (what it
// heard was our own echo).
func (r *Rx) Restart() {
	r.setStage(RxIdle)
	r.sCount = 0
	r.Qam.Reset()
	r.Qam.AgcHold = false
	r.refPow = 0
	r.phase4 = false
	r.haveLS, r.haveGd, r.Fixed = false, false, false
	r.MSE = 0
}

// Idle waits for the remote's S again (half-duplex: the source's
// resynchronization, 12.5/V.34), the equalizer, carrier and timing as
// they are.
func (r *Rx) Idle() {
	r.setStage(RxIdle)
	r.sCount = 0
}

// SaveGood keeps the equalizer as it is now, for the
// resynchronizations.
func (r *Rx) SaveGood() {
	r.goodEq = r.Qam.Eq
	r.haveGd = true
}

// Phase4 tells that the next S starts phase 4.
func (r *Rx) Phase4() bool { return r.phase4 }

// RemoteJ tells that the receiver still decodes the remote's J in
// phase 3: one J in the time of the last three.
func (r *Rx) RemoteJ() bool { return r.On && r.Stage == RxTRN && r.bitN-r.jLast <= 48 }

// nearest4 returns the index of the 4 point training point nearest to
// z: its quadrant.
func nearest4(z dsp.Cplx) int {
	if z.Re < 0 {
		if z.Im < 0 {
			return 0
		}
		return 1
	}
	if z.Im < 0 {
		return 3
	}
	return 2
}

// rev16 returns the low 16 bits of w in the other order.
func rev16(w uint32) uint32 {
	var r uint32
	for i := range 16 {
		r |= (w >> i & 1) << (15 - i)
	}
	return r
}

// gotBit takes a descrambled bit after S-bar: MP frames, E (20 ones
// after an MP frame: data mode), J (two in a row, and whether it asks
// for 16 point TRN) and J'.
func (r *Rx) gotBit(bit int) {
	r.sr = r.sr<<1 | uint32(bit)
	r.bitN++
	if r.v90Bit(bit) {
		return
	}
	if r.mpN > 0 {
		r.mpBits[r.mpN] = byte(bit)
		r.mpN++
		if r.mpN == 19 && !r.X2 {
			r.mpLen = 88
			if bit != 0 {
				r.mpLen = 188
			}
		}
		if r.mpN == r.mpLen && r.X2 {
			r.x2MP()
			return
		}
		if r.mpN == r.mpLen {
			r.mpN = 0
			var mp MP
			if mp.Parse(r.mpBits[:r.mpLen]) == nil {
				r.MP = mp
				r.EvMP = true
				r.afterMP = true
				r.mpEnd = r.Sym
				r.ones = 0
			}
		}
		return
	}
	if r.afterMP && r.x2EN > 0 && r.x2E(bit) {
		return
	}
	if r.afterMP {
		// E: 20 ones after an MP sequence
		if bit != 0 {
			r.ones++
		} else {
			r.ones = 0
		}
		if r.ones == 20 {
			r.EvE = true
			r.setStage(RxData)
			return
		}
	}
	switch w := r.sr & 0xFFFF; {
	case r.sr&0x3FFFF == 0x3FFFE:
		// MP frame sync: 17 ones and a start bit
		for i := range 17 {
			r.mpBits[i] = 1
		}
		r.mpBits[17] = 0
		r.mpN = 18
		r.mpLen = 0
		if r.X2 {
			r.mpLen = 18 + 4*17 + 16
		}
		r.afterMP = false
	case w == rev16(jFour) || w == rev16(jSixteen):
		// (the same J 16 bits after the last)
		next := r.jCount > 0 && r.bitN-r.jLast == r.jBits() && w == r.jWord
		// K56flex: the octet between two Js
		if next && r.J24 {
			r.JRbs = byte(rev16((r.sr>>16)&0xffff) >> 8)
		}
		if next {
			r.jCount++
		} else {
			r.jCount = 1
		}
		r.jLast = r.bitN
		r.jWord = w
		if r.jCount >= 2 && !r.EvJ {
			r.EvJ = true
			r.J16 = w == rev16(jSixteen)
		}
	case w == rev16(jDash) && r.EvJ && !r.EvJDash && r.bitN-r.jLast == r.jBits():
		r.EvJDash = true
		r.lsN = 0 // (the caller's phase 4 TRN)
	}
}

// x2MP takes the client's MP of x2: 17 ones, a zero, 4 words, the CRC.
func (r *Rx) x2MP() {
	var w [4]uint16
	r.mpN = 0
	if X2RecordParse(r.mpBits[:], w[:]) {
		r.X2W = w
		r.MP.Ack = int(w[0] >> 15)
		r.EvMP = true
		r.afterMP = true
	} else {
		// E can still follow, after a good MP before it (20 ones: an
		// MP's sync has 17)
		r.afterMP = r.EvMP
	}
	r.mpEnd = r.Sym
	r.ones = 0
	r.x2EN = 0
	if r.afterMP && r.MP.Ack != 0 {
		r.x2EN = 1
	}
	r.x2EOnes = 0
}

// x2E takes a bit after x2's MP': E is the 20 bits after the frame's 2
// (2 zeros, then E or the next frame's sync of 17 ones and a zero). An
// error burst on E (the client in data mode from there): E for 17 ones
// of them, the sync's zero not one of them. It tells whether E came.
func (r *Rx) x2E(bit int) bool {
	i := r.x2EN - 1
	r.x2EN++
	if i >= 2 {
		r.x2EOnes += bit
	}
	switch {
	case i == 19 && bit == 0:
		r.x2EN = 0
	case i == 21:
		r.x2EN = 0
		if r.x2EOnes >= 17 && r.x2EOnes < 20 {
			r.EvE = true
			r.setStage(RxData)
			return true
		}
	}
	return false
}

// jBits returns the bits from one J to the next: 24 for K56flex's.
func (r *Rx) jBits() int {
	if r.J24 {
		return 24
	}
	return 16
}

// X2Phase4 starts x2's phase 4 of the client after its silence: its
// TRN, MP and E of 16 points, the least squares from its TRN's start.
func (r *Rx) X2Phase4() {
	r.Trn16 = true
	r.EvJDash = true
	r.lsN = 0
}

// ResetJ forgets the J that came (the remote's J of phase 4 comes).
func (r *Rx) ResetJ() { r.EvJ, r.jCount = false, 0 }

// diffDecode decodes the 4 point signals after S-bar: J, MP and E are
// coded differentially.
func (r *Rx) diffDecode(z dsp.Cplx) {
	idx, q := nearest4(z), 0
	if r.Trn16 && r.EvJDash {
		// 16 points: the turn of the decision, then its quarter
		// point
		r.nearest16(z)
		idx, q = r.i16, r.q16
	}
	d := (idx - r.idx) & 3
	r.idx = idx
	r.gotBit(dsp.Descramble(&r.scr, r.tap, d&1))
	if r.Stage == RxData {
		return
	}
	r.gotBit(dsp.Descramble(&r.scr, r.tap, d>>1))
	if r.Trn16 && r.EvJDash && r.Stage != RxData {
		r.gotBit(dsp.Descramble(&r.scr, r.tap, q&1))
		if r.Stage != RxData {
			r.gotBit(dsp.Descramble(&r.scr, r.tap, q>>1))
		}
	}
}

// nearest16 returns the nearest of the 16 training points to z, and
// sets its turn and quarter point (i16, q16).
func (r *Rx) nearest16(z dsp.Cplx) dsp.Cplx {
	var best dsp.Cplx
	bd := float32(1e30)
	for i := range 4 {
		for q := range 4 {
			p := txPoint16(i, q)
			if e := z.Sub(p).Pow(); e < bd {
				bd, best, r.i16, r.q16 = e, p, i, q
			}
		}
	}
	return best
}

// ppAlign finds from the first 48 PP symbols the offset (-4 to 4
// symbols, half-duplex -8 to 8) at which they match PP best, and turns
// the receiver by the phase of that match.
func (r *Rx) ppAlign() {
	var best dsp.Cplx
	bm := float32(-1)
	w := 4
	if r.Hdx {
		w = 8
	}
	for off := -w; off <= w; off++ {
		var c dsp.Cplx
		for k := range 48 {
			c = c.Add(r.ppBuf[k].MulConj(PP(k + 48 + off)))
		}
		if c.Pow() > bm {
			bm, best, r.ppOff = c.Pow(), c, off
		}
	}
	r.Qam.Theta += dsp.Atan2f(best.Im, best.Re)
}

// lsCollect adds the equalizer's input with the target d (the decided
// symbol) to the normal equations R w = p.
func (r *Rx) lsCollect(d dsp.Cplx) {
	x := r.Qam.EqBuf()
	// the target before the carrier rotation
	tc := d.MulConj(r.Qam.Rot)
	t := complex(float64(tc.Re), float64(tc.Im))
	for i := range EqLen {
		xi := complex(float64(x[i].Re), -float64(x[i].Im)) // conj
		row := r.lsR[i*EqLen:]
		for j := i; j < EqLen; j++ {
			row[j] += xi * complex(float64(x[j].Re), float64(x[j].Im))
		}
		r.lsP[i] += xi * t
	}
}

// lsSolve solves R w = p by Cholesky (R Hermitian, its upper triangle
// collected), with a little diagonal loading, into the equalizer. It
// returns false when R is not positive definite. lsR is overwritten.
func (r *Rx) lsSolve() bool {
	const n = EqLen
	a, p := r.lsR, r.lsP
	load := 0.0
	for i := range n {
		load += real(a[i*n+i])
	}
	load = 1e-4 * load / n
	for i := range n {
		a[i*n+i] += complex(load, 0)
		for j := range i {
			a[i*n+j] = cmplxConj(a[j*n+i])
		}
	}
	// a = L L^H, L in the lower triangle
	for j := range n {
		s := real(a[j*n+j])
		for k := range j {
			s -= real(a[j*n+k])*real(a[j*n+k]) + imag(a[j*n+k])*imag(a[j*n+k])
		}
		if s <= 0 {
			return false
		}
		s = math.Sqrt(s)
		a[j*n+j] = complex(s, 0)
		for i := j + 1; i < n; i++ {
			v := a[i*n+j]
			for k := range j {
				v -= a[i*n+k] * cmplxConj(a[j*n+k])
			}
			a[i*n+j] = v / complex(s, 0)
		}
	}
	var w [n]complex128
	// L y = p
	for i := range n {
		v := p[i]
		for k := range i {
			v -= a[i*n+k] * w[k]
		}
		w[i] = v / complex(real(a[i*n+i]), 0)
	}
	// L^H w = y
	for i := n - 1; i >= 0; i-- {
		v := w[i]
		for k := i + 1; k < n; k++ {
			v -= cmplxConj(a[k*n+i]) * w[k]
		}
		w[i] = v / complex(real(a[i*n+i]), 0)
	}
	for i := range n {
		r.Qam.Eq[i] = dsp.Cplx{Re: float32(real(w[i])), Im: float32(imag(w[i]))}
	}
	return true
}

// cmplxConj returns the conjugate of z.
func cmplxConj(z complex128) complex128 { return complex(real(z), -imag(z)) }

// lsWindow makes a least squares solution over the TRN symbols start to
// start + lsLen - 1: at its end the new equalizer, its delay, and the
// sample clock offset from the delay of the solution before.
func (r *Rx) lsWindow(d dsp.Cplx, start int) {
	if r.lsN == start {
		clear(r.lsR)
		clear(r.lsP)
	}
	if r.lsN >= start && r.lsN < start+lsLen {
		r.lsCollect(d)
	}
	if r.lsN != start+lsLen {
		return
	}
	sym := r.Qam.Symbols - lsLen/2
	if !r.lsSolve() {
		return
	}
	r.Qam.Recompute()
	r.haveLS = true
	r.ErrReset()
	r.c0 = r.eqDelay()
	// The input comes later when the equalizer's delay goes down.
	// (x2: not across the client's silence before its phase 4,
	// whose symbols are not counted)
	if r.lsSym != 0 && !(r.X2 && r.phase4L) {
		r.TFreq -= (r.c0 - r.lsD) / float32(sym-r.lsSym)
	}
	r.lsD = r.c0
	r.lsSym = sym
}

// lsTrain runs the least squares training for each TRN symbol (d its
// decision): in phase 3 the timing is fixed at symbol 800 and two
// solutions follow; in phase 4 one from symbol 1200.
func (r *Rx) lsTrain(d dsp.Cplx) {
	r.lsN++
	if r.phase4L {
		r.lsWindow(d, 1200)
		return
	}
	if r.lsN == 800 && !r.Fixed {
		r.timingFix()
	}
	if r.Fixed {
		r.lsWindow(d, 800)
		r.lsWindow(d, 800+lsGap)
		if r.lsN == 800+lsGap+lsLen {
			r.phase4L = true
		}
	}
}

// eqDelay returns the equalizer's delay in samples: the slope of its
// phase between -baud/4 and +baud/4.
func (r *Rx) eqDelay() float32 {
	var hp, hm dsp.Cplx
	w := 2 * float32(math.Pi) * 0.25 / 2 // a T/2 tap
	for i := range r.Qam.EqLen {
		c := dsp.Cplx{Re: dsp.Cosf(w * float32(i)), Im: dsp.Sinf(w * float32(i))}
		hp = hp.Add(r.Qam.Eq[i].MulConj(c))
		hm = hm.Add(r.Qam.Eq[i].Mul(c))
	}
	x := hp.MulConj(hm)
	return -dsp.Atan2f(x.Im, x.Re) / (2 * float32(math.Pi) * 0.5) * r.Qam.Sps()
}

// timingFix makes the timing follow the equalizer from now on: the
// Gardner detector is too noisy for the dense constellations.
func (r *Rx) timingFix() {
	r.Fixed = true
	r.c0 = r.eqDelay()
	r.TFreq = 0
}

// timingDD is the decision directed timing: the error against the slope
// of the equalizer's output over time; d is the decision.
func (r *Rx) timingDD(d dsp.Cplx) {
	if !r.Fixed || !r.haveLS {
		return
	}
	q := &r.Qam
	zd := dsp.CDotDiff(q.Eq[1:], q.EqBuf()[:], q.EqLen-2)
	zd = zd.Mul(q.Rot).Scale(1 / q.Sps()) // a sample
	p := zd.Pow()
	if p < 1e-6 {
		return
	}
	e := d.Sub(q.Z)
	dt := max(-0.2, min(0.2, (e.Re*zd.Re+e.Im*zd.Im)/p))
	r.TFreq += 1e-5 * dt
	q.TNext += 0.01 * dt
}

// levelOK tells whether the equalizer's input is at the trained level:
// normalized LMS steps grow without bounds on a fading signal.
func (r *Rx) levelOK() bool {
	e := dsp.CPowSum(r.Qam.EqBuf()[:], r.Qam.EqLen)
	if r.Qam.Power < 0.5*r.refPow {
		return false
	}
	if r.xRef == 0 {
		r.xRef = e
	}
	if e < 0.5*r.xRef {
		return false
	}
	r.xRef += 0.002 * (e - r.xRef)
	return true
}

// errCollect adds the equalizer's error e to its autocorrelation, for
// the precoder.
func (r *Rx) errCollect(e dsp.Cplx) {
	r.errR[0] += float64(e.Pow())
	for k := 1; k <= 3; k++ {
		c := e.MulConj(r.errH[k-1])
		r.errR[2*k] += float64(c.Re)
		r.errR[2*k+1] += float64(c.Im)
	}
	r.errH[2], r.errH[1], r.errH[0] = r.errH[1], r.errH[0], e
	r.errN++
}

// ErrReset clears the error autocorrelation that Precoder works from.
func (r *Rx) ErrReset() {
	r.errR = [8]float64{}
	r.errH = [3]dsp.Cplx{}
	r.errN = 0
}

// symbol takes a symbol from the demodulator (Qam.Z): S, the training
// stages of phases 3 and 4, and in data mode the decoder, the
// adaptation and the remote's S of a renegotiation.
func (r *Rx) symbol() {
	q := &r.Qam
	z := q.Z
	r.Sym++
	r.N++
	p := z.Pow() + r.z2.Pow() + 1e-3
	a := z.Sub(r.z2).Pow()
	b := z.Add(r.z2).Pow()
	r.sScore += 0.25 * (a/p - r.sScore)
	r.z2, r.z1 = r.z1, z
	switch r.Stage {
	case RxIdle:
		// S: the symbols repeat every other symbol (and are there:
		// silence repeats too). The power of the two together, not of
		// each: at a symbol phase between S's symbols (where the
		// timing loop can stay through all of S) every other symbol
		// is small, and S never came.
		if r.sScore < 0.05 && z.Pow()+r.z2.Pow() > 1 {
			if r.sCount++; r.sCount >= 24 {
				r.EvS = true
				r.setStage(RxS)
			}
		} else {
			r.sCount = 0
		}
	case RxS:
		// S-bar: reversed against two symbols ago. Half-duplex: less
		// of it (the receiver that S alone trained blurs the
		// reversal's symbol), but two in a row.
		if r.Hdx {
			if !(b < 0.45*p && z.Pow() > 0.5) {
				r.sbarRun = 0
				break
			}
			if r.sbarRun++; r.sbarRun < 2 {
				break
			}
			r.setStage(RxSBar)
			r.SbarCount++
			break
		}
		if b < 0.15*p && z.Pow() > 0.5 {
			r.setStage(RxSBar)
			r.SbarCount++
		}
	case RxSBar:
		if r.N == 16 {
			if r.phase4 && !r.Hdx {
				r.setStage(RxTRN)
			} else {
				r.setStage(RxPP)
			}
			r.idx = nearest4(z)
			if r.phase4 && r.haveGd {
				// the channel of phase 3 (or of the data mode,
				// without the precoder's 1 + H(z))
				q.Eq = r.goodEq
				q.EqLen = EqLen
				r.MSE = 0.05
			}
		}
	case RxPP:
		if r.N <= 48 {
			// where PP really starts (S-bar is seen a symbol or two
			// late), and its phase
			r.ppBuf[r.N-1] = z
			if r.N == 48 {
				r.ppAlign()
			}
			break
		}
		q.Adapt(PP(r.N-1+r.ppOff).Scale(1.41421), 0.02, 0.05, 0.0005)
		if r.N == 288-r.ppOff && r.Hdx && r.DataOn {
			// (B1 and the data: StartData set the decoder up)
			r.setStage(RxData)
			r.MSE = 0
			break
		}
		if r.N == 288-r.ppOff {
			r.setStage(RxTRN)
			r.phase4 = true
			// The level stays: the silence before phase 4 must not
			// upset the gain.
			r.refPow = q.Power
			q.AgcHold = true
		}
	case RxTRN:
		// V.90: S straight after TRN (scrambled TRN repeats every
		// other symbol only by chance)
		if r.SInTrn && r.sScore < 0.05 {
			if r.sCount++; r.sCount >= 24 {
				r.EvS = true
				r.setStage(RxS)
				break
			}
		} else {
			r.sCount = 0
		}
		r.trnSymbol(z)
	case RxData:
		r.dataSymbol(z)
	}
}

// trnSymbol takes a symbol of TRN, J, J', MP or E.
func (r *Rx) trnSymbol(z dsp.Cplx) {
	q := &r.Qam
	var d dsp.Cplx
	if r.Trn16 && r.EvJDash {
		d = r.nearest16(z)
	} else {
		d = Trn4[nearest4(z)]
	}
	e := z.Sub(d).Pow() / 2
	r.MSE += 0.01 * (e - r.MSE)
	// Not on the fading end of a signal; smaller steps once trained.
	if r.levelOK() {
		if r.Fixed && r.haveLS {
			r.timingDD(d)
			q.Adapt(d, 0.01, 0.02, 0.0002)
		} else {
			q.Adapt(d, 0.01, 0.05, 0.001)
		}
		if r.N == 1000 {
			q.KtP *= 0.2
			q.KtGi *= 0.2
		}
	}
	if r.MSE < 0.02 && r.N&255 == 0 {
		r.goodEq = q.Eq
		r.haveGd = true
	}
	r.lsTrain(d)
	if r.haveLS && r.levelOK() {
		r.errCollect(z.Sub(d))
	}
	r.lastD[2], r.lastD[1], r.lastD[0] = r.lastD[1], r.lastD[0], d
	r.diffDecode(z)
	// E is over: the next symbol is data (with non-linear encoding,
	// 1 + H(z) comes after its decoder instead).
	if r.Stage == RxData && r.DataOn && r.Data.P.Precode && r.Data.P.Theta <= 0 {
		r.precodeEq(&r.Data.P)
	}
}

// dataSymbol takes a symbol of the data mode.
func (r *Rx) dataSymbol(z dsp.Cplx) {
	q := &r.Qam
	// The remote's S: a rate renegotiation (data never repeats every
	// other symbol for long).
	if r.DataOn && r.sScore < 0.05 && z.Pow() > 0.5 && r.z2.Pow() > 0.5 {
		if r.sCount++; r.sCount >= 24 {
			r.renegS()
			return
		}
	} else {
		r.sCount = 0
	}
	if !r.DataOn {
		return
	}
	p := &r.Data.P
	g2 := p.G * p.G
	// non-linear encoding: the equalizer gives x'(n), undone here
	nl := p.Theta > 0
	switch {
	case nl:
		z = r.nlDecode(z)
	case p.Precode && r.N <= 3:
		z = r.precodeStart(z)
	}
	d := r.Data.Symbol(z, &r.scr, r.tap)
	if !r.levelOK() {
		return
	}
	e := z.Sub(d).Pow() / g2
	r.MSE += 0.01 * (e - r.MSE)
	r.Sig += 0.01 * (d.Pow()/g2 - r.Sig)
	// (the equalizer's own decision: x'(n)'s)
	if nl {
		d = r.nlTarget(d)
	}
	r.timingDD(d)
	q.Adapt(d, 0.004, 0.02, 0.0002)
	// The equalizer to go back to in a renegotiation.
	if (!p.Precode || nl) && r.MSE < 0.15 && r.N&255 == 0 {
		r.goodEq = q.Eq
	}
	if r.N&63 == 0 {
		r.mseOld, r.mseMid = r.mseMid, r.MSE
	}
}

// renegS takes the remote's S in data mode: the data stops; S-bar,
// maybe TRN, then MP, MP' and E follow as in phase 4.
func (r *Rx) renegS() {
	if r.mseOld > 0 {
		r.MSE = r.mseOld
	}
	r.DataOn = false
	r.mseMid, r.mseOld = 0, 0
	r.EvReng, r.EvS = true, true
	r.EvMP, r.EvE = false, false
	r.EvJDash = false
	r.mpN = 0
	r.afterMP = false
	r.ones = 0
	r.x2EN, r.x2EOnes = 0, 0
	r.MP = MP{}
	r.sCount = 0
	// V.90: CP, CP' and E of the renegotiation to come
	r.EvCP, r.EvCPAck = false, false
	r.CPSilence = false
	r.setStage(RxS)
}

// precodeEq puts the precoder's response 1 + H(z) into the equalizer:
// its output is then the channel output y(n) of the remote's precoder
// plus whitened noise.
func (r *Rx) precodeEq(p *Params) {
	q := &r.Qam
	// never on top of an earlier 1 + H(z)
	if q.EqLen > EqLen && r.haveGd {
		q.Eq = r.goodEq
		q.EqLen = EqLen
	}
	// the one that a renegotiation goes back to
	if !r.haveGd {
		r.goodEq = q.Eq
		for i := q.EqLen; i < dsp.QamMaxEq; i++ {
			r.goodEq[i] = dsp.Cplx{}
		}
		r.haveGd = true
	}
	n := min(q.EqLen+6, dsp.QamMaxEq)
	var eq [dsp.QamMaxEq]dsp.Cplx
	for i := range n {
		if i < q.EqLen {
			eq[i] = q.Eq[i]
		}
		for k := 1; k <= 3; k++ {
			h := dsp.Cplx{Re: float32(p.H[2*k-2]) / 16384, Im: float32(p.H[2*k-1]) / 16384}
			if i-2*k >= 0 && i-2*k < q.EqLen {
				eq[i] = eq[i].Add(h.Mul(q.Eq[i-2*k]))
			}
		}
	}
	q.Eq = eq
	q.EqLen = n
}

// precodeStart takes away the precoder's part from the symbols before B1:
// the precoder starts from zeros.
func (r *Rx) precodeStart(z dsp.Cplx) dsp.Cplx {
	p := &r.Data.P
	n := r.N - 1
	for k := n + 1; k <= 3; k++ {
		h := dsp.Cplx{Re: float32(p.H[2*k-2]) / 16384, Im: float32(p.H[2*k-1]) / 16384}
		z = z.Sub(h.Mul(r.lastD[k-n-1]))
	}
	return z
}

// Precoder returns the precoding coefficients to ask for (9.6.2/V.34):
// h(k) = -a(k), a(k) the third order linear predictor of the
// equalizer's error, so that the error through 1 + H(z) is white. It
// also returns the gain in dB of the decisions' SNR (0 when there is too
// little data).
func (r *Rx) Precoder() (h [6]int, gain float32) {
	if r.errN < 500 || r.errR[0] <= 0 {
		return h, 0
	}
	var R [4]complex128
	for k := range 4 {
		im := 0.0
		if k > 0 {
			im = r.errR[2*k+1] / float64(r.errN)
		}
		R[k] = complex(r.errR[2*k]/float64(r.errN), im)
	}
	// sum over k of a(k) R(j - k) = R(j), j = 1..3; R(-m) = R(m)*
	rAt := func(m int) complex128 {
		if m < 0 {
			return cmplxConj(R[-m])
		}
		return R[m]
	}
	var A [3][4]complex128
	for j := range 3 {
		for k := range 3 {
			A[j][k] = rAt(j - k)
		}
		A[j][3] = R[j+1]
	}
	abs2 := func(z complex128) float64 { return real(z)*real(z) + imag(z)*imag(z) }
	for i := range 3 {
		piv := i
		for j := i + 1; j < 3; j++ {
			if abs2(A[j][i]) > abs2(A[piv][i]) {
				piv = j
			}
		}
		A[i], A[piv] = A[piv], A[i]
		if abs2(A[i][i]) <= 0 {
			return h, 0
		}
		for j := range 3 {
			if j == i {
				continue
			}
			f := A[j][i] / A[i][i]
			for k := i; k < 4; k++ {
				A[j][k] -= f * A[i][k]
			}
		}
	}
	var a [3]complex128
	for i := range 3 {
		a[i] = A[i][3] / A[i][i]
	}
	// |y(n)| <= 255 (9.6.2/V.34) with points up to 45 and |x(n)| up to
	// 47: at most 4 for the sum of |h| over the components.
	s := 0.0
	for k := range 3 {
		s += math.Abs(real(a[k])) + math.Abs(imag(a[k]))
	}
	if s > 4 {
		for k := range 3 {
			a[k] *= complex(4/s, 0)
		}
	}
	for k := range 3 {
		hr := max(-1.99, min(1.99, -real(a[k])))
		hi := max(-1.99, min(1.99, -imag(a[k])))
		h[2*k] = int(math.RoundToEven(hr * 16384))
		h[2*k+1] = int(math.RoundToEven(hi * 16384))
		a[k] = complex(-float64(h[2*k])/16384, -float64(h[2*k+1])/16384)
	}
	// the error power through 1 + H(z) with the coefficients sent
	eps := real(R[0])
	for k := range 3 {
		eps -= 2 * (real(a[k])*real(R[k+1]) + imag(a[k])*imag(R[k+1]))
	}
	for j := range 3 {
		for k := range 3 {
			eps += real(a[j] * cmplxConj(a[k]) * rAt(k-j))
		}
	}
	if eps <= 0 {
		return h, 0
	}
	return h, float32(10 * math.Log10(real(R[0])/eps))
}

// StartData sets the data mode up, before the end of E (precodeEq
// applies at its end).
func (r *Rx) StartData(p *Params) {
	r.Data.Init(p)
	r.Data.B1Left = p.P
	r.MSE = 0
	r.DataOn = true
	// (the precoder starts from zeros, as B1 does)
	r.nlX = [3]dsp.Cplx{}
	r.nlP = dsp.Cplx{}
	// With non-linear encoding the equalizer is the plain one.
	if p.Theta > 0 && r.Qam.EqLen > EqLen && r.haveGd {
		r.Qam.Eq = r.goodEq
		r.Qam.EqLen = EqLen
	}
}

// nlDecode undoes the non-linear encoding (9.7/V.34): the equalizer's z
// is x'(n); x(n) from it, and with precoding the channel output y(n) =
// x(n) + p(n), p(n) from the last decoded x.
func (r *Rx) nlDecode(z dsp.Cplx) dsp.Cplx {
	p := &r.Data.P
	x := NonlinearInv(z.Scale(1/p.NLGain), p.Theta)
	r.nlP = dsp.Cplx{}
	if !p.Precode {
		return x
	}
	for k := range 3 {
		h := dsp.Cplx{Re: float32(p.H[2*k]) / 16384, Im: float32(p.H[2*k+1]) / 16384}
		r.nlP = r.nlP.Add(h.Mul(r.nlX[k]))
	}
	r.nlX[2], r.nlX[1], r.nlX[0] = r.nlX[1], r.nlX[0], x
	return x.Add(r.nlP)
}

// nlTarget returns the equalizer's target for the decided channel
// output d: x(n) = d - p(n), through the non-linear encoder.
func (r *Rx) nlTarget(d dsp.Cplx) dsp.Cplx {
	p := &r.Data.P
	return Nonlinear(d.Sub(r.nlP), p.Theta).Scale(p.NLGain)
}

// Sample takes a line sample at 9600 Hz: the signal's detection (its loss
// in training goes back to waiting for S), and a symbol when one is
// complete.
func (r *Rx) Sample(x float32) {
	q := &r.Qam
	// The timing must not wander on the noise between the signals.
	q.TimingFreeze = !r.On || r.Fixed
	if !q.Sample(x) {
		return
	}
	// the sample clock offset, also through the silences
	if r.Fixed {
		q.TNext += r.TFreq
	}
	on := q.Power > 300*300/2 && (r.refPow == 0 || q.Power > 0.25*r.refPow)
	if r.On && !on && r.Stage != RxIdle && r.Stage != RxData {
		r.setStage(RxIdle)
		r.sCount = 0
	}
	r.On = on
	// In data mode every symbol goes to the decoder, also in a silence:
	// the remote's framing (4D symbols, mapping frames, superframes)
	// goes on, and a skipped symbol puts ours off for the rest of the
	// call. levelOK keeps the adaptation off in the silence; a long
	// one is a retrain (the pump).
	if on || r.Stage == RxData {
		r.symbol()
	}
}
