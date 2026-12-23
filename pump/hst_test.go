// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestHST connects two Go pumps in HST with their own start-up through
// G.711, with and without noise, and sends data both ways: the forward
// channel from the answerer, the back channel from the caller.
func TestHST(t *testing.T) {
	for _, tc := range []struct {
		noise float64
		rate  int // the caller's transmit rate: the back channel
	}{{0, 300}, {30, 300}} {
		t.Run(fmt.Sprintf("noise%v", tc.noise), func(t *testing.T) {
			runCall(t, HST, tc.noise, tc.rate)
		})
	}
}

// TestHSTRates connects two Go pumps in HST at each forward rate: the
// caller's limit sets its request.
func TestHSTRates(t *testing.T) {
	for r := range hstRates {
		t.Run(fmt.Sprint(hstRates[r].bps), func(t *testing.T) {
			l := &line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)}
			runCallSetup(t, HST, l, hstBCRate, func(c, a *end) {
				c.p.(*hstPump).maxRate = r
			})
		})
	}
}
