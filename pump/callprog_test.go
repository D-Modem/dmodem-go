// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// cpLine runs call progress against a line that plays the far end.
type cpLine struct {
	p      Pump
	rt     Runtime
	n      int                 // samples so far
	far    func(n int) float32 // the far end's sample n
	sent   []int16             // what call progress sent
	number string
}

// newCPLine makes call progress with the settings set.
func newCPLine(t *testing.T, set DialSettings, far func(n int) float32) *cpLine {
	l := &cpLine{far: far}
	if set.Number == nil {
		set.Number = func() string { return l.number }
	}
	if set.Next == 0 {
		set.Next = V22bis
	}
	p, err := New(Config{ID: CallProg, Caller: true, Timeout: 10, Dial: &set, Runtime: &l.rt})
	if err != nil {
		t.Fatal(err)
	}
	l.p = p
	return l
}

// run runs blocks of 20 ms until the pump gives a status other than OK
// or the seconds pass. It returns the status.
func (l *cpLine) run(sec int) Status {
	in, out := make([]int16, 160), make([]int16, 160)
	for range sec * 50 {
		for i := range in {
			in[i] = dsp.Clip16(l.far(l.n + i))
		}
		st := l.p.Process(in, out)
		l.n += len(in)
		l.sent = append(l.sent, out...)
		if st != OK {
			return st
		}
	}
	return OK
}

// tone returns a sample of f Hz at -10 dBm0 or so.
func tone(f float64, n int) float32 { return float32(3000 * math.Sin(2*math.Pi*f*float64(n)/8000)) }

// cadence returns tone f in a cadence of on and off ms (from 0).
func cadence(f float64, on, off int) func(int) float32 {
	return func(n int) float32 {
		if n%((on+off)*8) < on*8 {
			return tone(f, n)
		}
		return 0
	}
}

// TestCallProgAnswer hands over on 2100 Hz and on 2225 Hz with the tone
// in the runtime, and gives NoAnswer after S7 of silence.
func TestCallProgAnswer(t *testing.T) {
	for _, tc := range []struct {
		f    float64
		want int
	}{{2100, AnsTone2100}, {2225, AnsTone2225}} {
		l := newCPLine(t, DialSettings{XCode: 4}, func(n int) float32 {
			if n < 8000 {
				return 0
			}
			return tone(tc.f, n)
		})
		if st := l.run(5); st != ChangeDP || l.rt.Requested != V22bis || l.rt.AnswerTone != tc.want {
			t.Errorf("%v Hz: %v to %v, tone %d", tc.f, st, l.rt.Requested, l.rt.AnswerTone)
		}
		if l.n > 8000*16/10 {
			t.Errorf("%v Hz: the hand-over at %d ms", tc.f, l.n/8)
		}
	}
	l := newCPLine(t, DialSettings{}, func(int) float32 { return 0 })
	if st := l.run(12); st != NoAnswer || l.n < 10*8000 {
		t.Errorf("silence: %v at %d ms", st, l.n/8)
	}
}

// TestCallProgBusy gives Busy on a busy tone (480 + 620 Hz, 0.5 s on,
// 0.5 s off) with X4, and NoAnswer on it with X1. A ringing tone (2 s
// on, 4 s off) is no busy tone.
func TestCallProgBusy(t *testing.T) {
	busy := func(n int) float32 {
		if n%8000 < 4000 {
			return 0.5 * (tone(480, n) + tone(620, n))
		}
		return 0
	}
	if st := newCPLine(t, DialSettings{XCode: 4}, busy).run(8); st != Busy {
		t.Errorf("X4: %v", st)
	}
	if st := newCPLine(t, DialSettings{XCode: 1}, busy).run(12); st != NoAnswer {
		t.Errorf("X1: %v", st)
	}
	if st := newCPLine(t, DialSettings{XCode: 4}, cadence(440, 2000, 4000)).run(12); st != NoAnswer {
		t.Errorf("ringing: %v", st)
	}
}

// TestCallProgSIT gives SIT on the special information tone.
func TestCallProgSIT(t *testing.T) {
	sit := func(n int) float32 {
		switch ms := n / 8 % 4000; {
		case ms < 330:
			return tone(950, n)
		case ms < 660:
			return tone(1400, n)
		case ms < 990:
			return tone(1800, n)
		}
		return 0
	}
	if st := newCPLine(t, DialSettings{XCode: 4}, sit).run(5); st != SIT {
		t.Errorf("%v", st)
	}
}

// TestCallProgDial dials in DTMF on an analogue line after the dial
// tone (X4), and gives NoDialtone without one. The digits sent are
// decoded again.
func TestCallProgDial(t *testing.T) {
	dialTone := func(n int) float32 { return 0.5 * (tone(350, n) + tone(440, n)) }
	l := newCPLine(t, DialSettings{Analog: true, XCode: 4, DTMFMs: 70}, dialTone)
	l.number = "5551#0"
	l.far = func(n int) float32 {
		if n < 3*8000 {
			return dialTone(n)
		}
		return 0
	}
	if st := l.run(5); st != OK {
		t.Fatalf("%v", st)
	}
	var d dsp.DtmfDetect
	d.Init(8000, 128)
	got := ""
	for _, x := range l.sent {
		if d.Sample(float32(x)) == dsp.DtmfOn {
			got += string(d.Key)
		}
	}
	if got != l.number {
		t.Errorf("dialled %q, want %q", got, l.number)
	}
	l = newCPLine(t, DialSettings{Analog: true, XCode: 4}, func(int) float32 { return 0 })
	l.number = "1"
	if st := l.run(6); st != NoDialtone {
		t.Errorf("no dial tone: %v", st)
	}
}

// TestCallProgHold holds the line at the ';' of a network-dialled
// number (Dialed at once, silence), then waits for the answer when the
// dial string grows.
func TestCallProgHold(t *testing.T) {
	l := newCPLine(t, DialSettings{XCode: 4}, func(int) float32 { return 0 })
	l.number = "5551234;"
	if st := l.run(1); st != Dialed {
		t.Fatalf("%v", st)
	}
	if st := l.run(12); st != OK {
		t.Fatalf("held: %v", st)
	}
	l.number += "9"
	l.far = func(n int) float32 { return tone(2100, n) }
	if st := l.run(2); st != ChangeDP {
		t.Errorf("after more digits: %v", st)
	}
}

// TestBusyPart checks the parts of a busy tone: the default bounds, the
// country's bounds, and the cadences of a country's tones.
func TestBusyPart(t *testing.T) {
	p := &callProgPump{}
	for ms, want := range map[int]bool{190: false, 200: true, 800: true, 810: false} {
		if p.busyPart(true, ms) != want {
			t.Errorf("default %d ms: %v", ms, !want)
		}
	}
	p.set.BusyBounds = [4]int{350, 390, 350, 390}
	for ms, want := range map[int]bool{320: false, 330: true, 410: true, 420: false} {
		if p.busyPart(false, ms) != want {
			t.Errorf("bounds %d ms: %v", ms, !want)
		}
	}
	// UK: 0.375 s on and off; congestion 0.4 on, 0.35 off, 0.225 on, 0.525 off
	p.set.BusyTones = [][]float32{{0.375, 0.375}, {0.4, 0.35, 0.225, 0.525}}
	for _, c := range []struct {
		on   bool
		ms   int
		want bool
	}{{true, 300, true}, {true, 480, true}, {true, 150, true}, {true, 600, false}, {false, 600, true}, {false, 150, false}} {
		if p.busyPart(c.on, c.ms) != c.want {
			t.Errorf("tones on %v %d ms: %v", c.on, c.ms, !c.want)
		}
	}
}
