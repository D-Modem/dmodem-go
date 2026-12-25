// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"
	"math/cmplx"
	"slices"
	"strings"
	"testing"
)

// TestParseQuirks checks the names and numbers of the quirks.
func TestParseQuirks(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want Quirks
		bad  string
	}{
		{"fritzbox", QuirkFritzBox, ""},
		{" 1 ", QuirkFritzBox, ""},
		{"", 0, ""},
		{"fritz,FRITZBOX,2,1x", QuirkFritzBox, "fritz,2,1x"},
		{"FritzBox+0x1", QuirkFritzBox, ""},
	} {
		got, bad := ParseQuirks(tc.s)
		if got != tc.want || strings.Join(bad, ",") != tc.bad {
			t.Errorf("%q: %d, bad %q; want %d, bad %q", tc.s, got, bad, tc.want, tc.bad)
		}
	}
}

// ansamFreq returns the frequency of the ANSam of a V.34 answerer with
// the quirks q: the median of the phase steps from one block of 10 ms
// to the next in the tone's first second (the reversals are not in
// it). It returns 0 if the tone is not there that long.
//
//   - q: the answerer's quirks.
func ansamFreq(t *testing.T, q Quirks) float64 {
	t.Helper()
	a := newEnd(t, V34, false)
	a.cfg.Quirks = q
	p, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	var x []int16
	out := make([]int16, 160)
	for range 50 * 6 {
		p.Process(a.in, out)
		x = append(x, out...)
	}
	const n = 80
	var last complex128
	var step []float64
	for at := 0; at+n <= len(x) && len(step) < 100; at += n {
		var z complex128
		var e float64
		for i := range n {
			v := float64(x[at+i])
			z += complex(v, 0) * cmplx.Rect(1, -2*math.Pi*2100*float64(i)/8000)
			e += v * v
		}
		// (a block with most of its power near 2100 Hz)
		if e/n < 100 || 2*real(z*cmplx.Conj(z)) < 0.7*n*e {
			z = 0
		}
		if z != 0 && last != 0 {
			step = append(step, cmplx.Phase(z/last))
		}
		last = z
	}
	if len(step) < 100 {
		return 0
	}
	slices.Sort(step)
	return 2100 + step[len(step)/2]/(2*math.Pi)*100
}

// TestAnsamFreq checks our ANSam's frequency: 2100 Hz by default,
// DSP_V8_ANSAM_HZ in V.25's 2085 Hz to 2115 Hz, 2090 Hz with the
// FRITZ!Box quirk, DSP_V8_ANSAM_HZ before the quirk, and no change for
// a value out of the range or not a number.
func TestAnsamFreq(t *testing.T) {
	for _, tc := range []struct {
		env string
		q   Quirks
		hz  float64
	}{
		{"", 0, 2100},
		{"2090", 0, 2090},
		{"", QuirkFritzBox, 2090},
		{"2088", QuirkFritzBox, 2088},
		{"0", 0, 2100},
		{"abc", 0, 2100},
		{"2000", 0, 2100},
		{"2000", QuirkFritzBox, 2090},
	} {
		t.Setenv("DSP_V8_ANSAM_HZ", tc.env)
		if got := ansamFreq(t, tc.q); math.Abs(got-tc.hz) > 0.5 {
			t.Errorf("DSP_V8_ANSAM_HZ=%q, quirks %d: ANSam at %.1f Hz, want %v", tc.env, tc.q, got, tc.hz)
		}
	}
}
