// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"strconv"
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
			if !strings.Contains(log.String(), "V8BIS: data chosen") {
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
			if !strings.Contains(log.String(), "V8BIS: ASVD chosen") {
				t.Errorf("V.8 bis chose no ASVD in the Go modem")
			}
		})
	}
}

// TestPeerDSVD runs V.70's DSVD between the Go modem and the C++ modem
// (+A8E=1,1,0,1 and +DSVD=1 on both), each side calling, with and
// without a voice path: V.8 bis chooses DSVD, V.34 connects, and the
// link is the multiplexer of V.76. The answerer (the initiator) opens
// the data channel, and with voice paths the voice channel (G.729 Annex
// A): each side hears the tone of the other. The text goes both ways.
func TestPeerDSVD(t *testing.T) {
	for _, voice := range []bool{false, true} {
		for _, goCalls := range []bool{true, false} {
			name := "C++ calls"
			if goCalls {
				name = "Go calls"
			}
			if voice {
				name += ", voice"
			}
			t.Run(name, func(t *testing.T) {
				var opts []string
				gv := &toneVoice{hz: 440}
				if voice {
					opts = []string{"-V", "700,440"}
				}
				peerSetup = func(m *dmodem.Modem) { m.S.V8bis, m.S.DSVD = true, true }
				defer func() { peerSetup = nil }()
				c := newPeerCallWith(t, pump.V34, pump.V34, goCalls, `\N3+A8E=1,1,0,1;+DSVD=1`, opts, func(cfg *dmodem.Config) {
					cfg.Link = nil
					if voice {
						cfg.Voice = gv
					}
				})
				c.until(60, func() bool { return c.online && c.p.connectLine() != "" })
				t.Logf("C++: %s", c.p.connectLine())
				for _, want := range []string{"V8BIS: DSVD chosen", "V.8 bis: DSVD (V.70)", "v76: DLCI 0 in: OpenLogicalChannel"} {
					if !strings.Contains(c.goLog.String(), want) {
						t.Errorf("not in the Go log: %q", want)
					}
				}
				c.m.Write([]byte("hello C++\r\n"))
				c.until(10, func() bool { return strings.Contains(string(c.toCpp), "hello C++") })
				c.p.dte.Write([]byte("hello Go\r\n"))
				c.until(10, func() bool { return strings.Contains(string(c.toGo), "hello Go") })
				if !voice {
					return
				}
				c.run(3)
				if !gv.open || !strings.Contains(c.p.logText(), "VOICE ON") {
					t.Fatalf("voice open: Go %v, C++ %v", gv.open, strings.Contains(c.p.logText(), "VOICE ON"))
				}
				if s := gv.share(700); s < 0.85 {
					t.Errorf("Go hears the C++ tone at %.3f", s)
				}
				m := earRe.FindAllStringSubmatch(c.p.logText(), -1)
				if len(m) == 0 {
					t.Fatalf("no EAR report of the C++ peer")
				}
				if s, _ := strconv.ParseFloat(m[len(m)-1][1], 64); s < 0.85 {
					t.Errorf("C++ hears the Go tone at %.3f", s)
				}
			})
		}
	}
}
