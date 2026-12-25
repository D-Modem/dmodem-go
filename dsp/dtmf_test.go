// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math/rand/v2"
	"testing"
)

// TestDtmf sends each key for 50 ms with 50 ms between the keys, at
// both levels and with some noise: the detector must find each key once
// and in order. Noise alone must give no key.
func TestDtmf(t *testing.T) {
	const keys = "0123456789*#ABCD"
	for _, digital := range []bool{false, true} {
		var g DtmfGen
		var d DtmfDetect
		d.Init(8000, 128)
		rng := rand.New(rand.NewPCG(1, 2))
		var got []byte
		run := func(n int, tone bool) {
			for range n {
				var x float32
				if tone {
					x = g.Next()
				}
				x += float32(rng.NormFloat64() * 100)
				if d.Sample(x) == DtmfOn {
					got = append(got, d.Key)
				}
			}
		}
		for i := range len(keys) {
			if !g.Set(keys[i], 8000, digital) {
				t.Fatalf("key %c refused", keys[i])
			}
			run(400, true)
			run(400, false)
		}
		run(8000, false)
		if string(got) != keys {
			t.Errorf("digital %v: got %q, want %q", digital, got, keys)
		}
	}
	var g DtmfGen
	if g.Set('x', 8000, false) {
		t.Errorf("key x taken")
	}
}

// BenchmarkDtmfDetect runs the detector on one second of a key.
func BenchmarkDtmfDetect(b *testing.B) {
	var g DtmfGen
	g.Set('5', 8000, false)
	x := make([]float32, 8000)
	for i := range x {
		x[i] = g.Next()
	}
	var d DtmfDetect
	d.Init(8000, 205)
	for b.Loop() {
		for _, s := range x {
			d.Sample(s)
		}
	}
}
