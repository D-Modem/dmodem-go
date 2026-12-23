// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerVFC runs V.FC calls between the Go modem and the C++ modem in
// both directions, with and without noise, and sends data both ways.
func TestPeerVFC(t *testing.T) {
	msgs := [2][]byte{payload(4000, 5), payload(3000, 6)}
	for _, tc := range []struct {
		name  string
		cpp   string // the AT commands of the C++ modem
		env   string // the C++ pump's test setting
		noise float64
		rate  string // the rate that both must show ("": any)
	}{
		{"clean", "+MS=VFC", "", 0, "26400"},
		{"noise", "+MS=VFC", "", 20, ""},
		{"noise60", "+MS=VFC", "", 60, ""},
		{"noise120", "+MS=VFC", "", 120, ""},
		// The C++ modem's limit: the Go modem takes it from the rate mask.
		{"C++ 19200", "+MS=VFC,1,2400,19200", "", 0, "19200"},
		// The C++ modem has fewer symbol rates: 3200 baud, 2400 baud.
		{"C++ 3200 baud", "+MS=VFC", "VFC_BAUDS=1f", 0, "26400"},
		{"C++ 2400 baud", "+MS=VFC", "VFC_BAUDS=01", 0, "19200"},
	} {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var env []string
				if tc.env != "" {
					env = []string{tc.env}
				}
				p := startPeerLog(t, role, tc.cpp, false, env...)
				cfg := dmodem.Config{Modulation: pump.VFC}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if !strings.Contains(res.goConnect, "VFC") || !strings.Contains(res.cppConnect, "VFC") {
					t.Errorf("want V.FC in both CONNECT lines")
				}
				if tc.rate != "" && (!strings.Contains(res.goConnect, " "+tc.rate+" ") || !strings.Contains(res.cppConnect, " "+tc.rate)) {
					t.Errorf("want the rate %s in both CONNECT lines", tc.rate)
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
