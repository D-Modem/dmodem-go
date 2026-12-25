// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerK56 runs K56flex calls between the Go modem and the C++ modem
// on a digital line, in both directions and in both laws: V.8bis, V.8
// for V.34, phase 2 with INFO1 marked, the PCM training down and V.34
// up, and data both ways with LAPM and V.42bis.
func TestPeerK56(t *testing.T) {
	msgs := [2][]byte{payload(6000, 11), payload(5000, 12)}
	for _, tc := range []struct {
		name    string
		goCalls bool
		alaw    bool
	}{
		{"C++ calls Go", false, false},
		{"Go calls C++", true, false},
		{"A-law/C++ calls Go", false, true},
		{"A-law/Go calls C++", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			role := "dial"
			if tc.goCalls {
				role = "answer"
			}
			var opts []string
			if tc.alaw {
				opts = []string{"-a"}
			}
			p := startPeerArgs(t, role, "+MS=K56", peerVerbose(), opts)
			log, _, _ := endLog("")
			cfg := dmodem.Config{Modulation: pump.K56, Automode: true, Log: log}
			if tc.alaw {
				cfg.Law = g711.ALaw
			}
			res := runPeer(t, cfg, tc.goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if res.goConnect == "" || res.cppConnect == "" {
				t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
			}
			if !strings.Contains(res.goConnect, "K56") || !strings.Contains(res.cppConnect, "K56") {
				t.Errorf("want K56flex in both CONNECT lines")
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

// TestPeerK56Reneg runs K56flex calls in which one end renegotiates the
// downstream rate during the data, as each side (the Go modem with its
// hooks, the C++ modem with DSP_K56_RENEG): the data on both ways must
// get through it whole.
func TestPeerK56Reneg(t *testing.T) {
	msgs := [2][]byte{payload(30000, 13), payload(40000, 14)}
	for _, tc := range []struct {
		name    string
		goCalls bool
		goSide  bool // the Go modem renegotiates, else the C++ modem
	}{
		{"C++ analogue modem renegotiates", false, false},
		{"Go digital modem renegotiates", false, true},
		{"C++ digital modem renegotiates", true, false},
		{"Go analogue modem renegotiates", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role := "dial"
			side := 0
			if tc.goCalls {
				role, side = "answer", 1
			}
			var env []string
			if tc.goSide {
				hooks.K56.RenegMs[side], hooks.K56.RenegTo = 1500, 10
				defer func() { hooks.K56.RenegMs, hooks.K56.RenegTo = [2]int{}, 0 }()
			} else {
				env = []string{"DSP_K56_RENEG=1500:10"}
			}
			p := startPeerArgs(t, role, "+MS=K56", peerVerbose(), nil, env...)
			log, _, seen := endLog("K56flex renegotiated")
			cfg := dmodem.Config{Modulation: pump.K56, Automode: true, Log: log}
			res := runPeer(t, cfg, tc.goCalls, p, msgs[0], msgs[1], 120*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "K56") || !strings.Contains(res.cppConnect, "K56") {
				t.Fatalf("no K56flex connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
			}
			if !seen() {
				t.Errorf("no renegotiation")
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
