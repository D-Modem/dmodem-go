// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"

	dmodem "github.com/D-Modem/dmodem-go"
)

// The pulses of a ring signal, a port of Modem::ring and the ring
// cadence meter (#B3) of the C++ modem. All times are in ms of the line.
const (
	ringGapMs     = 1500 // the least gap before the first pulse of a burst
	ringCheckMs   = 2510 // the check of a burst after its first pulse
	ringMinMs     = 150  // the least length of a burst (first to last pulse)
	ringPulses    = 4    // the least pulses of a burst
	ringGoneMs    = 8010 // a ring counts in S1 for this long without another
	ringAgainMs   = 6000 // with no gap, a pulse this long after the first starts a burst
	cadenceGapMs  = 100  // #B3: no pulse for this long ends a burst
	cadenceHeader = "\r\nStart to measure ring cadence...\r\nHit any key to stop!\r\n"
)

// ringState has the pulses of the ring signal and the cadence meter.
type ringState struct {
	first, last int64 // the first and the last pulse of the burst, ms
	count       int   // the pulses of the burst (0: none)
	checkAt     int64 // the time of the next check (0: none)
	cadence     bool  // #B3 runs
	on          bool  // #B3: a burst runs
	edge, pulse int64 // #B3: the last change and the last pulse, ms
	callAt      int64 // the first ring of the call (S1 1), ms
}

// nowMs returns the time of the line in ms. Do not hold the lock.
func (t *Terminal) nowMs() int64 { return t.M.Clock() / 8 }

// RingPulse takes one pulse of a ring signal, for a line with its own
// ring detector. While the modem is idle, a burst of pulses that is long
// enough is one RING (Ring), and the auto answer counts it. A burst
// starts at a pulse that comes late enough after the last pulse, or
// late enough after the first pulse of the last burst. While #B3 runs,
// the pulses go to the cadence meter and give no RING.
func (t *Terminal) RingPulse() {
	now, st := t.nowMs(), t.M.State()
	t.mu.Lock()
	defer t.mu.Unlock()
	r := &t.ring
	if r.cadence {
		// A burst starts: the time with no ring.
		if !r.on {
			t.cadenceLine("OFF ", now-r.edge)
			r.edge, r.on = now, true
		}
		r.pulse = now
		return
	}
	if st != dmodem.Idle {
		return
	}
	if r.count == 0 {
		if now-r.last < ringGapMs && now-r.first < ringAgainMs {
			r.last = now
			return
		}
		r.first, r.checkAt = now, now+ringCheckMs
	}
	r.last = now
	r.count++
}

// ringPoll checks the burst of pulses at its time, and the end of a
// burst for #B3. It returns true when the modem answers. The lock is
// held.
//
//   - now: the time of the line in ms.
func (t *Terminal) ringPoll(now int64) bool {
	r := &t.ring
	if r.cadence && r.on && now-r.pulse >= cadenceGapMs {
		t.cadenceLine("ON  ", r.pulse-r.edge)
		r.edge, r.on = r.pulse, false
	}
	if r.checkAt == 0 || now < r.checkAt {
		return false
	}
	r.checkAt = 0
	n, length := r.count, r.last-r.first
	r.count = 0
	switch {
	case n == 0:
		// No ring for ringGoneMs: the rings are over.
		t.sreg[sRingCount] = 0
	case length < ringMinMs || n < ringPulses:
		t.sreg[sRingCount] = 0
	default:
		if t.ringCounted(now) {
			t.sreg[sRingCount] = 0
			return true
		}
		r.checkAt = now + ringGoneMs
	}
	return false
}

// ringCounted counts one ring in S1 and sends RING. It returns true
// when S0 asks the modem to answer now: not before the country's least
// time from the first ring (a later RING answers). The lock is held.
//
//   - now: the time of the line in ms.
func (t *Terminal) ringCounted(now int64) bool {
	t.sreg[sRingCount]++
	if t.sreg[sRingCount] == 1 {
		t.ring.callAt = now
	}
	t.result(ResRing)
	return t.sreg[0] > 0 && t.sreg[sRingCount] >= t.sreg[0] &&
		now-t.ring.callAt >= int64(t.cty.Rules.AnswerMinMs)
}

// cadenceStart starts #B3, ZyXEL's ring cadence meter: its two lines,
// then a line at each change of the ring signal until the DTE sends a
// character (cadenceStop). There is no RING while it runs. The lock is
// held.
//
//   - now: the time of the line in ms.
func (t *Terminal) cadenceStart(now int64) {
	// (information text starts with CR LF, as in the C++ modem)
	t.send([]byte("\r\n" + cadenceHeader))
	t.ring.cadence, t.ring.on, t.ring.edge = true, false, now
}

// cadenceStop stops #B3 at a character of the DTE, with OK. The lock
// is held.
func (t *Terminal) cadenceStop() {
	t.ring.cadence, t.ring.on = false, false
	t.result(ResOK)
}

// cadenceLine sends one change of #B3: the label ("ON  ": a burst
// ended, "OFF ": one started) and the time of what ended, as ZyXEL's
// meter has it: 8 characters of 10 ms steps, then "0 ms". The lock is
// held.
//
//   - label: the label.
//   - ms: the time of what ended.
func (t *Terminal) cadenceLine(label string, ms int64) {
	t.send(fmt.Appendf(nil, "%s%8d0 ms\r\n", label, min((ms+5)/10, 65535)))
}
