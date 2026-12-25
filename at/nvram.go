// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/pump"
)

// This file has the stored profile and the stored numbers: AT&W, AT&Y,
// AT&Z and the profile that ATZ runs, as nvram.cpp of the C++ modem.
// The profile is text: lines of AT commands that set what is not the
// factory value, then an "AT&Zn=" line for each stored number.

// Nvram keeps the stored profile of a Terminal between runs (a file,
// for example).
type Nvram interface {
	// Read returns the text of the stored profile, or an error when
	// there is none.
	Read() (string, error)
	// Write replaces the stored profile.
	Write(text string) error
}

// defaultModulation is the modulation of +MS at the start.
const defaultModulation = pump.V22bis

// storedSlots is the number of stored numbers (&Z0 to &Z9).
const storedSlots = 10

// nvLineMax is the length of the longest line of a profile that runs.
const nvLineMax = 255

// nvColumns is the width of the setting lines that AT&W makes.
const nvColumns = 63

// nvHeader is the first line of the text of a stored profile.
const nvHeader = "# D-Modem stored profile (AT&W). Lines of AT commands."

// SetNvram sets the store of the profile and runs its profile, as at
// power-on. nil removes the store.
//
//   - nv: the store.
func (t *Terminal) SetNvram(nv Nvram) {
	t.mu.Lock()
	t.nvram, t.nvLines = nv, nil
	t.mu.Unlock()
	if nv == nil {
		return
	}
	text, err := nv.Read()
	if err != nil {
		return
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if len(line) < 2 || line[0] == '#' {
			continue
		}
		// (the stored numbers are the modem's own)
		if len(line) > 3 && strings.EqualFold(line[2:4], "&Z") {
			t.nvRun(line)
			continue
		}
		lines = append(lines, line)
	}
	t.mu.Lock()
	t.nvLines = lines
	t.mu.Unlock()
	t.nvRestore()
}

// nvRun runs one line of the stored profile with no result code. The
// lock is not held.
//
//   - line: the line, with its "AT".
func (t *Terminal) nvRun(line string) {
	if len(line) > nvLineMax || len(line) < 2 || !strings.EqualFold(line[:2], "AT") {
		return
	}
	t.mu.Lock()
	t.nvBusy = true
	t.mu.Unlock()
	t.run(line[2:])
	t.mu.Lock()
	t.nvBusy = false
	t.mu.Unlock()
}

// nvRestore runs the setting lines of the stored profile (ATZ and
// power-on). The lock is not held.
func (t *Terminal) nvRestore() {
	t.mu.Lock()
	lines := append([]string(nil), t.nvLines...)
	t.mu.Unlock()
	for _, l := range lines {
		t.nvRun(l)
	}
}

// storedLines returns the setting lines of the stored profile (ATI5).
// The lock is held.
func (t *Terminal) storedLines() []string { return append([]string(nil), t.nvLines...) }

// nvText returns the text of the stored profile: the setting lines,
// then the stored numbers. The lock is held.
func (t *Terminal) nvText() string {
	var b strings.Builder
	b.WriteString(nvHeader + "\n")
	for _, l := range t.nvLines {
		b.WriteString(l + "\n")
	}
	for i, n := range t.stored {
		if n != "" && !strings.Contains(n, `"`) {
			fmt.Fprintf(&b, "AT&Z%d=\"%s\"\n", i, n)
		}
	}
	return b.String()
}

// nvWrite writes the stored profile. It returns false when there is
// no store or the write fails. The lock is held.
func (t *Terminal) nvWrite() bool {
	if t.nvram == nil {
		return false
	}
	text, nv := t.nvText(), t.nvram
	var err error
	t.unlocked(func() { err = nv.Write(text) })
	return err == nil
}

// settingCommands returns the commands that set the settings that are
// not their factory values, as AT&W stores them. The lock is held.
func (t *Terminal) settingCommands() []string {
	// (the factory values, with the country's S8 and S24)
	def := &Terminal{cty: t.cty}
	def.sregsInit()
	def.countryRegs()
	def.keptReset()
	var cmds []string
	for _, c := range sregCmds {
		// (&K stores itself as %C)
		if c.name != "&K" && t.sreg[c.reg] != def.sreg[c.reg] {
			cmds = append(cmds, c.name+strconv.Itoa(t.sreg[c.reg]))
		}
	}
	if t.sreg[sTone] == 0 {
		cmds = append(cmds, "P")
	}
	for _, r := range profileRegs {
		if t.sreg[r] != def.sreg[r] && !sregByCommand(r) && r != sDP && r != sTone {
			cmds = append(cmds, fmt.Sprintf("S%d=%d", r, t.sreg[r]))
		}
	}
	if t.modul != defaultModulation || t.minRate != 0 || t.maxRate != 0 {
		cmds = append(cmds, fmt.Sprintf("+MS=%s,%d,%d,%d", pump.MSName(t.modul), t.sreg[sAutomode], t.minRate, t.maxRate))
	}
	for _, k := range keptParams {
		if joinInts(t.kept[k.name]) != joinInts(k.values) {
			cmds = append(cmds, k.name+"="+joinInts(t.kept[k.name]))
		}
	}
	return cmds
}

// sregByCommand tells that a command of sregCmds sets S-register r.
func sregByCommand(r int) bool {
	for _, c := range sregCmds {
		if c.reg == r {
			return true
		}
	}
	return false
}

// joinLines puts commands on lines of AT commands of width columns at
// most, with a ';' after each extended command.
//
//   - cmds: the commands.
//   - width: the most columns of a line.
func joinLines(cmds []string, width int) []string {
	var lines []string
	line, ext := "", false
	for _, c := range cmds {
		sep := map[bool]string{true: ";", false: ""}[ext]
		if line != "" && 2+len(line)+len(sep)+len(c) > width {
			lines, line, sep = append(lines, "AT"+line), "", ""
		}
		line += sep + c
		ext = strings.ContainsAny(c[:1], "+#-")
	}
	if line != "" {
		lines = append(lines, "AT"+line)
	}
	return lines
}

// ampW runs AT&W<n>: the active settings become the stored profile.
// With no store it stores nothing and gives OK (for the setup strings
// of other modems). The lock is held.
//
//   - n: 0 or 1, the profile.
func (t *Terminal) ampW(n int) string {
	if n > 1 || t.nvBusy {
		return ResError
	}
	if t.nvram == nil {
		return ResOK
	}
	old := t.nvLines
	t.nvLines = joinLines(t.settingCommands(), nvColumns)
	if !t.nvWrite() {
		t.nvLines = old
		return ResError
	}
	return ResOK
}

// ampZ runs AT&Zn=<number> (the stored number n, "" for none) and
// AT&Zn?. It returns the result and the rest of the line. The lock is
// held.
//
//   - s: the command after "&Z".
func (t *Terminal) ampZ(s string) (string, string) {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return ResError, ""
	}
	i := int(s[0] - '0')
	switch {
	case strings.HasPrefix(s[1:], "?"):
		t.sendLines([]string{t.stored[i]})
		return ResOK, s[2:]
	case !strings.HasPrefix(s[1:], "="):
		return ResError, ""
	}
	n, rest := textArg(s[2:])
	if len(n) > nvLineMax {
		return ResError, ""
	}
	t.stored[i] = n
	// (a stored number goes in the store at once; a write that fails
	// keeps it for this run only)
	if !t.nvBusy {
		t.nvWrite()
	}
	return ResOK, rest
}

// textArg returns the text of an argument: in quotes up to the next
// quote, else to the end of the line. It also returns the rest of the
// line.
//
//   - s: the argument after its '='.
func textArg(s string) (string, string) {
	if q, ok := strings.CutPrefix(s, `"`); ok {
		v, rest, _ := strings.Cut(q, `"`)
		return v, rest
	}
	return s, ""
}

// storedDial returns the stored number of a dial string "S=n" or "Sn",
// after an optional T or P. It returns ok false when the dial string
// names no stored number, and ResError in res when the number is empty.
// The lock is held.
//
//   - s: the dial string.
func (t *Terminal) storedDial(s string) (number string, ok bool) {
	if s != "" && (upper(s[0]) == 'T' || upper(s[0]) == 'P') {
		t.sreg[sTone] = map[bool]int{true: 1, false: 0}[upper(s[0]) == 'T']
		s = s[1:]
	}
	if len(s) < 2 || upper(s[0]) != 'S' {
		return "", false
	}
	d := s[1]
	if d == '=' && len(s) > 2 {
		d = s[2]
	}
	if d < '0' || d > '9' {
		return "", false
	}
	return t.stored[d-'0'], true
}
