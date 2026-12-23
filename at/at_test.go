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

// TestCall dials from A to B, moves data both ways, escapes to command
// mode, goes back online and hangs up.
func TestCall(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATD123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 2400") && strings.Contains(p.outB.String(), "CONNECT 2400")
	})
	// The answerer connects some 160 ms before the caller (6.3.1/V.22
	// bis): data sent at once would lose its first characters.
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
