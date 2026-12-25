// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerClear runs the clear channel between the Go modem and the
// C++ modem on an A-law line, each as the caller and as the answerer:
// 64 kbit/s, and V.110 at rates of each intermediate rate (the
// answerer's rate found by its hunt) and at 56000 bit/s (set on both).
// The caller's text arrives at the answerer, then the answerer's at the
// caller.
func TestPeerClear(t *testing.T) {
	cbst := map[int]int{2400: 68, 9600: 71, 19200: 79, 38400: 81, 56000: 83}
	for _, rate := range []int{0, 2400, 9600, 19200, 38400, 56000} {
		for _, goCalls := range []bool{true, false} {
			name := fmt.Sprintf("%d/C++ calls", rate)
			if goCalls {
				name = fmt.Sprintf("%d/Go calls", rate)
			}
			t.Run(name, func(t *testing.T) {
				// (the C++ modem's own link, as the Go modem has no X.75)
				init := ";+B2=7"
				// (the caller's rate; the answerer hunts, but for 56000)
				cppRate := rate != 0 && (!goCalls || rate == 56000)
				if cppRate {
					init += fmt.Sprintf(";+CBST=%d", cbst[rate])
				}
				c := newPeerCallLaw(t, pump.Clear, pump.Clear, goCalls, init, 0, true)
				if goCalls || rate == 56000 {
					c.m.S.V110 = rate
					if goCalls {
						c.m.Dial()
					} else {
						c.m.Answer()
					}
				}
				c.until(10, func() bool { return c.online && c.p.connectLine() != "" })
				t.Logf("C++: %s", c.p.connectLine())
				want := rate
				if want == 0 {
					want = 64000
				}
				if !strings.Contains(c.p.connectLine(), fmt.Sprint(want)) {
					t.Errorf("the C++ modem's CONNECT has no %d", want)
				}
				callWrite := func(s string) { c.m.Write([]byte(s)) }
				ansWrite := func(s string) { c.p.dte.Write([]byte(s)) }
				callGot := func() string { return string(c.toGo) }
				ansGot := func() string { return string(c.toCpp) }
				if !goCalls {
					callWrite, ansWrite = ansWrite, callWrite
					callGot, ansGot = ansGot, callGot
				}
				callWrite("hello answerer\r\n")
				c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
				ansWrite("hello caller\r\n")
				c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
			})
		}
	}
}
