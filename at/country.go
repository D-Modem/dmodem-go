// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/country"
)

// This file has the commands of the country: +GCI (V.250 6.1.10) and
// +CEER (3GPP TS 27.007 8.10), as at_GCI and at_CEER of the C++ modem.

// countryRegs sets the S-registers that the country gives: S8 (the
// pause of a ',') and S24 (the hook flash). The lock is held.
func (t *Terminal) countryRegs() {
	if p := t.cty.P; p != nil {
		t.sreg[sPause], t.sreg[sFlash] = p.DialPause, p.HookFlash
	}
}

// countryCommand runs +GCI?, +GCI=?, +GCI=<hex code>, +CEER and
// +CEER=?. It returns false for another command, else the result. The
// lock is held.
//
//   - u: the command without its '+', in upper case.
func (t *Terminal) countryCommand(u string) (bool, string) {
	switch {
	case u == "GCI?":
		t.send([]byte(fmt.Sprintf("\r\n+GCI:%X\r\n", t.cty.Code)))
	case u == "GCI=?":
		var b strings.Builder
		b.WriteString("\r\n+GCI:(")
		for _, s := range country.Sets {
			fmt.Fprintf(&b, "%X,", s.Code)
		}
		b.WriteString(")\r\n")
		t.send([]byte(b.String()))
	case strings.HasPrefix(u, "GCI="):
		code, err := strconv.ParseUint(u[4:], 16, 16)
		if err != nil {
			return true, ResError
		}
		c, ok := country.ByCode(int(code))
		if !ok {
			return true, ResError
		}
		t.setCountry(c)
	case u == "CEER=?":
	case u == "CEER":
		var n int
		var text string
		t.unlocked(func() { n, text = t.M.LastCause() })
		t.send([]byte(fmt.Sprintf("\r\n+CEER: %d %s\r\n", n, text)))
	default:
		return false, ""
	}
	return true, ResOK
}

// setCountry sets the country of the modem, with its S8 and S24. The
// lock is held.
//
//   - c: the country.
func (t *Terminal) setCountry(c country.Country) {
	t.cty = c
	t.countryRegs()
	t.unlocked(func() { t.M.SetCountry(c) })
}

// SetCountry sets the country of the modem by its name, as the host's
// setting (dmodemd's -c). It returns false for a name of no country.
//
//   - name: the name (the case, spaces, '-' and '.' do not matter).
func (t *Terminal) SetCountry(name string) bool {
	c, ok := country.ByName(name)
	if !ok {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.setCountry(c)
	return true
}
