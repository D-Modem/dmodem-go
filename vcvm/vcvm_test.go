// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"math"
	"math/rand/v2"
	"testing"
)

// line returns x through a line: a delay, a gain and the far clock ppm
// off (sinc interpolation).
func line(x []float32, delay int, gain, ppm float64) []float32 {
	y := make([]float32, delay, delay+len(x))
	r := 1 + ppm*1e-6
	const h = 16
	for p := 0.0; p < float64(len(x)-h-1); p += r {
		i := int(math.Floor(p))
		f, v := p-float64(i), 0.0
		for k := -h + 1; k <= h; k++ {
			j := i + k
			if j < 0 || j >= len(x) {
				continue
			}
			t := float64(k) - f
			s := 1.0
			if math.Abs(t) >= 1e-9 {
				s = math.Sin(math.Pi*t) / (math.Pi * t)
			}
			v += float64(x[j]) * s * (0.5 + 0.5*math.Cos(math.Pi*t/h))
		}
		y = append(y, float32(v*gain))
	}
	return y
}

// combResult counts the data bits and the tone symbols, and those in
// error.
type combResult struct{ bits, errs, syms, symErr int }

// loadOf returns a loading of tones tones, each pb phase bits and rb
// ring bits.
func loadOf(tones, pb, rb int) *Load {
	var l Load
	l.All(tones, pb)
	for k := range tones {
		l.Ring[k] = uint8(rb)
	}
	return &l
}

// combCall sends the reference and n data symbols of random bits on the
// comb code with the loading l through the line, and counts what the
// receiver decided against what was sent.
func combCall(t *testing.T, code, fs int, l *Load, n int, ppm float64, sym22 bool) combResult {
	var tx CombTx
	var rx CombRx
	if err := tx.Init(code, fs, sym22, -12); err != nil {
		t.Fatal(err)
	}
	if err := rx.Init(code, fs, sym22); err != nil {
		t.Fatal(err)
	}
	tx.SetLoad(l)
	rx.SetLoad(l)
	sps, nb := tx.Sps(), tx.Bits()
	rng := rand.New(rand.NewPCG(7, 7))
	var sent [][]uint8
	x := make([]float32, fs/4)
	s := make([]float32, sps)
	tx.Reference(s)
	x = append(x, s...)
	for range n {
		b := make([]uint8, nb)
		for i := range b {
			b[i] = uint8(rng.IntN(2))
		}
		tx.Data(b, s)
		x = append(x, s...)
		sent = append(sent, b)
	}
	x = append(x, make([]float32, fs/4)...)
	rx.Push(line(x, 37, 0.5, ppm))
	on := rx.Onset(0, -45)
	if on < 0 || !rx.Acquire(on, on) {
		t.Fatalf("no onset or no timing (%d)", on)
	}
	var r combResult
	var sym CombSym
	if !rx.Next(&sym, nil) {
		t.Fatal("no reference")
	}
	for i := range n {
		if !rx.Next(&sym, nil) {
			t.Fatalf("symbol %d missing", i)
		}
		if sym.NBits != nb {
			t.Fatalf("%d bits, want %d", sym.NBits, nb)
		}
		bi := 0
		for k := range tx.Comb().Tones {
			if l.Phase[k] == 0 {
				continue
			}
			bad := false
			for range int(l.Phase[k] + l.Ring[k]) {
				if sym.Bits[bi] != sent[i][bi] {
					bad = true
					r.errs++
				}
				bi++
			}
			if bad {
				r.symErr++
			}
			r.syms++
		}
		r.bits += nb
	}
	return r
}

// TestCombCleanNarrowband runs each narrowband comb, each order, with
// and without the rings, through a delay and a gain: no bit wrong.
func TestCombCleanNarrowband(t *testing.T) {
	for code := range 3 {
		var c Comb
		if err := c.Init(code, 8000, false); err != nil {
			t.Fatal(err)
		}
		for _, o := range [][2]int{{2, 0}, {3, 0}, {3, 1}, {3, 2}, {2, 1}} {
			r := combCall(t, code, 8000, loadOf(c.Tones, o[0], o[1]), 100, 0, false)
			if r.errs != 0 || r.bits == 0 {
				t.Errorf("code %d phase bits %d ring bits %d: %+v", code, o[0], o[1], r)
			}
		}
	}
}

// TestCombClockDifference runs the far clock 200 ppm fast and slow: the
// receiver follows it.
func TestCombClockDifference(t *testing.T) {
	for _, ppm := range []float64{200, -200} {
		if r := combCall(t, 0, 8000, loadOf(16, 3, 1), 400, ppm, false); r.errs != 0 {
			t.Errorf("N200 %v ppm: %+v", ppm, r)
		}
		if r := combCall(t, 1, 8000, loadOf(11, 3, 0), 400, ppm, false); r.errs != 0 {
			t.Errorf("N300 %v ppm: %+v", ppm, r)
		}
	}
}

// TestCombWide runs the wideband and super wideband combs, and the 22.5
// ms symbol of N200.
func TestCombWide(t *testing.T) {
	for code := 3; code < 9; code++ {
		fs := 32000
		if code < 6 {
			fs = 16000
		}
		var c Comb
		if err := c.Init(code, fs, false); err != nil {
			t.Fatal(err)
		}
		if r := combCall(t, code, fs, loadOf(c.Tones, 3, 2), 60, 100, false); r.errs != 0 {
			t.Errorf("code %d: %+v", code, r)
		}
	}
	if r := combCall(t, 0, 8000, loadOf(16, 3, 1), 100, 0, true); r.errs != 0 {
		t.Errorf("22.5 ms: %+v", r)
	}
}

// TestCombCodes checks that the combs go with their rates only.
func TestCombCodes(t *testing.T) {
	var c Comb
	if c.Init(0, 8000, false) != nil || c.Tones != 16 || c.Sps != 160 {
		t.Errorf("N200 %+v", c)
	}
	if c.Init(1, 8000, false) != nil || c.Tones != 11 || c.Tu != 80 {
		t.Errorf("N300 %+v", c)
	}
	if c.Init(6, 32000, false) != nil || c.Tones != 68 {
		t.Errorf("S200 %+v", c)
	}
	if c.Init(0, 8000, true) != nil || c.Sps != 180 {
		t.Errorf("N200 22.5 ms %+v", c)
	}
	if c.Init(3, 8000, false) == nil || c.Init(1, 8000, true) == nil || c.Init(9, 8000, false) == nil {
		t.Error("a bad comb taken")
	}
	if b := loadOf(16, 3, 1).Bits(16); b != 64 {
		t.Errorf("bits %d", b)
	}
}

// TestCombControlSequence sends the control sequence (10.7): half turns
// on every loaded tone.
func TestCombControlSequence(t *testing.T) {
	var tx CombTx
	var rx CombRx
	if tx.Init(2, 8000, false, -12) != nil || rx.Init(2, 8000, false) != nil {
		t.Fatal("init")
	}
	x := make([]float32, 2000)
	s := make([]float32, tx.Sps())
	var half, zero [Tones]uint8
	for i := range half {
		half[i] = 4
	}
	tx.Reference(s)
	x = append(x, s...)
	for i := range 16 {
		if i < 8 {
			tx.Steps(zero[:], nil, s)
		} else {
			tx.Steps(half[:], nil, s)
		}
		x = append(x, s...)
	}
	x = append(x, make([]float32, 2000)...)
	rx.Push(x)
	on := rx.Onset(0, -45)
	if !rx.Acquire(on, on) {
		t.Fatal("no timing")
	}
	var sym CombSym
	rx.Next(&sym, nil)
	for i := range 16 {
		if !rx.Next(&sym, nil) {
			t.Fatalf("symbol %d missing", i)
		}
		want := uint8(0)
		if i >= 8 {
			want = 4
		}
		for k := range 8 {
			if sym.Ph8[k] != want {
				t.Errorf("symbol %d tone %d: %d, want %d", i, k, sym.Ph8[k], want)
			}
		}
	}
}

// paramResult is what the parametric receiver gave.
type paramResult struct {
	syms, errs int
	cbar       float32
	locked     bool
}

// paramCall sends the preamble and n random symbols of P10 or P20 at fs
// through a line with the far clock ppm off.
func paramCall(t *testing.T, fs int, p10 bool, n int, ppm float64) paramResult {
	var tx ParamTx
	var rx ParamRx
	if tx.Init(fs, p10, -15) != nil || rx.Init(fs, p10) != nil {
		t.Fatal("init")
	}
	sps := tx.Sps()
	rng := rand.New(rand.NewPCG(11, 11))
	var sent []int
	x := make([]float32, fs/5)
	s := make([]float32, 8*sps)
	tx.Preamble(s)
	x = append(x, s...)
	for range n {
		idx := rng.IntN(16)
		tx.Symbol(idx, s)
		x = append(x, s[:sps]...)
		sent = append(sent, idx)
	}
	x = append(x, make([]float32, fs/4)...)
	rx.Push(line(x, 53, 0.7, ppm))
	var r paramResult
	if r.locked = rx.Search(); !r.locked {
		return r
	}
	var sym ParamSym
	for i := range n {
		if !rx.Next(&sym) {
			break
		}
		r.syms++
		if sym.Idx != sent[i] {
			r.errs++
		}
	}
	r.cbar = rx.CBar()
	return r
}

// TestParamClean runs P20 and P10 at 8000 and 16000 Hz, with the far
// clock 200 ppm off: no symbol wrong.
func TestParamClean(t *testing.T) {
	for _, fs := range []int{8000, 16000} {
		for _, p10 := range []bool{false, true} {
			for _, ppm := range []float64{0, 200, -200} {
				r := paramCall(t, fs, p10, 200, ppm)
				if !r.locked || r.syms != 200 || r.errs != 0 || r.cbar <= 0.9 {
					t.Errorf("%d P10 %v %v ppm: %+v", fs, p10, ppm, r)
				}
			}
		}
	}
}

// TestParamBits checks the Gray code of the lags (Table 10-3).
func TestParamBits(t *testing.T) {
	want := []string{"0000", "0001", "0011", "0010", "0110", "0111", "0101", "0100",
		"1100", "1101", "1111", "1110", "1010", "1011", "1001", "1000"}
	for i := range 16 {
		var b [4]uint8
		ParamBits(i, b[:])
		s := ""
		for _, v := range b {
			s += string(rune('0' + v))
		}
		if s != want[i] {
			t.Errorf("%d: %s, want %s", i, s, want[i])
		}
	}
}
