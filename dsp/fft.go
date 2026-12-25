// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math"
	"math/cmplx"
)

// The multicarrier parts (PEP; V.wb in the C++ modem): a complex FFT, a
// band-limited interpolator and a history of samples. They are a port
// of VwbFft, VwbInterp and VwbHistory of dsp/vwb.h.

// FFT is a complex FFT of a power of two points, radix 2, decimation
// in time.
type FFT struct {
	n   int
	tw  []complex64
	rev []int
}

// Init sets up the FFT for n points (a power of two).
func (f *FFT) Init(n int) {
	f.n = n
	f.tw = make([]complex64, n/2)
	for k := range f.tw {
		f.tw[k] = complex64(cmplx.Rect(1, -2*math.Pi*float64(k)/float64(n)))
	}
	f.rev = make([]int, n)
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := range f.rev {
		r := 0
		for b := range bits {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		f.rev[i] = r
	}
}

// Size returns the points of the FFT.
func (f *FFT) Size() int { return f.n }

// Forward transforms x in place: X[k] = sum x[n] e^(-2 pi i k n / N).
func (f *FFT) Forward(x []complex64) { f.run(x, false) }

// Inverse transforms x in place: x[n] = sum X[k] e^(+2 pi i k n / N),
// not divided by N.
func (f *FFT) Inverse(x []complex64) { f.run(x, true) }

// run transforms x in place; inv uses the conjugate twiddles.
func (f *FFT) run(x []complex64, inv bool) {
	n := f.n
	for i, r := range f.rev {
		if r > i {
			x[i], x[r] = x[r], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half, step := size/2, n/size
		for i := 0; i < n; i += size {
			for j := range half {
				w := f.tw[j*step]
				if inv {
					w = complex(real(w), -imag(w))
				}
				a, b := x[i+j], x[i+j+half]*w
				x[i+j] = a + b
				x[i+j+half] = a - b
			}
		}
	}
}

// The interpolator: a Kaiser windowed sinc of 2 InterpHalf taps,
// InterpPhases phases (linear between them).
const (
	InterpHalf   = 16
	InterpPhases = 256
)

// Interp interpolates a sampled signal at any instant. It passes up to
// 0.42 of the sample rate.
type Interp struct {
	tab []float32 // InterpPhases + 1 rows of 2 InterpHalf taps
}

// NewInterp makes the table: a Kaiser window (beta 5.65: 60 dB) on a
// sinc cut at 0.46 of the rate, the taps of each phase summing to 1.
func NewInterp() *Interp {
	const fc, beta = 0.92, 5.65
	i0b := besselI0(beta)
	p := &Interp{tab: make([]float32, (InterpPhases+1)*2*InterpHalf)}
	for ph := 0; ph <= InterpPhases; ph++ {
		frac := float64(ph) / InterpPhases
		h := p.tab[ph*2*InterpHalf : (ph+1)*2*InterpHalf]
		sum := 0.0
		for j := range h {
			// Tap j weighs sample i0 - InterpHalf + 1 + j: u from the
			// instant.
			u := float64(j-InterpHalf+1) - frac
			x := math.Pi * fc * u
			sinc := 1.0
			if math.Abs(u) >= 1e-9 {
				sinc = math.Sin(x) / x
			}
			w := u / InterpHalf
			win := 0.0
			if math.Abs(w) < 1 {
				win = besselI0(beta*math.Sqrt(1-w*w)) / i0b
			}
			h[j] = float32(fc * sinc * win)
			sum += float64(h[j])
		}
		for j := range h {
			h[j] = float32(float64(h[j]) / sum)
		}
	}
	return p
}

// At returns the signal at the instant t.
//
//   - h: the samples by their index.
//   - t: the instant, in samples.
func (p *Interp) At(h *History, t float64) float32 {
	fl := math.Floor(t)
	i0 := int64(fl)
	ph := (t - fl) * InterpPhases
	k := int(ph)
	a := float32(ph - float64(k))
	h0 := p.tab[k*2*InterpHalf : (k+1)*2*InterpHalf]
	h1 := p.tab[(k+1)*2*InterpHalf : (k+2)*2*InterpHalf]
	var y float32
	base := i0 - InterpHalf + 1
	for j := range h0 {
		y += (h0[j] + a*(h1[j]-h0[j])) * h.At(base+int64(j))
	}
	return y
}

// History keeps the last samples of a stream by their index from the
// start.
type History struct {
	buf  []float32
	end  int64
	mask int64
}

// Init makes room for n samples (rounded up to a power of two).
func (h *History) Init(n int) {
	m := 1
	for m < n {
		m <<= 1
	}
	h.buf = make([]float32, m)
	h.mask = int64(m) - 1
	h.end = 0
}

// Push adds the next sample.
func (h *History) Push(x float32) {
	h.buf[h.end&h.mask] = x
	h.end++
}

// At returns sample i, 0 when it is not kept (before the first, too
// old, or not yet).
func (h *History) At(i int64) float32 {
	if i < 0 || i < h.end-int64(len(h.buf)) || i >= h.end {
		return 0
	}
	return h.buf[i&h.mask]
}

// End returns the index of the next sample.
func (h *History) End() int64 { return h.end }
