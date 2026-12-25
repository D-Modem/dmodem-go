// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerPEP runs PEP between the Go modem and the C++ modem, each as
// the caller and as the answerer: the connection, V.42 over PEP's
// packets, then the caller's text at the answerer and the answerer's
// at the caller.
func TestPeerPEP(t *testing.T) {
	for _, goCalls := range []bool{true, false} {
		name := "C++ calls"
		if goCalls {
			name = "Go calls"
		}
		t.Run(name, func(t *testing.T) {
			c := newPeerCall(t, pump.PEP, pump.PEP, goCalls, "")
			c.until(40, func() bool { return c.online && c.p.connectLine() != "" })
			t.Logf("C++: %s", c.p.connectLine())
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
