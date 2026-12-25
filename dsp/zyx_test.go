// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math/rand"
	"testing"
)

// TestZyxFrame checks that each framed rate decodes what it encodes,
// that the 8 symbols use the rate's bits only, and that a word of rings
// outside the rate's rows does not decode.
func TestZyxFrame(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, f := range []ZyxFrameRate{Zyx16800, Zyx14400, Zyx12000, Zyx9600, Zyx7200} {
		if f.K+ZyxFrame*f.M != f.FrameBits() {
			t.Fatalf("%+v: K + 8M is not 7N", f)
		}
		var q [ZyxFrame]int
		bits := make([]byte, f.FrameBits())
		out := make([]byte, f.FrameBits())
		for range 2000 {
			for i := range bits {
				bits[i] = byte(rng.Intn(2))
			}
			f.Encode(bits, &q)
			for _, v := range q {
				if v >= 1<<f.SymBits() {
					t.Fatalf("%+v: symbol %d past %d bits", f, v, f.SymBits())
				}
			}
			if !f.Decode(&q, out) {
				t.Fatalf("%+v: no row for its own rings", f)
			}
			for i := range bits {
				if bits[i] != out[i] {
					t.Fatalf("%+v: bit %d is %d, sent %d", f, i, out[i], bits[i])
				}
			}
		}
		// The last row of the table is past the rows of ZyX 7200.
		if f.K < 12 {
			for s := range ZyxFrame {
				q[s] = q[s]&^12 | int(ZyxRings[len(ZyxRings)-1])>>(2*s)&3<<2
			}
			if f.Decode(&q, out) {
				t.Fatalf("%+v: decoded a row past 2^K", f)
			}
		}
	}
}

// BenchmarkZyxFrame measures the encode and the decode of a frame of
// ZyX 16800.
func BenchmarkZyxFrame(b *testing.B) {
	f := Zyx16800
	bits := make([]byte, f.FrameBits())
	var q [ZyxFrame]int
	for b.Loop() {
		f.Encode(bits, &q)
		f.Decode(&q, bits)
	}
}
