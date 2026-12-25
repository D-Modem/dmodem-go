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

// TestPeerV91 runs V.91 calls between the Go modem and the C++ modem on
// a digital line, in both directions and in both laws: V.8 with V.91,
// INFO, the default DIL, CP, and data both ways with LAPM and V.42bis.
// With +MS=V90 the answerer offers V.91 too, so a V.91 caller gets it.
func TestPeerV91(t *testing.T) {
	msgs := [2][]byte{payload(6000, 7), payload(5000, 8)}
	for _, tc := range []struct {
		name    string
		goMod   pump.ID
		cppMS   string
		goCalls bool
		alaw    bool
	}{
		{"C++ calls Go", pump.V91, "V91", false, false},
		{"Go calls C++", pump.V91, "V91", true, false},
		{"A-law/C++ calls Go", pump.V91, "V91", false, true},
		{"A-law/Go calls C++", pump.V91, "V91", true, true},
		{"C++ V91 calls Go V90", pump.V90, "V91", false, false},
		{"Go V91 calls C++ V90", pump.V91, "V90", true, false},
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
			p := startPeerArgs(t, role, "+MS="+tc.cppMS, peerVerbose(), opts)
			log, _, _ := endLog("")
			cfg := dmodem.Config{Modulation: tc.goMod, Automode: true, Log: log}
			if tc.alaw {
				cfg.Law = g711.ALaw
			}
			res := runPeer(t, cfg, tc.goCalls, p, msgs[0], msgs[1], 60*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if res.goConnect == "" || res.cppConnect == "" {
				t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
			}
			if !strings.Contains(res.goConnect, "V91") || !strings.Contains(res.cppConnect, "V91") {
				t.Errorf("want V.91 in both CONNECT lines")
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

// TestPeerV91Escape runs a V.91 call in which the Go modem sends
// nothing in V.91: the C++ modem gets no INFO' in 1.5 s, and both go to
// V.34 from phase 2 (8.3/V.91).
func TestPeerV91Escape(t *testing.T) {
	// (the hook is global: no other V.91 test runs at the same time)
	hooks.V91.Mute = [2]bool{true, true}
	defer func() { hooks.V91.Mute = [2]bool{} }()
	msgs := [2][]byte{payload(3000, 9), payload(2000, 10)}
	p := startPeerArgs(t, "dial", "+MS=V91", peerVerbose(), nil)
	log, _, escaped := endLog("V.91 does not work, V.34")
	cfg := dmodem.Config{Modulation: pump.V91, Automode: true, Log: log}
	res := runPeer(t, cfg, false, p, msgs[0], msgs[1], 60*time.Second, 0)
	t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
	if !escaped() {
		t.Errorf("the Go modem did not go to V.34")
	}
	if !strings.Contains(res.goConnect, "V34") || !strings.Contains(res.cppConnect, "V34") {
		t.Errorf("want V.34 in both CONNECT lines")
	}
	if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
		t.Errorf("data: the C++ modem received %d of %d bytes, the Go modem %d of %d",
			len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
	}
}
