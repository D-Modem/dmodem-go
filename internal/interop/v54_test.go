// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// loopCall is a call without error correction between the Go modem and
// the C++ modem, run frame by frame by the test.
type loopCall struct {
	t      *testing.T
	m      *dmodem.Modem
	p      *peer
	mu     sync.Mutex
	ev     []dmodem.Event // the Go modem's loop test results
	toGo   []byte
	toCpp  []byte // what the C++ modem's DTE got: data and results
	goLog  bytes.Buffer
	in     []int16
	out    []int16
	online bool
}

// newLoopCall starts the call and runs it until both modems are online.
//
//   - mod: the modulation (V.32bis, or V.22bis, whose pump signals loop
//     2 itself).
//   - goCalls: the Go modem dials.
//   - cppInit: the C++ modem's AT commands.
func newLoopCall(t *testing.T, mod pump.ID, goCalls bool, cppInit string) *loopCall {
	c := newPeerCall(t, mod, mod, goCalls, cppInit)
	c.until(30, func() bool { return c.online && c.p.connectLine() != "" })
	c.run(0.5)
	return c
}

// newPeerCall starts a call between the Go modem in goMod and the C++
// modem in cppMod, and does not wait for the connection.
func newPeerCall(t *testing.T, goMod, cppMod pump.ID, goCalls bool, cppInit string) *loopCall {
	return newPeerCallRates(t, goMod, cppMod, goCalls, cppInit, 0)
}

// newPeerCallRates is newPeerCall with the Go modem's highest rate
// (+MS's <max>, 0 for no limit).
func newPeerCallRates(t *testing.T, goMod, cppMod pump.ID, goCalls bool, cppInit string, goMax int) *loopCall {
	return newPeerCallLaw(t, goMod, cppMod, goCalls, cppInit, goMax, false)
}

// newPeerCallLaw is newPeerCallRates on a line in A-law (alaw) or
// mu-law.
func newPeerCallLaw(t *testing.T, goMod, cppMod pump.ID, goCalls bool, cppInit string, goMax int, alaw bool) *loopCall {
	var opts []string
	if alaw {
		opts = []string{"-a"}
	}
	return newPeerCallWith(t, goMod, cppMod, goCalls, cppInit, opts, func(cfg *dmodem.Config) {
		cfg.MaxRate = goMax
		if alaw {
			cfg.Law = g711.ALaw
		}
	})
}

// newPeerCallWith is newPeerCall with options of the C++ peer and a
// change to the Go modem's configuration.
//
//   - opts: the options of the C++ peer.
//   - set: when not nil, it changes the Go modem's configuration.
//   - env: the C++ peer's extra environment (NAME=value).
func newPeerCallWith(t *testing.T, goMod, cppMod pump.ID, goCalls bool, cppInit string, opts []string, set func(cfg *dmodem.Config), env ...string) *loopCall {
	return newPeerCallPre(t, goMod, cppMod, goCalls, cppInit, opts, set, nil, env...)
}

// newPeerCallPre is newPeerCallWith with a change to the Go modem
// before the call starts.
//
//   - pre: when not nil, it changes the Go modem (its registers) before
//     the call.
func newPeerCallPre(t *testing.T, goMod, cppMod pump.ID, goCalls bool, cppInit string, opts []string, set func(cfg *dmodem.Config), pre func(m *dmodem.Modem), env ...string) *loopCall {
	role := "dial"
	if goCalls {
		role = "answer"
	}
	c := &loopCall{t: t, in: make([]int16, 160), out: make([]int16, 160)}
	cfg := dmodem.Config{Modulation: goMod, Link: &link.Config{}}
	if set != nil {
		set(&cfg)
	}
	c.p = startPeerArgs(t, role, "+MS="+pump.MSName(cppMod)+"\\N0"+cppInit, true, opts, env...)
	cfg.OnEvent = func(e dmodem.Event) {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch e.Kind {
		case dmodem.EvTest:
			c.ev = append(c.ev, e)
		case dmodem.EvConnect:
			c.online = true
		}
	}
	cfg.OnData = func(b []byte) { c.mu.Lock(); c.toGo = append(c.toGo, b...); c.mu.Unlock() }
	cfg.Log = func(f string, a ...any) {
		c.mu.Lock()
		c.goLog.WriteString(strings.TrimSpace(fmt.Sprintf(f, a...)) + "\n")
		c.mu.Unlock()
	}
	c.m = dmodem.New(cfg)
	go func() {
		buf := make([]byte, 512)
		for {
			n, err := c.p.dte.Read(buf)
			c.mu.Lock()
			c.toCpp = append(c.toCpp, buf[:n]...)
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Go modem log:\n%s", c.goLog.String())
		}
	})
	if peerSetup != nil {
		peerSetup(c.m)
	}
	if pre != nil {
		pre(c.m)
	}
	if goCalls {
		c.m.Dial()
	} else {
		c.m.Answer()
	}
	return c
}

// run runs secs of the line.
func (c *loopCall) run(secs float64) { c.until(secs, nil) }

// until runs the line until cond is true; the test fails after secs.
func (c *loopCall) until(secs float64, cond func() bool) {
	c.t.Helper()
	for range int(secs * 50) {
		c.m.Process(c.in, c.out)
		c.p.exchange(c.t, c.out, c.in)
		if cond != nil {
			c.mu.Lock()
			ok := cond()
			c.mu.Unlock()
			if ok {
				return
			}
		}
	}
	if cond != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.t.Fatalf("timeout: Go results %v, the C++ modem's DTE %q", c.ev, c.toCpp)
	}
}

// result waits for the next loop test result of the Go modem.
func (c *loopCall) result(secs float64) dmodem.Event {
	c.t.Helper()
	c.mu.Lock()
	n := len(c.ev)
	c.mu.Unlock()
	c.until(secs, func() bool { return len(c.ev) > n })
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ev[n]
}

// cppCommand escapes the C++ modem to its online command state and
// runs the command line s.
func (c *loopCall) cppCommand(s string) {
	c.run(1.2)
	c.p.dte.Write([]byte("+++"))
	c.run(1.5)
	c.mu.Lock()
	c.toCpp = c.toCpp[:0]
	c.mu.Unlock()
	c.p.dte.Write([]byte(s + "\r"))
}

// TestPeerLoop2 runs V.54's loop 2 between the Go modem and the C++
// modem: each modem asks the other for the loop, with the self-test
// (no bit errors) and with the DTE's data round the loop. V.32bis
// carries V.54's patterns in the data; V.22 and V.22bis have their own
// signals (7.1 of each).
func TestPeerLoop2(t *testing.T) {
	for _, mod := range []pump.ID{pump.V32bis, pump.V22bis, pump.V22} {
		t.Run(mod.String(), func(t *testing.T) { peerLoop2(t, mod) })
	}
}

// peerLoop2 runs the cases of TestPeerLoop2 in the modulation mod.
func peerLoop2(t *testing.T, mod pump.ID) {
	t.Run("Go asks the C++ modem, self-test", func(t *testing.T) {
		c := newLoopCall(t, mod, true, "&T4")
		if err := c.m.LoopRemote(true, false); err != nil {
			t.Fatal(err)
		}
		if e := c.result(10); e.Text != "OK" {
			t.Fatalf("loop 2 at the C++ modem: %q", e.Text)
		}
		c.run(5)
		if !c.m.LoopEnd() {
			t.Fatal("AT&T0: no result to come")
		}
		e := c.result(10)
		if e.Text != "OK" || len(e.Lines) != 1 || e.Lines[0] != "000" {
			t.Fatalf("AT&T0: %q after %q, want 000 errors", e.Text, e.Lines)
		}
		c.run(1) // (the end of TERM on its way)
		if !strings.Contains(c.p.logText(), "loop 2: over") {
			t.Errorf("the C++ modem did not leave its loop")
		}
		c.mu.Lock()
		own := strings.Contains(c.goLog.String(), "loop 2 event")
		c.mu.Unlock()
		if own != (mod != pump.V32bis) {
			t.Errorf("the pump's own loop 2 signals: %v, want them only in V.22 and V.22bis", own)
		}
	})
	t.Run("Go asks the C++ modem, data", func(t *testing.T) {
		c := newLoopCall(t, mod, false, "&T4")
		if err := c.m.LoopRemote(false, false); err != nil {
			t.Fatal(err)
		}
		if e := c.result(10); e.Text != "CONNECT" {
			t.Fatalf("loop 2 at the C++ modem: %q", e.Text)
		}
		c.run(0.5)
		msg := []byte("round the loop through the C++ modem")
		c.m.Write(msg)
		c.until(5, func() bool { return bytes.Contains(c.toGo, msg) })
		if bytes.Contains(c.toCpp, msg) {
			t.Errorf("the C++ modem's DTE got the data of the loop")
		}
	})
	t.Run("the C++ modem asks Go, self-test", func(t *testing.T) {
		c := newLoopCall(t, mod, true, "")
		c.m.SetLoopGrant(true)
		c.cppCommand("ATQ0&T7")
		c.until(10, func() bool { return strings.Contains(string(c.toCpp), "OK") })
		c.run(5)
		c.mu.Lock()
		c.toCpp = c.toCpp[:0]
		c.mu.Unlock()
		c.p.dte.Write([]byte("AT&T0\r"))
		c.until(10, func() bool { return strings.Contains(string(c.toCpp), "OK") })
		if got := string(c.toCpp); !strings.Contains(got, "000") {
			t.Fatalf("AT&T0 at the C++ modem: %q, want 000 errors", got)
		}
		c.run(1) // (the end of TERM on its way)
		c.mu.Lock()
		log := c.goLog.String()
		c.mu.Unlock()
		if !strings.Contains(log, "loop 2: the far end asks for it") || !strings.Contains(log, "loop 2: over") {
			t.Errorf("the Go modem did not loop and stop")
		}
	})
	t.Run("the C++ modem asks Go, refused", func(t *testing.T) {
		c := newLoopCall(t, mod, false, "")
		c.cppCommand("ATQ0&T7")
		c.until(10, func() bool { return strings.Contains(string(c.toCpp), "ERROR") })
	})
}
