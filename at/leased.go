// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import dmodem "github.com/D-Modem/dmodem-go"

// leasedAgain is the time from the end of a call on a leased line to
// its start again, in units of 1/8000 s (2 s).
const leasedAgain = 2 * 8000

// The role of the call on a leased line (leasedState.role).
const (
	leasedNone = iota
	leasedDial
	leasedAnswer
)

// leasedState is the permanent connection of AT&L1: a call that the
// line ended starts again by itself, in the same role. With S0 set, the
// idle modem answers with no ring.
type leasedState struct {
	role  int   // the role of the last call (leasedNone ...)
	at    int64 // when the call starts again (0: not due)
	ended bool  // a call ended: Tick looks at its cause
	// auto lets S0 answer by itself. A local hang-up clears it, and the
	// next command line sets it again, so that a command can stop the
	// calls.
	auto bool
}

// leasedCall notes the start of a call on a leased line. The lock is
// held.
//
//   - caller: the call dials.
func (t *Terminal) leasedCall(caller bool) {
	if t.sreg[sLeased] == 0 {
		return
	}
	t.leased.role = leasedAnswer
	if caller {
		t.leased.role = leasedDial
	}
}

// leasedStop stops the calls that start by themselves until the next
// command line (ATH, ATZ). The lock is held.
func (t *Terminal) leasedStop() { t.leased = leasedState{} }

// leasedTick starts the call of a leased line again when it is due, or
// answers with S0. It returns 1 to dial, -1 to answer, else 0. The lock
// is held; the caller starts the call without it.
//
//   - now: the clock of the modem.
//   - idle: the modem is idle.
//   - cause: why the last call ended, when a call ended since the last
//     tick.
func (t *Terminal) leasedTick(now int64, idle bool, cause dmodem.Cause) int {
	l := &t.leased
	if t.sreg[sLeased] == 0 {
		l.role, l.at, l.ended = leasedNone, 0, false
		return 0
	}
	if l.ended {
		l.ended = false
		// (not after ATH, ATZ or a key of the DTE)
		switch cause {
		case dmodem.CauseLocalHangup, dmodem.CauseAnyKey, dmodem.CauseDteReset, dmodem.CauseDtrOff:
		default:
			if l.role != leasedNone {
				l.at = now + leasedAgain
			}
		}
	}
	if !idle || t.online || t.held || t.fclass != 0 {
		return 0
	}
	switch {
	case l.at != 0:
		if now < l.at {
			return 0
		}
		l.at = 0
		if l.role == leasedDial {
			t.M.Logf("leased line: the call again (dialling)")
			return 1
		}
		t.M.Logf("leased line: the call again (answering)")
		return -1
	case l.role == leasedNone && t.sreg[0] > 0 && l.auto:
		t.M.Logf("leased line: answering (S0)")
		return -1
	}
	return 0
}
