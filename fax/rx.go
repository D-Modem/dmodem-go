// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// The stages of a receiver.
const (
	rxSearch = iota // looking for the training
	rxTrain         // in it (found on its reference symbols)
	rxData          //
)

// Memory is what a V.17 short train needs from the long train before
// it: the equalizer, the gain and the clock offset.
type Memory struct {
	mod     Mod
	eq      [dsp.QamMaxEq]dsp.Cplx
	agcGain float32
	tAdj    float32 // the timing loop's integrator: the clock offset
	valid   bool
}

// eqCopy is a copy of the equalizer with its gain and clock offset.
type eqCopy struct {
	eq   [dsp.QamMaxEq]dsp.Cplx
	gain float32
	tAdj float32
	have bool
}

// Rx is a fax receiver. It finds the training by the correlation of
// the phase steps with a local copy, which gives the symbol count to the
// start of the data, the absolute carrier phase and known symbols for
// the equalizer. It is a port of FaxRx of dsp/fax_modems.cpp.
type Rx struct {
	mod        Mod
	shortTrain bool
	rate       int
	qam        dsp.QamRx
	drop       dsp.LevelDropHold // holds qam through a short drop in data
	fsk        pump.FskDemod
	nstates    int // the phase states for the training sync
	stage      int
	segSym     int
	lastState  int
	steps      [32]int
	nsteps     int
	ref        []int8 // the training symbols as absolute phase states
	scr        uint32
	scrCount   int
	state      int
	vit        dsp.Viterbi
	dataSym    int // the trellis symbols fed to the decoder
	mse        float32
	mseFast    float32
	dataPower  float32
	// Carrier tells that a carrier is present.
	Carrier bool
	// Trained tells that data flows.
	Trained bool
	// CarrierRun counts the samples since Carrier changed: positive
	// with a carrier, negative without.
	CarrierRun int

	detPwr, detAlpha    float32 // the fast power for the carrier detection
	detFloor, detLevel  float32 // the noise floor, the signal level
	detHold             int     // samples before a carrier may start
	detOnAmp, detOffAmp float32
	detOffMin, detOffN  int
	agcAlpha            float32 // the normal AGC speed
	onset               int     // symbols since the carrier came on
	symPow, midPow      float32 // the timing check on the alternations
	zh                  [2]dsp.Cplx
	altRun, altEnd      int
	mem                 eqCopy // the equalizer of a long train
	useMem              bool
	good, newer         eqCopy
	bridgeHits          int
	bridge              uint16
	strictBridge        bool // the bridge's symbols are the reference's (V.33)
	trnErr, bridgeErr   float32
	trnN, bridgeN       int
	constRun            int
	zpow, zpowSlow      float32
	putBit              func(int)
}

// Init sets up a receiver.
//
//   - m: the modulation.
//   - shortTrain: the V.17 short training.
//   - rate: the sample rate.
//   - putBit: gets the descrambled data bits once trained.
//   - mem: what a V.17 long train left, or nil.
func (r *Rx) Init(m Mod, shortTrain bool, rate int, putBit func(int), mem *Memory) {
	*r = Rx{mod: m, shortTrain: shortTrain, rate: rate, putBit: putBit, bridge: v17BridgeWord}
	if m == ModV21 {
		r.fsk.Init(1650, 1850, 300, rate)
		return
	}
	in := m.info()
	r.qam.Init(rate, in.carrier, in.baud, in.alpha, 6, 32, in.power)
	r.detAlpha = 1 / (0.005 * float32(rate))
	r.detOnAmp, r.detOffAmp = 150, 100
	// V.17: OFF 30 to 50 ms after the signal falls; V.27ter 5 to 15 ms,
	// the detector's own.
	if m.isV17() {
		r.detOffMin = v17OffMs * rate / 1000
	}
	r.detHold = rate / 25 // learn the noise floor first
	r.detFloor = 1e12
	r.agcAlpha = r.qam.AgcAlpha
	r.altEnd = -1
	r.nstates = 8
	if m.isV17() {
		r.nstates = 4
	}
	r.makeReference()
	if m.isV17() {
		r.vit.Init(in.v17, in.bits)
	}
	// A short train only touches up what the long one learned.
	if shortTrain && mem != nil && mem.valid && mem.mod.isV17() {
		r.mem = eqCopy{eq: mem.eq, gain: mem.agcGain, tAdj: mem.tAdj, have: true}
		r.useMem = true
	}
}

// SetBridge sets the V.17 bridge word that the receiver expects (V.33:
// its rate signal) and makes the reference again.
//
//   - w: the word.
//   - strict: the bridge's symbols are the reference's, not the nearest
//     of A, B, C and D.
func (r *Rx) SetBridge(w uint16, strict bool) {
	r.bridge = w
	r.strictBridge = strict
	if r.mod.isV17() {
		r.makeReference()
	}
}

// SetDetector sets the carrier detector of a leased line (V.29, V.33).
//
//   - onAmp, offAmp: the ON and OFF levels as tone amplitudes.
//   - offMs: the time that the OFF condition must last.
func (r *Rx) SetDetector(onAmp, offAmp float32, offMs int) {
	r.detOnAmp, r.detOffAmp = onAmp, offAmp
	r.detOffMin = offMs * r.rate / 1000
}

// Training tells that the receiver is in the far end's training.
func (r *Rx) Training() bool { return r.stage == rxTrain }

// InData tells that the receiver is through the training.
func (r *Rx) InData() bool { return r.stage == rxData }

// MSE returns the error of the data symbols, of the constellation's
// power.
func (r *Rx) MSE() float32 { return r.mse }

// AltRun returns the length of the current alternation (the training's
// start), ConstRun the data symbols in a row that were the one before
// (an unmodulated carrier).
func (r *Rx) AltRun() int   { return r.altRun }
func (r *Rx) ConstRun() int { return r.constRun }

// TrainErr returns the mean error of the training symbols against the
// reference (past the first 64), and BridgeErr the same over the V.17
// bridge alone.
func (r *Rx) TrainErr() float32  { return r.trnErr / float32(max(r.trnN, 1)) }
func (r *Rx) BridgeErr() float32 { return r.bridgeErr / float32(max(r.bridgeN, 1)) }

// Save keeps the trained equalizer for a later short train: V.17, when
// a good one was seen. Else mem stays as it was.
func (r *Rx) Save(mem *Memory) {
	if !r.mod.isV17() || !r.good.have {
		return
	}
	*mem = Memory{mod: r.mod, eq: r.good.eq, agcGain: r.good.gain, tAdj: r.good.tAdj, valid: true}
}

// stateOf returns the phase state of a received symbol: V.17 the
// nearest of A, B, C and D (0 to 3), else the nearest multiple of 45
// degrees (0 to 7).
func (r *Rx) stateOf(z dsp.Cplx) int {
	if r.mod.isV17() {
		return dsp.NearestPoint(dsp.V32ABCD[:], 4, z, 1)
	}
	a := dsp.Atan2f(z.Im, z.Re) / float32(math.Pi/4)
	return int(math.RoundToEven(float64(a))) & 7
}

// refPoint returns the point that reference symbol k is sent as.
func (r *Rx) refPoint(k int) dsp.Cplx {
	s := int(r.ref[k])
	switch {
	case r.mod.isV17():
		return dsp.V32ABCD[s]
	case r.mod.isV29():
		// the C and D points of this rate
		off := r.mod.info().v29
		if s == r.stateOf(v29CDCD[off]) {
			return v29CDCD[off]
		}
		return v29CDCD[off+1]
	}
	return v27Points[s]
}

// makeReference makes the training symbols as phase states, and the
// scrambler state at the start of the data path.
func (r *Rx) makeReference() {
	trn := trnLen(r.mod, r.shortTrain)
	n := trn
	if r.mod.isV17() {
		n += 64 // the bridge is known too
	}
	r.ref = make([]int8, n)
	switch {
	case r.mod.isV17():
		scr := uint32(0x2ECDD5)
		state := 0
		for k := range n {
			if k < trn {
				b1 := dsp.Scramble(&scr, dsp.ScrGPC, 1)
				b2 := dsp.Scramble(&scr, dsp.ScrGPC, 1)
				state = cdbaToABCD[b1<<1|b2]
			} else {
				shift := ((k - trn) & 7) << 1
				b1 := dsp.Scramble(&scr, dsp.ScrGPC, int(r.bridge>>shift))
				b2 := dsp.Scramble(&scr, dsp.ScrGPC, int(r.bridge>>(shift+1)))
				state = (state + dibitToStep[b1<<1|b2]) & 3
			}
			r.ref[k] = int8(state)
		}
		r.scr = scr
	case r.mod.isV29():
		off := r.mod.info().v29
		tscr := uint32(0x2A)
		for k := range n {
			r.ref[k] = int8(r.stateOf(v29CDCD[off+v29TrnBit(&tscr)]))
		}
		r.scr = 0
	default:
		// The regular reversals leave the state at 50 * 4 = 0 mod 8.
		scr := uint32(0x3C)
		count, state := 0, 0
		for k := range n {
			b1 := scr7(&scr, &count, 1)
			scr7(&scr, &count, 1)
			scr7(&scr, &count, 1)
			state = (state + b1<<2) & 7
			r.ref[k] = int8(state)
		}
		r.scr, r.scrCount = scr, count
	}
}

// bitsOut sends the n bits of a symbol's value through the descrambler,
// to putBit once trained.
//
//   - q: the value.
//   - n: its bits.
//   - msbFirst: the highest bit first.
func (r *Rx) bitsOut(q, n int, msbFirst bool) {
	for k := range n {
		bit := (q >> k) & 1
		if msbFirst {
			bit = (q >> (n - 1 - k)) & 1
		}
		switch {
		case r.mod.isV26():
			// V.26: not scrambled.
		case r.mod.isV27():
			bit = descr7(&r.scr, &r.scrCount, bit)
		default:
			bit = dsp.Descramble(&r.scr, dsp.ScrGPC, bit)
		}
		if r.Trained {
			r.putBit(bit)
		}
	}
}

// dataStart sets the V.17 loops for the data. The training leaves the
// level and the timing known; the data itself moves the rest:
//   - The AGC is 16 times slower: runs of outer or inner points move
//     the gain.
//   - The AGC aims at the data's mean power, a little higher at 14400
//     and 12000 than the training's.
//   - Gardner's timing error on the data is noisier than on the
//     training: half the training's gain.
func (r *Rx) dataStart() {
	if !r.mod.isV17() {
		return
	}
	in := r.mod.info()
	f := in.dataPower / in.power
	r.qam.AgcTarget *= f
	r.qam.AgcPwr *= f
	r.qam.AgcAlpha = r.agcAlpha / v17DataAgcSlower
	// After a short train the timing is still the long train's: the
	// loop stays at its training gain to take up the new phase, from
	// the long train's clock offset.
	r.qam.KtP = 0.015 * r.qam.Sps()
	if r.shortTrain {
		r.qam.KtP = 0.03 * r.qam.Sps()
		if r.useMem {
			r.qam.TAdj = r.mem.tAdj
		}
	}
}

// dataSymbol handles a data symbol: the decision (V.17: the Viterbi
// decoder's, late), the bits out, the error and power estimates, the
// V.17 gain correction, the equalizer's adaptation and the copies of a
// good equalizer for Save.
func (r *Rx) dataSymbol() {
	z := r.qam.Z
	in := r.mod.info()
	n := in.bits
	var d dsp.Cplx
	if r.mod.isV17() {
		best := r.vit.Nearest(z)
		q, _ := r.vit.DecodeNearest()
		d = in.v17[best]
		r.dataSym++
		if q >= 0 {
			// Symbols leave the decoder ViterbiDepth - 1 late.
			if r.dataSym-(dsp.ViterbiDepth-1) > onesLen(r.mod) {
				r.Trained = true
			}
			r.bitsOut(q, n, false)
		}
	} else {
		pts, npts, step := v27Points[:], 8, 1
		if r.mod.isV29() {
			pts = v29Points[:]
		}
		if r.mod == ModV29_9600 {
			npts = 16
		}
		if r.mod == ModV29_4800 {
			step = 2 // the even points
		}
		best := dsp.NearestPoint(pts, npts, z, step)
		d = pts[best]
		phase := best & 7
		dp := (phase - r.state) & 7
		r.state = phase
		if r.dataSym++; r.dataSym > onesLen(r.mod) {
			r.Trained = true
		}
		switch {
		case n == 2:
			// V.29 4800, V.27ter 2400 and V.26
			st := &steps4
			if r.mod.isV27() {
				st = r.mod.dibitSteps()
			}
			bits := 0
			for bits < 4 && st[bits] != dp {
				bits++
			}
			r.bitsOut(bits&3, 2, true)
		default:
			bits := 0
			for bits < 8 && steps8[bits] != dp {
				bits++
			}
			bits &= 7
			if r.mod == ModV29_9600 {
				r.bitsOut((best>>3)<<3|bits, 4, true)
			} else {
				r.bitsOut(bits, 3, true)
			}
		}
	}
	// The timing loop slows down once it has surely settled (a short
	// train leaves it little time).
	if r.dataSym == v17STFastSyms {
		r.qam.KtP = 0.015 * r.qam.Sps()
	}
	if r.dataSym == 1000 {
		r.qam.KtP = 0.005 * r.qam.Sps()
		r.qam.KtGi = 0.003
	}
	if r.dataSym == 1 {
		r.dataPower = r.qam.Power
	}
	// V.17: the C++ library's data constellation comes some 1.4 dB
	// below its training. Scrambled data has the constellation's mean
	// power: follow it, slowly, and only on a clear error.
	if r.dataSym == 150 {
		r.zpowSlow = r.zpow
	}
	// The decisions on a drop are no data: nothing to learn from them.
	if r.qam.Hold {
		return
	}
	r.mse += 0.01 * (z.Sub(d).Pow()/in.dataPower - r.mse)
	r.zpow += 0.01 * (z.Pow() - r.zpow)
	r.zpowSlow += 0.002 * (z.Pow() - r.zpowSlow)
	if r.mod.isV17() && r.dataSym >= 600 && r.dataSym&255 == 0 &&
		r.zpowSlow > r.mse*in.dataPower {
		// The signal's part of the power: less the noise around the
		// decisions.
		f := float32(math.Sqrt(float64(in.dataPower / (r.zpowSlow - r.mse*in.dataPower))))
		if float32(math.Abs(float64(f-1))) > 0.06 {
			f = max(0.9, min(1+0.5*(f-1), 1.1))
			for k := range r.qam.EqLen {
				r.qam.Eq[k] = r.qam.Eq[k].Scale(f)
			}
			r.zpow *= f * f
			r.zpowSlow *= f * f
		}
	}
	// Nothing to learn once the carrier is gone. The training of V.29
	// and V.27ter only covers one axis: the equalizer still learns fast
	// at the start of the data.
	if r.Carrier {
		mu := float32(0.005)
		if !r.mod.isV17() {
			switch {
			case r.dataSym < 100:
				mu = 0.03
			case r.dataSym < 300:
				mu = 0.015
			}
		}
		r.qam.Adapt(d, mu, 0.02, 0.0002)
	}
	// Keep a copy of a good equalizer for a later short train (the end
	// of the signal would spoil the live one).
	r.mseFast += 0.1 * (z.Sub(d).Pow()/in.dataPower - r.mseFast)
	if r.mod.isV17() && r.mse < 0.01 && r.mseFast < 0.01 &&
		r.qam.Power > 0.5*r.dataPower && r.dataSym&127 == 0 {
		// The newest copy may already see the end of the signal: the
		// saved one is the copy before it.
		r.good = r.newer
		r.newer = eqCopy{eq: r.qam.Eq, gain: r.qam.AgcGain, tAdj: r.qam.TAdj, have: true}
	}
}

// windowMatch tells how well the last 32 phase steps fit the reference
// that ends at symbol k.
func (r *Rx) windowMatch(k int) int {
	match := 0
	for i := range 32 {
		if r.steps[i] == int(r.ref[k-31+i]-r.ref[k-32+i])&(r.nstates-1) {
			match++
		}
	}
	return match
}

// trackAlternations follows the alternations before the training. The
// V.29 and V.27ter training sequences repeat every 127 symbols: the end
// of the alternations tells which period is being received.
func (r *Rx) trackAlternations(z dsp.Cplx) {
	d1 := z.Sub(r.zh[0]).Pow()
	d2 := z.Sub(r.zh[1]).Pow()
	if d2 < 0.25*d1 {
		r.altRun++
	} else {
		if r.altRun >= 16 {
			r.altEnd = r.onset
		}
		r.altRun = 0
	}
	r.zh[1] = r.zh[0]
	r.zh[0] = z
}

// symbol handles a symbol from the demodulator: the search for the
// training (the phase steps against the reference give the symbol's
// place in it and the absolute phase), the training on the known
// symbols, then the data.
func (r *Rx) symbol() {
	z := r.qam.Z
	in := r.mod.info()
	switch r.stage {
	case rxSearch:
		if r.Carrier {
			if r.onset++; r.onset == 6 {
				r.qam.TimingHold = false
			}
		}
		if r.onset == 48 {
			r.qam.AgcAlpha = r.agcAlpha
		}
		// On the alternations the symbol samples are the strong ones;
		// when the mid samples are, the timing started half a symbol
		// off, where the timing loop is slow to leave.
		if r.onset > 8 && r.onset <= 24 {
			r.symPow += r.qam.Y.Pow()
			r.midPow += r.qam.Mid.Pow()
		}
		if r.onset == 24 && r.midPow > 1.5*r.symPow {
			r.qam.Half = !r.qam.Half
		}
		r.trackAlternations(z)
		s := r.stateOf(z)
		copy(r.steps[:31], r.steps[1:])
		r.steps[31] = (s - r.lastState) & (r.nstates - 1)
		r.lastState = s
		if r.nsteps < 32 {
			r.nsteps++
		}
		// Hold the phase on the training grid.
		g := v27Points[s].Scale(float32(math.Sqrt(float64(in.power / 2))))
		if r.mod.isV17() {
			g = dsp.V32ABCD[s]
		}
		r.qam.Adapt(g, 0, 0.05, 0)
		if r.nsteps < 32 || !r.Carrier {
			break
		}
		// Where in the training is this symbol?
		lo, hi, best := 32, 32, 32
		if r.altEnd >= 0 {
			lo = max(r.onset-r.altEnd-4, 32)
			hi = min(r.onset-r.altEnd+8, len(r.ref)-2)
		}
		match := -1
		for k := lo; k <= hi; k++ {
			if m := r.windowMatch(k); m > match {
				match, best = m, k
			}
		}
		if match < 29 {
			break
		}
		// This symbol is reference symbol best.
		if r.useMem {
			// Short train: go on with the equalizer of the long
			// train; the timing has settled by now.
			r.qam.Eq = r.mem.eq
			r.qam.Recompute()
			// And its gain: the level here is the one of the
			// alternations, some 0.6 dB off. A clearly different level
			// is a new one, kept.
			if r.mem.gain > 0 && r.qam.AgcGain > 0 &&
				math.Abs(20*math.Log10(float64(r.qam.AgcGain/r.mem.gain))) < 1.5 {
				r.qam.AgcPwr = r.qam.AgcTarget / (r.mem.gain * r.mem.gain)
				r.qam.AgcGain = r.mem.gain
				r.qam.AgcAlpha = r.agcAlpha / v17DataAgcSlower
			}
		}
		r.qam.AlignPhase(r.refPoint(best))
		r.segSym = best + 1
		r.stage = rxTrain
		r.bridgeHits = 0
	case rxTrain:
		d := r.refPoint(r.segSym)
		trn := trnLen(r.mod, r.shortTrain)
		// V.17 short train: some modems send the 64 symbol bridge as
		// after a long train, the C++ library and spandsp go on with
		// the scrambled ones at once. Its first symbols tell.
		if r.mod.isV17() && r.shortTrain && r.segSym >= trn && r.segSym < trn+8 {
			if z.Sub(d).Pow() < 0.2*d.Pow() {
				r.bridgeHits++
			}
			if r.segSym++; r.segSym == trn+8 && r.bridgeHits < 6 {
				r.stage = rxData
				r.dataSym = 8
				r.dataStart()
				r.vit.LastY12 = 0
			}
			break
		}
		// V.17 bridge: some modems send another one. Its points are A,
		// B, C or D, so the nearest one is the decision.
		// (V.33's rate signal is the reference's.)
		if r.mod.isV17() && r.segSym >= trn && !r.strictBridge {
			d = dsp.V32ABCD[r.stateOf(z)]
		}
		e := z.Sub(d).Pow() / (d.Pow() + 1e-9)
		if r.mod.isV17() && r.segSym >= trn {
			r.bridgeErr += e
			r.bridgeN++
		} else if r.segSym >= 64 {
			r.trnErr += e
			r.trnN++
		}
		// The C++ library's V.27ter training has stray 180 degree
		// flips: follow them, its points are all on one axis.
		if r.mod.isV27() && z.Add(d).Pow() < z.Sub(d).Pow() {
			d = d.Scale(-1)
		}
		r.qam.Adapt(d, 0.02, 0.05, 0.0005)
		if r.segSym++; r.segSym >= len(r.ref) {
			r.stage = rxData
			r.dataSym = 0
			r.dataStart()
			// The data path goes on from the last training state
			// (V.27ter, V.17 bridge) or from 0 (V.29).
			switch {
			case r.mod.isV17():
				r.vit.LastY12 = 1
				if r.shortTrain {
					r.vit.LastY12 = 0
				}
			case r.mod.isV27():
				r.state = r.stateOf(d)
			default:
				r.state = 0
			}
		}
	case rxData:
		r.dataSymbol()
		r.trackAlternations(z)
		if z.Sub(r.zh[1]).Pow() < 0.04*in.dataPower {
			r.constRun++
		} else {
			r.constRun = 0
		}
	}
}

// Sample takes an input sample in 16 bit scale. V.21 bits go straight
// to putBit; else the demodulator and the carrier detector run. The
// detector goes on at 6 dB over the noise floor and off at 12 dB under
// the signal.
func (r *Rx) Sample(x float32) {
	if r.mod == ModV21 {
		bit := r.fsk.Run(x)
		r.Carrier = r.fsk.Carrier
		r.Trained = r.Carrier
		if bit >= 0 && r.Carrier {
			r.putBit(bit)
		}
		r.countRun()
		return
	}
	r.qam.Hold = r.drop.Run(x, r.rate, r.stage == rxData)
	if r.qam.Sample(x) {
		r.symbol()
	}
	// The 20 ms power of the demodulator would bridge the short gap
	// between V.21 and the training.
	r.detPwr += r.detAlpha * (x*x - r.detPwr)
	switch {
	case r.Carrier:
		r.detLevel += 0.001 * (r.detPwr - r.detLevel)
	case r.detHold > 0:
		// The end of a signal dies away: its minimum so far.
		r.detFloor = min(r.detFloor, r.detPwr)
	default:
		r.detFloor += 0.002 * (r.detPwr - r.detFloor)
	}
	if r.detHold > 0 {
		r.detHold--
	}
	offLvl := dsp.TonePower(r.detOffAmp)
	if !r.Carrier && r.detPwr > dsp.TonePower(r.detOnAmp) &&
		r.detPwr > 4*r.detFloor && r.detHold < r.rate/100 {
		r.Carrier = true
		r.detLevel = r.detPwr
		if r.stage == rxSearch {
			// Get the level quickly, and hold the timing until it is
			// known.
			r.qam.Reset()
			r.qam.AgcPwr = 0
			r.qam.AgcAlpha = 1 / (0.003 * float32(r.rate))
			r.qam.TimingHold = true
			r.onset, r.altRun, r.altEnd = 0, 0, -1
			r.symPow, r.midPow = 0, 0
		}
	} else if r.Carrier && (r.detPwr < offLvl || r.detPwr < 0.06*r.detLevel) {
		if r.detOffN++; r.detOffN >= r.detOffMin {
			r.Carrier = false
			r.detOffN = 0
			// The end of the signal dies away (V.27ter has only 20 ms
			// of silence before its training).
			r.detHold = r.rate / 50
			r.detFloor = r.detPwr
			r.qam.AgcAlpha = r.agcAlpha
			r.qam.TimingHold = false
			if r.stage != rxData {
				r.stage = rxSearch
				r.nsteps = 0
			}
		}
	}
	if r.Carrier && r.detPwr >= offLvl && r.detPwr >= 0.06*r.detLevel {
		r.detOffN = 0
	}
	r.countRun()
}

// countRun counts CarrierRun on.
func (r *Rx) countRun() {
	switch {
	case r.Carrier && r.CarrierRun > 0:
		r.CarrierRun++
	case r.Carrier:
		r.CarrierRun = 1
	case r.CarrierRun < 0:
		r.CarrierRun--
	default:
		r.CarrierRun = -1
	}
}
