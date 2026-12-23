// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// ints formats values as the golden lines have them.
func ints[T byte | int16 | int](v []T) []string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprint(x)
	}
	return s
}

// v90TestDil is the DIL descriptor of the golden vectors.
func v90TestDil() V90DilDesc {
	d := V90DilDesc{N: 5, LSP: 12, LTP: 20}
	for i := range 20 {
		if i%3 != 0 {
			d.SP[i] = 1
		}
		if i%4 != 1 {
			d.TP[i] = 1
		}
	}
	for i := range 8 {
		d.H[i] = i % 3
		d.Ref[i] = 10 + 13*i
	}
	copy(d.Ucode[:], []byte{5, 40, 77, 100, 127})
	return d
}

// v90TestCp is the CP of the golden vectors: two constellations, sr and
// ld given.
func v90TestCp(sr, ld int) V90Cp {
	c := V90Cp{CP: 1, Drn: 11, SR: sr, LD: ld, RateMask: 0x1234, A1: 40, A2: -20, B1: 50, B2: -30, NCon: 2}
	for i := range 6 {
		c.Con[i] = i % 2
	}
	for u := range 128 {
		if u >= 21 && u%3 == 0 {
			c.Mask[0][u] = 1
		}
		if u >= 10 && u%2 == 0 {
			c.Mask[1][u] = 1
		}
	}
	return c
}

// TestGoldenV90Frames checks the codeword values, the DIL descriptor,
// CP and MP against the C++ modem, and that Parse reads back what Build
// wrote.
func TestGoldenV90Frames(t *testing.T) {
	g := golden(t)
	for law := range 2 {
		var lin []int16
		for u := range 128 {
			lin = append(lin, V90UcodeLinear(g711.Law(law+1), u))
		}
		name := fmt.Sprintf("v90lin%d", law)
		expect(t, name, ints(lin), g[name])
	}

	d := v90TestDil()
	b := d.Build()
	expect(t, "v90dil", ints(b), g["v90dil"])
	expect(t, "v90dillen", []string{fmt.Sprint(V90DilLength(b))}, g["v90dillen"])
	var back V90DilDesc
	clear(d.SP[d.LSP:]) // the bits past SP's length are not sent
	if err := back.Parse(b[:V90DilLength(b)]); err != nil || back != d {
		t.Fatalf("DIL parse: %v %+v", err, back)
	}

	c := v90TestCp(3, 1)
	b = c.Build()
	expect(t, "v90cp", ints(b), g["v90cp"])
	n := V90CpLength(b)
	expect(t, "v90cplen", []string{fmt.Sprint(n)}, g["v90cplen"])
	var cb V90Cp
	if err := cb.Parse(b[:n]); err != nil || cb != c {
		t.Fatalf("CP parse: %v %+v", err, cb)
	}
	b[100] ^= 1
	if cb.Parse(b[:n]) != ErrCRC {
		t.Fatal("a bad CRC passed")
	}

	h := [6]int{3000, -1200, -800, 400, 200, -100}
	for i := range h {
		h[i] &= 0xFFFF
	}
	expect(t, "v90mp1", ints(V90MPBuild(12, 2, 1, 1, 0x1fff, &h)), g["v90mp1"])
	expect(t, "v90mp0", ints(V90MPBuild(12, 0, 0, 0, 0x0fff, nil)), g["v90mp0"])
}

// lcgBits fills b with bits of the LCG of golden.cpp.
func lcgBits(seed *uint32, b []byte) {
	for i := range b {
		b[i] = byte(rnd16(seed)>>7) & 1
	}
}

// TestGoldenV90Enc checks the data mode encoder against the C++ modem:
// no shaping, and shaping frames of 6, 3 and 2 symbols with a
// look-ahead of 0 to 3.
func TestGoldenV90Enc(t *testing.T) {
	g := golden(t)
	var lin [128]int16
	for u := range lin {
		lin[u] = V90UcodeLinear(g711.ULaw, u)
	}
	for _, sh := range [][2]int{{0, 0}, {1, 0}, {2, 2}, {3, 1}, {3, 3}} {
		c := v90TestCp(sh[0], sh[1])
		var e V90Encoder
		D := 6 - sh[0] + 31
		got := []string{"-1"}
		if e.Init(&c, D, &lin) {
			got[0] = "0"
		}
		seed := uint32(77)
		var bits [48]byte
		var out [6]int16
		for f := range 200 {
			lcgBits(&seed, bits[:D])
			e.Push(bits[:], f == 120)
			for e.Pop(&out) {
				got = append(got, ints(out[:])...)
			}
		}
		name := fmt.Sprintf("v90enc%d%d", sh[0], sh[1])
		expect(t, name, got, g[name])
	}
}

// TestGoldenV90Tx checks the transmitter against the C++ modem: Sd,
// TRN1d, Jd, Jd', the DIL, Ri, Ri-bar and the encoder, in A-law; and
// the QTS, QTS-bar and ANSpcm of V.92 in mu-law.
func TestGoldenV90Tx(t *testing.T) {
	g := golden(t)
	var tx V90Tx
	tx.Init(g711.ALaw, 60)
	tx.Dil = v90TestDil()
	tx.Trn1dLen = 600
	tx.Segment(V90Sd)
	c := v90TestCp(2, 2)
	tx.Enc.Init(&c, 6-2+31, &tx.Lin)
	seed := uint32(99)
	tx.GetFrame = func(t *V90Tx, bits []byte) bool {
		lcgBits(&seed, bits)
		return false
	}
	var got []string
	ri := false
	for k := range 9000 {
		if k == 1500 {
			tx.EndJd()
		}
		if tx.Seg == V90Dil && tx.DilRounds >= 2 {
			tx.EndDil()
		}
		if !ri && tx.Next {
			ri = true
			tx.Segment(V90Ri)
		}
		if ri && tx.Seg == V90Ri && tx.N >= 100 {
			tx.EndRi()
		}
		got = append(got, fmt.Sprint(tx.Sample()))
	}
	expect(t, "v90tx", got, g["v90tx"])
	expect(t, "v90jd", ints(tx.JdBits()), g["v90jd"])

	var q V90Tx
	q.Init(g711.ULaw, 60)
	q.UQTS = V92UQTS(5)
	q.ANSpcmInit(1)
	q.Segment(V90QTS)
	got = got[:0]
	for range 4000 {
		got = append(got, fmt.Sprint(q.Sample()))
	}
	expect(t, "v92qts", got, g["v92qts"])
}

// BenchmarkV90Enc measures one second of the data mode encoder (8000
// symbols) with shaping frames of 2 symbols and a look-ahead of 3, the
// most work.
func BenchmarkV90Enc(b *testing.B) {
	var lin [128]int16
	for u := range lin {
		lin[u] = V90UcodeLinear(g711.ULaw, u)
	}
	c := v90TestCp(3, 3)
	var e V90Encoder
	e.Init(&c, 34, &lin)
	var bits [48]byte
	var out [6]int16
	seed := uint32(1)
	lcgBits(&seed, bits[:])
	b.ReportAllocs()
	for b.Loop() {
		for range 8000 / 6 {
			e.Push(bits[:], false)
			for e.Pop(&out) {
			}
		}
	}
}
