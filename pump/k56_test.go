// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/internal/hooks"
)

// TestGoToGoK56 connects two Go pumps with K56flex: V.8bis, V.8 for
// V.34, phase 2, then the PCM training down and V.34 up.
func TestGoToGoK56(t *testing.T) {
	l := &line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)}
	var c, a *end
	runCallSetup(t, K56, l, 0, func(ce, ae *end) { c, a = ce, ae })
	if c.p.Name() != "K56Flex" || a.p.Name() != "K56Flex" {
		t.Fatalf("modulation: caller %s, answerer %s", c.p.Name(), a.p.Name())
	}
	tx, rx := c.p.Rates()
	if rx < 48000 || tx < 24000 {
		t.Errorf("rates %d/%d", tx, rx)
	}
}

// TestK56Retrain runs K56flex calls between two Go pumps in which one
// side retrains or renegotiates during the data mode. The data sent
// after it must arrive, and no second Connect comes.
func TestK56Retrain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		caller  bool // the caller (the analogue modem) starts it
		retrain bool // a retrain, else a renegotiation
	}{
		{"analogue modem retrains", true, true}, {"digital modem retrains", false, true},
		{"analogue modem renegotiates", true, false}, {"digital modem renegotiates", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			side := 0
			if tc.caller {
				side = 1
			}
			if !tc.retrain {
				hooks.K56.RenegMs[side], hooks.K56.RenegTo = 1500, 10
			}
			defer func() { hooks.K56.RenegMs, hooks.K56.RenegTo = [2]int{}, 0 }()
			c, a := newEnd(t, K56, true), newEnd(t, K56, false)
			who := a.p.(*v34Pump)
			if tc.caller {
				who = c.p.(*v34Pump)
			}
			if tc.retrain {
				who.retrainAt = who.ms(1500)
			}
			l := &line{rng: rand.New(rand.NewPCG(9, 10)), noise: 5, oct: make([]byte, 160)}
			cOut, aOut := make([]int16, 160), make([]int16, 160)
			msg := []byte("after the change: The quick brown fox jumps over the lazy dog.")
			connects, sent := 0, false
			for frame := range 50 * 60 {
				for _, x := range []struct {
					e   *end
					out []int16
				}{{c, cOut}, {a, aOut}} {
					switch s := x.e.p.Process(x.e.in, x.out); s {
					case Error, ChangeDP:
						t.Fatalf("%v at frame %d (%s)", s, frame, x.e.p.(*v34Pump).fail)
					case Connect:
						connects++
					}
				}
				l.exchange(c.in, a.in, cOut, aOut)
				cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
				changed := cp.retrains+ap.retrains > 0 || cp.k56RnTest || ap.k56RnTest
				back := cp.state == kc4Data && ap.state == k4Data && !cp.retraining && !ap.retraining &&
					cp.k56Reneg == 0 && ap.k56Reneg == 0
				if changed && back && !sent {
					c.got, a.got = nil, nil
					c.tx.Write(msg)
					a.tx.Write(msg)
					sent = true
				}
				if sent && bytes.Contains(a.got, msg) && bytes.Contains(c.got, msg) {
					break
				}
			}
			cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
			t.Logf("retrains %d/%d, rates %d/%d", cp.retrains, ap.retrains, cp.rateTx, cp.rateRx)
			if connects != 2 {
				t.Errorf("%d Connects, want 2", connects)
			}
			if !sent {
				t.Fatalf("not back in data mode")
			}
			if !bytes.Contains(a.got, msg) || !bytes.Contains(c.got, msg) {
				t.Errorf("after the change: answerer got %q, caller got %q", a.got, c.got)
			}
			if !tc.retrain && tc.caller && cp.rateRx != 50000 {
				t.Errorf("the analogue modem receives at %d after its renegotiation, want 50000", cp.rateRx)
			}
		})
	}
}
