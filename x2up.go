// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import "github.com/D-Modem/dmodem-go/link"

// This file has the side of the modem of the remote feature upgrade of
// the USRobotics Courier (+X2UP, link.UsrMode): the report to the DTE,
// and the ask of the program during a call.

// EvX2UP tells the end of the remote feature upgrade: Text is the line
// to the DTE, +X2UP: <result>,"<serial>"[,<before>,<after>].
const EvX2UP EventKind = 10

// UsrFeature takes the end of the remote feature upgrade
// (link.UsrOwner). The lock is held.
func (o *linkOwner) UsrFeature(r link.UsrReport) {
	line := r.Line()
	o.m.logf("%s", line)
	o.m.event(Event{Kind: EvX2UP, Text: line})
}

// UsrFeatureNow begins the remote feature upgrade now, in a call with
// LAPM up (as dmodem_x2up of the C++ modem). The end comes as EvX2UP.
// It tells whether the exchange began: not with a bad argument, without
// LAPM, or while an exchange goes on.
//
//   - mode: 1 reads the serial number and the records, 2 also switches
//     the features.
//   - enable, disable: the features to enable and to disable, sums of
//     Terbo 4, V.FC 8 and x2 16; not one in both.
func (m *Modem) UsrFeatureNow(mode, enable, disable int) bool {
	const sw = link.UsrSwitched
	if mode < 1 || mode > 2 || enable < 0 || enable > sw || disable < 0 || disable > sw || enable&^sw != 0 || disable&^sw != 0 || enable&disable != 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.link.UsrStart(link.UsrMode(mode), byte(enable), byte(disable))
}
