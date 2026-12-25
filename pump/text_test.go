// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math/rand"
	"testing"
)

// TestTextCodes sends each character of the 5-bit and DTMF codes
// through the code and back, and checks the signals of V.18.
func TestTextCodes(t *testing.T) {
	for _, ita2 := range []bool{false, true} {
		for c := byte(' '); c < 0x7F; c++ {
			code, sh := baudotCode(c, ita2)
			if code < 0 {
				continue
			}
			shift := max(sh, 0)
			got := baudotChar(code, &shift, ita2)
			want := baudotStandin(c)
			if c >= 'a' && c <= 'z' {
				want = c - 'a' + 'A'
			}
			if got != want && got != c {
				t.Errorf("ita2 %v: %q is code %d shift %d, back %q", ita2, c, code, sh, got)
			}
		}
	}
	for _, d := range dtmfCodes {
		if got := dtmfChar(dtmfSeq(d.c)); got != d.c {
			t.Errorf("DTMF %q: back %q", d.c, got)
		}
	}
	// CI: ten ones, the sync, the call function 0x41 with its start
	// and stop bits.
	ci := make([]byte, ciBits)
	for i := range ci {
		ci[i] = byte('0' + ciBit(i))
	}
	if got := string(ci); got != "111111111100000000010100000101" {
		t.Errorf("CI %s", got)
	}
	ones := 0
	for i := range xciBits {
		ones += xciBit(i)
	}
	if ones != xciBits-4*2 {
		t.Errorf("XCI has %d spaces, want 8", xciBits-ones)
	}
}

// BenchmarkTextDetect runs one second of noise through the detectors of
// the automoding answerer (no probes): the cost of a V.18 call before
// the remote's mode is found.
func BenchmarkTextDetect(b *testing.B) {
	set := DefaultTextSettings
	set.Probe = false
	in, out := make([]int16, 8000), make([]int16, 8000)
	r := rand.New(rand.NewSource(1))
	for i := range in {
		in[i] = int16(r.NormFloat64() * 300)
	}
	p, err := New(Config{ID: V18, Text: &set, Runtime: &Runtime{}})
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		p.Process(in, out)
	}
}
