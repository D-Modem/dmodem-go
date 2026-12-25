// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

// This file has +FIT=<time>,<action> (T.31 8.5.4, Tables 8 and 9), as
// fit_tick of the C++ modem: in the command state of a fax call, <time>
// seconds without a character from the DTE hang up. With <action> 0,
// +FCLASS=0 follows. The time starts again at each final result code of
// the fax engine.

// fitState is the timer of +FIT.
type fitState struct {
	from  int64 // the modem's clock at the start of the time, 0 for none
	again bool  // the time starts again at the next Tick
}

// fitRestart starts the time of +FIT again (a character of the DTE, a
// final result code). The lock is held.
func (t *Terminal) fitRestart() { t.fit.again = true }

// fitTick counts the time of +FIT. It tells that the time ran out: the
// caller hangs up. The lock is held.
//
//   - now: the modem's clock in samples.
//   - idle: the modem has no call.
func (t *Terminal) fitTick(now int64, idle bool) bool {
	v := t.kept["+FIT"]
	if v[0] == 0 || idle || t.fclass == 0 || t.faxData || t.online {
		t.fit = fitState{}
		return false
	}
	if t.fit.from == 0 || t.fit.again {
		t.fit = fitState{from: now}
		return false
	}
	if now-t.fit.from < int64(v[0])*8000 {
		return false
	}
	t.fit = fitState{}
	if v[1] == 0 {
		t.fclass = 0
	}
	return true
}
