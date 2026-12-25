// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerVARC runs V.ARC/G.711 calls between the Go modem and the C++
// modem, each way, in mu-law and in A-law, and the other modes of V.ARC:
// V.8 agrees on V.ARC, the handshake selects V.ARC/G.711 (or V.ARC/DMT
// when the C++ modem says that its line is a waveform), V.ARC/PCM locked
// (or the PCM waveform on a waveform line) for +MS=VARCP, and fitted
// V.ARC/QAM for +MS=VARCQ. Data goes both ways whole.
func TestPeerVARC(t *testing.T) {
	msgs := [2][]byte{payload(60000, 21), payload(50000, 22)}
	for _, tc := range []struct {
		name    string
		goCalls bool
		alaw    bool
		wave    bool    // the C++ modem says its line is a waveform: no G.711 modes
		id      pump.ID // the mode set at each end
	}{
		{"C++ calls Go", false, false, false, pump.VARC},
		{"Go calls C++", true, false, false, pump.VARC},
		{"A-law/C++ calls Go", false, true, false, pump.VARC},
		{"A-law/Go calls C++", true, true, false, pump.VARC},
		{"DMT/C++ calls Go", false, false, true, pump.VARC},
		{"DMT/Go calls C++", true, false, true, pump.VARC},
		{"PCM locked/C++ calls Go", false, false, false, pump.VARCP},
		{"PCM locked/Go calls C++", true, true, false, pump.VARCP},
		{"PCM waveform/C++ calls Go", false, false, true, pump.VARCP},
		{"PCM waveform/Go calls C++", true, true, true, pump.VARCP},
		{"QAM/C++ calls Go", false, false, false, pump.VARCQ},
		{"QAM/Go calls C++", true, true, false, pump.VARCQ},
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
			if tc.wave {
				env = []string{"DSP_VARC_LINE=wave"}
			}
			p := startPeerArgs(t, role, "+MS="+tc.id.String(), peerVerbose(), opts, env...)
			log, _, _ := endLog("")
			cfg := dmodem.Config{Modulation: tc.id, Automode: true, Log: log}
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

// TestPeerVARCZ checks V.ARC's compression with the C++ modem when
// neither end offers LZ (+VARCZ=1): the ends agree on V.44, the best of
// the link's methods, each way, and data goes both ways whole. (With
// the defaults, TestPeerVARC agrees on LZ.)
func TestPeerVARCZ(t *testing.T) {
	msgs := [2][]byte{payload(40000, 23), payload(30000, 24)}
	for _, goCalls := range []bool{false, true} {
		role := "dial"
		if goCalls {
			role = "answer"
		}
		p := startPeerArgs(t, role, "+MS=VARC;+VARCZ=1", peerVerbose(), nil)
		var mu sync.Mutex
		var lines []string
		log := func(f string, a ...any) {
			mu.Lock()
			lines = append(lines, fmt.Sprintf(f, a...))
			mu.Unlock()
		}
		peerSetup = func(m *dmodem.Modem) { m.S.VARCZ = 1 }
		// the link's V.42bis and V.44 each way, as the AT defaults
		lc := link.DefaultConfig()
		lc.Comp42, lc.Comp44 = 3, 3
		res := runPeer(t, dmodem.Config{Modulation: pump.VARC, Automode: true, Log: log, Link: &lc}, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
		peerSetup = nil
		if res.goConnect == "" || res.cppConnect == "" {
			t.Fatalf("Go calls %v: no connection: Go %q, C++ %q", goCalls, res.goConnect, res.cppConnect)
		}
		if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
			t.Fatalf("Go calls %v: the C++ modem received %d of %d, the Go modem %d of %d",
				goCalls, len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
		}
		mu.Lock()
		agreed := slices.Contains(lines, "VARC: compression V.44 out, V.44 in")
		mu.Unlock()
		if !agreed {
			t.Fatalf("Go calls %v: no V.44 each way", goCalls)
		}
	}
}

// TestPeerVARCOffers runs V.ARC with the C++ modem when it is offered
// in other ways, each end as the caller: beside V.34 (+VARCBIS), after
// V.8 bis (+A8E), on one pair of wires (+MS=VARC2W), and with a baud
// asked for (+VARC). Data goes both ways whole, and the Go log has the
// line that shows the way.
func TestPeerVARCOffers(t *testing.T) {
	msgs := [2][]byte{payload(30000, 25), payload(20000, 26)}
	for _, tc := range []struct {
		name string
		init string // the C++ modem's settings
		id   pump.ID
		set  func(*dmodem.Registers)
		line string // a line of the Go log
	}{
		{"VARCBIS", "+MS=V34;+VARCBIS=1", pump.V34, func(s *dmodem.Registers) { s.VARCBis = 1 }, "V34: V.8 agreed on VARC"},
		{"V.8 bis", "+MS=VARC;+A8E=1,1,0,1", pump.VARC, func(s *dmodem.Registers) { s.V8bis = true }, "V.8 next"},
		{"two wires", "+MS=VARC2W", pump.VARC, func(s *dmodem.Registers) { s.MSTwoWire = true },
			"V34: V.8 agreed on VARC (the far end set to one pair of wires)"},
		{"baud", "+MS=VARCQ;+VARC=2667", pump.VARCQ, func(s *dmodem.Registers) { s.VARCAsk = [3]int{2667, 0, 0} },
			"VARCQ: bauds asked for: 2667 out, 2667 in"},
	} {
		for _, goCalls := range []bool{false, true} {
			role := "dial"
			if goCalls {
				role = "answer"
			}
			p := startPeerArgs(t, role, tc.init, peerVerbose(), nil)
			var mu sync.Mutex
			var lines []string
			log := func(f string, a ...any) {
				mu.Lock()
				lines = append(lines, fmt.Sprintf(f, a...))
				mu.Unlock()
			}
			peerSetup = func(m *dmodem.Modem) { tc.set(&m.S) }
			res := runPeer(t, dmodem.Config{Modulation: tc.id, Automode: true, Log: log}, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
			peerSetup = nil
			if res.goConnect == "" || res.cppConnect == "" {
				t.Fatalf("%s, Go calls %v: no connection: Go %q, C++ %q", tc.name, goCalls, res.goConnect, res.cppConnect)
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Fatalf("%s, Go calls %v: the C++ modem received %d of %d, the Go modem %d of %d",
					tc.name, goCalls, len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
			mu.Lock()
			found := slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, tc.line) })
			mu.Unlock()
			if !found {
				t.Fatalf("%s, Go calls %v: no %q in the log", tc.name, goCalls, tc.line)
			}
		}
	}
}
