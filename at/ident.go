// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strings"
)

// This file has the identity of the modem: ATI0 to ATI5 and ATI7, and
// +GMI, +GMM, +GMR, +GSN, +GOI and +GCAP (V.250 6.1), as at_I and
// at_identity of the C++ modem.

// gcap is the answer of +GCAP: each command group that the modem has.
const gcap = "+GCAP: +FCLASS,+MS,+MV18S,+ES,+DS"

// identity returns the lines of ATI<n> (other than 6, 11 and 12), nil
// when n has none. The lock is held.
//
//   - n: the number after ATI.
func (t *Terminal) identity(n int) []string {
	switch n {
	case 0:
		return []string{idProduct}
	case 1, 2:
		return []string{idProduct + ", " + idVersion, idAuthor}
	case 3:
		// the device and its driver: none in the library
		return []string{"unknown", "unknown"}
	case 4:
		// S0 to S23, eight on a line
		var lines []string
		for i := 0; i < 24; i += 8 {
			var b strings.Builder
			for r := i; r < i+8; r++ {
				fmt.Fprintf(&b, "s%02d=%03d ", r, t.sreg[r])
			}
			lines = append(lines, b.String())
		}
		return lines
	case 5:
		return append([]string{"Stored Profile 0:"}, t.storedLines()...)
	case 7:
		// (the line's tones and timings are those of the USA)
		return []string{"Country: USA"}
	}
	return nil
}

// gIdentity runs +GMI, +GMM, +GMR, +GSN, +GOI or +GCAP. The action
// and "?" give the text, "=?" only OK. It returns false for another
// command, else the lines to send.
//
//   - u: the command without its '+', in upper case.
func (t *Terminal) gIdentity(u string) ([]string, bool) {
	texts := map[string]string{
		"GCAP": gcap, "GMI": idAuthor, "GMM": idProduct, "GMR": idVersion,
		"GSN": idProduct, "GOI": "",
	}
	name, query := strings.CutSuffix(u, "?")
	if name, test := strings.CutSuffix(name, "="); test && query {
		_, ok := texts[name]
		return nil, ok
	}
	text, ok := texts[name]
	if !ok || text == "" {
		return nil, ok
	}
	return []string{text}, true
}
