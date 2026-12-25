// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/D-Modem/dmodem-go/internal/hooks"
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
			var ends [2]*end
			runCallSetup(t, V90, l, tc.callerTx, func(c, a *end) {
				c.remake(t, tc.cEnd)
				a.remake(t, tc.aEnd)
				ends = [2]*end{c, a}
			})
			// the analogue modem's statistics: the DIL found no
			// digital loss and no robbed bits on this line, and its
			// PCM receiver follows the network's clock
			for _, e := range ends {
				p := e.p.(*v34Pump)
				if !p.v90aOn {
					continue
				}
				s := p.Stats()
				t.Logf("digital loss %.1f dB, robbed bits %#x, timing %.1f ppm (have %#x)",
					s.DigitalLoss, s.RobbedBits, s.TimingOffset, s.Have)
				if s.Have&HaveDIL == 0 || s.DigitalLoss != 0 || s.RobbedBits != 0 {
					t.Errorf("DIL: loss %.1f dB, robbed bits %#x (have %#x)", s.DigitalLoss, s.RobbedBits, s.Have)
				}
				if s.Have&HaveTimingOffset == 0 {
					t.Errorf("no timing offset (have %#x)", s.Have)
				}
			}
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

// TestGoToGoV92Up connects two Go V.92 pumps, the caller the analogue
// modem: PCM upstream both ways, faster than V.34's 33600 bit/s.
func TestGoToGoV92Up(t *testing.T) {
	l := &line{rng: rand.New(rand.NewPCG(3, 4)), oct: make([]byte, 160)}
	var c *end
	runCallSetup(t, V92, l, 0, func(ce, a *end) {
		ce.remake(t, 2)
		a.remake(t, 1)
		c = ce
	})
	if tx, rx := c.p.Rates(); tx <= 33600 {
		t.Errorf("the analogue modem's rates %d/%d: no PCM upstream", tx, rx)
	}
}

// TestGoToGoV92UpChange runs PCM upstream between two Go V.92 pumps
// while one modem changes it in the data mode: a rate renegotiation and
// a fast parameter exchange, from the digital modem (Rd, Rf) and from
// the analogue modem. The other modem must follow each one, and the
// data after it must arrive.
func TestGoToGoV92UpChange(t *testing.T) {
	cases := []struct {
		name string
		set  func()
		want string // what the analogue modem's log must show
	}{
		{"renegotiation", func() { hooks.V92Up.RenegMs = 500 }, "the digital modem's Rd"},
		{"FPE", func() { hooks.V92Up.FpeMs = 500 }, "the digital modem's Rf"},
		{"our renegotiation", func() { hooks.V90ARenegMs = 500 }, "V.92 renegotiation 1 (2: test)"},
		{"our FPE", func() { hooks.V92A.FpeMs = 500 }, "V.92 fast parameter exchange 1 (2: test)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// (the hooks are global: these cases run one by one)
			tc.set()
			defer func() { hooks.V92Up.RenegMs, hooks.V92Up.FpeMs, hooks.V90ARenegMs, hooks.V92A.FpeMs = 0, 0, 0, 0 }()
			var seen atomic.Bool
			c, a := newEnd(t, V92, true), newEnd(t, V92, false)
			log := c.cfg.Log
			c.cfg.Log = func(f string, args ...any) {
				if strings.Contains(fmt.Sprintf(f, args...), tc.want) {
					seen.Store(true)
				}
				if log != nil {
					log(f, args...)
				}
			}
			c.remake(t, 2)
			a.remake(t, 1)
			runData(t, c, a, 8)
			if !seen.Load() {
				t.Errorf("the analogue modem's log has no %q", tc.want)
			}
			if tx, rx := c.p.Rates(); tx <= 33600 {
				t.Errorf("the analogue modem's rates %d/%d after the change: no PCM upstream", tx, rx)
			}
		})
	}
}

// runData connects c and a on a clean line and runs the data mode for
// secs seconds. The data goes only in the last 2 seconds, after a change
// in the data mode. The pumps have no error correction here, and PCM
// upstream through the G.711 codec has a few bit errors (as in the C++
// modem), so 9 of each 10 lines of text must arrive whole.
//
//   - c, a: the caller and the answerer.
//   - secs: the seconds of data.
func runData(t *testing.T, c, a *end, secs int) {
	t.Helper()
	l := &line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)}
	cOut, aOut := make([]int16, 160), make([]int16, 160)
	var sent [2][][]byte
	connected, upAt := 0, -1
	for frame := 0; frame < 50*(30+secs); frame++ {
		for _, x := range []struct {
			e   *end
			out []int16
		}{{c, cOut}, {a, aOut}} {
			switch x.e.p.Process(x.e.in, x.out) {
			case Error:
				t.Fatalf("%v: error at frame %d", x.e.p.Name(), frame)
			case Connect:
				if connected++; connected == 2 {
					upAt = frame
				}
			}
		}
		// a line of text every 100 ms from each side
		if upAt >= 0 && frame >= upAt+50*(secs-2) && frame%5 == 0 && frame < upAt+50*secs {
			for i, e := range []*end{c, a} {
				m := fmt.Appendf(nil, "%d:%06d The quick brown fox jumps over the lazy dog.\r\n", i, frame)
				sent[i] = append(sent[i], m)
				e.tx.Write(m)
			}
		}
		l.exchange(c.in, a.in, cOut, aOut)
		if upAt >= 0 && frame >= upAt+50*secs+100 {
			break
		}
	}
	if connected != 2 {
		t.Fatalf("connected %d of 2", connected)
	}
	for i, got := range [][]byte{a.got, c.got} {
		whole := 0
		for _, m := range sent[i] {
			if bytes.Contains(got, m) {
				whole++
			}
		}
		if whole*10 < len(sent[i])*9 {
			t.Errorf("%s got %d of %d lines whole", [2]string{"the answerer", "the caller"}[i], whole, len(sent[i]))
		}
	}
}
