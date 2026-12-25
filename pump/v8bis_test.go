// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/v8bis"
)

// TestV8bisSignals sends each signal from its station through the
// detector of the other station, at the level of the messages and at
// the level of MRe: the signal is found, and the detector of the other
// pair does not find it.
func TestV8bisSignals(t *testing.T) {
	for _, tc := range []struct {
		sig        int
		initiating bool
	}{
		{SigMRe, true}, {SigCRe, true}, {SigMRd, true}, {SigCRd, true},
		{SigMRd, false}, {SigCRd, false},
	} {
		for _, amp := range []float32{v8bisAmpMsg, v8bisAmpE} {
			var tx v8bisSigTx
			var rx, other v8bisSigRx
			tx.init(tc.sig, tc.initiating, amp, 8000)
			pair, otherPair := v8bisPairResp, v8bisPairInit
			if tc.initiating {
				pair, otherPair = v8bisPairInit, v8bisPairResp
			}
			rx.init(8000, pair)
			other.init(8000, otherPair)
			got, otherGot := SigNone, SigNone
			for i := 0; i < 8000; i++ {
				x := tx.next()
				if s := rx.run(x); s != SigNone {
					got = s
				}
				if s := other.run(x); s != SigNone {
					otherGot = s
				}
			}
			if got != tc.sig || otherGot != SigNone {
				t.Errorf("%s (initiating %v, amp %v): got %s, other %s", SigName(tc.sig), tc.initiating, amp,
					SigName(got), SigName(otherGot))
			}
		}
	}
}

// TestV8bisMessages sends a CL and an MS back to back on V.21 and
// receives them.
func TestV8bisMessages(t *testing.T) {
	for _, high := range []bool{false, true} {
		var tx v8bisMsgTx
		var rx v8bisMsgRx
		tx.init(high, v8bisAmpMsg, 8000)
		rx.init(high, 8000)
		cl := v8bis.MsgOf(v8bis.CL, v8bisOurs)
		ms := v8bis.MsgOf(v8bis.MS, v8bis.Caps{ID: v8bis.IDACK1, Modes: v8bis.ModeData, Data: v8bis.DataV34})
		tx.send(cl.Encode())
		tx.send(ms.Encode())
		for i := 0; i < 8000 && !tx.idle(); i++ {
			rx.run(tx.next())
		}
		for range 800 {
			rx.run(0)
		}
		if len(rx.msgs) != 2 || !bytes.Equal(rx.msgs[0], cl.Encode()) || !bytes.Equal(rx.msgs[1], ms.Encode()) || rx.bad != 0 {
			t.Errorf("high %v: got %d messages (% x), %d bad", high, len(rx.msgs), rx.msgs, rx.bad)
		}
	}
}

// TestV8bisCall runs V.8 bis before V.8 between two Go pumps: the
// answerer's MRe, the CRd that call progress answers with, the CL, the
// MS and ACK(1), then V.34 by V.8. The mode is data, or DSVD when both
// ends offer it (+DSVD).
func TestV8bisCall(t *testing.T) {
	for _, tc := range []struct {
		name         string
		dsvdC, dsvdA bool
		want         int
	}{
		{"data", false, false, V8bisData},
		{"DSVD", true, true, V8bisDSVD},
		{"DSVD by the caller only", true, false, V8bisData},
		{"DSVD by the answerer only", false, true, V8bisData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &line{rng: rand.New(rand.NewPCG(1, 2)), noise: 0, oct: make([]byte, 160)}
			var c, a *end
			runCallSetup(t, V34, l, 33600, func(ce, ae *end) {
				c, a = ce, ae
				ce.cfg.Runtime.V8bis, ce.cfg.Runtime.V8bisDSVD = true, tc.dsvdC
				ce.cfg.ID, ce.cfg.Dial = CallProg, &DialSettings{Next: V34}
				ae.cfg.ID = V8bis
				ae.cfg.Runtime.V8bis, ae.cfg.Runtime.V8bisNext, ae.cfg.Runtime.V8bisDSVD = true, V34, tc.dsvdA
				for _, e := range []*end{ce, ae} {
					p, err := New(e.cfg)
					if err != nil {
						t.Fatal(err)
					}
					e.p = p
				}
			})
			if c.cfg.Runtime.V8bisMode != tc.want || a.cfg.Runtime.V8bisMode != tc.want {
				t.Errorf("mode %d/%d, want %d", c.cfg.Runtime.V8bisMode, a.cfg.Runtime.V8bisMode, tc.want)
			}
		})
	}
}
