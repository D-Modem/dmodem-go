// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"errors"
	"fmt"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
	"github.com/D-Modem/dmodem-go/v54"
)

// V.54's loop tests in the Modem: a port of the loop test parts of
// core/modem.cpp. The test sits between the bits of the link and the
// bits of the pump (bitPort). Loop 3 runs the pump of a 4-wire leased
// line on its own signal, the line silent.

// errNoLoop tells that a loop test cannot start: no call online, error
// correction on the link, or a test that runs.
var errNoLoop = errors.New("dmodem: no loop test here")

// loopState is the loop test of a call.
type loopState struct {
	t *v54.LoopTest
	// endAt is the clock at which the test ends (S18), 0 for none.
	endAt int64
	// reply: a result for the DTE comes at the end of A's TERM;
	// replyTimer: it comes from the S18 timer (the DTE sees it only in
	// command mode).
	reply, replyTimer bool
	// cmd: the test came from a +T command (OK, not CONNECT).
	cmd bool
}

// bitPort connects the pump to the link through the loop test.
type bitPort struct{ m *Modem }

// GetBits gives the pump the bits for the line: the link's bits, or the
// test's bits.
func (p bitPort) GetBits(buf []byte) {
	m := p.m
	t := m.loop.t
	switch {
	case !t.Active():
		m.link.GetBits(buf)
	case t.LinkTx():
		m.link.GetBits(buf)
		for i, b := range buf {
			buf[i] = t.Tx(b & 1)
		}
	default:
		// The test's bits; the link's bits wait.
		for i := range buf {
			buf[i] = t.Tx(1)
		}
	}
	m.loopEvents()
}

// PutBits gives the link the bits from the line, unless a test takes
// them. The test sees all of them when it can start: a request for loop
// 2 is in the data.
func (p bitPort) PutBits(buf []byte) {
	m := p.m
	t := m.loop.t
	watch := t.Active() || t.Grant()
	if !watch || t.LinkRx() {
		m.link.PutBits(buf)
	}
	if watch {
		for _, b := range buf {
			t.Rx(b)
		}
	}
	m.loopEvents()
}

// loopOnline sets the loop test of a call when its link is up. The lock
// is held.
func (m *Modem) loopOnline() {
	m.loop.t.SetPlain(m.link.Protocol() == link.None)
	tx, _ := m.pump.Rates()
	m.loop.t.SetRate(tx)
}

// loopReset stops the test at the start and at the end of a call. The
// lock is held.
func (m *Modem) loopReset() {
	m.loop.t.Reset()
	m.loop.endAt = 0
	m.loop.reply, m.loop.replyTimer, m.loop.cmd = false, false, false
}

// loopResult gives the DTE a result of a test.
//
//   - res: OK, CONNECT or ERROR.
//   - timer: the S18 timer ended the test.
//   - lines: the lines before the result.
func (m *Modem) loopResult(res string, timer bool, lines ...string) {
	m.event(Event{Kind: EvTest, Text: res, Timer: timer, Lines: lines})
}

// loopEvents acts on what the test did: first the pump's loop 2, when
// the pump signals it (V.22, V.22bis). The lock is held.
func (m *Modem) loopEvents() {
	t := m.loop.t
	ev := m.rt.Loop2Run(t.PumpCmd(), t.Grant() && m.link.Protocol() == link.None)
	t.SetPump(ev >= 0)
	if ev > 0 {
		t.PumpEvent(ev)
	}
	switch t.TakeEvent() {
	case v54.EvStarted:
		m.logf("loop 2: the far end loops")
		m.loopStarted()
		if t.SelfTest() || m.loop.cmd {
			m.loopResult("OK", false)
		} else {
			m.loopResult("CONNECT", false)
		}
	case v54.EvNoAck:
		m.logf("loop 2: no acknowledgment")
		m.loopResult("ERROR", false)
	case v54.EvEnded:
		m.logf("loop 2: terminated")
		m.loop.endAt = 0
		if m.loop.reply {
			m.loop.reply = false
			var lines []string
			if t.SelfTest() {
				lines = []string{m.loopErrors()}
			}
			m.loopResult("OK", m.loop.replyTimer, lines...)
		}
	case v54.EvLooping:
		m.logf("loop 2: the far end asks for it, looping")
	case v54.EvUnlooped:
		m.logf("loop 2: over")
	}
}

// loopStarted starts the time limit of the test (S18). The lock is
// held.
func (m *Modem) loopStarted() {
	m.loop.endAt = 0
	if s := m.S.TestTimer; s > 0 {
		m.loop.endAt = m.clock + int64(s)*8000
	}
}

// loopErrors returns the bit errors of the self-test as three digits
// (255 at most). The lock is held.
func (m *Modem) loopErrors() string {
	t := m.loop.t
	c := t.Checker()
	sync := ""
	if !c.Locked() {
		sync = " (not synchronised)"
	}
	m.logf("self-test: %d errors in %d bits%s", c.Errors(), c.Bits(), sync)
	return fmt.Sprintf("%03d", min(c.Errors(), 255))
}

// loopTimer ends the test when its time (S18) is over. The lock is
// held.
func (m *Modem) loopTimer() {
	if m.loop.endAt != 0 && m.clock >= m.loop.endAt {
		m.loop.endAt = 0
		m.logf("the test's time (S18) is over")
		m.loopEnd(true)
	}
}

// loopEnd ends the test (AT&T0, or the S18 timer). It returns true when
// the result comes later (an EvTest event), false for OK now. The lock
// is held.
//
//   - timer: the S18 timer ends it.
func (m *Modem) loopEnd(timer bool) bool {
	t := m.loop.t
	if m.loop3 {
		// Loop 3: the bit errors of the self-test, OK, and the call
		// ends.
		var lines []string
		if t.SelfTest() {
			lines = []string{m.loopErrors()}
		}
		m.loopResult("OK", timer, lines...)
		m.endCall("HANGUP")
		return true
	}
	switch t.Phase() {
	case v54.Prep, v54.WaitAck, v54.Settle, v54.Test:
		t.End()
		m.loop.reply, m.loop.replyTimer = true, timer
		return true
	case v54.Term, v54.TermOnes:
		m.loop.reply, m.loop.replyTimer = !timer, false
		return true
	}
	t.End()
	return false
}

// loopCanStart tells whether a test of loop 2 can start: a call online
// without error correction, and no test. The lock is held.
func (m *Modem) loopCanStart() bool {
	return m.state == Online && m.pump != nil && m.link.Protocol() == link.None && !m.loop.t.Active()
}

// LoopEnd is AT&T0: the test ends. A's loop 2 sends TERM first. It
// returns true when the result comes later (an EvTest event with OK,
// after the bit errors of the self-test), false for OK now.
func (m *Modem) LoopEnd() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loopEnd(false)
}

// LoopLocal2 is AT&T3 and +TLDL=1: loop 2 here, on the far end's data.
func (m *Modem) LoopLocal2() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loopCanStart() {
		return errNoLoop
	}
	m.logf("loop 2 here")
	m.loop.t.Local2()
	return nil
}

// LoopRemote is AT&T6, AT&T7 and +TRDL=1: loop 2 at the far end. The
// result comes later as an EvTest event: CONNECT when the far end
// loops (the DTE's data goes round the loop), or OK with the self-test
// or a +T command; ERROR when the far end does not loop.
//
//   - selfTest: V.52's pattern in place of the DTE's data (AT&T7).
//   - cmd: a +T command (OK in place of CONNECT).
func (m *Modem) LoopRemote(selfTest, cmd bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loopCanStart() {
		return errNoLoop
	}
	sl := ""
	if selfTest {
		sl = " with the self-test"
	}
	m.logf("loop 2 at the far end%s", sl)
	m.loop.cmd = cmd
	m.loop.t.Remote(selfTest)
	return nil
}

// loop3Pumps are the pumps that have loop 3: those of the 4-wire leased
// line.
var loop3Pumps = map[pump.ID]bool{
	pump.V29: true, pump.V33: true, pump.V27ter: true, pump.V26: true, pump.Bell201: true, pump.Bell208: true,
}

// LoopLocal3 is AT&T1, AT&T8 and +TAL=1: loop 3, the pump of a leased
// line (Registers.Leased) on its own signal, the line silent. The
// result comes as events: CONNECT when the pump is up (the DTE's data
// goes round the loop), or an EvTest with OK for the self-test or a +T
// command.
//
//   - selfTest: V.52's pattern in place of the DTE's data (AT&T8).
//   - cmd: a +T command (OK in place of CONNECT).
func (m *Modem) LoopLocal3(selfTest, cmd bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != Idle || m.pump != nil || m.fclass != 0 || !m.S.Leased || !loop3Pumps[m.cfg.Modulation] {
		return errNoLoop
	}
	m.startLocked(true)
	if m.pump == nil {
		return errNoLoop
	}
	m.loop3 = true
	m.loop.t.Local3(selfTest)
	m.loop.cmd = cmd
	m.logf("loop 3 (self-test %v)", selfTest)
	return nil
}

// loop3In returns the n samples that the pump hears in loop 3: what it
// sent, one block late. The lock is held.
func (m *Modem) loop3In(n int) []int16 {
	if cap(m.l3in) < n {
		m.l3in = make([]int16, n)
	}
	in := m.l3in[:n]
	k := copy(in, m.l3buf)
	clear(in[k:])
	m.l3buf = m.l3buf[:copy(m.l3buf, m.l3buf[k:])]
	return in
}

// loop3Up starts the test of loop 3 when its link is up. It returns
// true when the result is OK in place of CONNECT (the self-test, a +T
// command). The lock is held.
func (m *Modem) loop3Up() bool {
	if !m.loop3 {
		return false
	}
	m.loopStarted()
	if m.loop.t.SelfTest() || m.loop.cmd {
		m.loopResult("OK", false)
		return true
	}
	return false
}

// SetLoopGrant is AT&T4 (true) and AT&T5 (false), and +TERDL: whether
// the far end may ask for loop 2 here.
func (m *Modem) SetLoopGrant(g bool) {
	m.mu.Lock()
	m.loop.t.SetGrant(g)
	m.mu.Unlock()
}

// LoopStatus is the state of the loop test, for the +T commands.
type LoopStatus struct {
	Phase v54.Phase
	// Asked: the far end asked for the loop here.
	Asked bool
	// Grant: the far end may ask for loop 2 here.
	Grant bool
	// Ber is the error rate test and its counts.
	Ber v54.Ber
}

// LoopStatus returns the state of the loop test.
func (m *Modem) LoopStatus() LoopStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.loop.t
	return LoopStatus{Phase: t.Phase(), Asked: t.Asked(), Grant: t.Grant(), Ber: t.Ber()}
}

// BerStart is +TTER: V.250's error rate test on the loop that runs (A's
// loop 2 in its test phase). It returns false when no loop runs.
//
//   - typ: 1 bit errors, 2 block errors, 3 both.
//   - blockLen: the bits of a block.
//   - blocks: the blocks of the test.
func (m *Modem) BerStart(typ int, blockLen, blocks uint32) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loop.t.BerStart(typ, blockLen, blocks) {
		return false
	}
	m.logf("error rate test: %d blocks of %d bits", blocks, blockLen)
	return true
}

// BerStop is +TTER=0: the error rate test stops, and its counts stay.
func (m *Modem) BerStop() {
	m.mu.Lock()
	m.loop.t.BerStop()
	m.mu.Unlock()
}

// LoopEndRemote is +TRDL=0: A's loop 2 ends (the error rate test
// stops, then TERM). It returns true when the result comes later.
func (m *Modem) LoopEndRemote() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.loop.t.Phase() {
	case v54.Prep, v54.WaitAck, v54.Settle, v54.Test, v54.Term, v54.TermOnes:
		m.loop.t.BerStop()
		return m.loopEnd(false)
	}
	return false
}

// LoopEndLocal2 is +TLDL=0: our own loop 2 (AT&T3) ends.
func (m *Modem) LoopEndLocal2() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.loop.t.Phase(); (p == v54.Ack || p == v54.Loop) && !m.loop.t.Asked() {
		m.loop.t.End()
	}
}

// SetTestTimer sets S18: the time limit in seconds of the next loop
// test, 0 for none.
func (m *Modem) SetTestTimer(s int) {
	m.mu.Lock()
	m.S.TestTimer = s
	m.mu.Unlock()
}
