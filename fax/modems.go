// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// Mod is a fax modulation.
type Mod int

// The fax modulations.
const (
	ModNone Mod = iota
	ModV21      // V.21 channel 2: 300 bit/s HDLC
	ModV27_2400
	ModV27_4800
	ModV29_4800
	ModV29_7200
	ModV29_9600
	ModV17_7200
	ModV17_9600
	ModV17_12000
	ModV17_14400
	// ModV26A is V.26 on a 4-wire leased line: the symbols of V.27ter
	// at 2400 bit/s, the data not scrambled.
	ModV26A
	// ModV26B is alternative B of V.26 (Bell 201): the phase changes
	// 45 degrees on.
	ModV26B
)

// BitEnd is the bit that a transmitter's source gives when it has no
// more data. The transmitter then shuts down.
const BitEnd = -1

// The training segments of a transmitter, in their order.
const (
	segCarrier   = iota // V.27ter: unmodulated carrier
	segSilence          //
	segReversals        // V.27ter: regular reversals
	segABAB             //
	segTRN              // the pseudo random training part
	segBridge           // V.17
	segOnes             // scrambled ones through the data path
	segData             //
	segShutdown         // ones after the data
	segTail             // silence after it
	segDone             //
)

const (
	v17BridgeWord = 0x8880
	// v17DataAgcSlower is how much slower the V.17 AGC is in the data
	// than in the training.
	v17DataAgcSlower = 16
	// v17STFastSyms are the data symbols with the training gain of the
	// timing loop after a V.17 short train (see dataStart).
	v17STFastSyms = 100
	// v17OffMs is V.17's circuit 109 OFF time less the detector's own.
	v17OffMs = 27
)

var (
	cdbaToABCD  = [4]int{2, 3, 1, 0}
	dibitToStep = [4]int{1, 0, 2, 3}
	// phase steps in 45 degree units
	steps8 = [8]int{1, 0, 2, 3, 6, 7, 5, 4}
	steps4 = [4]int{0, 2, 6, 4}

	v27Points = [8]dsp.Cplx{
		{Re: 1.414, Im: 0}, {Re: 1, Im: 1}, {Re: 0, Im: 1.414}, {Re: -1, Im: 1},
		{Re: -1.414, Im: 0}, {Re: -1, Im: -1}, {Re: 0, Im: -1.414}, {Re: 1, Im: -1},
	}
	v29Points = [16]dsp.Cplx{
		{Re: 3, Im: 0}, {Re: 1, Im: 1}, {Re: 0, Im: 3}, {Re: -1, Im: 1},
		{Re: -3, Im: 0}, {Re: -1, Im: -1}, {Re: 0, Im: -3}, {Re: 1, Im: -1},
		{Re: 5, Im: 0}, {Re: 3, Im: 3}, {Re: 0, Im: 5}, {Re: -3, Im: 3},
		{Re: -5, Im: 0}, {Re: -3, Im: -3}, {Re: 0, Im: -5}, {Re: 3, Im: -3},
	}
	// The training points, [rate offset + 0/1]: 9600, 7200, 4800.
	v29ABAB = [6]dsp.Cplx{{Re: 3, Im: -3}, {Re: -3, Im: 0}, {Re: 1, Im: -1}, {Re: -3, Im: 0}, {Re: 0, Im: -3}, {Re: -3, Im: 0}}
	v29CDCD = [6]dsp.Cplx{{Re: 3, Im: 0}, {Re: -3, Im: 3}, {Re: 3, Im: 0}, {Re: -1, Im: 1}, {Re: 3, Im: 0}, {Re: 0, Im: 3}}
)

// ModFromCode returns the modulation of a T.31 class 1 <mod> code, and
// whether the code asks for the V.17 short train. ok is false for an
// unknown code.
//
//   - code: the class 1 code (3, 24, 48, 72, 73 ... 146).
func ModFromCode(code int) (m Mod, shortTrain, ok bool) {
	switch code {
	case 3:
		return ModV21, false, true
	case 24:
		return ModV27_2400, false, true
	case 48:
		return ModV27_4800, false, true
	case 72:
		return ModV29_7200, false, true
	case 96:
		return ModV29_9600, false, true
	case 73, 74:
		return ModV17_7200, code == 74, true
	case 97, 98:
		return ModV17_9600, code == 98, true
	case 121, 122:
		return ModV17_12000, code == 122, true
	case 145, 146:
		return ModV17_14400, code == 146, true
	}
	return ModNone, false, false
}

// family is the family of a modulation.
type family int

const (
	famNone family = iota
	famV21
	famV27
	famV29
	famV17
	famV26
)

// modInfo is what a modulation is: its family, rates, levels and
// constellation.
type modInfo struct {
	family family
	bps    int     // the data rate in bit/s
	rms    float32 // the transmit level, rms in 16 bit units
	// bits are the data bits a symbol (V.17: those into the trellis
	// encoder, which adds one).
	bits int
	// power is the data constellation's mean power; dataPower the data
	// symbols' (V.17 at 14400 and 12000: a little more than the
	// training's).
	power, dataPower float32
	baud, carrier    float32
	alpha            float32    // the roll-off of the pulse
	v17              []dsp.Cplx // V.17's constellation
	v29              int        // where a V.29 rate's points are in v29ABAB and v29CDCD
}

// mods is indexed by Mod.
var mods = [...]modInfo{
	ModNone:      {famNone, 0, 3920, 1, 9, 9, 2400, 1800, 0.5, dsp.V32Points14400[:], 4},
	ModV21:       {famV21, 300, 4096, 1, 9, 9, 2400, 1800, 0.5, dsp.V32Points14400[:], 4},
	ModV27_2400:  {famV27, 2400, 3333, 2, 2, 2, 1200, 1800, 0.5, dsp.V32Points14400[:], 4},
	ModV27_4800:  {famV27, 4800, 3333, 3, 2, 2, 1600, 1800, 0.5, dsp.V32Points14400[:], 4},
	ModV29_4800:  {famV29, 4800, 3446, 2, 9, 9, 2400, 1700, 0.5, dsp.V32Points14400[:], 4},
	ModV29_7200:  {famV29, 7200, 3446, 3, 5.5, 5.5, 2400, 1700, 0.5, dsp.V32Points14400[:], 2},
	ModV29_9600:  {famV29, 9600, 3446, 4, 13.5, 13.5, 2400, 1700, 0.5, dsp.V32Points14400[:], 0},
	ModV17_7200:  {famV17, 7200, 3920, 3, 40, 40, 2400, 1800, 0.25, dsp.V32Points7200[:], 4},
	ModV17_9600:  {famV17, 9600, 3920, 4, 40, 40, 2400, 1800, 0.25, dsp.V32Points9600[:], 4},
	ModV17_12000: {famV17, 12000, 3920, 5, 40, 42, 2400, 1800, 0.25, dsp.V32Points12000[:], 4},
	ModV17_14400: {famV17, 14400, 3920, 6, 40, 41, 2400, 1800, 0.25, dsp.V32Points14400[:], 4},
	ModV26A:      {famV26, 2400, 3333, 2, 2, 2, 1200, 1800, 0.5, dsp.V32Points14400[:], 4},
	ModV26B:      {famV26, 2400, 3333, 2, 2, 2, 1200, 1800, 0.5, dsp.V32Points14400[:], 4},
}

// info returns the row of a modulation.
func (m Mod) info() *modInfo { return &mods[m] }

// Bps returns the data rate of a modulation in bit/s.
func (m Mod) Bps() int { return m.info().bps }

// TxRms returns the transmit level of a modulation: the rms in 16 bit
// sample units.
func (m Mod) TxRms() float32 { return m.info().rms }

func (m Mod) isV17() bool { return m.info().family == famV17 }
func (m Mod) isV29() bool { return m.info().family == famV29 }
func (m Mod) isV26() bool { return m.info().family == famV26 }

// isV27 tells that m is V.27ter or V.26 (V.27ter at 2400 bit/s with
// its data not scrambled).
func (m Mod) isV27() bool { return m.info().family == famV27 || m.isV26() }

// v26BSteps are the phase steps of alternative B of V.26's dibits (45
// degree units).
var v26BSteps = [4]int{1, 3, 7, 5}

// dibitSteps returns the phase steps of the dibits of V.27ter at 2400
// bit/s and of V.26 (45 degree units).
func (m Mod) dibitSteps() *[4]int {
	if m == ModV26B {
		return &v26BSteps
	}
	return &steps4
}

// String returns the name of a modulation.
func (m Mod) String() string {
	switch m.info().family {
	case famV21:
		return "V.21"
	case famV27:
		return "V.27ter"
	case famV29:
		return "V.29"
	case famV17:
		return "V.17"
	case famV26:
		return "V.26"
	}
	return "none"
}

// trnLen returns the length of the training in symbols.
func trnLen(m Mod, shortTrain bool) int {
	switch {
	case m.isV17() && shortTrain:
		return 38
	case m.isV17():
		return 2976
	case m.isV29():
		return 384
	}
	return 1074
}

// v27Syms returns a V.27ter time as symbols at its rate (Tables 3 and
// 5/V.27 ter), as the line has them: the pulse shaping adds some 6 to 8
// ms to the end of each signal. Segment 1, the unmodulated carrier, is
// 190 ms; segment 2, the silence, 27 ms; in the turn-off, 2 ms of ones
// after the data and 27 ms of silence.
//
//   - ms: the time in ms.
func v27Syms(m Mod, ms float32) int {
	return int(m.info().baud*ms/1000 + 0.5)
}

// onesLen returns the scrambled ones before the data in symbols
// (V.27ter segment 5, V.29 and V.17 segment 4).
func onesLen(m Mod) int {
	if m.isV27() {
		return 8
	}
	return 48
}

// scr7 is the V.27ter scrambler, 1 + x^-6 + x^-7 with the repeated
// pattern guard.
//
//   - reg, count: the scrambler and its guard counter.
//   - bit: the input bit.
func scr7(reg *uint32, count *int, bit int) int {
	out := (bit ^ int(*reg>>5) ^ int(*reg>>6)) & 1
	switch {
	case *count >= 33:
		out ^= 1
		*count = 0
	case (int(*reg>>7)^out)&(int(*reg>>8)^out)&(int(*reg>>11)^out)&1 != 0:
		*count = 0
	default:
		*count++
	}
	*reg = *reg<<1 | uint32(out)
	return out
}

// descr7 is the descrambler of scr7. The guard counts on the received
// bits as the scrambler's does on the sent ones.
func descr7(reg *uint32, count *int, bit int) int {
	out := (bit ^ int(*reg>>5) ^ int(*reg>>6)) & 1
	switch {
	case *count >= 33:
		out ^= 1
		*count = 0
	case (int(*reg>>7)^bit)&(int(*reg>>8)^bit)&(int(*reg>>11)^bit)&1 != 0:
		*count = 0
	default:
		*count++
	}
	*reg = *reg<<1 | uint32(bit&1)
	return out
}

// v29TrnBit is the V.29 training sequence generator (1 + x^-6 + x^-7,
// seed 0x2A).
func v29TrnBit(reg *uint32) int {
	bit := *reg & 1
	*reg >>= 1
	*reg |= ((bit ^ *reg) & 1) << 6
	return int(bit)
}

// Tx is a fax transmitter: the training, the data from GetBit, and
// the turn-off. It is a port of FaxTx of dsp/fax_modems.cpp.
type Tx struct {
	mod        Mod
	shortTrain bool
	qam        dsp.QamTx
	fsk        pump.FskBitTx // V.21
	seg        int           // the training segment
	segSym     int           // symbols sent in this segment
	scr        uint32        // the data scrambler
	scrCount   int           // the V.27ter repeat pattern guard
	tscr       uint32        // the V.29 training scrambler
	state      int           // the differential phase state
	trellis    dsp.TrellisEnc
	// Bridge is V.17's segment 3 word (V.33: its rate signal). Set it
	// after Init.
	Bridge uint16
	getBit func() int
	ending bool
	// Done is set at the end of the signal.
	Done bool
}

// Init sets up a transmitter.
//
//   - m: the modulation.
//   - shortTrain: the V.17 short training.
//   - rate: the sample rate.
//   - getBit: gives the data bits, 0 or 1, or BitEnd at the end. V.21
//     sends its bits from the start (the HDLC flags are the caller's).
func (t *Tx) Init(m Mod, shortTrain bool, rate int, getBit func() int) {
	*t = Tx{mod: m, shortTrain: shortTrain, getBit: getBit, Bridge: v17BridgeWord}
	in := m.info()
	if m == ModV21 {
		t.fsk.Init(1650, 1850, m.TxRms()*1.41421, 300, rate)
		t.seg = segData
		return
	}
	t.qam.Init(rate, in.carrier, in.baud, in.alpha, 6,
		float32(math.Sqrt(float64(in.power))), m.TxRms()*1.41421)
	// The receivers of the C++ library want the symbols at this phase
	// of the sample clock. V.17: at 1/6 of a sample its constellation
	// errors are the smallest at all rates.
	t.qam.T = 0.5
	switch {
	case m.isV17():
		t.qam.T = 1.0 / 6
		t.scr = 0x2ECDD5
		// After a short train the C++ library goes on with segment 4
		// at once, without the bridge, its trellis encoder in this
		// state (its receiver expects it).
		t.trellis.Diff, t.trellis.Conv = 1, 0
		if shortTrain {
			t.trellis.Diff, t.trellis.Conv = 3, 7
		}
		t.seg = segABAB
	case m.isV29():
		t.tscr = 0x2A
		t.seg = segSilence
	default:
		t.scr = 0x3C
		t.seg = segCarrier
	}
}

// InData tells that the transmitter is past the training: in the data
// path (the scrambled ones, then the caller's bits).
func (t *Tx) InData() bool { return t.seg >= segData }

// Sample returns the next output sample in 16 bit scale, 0 once Done.
func (t *Tx) Sample() float32 {
	if t.Done {
		return 0
	}
	if t.mod == ModV21 {
		y := t.fsk.Sample(t.getBit)
		if t.fsk.Ended {
			t.Done = true
		}
		return y
	}
	return t.qam.Sample(t)
}

// dataBit returns the next bit into the scrambler: the caller's in the
// data segment, else a one. The caller's BitEnd sets ending, and a one
// goes out.
func (t *Tx) dataBit() int {
	if t.seg != segData {
		return 1
	}
	b := t.getBit()
	if b == BitEnd {
		t.ending = true
		return 1
	}
	return b & 1
}

// dataSymbol returns the next symbol of the data path: the bits
// scrambled, then V.17 through the trellis encoder, V.29 and V.27ter as
// a phase change from the last state (V.29 9600: the first bit picks
// the amplitude).
func (t *Tx) dataSymbol() dsp.Cplx {
	in := t.mod.info()
	scr := func() int { return dsp.Scramble(&t.scr, dsp.ScrGPC, t.dataBit()) }
	switch {
	case t.mod.isV17():
		q := 0
		for k := range in.bits {
			q |= scr() << k
		}
		return in.v17[t.trellis.Encode(q, in.bits)]
	case t.mod.isV29():
		amp := 0
		if t.mod == ModV29_9600 && scr() != 0 {
			amp = 8
		}
		bits := scr()
		bits = bits<<1 | scr()
		if t.mod == ModV29_4800 {
			bits = steps4[bits]
		} else {
			bits = steps8[bits<<1|scr()]
		}
		t.state = (t.state + bits) & 7
		return v29Points[amp|t.state]
	}
	if t.mod.isV26() {
		// V.26: not scrambled.
		bits := t.dataBit()
		bits = bits<<1 | t.dataBit()
		t.state = (t.state + t.mod.dibitSteps()[bits]) & 7
		return v27Points[t.state]
	}
	bits := scr7(&t.scr, &t.scrCount, t.dataBit())
	bits = bits<<1 | scr7(&t.scr, &t.scrCount, t.dataBit())
	if t.mod == ModV27_4800 {
		bits = steps8[bits<<1|scr7(&t.scr, &t.scrCount, t.dataBit())]
	} else {
		bits = steps4[bits]
	}
	t.state = (t.state + bits) & 7
	return v27Points[t.state]
}

// next goes on to training segment seg, counting its symbols from 0.
func (t *Tx) next(seg int) {
	t.seg = seg
	t.segSym = 0
}

// silenceLen returns the symbols of the silence before the training
// and after the turn-off.
func (t *Tx) silenceLen() int {
	if t.mod.isV27() {
		return v27Syms(t.mod, 27)
	}
	return 48
}

// NextSymbol gives the QAM transmitter its next symbol: the training
// segments one after the other, the ones, the data until the caller's
// BitEnd, the shutdown ones and silence. Done is set at the end.
func (t *Tx) NextSymbol() dsp.Cplx {
	m := t.mod
	// The segment changes.
	switch t.seg {
	case segCarrier:
		if t.segSym >= v27Syms(m, 190) {
			t.next(segSilence)
		}
	case segSilence:
		if t.segSym >= t.silenceLen() {
			if m.isV27() {
				t.next(segReversals)
			} else {
				t.next(segABAB)
			}
		}
	case segReversals:
		if t.segSym >= 50 {
			t.next(segTRN)
		}
	case segABAB:
		n := 128
		if m.isV17() {
			n = 256
		}
		if t.segSym >= n {
			t.next(segTRN)
		}
	case segTRN:
		if t.segSym >= trnLen(m, t.shortTrain) {
			if m.isV17() && !t.shortTrain {
				t.next(segBridge)
			} else {
				t.next(segOnes)
			}
		}
	case segBridge:
		if t.segSym >= 64 {
			t.next(segOnes)
		}
	case segOnes:
		// After a V.17 short train and with V.27ter the C++ library
		// sends 100 ms of ones: its receiver may start the data
		// early, depending on where its 20 ms frames fall.
		n := onesLen(m)
		if (m.isV17() && t.shortTrain) || m.isV27() {
			n = int(m.info().baud) / 10
		}
		if t.segSym >= n {
			t.next(segData)
		}
	case segData:
		if t.ending {
			t.next(segShutdown)
		}
	case segShutdown:
		// V.17: 20 ms more of ones, a receiver may lose the end of
		// the data with its last frame.
		n := 32
		switch {
		case m.isV17():
			n = 80
		case m.isV27():
			n = v27Syms(m, 2)
		}
		if t.segSym >= n {
			t.next(segTail)
		}
	case segTail:
		if t.segSym >= t.silenceLen() {
			t.next(segDone)
			t.Done = true
		}
	}

	var z dsp.Cplx
	switch t.seg {
	case segCarrier:
		z = v27Points[0]
	case segReversals:
		t.state = (t.state + 4) & 7
		z = v27Points[t.state]
	case segABAB:
		if m.isV17() {
			z = dsp.V32ABCD[t.segSym&1]
		} else {
			z = v29ABAB[m.info().v29+1-t.segSym&1]
		}
	case segTRN:
		switch {
		case m.isV17():
			b1 := dsp.Scramble(&t.scr, dsp.ScrGPC, 1)
			b2 := dsp.Scramble(&t.scr, dsp.ScrGPC, 1)
			t.state = cdbaToABCD[b1<<1|b2]
			z = dsp.V32ABCD[t.state]
		case m.isV29():
			z = v29CDCD[m.info().v29+v29TrnBit(&t.tscr)]
		default:
			b1 := scr7(&t.scr, &t.scrCount, 1)
			scr7(&t.scr, &t.scrCount, 1)
			scr7(&t.scr, &t.scrCount, 1)
			t.state = (t.state + b1<<2) & 7
			z = v27Points[t.state]
		}
	case segBridge:
		shift := (t.segSym & 7) << 1
		b1 := dsp.Scramble(&t.scr, dsp.ScrGPC, int(t.Bridge>>shift))
		b2 := dsp.Scramble(&t.scr, dsp.ScrGPC, int(t.Bridge>>(shift+1)))
		t.state = (t.state + dibitToStep[b1<<1|b2]) & 3
		z = dsp.V32ABCD[t.state]
	case segOnes, segData, segShutdown:
		z = t.dataSymbol()
	}
	t.segSym++
	return z
}
