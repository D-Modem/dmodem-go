// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
)

// pair is two terminals on one line, run frame by frame.
type pair struct {
	a, b       *Terminal
	outA, outB bytes.Buffer // what each DTE read
	ia, ib     []int16
}

// newPair makes two terminals and starts the goroutines that read their
// DTE sides.
func newPair(t *testing.T) *pair {
	p := &pair{a: New(dmodem.Config{}), b: New(dmodem.Config{}), ia: make([]int16, 160), ib: make([]int16, 160)}
	t.Cleanup(func() { p.a.Close(); p.b.Close() })
	return p
}

// read moves all that each terminal has for its DTE into the buffers.
func (p *pair) read() {
	for _, x := range []struct {
		t *Terminal
		b *bytes.Buffer
	}{{p.a, &p.outA}, {p.b, &p.outB}} {
		x.t.mu.Lock()
		x.b.Write(x.t.out)
		x.t.out = x.t.out[:0]
		x.t.mu.Unlock()
	}
}

// run runs frames until cond is true or the limit passes.
func (p *pair) run(t *testing.T, limit time.Duration, cond func() bool) {
	t.Helper()
	oa, ob := make([]int16, 160), make([]int16, 160)
	for range int(limit / (20 * time.Millisecond)) {
		p.a.M.Process(p.ia, oa)
		p.b.M.Process(p.ib, ob)
		p.a.Tick()
		p.b.Tick()
		copy(p.ib, oa)
		copy(p.ia, ob)
		p.read()
		if cond != nil && cond() {
			return
		}
	}
	if cond == nil {
		return
	}
	t.Fatalf("timeout: A read %q, B read %q", p.outA.String(), p.outB.String())
}

// TestCommands checks a few commands and their results.
func TestCommands(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\r"))
	p.a.Write([]byte("ATE0V0\r"))
	p.a.Write([]byte("ATS7=30S7?\r"))
	p.a.Write([]byte("AT+MS=V22\r"))
	p.a.Write([]byte("AT+MS?\r"))
	p.a.Write([]byte("ATX\x08Q0\r"))
	p.a.Write([]byte("ATK\r"))
	p.read()
	want := "AT\r\r\nOK\r\nATE0V0\r0\r" + "\r\n030\r\n0\r" + "0\r" + "\r\n+MS: V22\r\n0\r" + "0\r" + "4\r"
	if got := p.outA.String(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// TestLinkCommands checks the error correction and compression
// commands and the link configuration that they make.
func TestLinkCommands(t *testing.T) {
	cases := []struct {
		cmd, res string
		ec, req  bool
		comp     int
	}{
		{"AT", "OK", true, false, 3},
		{"AT\\N0", "OK", false, false, 0},
		{"AT\\N1", "OK", false, false, 0},
		{"AT\\N2", "OK", true, true, 3},
		{"AT\\N4%C0", "OK", true, true, 0},
		{"AT\\N5", "ERROR", true, false, 3},
		{"AT%C1", "OK", true, false, 0},
		{"AT%C2", "OK", true, false, 3},
		{"AT%C9", "ERROR", true, false, 3},
		{"AT+ES=3,0,2", "OK", true, false, 3},
		{"AT+ES=3,3,5", "OK", true, true, 3},
		{"AT+ES=4,4,6", "ERROR", true, false, 3},
		{"AT+DS=1", "OK", true, false, 2},
		{"AT+DS=2", "OK", true, false, 1},
		{"AT+DS=0", "OK", true, false, 0},
		{"AT+DS=4", "ERROR", true, false, 3},
	}
	for _, tc := range cases {
		term := New(dmodem.Config{})
		term.Write([]byte("ATE0\r" + tc.cmd + "\r"))
		term.mu.Lock()
		out, lc := string(term.out), term.linkConfig()
		term.mu.Unlock()
		term.Close()
		if !strings.HasSuffix(out, "\r\n"+tc.res+"\r\n") {
			t.Errorf("%s: got %q, want %s", tc.cmd, out, tc.res)
		}
		if lc.EC != tc.ec || lc.Required != tc.req || lc.Comp != tc.comp {
			t.Errorf("%s: got EC %v, Required %v, Comp %d", tc.cmd, lc.EC, lc.Required, lc.Comp)
		}
	}
	// The queries show the settings.
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\r"))
	term.Write([]byte("AT\\N4+DS=1\rAT+ES?\rAT+DS?\r"))
	want := "ATE0\r\r\nOK\r\n\r\nOK\r\n\r\n+ES: 3,3,5\r\n\r\nOK\r\n\r\n+DS: 1,0,2048,34\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestCall dials from A to B, moves data both ways, escapes to command
// mode, goes back online and hangs up.
func TestCall(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\\V1D123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 2400/LAPM/V42bis\r") && strings.Contains(p.outB.String(), "CONNECT 2400\r")
	})
	p.run(t, 300*time.Millisecond, nil)
	p.outA.Reset()
	p.outB.Reset()
	p.a.Write([]byte("hello from A"))
	p.b.Write([]byte("hello from B"))
	p.run(t, 5*time.Second, func() bool {
		return p.outB.String() == "hello from A" && p.outA.String() == "hello from B"
	})

	// The escape: a guard time, +++ and a guard time.
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("ATO\r"))
	p.a.Write([]byte("more"))
	p.outB.Reset()
	p.run(t, 3*time.Second, func() bool { return p.outB.String() == "more" })

	// The hang up: B loses the carrier.
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("ATH\r"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outB.String(), "NO CARRIER") })
}

// TestCallRequired checks that \N4 ends a call to a modem without
// V.42, and that \N3 (auto) connects to it without error correction.
func TestCallRequired(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
	}{{"\\N3", "CONNECT 2400/NONE\r"}, {"\\N4", "NO CARRIER"}} {
		t.Run(tc.mode, func(t *testing.T) {
			p := newPair(t)
			p.a.Write([]byte("AT\\V1" + tc.mode + "D123\r"))
			p.b.Write([]byte("AT\\N0A\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outA.String(), tc.want) })
		})
	}
}
