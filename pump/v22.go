// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/v54"
)

// V.22 / Bell 212A (1200 bit/s DPSK) and V.22bis (2400 bit/s 16-QAM).
//
// 600 baud; the caller sends on 1200 Hz, the answerer on 2400 Hz. The
// first quadrant points are 00 (1,1), 01 (3,1), 10 (1,3), 11 (3,3);
// 1200 bit/s uses the 01 point of each quadrant. The dibit 00 turns
// +90 degrees, 01 0, 10 +180 and 11 +270.
//
// This is a port of dsp/dp_v22.cpp, with V.54's remote loop 2 (7.1).

const (
	v22Baud     = 600
	v22Alpha    = 0.75
	v22Span     = 3  // the pulse half length in symbols
	v22EqLen    = 16 // T/2 spaced taps
	v22SymPower = 10 // the mean power of both constellations

	// Fast connect (S49) times in ms.
	fastSB1Ms    = 50
	fastDataMs   = 150
	fastUSB1Ms   = 50
	fastBisSB1Ms = 250
	fastAnsMs    = 400

	// Circuit 109 (3.2, 3.3/V.22 and V.22bis).
	v22OnAmp  = 150
	v22OffAmp = 100
	v22BackMs = 110

	// The frequency acquisition (freqAcquire) and the loop's limit.
	v22FacqMin   = 0.6
	v22FacqStep  = 0.03
	v22DthetaMax = 0.1
)

// v22OffMs is the time below the OFF level that turns circuit 109 OFF.
func v22OffMs(rate int) int {
	if rate == 2400 {
		return 45
	}
	return 11
}

// ms2sym returns the number of symbols in ms milliseconds.
func ms2sym(ms int) int { return ms * v22Baud / 1000 }

// The transmit modes.
const (
	txSilence  = iota
	txAnsTone  // the answer tone
	txUSB1     // unscrambled binary ones at 1200 bit/s
	txS1       // unscrambled 00/11 dibits: V.22bis capability
	txSB1_1200 // scrambled binary ones at 1200 bit/s
	txSB1_2400 // scrambled binary ones at 2400 bit/s
	txFlags    // scrambled HDLC flags at 1200 bit/s (fast connect)
	txData
	// The signals of V.54's loop 2 (7.1/V.22, 7.1/V.22bis), at the
	// data rate.
	txL2USB1 // A: unscrambled ones (the start)
	txL2Rev  // B: scrambled reversals (the answer)
	txL2SB1  // A: scrambled ones
	txL2Gap  // A: no line signal (the end)
)

// The steps of loop 2 in data: none; modem A's unscrambled ones, its
// scrambled ones, the loop up, its 77 ms without a line signal; modem
// B's scrambled reversals, its loop.
const (
	l2Idle = iota
	l2AUSB1
	l2ASB1
	l2AUp
	l2AGap
	l2BRev
	l2BLoop
)

// The states of the V.22 pump.
const (
	// the answerer
	aSilence = iota
	aAnsTone
	aGap
	aUSB1
	aS1End // the caller's S1 heard: wait for its end
	aS1
	aSB1_1200
	aSB1_2400
	aV22SB1
	// the caller
	cWaitUSB1
	cGap
	cS1
	cSB1_1200
	cSB1_2400
	cV22SB1
	// both
	v22WaitRx
	v22Data
)

// dibit2quad is the quadrant change for a dibit; the table is its own
// inverse, so it also gives the dibit of a quadrant change.
var dibit2quad = [4]int{1, 0, 2, 3}

// v22Points is the first quadrant constellation, indexed by Q3 Q4.
var v22Points = [4]dsp.Cplx{{Re: 1, Im: 1}, {Re: 3, Im: 1}, {Re: 1, Im: 3}, {Re: 3, Im: 3}}

// v22Pump is the V.22, Bell 212A and V.22bis pump.
type v22Pump struct {
	Base
	id        ID
	bis       bool // we offer V.22bis
	remoteBis bool // the remote sent S1
	automode  bool // fallen back from V.32bis: V.21 next
	bell      Bell103Detect
	sps       float32
	fast      bool // the short handshake (S49 bit 0)
	flagsHS   bool // HDLC flags for the scrambled ones (S49 bit 1)
	ansMs     int  // the answer tone's length
	decMSE    float32

	// transmitter
	txMode    int
	txRate    int
	txQuad    int
	txS1Phase int
	txFlagBit int
	txScr     dsp.V22Scrambler
	tx        dsp.QamTx
	ans       dsp.Osc

	// receiver front end
	rxBp                   dsp.Biquad
	rxLo                   dsp.Osc
	mf                     []float32 // matched filter taps, oldest sample first
	mfRe, mfIm             []float32
	mfLen, mfPos, mfStride int
	carrier                dsp.Circuit109
	agcPwr, agcAlpha       float32

	// timing recovery
	hist         [4]dsp.Cplx
	tNext, tAdj  float32
	half         bool
	mid, prevSym dsp.Cplx

	// equalizer and carrier recovery
	eq, eqBuf     [v22EqLen]dsp.Cplx
	eqMu          float32
	adapt         bool
	mfDrop        dsp.DropHold // the hold on the matched filter's power
	rxHold        bool         // the receiver holds now
	eqTrain       bool         // the remote sends scrambled data now
	eqFreeze      bool         // the remote changes to 16 points
	facq          dsp.Cplx
	theta, dtheta float32
	rxRate        int
	rxQuad        int

	// pattern detectors
	runUSB1, runS1, runSB1_12, runSB1_24 int
	rxByte12                             byte
	runFlags12                           int
	sinceFlag12                          int
	lastDibit                            int
	dq1, dq2                             int
	runPeriodic                          int
	lastY                                dsp.Cplx
	rotAvg                               float32
	s1Seen                               int
	sb1Seen                              bool
	sb1At                                int
	rxScr12, rxScr24                     dsp.V22Scrambler
	rxBits4                              [4]byte

	// V.54's remote loop 2 (loop2Symbol)
	l2      int  // the step (l2Idle ...)
	l2N     int  // symbols in the step (A's gap: samples)
	l2USB1  int  // unscrambled ones at the data rate in a row, symbols
	l2Quiet int  // B: symbols without them
	l2Rev   int  // descrambled reversals in a row, bits
	l2Last  byte // the last descrambled bit
	l2Off   bool // B: the line signal went in the loop
	l2Low   int  // B: samples of the line signal 20 dB down
	l2High  int  // B: samples of the line signal back
	txRev   byte // the next bit of txL2Rev
}

// init registers V.22, V.22bis and Bell 212A.
func init() { Register(newV22, V22, V22bis, Bell212A) }

// newV22 makes the pump for V.22, Bell 212A or V.22bis, on either side.
func newV22(cfg *Config) (Pump, error) {
	p := &v22Pump{id: cfg.ID}
	p.bis = cfg.ID == V22bis
	name := "V22"
	if p.bis {
		name = "V22bis"
	}
	p.setup(cfg, name)
	r := cfg.Rate
	p.sps = float32(r) / v22Baud
	p.fast = cfg.FastConnect&1 != 0
	p.flagsHS = p.fast && cfg.FastConnect&2 != 0
	switch {
	case !p.fast:
		p.ansMs = ansToneMs
	case cfg.FastAnsTone > 0:
		p.ansMs = 10 * cfg.FastAnsTone
	default:
		p.ansMs = fastAnsMs
	}

	// A pass band rms of TxAmplitude / sqrt(2).
	txCarrier := float32(2400)
	if cfg.Caller {
		txCarrier = 1200
	}
	p.statLine(v22Baud, txCarrier, v22Baud, 3600-txCarrier)
	p.tx.Init(r, txCarrier, v22Baud, v22Alpha, v22Span, float32(math.Sqrt(v22SymPower)), dsp.TxAmplitude)
	if cfg.ID == Bell212A {
		p.ans.SetFreq(2225, r)
	} else {
		p.ans.SetFreq(2100, r)
	}
	p.txRate = 1200

	rxCarrier := 3600 - txCarrier
	p.rxBp.Bandpass(rxCarrier, 1, r)
	p.rxLo.SetFreq(-rxCarrier, r)
	p.mfLen = int(2*v22Span*p.sps) | 1
	p.mfStride = (p.mfLen + 3) &^ 3
	p.mf = make([]float32, p.mfStride)
	// Each sample goes in twice (rxSample), and the samples under the
	// zero taps follow.
	p.mfRe = make([]float32, 2*p.mfLen+3)
	p.mfIm = make([]float32, 2*p.mfLen+3)
	var sum float32
	for i := 0; i < p.mfLen; i++ {
		h := dsp.RRCPulse(float32(i-p.mfLen/2)/p.sps, v22Alpha)
		sum += h * h
	}
	norm := float32(math.Sqrt(float64(sum)))
	// Tap i applies to the sample i samples old.
	for i := 0; i < p.mfLen; i++ {
		p.mf[p.mfLen-1-i] = dsp.RRCPulse(float32(i-p.mfLen/2)/p.sps, v22Alpha) / norm
	}
	p.carrier.Init(v22OnAmp, v22OffAmp, r, 0.03, 0.0012)
	p.agcAlpha = 1 / (0.05 * float32(r))
	p.tNext = p.sps / 2
	p.rxRate = 1200
	p.rxReset()

	p.txMode = txSilence
	rt := p.rt
	switch {
	case !cfg.Caller && rt.AnsSent:
		// The automode fallback from V.32bis: the answer tone was sent.
		rt.AnsSent = false
		p.automode = !rt.AfterV8
		rt.AfterV8 = false
		p.bell.Init(r)
		p.state = aGap
	case !cfg.Caller:
		p.state = aSilence
	case (cfg.ID == Bell212A && rt.AnswerTone != AnsTone2100) || (p.fast && !p.bis):
		// Bell 212A answers the 2225 Hz tone with scrambled ones.
		p.state = cWaitUSB1
		p.setState(cV22SB1)
		p.setTx(p.sb1Mode())
		if !p.fast {
			p.setTx(txSB1_1200)
		}
	default:
		p.state = cWaitUSB1
	}
	p.logf("create %s", side(cfg.Caller))
	return p, nil
}

// Process runs a block of samples.
func (p *v22Pump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *v22Pump) inData() bool { return p.state == v22Data }

// setState goes to state s. From aS1 and cGap the remote's signal is
// scrambled and the equalizer may train.
func (p *v22Pump) setState(s int) {
	p.Base.setState(s)
	if s == aS1 || s == cGap {
		p.eqTrain = true
	}
}

// sb1Mode is the 1200 bit/s scrambled ones (or flags) to send.
func (p *v22Pump) sb1Mode() int {
	if p.flagsHS {
		return txFlags
	}
	return txSB1_1200
}

// NextSymbol returns the next symbol of the current transmit mode.
func (p *v22Pump) NextSymbol() dsp.Cplx {
	bits := &p.scratch
	*bits = [4]byte{1, 1, 1, 1}
	n := 2
	if p.txRate == 2400 {
		n = 4
	}
	switch p.txMode {
	case txSilence, txAnsTone:
		return dsp.Cplx{}
	case txUSB1:
		p.txQuad = (p.txQuad + dibit2quad[3]) & 3
		return v22Points[1].Rot90(p.txQuad)
	case txS1:
		dibit := 0
		if p.txS1Phase != 0 {
			dibit = 3
		}
		p.txS1Phase ^= 1
		p.txQuad = (p.txQuad + dibit2quad[dibit]) & 3
		return v22Points[1].Rot90(p.txQuad)
	case txSB1_1200:
		n = 2
	case txFlags:
		// 01111110, the first bit first.
		n = 2
		for i := range n {
			if p.txFlagBit == 0 || p.txFlagBit == 7 {
				bits[i] = 0
			}
			p.txFlagBit = (p.txFlagBit + 1) & 7
		}
	case txSB1_2400:
		n = 4
	case txData:
		p.getBits(bits[:n])
	case txL2USB1:
		// Unscrambled ones at the data rate: dibit 11, and Q3Q4 11 at
		// 2400 bit/s.
		p.txQuad = (p.txQuad + dibit2quad[3]) & 3
		if n == 4 {
			return v22Points[3].Rot90(p.txQuad)
		}
		return v22Points[1].Rot90(p.txQuad)
	case txL2Rev:
		for i := range n {
			bits[i] = p.txRev
			p.txRev ^= 1
		}
	case txL2Gap:
		return dsp.Cplx{}
	}
	for i := range n {
		bits[i] = byte(p.txScr.Scramble(int(bits[i] & 1)))
	}
	dibit := int(bits[0])<<1 | int(bits[1])
	q34 := 1
	if n == 4 {
		q34 = int(bits[2])<<1 | int(bits[3])
	}
	p.txQuad = (p.txQuad + dibit2quad[dibit]) & 3
	return v22Points[q34].Rot90(p.txQuad)
}

// txSample returns the next line sample: the answer tone, or the
// shaped symbols on our carrier.
func (p *v22Pump) txSample() float32 {
	if p.txMode == txAnsTone {
		// The symbols start afresh after it.
		p.tx.T = 0
		p.tx.Flush()
		return dsp.TxAmplitude * p.ans.Next()
	}
	return p.tx.Sample(p)
}

// slice decides on z. It returns the quadrant, the point and its Q3Q4
// (always 01 at 1200 bit/s).
func (p *v22Pump) slice(z dsp.Cplx) (quad int, d dsp.Cplx, q34 int) {
	// 1200 bit/s has one point a quadrant, 18 degrees off the axes:
	// decide around it, not on the axes, but only with a remote known
	// to be V.22.
	r := z
	if p.rxRate == 1200 && !p.remoteBis && (!p.bis || p.state == v22Data) {
		r = z.Mul(dsp.Cplx{Re: 2, Im: 1})
	}
	switch {
	case r.Re >= 0 && r.Im >= 0:
		quad = 0
	case r.Re >= 0:
		quad = 3
	case r.Im >= 0:
		quad = 1
	default:
		quad = 2
	}
	q34 = 1
	if p.rxRate == 2400 {
		q34 = quadQ34(z.Rot90(-quad))
	}
	return quad, v22Points[q34].Rot90(quad), q34
}

// quadQ34 returns the Q3Q4 of a point turned into the first quadrant.
func quadQ34(r dsp.Cplx) int {
	q := 0
	if r.Im > 2 {
		q = 2
	}
	if r.Re > 2 {
		q |= 1
	}
	return q
}

// rxBits takes the quadrant change of the decisions (dquad), the 16
// point Q3Q4 and the raw phase change (for the unscrambled patterns).
func (p *v22Pump) rxBits(dquad, q34_16, dqRaw int) {
	dibit, raw := dibit2quad[dquad], dibit2quad[dqRaw]
	b0, b1 := dibit>>1, dibit&1

	// The raw patterns, from the phase changes themselves.
	if raw == 3 {
		p.runUSB1++
	} else {
		p.runUSB1 = 0
	}
	if (raw == 0 && p.lastDibit == 3) || (raw == 3 && p.lastDibit == 0) {
		p.runS1++
	} else {
		p.runS1 = 0
	}
	p.lastDibit = raw

	// The 1200 bit/s path (in a field: a local array would escape to
	// the heap through the sink).
	bits := &p.rxBits4
	bits[0] = byte(p.rxScr12.Descramble(b0))
	bits[1] = byte(p.rxScr12.Descramble(b1))
	if bits[0]&bits[1] != 0 {
		p.runSB1_12++
	} else {
		p.runSB1_12 = 0
	}
	// HDLC flags on it (the handshake of the fast connect).
	for i := range 2 {
		p.rxByte12 = p.rxByte12>>1 | bits[i]<<7
		if p.rxByte12 == 0x7E {
			if p.sinceFlag12 == 7 {
				p.runFlags12++
			} else {
				p.runFlags12 = 1
			}
			p.sinceFlag12 = 0
		} else if p.sinceFlag12++; p.sinceFlag12 > 8 {
			p.runFlags12 = 0
		}
	}

	// The 2400 bit/s path.
	var b24 [4]byte
	b24[0] = byte(p.rxScr24.Descramble(b0))
	b24[1] = byte(p.rxScr24.Descramble(b1))
	b24[2] = byte(p.rxScr24.Descramble(q34_16 >> 1))
	b24[3] = byte(p.rxScr24.Descramble(q34_16 & 1))
	if b24[0]&b24[1]&b24[2]&b24[3] != 0 {
		p.runSB1_24++
	} else {
		p.runSB1_24 = 0
	}
	n := 2
	if p.rxRate == 2400 {
		*bits, n = b24, 4
	}
	if p.state == v22Data && p.carrier.On() {
		if p.id != Bell212A {
			p.loop2Symbol(bits[:n], raw, q34_16)
		}
		p.putBits(bits[:n])
	}
}

// eqReset sets the equalizer back to one centre tap.
func (p *v22Pump) eqReset() {
	p.eq = [v22EqLen]dsp.Cplx{}
	p.eq[v22EqLen/2].Re = 1
}

// freqAcquire finds the frequency offset of the carrier before the data
// from 4 times the raw phase step of each symbol (the points are 90
// degrees apart), and gives it to the loop when it is sure.
func (p *v22Pump) freqAcquire(step float32) {
	if p.state == v22Data || p.rxRate != 1200 || !p.carrier.On() {
		p.facq = dsp.Cplx{}
		return
	}
	p.facq.Re += 0.01 * (float32(math.Cos(float64(4*step))) - p.facq.Re)
	p.facq.Im += 0.01 * (float32(math.Sin(float64(4*step))) - p.facq.Im)
	if p.facq.Pow() < v22FacqMin*v22FacqMin {
		return
	}
	est := float32(math.Atan2(float64(p.facq.Im), float64(p.facq.Re))) / 4
	if abs32(est) <= v22DthetaMax && abs32(est-p.dtheta) >= v22FacqStep {
		p.logf("carrier offset %.1f Hz taken", est*v22Baud/(2*math.Pi))
		p.dtheta = est
	}
}

// abs32 returns |x|.
func abs32(x float32) float32 { return math.Float32frombits(math.Float32bits(x) &^ (1 << 31)) }

// clamp returns x limited to -lim to lim.
func clamp(x, lim float32) float32 { return max(-lim, min(x, lim)) }

// rxSymbol takes one symbol sample y (the T/2 delay line has it): the
// raw phase step, the equalizer, the slicer, the carrier loop and the
// LMS update (on scrambled signals only), then the bits.
func (p *v22Pump) rxSymbol(y dsp.Cplx) {
	// Unscrambled ones step -90 degrees a symbol; this tells them from
	// a 2225 Hz answer tone (-105 degrees).
	d := y.MulConj(p.lastY)
	p.lastY = y
	step := float32(math.Atan2(float64(d.Im), float64(d.Re)))
	p.rotAvg += 0.1 * (step - p.rotAvg)
	p.freqAcquire(step)
	dqRaw := int(math.RoundToEven(float64(step/(math.Pi/2)))) & 3

	var out dsp.Cplx
	for i := range v22EqLen {
		out = out.Add(p.eq[i].Mul(p.eqBuf[i]))
	}
	rot := dsp.Cplx{Re: float32(math.Cos(float64(p.theta))), Im: -float32(math.Sin(float64(p.theta)))}
	z := out.Mul(rot)

	quad, dec, q34 := p.slice(z)
	if pd := dec.Pow(); pd > 1e-6 {
		p.decMSE += 0.005 * (dec.Sub(z).Pow()/pd - p.decMSE)
	}
	// The 16 point decision for the 2400 bit/s detector.
	q34_16 := q34
	if p.rxRate != 2400 {
		q34_16 = quadQ34(z.Rot90(-quad))
	}

	if p.adapt {
		// The carrier loop; while the remote changes from 4 to 16
		// points, track the phase on the 16 point grid.
		pt := dec
		if p.eqFreeze {
			pt = v22Points[q34_16].Rot90(quad)
		}
		perr := clamp((z.Im*pt.Re-z.Re*pt.Im)/pt.Pow(), 0.5)
		// The frequency term learns on scrambled signals only.
		if p.eqTrain && p.runPeriodic < 6 {
			p.dtheta += 0.0005 * perr
		}
		p.dtheta = clamp(p.dtheta, v22DthetaMax)
		p.theta += 0.08 * perr
		// Normalized LMS, the error turned back to the equalizer
		// output; only on scrambled signals.
		norm := float32(1e-3)
		for i := range v22EqLen {
			norm += p.eqBuf[i].Pow()
		}
		mu := p.eqMu / norm
		if p.runPeriodic >= 6 || !p.eqTrain || p.eqFreeze {
			mu = 0
		}
		e := dec.Sub(z).MulConj(rot)
		for i := range v22EqLen {
			g := e.MulConj(p.eqBuf[i])
			p.eq[i].Re += mu * g.Re
			p.eq[i].Im += mu * g.Im
		}
	}
	p.theta += p.dtheta
	p.theta = float32(math.Remainder(float64(p.theta), 2*math.Pi))

	dq := (quad - p.rxQuad) & 3
	if dq == p.dq2 {
		p.runPeriodic++
	} else {
		// A tone-like sequence ended: start the equalizer again.
		if p.runPeriodic >= 20 && p.rxRate == 1200 {
			p.eqReset()
		}
		p.runPeriodic = 0
	}
	p.dq2, p.dq1 = p.dq1, dq
	p.rxBits(dq, q34_16, dqRaw)
	p.rxQuad = quad
}

// rxReset starts the receiver again for a new carrier.
func (p *v22Pump) rxReset() {
	p.eqReset()
	p.eqBuf = [v22EqLen]dsp.Cplx{}
	p.theta, p.dtheta = 0, 0
	p.facq = dsp.Cplx{}
	p.tAdj = 0
	p.agcPwr = 0
}

// rxSample takes one line sample: the carrier detector, the down
// conversion, the matched filter, the AGC, the cubic interpolation at
// the T/2 instants with the Gardner timing loop, and rxSymbol.
func (p *v22Pump) rxSample(x float32) {
	x = p.rxBp.Run(x)
	switch p.carrier.Run(x, v22OffMs(p.rxRate), p.state == v22Data, v22BackMs) {
	case 1:
		p.rxReset()
		p.logf("carrier on at %d", p.total)
	case -1:
		p.logf("carrier off at %d", p.total)
	}
	p.carrierTick(p.carrier.On())

	// The down conversion and the matched filter. Each sample goes in
	// at mfPos and at mfPos + mfLen, so that the newest mfLen samples
	// are in order with no wrap.
	b := p.rxLo.NextCplx().Scale(x)
	p.mfRe[p.mfPos], p.mfRe[p.mfPos+p.mfLen] = b.Re, b.Re
	p.mfIm[p.mfPos], p.mfIm[p.mfPos+p.mfLen] = b.Im, b.Im
	re, im := dsp.DotSplit(p.mf, p.mfRe[p.mfPos+1:], p.mfIm[p.mfPos+1:], p.mfStride)
	y := dsp.Cplx{Re: re, Im: im}
	if p.mfPos++; p.mfPos >= p.mfLen {
		p.mfPos = 0
	}

	// A short drop in data holds the receiver (AGC, timing, carrier
	// loop, equalizer), and B of loop 2 watches for A's termination.
	p.rxHold = p.loop2Level(y.Pow())

	// The AGC to the constellation power.
	if !p.rxHold {
		p.agcPwr += p.agcAlpha * (y.Pow() - p.agcPwr)
	}
	var g float32
	if p.agcPwr > 1e-3 {
		g = float32(math.Sqrt(float64(v22SymPower * (1 - v22Alpha/4) / p.agcPwr)))
	}
	y = y.Scale(g)
	copy(p.hist[:3], p.hist[1:])
	p.hist[3] = y

	// The T/2 samples at tNext (samples behind hist[2]).
	p.tNext--
	for p.tNext <= 0 {
		// Cubic Lagrange interpolation between hist[1] and hist[2].
		m := 1 + p.tNext
		c0 := -m * (m - 1) * (m - 2) / 6
		c1 := (m + 1) * (m - 1) * (m - 2) / 2
		c2 := -(m + 1) * m * (m - 2) / 2
		c3 := (m + 1) * m * (m - 1) / 6
		h := &p.hist
		s := dsp.Cplx{
			Re: c0*h[0].Re + c1*h[1].Re + c2*h[2].Re + c3*h[3].Re,
			Im: c0*h[0].Im + c1*h[1].Im + c2*h[2].Im + c3*h[3].Im,
		}
		copy(p.eqBuf[1:], p.eqBuf[:v22EqLen-1])
		p.eqBuf[0] = s
		p.tNext += p.sps / 2

		if p.half {
			// The Gardner timing error detector.
			e := (p.mid.Re*(p.prevSym.Re-s.Re) + p.mid.Im*(p.prevSym.Im-s.Im)) / v22SymPower
			e = clamp(e, 1)
			if p.carrier.On() && !p.rxHold {
				// +-1000 ppm at most.
				p.tAdj = clamp(p.tAdj+0.001*p.sps*e, 0.001*p.sps)
				p.tNext += 0.03*p.sps*e + p.tAdj
			}
			p.prevSym = s
			p.rxSymbol(s)
		} else {
			p.mid = s
		}
		p.half = !p.half
	}

	// Adaptation only with a carrier; the equalizer is frozen while
	// the slicer may not match what the remote sends (1200 -> 2400).
	p.eqMu = 0.05
	if p.state == v22Data {
		p.eqMu = 0.01
	}
	p.adapt = p.carrier.On() && p.carrierRun > p.ms(20) && !p.rxHold
	p.eqFreeze = p.remoteBis && p.rxRate == 1200 && p.total-p.s1Seen > p.ms(350)
}

// setRxRate sets the slicer and the bit path to 1200 or 2400 bit/s.
func (p *v22Pump) setRxRate(rate int) {
	p.logf("rx rate %d", rate)
	p.rxRate = rate
}

// setTx sets the transmit mode. The rate follows it; data keeps the
// trained rate.
func (p *v22Pump) setTx(mode int) {
	p.txMode = mode
	if mode >= txL2USB1 {
		return // (loop 2's signals at the data rate)
	}
	if mode == txSB1_2400 || (mode == txData && p.txRate == 2400) {
		p.txRate = 2400
	} else if mode != txData {
		p.txRate = 1200
	}
}

// remoteSB1 tells that the remote sent scrambled ones at 1200 bit/s, or
// HDLC flags, for sym symbols in a row.
func (p *v22Pump) remoteSB1(sym int) bool {
	return (p.runSB1_12 >= sym || p.runFlags12*4 >= sym) && p.runUSB1 < sym
}

// connect goes to data and returns Connect.
func (p *v22Pump) connect() Status {
	p.setState(v22Data)
	p.setTx(txData)
	// V.22 and V.22bis signal loop 2 themselves (not Bell 212A).
	if p.id != Bell212A {
		p.rt.Loop2 = Loop2{Own: true, Grant: p.rt.Loop2.Grant}
	}
	return p.connectAt(p.txRate, p.rxRate)
}

// fastOr returns a when the fast connect is on, else b.
func (p *v22Pump) fastOr(a, b int) int {
	if p.fast {
		return a
	}
	return b
}

// handshake runs the start-up sequences (6.3.1/V.22 and V.22bis), the
// Bell 212A variants and the automode fallbacks, once a sample.
func (p *v22Pump) handshake() Status {
	ms := p.msInState()
	switch p.state {
	// the answerer
	case aSilence:
		if ms >= ansSilenceMs {
			p.setState(aAnsTone)
			p.setTx(txAnsTone)
		}
	case aAnsTone:
		switch {
		case p.fast && !p.bis && p.remoteSB1(ms2sym(fastSB1Ms)):
			p.setState(aV22SB1)
			p.setTx(p.sb1Mode())
		case p.runSB1_12 >= ms2sym(100):
			// A Bell 212A caller answers the tone with scrambled
			// ones and expects the same back.
			p.setState(aV22SB1)
			p.setTx(txSB1_1200)
		case ms >= p.ansMs:
			p.setState(aGap)
			p.setTx(txSilence)
		}
	case aGap:
		if p.fast && !p.bis && p.remoteSB1(ms2sym(fastSB1Ms)) {
			p.setState(aV22SB1)
			p.setTx(p.sb1Mode())
		} else if ms >= ansGapMs {
			p.setState(aUSB1)
			p.setTx(txUSB1)
		}
	case aUSB1:
		sb1 := 270
		if p.fast && !p.bis {
			sb1 = fastSB1Ms
		}
		switch {
		case p.bis && p.runS1 >= ms2sym(40):
			p.logf("S1 received")
			p.remoteBis = true
			p.s1Seen = p.total
			p.setState(aS1End)
		case p.remoteSB1(ms2sym(sb1)):
			p.setState(aV22SB1)
			if p.fast {
				p.setTx(p.sb1Mode())
			} else {
				p.setTx(txSB1_1200)
			}
		case p.automode && p.bell.Found():
			p.logf("Bell 103 caller, falling back to it")
			return p.handOver(Bell103, true)
		case p.automode && ms >= 3000:
			// No V.22 caller: a V.21 one waits for our mark.
			p.logf("no answer, falling back to V.21")
			return p.handOver(V21, true)
		}
	case aS1End:
		// 6.3.1.1.2 b)/V.22bis: our S1 at the end of the caller's.
		if p.fast || p.runS1 == 0 || ms >= 200 {
			p.s1Seen = p.total
			p.setState(aS1)
			p.setTx(txS1)
		}
	case aS1:
		if ms >= 100 {
			p.setState(aSB1_1200)
			p.setTx(txSB1_1200)
		}
	case aSB1_1200:
		if ms >= p.fastOr(fastBisSB1Ms, 500) {
			p.setState(aSB1_2400)
			p.setTx(txSB1_2400)
		}
	case aSB1_2400:
		if ms >= 200 {
			p.setState(v22WaitRx)
		}
	case aV22SB1:
		if ms >= p.fastOr(fastDataMs, 765) {
			return p.connect()
		}

	// the caller
	case cWaitUSB1:
		if p.runUSB1 >= ms2sym(p.fastOr(fastUSB1Ms, 155)) && abs32(p.rotAvg+math.Pi/2) < 0.1 {
			p.logf("unscrambled ones received")
			p.setState(cGap)
		} else if p.runSB1_12 >= ms2sym(270) {
			// The answerer skipped the unscrambled ones (Bell 212A).
			p.sb1Seen = true
			p.sb1At = p.total
			p.setState(cV22SB1)
			p.setTx(txSB1_1200)
		}
	case cGap:
		if p.fast || ms >= 456 {
			if p.bis {
				p.setState(cS1)
				p.setTx(txS1)
			} else {
				p.setState(cV22SB1)
				p.setTx(txSB1_1200)
			}
		}
	case cS1:
		if ms >= 100 {
			p.setState(cSB1_1200)
			p.setTx(txSB1_1200)
		}
	case cSB1_1200:
		if !p.remoteBis && p.runS1 >= ms2sym(40) {
			p.logf("S1 received")
			p.remoteBis = true
			p.s1Seen = p.total
		}
		// 6.3.1.1.1 c), d)/V.22bis: 600 ms from the end of the
		// answerer's S1.
		if !p.fast && p.remoteBis && p.runS1 >= ms2sym(10) {
			p.s1Seen = p.total
		}
		if p.remoteBis {
			if p.total-p.s1Seen >= p.ms(p.fastOr(fastBisSB1Ms+100, 600)) {
				p.setState(cSB1_2400)
				p.setTx(txSB1_2400)
			}
		} else if p.runSB1_12 >= ms2sym(270) {
			// A V.22 answerer: stay at 1200 bit/s.
			p.sb1Seen = true
			p.sb1At = p.total
			p.setState(cV22SB1)
		}
	case cSB1_2400:
		if ms >= 200 {
			p.setState(v22WaitRx)
		}
	case cV22SB1:
		// 6.3.1.2/V.22: data 765 ms after 270 ms of the answerer's
		// scrambled ones.
		if !p.sb1Seen && p.remoteSB1(ms2sym(p.fastOr(fastSB1Ms, 270))) {
			p.sb1Seen = true
			p.sb1At = p.total
		}
		if p.sb1Seen && p.total-p.sb1At >= p.ms(p.fastOr(fastDataMs, 765)) {
			return p.connect()
		}
		// A Bell 103 answerer only keeps its 2225 Hz mark.
		if p.id == Bell212A && !p.sb1Seen && ms >= 1500 {
			p.logf("no 212A answer, falling back to Bell 103")
			return p.handOver(Bell103, true)
		}

	case v22WaitRx:
		if p.rxRate == 2400 {
			return p.connect()
		}
	case v22Data:
		p.loop2Cmd()
		// A: the 77 ms without a line signal are over.
		if p.l2 == l2AGap {
			if p.l2N++; p.l2N >= p.ms(77) {
				p.l2 = l2Idle
				p.setTx(txData)
				p.loop2Event(v54.PumpEnded)
			}
		}
		if p.count%p.ms(100) == 0 {
			// (the carrier offset alone: the timing loop wanders by
			// some hundred ppm on a perfect line)
			p.snr = -10 * float32(math.Log10(float64(p.decMSE+1e-6)))
			p.statFreqOffset(p.dtheta, v22Baud)
		}
	}

	// Scrambled ones seen: the equalizer and the loop may train.
	if p.runSB1_12 >= 10 || p.runSB1_24 >= 10 || p.runFlags12 >= 3 {
		p.eqTrain = true
	}
	// The receiver goes to 16 points once it sees scrambled ones at
	// 2400 bit/s.
	if p.remoteBis && p.rxRate == 1200 && p.runSB1_24 >= ms2sym(40) {
		p.setRxRate(2400)
	}
	return OK
}

// sample takes one received sample and returns the sample to send.
func (p *v22Pump) sample(x float32) (float32, Status) {
	p.rxSample(x)
	if p.automode {
		p.bell.Run(x)
	}
	r := p.handshake()
	if r == ChangeDP {
		return 0, r
	}
	return p.txSample(), r
}

// loop2Event gives the modem an event of loop 2.
//
//   - ev: v54.PumpUp ... v54.PumpAsked.
func (p *v22Pump) loop2Event(ev int) {
	p.logf("loop 2 event %d", ev)
	p.rt.Loop2.Event = ev
}

// loop2Cmd takes the modem's command of loop 2, once a sample in data:
// modem A starts with unscrambled ones (7.1.1), or ends with 77 ms
// without a line signal (7.1.2). A test that is not up yet ends at
// once.
func (p *v22Pump) loop2Cmd() {
	cmd := p.rt.Loop2.Cmd
	if cmd == 0 {
		return
	}
	p.rt.Loop2.Cmd = 0
	switch {
	case cmd == v54.PumpStart && p.l2 == l2Idle:
		p.l2, p.l2N, p.l2Rev = l2AUSB1, 0, 0
		p.setTx(txL2USB1)
	case cmd == v54.PumpEnd && p.l2 == l2AUp:
		p.l2, p.l2N = l2AGap, 0
		p.setTx(txL2Gap)
	case cmd == v54.PumpEnd && (p.l2 == l2AUSB1 || p.l2 == l2ASB1):
		p.l2 = l2Idle
		p.setTx(txData)
		p.loop2Event(v54.PumpEnded)
	}
}

// loop2Symbol takes a symbol received in data: the signals of loop 2
// (7.1/V.22, 7.1/V.22bis). Modem B: 190 ms of unscrambled ones (154 to
// 231) ask for the loop, if the modem grants it; B answers with
// scrambled reversals, and loops when the ones stop. Modem A: 270 ms
// (231 to 308) of the reversals, then of its own scrambled ones back,
// and the loop is up.
//
//   - bits: the descrambled bits of the symbol.
//   - raw: the raw dibit.
//   - q34Raw: the raw Q3Q4.
func (p *v22Pump) loop2Symbol(bits []byte, raw, q34Raw int) {
	n := len(bits)
	if raw == 3 && (n == 2 || q34Raw == 3) {
		p.l2USB1++
	} else {
		p.l2USB1 = 0
	}
	for _, b := range bits {
		if b != p.l2Last {
			p.l2Rev++
		} else {
			p.l2Rev = 0
		}
		p.l2Last = b
	}
	sb1 := p.runSB1_12
	if n == 4 {
		sb1 = p.runSB1_24
	}
	limit := ms2sym(3000)
	// (A's gap counts samples: handshake)
	if p.l2 != l2AGap {
		p.l2N++
	}
	// fail ends A's start without a loop.
	fail := func(ev int) {
		p.l2 = l2Idle
		p.setTx(txData)
		p.loop2Event(ev)
	}
	switch p.l2 {
	case l2Idle:
		if p.rt.Loop2.Grant && p.l2USB1 >= ms2sym(190) {
			p.l2, p.l2N, p.l2Quiet = l2BRev, 0, 0
			p.txRev = 1
			p.setTx(txL2Rev)
			p.loop2Event(v54.PumpAsked)
		}
	case l2AUSB1:
		if p.l2Rev >= ms2sym(270)*n {
			p.l2, p.l2N = l2ASB1, 0
			p.setTx(txL2SB1)
		} else if p.l2N >= limit {
			fail(v54.PumpFailed)
		}
	case l2ASB1:
		if sb1 >= ms2sym(270) {
			p.l2 = l2AUp
			p.setTx(txData)
			p.loop2Event(v54.PumpUp)
		} else if p.l2N >= limit {
			fail(v54.PumpFailed)
		}
	case l2BRev:
		if p.l2USB1 > 0 {
			p.l2Quiet = 0
		} else {
			p.l2Quiet++
		}
		if p.l2Quiet >= ms2sym(20) {
			p.l2, p.l2Off = l2BLoop, false
			p.setTx(txData)
			p.loop2Event(v54.PumpLoop)
		} else if p.l2N >= limit {
			fail(v54.PumpUnloop)
		}
	}
}

// loop2Level takes the power of the matched filter, a sample: the hold
// through a short drop in data, and modem B in the loop finds A's
// termination (7.1.2/V.22, 7.1.2/V.22bis): the line signal 20 dB down
// for 17 ms (V.22: 17 +- 7) or 45 ms (V.22bis: 40 to 65), then back for
// 110 ms, and B leaves the loop. It returns whether the receiver holds.
//
//   - pw: the power of the matched filter's output.
func (p *v22Pump) loop2Level(pw float32) bool {
	inLoop := p.l2 == l2BLoop
	hold, low := p.mfDrop.RunLoop(pw, p.rate, p.state == v22Data, inLoop, p.l2Off)
	// (B in the loop with the line signal gone: what is left is our
	// own echo)
	hold = hold || (low && inLoop)
	if !inLoop {
		p.l2Low, p.l2High = 0, 0
		return hold
	}
	if !p.l2Off {
		if low {
			p.l2Low++
		} else {
			p.l2Low = 0
		}
		ms := 17
		if p.rxRate == 2400 {
			ms = 45
		}
		if p.l2Low >= p.ms(ms) {
			p.logf("loop 2: no line signal")
			p.l2Off, p.l2High = true, 0
		}
		return hold
	}
	if p.mfDrop.Back() {
		p.l2High++
	} else {
		p.l2High = 0
	}
	if p.l2High >= p.ms(v22BackMs) {
		p.l2, p.l2Off = l2Idle, false
		p.loop2Event(v54.PumpUnloop)
	}
	return hold
}
