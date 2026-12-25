// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The V.61 pump: analogue simultaneous voice plus data (ASVD). It is a
// port of dsp/dp_v61.cpp.
//
// The line is QAM at 3000 symbols/s on an 1800 Hz carrier, or 2800 on
// 1680 Hz, in both directions, kept apart by an echo canceller. Data
// alone is uncoded QAM of 4 to 64 points (4800 to 14400 bit/s) with
// V.32's differential quadrant code. With speech the data is 4800 bit/s
// (Figure 6's four points 2.5 dB under) and the speech is the
// analogue offset of each point (5.5).
//
// The data mode has frames of 70 symbols: the data, then a control
// segment (from symbol 56, 60 at 2800/s) that tells the next frame's
// kind (speech or data alone) and gains. A frame without speech carries
// the data at the full rate.
//
// The start-up (clause 9):
//
//	answerer: ANS, silence (on the caller's S or AA), S or AA (on
//	          DCBA), F (on G) with two reversals, silence,
//	          S S-bar TRN R1 ... (until the caller's S), silence,
//	          S S-bar TRN R3 ... (after R2, until E), E, data
//	caller:   S or AA (after ANS), DCBA, G (on the answerer's S or AA)
//	          with a reversal, silence (on F's second reversal),
//	          S S-bar TRN R2 ... (after R1, until R3), E, data
//
// S (A B A B) asks for 3000 symbols/s, AA for 2800; G is 1500 Hz at
// 3000/s and 1400 Hz at 2800, F 2100 Hz and 1960 Hz. The rate signal
// is three words (R1 R2 R3: rate word 1 with the rates, word 2 with the
// voice, word 3 with silence detection) and E names the one rate. A
// retrain (clause 10) is G from the caller, F from the answerer. A rate
// renegotiation (clause 11) is as V.32bis's.

// The constants of the pump.
const (
	v61Alpha = 0.12
	// v61Span is the pulse half length: a roll off of 0.12 needs it
	// long, 6 leaves ISI at -30 dB.
	v61Span  = 16
	v61EqLen = 48
	// v61Power is the mean power of each data constellation (the 4
	// points at 1, -3 ...).
	v61Power = 10.0
	// v61TrnLen is the TRN symbols (1280 to 8192, 8.6.3).
	v61TrnLen      = 2048
	v61EcLen       = 256
	v61TxAmplitude = 2000 * 1.41421
	v61Frame       = 70
	// v61B1Syms is the ones after E; v61RnB1Syms the ones after E in a
	// rate renegotiation (11.1).
	v61B1Syms   = 128
	v61RnB1Syms = 24
	// v61CtDelay is the symbols from E to the first control segment.
	v61CtDelay = 50
	// v61ClearSyms is a cleardown's R3 or E (64T at least).
	v61ClearSyms = 192
	// v61PreRun is the symbols in a row that show the remote's
	// renegotiation preamble in its data (of its 56 of AA or AC).
	v61PreRun = 24
	// v61Look is the symbols that the speech is taken ahead of its own:
	// the next frame's gain comes from it during this frame's control
	// segment.
	v61Look = 96
	// v61Peak is the speech's peak, of its full swing (0.7 of the way
	// to the quadrant's edge, 5.5.2.5). The gain is ours to choose: a
	// sine at 0.95 of it costs the data its margin below 30 dB SNR; at
	// 0.6 (4 dB of headroom) 4800 bit/s is clean to 20 dB.
	v61Peak = 0.6
)

// The bits of V.61's rate words (B0 the most significant) that V.32's
// do not have. rbHeader, rbSync, rbB4 and the rates are V.32's.
const (
	v61B8 = 0x0080
	v61ID = rbB4 | v61B8
	// v61Reserved is B13 and B14 of word 1.
	v61Reserved = 0x0006
	v61Rates    = rb4800 | rb9600 | rb7200 | rb12000 | rb14400
	// v61AD is word 2's voice plus data at 4800 bit/s.
	v61AD = 0x0400
	// v61Silence is word 3's silence detection in the receiving end's
	// transmitter.
	v61Silence = 0x0002
)

// v61W1, v61W2 and v61W3 return the rate words 1 (the rates r), 2 (the
// voice v) and 3 (silence detection s).
func v61W1(r uint16) uint16 { return v61ID | rbSync | r }

// v61W2 returns rate word 2 (see v61W1).
func v61W2(v bool) uint16 {
	if v {
		return rbB4 | rbSync | v61AD
	}
	return rbB4 | rbSync
}

// v61W3 returns rate word 3 (see v61W1).
func v61W3(s bool) uint16 {
	if s {
		return v61B8 | rbSync | v61Silence
	}
	return v61B8 | rbSync
}

// v61Rate is one rate of the data alone.
type v61Rate struct {
	bps   int
	bits  uint16 // the rate's bit in rate word 1
	nbits int    // the bits of a symbol
	// minSNR is the training SNR in dB that the rate takes (uncoded,
	// a symbol error rate near 1e-5); the slowest always.
	minSNR float32
}

// v61RateTab are the rates, the fastest first.
var v61RateTab = [...]v61Rate{
	{14400, rb14400, 6, 26},
	{12000, rb12000, 5, 23},
	{9600, rb9600, 4, 20},
	{7200, rb7200, 3, 17},
	{4800, rb4800, 2, 0},
}

// v61Grid is Figures 1 to 5: the points by index, Y1 in bit 0, Y2 in
// bit 1, then Q3 ... Each is the one before with more points around
// it, and each turns into itself by 90 degrees with Y1 Y2 alone
// changed.
var v61Grid = [64][2]int8{
	{1, 1}, {1, -1}, {-1, 1}, {-1, -1},
	{-3, 1}, {1, 3}, {-1, -3}, {3, -1},
	{1, -3}, {-3, -1}, {3, 1}, {-1, 3},
	{-3, -3}, {-3, 3}, {3, -3}, {3, 3},
	{1, 5}, {5, -1}, {-5, 1}, {-1, -5},
	{5, 1}, {1, -5}, {-1, 5}, {-5, -1},
	{-3, 5}, {5, 3}, {-5, -3}, {3, -5},
	{5, -3}, {-3, -5}, {3, 5}, {-5, 3},
	{5, 5}, {5, -5}, {-5, 5}, {-5, -5},
	{-7, 1}, {1, 7}, {-1, -7}, {7, -1},
	{1, -7}, {-7, -1}, {7, 1}, {-1, 7},
	{-7, -3}, {-3, 7}, {3, -7}, {7, 3},
	{-3, -7}, {-7, 3}, {7, -3}, {3, 7},
	{-7, 5}, {5, 7}, {-5, -7}, {7, -5},
	{5, -7}, {-7, -5}, {7, 5}, {-5, 7},
	{1, 9}, {9, -1}, {-9, 1}, {-1, -9},
}

// v61Grid4 is 4800 bit/s, Figure 5 (and Figure 6's data points): Y1 Y2
// 00 (A), 10 (D), 01 (B), 11 (C).
var v61Grid4 = [4][2]int8{{1, -3}, {-3, -1}, {3, 1}, {-1, 3}}

// The differential quadrant code (Table 1): the quadrant (A B C D: 0 1
// 2 3) of a Y1 Y2 index and its index; the turn of the quadrants (+90
// degrees each) by Q1 Q2 (Q1 in bit 0), and back. v61TrnQuad maps TRN's
// dibit after its first 256 symbols (Table 9), the first bit in bit 1,
// to A B C D.
var (
	v61QuadOfY = [4]int{0, 3, 1, 2}
	v61YOfQuad = [4]int{0, 2, 3, 1}
	v61TurnOfQ = [4]int{1, 2, 0, 3}
	v61QOfTurn = [4]int{2, 0, 1, 3}
	v61TrnQuad = [4]int{0, 1, 3, 2}
)

// The constellations of the pump: the data's at v61Power (v61Pts), the
// training's and the rate words' (v61Pts4, by quadrant), Figure 6's 2.5
// dB under (v61PtsAD), Table 5's turns (v61RotAD) and the scale of the
// speech's negative half (5.5.2.5, v61AudNeg).
var (
	v61Pts    [len(v61RateTab)][64]dsp.Cplx
	v61Pts4   [4]dsp.Cplx
	v61PtsAD  [4]dsp.Cplx
	v61RotAD  [4]dsp.Cplx
	v61AudNeg float32
)

// init makes the constellations.
func init() {
	for r := range v61RateTab {
		n := 1 << v61RateTab[r].nbits
		g := v61Grid[:]
		if n == 4 {
			g = v61Grid4[:]
		}
		var p float32
		for i := range n {
			p += float32(g[i][0])*float32(g[i][0]) + float32(g[i][1])*float32(g[i][1])
		}
		s := float32(math.Sqrt(float64(v61Power * float32(n) / p)))
		for i := range n {
			v61Pts[r][i] = dsp.Cplx{Re: float32(g[i][0]) * s, Im: float32(g[i][1]) * s}
		}
	}
	// (The 4 points have the power 10 as they are.)
	ad := float32(math.Pow(10, -2.5/20))
	for q := range 4 {
		y := v61YOfQuad[q]
		v61Pts4[q] = dsp.Cplx{Re: float32(v61Grid4[y][0]), Im: float32(v61Grid4[y][1])}
		v61PtsAD[q] = v61Pts4[q].Scale(ad)
		// The point's angle less 45 degrees.
		a := math.Atan2(float64(v61Pts4[q].Im), float64(v61Pts4[q].Re)) - math.Pi/4
		v61RotAD[q] = dsp.Cplx{Re: float32(math.Cos(a)), Im: float32(math.Sin(a))}
	}
	// 0.7 of the distance to the quadrant's edge, sqrt(5).
	v61AudNeg = 0.7 * float32(math.Sqrt(5)) * ad
}

// v61RateOfWord returns the fastest rate whose bit is set in w, or nil.
func v61RateOfWord(w uint16) *v61Rate {
	for i := range v61RateTab {
		if w&v61RateTab[i].bits != 0 {
			return &v61RateTab[i]
		}
	}
	return nil
}

// v61WordOK tells that w is a valid rate word of the kind id (v61ID,
// rbB4 or v61B8).
func v61WordOK(w, id uint16) bool {
	return w&rbHeader == 0 && w&rbSync == rbSync && w&v61ID == id
}

// v61EOK tells that w is a valid E that names one rate.
func v61EOK(w uint16) bool {
	r := w & v61Rates
	return w&rbHeader == rbHeader && w&rbSync == rbSync && w&v61ID == v61ID && r != 0 && r&(r-1) == 0
}

// v61SrdIsS tells that the remote sends S (A B A B: 1800 Hz with 300
// and 3300 Hz beside it, each about 9 dB under) and not AA (1800 Hz
// alone).
func v61SrdIsS(c, lo, hi *dsp.ToneTrk) bool {
	return lo.LP2.Pow()+hi.LP2.Pow() > 0.03*c.LP2.Pow()
}

// v61SrdName returns the name of the remote's S (s) or AA for the log.
func v61SrdName(s bool) string {
	if s {
		return "S"
	}
	return "AA"
}

// v61Gain returns the gain of n steps of the fourth root of 2
// (5.5.2.3).
func v61Gain(n int) float32 { return float32(math.Pow(2, float64(n)/4)) }

// The signals of the transmitter.
const (
	v61TxSilence = iota
	v61TxANS
	v61TxSRD  // S or AA (3000/s)
	v61TxDCBA // D C B A ...
	v61TxTone // G or F
	v61TxS
	v61TxSbar
	v61TxTRN
	v61TxR
	v61TxE
	v61TxData
	v61TxPre // AA CC (caller), AC CA (answerer)
)

// The states of the handshake.
const (
	// answerer
	v61ASilence = iota
	v61AANS     // until the caller's S or AA
	v61ASrdEnd  // silence until it turns DCBA
	v61ASrd     // ours
	v61AWaitG
	v61AF     // F until 128T and G for 64T
	v61AFRev  // reversed: until G's reversal
	v61AFRev2 // the second, 64T after it
	v61AF2    // until G stops
	v61AQuiet
	v61ATrain1
	v61AR1
	v61AWaitR2
	v61ATrain2
	v61AR3
	v61AE
	// caller
	v61CANS
	v61CSrd
	v61CDCBA    // until the answerer's S or AA
	v61CSrdKind // which of them
	v61CG       // until F's reversal
	v61CGRev    // ours, 64T after it
	v61CG2      // until F's second
	v61CWaitR1
	v61CTrain
	v61CR2
	v61CE
	// both
	v61Data
	// a rate renegotiation (clause 11)
	v61RnWaitR4 // the responder: data until R4
	v61RnPre    // our preamble
	v61RnR      // R4 or R5
	v61RnE
	v61RnClear // no common rate: E for 64T, then clear
	v61AClear  // our R3 calls for a cleardown
)

// v61Pump is the V.61 pump.
type v61Pump struct {
	Base
	qamRxCore
	baud     int    // 3000 or 2800
	want2800 bool   // ask for 2800 symbols/s
	ctrlAt   int    // a frame's first control symbol: 56, 60
	caps     uint16 // the bits of rate word 1 that we offer
	r2Caps   uint16 // caller: the rates in R2
	voice    VoicePath
	// voiceOK tells that we have a voice path (word 2's B5); voiceOpen
	// that it is open.
	voiceOK, voiceOpen bool

	// transmitter
	tx                    dsp.QamTx
	txm                   int
	txSyms                int
	txSrdS                bool // our S or AA is S
	tone, ans             dsp.Osc
	toneFreq, toneSign    float32
	lastTx                float32
	txScr                 uint32
	txScrTap              int
	txQuad                int // the differential code's last quadrant
	txWords               [3]uint16
	txNWords, txWord      int
	txWordBit             int
	txRate                *v61Rate
	txADOn                bool // frames with speech allowed (R3)
	txSilenceOK           bool // the remote's word 3: variable rate
	txN                   int  // symbols since E
	txPos                 int  // in the frame
	txCurAD, txNextAD     bool
	txGI, txGQ            int // this frame's gain steps
	txNGI, txNGQ          int // the next one's
	txLock                bool
	txCtrl                [29]byte // the control segment's bits 1 ...
	txQuiet               int      // silent frames in a row
	txB1                  int      // B1's symbols after E: 128, 24
	audTx                 dsp.V61AudioTx
	audRing               [256]dsp.Cplx // the speech by symbol, v61Look ahead
	mic                   [1024]int16
	micTmp                [160]int16
	micN, micHead         int
	micPrimed             bool
	framesAD, framesD     int
	bits                  [8]byte
	ear                   [80]int16
	earN                  int
	earOut                [4]int16
	ec                    dsp.EchoCanceller
	ecMu                  float32
	t1800, t3300, t300    dsp.ToneTrk
	t1050, ans2100        dsp.ToneTrk
	g1500, g1400          dsp.ToneTrk
	f2100, f1960          dsp.ToneTrk
	rxp                   int
	runS                  int
	lastSgn, sMiss        int
	lastZ                 dsp.Cplx
	rxScr                 uint32
	rxScrTap              int
	rxQuad                int
	rxBits                uint64
	rxNBits               int
	rxWordAlign           int
	rxR                   [3]uint16 // the R signal's words, last seen
	rWords                [3]uint16 // and given to the handshake
	rxMSE                 float32
	dataPower             float32
	rxESeen               bool
	rxRate                *v61Rate
	rxN                   int // symbols since E
	rxPos                 int
	rxCurAD, rxNextAD     bool
	rxLock                bool
	rxG, rxNG             [2]float32 // this frame's gains (I, Q), the next one's
	rxCtrl                [29]byte
	rxBadCtrl             int // control segments in a row that fail their checks
	rxDCopies, rxDOnes    int // the D bit's copies in the third bits, those that say data alone
	rxB1                  int
	audRx                 dsp.V61AudioRx
	evR, evE, evS         bool
	evFRev, evGRev, evPre bool
	retraining            bool
	retrains, renegs      int
	lostMSE               float32
	lostSyms              int
	mtSyms, ntSyms        int // round trip delays (symbols)
	gOnSyms               int // answerer: G heard (symbols)
	srdSeen               int // samples of the remote's S or AA
	reneg                 int // 1 ours, 2 the remote's, 0 none
	renegEnd              int // its time limit (samples)
	rnW1                  uint16
	rnGotR                bool // initiator: R5 (or the remote's R4) in
	preRun, preK          int
	clearing              bool // answerer: our R3 calls for a cleardown
	// test settings
	renegAt, retrainAt  int  // test: our own, this far into the data (samples)
	renegTo             int  // test: the renegotiation to this rate at most
	lostOff             bool // test: no retrain on a lost equalization
	ctAlt, reservedTest bool // test: Table 6's * bits inverted, B13 B14 set
	r3All, clearTest    bool // test: R3 with all common rates, R2 a cleardown
}

func init() { Register(newV61, V61) }

// newV61 makes the V.61 pump, with the rates that the configuration
// permits.
func newV61(cfg *Config) (Pump, error) {
	p := &v61Pump{voice: cfg.Voice}
	p.setup(cfg, "V61")
	r := cfg.Rate
	for i := range v61RateTab {
		t := &v61RateTab[i]
		if (cfg.MaxRate > 0 && t.bps > cfg.MaxRate) || (cfg.MinRate > 0 && t.bps < cfg.MinRate) {
			continue
		}
		p.caps |= t.bits
	}
	if p.caps == 0 {
		p.caps = rb4800
	}
	p.voiceOK = p.voice != nil
	p.txSrdS = true
	p.ans.SetFreq(2100, r)
	p.carrier.Init(150, 90)
	p.baud, p.ctrlAt = 3000, 56
	p.tx.Init(r, 1800, 3000, v61Alpha, v61Span, float32(math.Sqrt(v61Power)), v61TxAmplitude)
	p.tx.T = 0.25
	p.rx.Init(r, 1800, 3000, v61Alpha, v61Span, v61EqLen, v61Power)
	p.ec.Init(v61EcLen)
	for _, t := range []struct {
		k *dsp.ToneTrk
		f float32
	}{{&p.t1800, 1800}, {&p.t3300, 3300}, {&p.t300, 300}, {&p.t1050, 1050}, {&p.ans2100, 2100},
		{&p.g1500, 1500}, {&p.g1400, 1400}, {&p.f2100, 2100}, {&p.f1960, 1960}} {
		t.k.Init(t.f, r)
	}
	p.txScrTap, p.rxScrTap = dsp.ScrGPA, dsp.ScrGPC
	if cfg.Caller {
		p.txScrTap, p.rxScrTap = dsp.ScrGPC, dsp.ScrGPA
	}
	p.txRate = &v61RateTab[len(v61RateTab)-1]
	p.rxRate = p.txRate
	p.txB1, p.rxB1 = v61B1Syms, v61B1Syms
	switch {
	case cfg.Caller:
		p.state, p.txm = v61CANS, v61TxSilence
	case p.rt.AnsSent:
		p.rt.AnsSent, p.rt.AfterV8 = false, false
		p.state, p.txm = v61AANS, v61TxANS
	default:
		p.state, p.txm = v61ASilence, v61TxSilence
	}
	p.statLineBoth(3000, 1800)
	p.logf("create %s, rates %04X, voice %v", side(cfg.Caller), p.caps, p.voiceOK)
	return p, nil
}

// Process runs a block of samples. The voice path closes at the end of
// the call.
func (p *v61Pump) Process(in, out []int16) Status {
	st := p.loop(p, in, out)
	if st == Error {
		p.voiceState(false)
	}
	return st
}

// Hangup closes the voice path.
func (p *v61Pump) Hangup() int {
	p.voiceState(false)
	return 0
}

// inData tells that the pump is in data mode.
func (p *v61Pump) inData() bool { return p.state == v61Data }

// initRate sets the line to b symbols/s: the transmitter, the receiver
// and the frame layout.
func (p *v61Pump) initRate(b int) {
	p.baud = b
	p.ctrlAt = 56
	fc := float32(1800)
	if b == 2800 {
		p.ctrlAt, fc = 60, 1680
	}
	t := p.tx.T
	p.tx.Init(p.rate, fc, float32(b), v61Alpha, v61Span, float32(math.Sqrt(v61Power)), v61TxAmplitude)
	p.tx.T = t
	p.rx.Init(p.rate, fc, float32(b), v61Alpha, v61Span, v61EqLen, v61Power)
	p.rxReset()
	p.toneFreq = 0
	p.statLineBoth(float32(b), fc)
	p.logf("%d symbols/s", b)
}

// setTx starts the transmit signal m from its first symbol.
func (p *v61Pump) setTx(m int) {
	p.txm = m
	p.txSyms = 0
}

// startWords starts the rate signal (m v61TxR: w1 w2 w3 repeated) or E
// (m v61TxE: w1 once) from its first bit.
func (p *v61Pump) startWords(m int, w1, w2, w3 uint16) {
	p.txWords = [3]uint16{w1, w2, w3}
	p.txNWords = 3
	if m == v61TxE {
		p.txNWords = 1
	}
	p.txWord, p.txWordBit = 0, 0
	p.setTx(m)
}

// txWordSymbol returns the next 4 point symbol of the rate signal: two
// bits, scrambled, differentially coded.
func (p *v61Pump) txWordSymbol() dsp.Cplx {
	var b [2]int
	for k := range b {
		bit := int(p.txWords[p.txWord]>>(15-p.txWordBit)) & 1
		if p.txWordBit++; p.txWordBit == 16 {
			p.txWordBit = 0
			p.txWord = (p.txWord + 1) % p.txNWords
		}
		b[k] = dsp.Scramble(&p.txScr, p.txScrTap, bit)
	}
	p.txQuad = (p.txQuad + v61TurnOfQ[b[0]|b[1]<<1]) & 3
	return v61Pts4[p.txQuad]
}

// micFill takes the microphone's samples into its buffer, 40 ms of them
// at most. The speech starts once 20 ms are there.
func (p *v61Pump) micFill() {
	if !p.voiceOpen {
		return
	}
	for p.micN < 320 {
		n := p.voice.Mic(p.micTmp[:min(320-p.micN, len(p.micTmp))])
		if n <= 0 {
			break
		}
		for i := range n {
			p.mic[(p.micHead+p.micN+i)&1023] = p.micTmp[i]
		}
		p.micN += n
	}
	if p.micN >= 160 {
		p.micPrimed = true
	}
}

// v61Steps returns the gain steps that keep a peak p within v61Peak (31
// at most).
func v61Steps(pk float32) int {
	if pk < 1e-6 {
		return 31
	}
	k := int(math.Floor(4 * math.Log2(float64(v61Peak/pk))))
	return max(0, min(31, k))
}

// putBitsMSB writes the nb bits of v into c from at, the most
// significant first.
func putBitsMSB(c []byte, at, v, nb int) {
	for i := range nb {
		c[at+i] = byte(v>>(nb-1-i)) & 1
	}
}

// getBitsMSB returns the nb bits of c from at, the first the most
// significant.
func getBitsMSB(c []byte, at, nb int) int {
	v := 0
	for i := range nb {
		v = v<<1 | int(c[at+i])
	}
	return v
}

// txFramePlan plans the frame after this one, at the first control
// symbol: with speech or data alone, its gains and the control
// segment's bits (Table 6).
func (p *v61Pump) txFramePlan() {
	// The next frame's symbols in audRing.
	n0 := p.txN + v61Frame - p.ctrlAt
	var pi, pq, e float32
	for k := range v61Frame {
		a := p.audRing[(n0+k)&255]
		pi = max(pi, abs32(a.Re))
		pq = max(pq, abs32(a.Im))
		e += a.Pow()
	}
	e /= v61Frame
	// Silence: under -50 dB of full scale for three frames.
	if e < 1e-5 {
		p.txQuiet++
	} else {
		p.txQuiet = 0
	}
	p.txNextAD = p.txADOn && !(p.txSilenceOK && p.txQuiet >= 3)
	if p.txNextAD {
		p.framesAD++
	} else {
		p.framesD++
	}
	// The steps that keep each peak within v61Peak, the larger within 3
	// of the smaller.
	ki, kq := v61Steps(pi), v61Steps(pq)
	base := min(ki, kq)
	delta := min(max(ki, kq)-base, 3)
	gf := kq < ki // the quadrature signal is the base
	p.txNGI, p.txNGQ = base, base+delta
	if gf {
		p.txNGI, p.txNGQ = base+delta, base
	}
	// A frame after data alone has no gain sent: 0.
	if !p.txCurAD {
		p.txNGI, p.txNGQ = 0, 0
	}
	p.txLock = max(pi*v61Gain(p.txNGI), pq*v61Gain(p.txNGQ)) > 0.25

	c := p.txCtrl[:]
	clear(c)
	d, l, g := b2i(!p.txNextAD), b2i(p.txLock), b2i(gf)
	const pre = 20 // the flat pre-emphasis
	if p.baud == 3000 {
		putBitsMSB(c, 1, 0x6E, 7) // 1101110
		if p.txCurAD {
			putBitsMSB(c, 8, pre, 6)
			c[14], c[15] = byte(d), byte(l)
			putBitsMSB(c, 16, base, 5)
			putBitsMSB(c, 21, delta, 2)
			c[23], c[24] = byte(1-d), byte(1-l)
			putBitsMSB(c, 25, ^base>>2&7, 3)
			c[28] = byte(g)
		} else {
			putBitsMSB(c, 8, 0xE, 4) // 1110
			c[12] = 0                // AC: no auxiliary data
			c[13] = byte(b2i(!p.txADOn))
			c[14] = byte(d)
			putBitsMSB(c, 15, 0x77, 8)
			c[23] = byte(1 - d)
			putBitsMSB(c, 24, ^0x77>>4&15, 4)
			c[28] = 1
		}
	} else {
		if p.txCurAD {
			putBitsMSB(c, 1, pre, 6)
			c[7], c[8] = byte(d), byte(l)
			putBitsMSB(c, 9, base, 5)
			putBitsMSB(c, 14, delta, 2)
			c[16], c[17] = byte(1-d), byte(1-l)
			putBitsMSB(c, 18, ^base>>3&3, 2)
			c[20] = byte(g)
		} else {
			putBitsMSB(c, 1, 0xE, 4)
			c[5] = 0
			c[6] = byte(b2i(!p.txADOn))
			c[7] = byte(d)
			putBitsMSB(c, 8, 0x77, 8)
			c[16] = byte(1 - d)
			putBitsMSB(c, 17, ^0x77>>5&7, 3)
			c[20] = 1
		}
	}
	// (Test: the bits marked * in Table 6 the other way.)
	if p.ctAlt {
		n0 := 0
		if p.baud == 3000 {
			n0 = 7
		}
		n1 := n0
		if !p.txCurAD {
			n1 += 4
		}
		for i := 1; i <= n1; i++ {
			c[i] ^= 1
		}
		if !p.txCurAD {
			if p.baud == 3000 {
				c[28] ^= 1
			} else {
				c[20] ^= 1
			}
		}
	}
}

// v61AudScale scales a speech value by the asymmetric scale of
// 5.5.2.5: the positive half twice the negative.
func v61AudScale(u float32) float32 {
	if u > 0 {
		return u * 2 * v61AudNeg
	}
	return u * v61AudNeg
}

// v61AudUnscale is the inverse of v61AudScale.
func v61AudUnscale(u float32) float32 {
	if u > 0 {
		return u / (2 * v61AudNeg)
	}
	return u / v61AudNeg
}

// txAudio returns this symbol's speech for the data point in quadrant
// quad (5.5.2.3 to 5.5.2.6).
func (p *v61Pump) txAudio(quad int) dsp.Cplx {
	a := p.audRing[p.txN&255]
	u := max(-1, min(1, a.Re*v61Gain(p.txGI)))
	v := max(-1, min(1, a.Im*v61Gain(p.txGQ)))
	if p.txN&1 != 0 {
		u, v = -u, -v
	}
	return dsp.Cplx{Re: v61AudScale(u), Im: v61AudScale(v)}.Mul(v61RotAD[quad])
}

// txDataSymbol returns the next data mode symbol: the speech's
// pipeline, the frame's data or control bits through the scrambler, and
// the point (with the speech in a frame that has it).
func (p *v61Pump) txDataSymbol() dsp.Cplx {
	// The speech of the symbol v61Look ahead.
	p.micFill()
	for need := p.audTx.Wanted(); need > 0; need-- {
		var x int16
		if p.micPrimed && p.micN > 0 {
			x = p.mic[p.micHead]
			p.micHead = (p.micHead + 1) & 1023
			p.micN--
		}
		p.audTx.Push(x)
	}
	p.audRing[(p.txN+v61Look)&255] = p.audTx.Next()

	if p.txPos == p.ctrlAt {
		p.txFramePlan()
	}
	n := p.txRate.nbits
	if p.txCurAD {
		n = 2
	}
	bits := p.bits[:n]
	switch {
	case p.txPos < p.ctrlAt && p.txN < p.txB1:
		for i := range bits {
			bits[i] = 1
		}
	case p.txPos < p.ctrlAt:
		p.getBits(bits)
	default:
		// Bits 2k+2 then 2k+1, the D bit, zeros.
		k := p.txPos - p.ctrlAt
		bits[0], bits[1] = p.txCtrl[2*k+2], p.txCtrl[2*k+1]
		for i := 2; i < n; i++ {
			bits[i] = 0
		}
		if n > 2 {
			bits[2] = byte(b2i(!p.txNextAD))
		}
	}
	q := 0
	for i, b := range bits {
		q |= dsp.Scramble(&p.txScr, p.txScrTap, int(b&1)) << i
	}
	p.txQuad = (p.txQuad + v61TurnOfQ[q&3]) & 3
	var z dsp.Cplx
	if p.txCurAD {
		z = v61PtsAD[p.txQuad].Add(p.txAudio(p.txQuad))
	} else {
		z = v61Pts[p.rateIndex(p.txRate)][v61YOfQuad[p.txQuad]|q&^3]
	}
	p.txN++
	if p.txPos++; p.txPos == v61Frame {
		p.txPos = 0
		p.txCurAD = p.txNextAD
		p.txGI, p.txGQ = p.txNGI, p.txNGQ
	}
	return z
}

// rateIndex returns the index of r in v61RateTab.
func (p *v61Pump) rateIndex(r *v61Rate) int {
	for i := range v61RateTab {
		if &v61RateTab[i] == r {
			return i
		}
	}
	return len(v61RateTab) - 1
}

// NextSymbol returns the next symbol of the current transmit signal
// (for the QamTx) and counts it.
func (p *v61Pump) NextSymbol() dsp.Cplx {
	var z dsp.Cplx
	switch p.txm {
	case v61TxSRD:
		// S: A B A B ..., AA: A A ...
		k := 0
		if p.txSrdS {
			k = p.txSyms & 1
		}
		z = v61Pts4[k]
	case v61TxDCBA:
		z = v61Pts4[3-p.txSyms&3]
	case v61TxS:
		z = v61Pts4[p.txSyms&1]
	case v61TxSbar:
		z = v61Pts4[2+p.txSyms&1]
	case v61TxTRN:
		// Scrambled ones from a register of zeros: A or C by the first
		// bit of each dibit for 256 symbols, then Table 9.
		b1 := dsp.Scramble(&p.txScr, p.txScrTap, 1)
		b2 := dsp.Scramble(&p.txScr, p.txScrTap, 1)
		if p.txSyms < 256 {
			p.txQuad = 2 * b1
		} else {
			p.txQuad = v61TrnQuad[b1<<1|b2]
		}
		z = v61Pts4[p.txQuad]
	case v61TxR, v61TxE:
		z = p.txWordSymbol()
	case v61TxData:
		z = p.txDataSymbol()
	case v61TxPre:
		// AA for 56T, CC for 8T (the caller); AC for 56T, CA for 8T
		// (the answerer).
		if p.caller {
			p.txQuad = 2 * b2i(p.txSyms >= 56)
		} else {
			p.txQuad = 2 * (p.txSyms&1 ^ b2i(p.txSyms >= 56))
		}
		z = v61Pts4[p.txQuad]
	}
	p.txSyms++
	return z
}

// rxReset sets the receiver back to waiting for S, with the timing loop
// as fast as before data.
func (p *v61Pump) rxReset() {
	p.qamRxReset()
	p.rx.KtP = 0.03 * p.rx.Sps()
	p.rx.KtGi = 0.03
	p.rxp = rxIdle
	p.runS = 0
	p.rxNBits = 0
	p.rxESeen = false
}

// trainSNR returns the receiver's SNR in dB from its decision error.
func (p *v61Pump) trainSNR() float32 {
	return float32(-10 * math.Log10(float64(p.rxMSE+1e-6)))
}

// rxWordBit takes one descrambled bit of the rate signal. A new R (rate
// word 1 twice, 48 bits apart, words 2 and 3 between them, 8.7.1) sets
// evR and rWords. E on the same 16 bit boundaries, after R, with a
// clean signal, sets evE and starts the data receiver.
func (p *v61Pump) rxWordBit(bit int) {
	p.rxBits = p.rxBits<<1 | uint64(bit&1)
	if p.rxNBits++; p.rxNBits < 16 {
		return
	}
	w := uint16(p.rxBits)
	// (B13 and B14 of word 1 are not looked at: Note 1 of Table 10.)
	if p.rxNBits >= 64 && v61WordOK(w, v61ID) && uint16(p.rxBits>>48) == w {
		w2, w3 := uint16(p.rxBits>>32), uint16(p.rxBits>>16)
		if !v61WordOK(w2, rbB4) || !v61WordOK(w3, v61B8) {
			return
		}
		p.rxWordAlign = p.rxNBits & 15
		r := [3]uint16{w, w2, w3}
		if p.rxp == rxR && r == p.rxR {
			return
		}
		p.rxR, p.rWords = r, r
		p.evR = true
		p.rxp = rxR
		p.logf("R %04X %04X %04X, mse %.4f (%.1f dB)", w, w2, w3, p.rxMSE, p.trainSNR())
		return
	}
	if p.rxp != rxR || !v61EOK(w) || p.rxNBits&15 != p.rxWordAlign || p.rxMSE >= 0.1 || p.rxESeen {
		return
	}
	p.rxESeen = true
	p.rxRate = v61RateOfWord(w)
	p.rxB1 = v61B1Syms
	if p.reneg != 0 {
		p.rxB1 = v61RnB1Syms
	}
	p.evE = true
	p.rxp = rxData
	p.lostMSE = rateLostLimit(p.rxRate.minSNR)
	p.lostSyms = 0
	// The frames: E, 50 symbols of B1, the first control segment.
	p.rxN = 0
	p.rxPos = p.ctrlAt - v61CtDelay
	p.rxCurAD, p.rxNextAD = false, false
	p.rxG = [2]float32{1, 1}
	p.rxBadCtrl = 0
	p.audRx.Init(p.baud)
	p.earN = 0
	p.rx.KtP = 0.004 * p.rx.Sps()
	p.rx.KtGi = 0.003
	p.rx.AgcHold = true
	p.logf("E %04X, rx rate %d", w, p.rxRate.bps)
}

// earPut gives the remote's speech of one symbol to the voice path, 10
// ms at a time.
func (p *v61Pump) earPut(a dsp.Cplx) {
	n := p.audRx.Push(a, p.earOut[:])
	if !p.voiceOpen {
		return
	}
	for _, x := range p.earOut[:n] {
		p.ear[p.earN] = x
		if p.earN++; p.earN == len(p.ear) {
			p.voice.Ear(p.ear[:])
			p.earN = 0
		}
	}
}

// rxControlEnd takes a received control segment (rxCtrl, laid out as
// the current frame's kind): the next frame's kind and gains, and its
// checks.
func (p *v61Pump) rxControlEnd() {
	c := p.rxCtrl[:]
	// In a short drop of the line signal the segment's bits are noise:
	// the next frame keeps this one's kind and gains.
	if p.rx.Hold {
		p.rxNextAD = p.rxCurAD
		p.rxNG = p.rxG
		return
	}
	// The checks are the bits sent twice (5.6.1): D, L and G4 G3 G2 (G4
	// G3 at 2800/s) in a frame with speech, D and C7 to C4 (C7 to C5)
	// in data alone. The bits marked * in Table 6 are only the
	// transmitter's suggested states: not checked (Note 4).
	var d, dbar byte
	var ok, lock, gf bool
	base, delta := 0, 0
	if p.baud == 3000 {
		d, dbar = c[14], c[23]
		if p.rxCurAD {
			lock = c[15] == 1 || c[24] == 0
			// G4 G3 G2 and their inverse: towards the larger.
			base = getBitsMSB(c, 16, 5) | (^getBitsMSB(c, 25, 3)&7)<<2
			delta = getBitsMSB(c, 21, 2)
			gf = c[28] == 1
			ok = c[15] != c[24] && getBitsMSB(c, 16, 3)^getBitsMSB(c, 25, 3) == 7
		} else {
			ok = getBitsMSB(c, 15, 4)^getBitsMSB(c, 24, 4) == 15
		}
	} else {
		d, dbar = c[7], c[16]
		if p.rxCurAD {
			lock = c[8] == 1 || c[17] == 0
			base = getBitsMSB(c, 9, 5) | (^getBitsMSB(c, 18, 2)&3)<<3
			delta = getBitsMSB(c, 14, 2)
			gf = c[20] == 1
			ok = c[8] != c[17] && getBitsMSB(c, 9, 2)^getBitsMSB(c, 18, 2) == 3
		} else {
			ok = getBitsMSB(c, 8, 3)^getBitsMSB(c, 17, 3) == 7
		}
	}
	ok = ok && d != dbar
	// The D bit, its inverse and its copies: the majority, a tie data
	// alone (Note 1 of Table 6).
	votes := int(d) + int(1-dbar) + p.rxDOnes
	p.rxNextAD = 2*votes < 2+p.rxDCopies
	// After data alone (no lock bit sent): locked.
	p.rxLock = !p.rxCurAD || lock
	if p.rxCurAD {
		gb, gd := v61Gain(base), v61Gain(base+delta)
		p.rxNG = [2]float32{gb, gd}
		if gf {
			p.rxNG = [2]float32{gd, gb}
		}
	} else {
		p.rxNG = [2]float32{1, 1}
	}
	if ok {
		p.rxBadCtrl = 0
	} else {
		p.rxBadCtrl++
	}
}

// rxPreamble watches for the remote's renegotiation preamble in its
// data (11.2): a caller's AA (one point again and again), an answerer's
// AC (two opposite points in turn), at any of the four phases. It
// returns done when the rate signal follows, and hold while the symbols
// look like the preamble (no training on them).
func (p *v61Pump) rxPreamble(z dsp.Cplx) (done, hold bool) {
	if p.state != v61Data && p.reneg != 1 {
		return false, false
	}
	a := dsp.NearestPoint(v61Pts4[:], 4, z, 1)
	want := p.preK
	if p.caller {
		want = (p.preK + 2) & 3
	}
	if z.Sub(v61Pts4[a]).Pow() < 0.1*v61Power && a == want {
		p.preRun++
	} else {
		p.preRun = 0
	}
	p.preK = a
	if p.preRun >= v61PreRun {
		// The rate signal follows: 104 clamped.
		p.preRun = 0
		p.rxp = rxR
		p.rxQuad = a
		p.rxNBits = 0
		p.rxR = [3]uint16{}
		p.rxESeen = false
		p.evPre = true
		p.logf("renegotiation preamble")
		return true, false
	}
	return false, p.preRun >= 4
}

// rxDataSymbol takes one data mode symbol z: the decision (the speech
// out of a frame that has it), the adaption, the bits to the link layer
// or the control segment.
func (p *v61Pump) rxDataSymbol(z dsp.Cplx) {
	ri := p.rateIndex(p.rxRate)
	ctrl := p.rxPos >= p.ctrlAt
	n := p.rxRate.nbits
	if p.rxCurAD {
		n = 2
	}
	done, preHold := p.rxPreamble(z)
	if done {
		return
	}
	var d, aud dsp.Cplx
	var quad, k int
	if p.rxCurAD {
		// The quadrant: the point nearest in angle.
		best := float32(-1e30)
		for i := range 4 {
			if v := z.Re*v61PtsAD[i].Re + z.Im*v61PtsAD[i].Im; v > best {
				best, quad = v, i
			}
		}
		d = v61PtsAD[quad]
		// The speech: back from the data point's turn, the asymmetric
		// scale, the alternate inversion and the gain.
		e := z.Sub(d).MulConj(v61RotAD[quad])
		u, v := v61AudUnscale(e.Re), v61AudUnscale(e.Im)
		if p.rxN&1 != 0 {
			u, v = -u, -v
		}
		aud = dsp.Cplx{Re: u / p.rxG[0], Im: v / p.rxG[1]}
		k = v61YOfQuad[quad]
	} else {
		k = dsp.NearestPoint(v61Pts[ri][:], 1<<n, z, 1)
		d = v61Pts[ri][k]
		quad = v61QuadOfY[k&3]
	}
	// B1: the remote's scrambled ones, known (its scrambler is our
	// descrambler's register, its differential code our last quadrant).
	b1 := p.rxN < p.rxB1 && !ctrl
	if b1 && !p.rxCurAD {
		reg, qb := p.rxScr, 0
		for i := range n {
			qb |= dsp.Scramble(&reg, p.rxScrTap, 1) << i
		}
		bq := (p.rxQuad + v61TurnOfQ[qb&3]) & 3
		d = v61Pts[ri][v61YOfQuad[bq]|qb&^3]
	}
	// The adaption: data alone at full speed; with speech the equalizer
	// only while the speech is weak (the lock bit clear), the carrier
	// slowly.
	switch {
	case preHold:
	case !p.rxCurAD:
		// (The decisions on a drop's silence are no measure of the
		// equalization.)
		if !p.rx.Hold {
			p.rxMSE += 0.01 * (z.Sub(d).Pow()/v61Power - p.rxMSE)
			if p.rxMSE > p.lostMSE {
				p.lostSyms++
			} else {
				p.lostSyms = 0
			}
		}
		mu := float32(0.02)
		if b1 {
			mu = 0.04
		}
		p.rx.Adapt(d, mu, 0.02, 0.0002)
	case !p.rxLock:
		p.rx.Adapt(d, 0.002, 0.01, 0.0001)
	default:
		p.rx.Adapt(d, 0, 0.003, 0)
	}
	// The bits.
	turn := (quad - p.rxQuad) & 3
	p.rxQuad = quad
	q := v61QOfTurn[turn] | k&^3
	bits := p.bits[:n]
	for i := range bits {
		bits[i] = byte(dsp.Descramble(&p.rxScr, p.rxScrTap, q>>i&1))
	}
	switch {
	case ctrl:
		j := p.rxPos - p.ctrlAt
		p.rxCtrl[2*j+2], p.rxCtrl[2*j+1] = bits[0], bits[1]
		if n > 2 {
			p.rxDCopies++
			p.rxDOnes += int(bits[2])
		}
	case p.state == v61Data:
		p.putBits(bits)
	}
	p.earPut(aud)
	p.rxN++
	if p.rxPos++; p.rxPos == v61Frame {
		p.rxControlEnd()
		p.rxDCopies, p.rxDOnes = 0, 0
		p.rxPos = 0
		p.rxCurAD = p.rxNextAD
		p.rxG = p.rxNG
	}
}

// rxSymbol takes one received symbol (rx.Z): S and S-bar, the training
// with the rate signal, or the data.
func (p *v61Pump) rxSymbol() {
	z := p.rx.Z
	// Our own training on the line (the echo canceller learns).
	if p.txm == v61TxS || p.txm == v61TxSbar || p.txm == v61TxTRN {
		p.runS = 0
		p.lastZ = z
		return
	}
	if p.rxp != rxData {
		k := dsp.NearestPoint(v61Pts4[:], 4, z, 1)
		p.rxMSE += 0.05 * (z.Sub(v61Pts4[k]).Pow()/v61Power - p.rxMSE)
		p.detectS(z)
	}
	switch p.rxp {
	case rxIdle, rxS:
		k := dsp.NearestPoint(v61Pts4[:], 4, z, 1)
		p.rx.Adapt(v61Pts4[k], 0, 0.05, 0)
	case rxTRN, rxR:
		k := dsp.NearestPoint(v61Pts4[:], 4, z, 1)
		switch {
		case p.rxMSE < 0.15 && p.rxMSE > 0.01:
			p.rx.Adapt(v61Pts4[k], 0.04, 0.05, 0.0005)
		case p.rxMSE < 0.15:
			p.rx.Adapt(v61Pts4[k], 0.02, 0.05, 0.0005)
		default:
			p.rx.Adapt(v61Pts4[k], 0.002, 0.05, 0)
		}
		turn := (k - p.rxQuad) & 3
		p.rxQuad = k
		q := v61QOfTurn[turn]
		p.rxWordBit(dsp.Descramble(&p.rxScr, p.rxScrTap, q&1))
		p.rxWordBit(dsp.Descramble(&p.rxScr, p.rxScrTap, q>>1))
	case rxData:
		p.rxDataSymbol(z)
	}
	p.lastZ = z
}

// detectS finds S (+-90 degree steps of alternating sign) and the first
// symbol of S-bar (C, which repeats the sign).
func (p *v61Pump) detectS(z dsp.Cplx) {
	st := z.MulConj(p.lastZ)
	a := dsp.Atan2f(st.Im, st.Re)
	sgn := -1
	if a > 0 {
		sgn = 1
	}
	look := p.reneg == 0 && abs32(a) > 0.9 && abs32(a) < 2.2 && p.carrier.On &&
		p.state != v61CDCBA && p.state != v61CSrdKind && p.state != v61AANS && p.state != v61ASrdEnd
	switch {
	case look && sgn != p.lastSgn:
		if p.runS++; p.runS >= 24 && p.rxp != rxS {
			if p.rxp != rxIdle {
				p.rx.Reset()
			}
			p.rx.AgcHold = false
			p.rxp = rxS
			p.evS = true
			p.logf("S detected")
		}
	case look && p.rxp == rxS && p.runS >= 24:
		p.rx.AlignPhase(v61Pts4[2])
		p.rxp = rxTRN
		p.rxQuad = 2
		p.rxNBits = 0
		p.rxR = [3]uint16{}
		p.runS = 0
		p.logf("S-bar detected")
	default:
		p.runS = 0
	}
	p.lastSgn = sgn
	if p.rxp == rxS {
		if p.runS >= 24 {
			p.sMiss = 0
		} else if p.sMiss++; p.sMiss >= 24 {
			p.rxp = rxTRN
			p.rxNBits = 0
			p.rxR = [3]uint16{}
			p.logf("end of S")
		}
	}
}

// carrierCame starts the receiver again if it waits for S.
func (p *v61Pump) carrierCame() {
	if p.rxp == rxIdle {
		p.rx.Reset()
	}
}

// carrierWent goes back to waiting for S, but not in data (S10 times
// the loss).
func (p *v61Pump) carrierWent() {
	if p.rxp != rxData {
		p.rxReset()
	}
}

// rxSample takes one received sample: the echo canceller, the tone
// trackers, the QAM receiver and the carrier.
func (p *v61Pump) rxSample(x float32) {
	x = p.ec.Run(p.lastTx, x, p.ecMu)
	r := p.rate
	// Our answer tone's echo is not what the caller sends: the trackers
	// judge the caller's tones against the rest.
	pw := p.rx.Power
	if p.txm == v61TxANS {
		pw = max(pw-2*p.ans2100.LP2.Pow(), 0.05*pw)
	}
	p.t1800.Run(x, pw, r)
	p.t3300.Run(x, pw, r)
	p.t300.Run(x, pw, r)
	p.t1050.Run(x, p.rx.Power, r)
	p.ans2100.Run(x, p.rx.Power, r)
	if p.caller {
		if p.f2100.Run(x, p.rx.Power, r) && p.baud == 3000 {
			p.evFRev = true
		}
		if p.f1960.Run(x, p.rx.Power, r) && p.baud == 2800 {
			p.evFRev = true
		}
	} else {
		if p.g1500.Run(x, p.rx.Power, r) && p.baud == 3000 {
			p.evGRev = true
		}
		if p.g1400.Run(x, p.rx.Power, r) && p.baud == 2800 {
			p.evGRev = true
		}
	}
	// A short drop of the line signal in data: the receiver holds.
	p.dropWatch = p.state == v61Data && p.rxp == rxData
	p.qamRx(p, &p.Base, x)
}

// voiceState opens or closes the voice path (once each).
func (p *v61Pump) voiceState(on bool) {
	if p.voice == nil || p.voiceOpen == on {
		return
	}
	p.voiceOpen = on
	p.voice.VoiceState(on)
	p.logf("voice %v", on)
}

// connect goes to data. It returns Connect, or OK after a retrain or a
// renegotiation.
func (p *v61Pump) connect() Status {
	p.setState(v61Data)
	p.dataPower = p.rx.Power
	t, r := p.txRate.bps, p.rxRate.bps
	if p.txADOn {
		t, r = 4800, 4800
		p.voiceState(true)
	}
	p.preRun = 0
	p.evPre = false
	if p.retraining {
		p.setRates(t, r)
		p.retraining = false
		what := "retrained"
		if p.reneg != 0 {
			what = "renegotiated"
		}
		p.logf("%s, %d/%d", what, t, r)
		p.reneg = 0
		return OK
	}
	if p.txADOn {
		p.logf("voice plus data, data alone at %d", p.txRate.bps)
	} else {
		p.logf("data, data alone at %d", p.txRate.bps)
	}
	return p.connectAt(t, r)
}

// gTone returns the frequency of G (the caller's) or F (the
// answerer's) at the current symbol rate.
func (p *v61Pump) gTone(caller bool) float32 {
	switch {
	case caller && p.baud == 2800:
		return 1400
	case caller:
		return 1500
	case p.baud == 2800:
		return 1960
	}
	return 2100
}

// startTone sends G or F (caller) from its start, not reversed.
func (p *v61Pump) startTone(caller bool) {
	p.toneFreq = p.gTone(caller)
	p.tone.SetFreq(p.toneFreq, p.rate)
	p.toneSign = 1
}

// retrain starts a retrain (clause 10): the caller's G, the answerer's
// F. The remote answers in kind when it hears it.
//
//   - remote: the remote started it.
func (p *v61Pump) retrain(remote bool) {
	p.retrains++
	p.logf("retrain %d (remote %v)", p.retrains, remote)
	p.statRetrain(remote)
	p.retraining = true
	p.reneg = 0
	p.preRun = 0
	p.rxReset()
	p.evR, p.evE, p.evS, p.evFRev, p.evGRev, p.evPre = false, false, false, false, false, false
	p.timeout = p.total + p.ms(15000)
	p.startTone(p.caller)
	p.gOnSyms = 0
	p.setTx(v61TxTone)
	if p.caller {
		p.setState(v61CG)
	} else {
		p.setState(v61AF)
	}
}

// renegotiate starts a rate renegotiation (clause 11), ours or the
// remote's (its preamble heard in data): the preamble and the rate
// signal, the equalizer and the echo canceller as data left them. A
// retrain if it is not over in 3 s, or if the remote retrains instead.
//
//   - remote: the remote started it.
func (p *v61Pump) renegotiate(remote bool) {
	if !remote {
		p.renegs++
		p.logf("rate renegotiation %d (ours)", p.renegs)
		p.statReneg(false)
	}
	p.retraining = true
	p.reneg = 1
	if remote {
		p.reneg = 2
	}
	p.evR, p.evE = false, false
	p.rnGotR = false
	p.renegEnd = p.total + p.ms(3000)
	p.timeout = p.total + p.ms(15000)
	if remote {
		p.setState(v61RnWaitR4)
		return
	}
	p.setState(v61RnPre)
	p.setTx(v61TxPre)
}

// remoteRetrain tells that the remote retrains: its G (from a caller)
// or F (from an answerer) for more than 128T (clause 10).
func (p *v61Pump) remoteRetrain() bool {
	var t *dsp.ToneTrk
	switch {
	case p.caller && p.baud == 2800:
		t = &p.f1960
	case p.caller:
		t = &p.f2100
	case p.baud == 2800:
		t = &p.g1400
	default:
		t = &p.g1500
	}
	return t.OnCount > p.rate*128/p.baud
}

// w1Of returns rate word 1 with the rates (test: B13 and B14 set).
func (p *v61Pump) w1Of(rates uint16) uint16 {
	w := v61W1(rates)
	if p.reservedTest {
		w |= v61Reserved
	}
	return w
}

// qualityCaps returns the rates that our receiver can take, judged on
// the training.
func (p *v61Pump) qualityCaps() uint16 {
	snr := p.trainSNR()
	var c uint16
	for i := range v61RateTab {
		if snr >= v61RateTab[i].minSNR {
			c |= v61RateTab[i].bits
		}
	}
	return p.caps & (c | rb4800)
}

// takeRate takes the rate r and the remote's words 2 and 3.
func (p *v61Pump) takeRate(r *v61Rate) {
	p.txRate = r
	p.txADOn = p.voiceOK && p.rWords[1]&v61AD != 0
	p.txSilenceOK = p.rWords[2]&v61Silence != 0
}

// startE sends E with the rate r.
func (p *v61Pump) startE(state int, r *v61Rate) {
	p.setState(state)
	p.startWords(v61TxE, v61W1(r.bits)|rbHeader, 0, 0)
}

// startData starts our data mode (after E), the frames from their
// start.
func (p *v61Pump) startData() {
	p.setTx(v61TxData)
	p.txB1 = v61B1Syms
	if p.reneg != 0 {
		p.txB1 = v61RnB1Syms
	}
	p.txN = 0
	p.txPos = p.ctrlAt - v61CtDelay
	p.txCurAD, p.txNextAD = false, false
	p.txGI, p.txGQ, p.txNGI, p.txNGQ = 0, 0, 0, 0
	p.txQuiet = 0
	p.audTx.Init(p.baud)
	p.audRing = [256]dsp.Cplx{}
	p.micN, p.micHead = 0, 0
	p.micPrimed = false
}

// handshake runs once a symbol, before the symbol is made (each sample
// in the answer tone and silence).
func (p *v61Pump) handshake() Status {
	switch {
	case p.state <= v61AE || p.state == v61AClear:
		return p.answerer()
	case p.state <= v61CE:
		return p.callerSide()
	case p.state == v61Data:
		p.dataMode()
		return OK
	}
	return p.renegotiation()
}

// training sends S, S-bar and TRN, then the first rate signal. Our echo
// canceller learns while the remote is silent.
func (p *v61Pump) training() {
	sym := p.txSyms
	sLen := 256
	if p.state == v61CTrain {
		sLen += p.ntSyms
	}
	switch {
	case p.txm == v61TxS && sym >= sLen:
		p.setTx(v61TxSbar)
	case p.txm == v61TxSbar && sym >= 16:
		p.setTx(v61TxTRN)
		p.txScr = 0
		if p.state != v61ATrain2 {
			p.ecMu = 0.25
		}
	case p.txm == v61TxTRN && p.ecMu > 0 && sym == v61TrnLen/2:
		// The canceller's step smaller for the fine part.
		p.ecMu = 0.05
	case p.txm == v61TxTRN && p.ecMu > 0 && sym == 3*v61TrnLen/4:
		p.ecMu = 0.02
	case p.txm == v61TxTRN && sym >= v61TrnLen:
		if p.ecMu > 0 {
			erle := p.ec.Judge()
			p.logf("echo canceller took %.1f dB away (off %v)", erle, p.ec.Off())
		}
		p.ecMu = 0
		switch {
		case p.state == v61ATrain1:
			p.setState(v61AR1)
			p.startWords(v61TxR, p.w1Of(p.caps), v61W2(p.voiceOK), v61W3(true))
		case p.state == v61ATrain2 && p.clearing:
			// R3 calls for a cleardown (9.2).
			p.setState(v61AClear)
			p.startWords(v61TxR, p.w1Of(0), v61W2(false), v61W3(true))
		case p.state == v61ATrain2:
			// R3: our rate (test: all of the common ones).
			p.setState(v61AR3)
			w := p.txRate.bits
			if p.r3All {
				w = p.rnW1
			}
			p.startWords(v61TxR, p.w1Of(w), v61W2(p.txADOn), v61W3(true))
			p.evE = false
		default:
			p.setState(v61CR2)
			p.startWords(v61TxR, p.w1Of(p.rWords[0]&p.r2Caps),
				v61W2(p.voiceOK && p.rWords[1]&v61AD != 0), v61W3(true))
			p.evR, p.evS = false, false
		}
	}
}

// answerer runs the states of the answerer's start-up.
func (p *v61Pump) answerer() Status {
	sym := p.txSyms
	switch p.state {
	case v61ASilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(v61AANS)
			p.setTx(v61TxANS)
		}
	case v61AANS:
		// Until the caller's S or AA (1800 Hz) has been there for 30
		// ms; then silence.
		if p.t1800.On && p.t1800.LP2.Pow() > 0.1*p.ans2100.LP2.Pow() {
			if p.srdSeen++; p.srdSeen > p.ms(30) {
				s := v61SrdIsS(&p.t1800, &p.t300, &p.t3300)
				p.txSrdS = s && !p.want2800
				p.logf("the caller's %s", v61SrdName(s))
				p.setState(v61ASrdEnd)
				p.setTx(v61TxSilence)
			}
		} else {
			p.srdSeen = 0
		}
		if p.count >= p.ms(6000) {
			return Error
		}
	case v61ASrdEnd:
		// The caller's S or AA turns DCBA (1050 Hz alone).
		if !p.t1800.On && p.t1050.On {
			p.setState(v61ASrd)
			p.setTx(v61TxSRD)
		} else if p.count >= p.ms(2000) {
			return Error
		}
	case v61ASrd:
		if sym >= 256 {
			p.setState(v61AWaitG)
			p.setTx(v61TxSilence)
		}
	case v61AWaitG:
		// G: 1500 Hz for 3000 symbols/s, 1400 for 2800.
		if (p.g1500.On || p.g1400.On) && p.count > p.ms(10) {
			b := 3000
			if p.g1400.LP2.Pow() > p.g1500.LP2.Pow() || !p.txSrdS {
				b = 2800
			}
			if b != p.baud {
				p.initRate(b)
			}
			p.logf("G at %v Hz", p.gTone(true))
			p.startTone(false)
			p.gOnSyms = 0
			p.setState(v61AF)
			p.setTx(v61TxTone)
		} else if p.count >= p.ms(3000) {
			return Error
		}
	case v61AF:
		// F for 128T at least and G heard for 64T: the reversal, the
		// round trip's count from it.
		if p.gHeard() {
			p.gOnSyms++
		} else {
			p.gOnSyms = 0
		}
		if sym >= 128 && p.gOnSyms >= 64 {
			p.toneSign = -p.toneSign
			p.evGRev = false
			p.mtSyms = 0
			p.setState(v61AFRev)
		} else if p.count >= p.ms(5000) {
			return Error
		}
	case v61AFRev:
		p.mtSyms++
		if p.evGRev {
			p.evGRev = false
			p.txSyms = 0
			p.logf("MT %d symbols", p.mtSyms)
			p.statRTD(p.mtSyms * 1000 / p.baud)
			p.setState(v61AFRev2)
		} else if p.count >= p.ms(2000) {
			return Error
		}
	case v61AFRev2:
		// 64T after G's reversal reached the line (our detector sees
		// it about 30 symbols late).
		if sym >= 34 {
			p.toneSign = -p.toneSign
			p.setState(v61AF2)
		}
	case v61AF2:
		// Until the caller's G stops.
		if !p.gHeard() && p.count > p.ms(20) {
			p.setState(v61AQuiet)
			p.setTx(v61TxSilence)
		} else if p.count >= p.ms(2000) {
			return Error
		}
	case v61AQuiet:
		if sym >= 16 {
			p.setState(v61ATrain1)
			p.setTx(v61TxS)
			p.evS = false
		}
	case v61ATrain1, v61ATrain2:
		p.training()
	case v61AR1:
		if p.evS && p.txWordBit == 0 {
			p.setState(v61AWaitR2)
			p.setTx(v61TxSilence)
			p.evR = false
		}
	case v61AWaitR2:
		if !p.evR {
			break
		}
		p.evR = false
		p.rnW1 = p.rWords[0] & p.qualityCaps()
		if r := v61RateOfWord(p.rnW1); r != nil {
			p.takeRate(r)
		} else {
			// R3 calls for a cleardown too, after the second training
			// (9.2).
			p.logf("no common rate in %04X: cleardown", p.rWords[0])
			p.clearing = true
		}
		p.setState(v61ATrain2)
		p.setTx(v61TxS)
	case v61AR3:
		if p.evE && p.txWordBit == 0 {
			p.startE(v61AE, p.txRate)
		}
	case v61AClear:
		return p.clearDown()
	case v61AE:
		return p.afterE()
	}
	return OK
}

// gHeard tells that the caller's G is on at the current symbol rate.
func (p *v61Pump) gHeard() bool {
	if p.baud == 2800 {
		return p.g1400.On
	}
	return p.g1500.On
}

// clearDown sends the cleardown's signal for 64T at least (Note 4 of
// 9.2, Note 2 of 11.2; 192T: the remote detects it in 48T or so after
// its training), then clears the line.
func (p *v61Pump) clearDown() Status {
	if p.txSyms >= v61ClearSyms && p.txWordBit == 0 {
		return Error
	}
	return OK
}

// afterE starts the data 8 symbols into E, and connects once the
// remote's E is in too.
func (p *v61Pump) afterE() Status {
	if p.txm == v61TxE && p.txSyms >= 8 {
		p.startData()
	}
	if p.txm == v61TxData && p.rxp == rxData {
		return p.connect()
	}
	return OK
}

// callerSide runs the states of the caller's start-up.
func (p *v61Pump) callerSide() Status {
	sym := p.txSyms
	switch p.state {
	case v61CANS:
		// The answer tone for 1 s (call progress heard some of it),
		// then our S.
		ms := 1000
		if p.rt.AnswerTone != AnsToneNone {
			ms = 900
		}
		if p.ans2100.On && p.ans2100.OnCount > p.ms(ms) {
			p.setState(v61CSrd)
			p.setTx(v61TxSRD)
		} else if p.count >= p.ms(8000) {
			return Error
		}
	case v61CSrd:
		if sym >= 256 {
			p.setState(v61CDCBA)
			p.setTx(v61TxDCBA)
			// (Not our own S's echo.)
			p.srdSeen = -256
		}
	case v61CDCBA:
		// The answer tone over, 256T, then the answerer's S or AA
		// (1800 Hz) for 30 ms.
		switch {
		case p.ans2100.On:
			p.srdSeen = -256
		case p.srdSeen < 0:
			p.srdSeen++
		case p.t1800.On && p.t1800.OnCount > p.ms(30):
			p.setState(v61CSrdKind)
		}
		if p.count >= p.ms(5000) {
			return Error
		}
	case v61CSrdKind:
		s := v61SrdIsS(&p.t1800, &p.t300, &p.t3300)
		b := 2800
		if s && !p.want2800 {
			b = 3000
		}
		p.logf("the answerer's %s", v61SrdName(s))
		if b != p.baud {
			p.initRate(b)
		}
		p.startTone(true)
		p.evFRev = false
		p.setState(v61CG)
		p.setTx(v61TxTone)
	case v61CG:
		// F, then its reversal.
		if p.evFRev {
			p.evFRev = false
			p.txSyms = 0
			p.setState(v61CGRev)
		} else if p.count >= p.ms(5000) {
			return Error
		}
	case v61CGRev:
		// Ours 64T after F's reached the line.
		if sym >= 34 {
			p.toneSign = -p.toneSign
			p.txSyms = 0
			p.evFRev = false
			// The next reversal may come within the trackers' hold.
			p.f2100.ClearHold()
			p.f1960.ClearHold()
			p.setState(v61CG2)
		}
	case v61CG2:
		// Until F's second reversal: NT, then silence.
		if p.evFRev {
			p.ntSyms = sym
			p.logf("NT %d symbols", p.ntSyms)
			p.statRTD(p.ntSyms * 1000 / p.baud)
			p.setState(v61CWaitR1)
			p.setTx(v61TxSilence)
			p.evR = false
		} else if p.count >= p.ms(2000) {
			return Error
		}
	case v61CWaitR1:
		if p.evR {
			p.evR = false
			p.r2Caps = 0
			if !p.clearTest {
				p.r2Caps = p.qualityCaps()
			}
			p.logf("rates we can receive: %04X", p.r2Caps)
			p.setState(v61CTrain)
			p.setTx(v61TxS)
		}
	case v61CTrain:
		p.training()
	case v61CR2:
		// R2 until R3 (R1 again until the answerer's second
		// training): its one rate.
		if !p.evR || p.txWordBit != 0 {
			break
		}
		p.evR = false
		if !p.evS {
			break
		}
		// R3 calls for a cleardown (9.1).
		if p.rWords[0]&v61Rates == 0 {
			p.logf("R3 %04X: cleardown", p.rWords[0])
			return Error
		}
		// The fastest of R3's rates (one, or more).
		if r := v61RateOfWord(p.rWords[0] & p.r2Caps); r != nil {
			p.takeRate(r)
			p.startE(v61CE, r)
		}
	case v61CE:
		return p.afterE()
	}
	return OK
}

// renegotiation runs the states of a rate renegotiation (clause 11).
// The initiator's R4 is answered by the responder's R5 (the rates that
// it can take now); then each sends E and B1 (24T) at the fastest rate
// of the two. The responder sends data until R4 is in.
func (p *v61Pump) renegotiation() Status {
	if p.state == v61RnClear {
		return p.clearDown()
	}
	if p.state != v61RnE && p.remoteRetrain() {
		p.retrain(true)
		return OK
	}
	if p.total >= p.renegEnd {
		p.retrain(false)
		return OK
	}
	switch p.state {
	case v61RnWaitR4:
		if p.evR {
			p.evR = false
			p.renegs++
			p.logf("rate renegotiation %d (remote)", p.renegs)
			p.statReneg(true)
			p.setState(v61RnPre)
			p.setTx(v61TxPre)
		}
	case v61RnPre:
		if p.txSyms < 64 {
			break
		}
		// R4 or R5: the rates we can take now, ours down from the
		// fastest; the scrambler from zeros, the differential code
		// from the preamble's last symbol (clause 11).
		w := p.qualityCaps()
		for i := range v61RateTab {
			if p.reneg == 1 && p.renegTo > 0 && v61RateTab[i].bps > p.renegTo {
				w &^= v61RateTab[i].bits
			}
		}
		p.rnW1 = w
		p.logf("R%d %04X", 3+p.reneg, p.w1Of(w))
		p.txScr = 0
		p.setState(v61RnR)
		p.startWords(v61TxR, p.w1Of(w), v61W2(p.voiceOK), v61W3(true))
	case v61RnR:
		// The initiator: R5 (or the remote's own R4).
		if p.reneg == 1 && p.evR {
			p.evR = false
			p.rnGotR = true
		}
		// E after 64T of R4 or R5 at least, at the end of a word: the
		// fastest rate of the two.
		if p.txWordBit != 0 || p.txSyms < 64 || (p.reneg == 1 && !p.rnGotR) {
			break
		}
		r := v61RateOfWord(p.rWords[0] & p.rnW1)
		if r == nil {
			// E (no rate) for 64T, then the line cleared (Note 2 of
			// 11.2).
			p.logf("no common rate in %04X: cleardown", p.rWords[0])
			e := v61W1(0) | rbHeader
			p.setState(v61RnClear)
			p.startWords(v61TxR, e, e, e)
			break
		}
		p.takeRate(r)
		p.startE(v61RnE, r)
	case v61RnE:
		return p.afterE()
	}
	return OK
}

// dataMode watches the data: the remote's renegotiation (its preamble,
// 11.2) or retrain (its G or F for 128T, clause 10), our own tests, a
// lost equalization, and the SNR for the statistics.
func (p *v61Pump) dataMode() {
	switch {
	case p.evPre:
		p.evPre = false
		p.renegotiate(true)
	case p.remoteRetrain():
		p.retrain(true)
	case p.retrainAt > 0 && p.count >= p.retrainAt && p.retrains == 0:
		p.retrain(false)
	case p.renegAt > 0 && p.count >= p.renegAt && p.renegs == 0:
		p.renegotiate(false)
	case p.rt.LinkReq > 0:
		// The modem's retrain (1) or rate renegotiation (2).
		q := p.rt.LinkReq
		p.rt.LinkReq = 0
		if q == 2 {
			p.renegotiate(false)
		} else {
			p.retrain(false)
		}
	case (p.lostSyms >= 2*p.baud || p.rxBadCtrl >= p.baud/70) && p.rx.Power > 0.5*p.dataPower && !p.lostOff:
		// The equalization lost: 2 s past its rate's limit, or the
		// control segments failing for 1 s, the signal there.
		p.logf("equalization lost (mse %.4f, %d bad control segments)", p.rxMSE, p.rxBadCtrl)
		p.lostSyms = 0
		p.rxBadCtrl = 0
		p.retrain(false)
	case p.rx.Power > 0.5*p.dataPower:
		p.snr = p.trainSNR()
		fc := float32(1800)
		if p.baud == 2800 {
			fc = 1680
		}
		p.statLineBoth(float32(p.baud), fc)
		p.statQam(&p.rx, float32(p.baud))
	}
}

// sample takes one received sample and returns the sample to send. The
// handshake runs at the symbol boundaries, and on each sample of
// silence and of the answer tone.
func (p *v61Pump) sample(x float32) (float32, Status) {
	r := OK
	if (p.txm != v61TxANS && p.tx.T+1/p.tx.Sps() >= 1) || p.txm == v61TxANS || p.txm == v61TxSilence {
		r = p.handshake()
	}
	if r == ChangeDP || r == Error {
		return 0, r
	}
	var y float32
	if p.txm == v61TxANS {
		y = v61TxAmplitude * p.ans.Next()
	} else {
		q := p.tx.Sample(p)
		switch p.txm {
		case v61TxTone:
			y = p.toneSign * v61TxAmplitude * p.tone.Next()
		case v61TxSilence:
		default:
			y = q
		}
	}
	p.lastTx = y
	p.rxSample(x)
	return y, r
}
