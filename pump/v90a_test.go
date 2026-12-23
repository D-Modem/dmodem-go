// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math/rand/v2"
	"testing"
)

// TestGoToGoV90 connects two Go V.90 pumps: one the digital modem, the
// other the analogue modem. With either end allowed (S117 0) V.8 makes
// the caller the analogue modem; S117 can make the caller the digital
// modem. The data has no error correction here, so the noise is low:
// the noise of this line goes in before the G.711 codec, and the small
// codes then have more of it than the mean that the constellations are
// designed for.
func TestGoToGoV90(t *testing.T) {
	cases := []struct {
		name     string
		cEnd     int // the caller's S117
		aEnd     int // the answerer's
		noise    float64
		callerTx int // the caller's rate: upstream as the analogue modem
	}{
		{"caller analogue", 0, 0, 0, 33600},
		{"caller digital", 1, 2, 0, 56000},
		{"caller analogue noise", 2, 1, 3, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := &line{rng: rand.New(rand.NewPCG(3, 4)), noise: tc.noise, oct: make([]byte, 160)}
			runCallSetup(t, V90, l, tc.callerTx, func(c, a *end) {
				c.remake(t, tc.cEnd)
				a.remake(t, tc.aEnd)
			})
		})
	}
}

// remake makes the pump of e again with the PCM end pcmEnd (S117).
func (e *end) remake(t *testing.T, pcmEnd int) {
	e.cfg.PcmEnd = pcmEnd
	p, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.p = p
}
