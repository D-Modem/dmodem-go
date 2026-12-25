// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV80 makes calls in the synchronous access mode of V.80 with
// the C++ modem, each way: the transparent sub-mode (the receivers hunt
// for the SYN) and the framed sub-mode with FCS-16 and FCS-32.
func TestPeerV80(t *testing.T) {
	for _, c := range []struct {
		name  string
		mod   pump.ID
		ms    string // the modulation of the C++ modem
		crc   int
		go1   string // what the DTE of the Go modem sends
		cpp1  string // what the DTE of the C++ modem sends
		toCpp string // what the C++ modem must give its DTE
		toGo  string // what the Go modem must give its DTE
	}{
		{"transparent", pump.V22bis, "V22B", 0, "from the Go modem\x19\x5c", "from the C++ modem",
			"from the Go modem\x19\x5c\x16", "from the C++ modem\x16"},
		{"transparent-v32bis", pump.V32bis, "V32B", 0, "from the Go modem", "from the C++ modem",
			"from the Go modem\x16", "from the C++ modem\x16"},
		{"framed-fcs16", pump.V22bis, "V22B", 1, "\x19\xb1Go frame\x19\xb1", "\x19\xb1C++ frame\x19\xb1",
			"Go frame\x19\xb1", "C++ frame\x19\xb1"},
		{"framed-fcs32", pump.V22bis, "V22B", 2, "\x19\xb1Go frame\x19\xb1", "\x19\xb1C++ frame\x19\xb1",
			"Go frame\x19\xb1", "C++ frame\x19\xb1"},
	} {
		for _, goCalls := range []bool{true, false} {
			name := c.name + map[bool]string{true: "/go-calls", false: "/go-answers"}[goCalls]
			t.Run(name, func(t *testing.T) {
				role := map[bool]string{true: "answer", false: "dial"}[goCalls]
				init := "+MS=" + c.ms + ";+ES=6,0,8;+ESA=1,0,0,0," + string(rune('0'+c.crc)) + ",0,22,255"
				p := startPeer(t, role, init)
				lc := link.Config{Sync: true, SyncCfg: link.SyncConfig{TransIdle: 1, CRC: c.crc, Syn1: 0x16, Syn2: 0xff}}
				cfg := dmodem.Config{Modulation: c.mod, Link: &lc}
				r := runPeer(t, cfg, goCalls, p, []byte(c.go1), []byte(c.cpp1), 20*time.Second, 0)
				if r.goConnect == "" || r.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", r.goConnect, r.cppConnect)
				}
				// (the underrun of the receiver's own data can come
				// between the octets)
				under := []byte{link.V80EM, link.V80Under}
				toCpp, toGo := bytes.ReplaceAll(r.toCpp, under, nil), bytes.ReplaceAll(r.toGo, under, nil)
				if !bytes.Contains(toCpp, []byte(c.toCpp)) {
					t.Errorf("the C++ modem got %q, want %q", toCpp, c.toCpp)
				}
				if !bytes.Contains(toGo, []byte(c.toGo)) {
					t.Errorf("the Go modem got %q, want %q", toGo, c.toGo)
				}
			})
		}
	}
}

// TestPeerV80Retrain asks for a retrain in band (<EM><rtn>) on a V.32bis
// call in the synchronous access mode: the C++ modem reports the
// retrain of the remote to its DTE in band, and both modems give the
// rates after it (<EM><rate>).
func TestPeerV80Retrain(t *testing.T) {
	p := startPeer(t, "answer", "+MS=V32B;+ES=6,0,8")
	lc := link.Config{Sync: true, SyncCfg: link.SyncConfig{Syn1: 0xff, Syn2: 0xff}}
	cfg := dmodem.Config{Modulation: pump.V32bis, Link: &lc}
	// (the message never arrives as it is: the call runs to the limit)
	r := runPeer(t, cfg, true, p, []byte("\x19\xbdZZZ"), []byte("C++"), 25*time.Second, 0)
	if r.goConnect == "" || r.cppConnect == "" {
		t.Fatalf("no connection: Go %q, C++ %q", r.goConnect, r.cppConnect)
	}
	rate := []byte{link.V80EM, link.V80Rate}
	if !bytes.Contains(r.toCpp, []byte{link.V80EM, link.V80RTN}) || !bytes.Contains(r.toCpp, rate) {
		t.Errorf("the C++ modem got % x, want the retrain and the rates", r.toCpp)
	}
	if !bytes.Contains(r.toGo, rate) {
		t.Errorf("the Go modem got % x, want the rates", r.toGo)
	}
}
