// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"slices"
)

// This file has MNP 10 and MNP 10EC, as Microcom's DeskPorte FAST
// firmware has them: the parameters of the LR, the LMI probes and the
// size of the LTs, the rate shifts, and the line reports and the
// transmit level of the cellular mode. It is a port of link/mnp10.cpp
// of the C++ modem.
//
// Time goes in ticks of 12.5 ms (the 80 Hz of the DeskPorte), counted
// from the bits that go out at the rate of the pump. No bits go while
// the pumps change, and the owner keeps that time itself.

// Mod is a modulation of the rate ladder of MNP 10. The extension of
// D-Modem (LR parameter 0xC0) names them by these numbers, as bits: the
// order is that of the C++ modem. The PCM ones (ModV92 to ModX2) are each
// a rung of their own: the pump picks their rates. ModV33 to ModB202 are
// those of the 4-wire leased line.
type Mod uint8

// The modulations of MNP 10.
const (
	ModV92 Mod = iota
	ModV90
	ModK56
	ModX2
	ModV34
	ModVFC
	ModV32T
	ModV32B
	ModHST
	ModV26T
	ModV22B
	ModV22
	ModB212
	ModV23
	ModV21
	ModB103
	ModV33
	ModV29
	ModV27T
	ModV26
	ModB208
	ModB201
	ModB202
	ModNone // (no modulation of the ladder)
)

var modNames = [...]string{
	"V.92", "V.90", "K56flex", "x2", "V.34", "V.FC", "V.32terbo",
	"V.32bis", "HST", "V.26ter", "V.22bis", "V.22", "Bell 212A",
	"V.23", "V.21", "Bell 103", "V.33", "V.29", "V.27ter", "V.26",
	"Bell 208", "Bell 201", "Bell 202",
}

// String returns the name of the modulation, for the log.
func (m Mod) String() string {
	if m < ModNone {
		return modNames[m]
	}
	return "none"
}

// Bit returns the bit of the modulation in a set of them
// (MNP10Owner.MNP10Mods).
func (m Mod) Bit() uint32 { return 1 << m }

// ShiftKind is how the pumps change for a rate shift.
type ShiftKind uint8

// The kinds of a shift: a retrain or a rate renegotiation of the pump
// that runs, or the start-up of the call again in another modulation
// (or the same one), the link staying up.
const (
	ShiftRetrain ShiftKind = iota
	ShiftReneg
	ShiftRestart
)

// Shift is what a rate shift asks of the pumps.
type Shift struct {
	Kind ShiftKind
	Mod  Mod
	Rate int  // the rate (0: the best of the pump)
	Up   bool // up the ladder
	// Lead tells that we asked for it: the pump of the responder
	// follows the retrain of the initiator, and does not start one.
	Lead bool
}

// MNP10Owner is the part of the owner that MNP 10 needs: the
// modulations it can change to, the line, and the changes of the pumps.
// An owner without it has MNP 10 with no rate shifts, no line reports
// and no transmit level.
type MNP10Owner interface {
	// MNP10Mods returns the modulations (Mod.Bit) whose pumps can run
	// on this line.
	MNP10Mods() uint32
	// MNP10Mod returns the modulation that runs (ModNone: none of the
	// ladder).
	MNP10Mod() Mod
	// MNP10Line returns the receive level in dBm0 (-99 for none) and
	// the eye quality: the mean squared error in 1024ths of the
	// signal (-1 for none).
	MNP10Line() (dbm, eqm int)
	// MNP10Shift starts the change of the pumps. It returns false when
	// the modulation has no pump here. The owner then calls
	// Link.MNP10ShiftDone when the change is over.
	MNP10Shift(s Shift) bool
	// MNP10TxLevel sets the cellular transmit level, db below the
	// nominal.
	MNP10TxLevel(db int)
}

// The timers and limits of MNP 10, in ticks unless named.
const (
	m10TicksS       = 80              // ticks a second
	m10ProbeTicks   = 80              // the interval of the LMI probe
	m10FFWait       = 4 * m10TicksS   // the answer to a fall forward
	m10FBWait       = 1 * m10TicksS   // that of a fallback, after its signals
	m10ResyncWait   = 25 * m10TicksS  // the first frame of the responder after
	m10T19Ticks     = 120 * m10TicksS // :T19
	m10HoldoffStart = 30              // the hold-off of a fall forward, s
	m10HoldoffMax   = 1920
	m10HoldoffRef   = 420 // a fall forward is refused from here
	m10PostHold     = 10  // no fallback so soon after a shift, s
	m10HalveAfter   = 3 * m10TicksS
	m10FBCopies     = 6    // the copies of the fallback request
	m10XHigh        = 0x55 // the error average of a fallback
	m10XGood        = 1    // that of a fall forward
	m10EQMGood      = 0x12 // its smoothed EQM, at most
	m10PFull        = 0xff // the packet size of a fall forward
	m10MaxFails     = 4    // changes failed in a row: the end
	m10MaxRungs     = 64
	m10LRMax        = 38  // the longest LR of the initiator (m10LR)
	mnpUpgradeMax   = 120 // the most octets of MNP's parameters in an XID of V.42 (-K1)
)

// The LR parameters that MNP 10 adds (and those of D-Modem).
const (
	m10PIOpt     = 8
	m10PIComp    = 9
	m10PIOld     = 0x0a
	m10PIM10     = 0x0c
	m10PIQuality = 0x0d
	m10PIOrig    = 0x11
	m10PIExt     = 0xc0
)

// The bits of parameter 8.
const (
	m10Opt256   = 0x01
	m10OptM10   = 0x10
	m10OptV42   = 0x80
	m10OptKnown = 0xb3
)

// The feature octet of parameter 0x0C.
const (
	m10FFallback = 0x01
	m10FFallFwd  = 0x02
	m10F1200     = 0x04
	m10F2400     = 0x08
	m10FRsvd     = 0x40
	m10FCell     = 0x80
	m10FActive   = m10F1200 | m10F2400 | 0x10 | 0x20 | m10FCell
)

// The flags of parameter 0xC0 (D-Modem's): the extension, fallback,
// fall forward.
const (
	m10XOn       = 0x01
	m10XFallback = 0x02
	m10XFallFwd  = 0x04
)

// The subtypes of frame type 8.
const (
	m10SFBReq = 0x02
	m10SFBAck = 0x03
	m10SFFReq = 0x04
	m10SFFAck = 0x05
	m10SFFNak = 0x09
	m10SLMI   = 0x0a
)

// The frame types of MNP 10.
const (
	mnpT8 = 8
	mnpT9 = 9
)

// The states of a rate shift.
const (
	m10ShIdle   = iota
	m10ShFFReq  // our fall forward asked (04), the answer awaited
	m10ShFBReq  // our fallback asked (02)
	m10ShGo     // the change of the pumps once our signal is out
	m10ShPump   // the pumps change (MNP10Owner.MNP10Shift)
	m10ShResync // the wait of the responder for a frame after
)

// rung is a modulation at a rate.
type rung struct {
	mod  Mod
	rate int
}

// m10Rates has the rates of the modulations. At a rate that the ladder
// has in several, a change of modulation goes to the first here.
var m10Rates = []rung{
	{ModV92, 56000}, {ModV90, 56000}, {ModK56, 56000}, {ModX2, 56000},
	{ModV32T, 19200}, {ModV32T, 16800},
	{ModV32B, 14400}, {ModV32B, 12000}, {ModV32B, 9600}, {ModV32B, 7200}, {ModV32B, 4800},
	{ModV22B, 2400}, {ModV22, 1200}, {ModB212, 1200},
	{ModV34, 33600}, {ModV34, 31200}, {ModV34, 28800}, {ModV34, 26400}, {ModV34, 24000},
	{ModV34, 21600}, {ModV34, 19200}, {ModV34, 16800}, {ModV34, 14400}, {ModV34, 12000},
	{ModV34, 9600}, {ModV34, 7200}, {ModV34, 4800}, {ModV34, 2400},
	{ModVFC, 28800}, {ModVFC, 26400}, {ModVFC, 24000}, {ModVFC, 21600}, {ModVFC, 19200},
	{ModVFC, 16800}, {ModVFC, 14400},
	{ModHST, 16800}, {ModHST, 14400}, {ModHST, 12000}, {ModHST, 9600}, {ModHST, 7200}, {ModHST, 4800},
	{ModV33, 14400}, {ModV33, 12000},
	{ModV29, 9600}, {ModV29, 7200}, {ModV29, 4800},
	{ModV27T, 4800}, {ModV27T, 2400},
	{ModV26T, 2400}, {ModV26T, 1200}, {ModV26, 2400},
	{ModB208, 4800}, {ModB201, 2400}, {ModB202, 1200},
	{ModV23, 1200}, {ModV21, 300}, {ModB103, 300},
}

// m10V32Bits is the mask of V.32bis (octet 1 of parameter 0x0C).
var m10V32Bits = []struct {
	bit  byte
	rate int
}{{0x20, 14400}, {0x08, 12000}, {0x01, 9600}, {0x10, 7200}, {0x04, 4800}}

// m10V34Bit returns the bit of a V.34 (or V.FC) rate in octets 2 and 3
// of parameter 0x0C, as octet << 8 | bit; 0 for none.
func m10V34Bit(rate int) uint16 {
	switch rate {
	case 33600:
		return 0x0204
	case 31200:
		return 0x0202
	case 9600:
		return 0x0280
	case 7200:
		return 0x0240
	case 4800:
		return 0x0220
	case 2400:
		return 0x0210
	}
	if rate >= 12000 && rate <= 28800 && rate%2400 == 0 {
		return 0x0300 | 1<<((rate-12000)/2400)
	}
	return 0
}

// m10InPump tells whether the pumps change between the rates of m by a
// retrain (or the rate renegotiation of V.34) and not by a start-up.
func m10InPump(m Mod) bool { return m == ModV34 || m == ModV32B || m == ModV32T }

// m10AutoRate tells whether the pump picks the rate of m (the auto-rate
// of V.34, PCM).
func m10AutoRate(m Mod) bool {
	return m == ModV34 || m == ModV92 || m == ModV90 || m == ModK56 || m == ModX2
}

// inc7 adds one to bits 0 to 6 of x and keeps bit 7.
func inc7(x byte) byte { return x&0x80 | (x+1)&0x7f }

// mnp10 is the state of MNP 10 in the procedure of MNP.
type mnp10 struct {
	// What we offer, the remote's, what was agreed.
	m10Offer, m10, cell, ext bool
	upgraded                 bool // from the XID of V.42 (-K1)
	m10Ours, m10Theirs       [4]byte
	m10Agreed                [4]byte
	m10OursN                 int
	m10Seen                  bool // the LR of the remote had 0x0C
	m10Opt                   int  // the parameter 8 of the remote
	extOurs, extTheirs       uint32
	extFlagsOurs             byte
	extFlagsTheirs           byte
	p11                      bool // the LR of the remote had 0x11
	fbOK, ffOK               bool
	firstG, firstE           int // parameter 0x0D
	m10Cut                   bool

	// The ladder, the rung of the call, the modulations that failed.
	rungs      []rung
	cur        int
	failedMods uint32

	// Ticks: the bits of the one going, since the start or a shift,
	// in the second.
	tickBits, ticks, secTicks int

	// The LMI probes: S, A, R; P; a type 9 due; the probe timer.
	lmiS, lmiA, lmiR    byte
	pktP                int
	t9Due, probeDue     bool
	probeTicks          int
	errX, health        int
	ltAgainSince        bool
	xHighSecs           int
	sig                 byte
	sigCopies           int
	sh, shTicks         int
	holdoff, holdoffLen int
	postHold            int
	shTarget, shFrom    int
	shUp, shRestart     bool
	shResponder         bool
	ffFailed            bool
	shFails, cellTries  int
	shifts              int

	// The line: our G and E now, the windows of the EQM (16 ticks
	// each, the last four), the reports of the remote.
	g, e                int
	eqmSum, eqmN        int
	eqmWin              [4]int
	eqmWins, eqmNone    int
	peerG, peerE        int
	lvl, prevE, prevLvl int
	lvlFirst            bool
	t19Ticks            int

	// Our settings.
	cfgCell, cfgT19, cfgExt, cfgLong bool
	cfgLowest, cfgLevel, cfgTop      int
}

// m10Owner returns the MNP 10 part of the owner, nil when it has none.
func (m *mnp) m10Owner() MNP10Owner {
	o, _ := m.link.owner.(MNP10Owner)
	return o
}

// m10Mods returns the modulations that can run (none without
// MNP10Owner).
func (m *mnp) m10Mods() uint32 {
	if o := m.m10Owner(); o != nil {
		return o.MNP10Mods()
	}
	return 0
}

// m10Mod returns the modulation that runs.
func (m *mnp) m10Mod() Mod {
	if o := m.m10Owner(); o != nil {
		return o.MNP10Mod()
	}
	return ModNone
}

// m10Line returns the receive level and the eye quality.
func (m *mnp) m10Line() (dbm, eqm int) {
	if o := m.m10Owner(); o != nil {
		return o.MNP10Line()
	}
	return -99, -1
}

// m10TxLevel sets the cellular transmit level.
func (m *mnp) m10TxLevel(db int) {
	if o := m.m10Owner(); o != nil {
		o.MNP10TxLevel(db)
	}
}

// m10GCode returns G: the receive level (dBm0) through the table of
// the DeskPorte, 0xFF when not known.
func m10GCode(dbm int) int {
	atMost := [...]int{14, 15, 16, 18, 20, 22, 24, 26, 28, 30, 32, 34, 36, 38, 40, 42}
	code := [...]int{0x00, 0x01, 0x03, 0x05, 0x07, 0x0a, 0x0d, 0x0f, 0x12, 0x15, 0x17, 0x1a, 0x1c, 0x1f, 0x22, 0x25}
	if dbm >= 0 {
		return 0xff
	}
	for i, a := range atMost {
		if -dbm <= a {
			return code[i]
		}
	}
	return 0x26
}

// m10ECode returns E: the EQM through the table, 0xFF when not known (or
// past 127).
func m10ECode(eqm int) int {
	atMost := [...]int{0, 1, 4, 6, 8, 10, 12, 14, 16, 18, 20, 25, 30, 35, 40, 48, 64, 96, 127}
	code := [...]int{0x00, 0x04, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x10, 0x11, 0x12, 0x14, 0x16, 0x1a, 0x20, 0x28}
	if eqm < 0 {
		return 0xff
	}
	for i, a := range atMost {
		if eqm <= a {
			return code[i]
		}
	}
	return 0xff
}

// m10Init takes the settings of MNP 10 for a call.
func (m *mnp) m10Init(cfg Config) {
	m.m10Offer = cfg.MNP10 && m.ourMode == 3
	m.cfgCell = cfg.MNP10Cellular
	m.cfgLowest = min(max(cfg.MNP10Lowest, 0), 2)
	m.cfgLevel = cfg.MNP10Level
	m.cfgT19 = !cfg.MNP10NoT19
	m.cfgExt = !cfg.MNP10NoExt
	m.cfgLong = cfg.MNP10Long
	m.cfgTop = cfg.MNP10Top
	if m.cfgTop <= 0 {
		m.cfgTop = 33600
	}
	m.m10 = false
}

// m10StartLink clears what the LRs agree, at the start of the
// establishment.
func (m *mnp) m10StartLink() {
	m.m10Cut = false
	m.m10, m.cell, m.ext, m.upgraded = false, false, false, false
	m.m10Seen = false
	m.sh = m10ShIdle
	m.rungs = m.rungs[:0]
	m.cur = -1
	m.tickBits = 0
}

// m10Local0C makes our parameter 0x0C: the feature octet (shifts only
// on the modulations that the DeskPorte shifts on; 2400 and 1200 by -Q
// and the top speed; the cellular mode), the mask of V.32bis, that of
// V.34 (or V.FC) when the call is on it. Then our 0xC0.
func (m *mnp) m10Local0C() {
	mods := m.m10Mods()
	cur := m.m10Mod()
	b := &m.m10Ours
	*b = [4]byte{m10FRsvd}
	if mods&cur.Bit() != 0 && cur < ModNone &&
		(cur == ModV34 || cur == ModV32B || cur == ModV22B || cur == ModV22) {
		b[0] |= m10FFallback | m10FFallFwd
	}
	if m.cfgLowest >= 2 && m.cfgTop >= 1200 {
		b[0] |= m10F1200
	}
	if m.cfgLowest >= 1 && m.cfgTop > 1200 {
		b[0] |= m10F2400
	}
	if m.cfgCell && m.cfgTop > 600 {
		b[0] |= m10FCell
	}
	if mods&ModV32B.Bit() != 0 {
		for _, v := range m10V32Bits {
			if v.rate <= m.cfgTop {
				b[1] |= v.bit
			}
		}
	}
	if cur == ModV34 || cur == ModVFC {
		for r := 2400; r <= 33600; r += 2400 {
			bit := m10V34Bit(r)
			// (2400 only as the top speed, as the DeskPorte has it)
			if bit == 0 || r > m.cfgTop || (r == 2400 && m.cfgTop > 2400) ||
				(cur == ModVFC && (r < 14400 || r > 28800)) {
				continue
			}
			b[bit>>8] |= byte(bit)
		}
		if cur == ModV34 {
			b[2] |= 1
		} else {
			b[2] = 0
		}
	}
	m.m10OursN = 2
	if b[2] != 0 || b[3] != 0 {
		m.m10OursN = 4
	}
	// 0xC0: the modulations, and shifts if the call is on one of them.
	m.extOurs = mods &^ m.failedMods
	m.extFlagsOurs = 0
	if m.cfgExt {
		m.extFlagsOurs = m10XOn
		if cur < ModNone && m.extOurs&cur.Bit() != 0 {
			m.extFlagsOurs |= m10XFallback | m10XFallFwd
		}
	}
}

// m10LR adds the parameters of MNP 10 to our LR from b[n]: 0x0C, 0xC0
// (D-Modem's), 0x0D, and 0x11 of the originator (the responder: those
// that the LR of the initiator had). It returns the new length.
//
// The LR of the initiator stays within m10LRMax octets, because some
// modems refuse a longer LR (the SM56, HSF, Broadcom and Agere
// modems). 0xC0 (shorter as needed), 0x0D and 0x11 go only where they
// fit. 0x11 also stops the PCTel modem, so it goes only with cfgLong.
// When 0x0C does not fit (V.42bis offered), the LR does not offer MNP
// 10. cfgLong (S113 bit 2) sends all of them, with no limit.
func (m *mnp) m10LR(b []byte, n int) int {
	if !m.m10Offer || (!m.initiator && !m.m10Seen) {
		return n
	}
	full := !m.initiator || m.cfgLong
	fits := func(l int) bool { return full || n+l <= m10LRMax }
	m.m10Local0C()
	if !fits(2 + m.m10OursN) {
		// (No MNP 10 in this LR: buildLR clears the bit of
		// parameter 8.)
		m.link.logf("mnp10: no space in the LR: not offered.")
		m.m10Cut = true
		return n
	}
	b[n], b[n+1] = m10PIM10, byte(m.m10OursN)
	n += 2
	n += copy(b[n:], m.m10Ours[:m.m10OursN])
	if m.cfgExt && (m.initiator || m.extTheirs != 0) && fits(5) {
		mods := m.extOurs
		top := m.cfgTop / 100
		l := 3
		switch {
		case fits(9):
			l = 7
		case fits(8):
			l = 6
		case fits(6):
			l = 4
		}
		b[n], b[n+1], b[n+2], b[n+3], b[n+4] = m10PIExt, byte(l), m.extFlagsOurs, byte(mods), byte(mods>>8)
		n += 5
		if l >= 4 {
			b[n] = byte(mods >> 16)
			n++
		}
		if l >= 6 {
			b[n], b[n+1] = byte(top), byte(top>>8)
			n += 2
		}
		if l >= 7 {
			b[n] = byte(m.cfgLowest)
			n++
		}
	}
	if fits(4) {
		dbm, eqm := m.m10Line()
		b[n], b[n+1], b[n+2], b[n+3] = m10PIQuality, 2, byte(m10GCode(dbm)), byte(m10ECode(eqm))
		n += 4
	}
	if m.initiator && m.cfgLong {
		b[n], b[n+1], b[n+2] = m10PIOrig, 1, 0
		n += 3
	}
	return n
}

// upgradeParams appends the parameters of our LR for the XID of V.42
// (-K1) to b: k, the optimization (with MNP 10), the compression of MNP
// 5 and 7, then those of MNP 10 (8 on). It returns b.
//
//   - b: the XID so far.
//   - initiator: this end sends the XID command.
func (m *mnp) upgradeParams(b []byte, initiator bool) []byte {
	var tmp [mnpUpgradeMax + 64]byte
	m.initiator = initiator
	k, opt := m.k, m.opt
	if initiator {
		k, opt = m.ourK, m.ourOpt|m10OptM10
	}
	n := copy(tmp[:], []byte{3, 1, byte(k), 8, 1, byte(opt)})
	if m.ourMNP5 || m.ourMNP7 {
		var p9 byte
		if m.ourMNP5 {
			p9 = mnpP9MNP5
		}
		if m.ourMNP7 {
			p9 |= mnpP9MNP7
		}
		tmp[n], tmp[n+1], tmp[n+2] = 9, 1, p9
		n += 3
	}
	// the parameters of MNP 10 as an initiator's that fit (0x0C, 0x0D
	// and 0xC0; not 0x11)
	was, long := m.initiator, m.cfgLong
	m.initiator, m.cfgLong = true, false
	n = m.m10LR(tmp[:], n)
	m.initiator, m.cfgLong = was, long
	return append(b, tmp[:min(n, mnpUpgradeMax)]...)
}

// upgradeRx takes the parameters of MNP in the XID of the remote, as
// those of an LR (constant parameter 2, framing mode 3). It returns
// true when MNP 10 is agreed.
//
//   - p: the parameters.
//   - initiator: this end sent the XID command.
func (m *mnp) upgradeRx(p []byte, initiator bool) bool {
	if len(p) > mnpUpgradeMax {
		return false
	}
	h := append([]byte{byte(5 + len(p)), mnpLR, 2, 2, 1, 3}, p...)
	m.initiator = initiator
	m.upgraded = true
	if !m.rxLR(h) || !m.m10 {
		m.upgraded = false
		return false
	}
	return true
}

// upgradeStart starts the link after the XIDs agreed on MNP 10: HDLC
// frames, the LA of the initiator (the confirmation of the LRs) first;
// the responder waits for it.
//
//   - initiator: this end sent the XID command.
func (m *mnp) upgradeStart(initiator bool) {
	m.initiator = initiator
	m.upgraded = true
	m.bitTx = true
	m.tries = 1
	m.heard = true
	m.tStart = 0
	if initiator {
		m.phase = mnpConfirm
		m.t401 = 0
	} else {
		m.phase = mnpRespond
		m.t401 = m.t401Est()
	}
}

// m10RxLR takes the parameters of MNP 10 from the LR of the remote (h
// with the length indication).
func (m *mnp) m10RxLR(h []byte) {
	m.m10Seen = false
	m.m10Theirs = [4]byte{}
	m.extTheirs, m.extFlagsTheirs = 0, 0
	m.p11 = false
	m.firstG, m.firstE = -1, -1
	m.m10Opt = 0
	for i := 3; i+2 <= len(h) && i+2+int(h[i+1]) <= len(h); i += 2 + int(h[i+1]) {
		pi, pl := h[i], int(h[i+1])
		pv := h[i+2 : i+2+pl]
		switch pi {
		case m10PIOpt:
			if pl >= 1 {
				m.m10Opt = int(pv[0])
			}
		case m10PIM10:
			m.m10Seen = true
			m.m10Theirs = [4]byte{}
			copy(m.m10Theirs[:], pv)
		case m10PIOld:
			// The older form: two octets before those of 0x0C.
			if pl >= 3 && !m.m10Seen {
				m.m10Seen = true
				m.m10Theirs = [4]byte{}
				copy(m.m10Theirs[:], pv[2:])
			}
		case m10PIQuality:
			if pl >= 2 {
				m.firstG, m.firstE = int(pv[0]), int(pv[1])
			}
		case m10PIExt:
			// (3 octets: the modulations of the dial-up line only)
			if pl >= 3 && pv[0]&m10XOn != 0 {
				m.extFlagsTheirs = pv[0]
				m.extTheirs = uint32(pv[1]) | uint32(pv[2])<<8
				if pl >= 4 {
					m.extTheirs |= uint32(pv[3]) << 16
				}
				if pl >= 6 {
					if top := (int(pv[4]) | int(pv[5])<<8) * 100; top > 0 && top < m.cfgTop {
						m.cfgTop = top
					}
				}
				if pl >= 7 && int(pv[6]) < m.cfgLowest {
					m.cfgLowest = int(pv[6])
				}
			}
		case m10PIOrig:
			m.p11 = true
		}
	}
}

// m10Agree finds what the two LRs agreed for MNP 10 (each side alike):
// bit 4 of parameter 8 with framing mode 3, 0x0C ANDed (its cellular
// bit ORed), the mask of V.32bis cleared where that of V.34 is left
// (except between two D-Modems). It returns false when the LR of the
// remote cannot be taken (an originator given 0x11).
//
//   - initiator: we sent the first LR.
func (m *mnp) m10Agree(initiator bool) bool {
	m.m10, m.cell, m.ext = false, false, false
	m.fbOK, m.ffOK = false, false
	if !m.m10Offer || m.m10Cut {
		return true
	}
	if initiator && m.p11 && !m.upgraded {
		m.link.logf("mnp10: parameter 0x11 from the answerer.")
		return false
	}
	opt := m.m10Opt & m10OptKnown
	if opt&m10OptV42 != 0 {
		opt &= 0x7f
	}
	if opt&m10OptM10 == 0 || m.mode != 3 || !m.m10Seen {
		return true
	}
	m.m10Local0C()
	for i := range m.m10Agreed {
		m.m10Agreed[i] = m.m10Ours[i] & m.m10Theirs[i]
	}
	if (m.m10Ours[0]|m.m10Theirs[0])&m10FCell != 0 {
		m.m10Agreed[0] |= m10FCell
	}
	m.ext = m.cfgExt && m.extFlagsTheirs&m10XOn != 0 && m.extFlagsOurs&m10XOn != 0
	a := &m.m10Agreed
	if !m.ext && (a[2]&0xfe != 0 || a[3] != 0) {
		a[1] = 0
	}
	if a[0]&m10FActive == 0 && a[1] == 0 && a[2]&0xfe == 0 && a[3] == 0 && !m.ext {
		return true
	}
	m.m10 = true
	m.cell = a[0]&m10FCell != 0
	m.fbOK = a[0]&m10FFallback != 0
	m.ffOK = a[0]&m10FFallFwd != 0
	if m.ext {
		f := m.extFlagsOurs & m.extFlagsTheirs
		m.fbOK, m.ffOK = f&m10XFallback != 0, f&m10XFallFwd != 0
	}
	m.opt |= m10OptM10
	m.link.logf("mnp10: agreed: %02x %02x %02x %02x%s%s%s%s.", a[0], a[1], a[2], a[3],
		cond(m.cell, ", cellular"), cond(m.fbOK, ", fallback"), cond(m.ffOK, ", fall forward"),
		cond(m.ext, ", D-Modem's modulations"))
	return true
}

// cond returns s when ok, else "".
func cond(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

// m10Ladder makes the rungs that the call may go to: between two
// D-Modems each modulation that both can run (and that has not failed
// in this call) within the top speed and -Q; else those of the class
// of the modulation of the call, from 0x0C.
func (m *mnp) m10Ladder() {
	a := &m.m10Agreed
	cur := m.m10Mod()
	var common uint32
	if m.ext {
		common = m.extOurs & m.extTheirs &^ m.failedMods
	}
	lowest := 0
	switch m.cfgLowest {
	case 0:
		lowest = 4800
	case 1:
		lowest = 2400
	}
	m.rungs = m.rungs[:0]
	for _, r := range m10Rates {
		var ok bool
		switch {
		case m.ext:
			ok = common&r.mod.Bit() != 0 && (r.rate <= m.cfgTop || r.rate == 56000) && r.rate >= lowest
			// (the bits of 0x0C that the DeskPorte has, as it has them)
			switch r.mod {
			case ModV22B:
				ok = ok && a[0]&m10F2400 != 0
			case ModV22:
				ok = ok && a[0]&m10F1200 != 0
			}
		case r.mod == ModV34 || r.mod == ModVFC:
			bit := m10V34Bit(r.rate)
			ok = cur == r.mod && bit != 0 && a[bit>>8]&byte(bit) != 0 &&
				(a[2]&1 != 0) == (r.mod == ModV34) &&
				(r.mod == ModV34 || (r.rate >= 14400 && r.rate <= 28800))
		case r.mod == ModV32B || r.mod == ModV22B || r.mod == ModV22:
			ok = cur == ModV32B || cur == ModV22B || cur == ModV22
			switch r.mod {
			case ModV22B:
				ok = ok && a[0]&m10F2400 != 0
			case ModV22:
				ok = ok && a[0]&m10F1200 != 0
			default:
				var bit byte
				for _, v := range m10V32Bits {
					if v.rate == r.rate {
						bit = v.bit
					}
				}
				ok = ok && a[1]&bit != 0
			}
		}
		if ok && len(m.rungs) < m10MaxRungs {
			m.rungs = append(m.rungs, r)
		}
	}
	slices.SortStableFunc(m.rungs, func(x, y rung) int { return y.rate - x.rate })
}

// m10Find returns the rung of mod at rate: that one, else the highest
// of mod below rate, else the highest of the ladder at or below rate
// (the first of its own modulation); -1 for none.
func (m *mnp) m10Find(mod Mod, rate int) int {
	for i, r := range m.rungs {
		if r.mod == mod && r.rate <= rate {
			return i
		}
	}
	// The one rung of PCM, whatever its rates now.
	for i, r := range m.rungs {
		if r.mod == mod && r.rate == 56000 {
			return i
		}
	}
	for i, r := range m.rungs {
		if r.rate <= rate {
			return i
		}
	}
	return -1
}

// m10Next returns the next rung up (or down): the nearest rate above
// (below) that of the current rung, in its modulation if it has the
// rate, else the first that does; -1 for none.
func (m *mnp) m10Next(up bool) int {
	if m.cur < 0 {
		return -1
	}
	c := m.rungs[m.cur]
	target := 0
	for _, r := range m.rungs {
		if up && r.rate > c.rate && (target == 0 || r.rate < target) ||
			!up && r.rate < c.rate && r.rate > target {
			target = r.rate
		}
	}
	if target == 0 {
		return -1
	}
	first := -1
	for i, r := range m.rungs {
		if r.rate != target {
			continue
		}
		if r.mod == c.mod {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// m10Reset resets the state of the shifts (after the start of the link
// and each shift): P, X, H, the probes, the reports, the hold-offs.
func (m *mnp) m10Reset() {
	m.pktP = 0x20
	m.errX = 0
	m.health = 9
	m.ltAgainSince = false
	m.xHighSecs = 0
	m.lmiS, m.lmiA, m.lmiR = 0, 0, 0
	m.t9Due, m.probeDue = false, false
	m.probeTicks = 0
	m.peerG, m.peerE = 0xff, 0xff
	m.holdoff, m.holdoffLen = m10HoldoffStart, m10HoldoffStart
	m.postHold = m10PostHold
	m.sig, m.sigCopies = 0, 0
	m.ticks, m.secTicks, m.t19Ticks = 0, 0, 0
	m.eqmSum, m.eqmN, m.eqmWins, m.eqmNone = 0, 0, 0, 0
	m.sh, m.shTicks = m10ShIdle, 0
	m.shRestart, m.shResponder = false, false
}

// m10Start starts MNP 10 with the data phase: the ladder and the rung
// of the call, P from the rate, the start of the cellular transmit
// level.
func (m *mnp) m10Start() {
	m.cur = -1
	m.rungs = m.rungs[:0]
	m.failedMods = 0
	m.shFails = 0
	m.cellTries = 2
	m.shifts = 0
	m.ffFailed = false
	if !m.m10 {
		return
	}
	m.m10Ladder()
	m.cur = m.m10Find(m.m10Mod(), m.rate())
	m.m10Reset()
	m.pktP = 0xc0
	if m.rate() <= 2400 {
		m.pktP = 0x20
	}
	name, rate := "none", 0
	if m.cur >= 0 {
		name, rate = m.rungs[m.cur].mod.String(), m.rungs[m.cur].rate
	}
	m.link.logf("mnp10: %d rungs, on %d (%s %d).", len(m.rungs), m.cur, name, rate)
	if m.cell {
		// @M: 8 for @M0, 20 for @M1, @M - 10 from @M10.
		switch {
		case m.cfgLevel == 0:
			m.lvl = 8
		case m.cfgLevel == 1:
			m.lvl = 20
		case m.cfgLevel >= 10:
			m.lvl = m.cfgLevel - 10
		default:
			m.lvl = 0
		}
		m.lvl = min(m.lvl, 25)
		m.prevE, m.prevLvl = -1, -1
		m.lvlFirst = true
		m.m10TxLevel(m.lvl)
		if m.firstG >= 0 && m.firstG != 0xff && m.firstE != 0xff {
			m.txLevelReport(m.firstG, m.firstE)
		}
	}
}

// ltSize returns the information field of our LT now: P + 1 with the
// 256-octet option (8 at least), else N401.
func (m *mnp) ltSize() int {
	if !m.m10 || m.opt&1 == 0 {
		return m.n401
	}
	return min(m.n401, max(m.pktP, 7)+1)
}

// m10Clock counts the ticks of the bits that went out. It returns false
// while the pumps change (no timer runs then), or when the data phase
// ended.
//
//   - bits: the bits that went out.
func (m *mnp) m10Clock(bits int) bool {
	if !m.m10 || m.phase != mnpData {
		return true
	}
	if m.sh == m10ShPump {
		return false
	}
	m.tickBits += bits
	per := max(1, m.rate()/80)
	for m.tickBits >= per && m.phase == mnpData && m.sh != m10ShPump {
		m.tickBits -= per
		m.m10Tick()
	}
	return m.phase == mnpData
}

// m10Tick runs one tick: the local line, the timer of the probe, the
// timers of the shift, :T19, and once a second the shift policy.
func (m *mnp) m10Tick() {
	m.ticks++
	dbm, eqm := m.m10Line()
	m.g, m.e = m10GCode(dbm), m10ECode(eqm)
	if eqm < 0 {
		m.eqmNone = min(m.eqmNone+1, 1000)
	} else {
		m.eqmNone = 0
		m.eqmSum += min(eqm, 255)
		if m.eqmN++; m.eqmN >= 16 {
			copy(m.eqmWin[1:], m.eqmWin[:3])
			m.eqmWin[0] = m.eqmSum / 16
			m.eqmWins = min(m.eqmWins+1, 4)
			m.eqmSum, m.eqmN = 0, 0
		}
	}
	if m.opt&1 != 0 {
		if m.probeTicks++; m.probeTicks >= m10ProbeTicks {
			m.probeTicks = 0
			m.probeDue = true
		}
	}
	if m.cfgT19 && m.rate() <= 1200 {
		if m.t19Ticks++; m.t19Ticks >= m10T19Ticks {
			m.link.logf("mnp10: :T19: nothing for 120 s at 1200 bit/s.")
			m.t19Ticks = 0
			m.fail(4)
			return
		}
	}
	switch m.sh {
	case m10ShFFReq:
		if m.shTicks--; m.shTicks <= 0 {
			m.link.logf("mnp10: fall forward unanswered.")
			m.holdoffLen = min(m.holdoffLen*2, m10HoldoffMax)
			m.holdoff = m.holdoffLen
			m.sh = m10ShIdle
		}
	case m10ShFBReq:
		if m.sigCopies == 0 {
			if m.shTicks--; m.shTicks <= 0 {
				m.m10Go(m.m10Next(false), false)
			}
		}
	case m10ShResync:
		if m.shTicks--; m.shTicks <= 0 {
			m.link.logf("mnp10: no frame after the shift.")
			m.fail(4)
		}
	}
	if m.secTicks++; m.secTicks >= m10TicksS {
		m.secTicks = 0
		m.m10Second()
	}
}

// ffTest runs the tests of a fall forward: P full (not with auto-rate),
// the error average and the smoothed EQM good, a rung above. The
// responder tests P alone, and nothing with auto-rate.
//
//   - responder: the remote asked for it.
func (m *mnp) ffTest(responder bool) bool {
	if m.cur < 0 || m.m10Next(true) < 0 {
		return false
	}
	auto := m10AutoRate(m.rungs[m.cur].mod)
	if responder {
		return auto || m.pktP >= m10PFull
	}
	if !auto && m.pktP < m10PFull || m.errX > m10XGood {
		return false
	}
	// No EQM from this pump: P full and X low are the word of the
	// line.
	if m.eqmWins < 4 {
		return m.eqmNone >= 4*16
	}
	sum := 0
	for _, w := range m.eqmWin {
		sum += w
	}
	return sum/4 <= m10EQMGood
}

// m10Second runs once a second: the hold-offs; with no shift going on,
// a fall forward or a fallback asked for when the line says so.
func (m *mnp) m10Second() {
	if m.holdoff > 0 {
		m.holdoff--
	}
	if m.postHold > 0 {
		m.postHold--
	}
	if m.cell && m.errX >= m10XHigh {
		m.xHighSecs++
	} else {
		m.xHighSecs = 0
	}
	if m.sh != m10ShIdle || m.phase != mnpData {
		return
	}
	if m.ffOK && m.holdoff == 0 && m.ffTest(false) {
		m.ffStart()
		return
	}
	if m.fbOK && m.postHold == 0 && m.m10Next(false) >= 0 &&
		(m.cell && m.xHighSecs >= 5 || !m.cell && m.errX >= m10XHigh || m.health <= 0) {
		m.fbStart()
	}
}

// ffStart asks for our fall forward: 04, its answer awaited 4 s.
func (m *mnp) ffStart() {
	m.link.logf("mnp10: fall forward asked.")
	m.sh, m.shTicks = m10ShFFReq, m10FFWait
	m.shResponder = false
	m.sig, m.sigCopies = m10SFFReq, 1
}

// fbStart asks for our fallback: 02 up to 6 times, then 1 s for the
// answer.
func (m *mnp) fbStart() {
	m.link.logf("mnp10: fallback asked (X %d, H %d).", m.errX, m.health)
	m.sh, m.shTicks = m10ShFBReq, m10FBWait
	m.shResponder = false
	m.sig, m.sigCopies = m10SFBReq, m10FBCopies
}

// m10Go changes the pumps to rung target (up or down) once our last
// signal is out.
func (m *mnp) m10Go(target int, up bool) {
	if target < 0 {
		m.sh = m10ShIdle
		return
	}
	if m.sigCopies != 0 {
		m.sh, m.shTarget, m.shUp = m10ShGo, target, up
		return
	}
	m.m10Pump(target, up, m.shRestart)
}

// m10Pump changes the pumps to rung target: a retrain or a rate
// renegotiation (V.34 going up, V.32bis) in the same modulation, else
// its start-up (or always with restart: no pump runs). The link waits
// for MNP10ShiftDone.
func (m *mnp) m10Pump(target int, up, restart bool) {
	t := m.rungs[target]
	from := ModNone
	if m.cur >= 0 {
		from = m.rungs[m.cur].mod
	}
	s := Shift{Mod: t.mod, Rate: t.rate, Up: up, Lead: !m.shResponder, Kind: ShiftRestart}
	if !restart && from == t.mod && m10InPump(t.mod) {
		// The renegotiation of V.32bis goes either way; V.34 picks
		// its own rate (no higher than that of its start-up).
		s.Kind = ShiftRetrain
		if up && t.mod == ModV34 || t.mod == ModV32B || t.mod == ModV32T {
			s.Kind = ShiftReneg
		}
	}
	m.shFrom, m.shTarget, m.shUp = m.cur, target, up
	m.sh = m10ShPump
	m.sig, m.sigCopies = 0, 0
	kind := [...]string{"retrain", "rate renegotiation", "start-up"}[s.Kind]
	m.link.logf("mnp10: %s to %s %d (%s).", cond(up, "up")+cond(!up, "down"), t.mod, t.rate, kind)
	m.shRestart = s.Kind == ShiftRestart
	o := m.m10Owner()
	if o == nil || !o.MNP10Shift(s) {
		m.shiftFailed()
	}
}

// shiftFailed handles pumps that could not change: back to where the
// call came from (a fall forward), or further down (another modulation
// between two D-Modems; 1200 bit/s in the cellular mode); else the end.
func (m *mnp) shiftFailed() {
	target, from, up := m.shTarget, m.shFrom, m.shUp
	m.link.logf("mnp10: the change failed.")
	if m.shFails++; m.shFails > m10MaxFails {
		m.fail(4)
		return
	}
	if up {
		m.ffFailed = true
		m.holdoffLen = min(m.holdoffLen*2, m10HoldoffMax)
		// A modulation that would not start is not tried again.
		if m.ext && target >= 0 && from >= 0 && m.rungs[target].mod != m.rungs[from].mod {
			back := m.rungs[from]
			m.failedMods |= m.rungs[target].mod.Bit()
			m.m10Ladder()
			m.cur = m.m10Find(back.mod, back.rate)
		} else {
			m.cur = from
		}
		if m.cur >= 0 {
			m.m10Pump(m.cur, false, true)
			return
		}
		m.fail(4)
		return
	}
	next := -1
	if m.ext && target >= 0 {
		t := m.rungs[target]
		m.failedMods |= t.mod.Bit()
		m.m10Ladder()
		next = m.m10Find(ModNone, t.rate)
	}
	if next < 0 && m.cell && m.cellTries > 0 && len(m.rungs) > 0 {
		m.cellTries--
		next = len(m.rungs) - 1
	}
	if next < 0 {
		m.fail(4)
		return
	}
	m.cur = -1
	m.m10Pump(next, false, true)
}

// shiftDone takes the end of the change of the pumps.
//
//   - ok: the pumps changed.
func (m *mnp) shiftDone(ok bool) {
	if m.sh != m10ShPump {
		return
	}
	if !ok {
		m.shiftFailed()
		return
	}
	m.shFails = 0
	m.shifts++
	t := m.rungs[m.shTarget]
	// The rung that the pump came up on (it may pick another rate).
	if m.cur = m.m10Find(m.m10Mod(), m.rate()); m.cur < 0 {
		m.cur = m.shTarget
	}
	m.link.logf("mnp10: shifted to %s %d (asked %s %d).", m.rungs[m.cur].mod, m.rate(), t.mod, t.rate)
	responder, failed, hold := m.shResponder, m.ffFailed, m.holdoffLen
	m.m10Reset()
	if failed {
		m.holdoffLen, m.holdoff = hold, hold
		m.ffFailed = false
	}
	// The LTs outstanding go again at the new rate.
	if m.vs != m.una {
		m.nxt = m.una
		m.t401 = m.t401Data()
	}
	m.t404 = 0
	if responder {
		m.sh, m.shTicks = m10ShResync, m10ResyncWait
	} else {
		m.probeDue = true
		m.sh = m10ShIdle
	}
	if m.cell {
		m.m10TxLevel(m.lvl)
	}
}

// buildT8 makes a signal of type 8.
func (m *mnp) buildT8(sub byte) *Frame {
	f := m.ctrlFrame(3)
	m.ctrlBuf[1], m.ctrlBuf[2] = mnpT8, sub
	return f
}

// buildProbe makes an LMI probe: S then R (and G, E in the cellular
// mode). It returns nil with 127 outstanding.
func (m *mnp) buildProbe() *Frame {
	s := m.lmiS
	next := inc7(s)
	if next&0x7f == m.lmiA&0x7f {
		return nil
	}
	m.lmiS = next
	n := 5
	if m.cell {
		n = 7
	}
	f := m.ctrlFrame(n)
	m.ctrlBuf[1], m.ctrlBuf[2], m.ctrlBuf[3], m.ctrlBuf[4] = mnpT8, m10SLMI, s, m.lmiR
	if m.cell {
		m.ctrlBuf[5], m.ctrlBuf[6] = byte(m.g), byte(m.e)
	}
	m.t9Due = false
	return f
}

// buildT9 makes a type 9: an LA with R.
func (m *mnp) buildT9() *Frame {
	f := m.buildLA()
	if f.size == 4 {
		// 03 05 NR NK -> 04 09 R NR NK
		m.ctrlBuf[4], m.ctrlBuf[3], m.ctrlBuf[2], m.ctrlBuf[1] = m.ctrlBuf[3], m.ctrlBuf[2], m.lmiR, mnpT9
		f = m.ctrlFrame(5)
	} else {
		// 07 05 01 01 NR 02 01 NK -> 08 09 R 01 01 NR 02 01 NK
		copy(m.ctrlBuf[3:9], m.ctrlBuf[2:8])
		m.ctrlBuf[2], m.ctrlBuf[1] = m.lmiR, mnpT9
		f = m.ctrlFrame(9)
	}
	m.t9Due = false
	return f
}

// buildAck makes the acknowledgement of the data phase: a type 9 when
// a probe wants its R, else an LA.
func (m *mnp) buildAck() *Frame {
	if m.m10 && m.t9Due {
		return m.buildT9()
	}
	return m.buildLA()
}

// m10Frame returns the frames of MNP 10 that go before the LTs: a
// signal, a probe; nil for none.
func (m *mnp) m10Frame() *Frame {
	if m.sigCopies > 0 {
		m.sigCopies--
		return m.buildT8(m.sig)
	}
	if m.probeDue && m.opt&1 != 0 && m.sh != m10ShFFReq {
		m.probeDue = false
		m.probeTicks = 0
		if f := m.buildProbe(); f != nil {
			return f
		}
	}
	return nil
}

// m10Sent takes a frame that went out: X, and the change of the
// responder once its answer went.
func (m *mnp) m10Sent(f *Frame) {
	if !m.m10 || m.phase != mnpData {
		return
	}
	if m.cur < 0 || !m10AutoRate(m.rungs[m.cur].mod) {
		x := max(0, m.errX-m.errX/16-2)
		if m.ltAgainSince {
			x += 16
		}
		m.errX = min(x, 255)
	}
	m.ltAgainSince = false
	if f == &m.ctrl && m.ctrlBuf[1] == mnpT8 && m.sh == m10ShGo && m.sigCopies == 0 {
		m.m10Pump(m.shTarget, m.shUp, m.shRestart)
	}
}

// m10LTAgain counts an LT that goes again: P shrinks, X counts it.
func (m *mnp) m10LTAgain() {
	if !m.m10 {
		return
	}
	m.ltAgainSince = true
	if m.opt&1 != 0 {
		m.pShrink()
	}
}

// pGrow grows P by d acknowledged probes.
func (m *mnp) pGrow(d int) {
	for range d {
		add := 4
		switch {
		case m.pktP < 0x40:
			add = 16
		case m.pktP < 0x80:
			add = 12
		case m.pktP < 0xc0:
			add = 8
		}
		if m.rate() <= 1200 {
			add = add/2 + 1
		}
		m.pktP = min(m.pktP+add, 255)
	}
	if m.pktP > 0x10 {
		m.health = 8
	}
}

// pShrink shrinks P for an LT sent again; H falls when P is small.
func (m *mnp) pShrink() {
	m.pktP = max(0, m.pktP-(m.pktP*45/256+1))
	if m.pktP < 0x11 && m.health > 0 {
		m.health--
	}
}

// rxAck takes an acknowledgement R' of our probes (in a probe or a type
// 9).
func (m *mnp) rxAck(r byte) {
	if (r^m.lmiS)&0x80 != 0 {
		m.lmiS, m.lmiA = r, r
		if m.ticks >= m10HalveAfter {
			m.pktP = max(m.pktP/2, 7)
		}
		return
	}
	d := int((r - m.lmiA) & 0x7f)
	if d == 0 {
		return
	}
	m.lmiA = r
	if m.opt&1 != 0 {
		m.pGrow(d)
	}
}

// rxProbe takes a probe 08 0A Q R' (G E).
func (m *mnp) rxProbe(h []byte) {
	if len(h) < 5 {
		return
	}
	q, r := h[3], h[4]
	m.t9Due = true
	switch {
	case m.lmiR == q:
		m.lmiR = inc7(m.lmiR)
	case (m.lmiR^q)&0x80 == 0:
		m.lmiR ^= 0x80
	}
	if h[0] >= 6 && len(h) >= 7 {
		m.rxReport(int(h[5]), int(h[6]))
	}
	m.rxAck(r)
}

// rxReport takes the line report of the remote (cellular).
func (m *mnp) rxReport(g, e int) {
	m.peerG, m.peerE = g, e
	if m.cell && g != 0xff && e != 0xff {
		m.txLevelReport(g, e)
	}
}

// txLevelReport climbs the transmit level on the eye quality of the
// remote, bounded by its receive level (the rules of the 10EC section).
// The level found goes out with the next report, not at 1200 bit/s.
//
//   - g, e: the receive level and the eye quality of the remote.
func (m *mnp) txLevelReport(g, e int) {
	tTable := [...]int{
		0x2b, 0x2a, 0x28, 0x27, 0x26, 0x25, 0x23, 0x22, 0x21, 0x1f,
		0x1e, 0x1d, 0x1b, 0x1a, 0x18, 0x17, 0x16, 0x14, 0x13, 0x12,
		0x10, 0x0f, 0x0e, 0x0c, 0x0b, 0x0a, 0x08, 0x07, 0x06, 0x04,
		0x03, 0x02, 0x01, 0x00}
	l := m.lvl
	t := l
	if g < 0x29 {
		count := 0
		for _, v := range tTable {
			if v > g {
				count++
			}
		}
		t = 0x2d - count - 10
	}
	h := max(t, l) - l
	var next int
	switch {
	case m.prevE < 0 || m.lvlFirst || l == m.prevLvl:
		switch {
		case l < 8:
			next = l + 2
		case l >= 0x11:
			next = l - 2
		case t >= 0x16:
			next = l - 2
		default:
			next = l + 2
		}
	case e <= m.prevE:
		next = l - 2
		if l > m.prevLvl {
			next = l + 2
		}
	default:
		next = l + 4
		if l > m.prevLvl {
			next = l - 4
		}
	}
	next = max(min(next, 25, 30-h), 0)
	m.prevE, m.prevLvl = e, l
	m.lvlFirst = false
	if next != m.lvl && m.rate() > 1200 {
		m.lvl = next
		m.m10TxLevel(m.lvl)
	}
}

// rxT8 takes a frame of type 8 (h with the length indication).
func (m *mnp) rxT8(h []byte) {
	if len(h) < 3 {
		return
	}
	sub := h[2]
	if sub == m10SLMI {
		m.rxProbe(h)
		return
	}
	if m.sh == m10ShPump {
		return
	}
	switch sub {
	case m10SFBReq:
		if !m.fbOK || m.sh == m10ShGo {
			break
		}
		if m.sh == m10ShFBReq {
			// Crossing requests: both go down.
			m.sigCopies = 0
			m.m10Go(m.m10Next(false), false)
			break
		}
		m.link.logf("mnp10: fallback asked by the remote.")
		m.shResponder = true
		m.sig, m.sigCopies = m10SFBAck, 1
		m.shRestart = false
		m.m10Go(m.m10Next(false), false)
		if m.sh == m10ShIdle {
			// Nowhere to go: no answer after all.
			m.sigCopies = 0
		}
	case m10SFBAck:
		if m.sh == m10ShFBReq {
			m.sigCopies = 0
			m.m10Go(m.m10Next(false), false)
		}
	case m10SFFReq:
		if !m.ffOK {
			break
		}
		if m.sh == m10ShFFReq {
			// Crossing: an accept.
			m.shResponder = false
			m.sig, m.sigCopies = m10SFFAck, 1
			m.m10Go(m.m10Next(true), true)
			break
		}
		if m.sh != m10ShIdle {
			break
		}
		auto := m.cur >= 0 && m10AutoRate(m.rungs[m.cur].mod)
		if m.holdoff >= m10HoldoffRef && !auto || !m.ffTest(true) {
			m.link.logf("mnp10: fall forward refused.")
			m.sig, m.sigCopies = m10SFFNak, 1
			break
		}
		m.link.logf("mnp10: fall forward asked by the remote.")
		m.shResponder = true
		m.sig, m.sigCopies = m10SFFAck, 1
		m.shRestart = false
		m.m10Go(m.m10Next(true), true)
	case m10SFFAck:
		if m.sh == m10ShFFReq {
			m.shRestart = false
			m.m10Go(m.m10Next(true), true)
		}
	case m10SFFNak:
		if m.sh == m10ShFFReq {
			m.link.logf("mnp10: fall forward refused by the remote.")
			m.holdoff = m.holdoffLen
			m.sh = m10ShIdle
		}
	}
}

// rxT9 takes a type 9: an LA with the R of a probe after the type.
func (m *mnp) rxT9(h []byte) {
	if !m.m10 || (len(h) != 5 && len(h) != 9) {
		return
	}
	la := make([]byte, 0, 8)
	la = append(la, byte(len(h)-2), mnpLA)
	la = append(la, h[3:]...)
	m.rxLA(la)
	m.rxAck(h[2])
}

// m10Heard takes a frame of the data phase (its type): :T19, the wait
// of the responder after a shift.
func (m *mnp) m10Heard(typ byte) {
	if typ == mnpLA || typ == mnpT9 || typ == mnpT8 {
		m.t19Ticks = 0
	}
	if m.sh == m10ShResync {
		m.sh = m10ShIdle
	}
}

// m10Pumping tells that the pumps change: no frames go or come.
func (m *mnp) m10Pumping() bool { return m.m10 && m.sh == m10ShPump }

// m10Exit logs the shifts of the call.
func (m *mnp) m10Exit() {
	if m.m10 {
		m.link.logf("mnp10: %d rate shifts.", m.shifts)
	}
	m.m10 = false
	m.sh = m10ShIdle
}
