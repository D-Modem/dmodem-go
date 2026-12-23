// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// vfcTestMaxN is the rate limit of the tests without error correction,
// in units of 2400 bit/s: 21600 bit/s. At 24000 bit/s and up, the
// equalized signal (about 30 dB above the noise) is near the limit of
// the code, and some bits are wrong. Two C++ modems lose bits there
// too. The tests against the C++ modem use LAPM at 26400 bit/s.
const vfcTestMaxN = 9

// TestVFC connects two Go pumps in V.FC through G.711, with and without
// noise, and sends data both ways.
func TestVFC(t *testing.T) {
	for _, noise := range []float64{0, 30, 100} {
		t.Run(fmt.Sprintf("noise%v", noise), func(t *testing.T) {
			l := &line{rng: rand.New(rand.NewPCG(1, 2)), noise: noise, oct: make([]byte, 160)}
			runCallSetup(t, VFC, l, 21600, func(c, a *end) {
				c.p.(*vfcPump).maxN = vfcTestMaxN
				a.p.(*vfcPump).maxN = vfcTestMaxN
			})
		})
	}
}

// TestVFCChoice connects two Go pumps in V.FC where one side has fewer
// symbol rates, data rates or trellis states: both must choose the
// highest that the two have.
func TestVFCChoice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		bauds  int // the answerer's symbol rates (capability bits)
		maxN   int // the caller's rate limit, in 2400 bit/s
		states int // the trellis states of both
		rate   int
		baud   int // the vfcBauds index both must choose
	}{
		{"3200 baud", 0x1f, vfcTestMaxN, 32, 21600, 4},
		{"2400 baud", 0x01, 6, 32, 14400, 0},
		{"caller 19200", 0x3f, 8, 32, 19200, 5},
		{"8 states", 0x3f, vfcTestMaxN, 8, 21600, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cp, ap *vfcPump
			l := &line{rng: rand.New(rand.NewPCG(3, 4)), oct: make([]byte, 160)}
			runCallSetup(t, VFC, l, tc.rate, func(c, a *end) {
				cp, ap = c.p.(*vfcPump), a.p.(*vfcPump)
				ap.ownT0 = vfcT0Other | tc.bauds
				ap.maxN = vfcTestMaxN
				cp.maxN = tc.maxN
				cp.states, ap.states = tc.states, tc.states
			})
			if cp.baud != tc.baud || ap.baud != tc.baud {
				t.Errorf("symbol rates %d and %d, want %d", cp.baud, ap.baud, tc.baud)
			}
		})
	}
}

// TestByName checks that each +MS name gives its modulation and back.
func TestByName(t *testing.T) {
	for name, id := range msNames {
		if got, ok := ByName(name); !ok || got != id {
			t.Errorf("ByName(%q) = %v, %v", name, got, ok)
		}
		if got := MSName(id); got != name {
			t.Errorf("MSName(%v) = %q, want %q", id, got, name)
		}
	}
}
