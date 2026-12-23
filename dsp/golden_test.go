// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// golden reads the vectors that scripts/golden.sh wrote from the C++
// modem: a map from the name of each line to its values.
func golden(t testing.TB) map[string][]string {
	f, err := os.Open("../testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string][]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<22)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		m[fields[0]] = fields[1:]
	}
	return m
}

// floats returns the values of a golden line as numbers.
func floats(t testing.TB, s []string) []float64 {
	v := make([]float64, len(s))
	for i, x := range s {
		var err error
		if v[i], err = strconv.ParseFloat(x, 64); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

// near checks that got and want differ by at most tol (relative to the
// largest value of want, or absolute when that is below 1).
func near(t *testing.T, name string, got, want []float64, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", name, len(got), len(want))
	}
	scale := 1.0
	for _, w := range want {
		scale = math.Max(scale, math.Abs(w))
	}
	for i := range got {
		if d := math.Abs(got[i] - want[i]); d > tol*scale {
			t.Fatalf("%s[%d]: %g, want %g (difference %g)", name, i, got[i], want[i], d)
		}
	}
}

// TestGoldenScrambler: the scrambler gives the same bits as the C++ one.
func TestGoldenScrambler(t *testing.T) {
	want := golden(t)["scramble"]
	var s V22Scrambler
	lfsr := uint32(1)
	for i, w := range want {
		lfsr = lfsr*1103515245 + 12345
		bit := 1
		if i < 1000 {
			bit = int(lfsr>>16) & 1
		}
		if got := s.Scramble(bit); strconv.Itoa(got) != w {
			t.Fatalf("bit %d: %d, want %s", i, got, w)
		}
	}
}

// TestGoldenOsc: the oscillator is bit-exact with the C++ one.
func TestGoldenOsc(t *testing.T) {
	want := floats(t, golden(t)["osc"])
	var o Osc
	o.SetFreq(1800, 8000)
	var got []float64
	for i := range 400 {
		if i == 200 {
			o.SetFreq(-1200, 8000)
		}
		c := o.NextCplx()
		got = append(got, float64(c.Re), float64(c.Im))
	}
	// (%.9g gives a float32 exactly: compare in float32)
	for i := range want {
		want[i] = float64(float32(want[i]))
	}
	near(t, "osc", got, want, 0)
}

// TestGoldenBiquad: the filters match the C++ ones.
func TestGoldenBiquad(t *testing.T) {
	want := floats(t, golden(t)["biquad"])
	var bp, lp Biquad
	bp.Bandpass(1200, 1, 8000)
	lp.Lowpass(500, 0.707, 8000)
	var got []float64
	for i := range 200 {
		x := float32(0)
		if i == 0 {
			x = 1000
		}
		got = append(got, float64(bp.Run(x)), float64(lp.Run(1000)))
	}
	near(t, "biquad", got, want, 1e-6)
}

// TestGoldenRRC: the pulse matches the C++ one.
func TestGoldenRRC(t *testing.T) {
	want := floats(t, golden(t)["rrc"])
	var got []float64
	for i := -64; i <= 64; i++ {
		got = append(got, float64(RRCPulse(float32(i)/16, 0.75)))
	}
	near(t, "rrc", got, want, 1e-7)
}

// TestGoldenAtan2: the arctangent is bit-exact with the C++ one.
func TestGoldenAtan2(t *testing.T) {
	want := floats(t, golden(t)["atan2"])
	var got []float64
	for i := range 360 {
		a := float64(i) * math.Pi / 180
		got = append(got, Atan2(3*math.Sin(a), 3*math.Cos(a)))
	}
	// One step of a float64 at most: the C++ compiler makes its table
	// at compile time.
	near(t, "atan2", got, want, 1e-15)
}

// TestGoldenResampler checks the sample rate converters against the
// C++ ones: 8000 to 9600 Hz and 9600 to 8000 Hz on a tone with noise.
func TestGoldenResampler(t *testing.T) {
	g := golden(t)
	r := lcg(21)
	for _, c := range []struct {
		name     string
		up, down int
		n        int
		w        float64
	}{{"rsup", 6, 5, 400, 0.7}, {"rsdown", 5, 6, 480, 0.5}} {
		var rs Resampler
		if err := rs.Init(c.up, c.down); err != nil {
			t.Fatal(err)
		}
		var got []float64
		for i := 0; i < c.n; i++ {
			var x float32
			if i >= 50 {
				x = 3000*float32(math.Sin(float64(float32(i)*float32(c.w)))) + 500*r.noise()
			}
			var o [2]float32
			n := rs.Run(x, &o)
			for k := 0; k < n; k++ {
				got = append(got, float64(o[k]))
			}
		}
		near(t, c.name, got, floats(t, g[c.name]), 1e-6)
	}
}

// TestGoldenEchoV34 trains the V.34 echo canceller on a near and a far
// echo with noise, then runs it without adaptation, as the C++
// canceller in testdata/golden.txt.
func TestGoldenEchoV34(t *testing.T) {
	g := golden(t)
	r := lcg(77)
	var e EchoV34
	e.Init()
	e.Start(false)
	tx := make([]float32, 12000)
	var got []float64
	for i := range tx {
		tx[i] = 8000 * r.noise()
		rx := 100 * r.noise()
		if i >= 3 {
			rx += 0.5 * tx[i-3]
		}
		if i >= 10 {
			rx -= 0.2 * tx[i-10]
		}
		if i >= 3004 {
			rx += 0.25*tx[i-3000] + 0.1*tx[i-3004]
		}
		if i < 9600 {
			e.TrainStep(9600)
		} else {
			e.Mu = 0
		}
		y := e.Run(tx[i], rx)
		if i%16 == 0 {
			got = append(got, float64(y))
		}
	}
	near(t, "ec34", got, floats(t, g["ec34"]), 1e-5)
	st := floats(t, g["ec34state"])
	if e.FarOn != (st[0] == 1) || e.FarDelay != int(st[1]) {
		t.Errorf("far part on %v at %d, want %v at %v", e.FarOn, e.FarDelay, st[0], st[1])
	}
	near(t, "ec34state", []float64{float64(e.PwRx), float64(e.PwErr), float64(e.PwNear), float64(e.PwFar)}, st[2:], 1e-3)
}

// BenchmarkEchoV34 runs the V.34 echo canceller with its far part for
// one second at 9600 Hz, without adaptation (as in data mode).
func BenchmarkEchoV34(b *testing.B) {
	var e EchoV34
	e.Init()
	e.Start(false)
	e.FarOn, e.FarDelay = true, 2000
	r := lcg(5)
	b.ReportAllocs()
	for b.Loop() {
		for range 9600 {
			e.Run(8000*r.noise(), 100*r.noise())
		}
	}
}
