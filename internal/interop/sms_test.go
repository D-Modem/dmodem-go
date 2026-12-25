// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerSMS runs fixed-line SMS (ETSI ES 201 912) between the Go
// modem and the C++ modem, each as the caller and as the answerer: a
// submission, a delivery and a raw TPDU get OK and arrive at the
// answerer's DTE, and a line that is no message gets ERROR.
func TestPeerSMS(t *testing.T) {
	lines := []string{"+4412345,hello world", "<D-Modem,Hi {all}", ":010005912143F500000AE8329BFD4697D9EC37", "12X,bad"}
	want := []string{
		"+SUBMIT: \"+4412345\"\r\nhello world\r\n",
		"+CMT: \"D-Modem\",,\"",
		"\"\r\nHi {all}\r\n",
		"+SUBMIT: \"+12345\"\r\nhellohello\r\n",
	}
	for _, goCalls := range []bool{true, false} {
		name := "C++ caller, Go answerer"
		if goCalls {
			name = "Go caller, C++ answerer"
		}
		t.Run(name, func(t *testing.T) {
			c := newLoopCall(t, pump.SMS, goCalls, "")
			var callerGot, ansGot func() string
			if goCalls {
				for _, l := range lines {
					c.m.Write([]byte(l + "\r"))
				}
				callerGot = func() string { return string(c.toGo) }
				ansGot = func() string { return string(c.toCpp) }
			} else {
				for _, l := range lines {
					c.p.dte.Write([]byte(l + "\r"))
				}
				callerGot = func() string { return string(c.toCpp) }
				ansGot = func() string { return string(c.toGo) }
			}
			c.until(20, func() bool { return strings.Count(callerGot(), "OK\r\n") == 3 })
			c.mu.Lock()
			defer c.mu.Unlock()
			got := ansGot()
			t.Logf("caller %q answerer %q", callerGot(), got)
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Errorf("the answerer's DTE got %q, want %q in it", got, w)
				}
			}
			if !strings.Contains(callerGot(), "ERROR") {
				t.Errorf("the caller's DTE got %q, want ERROR for the bad line", callerGot())
			}
		})
	}
}
