// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"

	"github.com/D-Modem/dmodem-go/link"
)

// mnp10Cmds are the commands of MNP 10, as the DeskPorte FAST has
// them: each sets its S-register to its number (none: 0).
var mnp10Cmds = []struct {
	name   string
	reg    int
	lo, hi int
}{
	{"-K", sM10Upgrade, 0, 2}, {"-Q", sM10Lowest, 0, 2},
	{")M", sM10Cell, 0, 3}, {"@M", sM10Level, 0, 36},
	{"*H", sM10Start, 0, 2}, {":T19", sM10T19, 0, 1},
}

// mnp10Command runs a command of MNP 10 (-K, -Q, )M, @M, *H, :T19). It
// returns a result code ("" to go on) and the rest of the line. The
// lock is held.
//
//   - c: the first character of the command (in upper case).
//   - s: the line after c.
func (t *Terminal) mnp10Command(c byte, s string) (string, string) {
	line := string(c) + s
	for _, m := range mnp10Cmds {
		if len(line) < len(m.name) || !strings.EqualFold(line[:len(m.name)], m.name) {
			continue
		}
		n, rest := number(line[len(m.name):])
		if n < m.lo || n > m.hi {
			return ResError, rest
		}
		t.sreg[m.reg] = n
		return "", rest
	}
	return ResError, s
}

// m10Mods are the dial modifiers of MNP 10 in a dial string.
type m10Mods struct {
	cell     bool // K: )M1 for this call
	reliable bool // O: MNP reliable (\N5) for this call
	level    int  // O: @M18 (-1: none)
	start    int  // J, O: *H1 (-1: none)
}

// mnp10DialMods returns the dial modifiers of MNP 10 in the dial string,
// up to a ';', as the DeskPorte has them: K sets )M1, J sets *H1, O sets
// Microcom's \N2)M1@M18*H1, each for this call alone. Call progress
// skips these letters.
//
//   - number: the dial string.
func mnp10DialMods(number string) m10Mods {
	m := m10Mods{level: -1, start: -1}
	for _, c := range number {
		switch c {
		case ';':
			return m
		case 'K', 'k':
			m.cell = true
		case 'J', 'j':
			m.start = 1
		case 'O', 'o':
			m.cell, m.reliable = true, true
			m.level, m.start = 18, 1
		}
	}
	return m
}

// mnp10Config sets MNP 10 in the link configuration from S113, the
// commands of MNP 10 and the dial modifiers. The top speed is that of
// +MS. The lock is held.
//
//   - lc: the configuration.
//   - caller: the configuration of the originator.
//   - dm: the dial modifiers of the call.
func (t *Terminal) mnp10Config(lc *link.Config, caller bool, dm m10Mods) {
	s := t.sreg[sMNP10]
	lc.MNP10 = lc.MNP && s&1 != 0
	lc.MNP10NoExt = s&2 == 0
	lc.MNP10Long = s&4 != 0
	lc.MNP10Lowest = t.sreg[sM10Lowest]
	lc.MNP10Cellular = t.sreg[sM10Cell] != 0 || caller && dm.cell
	lc.MNP10Level = t.sreg[sM10Level]
	if caller && dm.level >= 0 {
		lc.MNP10Level = dm.level
	}
	lc.MNP10NoT19 = t.sreg[sM10T19] == 0
	lc.MNP10Top = t.maxRate
	lc.MNP10Upgrade = t.sreg[sM10Upgrade] != 0
}
