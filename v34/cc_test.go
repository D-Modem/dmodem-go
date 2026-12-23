// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

// ccScript is the golden script of segments: at symbol k, the
// transmitter starts the segment (and the receiver resyncs at Sh).
var ccScript = map[int]CcSeg{
	20: CcPPh, 52: CcALT, 92: CcMPh, 400: CcOnes, 420: CcSilence,
	470: CcSh, 486: CcShBar, 490: CcALT, 520: CcE, 860: CcOnes, 880: CcSilence,
}

// TestGoldenCc runs the control channel's transmitter through the
// script of golden.cpp into the other side's receiver, with noise. The
// line samples, the receiver's events, its MPh, its MSE and its data
// bits must be those of the C++ modem.
func TestGoldenCc(t *testing.T) {
	g := golden(t)
	for _, caller := range []bool{true, false} {
		name := "v34cc0"
		r, src := uint32(22), uint32(32)
		if caller {
			name, r, src = "v34cc1", 21, 31
		}
		t.Run(name, func(t *testing.T) {
			var tx CcTx
			tx.Get = lcgSource(src)
			tx.Init(caller)
			var rx CcRx
			var got strings.Builder
			rx.Put = func(b []byte) {
				for _, x := range b {
					got.WriteByte('0' + x)
				}
			}
			rx.Init(!caller)
			rx.Resync()
			tx.MP = MP{RateCA: 12, RateAC: 1, Trellis: 1, Expanded: 1, RateMask: 0x0FFF}
			ev := [5]int{-1, -1, -1, -1, -1}
			want := g[name]
			for i := range 16 * 900 {
				if s, ok := ccScript[i/16]; ok && i%16 == 0 {
					if s == CcSh {
						rx.Resync()
					}
					tx.Segment(s)
				}
				if tx.Seg == CcMPh && tx.MPSent >= 2 {
					tx.MPToE = true
				}
				y := tx.Sample()
				if i%4 == 0 {
					w, err := strconv.ParseFloat(want[i/4], 64)
					if err != nil {
						t.Fatal(err)
					}
					if math.Abs(float64(y)-w) > 1e-3 {
						t.Fatalf("sample %d: %g, want %g", i, y, w)
					}
				}
				rx.Sample(0.5*y + 50*noise(&r))
				for k, on := range []bool{rx.EvPPh, rx.EvShBar, rx.EvAC, rx.EvMP, rx.EvE} {
					if on && ev[k] < 0 {
						ev[k] = rx.Sym
					}
				}
			}
			ended := 0
			if rx.Ended {
				ended = 1
			}
			m := rx.MP
			gotEv := strings.Fields(fmt.Sprintf("%d %d %d %d %d %d %d %d %d %d %d %d", ev[0], ev[1], ev[2], ev[3], ev[4],
				m.RateCA, m.RateAC, m.Trellis, m.Expanded, m.RateMask, ended, rx.Sym))
			wantEv := g[name+"ev"]
			expect(t, name+"ev", gotEv, append(wantEv[:11:11], wantEv[12]))
			if mse, _ := strconv.ParseFloat(wantEv[11], 64); math.Abs(float64(rx.MSE)-mse) > 1e-4 {
				t.Errorf("MSE %g, want %g", rx.MSE, mse)
			}
			if got.String() != g[name+"bits"][0] {
				t.Errorf("data bits differ:\n got %.80s\nwant %.80s", got.String(), g[name+"bits"][0])
			}
		})
	}
}
