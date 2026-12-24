// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// prbs sends the 2^23 - 1 pseudo random sequence (x^23 + x^18 + 1) as
// a BitSource.
type prbs struct{ reg uint32 }

// GetBits writes the next bits of the sequence.
func (s *prbs) GetBits(bits []byte) {
	for i := range bits {
		b := byte((s.reg>>17 ^ s.reg>>22) & 1)
		s.reg = s.reg<<1 | uint32(b^1) // (^1: no lock on all zeros)
		bits[i] = b
	}
}

// prbsCheck is a BitSink that checks the sequence of prbs. The check
// is self synchronizing: each bit is compared with the bits received
// 18 and 23 bits before it, so it finds the sequence again 23 bits
// after a slip, and an error counts at most three times.
type prbsCheck struct {
	reg         uint32
	n           int // the bits received
	from        int // the first bit that counts (-1: none yet)
	first, last int // the bits of the first and the last error (-1: none)
	errs        int // the errors from bit from
}

// PutBits checks the received bits.
func (c *prbsCheck) PutBits(bits []byte) {
	for _, b := range bits {
		want := byte((c.reg>>17 ^ c.reg>>22) & 1)
		c.reg = c.reg<<1 | uint32(b&1^1)
		if c.from >= 0 && c.n >= c.from && b&1 != want {
			if c.first < 0 {
				c.first = c.n
			}
			c.last = c.n
			c.errs++

		}
		c.n++
	}
}

// holeLine is line with a drop of the answerer's input: from sample at
// (counted from the first exchange) for n samples at gain (0: silence,
// lost packets over VoIP).
type holeLine struct {
	line
	at, n  int
	gain   float32
	t      int
	caller bool // the drop is in the caller's input
}

// exchange passes the frames as line does, then makes the drop.
func (l *holeLine) exchange(cIn, aIn, cOut, aOut []int16) {
	l.line.exchange(cIn, aIn, cOut, aOut)
	in := aIn
	if l.caller {
		in = cIn
	}
	for i := range in {
		if k := l.t + i; k >= l.at && k < l.at+l.n {
			in[i] = int16(float32(in[i]) * l.gain)
		}
	}
	l.t += len(aIn)
}

// runHole connects two pumps of id. One side sends prbs and the other
// checks it (from 1.2 s after the connection: HST's forward channel
// has its first data 0.7 s after it). 1.5 s after the connection the
// checking side's input drops for holeMs ms at gain, and the call
// runs secs seconds more. It returns the check and its receive rate.
//
//   - toCaller: the caller checks (else the answerer).
func runHole(t *testing.T, id ID, holeMs int, gain float32, secs int, toCaller bool) (*prbsCheck, int) {
	t.Helper()
	chk := &prbsCheck{from: -1, first: -1, last: -1}
	mk := func(caller bool) Pump {
		cfg := Config{ID: id, Caller: caller, Source: &prbs{reg: 1}, Sink: &prbsCheck{from: -1},
			Timeout: 30, Runtime: &Runtime{V32Automode: true}}
		if caller == toCaller {
			cfg.Sink = chk
		}
		if testing.Verbose() {
			side := map[bool]string{true: "C ", false: "A "}[caller]
			cfg.Log = func(f string, args ...any) { t.Logf(side+f, args...) }
		}
		p, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	c, a := mk(true), mk(false)
	l := &holeLine{line: line{rng: rand.New(rand.NewPCG(5, 6)), oct: make([]byte, 160)},
		at: -1, gain: gain, caller: toCaller}
	cIn, aIn := make([]int16, 160), make([]int16, 160)
	cOut, aOut := make([]int16, 160), make([]int16, 160)
	up, end, cUp, aUp := -1, 50*40, false, false
	for frame := 0; frame < end; frame++ {
		cs, as := c.Process(cIn, cOut), a.Process(aIn, aOut)
		if cs == Error || as == Error {
			t.Fatalf("status %v %v at frame %d", cs, as, frame)
		}
		cUp, aUp = cUp || cs == Connect, aUp || as == Connect
		switch {
		case up < 0 && cUp && aUp:
			up, end = frame, frame+50*(1+secs)
		case up >= 0 && frame == up+60:
			chk.from = chk.n
		case up >= 0 && frame == up+75:
			l.at, l.n = l.t, holeMs*8
		}
		l.exchange(cIn, aIn, cOut, aOut)
	}
	if up < 0 {
		t.Fatal("no connection")
	}
	p := a
	if toCaller {
		p = c
	}
	_, rx := p.Rates()
	return chk, rx
}

// TestDropHold runs short drops of the answerer's input in data: lost
// packets (20 to 50 ms of silence) and a lasting step down (26 dB). The
// bits may be wrong in the drop only: before the hold, the equalizer
// and the carrier loop (V.22bis), and the framing of the decoder
// (V.34), were wrong for the rest of the call.
func TestDropHold(t *testing.T) {
	cases := []struct {
		id     ID
		ms     int
		gain   float32
		wrong  float64 // s, from the first wrong bit to the last, at most
		caller bool    // the drop at the caller (else the answerer)
	}{
		{V22bis, 0, 0, 0, false},
		{V22bis, 20, 0, 0.1, false},
		{V22bis, 40, 0, 0.1, false},
		{V22bis, 60000, 0.05, 1, false},
		{V32, 20, 0, 0.1, false},
		{V32bis, 0, 0, 0, false},
		{V32bis, 20, 0, 0.1, false},
		{V32bis, 40, 0, 0.1, false},
		{V32bis, 60000, 0.05, 1, false},
		{HST, 20, 0, 0.1, false},
		{HST, 0, 0, 0, true},
		{HST, 20, 0, 0.1, true},
		{HST, 40, 0, 0.1, true},
		{V32bis, 20, 0, 0.1, true},
		{V34, 40, 0, 0.1, true},
		{V34, 0, 0, 0, false},
		{V34, 20, 0, 0.1, false},
		{V34, 30, 0, 0.1, false},
		{V34, 40, 0, 0.1, false},
		{V34, 50, 0, 0.1, false},
	}
	for _, tc := range cases {
		side := map[bool]string{true: "caller", false: "answerer"}[tc.caller]
		t.Run(fmt.Sprintf("%v_%s_%dms_gain%v", tc.id, side, tc.ms, tc.gain), func(t *testing.T) {
			chk, rate := runHole(t, tc.id, tc.ms, tc.gain, 5, tc.caller)
			span := 0.0
			if chk.first >= 0 {
				span = float64(chk.last-chk.first) / float64(rate)
			}
			t.Logf("%d errors over %.3f s at %d bit/s", chk.errs, span, rate)
			if tc.ms == 0 && chk.errs > 0 {
				t.Errorf("%d errors with no drop", chk.errs)
			}
			// (an error counts again 18 and 23 bits after it)
			if most := tc.wrong + 23/float64(rate); span > most {
				t.Errorf("wrong bits over %.3f s, want %.3f s at most", span, most)
			}
		})
	}
}
