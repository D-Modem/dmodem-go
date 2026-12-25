// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"
)

// This file has the settings that the S-registers hold, the commands
// that set one S-register to their digit (ATE, AT&C, AT\N ...), and
// AT&V. They are as sreg_command, sregs_init and at_ampV of the C++
// modem.

// The S-registers of the settings (the numbers of the C++ modem).
const (
	sAnswerRings = 0   // S0: the rings before the modem answers, 0 none
	sEcho        = 13  // S13: ATE
	sQuiet       = 14  // S14: ATQ
	sVerbose     = 15  // S15: ATV
	sTone        = 16  // S16: 1 tone dialling (ATT), 0 pulse (ATP)
	sFlash       = 24  // S24: the hook flash, 10 ms
	sPulseRatio  = 28  // S28: AT&P
	sSpkCtl      = 29  // S29: ATM
	sSpkVol      = 30  // S30: ATL
	sAutomode    = 31  // S31: ATN, the automode of +MS
	sDP          = 32  // S32: the modulation of +MS, as the C++ modem numbers it
	sLQC         = 39  // S39: AT%E
	sLeased      = 47  // S47: AT&L, 1 a 2-wire leased line, 2 a 4-wire one
	sXCode       = 56  // S56: ATX, the set of result codes
	sCD          = 60  // S60: AT&C
	sFlow        = 62  // S62: AT&H
	sConnFmt     = 70  // S70: AT&A, the reports before CONNECT
	sConnSpeed   = 71  // S71: AT&E
	sAnsDelay    = 92  // S92: the seconds from ATA to the answer
	sEC          = 103 // S103: AT\N, the error correction (ecModes)
	sComp        = 104 // S104: AT%C, bit 0 MNP 5 and 7, bit 1 V.42bis
	sMNPBlock    = 105 // S105: AT\A, the MNP block of 64 octets times 1 to 4
	sConnProto   = 106 // S106: AT\V, the protocol in CONNECT
	sETC         = 116 // S116: the ETC flags of 3Com's cards (dmodem.Registers.ETC)
	sDefault     = 161 // S161: ATY
)

// sregDefaults are the S-registers that have a default. ATZ and AT&F
// set them; the other registers keep their values.
var sregDefaults = []struct{ reg, val int }{
	{sEscape, '+'}, {sCR, '\r'}, {sLF, '\n'}, {sBS, 8},
	{sDialTone, 2}, {sWait, 60}, {sPause, 2}, {9, 6}, {sLoss, defaultLoss},
	{sDTMF, 100}, {sGuard, 50}, {sEcho, 1}, {sQuiet, 0}, {sVerbose, 1},
	{sTone, 1}, {sFlash, 20}, {sSpkCtl, 1}, {sSpkVol, 3}, {sAutomode, 1},
	{sDP, 92}, {sLQC, 0}, {sXCode, 4}, {sCD, 0}, {sFlow, 0}, {sConnFmt, 0},
	{sConnSpeed, 0}, {sAnsDelay, 2}, {sEC, ecAuto}, {sComp, 3}, {sMNPBlock, 3},
	{sConnProto, 0}, {sM10Upgrade, 0}, {sM10Lowest, 2}, {sM10Cell, 0},
	{sM10Level, 0}, {sM10Start, 0}, {sM10T19, 1}, {sMNP10, 3}, {sZDES, 0},
	{sPcmEnd, 0}, {sHayes, 0}, {sAnswerRings, 0}, {sETC, 0}, {sZyxPeer, 0},
}

// sregsInit sets the S-registers that have a default. The lock is held.
func (t *Terminal) sregsInit() {
	for _, d := range sregDefaults {
		t.sreg[d.reg] = d.val
	}
}

// quiet tells that ATQ1 holds back the result codes.
func (t *Terminal) quiet() bool { return t.sreg[sQuiet] != 0 }

// verbose tells that the result codes are words (ATV1).
func (t *Terminal) verbose() bool { return t.sreg[sVerbose] != 0 }

// ecMode returns the mode of \N, an index of ecModes.
func (t *Terminal) ecMode() int { return min(max(t.sreg[sEC], 0), len(ecModes)-1) }

// compDirs returns the directions of V.42bis that %C allows, as
// link.Config.Comp: 3 or 0.
func (t *Terminal) compDirs() int { return 3 * (t.sreg[sComp] >> 1 & 1) }

// sregCmd is a command that sets one S-register to its digit (none: 0).
type sregCmd struct {
	name   string // the letters, in upper case
	reg    int    // the S-register
	lo, hi int    // the lowest and the highest digit
	// after, when not nil, runs after a change.
	after func(t *Terminal)
}

// sregCmds are the commands that set one S-register.
var sregCmds = []sregCmd{
	{"E", sEcho, 0, 1, nil},
	{"L", sSpkVol, 0, 3, nil},
	{"M", sSpkCtl, 0, 3, nil},
	{"N", sAutomode, 0, 1, nil},
	{"Q", sQuiet, 0, 1, nil},
	{"V", sVerbose, 0, 1, nil},
	{"X", sXCode, 0, 4, nil},
	{"Y", sDefault, 0, 3, nil},
	{"%C", sComp, 0, 3, nil},
	{"%E", sLQC, 0, 2, nil},
	{"&A", sConnFmt, 0, 7, nil},
	{"&C", sCD, 0, 1, nil},
	{"&E", sConnSpeed, 0, 1, nil},
	{"&H", sFlow, 0, 3, nil},
	// USRobotics': as %C
	{"&K", sComp, 0, 3, func(t *Terminal) { t.sreg[sComp] = [4]int{0, 3, 3, 2}[t.sreg[sComp]] }},
	// a dialled line (0), a 2-wire leased one (1) or a 4-wire one (2)
	{"&L", sLeased, 0, 2, nil},
	{"&P", sPulseRatio, 0, 3, nil},
	{"\\A", sMNPBlock, 0, 3, nil},
	{"\\N", sEC, 0, 5, func(t *Terminal) { t.setEC(t.sreg[sEC]) }},
	{"\\V", sConnProto, 0, 2, nil},
}

// sregCommand runs a command of sregCmds at the start of s (the letters
// that follow AT). It returns false when s starts with no such command,
// else the result (ResOK or ResError) and the rest of the line.
//
//   - s: the rest of the command line.
func (t *Terminal) sregCommand(s string) (bool, string, string) {
	for _, c := range sregCmds {
		n := len(c.name)
		if len(s) < n || !strings.EqualFold(s[:n], c.name) {
			continue
		}
		v, rest := 0, s[n:]
		if rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			v, rest = int(rest[0]-'0'), rest[1:]
		}
		if v < c.lo || v > c.hi {
			return true, ResError, ""
		}
		t.sreg[c.reg] = v
		if c.after != nil {
			c.after(t)
		}
		return true, ResOK, rest
	}
	return false, "", s
}

// profileColumns is the width of the lines of AT&V.
const profileColumns = 72

// profileRegs are the S-registers that AT&V shows.
var profileRegs = []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 24,
	28, 29, 30, 31, 32, 39, 56, 60, 62, 70, 71, 92, 103, 104, 105, 106, 161}

// mnp10Regs are the commands of MNP 10 that AT&V shows, with their
// S-registers.
var mnp10Regs = []struct {
	name string
	reg  int
}{{"-K", sM10Upgrade}, {"-Q", sM10Lowest}, {")M", sM10Cell}, {"@M", sM10Level}, {"*H", sM10Start}, {":T19", sM10T19}}

// profile returns the lines of AT&V: the active settings, in groups of
// lines of profileColumns at most. The lock is held.
func (t *Terminal) profile() []string {
	var lines []string
	cur := ""
	// an item of the current group, on a new line when it does not fit
	put := func(s string) {
		if cur != "" && len(cur)+1+len(s) > profileColumns {
			lines, cur = append(lines, cur), ""
		}
		if cur != "" {
			cur += " "
		}
		cur += s
	}
	end := func() {
		if cur != "" {
			lines, cur = append(lines, cur), ""
		}
	}
	lines = append(lines, "ACTIVE PROFILE:")
	reg := func(name string, r int) { put(name + strconv.Itoa(t.sreg[r])) }
	reg("E", sEcho)
	reg("L", sSpkVol)
	reg("M", sSpkCtl)
	reg("N", sAutomode)
	reg("Q", sQuiet)
	put(map[bool]string{true: "T", false: "P"}[t.sreg[sTone] != 0])
	reg("V", sVerbose)
	reg("X", sXCode)
	reg("Y", sDefault)
	reg("&A", sConnFmt)
	reg("&C", sCD)
	reg("&E", sConnSpeed)
	reg("&H", sFlow)
	reg("&P", sPulseRatio)
	reg("\\A", sMNPBlock)
	reg("\\N", sEC)
	reg("\\V", sConnProto)
	reg("%C", sComp)
	reg("%E", sLQC)
	for _, m := range mnp10Regs {
		reg(m.name, m.reg)
	}
	end()
	for _, r := range profileRegs {
		put(fmt.Sprintf("S%02d:%03d", r, t.sreg[r]))
	}
	end()
	put(fmt.Sprintf("+MS=%d,%d,%d,%d", t.sreg[sDP], t.sreg[sAutomode], t.minRate, t.maxRate))
	put("+FCLASS=" + t.fclassText())
	put(fmt.Sprintf("+GCI=%X", t.cty.Code))
	put(fmt.Sprintf("+PMH=%d", t.mohOff))
	put(fmt.Sprintf("+PMHT=%d", t.mohTimer))
	put(fmt.Sprintf("#CID=%d", t.cid))
	for _, item := range t.keptItems() {
		put(item)
	}
	end()
	return lines
}
