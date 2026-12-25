// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/internal/hooks"
)

// TestGoToGoX2 connects two Go pumps with x2: the server's PCM training
// down and V.34 up, without symmetric x2.
func TestGoToGoX2(t *testing.T) {
	hooks.X2.NoSym = true
	defer func() { hooks.X2.NoSym = false }()
	l := &line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)}
	var c, a *end
	runCallSetup(t, X2, l, 0, func(ce, ae *end) { c, a = ce, ae })
	if c.p.Name() != "x2" || a.p.Name() != "x2" {
		t.Fatalf("modulation: caller %s, answerer %s", c.p.Name(), a.p.Name())
	}
	tx, rx := c.p.Rates()
	if rx != 32000 || tx < 24000 {
		t.Errorf("rates %d/%d", tx, rx)
	}
}

// TestGoToGoX2Sym connects two Go pumps with symmetric x2: 64000 bit/s
// both ways on a clean line.
func TestGoToGoX2Sym(t *testing.T) {
	l := &line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)}
	var c, a *end
	runCallSetup(t, X2, l, 0, func(ce, ae *end) { c, a = ce, ae })
	if c.p.Name() != "x2" || a.p.Name() != "x2" {
		t.Fatalf("modulation: caller %s, answerer %s", c.p.Name(), a.p.Name())
	}
	if tx, rx := c.p.Rates(); tx != 64000 || rx != 64000 {
		t.Errorf("rates %d/%d", tx, rx)
	}
}

// TestX2Reneg runs x2 calls between two Go pumps with a rate change in
// the data mode: the client's renegotiation to rate 8, and the server's
// own marker and next rate (14). The data sent after it must arrive,
// and no second Connect comes.
func TestX2Reneg(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client bool
		want   int // the downstream rate after it
		noise  float64
	}{
		// (rate 14's levels need a quiet line: the client's rate 8 is
		// the one for some noise)
		{"client renegotiates", true, 46666, 5}, {"server changes the rate", false, 54666, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks.X2.NoSym = true
			if tc.client {
				hooks.X2.ClientRenegMs, hooks.X2.ClientDown = 1500, 8
			} else {
				hooks.X2.ClientRenegMs, hooks.X2.MarkAt = -1, 1500
			}
			defer resetX2Hooks()
			c, a := newEnd(t, X2, true), newEnd(t, X2, false)
			l := &line{rng: rand.New(rand.NewPCG(9, 10)), noise: tc.noise, oct: make([]byte, 160)}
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
				cp := c.p.(*v34Pump)
				if _, rx := cp.Rates(); rx == tc.want && cp.state == xc4Data && !sent {
					c.got, a.got = nil, nil
					c.tx.Write(msg)
					a.tx.Write(msg)
					sent = true
				}
				if sent && bytes.Contains(a.got, msg) && bytes.Contains(c.got, msg) {
					break
				}
			}
			if connects != 2 {
				t.Errorf("%d Connects, want 2", connects)
			}
			if !sent {
				_, rx := c.p.Rates()
				t.Fatalf("no rate change: down %d", rx)
			}
			if !bytes.Contains(a.got, msg) || !bytes.Contains(c.got, msg) {
				t.Errorf("after the change: server got %q, client got %q", a.got, c.got)
			}
		})
	}
}

// resetX2Hooks sets the test switches of x2 back.
func resetX2Hooks() {
	h := &hooks.X2
	h.NoSym, h.ClientRenegMs, h.ClientDown, h.MarkAt = false, 0, 0, 0
}
