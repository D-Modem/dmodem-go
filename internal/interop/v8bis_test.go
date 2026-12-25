// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV8bis runs V.8 bis before V.8 between the Go modem and the C++
// modem (+A8E=1,1,0,1 on both), each side calling: the answerer's MRe,
// the caller's CRd, the CL, the MS and ACK(1), then V.34. The log of the
// Go modem must show the data mode chosen by V.8 bis.
func TestPeerV8bis(t *testing.T) {
	msgs := [2][]byte{payload(2000, 1), payload(1500, 2)}
	for _, goCalls := range []bool{true, false} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var log strings.Builder
			peerSetup = func(m *dmodem.Modem) { m.S.V8bis = true }
			defer func() { peerSetup = nil }()
			p := startPeer(t, role, "+MS=V34;+A8E=1,1,0,1")
			cfg := dmodem.Config{Modulation: pump.V34, Automode: true, Log: func(f string, a ...any) {
				mu.Lock()
				log.WriteString(fmt.Sprintf(f, a...) + "\n")
				mu.Unlock()
			}}
			res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "V34") || !strings.Contains(res.cppConnect, "V34") {
				t.Fatalf("want V.34 in both CONNECT lines")
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("C++ got %d of %d bytes, Go got %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(log.String(), "V8BIS: mode 1 chosen") {
				t.Errorf("V.8 bis chose no mode in the Go modem")
			}
		})
	}
}

// TestPeerV8bisASVD runs V.8 bis with ASVD offered (+ASVD=1) between the
// Go modem and the C++ modem, each side calling: the caller's MS asks
// for ASVD, the ACK(1), then V.61's own start-up in place of V.8. The
// data goes both ways in V.61.
func TestPeerV8bisASVD(t *testing.T) {
	msgs := [2][]byte{payload(1500, 3), payload(1200, 4)}
	for _, goCalls := range []bool{true, false} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var log strings.Builder
			peerSetup = func(m *dmodem.Modem) { m.S.V8bis, m.S.ASVD = true, true }
			defer func() { peerSetup = nil }()
			p := startPeer(t, role, "+MS=V34;+A8E=1,1,0,1;+ASVD=1")
			cfg := dmodem.Config{Modulation: pump.V34, Automode: true, Log: func(f string, a ...any) {
				mu.Lock()
				log.WriteString(fmt.Sprintf(f, a...) + "\n")
				mu.Unlock()
			}}
			res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "61") || !strings.Contains(res.cppConnect, "V61") {
				t.Fatalf("want V.61 in both CONNECT lines")
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("C++ got %d of %d bytes, Go got %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(log.String(), "V8BIS: mode 3 chosen") {
				t.Errorf("V.8 bis chose no ASVD in the Go modem")
			}
		})
	}
}
