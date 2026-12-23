// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"io"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestAnswerDial connects two modems through G.711 octets, as a PBX
// gives them, and reads the data with Read from another goroutine. The
// link has V.42 and V.42bis, and the hang-up of the caller releases it.
func TestAnswerDial(t *testing.T) {
	var events []Event
	a := New(Config{Law: g711.ALaw, OnEvent: func(e Event) { events = append(events, e) }})
	c := New(Config{Law: g711.ALaw})
	a.Answer()
	c.Dial()
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		var s []byte
		for len(s) < 5 {
			n, err := a.Read(buf)
			if err != nil {
				got <- "error: " + err.Error()
				return
			}
			s = append(s, buf[:n]...)
		}
		got <- string(s)
	}()
	ai, ao := make([]byte, 160), make([]byte, 160)
	ci, co := make([]byte, 160), make([]byte, 160)
	for i := range ai {
		ai[i], ci[i] = 0xD5, 0xD5 // A-law silence
	}
	sent := false
	for f := 0; f < 1000; f++ {
		a.ProcessG711(ai, ao)
		c.ProcessG711(ci, co)
		copy(ai, co)
		copy(ci, ao)
		if !sent && a.State() == Online && c.State() == Online {
			sent = true
			c.Write([]byte("HELLO"))
		}
		select {
		case s := <-got:
			if s != "HELLO" {
				t.Fatalf("got %q", s)
			}
			if len(events) == 0 || events[0].Kind != EvConnect || events[0].Text != "CONNECT 2400 V22bis LAPM V42bis" {
				t.Fatalf("events %+v", events)
			}
			c.Hangup()
			for range 100 {
				a.ProcessG711(ai, ao)
				c.ProcessG711(ci, co)
				copy(ai, co)
				copy(ci, ao)
			}
			if a.State() != Idle {
				t.Fatalf("answerer state %v after the caller hung up", a.State())
			}
			// Data that came before the end can be read; then io.EOF.
			var err error
			for range 1000 {
				if _, err = a.Read(make([]byte, 64)); err != nil {
					break
				}
			}
			if err != io.EOF {
				t.Fatalf("Read after the call: %v", err)
			}
			return
		default:
		}
	}
	t.Fatal("no data")
}

// TestAutomode checks the V.32bis fallback: an answerer and a caller
// with V.32bis and Automode connect at V.22bis to a V.22bis modem, and
// two V.32bis modems with Automode connect at 14400 bit/s.
func TestAutomode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		a, c   pump.ID
		expect string
	}{
		{"answerer falls back", pump.V32bis, pump.V22bis, "CONNECT 2400 V22bis"},
		{"caller falls back", pump.V22bis, pump.V32bis, "CONNECT 2400 V22bis"},
		{"both V.32bis", pump.V32bis, pump.V32bis, "CONNECT 14400 V32bis"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var text string
			a := New(Config{Modulation: tc.a, Automode: true, OnEvent: func(e Event) {
				if e.Kind == EvConnect {
					text = e.Text
				}
			}})
			c := New(Config{Modulation: tc.c, Automode: true})
			a.Answer()
			c.Dial()
			ai, ao := make([]int16, 160), make([]int16, 160)
			ci, co := make([]int16, 160), make([]int16, 160)
			for f := 0; f < 50*40 && text == ""; f++ {
				a.Process(ai, ao)
				c.Process(ci, co)
				copy(ai, co)
				copy(ci, ao)
			}
			if !strings.HasPrefix(text, tc.expect) {
				t.Fatalf("answerer: %q, want %q", text, tc.expect)
			}
		})
	}
}
