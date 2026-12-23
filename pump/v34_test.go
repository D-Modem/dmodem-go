// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// TestV34Phase2 runs V.8 and phase 2 of V.34 between two Go pumps
// through G.711, with and without noise: both must end phase 2 with the
// same symbol rates, and the rates must fit the line.
func TestV34Phase2(t *testing.T) {
	hooks.V34 = true
	defer func() { hooks.V34 = false }()
	for _, tc := range []struct {
		name  string
		noise float64
		minN  int // the least rate N that the answerer may receive
	}{{"clean", 0, 12}, {"noise", 60, 8}} {
		t.Run(tc.name, func(t *testing.T) {
			c, a := newEnd(t, V34, true), newEnd(t, V34, false)
			if testing.Verbose() {
				c.cfg.Log, a.cfg.Log = t.Logf, t.Logf
				c.p, _ = New(c.cfg)
				a.p, _ = New(a.cfg)
			}
			l := &line{rng: rand.New(rand.NewPCG(5, 6)), noise: tc.noise, oct: make([]byte, 160)}
			cOut, aOut := make([]int16, 160), make([]int16, 160)
			cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
			for f := 0; f < 50*15 && (cp.state < p3aSilence || ap.state < p3aSilence); f++ {
				if s := c.p.Process(c.in, cOut); s == Error || s == ChangeDP {
					t.Fatalf("caller: %v at frame %d (%s)", s, f, cp.fail)
				}
				if s := a.p.Process(a.in, aOut); s == Error || s == ChangeDP {
					t.Fatalf("answerer: %v at frame %d (%s)", s, f, ap.fail)
				}
				l.pass(a.in, cOut)
				l.pass(c.in, aOut)
			}
			if cp.state < p3aSilence || ap.state < p3aSilence {
				t.Fatalf("phase 2 did not end: caller in %d, answerer in %d", cp.state, ap.state)
			}
			t.Logf("round trip %d/%d ms; caller probe SNR %.1f dB %v, answerer %.1f dB %v",
				cp.rtd*1000/v34Srate, ap.rtd*1000/v34Srate, cp.probe.SNR, cp.probe.RateOfBaud, ap.probe.SNR, ap.probe.RateOfBaud)
			if cp.baudTx != ap.baudRx || cp.baudRx != ap.baudTx || cp.highTx != ap.highRx {
				t.Errorf("symbol rates: caller %d/%d, answerer %d/%d", cp.baudTx, cp.baudRx, ap.baudTx, ap.baudRx)
			}
			if ap.baudRx != v34.Baud3429 && tc.noise == 0 {
				t.Errorf("symbol rate %d on a clean line, want 3429", v34.Bauds[ap.baudRx].Nominal)
			}
			if ap.maxRateRx < tc.minN || cp.maxRateRx < tc.minN {
				t.Errorf("most rates: caller %d, answerer %d, want %d or more", cp.maxRateRx, ap.maxRateRx, tc.minN)
			}
		})
	}
}

// TestV34 connects two Go pumps in V.34 through G.711, with and without
// noise, and sends data both ways.
func TestV34(t *testing.T) {
	hooks.V34 = true
	defer func() { hooks.V34 = false }()
	for _, tc := range []struct {
		noise float64
		rate  int
	}{{0, 33600}, {30, 0}} {
		t.Run(fmt.Sprintf("noise%v", tc.noise), func(t *testing.T) {
			runCall(t, V34, tc.noise, tc.rate)
		})
	}
}
