// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerLeased runs each pump of the 4-wire leased line between the
// Go modem and the C++ modem (AT&L1), each as the caller and as the
// answerer, at each rate that both modems' +MS limit gives: the
// caller's text arrives at the answerer, then the answerer's at the
// caller.
func TestPeerLeased(t *testing.T) {
	cases := []struct {
		id   pump.ID
		rate int
	}{
		{pump.V29, 9600}, {pump.V29, 7200}, {pump.V29, 4800},
		{pump.V33, 14400}, {pump.V33, 12000},
		{pump.V27ter, 4800}, {pump.V27ter, 2400},
		{pump.V26, 2400}, {pump.Bell201, 2400}, {pump.Bell208, 4800},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			who := "C++ calls"
			if goCalls {
				who = "Go calls"
			}
			t.Run(fmt.Sprintf("%v/%d/%s", tc.id, tc.rate, who), func(t *testing.T) {
				init := fmt.Sprintf("&L1;+MS=%s,0,300,%d", pump.MSName(tc.id), tc.rate)
				c := newPeerCallRates(t, tc.id, tc.id, goCalls, init, tc.rate)
				c.until(30, func() bool { return c.online && c.p.connectLine() != "" })
				t.Logf("C++: %s", c.p.connectLine())
				if !strings.Contains(c.p.connectLine(), fmt.Sprint(tc.rate)) {
					t.Errorf("the C++ modem's CONNECT has no %d", tc.rate)
				}
				callWrite := func(s string) { c.m.Write([]byte(s)) }
				ansWrite := func(s string) { c.p.dte.Write([]byte(s)) }
				callGot := func() string { return string(c.toGo) }
				ansGot := func() string { return string(c.toCpp) }
				if !goCalls {
					callWrite, ansWrite = ansWrite, callWrite
					callGot, ansGot = ansGot, callGot
				}
				c.run(0.5)
				callWrite("hello answerer\r\n")
				c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
				ansWrite("hello caller\r\n")
				c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
			})
		}
	}
}
