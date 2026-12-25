// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
)

// TestTestCommandsOffline checks the DCE test commands without a call:
// the self-test, the settings and the status, and the loops that need
// a call or a leased line (ERROR).
func TestTestCommandsOffline(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+TRES?;+TSELF=1;+TRES?\rAT+TERDL=1;+TERDL?\rAT&T5+TERDL?\r" +
		"AT+TDLS?;+TRDLS?;+TALS?;+TNUM?\rAT+TE140?;+TADR=?\rAT&T6\rAT&T1\rAT+TAL=1\rAT+TTER=1,100,1\rAT&T0\r"))
	want := "ATE0\r\r\nOK\r\n" +
		"\r\n+TRES: 0\r\n\r\n+TRES: 1\r\n\r\nOK\r\n" +
		"\r\n+TERDL: 1\r\n\r\nOK\r\n" +
		"\r\n+TERDL: 0\r\n\r\nOK\r\n" +
		"\r\n+TDLS: 1\r\n\r\n+TRDLS: 1\r\n\r\n+TALS: 0\r\n\r\n+TNUM: 0,0\r\n\r\nOK\r\n" +
		"\r\n+TE140: 0\r\n\r\n+TADR: (0)\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n\r\nERROR\r\n\r\nERROR\r\n\r\nERROR\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// escape goes from data mode to the online command state of A.
func (p *pair) escape(t *testing.T) {
	t.Helper()
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.outA.Reset()
}

// TestLoop2Call runs V.54's loop 2 in a V.22bis call without error
// correction: the self-test (AT&T7, then AT&T0 with its error count),
// the DTE's data round the loop (AT&T6, CONNECT), and the error rate
// test of V.250 (+TRDL, +TTER, +TNUM). A loop that B does not grant
// gives ERROR.
func TestLoop2Call(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\\N0D123\r"))
	p.b.Write([]byte("AT\\N0&T4A\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 2400\r") && strings.Contains(p.outB.String(), "CONNECT 2400\r")
	})
	p.escape(t)
	p.outB.Reset()

	// The self-test: OK when the far end loops, then the errors.
	p.a.Write([]byte("AT&T7\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("AT+TRDLS?\r"))
	p.run(t, 2*time.Second, nil)
	p.outA.Reset()
	p.a.Write([]byte("AT&T0\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	if got := p.outA.String(); got != "AT&T0\r\r\n000\r\n\r\nOK\r\n" {
		t.Fatalf("AT&T0 after the self-test: %q", got)
	}

	// The DTE's data round the loop.
	p.outA.Reset()
	p.a.Write([]byte("AT&T6\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "CONNECT") })
	p.run(t, 500*time.Millisecond, nil)
	p.outA.Reset()
	p.a.Write([]byte("round the loop"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outA.String(), "round the loop") })
	p.escape(t)
	p.a.Write([]byte("AT&T0\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })

	// The error rate test on the loop of +TRDL.
	p.outA.Reset()
	p.a.Write([]byte("AT+TRDL=1\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("AT+TTER=3,1000,5\r"))
	p.run(t, 4*time.Second, nil)
	p.outA.Reset()
	p.a.Write([]byte("AT+TTER?;+TNUM?;+TRDL=0\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Count(p.outA.String(), "OK") == 1 })
	if got := p.outA.String(); !strings.Contains(got, "+TTER: 0,1000,0,1\r\n") || !strings.Contains(got, "+TNUM: 0,0\r\n") {
		t.Fatalf("the error rate test: %q", got)
	}
	if strings.Contains(p.outB.String(), "OK") || strings.Contains(p.outB.String(), "ERROR") {
		t.Fatalf("B's DTE got results: %q", p.outB.String())
	}

	// B refuses now.
	p.b.Write([]byte("+++"))
	p.run(t, 3*time.Second, nil)
	p.b.Write([]byte("AT&T5\r"))
	p.outA.Reset()
	p.a.Write([]byte("AT&T7\r"))
	p.run(t, 10*time.Second, func() bool { return strings.Contains(p.outA.String(), "ERROR") })
}

// TestLoop3Terminal runs loop 3 from the terminal on a V.29 leased
// line: the self-test (AT&T8, OK; AT&T0, no bit errors and OK) and
// +TAL with its status.
func TestLoop3Terminal(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	in, out := make([]int16, 160), make([]int16, 160)
	// run runs the modem until the terminal's output has want.
	run := func(want string) {
		t.Helper()
		for range 300 {
			term.M.Process(in, out)
			term.mu.Lock()
			ok := strings.Contains(string(term.out), want)
			term.mu.Unlock()
			if ok {
				return
			}
		}
		t.Fatalf("no %q in %q", want, term.out)
	}
	term.Write([]byte("ATE0&L1+MS=V29\rAT&T8\r"))
	run("OK\r\n\r\nOK\r\n")
	term.Write([]byte("AT+TALS?\rAT&T0\r"))
	run("+TALS: 3\r\n\r\nOK\r\n\r\n000\r\n\r\nOK\r\n")
	term.mu.Lock()
	term.out = nil
	term.mu.Unlock()
	term.Write([]byte("AT+TAL=1,0\r"))
	run("OK\r\n")
	term.Write([]byte("AT+TAL?;+TAL=0\r"))
	run("+TAL: 1\r\n\r\nOK\r\n")
	term.Write([]byte("AT+TALS?\r"))
	run("+TALS: 0\r\n")
}
