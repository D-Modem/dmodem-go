// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

// TestTrellisGrid checks the grids, as varc_test.cpp: each frame number
// has its own rings, the quiet frames first; the subsets alternate;
// the points have a mean power of 1; four reads bring each state home.
func TestTrellisGrid(t *testing.T) {
	for _, f := range []int{24, 27, 29, 32} {
		g := NewTrellisGrid(f)
		seen := map[[TrellisFrame]int]bool{}
		last := 0
		for n := uint64(0); n < 1<<g.ShellBits(); n++ {
			r := g.RingsFor(n)
			total := 0
			for _, x := range r {
				if x >= g.Rings() {
					t.Fatalf("%d: frame %d: ring %d of %d", f, n, x, g.Rings())
				}
				total += x
			}
			if seen[r] || total < last {
				t.Fatalf("%d: frame %d: rings %v (seen %v, total %d after %d)", f, n, r, seen[r], total, last)
			}
			seen[r], last = true, total
		}
	}
	if TrellisSubset(1, 1)&1^TrellisSubset(3, 1)&1 != 1 {
		t.Fatal("subsets")
	}
	for _, f := range []int{24, 52, 100, 105, 160} {
		g := NewTrellisGrid(f)
		var r BitReader
		r.Init(stream(uint64(f), 4*992/8*f/8+64))
		p, n := 0.0, 0
		for range 4 {
			for _, z := range g.Encode(&r, 992) {
				p += real(z)*real(z) + imag(z)*imag(z)
				n++
			}
		}
		if math.Abs(p/float64(n)-1) > 0.15 {
			t.Fatalf("%d: power %.3f", f, p/float64(n))
		}
	}
	for s0 := range 64 {
		home := false
		for run := 0; run < 256 && !home; run++ {
			s := byte(s0)
			for i := range 4 {
				_, s = TrellisStep(s, byte(run>>(2*i)&3))
			}
			home = s == 0
		}
		if !home {
			t.Fatalf("state %d has no way home", s0)
		}
	}
}

// TestTrellisDecode checks the Viterbi decoder: NumberOf undoes
// RingsFor; a block through noise 4.5 dB above the limit of f/8 bits a
// symbol (wide grids too) comes back whole, and a clean one at once.
func TestTrellisDecode(t *testing.T) {
	for _, f := range []int{24, 27, 29} {
		g := NewTrellisGrid(f)
		for n := uint64(0); n < 1<<g.ShellBits(); n++ {
			if g.NumberOf(g.RingsFor(n)) != n {
				t.Fatalf("%d: frame %d", f, n)
			}
		}
	}
	rng := rand.New(rand.NewPCG(9, 9))
	const symbols = 992
	for _, f := range []int{24, 48, 64, 100, 105, 130, 160} {
		g := NewTrellisGrid(f)
		octets := TrellisBlockBits(f, symbols) / 8
		for k := range 2 {
			d := make([]byte, octets)
			for i := range d {
				d[i] = byte(rng.Uint32())
			}
			var r BitReader
			r.Init(d)
			z := g.Encode(&r, symbols)
			if k == 1 {
				snr := 10*math.Log10(math.Pow(2, float64(f)/8)-1) + 4.5
				sigma := math.Sqrt(math.Pow(10, -snr/10) / 2)
				for i := range z {
					z[i] += complex(sigma*rng.NormFloat64(), sigma*rng.NormFloat64())
				}
			}
			var w BitWriter
			g.Decode(z, symbols, &w)
			if !bytes.Equal(w.Finish(octets), d) {
				t.Fatalf("%d bits a frame, noise %v: the block differs", f, k == 1)
			}
		}
	}
}

// BenchmarkTrellisDecode measures the Viterbi decoder on a block of 992
// symbols of 100 bits a frame.
func BenchmarkTrellisDecode(b *testing.B) {
	g := NewTrellisGrid(100)
	var r BitReader
	r.Init(stream(1, TrellisBlockBits(100, 992)/8))
	z := g.Encode(&r, 992)
	var w BitWriter
	for range b.N {
		g.Decode(z, 992, &w)
		w.Finish(0)
	}
}
