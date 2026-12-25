// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV34Aux makes V.34 calls with the C++ modem in which both ends
// ask for the auxiliary channel (AT*S1): each data mode has it, and the
// text goes both ways on the primary channel beside it.
func TestPeerV34Aux(t *testing.T) {
	for _, goCalls := range []bool{true, false} {
		name := map[bool]string{true: "Go calls C++", false: "C++ calls Go"}[goCalls]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newPeerCallPre(t, pump.V34, pump.V34, goCalls, "*S1", nil, nil, func(m *dmodem.Modem) { m.S.V34Aux = true })
			c.until(60, func() bool { return c.online && c.p.connectLine() != "" })
			if !strings.Contains(c.goLog.String(), "aux channel true") {
				t.Error("the Go modem has no aux channel")
			}
			if l := c.p.logText(); strings.Contains(l, "v34: data rates") && !strings.Contains(l, "aux channel") {
				t.Error("the C++ modem has no aux channel")
			}
			c.run(1)
			c.m.Write([]byte("beside the aux channel\r\n"))
			c.until(20, func() bool { return strings.Contains(string(c.toCpp), "beside the aux channel") })
			c.p.dte.Write([]byte("back from C++\r\n"))
			c.until(20, func() bool { return strings.Contains(string(c.toGo), "back from C++") })
		})
	}
}
