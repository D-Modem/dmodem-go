// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// golden reads the fax lines of the vectors that scripts/golden.sh
// wrote from the C++ modem: a map from the name of each line to its
// values.
func golden(t *testing.T) map[string][]string {
	t.Helper()
	f, err := os.Open("../testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string][]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<22)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) > 0 && strings.HasPrefix(fields[0], "fax") {
			m[fields[0]] = fields[1:]
		}
	}
	return m
}

// lcg is the pseudo random generator of golden.cpp: rnd16 and noise.
type lcg uint32

// rnd16 returns the next 16 bits.
func (r *lcg) rnd16() uint32 {
	*r = *r*1103515245 + 12345
	return uint32(*r>>8) & 0xffff
}

// noise returns uniform noise of -0.5 to 0.5.
func (r *lcg) noise() float32 { return float32(r.rnd16())/65536 - 0.5 }

// TestGoldenFax compares the transmitters with the C++ ones, sample for
// sample, and the bits of the receivers on the same signal with noise.
func TestGoldenFax(t *testing.T) {
	g := golden(t)
	for _, c := range []struct {
		name  string
		mod   Mod
		short bool
	}{
		{"v27_4800", ModV27_4800, false}, {"v27_2400", ModV27_2400, false},
		{"v29_9600", ModV29_9600, false}, {"v29_4800", ModV29_4800, false},
		{"v17_14400", ModV17_14400, false}, {"v17_7200s", ModV17_7200, true},
		{"v21", ModV21, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			want, wantBits := g["fax_"+c.name], g["faxrx_"+c.name]
			if len(want) == 0 || len(wantBits) != 1 {
				t.Fatal("no golden vectors")
			}
			br, nr := lcg(11), lcg(5)
			left := 3000
			var got, sent []byte
			var tx Tx
			var rx Rx
			tx.Init(c.mod, c.short, 8000, func() int {
				if left--; left < 0 {
					return BitEnd
				}
				b := int(br.rnd16() & 1)
				sent = append(sent, byte('0'+b))
				return b
			})
			rx.Init(c.mod, c.short, 8000, func(b int) { got = append(got, byte('0'+b)) }, nil)
			for n := 0; !tx.Done; n++ {
				y := tx.Sample()
				if n < len(want) {
					w, err := strconv.ParseFloat(want[n], 64)
					if err != nil {
						t.Fatal(err)
					}
					if math.Abs(float64(y)-w) > 1e-3*math.Max(1, math.Abs(w)) {
						t.Fatalf("sample %d: %g, want %g", n, y, w)
					}
				}
				rx.Sample(0.5*y + 40*nr.noise())
			}
			for range 800 {
				rx.Sample(40 * nr.noise())
			}
			// The bits through the end of the data: after it, the end of
			// the signal gives junk, which the drop hold changes.
			w := wantBits[0]
			end := len(w)
			if c.mod != ModV21 {
				end = strings.Index(w, string(sent)) + len(sent)
			}
			if len(got) != len(w) || end < len(sent) || string(got[:end]) != w[:end] {
				n := 0
				for n < len(got) && n < len(w) && got[n] == w[n] {
					n++
				}
				t.Fatalf("received %d bits, want %d; they differ from bit %d (data end %d)", len(got), len(w), n, end)
			}
		})
	}
}
