// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV26 runs V.26 ter and V.26 bis between the Go modem and the
// C++ modem, each as the caller and as the answerer, at both rates (the
// C++ modem's +MS limits the rate): the caller's text arrives at the
// answerer, then the answerer's at the caller.
func TestPeerV26(t *testing.T) {
	for _, mod := range []pump.ID{pump.V26ter, pump.V26bis} {
		for _, rate := range []int{2400, 1200} {
			for _, goCalls := range []bool{true, false} {
				name := fmt.Sprintf("%v/%d/C++ calls", mod, rate)
				if goCalls {
					name = fmt.Sprintf("%v/%d/Go calls", mod, rate)
				}
				t.Run(name, func(t *testing.T) {
					// Both modems at most at rate.
					init := fmt.Sprintf(";+MS=%s,0,300,%d", pump.MSName(mod), rate)
					c := newPeerCallRates(t, mod, mod, goCalls, init, rate)
					c.until(30, func() bool { return c.online && c.p.connectLine() != "" })
					t.Logf("C++: %s", c.p.connectLine())
					if !strings.Contains(c.p.connectLine(), fmt.Sprint(rate)) {
						t.Errorf("the C++ modem's CONNECT has no %d", rate)
					}
					callWrite := func(s string) { c.m.Write([]byte(s)) }
					ansWrite := func(s string) { c.p.dte.Write([]byte(s)) }
					callGot := func() string { return string(c.toGo) }
					ansGot := func() string { return string(c.toCpp) }
					if !goCalls {
						callWrite, ansWrite = ansWrite, callWrite
						callGot, ansGot = ansGot, callGot
					}
					// V.26 bis's caller sends its mark for 1.5 s
					// after CONNECT.
					c.run(1.5)
					callWrite("hello answerer\r\n")
					c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
					ansWrite("hello caller\r\n")
					c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
				})
			}
		}
	}
}
