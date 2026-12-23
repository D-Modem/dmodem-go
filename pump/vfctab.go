// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The tables and the small parts of V.FC's start-up: the symbol rates,
// the training points and their differential code, the scrambler, the
// messages of phase 2 and the steps of each phase. They are the Go form
// of the tables of dsp/dp_vfc.cpp.

import "github.com/D-Modem/dmodem-go/dsp"

// The levels and the filters of V.FC.
const (
	vfcTxAmplitude = 4900 * 1.41421

	// Phase 2: 800 baud.
	vfcP2Baud  = 800
	vfcP2Alpha = 0.5
	vfcP2Span  = 6

	// Phases 3, 4 and the data.
	vfcAlpha = 0.12
	vfcSpan  = 16
	vfcEqLen = 32
	// vfcTopN is the fastest rate offered, in units of 2400 bit/s
	// (26400). The equalized signal is about 30 dB above its noise,
	// which is not enough for 28800.
	vfcTopN = 11
	// vfcPower is the power of the training points.
	vfcPower = 2.0
)

// vfcBaud is one symbol rate of V.FC.
type vfcBaud struct {
	baud, carrier float32
	v34           int // the index of the symbol rate in V.34's table
}

// vfcBauds are the symbol rates, by the index of the capability bits
// (V.34's order). The Courier's are its codec's rates / 3.
var vfcBauds = [...]vfcBaud{
	{2400, 1800, 0},
	{52000.0 / 19, 1828, 1},
	{2800, 1866.7, 2},
	{56800.0 / 19, 1993, 3},
	{3200, 1920, 4},
	{30800.0 / 9, 30800.0 / 9 * 4 / 7, 5},
}

// vfcR5 is 1 / sqrt(5).
const vfcR5 = 0.4472136

// vfcQPSK are the QPSK points of the training, in units whose mean
// power is 2 (that of the data): (3, 1) / sqrt(5).
var vfcQPSK = [4]dsp.Cplx{
	{Re: -3 * vfcR5, Im: -1 * vfcR5}, {Re: -1 * vfcR5, Im: 3 * vfcR5},
	{Re: 1 * vfcR5, Im: -3 * vfcR5}, {Re: 3 * vfcR5, Im: 1 * vfcR5},
}

// vfcDiff is the differential code: the next point from the dibit d and
// the last point p is vfcDiff[d<<2|p].
var vfcDiff = [16]int{2, 0, 3, 1, 3, 2, 1, 0, 0, 1, 2, 3, 1, 3, 0, 2}

// vfcTurnDibit is the dibit of a turn by k quarter turns counter
// clockwise.
var vfcTurnDibit = [4]int{2, 0, 1, 3}

// vfcProbe is the probe of phase 2, as points.
var vfcProbe = [16]int{0, 0, 0, 0, 0, 2, 3, 1, 0, 3, 0, 3, 0, 1, 3, 2}

// vfcFinal are the final rate words by data rate index (14400 to
// 28800), and vfcRateBit the bit of each in the rate mask.
var (
	vfcFinal   = [7]uint16{0x004a, 0x010a, 0x020a, 0x040a, 0x100a, 0x200a, 0x400a}
	vfcRateBit = [7]uint16{0x0040, 0x0100, 0x0200, 0x0400, 0x1000, 0x2000, 0x4000}
)

// The fixed bits of the rate words.
const (
	vfcRateBits   = 0x7740
	vfcMaskFixed  = 0x8885
	vfcFinalFixed = 0x000a
)

// The messages of phase 2: their sync and the values that the Courier
// sends.
const (
	vfcSync    = 0xd849
	vfcT0Other = 0x100 // type 0: the bits besides the symbol rates
	vfcT5      = 0x255
	vfcT1      = 0x083
	vfcT2      = 0x170
	vfcT3      = 0x000
	vfcT7Done  = 0x07f
)

// vfcScr is V.FC's scrambler: n bits a symbol go into a 32-bit register
// at bit 23, with the taps at bit 0 and at bit tap (5: 1 + x^-18 +
// x^-23, the caller's; 18: 1 + x^-5 + x^-23, the answerer's).
type vfcScr struct {
	r   uint32
	tap int
}

// scramble returns n bits of in scrambled.
//
//   - in: the bits, from bit 0.
//   - n: the number of bits, 1 or 2.
func (s *vfcScr) scramble(in, n int) int {
	o := int((s.r>>s.tap ^ s.r ^ uint32(in)) & (1<<n - 1))
	s.r = (s.r | uint32(o)<<23) >> n
	return o
}

// descramble returns n bits of in descrambled.
//
//   - in: the line bits, from bit 0.
//   - n: the number of bits, 1 or 2.
func (s *vfcScr) descramble(in, n int) int {
	o := int((s.r>>s.tap ^ s.r ^ uint32(in)) & (1<<n - 1))
	s.r = (s.r | uint32(in)<<23) >> n
	return o
}

// v34 returns the register as V.34's scrambler (dsp.Scramble) holds
// it: the newest bit at bit 0.
func (s *vfcScr) v34() uint32 {
	var v uint32
	for i := range 23 {
		v |= (s.r >> (22 - i) & 1) << i
	}
	return v
}

// vfcTap returns the tap of a side's scrambler as vfcScr has it.
func vfcTap(caller bool) int {
	if caller {
		return 5
	}
	return 18
}

// vfcV34Tap returns the tap of a side's scrambler as dsp.Scramble has
// it, for the data.
func vfcV34Tap(caller bool) int {
	if caller {
		return 18
	}
	return 5
}

// vfcFrame makes the 20 dibits of a phase 2 message: the sync, the
// type, the value and the check.
//
//   - t: the type, 0 to 15.
//   - v: the value, 12 bits.
//   - d: the dibits made.
func vfcFrame(t, v int, d *[20]int) {
	c := ^(v>>4 + v>>8 + v + t) & 0xf
	for k := range 8 {
		d[k] = vfcSync >> (2 * k) & 3
	}
	x := [12]int{t & 3, t >> 2 & 3, v & 3, v >> 2 & 3, 2, 3,
		v >> 4 & 3, v >> 6 & 3, v >> 8 & 3, v >> 10 & 3, c & 3, c >> 2 & 3}
	copy(d[8:], x[:])
}

// vfcUntil is what a step waits for besides its count.
type vfcUntil int

// The conditions of the steps.
const (
	uNone    vfcUntil = iota
	uRev2             // the answerer's second reversals
	uHeard            // a message of the other side
	uT0               // the other side's type 0
	uT7               // the other side's type 7, done
	uTrained          // our receiver trained (phase 4)
	uTable            // the other side's table (phase 4)
	uMask             // the other side's rate mask (phase 4)
)

// The signals of phase 2.
const (
	p2Sil = iota
	p2Rev
	p2Probe
	p2Ones0
	p2Ones
	p2Msg
	p2End
)

// p2Step is one step of phase 2: a signal for a count of symbols (of
// messages), or until something is received.
type p2Step struct {
	op      int
	carrier float32
	count   int // symbols (messages: frames); the least, with until
	until   vfcUntil
	typ     int
	value   int // -1: our type 0
}

// vfcP2Caller are the caller's steps of phase 2.
var vfcP2Caller = []p2Step{
	{p2Sil, 0, 8, uNone, 0, 0},
	{p2Rev, 1825, 80, uNone, 0, 0},
	{p2Probe, 1975, 0, uRev2, 0, 0},
	{p2Sil, 0, 10, uNone, 0, 0},
	{p2Rev, 1025, 80, uNone, 0, 0},
	{p2Ones0, 1025, 80, uNone, 0, 0},
	{p2Msg, 1025, 4, uT0, 0, -1},
	{p2Msg, 1025, 4, uNone, 5, vfcT5},
	{p2Msg, 1025, 4, uNone, 2, vfcT2},
	{p2Msg, 1025, 4, uNone, 3, vfcT3},
	{p2Msg, 1025, 1, uT7, 7, vfcT7Done},
	{p2End, 0, 0, uNone, 0, 0},
}

// vfcP2Answerer are the answerer's steps of phase 2.
var vfcP2Answerer = []p2Step{
	{p2Sil, 0, 72, uNone, 0, 0},
	{p2Rev, 2400, 80, uNone, 0, 0},
	{p2Probe, 1950, 176, uNone, 0, 0},
	{p2Sil, 0, 10, uNone, 0, 0},
	{p2Rev, 2400, 80, uNone, 0, 0},
	{p2Ones0, 2400, 80, uNone, 0, 0},
	{p2Ones, 2400, 0, uHeard, 0, 0},
	{p2Msg, 2400, 4, uNone, 0, -1},
	{p2Msg, 2400, 4, uNone, 5, vfcT5},
	{p2Msg, 2400, 4, uNone, 1, vfcT1},
	{p2Msg, 2400, 4, uNone, 2, vfcT2},
	{p2Msg, 2400, 4, uNone, 3, vfcT3},
	{p2Msg, 2400, 4, uT7, 7, 0},
	{p2Msg, 2400, 3, uNone, 7, vfcT7Done},
	{p2Ones, 2400, 4, uNone, 0, 0},
	{p2End, 0, 0, uNone, 0, 0},
}

// The signals of phases 3 and 4.
const (
	tSil   = iota
	tS     // points 0 and 2 in turn
	tSB    // S-bar: points 3 and 1 in turn
	tTwo   // the scrambler from 0, 2-phase
	tFour  // 4-phase
	tOnes  // ones, differential
	tZeros // zeros, differential
	tWord  // a word, 2 bits a symbol from bit 16 - 2 count up
	tMask  // the rate mask, a word
	tFinal // the rate chosen, a word
	tData  // the data
	tEnd   // nothing more
)

// trnStep is one step of phases 3 and 4.
type trnStep struct {
	op    int
	param uint16
	count int
	until vfcUntil
}

// vfcP3Answerer are the answerer's steps of phase 3.
var vfcP3Answerer = []trnStep{
	{tSil, 0, 16, uNone},
	{tS, 0, 250, uNone},
	{tS, 0, 256, uNone},
	{tSB, 0, 16, uNone},
	{tTwo, 0, 256, uNone},
	{tFour, 0, 1024, uNone},
	{tOnes, 0, 6912, uNone},
	{tZeros, 0, 344, uNone},
	{tEnd, 0, 0, uNone},
}

// vfcP3Caller are the caller's steps of phase 3.
var vfcP3Caller = vfcP3Answerer[1:]

// vfcP4Steps are the steps of phase 4, the same for both sides. The Courier
// sends its table as soon as its receiver is trained, and takes ours
// only after that: ours goes after its own.
var vfcP4Steps = []trnStep{
	{tS, 0, 256, uNone},
	{tSB, 0, 16, uNone},
	{tTwo, 0, 256, uNone},
	{tFour, 0, 1024, uNone},
	{tOnes, 0, 16, uNone},
	{tOnes, 0, 1, uTrained},
	{tOnes, 0, 1, uTable},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0a0a, 4, uNone}, {tWord, 0, 8, uNone},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0909, 4, uNone}, {tWord, 0, 8, uNone},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0808, 4, uNone}, {tWord, 0, 8, uNone},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0202, 4, uNone}, {tWord, 0, 8, uNone},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0101, 4, uNone}, {tWord, 0, 8, uNone},
	{tWord, 0xd9ab, 8, uNone}, {tWord, 0x0000, 4, uNone}, {tWord, 0, 8, uNone},
	{tOnes, 0, 4, uNone},
	{tWord, 0xaaaa, 4, uNone},
	{tMask, 0, 64, uMask},
	{tFinal, 0, 32, uNone},
	{tData, 0, 0, uNone},
}

// vfcTrn makes the training's points as the script does: the
// transmitter's own, and the receiver's copy of the other side's.
type vfcTrn struct {
	scr   vfcScr
	prev  int // the last point
	phase int // in S and S-bar
}

// init starts from the beginning.
//
//   - tap: the scrambler's tap (vfcTap).
func (g *vfcTrn) init(tap int) { *g = vfcTrn{scr: vfcScr{tap: tap}} }

// next returns the next point of the signal op, or -1 for none.
//
//   - op: the signal (tS to tFinal).
//   - word: the word of tWord, tMask and tFinal.
//   - cnt: the symbols left in the step, from its count down to 1.
func (g *vfcTrn) next(op int, word uint16, cnt int) int {
	switch op {
	case tS:
		g.phase ^= 1
		g.prev = 2 * (1 - g.phase)
	case tSB:
		g.phase ^= 1
		g.prev = 3 - 2*(1-g.phase)
	case tTwo:
		g.prev = 3 * (g.scr.scramble(3, 2) & 1)
	case tFour:
		g.prev = g.scr.scramble(3, 2)
	case tOnes:
		g.prev = vfcDiff[g.scr.scramble(3, 2)<<2|g.prev]
	case tZeros:
		g.prev = vfcDiff[g.scr.scramble(0, 2)<<2|g.prev]
	case tWord, tMask, tFinal:
		s := int(word >> (-2 * cnt & 15) & 3)
		g.prev = vfcDiff[g.scr.scramble(s, 2)<<2|g.prev]
	default:
		return -1
	}
	return g.prev
}

// The search for the known training.
const (
	vfcKnown     = 16 + 256 + 1024 // the training from S-bar's start
	vfcMatchWin  = 24              // matched over this many symbols of the 2-phase part
	vfcMatchFind = 96              // the positions searched
)
