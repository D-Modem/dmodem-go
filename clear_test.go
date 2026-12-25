// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestClear runs calls on a clear channel between two Go modems: 64
// kbit/s in A-law and in mu-law (with LAPM), and V.110 at user rates of
// each intermediate rate, with the answerer's rate set or found by its
// hunt. The data arrives both ways, and a V.110 hang-up ends the call
// on both sides.
func TestClear(t *testing.T) {
	for _, tc := range []struct {
		law      g711.Law
		ans, cal int // the V.110 rates
	}{
		{g711.ALaw, 0, 0}, {g711.ULaw, 0, 0},
		{g711.ALaw, 0, 2400}, {g711.ALaw, 0, 9600}, {g711.ALaw, 0, 14400}, {g711.ALaw, 0, 38400},
		{g711.ALaw, 1200, 1200}, {g711.ALaw, 56000, 56000},
	} {
		t.Run(fmt.Sprintf("law%d/%d-%d", tc.law, tc.ans, tc.cal), func(t *testing.T) {
			p := newCallPairCfg(Config{Law: tc.law, Modulation: pump.Clear}, Config{Law: tc.law, ClearLine: true})
			// (the calls started already with no V.110: again with it)
			p.a.mu.Lock()
			p.a.S.V110 = tc.ans
			p.a.startLocked(false)
			p.a.mu.Unlock()
			p.c.mu.Lock()
			p.c.S.V110 = tc.cal
			p.c.startLocked(true)
			p.c.mu.Unlock()
			if !p.run(500, func() bool { return p.a.State() == Online && p.c.State() == Online }) {
				t.Fatalf("no connection: answerer %v, caller %v", p.a.State(), p.c.State())
			}
			want := 64000
			if tc.cal != 0 {
				want = tc.cal
			}
			if tx, rx := p.a.pump.Rates(); tx != want || rx != want {
				t.Errorf("answerer at %d/%d, want %d", tx, rx, want)
			}
			da, dc := bytes.Repeat([]byte("from the answerer "), 10), bytes.Repeat([]byte("from the caller "), 10)
			p.a.Write(da)
			p.c.Write(dc)
			p.run(1000, func() bool { return len(p.toA) >= len(dc) && len(p.toC) >= len(da) })
			if !bytes.Equal(p.toA, dc) || !bytes.Equal(p.toC, da) {
				t.Fatalf("answerer got %q, caller got %q", p.toA, p.toC)
			}
			if tc.cal == 0 || tc.cal == 56000 {
				return
			}
			p.c.Hangup()
			if !p.run(250, func() bool { return p.a.State() == Idle && p.c.State() == Idle }) {
				t.Errorf("after the hang-up: answerer %v, caller %v", p.a.State(), p.c.State())
			}
		})
	}
}
