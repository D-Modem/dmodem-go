// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The primary channel's transmitter of phases 3 and 4 and of the data
// mode (10.1.3/V.34): S, S-bar, PP, TRN, J, J', MP, E, then the data.
// This is a port of V34Tx of dsp/v34_modem.cpp, without the signals of
// V.90, K56flex and x2.
//
// As the C++ modem sends them: S alternates the 4 point training
// symbols at 45 and 135 degrees, S-bar is S reversed, PP is 6 times the
// 48 symbol sequence, TRN is scrambled ones (two bits a symbol, absolute
// mapping); J, J', MP and E are scrambled and coded differentially, two
// bits a symbol (J = 0x8990 and J' = 0x899F, the least significant bit
// first; E is 20 ones). The caller scrambles with 1 + x^-18 + x^-23,
// the answerer with 1 + x^-5 + x^-23.

// The constants of the primary channel.
const (
	alpha      = 0.1    // the roll-off of the pulse
	span       = 16     // the pulse half length in symbols
	EqLen      = 48     // the receiver's equalizer taps (T/2)
	primaryRMS = 2790.0 // the line level of the training and data signals
	jFour      = 0x8990 // J: 4 point TRN in phase 4
	jSixteen   = 0x89B0 // J: 16 point TRN in phase 4 (bit 5)
	jDash      = 0x899F // J'
	peTaps     = 47     // the taps of the pre-emphasis filters
)

// The segments of the transmitter.
const (
	TxSilence = iota
	TxS
	TxSBar
	TxPP
	TxTRN
	TxJ
	TxJDash
	TxMP
	TxE
	TxData
	// The V.90 analogue modem's: Ja, the DIL descriptor in bits
	// (repeated), and CP frames (repeated; the next one, or E, after
	// a whole frame).
	TxJa
	TxCP
)

// txPoint returns the point idx (0 to 3) of the 4 point training
// constellation.
func txPoint(idx int) dsp.Cplx { return Trn4[idx&3] }

// txPoint16 returns the 16 point training point (10.1.3.8/V.34): point
// q of the quarter-superconstellation, turned as txPoint turns point 0,
// at the power of the 4 point signals.
func txPoint16(idx, q int) dsp.Cplx {
	const s = 0.4472136 // sqrt(2 / 10)
	z := dsp.Cplx{Re: float32(quarter[q&3][0]) * s, Im: float32(quarter[q&3][1]) * s}
	for range (idx + 2) & 3 {
		z = dsp.Cplx{Re: z.Im, Im: -z.Re} // (clockwise)
	}
	return z
}

// Tx is the primary channel's transmitter.
type Tx struct {
	qam     dsp.QamTx
	Baud    int
	High    bool
	preemph int
	peH     [peTaps]float32
	peX     [peTaps]float32
	pePos   int
	scr     uint32
	tap     int
	// Seg is the segment that goes out, N its symbols so far.
	Seg   int
	N     int
	idx   int // the last training point, for the differential code
	sOdd  int // S-bar after an S of odd length
	Trn16 bool
	// K56flex's analogue modem: J of 24 bits (12 symbols), JWord its
	// 16 (0: the J of 4 points of V.34) and JRbs its octet of robbed
	// bits.
	J24   bool
	JWord uint16
	JRbs  byte
	// X2 is x2's client: its MP is a record of the 4 words X2W (x2.go),
	// with the acknowledgement in bit 15 of word 0.
	X2   bool
	X2W  [4]uint16
	bits []byte
	Pos  int
	// MP is the MP that we send; MPSent counts the whole MP
	// sequences sent, AckMP sets the acknowledgement from the next one.
	MP     MP
	MPSent int
	AckMP  bool
	// Data is the data mode's encoder.
	Data   DataTx
	dataOn bool
	// CPNext is the CP frame that follows the one going out (TxCP),
	// CPFrames the whole frames sent since the last one started, and
	// CPToE makes E follow the frame going out.
	CPNext   []byte
	CPFrames int
	CPToE    bool
}

// SetBits sets the bits of Ja or of the CP frame that goes out (TxJa,
// TxCP), from their start.
func (t *Tx) SetBits(b []byte) {
	t.bits = append(t.bits[:0], b...)
	t.Pos = 0
}

// SetIdx sets the last training point (the differential code), as at
// the start of CPt.
func (t *Tx) SetIdx(idx int) { t.idx = idx }

// ClearScrambler clears the scrambler, as at the start of CPt.
func (t *Tx) ClearScrambler() { t.scr = 0 }

// Init sets the transmitter up, silent, at the symbol rate baud on its
// low or high carrier.
//
//   - caller: we are the caller (our scrambler's tap).
func (t *Tx) Init(baud int, high, caller bool) {
	get, aux := t.Data.Get, t.Data.AuxGet
	*t = Tx{Baud: baud, High: high}
	t.Data.Get, t.Data.AuxGet = get, aux
	t.qam.Init(Srate, Carrier(baud, high), SymbolRate(baud), alpha, span, 1.41421, primaryRMS*1.41421)
	t.tap = 5
	if caller {
		t.tap = 18
	}
}

// Segment starts the segment seg from its first symbol.
func (t *Tx) Segment(seg int) {
	t.sOdd = 0
	if seg == TxSBar && t.Seg == TxS {
		t.sOdd = t.N & 1
	}
	t.Seg = seg
	t.N = 0
	switch seg {
	case TxMP:
		t.bits, t.Pos = t.bits[:0], 0
	case TxJa:
		t.Pos = 0
	case TxCP:
		t.Pos = 0
		t.CPNext = t.CPNext[:0]
		t.CPFrames = 0
		t.CPToE = false
	}
	// TRN starts with the scrambler cleared: the remote may train
	// with a copy of it.
	if seg == TxTRN {
		t.scr = 0
	}
}

// Renegotiate makes the transmitter ready for a rate renegotiation: no
// data after the next E until StartData, no acknowledgement in the next
// MP, and training on 4 points.
func (t *Tx) Renegotiate() {
	t.dataOn = false
	t.AckMP = false
	t.MPSent = 0
	t.Trn16 = false
}

// MPDone tells that the last MP frame went out whole.
func (t *Tx) MPDone() bool { return t.Pos >= len(t.bits) }

// StartData sets the data mode up, before the end of E: the symbols
// after E come from the data encoder. The first data frame (P mapping
// frames) is B1, scrambled ones (10.1.3.10/V.34).
func (t *Tx) StartData(p *Params) {
	t.Data.Init(p)
	t.Data.B1Left = p.P
	t.dataOn = true
}

// dibit scrambles b0, then b1, and returns them as b0 | b1 << 1.
func (t *Tx) dibit(b0, b1 int) int {
	b0 = dsp.Scramble(&t.scr, t.tap, b0)
	b1 = dsp.Scramble(&t.scr, t.tap, b1)
	return b0 | b1<<1
}

// NextSymbol returns the next symbol of the segment, in units of the
// training points (silence: 0). J' goes on to TRN, and E to the data.
func (t *Tx) NextSymbol() dsp.Cplx {
	var z dsp.Cplx
	if t.Seg == TxCP && t.Pos >= len(t.bits) {
		// a CP frame out: E, or the next frame
		t.CPFrames++
		switch {
		case t.CPToE:
			t.Segment(TxE)
		case len(t.CPNext) > 0:
			t.bits = append(t.bits[:0], t.CPNext...)
			t.CPNext = t.CPNext[:0]
			t.CPFrames = 0
		}
		t.Pos = 0
	}
	switch t.Seg {
	case TxS, TxSBar:
		// 45 and 135 degrees; S-bar goes on with the alternation
		// reversed.
		t.idx = 2
		if (t.N+t.sOdd)&1 != 0 {
			t.idx = 1
		}
		z = txPoint(t.idx)
		if t.Seg == TxSBar {
			z = z.Scale(-1)
		}
	case TxPP:
		z = PP(t.N).Scale(1.41421)
	case TxTRN:
		t.idx = t.dibit(1, 1)
		z = txPoint(t.idx)
		if t.Trn16 {
			z = txPoint16(t.idx, t.dibit(1, 1))
		}
	case TxJ, TxJDash:
		w, n := uint32(jFour), 8
		if t.JWord != 0 {
			w = uint32(t.JWord)
		}
		if t.J24 {
			w |= uint32(t.JRbs) << 16
			n = 12
		}
		if t.Seg == TxJDash {
			w, n = jDash, 8
		}
		k := 2 * (t.N % n)
		t.idx = (t.idx + t.dibit(int(w>>k)&1, int(w>>(k+1))&1)) & 3
		z = txPoint(t.idx)
	case TxMP:
		if t.Pos >= len(t.bits) {
			if len(t.bits) > 0 {
				t.MPSent++
			}
			t.MP.Ack = int(b2u(t.AckMP))
			if t.X2 {
				t.X2W[0] = t.X2W[0]&0x7fff | uint16(b2u(t.AckMP))<<15
				var b [18 + 4*17 + 16 + 2]byte
				n := X2Record(t.X2W[:], b[:])
				t.bits = append(t.bits[:0], b[:n+2]...)
			} else {
				t.bits = append(t.bits[:0], t.MP.Build()...)
			}
			t.Pos = 0
		}
		k := t.dibit(int(t.bits[t.Pos]), int(t.bits[t.Pos+1]))
		t.Pos += 2
		t.idx = (t.idx + k) & 3
		z = txPoint(t.idx)
		if t.Trn16 {
			// (MP lengths, 88 and 188, are whole 4 bit symbols)
			z = txPoint16(t.idx, t.dibit(int(t.bits[t.Pos]), int(t.bits[t.Pos+1])))
			t.Pos += 2
		}
	case TxJa, TxCP:
		// the descriptor again and again, as MP
		if t.Pos >= len(t.bits) {
			t.Pos = 0
		}
		k := t.dibit(int(t.bits[t.Pos]), int(t.bits[t.Pos+1]))
		t.Pos += 2
		t.idx = (t.idx + k) & 3
		z = txPoint(t.idx)
	case TxData:
		if t.dataOn {
			z = t.Data.Symbol(&t.scr, t.tap)
			break
		}
		fallthrough
	case TxE:
		t.idx = (t.idx + t.dibit(1, 1)) & 3
		z = txPoint(t.idx)
		if t.Trn16 {
			z = txPoint16(t.idx, t.dibit(1, 1))
		}
	}
	t.N++
	// J' and E are single sequences (E is 20 bits).
	eLen := 10
	if t.Trn16 {
		eLen = 5
	}
	switch {
	case t.Seg == TxJDash && t.N == 8:
		t.Segment(TxTRN)
	case t.Seg == TxE && t.N == eLen:
		t.Segment(TxData)
	}
	return z
}

// Sample returns the next line sample at 9600 Hz, through the
// pre-emphasis filter when there is one.
func (t *Tx) Sample() float32 {
	y := t.qam.Sample(t)
	if t.preemph == 0 {
		return y
	}
	t.peX[t.pePos] = y
	var r float32
	j := t.pePos
	for k := range peTaps {
		r += t.peH[k] * t.peX[j]
		if j--; j < 0 {
			j = peTaps - 1
		}
	}
	if t.pePos++; t.pePos >= peTaps {
		t.pePos = 0
	}
	return r
}

// SetPreemph sets the pre-emphasis filter index (5.4/V.34, 0: none)
// from the next sample on.
func (t *Tx) SetPreemph(index int) {
	t.preemph = 0
	t.peX = [peTaps]float32{}
	t.pePos = 0
	if h, ok := PreemphDesign(index, t.Baud, t.High); ok {
		t.peH = h
		t.preemph = index
	}
}

// PreemphDesign returns the taps of the pre-emphasis filter index at the
// symbol rate baud on its low or high carrier, at the power of a signal
// without pre-emphasis; false when there is no filter (index 0, or out
// of range). The template over the band (from fc/S - 0.45 to fc/S +
// 0.45, held at its ends outside) is a cosine series, windowed (Hann),
// then scaled for the power of a signal flat over the band.
func PreemphDesign(index, baud int, high bool) (h [peTaps]float32, ok bool) {
	const c, grid = peTaps / 2, 512
	if index <= 0 || index > PreemphMax {
		return h, false
	}
	S, fc := float64(SymbolRate(baud)), float64(Carrier(baud, high))
	lo, hi := fc/S-0.45, fc/S+0.45
	var a [c + 1]float64
	for k := 0; k <= c; k++ {
		s := 0.0
		for i := range grid {
			w := math.Pi * (float64(i) + 0.5) / grid
			v := max(lo, min(hi, w*Srate/(2*math.Pi)/S))
			s += math.Pow(10, PreemphDB(index, v)/20) * math.Cos(float64(k)*w)
		}
		a[k] = s / grid
		if k > 0 {
			a[k] *= 0.5 + 0.5*math.Cos(math.Pi*float64(k)/(c+1))
		}
	}
	// the power over the band (where the signal is)
	pw, n := 0.0, 0
	for i := range grid {
		f := (float64(i) + 0.5) * Srate / 2 / grid
		if math.Abs(f-fc) > S/2 {
			continue
		}
		m := a[0]
		for k := 1; k <= c; k++ {
			m += 2 * a[k] * math.Cos(2*math.Pi*f*float64(k)/Srate)
		}
		pw += m * m
		n++
	}
	if n > 0 {
		pw = math.Sqrt(pw / float64(n))
	} else {
		pw = 1
	}
	for k := 0; k <= c; k++ {
		h[c+k] = float32(a[k] / pw)
		h[c-k] = h[c+k]
	}
	return h, true
}
