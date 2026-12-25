// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// X2Rx is x2's client (the analogue modem): the PCM receiver. It is a
// port of x2_rx.h and x2_rx.cpp of D-Modem C++.
//
// The receiver gets the server's training (X2Train's codes, as their
// voltages through the network's codec and our line), then its frames
// (X2Map's). The preamble repeats every 22 codes and its last 11 have
// their signs turned: their position gives the grid of the codes. From
// there the training is known code for code up to the sync frames, so
// the equaliser (T/2, as K56Rx's) is solved on TRN and follows it, and
// the J words are decoded from TRN's signs. From the sync segment on,
// the frames are decided to the levels of their rate (A, then the
// data's) and decoded back to their bits (X2Map's inverse and GPC's
// descrambler): ones, the server's record, the start's ones in the data
// levels, then the data.

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

const (
	x2rxQ        = 2048 // data bits held for the caller
	X2rxNextOnes = 681  // a rate change's frames of ones at the next rate before its data
	// where the segments start, in codes from the preamble's first
	x2rxKTrn   = 363
	X2rxKJs    = x2rxKTrn + 20004
	x2rxKOnes  = X2rxKJs + 1200
	x2rxKAlign = x2rxKOnes + 6000
	x2rxKSync  = x2rxKAlign + 1152

	x2rxPMinRun  = 88 // samples of the preamble (4 periods)
	x2rxPMinRMS  = 30.0
	x2rxPTurn    = 362 // the last code of the turn
	x2rxRefineN  = 96
	x2rxRefineD  = 20
	x2rxSyncOnes = 24  // the sync frames' ones in a row for EvSync
	x2rxStartOne = 680 // the start's frames of ones in the data levels before the data

	x2rxStageWait  = 0 // until the preamble and its turn
	x2rxStageTrain = 1 // TRN's start: the equaliser's solution
	x2rxStageRun   = 2 // codes decided
)

// The stages of a rate change in the data (X2Rx.rn).
const (
	x2rnNone = iota // data
	x2rnMark        // the marker's frames
	x2rnRec         // its records
	x2rnRate        // the next rate's first frame of ones
	x2rnOnes        // its ones
)

// x2rxPads holds the factors of the pads (none, 3 dB, 6 dB).
var x2rxPads = [X2Modes]float64{1, 0.7079457843841379, 0.5011872336272722}

// x2PadValue returns the value of a positive mu-law octet across pad m
// (as the network makes it: the value times the pad, to the law again).
//
//   - octet: the octet.
//   - m: the pad (X2Rates' mode).
func x2PadValue(octet byte, m int) float64 {
	v := math.Abs(float64(g711.DecodeOctet(g711.ULaw, octet)))
	if m == 0 {
		return v
	}
	o := g711.EncodeOctet(g711.ULaw, int16(math.RoundToEven(v*x2rxPads[m])))
	return math.Abs(float64(g711.DecodeOctet(g711.ULaw, o)))
}

// x2PadGain returns the equaliser's gain across pad m: TRN's octet at
// its own value.
func x2PadGain(m int) float64 { return x2PadValue(0xb1, 0) / x2PadValue(0xb1, m) }

// X2Levels holds a rate's levels as our receiver gets them across the
// digital pad of a mode: the magnitudes of each position, the largest
// first, in the equaliser's units (TRN's octet at its own value).
type X2Levels struct {
	r   *X2Rate
	mag [X2Frame][X2MaxLevels]float32
}

// Init sets the levels. A rate with octets of its own for the pad (Tx)
// has the received levels in Lv; one without (A, B, mode 0's) sends Lv.
//
//   - rate: the rate.
//   - m: the pad (X2Rates' mode).
func (l *X2Levels) Init(rate *X2Rate, m int) {
	g := x2PadGain(m)
	l.r = rate
	for i := 0; i < X2Frame; i++ {
		for d := 0; d < rate.N[i]; d++ {
			if rate.Tx[i] != nil {
				l.mag[i][d] = float32(g * x2PadValue(rate.Lv[i][d], 0))
			} else {
				l.mag[i][d] = float32(g * x2PadValue(rate.Lv[i][d], m))
			}
		}
	}
}

// decide returns the nearest digit of position i to the magnitude of y
// (the magnitudes fall with the digit), and its squared error.
//
//   - i: the position.
//   - y: the equaliser's output.
func (l *X2Levels) decide(i int, y float32) (int, float32) {
	ay := float32(math.Abs(float64(y)))
	lo, hi := 0, l.r.N[i]-1
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if l.mag[i][mid] >= ay {
			lo = mid
		} else {
			hi = mid
		}
	}
	d := hi
	if abs32(ay-l.mag[i][lo]) <= abs32(ay-l.mag[i][hi]) {
		d = lo
	}
	a := -l.mag[i][d]
	if y > 0 {
		a = l.mag[i][d]
	}
	return d, (a - y) * (a - y)
}

// X2Rx is x2's PCM receiver.
type X2Rx struct {
	pcmEq
	pcmLine
	Logf  func(format string, args ...any)
	lin   [128]int16 // code magnitude -> linear value
	stage int

	// the preamble (22 codes again and again): the lag 22 correlation
	// over 44 samples, and over the last 11 (where the turn is: -1)
	pRun, pLost int
	pOn, pDip   bool
	dip         float64
	dipAt       int

	// code k (0: the preamble's first) is at sample b + 2 k
	k       int
	refined bool
	ref     X2Train // the server's training as it sends it
	trn0    [x2rxRefineN]float32
	// Level is that of TRN: its octet's value.
	Level  float32
	errSum float64
	errN   int
	// MSE is the equaliser's error of late, to Level's power.
	MSE  float32
	ls2N int

	// the J words: TRN's signs descrambled from its start
	dscr          uint32
	jw            uint16
	jwGood, jwBad int  // 09B0s decoded, other words
	jwEnd         bool // 099F after them

	// the frames from the sync segment on: their rate's levels (A,
	// then B, then the data's), the codes' decisions; the descrambler
	// and the last sign of a data bit
	lvA, lvB, lvD X2Levels
	cur           *X2Levels
	fy            [X2Frame]float32
	fpos          int
	frames        int // since the sync segment's first
	sh            uint32
	last          int
	onesRun       int // the sync frames' ones in a row
	// the noise: the decisions' error in levels A (its power), and the
	// signal's
	nzSum, sgSum float64
	nzN          int
	// the server's record: its bits (the last 85), its words
	rbits [96]byte
	rbitN int
	RecW  [3]uint16
	RecN  int // good ones decoded
	// ESent: our E is sent; the start segment's first frame in the data
	// levels comes after it. dfr: frames since (-1 before; the data
	// from x2rxStartOne on).
	ESent     bool
	dfr       int
	errFrames int // the start's frames whose decisions were wrong
	// Mode is the digital pad (X2Rates' index).
	Mode int
	// the sync frames' magnitudes by level (A's 9): their sums and
	// counts, for the pad; each pad's fit
	padSum [9]float64
	padN   [9]int
	padRes [X2Modes]float64

	// a rate change in the data: the server's marker (8 frames of
	// +++--- at the largest level, then ---+++), its records in the
	// start-up's data levels (lvB, the scrambler from zero), a frame
	// of ones, then ones in the next rate's levels (the rate whose
	// levels decode them to ones; RnWant, the one asked for, first),
	// its data after X2rxNextOnes of them
	rn     int
	rnMark int
	rnFr   int
	RnWant int // the rate asked for (1 to 15), 0 none
	RnDown int // the rate taken (1 to 15), 0 the start-up's
	lvN    X2Levels

	// the data mode: the bits for the caller; the signal's power and
	// the decisions' error of late
	q           [x2rxQ]byte
	qh, qn      int
	DPow, DeMSE float32
	gap         pcmGap

	// events (cleared by the caller)
	EvPre, EvTrained bool
	EvJs             int // the J words: 1 good, -1 not
	EvSync, EvRec    bool
	EvStart, EvData  bool
	EvMarker         bool
	EvRnRec          bool
	EvRnRate         bool // the next rate's ones (RnDown)
	EvRnData         bool
}

// logf sends a message to Logf.
func (r *X2Rx) logf(format string, args ...any) {
	if r.Logf != nil {
		r.Logf("x2rx: "+format, args...)
	}
}

// Init sets the receiver up. The server sends mu-law's values, whatever
// the law of the line.
//
//   - rate: the line's rate (9600 or 8000 Hz).
//   - data: the start-up's data levels; nil: X2RateFor(1, 0).
func (r *X2Rx) Init(rate int, data *X2Rate) {
	logf := r.Logf
	*r = X2Rx{Logf: logf}
	r.eqInit(r, v90rxTaps)
	for i := range r.lin {
		r.lin[i] = V90UcodeLinear(g711.ULaw, i)
	}
	r.Level = float32(r.lin[K56Code(0xb1, g711.ULaw)&0x7f])
	r.ip.init(rate)
	r.gap = pcmGap{runN: X2Frame, holdN: v90rxTaps/2 + X2Frame}
	r.dip = 1
	r.lvA.Init(&X2RateA, 0)
	if data == nil {
		data = X2RateFor(1, 0)
	}
	r.lvB.Init(data, 0)
	r.lvD = r.lvB
	r.cur = &r.lvA
	r.last = 1
	r.dfr = -1
}

// trainLevel returns the level of TRN (pcmEqHost).
func (r *X2Rx) trainLevel() float32 { return r.Level }

// timingLocked logs the clock's offset once it is fitted (pcmEqHost).
func (r *X2Rx) timingLocked(float64) { r.logf("timing %+.2f ppm", r.ppm()) }

// value returns a code's value at our receiver, as the server sends it.
func (r *X2Rx) value(c byte) float32 {
	v := float32(r.lin[c&0x7f])
	if c&0x80 != 0 {
		return v
	}
	return -v
}

// preDetect runs the preamble's detector on the newest 8 kHz sample:
// the preamble for x2rxPMinRun samples, then its turn (the lag 22
// correlation over 11 samples at its least).
func (r *X2Rx) preDetect() {
	i := r.n8 - 1
	if i < 44+22 {
		return
	}
	var e44, a44, e11, a11 float64
	for j := 0; j < 44; j++ {
		v, u := float64(r.at8(i-j)), float64(r.at8(i-j-22))
		e44 += v * v
		a44 += v * u
		if j < 11 {
			e11 += v * v
			a11 += v * u
		}
	}
	there := e44 > 44*x2rxPMinRMS*x2rxPMinRMS && a44 > 0.8*e44
	rr := 0.0
	if e11 > 0 {
		rr = a11 / e11
	}
	if !r.pOn {
		if there {
			r.pRun++
		} else {
			r.pRun = 0
		}
		if r.pRun == x2rxPMinRun {
			r.pOn = true
			r.pLost = 0
			r.logf("preamble at sample %d", 2*i)
		}
		return
	}
	if !r.pDip && rr < -0.5 {
		r.pDip = true
		r.dip = 1
	}
	if r.pDip && rr < r.dip {
		r.dip = rr
		r.dipAt = i
	}
	if r.pDip && (rr > -0.2 || i-r.dipAt > 22) {
		if r.dip > -0.7 {
			r.pDip = false
			r.dip = 1
			return
		}
		r.b = 2 * (r.dipAt - x2rxPTurn)
		r.k = 0
		r.stage = x2rxStageTrain
		r.EvPre = true
		r.ref.Init()
		r.ref.Segment(X2Pre)
		r.logf("the preamble's turn at sample %d (%.2f)", 2*r.dipAt, r.dip)
		return
	}
	if r.pDip {
		return
	}
	if there {
		r.pLost = 0
	} else {
		r.pLost++
	}
	if r.pLost > 44 {
		r.pOn = false
		r.pRun = 0
		r.logf("preamble lost")
	}
}

// refine centres the delay: the shift of b that correlates best with
// TRN's first x2rxRefineN values.
func (r *X2Rx) refine() {
	best := -1.0
	bd := 0
	for d := -x2rxRefineD; d <= x2rxRefineD; d++ {
		cc := 0.0
		for j := 0; j < x2rxRefineN; j++ {
			cc += float64(r.trn0[j]) * float64(r.at(r.b+2*(x2rxKTrn+j)+d))
		}
		if cc > best {
			best = cc
			bd = d
		}
	}
	r.b += bd
	r.refined = true
	r.logf("TRN's delay %+d samples", bd)
}

// known takes code k's output y against a known (or decided) value a:
// the equaliser and the timing follow it.
func (r *X2Rx) known(y, a float32) {
	e := a - y
	r.train(r.k, y, a)
	r.errSum += float64(e) * float64(e)
	if r.errN++; r.errN == 4096 {
		r.MSE = float32(r.errSum / float64(r.errN) / (float64(r.Level) * float64(r.Level)))
		r.logf("equaliser mse %.5f (%.1f dB) at code %d, timing %+.2f ppm",
			r.MSE, -10*math.Log10(float64(r.MSE)+1e-12), r.k, r.ppm())
		r.errSum = 0
		r.errN = 0
	}
}

// jsSign takes the sign of a code of TRN or of the J words: GPC's
// descrambler from TRN on, the J words' 12 bits (09B0 99 times, then
// 099F).
func (r *X2Rx) jsSign(y float32) {
	neg := 0
	if y < 0 {
		neg = 1
	}
	d := dsp.Descramble(&r.dscr, dsp.ScrGPC, neg)
	if r.k < X2rxKJs {
		return
	}
	j := r.k - X2rxKJs
	r.jw |= uint16(d) << (j % 12)
	if j%12 != 11 {
		return
	}
	if j/12 < x2JCount {
		if r.jw == x2J {
			r.jwGood++
		} else {
			r.jwBad++
		}
	} else {
		r.jwEnd = r.jw == x2JEnd
		r.EvJs = -1
		if r.jwGood >= 90 && r.jwEnd {
			r.EvJs = 1
		}
		r.logf("J words: %d good, %d not, the last %#04x", r.jwGood, r.jwBad, r.jw)
	}
	r.jw = 0
}

// unmap decodes a frame's decisions back to its bits. It returns the
// bit count and their squared error.
//
//   - L: the levels.
//   - y: the frame's outputs.
//   - s: the descrambler, moved on.
//   - lst: the last sign, moved on.
//   - bits: the bits.
func (r *X2Rx) unmap(L *X2Levels, y *[X2Frame]float32, s *uint32, lst *int, bits []byte) (int, float32) {
	rt := L.r
	var d [X2Frame]int
	var car [X2Frame]bool
	var err float32
	for i := 0; i < X2Frame; i++ {
		var e float32
		d[i], e = L.decide(i, y[i])
		err += e
	}
	for j := 0; j < rt.MD; j++ {
		best := -1
		for i := 0; i < X2Frame; i++ {
			if !car[i] && (best < 0 || rt.Lv[i][d[i]] > rt.Lv[best][d[best]]) {
				best = i
			}
		}
		car[best] = true
	}
	nb := 0
	for i := 0; i < X2Frame; i++ {
		if car[i] {
			sg := 0
			if y[i] > 0 {
				sg = 1
			}
			bits[nb] = byte(dsp.Descramble(s, dsp.ScrGPC, sg^*lst))
			nb++
			*lst = sg
		}
	}
	var xx uint64
	for i := X2Frame - 1; i >= 0; i-- {
		xx = xx*uint64(rt.N[i]) + uint64(d[i])
	}
	for i := 0; i < rt.B; i++ {
		bits[nb] = byte(dsp.Descramble(s, dsp.ScrGPC, int(xx>>i)&1))
		nb++
	}
	return nb, err
}

// countOnes returns the ones in bits.
func countOnes(bits []byte) int {
	n := 0
	for _, b := range bits {
		n += int(b)
	}
	return n
}

// recBit takes a bit of the frames in levels A and checks whether the
// last 85 are the server's record (17 ones, a zero, 3 words, the CRC).
func (r *X2Rx) recBit(bit byte) {
	copy(r.rbits[:84], r.rbits[1:85])
	r.rbits[84] = bit
	if r.rbitN++; r.rbitN < 85 || r.rbits[17] != 0 {
		return
	}
	for i := 0; i < 17; i++ {
		if r.rbits[i] == 0 {
			return
		}
	}
	var w [3]uint16
	if !X2RecordParse(r.rbits[:], w[:]) {
		return
	}
	if r.RecN == 0 || w[0] != r.RecW[0] {
		r.logf("the server's record %04x %04x %04x (frame %d)", w[0], w[1], w[2], r.frames)
	}
	r.RecW = w
	r.RecN++
	r.EvRec = true
}

// frame takes a whole frame of decisions (fy).
func (r *X2Rx) frame() {
	var bits, bb [X2MaxBits]byte
	r.frames++
	if r.dfr < 0 {
		s, l := r.sh, r.last
		nb, err := r.unmap(&r.lvA, &r.fy, &s, &l, bits[:])
		ones := countOnes(bits[:nb])
		if r.ESent {
			// the start: its frames of ones in the data levels
			s2, l2 := r.sh, r.last
			nb2, eb := r.unmap(&r.lvB, &r.fy, &s2, &l2, bb[:])
			if countOnes(bb[:nb2]) == nb2 && eb < 0.5*err {
				r.sh, r.last = s2, l2
				r.dfr = 1
				r.cur = &r.lvB
				r.EvStart = true
				r.logf("the start's ones in the data levels (frame %d)", r.frames)
				return
			}
		}
		r.sh, r.last = s, l
		if ones == nb {
			if r.onesRun++; r.onesRun == x2rxSyncOnes && !r.EvSync {
				r.EvSync = true
				r.logf("the sync frames' ones (frame %d)", r.frames)
			}
			r.nzSum += float64(err)
			for i := 0; i < X2Frame; i++ {
				d, _ := r.lvA.decide(i, r.fy[i])
				r.sgSum += float64(r.fy[i]) * float64(r.fy[i])
				r.padSum[d] += math.Abs(float64(r.fy[i]))
				r.padN[d]++
			}
			r.nzN++
		} else {
			r.onesRun = 0
		}
		for _, b := range bits[:nb] {
			r.recBit(b)
		}
		return
	}
	if r.dfr >= x2rxStartOne {
		r.dataFrame()
		return
	}
	nb, _ := r.unmap(r.cur, &r.fy, &r.sh, &r.last, bits[:])
	r.dfr++
	if countOnes(bits[:nb]) < nb {
		r.errFrames++
	}
	if r.dfr == x2rxStartOne {
		r.cur = &r.lvD
		r.EvData = true
		r.logf("data from frame %d, %d of the start's ones wrong, snr %.1f dB",
			r.frames, r.errFrames, r.SNR())
	}
}

// markerFrame tells whether the frame is one of the marker: each
// position at its largest level, the signs + + + - - - (turned:
// - - - + + +).
func (r *X2Rx) markerFrame(turned bool) bool {
	for i := 0; i < X2Frame; i++ {
		d, _ := r.cur.decide(i, r.fy[i])
		if d != 0 || (r.fy[i] > 0) != ((i < 3) != turned) {
			return false
		}
	}
	return true
}

// dataFrame takes a frame in data mode: its bits for the caller, or the
// stages of a rate change.
func (r *X2Rx) dataFrame() {
	var bits [X2MaxBits]byte
	switch r.rn {
	case x2rnNone:
		// (a frame of the marker carries no data)
		if r.markerFrame(false) {
			if r.rnMark++; r.rnMark == 4 {
				r.rn = x2rnMark
				r.rnFr = 0
				r.EvMarker = true
				r.logf("the server's marker (frame %d)", r.frames)
			}
			return
		}
		r.rnMark = 0
	case x2rnMark:
		if r.markerFrame(true) {
			// its records next: the scrambler from zero, the
			// start-up's data levels
			r.rn = x2rnRec
			r.rnFr = 0
			r.sh = 0
			r.last = 1
			r.cur = &r.lvB
			r.rbitN = 0
			return
		}
		if r.rnFr++; r.rnFr > 16 {
			r.logf("no end to the marker")
			r.rn = x2rnNone
			r.rnFr = 0
		}
		return
	case x2rnRec:
		nb, _ := r.unmap(r.cur, &r.fy, &r.sh, &r.last, bits[:])
		for _, b := range bits[:nb] {
			r0 := r.RecN
			r.recBit(b)
			if r.RecN != r0 {
				r.EvRnRec = true
			}
		}
		// after its 43 records (172 frames), a frame of ones
		if r.rnFr++; r.rnFr >= 170 && countOnes(bits[:nb]) == nb {
			r.rn = x2rnRate
			r.rnFr = 0
		}
		if r.rnFr > 400 {
			r.logf("no end to the server's records")
			r.rn = x2rnRate
			r.rnFr = 0
		}
		return
	case x2rnRate:
		r.nextRate()
		return
	case x2rnOnes:
		r.unmap(r.cur, &r.fy, &r.sh, &r.last, bits[:])
		if r.rnFr++; r.rnFr == X2rxNextOnes {
			r.rn = x2rnNone
			r.rnMark = 0
			r.EvRnData = true
			r.logf("data at the next rate (frame %d)", r.frames)
		}
		return
	}
	nb, _ := r.unmap(r.cur, &r.fy, &r.sh, &r.last, bits[:])
	for i := 0; i < nb && r.qn < x2rxQ; i++ {
		r.q[(r.qh+r.qn)%x2rxQ] = bits[i]
		r.qn++
	}
}

// nextRate finds the rate whose levels decode the frame to ones: the
// one asked for first, then from 15 down.
func (r *X2Rx) nextRate() {
	var bits [X2MaxBits]byte
	best, bl := 0, 1
	var bs uint32
	be := float32(1e30)
	for k := 0; k <= 15; k++ {
		n := 16 - k
		if k == 0 {
			n = r.RnWant
		}
		if n == 0 || (k != 0 && n == r.RnWant) {
			continue
		}
		rt := X2RateFor(n, r.Mode)
		if rt == nil {
			continue
		}
		r.lvN.Init(rt, r.Mode)
		s2, l2 := r.sh, r.last
		nb, err := r.unmap(&r.lvN, &r.fy, &s2, &l2, bits[:])
		if countOnes(bits[:nb]) == nb && err < be {
			be, best, bs, bl = err, n, s2, l2
			if n == r.RnWant {
				break
			}
		}
	}
	if best == 0 {
		// (the scrambler goes on, as with any of them)
		if r.rnFr++; r.rnFr > 8 {
			r.logf("no next rate's ones")
			r.rn = x2rnNone
			r.cur = &r.lvD
		}
		return
	}
	r.lvN.Init(X2RateFor(best, r.Mode), r.Mode)
	r.lvD = r.lvN
	r.cur = &r.lvD
	r.sh, r.last = bs, bl
	r.RnDown = best
	r.rn = x2rnOnes
	r.rnFr = 1
	r.EvRnRate = true
	r.logf("the next rate: %d (%d bit/s, frame %d)", best,
		(r.lvD.r.B+r.lvD.r.MD)*8000/X2Frame, r.frames)
}

// code takes a code of the sync segment on: its decision (the frame's
// levels, the position's), and the equaliser and timing on it.
func (r *X2Rx) code(y float32) {
	d, e := r.cur.decide(r.fpos, y)
	a := -r.cur.mag[r.fpos][d]
	if y > 0 {
		a = r.cur.mag[r.fpos][d]
	}
	// (in the data, a gap of silence: no training on it, no error
	// counted)
	held := r.dfr >= 0 && r.gap.step(y, r.DPow)
	if !held {
		r.known(y, a)
	}
	if r.dfr >= 0 {
		r.DPow += 0.001 * (a*a - r.DPow)
		if !held {
			r.DeMSE += 0.001 * (e - r.DeMSE)
		}
	}
	r.fy[r.fpos] = y
	if r.fpos++; r.fpos == X2Frame {
		r.fpos = 0
		r.frame()
	}
}

// SNR returns the signal to noise ratio that the decisions show (dB).
func (r *X2Rx) SNR() float64 {
	if r.nzSum > 0 {
		return 10 * math.Log10(r.sgSum/r.nzSum)
	}
	return 99
}

// BestRate returns the highest rate (1 to 15) whose levels are far
// enough apart for the noise that the decisions show (the data's, or
// before it the sync frames'): half the least distance between two of a
// position's values, or a value's from zero, at least 5.5 times the
// noise's standard deviation.
func (r *X2Rx) BestRate() int {
	// The data's decisions once there (the equaliser has settled on
	// the pad's levels by then), else the sync frames'.
	if r.nzN <= 0 && !r.EvData {
		return 1
	}
	sd := math.Sqrt(r.nzSum / float64(r.nzN*X2Frame))
	if r.EvData {
		sd = math.Sqrt(float64(r.DeMSE))
	}
	var L X2Levels
	for n := 15; n > 1; n-- {
		rt := X2RateFor(n, r.Mode)
		if rt == nil {
			continue
		}
		L.Init(rt, r.Mode)
		dmin := float32(1e30)
		for i := 0; i < X2Frame; i++ {
			m := rt.N[i]
			for d := 0; d+1 < m; d++ {
				dmin = min(dmin, L.mag[i][d]-L.mag[i][d+1])
			}
			dmin = min(dmin, 2*L.mag[i][m-1])
		}
		if float64(dmin/2) >= 5.5*sd {
			return n
		}
	}
	return 1
}

// MeasurePad finds the digital pad that the sync frames' levels show
// (the shape of levels A received across none, 3 dB or 6 dB): each
// pad's levels A with one gain fitted to the means (least squares), the
// best fit's pad. It sets Mode to it, and the levels from there on are
// its. It returns -1 without enough frames.
func (r *X2Rx) MeasurePad() int {
	for d := 0; d < 9; d++ {
		if r.padN[d] < 20 {
			return -1
		}
	}
	best := 0
	var L X2Levels
	for m := 0; m < X2Modes; m++ {
		L.Init(&X2RateA, m)
		var se, sm, sme, smm float64
		for d := 0; d < 9; d++ {
			mv, e := r.padSum[d]/float64(r.padN[d]), float64(L.mag[0][d])
			se += e * e
			sme += mv * e
			smm += mv * mv
		}
		a := sme / se
		for d := 0; d < 9; d++ {
			mv, e := r.padSum[d]/float64(r.padN[d]), float64(L.mag[0][d])
			sm += (mv - a*e) * (mv - a*e)
		}
		r.padRes[m] = sm / smm
		if r.padRes[m] < r.padRes[best] {
			best = m
		}
	}
	r.logf("the pad: %s (fits %.2e, %.2e, %.2e)", [3]string{"none", "3 dB", "6 dB"}[best],
		r.padRes[0], r.padRes[1], r.padRes[2])
	if best != r.Mode {
		r.Mode = best
		r.lvA.Init(&X2RateA, best)
		r.lvB.Init(X2RateFor(1, best), best)
		r.lvD = r.lvB
		// the noise again, in these levels
		r.nzSum, r.sgSum, r.nzN = 0, 0, 0
	}
	return r.Mode
}

// Take moves data mode bits to b, oldest first. It returns how many.
func (r *X2Rx) Take(b []byte) int {
	m := 0
	for m < len(b) && r.qn > 0 {
		b[m] = r.q[r.qh]
		m++
		r.qh = (r.qh + 1) % x2rxQ
		r.qn--
	}
	return m
}

// Line takes one sample of the line.
func (r *X2Rx) Line(v float32) {
	var o [3]float32
	m := r.ip.run(v, &o)
	for i := 0; i < m; i++ {
		r.sample(o[i])
	}
}

// PPM returns the codec's clock against the network's.
func (r *X2Rx) PPM() float64 { return r.ppm() }

// K returns the next code to decide (0: the preamble's first).
func (r *X2Rx) K() int { return r.k }

// RnIdle tells that no rate change of the server is going on.
func (r *X2Rx) RnIdle() bool { return r.rn == x2rnNone }

// DataRate returns the data levels' rate in bit/s.
func (r *X2Rx) DataRate() int { return (r.lvD.r.B + r.lvD.r.MD) * 8000 / X2Frame }

// Frames returns the frames since the sync segment's first.
func (r *X2Rx) Frames() int { return r.frames }

// sample takes one sample at 16000 Hz: the preamble's detector, then
// the codes.
func (r *X2Rx) sample(v float32) {
	wait := r.stage == x2rxStageWait
	if r.push(v, wait) {
		r.preDetect()
	}
	if wait {
		return
	}
	for r.b+2*r.k+v90rxEqD <= r.n-1 {
		r.symbol()
		r.k++
	}
}

// symbol takes code k.
func (r *X2Rx) symbol() {
	k := r.k
	var a float32
	if k < x2rxKSync {
		a = r.value(r.ref.Next(nil))
		if k >= x2rxKTrn && k < x2rxKTrn+x2rxRefineN {
			r.trn0[k-x2rxKTrn] = a
		}
	}
	if k == x2rxKTrn+x2rxRefineN && !r.refined {
		r.refine()
	}
	if r.stage == x2rxStageTrain {
		if k > x2rxKTrn+x2rxRefineN {
			r.lsAdd(k, a)
			if r.ls2N++; r.ls2N == v90rxLS {
				r.solve()
				r.ls2N = 0
				r.stage = x2rxStageRun
				r.EvTrained = true
				r.tOn = true
				r.tPow = float64(r.Level) * float64(r.Level)
				r.logf("equaliser solved at code %d", k)
			}
		}
		return
	}
	y := r.equalize(k, 0)
	if k >= x2rxKSync {
		r.code(y)
		return
	}
	// known: once the timing is locked, solved again
	if r.tN >= timLock && r.ls2N < v90rxLS && k < X2rxKJs {
		if r.ls2N == 0 {
			r.lsClear()
		}
		r.lsAdd(k, a)
		if r.ls2N++; r.ls2N == v90rxLS {
			r.solve()
			y = r.equalize(k, 0)
			r.logf("equaliser solved again at code %d, timing %+.2f ppm", k, r.ppm())
		}
	}
	if k >= x2rxKTrn && k < x2rxKOnes {
		r.jsSign(y)
	}
	r.known(y, a)
}
