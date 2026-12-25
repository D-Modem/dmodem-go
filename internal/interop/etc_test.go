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

// TestPeerETC makes ETC calls with the C++ modem: each side with the
// settings of AT&F5 (the cellular side: the transmit filter, V.32bis,
// V.42 with N401 64 and T401 3 s) against the other with those of
// AT&F6 (the landline side, 6.6 dB lower). The text goes both ways.
func TestPeerETC(t *testing.T) {
	msg := [2][]byte{[]byte("From the Go modem over ETC."), []byte("From the C++ modem over ETC.")}
	for _, c := range []struct {
		name    string
		goCalls bool
		goETC   int    // S116 of the Go modem
		cpp     string // the profile of the C++ modem
	}{
		{"go-cellular-calls", true, 0xEE, "&F6+MS=V32B"},
		{"go-landline-answers", false, 0xB0, "&F5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			role := map[bool]string{true: "answer", false: "dial"}[c.goCalls]
			p := startPeer(t, role, c.cpp)
			lc := link.DefaultConfig()
			lc.TxInfo, lc.RxInfo, lc.T401s = 64, 64, 3
			cfg := dmodem.Config{Modulation: pump.V32bis, Automode: true, Link: &lc}
			peerSetup = func(m *dmodem.Modem) { m.S.ETC = c.goETC }
			defer func() { peerSetup = nil }()
			r := runPeer(t, cfg, c.goCalls, p, msg[0], msg[1], 30*time.Second, 0)
			if r.goConnect == "" || r.cppConnect == "" {
				t.Fatalf("no connection: Go %q, C++ %q", r.goConnect, r.cppConnect)
			}
			if !bytes.Contains(r.toCpp, msg[0]) || !bytes.Contains(r.toGo, msg[1]) {
				t.Errorf("the text did not go both ways: to C++ %q, to Go %q", r.toCpp, r.toGo)
			}
			t.Logf("Go %q, C++ %q", r.goConnect, r.cppConnect)
		})
	}
}
