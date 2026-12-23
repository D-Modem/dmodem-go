// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The control channel of half-duplex V.34 (10.2.4/V.34). It is a port
// of v34_cc.cpp.
//
// It has 600 symbols/s and 1200 bit/s, both ways at once. The caller
// sends on a 1200 Hz carrier. The answerer sends on 2400 Hz (1 dB
// lower) with a guard tone of 1800 Hz (7 dB lower). A symbol has two
// bits, I1 first. The symbol is point 0 of the quarter
// superconstellation, (1, 1), turned clockwise by Z quarter turns,
// Z = Z' + 2 I2 + I1 (mod 4): the steps between the symbols carry the
// bits. The bits are scrambled as on the primary channel (the caller
// with GPC, the answerer with GPA).
//
//	PPh      32 symbols: point 0 four times, then turned by 180
//	         degrees four times
//	ALT      scrambled 0 1 alternations, the scrambler from 0
//	MPh      the MP frames of half-duplex (Tables 23 and 24/V.34)
//	E        20 scrambled ones, then data
//	Sh       point 0, then turned 90 degrees counterclockwise, ...
//	S-bar h  point 0 turned 180, then 270 degrees, ...
//	AC       point 0, then turned 180 degrees, ...
//
// The receiver finds PPh, Sh and AC from the steps between the symbols
// alone, at any carrier phase: 0 0 0 2 again and again (PPh), 3 1 3 1
// ... (Sh) and then 3 3 (S-bar h), 2 2 2 ... (AC).

const (
	ccSrate  = 9600
	ccBaud   = 600
	ccAlpha  = 0.5
	ccTxSpan = 4
	ccRxSpan = 6
	ccEqLen  = 16
	// ccAmp is the nominal level, as phase 2's: a sine of this
	// amplitude.
	ccAmp = 2988.0 * 1.41421
	// ccHist is the number of phase steps that the receiver keeps.
	ccHist = 32
	// ccLevelN is the number of symbols that give the remote's level
	// before the receiver can hold the timing and the gain.
	ccLevelN = 32
	// The symbols of the signal (counted in nlev) that set the
	// receiver at its start: after ccAcqFrom, to ccAcqTo the phase of
	// the symbol timing, then to ccAcqPhase the carrier's phase.
	ccAcqFrom, ccAcqTo, ccAcqPhase = 8, 16, 24
	// ccAcqMargin is the sum of shares (of the 8 symbols) that moves
	// the timing: PPh gives 2 half a symbol off, -2 at the right
	// phase. Noise cannot move a timing that is near right.
	ccAcqMargin = 1
)

// CcSeg is a segment of the control channel's transmitter.
type CcSeg int

// The segments of the control channel.
const (
	CcSilence CcSeg = iota
	CcPPh           // 32 symbols (10.2.4.5/V.34)
	CcALT           // scrambled 0 1 alternations, the scrambler from 0
	CcMPh           // MPh again and again, E after the one sent when MPToE is set (one at least)
	CcE             // 20 scrambled ones, then data
	CcData
	CcSh    // Sh, then S-bar h (10.2.3.3/V.34)
	CcShBar //
	CcAC
	CcOnes // scrambled ones: the turn-off
)

// ccPoint returns point 0 turned clockwise by z quarter turns.
func ccPoint(z int) dsp.Cplx {
	p := [4][2]float32{{1, 1}, {1, -1}, {-1, -1}, {-1, 1}}
	return dsp.Cplx{Re: p[z&3][0], Im: p[z&3][1]}
}

// ccQuarter returns the quarter turns of the point nearest to z.
func ccQuarter(z dsp.Cplx) int {
	if z.Re >= 0 {
		if z.Im >= 0 {
			return 0
		}
		return 1
	}
	if z.Im < 0 {
		return 2
	}
	return 3
}

// ccPPh returns the quarter turns of symbol i of PPh: 0 or 2.
func ccPPh(i int) int {
	k := (i % 32) / 2
	if (2*k*(k-1))%8 != 0 {
		return 2
	}
	return 0
}

// CcTx is the transmitter of the control channel.
type CcTx struct {
	qam      dsp.QamTx
	guard    dsp.Osc // the answerer's 1800 Hz guard tone
	guardAmp float32
	scr      uint32
	tap      int
	z        int // the differential encoder's state
	// Seg is the segment on the line, N the symbols of it sent.
	Seg CcSeg
	N   int
	// MP is the MPh that the transmitter sends.
	MP   MP
	bits []byte
	pos  int
	// MPSent counts the whole MPh sequences sent. MPToE sends E after
	// the MPh on the line.
	MPSent int
	MPToE  bool
	// Get fills its argument with the data bits. With no Get, ones.
	Get func(bits []byte)
	// Log, if set, takes the debug lines.
	Log func(format string, args ...any)
}

// Init makes the transmitter silent.
//
//   - caller: true for the caller's channel, false for the answerer's.
func (t *CcTx) Init(caller bool) {
	get, log := t.Get, t.Log
	*t = CcTx{Get: get, Log: log}
	amp := float32(ccAmp)
	if !caller {
		amp *= 0.891251 // -1 dB
	}
	carrier := float32(2400)
	if caller {
		carrier = 1200
	}
	t.qam.Init(ccSrate, carrier, ccBaud, ccAlpha, ccTxSpan, 1.41421, amp)
	if !caller {
		t.guardAmp = ccAmp * 0.446684 // -7 dB
	}
	t.guard.SetFreq(1800, ccSrate)
	t.tap = dsp.ScrGPA
	if caller {
		t.tap = dsp.ScrGPC
	}
	t.Seg = CcSilence
}

// Segment starts the segment s from the next symbol.
func (t *CcTx) Segment(s CcSeg) {
	t.logf("v34 cc tx: segment %d -> %d after %d symbols", t.Seg, s, t.N)
	t.Seg, t.N = s, 0
	switch s {
	case CcALT:
		t.scr = 0
	case CcMPh:
		t.bits, t.pos = nil, 0
		t.MPSent, t.MPToE = 0, false
	}
}

// logf writes a debug line if Log is set.
func (t *CcTx) logf(format string, args ...any) {
	if t.Log != nil {
		t.Log(format, args...)
	}
}

// NextSymbol returns the next symbol of the segment. E goes on to the
// data by itself after its 10 symbols.
func (t *CcTx) NextSymbol() dsp.Cplx {
	b := [2]int{1, 1}
	if t.Seg == CcMPh && t.pos >= len(t.bits) {
		// A whole MPh is out: E, or the next one. E comes after one
		// MPh at least: the remote's MPh can be in before ours starts
		// (the C++ modem then sends none, and the remote waits for
		// it).
		if len(t.bits) > 0 {
			t.MPSent++
		}
		if t.MPToE && t.MPSent > 0 {
			t.Segment(CcE)
		} else {
			t.bits, t.pos = t.MP.Build(), 0
		}
	}
	switch t.Seg {
	case CcSilence:
		t.N++
		return dsp.Cplx{}
	case CcPPh:
		t.z = ccPPh(t.N)
		t.N++
		return ccPoint(t.z)
	case CcSh:
		// It ends on the counterclockwise turn (an even length).
		t.z = 0
		if t.N&1 != 0 {
			t.z = 3
		}
		t.N++
		return ccPoint(t.z)
	case CcShBar:
		t.z = 2
		if t.N&1 != 0 {
			t.z = 1
		}
		t.N++
		return ccPoint(t.z)
	case CcAC:
		t.z = 0
		if t.N&1 != 0 {
			t.z = 2
		}
		t.N++
		return ccPoint(t.z)
	case CcALT:
		b[0] = 0
	case CcMPh:
		b[0], b[1] = int(t.bits[t.pos]), int(t.bits[t.pos+1])
		t.pos += 2
	case CcData:
		d := [2]byte{1, 1}
		if t.Get != nil {
			t.Get(d[:])
		}
		b[0], b[1] = int(d[0]&1), int(d[1]&1)
	}
	for k := range b {
		b[k] = dsp.Scramble(&t.scr, t.tap, b[k])
	}
	t.z = (t.z + 2*b[1] + b[0]) & 3
	t.N++
	if t.Seg == CcE && t.N == 10 {
		t.Segment(CcData)
	}
	return ccPoint(t.z)
}

// Sample returns the next line sample at 9600 Hz, with the guard tone.
func (t *CcTx) Sample() float32 {
	y := t.qam.Sample(t)
	if t.guardAmp != 0 {
		y += t.guardAmp * t.guard.Next()
	}
	return y
}

// CcRx is the receiver of the control channel.
type CcRx struct {
	qam    dsp.QamRx
	tap    int // the remote's scrambler
	scr    uint32
	q      int           // the last symbol's quarter turns
	steps  [ccHist]uint8 // between the symbols, the newest at steps[0]
	nsteps int
	// On is set while the remote's signal is there.
	On bool
	// Hold is set while the line goes by (the primary channel's turn):
	// the symbol timing is kept, nothing else.
	Hold bool
	// Ended is set when the remote's signal went after E: nothing is
	// taken (the primary channel's signal is not ours) until Resync.
	Ended bool
	pin   float32 // the power in the band (fast)
	level float32 // and its level when there (slow)
	nlev  int     // the symbols in level (to ccLevelN)
	// tdiff is the sum of the shares of the power between the symbol
	// instants less those at them, for the timing's phase; z4 the sum
	// of the symbols to the fourth power, for the carrier's phase
	tdiff float32
	z4    dsp.Cplx
	// Sym counts the symbols, MSE is the mean square error.
	Sym int
	MSE float32
	// What came: PPh, Sh then S-bar h, AC, an MPh, E.
	EvPPh, EvShBar, EvAC, EvMP, EvE bool
	decoding                        bool // bits from the symbols (after PPh or Sh)
	dataOn                          bool // E is in: the bits go to Put
	mpbits                          [188]byte
	mpN, mpLen, ones                int
	sr                              uint32 // the last bits, the newest in bit 0
	// MP is the remote's MPh.
	MP MP
	// Put takes the data bits.
	Put func(bits []byte)
	// Log, if set, takes the debug lines.
	Log func(format string, args ...any)
}

// Init sets up the receiver for the remote's channel.
//
//   - caller: true when we are the caller (we receive the answerer's
//     channel).
func (r *CcRx) Init(caller bool) {
	put, log := r.Put, r.Log
	*r = CcRx{Put: put, Log: log}
	r.tap = dsp.ScrGPC
	carrier := float32(1200)
	if caller {
		r.tap, carrier = dsp.ScrGPA, 2400
	}
	r.qam.Init(ccSrate, carrier, ccBaud, ccAlpha, ccRxSpan, ccEqLen, 2)
}

// logf writes a debug line if Log is set.
func (r *CcRx) logf(format string, args ...any) {
	if r.Log != nil {
		r.Log(format, args...)
	}
}

// Resync waits for PPh or Sh again. The equalizer and the carrier are
// kept.
func (r *CcRx) Resync() {
	r.logf("v34 cc rx: waiting for PPh or Sh")
	r.EvPPh, r.EvShBar, r.EvAC, r.EvMP, r.EvE = false, false, false, false, false
	r.decoding, r.dataOn, r.Ended, r.On = false, false, false, false
	r.pin = 0
	r.nsteps, r.mpN, r.ones, r.sr = 0, 0, 0, 0
}

// bit takes a descrambled bit: MPh frames, E, then data to Put.
func (r *CcRx) bit(b int) {
	if r.dataOn {
		if r.Put != nil {
			c := [1]byte{byte(b)}
			r.Put(c[:])
		}
		return
	}
	r.sr = r.sr<<1 | uint32(b)
	if r.mpN != 0 {
		r.mpbits[r.mpN] = byte(b)
		r.mpN++
		if r.mpN == 19 {
			r.mpLen = 88
			if b != 0 {
				r.mpLen = 188
			}
		}
		if r.mpN == r.mpLen {
			r.mpN = 0
			if r.MP.Parse(r.mpbits[:r.mpLen]) == nil {
				if !r.EvMP {
					r.logf("v34 cc rx: MPh type %d rate %d cc %d trellis %d mask %04x",
						r.MP.Type, r.MP.RateCA, r.MP.RateAC>>3, r.MP.Trellis, r.MP.RateMask)
				}
				r.EvMP = true
			} else {
				r.logf("v34 cc rx: MPh with a bad CRC")
			}
		}
		return
	}
	if b != 0 {
		r.ones++
	} else {
		r.ones = 0
	}
	if r.ones == 20 {
		r.logf("v34 cc rx: E at symbol %d", r.Sym)
		r.EvE, r.dataOn = true, true
		return
	}
	if r.sr&0x3FFFF == 0x3FFFE {
		for i := range 17 {
			r.mpbits[i] = 1
		}
		r.mpbits[17] = 0
		r.mpN, r.mpLen = 18, 0
	}
}

// ccIsPPh tells if the steps of the last 16 symbols are PPh's (15 of
// them at least).
func ccIsPPh(st *[ccHist]uint8) bool {
	for ph := range 4 {
		m := 0
		for k := range 16 {
			want := uint8(0)
			if (k+ph)%4 == 3 {
				want = 2
			}
			if st[k] == want {
				m++
			}
		}
		if m >= 15 {
			return true
		}
	}
	return false
}

// symbol takes the symbol in qam.Z: the decision, the equalizer and the
// carrier adapted on it, the step from the last. The steps give the
// signals, or the bits.
func (r *CcRx) symbol() {
	z := r.qam.Z
	qd := ccQuarter(z)
	d := ccPoint(qd)
	e := z.Sub(d).Pow() / 2
	r.Sym++
	r.MSE += 0.02 * (e - r.MSE)
	// Adapt on the decisions that look right (not on a signal that
	// fades out, nor on another one).
	if e < 0.5 {
		r.qam.Adapt(d, 0.01, 0.05, 0.001)
	}
	st := (qd - r.q) & 3
	r.q = qd
	copy(r.steps[1:], r.steps[:ccHist-1])
	r.steps[0] = uint8(st)
	if r.nsteps < ccHist {
		r.nsteps++
	}
	if !r.decoding && r.nsteps >= 16 {
		if ccIsPPh(&r.steps) {
			r.logf("v34 cc rx: PPh at symbol %d", r.Sym)
			r.EvPPh, r.decoding = true, true
		}
		// Sh's 3 1 3 1 ..., then 3 3.
		k := 1
		for k < 13 && int(r.steps[k]) == 1+2*(k&1) {
			k++
		}
		if k == 13 && r.steps[0] == 3 {
			r.logf("v34 cc rx: Sh, S-bar h at symbol %d", r.Sym)
			r.EvShBar, r.decoding = true, true
		}
		k = 0
		for k < 16 && r.steps[k] == 2 {
			k++
		}
		if k == 16 && !r.EvAC {
			r.logf("v34 cc rx: AC at symbol %d", r.Sym)
			r.EvAC = true
		}
		return
	}
	if r.decoding {
		r.bit(dsp.Descramble(&r.scr, r.tap, st&1))
		r.bit(dsp.Descramble(&r.scr, r.tap, st>>1))
	}
}

// Sample takes a line sample at 9600 Hz.
func (r *CcRx) Sample(x float32) {
	// The gain and the timing are held without the signal (once it
	// has had its level), as it fades too: it comes back at its level,
	// not into a gain that the silence or the primary channel moved.
	idle := r.Hold || r.Ended ||
		(r.nlev >= ccLevelN && (!r.On || r.pin < 0.5*r.level))
	r.qam.TimingHold, r.qam.AgcHold = idle, idle
	if r.Hold {
		r.qam.DTheta, r.qam.TAdj = 0, 0
		x = 0
	}
	if !r.qam.Sample(x) || r.Hold || r.Ended {
		return
	}
	// The power in the band (the matched filter's, before the gain),
	// fast: on from a tenth of the level that it had.
	g2 := r.qam.AgcGain * r.qam.AgcGain
	var p float32
	if g2 > 0 {
		p = r.qam.Y.Pow() / g2
	}
	r.pin += 0.25 * (p - r.pin)
	on := r.pin > 2000 && (r.level == 0 || r.pin > 0.1*r.level)
	if on != r.On {
		state := "off"
		if on {
			state = "on"
		}
		r.logf("v34 cc rx: signal %s at symbol %d (%.0f, level %.0f)", state, r.Sym, r.pin, r.level)
	}
	if !on && r.On && r.dataOn {
		r.Ended = true
	}
	if r.newStart(on) {
		r.logf("v34 cc rx: a new start at symbol %d (%.0f, level %.0f)", r.Sym, r.pin, r.level)
		r.nlev, r.level, r.tdiff, r.z4 = 0, 0, 0, dsp.Cplx{}
	}
	r.On = on
	if r.On && !r.Ended {
		// The mean of the first ccLevelN symbols, then slowly: the
		// start of the signal can be some times stronger than the
		// rest, and a level from it held the timing and the gain for
		// some hundred symbols.
		if r.nlev < ccLevelN {
			r.nlev++
		}
		a := float32(0.01)
		if r.nlev < ccLevelN {
			a = 1 / float32(r.nlev)
		}
		r.level += a * (r.pin - r.level)
		r.acquire()
		r.symbol()
	}
}

// newStart tells that the level and the start must be found again,
// before a signal is known (no PPh or Sh yet): a signal went before it
// had its level (the end of another one), or a much stronger one comes
// after the start (the start was on noise).
//
//   - on: the signal is there now.
func (r *CcRx) newStart(on bool) bool {
	if r.decoding {
		return false
	}
	return (!on && r.On && r.nlev < ccLevelN) ||
		(on && r.nlev >= ccAcqPhase && r.pin > 4*r.level)
}

// acquire sets the phase of the symbol timing, then the carrier's
// phase, at the start of the signal. The timing loop has a point of no
// correction half a symbol from the right phase, and the carrier loop
// one between two points (where no decision is good enough to adapt
// on). On a line without noise (digital silence before the signal) the
// loops can stay there, and the start-up fails.
//
// When the power between the symbol instants is the higher, the timing
// goes half a symbol on. The carrier's phase then comes from the
// symbols to the fourth power: the four points (45, 135, 225 and 315
// degrees) give -1 each. Only an error of more than 22.5 degrees is
// corrected: the carrier loop takes a smaller one, and noise makes the
// estimate less sure.
func (r *CcRx) acquire() {
	switch {
	case r.nlev <= ccAcqFrom || r.nlev > ccAcqPhase:
	case r.nlev <= ccAcqTo:
		// (each symbol's share, as the gain still moves)
		y, m := r.qam.Y.Pow(), r.qam.Mid.Pow()
		if y+m > 0 {
			r.tdiff += (m - y) / (y + m)
		}
		if r.nlev == ccAcqTo && r.tdiff > ccAcqMargin {
			r.logf("v34 cc rx: the timing half a symbol on (%.3g)", r.tdiff)
			r.qam.Half = !r.qam.Half
		}
	default:
		z2 := r.qam.Z.Mul(r.qam.Z)
		r.z4 = r.z4.Add(z2.Mul(z2))
		if r.nlev == ccAcqPhase {
			// the phase error, -45 to 45 degrees
			d := float32(math.Atan2(float64(-r.z4.Im), float64(-r.z4.Re))) / 4
			if dd := float64(d); dd > math.Pi/8 || dd < -math.Pi/8 {
				r.logf("v34 cc rx: the carrier's phase %.1f degrees on", d*180/math.Pi)
				r.qam.Theta += d
			}
		}
	}
}
