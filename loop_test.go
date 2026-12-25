// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestLoop3 runs loop 3 on each pump of the leased line: the self-test
// (OK when the pump is up, then no bit errors at its end) and the DTE's
// data round the loop (CONNECT, the data back). Loop 3 needs a leased
// line.
func TestLoop3(t *testing.T) {
	for _, id := range []pump.ID{pump.V29, pump.V33, pump.V27ter, pump.V26, pump.Bell201, pump.Bell208} {
		t.Run(id.String(), func(t *testing.T) {
			var ev []Event
			var got []byte
			m := New(Config{Modulation: id, OnEvent: func(e Event) { ev = append(ev, e) },
				OnData: func(b []byte) { got = append(got, b...) }})
			in, out := make([]int16, 160), make([]int16, 160)
			run := func(n int, done func() bool) bool {
				for range n {
					m.Process(in, out)
					for _, s := range out {
						if s != 0 {
							t.Fatal("loop 3 sends to the line")
						}
					}
					if done() {
						return true
					}
				}
				return false
			}
			if m.LoopLocal3(true, false) == nil {
				t.Fatal("loop 3 without a leased line")
			}
			m.S.Leased = true

			// The self-test: OK, then the bit errors and OK.
			if err := m.LoopLocal3(true, false); err != nil {
				t.Fatal(err)
			}
			if !run(250, func() bool { return len(ev) > 0 }) || ev[0].Kind != EvTest || ev[0].Text != "OK" {
				t.Fatalf("self-test start: %+v", ev)
			}
			run(100, func() bool { return false })
			if !m.LoopEnd() {
				t.Fatal("no result to come")
			}
			if len(ev) < 2 || ev[1].Kind != EvTest || ev[1].Text != "OK" || len(ev[1].Lines) != 1 || ev[1].Lines[0] != "000" {
				t.Fatalf("self-test end: %+v", ev)
			}
			if m.State() != Idle {
				t.Fatalf("state %v after the test", m.State())
			}

			// The DTE's data round the loop.
			ev = nil
			if err := m.LoopLocal3(false, false); err != nil {
				t.Fatal(err)
			}
			if !run(250, func() bool { return len(ev) > 0 }) || ev[0].Kind != EvConnect {
				t.Fatalf("loop start: %+v", ev)
			}
			m.Write([]byte("round the loop\r\n"))
			if !run(100, func() bool { return strings.Contains(string(got), "round the loop") }) {
				t.Fatalf("got %q", got)
			}
			m.LoopEnd()
			if m.State() != Idle {
				t.Fatalf("state %v after the test", m.State())
			}
		})
	}
}
