// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerContactID runs Contact ID (SIA DC-05) between the Go modem
// and the C++ modem, each as the alarm panel and as the receiver: two
// good messages (one with its checksum added by the panel) get ACK and
// arrive at the receiver's DTE, and a line that is no message gets
// ERROR.
func TestPeerContactID(t *testing.T) {
	// 1234 18 1 131 01 015 and its checksum digit, and 5678 18 3 401
	// 02 C01 with the checksum that the panel adds.
	lines := []string{"1234 18 1 131 01 015 8", "5678-18-3-401-02-C01"}
	want := []string{"1234181131010158", "567818340102C012"}
	for _, goPanel := range []bool{true, false} {
		name := "C++ panel, Go receiver"
		if goPanel {
			name = "Go panel, C++ receiver"
		}
		t.Run(name, func(t *testing.T) {
			c := newLoopCall(t, pump.ContactID, goPanel, "")
			var panelGot, rxGot func() string
			if goPanel {
				for _, l := range lines {
					c.m.Write([]byte(l + "\r"))
				}
				c.m.Write([]byte("12X4\r"))
				panelGot = func() string { return string(c.toGo) }
				rxGot = func() string { return string(c.toCpp) }
			} else {
				for _, l := range lines {
					c.p.dte.Write([]byte(l + "\r"))
				}
				c.p.dte.Write([]byte("12X4\r"))
				panelGot = func() string { return string(c.toCpp) }
				rxGot = func() string { return string(c.toGo) }
			}
			c.until(20, func() bool { return strings.Count(panelGot(), "ACK") == 2 })
			c.mu.Lock()
			defer c.mu.Unlock()
			got := rxGot()
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Errorf("the receiver's DTE got %q, want %s in it", got, w)
				}
			}
			if !strings.Contains(panelGot(), "ERROR") {
				t.Errorf("the panel's DTE got %q, want ERROR for the bad line", panelGot())
			}
		})
	}
}
