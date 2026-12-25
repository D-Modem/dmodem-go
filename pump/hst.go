// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The HST pump: USRobotics HST, a 4800 to 16800 bit/s forward channel
// one way and a 300 bit/s back channel the other way. It is the Go form
// of dsp/dp_hst.cpp. HST was never published: the pump sends what the
// DSP of a USRobotics Courier V.Everything sends.
//
// The forward channel: 2400 baud on an 1800 Hz carrier, the
// constellations of V.32bis and the 8 state trellis code of V.32 at 7200
// to 14400 bit/s, differential QPSK at 4800 bit/s, and at 16800 bit/s a
// 256 point constellation of its own. The back channel: differential
// 8-PSK at 200 baud on a 350 Hz carrier, a data symbol (3 bits) and a
// silent symbol in turn: 300 bit/s.
//
// The answerer sends the forward channel's training: 72 alternating
// symbols, scrambled ones at 4800 bit/s, then 16 symbols (24 at 12000
// and up) of scrambled ones at the data rate, then the data. The caller
// trains on it, starts the back channel, and asks for the rate that its
// SNR allows. It finds the rate that the answerer took from the symbols
// after the training. After a Courier's start-up (V.22bis, with HST
// offered in V.42's XID: Runtime.HSTStart), both sides know the rate,
// and the link can turn the channels around (Runtime.HSTTurns).

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The forward channel.
const (
	hstBaud        = 2400
	hstCarrier     = 1800
	hstAlpha       = 0.15 // narrow: the back channel is below it
	hstSpan        = 8
	hstEqLen       = 32
	hstPower       = 40.0 // about the mean power of the constellations
	hstTxAmplitude = 2000 * 1.41421
)

// The back channel.
const (
	hstBCBaud    = 200
	hstBCCarrier = 350
	hstBCAlpha   = 0.2
	hstBCSpan    = 6
	hstBCEqLen   = 4
	hstBCMu      = 0.003 // the equalizer's step (0.01 drifts off the Courier's)
	hstBCPower   = 0.5   // unit points, every other one silent
	hstBCRate    = 300
)

// The training of the forward channel, in symbols.
const (
	hstAltSyms    = 72   // the alternating part
	hstTrnSyms    = 200  // the scrambled part, at the least
	hstTrnSymsHi  = 3096 // and for 12000 bit/s and up
	hstRateSyms   = 16   // the part at the data rate
	hstRateSymsHi = 24   // and for 12000 bit/s and up
	hstReqAfter   = 1200 // the scrambled symbols before the caller asks for a rate
	hstTrnFind    = 64   // the scrambled training is looked for from its first this many symbols
	hstTrnWin     = 12   // and matched over this many, one of them wrong at most
	hstTrnCheck   = 16   // and checked over this many after that
	hstBCTrnSyms  = 17   // the back channel's training, the silent symbols counted
	// A symbol of the scrambled training is off it (for the search of
	// the rate) this far from its point at the least (squared), or this
	// many times the training's mean square error if more.
	hstOffMin = 1.0
	hstOffMSE = 10.0
	// hstCourierGapMs is the answerer's silence before its training
	// after V.22bis: the Courier waits about 105 ms before it starts
	// its script, whose first 180 symbols are silent.
	hstCourierGapMs = 180
	hstHist         = 48 // the received symbols kept to find the rate in
)

// The seeds of the scramblers (the Courier's).
const (
	hstSeed   = 0x001f7310
	hstBCSeed = 0x0001fd28
)

// hstRate is one rate of the forward channel.
type hstRate struct {
	bps    int
	nbits  int
	points []dsp.Cplx
	snr    float32 // the SNR in dB at which the caller asks for it
}

// hstRates are the rates, by the index that the rate request carries.
var hstRates = [...]hstRate{
	{4800, 2, dsp.V32Points4800[:], 0},
	{7200, 3, dsp.V32Points7200[:], 15.5},
	{9600, 4, dsp.V32Points9600[:], 18.5},
	{12000, 5, dsp.V32Points12000[:], 21.5},
	{14400, 6, dsp.V32Points14400[:], 24.5},
	{16800, 7, dsp.HSTPoints16800[:], 28},
}

// hst4800Enc is the differential code of 4800 bit/s, as that of V.32:
// the next point from the last point and the dibit.
var hst4800Enc = [4][4]int{{2, 3, 0, 1}, {0, 2, 1, 3}, {3, 1, 2, 0}, {1, 0, 3, 2}}

// The back channel's phase step (in 45 degree steps) for each 3 bits,
// and the 3 bits of each step.
var (
	hstBCStep = [8]int{1, 6, 2, 5, 0, 7, 3, 4}
	hstBCBits = [8]int{4, 0, 2, 6, 7, 3, 1, 5}
)

// hstScr is a scrambler of HST: n bits a symbol go into a 32-bit
// register at bit at, the register shifted right by n, with the taps at
// bit 0 and at bit tap.
type hstScr struct {
	r       uint32
	at, tap int
}

// init starts the register at seed.
func (s *hstScr) init(seed uint32, at, tap int) { *s = hstScr{seed, at, tap} }

// scramble returns n bits of in scrambled.
func (s *hstScr) scramble(in, n int) int {
	o := int((s.r>>s.tap ^ s.r ^ uint32(in)) & (1<<n - 1))
	s.r = (s.r | uint32(o)<<s.at) >> n
	return o
}

// descramble returns n bits of in descrambled.
func (s *hstScr) descramble(in, n int) int {
	o := int((s.r>>s.tap ^ s.r ^ uint32(in)) & (1<<n - 1))
	s.r = (s.r | uint32(in)<<s.at) >> n
	return o
}

// The parts of the forward channel's signal.
const (
	hfAlt  = iota // the alternating symbols
	hfTrn         // scrambled ones at 4800 bit/s
	hfRate        // scrambled ones at the data rate
	hfData        // the data
)

// hstFwd is the forward channel's transmitter as the Courier's: the
// symbols of its training and data. The receiver runs one too, to know
// what the training sends. It is copied by value.
type hstFwd struct {
	ph    int
	syms  int // in the part
	scr   hstScr
	lastS int // the last scrambled training symbol
	idx   int // the last point's index
	rate  int // the hstRates index
	tenc  dsp.TrellisEnc
}

// init goes back to the start of the training.
func (f *hstFwd) init() { *f = hstFwd{} }

// trn goes to the scrambled part.
func (f *hstFwd) trn() {
	f.ph = hfTrn
	f.syms = 0
	f.scr.init(hstSeed, 23, 5)
}

// atRate goes to the part at the rate r. The differential state is the
// last training symbol, the convolutional state 0.
func (f *hstFwd) atRate(r int) {
	f.ph = hfRate
	f.syms = 0
	f.rate = r
	f.tenc = dsp.TrellisEnc{Diff: f.lastS & 3}
}

// next returns the index of the next point.
//
//   - bits: the data bits (in hfData only).
func (f *hstFwd) next(bits int) int {
	n := hstRates[f.rate].nbits
	switch f.ph {
	case hfAlt:
		// Points 0 and 2 in turn, 0 first.
		f.idx = 2 * (f.syms & 1)
	case hfTrn:
		// Ones scrambled: the Courier sets its input to 0x7f before
		// each symbol.
		s := f.scr.scramble(3, 2)
		f.lastS = s
		f.idx = s
	default:
		in := 1<<n - 1
		if f.ph == hfData {
			in = bits
		}
		s := f.scr.scramble(in, n)
		switch {
		case n != 2:
			f.idx = f.tenc.Encode(s, n)
		case f.ph == hfRate && f.syms == 0:
			// The last point of the first symbol is 0, the first bit
			// of the last training symbol in the second bit of the
			// dibit.
			f.idx = hst4800Enc[0][(s|(f.lastS&1)<<1)&3]
		default:
			f.idx = hst4800Enc[f.idx][s]
		}
	}
	f.syms++
	return f.idx
}

// point returns the point of index i: the 4800 bit/s points in the
// training, the rate's after it.
func (f *hstFwd) point(i int) dsp.Cplx {
	if f.ph == hfAlt || f.ph == hfTrn {
		return dsp.V32Points4800[i]
	}
	return hstRates[f.rate].points[i]
}

// The states of the HST pump.
const (
	hstSilence = iota // the answerer: before ANS
	hstAns            // the answerer: ANS
	hstGap            // the answerer: silence before the training
	hstTrain          // the answerer: the forward channel's training
	hstWait           // the caller: for the forward channel's training
	hstData           // both: the data
)

// The states of the caller's forward channel receiver.
const (
	hrIdle   = iota // no carrier, or not yet the training
	hrAlt           // the alternating symbols
	hrTrn           // the scrambled training: known
	hrChange        // the training changed: which rate?
	hrRate          // the training at that rate: known
	hrData          // the data
)

// hstHistEntry is a received symbol kept for the search of the rate,
// with the model before it.
type hstHistEntry struct {
	z      dsp.Cplx
	before hstFwd
}

// hstPump is the HST pump.
type hstPump struct {
	Base

	maxRate int  // the hstRates index: the limit of +MS
	fRate   int  // the forward channel's rate, hstRates index
	courier bool // the rate agreed in XID: a Courier's start-up after V.22bis
	fwdTx   bool // we send the forward channel (at first the answerer)
	turns   int  // the link's turns of the channels seen
	turning bool // turned in data: training again
	gap     int  // the answerer's silence before its training, in samples
	tone    dsp.Osc
	bits    [8]byte

	// The forward channel's transmitter.
	tx  dsp.QamTx
	fwd hstFwd
	req int // the caller's request: an index, -1 none

	// The forward channel's receiver.
	rx              dsp.QamRx
	carrier         dsp.CarrierDetect
	rxp             int
	model           hstFwd // what the answerer sends
	lastZ           dsp.Cplx
	lastSgn, altRun int
	dec             [hstTrnWin]int // the last 4800 decisions, newest first
	rxSyms          int
	rxMSE           float32
	asked           int // the request sent: its index, -1 not yet
	hist            [hstHist]hstHistEntry
	nhist           int
	changeAt        int // rxSyms of the first symbol off the training, -1 none
	misses          int // of the last 3 symbols
	trnSeen, trnOff int // the first symbols after the training was found, and those off it
	dataAt          int // rxSyms when the data begins
	vit             dsp.Viterbi
	vitFed          int // symbols given to the decoder
	rxScr           hstScr
	rxIdx           int // 4800 bit/s: the last point
	dataPower       float32
	agcFree         int

	// The back channel's transmitter (the caller's).
	bcTx    dsp.QamTx
	bcScr   hstScr
	bcSyms  int
	bcPh    int // the last phase, in 45 degree steps
	reqWord uint16
	reqBit  int
	// Its receiver (the answerer's).
	bcRx       dsp.QamRx
	bcBP       [2]dsp.Biquad
	bcPwr      float32
	bcCarrier  dsp.CarrierDetect
	bcDscr     hstScr
	bcLastK    int
	bcHaveK    bool
	bcLastP    float32 // the last symbol's power
	bcLastZero bool    // and whether it was a silent one
	bcWord     uint32  // the last 32 bits received
	bcOn       bool
}

// hstFwdSrc gives the forward channel's symbols to its transmitter.
type hstFwdSrc hstPump

// NextSymbol returns the next symbol of the forward channel.
func (s *hstFwdSrc) NextSymbol() dsp.Cplx { return (*hstPump)(s).fwdSymbol() }

// hstBCSrc gives the back channel's symbols to its transmitter.
type hstBCSrc hstPump

// NextSymbol returns the next symbol of the back channel.
func (s *hstBCSrc) NextSymbol() dsp.Cplx { return (*hstPump)(s).bcSymbol() }

// init registers HST.
func init() { Register(newHST, HST) }

// newHST makes the HST pump. The answerer sends the forward channel at
// the rate that XID chose (Runtime.HSTStart), or else at the caller's
// request, at the limit of +MS (Config.MaxRate) at most either way. The
// caller sends the back channel.
func newHST(cfg *Config) (Pump, error) {
	p := &hstPump{}
	p.setup(cfg, "HST")
	for p.maxRate = len(hstRates) - 1; p.maxRate > 0; p.maxRate-- {
		if cfg.MaxRate <= 0 || hstRates[p.maxRate].bps <= cfg.MaxRate {
			break
		}
	}
	p.req, p.asked = -1, -1
	p.gap = p.ms(ansGapMs)
	// The rate that XID chose: both sides know it (no request); the
	// highest of ours not above it.
	if start := p.rt.HSTStart; start > 0 {
		p.courier = true
		r := p.maxRate
		for r > 0 && hstRates[r].bps > start {
			r--
		}
		p.req, p.asked = r, r
		p.gap = p.ms(hstCourierGapMs)
	}
	p.fwdTx = !p.caller
	p.role(p.fwdTx)
	if !p.caller && !p.courier {
		if p.rt.AnsSent {
			p.rt.AnsSent = false
			p.state = hstGap
		} else {
			p.state = hstSilence
		}
	}
	src := ""
	if p.courier {
		src = " (rate from XID)"
	}
	p.logf("create, up to %d bit/s%s", hstRates[p.maxRate].bps, src)
	return p, nil
}

// Process runs the pump on one block of samples: first a new turn of
// the channels by the link, then the samples.
func (p *hstPump) Process(in, out []int16) Status {
	p.blockStart()
	return p.loop(p, in, out)
}

// inData tells that the pump is in data, or trains again after the
// channels turned (the back channel carries the link's bits from its
// start).
func (p *hstPump) inData() bool { return p.state == hstData || p.turning }

// fwdSymbol returns the next symbol of the forward channel: the
// training, then the data.
func (p *hstPump) fwdSymbol() dsp.Cplx {
	f := &p.fwd
	switch f.ph {
	case hfAlt:
		if f.syms >= hstAltSyms {
			f.trn()
		}
	case hfTrn:
		need := hstTrnSyms
		if p.req >= 3 && p.maxRate >= 3 {
			need = hstTrnSymsHi
		}
		if p.req >= 0 && f.syms >= need {
			p.fRate = min(p.req, p.maxRate)
			f.atRate(p.fRate)
			p.logf("the caller asks for %d, %d bit/s", hstRates[p.req].bps, hstRates[p.fRate].bps)
		}
	case hfRate:
		if f.syms >= hstRateLen(p.fRate) {
			f.ph = hfData
			f.syms = 0
		}
	}
	bits := 0
	if f.ph == hfData {
		n := hstRates[p.fRate].nbits
		p.getBits(p.bits[:n])
		for k := range n {
			bits |= int(p.bits[k]&1) << k
		}
	}
	return f.point(f.next(bits))
}

// hstRateLen returns the symbols of the training at the rate r.
func hstRateLen(r int) int {
	if r >= 3 {
		return hstRateSymsHi
	}
	return hstRateSyms
}

// bcBits returns the next 3 bits of the back channel: ones, the rate
// request while it is asked, the link's bits in data.
func (p *hstPump) bcBits() int {
	if p.inData() {
		p.getBits(p.bits[:3])
		return int(p.bits[0]&1) | int(p.bits[1]&1)<<1 | int(p.bits[2]&1)<<2
	}
	if p.asked < 0 || p.courier || p.rxp >= hrRate {
		return 7
	}
	v := 0
	for k := range 3 {
		v |= int(p.reqWord>>p.reqBit&1) << k
		p.reqBit = (p.reqBit + 1) & 15
	}
	return v
}

// bcSymbol returns the next symbol of the back channel: a data symbol
// and a silent symbol in turn (two data symbols in a row as the
// training ends, as the Courier sends them). The training is scrambled
// ones.
func (p *hstPump) bcSymbol() dsp.Cplx {
	k := p.bcSyms
	p.bcSyms++
	data := k&1 == 0
	if k >= hstBCTrnSyms {
		data = k == hstBCTrnSyms || (k-hstBCTrnSyms)&1 == 0
	}
	if !data {
		return dsp.Cplx{}
	}
	in := 7
	if k >= hstBCTrnSyms {
		in = p.bcBits()
	}
	s := p.bcScr.scramble(in, 3)
	p.bcPh = (p.bcPh + hstBCStep[s]) & 7
	return hstBCPoint(p.bcPh)
}

// hstBCPoint returns the 8-PSK point of phase k (in 45 degree steps,
// half a step off the axes).
func hstBCPoint(k int) dsp.Cplx {
	a := float32(math.Pi) * (float32(k) + 0.5) / 4
	return dsp.Cplx{Re: dsp.Cosf(a), Im: dsp.Sinf(a)}
}

// hstNPoints returns the points of the slicer at the rate r.
func hstNPoints(r int) int {
	if n := hstRates[r].nbits; n != 2 {
		return 1 << (n + 1)
	}
	return 4
}

// rxData takes one symbol of the data, or of the training at the rate,
// which it decodes the same way to fill the paths of the Viterbi
// decoder.
//
//   - z: the symbol.
func (p *hstPump) rxData(z dsp.Cplx) {
	r := &hstRates[p.fRate]
	n := r.nbits
	// The gain is held while the level stays within 3 dB of the data's
	// (not on a drop: its decisions are no data).
	if p.rx.Hold {
	} else if p.state == hstData && p.dataPower > 0 {
		if p.rx.Power > 2*p.dataPower || p.rx.Power < 0.5*p.dataPower {
			p.rx.AgcHold = false
			p.agcFree = hstBaud / 10
		} else if p.agcFree > 0 {
			if p.agcFree--; p.agcFree == 0 {
				p.rx.AgcHold = true
			}
		}
	}
	var k int
	var d dsp.Cplx
	if p.rxp == hrRate {
		// The training at the rate: known.
		d = p.model.point(p.model.next(0))
		k = p.model.idx
	} else {
		k = dsp.NearestPoint(r.points, hstNPoints(p.fRate), z, 1)
		d = r.points[k]
	}
	if !p.rx.Hold {
		p.rxMSE += 0.01 * (z.Sub(d).Pow()/hstPower - p.rxMSE)
	}
	mu := float32(0.004)
	if p.rxp == hrRate {
		mu = 0.01
	}
	p.rx.Adapt(d, mu, 0.02, 0.0002)

	var q, sym int // the bits, and the symbol they are of
	if n == 2 {
		for q = 0; q < 4 && hst4800Enc[p.rxIdx][q] != k; q++ {
		}
		p.rxIdx = k
		sym = p.rxSyms
	} else {
		q, _ = p.vit.Decode(z)
		sym = p.vitFed - (dsp.ViterbiDepth - 1)
		p.vitFed++
	}
	if q < 0 || sym < p.dataAt {
		return
	}
	q = p.rxScr.descramble(q&(1<<n-1), n)
	if p.state == hstData {
		for k := range n {
			p.bits[k] = byte(q >> k & 1)
		}
		p.putBits(p.bits[:n])
	}
}

// modelError returns the mean square error of the kept symbols from
// hist index first - 1 down to 0 against the model m.
func (p *hstPump) modelError(m hstFwd, first int) float32 {
	var e float32
	for i := first - 1; i >= 0; i-- {
		e += p.hist[i].z.Sub(m.point(m.next(0))).Pow()
	}
	return e / float32(first)
}

// rxChange runs when the training changed (the symbols since changeAt
// are in hist). It finds the rate, and where its part began, that
// explain the symbols best, and goes on from there.
func (p *hstPump) rxChange() {
	have := p.rxSyms - p.changeAt
	// No change at all: noise (the model went on with the training).
	bestE := p.modelError(p.hist[have-1].before, have)
	bestR, bestBack := -1, 0
	// The part at the rate began at the first symbol off the training
	// or up to 3 before it (it can begin with what the training would
	// have sent).
	for back := 0; back <= 3 && have+back <= p.nhist; back++ {
		first := have + back // hist index: 0 the newest
		for r := 0; r <= p.asked && r < len(hstRates); r++ {
			m := p.hist[first-1].before
			m.atRate(r)
			if e := p.modelError(m, first); e < bestE {
				bestE, bestR, bestBack = e, r, back
			}
		}
	}
	if bestR < 0 {
		p.logf("noise, not a change of the training")
		p.misses = 0
		p.rxp = hrTrn
		return
	}
	p.fRate = bestR
	first := have + bestBack
	p.model = p.hist[first-1].before
	p.model.atRate(p.fRate)
	p.rxIdx = 0
	rt := &hstRates[p.fRate]
	// (4800 bit/s has no trellis code: no decoder; its 4 points are
	// fewer than one of the decoder takes)
	if rt.nbits > 2 {
		p.vit.Init(rt.points, rt.nbits)
		p.vit.LastY12 = p.model.tenc.Diff
	}
	p.vitFed = p.rxSyms - first
	// What came since goes again through the trained model, and through
	// the Viterbi decoder.
	p.rxp = hrRate
	for i := first - 1; i >= 0; i-- {
		p.model.next(0)
		if rt.nbits > 2 {
			p.vit.Decode(p.hist[i].z)
			p.vitFed++
		} else {
			p.rxIdx = p.model.idx
		}
	}
	p.dataAt = p.rxSyms - first + hstRateLen(p.fRate)
	p.logf("the answerer's rate %d bit/s (%d symbols in, error %.3f)", rt.bps, first, bestE/hstPower)
}

// rxSymbol takes one received symbol of the forward channel.
func (p *hstPump) rxSymbol() {
	z := p.rx.Z
	defer func() { p.lastZ = z }()
	if !p.carrier.On && p.rxp != hrData {
		return
	}
	k := dsp.NearestPoint(dsp.V32Points4800[:], 4, z, 1)
	copy(p.dec[1:], p.dec[:hstTrnWin-1])
	p.dec[0] = k

	switch p.rxp {
	case hrIdle, hrAlt:
		p.rxAlt(z, k)
	case hrTrn, hrChange:
		if p.rxTrn(z, k) {
			return
		}
	case hrRate, hrData:
		p.rxData(z)
		if p.rxp == hrRate && p.rxSyms+1 >= p.dataAt {
			p.rxp = hrData
			p.rxScr = p.model.scr
			// Trained: a slow timing loop and the gain held (their
			// jitter hurts the dense constellations; the equalizer
			// follows slow changes).
			p.rx.KtP = 0.004 * p.rx.Sps()
			p.rx.KtGi = 0.003
			p.rx.AgcHold = true
		}
	}
	p.rxSyms++
}

// rxAlt waits for the alternating symbols (steps of +-90 degrees, the
// sign alternating), then looks for the scrambled training.
//
//   - z: the symbol; k: its 4800 bit/s decision.
func (p *hstPump) rxAlt(z dsp.Cplx, k int) {
	st := z.MulConj(p.lastZ)
	a := dsp.Atan2f(st.Im, st.Re)
	sgn := -1
	if a > 0 {
		sgn = 1
	}
	// (a miss now and then: noise)
	if abs32(a) > 0.9 && abs32(a) < 2.2 && sgn != p.lastSgn {
		p.altRun++
	} else {
		p.altRun = max(p.altRun-4, 0)
	}
	// The answer tone pulled the timing loop anywhere: the receiver
	// starts again on the training.
	if p.rxp == hrIdle && p.altRun == 4 {
		p.rx.TAdj = 0
	}
	p.lastSgn = sgn
	p.rx.Adapt(dsp.V32Points4800[k], 0, 0.05, 0)
	if p.rxp == hrIdle && p.altRun >= 16 && sgn > 0 {
		// A step of +90 degrees ends on point 2.
		p.rx.AlignPhase(dsp.V32Points4800[2])
		p.rxp = hrAlt
		p.logf("the forward channel's training")
	}
	if p.rxp != hrAlt {
		return
	}
	// The scrambled part: hstTrnWin symbols in a row from its first
	// hstTrnFind, one of them wrong at most (the equalizer still
	// settles as the alternation ends).
	var m hstFwd
	var at [hstTrnFind + 1]hstFwd
	var seq [hstTrnFind + hstTrnWin]int
	m.syms = hstAltSyms
	m.idx = 2
	m.trn()
	for i := range seq {
		if i <= hstTrnFind {
			at[i] = m
		}
		seq[i] = m.next(0)
	}
	for pos := 0; pos <= hstTrnFind; pos++ {
		miss := 0
		for i := range hstTrnWin {
			if seq[pos+i] != p.dec[hstTrnWin-1-i] {
				miss++
			}
		}
		if miss > 1 {
			continue
		}
		p.model = at[pos]
		for range hstTrnWin {
			p.model.next(0)
		}
		p.rxp = hrTrn
		p.rxSyms = pos
		p.nhist = 0
		p.trnSeen, p.trnOff = 0, 0
		p.logf("the scrambled training, from its symbol %d", pos)
		return
	}
}

// rxTrn takes a symbol of the scrambled training: the receiver trains
// on it, the caller asks for a rate, and a change of the training
// starts the search of the rate. It returns true when the search ran
// (the symbol is counted).
//
//   - z: the symbol; k: its 4800 bit/s decision.
func (p *hstPump) rxTrn(z dsp.Cplx, k int) bool {
	// The symbol and the model before it are kept.
	copy(p.hist[1:], p.hist[:hstHist-1])
	p.hist[0] = hstHistEntry{z, p.model}
	p.nhist = min(p.nhist+1, hstHist)
	e := p.model.next(0)
	d := dsp.V32Points4800[e]
	miss := 0
	if e != k {
		miss = 1
	}
	// Off the training, for the search of the rate: another decision,
	// or far from the point that the training sends. Most of the
	// rates' points decide to a training point, and a run of them can
	// follow the training's own: then the change is seen late, too
	// late for the search.
	off := miss
	if z.Sub(d).Pow() > max(hstOffMin, hstOffMSE*p.rxMSE*hstPower) {
		off = 1
	}
	p.misses = (p.misses<<1 | off) & 7
	if p.rxp == hrTrn && p.trnSeen < hstTrnCheck {
		// Noise can pass for the start of the training: if what
		// follows is not the training, look for it again.
		p.trnSeen++
		p.trnOff += miss
		if p.trnSeen == hstTrnCheck && p.trnOff > hstTrnCheck/4 {
			p.logf("not the training (%d of %d off), looking again", p.trnOff, p.trnSeen)
			p.rxp = hrAlt
			return false
		}
	}
	if p.rxp != hrTrn {
		if p.rxSyms+1-p.changeAt >= 6 {
			p.rxSyms++
			p.rxChange()
			return true
		}
		return false
	}
	p.rxMSE += 0.02 * (z.Sub(d).Pow()/hstPower - p.rxMSE)
	// The equalizer's step gets smaller as it learns: its noise is
	// what the SNR of the request sees.
	mu := float32(0.02)
	switch {
	case p.rxSyms < 100:
		mu = 0.1
	case p.rxSyms < 400:
		mu = 0.05
	}
	p.rx.Adapt(d, mu, 0.05, 0.0005)
	if p.rxSyms == 400 {
		// A slower timing loop: its jitter is what the SNR of the
		// request would see.
		p.rx.KtP = 0.01 * p.rx.Sps()
		p.rx.KtGi = 0.01
	}
	if p.asked < 0 && p.rxSyms >= hstReqAfter {
		snr := snrDB(p.rxMSE)
		r := len(hstRates) - 1
		for r > 0 && snr < hstRates[r].snr {
			r--
		}
		r = min(r, p.maxRate)
		p.asked = r
		p.reqWord = uint16(0x7e | r<<8 | (^r&0xf)<<12)
		p.reqBit = 0
		p.logf("SNR %.1f dB, asking for %d bit/s", snr, hstRates[r].bps)
	}
	// Two of three symbols off the training: it changed.
	if p.asked >= 0 && p.misses&1+p.misses>>1&1+p.misses>>2&1 >= 2 {
		p.changeAt = p.rxSyms - 1
		if p.misses&4 != 0 {
			p.changeAt--
		}
		p.rxp = hrChange
	}
	return false
}

// bcRxBit takes a bit of the back channel: the rate request is found in
// them before the data, the link gets them after.
func (p *hstPump) bcRxBit(b int) {
	if p.inData() {
		p.bits[0] = byte(b)
		p.putBits(p.bits[:1])
		return
	}
	p.bcWord = p.bcWord>>1 | uint32(b&1)<<31
	lo, hi := uint16(p.bcWord), uint16(p.bcWord>>16)
	r := int(lo >> 8 & 0xf)
	if p.req < 0 && lo == hi && lo&0xff == 0x7e && r == int(^lo>>12&0xf) && r < len(hstRates) {
		p.req = r
	}
}

// bcRxSymbol takes one received symbol of the back channel: a silent
// one, or the 3 bits of a data symbol.
func (p *hstPump) bcRxSymbol() {
	z := p.bcRx.Z
	if !p.bcOn {
		p.bcHaveK = false
		p.bcLastZero = true
		return
	}
	// A silent symbol: never one after another, and clearly weaker than
	// the data symbol before it (the Courier's keeps some of its
	// neighbours' energy).
	pw := z.Pow()
	zero := !p.bcLastZero && (pw < 0.25 || pw < 0.8*p.bcLastP)
	p.bcLastP = pw
	p.bcLastZero = zero
	if zero {
		p.bcRx.Adapt(dsp.Cplx{}, hstBCMu, 0, 0)
		return
	}
	a := dsp.Atan2f(z.Im, z.Re)/(math.Pi/4) - 0.5
	k := int(math.RoundToEven(float64(a))) & 7
	p.bcRx.Adapt(hstBCPoint(k), hstBCMu, 0.1, 0.001)
	if p.bcHaveK {
		d := p.bcDscr.descramble(hstBCBits[(k-p.bcLastK)&7], 3)
		for i := range 3 {
			p.bcRxBit(d >> i & 1)
		}
	}
	p.bcLastK = k
	p.bcHaveK = true
}

// handshake runs the start-up, once a sample. It returns Connect when
// the data begins, else OK.
func (p *hstPump) handshake() Status {
	switch p.state {
	case hstSilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(hstAns)
		}
	case hstAns:
		if p.count >= p.ms(ansToneMs) {
			p.setState(hstGap)
		}
	case hstGap:
		if p.count >= p.gap {
			p.fwd.init()
			p.setState(hstTrain)
		}
	case hstTrain:
		if p.fwd.ph == hfData {
			p.setState(hstData)
			return p.dataUp(hstRates[p.fRate].bps, hstBCRate)
		}
	case hstWait:
		if p.rxp == hrData {
			p.setState(hstData)
			p.dataPower = p.rx.Power
			return p.dataUp(hstBCRate, hstRates[p.fRate].bps)
		}
	case hstData:
		if !p.fwdTx && p.count%p.ms(100) == 0 {
			p.snr = snrDB(p.rxMSE)
			p.statQam(&p.rx, hstBaud)
		}
	}
	return OK
}

// dataUp starts the data: a Connect, or after a turn of the channels
// only the new rates.
func (p *hstPump) dataUp(tx, rx int) Status {
	if p.turning {
		p.turning = false
		p.setRates(tx, rx)
		return OK
	}
	return p.connectAt(tx, rx)
}

// sample takes one line sample and returns the sample to send. The side
// that sends the forward channel receives the back channel, the other
// side the other way round.
func (p *hstPump) sample(x float32) (float32, Status) {
	r := p.handshake()
	var y float32
	if p.fwdTx {
		switch p.state {
		case hstAns:
			y = dsp.TxAmplitude * p.tone.Next()
		case hstTrain, hstData:
			y = p.tx.Sample((*hstFwdSrc)(p))
		}
		// The back channel's band, without the echo of our own
		// forward channel.
		b := p.bcBP[1].Run(p.bcBP[0].Run(x))
		p.bcPwr += 0.005 * (b*b - p.bcPwr)
		switch p.bcCarrier.Run(p.bcPwr) {
		case 1:
			if p.state != hstData {
				p.bcRx.Reset()
			}
			p.bcOn = true
		case -1:
			p.bcOn = false
		}
		p.carrierTick(p.bcCarrier.On)
		if p.bcRx.Sample(x) {
			p.bcRxSymbol()
		}
		return y, r
	}
	if p.courier || p.rxp >= hrAlt {
		y = p.bcTx.Sample((*hstBCSrc)(p))
	}
	// A short drop in data holds the receiver.
	p.rx.Hold = p.drop.Run(x, p.rate, p.state == hstData && p.rxp == hrData)
	if p.rx.Sample(x) {
		p.rxSymbol()
	}
	switch p.carrier.Run(p.rx.Power) {
	case 1:
		// The far end's carrier came: but in data, the receiver from
		// its start, waiting.
		if p.rxp != hrData {
			p.rx.Reset()
			p.rxp = hrIdle
			p.altRun = 0
		}
	case -1:
		// And went: but in data or the rate's training, waiting again.
		if p.rxp != hrData && p.rxp != hrRate {
			p.rxp = hrIdle
			p.altRun = 0
		}
	}
	p.carrierTick(p.carrier.On)
	return y, r
}

// role sets our side of the channels, each from its start: the forward
// channel's transmitter and the back channel's receiver (the training
// after the Courier's silence), or the back channel's transmitter and
// the forward channel's receiver (the back channel at once, the
// receiver waiting for the training).
//
//   - sendFwd: we send the forward channel.
func (p *hstPump) role(sendFwd bool) {
	rate := p.Base.rate
	if sendFwd {
		p.statLine(hstBaud, hstCarrier, hstBCBaud, hstBCCarrier)
	} else {
		p.statLine(hstBCBaud, hstBCCarrier, hstBaud, hstCarrier)
	}
	if !sendFwd {
		p.carrier.Init(150, 90)
		p.rx.Init(rate, hstCarrier, hstBaud, hstAlpha, hstSpan, hstEqLen, hstPower)
		p.bcTx.Init(rate, hstBCCarrier, hstBCBaud, hstBCAlpha, hstBCSpan, float32(math.Sqrt(hstBCPower)), hstTxAmplitude)
		p.bcScr.init(hstBCSeed, 17, 3)
		p.bcSyms, p.bcPh = 0, 0
		p.rxp = hrIdle
		p.altRun, p.lastSgn = 0, 0
		p.lastZ = dsp.Cplx{}
		p.rxSyms, p.rxMSE = 0, 0
		p.nhist, p.misses = 0, 0
		p.changeAt = -1
		p.dataAt = math.MaxInt32
		p.vitFed, p.rxIdx = 0, 0
		p.dataPower, p.agcFree = 0, 0
		p.setState(hstWait)
		return
	}
	p.tx.Init(rate, hstCarrier, hstBaud, hstAlpha, hstSpan, float32(math.Sqrt(hstPower)), hstTxAmplitude)
	p.tone.SetFreq(2100, rate)
	p.bcRx.Init(rate, hstBCCarrier, hstBCBaud, hstBCAlpha, hstBCSpan, hstBCEqLen, hstBCPower)
	p.bcBP[0].Bandpass(hstBCCarrier, 2, rate)
	p.bcBP[1].Bandpass(hstBCCarrier, 2, rate)
	p.bcCarrier.Init(60, 40)
	p.bcDscr.init(0, 17, 3)
	p.bcPwr = 0
	p.bcOn, p.bcHaveK = false, false
	p.bcLastP, p.bcLastZero = 0, true
	p.bcWord = 0
	p.fwd.init()
	p.setState(hstGap)
}

// blockStart looks, before each block, for a new turn of the channels
// by the link (after a Courier's start-up, in data). Our side becomes
// the other one and trains again.
func (p *hstPump) blockStart() {
	if !p.courier || (p.state != hstData && !p.turning) {
		return
	}
	n := p.rt.HSTTurns
	if n <= 0 || n == p.turns {
		return
	}
	p.turns = n
	p.fwdTx = !p.fwdTx
	p.turning = true
	p.gap = p.ms(hstCourierGapMs)
	side := "back"
	if p.fwdTx {
		side = "forward"
	}
	p.logf("the channels turn around: we send the %s channel", side)
	p.role(p.fwdTx)
}
