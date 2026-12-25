// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"math"
	"testing"
)

// etcTone returns n samples of a tone of f Hz at the amplitude a.
func etcTone(n int, f, a float64) []int16 {
	s := make([]int16, n)
	for i := range s {
		s[i] = int16(a * math.Sin(2*math.Pi*f*float64(i)/etcRate))
	}
	return s
}

// etcRMS returns the rms of s.
func etcRMS(s []int16) float64 {
	var e float64
	for _, v := range s {
		e += float64(v) * float64(v)
	}
	return math.Sqrt(e / float64(len(s)))
}

// TestETCFilter checks the sets of AT+EF: each has a gain of 1 at
// 1800 Hz, sets 1 to 6 take away more at 3400 Hz than at 1800 Hz, and
// set 0 is a delay of 5 samples.
func TestETCFilter(t *testing.T) {
	for set := range etcTaps {
		var f etcFilter
		f.start(set)
		s := etcTone(4000, 1800, 10000)
		in := etcRMS(s[1000:])
		f.process(s)
		if g := etcRMS(s[1000:]) / in; math.Abs(g-1) > 0.01 {
			t.Errorf("set %d: gain %.3f at 1800 Hz, want 1", set, g)
		}
		if set >= 1 && set <= 6 {
			if g := etcGain(set, 3400) / etcGain(set, 1800); g >= 1 {
				t.Errorf("set %d: gain %.3f at 3400 Hz against 1800 Hz", set, g)
			}
		}
	}
	var f etcFilter
	f.start(0)
	s := []int16{100, 200, 300, 400, 500, 600, 700, 800}
	f.process(s)
	if s[5] != 100 || s[7] != 300 || s[4] != 0 {
		t.Errorf("set 0 gave %v, want a delay of 5 samples", s)
	}
	// a set out of range is set 5
	var g etcFilter
	g.start(99)
	var h etcFilter
	h.start(EFDefault)
	if g.c != h.c {
		t.Error("set 99 is not set 5")
	}
}

// TestETCDetector checks the detector of an ETC caller: it finds the
// 1500 Hz tone in 100 ms or more, and not a tone of 1800 Hz, a weak
// tone or silence.
func TestETCDetector(t *testing.T) {
	for _, c := range []struct {
		f, a float64
		want bool
	}{{1500, 3000, true}, {1800, 3000, false}, {1500, 50, false}, {0, 0, false}} {
		var d etcDetector
		d.start()
		if got := d.process(etcTone(etcRate/2, c.f, c.a)); got != c.want {
			t.Errorf("%v Hz at %v: found %v, want %v", c.f, c.a, got, c.want)
		}
	}
	// the tone is found after two blocks of 50 ms
	var d etcDetector
	d.start()
	if d.process(etcTone(etcRate/20, 1500, 3000)) {
		t.Error("found in one block")
	}
	if !d.process(etcTone(etcRate/20, 1500, 3000)) {
		t.Error("not found in two blocks")
	}
}

// TestETCStart checks what S116 turns on for a call.
func TestETCStart(t *testing.T) {
	m := New(Config{})
	for _, c := range []struct {
		flags  int
		caller bool
		on, tx bool
		listen bool
		gain   float32
	}{
		{0, true, false, false, false, 1},
		{0xEE, true, true, true, false, 1},
		{0xB0, false, false, true, true, etcLandGain},
		{0xB0, true, false, true, false, etcLandGain},
		{0x11, false, true, false, false, etcLandGain},
	} {
		m.S.ETC, m.caller = c.flags, c.caller
		m.etcStart()
		if m.etcOn() != c.on || m.etc.tx != c.tx || (m.etc.listen > 0) != c.listen || m.etc.gain != c.gain {
			t.Errorf("S116=%#x caller %v: on %v tx %v listen %d gain %v", c.flags, c.caller, m.etcOn(), m.etc.tx, m.etc.listen, m.etc.gain)
		}
	}
	// the landline answerer hears the tone: ETC on
	m.S.ETC, m.caller = 0xB0, false
	m.etcStart()
	m.etcListen(etcTone(etcRate/5, 1500, 3000))
	if !m.etcOn() || m.etc.listen != 0 {
		t.Error("the tone of the caller did not turn ETC on")
	}
}

// BenchmarkETCFilter measures the transmit filter on blocks of 20 ms.
func BenchmarkETCFilter(b *testing.B) {
	var f etcFilter
	f.start(EFDefault)
	s := etcTone(160, 1800, 10000)
	for b.Loop() {
		f.process(s)
	}
}
