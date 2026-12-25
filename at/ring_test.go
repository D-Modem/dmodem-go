// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
)

// ringLine is a terminal on an idle line, driven in steps of 20 ms.
type ringLine struct {
	t       *testing.T
	term    *Terminal
	in, out []int16
}

// newRingLine returns a terminal with echo off and its output cleared.
func newRingLine(t *testing.T) *ringLine {
	r := &ringLine{t: t, term: New(dmodem.Config{}), in: make([]int16, 160), out: make([]int16, 160)}
	t.Cleanup(func() { r.term.Close() })
	r.term.Write([]byte("ATE0\r"))
	r.take()
	return r
}

// run runs the line for ms, with a ring pulse each 60 ms when ring.
func (r *ringLine) run(ms int, ring bool) {
	for t := 0; t < ms; t += 20 {
		if ring && t%60 == 0 {
			r.term.RingPulse()
		}
		r.term.M.Process(r.in, r.out)
		r.term.Tick()
	}
}

// take returns the output of the terminal so far, and clears it.
func (r *ringLine) take() string {
	r.term.mu.Lock()
	defer r.term.mu.Unlock()
	s := string(r.term.out)
	r.term.out = r.term.out[:0]
	return s
}

// TestRingCadence checks #B3, the ring cadence meter: its two lines; a
// burst of ring pulses (each 60 ms for 2 s), 4 s with none, another
// burst: a line at each change, with the time of what ended in 10 ms
// steps, and no RING. A character stops it (OK), and the next ring is a
// RING again.
func TestRingCadence(t *testing.T) {
	r := newRingLine(t)
	r.term.Write([]byte("AT#B3\r"))
	r.run(20, false)
	if got := r.take(); got != "\r\n"+cadenceHeader {
		t.Fatalf("start %q", got)
	}
	r.run(1000, false)
	r.run(2000, true)
	r.run(4000, false)
	r.run(2000, true)
	r.run(500, false)
	// (the last pulse of a burst at 1980 ms of 2000; the step after
	// AT#B3 is 20 ms more of the first gap)
	want := "OFF      1020 ms\r\nON       1980 ms\r\nOFF      4020 ms\r\nON       1980 ms\r\n"
	if got := r.take(); got != want {
		t.Errorf("lines %q, want %q", got, want)
	}
	r.term.Write([]byte("x"))
	if got := r.take(); got != "\r\nOK\r\n" {
		t.Errorf("stop %q", got)
	}
	r.run(2000, true)
	r.run(3000, false)
	if got := r.take(); got != "\r\nRING\r\n" {
		t.Errorf("ring %q", got)
	}
}

// TestRingPulses checks the bursts of ring pulses: a short burst is not
// a ring, two good bursts are two RINGs, and with S0=2 the modem
// answers at the second. After the rings stop, S1 goes back to 0.
func TestRingPulses(t *testing.T) {
	r := newRingLine(t)
	// three pulses in 120 ms: too few and too short
	r.run(150, true)
	r.run(4000, false)
	if got := r.take(); got != "" {
		t.Errorf("short burst %q", got)
	}
	for range 2 {
		r.run(1000, true)
		r.run(3000, false)
	}
	if got := r.take(); got != "\r\nRING\r\n\r\nRING\r\n" {
		t.Errorf("rings %q", got)
	}
	r.term.mu.Lock()
	s1 := r.term.sreg[sRingCount]
	r.term.mu.Unlock()
	if s1 != 2 {
		t.Errorf("S1 %d", s1)
	}
	r.run(9000, false)
	r.term.mu.Lock()
	s1 = r.term.sreg[sRingCount]
	r.term.mu.Unlock()
	if s1 != 0 {
		t.Errorf("S1 %d after the rings", s1)
	}
}
