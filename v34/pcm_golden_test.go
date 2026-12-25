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

	"github.com/D-Modem/dmodem-go/g711"
)

// pcmGolden reads the lines of testdata/pcm_golden.txt that
// tools/golden/pcm_golden.cpp wrote from the C++ modem, each as its
// fields.
func pcmGolden(t testing.TB) [][]string {
	f, err := os.Open("../testdata/pcm_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines [][]string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) > 0 {
			lines = append(lines, fields)
		}
	}
	return lines
}

// atoi returns the number in s, or fails the test.
func atoi(t testing.TB, s string) int {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// fnv adds the low octet, then the high octet, of v to the FNV-1a hash
// h, as pcm_golden.cpp.
func fnv(h uint32, v int) uint32 {
	h = (h ^ uint32(v&0xff)) * 16777619
	return (h ^ uint32((v>>8)&0xff)) * 16777619
}

// lawOf returns the law of the C++ number (0 mu-law, 1 A-law).
func lawOf(n int) g711.Law {
	if n != 0 {
		return g711.ALaw
	}
	return g711.ULaw
}

// TestGoldenK56Enc checks the K56flex encoder against the C++ encoder in
// each law, pad, rate and robbed-bit pattern, and that the decoder gives
// the bits back.
func TestGoldenK56Enc(t *testing.T) {
	n := 0
	for _, l := range pcmGolden(t) {
		if l[0] != "k56enc" {
			continue
		}
		n++
		law, pad, rate, rb := atoi(t, l[1]), atoi(t, l[2]), atoi(t, l[3]), atoi(t, l[4])
		line := K56Line{Rate: rate, Pad: pad, Law: lawOf(law), Robbed: byte(rb)}
		var e K56Enc
		var d K56Dec
		if !e.Init(line) || !d.Init(line) {
			t.Fatalf("%v: no codec", line)
		}
		seed := uint32(1000*law + 100*pad + (rate-32000)/2000 + rb)
		for f := range 24 {
			var bits, got [K56MaxBits]byte
			nb := e.FrameBits()
			for k := range nb {
				bits[k] = byte(rnd16(&seed)>>7) & 1
			}
			var code [8]byte
			e.Frame(bits[:], &code)
			for k := range 8 {
				if want := atoi(t, l[5+8*f+k]); int(code[k]) != want {
					t.Fatalf("%v frame %d code %d: %d, want %d", line, f, k, code[k], want)
				}
			}
			if m := d.Frame(&code, got[:]); m != nb || got != bits {
				t.Fatalf("%v frame %d: the decoder gives other bits", line, f)
			}
		}
		if d.Errors != 0 {
			t.Errorf("%v: %d decoding errors", line, d.Errors)
		}
	}
	if n == 0 {
		t.Fatal("no k56enc vectors")
	}
}

// TestGoldenK56Train checks the training of the K56flex digital modem
// against the C++ training, segment by segment.
func TestGoldenK56Train(t *testing.T) {
	cases := []struct {
		law, pad    int
		asISDN, no1 bool
		rn          bool
	}{{0, 0, false, false, false}, {1, 1, true, false, false}, {0, 2, false, true, true}}
	want := map[string][]string{}
	for _, l := range pcmGolden(t) {
		if l[0] == "k56train" {
			want[l[1]+" "+l[2]] = l[3:]
		}
	}
	for c, k := range cases {
		var tr K56Train
		tr.Init(lawOf(k.law))
		tr.AsISDN, tr.NoTrn1B, tr.Js = k.asISDN, k.no1, 0x89b0
		for i := range 11 {
			tr.MP[i], tr.MPP[i] = byte(0x11*i+3), byte(0x37*i+5)
		}
		for tr.Seg != K56Data {
			seg := tr.Seg
			if seg == K56R2 {
				tr.Pad, tr.Rn = k.pad, k.rn
			}
			h, n := uint32(2166136261), 0
			var first []string
			for tr.Seg == seg {
				code := tr.Next()
				h = fnv(h, int(code))
				if n < 48 {
					first = append(first, strconv.Itoa(int(code)))
				}
				n++
			}
			got := append([]string{strconv.Itoa(n), fmt.Sprint(h)}, first...)
			w := want[fmt.Sprintf("%d %d", c, seg)]
			if strings.Join(got, " ") != strings.Join(w, " ") {
				t.Fatalf("case %d segment %d:\n got %v\nwant %v", c, seg, got, w)
			}
		}
		if w := want[fmt.Sprintf("%d end", c)]; fmt.Sprint(tr.Total, tr.T1B) != strings.Join(w, " ") {
			t.Errorf("case %d: total and T1B %d %d, want %v", c, tr.Total, tr.T1B, w)
		}
	}
}

// v91GoldenData is the data of one V.91 modem in TestGoldenV91: random
// bits out, the hash of the bits in.
type v91GoldenData struct {
	seed uint32
	hin  uint32
	nin  int
}

func (d *v91GoldenData) get(b []byte) {
	for i := range b {
		b[i] = byte(rnd16(&d.seed)>>7) & 1
	}
}

func (d *v91GoldenData) put(b []byte) {
	for _, x := range b {
		d.hin = fnv(d.hin, int(x))
	}
	d.nin += len(b)
}

// TestGoldenV91 runs the call of pcm_golden.cpp between two V.91 modems,
// in each law: the symbols that each sends, their events and the bits
// that they receive must be those of the C++ modems.
func TestGoldenV91(t *testing.T) {
	var want []string
	for _, l := range pcmGolden(t) {
		if strings.HasPrefix(l[0], "v91") {
			want = append(want, strings.Join(l, " "))
		}
	}
	var got []string
	for law := range 2 {
		var m [2]V91
		var d [2]v91GoldenData
		var line [2][41]int16
		for i := range 2 {
			d[i] = v91GoldenData{seed: uint32(11 + i + 10*law), hin: 2166136261}
			m[i].GetBits, m[i].PutBits = d[i].get, d[i].put
			m[i].Init(lawOf(law), i == 0, 0, law != 0, false, V91Opts{})
		}
		h := [2]uint32{2166136261, 2166136261}
		for n := range 8000 {
			var y [2]int16
			for i := range 2 {
				var ev int
				y[i], ev = m[i].Sample(line[1-i][0])
				h[i] = fnv(h[i], int(y[i]))
				if ev != V91None {
					got = append(got, fmt.Sprintf("v91ev %d %d %d %d", law, i, n, ev))
				}
			}
			for i := range 2 {
				copy(line[i][:], line[i][1:])
				line[i][40] = y[i]
			}
			if n%500 == 499 {
				got = append(got, fmt.Sprintf("v91tx %d %d %d %d", law, n, h[0], h[1]))
			}
		}
		for i := range 2 {
			got = append(got, fmt.Sprintf("v91rx %d %d %d %d %d %d", law, i, d[i].nin, d[i].hin, m[i].OurDrn, m[i].CpRx.Drn))
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}
