// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// testCpd returns a CPd with all its parts: a precoder and a prefilter,
// two constellations.
func testCpd() V92Cpd {
	c := V92Cpd{Drn: 12, Ack: 1, Trellis: 2, G: 0.000336, NCon: 2}
	for i := range c.M {
		c.M[i] = 30 + i%3
	}
	c.Len = [4]int{4, 32, 64, 4}
	for i := range 4 {
		for j := 0; j < c.Len[i]; j++ {
			c.Coef[i][j] = int16(1000*i - 37*j)
		}
	}
	c.Con = [6]int{0, 1, 0, 1, 0, 1}
	c.Lc = [6]int{60, 62}
	for i := range 2 {
		for j := 0; j < c.Lc[i]; j++ {
			c.Pts[i][j] = int32(16 * (2*j + 1 + i))
		}
	}
	return c
}

// TestV92Cpd checks that CPd parses back to what was built, that its
// length comes from its first bits, and that the frame finder finds it.
func TestV92Cpd(t *testing.T) {
	c := testCpd()
	b := c.Build(0)
	n := V92CpdLength(b)
	if n == 0 || n > len(b) {
		t.Fatalf("CPd length %d of %d bits", n, len(b))
	}
	var d V92Cpd
	if !d.Parse(b[:n]) {
		t.Fatal("CPd does not parse")
	}
	// (G goes through 4 G in Q0.16)
	if math.Abs(d.G-c.G) > 1.0/65536/4 {
		t.Errorf("G %g, want %g", d.G, c.G)
	}
	d.G = c.G
	if d != c {
		t.Errorf("CPd parsed\n%+v\nwant\n%+v", d, c)
	}
	// filled to frames of 46 bits
	if f := c.Build(46); len(f)%46 != 0 || len(f) < n {
		t.Errorf("filled CPd of %d bits", len(f))
	}
	b[n/2] ^= 1
	if d.Parse(b[:n]) {
		t.Error("a CPd with a bad CRC parses")
	}
}

// TestV92Frames checks the analogue modem's sequences through the frame
// finder: Ja with its rate mask, CPt, CPu, and the 51 bit SUVu and
// CPus.
func TestV92Frames(t *testing.T) {
	var dil V90DilDesc
	dil.N, dil.LSP, dil.LTP = 5, 12, 1
	for i := 0; i < dil.N; i++ {
		dil.Ucode[i] = byte(20 + 10*i)
	}
	var cp V90Cp
	cp.Drn, cp.NCon = 10, 1
	for i := 0; i < 128; i += 3 {
		cp.Mask[0][i] = 1
	}
	cases := []struct {
		name string
		kind int
		bits []byte
	}{
		{"Ja", SyncDil92, V92DilBuild(&dil, 0x5A5A5)},
		{"CPt", SyncCP92, V92CptBuild(&cp)},
		{"CPu", SyncCP92, V92CpuBuild(&cp, 0)},
		{"SUVu", SyncCP92, V92SuvuBuild(1, 0)},
		{"CPus", SyncCP92, V92CpusBuild(22, 1, 0)},
	}
	for _, tc := range cases {
		var f SyncFrames
		f.Init(tc.kind, SyncFrameMax)
		// the sync after ones
		got := SyncNone
		for _, x := range append([]byte{1, 1, 1, 1}, tc.bits...) {
			if r := f.Bit(int(x)); r != SyncNone {
				got = r
				break
			}
		}
		if got != SyncGood {
			t.Errorf("%s: result %d", tc.name, got)
			continue
		}
		fr := f.Frame()
		switch tc.name {
		case "Ja":
			var d V90DilDesc
			if d.Parse(fr) != nil || d.N != dil.N || d.Ucode != dil.Ucode {
				t.Errorf("Ja: DIL %+v", d)
			}
			if m := V92DilUpMask(fr); m != 0x5A5A5 {
				t.Errorf("Ja: rates %05x", m)
			}
		case "CPt", "CPu":
			var c V90Cp
			if V92CpParse(&c, fr) != nil || c.Drn != cp.Drn || c.Mask != cp.Mask {
				t.Errorf("%s: %+v", tc.name, c)
			}
			if want := tc.name == "CPu"; (c.CP == 1) != want {
				t.Errorf("%s: type %d", tc.name, c.CP)
			}
		default:
			if len(fr) != 51 || fr[33] != 1 {
				t.Errorf("%s: %d bits, ack %d", tc.name, len(fr), fr[33])
			}
		}
	}
}

// TestV92Info1a checks INFO1a's PCM upstream fields.
func TestV92Info1a(t *testing.T) {
	b := make([]byte, 0, 64)
	b = putBits(b, 0, 12)
	b = putBits(b, 2, 2)  // p2 too
	b = putBits(b, 1, 2)  // Ltot 256
	b = putBits(b, 3, 2)  // Lmax 320
	b = putBits(b, 5, 7)  // MD
	b = putBits(b, 79, 7) // UINFO
	var ia V92Info1a
	ia.Parse(b)
	if want := (V92Info1a{Sections: 2, Ltot: 256, Lmax: 320, MD: 5, UInfo: 79}); ia != want {
		t.Errorf("INFO1a %+v, want %+v", ia, want)
	}
}

// testV92Design returns a V92Up with the prefilter's design for a
// channel of a main tap and short tails, without noise, on mu-law.
func testV92Design() *V92Up {
	u := &V92Up{law: g711.ULaw}
	for i := range u.pfLev {
		u.pfLev[i] = V90UcodeLinear(g711.ULaw, i)
	}
	for i := 1; i < 128; i++ {
		for j := i; j > 0 && u.pfLev[j] < u.pfLev[j-1]; j-- {
			u.pfLev[j], u.pfLev[j-1] = u.pfLev[j-1], u.pfLev[j]
		}
	}
	u.ch[v92ChPre] = 3000
	u.ch[v92ChPre+1] = 900
	u.ch[v92ChPre+2] = -300
	u.ch[v92ChPre-1] = 150
	u.pfNoise = 5
	return u
}

// TestV92Prefilter checks the prefilter's design on a known channel: the
// response has its main tap at the delay and little elsewhere, and the
// fastest rate fits.
func TestV92Prefilter(t *testing.T) {
	u := testV92Design()
	resid, ok := u.pfFilter(1e-3, -1)
	if !ok || !u.pfQuant() {
		t.Fatal("no prefilter")
	}
	if resid > 1e-3 {
		t.Errorf("interference %g", resid)
	}
	if !u.pfRate(V92DrnMax) {
		t.Errorf("no rate %d", V92DrnMax)
	}
	var c V92Cpd
	if gap := u.pfCpd(&c, V92DrnMax); gap <= 0 || c.Lc[0] < 2*v92Modulus(V92DrnMax) {
		t.Errorf("CPd: gap %d, %d points", gap, c.Lc[0])
	}
}

// BenchmarkV92PfRate measures the search of a rate's points with the
// prefilter (simulations through the channel and G.711), which the
// design runs for each rate it tries.
func BenchmarkV92PfRate(b *testing.B) {
	u := testV92Design()
	if _, ok := u.pfFilter(1e-3, -1); !ok || !u.pfQuant() {
		b.Fatal("no prefilter")
	}
	for b.Loop() {
		u.pfRate(V92DrnMax)
	}
}

// BenchmarkV92Qslope measures the codec's slope, which the slip's fit
// takes once a data symbol.
func BenchmarkV92Qslope(b *testing.B) {
	u := testV92Design()
	x := 0.0
	for b.Loop() {
		x += u.pfQslope(float64(int(x)%20000 - 10000))
	}
}
