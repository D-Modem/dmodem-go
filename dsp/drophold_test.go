// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "testing"

// runDrop gives d n samples of power p and returns how many it held.
func runDrop(d *DropHold, p float32, n int) int {
	held := 0
	for range n {
		if d.Run(p, 8000, true) {
			held++
		}
	}
	return held
}

// TestDropHold checks the rules of the hold of V.22bis at 8000 Hz: a drop of 20 ms
// holds through it and 30 ms after; a step down holds 60 ms, then is
// the new level; out of data nothing holds.
func TestDropHold(t *testing.T) {
	var d DropHold
	if n := runDrop(&d, 1e6, 8000); n != 0 {
		t.Fatalf("held %d samples of a steady signal", n)
	}
	// (the 2 ms power falls 10 dB in some 37 samples)
	if n := runDrop(&d, 0, 160); n < 120 {
		t.Errorf("held %d of a 20 ms drop's 160 samples", n)
	}
	if n := runDrop(&d, 1e6, 800); n < 230 || n > 250 {
		t.Errorf("held %d samples after the drop, want 240", n)
	}
	// a 26 dB step down: held 60 ms, then the new level
	if n := runDrop(&d, 2.5e3, 8000); n < 470 || n > 490 {
		t.Errorf("held %d samples of a step down, want 480", n)
	}
	if d.Run(0, 8000, false) || d.ref != 0 {
		t.Error("held out of data")
	}
}

// TestLevelDropHold checks the hold of the QAM receivers at 8000 Hz on
// a sine at 1800 Hz: the level comes before data; a 20 ms drop holds
// through it and 30 ms after; a burst 12 dB up is no new level,
// so its end is no drop; a step down holds 60 ms, then is the new level.
func TestLevelDropHold(t *testing.T) {
	var d LevelDropHold
	ph := 0
	run := func(amp float32, n int, data bool) int {
		held := 0
		for range n {
			x := amp * float32(Sinf(2*3.14159265*1800*float32(ph)/8000))
			ph++
			if d.Run(x, 8000, data) {
				held++
			}
		}
		return held
	}
	run(1000, 800, false)
	if n := run(1000, 8000, true); n != 0 {
		t.Fatalf("held %d samples of a steady signal", n)
	}
	if n := run(0, 160, true); n < 120 {
		t.Errorf("held %d of a 20 ms drop's 160 samples", n)
	}
	if n := run(1000, 800, true); n < 230 || n > 250 {
		t.Errorf("held %d samples after the drop, want 240", n)
	}
	if n := run(4000, 2000, true) + run(1000, 800, true); n != 0 {
		t.Errorf("held %d samples at the end of a burst", n)
	}
	if n := run(50, 8000, true); n < 470 || n > 490 {
		t.Errorf("held %d samples of a step down, want 480", n)
	}
}

// BenchmarkDropHold measures one second of samples at 8000 Hz.
func BenchmarkDropHold(b *testing.B) {
	var d DropHold
	for b.Loop() {
		for range 8000 {
			d.Run(1e6, 8000, true)
		}
	}
}
