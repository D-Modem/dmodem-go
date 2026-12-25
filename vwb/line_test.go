// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"math"
	"math/cmplx"
	"math/rand"

	"github.com/D-Modem/dmodem-go/dsp"
)

// lineConfig is a bare pair between two modems for the tests, as
// dsp/test/vwb_line.h of the C++ modem: the loss of the cable rises with
// the frequency (k sqrt(f) dB a km, with its phase and its delay), the
// high pass of the two line transformers, white noise, interferers, the
// signal of each side into its own receiver through the hybrid, the
// clock of the answerer apart from that of the caller, and a dropout.
type lineConfig struct {
	fs     int
	km     float64 // the pair
	kDB    float64 // its loss: dB a km a sqrt(Hz)
	snrDB  float64 // white noise below a tone of the transmitter, per tone
	echoDB float64 // the leak of each side's own signal
	ppm    float64 // the clock of the answerer fast by
	hpfHz  float64 // the corner of each transformer
	tones  []lineTone
	dropAt float64 // the pair cut from dropAt for dropS seconds
	dropS  float64
	seed   int64
}

// lineTone is an interferer at both receivers.
type lineTone struct{ hz, db float64 } // db to the power of the transmitter

// defaultLine returns the line of the C++ tests: 0.5 km of 24 AWG at
// 96000 Hz, 60 dB of noise, the hybrid at -15 dB, the answerer 100 ppm
// fast.
func defaultLine() lineConfig {
	return lineConfig{fs: 96000, km: 0.5, kDB: 0.025, snrDB: 60, echoDB: -15, ppm: 100, hpfHz: 2700, seed: 1}
}

// lineTaps is the length of the FIR of the cable.
const lineTaps = 256

// line is the simulated pair. Its time is the clock of the caller. Each
// direction, and each echo, has the same latency.
type line struct {
	cfg          lineConfig
	lat          int64   // the latency of each direction and echo
	ratio        float64 // samples of the answerer for each line sample
	h            []float32
	cHist, aHist dsp.History // the samples of each side, by its index
	aLine        dsp.History // those of the answerer on the clock of the line
	ca, ac       dsp.History // through the cable, line time
	t, aT        int64       // the samples of the line and of the answerer given out
	sigma        float32
	rng          *rand.Rand
	toneAmp      []float64
	tonePh       []float64
	interp       *dsp.Interp
}

// newLine makes the line: the impulse response of the cable and the
// transformers from their frequency response, the level of the noise,
// the phases of the interferers.
func newLine(c lineConfig) *line {
	l := &line{cfg: c, lat: int64(512*c.fs/96000 + 64), ratio: 1 + c.ppm*1e-6,
		rng: rand.New(rand.NewSource(c.seed)), interp: sharedInterp()}
	const m = 8192
	var fft dsp.FFT
	fft.Init(m)
	hf := make([]complex64, m)
	cc := c.kDB * c.km * math.Ln10 / 20
	delay := c.km * 5e-6
	for i := 0; i <= m/2; i++ {
		f := float64(i) * float64(c.fs) / m
		h := cmplx.Exp(complex(-cc*math.Sqrt(f), 0) * complex(1, 1))
		var hp complex128
		if f > 0 {
			hp = complex(0, f) / complex(c.hpfHz, f)
		}
		h *= hp * hp * cmplx.Exp(complex(0, -2*math.Pi*f*delay))
		hf[i] = complex64(h)
		if i > 0 && i < m/2 {
			hf[m-i] = complex64(cmplx.Conj(h))
		}
	}
	fft.Inverse(hf)
	l.h = make([]float32, lineTaps)
	for i := range l.h {
		w := 1.0
		if i >= lineTaps-64 {
			w = 0.5 + 0.5*math.Cos(math.Pi*float64(i-(lineTaps-64))/64)
		}
		l.h[i] = float32(float64(real(hf[i])) / m * w)
	}
	n := 512 * c.fs / 96000
	tones := min(193, n*2/5+1) - 21
	scale2 := txLevel * txLevel / (2.0 * float64(tones))
	l.sigma = float32(math.Sqrt(scale2 * float64(n) * math.Pow(10, -c.snrDB/10)))
	for _, t := range c.tones {
		l.toneAmp = append(l.toneAmp, math.Sqrt(2*txLevel*txLevel*math.Pow(10, t.db/10)))
		l.tonePh = append(l.tonePh, l.rng.Float64()*2*math.Pi)
	}
	for _, h := range []*dsp.History{&l.cHist, &l.aHist, &l.aLine, &l.ca, &l.ac} {
		h.Init(1 << 15)
	}
	return l
}

// noise returns a sample of the white noise.
func (l *line) noise() float32 { return l.sigma * float32(l.rng.NormFloat64()) }

// interferers returns the interferers at the line time t in seconds.
func (l *line) interferers(t float64) float32 {
	y := 0.0
	for i, a := range l.toneAmp {
		y += a * math.Cos(2*math.Pi*l.cfg.tones[i].hz*t+l.tonePh[i])
	}
	return float32(y)
}

// cut tells that the pair is cut at the line time t in samples.
func (l *line) cut(t float64) bool {
	s := t / float64(l.cfg.fs)
	return l.cfg.dropS > 0 && s >= l.cfg.dropAt && s < l.cfg.dropAt+l.cfg.dropS
}

// fir returns the FIR of the cable on x at the sample at.
func (l *line) fir(x *dsp.History, at int64) float32 {
	var y float32
	for i, h := range l.h {
		y += h * x.At(at-int64(i))
	}
	return y
}

// clip16 returns v rounded and limited to 16 bits.
func clip16(v float32) int16 {
	return int16(math.Round(float64(min(max(v, -32767), 32767))))
}

// inputs returns the samples of each side for its next block: n for the
// caller (those of the line), and as many as the clock of the answerer
// has meanwhile.
func (l *line) inputs(n int, cIn, aIn []int16) ([]int16, []int16) {
	e := float32(math.Pow(10, l.cfg.echoDB/20))
	cIn = cIn[:0]
	for i := range n {
		t := l.t + int64(i)
		var far float32
		if !l.cut(float64(t)) {
			far = l.ac.At(t - l.lat)
		}
		v := far + e*l.cHist.At(t-l.lat) + l.noise() + l.interferers(float64(t)/float64(l.cfg.fs))
		cIn = append(cIn, clip16(v))
	}
	aEnd := int64(math.Floor(float64(l.t+int64(n)) * l.ratio))
	aIn = aIn[:0]
	for j := l.aT; j < aEnd; j++ {
		tl := float64(j) / l.ratio
		var far float32
		if !l.cut(tl) {
			far = l.interp.At(&l.ca, tl-float64(l.lat))
		}
		v := far + e*l.aHist.At(j-l.lat) + l.noise() + l.interferers(tl/float64(l.cfg.fs))
		aIn = append(aIn, clip16(v))
	}
	l.t += int64(n)
	l.aT = aEnd
	return cIn, aIn
}

// outputs takes what the two sides sent for those blocks.
func (l *line) outputs(cOut, aOut []int16) {
	for _, v := range cOut {
		l.cHist.Push(float32(v))
		l.ca.Push(l.fir(&l.cHist, l.cHist.End()-1))
	}
	for _, v := range aOut {
		l.aHist.Push(float32(v))
	}
	// The samples of the answerer on the clock of the line, as far as
	// they go.
	for {
		j := float64(l.aLine.End()) * l.ratio
		if math.Floor(j)+dsp.InterpHalf >= float64(l.aHist.End()) {
			break
		}
		l.aLine.Push(l.interp.At(&l.aHist, j))
		l.ac.Push(l.fir(&l.aLine, l.aLine.End()-1))
	}
}
