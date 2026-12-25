// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerLinkReq runs calls in which the Go modem asks its pump for a
// retrain or a rate renegotiation (ATO1, ATO3) in the data mode. The
// C++ modem must follow it, and text must then go both ways.
func TestPeerLinkReq(t *testing.T) {
	cases := []struct {
		name   string
		mod    pump.ID
		what   int    // 1 a retrain, 2 a rate renegotiation
		goLog  string // in the log of the Go modem
		cppLog string // in the log of the C++ modem
	}{
		{"V32bis retrain", pump.V32bis, 1, "retrain 1 (remote false)", "v32: retrain 1"},
		{"V32bis renegotiation", pump.V32bis, 2, "rate renegotiation 1 (ours)", "v32: rate renegotiation 1 (remote)"},
		// (V.32 has no renegotiation: a retrain)
		{"V32 renegotiation", pump.V32, 2, "retrain 1 (remote false)", "v32: retrain 1"},
		{"V34 retrain", pump.V34, 1, "retrain 1 (the DTE's)", "v34: retrain 1"},
		{"V34 renegotiation", pump.V34, 2, "renegotiation 1 (the DTE's)", "v34: renegotiation 1"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			if goCalls {
				name = tc.name + "/Go calls C++"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				c := newPeerCall(t, tc.mod, tc.mod, goCalls, "")
				c.until(60, func() bool { return c.online && c.p.connectLine() != "" })
				c.run(1)
				if err := c.m.LinkReq(tc.what); err != nil {
					t.Fatal(err)
				}
				// (until fails the test after its time)
				c.until(30, func() bool {
					return strings.Contains(c.goLog.String(), tc.goLog) && strings.Contains(c.p.logText(), tc.cppLog)
				})
				// The data mode again: text both ways.
				c.run(5)
				c.m.Write([]byte("after the change\r\n"))
				c.until(20, func() bool { return strings.Contains(string(c.toCpp), "after the change") })
				c.p.dte.Write([]byte("back from C++\r\n"))
				c.until(20, func() bool { return strings.Contains(string(c.toGo), "back from C++") })
				if c.p.hungUp() {
					t.Error("the C++ modem hung up")
				}
			})
		}
	}
}
