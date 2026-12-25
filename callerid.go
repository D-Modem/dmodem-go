// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import "github.com/D-Modem/dmodem-go/cid"

// Caller ID (+VCID, #CID; V.253 9.2.3), a port of the caller ID part of
// core/modem.cpp.
//
// While the modem is idle and caller ID is on, the receiver of package
// cid listens to the samples of Process. The C++ modem listens on the
// samples of an idle line (idle_audio), and starts the line in the
// snooping hook state for a time after the first ring and after a line
// reversal. A Go line gives its samples to Process all the time, so the
// one receiver covers all of these cases. After each message, a new
// receiver starts.
//
// A line that knows the caller itself (SIP) gives it with CallerID.
// The AT terminal reports it after the first RING (CallerIDRing).

// EvCallerID tells that the receiver had a caller ID message while the
// modem was idle: Text is the report for the DTE, in the format of
// SetCallerID.
const EvCallerID EventKind = 12

// callerID is the state of caller ID.
type callerID struct {
	format int           // +VCID: 0 off, 1 the fields, 2 the message in hex
	packet bool          // the report is a packet of the voice mode
	rx     *cid.Receiver // the receiver while the modem is idle
	line   []byte        // the line's message for the next RING
	last   []byte        // the last message (+VRID)
}

// SetCallerID sets caller ID.
//
//   - format: +VCID: 0 off, 1 the fields, 2 the message in hex.
//   - packet: the report is a packet of the voice mode (<DLE>X to
//     <DLE>.).
func (m *Modem) SetCallerID(format int, packet bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cid.format != format || m.cid.packet != packet {
		m.cid.rx = nil
	}
	m.cid.format, m.cid.packet = format, packet
}

// cidIdle runs the receiver on the samples of the idle line. The lock
// is held.
//
//   - in: the samples of the line.
func (m *Modem) cidIdle(in []int16) {
	if m.cid.format == 0 || m.state != Idle || m.wideband() {
		m.cid.rx = nil
		return
	}
	if m.cid.rx == nil {
		m.cid.rx = cid.NewReceiver(8000, m.cid.format, m.cid.packet)
	}
	if text, ok := m.cid.rx.Process(in); ok {
		m.cid.last = m.cid.rx.Message()
		m.cid.rx = nil
		m.logf("caller ID: % X\n", m.cid.last)
		m.event(Event{Kind: EvCallerID, Text: text})
	}
}

// CallerID gives the caller of the call that rings now, from a line
// that knows it (SIP). The report comes after the first RING.
//
//   - date: MMDDHHMM, or "" when not known.
//   - number, name: nil when withheld, "" when not known.
func (m *Modem) CallerID(date string, number, name *string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cid.line = cid.FromLine(date, number, name)
	show := func(v *string) string {
		if v == nil {
			return "(withheld)"
		}
		return *v
	}
	m.logf("caller ID: %s, %s\n", show(number), show(name))
}

// CallerIDRing returns the report of the line's caller (CallerID) at a
// RING, once, or "" (no caller, or caller ID off). It keeps the
// message for CallerIDLast in all cases.
func (m *Modem) CallerIDRing() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg := m.cid.line
	if msg == nil {
		return ""
	}
	m.cid.line, m.cid.last = nil, msg
	if m.cid.format == 0 {
		return ""
	}
	return cid.Report(m.cid.format, m.cid.packet, msg)
}

// CallerIDEnd forgets the line's caller: the rings are over.
func (m *Modem) CallerIDEnd() {
	m.mu.Lock()
	m.cid.line = nil
	m.mu.Unlock()
}

// CallerIDLast returns the report of the last caller ID message again
// (+VRID, V.253 9.1.3), in any mode and with caller ID off too, or ""
// when no caller ID came.
//
//   - hex: the message in hex (MESG), else its fields.
func (m *Modem) CallerIDLast(hex bool) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cid.last == nil {
		return ""
	}
	format := 1
	if hex {
		format = 2
	}
	return cid.Report(format, m.cid.packet, m.cid.last)
}
