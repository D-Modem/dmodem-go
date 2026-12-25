// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

// TestLDPCCode checks the code of 11.10, as varc_test.cpp: three checks
// on each data column, no cycle of four in the matrix, codewords that
// meet every check (one wrong bit does not), and the decoder through
// noise at Eb/N0 3.7 dB (whole) and 1 dB (not read).
func TestLDPCCode(t *testing.T) {
	var inColumn [LDPCColumns]int
	for r := range LDPCRows {
		for _, sq := range LDPCRow(r) {
			inColumn[sq.Column]++
		}
	}
	for c := range LDPCColumns - LDPCRows {
		if inColumn[c] != 3 {
			t.Fatalf("column %d has %d checks", c, inColumn[c])
		}
	}
	turnOf := func(r, c int) int {
		for _, sq := range LDPCRow(r) {
			if int(sq.Column) == c {
				return int(sq.Turn)
			}
		}
		return -1
	}
	for c1 := range LDPCColumns {
		for c2 := c1 + 1; c2 < LDPCColumns; c2++ {
			for r1 := range LDPCRows {
				for r2 := r1 + 1; r2 < LDPCRows; r2++ {
					a, b, c, d := turnOf(r1, c1), turnOf(r1, c2), turnOf(r2, c1), turnOf(r2, c2)
					if a < 0 || b < 0 || c < 0 || d < 0 {
						continue
					}
					if ((a-c-b+d)%LDPCSide+LDPCSide)%LDPCSide == 0 {
						t.Fatalf("a cycle of four in columns %d and %d", c1, c2)
					}
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(3, 3))
	rate := float64(LDPCData) / LDPCLength
	for k := range 6 {
		data := make([]byte, LDPCData)
		for i := range data {
			data[i] = byte(rng.Uint32() & 1)
		}
		word := LDPCEncode(data)
		if len(word) != LDPCLength || !bytes.Equal(word[:LDPCData], data) || !LDPCHolds(word) {
			t.Fatalf("%d: the codeword", k)
		}
		wrong := append([]byte(nil), word...)
		wrong[rng.IntN(LDPCLength)] ^= 1
		if LDPCHolds(wrong) {
			t.Fatalf("%d: a wrong bit holds", k)
		}
		ebn0 := 3.7
		if k >= 4 {
			ebn0 = 1
		}
		sigma := math.Sqrt(1 / (2 * rate * math.Pow(10, ebn0/10)))
		sure := make([]float32, LDPCLength)
		for i := range sure {
			x := 1.0
			if word[i] != 0 {
				x = -1
			}
			x += sigma * rng.NormFloat64()
			sure[i] = float32(2 * x / (sigma * sigma))
		}
		got, read := LDPCDecode(sure)
		if k < 4 && (!read || !bytes.Equal(got, word)) {
			t.Fatalf("%d: not read at 3.7 dB", k)
		}
		if k >= 4 && read {
			t.Fatalf("%d: read at 1 dB", k)
		}
	}
}

// TestLDPCCells checks the grid of the code: each frame number of a
// small grid has its own rings and comes back from them; the points
// have a mean power of 1; a block comes back as it went, without noise,
// and through noise 2.6 dB above the limit of its bits from 104 bits a
// frame.
func TestLDPCCells(t *testing.T) {
	for _, f := range []int{36, 40, 43} {
		g := NewCellGrid(f)
		if g.ShellBits() > 16 {
			t.Fatalf("%d: %d shell bits", f, g.ShellBits())
		}
		seen := map[[CellsFrame]int]bool{}
		for n := uint64(0); n < 1<<g.ShellBits(); n++ {
			r := g.RingsFor(n)
			for _, x := range r {
				if x >= g.Rings() {
					t.Fatalf("%d: ring %d", f, x)
				}
			}
			if seen[r] || g.NumberOf(r) != n {
				t.Fatalf("%d: frame %d", f, n)
			}
			seen[r] = true
		}
	}
	rng := rand.New(rand.NewPCG(5, 5))
	for _, f := range []int{36, 64, 104, 123, 160, 181, 203} {
		g := NewCellGrid(f)
		octets := CellsBlockBits(f) / 8
		for k := range 2 {
			if k == 1 && f < 104 {
				continue
			}
			d := make([]byte, octets)
			for i := range d {
				d[i] = byte(rng.Uint32())
			}
			var r BitReader
			r.Init(d)
			z := g.Encode(&r)
			p := 0.0
			for _, v := range z {
				p += real(v)*real(v) + imag(v)*imag(v)
			}
			if len(z) != CellsBlock || math.Abs(10*math.Log10(p/CellsBlock)) > 0.3 {
				t.Fatalf("%d: %d symbols, power %.2f dB", f, len(z), 10*math.Log10(p/CellsBlock))
			}
			noise := 1e-12
			if k == 1 {
				noise = math.Pow(10, -(10*math.Log10(math.Pow(2, float64(f)/8)-1)+2.6)/10)
			}
			sigma := math.Sqrt(noise / 2)
			for i := range z {
				z[i] += complex(sigma*rng.NormFloat64(), sigma*rng.NormFloat64())
			}
			var w BitWriter
			if !g.Decode(z, noise, &w) || !bytes.Equal(w.Finish(octets), d) {
				t.Fatalf("%d bits a frame, noise %v: the block differs", f, k == 1)
			}
		}
	}
}

// BenchmarkLDPCDecode measures the decoder of the grid on a block of
// 104 bits a frame through noise near its limit.
func BenchmarkLDPCDecode(b *testing.B) {
	g := NewCellGrid(104)
	var r BitReader
	r.Init(stream(1, CellsBlockBits(104)/8))
	z := g.Encode(&r)
	rng := rand.New(rand.NewPCG(1, 1))
	noise := math.Pow(10, -(10*math.Log10(math.Pow(2, 13)-1)+3)/10)
	for i := range z {
		z[i] += complex(math.Sqrt(noise/2)*rng.NormFloat64(), math.Sqrt(noise/2)*rng.NormFloat64())
	}
	var w BitWriter
	for range b.N {
		g.Decode(z, noise, &w)
		w.Finish(0)
	}
}
