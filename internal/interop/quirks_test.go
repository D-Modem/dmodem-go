// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// logLines returns a log function that keeps the lines, and a function
// that tells whether a kept line has a text.
func logLines() (func(f string, a ...any), func(s string) bool) {
	var mu sync.Mutex
	var lines []string
	log := func(f string, a ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(f, a...))
		mu.Unlock()
	}
	has := func(s string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, l := range lines {
			if strings.Contains(l, s) {
				return true
			}
		}
		return false
	}
	return log, has
}

// v34Call runs one V.34 call between the Go modem and the C++ modem p
// and checks that both connect in V.34 and that the data arrives.
//
//   - cfg: the configuration of the Go modem.
//   - goCalls: the Go modem dials; else it answers.
func v34Call(t *testing.T, cfg dmodem.Config, goCalls bool, p *peer) {
	t.Helper()
	msgs := [2][]byte{payload(3000, 1), payload(2000, 2)}
	res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 0)
	t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
	if !strings.Contains(res.goConnect, "V34") || !strings.Contains(res.cppConnect, "V34") {
		t.Fatalf("no V.34 connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
	}
	if string(res.toCpp) != string(msgs[0]) || string(res.toGo) != string(msgs[1]) {
		t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
	}
}

// TestPeerQuirkFritzBox runs V.34 calls with the FRITZ!Box quirk at the
// answerer, which then sends ANSam at 2090 Hz: the C++ modem calls the
// Go modem (AT+QRK), and the Go modem calls the C++ modem
// (DMODEM_QUIRKS). The caller must take the ANSam, and the call must
// connect in V.34.
func TestPeerQuirkFritzBox(t *testing.T) {
	t.Run("C++ calls Go", func(t *testing.T) {
		p := startPeer(t, "dial", "+MS=V34")
		log, has := logLines()
		peerSetup = func(m *dmodem.Modem) { m.S.Quirks = pump.QuirkFritzBox }
		defer func() { peerSetup = nil }()
		v34Call(t, dmodem.Config{Modulation: pump.V34, Automode: true, Log: log}, false, p)
		if !has("ANSam at 2090 Hz") {
			t.Errorf("the Go modem did not send ANSam at 2090 Hz")
		}
	})
	t.Run("Go calls C++", func(t *testing.T) {
		p := startPeer(t, "answer", "+MS=V34", "DMODEM_QUIRKS=fritzbox")
		v34Call(t, dmodem.Config{Modulation: pump.V34, Automode: true}, true, p)
	})
}

// TestPeerV34EarlyL1 has the C++ answerer send L1 after 290 ms of tone
// A, with no A-bar and no wait for our B-bar (DSP_V34_EARLY_L1, as a
// USR 5637 does after phase 2's INFO0 recovery). The Go caller must
// take that L1 with no retrain, and the call must connect in V.34.
func TestPeerV34EarlyL1(t *testing.T) {
	p := startPeer(t, "answer", "+MS=V34", "DSP_V34_EARLY_L1=290")
	log, has := logLines()
	v34Call(t, dmodem.Config{Modulation: pump.V34, Automode: true, Log: log}, true, p)
	if !has("before the answer to our B-bar") {
		t.Errorf("the Go modem did not take the early L1")
	}
	if has("no L1") {
		t.Errorf("the Go modem retrained for no L1")
	}
}
