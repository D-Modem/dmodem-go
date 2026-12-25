// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV29FP runs V.29 FastPOS between the Go modem and the C++
// modem, each as the terminal (the caller) and as the host: the
// terminal's request goes in one burst, the host's reply in the next,
// and then a second exchange.
func TestPeerV29FP(t *testing.T) {
	for _, goCalls := range []bool{true, false} {
		name := "C++ terminal, Go host"
		if goCalls {
			name = "Go terminal, C++ host"
		}
		t.Run(name, func(t *testing.T) {
			c := newLoopCall(t, pump.V29FP, goCalls, "")
			callWrite := func(s string) { c.m.Write([]byte(s)) }
			hostWrite := func(s string) { c.p.dte.Write([]byte(s)) }
			callGot := func() string { return string(c.toGo) }
			hostGot := func() string { return string(c.toCpp) }
			if !goCalls {
				callWrite, hostWrite = hostWrite, callWrite
				callGot, hostGot = hostGot, callGot
			}
			for i, ex := range [][2]string{{"AUTH 4111 0042.00", "APPROVED 123456"}, {"SETTLE BATCH 7", "OK 7"}} {
				callWrite(ex[0] + "\r\n")
				c.until(10, func() bool { return strings.Contains(hostGot(), ex[0]) })
				hostWrite(ex[1] + "\r\n")
				c.until(10, func() bool { return strings.Contains(callGot(), ex[1]) })
				t.Logf("exchange %d done", i+1)
			}
		})
	}
}
