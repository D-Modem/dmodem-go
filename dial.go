// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import "github.com/D-Modem/dmodem-go/pump"

// Call progress (pump.CallProg) before the pump of a data call, as
// dial_start and change_dp of core/modem.cpp run it.

// EvDialed tells that call progress dialled to a ';': the line is held
// and the DTE is in command mode (OK). DialMore dials more, AnswerHeld
// answers on the line.
const EvDialed EventKind = 8

// EvDial asks the host to make the call when the network dials (not
// DialSettings.Analog), for example a PBX that sends the call to a SIP
// trunk. Text is the dial string up to a ';'; after a ';', DialMore
// sends EvDial again with the new digits. Call progress then waits for
// the answer on the line, so the host starts to give samples to Process
// when its call is up. If the network cannot make the call, the host
// calls DialFailed.
const EvDial EventKind = 16

// DialSettings are the settings of call progress that the host sets
// (Registers.Dial).
type DialSettings struct {
	// Number is the dial string of the next Dial.
	Number string
	// Analog tells that the modem dials the number itself (an analogue
	// line). Else the network dials it, up to a ';'.
	Analog bool
	// XCode is ATX (0 to 4): 2 and 4 wait for a dial tone on an
	// analogue line, 3 and 4 report a busy tone.
	XCode int
	// DialToneWait is S6, DTMFMs is S11 and PauseS is S8.
	DialToneWait, DTMFMs, PauseS int
	// CallingTone sends the V.25 calling tone while the modem waits for
	// the answer.
	CallingTone bool
}

// listenPumps are the pumps whose callers listen for the answer
// themselves: call progress hands over at the end of the dialling.
var listenPumps = map[pump.ID]bool{
	pump.V18: true, pump.Baudot: true, pump.EDT: true, pump.DTMFText: true, pump.V21Text: true,
	pump.V23Text: true, pump.B103Text: true, pump.ContactID: true, pump.SMS: true,
	pump.K56: true, pump.PEP: true, pump.V29FP: true,
}

// fourWire are the pumps of the 4-wire leased line: no call progress
// (leased_direct).
var fourWire = map[pump.ID]bool{
	pump.V29: true, pump.V33: true, pump.V27ter: true, pump.V26: true, pump.Bell201: true, pump.Bell208: true,
	// (V.wb: on a leased line its pump at once, as the C++ modem has it)
	pump.VWB: true,
}

// dialPump starts call progress for the pump id. The lock is held.
//
//   - id: the pump that takes the call after the answer tone.
func (m *Modem) dialPump(id pump.ID) {
	d := m.S.Dial
	m.number = d.Number
	m.held = false
	m.dial = pump.DialSettings{
		Number: func() string { return m.number }, Analog: d.Analog, XCode: d.XCode,
		DialToneWait: d.DialToneWait, DTMFMs: d.DTMFMs, PauseS: d.PauseS, CallingTone: d.CallingTone,
		Listen: listenPumps[id], Next: id,
	}
	m.nat.countryDial(&m.dial)
	m.newPump(pump.CallProg)
	if !d.Analog {
		m.event(Event{Kind: EvDial, Text: networkDigits(d.Number)})
	}
}

// networkDigits returns the digits of a dial string that the network
// dials: up to the first ';', without the dial modifiers (T, P, W, the
// pauses and the separators). It keeps 0 to 9, *, #, A to D and +.
func networkDigits(s string) string {
	b := make([]byte, 0, len(s))
	for i := range len(s) {
		c := s[i]
		switch {
		case c == ';':
			return string(b)
		case c >= '0' && c <= '9', c == '*', c == '#', c == '+', c >= 'A' && c <= 'D', c >= 'a' && c <= 'd':
			b = append(b, c)
		}
	}
	return string(b)
}

// DialFailed ends a call that the network could not make, with the
// result of a call progress status: pump.Busy gives BUSY, pump.NoAnswer
// NO ANSWER, pump.NoDialtone NO DIALTONE, and the others NO CARRIER. It
// returns false when call progress does not run.
//
//   - st: why the call failed.
func (m *Modem) DialFailed(st pump.Status) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pump == nil || m.cur != pump.CallProg {
		return false
	}
	switch st {
	case pump.Busy, pump.NoAnswer, pump.NoDialtone:
	default:
		st = pump.SIT // (NO CARRIER)
	}
	return m.dialEnd(st)
}

// dialEnd takes a status of call progress that ends it or holds the
// line. It tells that it took the status. The lock is held.
func (m *Modem) dialEnd(st pump.Status) bool {
	why := map[pump.Status]string{
		pump.Busy: "BUSY", pump.NoAnswer: "NO ANSWER", pump.NoDialtone: "NO DIALTONE",
		// (a special information tone: the announcement tells why)
		pump.SIT: "NO CARRIER",
	}
	if st == pump.Dialed {
		m.held = true
		m.event(Event{Kind: EvDialed})
		return true
	}
	if r, ok := why[st]; ok {
		m.setCause(map[pump.Status]Cause{pump.Busy: CauseBusy, pump.NoAnswer: CauseNoAnswer,
			pump.NoDialtone: CauseNoDialtone, pump.SIT: CauseSit}[st])
		m.endCall(r)
		return true
	}
	return false
}

// DialMore adds to the dial string of a call that call progress holds
// after a ';' (ATD again). It returns false when no call is held.
//
//   - s: the digits to add.
func (m *Modem) DialMore(s string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.held || m.cur != pump.CallProg {
		return false
	}
	m.held = false
	m.number += s
	if !m.S.Dial.Analog {
		m.event(Event{Kind: EvDial, Text: networkDigits(s)})
	}
	return true
}

// AnswerHeld answers on a call that call progress holds after a ';'
// (ATA): the answering handshake of the modulation. It returns false
// when no call is held.
func (m *Modem) AnswerHeld() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.held || m.cur != pump.CallProg {
		return false
	}
	m.held = false
	m.caller = false
	m.link.Stop()
	if err := m.link.Init(&m.owner, false, m.lcfg); err != nil {
		m.logf("dmodem: %v", err)
		m.endCall("NO CARRIER")
		return true
	}
	m.newPump(m.dial.Next)
	return true
}

// clearChannel tells that a data call is on a clear 64 kbit/s channel:
// +MS=CLEAR, or the line says so (Config.ClearLine). The lock is held.
func (m *Modem) clearChannel() bool {
	return m.fclass == 0 && (m.cfg.Modulation == pump.Clear || m.cfg.ClearLine)
}
