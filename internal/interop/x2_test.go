// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/pump"
)

// x2Case is a call of x2 between the Go modem and the C++ modem.
type x2Case struct {
	name    string
	goCalls bool
	alaw    bool
	sym     bool     // symmetric x2, else the server and the client
	env     []string // the C++ modem's environment
	goReneg bool     // the Go client renegotiates
	seen    string   // a line of the Go modem's log that must come
}

// runX2 runs the call of tc with the payloads msgs, and checks the data
// both ways.
func runX2(t *testing.T, tc x2Case, msgs [2][]byte) {
	role := "dial"
	if tc.goCalls {
		role = "answer"
	}
	var opts []string
	if tc.alaw {
		opts = []string{"-a"}
	}
	env := tc.env
	if !tc.sym {
		hooks.X2.NoSym = true
		env = append(env, "DSP_X2S=0")
	}
	if tc.goReneg {
		hooks.X2.ClientRenegMs, hooks.X2.ClientDown = 1500, 8
	}
	defer func() {
		h := &hooks.X2
		h.NoSym, h.ClientRenegMs, h.ClientDown = false, 0, 0
	}()
	p := startPeerArgs(t, role, "+MS=X2", peerVerbose(), opts, env...)
	log, _, seen := endLog(tc.seen)
	cfg := dmodem.Config{Modulation: pump.X2, Automode: true, Log: log}
	if tc.alaw {
		cfg.Law = g711.ALaw
	}
	res := runPeer(t, cfg, tc.goCalls, p, msgs[0], msgs[1], 120*time.Second, 0)
	t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
	if res.goConnect == "" || res.cppConnect == "" {
		t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
	}
	if tc.seen != "" && !seen() {
		t.Errorf("no %q in the Go modem's log", tc.seen)
	}
	if !bytes.Equal(res.toCpp, msgs[0]) {
		t.Errorf("the C++ modem received %d bytes, want %d", len(res.toCpp), len(msgs[0]))
	}
	if !bytes.Equal(res.toGo, msgs[1]) {
		t.Errorf("the Go modem received %d bytes, want %d", len(res.toGo), len(msgs[1]))
	}
}

// TestPeerX2 runs x2 calls between the Go modem and the C++ modem on a
// digital line, in both directions and in both laws: the server's PCM
// training down and V.34 up, then data both ways with LAPM and V.42bis;
// and symmetric x2 at 64000 bit/s both ways. (The cases set the test
// switches of x2: they do not run in parallel.)
func TestPeerX2(t *testing.T) {
	msgs := [2][]byte{payload(6000, 21), payload(5000, 22)}
	for _, tc := range []x2Case{
		{name: "C++ client calls the Go server", seen: "x2 connect"},
		{name: "Go client calls the C++ server", goCalls: true, seen: "x2 connect"},
		{name: "A-law/C++ client calls the Go server", alaw: true, seen: "x2 connect"},
		{name: "A-law/Go client calls the C++ server", goCalls: true, alaw: true, seen: "x2 connect"},
		{name: "symmetric/C++ calls Go", sym: true, seen: "symmetric x2 connect 64000/64000"},
		{name: "symmetric/Go calls C++", goCalls: true, sym: true, seen: "symmetric x2 connect 64000/64000"},
	} {
		t.Run(tc.name, func(t *testing.T) { runX2(t, tc, msgs) })
	}
}

// TestPeerX2Reneg runs x2 calls in which the client renegotiates the
// downstream rate during the data (the C++ client with DSP_X2C_RENEG,
// the Go client with its hooks): the data both ways must get through
// it whole.
func TestPeerX2Reneg(t *testing.T) {
	msgs := [2][]byte{payload(30000, 23), payload(40000, 24)}
	for _, tc := range []x2Case{
		{name: "C++ client renegotiates", env: []string{"DSP_X2C_RENEG=1500", "DSP_X2C_DOWN=8"},
			seen: "x2 renegotiated"},
		{name: "Go client renegotiates", goCalls: true, goReneg: true, seen: "x2: down 46666 from here"},
	} {
		t.Run(tc.name, func(t *testing.T) { runX2(t, tc, msgs) })
	}
}
