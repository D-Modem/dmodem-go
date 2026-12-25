// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerVARC runs V.ARC/G.711 calls between the Go modem and the C++
// modem, each way, in mu-law and in A-law, and V.ARC/DMT calls: V.8
// agrees on V.ARC, the handshake selects V.ARC/G.711 (or V.ARC/DMT when
// the C++ modem says that its line is a waveform), and data goes both
// ways whole.
func TestPeerVARC(t *testing.T) {
	msgs := [2][]byte{payload(60000, 21), payload(50000, 22)}
	for _, tc := range []struct {
		name    string
		goCalls bool
		alaw    bool
		dmt     bool // the C++ modem says its line is a waveform: V.ARC/DMT
	}{
		{"C++ calls Go", false, false, false},
		{"Go calls C++", true, false, false},
		{"A-law/C++ calls Go", false, true, false},
		{"A-law/Go calls C++", true, true, false},
		{"DMT/C++ calls Go", false, false, true},
		{"DMT/Go calls C++", true, false, true},
		{"PCM locked/C++ calls Go", false, false, false},
		{"PCM locked/Go calls C++", true, true, false},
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
			var env []string
			if tc.dmt {
				env = []string{"DSP_VARC_LINE=wave"}
			}
			ms, id := "+MS=VARC", pump.VARC
			if strings.HasPrefix(tc.name, "PCM locked") {
				ms, id = "+MS=VARCP", pump.VARCP
			}
			p := startPeerArgs(t, role, ms, peerVerbose(), opts, env...)
			log, _, _ := endLog("")
			cfg := dmodem.Config{Modulation: id, Automode: true, Log: log}
			if tc.alaw {
				cfg.Law = g711.ALaw
			}
			res := runPeer(t, cfg, tc.goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if res.goConnect == "" || res.cppConnect == "" {
				t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
			}
			if !strings.Contains(res.goConnect, "VARC") || !strings.Contains(res.cppConnect, "VARC") {
				t.Errorf("want V.ARC in both CONNECT lines")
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
