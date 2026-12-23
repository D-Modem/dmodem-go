// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"fmt"
	"strconv"
	"testing"
)

// lcg is the pseudo random generator of the QAM golden vectors
// (tools/golden/golden.cpp).
type lcg uint32

// next16 returns the next 16 bits.
func (r *lcg) next16() uint32 {
	*r = *r*1103515245 + 12345
	return uint32(*r>>8) & 0xffff
}

// noise returns uniform noise of -0.5 to 0.5.
func (r *lcg) noise() float32 { return float32(r.next16())/65536 - 0.5 }

// ints returns the values of a golden line as integers.
func ints(t *testing.T, s []string) []int {
	v := make([]int, len(s))
	for i, x := range s {
		var err error
		if v[i], err = strconv.Atoi(x); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

// TestGoldenQam runs the QAM blocks on the inputs of the C++ golden
// tool, in its order (they share one generator), and compares.
func TestGoldenQam(t *testing.T) {
	g := golden(t)
	r := lcg(7)

	// The trellis encoder: bit-exact.
	var enc TrellisEnc
	idx := make([]int, 600)
	for i := range idx {
		idx[i] = enc.Encode(int(r.next16()&63), 6)
	}
	if want := ints(t, g["trellis"]); fmt.Sprint(idx) != fmt.Sprint(want) {
		t.Fatalf("trellis: %v\nwant %v", idx, want)
	}

	// The Viterbi decoder: bit-exact.
	var vit Viterbi
	vit.Init(V32Points14400[:], 6)
	dec := make([]int, 600)
	for i := range dec {
		z := V32Points14400[idx[i]]
		z.Re += 1.2 * r.noise()
		z.Im += 1.2 * r.noise()
		dec[i], _ = vit.Decode(z)
	}
	if want := ints(t, g["viterbi"]); fmt.Sprint(dec) != fmt.Sprint(want) {
		t.Fatalf("viterbi: %v\nwant %v", dec, want)
	}

	// The QAM receiver after a transmitter and a channel.
	var tx QamTx
	tx.Init(8000, 1800, 2400, 0.25, 6, sqrt32(40), 2000*1.41421)
	tx.T = 0.25
	var rx QamRx
	rx.Init(8000, 1800, 2400, 0.25, 6, 32, 40)
	var line [8]float32
	var got []float64
	syms, sent := 0, 0
	var mse float32
	src := symbolFunc(func() Cplx {
		sent++
		if sent <= 600 {
			return V32ABCD[r.next16()&3]
		}
		return V32Points7200[r.next16()&15]
	})
	for n := 0; n < 8000 && syms < 1500; n++ {
		x := tx.Sample(src)
		copy(line[1:], line[:7])
		line[0] = x
		y := 0.8*line[0] + 0.25*line[3] - 0.1*line[7] + 200*r.noise()
		if !rx.Sample(y) {
			continue
		}
		syms++
		var d Cplx
		if syms < 600 {
			d = V32ABCD[NearestPoint(V32ABCD[:], 4, rx.Z, 1)]
		} else {
			d = V32Points7200[NearestPoint(V32Points7200[:], 16, rx.Z, 1)]
		}
		if syms == 300 {
			rx.Jitter(true)
		}
		mu := float32(0.004)
		if syms < 600 {
			mu = 0.02
		}
		rx.Adapt(d, mu, 0.05, 0.0005)
		mse += 0.01 * (rx.Z.Sub(d).Pow()/40 - mse)
		if syms%3 == 0 {
			got = append(got, float64(rx.Z.Re), float64(rx.Z.Im))
		}
	}
	near(t, "qamrx", got, floats(t, g["qamrx"]), 1e-3)
	st := []float64{float64(rx.Theta), float64(rx.DTheta), float64(rx.TAdj), float64(rx.Power), float64(mse)}
	near(t, "qamrx_state", st, floats(t, g["qamrx_state"]), 1e-3)

	// The echo canceller.
	var ec EchoCanceller
	ec.Init(64)
	var h [3]float32
	got = got[:0]
	for n := range 6000 {
		s := 4000 * r.noise()
		h[2], h[1], h[0] = h[1], h[0], s
		in := 0.3*h[0] - 0.2*h[1] + 0.1*h[2] + 50*r.noise()
		mu := float32(0)
		if n < 4000 {
			mu = 0.05
		}
		e := ec.Run(s, in, mu)
		if n == 4000 {
			got = append(got, float64(ec.Judge()))
		}
		if n%10 == 0 {
			got = append(got, float64(e))
		}
	}
	near(t, "echo", got, floats(t, g["echo"]), 1e-5)

	// The tone tracker: the same reversals, and on at the same times.
	var tt ToneTrk
	tt.Init(600, 8000)
	var o Osc
	o.SetFreq(600, 8000)
	var ev []string
	for n := range 8000 {
		sgn := float32(1)
		if (n/800)&1 != 0 {
			sgn = -1
		}
		var x float32
		if n >= 400 {
			x = 1000*sgn*o.Next() + 100*r.noise()
		}
		if tt.Run(x, 1000*1000/2, 8000) {
			ev = append(ev, strconv.Itoa(n))
		}
		if n%500 == 0 {
			on := 0
			if tt.On {
				on = 1
			}
			ev = append(ev, fmt.Sprintf("on%d", on))
		}
	}
	if fmt.Sprint(ev) != fmt.Sprint(g["tonetrk"]) {
		t.Fatalf("tonetrk: %v\nwant %v", ev, g["tonetrk"])
	}
}

// symbolFunc makes a function a SymbolSource.
type symbolFunc func() Cplx

// NextSymbol returns the next symbol.
func (f symbolFunc) NextSymbol() Cplx { return f() }

// BenchmarkQamRx measures the receiver on one second of a V.32 signal
// (8000 samples, 2400 symbols, each adapted).
func BenchmarkQamRx(b *testing.B) {
	var tx QamTx
	tx.Init(8000, 1800, 2400, 0.25, 6, sqrt32(40), 2000*1.41421)
	r := lcg(1)
	src := symbolFunc(func() Cplx { return V32Points7200[r.next16()&15] })
	in := make([]float32, 8000)
	for i := range in {
		in[i] = tx.Sample(src)
	}
	var rx QamRx
	rx.Init(8000, 1800, 2400, 0.25, 6, 32, 40)
	rx.Jitter(true)
	b.ReportAllocs()
	for b.Loop() {
		for _, x := range in {
			if rx.Sample(x) {
				d := V32Points7200[NearestPoint(V32Points7200[:], 16, rx.Z, 1)]
				rx.Adapt(d, 0.004, 0.02, 0.0002)
			}
		}
	}
}

// BenchmarkViterbi measures the decoder on one second of 14400 bit/s
// (2400 symbols).
func BenchmarkViterbi(b *testing.B) {
	var vit Viterbi
	vit.Init(V32Points14400[:], 6)
	r := lcg(1)
	in := make([]Cplx, 2400)
	for i := range in {
		in[i] = V32Points14400[r.next16()&127]
		in[i].Re += r.noise()
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, z := range in {
			vit.Decode(z)
		}
	}
}

// BenchmarkEcho measures the echo canceller of V.32 (128 taps) on one
// second while it adapts.
func BenchmarkEcho(b *testing.B) {
	var ec EchoCanceller
	ec.Init(128)
	r := lcg(1)
	in := make([]float32, 8000)
	for i := range in {
		in[i] = 4000 * r.noise()
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, x := range in {
			ec.Run(x, 0.3*x, 0.05)
		}
	}
}
