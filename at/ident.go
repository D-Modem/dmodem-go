// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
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

// diagEnv returns the settings that AT#UD and +TMO report. The lock is
// held.
func (t *Terminal) diagEnv() dmodem.DiagEnv {
	ifc := t.kept["+ICF"]
	return dmodem.DiagEnv{
		Flow: t.sreg[sFlow], EC: t.sreg[sEC], Comp: t.sreg[sComp],
		DS: t.ds[0] != 0, DS44: t.ds44[0] != 0, ES: ecModes[t.ecMode()],
		DP: t.modul, Automode: t.sreg[sAutomode] != 0, PCW: t.pcw, MohOff: t.mohOff,
		ICF: [2]int{ifc[0], ifc[1]}, IPR: t.keptValue("+IPR"),
	}
}

// tmo runs +TMO (V.250 6.9): V.59's objects of the last call. An empty
// +TMO runs the last one again. The lock is held.
//
//   - arg: what follows +TMO, in upper case.
func (t *Terminal) tmo(arg string) string {
	arg = strings.ReplaceAll(arg, " ", "")
	if arg == "" {
		arg = t.lastTMO
	}
	env := t.diagEnv()
	var lines []string
	ok := false
	t.unlocked(func() { lines, ok = t.M.TMO(arg, env) })
	if !ok {
		return ResError
	}
	t.lastTMO = arg
	t.sendLines(lines)
	return ResOK
}
