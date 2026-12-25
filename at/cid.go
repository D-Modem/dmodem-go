// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
)

// Caller ID: #CID and +VCID (V.253 9.2.3) set it, +VRID (V.253 9.1.3)
// gives the last message again. A port of at_CID and at_VRID of
// core/at.cpp. The modem has the receiver (dmodem.Modem.SetCallerID).

// cidCommand runs #CID or +VCID: =? lists the values, ? gives the
// setting, =n sets it (0 off, 1 the fields, 2 the message in hex). It
// returns the result code ("" to go on) and the rest of the line. The
// lock is held.
//
//   - s: the command after its name.
//   - hash: #CID (Rockwell's): =? gives a list, not a range.
func (t *Terminal) cidCommand(s string, hash bool) (string, string) {
	switch {
	case strings.HasPrefix(s, "=?"):
		// +VCID: a range in parentheses (6.3.3.4.2/V.253)
		t.send([]byte(map[bool]string{true: "\r\n0,1,2\r\n", false: "\r\n(0-2)\r\n"}[hash]))
		return "", s[2:]
	case strings.HasPrefix(s, "?"):
		t.send([]byte("\r\n" + string(rune('0'+t.cid)) + "\r\n"))
		return "", s[1:]
	case len(s) >= 2 && s[0] == '=' && s[1] >= '0' && s[1] <= '2':
		t.cid = int(s[1] - '0')
		return "", s[2:]
	}
	return ResError, ""
}

// vridCommand runs +VRID[=<rmode>], in any mode: the last caller ID
// message again, 0 its fields, 1 the message in hex. Nothing comes when
// no caller ID came. =? gives (0,1). It returns the result code. The
// lock is held.
//
//   - s: the command after its name.
func (t *Terminal) vridCommand(s string) string {
	if s == "=?" {
		t.send([]byte("\r\n(0,1)\r\n"))
		return ResOK
	}
	if s != "" && s != "=0" && s != "=1" {
		return ResError
	}
	var text string
	t.unlocked(func() { text = t.M.CallerIDLast(s == "=1") })
	t.send([]byte(text))
	return ResOK
}

// cidSync gives the setting of caller ID to the modem when it changed.
// Do not hold the lock.
func (t *Terminal) cidSync() {
	t.mu.Lock()
	format, packet := t.cid, t.fclass == 8
	same := format == t.cidSent && packet == t.cidPacket
	t.cidSent, t.cidPacket = format, packet
	t.mu.Unlock()
	if !same {
		t.M.SetCallerID(format, packet)
	}
}

// cidRing gives the report of the line's caller after a RING. Do not
// hold the lock.
func (t *Terminal) cidRing() {
	if text := t.M.CallerIDRing(); text != "" {
		t.mu.Lock()
		t.send([]byte(text))
		t.mu.Unlock()
	}
}
