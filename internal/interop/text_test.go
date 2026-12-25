// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerText runs the text telephones between the Go modem and the
// C++ modem: each mode against itself in both directions, the
// automoding of V.18 (Go and C++) calling each mode of the other, and
// V.18 against V.18. The caller's text arrives at the answerer, then the
// answerer's at the caller. A carrierless answerer sends nothing until
// its user types, so it types first, and the calling V.18 finds it by
// its text.
func TestPeerText(t *testing.T) {
	modes := []pump.ID{pump.Baudot, pump.EDT, pump.DTMFText, pump.V21Text, pump.V23Text, pump.B103Text}
	type tc struct {
		goMod, cppMod pump.ID
		goCalls       bool
	}
	var cases []tc
	for _, m := range modes {
		cases = append(cases, tc{m, m, true}, tc{m, m, false}, tc{pump.V18, m, true}, tc{m, pump.V18, false})
	}
	cases = append(cases, tc{pump.V18, pump.V18, true}, tc{pump.V18, pump.V18, false})
	for _, c := range cases {
		caller, answerer := "C++ "+c.cppMod.String(), "Go "+c.goMod.String()
		if c.goCalls {
			caller, answerer = "Go "+c.goMod.String(), "C++ "+c.cppMod.String()
		}
		t.Run(caller+" to "+answerer, func(t *testing.T) {
			p := newPeerCall(t, c.goMod, c.cppMod, c.goCalls, "")
			ansMod, callMod := c.cppMod, c.goMod
			callWrite := func(s string) { p.m.Write([]byte(s)) }
			ansWrite := func(s string) { p.p.dte.Write([]byte(s)) }
			callGot := func() string { return string(p.toGo) }
			ansGot := func() string { return string(p.toCpp) }
			if !c.goCalls {
				ansMod, callMod = c.goMod, c.cppMod
				callWrite, ansWrite = ansWrite, callWrite
				callGot, ansGot = ansGot, callGot
			}
			has := func(got func() string, s string) func() bool {
				return func() bool { return strings.Contains(got(), s) }
			}
			quiet := callMod == pump.V18 && (ansMod == pump.Baudot || ansMod == pump.EDT || ansMod == pump.DTMFText)
			if quiet {
				// The answerer is up at once; its user types when the
				// call is up.
				p.until(30, func() bool {
					if c.goCalls {
						return p.p.connectLine() != ""
					}
					return p.online
				})
				p.run(0.2)
				ansWrite("GA SK\r\n")
				p.until(30, has(callGot, "GA SK"))
			}
			p.until(30, func() bool { return p.online && p.p.connectLine() != "" })
			p.run(1)
			callWrite("HELLO 123\r\n")
			p.until(30, has(ansGot, "HELLO 123"))
			if !quiet {
				p.run(1)
				ansWrite("GA SK\r\n")
				p.until(30, has(callGot, "GA SK"))
			}
		})
	}
}
