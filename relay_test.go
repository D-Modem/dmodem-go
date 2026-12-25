// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"bytes"
	"math"
	"testing"
)

// testRelay is one end of a relay between two modems: up after a while,
// with a window of room.
type testRelay struct {
	up     *bool
	rx, tx *[]byte // the far end's octets, and ours to it
	room   int
	over   bool
}

// State gives up after the pair's start, or over.
func (r *testRelay) State() (int, int, int) {
	switch {
	case r.over:
		return -1, 0, 0
	case *r.up:
		return 1, 9600, 9600
	}
	return 0, 0, 0
}

// Read takes the far end's octets.
func (r *testRelay) Read(b []byte) int {
	n := copy(b, *r.rx)
	*r.rx = (*r.rx)[n:]
	return n
}

// Write sends octets while the window has room.
func (r *testRelay) Write(b []byte) int {
	n := min(len(b), r.room-len(*r.tx))
	if n <= 0 {
		return 0
	}
	*r.tx = append(*r.tx, b[:n]...)
	return n
}

// TestRelay runs a relayed call between two Go modems: the caller's
// call progress hears the answer tone of the far end's gateway, both
// connect at the relay's rates, the data goes both ways through a small
// window, and the end of the relay ends the call.
func TestRelay(t *testing.T) {
	up := false
	var ab, ba []byte // a to b, b to a
	ra := &testRelay{up: &up, rx: &ba, tx: &ab, room: 16}
	rc := &testRelay{up: &up, rx: &ab, tx: &ba, room: 16}
	p := newCallPairCfg(Config{Relay: ra}, Config{Relay: rc})
	n := 0
	ok := p.run(500, func() bool {
		// the far end's answer tone on the caller's line, then the
		// relay up
		for i := range p.ci {
			p.ci[i] = int16(3000 * math.Sin(2*math.Pi*2100*float64(n)/8000))
			n++
		}
		up = n > 8000
		return p.a.State() == Online && p.c.State() == Online
	})
	if !ok {
		t.Fatalf("no connection: answerer %v, caller %v", p.a.State(), p.c.State())
	}
	if tx, rx := p.c.pump.Rates(); tx != 9600 || rx != 9600 || p.c.cur.String() != "RELAY" {
		t.Errorf("caller in %v at %d/%d", p.c.cur, tx, rx)
	}
	// every octet value, more than the window holds at once
	msg := make([]byte, 600)
	for i := range msg {
		msg[i] = byte(i)
	}
	p.c.Write(msg)
	p.a.Write([]byte("HELLO"))
	p.run(500, func() bool { return len(p.toA) >= len(msg) && len(p.toC) >= 5 })
	if !bytes.Equal(p.toA, msg) || string(p.toC) != "HELLO" {
		t.Fatalf("answerer got %q, caller got %q", p.toA, p.toC)
	}
	ra.over = true
	if !p.run(50, func() bool { return p.a.State() == Idle }) {
		t.Errorf("the end of the relay did not end the call")
	}
}
