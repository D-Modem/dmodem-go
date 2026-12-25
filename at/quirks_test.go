// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
)

// TestQuirks checks AT+QRK: numbers and names, "?" and "=?", a value or
// a name that is not a quirk (ERROR, no change), and AT&F, which goes
// back to the value of DMODEM_QUIRKS.
func TestQuirks(t *testing.T) {
	t.Setenv("DMODEM_QUIRKS", "")
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	for _, tc := range []struct {
		cmd, want string
		value     int
	}{
		{"AT+QRK=1", "\r\nOK\r\n", 1},
		{"AT+QRK?", "\r\n+QRK: 1\r\n\r\nOK\r\n", 1},
		{"AT+QRK=?", "\r\n+QRK: (0,1)\r\n\r\nOK\r\n", 1},
		{"AT+QRK=2", "\r\nERROR\r\n", 1},
		{"AT+QRK=0", "\r\nOK\r\n", 0},
		// by name, in any case, and another command after the ';'
		{"AT+QRK=FritzBox;+QRK?", "\r\n+QRK: 1\r\n\r\nOK\r\n", 1},
		{"AT+QRK=0;+QRK=fritzbox", "\r\nOK\r\n", 1},
		{"AT+QRK=fritz", "\r\nERROR\r\n", 1},
		{"AT&F", "\r\nOK\r\n", 0},
	} {
		if got := runLines(t, term, tc.cmd); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.cmd, got, tc.want)
		}
		if v := term.keptValue("+QRK"); v != tc.value {
			t.Errorf("%s: +QRK %d, want %d", tc.cmd, v, tc.value)
		}
	}
	// the default from DMODEM_QUIRKS, at AT&F
	t.Setenv("DMODEM_QUIRKS", "FritzBox")
	runLines(t, term, "AT&F", "ATE0")
	if v := term.keptValue("+QRK"); v != 1 {
		t.Errorf("AT&F with DMODEM_QUIRKS: +QRK %d, want 1", v)
	}
	runLines(t, term, "AT+QRK=0")
	if v := term.keptValue("+QRK"); v != 0 {
		t.Errorf("AT+QRK=0: %d", v)
	}
}
