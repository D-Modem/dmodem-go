// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"github.com/D-Modem/dmodem-go/country"
	"github.com/D-Modem/dmodem-go/pump"
	"github.com/D-Modem/dmodem-go/q850"
)

// The country of the modem and the national rules that it applies by
// itself (country.Rules): the repeated call attempts to one number,
// the time on hook before a new call, and the cause of the end of the
// last call (+CEER). They are as dial_rules and the end of a call in
// core/modem.cpp. The times are those of the line: Process counts them.

// The results of a dial that the national rules stop (Event.Text of
// EvDisconnect).
const (
	ResDelayed     = "DELAYED"
	ResBlacklisted = "BLACKLISTED"
)

// nationalState is what the modem keeps for the national rules.
type nationalState struct {
	c        country.Country
	attempts country.CallAttempts
	number   string // the number of the call now, "" when it is not counted
	// onhookMs is the time of the end of the last call, and afterIn
	// tells that we answered it.
	onhookMs int64
	afterIn  bool
	// dialWait is the clock at which a dial that waits for the time on
	// hook starts (0: none).
	dialWait int64
	// lastCause is the Q.850 cause of the end of the last call, and
	// lineCause the one that the host gave for it (0: none).
	lastCause, lineCause int
}

// nowMs returns the time of the line in ms.
func (m *Modem) nowMs() int64 { return m.clock / 8 }

// SetCountry sets the country of the modem: its call progress and its
// national rules.
//
//   - c: the country (country.ByCode, country.ByName).
func (m *Modem) SetCountry(c country.Country) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nat.c = c
}

// Country returns the country of the modem.
func (m *Modem) Country() country.Country {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nat.c
}

// SetLineCause gives the Q.850 cause of the end of the call that the
// host has from the network (a SIP response or Reason header:
// q850.FromSIP, q850.FromReason). +CEER shows it instead of the cause
// of the modem.
//
//   - c: the cause value, 0 for none.
func (m *Modem) SetLineCause(c int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nat.lineCause = c
}

// LastCause returns the Q.850 cause of the end of the last call (+CEER)
// and its text.
func (m *Modem) LastCause() (int, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nat.lastCause, q850.Text(m.nat.lastCause)
}

// Attempts returns the numbers that a new call cannot dial now: those
// that wait for the country's time (country.Delayed, AT*D), or those
// with too many attempts (country.Blacklisted, AT*B and AT%B).
//
//   - v: the verdict.
func (m *Modem) Attempts(v country.Verdict) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nat.attempts.Listed(v, m.nowMs(), m.nat.c.Rules)
}

// q850 returns the Q.850 cause value of a cause of the modem.
func (c Cause) q850() int {
	switch c {
	case CauseBusy:
		return q850.UserBusy
	case CauseNoAnswer:
		return q850.NoAnswer
	case CauseNoDialtone:
		return q850.NetworkOutOfOrder
	case CauseTrainingFailed, CauseProtocolFailure:
		return q850.IncompatibleDest
	case CauseCarrierLost, CauseNoCarrier, CauseSit:
		// (a special information tone has no cause of its own: the
		// announcement after it tells why)
		return q850.NormalUnspecified
	case CauseNone:
		return q850.None
	}
	return q850.NormalClearing
}

// dialRules applies the national rules to a dial. It returns false
// when the call does not start now: the number waits for the country's
// time or has too many attempts (an EvDisconnect with ResDelayed or
// ResBlacklisted; "ERROR" with ATX0 to ATX3), or the line has been on
// hook for too short a time (the dial starts later). The lock is held.
func (m *Modem) dialRules() bool {
	n := &m.nat
	n.number = ""
	if m.S.Leased {
		return true
	}
	r, now := n.c.Rules, m.nowMs()
	num := country.NumberOf(m.S.Dial.Number)
	if v := n.attempts.Check(num, now, r); v != country.Ok {
		why := map[country.Verdict]string{country.Delayed: ResDelayed, country.Blacklisted: ResBlacklisted}[v]
		if m.S.Dial.XCode < 4 {
			why = "ERROR"
		}
		m.event(Event{Kind: EvDisconnect, Text: why})
		return false
	}
	n.number = num
	least := r.OnhookMinMs
	if n.afterIn {
		least = r.OnhookAfterInMs
	}
	if n.onhookMs != 0 && least != 0 && now-n.onhookMs < int64(least) {
		// (the dial is a call that comes up for the DTE: a character
		// stops it)
		n.dialWait = m.clock + (int64(least)-(now-n.onhookMs))*8
		m.state = Connecting
		return false
	}
	return true
}

// dialWaitTick starts a dial that waited for the time on hook, when the
// time has come. It tells that it started it. The lock is held.
func (m *Modem) dialWaitTick() bool {
	if m.nat.dialWait == 0 || m.clock < m.nat.dialWait {
		return false
	}
	m.nat.dialWait = 0
	m.startLocked(true)
	return true
}

// nationalEnd notes the end of a call for the national rules: the time
// on hook from now, the call to the number successful or not (a call
// that the DTE stopped is not counted), and the cause for +CEER. The
// lock is held.
func (m *Modem) nationalEnd() {
	n, st := &m.nat, &m.stats
	n.onhookMs, n.afterIn = m.nowMs(), !st.caller
	switch {
	case n.lineCause != 0:
		n.lastCause = n.lineCause
	case st.connected && st.cause == CauseNoCarrier:
		n.lastCause = q850.NormalUnspecified
	default:
		n.lastCause = st.cause.q850()
	}
	n.lineCause = 0
	if st.caller && n.number != "" {
		switch {
		case st.connected:
			n.attempts.Succeeded(n.number)
		case st.cause != CauseLocalHangup && st.cause != CauseAnyKey && st.cause != CauseDteReset &&
			st.cause != CauseDtrOff:
			n.attempts.Failed(n.number, n.onhookMs, n.c.Rules)
		}
	}
	n.number = ""
}

// countryDial puts the country's parameters of call progress into its
// settings.
//
//   - d: the settings.
func (c *nationalState) countryDial(d *pump.DialSettings) {
	p := c.c.P
	if p == nil {
		return
	}
	d.CallingTone = d.CallingTone || p.CallingTone > 0
	d.BusyBounds = [4]int{p.BusyOnMin * 10, p.BusyOnMax * 10, p.BusyOffMin * 10, p.BusyOffMax * 10}
	d.BusyCycles = p.BusyCycles
	d.BusyTones = nil
	if t := c.c.Tones; t != nil {
		for _, b := range []country.Tone{t.Busy, t.Congestion} {
			if len(b.Cadence) > 0 {
				d.BusyTones = append(d.BusyTones, b.Cadence)
			}
		}
	}
}
