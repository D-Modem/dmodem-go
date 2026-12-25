// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// The audio signal elements of V.61 (5.5/V.61): the speech of the voice
// path (8000 samples a second) to complex samples at the symbol rate,
// and back. It is a port of dsp/v61_audio.cpp.
//
// The transmitter moves the speech down by the audio carrier w (1600 Hz
// at 3000 symbols/s, 1493.3 Hz at 2800): in phase x cos(wt), quadrature
// x sin(wt). A low pass filter to half the symbol rate (Table 4) is
// then read at each symbol (5.5.2.2). The note to 5.5.1.2 permits any
// equivalent method: here the speech is mixed at 8000 Hz, and the
// filter, a sinc with a Kaiser window, is calculated at the symbol
// instants directly (30 or 28 phases of it). The pre-emphasis filter is
// the fixed flat filter, index 20 (Tables 2 and 3: 1, 0, 0).
//
// The receiver does the reverse: it interpolates the audio of the
// symbols to 8000 Hz (a low pass at the symbol rate) and moves it back
// up, x = 2 Re(a exp(-jwt)). Both ends count the time from the first
// symbol after E, so that the two mixers keep the same phase.
//
// A full scale sine (32767) gives a complex sample of magnitude 2 (1
// for 16384).

// The filter half lengths: in samples for the transmitter, in symbols
// for the receiver.
const (
	v61TxK = 88
	v61RxK = 16
)

// kaiserSinc returns a low pass filter of cut off fc (of the sample
// rate) at t samples from its centre, with a Kaiser window (beta 5.65,
// about 60 dB) over +-half.
// (besselI0 is resample.go's.)
func kaiserSinc(t, fc, half float64) float64 {
	const beta = 5.65
	r := t / half
	if r <= -1 || r >= 1 {
		return 0
	}
	s := 2 * fc
	if t != 0 {
		s = math.Sin(2*math.Pi*fc*t) / (math.Pi * t)
	}
	return s * besselI0(beta*math.Sqrt(1-r*r)) / besselI0(beta)
}

// v61AudioCarrier returns the audio carrier in Hz (5.5.1.3).
func v61AudioCarrier(baud int) float64 {
	if baud == 2800 {
		return 1493.333
	}
	return 1600
}

// kaiserTable returns phases rows of 2k+1 taps of a low pass of cut off
// fc: row r is the filter delayed by r/phases of a sample, each row with
// the gain 1 at DC.
func kaiserTable(phases, k int, fc float64) []float32 {
	sum := 0.0
	for i := -k; i <= k; i++ {
		sum += kaiserSinc(float64(i), fc, float64(k+1))
	}
	h := make([]float32, phases*(2*k+1))
	for r := range phases {
		for i := -k; i <= k; i++ {
			h[r*(2*k+1)+i+k] = float32(kaiserSinc(float64(r)/float64(phases)-float64(i), fc, float64(k+1)) / sum)
		}
	}
	return h
}

// nextPhase returns the phase ph (in cycles, 0 to 1) moved on by w
// cycles (0 to 1).
func nextPhase(ph, w float64) float64 {
	if ph += w; ph >= 1 {
		ph--
	}
	return ph
}

// V61AudioTx turns the speech into the audio samples of the symbols.
type V61AudioTx struct {
	den  int       // baud / 100: the phases of the filter
	h    []float32 // den rows of 2 v61TxK + 1 taps
	hist [1024]Cplx
	nin  int64   // the samples pushed
	pos  int64   // the position of the next symbol, in 1/den samples
	w    float64 // the audio carrier, in cycles a sample
	ph   float64 // its phase at the next sample, 0 to 1 cycle
}

// Init sets the transmitter to baud symbols/s (3000 or 2800) and clears
// its history.
func (a *V61AudioTx) Init(baud int) {
	a.den = baud / 100
	a.w = v61AudioCarrier(baud) / 8000
	// Half the symbol rate less the margin of Table 4: A to B.
	fc := 1425.0 / 8000
	if baud == 2800 {
		fc = 1330.0 / 8000
	}
	a.h = kaiserTable(a.den, v61TxK, fc)
	a.hist = [1024]Cplx{}
	a.nin, a.pos, a.ph = 0, 0, 0
}

// Push takes one 8000 Hz sample of speech.
func (a *V61AudioTx) Push(x int16) {
	c, s := sincosCycles(a.ph)
	a.ph = nextPhase(a.ph, a.w)
	v := float32(x) / 16384
	a.hist[a.nin&1023] = Cplx{v * c, v * s}
	a.nin++
}

// Wanted returns the samples that Next still needs ahead of the next
// symbol.
func (a *V61AudioTx) Wanted() int {
	return int(max(a.pos/int64(a.den)+v61TxK+1-a.nin, 0))
}

// Next returns the audio sample of the next symbol from the speech
// pushed so far (zeros where there is none yet).
func (a *V61AudioTx) Next() Cplx {
	c := a.pos / int64(a.den)
	h := a.h[int(a.pos%int64(a.den))*(2*v61TxK+1):]
	a.pos += 80
	var s Cplx
	for k := -v61TxK; k <= v61TxK; k++ {
		i := c + int64(k)
		if i < 0 || i >= a.nin || i < a.nin-1024 {
			continue
		}
		g := h[k+v61TxK]
		s.Re += g * a.hist[i&1023].Re
		s.Im += g * a.hist[i&1023].Im
	}
	return s
}

// V61AudioRx turns the audio samples of the symbols back into speech.
type V61AudioRx struct {
	den  int
	g    []float32 // 80 rows of 2 v61RxK + 1 taps
	hist [64]Cplx
	nsym int64 // the symbols pushed
	out  int64 // the number of the next speech sample
	w    float64
	ph   float64
}

// Init sets the receiver to baud symbols/s and clears its history.
func (a *V61AudioRx) Init(baud int) {
	a.den = baud / 100
	a.w = v61AudioCarrier(baud) / 8000
	a.g = kaiserTable(80, v61RxK, 0.5*0.95)
	a.hist = [64]Cplx{}
	a.nsym, a.out, a.ph = 0, 0, 0
}

// Push takes the audio sample of one symbol. It writes the speech
// samples (8000 Hz) that are now complete into out, which has room for
// 4, and returns how many.
func (a *V61AudioRx) Push(z Cplx, out []int16) int {
	n := 0
	a.hist[a.nsym&63] = z
	a.nsym++
	for n < 4 {
		t := a.out * int64(a.den)
		c := t / 80
		if c+v61RxK >= a.nsym {
			break
		}
		g := a.g[int(t%80)*(2*v61RxK+1):]
		var s Cplx
		for k := -v61RxK; k <= v61RxK; k++ {
			i := c + int64(k)
			if i < 0 {
				continue
			}
			s.Re += g[k+v61RxK] * a.hist[i&63].Re
			s.Im += g[k+v61RxK] * a.hist[i&63].Im
		}
		cs, sn := sincosCycles(a.ph)
		a.ph = nextPhase(a.ph, a.w)
		y := 2 * 16384 * (float64(s.Re)*float64(cs) + float64(s.Im)*float64(sn))
		out[n] = int16(max(-32768, min(32767, math.RoundToEven(y))))
		n++
		a.out++
	}
	return n
}
