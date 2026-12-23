// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"io"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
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
