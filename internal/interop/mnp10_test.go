// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerMNP10 runs MNP 10 calls between the Go modem and the C++
// modem: the LRs must agree MNP 10 with the extension of D-Modem. With
// *H2 the caller starts at V.32bis 4800 bit/s, and MNP 10 must climb a
// rung with a rate renegotiation that both sides take. With *H1 it
// starts at V.22, and the climb to V.22bis is the start-up of a new
// pump on both sides. With -K1 at both ends (V.42 with MNP 10 offered
// in its XID), the call changes from V.42 to MNP 10. Then text must go
// both ways.
func TestPeerMNP10(t *testing.T) {
	cases := []struct {
		name    string
		goCalls bool
		h       int    // the caller starts with *H1 or *H2
		upgrade bool   // -K1 at both ends, from V.42
		goLog   string // in the log of the Go modem
		cppLog  string // in the log of the C++ modem
	}{
		{"agree/Go calls C++", true, 0, false, "mnp10: agreed: ", "mnp10: agreed: "},
		{"agree/C++ calls Go", false, 0, false, "mnp10: agreed: ", "mnp10: agreed: "},
		{"climb from 4800/Go calls C++", true, 2, false, "mnp10: shifted to V.32bis 7200", "mnp10: shifted to V.32bis 7200"},
		{"climb from 4800/C++ calls Go", false, 2, false, "mnp10: shifted to V.32bis 7200", "mnp10: shifted to V.32bis 7200"},
		// (a new pump: the start-up of V.22bis after V.22)
		{"climb from V22/Go calls C++", true, 1, false, "mnp10: shifted to V.22bis 2400", "mnp10: shifted to V.22bis 2400"},
		{"climb from V22/C++ calls Go", false, 1, false, "mnp10: shifted to V.22bis 2400", "mnp10: shifted to V.22bis 2400"},
		{"upgrade/Go calls C++", true, 0, true, "mnp: upgraded from V.42 (initiator)", "mnp: upgraded from V.42 (responder)"},
		{"upgrade/C++ calls Go", false, 0, true, "mnp: upgraded from V.42 (responder)", "mnp: upgraded from V.42 (initiator)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cppInit, cppMod := "\\N5", pump.V32bis
			if tc.h == 1 && tc.goCalls {
				// (the answerer of V.34 falls back to V.22 in
				// automode)
				cppMod = pump.V34
			}
			if tc.h != 0 && !tc.goCalls {
				cppInit += fmt.Sprintf("*H%d", tc.h)
			}
			if tc.upgrade {
				cppInit = "\\N3-K1"
			}
			c := newPeerCallPre(t, pump.V32bis, cppMod, tc.goCalls, cppInit, nil, func(cfg *dmodem.Config) {
				lc := link.DefaultConfig()
				lc.EC, lc.MNP, lc.MNPFirst, lc.MNP10 = false, true, true, true
				if tc.upgrade {
					lc.EC, lc.MNPFirst, lc.MNP10Upgrade = true, false, true
				}
				cfg.Link = &lc
				cfg.Automode = tc.h == 1
			}, func(m *dmodem.Modem) {
				if tc.goCalls {
					m.S.MNP10Start = tc.h
				}
			})
			c.until(60, func() bool { return c.online && c.p.connectLine() != "" })
			c.until(90, func() bool {
				return strings.Contains(c.goLog.String(), tc.goLog) && strings.Contains(c.p.logText(), tc.cppLog)
			})
			c.run(2)
			c.m.Write([]byte("after the shift\r\n"))
			c.until(20, func() bool { return strings.Contains(string(c.toCpp), "after the shift") })
			c.p.dte.Write([]byte("back from C++\r\n"))
			c.until(20, func() bool { return strings.Contains(string(c.toGo), "back from C++") })
			if testing.Verbose() {
				for _, l := range strings.Split(c.goLog.String()+c.p.logText(), "\n") {
					if strings.Contains(l, "mnp10") || strings.Contains(l, "MNP 10") || strings.Contains(l, "connect") {
						t.Log(l)
					}
				}
			}
			if c.p.hungUp() {
				t.Error("the C++ modem hung up")
			}
		})
	}
}
