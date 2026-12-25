// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"
)

// TestLeasedAgain runs the permanent connection of AT&L1 between two
// terminals: S0 answers with no ring, a call that the line ends starts
// again in each role after 2 s, and ATH stops it.
func TestLeasedAgain(t *testing.T) {
	p := newPair(t)
	p.b.Write([]byte("ATE0&L1\\N0+MS=V22B;S0=1\r"))
	p.a.Write([]byte("ATE0&L1\\N0+MS=V22B;D\r"))
	connects := func(n int) func() bool {
		return func() bool {
			return strings.Count(p.outA.String(), "CONNECT") >= n && strings.Count(p.outB.String(), "CONNECT") >= n
		}
	}
	p.run(t, 20*time.Second, connects(1))

	// The line is cut for 3 s: both sides lose the carrier, then call
	// again in their roles.
	zero := make([]int16, 160)
	cutOut := make([]int16, 160)
	for range 150 {
		p.a.M.Process(zero, cutOut)
		p.b.M.Process(zero, cutOut)
		p.a.Tick()
		p.b.Tick()
		p.read()
	}
	if !strings.Contains(p.outA.String(), "NO CARRIER") || !strings.Contains(p.outB.String(), "NO CARRIER") {
		t.Fatalf("the cut ended no call: A read %q, B read %q", p.outA.String(), p.outB.String())
	}
	clear(p.ia)
	clear(p.ib)
	p.run(t, 20*time.Second, connects(2))

	// ATH ends the calls of A: B waits for a call that does not come.
	p.escape(t)
	p.a.Write([]byte("ATH\r"))
	p.run(t, 10*time.Second, nil)
	if strings.Contains(p.outA.String(), "CONNECT") {
		t.Fatalf("A called again after ATH: %q", p.outA.String())
	}
}
