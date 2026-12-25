// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// The tests of CallToneDetect are those of dsp/test/call_tone_test.cpp
// of the C++ modem.

// callTone is a tone: its frequencies in Hz, its cadence of on and off
// ms in turn (nil: steady), and the depth of its modulation at 16 Hz
// (Japan's).
type callTone struct {
	f       []float64
	cadence []int
	am      float64
}

// heard is what the detector made of a tone: its rings, the ms at which
// each came on and each ended (counted back from the quiet), and its
// busy cadences.
type heard struct {
	rings, busy int
	on, off     []int
}

// mulaw returns x through mu-law, as the C++ test does: truncated to an
// integer first.
func mulaw(x float64) float32 {
	return float32(g711.DecodeOctet(g711.ULaw, g711.EncodeOctet(g711.ULaw, int16(int(x)))))
}

// listen runs ms of tone t through a detector.
//
//   - rate: the sample rate.
//   - dbm0: the level of each frequency (0 dBm0 is 3.14 dB under a
//     full scale sine in mu-law).
//   - law: the samples go through mu-law.
func listen(t callTone, ms, rate int, dbm0 float64, law bool) heard {
	var d CallToneDetect
	var h heard
	a := 32767 * math.Pow(10, (dbm0-3.14)/20)
	period := 0
	for _, c := range t.cadence {
		period += c
	}
	was := false
	d.Init(rate)
	for i := range ms * rate / 1000 {
		at := i * 1000 / rate
		on := true
		if period > 0 {
			p := at % period
			for k, c := range t.cadence {
				if p < c {
					on = k%2 == 0
					break
				}
				p -= c
			}
		}
		x := 0.0
		if on {
			for _, f := range t.f {
				x += a * math.Sin(2*math.Pi*f*float64(i)/float64(rate))
			}
		}
		if t.am != 0 {
			x *= 1 + t.am*math.Sin(2*math.Pi*16*float64(i)/float64(rate))
		}
		y := float32(x)
		if law {
			y = mulaw(x)
		}
		d.Sample(y)
		if d.Ringing && !was {
			h.on = append(h.on, at)
		}
		if !d.Ringing && was {
			h.off = append(h.off, at-d.QuietMs())
		}
		was = d.Ringing
	}
	h.rings, h.busy = d.Rings, d.Busy
	return h
}

// within tells whether a and b are within tol.
func within(a, b, tol int) bool { return a-b <= tol && b-a <= tol }

// TestCallToneRinging checks the ringing tones of E.180: one ring a
// cadence, each heard from 0.6 s of it (the two bursts of 0.4 s of the
// UK are one ring, heard 0.3 s into the second), its end within a
// block of the end of the tone, and no busy cadence.
func TestCallToneRinging(t *testing.T) {
	cases := []struct {
		name string
		t    callTone
	}{
		{"North America", callTone{[]float64{440, 480}, []int{2000, 4000}, 0}},
		{"UK", callTone{[]float64{400, 450}, []int{400, 200, 400, 2000}, 0}},
		{"Europe", callTone{[]float64{425}, []int{1000, 4000}, 0}},
		{"France", callTone{[]float64{440}, []int{1500, 3500}, 0}},
		{"Japan", callTone{[]float64{400}, []int{1000, 2000}, 0.8}},
		{"Australia", callTone{[]float64{400, 425}, []int{400, 200, 400, 2000}, 0}},
	}
	for _, c := range cases {
		period, first := 0, 0
		for k, x := range c.t.cadence {
			period += x
			if k+1 < len(c.t.cadence) {
				first += x
			}
		}
		heardAt := 600
		if c.t.cadence[0] < 600 {
			heardAt = c.t.cadence[0] + c.t.cadence[1] + 300
		}
		h := listen(c.t, 3*period+500, 8000, -19, true)
		if h.rings != 3 || h.busy != 0 || len(h.off) != 3 {
			t.Errorf("%s: rings %d, busy %d, ends %d", c.name, h.rings, h.busy, len(h.off))
			continue
		}
		for k := range 3 {
			if !within(h.on[k], k*period+heardAt, 60) || !within(h.off[k], k*period+first, 30) {
				t.Errorf("%s ring %d: on %d, off %d", c.name, k, h.on[k], h.off[k])
			}
		}
	}
}

// TestCallToneRates checks each rate without G.711, and the levels from
// -10 to -40 dBm0, and none under -50 dBFS.
func TestCallToneRates(t *testing.T) {
	na := callTone{[]float64{440, 480}, []int{2000, 4000}, 0}
	for _, rate := range []int{8000, 9600, 16000} {
		if n := listen(na, 7000, rate, -19, false).rings; n != 2 {
			t.Errorf("rate %d: %d rings", rate, n)
		}
	}
	for _, db := range []float64{-10, -25, -40} {
		if n := listen(na, 7000, 8000, db, true).rings; n != 2 {
			t.Errorf("%v dBm0: %d rings", db, n)
		}
	}
	if n := listen(na, 7000, 8000, -52, true).rings; n != 0 {
		t.Errorf("-52 dBm0: %d rings", n)
	}
}

// TestCallToneBusy checks the busy and congestion tones: a cadence each
// four rounds, and no ring.
func TestCallToneBusy(t *testing.T) {
	cases := []struct {
		name string
		t    callTone
	}{
		{"North America busy", callTone{[]float64{480, 620}, []int{500, 500}, 0}},
		{"North America reorder", callTone{[]float64{480, 620}, []int{250, 250}, 0}},
		{"Europe busy", callTone{[]float64{425}, []int{500, 500}, 0}},
		{"UK busy", callTone{[]float64{400}, []int{375, 375}, 0}},
		{"Japan busy", callTone{[]float64{400}, []int{500, 500}, 0}},
	}
	for _, c := range cases {
		h := listen(c.t, 4*(c.t.cadence[0]+c.t.cadence[1])+100, 8000, -19, true)
		if h.busy != 1 || h.rings != 0 {
			t.Errorf("%s: busy %d, rings %d", c.name, h.busy, h.rings)
		}
	}
	// Germany's congestion, 0.24 s on and off.
	if h := listen(callTone{[]float64{425}, []int{240, 240}, 0}, 2000, 8000, -19, true); h.busy != 1 {
		t.Errorf("Germany: busy %d", h.busy)
	}
	// A ringing tone is not a busy tone.
	if h := listen(callTone{[]float64{400, 450}, []int{400, 200, 400, 2000}, 0}, 30000, 8000, -19, true); h.busy != 0 {
		t.Errorf("UK ringing: busy %d", h.busy)
	}
}

// TestCallToneNone checks what is not a call progress tone: noise, a
// voice, a tone out of the band and a burst too short.
func TestCallToneNone(t *testing.T) {
	const rate = 8000
	var d CallToneDetect
	d.Init(rate)
	seed := uint32(11)
	for range 20 * rate {
		seed = seed*1103515245 + 12345
		d.Sample(float32(int(seed>>16&0x7fff)-16384) / 4)
	}
	if d.Rings != 0 || d.Busy != 0 {
		t.Errorf("noise: rings %d, busy %d", d.Rings, d.Busy)
	}
	// 20 s like speech: phrases of 1.5 s with pauses of 0.4 s, a pitch
	// from 100 to 250 Hz and back over 0.8 s, harmonics to 3.5 kHz.
	d.Init(rate)
	ph := 0.0
	for i := range 20 * rate {
		tm := float64(i) / rate
		pitch := 175 + 75*math.Sin(2*math.Pi*tm/0.8)
		ph += 2 * math.Pi * pitch / rate
		x := 0.0
		if math.Mod(tm, 1.9) < 1.5 {
			for k := 1; float64(k)*pitch < 3500; k++ {
				x += 4000.0 / float64(k) * math.Sin(float64(k)*ph)
			}
		}
		d.Sample(float32(x))
	}
	if d.Rings != 0 || d.Busy != 0 || d.Answer[0]+d.Answer[1] != 0 {
		t.Errorf("speech: rings %d, busy %d, answer %v", d.Rings, d.Busy, d.Answer)
	}
	if n := listen(callTone{[]float64{1000}, nil, 0}, 5000, 8000, -19, true).rings; n != 0 {
		t.Errorf("1000 Hz: %d rings", n)
	}
	if n := listen(callTone{[]float64{440, 480}, []int{500, 4000}, 0}, 9000, 8000, -19, true).rings; n != 0 {
		t.Errorf("short bursts: %d rings", n)
	}
}

// TestCallToneAnswer checks the answer tones: ANS, ANS with phase
// reversals, ANSam and Bell's 2225 Hz, each once, 0.3 s in, through
// G.711. Not 1800 Hz, not a tone of 0.2 s.
func TestCallToneAnswer(t *testing.T) {
	cases := []struct {
		name         string
		f, am        float64
		reverse      bool
		ms           int
		a2100, a2225 int
	}{
		{"ANS", 2100, 0, false, 3300, 1, 0},
		{"/ANS", 2100, 0, true, 3300, 1, 0},
		{"ANSam", 2100, 0.2, true, 3300, 1, 0},
		{"Bell", 2225, 0, false, 2000, 0, 1},
		{"1800 Hz", 1800, 0, false, 2000, 0, 0},
		{"short", 2100, 0, false, 200, 0, 0},
	}
	a := 32767 * math.Pow(10, (-12-3.14)/20)
	for _, c := range cases {
		var d CallToneDetect
		d.Init(8000)
		onAt := -1
		for i := range 8 * (c.ms + 500) {
			tm, x := float64(i)/8000, 0.0
			if i < 8*c.ms {
				rev := 0.0
				if c.reverse {
					rev = math.Floor(tm / 0.45)
				}
				x = a * math.Sin(2*math.Pi*c.f*tm+math.Pi*rev) * (1 + c.am*math.Sin(2*math.Pi*15*tm))
			}
			d.Sample(mulaw(x))
			if onAt < 0 && d.Answer[0]+d.Answer[1] > 0 {
				onAt = i / 8
			}
		}
		if d.Answer != [2]int{c.a2100, c.a2225} || d.Rings != 0 || d.Busy != 0 {
			t.Errorf("%s: answer %v, rings %d, busy %d", c.name, d.Answer, d.Rings, d.Busy)
		}
		if c.a2100+c.a2225 > 0 && !within(onAt, 300, 30) {
			t.Errorf("%s: on at %d ms", c.name, onAt)
		}
	}
	var d CallToneDetect
	d.Init(8000)
	for i := range 8000 * 5 {
		x := float32(0)
		if (i/4000)%2 == 0 {
			x = float32(3000 * (math.Sin(2*math.Pi*480*float64(i)/8000) + math.Sin(2*math.Pi*620*float64(i)/8000)))
		}
		d.Sample(x)
	}
	if d.Busy != 1 || d.Answer[0]+d.Answer[1] != 0 {
		t.Errorf("busy: %d, answer %v", d.Busy, d.Answer)
	}
}

// TestCallToneQuiet checks that the ms since a ring keep counting, and
// that a burst too short for a ring does not start them again.
func TestCallToneQuiet(t *testing.T) {
	var d CallToneDetect
	d.Init(8000)
	tone := func(ms int, on bool) {
		for i := range ms * 8 {
			x := float32(0)
			if on {
				x = float32(3000 * math.Sin(2*math.Pi*425*float64(i)/8000))
			}
			d.Sample(x)
		}
	}
	tone(1000, true)
	if !d.Ringing {
		t.Fatal("no ring")
	}
	tone(2000, false)
	if d.Ringing || !within(d.QuietMs(), 2000, 20) {
		t.Fatalf("after 2 s: ringing %v, quiet %d", d.Ringing, d.QuietMs())
	}
	tone(200, true)
	tone(1000, false)
	if d.Rings != 1 || !within(d.QuietMs(), 3200, 20) {
		t.Fatalf("rings %d, quiet %d", d.Rings, d.QuietMs())
	}
}
