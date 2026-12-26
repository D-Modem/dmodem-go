// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestEvDial checks that a call that the network dials asks the host
// for the call with the digits up to a ';', then the new digits of
// DialMore, and that DialFailed ends it with BUSY.
func TestEvDial(t *testing.T) {
	var dials []string
	var end string
	m := New(Config{OnEvent: func(e Event) {
		switch e.Kind {
		case EvDial:
			dials = append(dials, e.Text)
		case EvDisconnect:
			end = e.Text
		}
	}})
	defer m.Close()
	in, out := make([]int16, 160), make([]int16, 160)
	m.S.Dial = DialSettings{Number: "5551234;"}
	m.Dial()
	for range 5 {
		m.Process(in, out)
	}
	if len(dials) != 1 || dials[0] != "5551234" {
		t.Fatalf("EvDial %q", dials)
	}
	if !m.DialMore("99") {
		t.Fatal("DialMore: no held call")
	}
	if len(dials) != 2 || dials[1] != "99" {
		t.Fatalf("EvDial after DialMore %q", dials)
	}
	if !m.DialFailed(pump.Busy) || end != "BUSY" {
		t.Fatalf("DialFailed: end %q", end)
	}
	m.Process(in, out)
	if m.DialFailed(pump.Busy) {
		t.Error("DialFailed with no call progress")
	}
}

// TestEvDialAnalog checks that a modem that dials itself does not ask
// the host.
func TestEvDialAnalog(t *testing.T) {
	asked := false
	m := New(Config{OnEvent: func(e Event) { asked = asked || e.Kind == EvDial }})
	defer m.Close()
	m.S.Dial = DialSettings{Number: "5551234", Analog: true}
	m.Dial()
	m.Process(make([]int16, 160), make([]int16, 160))
	if asked {
		t.Error("EvDial on an analogue line")
	}
}
