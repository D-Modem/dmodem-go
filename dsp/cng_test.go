// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math"
	"testing"
)

// TestCngDetect gives the detector CNG (0.5 s on, 3 s off), a burst cut
// short (0.25 s), a tone too long (1 s), and the 2100 Hz answer tone
// alone: two bursts, one cut, nothing else.
func TestCngDetect(t *testing.T) {
	var c CngDetect
	c.Init(8000, 0)
	n := 0
	// tone sends ms of f Hz (0: silence).
	tone := func(f float64, ms int) {
		for range ms * 8 {
			x := 0.0
			if f != 0 {
				x = 3000 * math.Sin(2*math.Pi*f*float64(n)/8000)
			}
			c.Sample(float32(x))
			n++
		}
	}
	tone(1100, 500)
	tone(0, 3000)
	tone(1100, 500)
	tone(0, 1000)
	tone(1100, 250)
	tone(0, 1000)
	tone(1100, 1000)
	tone(0, 1000)
	tone(2100, 3000)
	tone(0, 1000)
	if c.Bursts != 2 || c.Cut != 1 {
		t.Errorf("bursts %d, cut %d: want 2 and 1", c.Bursts, c.Cut)
	}
}

// BenchmarkCngDetect measures a second of samples.
func BenchmarkCngDetect(b *testing.B) {
	var c CngDetect
	c.Init(8000, 0)
	for b.Loop() {
		for k := range 8000 {
			c.Sample(float32(k & 1023))
		}
	}
}
