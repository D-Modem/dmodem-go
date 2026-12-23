// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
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
		if len(fields) > 0 && (strings.HasPrefix(fields[0], "v34") || strings.HasPrefix(fields[0], "v9")) {
			m[fields[0]] = fields[1:]
		}
	}
	return m
}

// rnd16 is the pseudo random generator of golden.cpp: the next value of
// the LCG in *r, 16 bits of it.
func rnd16(r *uint32) uint32 {
	*r = *r*1103515245 + 12345
	return (*r >> 8) & 0xffff
}

// noise returns uniform noise of -0.5 to 0.5 from rnd16, as golden.cpp.
func noise(r *uint32) float32 { return float32(rnd16(r))/65536 - 0.5 }

// lcgSource returns a bit source of the LCG from seed, as v34_hget of
// golden.cpp.
func lcgSource(seed uint32) func([]byte) {
	return func(b []byte) {
		for i := range b {
			b[i] = byte(rnd16(&seed)>>7) & 1
		}
	}
}

// fmtG formats a float32 as printf's %.9g does.
func fmtG(f float32) string {
	s := strconv.FormatFloat(float64(f), 'g', 9, 64)
	if strings.Contains(s, "e") {
		return fmt.Sprintf("%.9g", float64(f))
	}
	return s
}

// expect checks that got is the golden line name, value for value.
func expect(t *testing.T, name string, got []string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", name, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s[%d]: %s, want %s", name, i, got[i], want[i])
		}
	}
}

// TestGoldenParams checks the parameters of every rate against the C++
// modem.
func TestGoldenParams(t *testing.T) {
	g := golden(t)
	var got []string
	add := func(v ...any) {
		for _, x := range v {
			got = append(got, fmt.Sprint(x))
		}
	}
	for baud := 0; baud < NBauds; baud++ {
		for n := 1; n <= 14; n++ {
			for ex := 0; ex < 2; ex++ {
				for aux := 0; aux < 2; aux++ {
					var p Params
					add(baud, n, ex, aux)
					if p.Init(baud, n, ex == 1, aux == 1) != nil {
						add(-1)
						continue
					}
					add(p.B, p.K, p.Q, p.M, p.R, p.J, p.P, fmtG(p.G))
				}
			}
		}
	}
	expect(t, "v34params", got, g["v34params"])

	got = nil
	for baud := 0; baud < NBauds; baud++ {
		for n := 6; n <= 12; n++ {
			var p Params
			add(baud, n)
			if p.VFCInit(baud, n, 8) != nil {
				add(-1)
				continue
			}
			add(p.B, p.K, p.Q, p.M, p.vfcK, p.vfcPat, fmtG(p.G))
		}
	}
	expect(t, "v34vfcparams", got, g["v34vfcparams"])
}

// TestGoldenShell checks the shell mapper against the C++ modem, and
// that the demapper undoes it.
func TestGoldenShell(t *testing.T) {
	g := golden(t)
	r := uint32(11)
	var got []string
	for _, c := range [][3]int{{0, 3, 0}, {4, 13, 1}, {5, 14, 1}, {3, 9, 0}} {
		var p Params
		if err := p.Init(c[0], c[1], c[2] == 1, false); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 40; i++ {
			hi := rnd16(&r)
			r0 := (hi<<16 | rnd16(&r)) & (1<<p.K - 1)
			m := p.ShellMap(r0)
			got = append(got, fmt.Sprint(c[0]), fmt.Sprint(c[1]), fmt.Sprint(c[2]), fmt.Sprint(r0))
			for _, v := range m {
				got = append(got, fmt.Sprint(v))
			}
			if back := p.ShellDemap(&m); back != r0 {
				t.Fatalf("demap of %v: %d, want %d", m, back, r0)
			}
		}
	}
	expect(t, "v34shell", got, g["v34shell"])

	got = nil
	for c := 0; c < 3; c++ {
		for s := 0; s < 64; s++ {
			for y := 0; y < 16; y++ {
				got = append(got, fmt.Sprint(trellis.next[c][s][y]))
			}
		}
	}
	expect(t, "v34trellis", got, g["v34trellis"])
}

// TestGoldenData checks the transmitter's symbols and the receiver's
// bits against the C++ modem, for V.34 and V.FC.
func TestGoldenData(t *testing.T) {
	g := golden(t)
	r := uint32(11)
	// (the shell test's random numbers come first in golden.cpp)
	for i := 0; i < 4*40*2; i++ {
		rnd16(&r)
	}
	h := [6]int{3000, -1200, -800, 400, 200, -100}
	cases := [][7]int{
		{5, 14, 0, 0, 16, 0, 0}, {5, 13, 1, 0, 32, 0, 0},
		{0, 1, 0, 0, 16, 0, 0}, {1, 4, 0, 0, 64, 0, 0},
		{2, 8, 1, 1, 16, 0, 0}, {3, 10, 0, 0, 64, 1, 0},
		{4, 12, 1, 0, 32, 1, 0}, {4, 11, 0, 0, 16, 0, 1},
	}
	for ci, c := range cases {
		var p Params
		if err := p.Init(c[0], c[1], c[2] == 1, c[3] == 1); err != nil {
			t.Fatal(err)
		}
		p.States = c[4]
		if c[5] != 0 {
			p.SetPrecoder(h)
		}
		if c[6] != 0 {
			p.SetNonlinear(0.3125)
		}
		var tx DataTx
		tx.Get = lcgSource(uint32(99 + ci))
		tx.Init(&p)
		var rx DataRx
		var bits strings.Builder
		rx.Put = func(b []byte) {
			for _, x := range b {
				bits.WriteByte('0' + x)
			}
		}
		pr := p
		pr.Theta, pr.NLGain = 0, 1
		rx.Init(&pr)
		var ts, rs uint32
		var hist [3]dsp.Cplx
		var syms []string
		for i := 0; i < 640; i++ {
			z := tx.Symbol(&ts, dsp.ScrGPC)
			if i < 160 {
				syms = append(syms, fmtG(z.Re), fmtG(z.Im))
			}
			// The channel: 1 + H(z) with precoding, and noise.
			y := z
			if c[5] != 0 {
				for k := 0; k < 3; k++ {
					hr, hi := float32(h[2*k])/16384, float32(h[2*k+1])/16384
					y.Re += hist[k].Re*hr - hist[k].Im*hi
					y.Im += hist[k].Re*hi + hist[k].Im*hr
				}
				hist[2], hist[1], hist[0] = hist[1], hist[0], z
			}
			y.Re += noise(&r) * 0.1 * p.G
			y.Im += noise(&r) * 0.1 * p.G
			if c[6] == 0 {
				rx.Symbol(y, &rs, dsp.ScrGPC)
			}
		}
		name := fmt.Sprintf("v34tx%d", ci)
		expect(t, name, syms, g[name])
		name = fmt.Sprintf("v34rx%d", ci)
		want := g[name][0]
		if want == "-" {
			want = ""
		}
		if bits.String() != want {
			t.Fatalf("%s: %s\nwant %s", name, bits.String(), want)
		}
	}

	// The non-linear encoder and its inverse.
	var nl []string
	for i := 0; i < 50; i++ {
		re := noise(&r) * 6
		z := dsp.Cplx{Re: re, Im: noise(&r) * 6}
		w := Nonlinear(z, 0.3125)
		x := NonlinearInv(w, 0.3125)
		nl = append(nl, fmtG(w.Re), fmtG(w.Im), fmtG(x.Re), fmtG(x.Im))
	}
	expect(t, "v34nl", nl, g["v34nl"])

	vfc := [][3]int{{4, 12, 32}, {2, 9, 8}, {0, 7, 8}, {5, 11, 32}, {1, 10, 8}}
	for ci, c := range vfc {
		var p Params
		if err := p.VFCInit(c[0], c[1], c[2]); err != nil {
			t.Fatal(err)
		}
		var tx DataTx
		tx.Get = lcgSource(uint32(7 + ci))
		tx.Init(&p)
		var rx DataRx
		var bits strings.Builder
		rx.Put = func(b []byte) {
			for _, x := range b {
				bits.WriteByte('0' + x)
			}
		}
		rx.Init(&p)
		var ts, rs uint32
		var syms []string
		for i := 0; i < 640; i++ {
			z := tx.Symbol(&ts, dsp.ScrGPA)
			if i < 160 {
				syms = append(syms, fmtG(z.Re), fmtG(z.Im))
			}
			z.Re += noise(&r) * 0.1 * p.G
			z.Im += noise(&r) * 0.1 * p.G
			rx.Symbol(z, &rs, dsp.ScrGPA)
		}
		name := fmt.Sprintf("v34vfctx%d", ci)
		expect(t, name, syms, g[name])
		name = fmt.Sprintf("v34vfcrx%d", ci)
		if bits.String() != g[name][0] {
			t.Fatalf("%s: %s\nwant %s", name, bits.String(), g[name][0])
		}
	}
}

// TestGoldenMP checks the MP frames against the C++ modem, and that
// Parse reads them back.
func TestGoldenMP(t *testing.T) {
	g := golden(t)
	h := [6]int{3000, -1200, -800, 400, 200, -100}
	for typ := 0; typ < 2; typ++ {
		m := MP{Type: typ, RateCA: 14, RateAC: 12, Trellis: 2, Nonlinear: 1,
			Expanded: 1, Ack: 1, RateMask: 0x2fff, Asym: 1}
		if typ == 1 {
			m.H = h
		}
		b := m.Build()
		var got []string
		for _, x := range b {
			got = append(got, fmt.Sprint(x))
		}
		expect(t, fmt.Sprintf("v34mp%d", typ), got, g[fmt.Sprintf("v34mp%d", typ)])
		var back MP
		if err := back.Parse(b); err != nil {
			t.Fatal(err)
		}
		if back != m {
			t.Fatalf("parse: %+v, want %+v", back, m)
		}
		b[60] ^= 1
		if back.Parse(b) != ErrCRC {
			t.Fatal("a bad CRC passed")
		}
	}
}
