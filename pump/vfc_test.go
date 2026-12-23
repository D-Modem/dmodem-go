// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestVFC connects two Go pumps in V.FC through G.711, with and without
// noise, and sends data both ways. Both sides offer 26400 bit/s at most.
func TestVFC(t *testing.T) {
	for _, tc := range []struct {
		noise float64
		rate  int
	}{{0, 26400}, {30, 0}, {100, 0}} {
		t.Run(fmt.Sprintf("noise%v", tc.noise), func(t *testing.T) {
			runCall(t, VFC, tc.noise, tc.rate)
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
		{"3200 baud", 0x1f, 12, 32, 26400, 4},
		{"2400 baud", 0x01, 7, 32, 16800, 0},
		{"caller 21600", 0x3f, 9, 32, 21600, 5},
		{"8 states", 0x3f, 10, 8, 24000, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cp, ap *vfcPump
			l := &line{rng: rand.New(rand.NewPCG(3, 4)), oct: make([]byte, 160)}
			runCallSetup(t, VFC, l, tc.rate, func(c, a *end) {
				cp, ap = c.p.(*vfcPump), a.p.(*vfcPump)
				ap.ownT0 = vfcT0Other | tc.bauds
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
	if id, ok := ByName("VFC"); !ok || id != VFC {
		t.Errorf("no VFC")
	}
}
