// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerZyX makes calls in ZyXEL's ZyX modes with the C++ modem, in
// both directions: +MS=ZYX on a clean and a noisy line, and the peer
// markers of S115 1 between ZyX and V.32bis. LAPM sends again what was
// lost, so the data must arrive whole. The cases run one by one: they
// set the Go modem's S115.
func TestPeerZyX(t *testing.T) {
	msgs := [2][]byte{payload(4000, 5), payload(4000, 6)}
	cases := []struct {
		name  string
		id    pump.ID
		peer  bool   // S115 1 on the Go modem
		cpp   string // the C++ modem's commands
		noise float64
		rate  int
	}{
		{"ZyX", pump.ZyX, false, "+MS=ZYX", 0, 19200},
		{"ZyX noise 95", pump.ZyX, false, "+MS=ZYX", 95, 16800},
		{"ZyX max 9600", pump.ZyX, false, "+MS=ZYX,1,7200,9600", 0, 9600},
		// The markers: both sides send them and go to ZyX; without the
		// C++ modem's, V.32bis.
		{"markers", pump.ZyX, true, "+MS=V32B;S115=1", 20, 19200},
		{"Go markers only", pump.ZyX, true, "+MS=V32B", 20, 14400},
		{"C++ markers only", pump.V32bis, false, "+MS=ZYX;S115=1", 20, 14400},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				p := startPeer(t, role, tc.cpp)
				peerSetup = func(m *dmodem.Modem) { m.S.ZyxPeer = tc.peer }
				defer func() { peerSetup = nil }()
				cfg := dmodem.Config{Modulation: tc.id}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if r := fmt.Sprint(tc.rate); !strings.Contains(res.goConnect, " "+r+" ") || !strings.Contains(res.cppConnect, " "+r) {
					t.Errorf("want the rate %s in both CONNECT lines", r)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) {
					t.Errorf("the C++ modem received %d bytes, want %d", len(res.toCpp), len(msgs[0]))
				}
				if !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("the Go modem received %d bytes, want %d", len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}
