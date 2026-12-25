// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"math"
	"slices"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

// The PCM receiver of the V.90 analogue modem (a port of V90Rx in
// dsp/v90a.cpp). It takes the codewords of the digital modem, as their
// voltages through the network's codec, the line and our codec.
//
// Phase 3 (9.3.2/V.90): Sd repeats +W +0 +W -W -0 -W, so the line has
// x(n) close to x(n - 6) and to -x(n - 3). Its reversal to Sd-bar is
// where, for 6 samples, x(n) is -x(n - 6): symbol 0 of S-bar d, in data
// frame interval 0. TRN1d follows 48 symbols later: UINFO's codeword
// with the signs of the GPC scrambler on ones. It is known, so the T/2
// equaliser is solved on its first symbols by least squares, then
// follows its decisions. Jd and Jd' are the decisions' signs,
// differentially decoded and descrambled. The DIL follows Jd' in data
// frame interval 0; with the equaliser still, each symbol's value times
// its sign goes to the sums of its frame interval and Ucode.
//
// Phase 4 (9.4.2/V.90): Ri until our CPt is in, Ri-bar, then TRN2d, MP
// sequences and Ed from the data mode encoder on CPt's constellations,
// and B1d on CP's. They are decoded as the encoder makes them for Sr 0
// (no spectral shaping).

// The receiver's sizes and limits.
const (
	v90rxHist     = 2048 // samples kept at 16000 Hz (a power of 2)
	v90rxHist8    = 1024 // Sd's: every other one, at 8000 Hz
	v90rxTaps     = 128  // the equaliser's taps, T/2 spaced
	v90rxEqD      = v90rxTaps / 2
	v90rxLS       = 1020 // TRN1d symbols the equaliser is first solved on
	V90rxDilRound = 2    // the DIL's rounds measured
	v90rxGapHold  = 12   // data frames held after a gap
	v90rxQ        = 1024 // data mode bits held for the caller
	v90rxSeq      = 8192 // MP, or V.92's SUVd or CPd, bits

	sdMinRun  = 96   // Sd there this long before its reversal counts
	sdMinRMS  = 30.0 // below this level nothing is there
	noiseN    = 512  // UINFO's symbols for the noise, after the second solution
	trn1dK0   = 48   // TRN1d's first symbol
	refineN   = 96   // the symbols the delay is centred on
	refineD   = 20   // how far it is looked for (16 kHz samples)
	trn1dMin  = 2040 // TRN1d's least length (9.3.2.5/V.90)
	levMu     = 0.01 // data mode: a point's level a step to each value decided as it
	v90JdBits = 72
)

// The stages of the receiver.
const (
	v90rWaitSd = iota // until Sd
	v90rSd            // in Sd, until its reversal
	v90rTrain         // the reversal seen: S-bar d, TRN1d
	v90rDecide        // trained: decisions, Jd and Jd'
	v90rRi            // phase 4: Ri, then its reversal
	v90rFrames        // TRN2d, MP, Ed, B1d: data frames
	v90rRd            // a rate renegotiation: Rd-bar's 24 symbols
)

// V90JdInfo is the Jd of the digital modem (Table 13/V.90): its
// capabilities.
type V90JdInfo struct {
	RateMask  uint32 // bit 0: 28000 bit/s ... bit 22: 56000
	CP16Train bool   // bit 47: CP, E and SCR on 16 points in training
	CP16Reneg bool   // bit 48: and in rate renegotiation
	Lookahead int    // bits 49:50
}

// Parse sets the Jd from its 72 bits b. It returns false when they are
// not a Jd.
func (j *V90JdInfo) Parse(b []byte) bool {
	for i := 0; i < 17; i++ {
		if b[i] == 0 {
			return false
		}
	}
	if b[17] != 0 || b[34] != 0 || b[51] != 0 || b[68] != 0 || b[69] != 0 || b[70] != 0 || b[71] != 0 || !frameCRCOK(b, 52) {
		return false
	}
	j.RateMask = uint32(Field(b, 18, 16)) | uint32(Field(b, 35, 7))<<16
	j.CP16Train = b[47] != 0
	j.CP16Reneg = b[48] != 0
	j.Lookahead = Field(b, 49, 2)
	return true
}

// V90Mp is the MP of the digital modem (Table 16/V.90): its modulation
// parameters for the upstream.
type V90Mp struct {
	Type      int // 1: with precoding coefficients
	RateMax   int // the most upstream rate, N * 2400
	Trellis   int
	Nonlinear bool
	Expanded  bool
	Ack       bool
	RateMask  int // bit 0: 4800 ... bit 12: 33600
	H         [6]int
}

// Parse sets the MP from its len(b) bits (86 or 188) from the frame
// sync on. It returns false on a bad CRC, and the fields stay.
func (m *V90Mp) Parse(b []byte) bool {
	n := len(b)
	if n != 86 && n != 188 {
		return false
	}
	t := 0
	if n == 188 {
		t = 1
	}
	at := 69
	if t == 1 {
		at = 171
	}
	if int(b[18]) != t || !frameCRCOK(b, at) {
		return false
	}
	m.Type = t
	m.RateMax = Field(b, 24, 4)
	m.Trellis = Field(b, 29, 2)
	m.Nonlinear = b[31] != 0
	m.Expanded = b[32] != 0
	m.Ack = b[33] != 0
	m.RateMask = Field(b, 36, 13)
	for i := range m.H {
		m.H[i] = 0
		if t == 1 {
			m.H[i] = int(int16(Field(b, 52+17*i, 16)))
		}
	}
	return true
}

// V90Con is the constellations of a CP as the decoder takes them: by
// frame interval, its points by label (0: the largest Ucode), each with
// its level at our receiver (the equaliser's scale).
type V90Con struct {
	D, S, K int
	M       [6]int
	Ucode   [6][128]byte
	Lev     [6][128]float32
}

// Init sets the constellations from cp, for data frames of D bits, and
// lv, the level of each Ucode in each interval. It returns false when
// they can't carry them (or have spectral shaping).
func (c *V90Con) Init(cp *V90Cp, D int, lv *[6][128]float32) bool {
	*c = V90Con{}
	if cp.SR != 0 || !cp.Usable(D, 6) {
		return false
	}
	c.D, c.S, c.K = D, 6, D-6
	for i := range 6 {
		m := &cp.Mask[cp.Con[i]]
		for u := 127; u >= 0; u-- {
			if m[u] != 0 {
				c.Ucode[i][c.M[i]] = byte(u)
				c.Lev[i][c.M[i]] = lv[i][u]
				c.M[i]++
			}
		}
	}
	return true
}

// Power returns the average power of the constellations (Table
// 15/V.90), with lin the transmitter's linear values: label j of
// interval i comes up in n of the 2^K values of the modulus encoder's R,
// with A the product of the M before i.
func (c *V90Con) Power(lin *[128]int16) float64 {
	twoK := uint64(1) << c.K
	A := uint64(1)
	sum := 0.0
	for i := range 6 {
		am := A * uint64(c.M[i])
		full, rem := twoK/am, twoK%am
		for j := 0; j < c.M[i]; j++ {
			lo := uint64(j) * A
			n := full * A
			if rem > lo {
				n += min(rem-lo, A)
			}
			v := float64(lin[c.Ucode[i][j]])
			sum += v * v * float64(n)
		}
		A = am
	}
	return sum / (6 * float64(twoK))
}

// V90Rx is the PCM receiver of the analogue modem.
type V90Rx struct {
	pcmEq
	Logf  func(format string, args ...any)
	Law   g711.Law
	UInfo int
	Lin   [128]int16 // Ucode to linear value, positive
	stage int

	ip pcmInterp // the line at 16000 Hz
	x  [2 * v90rxHist]float32
	n  int
	x8 [v90rxHist8]float32
	n8 int

	// Sd: its sums over 24 samples at lag 6
	rev    reversalSums
	sdRun  int
	sdDip  bool
	dip    float64
	dipAt  int
	b      int // symbol k (0: the first of S-bar d) is around sample b + 2 k
	k      int // the next symbol to decide
	refind bool
	trnScr uint32 // TRN1d's signs: GPC on ones from zero
	Level  float32
	// UINFO's level at each symbol position mod 6, as the equaliser
	// gives it: its targets in training; the positions' mean
	// magnitudes of late
	tlev   [6]float32
	tmag   [6]float64
	errSum float64
	errN   int
	MSE    float32 // of the decisions, to the points' power
	// the second solution, then UINFO's magnitudes by frame interval
	ls2N      int
	usum, usq [6]float64
	un        [6]int
	lastSign  int
	dscr      uint32
	jb        [v90JdBits]byte
	jpos      int
	jbits     int
	jdEnd     int
	// events (cleared by the caller)
	EvSd, EvSdBar, EvTrained, EvReady bool
	EvJd, EvJdp                       int
	EvDil                             int
	Jd                                V90JdInfo
	// V.92: Jd's bit 47 makes it Jp (Table 22/V.92), whose fraction
	// of a symbol extends our Su-bar
	V92            bool
	EvJp           int
	jpEnd          int
	JpFrac         float64
	JpCon, JpConRn bool
	// the DIL our Ja asked for (8.4.1/V.90), and the sums of its
	// values by frame interval and Ucode
	dil          V90DilDesc
	dilOn        bool
	dilStart     int
	dilSeg, dilK int
	dsum, dsq    [6][128]float64
	dcnt         [6][128]int
	DilLevel     [6][128]float32
	DilUsable    [6][128]bool
	DilNoise     float32
	DilPadDB     float32
	DilRobbed    int
	DilDistinct  [6]int
	DilDone      bool
	// phase 4
	riRun                 int
	riSeen, ribarAt       int
	framesAt              int
	conTrn, conData       V90Con
	conNext               V90Con
	haveNext              bool
	con                   *V90Con
	fy                    [6]float32
	frames, framesB1      int
	flast                 int
	fscr                  uint32
	ref                   V90Encoder
	refLin                [128]int16
	lv4                   [6][128]float32
	rs                    [6]bool
	TrnSymErr, TrnSym     int
	mpb                   [v90rxSeq]byte
	mpN, mpLen            int
	msr                   uint32
	mpFrame               int
	edZero                int
	b1Err                 int
	FeSum                 float64
	FeN                   int
	EvRi, EvRiBar, EvTrn2 bool
	Trn2Noise             float32
	tGain                 [6]float32
	t2yr, t2rr, t2yy      [6]float64
	t2n                   int
	EvMp, EvMpAck         int
	EvSuvd, EvCpd         int
	Cpd                   V92Cpd
	rfRun, rfLast, rfbarN int
	EvRf, EvRfBar         bool
	FpeOn                 bool
	EvEd, EvB1d           bool
	rdRun, rdPol          int
	EvRd, EvRdBar         bool
	Renegs                int
	cptS                  V90Cp
	q                     [v90rxQ]byte
	qh, qn                int
	DPow, deMSE           float32
	gapHold               int
	Mp                    V90Mp
}

// logf sends a message to Logf.
func (r *V90Rx) logf(format string, args ...any) {
	if r.Logf != nil {
		r.Logf("v90a: "+format, args...)
	}
}

// Init sets the receiver up for a network of law, the 2 point train's
// Ucode uinfo, and the line's rate (9600 or 8000).
func (r *V90Rx) Init(law g711.Law, uinfo, rate int) {
	logf := r.Logf
	*r = V90Rx{Logf: logf, Law: law, UInfo: uinfo}
	r.eqInit(r, v90rxTaps)
	for i := range r.Lin {
		r.Lin[i] = V90UcodeLinear(law, i)
	}
	r.Level = float32(r.Lin[uinfo&127])
	for i := range 6 {
		r.tlev[i] = r.Level
		r.tmag[i] = float64(r.Level)
	}
	r.ip.init(rate)
	r.rev = reversalSums{lag: 6, win: 24}
	r.stage = v90rWaitSd
	r.dip = 1
}

// xrow returns the equaliser's input for symbol kk, d samples later
// (pcmEqHost).
func (r *V90Rx) xrow(kk, d int) []float32 {
	i := (r.b+2*kk+v90rxEqD+d)&(v90rxHist-1) + v90rxHist
	return r.x[i-v90rxTaps+1 : i+1]
}

// interp returns the interpolator (pcmEqHost).
func (r *V90Rx) interp() *pcmInterp { return &r.ip }

// trainLevel returns UINFO's level (pcmEqHost).
func (r *V90Rx) trainLevel() float32 { return r.Level }

// timingLocked logs the clock's offset once it is fitted (pcmEqHost).
func (r *V90Rx) timingLocked(loopPPM float64) {
	r.logf("timing %+.2f ppm (the loop's %+.2f)", r.ppm(), loopPPM)
}

// at returns sample i of the 16 kHz history.
func (r *V90Rx) at(i int) float32 { return r.x[i&(v90rxHist-1)] }

// at8 returns sample i of the 8 kHz history.
func (r *V90Rx) at8(i int) float32 { return r.x8[i&(v90rxHist8-1)] }

// sdDetect runs Sd's detector on the newest sample v (8000 Hz): Sd
// there for sdMinRun samples, then its reversal, the least of rLag
// once the sums have gone below 0.8 and come back.
func (r *V90Rx) sdDetect(v float32) {
	i := r.n8 - 1
	if !r.rev.add(v, i, r.at8) {
		return
	}
	there := r.rev.there(sdMinRMS)
	if r.stage == v90rWaitSd {
		if there {
			r.sdRun++
		} else {
			r.sdRun = 0
		}
		if r.sdRun >= sdMinRun {
			r.stage = v90rSd
			r.EvSd = true
			r.dip = 1
			r.logf("Sd at sample %d", i)
		}
		return
	}
	// The reversal: over 24 samples the lag 6 correlation falls to
	// about 0.5 at any phase; within that dip, where over 6 it is
	// least.
	rl, q := r.rev.rLag(), r.rev.qWin()
	if !r.sdDip && q < 0.8 {
		r.sdDip = true
		r.dip = 1
	}
	if r.sdDip && rl < r.dip {
		r.dip = rl
		r.dipAt = i
	}
	if r.sdDip && q > 0.9 && r.dip > -0.2 {
		// The lag 6 correlation never went the other way: not the
		// reversal (an echo of ours over Sd).
		r.logf("not Sd-bar at sample %d (%.2f)", 2*(r.dipAt-5), r.dip)
		r.sdDip = false
		r.dip = 1
		return
	}
	if r.sdDip && q > 0.9 {
		// the 6 samples after the reversal end at dipAt
		r.b = 2 * (r.dipAt - 5)
		r.k = 0
		r.stage = v90rTrain
		r.EvSdBar = true
		r.logf("Sd-bar at sample %d (%.2f)", r.b, r.dip)
		return
	}
	if r.sdDip {
		return
	}
	// Sd gone without its reversal
	if there {
		r.sdRun++
	} else {
		r.sdRun--
	}
	if r.sdRun < 0 {
		r.stage = v90rWaitSd
		r.sdRun = 0
		r.logf("Sd lost")
	}
	r.sdRun = min(r.sdRun, sdMinRun)
}

// refine centres the delay of symbol k's samples: the shift of b that
// correlates best with TRN1d's first refineN signs (either polarity).
func (r *V90Rx) refine() {
	var scr uint32
	var a [refineN]float64
	for j := range a {
		a[j] = -1
		if dsp.Scramble(&scr, dsp.ScrGPC, 1) != 0 {
			a[j] = 1
		}
	}
	best, bd := -1.0, 0
	for d := -refineD; d <= refineD; d++ {
		cc := 0.0
		for j := range a {
			cc += a[j] * float64(r.at(r.b+2*(trn1dK0+j)+d))
		}
		if math.Abs(cc) > best {
			best, bd = math.Abs(cc), d
		}
	}
	r.b += bd
	r.refind = true
	r.logf("TRN1d's delay %+d samples", bd)
}

// jdBit takes a bit of Jd: the last 72 a Jd frame? After one, Jd' is
// 12 zeros where the next frame's sync would be ones.
func (r *V90Rx) jdBit(bit int) {
	r.jb[r.jpos] = byte(bit)
	r.jpos = (r.jpos + 1) % v90JdBits
	r.jbits++
	after := r.EvJd > 0 && r.jbits-r.jdEnd == 8
	if r.V92 {
		after = r.EvJp > 0 && r.jbits-r.jpEnd == 8
	}
	if r.EvJdp == 0 && after {
		ones := 0
		for i := 0; i < 8; i++ {
			ones += int(r.jb[(r.jpos+64+i)%v90JdBits])
		}
		if ones <= 1 {
			r.EvJdp = 1
			// this is Jd''s 8th symbol: the DIL's first is 5 on,
			// in data frame interval 0
			r.dilStart = r.k + 5
			if r.dilStart%6 != 0 {
				r.logf("Jd' %d symbols off its frame", r.dilStart%6)
				r.dilStart = (r.dilStart + 3) / 6 * 6
			}
			name, n := "Jd'", r.EvJd
			if r.V92 {
				name, n = "Jp'", r.EvJp
			}
			r.logf("%s after %d, DIL from symbol %d", name, n, r.dilStart)
		}
	}
	if r.jbits < v90JdBits {
		return
	}
	var f [v90JdBits]byte
	for i := range f {
		f[i] = r.jb[(r.jpos+i)%v90JdBits]
	}
	var jp V90JdInfo
	if r.V92 && f[47] != 0 && r.EvJd > 0 && jp.Parse(f[:]) {
		// (its frame as Jd's, the fields its own)
		if r.EvJp == 0 {
			r.JpFrac = float64(Field(f[:], 18, 16)) / 65536
			r.JpCon, r.JpConRn = f[48] != 0, f[49] != 0
			r.logf("Jp: Su-bar %.4f symbol longer, %d points in training, %d in renegotiation",
				r.JpFrac, 4+4*int(f[48]), 4+4*int(f[49]))
		}
		r.EvJp++
		r.jpEnd = r.jbits
		return
	}
	if (!r.V92 || f[47] == 0) && r.Jd.Parse(f[:]) {
		if r.V92 {
			r.Jd.CP16Train, r.Jd.CP16Reneg = false, false
		}
		if r.EvJd == 0 {
			r.logf("Jd: rates %06x, 16 points in training %v, in renegotiation %v, look-ahead %d",
				r.Jd.RateMask, r.Jd.CP16Train, r.Jd.CP16Reneg, r.Jd.Lookahead)
		}
		r.EvJd++
		r.jdEnd = r.jbits
	}
}

// decide takes a decision's sign into Jd's bits (differential, then
// descrambled).
func (r *V90Rx) decide(y float32) {
	s := 0
	if y > 0 {
		s = 1
	}
	r.jdBit(dsp.Descramble(&r.dscr, dsp.ScrGPC, s^r.lastSign))
	r.lastSign = s
}

// DilSet sets the DIL to measure (N 0: none).
func (r *V90Rx) DilSet(d *V90DilDesc) {
	r.dil = *d
	r.dilOn = d.N > 0
}

// dilAdd takes a DIL symbol's value y to its frame interval's and
// Ucode's sums, times its sign, and counts the segments and rounds.
func (r *V90Rx) dilAdd(y float32) {
	d := &r.dil
	u := int(d.Ucode[r.dilSeg])
	c := u >> 4
	l := (d.H[c] + 1) * 6
	k, j := r.dilK, r.k%6
	s := float32(-1)
	if d.SP[k%d.LSP] != 0 {
		s = 1
	}
	if d.TP[k%d.LTP] == 0 {
		u = d.Ref[c]
	}
	r.dsum[j][u] += float64(s * y)
	r.dsq[j][u] += float64(y) * float64(y)
	r.dcnt[j][u]++
	if r.dilK++; r.dilK >= l {
		r.dilK = 0
		if r.dilSeg++; r.dilSeg >= d.N {
			r.dilSeg = 0
			r.EvDil++
		}
	}
}

// median returns the median of v (sorted in place), 0 for none.
func median(v []float32) float32 {
	n := len(v)
	if n == 0 {
		return 0
	}
	slices.Sort(v)
	if n&1 != 0 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// padLevels returns the levels of Ucodes 0 to 127 through a digital
// loss pad of db (each code requantized that much lower), as our
// equaliser scales them (UINFO through it to lin[UINFO]).
func padLevels(law g711.Law, lin *[128]int16, uinfo int, db float32, out *[128]float32) {
	g := math.Pow(10, -float64(db)/20)
	for u := range out {
		out[u] = float32(g711.DecodeOctet(law, g711.EncodeSM(law, int32(math.RoundToEven(float64(lin[u])*g)))))
	}
	ref := 1.0
	if out[uinfo] > 0 {
		ref = float64(lin[uinfo]) / float64(out[uinfo])
	}
	for u := range out {
		out[u] = float32(float64(out[u]) * ref)
	}
}

// DilAnalyse finds what the DIL shows: the levels and their noise (each
// Ucode's; the median of them), a Ucode unusable whose noise is more
// than 4 times that and 0.2% of its level (clipped). A frame interval
// is robbed when 7 in 10 of the Ucode pairs that the noise lets tell
// apart come out alike, or it tells less than 3/4 as many levels apart
// as the best. The pad: of 0 to 9 dB in 0.5 dB steps, the one whose
// levels fit those of the intervals not robbed best.
func (r *V90Rx) DilAnalyse() {
	var nz [6][128]float32
	rr := make([]float32, 0, 6*128)
	r.DilLevel = [6][128]float32{}
	r.DilUsable = [6][128]bool{}
	for j := range 6 {
		for u := range 128 {
			n := r.dcnt[j][u]
			if n == 0 {
				continue
			}
			mu := r.dsum[j][u] / float64(n)
			v := r.dsq[j][u]/float64(n) - mu*mu
			r.DilLevel[j][u] = float32(mu)
			nz[j][u] = float32(math.Sqrt(max(v, 0)))
			rr = append(rr, nz[j][u])
		}
	}
	nm := len(rr)
	r.DilNoise = median(rr)
	for j := range 6 {
		for u := range 128 {
			r.DilUsable[j][u] = r.dcnt[j][u] > 0 && nz[j][u] <= 4*r.DilNoise+0.002*float32(r.Lin[u])
		}
	}
	most := 0
	lv := make([]float32, 0, 128)
	for j := range 6 {
		lv = lv[:0]
		for u := range 128 {
			if r.DilUsable[j][u] {
				lv = append(lv, r.DilLevel[j][u])
			}
		}
		slices.Sort(lv)
		r.DilDistinct[j] = 0
		if len(lv) > 0 {
			r.DilDistinct[j] = 1
		}
		for i, m := 1, 0; i < len(lv); i++ {
			if lv[i]-lv[m] > 3*r.DilNoise {
				r.DilDistinct[j]++
				m = i
			}
		}
		most = max(most, r.DilDistinct[j])
	}
	r.DilRobbed = 0
	for j := range 6 {
		// (behind a pad the codes the robbed bit makes alike are not
		// neighbouring Ucodes: half the levels are left)
		if r.DilDistinct[j]*4 < most*3 {
			r.DilRobbed |= 1 << j
		}
		for off := 0; off < 2; off++ {
			pairs, alike := 0, 0
			for m := 0; 2*m+off+1 < 128; m++ {
				a := 2*m + off
				b := a + 1
				step := float32(r.Lin[b] - r.Lin[a])
				if !r.DilUsable[j][a] || !r.DilUsable[j][b] || step < 4*r.DilNoise {
					continue
				}
				pairs++
				if float32(math.Abs(float64(r.DilLevel[j][b]-r.DilLevel[j][a]))) < 0.3*step {
					alike++
				}
			}
			if pairs >= 8 && alike*10 >= pairs*7 {
				r.DilRobbed |= 1 << j
			}
		}
	}
	best := -1.0
	r.DilPadDB = 0
	var pl [128]float32
	for pd := 0; pd <= 18; pd++ {
		e := 0.0
		padLevels(r.Law, &r.Lin, r.UInfo, float32(pd)*0.5, &pl)
		for j := range 6 {
			if r.DilRobbed&(1<<j) != 0 {
				continue
			}
			for u := 1; u < 128; u++ {
				if r.DilUsable[j][u] && pl[u] > 10*r.DilNoise {
					d := float64(r.DilLevel[j][u]-pl[u]) / float64(pl[u])
					e += d * d
				}
			}
		}
		if best < 0 || e < best {
			best = e
			r.DilPadDB = float32(pd) * 0.5
		}
	}
	bad := 0
	for j := range 6 {
		for m := range 128 {
			if r.dcnt[j][m] > 0 && !r.DilUsable[j][m] {
				bad++
			}
		}
	}
	rb := "none"
	if r.DilRobbed != 0 {
		rb = ""
		for j := range 6 {
			if r.DilRobbed&(1<<j) != 0 {
				if rb != "" {
					rb += ","
				}
				rb += fmt.Sprint(j)
			}
		}
	}
	r.DilDone = true
	r.logf("DIL: pad %.1f dB, noise %.1f (%.1f dB below UINFO), %d of %d unusable, robbed %s, distinct levels %v",
		r.DilPadDB, r.DilNoise, 20*math.Log10(float64(r.Level/(r.DilNoise+1e-6))), bad, nm, rb, r.DilDistinct)
}

// Line takes one sample of the line (at Init's rate).
func (r *V90Rx) Line(v float32) {
	var o [3]float32
	m := r.ip.run(v, &o)
	for i := 0; i < m; i++ {
		r.Sample(o[i])
	}
}

// Sample takes one sample at 16000 Hz.
func (r *V90Rx) Sample(v float32) {
	// twice, for xrow
	r.x[r.n&(v90rxHist-1)], r.x[r.n&(v90rxHist-1)+v90rxHist] = v, v
	r.n++
	if r.stage == v90rWaitSd || r.stage == v90rSd {
		// Sd at 8000 Hz: it repeats every 6 symbols at any phase
		if r.n&1 != 0 {
			r.x8[r.n8&(v90rxHist8-1)] = v
			r.n8++
			r.sdDetect(v)
		}
		return
	}
	// symbol k's samples are in
	for r.b+2*r.k+v90rxEqD <= r.n-1 {
		r.symbol()
		r.k++
	}
}

// symbol takes symbol k.
func (r *V90Rx) symbol() {
	k := r.k
	t := k - trn1dK0
	var a float32
	if t >= 0 {
		a = -r.tlev[k%6]
		if dsp.Scramble(&r.trnScr, dsp.ScrGPC, 1) != 0 {
			a = r.tlev[k%6]
		}
	}
	if t == refineN && !r.refind {
		r.refine()
	}
	if r.stage == v90rTrain {
		if t > refineN {
			// the normal equations on TRN1d
			r.lsAdd(k, a)
			if t == refineN+v90rxLS {
				r.solve()
				r.stage = v90rDecide
				r.EvTrained = true
				r.tOn = true
				r.tPow = float64(r.Level) * float64(r.Level)
				r.errSum, r.errN = 0, 0
			}
		}
		return
	}
	y := r.equalize(k, 0)
	// phase 4: Ri, its reversal (the equaliser follows them, UINFO's),
	// then data frames
	if r.stage == v90rRi && r.EvRiBar && k >= r.framesAt {
		r.stage = v90rFrames
	}
	switch r.stage {
	case v90rRi:
		j := k % 6
		r.rs[j] = y > 0
		if r.EvRi {
			a4 := -r.tlev[j]
			if y > 0 {
				a4 = r.tlev[j]
			}
			r.train(k, y, a4)
		} else {
			r.timingFree()
		}
		if j == 5 {
			r.riFrame()
		}
		return
	case v90rRd:
		// Rd-bar's symbols: the timing on its frequency
		r.timingFree()
		if k+1 >= r.framesAt && k%6 == 5 {
			r.renegFrames()
		}
		return
	case v90rFrames:
		r.fy[k%6] = y
		if k%6 == 5 {
			r.frame()
		}
		return
	}
	// after Jd': the equaliser still, the DIL measured
	if r.EvJdp > 0 {
		if r.dilOn && k >= r.dilStart && r.EvDil < V90rxDilRound {
			r.dilAdd(y)
		}
		r.timingFree()
		return
	}
	// TRN1d known up to its least length; after it our decisions
	if t >= trn1dMin {
		a = -r.tlev[k%6]
		if y > 0 {
			a = r.tlev[k%6]
		}
	}
	// each position's level as the equaliser gives it: the targets
	// follow, against the loudest's
	j := k % 6
	r.tmag[j] += 0.01 * (math.Abs(float64(y)) - r.tmag[j])
	mx := 0.0
	for _, m := range r.tmag {
		mx = max(mx, m)
	}
	for i, m := range r.tmag {
		r.tlev[i] = float32(float64(r.Level) * m / mx)
	}
	// once the timing has locked: the equaliser solved again on what
	// is known, then UINFO's spread in each interval
	if !r.EvReady && r.tN >= timLock && r.ls2N < v90rxLS {
		if r.ls2N == 0 {
			r.lsClear()
		}
		r.lsAdd(k, a)
		if r.ls2N++; r.ls2N == v90rxLS {
			r.solve()
			r.logf("equaliser solved again at symbol %d, timing %+.1f ppm", k, r.ppm())
			y = r.equalize(k, 0)
		}
	} else if !r.EvReady && r.ls2N == v90rxLS {
		r.usum[j] += math.Abs(float64(y))
		r.usq[j] += float64(y) * float64(y)
		r.un[j]++
		if r.un[0] >= noiseN/6 && r.un[5] >= noiseN/6 {
			r.EvReady = true
			r.logf("PCM receiver ready at symbol %d: noise %.2f", k, r.Noise())
		}
	}
	e := a - y
	r.train(k, y, a)
	r.errSum += float64(e) * float64(e)
	if r.errN++; r.errN == 512 {
		r.MSE = float32(r.errSum / float64(r.errN) / (float64(r.Level) * float64(r.Level)))
		if t < trn1dMin || r.EvJd == 0 {
			r.logf("equaliser mse %.4f (%.1f dB) at symbol %d, timing %+.1f ppm",
				r.MSE, -10*math.Log10(float64(r.MSE)+1e-12), k, r.ppm())
		}
		r.errSum, r.errN = 0, 0
	}
	r.decide(y)
}

// Levels returns the expected level of each Ucode in each frame
// interval (0: not to be used): the DIL's, or without one Lin (after
// TRN2d by the gain it showed in each interval).
func (r *V90Rx) Levels(lv *[6][128]float32) {
	for j := range 6 {
		for u := range 128 {
			if r.dilOn {
				lv[j][u] = 0
				if r.DilUsable[j][u] && r.DilLevel[j][u] > 0 {
					lv[j][u] = r.DilLevel[j][u]
				}
			} else {
				lv[j][u] = float32(r.Lin[u])
			}
			if r.EvTrn2 {
				lv[j][u] *= r.tGain[j]
			}
		}
	}
}

// Noise returns the noise (rms) on the data mode's decisions: UINFO's
// spread in each frame interval after TRN1d's least length, or the
// DIL's noise if more.
func (r *V90Rx) Noise() float32 {
	v := 0.0
	j := 0
	for ; j < 6; j++ {
		if r.un[j] < noiseN/6 {
			break
		}
		mu := r.usum[j] / float64(r.un[j])
		v += r.usq[j]/float64(r.un[j]) - mu*mu
	}
	nz := float32(math.Sqrt(float64(r.MSE))) * r.Level
	if j == 6 {
		nz = float32(math.Sqrt(max(v/6, 0)))
	}
	if r.dilOn && r.DilNoise > nz {
		return r.DilNoise
	}
	return nz
}

// Phase4 starts phase 4 on CPt's constellations (TRN2d, MP, Ed): Ri
// next. It returns false when they are not usable.
func (r *V90Rx) Phase4(cpt *V90Cp) bool {
	r.cptS = *cpt
	r.Levels(&r.lv4)
	if !r.conTrn.Init(cpt, cpt.Drn+8, &r.lv4) {
		return false
	}
	for u := range r.refLin {
		r.refLin[u] = int16(u + 1)
	}
	r.ref.Init(cpt, cpt.Drn+8, &r.refLin)
	r.con = &r.conTrn
	r.stage = v90rRi
	r.riRun = 0
	return true
}

// TimingOn tells that the receiver has the network's clock.
func (r *V90Rx) TimingOn() bool { return r.tOn }

// WaitSd tells that the receiver still waits for the digital modem's
// first signal, Sd.
func (r *V90Rx) WaitSd() bool { return r.stage == v90rWaitSd }

// Take puts up to len(b) data mode bits into b, oldest first. It
// returns how many.
func (r *V90Rx) Take(b []byte) int {
	m := 0
	for m < len(b) && r.qn > 0 {
		b[m] = r.q[r.qh]
		m++
		r.qh = (r.qh + 1) % v90rxQ
		r.qn--
	}
	return m
}

// DataCP sets CP's constellations for B1d and data (before Ed). It
// returns false when they are not usable.
func (r *V90Rx) DataCP(cp *V90Cp) bool { return r.conData.Init(cp, cp.Drn+20, &r.lv4) }

// DataCPNext sets, in the data mode, the CPu of our fast parameter
// exchange (V.92): its constellations for B1d and data after the
// exchange's Ed. It returns false when they are not usable.
func (r *V90Rx) DataCPNext(cp *V90Cp) bool {
	r.haveNext = r.conNext.Init(cp, cp.Drn+20, &r.lv4)
	return r.haveNext
}

// RenegWait makes Rd come next (our own rate renegotiation,
// 9.6.2.1/V.90), whatever the frames decode to until it comes.
func (r *V90Rx) RenegWait() {
	r.EvRd, r.EvRdBar, r.rdRun = false, false, 0
	r.EvTrn2, r.EvMp, r.EvMpAck, r.EvEd, r.EvB1d = false, 0, 0, false, false
	r.EvSuvd, r.EvCpd = 0, 0
	r.haveNext = false
}

// FpeWait makes Rf come next (our own fast parameter exchange,
// 9.9.2.1/V.92), the frames data until it comes.
func (r *V90Rx) FpeWait() {
	r.EvSuvd, r.EvCpd, r.EvMpAck, r.EvEd, r.EvB1d = 0, 0, 0, false, false
	r.haveNext = false
}

// DataMSE returns the mean square error of the data mode's decisions
// of late (16 bit scale).
func (r *V90Rx) DataMSE() float32 { return r.deMSE }

// PPM returns the codec's clock against the network's.
func (r *V90Rx) PPM() float64 { return r.ppm() }

// TPhase returns the phase that the timing loop has moved.
func (r *V90Rx) TPhase() float64 { return r.tPhase }

// riFrame takes a frame's signs in phase 4 before TRN2d: Ri, 8 frames
// of + + + - - - in a row, then the first frame of mostly its opposite,
// Ri-bar; TRN2d 24 symbols after it.
func (r *V90Rx) riFrame() {
	if r.EvRiBar {
		return
	}
	score := patScore(&r.rs, &riPat)
	if !r.EvRi {
		if score == 6 {
			r.riRun++
		} else {
			r.riRun = 0
		}
		if r.riRun >= 8 {
			r.EvRi = true
			r.riSeen = r.k
			r.logf("Ri at symbol %d", r.k-47)
		}
		return
	}
	switch {
	case score <= -4:
		r.EvRiBar = true
		r.ribarAt = r.k - 5
		r.framesAt = r.ribarAt + 24
		r.logf("Ri-bar at symbol %d, TRN2d from %d", r.ribarAt, r.framesAt)
	case score < 4:
		r.riRun = 0
		r.EvRi = false
		r.logf("Ri lost at symbol %d", r.k)
	}
}

// The sign patterns of Ri and Rd (+ + + - - -) and Rf (+ + - - + +).
var (
	riPat = [6]int{1, 1, 1, -1, -1, -1}
	rfPat = [6]int{1, 1, -1, -1, 1, 1}
)

// patScore returns how well the signs s match the pattern p (6: all,
// -6: its opposite).
func patScore(s *[6]bool, p *[6]int) int {
	score := 0
	for j, v := range s {
		if v {
			score += p[j]
		} else {
			score -= p[j]
		}
	}
	return score
}

// topLabels tells whether each label is of the two loudest points.
func topLabels(lab *[6]int) bool {
	for _, l := range lab {
		if l > 1 {
			return false
		}
	}
	return true
}

// rdFrame takes a data frame's labels and signs in the data mode: Rd, 8
// frames of + + + - - - (or its opposite) of each interval's loudest
// points in a row, then the first frame mostly the opposite, Rd-bar
// (9.6/V.90); TRN2d (or MP) 24 symbols after it.
func (r *V90Rx) rdFrame(s *[6]bool, lab *[6]int) {
	if r.EvRdBar {
		return
	}
	score, top := patScore(s, &riPat), topLabels(lab)
	if !r.EvRd {
		if top && (score == 6 || score == -6) && (r.rdRun == 0 || score == 6*r.rdPol) {
			r.rdPol = 1
			if score < 0 {
				r.rdPol = -1
			}
			if r.rdRun++; r.rdRun >= 8 {
				r.EvRd = true
				r.logf("Rd at symbol %d", r.k-47)
			}
		} else {
			r.rdRun = 0
		}
		return
	}
	switch {
	case score*r.rdPol <= -4:
		r.EvRdBar = true
		r.ribarAt = r.k - 5
		r.framesAt = r.ribarAt + 24
		r.stage = v90rRd
		r.logf("Rd-bar at symbol %d, TRN2d from %d", r.ribarAt, r.framesAt)
	case score*r.rdPol < 4:
		// (the frames before it were not data: Rd lost)
		r.rdRun = 0
		r.EvRd = false
		r.logf("Rd lost at symbol %d", r.k)
	}
}

// rfFrame takes a data frame's signs and labels against Rf
// (8.8.4/V.92): + + - - + + and - - + + - - in turn on the loudest
// points, 8 frames of it; then Rf-bar, the pattern a frame on (two
// frames alike); after its 4 frames the SUVd of a fast parameter
// exchange.
func (r *V90Rx) rfFrame(s *[6]bool, lab *[6]int) {
	if r.EvRfBar {
		if r.rfbarN++; r.rfbarN == 4 {
			// SUVd from cleared descrambler and signs
			r.FpeOn = true
			r.fscr, r.flast = 0, 0
			r.mpN, r.msr, r.mpFrame, r.edZero = 0, 0, 0, 0
			r.EvSuvd, r.EvCpd, r.EvMpAck, r.EvEd, r.EvB1d = 0, 0, 0, false, false
			r.EvRf, r.EvRfBar, r.rfRun = false, false, 0
			r.logf("FPE: SUVd from frame %d", r.frames+1)
		}
		return
	}
	score, top := patScore(s, &rfPat), topLabels(lab)
	pat := 0
	switch score {
	case 6:
		pat = 1
	case -6:
		pat = -1
	}
	if !r.EvRf {
		if top && pat != 0 && (r.rfRun == 0 || pat == -r.rfLast) {
			r.rfLast = pat
			if r.rfRun++; r.rfRun >= 8 {
				r.EvRf = true
				r.logf("Rf at frame %d", r.frames)
			}
		} else {
			r.rfRun = 0
		}
		return
	}
	switch {
	case top && pat != 0 && pat == r.rfLast:
		r.EvRfBar = true
		r.rfbarN = 1
		r.logf("Rf-bar at frame %d", r.frames)
	case top && pat == -r.rfLast:
		r.rfLast = pat
	default:
		r.EvRf, r.rfRun = false, 0
		r.logf("Rf lost at frame %d", r.frames)
	}
}

// renegFrames starts phase 4's frames again after Rd-bar
// (9.6.2.2/V.90): TRN2d, MP and Ed on CPt's constellations from cleared
// descrambler and signs, then B1d on the new CP's. The bits queued for
// the caller stay.
func (r *V90Rx) renegFrames() {
	r.Renegs++
	r.con = &r.conTrn
	r.frames, r.framesB1 = 0, 0
	r.fscr, r.flast = 0, 0
	r.TrnSym, r.TrnSymErr = 0, 0
	r.mpN, r.msr, r.mpFrame, r.edZero = 0, 0, 0, 0
	r.b1Err = 0
	r.FeSum, r.FeN = 0, 0
	r.EvTrn2, r.EvMp, r.EvMpAck, r.EvEd, r.EvB1d = false, 0, 0, false, false
	r.EvSuvd, r.EvCpd = 0, 0
	r.haveNext = false
	r.stage = v90rFrames
}

// mpBit takes a bit of MP (9.4.1.3/V.90): frame sync, then 86 bits
// (type 0) or 188. With V.92, SUVd (bit 18 set: 51 bits) or CPd.
func (r *V90Rx) mpBit(bit int) {
	r.msr = r.msr<<1 | uint32(bit)
	if r.mpN > 0 && r.V92 {
		r.mpb[r.mpN] = byte(bit)
		r.mpN++
		if r.mpN == 19 {
			r.mpLen = 0
			if bit != 0 {
				r.mpLen = 51
			}
		}
		if r.mpLen == 0 && r.mpN > 19 {
			r.mpLen = V92CpdLength(r.mpb[:r.mpN])
			if r.mpLen > v90rxSeq || (r.mpLen != 0 && r.mpLen < r.mpN) {
				r.mpN = 0
				return
			}
		}
		if r.mpLen != 0 && r.mpN == r.mpLen {
			r.mpN = 0
			r.v92Seq()
		}
		return
	}
	if r.mpN > 0 {
		r.mpb[r.mpN] = byte(bit)
		r.mpN++
		if r.mpN == 19 {
			r.mpLen = 86
			if bit != 0 {
				r.mpLen = 188
			}
		}
		if r.mpN == r.mpLen {
			r.mpN = 0
			var m V90Mp
			if !m.Parse(r.mpb[:r.mpLen]) {
				r.logf("MP with bad CRC at frame %d", r.frames)
				return
			}
			if r.EvMp == 0 || (m.Ack && r.EvMpAck == 0) {
				r.logf("MP%s at frame %d: type %d, upstream at most %d, mask %04x, trellis %d",
					map[bool]string{true: "'"}[m.Ack], r.frames, m.Type, m.RateMax*2400, m.RateMask, m.Trellis)
			}
			r.Mp = m
			r.EvMp++
			if m.Ack {
				r.EvMpAck++
			}
			r.mpFrame = r.frames
			r.edZero = 0
		}
		return
	}
	if r.msr&0x3FFFF == 0x3FFFE {
		for i := 0; i < 17; i++ {
			r.mpb[i] = 1
		}
		r.mpb[17] = 0
		r.mpN = 18
		r.mpLen = 0
	}
}

// v92Seq takes a whole SUVd (Table 31/V.92) or CPd (Table 30).
func (r *V90Rx) v92Seq() {
	b := r.mpb[:r.mpLen]
	ack := -1
	if r.mpLen == 51 {
		if frameCRCOK(b, 35) {
			ack = int(b[33])
			if r.EvSuvd == 0 || (ack != 0 && r.EvMpAck == 0) {
				r.logf("SUVd%s at frame %d", map[bool]string{true: "'"}[ack != 0], r.frames)
			}
			r.EvSuvd++
		}
	} else {
		var c V92Cpd
		if c.Parse(b) {
			ack = c.Ack
			if r.EvCpd == 0 || (ack != 0 && r.EvMpAck == 0) {
				r.logf("CPd%s at frame %d: %d bit/s, M %d, %d points, G %.5f, trellis %d, taps %v",
					map[bool]string{true: "'"}[ack != 0], r.frames, (c.Drn+17)*8000/6, c.M[0],
					2*c.Lc[0], c.G, 16<<c.Trellis, c.Len)
			}
			r.Cpd = c
			r.EvCpd++
		}
	}
	if ack < 0 {
		name := "CPd"
		if r.mpLen == 51 {
			name = "SUVd"
		}
		r.logf("%s with a bad CRC at frame %d", name, r.frames)
		return
	}
	if ack != 0 {
		r.EvMpAck++
	}
	r.mpFrame = r.frames
	r.edZero = 0
}

// nearest returns the index of the level in lev nearest to m (the first
// of equal distance).
func nearest(lev []float32, m float32) int {
	best, bd := 0, float32(math.MaxFloat32)
	for l, v := range lev {
		d := v - m
		if d < 0 {
			d = -d
		}
		if d < bd {
			bd, best = d, l
		}
	}
	return best
}

// frame decodes a data frame's values fy (5.4/V.90, Sr 0): each the
// nearest level, the labels the modulus encoder's R, the signs
// differentially, all D descrambled. TRN2d's first 340 frames are known
// (the equaliser follows them), after them the decisions; MP frames, Ed
// after an MP', B1d on CP's constellations.
func (r *V90Rx) frame() {
	cn := r.con
	data := cn == &r.conData
	known := cn == &r.conTrn && r.frames < 340 && r.Renegs == 0
	var out [6]int16
	if known {
		var one [48]byte
		for i := range one {
			one[i] = 1
		}
		r.ref.Push(one[:], false)
		r.ref.Pop(&out)
	}
	// data mode: a frame of silence (30 dB under the signal, a lost
	// packet of a SIP call) holds the receiver for it and the frames
	// after it
	if data {
		fp := float32(0)
		for _, v := range r.fy {
			fp += v * v
		}
		switch {
		case fp < 6e-3*r.DPow:
			r.gapHold = v90rxGapHold
		case r.gapHold > 0:
			r.gapHold--
		}
	}
	hold := data && r.gapHold > 0
	var s [6]bool
	var lab [6]int
	var R uint64
	A := uint64(1)
	for j := range 6 {
		y := r.fy[j]
		m := float32(math.Abs(float64(y)))
		bl := nearest(cn.Lev[j][:cn.M[j]], m)
		s[j] = y > 0
		lab[j] = bl
		R += uint64(bl) * A
		A *= uint64(cn.M[j])
		tg := -cn.Lev[j][bl]
		if s[j] {
			tg = cn.Lev[j][bl]
		}
		if known {
			o := out[j]
			u := int(o) - 1
			if o < 0 {
				u = int(-o) - 1
			}
			if byte(u) != cn.Ucode[j][bl] || (o > 0) != s[j] {
				r.TrnSymErr++
			}
			r.TrnSym++
			tg = -r.lv4[j][u]
			if o > 0 {
				tg = r.lv4[j][u]
			}
		}
		// TRN2d's second half: each interval's gain against the DIL's
		// levels
		if known && r.frames >= 170 {
			r.t2yr[j] += float64(y) * float64(tg)
			r.t2rr[j] += float64(tg) * float64(tg)
			r.t2yy[j] += float64(y) * float64(y)
			r.t2n++
		}
		if !hold {
			r.train(r.k-5+j, y, tg)
		}
		if data {
			if !hold {
				// each point's level follows its decisions
				cn.Lev[j][bl] += levMu * (m - cn.Lev[j][bl])
				r.deMSE += 0.0002 * ((tg-y)*(tg-y) - r.deMSE)
			}
			r.DPow += 0.0002 * (y*y - r.DPow)
		}
		r.FeSum += float64(tg-y) * float64(tg-y)
		r.FeN++
	}
	var d [48]byte
	for j := range 6 {
		sb := 0
		if s[j] {
			sb = 1
		}
		d[j] = byte(sb ^ r.flast)
		r.flast = sb
	}
	for i := 0; i < cn.K; i++ {
		d[6+i] = byte(R >> i & 1)
	}
	ones := 0
	for i := 0; i < cn.D; i++ {
		d[i] = byte(dsp.Descramble(&r.fscr, dsp.ScrGPC, int(d[i])))
		ones += int(d[i])
	}
	if data {
		r.dataFrame(cn, d[:cn.D], ones, &s, &lab)
		r.frames++
		return
	}
	if known && r.frames == 339 {
		// The DIL's levels come out a little high or low in some
		// intervals; TRN2d's random symbols show by how much: its
		// levels, the CP's and the decoder's, by each interval's
		// gain, the noise what is left about them.
		rest := 0.0
		for j := range 6 {
			g := 1.0
			if r.t2rr[j] > 0 {
				g = r.t2yr[j] / r.t2rr[j]
			}
			rest += r.t2yy[j] - r.t2yr[j]*g
			r.tGain[j] = float32(g)
			for u := range 128 {
				r.lv4[j][u] *= float32(g)
			}
			for l := 0; l < r.conTrn.M[j]; l++ {
				r.conTrn.Lev[j][l] *= float32(g)
			}
		}
		r.Trn2Noise = 0
		if rest > 0 && r.t2n > 0 {
			r.Trn2Noise = float32(math.Sqrt(rest / float64(r.t2n)))
		}
		r.EvTrn2 = true
		r.logf("TRN2d: %d of %d symbols wrong, noise %.2f, interval gains %.4f, timing %+.1f ppm",
			r.TrnSymErr, r.TrnSym, r.Trn2Noise, r.tGain, r.ppm())
	}
	// a renegotiation's TRN2d (if any: the decisions, on CPt's
	// points): the noise from the error over the same frames
	if r.Renegs > 0 && cn == &r.conTrn && r.frames == 339 {
		r.Trn2Noise = 0
		if r.FeN > 0 {
			r.Trn2Noise = float32(math.Sqrt(r.FeSum / float64(r.FeN)))
		}
		r.EvTrn2 = true
		r.logf("renegotiation's TRN2d (or MP): noise %.2f, timing %+.1f ppm", r.Trn2Noise, r.ppm())
	}
	// (TRN2d's noise from its second half)
	if r.frames == 169 || r.frames == 339 {
		r.FeSum, r.FeN = 0, 0
	}
	for i := 0; i < cn.D; i++ {
		r.mpBit(int(d[i]))
	}
	// Ed: the 2 frames after an MP' sequence's last are zeros
	if r.edCheck(ones) {
		r.EvEd = true
		r.con = &r.conData
		r.fscr, r.flast = 0, 0
		r.FeSum, r.FeN = 0, 0
		r.logf("Ed at frame %d, B1d next (D %d)", r.frames, r.conData.D)
	}
	r.frames++
}

// edCheck counts the frames of zeros after the last MP' (or SUVd',
// CPd'). It tells when the second is in: Ed.
func (r *V90Rx) edCheck(ones int) bool {
	if r.EvMpAck == 0 || r.mpN != 0 || r.frames != r.mpFrame+1+r.edZero {
		return false
	}
	if ones > 2 {
		r.edZero = 0
		return false
	}
	r.edZero++
	return r.edZero == 2
}

// dataFrame takes the D descrambled bits d of a data mode frame (with
// ones of them set, and its signs and labels): B1d's 48 frames of ones,
// then the bits for Take, the Rd and Rf patterns, and the sequences of
// a fast parameter exchange.
func (r *V90Rx) dataFrame(cn *V90Con, d []byte, ones int, s *[6]bool, lab *[6]int) {
	if r.framesB1 >= 48 && r.FpeOn {
		// a fast parameter exchange's SUVd, CPd, Ed
		for _, bit := range d {
			r.mpBit(int(bit))
		}
		if r.edCheck(ones) {
			r.EvEd = true
			r.FpeOn = false
			r.fscr, r.flast = 0, 0
			r.framesB1, r.b1Err = 0, 0
			if r.haveNext {
				// B1d on our CPu's
				r.conData = r.conNext
				r.haveNext = false
			}
			r.logf("FPE: Ed at frame %d, B1d next (D %d)", r.frames, r.conData.D)
		}
		return
	}
	if r.framesB1 >= 48 {
		// Rd: no bits from it on (circuit 104 clamped); Rf (V.92)
		// likewise
		if r.rdFrame(s, lab); r.EvRd {
			return
		}
		if r.V92 {
			if r.rfFrame(s, lab); r.EvRf {
				return
			}
		}
		for _, bit := range d {
			if r.qn == v90rxQ {
				// (the caller is not taking them)
				r.qh = (r.qh + 1) % v90rxQ
				r.qn--
			}
			r.q[(r.qh+r.qn)%v90rxQ] = bit
			r.qn++
		}
		return
	}
	// B1d: 48 frames of ones
	r.b1Err += cn.D - ones
	if r.framesB1++; r.framesB1 == 48 {
		r.EvB1d = true
		mse := 0.0
		if r.FeN > 0 {
			mse = r.FeSum / float64(r.FeN) / (float64(r.Level) * float64(r.Level))
		}
		r.logf("B1d: %d bit errors in 48 frames of %d bits, mse %.6f, timing %+.1f ppm", r.b1Err, cn.D, mse, r.ppm())
	}
}

// cpMasks sets the constellations of cp from each interval's Ucodes,
// pts[i][:n[i]]: one for each distinct set.
func cpMasks(cp *V90Cp, pts *[6][128]int, n *[6]int) {
	cp.NCon = 0
	cp.Mask = [6][128]byte{}
	for i := range 6 {
		var mk [128]byte
		for m := 0; m < n[i]; m++ {
			mk[pts[i][m]] = 1
		}
		j := 0
		for j < cp.NCon && cp.Mask[j] != mk {
			j++
		}
		if j == cp.NCon {
			cp.Mask[cp.NCon] = mk
			cp.NCon++
		}
		cp.Con[i] = j
	}
}

// cpCommon returns the parts of a CP that our designs share: Sr 0 (no
// shaping), look-ahead 0, every upstream rate.
func cpCommon(law g711.Law) V90Cp {
	cp := V90Cp{RateMask: 0x1FFF}
	if law == g711.ALaw {
		cp.Alaw = 1
	}
	return cp
}

// cpPower returns the power of cp's constellations (Table 15/V.90) at
// D bits, -1 when they can't carry them.
func cpPower(cp *V90Cp, D int, lin *[128]int16, lv *[6][128]float32) float64 {
	var c V90Con
	if !c.Init(cp, D, lv) {
		return -1
	}
	return c.Power(lin)
}

// DBm0 returns the level of the power pw in dBm0: 0 dBm0 is 3.17 dB
// (A-law 3.14) below the sine at G.711's overload.
func DBm0(law g711.Law, pw float64) float64 {
	r := RMS0(law)
	return 10 * math.Log10(pw/(r*r)+1e-30)
}

// RMS0 returns the rms of 0 dBm0 in the 16 bit scale of law.
func RMS0(law g711.Law) float64 {
	if law == g711.ALaw {
		return 32768 / math.Sqrt2 / math.Pow(10, 3.14/20)
	}
	return 32636 / math.Sqrt2 / math.Pow(10, 3.17/20)
}

// V90ADesignCPT designs CPt (8.5.2/V.90): in each interval the Ucodes
// nearest L, 3 L, 5 L and 7 L (8 levels with the signs, evenly apart;
// 21 L^2 the power), L lowered until the power is within limit (rms, 16
// bit scale). lv is the level of each Ucode at our receiver (0: not to
// be used). It returns false when there is no such set.
func V90ADesignCPT(cp *V90Cp, law g711.Law, lin *[128]int16, lv *[6][128]float32, limit float64, logf func(string, ...any)) bool {
	L, pw := 0.89*limit/math.Sqrt(21), -1.0
	var pts [6][128]int
	var n [6]int
	*cp = cpCommon(law)
	cp.Drn = 10 // D 18: K 12, S 6, 24000 bit/s
	for tries := 0; tries < 40; tries, L = tries+1, L*0.97 {
		for i := range 6 {
			n[i] = 0
			for t := 1; t <= 7; t += 2 {
				best := -1
				target := float64(t) * L
				for u := 1; u < 128; u++ {
					if lv[i][u] > 0 && (n[i] == 0 || u > pts[i][n[i]-1]) &&
						(best < 0 || math.Abs(float64(lin[u])-target) < math.Abs(float64(lin[best])-target)) {
						best = u
					}
				}
				if best < 0 {
					return false
				}
				pts[i][n[i]] = best
				n[i]++
			}
		}
		cpMasks(cp, &pts, &n)
		pw = cpPower(cp, 18, lin, lv)
		if pw >= 0 && pw <= limit*limit {
			break
		}
	}
	if pw < 0 || pw > limit*limit {
		return false
	}
	logf("CPt: Ucodes %d %d %d %d (interval 0), %d constellations, %.1f dBm0",
		pts[0][0], pts[0][1], pts[0][2], pts[0][3], cp.NCon, DBm0(law, pw))
	return true
}

// V90ADesignCP designs CP (8.5.2/V.90): in each interval, from the
// least level of half the spacing (10 noise) up, each next point the
// spacing above the last; then the largest point of the interval whose
// largest is loudest dropped until the power is within limit and twice
// CPt's power; K the most the points carry (up to 36), as Jd's rates
// allow (bit 0: K 15, 28000 bit/s). It returns false when there is no
// such set.
func V90ADesignCP(cp *V90Cp, law g711.Law, lin *[128]int16, lv *[6][128]float32, noise, limit, cptPower float64, jdRates uint32, logf func(string, ...any)) bool {
	dmin, most := 10*noise, min(limit*limit, cptPower*1.99)
	var pts [6][128]int
	var n [6]int
	*cp = cpCommon(law)
	cp.CP = 1
	for i := range 6 {
		last := float32(0)
		// (the levels rise with the Ucode)
		for u := 1; u < 128; u++ {
			l := lv[i][u]
			if l <= 0 {
				continue
			}
			if n[i] > 0 && float64(l-last) < dmin || n[i] == 0 && float64(l) < dmin/2 {
				continue
			}
			pts[i][n[i]] = u
			n[i]++
			last = l
		}
		if n[i] < 2 {
			return false
		}
	}
	pw, K := -1.0, 0
	for {
		bits := 0.0
		for i := range 6 {
			bits += math.Log2(float64(n[i]))
		}
		K = min(int(math.Floor(bits+1e-9)), 36)
		for K >= 15 && jdRates>>(K-15)&1 == 0 {
			K--
		}
		if K < 15 {
			logf("CP: M %v at spacing %.0f carry %.1f bits, 15 at least", n, dmin, bits)
			return false
		}
		cp.Drn = K - 14
		cpMasks(cp, &pts, &n)
		pw = cpPower(cp, K+6, lin, lv)
		if pw >= 0 && pw <= most {
			break
		}
		// the loudest largest point goes
		j := 0
		for i := 1; i < 6; i++ {
			if lin[pts[i][n[i]-1]] > lin[pts[j][n[j]-1]] {
				j = i
			}
		}
		if n[j]--; n[j] < 2 {
			return false
		}
	}
	logf("CP: D %d (%d bit/s), M %v, %d constellations, spacing %.0f, %.1f dBm0 (CPt %.1f)",
		K+6, (K+6)*8000/6, n, cp.NCon, dmin, DBm0(law, pw), DBm0(law, cptPower))
	return true
}

// v90Limits is Table 15/V.90: the most rms of the analogue modem's
// constellations (16 bit scale) for each code of INFO0d's most power.
var v90Limits = [32]int16{
	15124, 14276, 13480, 12724, 12012, 11340, 10708, 10108,
	9544, 9008, 8504, 8028, 7580, 7156, 6756, 6380, 6020, 5684,
	5368, 5068, 4784, 4516, 4264, 4024, 3800, 3588, 3388, 3196,
	3020, 2852, 2692, 2540,
}

// V90Limit returns the most rms of the constellations for the code m of
// INFO0d's most power (Table 15/V.90).
func V90Limit(m int) float64 { return float64(v90Limits[min(max(m, 0), 31)]) }
