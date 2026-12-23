// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"sync/atomic"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

// V.92's PCM upstream, the digital modem (V.92 clauses 8 and 9), as
// dsp/v92.cpp of the C++ modem. After an INFO1a that asks for PCM
// upstream the two modems go through phase 3 (9.5/V.92) and phase 4
// (9.6/V.92) of V.92 on the network's 8000 Hz samples.
//
// The analogue modem's signals are PAM symbols, one per sample. The
// receiver finds Ru and Su by their period of 6 symbols and their
// reversals, and the two TRN1u by their known scrambled sequence: the
// correlation with it gives the symbol (and, for the second TRN1u, the
// data frame) alignment. A decision feedback equalizer is fitted to
// TRN1u by least squares and follows the signal by its decisions.
//
// Our CPd gives the analogue modem a precoder, and when the design
// works out a prefilter too (6.4.2/V.92): its points are then G.711
// levels, and the receiver reads the level at a delay. The upstream
// rate comes from the fit's error, with a margin. The trellis code is
// decoded with a Viterbi decoder on the pairs of symbols. A B1u that
// does not come through, or a failure before data, retrains to V.34
// upstream.
//
// The details are in v92data.go (the data mode receiver),
// v92design.go (CPd and the prefilter) and v92tx.go (the transmitter).

// The events of V92Up.Sample.
const (
	V92None    = iota
	V92Connect // the data mode is up
	V92Fail    // the start-up, a renegotiation or a fast parameter exchange failed
	V92Retrain // the analogue modem's tone A
	V92Reneg   // data again after a rate renegotiation
)

// The sizes of the receiver.
const (
	v92Buf     = 16384 // received samples kept
	v92EqF     = 32    // feed forward taps
	v92EqPre   = 8     // of them, ahead of the main tap
	v92EqB     = 16    // feedback taps
	v92EqN     = v92EqF + v92EqB
	v92VT      = 24   // the Viterbi decoder's delay, trellis frames
	v92DR      = 4096 // decisions kept
	v92ChPre   = 24   // the channel estimate's taps ahead of the main one
	v92ChPost  = 40   // and after it
	v92Ch      = v92ChPre + 1 + v92ChPost
	v92PfW     = 64    // the prefilter's taps
	v92PfB     = 32    // the precoder's taps with the prefilter
	v92PfFit   = 3584  // TRN2u symbols for the channel
	v92SlipMin = 0.001 // the timing slip (samples) a new prefilter is for
	v92PfF     = 9     // the receiver's taps around the delay
	v92PfXR    = 256   // the precoder's outputs rebuilt
	trnNC      = 1024  // TRN1u symbols correlated
	trnNT      = 1536  // TRN1u symbols of the least squares fit
	toneMinE   = 6e4   // a block of 6 samples at -34 dBm0
	toneW      = 12    // the tone detector's window
	toneGap    = 6     // the gap between two windows for a reversal
)

// The states of the receiver.
const (
	v92rRu     = iota // Ru and its reversal
	v92rMD            // MD
	v92rTrn1          // TRN1u: the equalizer is trained
	v92rJa            // Ja
	v92rQuiet         // the analogue modem waits for Jd
	v92rSu            // Su, Su-bar, Su: the phase
	v92rSuBar         //
	v92rSu2           // Su until Jp, then Su-bar
	v92rTrn1b         // the second TRN1u: the data frame alignment
	v92rCPt           // TRN1u, CPt, E1u
	v92rTrn2          // TRN2u, SUVu, CPu, E2u
	v92rData          // B1u and data
	v92rRnRu          // a rate renegotiation: Ru and its reversal
	v92rRnWait        // Ru-bar, until TRN2u
)

// V92UpOpts are the choices of V92Up (the C++ modem's DSP_V92_
// variables). The zero value is the default.
type V92UpOpts struct {
	NoPrecode   bool    // no precoder without the prefilter
	NoPrefilter bool    // no prefilter design
	NoSlip      bool    // no new design for the analogue modem's timing slip
	Trellis     int     // 0: the 64 state code; 16 or 32; -1: 64, not decoded
	FixDrn      int     // test: this upstream rate (drn), 0 none
	Margin      float64 // the rate's margin, 0 for the default
	RenegMs     int     // test: our renegotiation this far into data
	RenegDrn    int     // and the rate it asks for
	FpeMs       int     // test: our fast parameter exchange this far into data
	FpeDrn      int     // and the rate it asks for
	LoseE2u     bool    // test: the E2u of the first fast parameter exchange is lost
}

// v92E2uLost tells that the test E2u was lost one time already.
var v92E2uLost atomic.Bool

// v92TrnRef is TRN1u: scrambled ones from a cleared scrambler, +1 for 0.
var v92TrnRef = func() (r [trnNT]int8) {
	var s uint32
	for m := range r {
		r[m] = 1
		if dsp.Scramble(&s, dsp.ScrGPA, 1) != 0 {
			r[m] = -1
		}
	}
	return r
}()

// V92Up is the digital modem's side of V.92's PCM upstream: phases 3 and
// 4 and the data mode, after INFO1a.
type V92Up struct {
	opts V92UpOpts
	law  g711.Law
	// Ia is INFO1a's PCM upstream fields.
	Ia V92Info1a
	// GetBits and PutBits are the link's data bits; Logf the messages.
	GetBits func([]byte)
	PutBits func([]byte)
	Logf    func(format string, args ...any)

	// the analogue modem's negative data points a step out, and the
	// first symbols' grid mse that tells it
	negStep, nsN    int
	nsOdd, nsEven   float32
	drnCap          int // the rate's most after a renegotiation down, 0 none
	pqOn            bool
	pqEq, pqEd      float32
	pqX             [V92PMax]float64
	pqXr            [V92PMax]float64 // the precoder's outputs rebuilt
	pqXs0           int
	pqXok           bool
	n               int  // samples since the start
	Connected       bool // the data mode is up
	frames          PcmFrames
	tx              V90Tx
	tstep, tstepAt  int
	Cpt, Cpu        V90Cp // the analogue modem's CPt and CPu
	cpdSent, cpdAt  int
	Cpd             V92Cpd // ours
	rx              int
	buf             [v92Buf]float32
	th              [32]float32 // the period 6 tones and their reversals
	tbh             [32]dsp.Cplx
	tcoh            [32]bool
	toneN, toneMiss int
	revN, revHold   int
	revMin          float32
	revCand, revAt  int
	taG             dsp.Goertzel // tone A
	taE             float32
	taBlocks        int
	revs            int      // reversals of Su so far
	suRef           dsp.Cplx // Su's phase
	suBack          int
	// the equalizer
	f       [v92EqF]float64
	b       [v92EqB]float64
	dh      [v92EqB]float32 // past decisions, newest first
	dring   [v92DR]float32  // the decisions, by symbol
	t0      int             // the sample of TRN1u's first symbol
	eqL     int             // the sample of symbol 0's main tap
	sym     int             // the next symbol to equalize
	trained bool
	pr      float32 // received power
	mse     float64
	mdDone  bool
	mseTrn  float32
	// bits
	lastD                   int
	dscr                    uint32
	order                   int // TRN2u: 0 the sign bit first
	dscr2                   [2]uint32
	ones2                   [2]int
	syn                     SyncFrames
	gotJa, gotCpt, gotE1u   bool
	gotSuvu, gotCpu, gotAck bool
	gotE2u                  bool
	frameZero               int
	cptSym, seqSym          int
	dil                     V90DilDesc
	upMask                  uint32 // the analogue modem's rates, bit 0: 24000
	e2uSym                  int
	// rate renegotiation
	rn          bool
	RnReq       bool // we start one
	rnSent      bool
	rnTxInit    bool
	cpdNew      bool
	rnTrn, rnAt int
	renegs      int
	rnSilence   bool
	rnWaitSuv2  bool
	rnSuv2      bool
	rnRxd       bool
	// fast parameter exchange (9.9/V.92)
	fpe, fpeReq, fpeRf, fpeSw, fpeTxInit bool
	fpeRx                                int // 1 RM, 2 RM', 3 SUVu to E2u, 4 FB1u, 5 B1u
	fpeRm, fpeFb                         int
	fpeSuv, fpeB1                        int
	dsn, ddn                             int // data symbols in, decided
	cpdFpe, cpdOld                       V92Cpd
	fpes                                 int
	fpeAt                                int
	fpeNone                              bool
	fpeDrn                               int
	fpeTestAt                            int
	loseE2u                              bool
	rnDrn                                int
	rnTestAt                             int
	connectN                             int
	rnLow, rnHigh                        int
	rnLast                               int
	marginUsed                           float64
	// data mode
	bFrozen   bool
	trellisOn bool
	tu        [4]float32
	vit       *Viterbi4d
	vi        int
	dk        [12]int
	dprev     int
	dframes   int
	derrs     int
	dfar      int
	b1Bad     bool
	b1z       [48]int
	dmse      float64
	// the prefilter design
	pfOk       bool
	Plain      bool // no prefilter nor trellis decoding
	pf         bool // our CPd has the prefilter
	PfOn       bool // data mode: the receiver reads the levels
	ch         [v92Ch]float64
	pfW        [v92PfW]float64
	pfB        [v92PfB]float64
	pfZ2       [v92PfW]int16
	pfP1       [v92PfB]int16
	pfG        float64
	pfD        int
	pfCd       float64
	pfNoise    float64
	PfEcho     float64 // our echo's rms before the network codec
	PfEchoRes  float64 // what the canceller leaves of it
	pfS0       int
	pfEqL      int
	pfLev      [128]int16
	pfGap      [20]int
	pfMseg     [20]float64
	dmseG      float64
	pfF        [v92PfF]float64
	pfXr       [v92PfXR]float64
	pfRst      int
	fpeEo      float64
	fpeEn      float64
	fpeEarly   bool
	pfRw       [v92PfW]float64
	pfRb       [v92PfB]float64
	pfRcd      float64
	pfLn       [v92PfXR]float64
	pfDch      [v92Ch]float64
	slUU, slUD float64
	slDD, slUE float64
	slDE, slEE float64
	slN        int
	slGm       float64
	slBase     float64
	slG1       float64
	slTau1     float64
	slX1       float64
	slT1       int
	fpeSlip    bool
	pfNew      bool
	pfNewAt    int
	slips      int
	slipOk     bool
}

// logf sends a message to Logf.
func (u *V92Up) logf(format string, args ...any) {
	if u.Logf != nil {
		u.Logf("v92: "+format, args...)
	}
}

// Init starts the digital modem's side after INFO1a: the receiver
// waits for Ru.
//
//   - law: the network's G.711 law.
//   - ia: INFO1a's PCM upstream fields.
//   - opts: the choices.
func (u *V92Up) Init(law g711.Law, ia *V92Info1a, opts V92UpOpts) {
	get, put, logf, vit := u.GetBits, u.PutBits, u.Logf, u.vit
	seq := u.frames.Seq
	*u = V92Up{GetBits: get, PutBits: put, Logf: logf, vit: vit}
	if u.vit == nil {
		u.vit = NewViterbi4d(v92VT)
	}
	u.frames = PcmFrames{Host: u, Seq: seq[:0]}
	u.opts = opts
	u.law = law
	u.Ia = *ia
	u.tx.Init(law, ia.UInfo)
	u.tx.V92 = true
	// back to the phase of the first TRN1u after Su-bar's half symbol
	u.tx.JpFrac = 0x8000
	u.rx = v92rRu
	u.syn.Init(SyncDil92, SyncFrameMax)
	u.taG.Init(2400, 64, 8000)
	u.pfOk = !opts.NoPrefilter
	u.slipOk = !opts.NoSlip
	u.loseE2u = opts.LoseE2u && !v92E2uLost.Load()
	u.logf("PCM upstream: filter sections %d, coefficients %d (%d each), MD %d, UINFO %d",
		ia.Sections, ia.Ltot, ia.Lmax, ia.MD, ia.UInfo)
}

// SetClock sets the symbol clock of the line and the start of QTS on it
// for our PCM signals (V90Tx.SetClock).
func (u *V92Up) SetClock(clock *int, base int) { u.tx.SetClock(clock, base) }

// SetPlain makes the design go without the prefilter (a retry after one
// with the prefilter failed).
func (u *V92Up) SetPlain() {
	u.Plain = true
	u.pfOk = false
}

// Sample runs one network sample. It returns the sample to send and a
// V92 event.
//
//   - x: the received sample, linear.
func (u *V92Up) Sample(x int16) (int16, int) {
	u.rxSample(float32(x))
	ev := u.txStep()
	y := u.tx.Sample()
	u.n++
	return y, ev
}

// ECTrain tells that the echo canceller may train: we send, and the
// analogue modem is silent (Sd to Jd).
func (u *V92Up) ECTrain() bool {
	return u.rx == v92rQuiet && u.tstep >= 2 && u.tx.Seg >= V90Sd && u.tx.Seg <= V90Jd
}

// RateTx returns our downstream rate (CPu's) in bit/s.
func (u *V92Up) RateTx() int { return (u.Cpu.Drn + 20) * 8000 / 6 }

// RateRx returns the upstream rate (our CPd's) in bit/s.
func (u *V92Up) RateRx() int { return (u.Cpd.Drn + 17) * 8000 / 6 }

// at returns received sample i.
func (u *V92Up) at(i int) float32 { return u.buf[i&(v92Buf-1)] }

// solveLS solves A w = v by Gaussian elimination with partial pivoting,
// in place (A is dim by dim). It returns false for a singular A.
func solveLS(A, v, w []float64, dim int) bool {
	for i := 0; i < dim; i++ {
		p := i
		for k := i + 1; k < dim; k++ {
			if math.Abs(A[k*dim+i]) > math.Abs(A[p*dim+i]) {
				p = k
			}
		}
		if math.Abs(A[p*dim+i]) < 1e-12 {
			return false
		}
		if p != i {
			for j := 0; j < dim; j++ {
				A[i*dim+j], A[p*dim+j] = A[p*dim+j], A[i*dim+j]
			}
			v[i], v[p] = v[p], v[i]
		}
		for k := i + 1; k < dim; k++ {
			m := A[k*dim+i] / A[i*dim+i]
			if m == 0 {
				continue
			}
			for j := i; j < dim; j++ {
				A[k*dim+j] -= m * A[i*dim+j]
			}
			v[k] -= m * v[i]
		}
	}
	for i := dim - 1; i >= 0; i-- {
		s := v[i]
		for j := i + 1; j < dim; j++ {
			s -= A[i*dim+j] * w[j]
		}
		w[i] = s / A[i*dim+i]
	}
	return true
}

// train finds TRN1u's first symbol from about start on, in [lo, hi], by
// the correlation with the known sequence, and fits the equalizer to it
// by least squares. It returns false when there is no fit.
func (u *V92Up) train(start, lo, hi int) bool {
	ref := &v92TrnRef
	A := make([]float64, v92EqN*v92EqN)
	var v, w, phi [v92EqN]float64
	best, c0 := 0.0, 0.0
	bl := lo
	for l := lo; l <= hi; l++ {
		c := 0.0
		for m := 0; m < trnNC; m++ {
			c += float64(u.at(start+l+m) * float32(ref[m]))
		}
		if math.Abs(c) > math.Abs(best) {
			best, bl = c, l
		}
	}
	for m := 0; m < trnNC; m++ {
		x := float64(u.at(start + bl + m))
		c0 += x * x
	}
	u.eqL = start + bl
	u.logf("TRN1u at %+d (of %d..%d): main tap %.0f, %.0f%% of the power",
		bl, lo, hi, best/trnNC, 100*best*best/(trnNC*c0+1))
	for s := 40; s < trnNT; s++ {
		base := u.eqL + s - v92EqPre
		for i := 0; i < v92EqF; i++ {
			phi[i] = float64(u.at(base + i))
		}
		for j := 0; j < v92EqB; j++ {
			phi[v92EqF+j] = -float64(ref[s-1-j])
		}
		for i := 0; i < v92EqN; i++ {
			row := A[i*v92EqN : (i+1)*v92EqN]
			for j := range row {
				row[j] += phi[i] * phi[j]
			}
			v[i] += phi[i] * float64(ref[s])
		}
	}
	// a little ridge, by column
	for i := 0; i < v92EqN; i++ {
		A[i*v92EqN+i] *= 1 + 1e-6
	}
	if !solveLS(A, v[:], w[:], v92EqN) {
		u.logf("no equalizer")
		return false
	}
	copy(u.f[:], w[:v92EqF])
	copy(u.b[:], w[v92EqF:])
	e2 := 0.0
	for s := 40; s < trnNT; s++ {
		y := 0.0
		base := u.eqL + s - v92EqPre
		for i := 0; i < v92EqF; i++ {
			y += u.f[i] * float64(u.at(base+i))
		}
		for j := 0; j < v92EqB; j++ {
			y -= u.b[j] * float64(ref[s-1-j])
		}
		d := float64(ref[s]) - y
		e2 += d * d
	}
	u.mseTrn = float32(e2 / (trnNT - 40))
	u.logf("equalizer fitted, mse %.5f (%.1f dB)", u.mseTrn, -10*math.Log10(float64(u.mseTrn)+1e-9))
	// on from the end of the fit, with its decisions
	for j := 0; j < v92EqB; j++ {
		u.dh[j] = float32(ref[trnNT-1-j])
	}
	u.sym = trnNT
	u.lastD = b2i(ref[trnNT-1] < 0)
	u.dscr = 0
	for s := trnNT - 24; s < trnNT; s++ {
		d := b2i(ref[s] < 0)
		dsp.Descramble(&u.dscr, dsp.ScrGPA, d^b2i(ref[s-1] < 0))
	}
	u.mse = float64(u.mseTrn)
	u.trained = true
	return true
}

// b2i returns 1 for true, else 0.
func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// equalize returns the equalizer's output for symbol s: the feed forward
// taps on the samples around eqL + s less the feedback of the past
// decisions. With the prefilter: the few taps at the delay on the
// samples, less what is left of the symbols before B1u.
func (u *V92Up) equalize(s int) float32 {
	y := 0.0
	if u.PfOn {
		if s == u.pfRst {
			u.pfReset(s)
		}
		if s == u.pfNewAt && u.pfNew {
			// the design for the slip, from B1u on
			u.pfRxTake()
			u.pfNew = false
			u.logf("the new prefilter and precoder at symbol %d", s)
		}
		for i := 0; i < v92PfF; i++ {
			y += u.pfF[i] * u.pfSample(s+u.pfD+i-v92PfF/2)
		}
		return float32(y)
	}
	base := u.eqL + s - v92EqPre
	for i := 0; i < v92EqF; i++ {
		y += u.f[i] * float64(u.at(base+i))
	}
	for i := 0; i < v92EqB; i++ {
		y -= u.b[i] * float64(u.dh[i])
	}
	return float32(y)
}

// adapt runs LMS on symbol s's taps; the feedback taps too unless the
// precoder has them (bFrozen).
//
//   - err: the decision less the output.
//   - mu: the step (over the received power for the feed forward taps).
func (u *V92Up) adapt(s int, err, mu float32) {
	if u.PfOn {
		ge := float64(mu) / (v92PfF*float64(u.pr) + 1) * float64(err)
		for i := 0; i < v92PfF; i++ {
			u.pfF[i] += ge * u.pfSample(s+u.pfD+i-v92PfF/2)
		}
		return
	}
	base := u.eqL + s - v92EqPre
	ge := float64(mu) / (v92EqF*float64(u.pr) + 1) * float64(err)
	for i := 0; i < v92EqF; i++ {
		u.f[i] += ge * float64(u.at(base+i))
	}
	if !u.bFrozen {
		ge = float64(mu) / v92EqB * float64(err)
		for i := 0; i < v92EqB; i++ {
			u.b[i] -= ge * float64(u.dh[i])
		}
	}
}

// push puts decision t into the past decisions, newest first.
func (u *V92Up) push(t float32) {
	copy(u.dh[1:], u.dh[:v92EqB-1])
	u.dh[0] = t
}

// cplxPow returns |z|^2.
func cplxPow(z dsp.Cplx) float32 { return z.Re*z.Re + z.Im*z.Im }

// toneSample runs the tone detector on sample x (sample n): a sliding
// DFT of 12 samples at 1333 Hz, and the phase reversals in the gap
// between two of its windows. Ru's reversal moves the receiver to MD or
// TRN1u (in a renegotiation to the wait for TRN2u); Su's, Su-bar's and
// the second Su's to the second TRN1u.
func (u *V92Up) toneSample(x float32) {
	c6 := [6]float32{1, 0.5, -0.5, -1, -0.5, 0.5}
	s6 := [6]float32{0, -0.8660254, -0.8660254, 0, 0.8660254, 0.8660254}
	n := u.n
	k, h := n%6, n&31
	var bb dsp.Cplx
	var e, r float32
	u.th[h] = x
	for j := 0; j < toneW; j++ {
		v := u.th[(n-j)&31]
		w := v - u.th[(n-j-6)&31]
		kk := (k - j + 12) % 6
		bb.Re += v * c6[kk]
		bb.Im += v * s6[kk]
		e += v * v
		r += w * w
	}
	u.tbh[h] = bb
	// |B|^2 is E W / 2 for a sine of period 6. Su may have Sd's shape
	// instead (mostly 4000 Hz): while we send Jd, any signal of period
	// 6 with some energy at 1333 Hz is one.
	p := cplxPow(bb)
	coh := e > toneMinE*2 && (p > 0.6*e*toneW/2 ||
		(u.tx.Seg == V90Jd && r < 0.02*e && p > 0.08*e*toneW/2))
	u.tcoh[h] = coh
	if coh {
		u.toneN++
		u.toneMiss = 0
	} else if u.toneMiss++; u.toneMiss > 12 {
		u.toneN = 0
	}
	if u.revHold > 0 {
		u.revHold--
	}
	// Su, Su-bar, Su: each period against Su's phase (a Su-bar of 24
	// symbols is too short for the windows and their gap)
	if u.rx == v92rSu || u.rx == v92rSuBar || u.rx == v92rSu2 {
		var b6 dsp.Cplx
		var e6 float32
		for j := range 6 {
			v := u.th[(n-j)&31]
			kk := (k - j + 12) % 6
			b6.Re += v * c6[kk]
			b6.Im += v * s6[kk]
			e6 += v * v
		}
		var d float32
		if e6 > toneMinE && cplxPow(b6) > 0.04*e6*3 {
			d = (b6.Re*u.suRef.Re + b6.Im*u.suRef.Im) /
				float32(math.Sqrt(float64(cplxPow(b6)*cplxPow(u.suRef)+1e-9)))
		}
		if u.rx == v92rSuBar {
			u.suBack = count(d > 0.5, u.suBack)
		} else {
			u.suBack = count(d < -0.7, u.suBack)
		}
		switch {
		case u.rx == v92rSu && u.suBack >= 6:
			u.revs = 1
			u.rx = v92rSuBar
			u.revAt = n - 8
			u.logf("Su reversal at %d", u.revAt)
		case u.rx == v92rSuBar && u.suBack >= toneW:
			u.revs = 2
			u.rx = v92rSu2
			u.revAt = n - toneW - 2
			// the Su after it may be at another phase
			u.suRef = b6
			u.logf("Su-bar reversal at %d", u.revAt)
		case u.rx == v92rSu2 && u.suBack >= 6:
			// after our Jp: Su-bar of 24 symbols, then TRN1u
			u.revs = 3
			u.rx = v92rTrn1b
			u.revAt = n - 8
			u.t0 = u.revAt + 24
			u.logf("Su reversal after Jp at %d", u.revAt)
		default:
			return
		}
		// the windows' view of them is not another
		u.suBack, u.revN, u.revHold = 0, 0, 48
		return
	}
	// a reversal between the windows
	var d float32
	o := (n - toneW - toneGap) & 31
	if coh && u.tcoh[o] {
		ob := u.tbh[o]
		d = (bb.Re*ob.Re + bb.Im*ob.Im) /
			float32(math.Sqrt(float64(cplxPow(bb)*cplxPow(ob)+1e-9)))
	}
	if d < -0.7 && u.revHold == 0 {
		if u.revN == 0 || d < u.revMin {
			u.revMin = d
			u.revCand = n - toneW - toneGap/2 + 1
		}
		u.revN++
		return
	}
	if u.revN == 0 {
		return
	}
	// the most reversed one
	u.revN, u.revHold = 0, 12
	u.revAt = u.revCand
	switch u.rx {
	case v92rRu:
		if u.toneN < 150 {
			break
		}
		u.logf("Ru reversal at %d", u.revAt)
		if u.Ia.MD != 0 && !u.mdDone {
			// MD, then Ru again
			u.mdDone = true
			u.rx = v92rMD
			u.t0 = u.revAt + 24 + u.Ia.MD*276
			break
		}
		u.t0 = u.revAt + 24
		u.rx = v92rTrn1
	case v92rRnRu:
		if u.toneN < 150 {
			break
		}
		// Ru starts on a data frame boundary, Ru-bar 384 symbols
		// later, TRN2u 24 after it
		r := u.revAt - u.eqL
		u.rnTrn = (r+6)/12*12 + 24
		u.rx = v92rRnWait
		u.logf("Ru-bar at symbol %d, TRN2u at %d", r, u.rnTrn)
	}
}

// count returns n + 1 when on, else 0: a count of samples in a row.
func count(on bool, n int) int {
	if on {
		return n + 1
	}
	return 0
}

// rxSample takes a received sample: into buf, through the tone
// detectors (Ru, Su and tone A), the receiver's steps by sample (MD, the
// fits to the two TRN1u, Su after the quiet), Ru in data mode for a
// renegotiation, then each symbol whose samples are all in through the
// equalizer.
func (u *V92Up) rxSample(x float32) {
	u.buf[u.n&(v92Buf-1)] = x
	u.pr += 0.002 * (x*x - u.pr)
	u.toneSample(x)
	// tone A: the analogue modem retrains (9.7.1.2/V.92)
	u.taE += x * x
	if u.taG.Run(x) {
		e := u.taE / 64
		u.taE = 0
		u.taBlocks = count(e > toneMinE/6 && u.taG.Power > 0.6*e, u.taBlocks)
	}
	switch u.rx {
	case v92rMD:
		if u.n >= u.t0 {
			u.toneN, u.revN = 0, 0
			u.rx = v92rRu
		}
	case v92rTrn1:
		if !u.trained && u.n >= u.t0+64+trnNT+v92EqF+8 {
			if u.train(u.t0, -16, 64) {
				u.rx = v92rJa
			} else {
				u.rx = v92rQuiet
			}
		}
	case v92rQuiet:
		// The analogue modem sends Su once it has heard our Jd: before,
		// a tone is the echo of our own Sd. Its phase from its first
		// 48 symbols.
		if u.toneN >= 48 && !(u.tx.Seg >= V90Sd && u.tx.Seg <= V90Trn1d) {
			u.logf("Su at %d", u.n)
			u.suRef = u.tbh[u.n&31]
			u.suBack = 0
			u.rx = v92rSu
		}
	case v92rTrn1b:
		// Su-bar may last until our Jp' is heard
		if !u.trained && u.n >= u.t0+1200+trnNT+v92EqF+8 {
			if u.train(u.t0, -16, 1200) {
				u.rx = v92rCPt
				u.syn.Init(SyncCP92, SyncFrameMax)
				u.frameZero = 0
			} else {
				u.rx = v92rQuiet
			}
		}
	}
	// the analogue modem's Ru in data mode: a rate renegotiation
	if u.rx == v92rData && u.toneN >= 150 {
		u.rnRxStart()
	}
	if u.trained {
		for u.eqL+u.sym+v92EqF-v92EqPre-1 <= u.n {
			u.symbol(u.equalize(u.sym))
			u.sym++
			if !u.trained {
				break
			}
		}
	}
}

// bit2 decodes a bit of the 2 point signals: differential, scrambled.
func (u *V92Up) bit2(d int) {
	c := d ^ u.lastD
	u.lastD = d
	u.frameBits(dsp.Descramble(&u.dscr, dsp.ScrGPA, c))
}

// frameBits looks for the frames in the decoded bits: Ja, CPt, SUVu,
// CPu and CPus.
func (u *V92Up) frameBits(bit int) {
	r := u.syn.Bit(bit)
	if bit == 0 {
		u.frameZero++
	}
	if r == SyncBadCRC {
		u.logf("frame with a bad CRC (%d bits) at symbol %d", u.syn.Len, u.sym)
	}
	if r != SyncGood {
		return
	}
	b := u.syn.Frame()
	if u.rx == v92rJa {
		if u.dil.Parse(b) != nil {
			return
		}
		u.upMask = V92DilUpMask(b)
		u.gotJa = true
		u.logf("Ja: DIL N %d, LSP %d, LTP %d, rates %05x", u.dil.N, u.dil.LSP, u.dil.LTP, u.upMask)
		// the analogue modem stops Ja when it hears Sd
		u.trained = false
		u.rx = v92rQuiet
		u.toneN, u.revN = 0, 0
		return
	}
	if u.rx == v92rCPt && b[18] == 0 && Field(b, 19, 2) == 0 {
		// (its fill to the data frame's end may be all zeros: E1u is
		// after it)
		u.cptSym = u.sym
		if !u.gotCpt {
			if V92CpParse(&u.Cpt, b) != nil {
				return
			}
			u.gotCpt = true
			u.logf("CPt at symbol %d: drn %d, %d constellations", u.sym, u.Cpt.Drn, u.Cpt.NCon)
		}
		return
	}
	if u.rx != v92rTrn2 && u.fpeRx != 3 {
		return
	}
	// (E2u is after it: its fill may be zeros to the frame's end)
	u.seqSym = u.sym
	switch {
	case b[18] != 0:
		// SUVu
		if !u.gotSuvu {
			u.logf("SUVu at symbol %d", u.sym)
		}
		u.gotSuvu = true
		if b[32] != 0 && u.rn && !u.rnSilence && !u.rnWaitSuv2 {
			u.rnSilence = true
			u.logf("SUVu asks for silence")
		}
		if b[32] == 0 && u.rnWaitSuv2 && !u.rnSuv2 {
			u.rnSuv2 = true
			u.logf("SUVu after the silence at symbol %d", u.sym)
		}
		if b[33] != 0 && !u.gotAck {
			u.gotAck = true
			u.logf("SUVu' at symbol %d", u.sym)
		}
	case Field(b, 19, 2) == 1:
		var c V90Cp
		if V92CpParse(&c, b) != nil {
			return
		}
		// our encoder can't use it: no CPu
		if !c.Usable(c.Drn+20, 6-c.SR) {
			u.logf("CPu with constellations that can't carry drn %d", c.Drn)
			return
		}
		if !u.gotCpu || c.Drn != u.Cpu.Drn || c.Mask != u.Cpu.Mask {
			pts := 0
			for _, m := range c.Mask[0] {
				pts += int(m)
			}
			u.logf("CPu at symbol %d: drn %d, Sr %d, ld %d, %d constellations (%d points)",
				u.sym, c.Drn, c.SR, c.LD, c.NCon, pts)
		}
		u.Cpu = c
		u.gotCpu = true
		if c.Ack != 0 && !u.gotAck {
			u.gotAck = true
			u.logf("CPu' at symbol %d", u.sym)
		}
	case Field(b, 19, 2) == 2:
		// CPus: the digital modem's parameters as they are
		if !u.Cpu.Usable(u.Cpu.Drn+20, 6-u.Cpu.SR) {
			return
		}
		if !u.gotCpu {
			u.logf("CPus at symbol %d", u.sym)
		}
		u.gotCpu = true
		if b[33] != 0 && !u.gotAck {
			u.gotAck = true
			u.logf("CPus' at symbol %d", u.sym)
		}
	}
}

// bits4 decodes the 4 points of TRN2u (Table 28/V.92): sign,
// differential, and magnitude. Which of the two bits goes first is
// found on TRN2u's ones.
func (u *V92Up) bits4(s, m int) {
	c := s ^ u.lastD
	u.lastD = s
	for k := range 2 {
		a, bb := c, m
		if k != 0 {
			a, bb = m, c
		}
		a = dsp.Descramble(&u.dscr2[k], dsp.ScrGPA, a)
		bb = dsp.Descramble(&u.dscr2[k], dsp.ScrGPA, bb)
		if a&bb != 0 {
			u.ones2[k]++
		} else {
			u.ones2[k]--
		}
		if k == u.order {
			u.frameBits(a)
			u.frameBits(bb)
		}
	}
}

// decide2 decides a 2 point symbol y: its sign bit and point.
func decide2(y float32) (int, float32) {
	if y < 0 {
		return 1, -1
	}
	return 0, 1
}

// symbol takes an equalized symbol y (sym) by the receiver's state: 2
// points with differential decoding (Ja, CPt, E1u), the 4 points of
// TRN2u, SUVu, CPu and E2u (Table 28/V.92), the data mode, or Ru and
// Ru-bar of a renegotiation until TRN2u. E1u and E2u move it on.
func (u *V92Up) symbol(y float32) {
	i := u.sym % 12
	switch u.rx {
	case v92rJa, v92rCPt:
		d, t := decide2(y)
		err := t - y
		u.mse += 0.005 * (float64(err*err) - u.mse)
		u.adapt(u.sym, err, 0.002)
		u.push(t)
		u.dring[u.sym&(v92DR-1)] = t
		if i == 0 {
			u.frameZero = 0
		}
		u.bit2(d)
		// E1u: a data frame of zeros after CPt
		if u.rx == v92rCPt && i == 11 && u.gotCpt && u.frameZero == 12 &&
			!u.syn.Busy() && u.sym-11 > u.cptSym {
			u.gotE1u = true
			u.logf("E1u at symbol %d, mse %.4f", u.sym, u.mse)
			u.rx = v92rTrn2
			u.e2uSym = u.sym
			u.syn.Init(SyncCP92, SyncFrameMax)
			u.dscr2 = [2]uint32{}
			u.ones2 = [2]int{}
			u.order = 0
		}
	case v92rTrn2:
		u.trn2Symbol(y, i)
	case v92rData:
		u.dataSymbol(y)
	case v92rRnWait, v92rRnRu:
		if u.rx == v92rRnWait && u.sym >= u.rnTrn {
			// TRN2u: phase 4 again (with decision feedback: no
			// precoding until B1u)
			u.logf("TRN2u (renegotiation) at symbol %d", u.sym)
			u.rx = v92rTrn2
			u.rnRxd = true
			u.e2uSym = u.sym
			u.syn.Init(SyncCP92, SyncFrameMax)
			u.dscr2 = [2]uint32{}
			u.ones2 = [2]int{}
			u.gotSuvu, u.gotCpu, u.gotAck, u.gotE2u = false, false, false, false
			u.frameZero = 0
			u.symbol(y)
			return
		}
		// Ru and Ru-bar: 2 points, past the precoder
		d, t := decide2(y)
		u.push(t)
		u.dring[u.sym&(v92DR-1)] = t
		u.lastD = d
	}
}

// trn2Symbol takes a symbol of TRN2u and its sequences (Table 28/V.92):
// 4 points. E2u starts the data mode (with the prefilter's receiver
// set up), or a silent period that SUVu asked for.
//
//   - y: the equalizer's output.
//   - i: the data frame interval.
func (u *V92Up) trn2Symbol(y float32, i int) {
	const l1, l3 = 0.4472136, 1.3416408
	s, m := b2i(y < 0), b2i(math.Abs(float64(y)) > 2*l1)
	t := float32(l1)
	if m != 0 {
		t = l3
	}
	if s != 0 {
		t = -t
	}
	err := t - y
	u.mse += 0.005 * (float64(err*err) - u.mse)
	u.adapt(u.sym, err, 0.002)
	u.push(t)
	u.dring[u.sym&(v92DR-1)] = t
	if i == 0 {
		u.frameZero = 0
	}
	u.bits4(s, m)
	if u.sym-u.e2uSym == 240 {
		u.order = b2i(u.ones2[1] > u.ones2[0])
		first := "sign"
		if u.order != 0 {
			first = "magnitude"
		}
		u.logf("TRN2u, %s bit first (%d %d), mse %.4f", first, u.ones2[0], u.ones2[1], u.mse)
	}
	// E2u: a data frame of zeros, once the analogue modem has
	// acknowledged our CPd
	e2u := i == 11 && u.gotAck && u.frameZero == 24 && !u.syn.Busy() && u.sym-11 > u.seqSym
	switch {
	case u.rnWaitSuv2:
		// in the silent period: until SUVu with bit 32 clear
	case e2u && u.rnSilence:
		// the silent period: TRN2u, then SUVu with bit 32 clear
		// (9.8.1.1.4/V.92)
		u.gotE2u = true
		u.rnWaitSuv2 = true
		u.e2uSym = u.sym
		u.syn.Init(SyncCP92, SyncFrameMax)
		u.logf("E2u before the silence at symbol %d", u.sym)
	case e2u:
		u.gotE2u = true
		u.logf("E2u at symbol %d", u.sym)
		u.dataRxStart()
	}
}

// dataRxStart starts the data mode receiver after E2u: with the
// prefilter, the points at the delay from B1u on.
func (u *V92Up) dataRxStart() {
	u.rx = v92rData
	if u.pf {
		ahead := v92EqF - v92EqPre - 1
		u.PfOn = true
		u.pfEqL = u.eqL
		u.pfS0 = u.sym + 1
		// the taps reach v92PfF / 2 past the delay
		if u.pfD+v92PfF/2 > ahead {
			u.eqL += u.pfD + v92PfF/2 - ahead
		}
		u.pfRxTake()
		u.pfXr = [v92PfXR]float64{}
		u.pfRst = -1
		u.dmseG = 0
	}
	u.dscr = 0
	u.dprev = 0
	u.dframes, u.derrs = 0, 0
	u.dsn, u.ddn = 0, 0
	u.negStep, u.nsN = 0, 0
	u.pqOn = false
	u.nsOdd, u.nsEven, u.pqEq, u.pqEd = 0, 0, 0, 0
	u.pqX = [V92PMax]float64{}
	u.pqXr = [V92PMax]float64{}
	u.pqXs0 = 0
	u.pqXok = true
	u.fpeRx = 0
	u.fpeSw = false
	u.dmse = 0
	u.vi = 0
	u.vit.Init(0)
}

// rnRxStart takes the analogue modem's Ru in data mode: a rate
// renegotiation (9.8.1.2/V.92).
func (u *V92Up) rnRxStart() {
	u.logf("Ru at symbol %d: rate renegotiation", u.sym)
	u.rx = v92rRnRu
	u.bFrozen = false
	if u.PfOn {
		u.PfOn = false
		u.eqL = u.pfEqL
	}
	if !u.rn {
		u.rn = true
		u.rnAt = u.n
	}
	// in the middle of a fast parameter exchange: phase 4 again
	// instead, its CPd from TRN2u
	if u.fpe {
		u.logf("the fast parameter exchange given up")
		u.fpeStop()
		u.fpeRx = 0
	}
	u.toneN, u.revN = 0, 0
}

// fpeStop ends a fast parameter exchange.
func (u *V92Up) fpeStop() {
	u.fpe, u.fpeRf, u.fpeReq, u.fpeSlip, u.fpeTxInit = false, false, false, false, false
	u.fpeSw, u.fpeEarly = false, false
	u.pfNew = false
}
