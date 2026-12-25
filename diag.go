// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// This file has the reports of the last call in the forms of other
// modems: AT&V1 (Rockwell's) and AT#UD (Microsoft's Unimodem
// diagnostics). They are as rockwell_stats and unimodem_diag of the C++
// modem.

// rateHistory is the most rates of each direction that a call keeps
// (V.59's txDataHistory and rxDataHistory).
const rateHistory = 16

// modInfo is what the reports know of a modulation.
type modInfo struct {
	// v59Name is V.59's name in modulationHistory ("" for none), and
	// v59High V.59's high-level object of a call with it (0 for none).
	v59Name string
	v59High int
	// v58 and v58PCM are V.58's gstnModulationSchemeActive (Table 6)
	// for a direction of a call with it, and for a PCM direction; -1
	// for none.
	v58, v58PCM int
}

// modInfos are the modulations that the reports name. Those not here
// have no codes.
var modInfos = map[pump.ID]modInfo{
	pump.V21:      {"V.21", 0x10, 0x1, 0x1},
	pump.V22:      {"V.22", 0x0E, 0x2, 0x2},
	pump.V23:      {"V.23", 0x0F, 0x4, 0x4},
	pump.V26:      {"V.26", 0, -1, -1},
	pump.V26ter:   {"V.26ter", 0, -1, -1},
	pump.V26bis:   {"V.26bis", 0, -1, -1},
	pump.V27ter:   {"V.27ter", 0, 0x8, 0x8},
	pump.V29:      {"V.29", 0, 0x9, 0x9},
	pump.V29FP:    {"V.29FastPOS", 0, -1, -1},
	pump.V22bis:   {"V.22bis", 0x0E, 0x3, 0x3},
	pump.V32:      {"V.32", 0x0D, 0xA, 0xA},
	pump.V32bis:   {"V.32bis", 0x0D, 0xB, 0xB},
	pump.V32Terbo: {"", 0, 0xB, 0xB}, // (V.58 has no V.32terbo: its V.32bis)
	pump.ZyX:      {"", 0, 0xB, 0xB}, // (nor ZyXEL's ZyX)
	pump.HST:      {"HST", 0, -1, -1},
	pump.VFC:      {"V.FC", 0, -1, -1},
	pump.V33:      {"V.33", 0, -1, -1},
	pump.V34:      {"V.34", 0x0C, 0xC, 0xC},
	pump.V18:      {"V.18", 0x23, -1, -1},
	pump.Bell201:  {"", 0, -1, -1},
	pump.Bell208:  {"", 0, -1, -1},
	pump.K56:      {"", 0, 0x81, 0x81},
	pump.X2:       {"", 0, -1, -1},
	// (V.58: V.90 issue 1, PCM one way and V.34 the other)
	pump.V90: {"V.90", 0x09, 0xC, 0xE},
	pump.V91: {"V.91", 0x0A, 0xF, 0xF},
	pump.V92: {"V.92", 0x0B, 0xC, 0xE},
	pump.PEP: {"PEP", 0, -1, -1},
	pump.VWB: {"", 0, -1, -1},
}

// v58Modulation returns V.58's gstnModulationSchemeActive for a
// direction of a call, -1 for a modulation without one.
//
//   - id: the modulation of the call.
//   - pcm: that direction is PCM.
func v58Modulation(id pump.ID, pcm bool) int {
	mi, ok := modInfos[id]
	switch {
	case !ok:
		return -1
	case pcm:
		return mi.v58PCM
	}
	return mi.v58
}

// addRate adds a rate to a rate history: not 0, and not the same as the
// last; the oldest goes when the history is full.
//
//   - h: the history.
//   - v: the rate in bit/s.
func addRate(h []int, v int) []int {
	if v == 0 || (len(h) > 0 && h[len(h)-1] == v) {
		return h
	}
	if len(h) == rateHistory {
		h = append(h[:0], h[1:]...)
	}
	return append(h, v)
}

// rateHistoryAdd keeps the rates of the call now in its histories. The
// lock is held.
//
//   - tx, rx: the rates in bit/s.
func (m *Modem) rateHistoryAdd(tx, rx int) {
	if !m.stats.connected || m.stats.ended {
		return
	}
	m.stats.txHist = addRate(m.stats.txHist, tx)
	m.stats.rxHist = addRate(m.stats.rxHist, rx)
}

// lastStats returns a copy of the statistics of the last call, with the
// figures of the pump and the link now when the call goes on, and the
// rates now.
func (m *Modem) lastStats() (st callStats, tx, rx int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stats.connected && !m.stats.ended {
		m.statsSnap()
	}
	st = m.stats
	st.txHist = append([]int(nil), st.txHist...)
	st.rxHist = append([]int(nil), st.rxHist...)
	return st, st.tx1, st.rx1
}

// ec tells that the call has error correction: LAPM or MNP.
func (st *callStats) ec() bool {
	return st.proto == link.LAPM.String() || st.proto == link.MNP.String()
}

// RockwellStats returns the lines of AT&V1: the statistics of the last
// call (or of this one) as Rockwell's controllers give them, each label
// padded with dots to 28 columns, a space, then the value; "No Previous
// Call" before the first call. A call that did not come up (and a fax
// call) has the termination reason only. N/A is a figure that the modem
// does not measure.
func (m *Modem) RockwellStats() []string {
	st, tx, rx := m.lastStats()
	if !st.call {
		return []string{"No Previous Call"}
	}
	var out []string
	row := func(label, value string) {
		out = append(out, label+strings.Repeat(".", max(0, 28-len(label)))+" "+value)
	}
	const na = "N/A"
	reason := "NONE"
	if st.ended {
		reason = st.cause.rockwell(st.connected)
	}
	row("TERMINATION REASON", reason)
	if st.fax || !st.connected {
		return out
	}
	d := &st.line
	row("LAST TX rate", rockwellRate(tx))
	row("HIGHEST TX rate", rockwellRate(highest(st.tx0, tx, st.txHist)))
	row("LAST RX rate", rockwellRate(rx))
	row("HIGHEST RX rate", rockwellRate(highest(st.rx0, rx, st.rxHist)))
	row("PROTOCOL", st.proto)
	comp := st.comp
	if comp == "V42bis" {
		comp = "V42Bis"
	}
	row("COMPRESSION", comp)
	if d.Have&pump.HaveNMSE != 0 {
		row("Line QUALITY", fmt.Sprintf("%03d", clampInt(roundInt(float64(d.NMSE)*128), 0, 255)))
	} else {
		row("Line QUALITY", na)
	}
	if st.samples > 0 {
		row("Rx LEVEL", fmt.Sprintf("%03d", clampInt(roundInt(-dBm0(st.rxPow, st.samples)), 0, 99)))
	} else {
		row("Rx LEVEL", na)
	}
	row("Highest Rx State", na)
	row("Highest TX State", na)
	row("EQM Sum", na)
	if d.Have&pump.HaveDIL != 0 {
		row("RBS Pattern", fmt.Sprintf("%02X", d.RobbedBits&0x3f))
		row("Rate Drop", na)
		pad := "None"
		if p := roundInt(float64(d.DigitalLoss)); p > 0 {
			pad = strconv.Itoa(p) + "dB"
		}
		row("Digital Pad", pad)
	} else {
		row("RBS Pattern", na)
		row("Rate Drop", na)
		row("Digital Pad", na)
	}
	row("Local Rtrn Count", fmt.Sprintf("%02d", d.RetrainsLocal))
	row("Remote Rtrn Count", fmt.Sprintf("%02d", d.RetrainsRemote))
	return out
}

// rockwellRate returns a rate as Rockwell's tables give it: thirds of
// 8000 bit/s rounded (50667), then " BPS".
//
//   - r: the rate in bit/s.
func rockwellRate(r int) string {
	thirds := math.RoundToEven(float64(r) * 3 / 8000)
	if r >= 25000 && r%1000 != 0 && math.Abs(thirds*8000/3-float64(r)) < 2 {
		r = int(math.RoundToEven(thirds * 8000 / 3))
	}
	return strconv.Itoa(r) + " BPS"
}

// highest returns the highest of two rates and a history of rates.
func highest(a, b int, h []int) int {
	m := max(a, b)
	for _, v := range h {
		m = max(m, v)
	}
	return m
}

// roundInt rounds to the nearest integer, a half to even (lrint).
func roundInt(f float64) int { return int(math.RoundToEven(f)) }

// clampInt returns v held within lo and hi.
func clampInt(v, lo, hi int) int { return max(lo, min(hi, v)) }

// rockwell returns the termination reason of AT&V1 for the cause.
//
//   - connected: the call came up.
func (c Cause) rockwell(connected bool) string {
	switch c {
	case CauseLocalHangup, CauseDteReset, CauseDtrOff, CauseSecurity:
		return "LOCAL REQUEST"
	case CauseAnyKey:
		return "KEY ABORT"
	case CauseRemoteCleardown:
		return "GSTN CLEARDOWN"
	case CauseLineDropped:
		return "LINK DISCONNECT"
	case CauseCarrierLost:
		return "CARRIER LOSS"
	case CauseTrainingFailed:
		if connected {
			return "RETRAIN FAILURE"
		}
		return "NO CONNECT"
	case CauseProtocolFailure:
		return "INCOMPATIBLE PROTOCOL"
	case CauseNoDialtone, CauseBusy, CauseNoAnswer, CauseNoCarrier, CauseSit:
		return "NO CONNECT"
	}
	return "NONE"
}

// v58Cleared returns V.58's callCleared (Table 9) for the cause.
func (c Cause) v58Cleared() int {
	switch c {
	case CauseLocalHangup, CauseSecurity:
		return 0x51
	case CauseAnyKey:
		return 0x50
	case CauseDteReset:
		return 0x52
	case CauseDtrOff:
		return 0x20
	case CauseRemoteCleardown:
		return 0x41
	case CauseLineDropped:
		return 0x2E
	case CauseCarrierLost:
		return 0x3C
	case CauseNoDialtone:
		return 0x2F
	case CauseBusy:
		return 0x33
	case CauseNoAnswer, CauseNoCarrier, CauseSit:
		return 0x2C
	case CauseTrainingFailed:
		return 0x3D
	case CauseProtocolFailure:
		return 0x5B
	}
	return 0
}

// The identity of the modem (ATI, +GMI, +GMM, +GMR, V.59's
// ModemIdentity).
const (
	Author  = "D-Modem Authors"
	Product = "D-Modem Go"
	Version = "phase 4"
)

// DiagEnv is what AT#UD and +TMO report that the AT terminal keeps, not
// the modem.
type DiagEnv struct {
	// Flow is &H: 0 none, 1 RTS/CTS, 2 XON/XOFF, 3 both.
	Flow int
	// EC is \N, and Comp is %C (bit 0 MNP 5, bit 1 V.42bis).
	EC, Comp int
	// DS and DS44 tell that +DS and +DS44 offer V.42bis and V.44.
	DS, DS44 bool
	// ES is +ES.
	ES [3]int
	// DP is the modulation of +MS, and Automode its automode.
	DP       pump.ID
	Automode bool
	// PCW is +PCW, and MohOff is +PMH (0: modem-on-hold is on).
	PCW, MohOff int
	// ICF is +ICF, and IPR is +IPR (0: found from the DTE).
	ICF [2]int
	IPR int
}

// UnimodemDiag returns the lines of AT#UD: the statistics of the last
// call (or of this one) as Microsoft's Unimodem Diagnostics Command
// Reference Specification (version 1.0) has them, a line
// "DIAG <2A4D3263 key=value>" for each key that the modem has, the keys
// and the values in hexadecimal. Tables 2 to 4 of that specification
// give the setup and the modes of the call; V.58's codes (its Tables 6
// to 9) the modulation, the error correction, the compression and why
// the call ended; the range of the manufacturers (80 on) V.44 and zstd.
// The figures that only some modulations have (V.8's CM and JM, the
// NMSE, the far echo, V.34's INFO bits) are left out for the others.
//
//   - env: what the AT terminal keeps.
func (m *Modem) UnimodemDiag(env DiagEnv) []string {
	st, tx1, rx1 := m.lastStats()
	var out []string
	put := func(key int, value string) {
		out = append(out, fmt.Sprintf("DIAG <2A4D3263 %X=%s>", key, value))
	}
	num := func(key int, v uint64, width int) {
		put(key, fmt.Sprintf("%0*X", width, min(v, math.MaxUint32)))
	}
	// a level as -dBm, 0 to most
	negDB := func(key int, db float64, most int) {
		num(key, uint64(clampInt(roundInt(-db), 0, most)), 2)
	}
	put(0, "10")
	// no call since the log was cleared: none at all, or ATZ ended the
	// one before
	if !st.call {
		put(1, "0")
		put(0x60, map[bool]string{true: "52", false: "1"}[st.cause == CauseDteReset])
		return out
	}
	// the setup of the call (Table 2): the remote's answer (or calling)
	// signal heard when it came up, else why it did not
	setup := 4
	switch {
	case st.connected && st.fax:
		setup = map[bool]int{true: 0x9, false: 0xA}[st.caller]
	case st.connected, st.cause == CauseTrainingFailed, st.cause == CauseProtocolFailure:
		setup = map[bool]int{true: 0x7, false: 0x8}[st.caller]
	case st.cause == CauseNoDialtone:
		setup = 0x1
	case st.cause == CauseBusy:
		setup = 0x3
	}
	num(1, uint64(setup), 0)
	if st.connected {
		// Table 3: data or fax; Table 4: asynchronous, or the
		// transparent or framed synchronous mode of V.80
		if st.fax {
			num(2, 1, 0)
		} else {
			num(2, 0, 0)
			num(3, uint64(m.SyncMode()), 0)
		}
	}
	// V.8's CM and JM: their octets in hexadecimal, quoted
	octets := func(key int, b []byte) {
		if len(b) > 0 {
			put(key, fmt.Sprintf("\"%X\"", b))
		}
	}
	octets(4, st.line.V8CM)
	octets(5, st.line.V8JM)
	if st.connected && !st.fax {
		m.diagData(&st, tx1, rx1, env, num, negDB)
	}
	// V.58's callCleared (Table 9), 2 while the call goes on
	cleared := 2
	if st.ended {
		cleared = st.cause.v58Cleared()
	}
	num(0x60, uint64(cleared), 0)
	return out
}

// diagData adds the keys of a data call that came up to UnimodemDiag.
//
//   - st: the statistics of the call.
//   - tx1, rx1: the rates now (at the end of an ended call).
//   - env: what the AT terminal keeps.
//   - num: adds a key with a number of at least width digits.
//   - negDB: adds a key with a level as -dBm, held within 0 and most.
func (m *Modem) diagData(st *callStats, tx1, rx1 int, env DiagEnv,
	num func(int, uint64, int), negDB func(int, float64, int)) {
	d := &st.line
	ls, lc := &st.linkStats, &st.linkCfg
	held := func(v uint32, most uint32) uint64 { return uint64(min(v, most)) }
	var rx, tx float64
	if st.samples > 0 {
		rx, tx = dBm0(st.rxPow, st.samples), dBm0(st.txPow, st.samples)
		negDB(0x10, rx, 0x2B)
		negDB(0x11, tx, 0x11)
		if d.Have&pump.HaveSNR != 0 {
			negDB(0x12, rx-float64(d.SNR), 0x5A)
		}
	}
	// the mean squared error, 100 (64) as large as the minimum distance
	// of the points
	if d.Have&pump.HaveNMSE != 0 {
		num(0x13, uint64(clampInt(roundInt(float64(d.NMSE)*100), 0, 0xFF)), 2)
	}
	// the loss of the echoes: what we send over what comes back
	if st.samples > 0 && d.Have&pump.HaveNearEcho != 0 {
		negDB(0x14, float64(d.NearEcho)-tx, 0x3F)
	}
	if st.samples > 0 && d.Have&pump.HaveFarEcho != 0 {
		negDB(0x15, float64(d.FarEcho)-tx, 0x3F)
	}
	if d.Have&pump.HaveFarDelay != 0 {
		num(0x16, uint64(clampInt(d.FarEchoDelay, 0, 0x3F)), 2)
	}
	if d.Have&pump.HaveRTD != 0 {
		num(0x17, uint64(clampInt(d.RTD, 0, 0xFFF)), 2)
	}
	if d.Have&pump.HaveInfo != 0 {
		num(0x18, uint64(d.InfoBits), 8)
	}
	line := d.Have&pump.HaveLine != 0
	if c := v58Modulation(st.dp, line && d.SymTx == 8000); c >= 0 {
		num(0x20, uint64(c), 0)
	}
	if c := v58Modulation(st.dp, !line || d.SymRx == 8000); c >= 0 {
		num(0x21, uint64(c), 0)
	}
	if line {
		for i, v := range []float32{d.SymTx, d.SymRx, d.CarrierTx, d.CarrierRx} {
			num(0x22+i, uint64(roundInt(float64(v))), 4)
		}
	}
	num(0x26, uint64(st.tx0), 4)
	num(0x27, uint64(st.rx0), 4)
	num(0x30, uint64(min(d.CarrierLosses, 0xFF)), 2)
	num(0x31, uint64(d.RenegsLocal+d.RenegsRemote), 2)
	// retrains asked for (by either modem), and granted: the pumps
	// carry out each one
	num(0x32, uint64(d.RetrainsLocal+d.RetrainsRemote), 2)
	num(0x33, uint64(d.RetrainsLocal+d.RetrainsRemote), 2)
	num(0x34, uint64(tx1), 4)
	num(0x35, uint64(rx1), 4)
	ec := st.ec()
	lapm := st.proto == link.LAPM.String()
	switch {
	case ec && m.ETCOn():
		// (82h: ETC with either, Table 7)
		num(0x40, 0x82, 0)
	case lapm:
		num(0x40, 1, 0)
	case ec:
		num(0x40, 2, 0)
	default:
		num(0x40, 0, 0)
	}
	// the frame size of the error correction: the information field
	// that we send
	if lapmInfo, mnpInfo := lc.InfoSizes(); lapm {
		num(0x41, uint64(lapmInfo), 0)
	} else if ec {
		num(0x41, uint64(mnpInfo), 0)
	}
	// T401 run out, the remote's asks to send again
	if ec {
		num(0x42, held(ls.Timeouts, 0xFF), 2)
		num(0x43, held(ls.Naks, 0xFF), 2)
	}
	comp := map[string]uint64{"V42bis": 0x1, "MNP5": 0x80, "MNP7": 0x80, "V44": 0x81, "ZSTD": 0x82}[st.comp]
	num(0x44, comp, 0)
	// V.42bis's dictionary (P1)
	if st.comp == "V42bis" {
		num(0x45, uint64(lc.DictSize), 0)
	}
	// &H: 0 none, 1 RTS/CTS (2: circuits 106/133), 2 XON/XOFF (1:
	// DC1/DC3), 3 both
	var flow uint64
	if env.Flow >= 0 && env.Flow < 4 {
		flow = [4]uint64{0, 2, 1, 2}[env.Flow]
	}
	num(0x50, flow, 0)
	num(0x51, flow, 0)
	num(0x52, uint64(ls.TxChars), 8)
	num(0x53, uint64(ls.RxChars), 8)
	// the characters lost each way (16-bit counters, held at their
	// most); a write of the DTE waits for room, so none are lost on
	// the way out
	num(0x54, 0, 4)
	num(0x55, held(ls.RxLost, 0xFFFF), 4)
	if ec {
		num(0x56, uint64(ls.TxFrames), 8)
		num(0x57, uint64(ls.RxFrames), 8)
		num(0x58, held(ls.TxAgain, 0xFFFF), 4)
		num(0x59, held(ls.RxErrors, 0xFFFF), 4)
	}
}
