// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"math"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// This file has the side of MNP 10 that the modem has: the pumps that
// each modulation of the ladder runs on, the line that MNP 10 reads,
// the cellular transmit level, and the change of the pumps for a rate
// shift. It is a port of the MNP 10 part of core/modem.cpp of the C++
// modem.

// shiftPhase is the step of the change of the pumps for a rate shift.
type shiftPhase int

// The steps of a shift: none; a retrain or a rate renegotiation in the
// pump that runs; the silence before a new pump; the training of the
// new pump.
const (
	shiftNone shiftPhase = iota
	shiftInPump
	shiftQuiet
	shiftTraining
)

// The times of a shift in ms: the training of a new pump (a retrain the
// same), and the later start of the caller (the pump of the answerer
// listens first).
const (
	shiftTrainMs  = 25000
	shiftCallerMs = 600
)

// m10Level0 is the mean square of a sine of 0 dBm0 for the receive
// level of MNP 10 (an RMS of 16024, as the C++ modem has it).
const m10Level0 = 16024.0 * 16024.0

// m10Pumps are the modulations of MNP 10 and the pumps that run them.
// leased marks those of the 4-wire leased line alone.
var m10Pumps = []struct {
	mod    link.Mod
	id     pump.ID
	leased bool
}{
	{link.ModV92, pump.V92, false}, {link.ModV90, pump.V90, false},
	{link.ModK56, pump.K56, false}, {link.ModX2, pump.X2, false},
	{link.ModV34, pump.V34, false}, {link.ModVFC, pump.VFC, false},
	{link.ModV32T, pump.V32Terbo, false},
	{link.ModV32B, pump.V32bis, false}, {link.ModV26T, pump.V26ter, false},
	{link.ModV22B, pump.V22bis, false}, {link.ModV22, pump.V22, false},
	{link.ModB212, pump.Bell212A, false}, {link.ModV23, pump.V23, false},
	{link.ModV21, pump.V21, false}, {link.ModB103, pump.Bell103, false},
	{link.ModV33, pump.V33, true}, {link.ModV29, pump.V29, true},
	{link.ModV27T, pump.V27ter, true}, {link.ModV26, pump.V26, true},
	{link.ModB208, pump.Bell208, true}, {link.ModB201, pump.Bell201, true},
	{link.ModB202, pump.Bell202, true},
}

// pcmPump tells whether the pump id picks its own rates (PCM).
func pcmPump(id pump.ID) bool {
	return id == pump.V90 || id == pump.V92 || id == pump.K56 || id == pump.X2
}

// v8Pump tells whether the pump id starts with V.8 (the answerer of a
// shift then sends ANSam again).
func v8Pump(id pump.ID) bool { return id == pump.V34 || id == pump.V90 || id == pump.V92 }

// mnp10State is the state of the modem for MNP 10.
type mnp10State struct {
	phase shiftPhase
	// end is the clock at which the step ends; drop that at which the
	// old pump goes (after its last bits).
	end, drop int64
	mark      int     // Runtime.RateSets at the start of a retrain
	id        pump.ID // the new pump of a start-up
	rxPow     float64 // the receive power, smoothed over 0.1 s
	txGain    float64 // the cellular transmit level (0: none)
}

// m10Reset clears the state of MNP 10 for a new call. The lock is held.
func (m *Modem) m10Reset() {
	m.m10 = mnp10State{}
}

// dpNow returns the modulation that runs: that which the pump came up
// in when it runs more than one (the V.90 of the V.92 pump). The lock
// is held.
func (m *Modem) dpNow() pump.ID {
	if r, ok := m.pump.(pump.StatsReporter); ok {
		if id := r.Stats().ID; id != 0 {
			return id
		}
	}
	return m.cur
}

// mnp10Mods returns the modulations whose pumps can run on this line:
// the PCM ones only while that PCM pump runs (the server side of a PCM
// call is on a digital line, which the others cannot change to); those
// of a 4-wire leased line only on one. HST is not one: its start-up is
// that of V.22bis. The lock is held.
func (m *Modem) mnp10Mods() uint32 {
	cur := m.dpNow()
	var set uint32
	for _, p := range m10Pumps {
		if p.leased && !fourWire[m.cur] || pcmPump(p.id) && p.id != cur {
			continue
		}
		set |= p.mod.Bit()
	}
	return set
}

// mnp10Mod returns the modulation that runs, as MNP 10 names it (V.32
// is a rung of V.32bis). The lock is held.
func (m *Modem) mnp10Mod() link.Mod {
	cur := m.dpNow()
	if cur == pump.V32 {
		cur = pump.V32bis
	}
	for _, p := range m10Pumps {
		if p.id == cur {
			return p.mod
		}
	}
	return link.ModNone
}

// mnp10Line returns the receive level in dBm0 and the eye quality: the
// mean squared error that the SNR of the pump gives, in 1024ths of the
// signal (-1 with no SNR). The lock is held.
func (m *Modem) mnp10Line() (dbm, eqm int) {
	dbm, eqm = -99, -1
	if m.m10.rxPow > 0 {
		dbm = int(math.Round(10 * math.Log10(m.m10.rxPow/m10Level0)))
	}
	if r, ok := m.pump.(pump.StatsReporter); ok {
		if s := r.Stats(); s.Have&pump.HaveSNR != 0 {
			eqm = int(min(255, math.Round(1024*math.Pow(10, -float64(s.SNR)/10))))
		}
	}
	return dbm, eqm
}

// mnp10TxLevel sets the cellular transmit level. The lock is held.
//
//   - db: the level below the nominal.
func (m *Modem) mnp10TxLevel(db int) {
	m.m10.txGain = math.Pow(10, -float64(db)/20)
	m.logf("MNP 10: transmit level %d dB down", db)
}

// mnp10Shift starts the change of the pumps for a rate shift. The rate
// becomes the cap of the pumps. In the pump (V.32bis, V.34) it is a
// retrain or a rate renegotiation, which only the side that asked
// starts: the pump of the other follows the remote. Else the pump goes,
// and after the silence the new one starts in the roles of the call
// (m10Tick). It returns false when the modulation has no pump here. The
// lock is held.
//
//   - s: the shift.
func (m *Modem) mnp10Shift(s link.Shift) bool {
	var id pump.ID
	for _, p := range m10Pumps {
		if p.mod == s.Mod {
			id = p.id
		}
	}
	if id == 0 || m.mnp10Mods()&s.Mod.Bit() == 0 || m.state != Online ||
		m.pump == nil && s.Kind != link.ShiftRestart {
		m.logf("MNP 10: no pump for the shift")
		return false
	}
	// V.34 and PCM pick their own rate going up: no cap, as their
	// renegotiations cannot go past the rate of their start-up.
	auto := s.Mod == link.ModV34 || pcmPump(id)
	m.rt.RateCap = s.Rate
	if s.Rate >= 56000 || auto && s.Up {
		m.rt.RateCap = 0
	}
	if s.Kind != link.ShiftRestart {
		m.m10.phase = shiftInPump
		m.m10.mark = m.rt.RateSets
		m.m10.end = m.clock + shiftTrainMs*8
		name, lead := "retrain", ""
		if s.Kind == link.ShiftReneg {
			name = "rate renegotiation"
		}
		if s.Lead {
			m.rt.LinkReq = 1
			if s.Kind == link.ShiftReneg {
				m.rt.LinkReq = 2
			}
		} else {
			lead = " (the remote's)"
		}
		m.logf("MNP 10: %s to %d bit/s%s", name, s.Rate, lead)
		return true
	}
	// The silence: S10/8 + 3 s, then 250 ms with the transmitter on
	// (the caller 600 ms more). First the last bits of the pump on the
	// line: 100 ms and the time of 20 bits.
	ms := (m.S.CarrierLoss/8+3)*1000 + 250
	if m.caller {
		ms += shiftCallerMs
	}
	tx := 0
	if m.pump != nil {
		tx, _ = m.pump.Rates()
	}
	drain := 100 + 20000/max(tx, 300)
	m.m10.id = id
	m.m10.phase = shiftQuiet
	m.m10.drop = m.clock + int64(drain)*8
	m.m10.end = m.m10.drop + int64(ms)*8
	m.logf("MNP 10: the pump goes, %v in %d ms", id, ms)
	return true
}

// m10Pump starts the new pump of a start-up: that of the answerer with
// the answer tone sent (the next step of its handshake; the pumps of
// V.8 send ANSam again), that of the caller as at the start of a call.
// The lock is held.
func (m *Modem) m10Pump() {
	id := m.m10.id
	ans := !m.caller && !v8Pump(id)
	m.rt.AnsSent, m.rt.AfterV8 = ans, ans
	m.newPump(id)
	if m.pump == nil {
		m.m10End(false)
		return
	}
	m.logf("MNP 10: %v starts, %s", id, map[bool]string{true: "caller", false: "answerer"}[m.caller])
	m.m10.phase = shiftTraining
	m.m10.end = m.clock + shiftTrainMs*8
}

// m10Tick runs the timers of a shift with each block of samples: the
// end of the silence, the limit of the pump (25 s). A retrain is over
// once the pump set both its rates again. The lock is held.
func (m *Modem) m10Tick() {
	if m.m10.phase == shiftNone {
		return
	}
	due := m.clock >= m.m10.end
	switch m.m10.phase {
	case shiftInPump:
		switch {
		case m.rt.RateSets-m.m10.mark >= 2:
			m.m10End(true)
		case due:
			m.m10End(m.rt.RateSets != m.m10.mark)
		}
	case shiftQuiet:
		if m.pump != nil && m.clock >= m.m10.drop {
			m.pump.Hangup()
			m.pump = nil
		}
		if due {
			m.m10Pump()
		}
	case shiftTraining:
		if due {
			m.logf("MNP 10: no connection in %d s", shiftTrainMs/1000)
			m.m10End(false)
		}
	}
}

// m10End ends the shift and tells the link. The pump of a failed
// start-up goes (the link may shift again, to another). With no pump
// left and no shift, the call ends. The lock is held.
//
//   - ok: the pump connected.
func (m *Modem) m10End(ok bool) {
	was := m.m10.phase
	if was == shiftNone {
		return
	}
	m.m10.phase = shiftNone
	tx, rx := 0, 0
	if m.pump != nil {
		tx, rx = m.pump.Rates()
	}
	m.logf("MNP 10: shift %s, %d/%d bit/s", map[bool]string{true: "done", false: "failed"}[ok], tx, rx)
	if !ok && was != shiftInPump && m.pump != nil {
		m.pump.Hangup()
		m.pump = nil
	}
	m.link.MNP10ShiftDone(ok)
	if m.pump == nil && m.m10.phase == shiftNone && m.state != Idle {
		m.logf("MNP 10: no pump after the shift")
		m.endCall("NO CARRIER")
	}
}

// m10Samples measures the receive level for MNP 10, smoothed over about
// 0.1 s, and applies the cellular transmit level. The lock is held.
//
//   - in: the received samples.
//   - out: the samples to send.
func (m *Modem) m10Samples(in, out []int16) {
	if len(in) == 0 || !m.link.MNP10() {
		return
	}
	var sq float64
	for _, v := range in {
		sq += float64(v) * float64(v)
	}
	a := min(1, float64(len(in))/800)
	m.m10.rxPow += a * (sq/float64(len(in)) - m.m10.rxPow)
	if g := m.m10.txGain; g > 0 && g != 1 {
		for i, v := range out {
			out[i] = int16(max(-32768, min(32767, math.Round(float64(v)*g))))
		}
	}
}

// m10Start returns the pump of a caller with *H1 or *H2: MNP 10 starts
// the call low, at V.22 or at V.32bis 4800 bit/s, and climbs from
// there. Else it returns id. The lock is held.
//
//   - id: the pump of the call.
//   - mnp10: the link offers MNP 10.
func (m *Modem) m10Start(id pump.ID, mnp10 bool) pump.ID {
	h := m.S.MNP10Start
	if !m.caller || h == 0 || !mnp10 {
		return id
	}
	if h == 1 {
		m.logf("MNP 10: the call starts at V.22 (*H1)")
		return pump.V22
	}
	m.rt.RateCap = 4800
	m.logf("MNP 10: the call starts at V.32bis 4800 (*H2)")
	return pump.V32bis
}

// MNP10Mods is link.MNP10Owner.MNP10Mods.
func (o *linkOwner) MNP10Mods() uint32 { return o.m.mnp10Mods() }

// MNP10Mod is link.MNP10Owner.MNP10Mod.
func (o *linkOwner) MNP10Mod() link.Mod { return o.m.mnp10Mod() }

// MNP10Line is link.MNP10Owner.MNP10Line.
func (o *linkOwner) MNP10Line() (dbm, eqm int) { return o.m.mnp10Line() }

// MNP10Shift is link.MNP10Owner.MNP10Shift.
func (o *linkOwner) MNP10Shift(s link.Shift) bool { return o.m.mnp10Shift(s) }

// MNP10TxLevel is link.MNP10Owner.MNP10TxLevel.
func (o *linkOwner) MNP10TxLevel(db int) { o.m.mnp10TxLevel(db) }
