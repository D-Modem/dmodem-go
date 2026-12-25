// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
)

// noReply is the line of the remote feature upgrade against a modem
// that is not a Courier.
const noReply = `+X2UP: NO REPLY,""`

// TestPeerX2UP makes LAPM calls in which one side is the host of the
// remote feature upgrade (+X2UP=1) and the other is not a Courier: the
// UI frames of the host go through the link of the other modem, which
// passes them over, and after its asks the host reports NO REPLY. The
// text goes both ways during the exchange.
func TestPeerX2UP(t *testing.T) {
	msg := [2][]byte{[]byte("From the Go modem during x2up."), []byte("From the C++ modem during x2up.")}
	t.Run("cpp-host", func(t *testing.T) {
		p := startPeer(t, "dial", "+X2UP=1")
		lc := link.DefaultConfig()
		peerWait = func(toCpp []byte) bool { return bytes.Contains(toCpp, []byte(noReply)) }
		defer func() { peerWait = nil }()
		r := runPeer(t, dmodem.Config{Link: &lc}, false, p, msg[0], msg[1], 40*time.Second, 0)
		if r.goConnect == "" || r.cppConnect == "" {
			t.Fatalf("no connection: Go %q, C++ %q", r.goConnect, r.cppConnect)
		}
		if !bytes.Contains(r.toCpp, msg[0]) || !bytes.Contains(r.toGo, msg[1]) {
			t.Errorf("the text did not go both ways: to C++ %q, to Go %q", r.toCpp, r.toGo)
		}
		if !bytes.Contains(r.toCpp, []byte(noReply)) {
			t.Errorf("C++ reports %q, want %q", r.toCpp, noReply)
		}
	})
	t.Run("go-host", func(t *testing.T) {
		p := startPeer(t, "answer", "")
		lc := link.DefaultConfig()
		lc.UsrFeature = link.UsrQuery
		var lines []string
		cfg := dmodem.Config{Link: &lc, OnEvent: func(e dmodem.Event) {
			if e.Kind == dmodem.EvX2UP {
				lines = append(lines, e.Text)
			}
		}}
		peerWait = func([]byte) bool { return len(lines) > 0 }
		defer func() { peerWait = nil }()
		r := runPeer(t, cfg, true, p, msg[0], msg[1], 40*time.Second, 0)
		if r.goConnect == "" || r.cppConnect == "" {
			t.Fatalf("no connection: Go %q, C++ %q", r.goConnect, r.cppConnect)
		}
		if !bytes.Contains(r.toCpp, msg[0]) || !bytes.Contains(r.toGo, msg[1]) {
			t.Errorf("the text did not go both ways: to C++ %q, to Go %q", r.toCpp, r.toGo)
		}
		if len(lines) != 1 || lines[0] != noReply {
			t.Errorf("Go reports %q, want %q", lines, noReply)
		}
	})
}
