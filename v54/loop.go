// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v54

// Phase is where a loop test is.
type Phase int

// The phases.
const (
	Idle Phase = iota
	// Modem A of loop 2 (AT&T6, AT&T7).
	Prep
	WaitAck
	Settle
	Test
	Term
	TermOnes
	// Modem B of loop 2 (asked by A, or AT&T3).
	Ack
	Loop
	// Loop 3 (AT&T1, AT&T8): the pump loops; with the self-test, the
	// pattern in place of the link's bits.
	Local3
)

// Event is what a test did, for the modem to act on.
type Event int

// The events.
const (
	EvNone     Event = iota
	EvStarted        // A: the test phase (CONNECT, or OK)
	EvNoAck          // A: no ACK (ERROR)
	EvEnded          // A: TERM sent (the result of AT&T0)
	EvLooping        // B: the far end's loop 2
	EvUnlooped       // B: the loop is over
)

// The commands for a pump that signals loop 2 itself (PumpCmd), and
// its events (PumpEvent).
const (
	PumpStart = 1
	PumpEnd   = 2
)

// The events of such a pump.
const (
	PumpUp     = 1
	PumpFailed = 2
	PumpEnded  = 3
	PumpLoop   = 4
	PumpUnloop = 5
	PumpAsked  = 6
)

// The lengths of the patterns in bits (V.54 6), the wait of A for ACK
// after its PREP, and the most bits that the loop holds.
const (
	PrepBits     = 2048
	AckBits      = 1948
	SettleBits   = 2148
	TermBits     = 8192
	TermOnesBits = 64
	AckWaitBits  = 6144
	LoopMax      = 65536
)

// Ber is V.250's error rate test (+TTER) and its counts. The counts
// stay after the test, and after the call, until the next test starts.
type Ber struct {
	On      bool
	ownSelf bool // the test put the pattern on
	Type    int  // 1 bit errors, 2 block errors, 3 both (both are counted)
	// BlockLen is the length of a block in bits, Left the blocks to
	// go.
	BlockLen, Left uint32
	inBlock        uint32
	blockBad       bool
	// BitErrors and BlockErrors are the counts.
	BitErrors, BlockErrors uint32
	seenBits, seenErrors   uint32
}

// LoopTest is the loop tests of a call, between the bits of the link
// and the bits of the pump.
type LoopTest struct {
	phase              Phase
	left               int
	self, grant, plain bool
	pump               bool // the pump signals loop 2 itself (SetPump)
	pumpCmd            int
	asked              bool // B: A asked for the loop (TERM ends it)
	ones               int
	event              Event
	scr                Scrambler
	prep, ack, term    Recogniser
	gen                Prbs9
	check              Checker
	loop               []uint8 // the bits that B sends back
	loopHead           int
	ber                Ber
}

// New returns a LoopTest with no test.
func New() *LoopTest {
	t := &LoopTest{}
	t.init()
	return t
}

// init sets the parts of a test that has not started.
func (t *LoopTest) init() {
	t.scr = NewScrambler()
	t.prep, t.ack, t.term = NewRecogniser(0, 4), NewRecogniser(1, 3), NewRecogniser(1, 16)
	t.gen = NewPrbs9()
	t.check = NewChecker()
}

// Reset is the start or the end of a call: no test. The grant, the
// window of the checker and the counts of the error rate test stay.
func (t *LoopTest) Reset() {
	g, b, w := t.grant, t.ber, t.check.window
	loop := t.loop[:0]
	*t = LoopTest{grant: g, ber: b, loop: loop}
	t.init()
	t.check.window = w
	t.ber.On, t.ber.ownSelf = false, false
}

// SetGrant sets whether the far end may ask for loop 2 (AT&T4; AT&T5
// refuses).
func (t *LoopTest) SetGrant(g bool) { t.grant = g }

// Grant tells whether the far end may ask for loop 2.
func (t *LoopTest) Grant() bool { return t.grant }

// SetPlain tells that the link has no error correction. Tests run only
// then, because the signals of loop 2 are in the data.
func (t *LoopTest) SetPlain(p bool) { t.plain = p }

// SetRate sets the data rate in bit/s: the interval of the checker
// (O.153 2.6).
func (t *LoopTest) SetRate(bps int) { t.check.SetWindow(uint32(bps)) }

// SetPump tells that the pump signals loop 2 itself (V.22, V.22 bis):
// no V.54 patterns.
func (t *LoopTest) SetPump(p bool) { t.pump = p }

// Pump tells whether the pump signals loop 2 itself.
func (t *LoopTest) Pump() bool { return t.pump }

// PumpCmd returns the command for the pump since the last call (0 for
// none).
func (t *LoopTest) PumpCmd() int {
	c := t.pumpCmd
	t.pumpCmd = 0
	return c
}

// set sets the phase for a number of bits.
func (t *LoopTest) set(p Phase, bits int) {
	t.phase = p
	t.left = bits
}

// clearLoop empties the bits of the loop.
func (t *LoopTest) clearLoop() {
	t.loop = t.loop[:0]
	t.loopHead = 0
}

// PumpEvent takes an event from a pump that signals loop 2 itself.
//
//   - ev: one of PumpUp ... PumpAsked.
func (t *LoopTest) PumpEvent(ev int) {
	switch ev {
	case PumpUp:
		if t.phase == Prep {
			t.check.Reset()
			t.set(Test, 0)
			t.event = EvStarted
		}
	case PumpFailed:
		if t.phase == Prep {
			t.set(Idle, 0)
			t.event = EvNoAck
		}
	case PumpEnded:
		if t.phase == Term {
			t.set(Idle, 0)
			t.event = EvEnded
		}
	case PumpAsked:
		if t.phase == Idle {
			t.asked = true
			t.set(Ack, 0)
			t.event = EvLooping
		}
	case PumpLoop:
		if t.phase == Ack {
			t.clearLoop()
			t.set(Loop, 0)
		}
	case PumpUnloop:
		if t.asked && (t.phase == Ack || t.phase == Loop) {
			t.clearLoop()
			t.set(Idle, 0)
			t.event = EvUnlooped
		}
	}
}

// Remote is AT&T6 and AT&T7: loop 2 at the far end.
//
//   - selfTest: V.52's pattern in place of the DTE's data (AT&T7).
func (t *LoopTest) Remote(selfTest bool) {
	t.self = selfTest
	t.scr = NewScrambler()
	t.gen = NewPrbs9()
	t.check.Reset()
	t.ack.Reset()
	if t.pump {
		// The pump's start; Prep until its answer.
		t.pumpCmd = PumpStart
		t.set(Prep, 0)
		return
	}
	t.set(Prep, PrepBits)
}

// Local2 is AT&T3: loop 2 here, on the far end's data.
func (t *LoopTest) Local2() {
	t.asked = false
	t.clearLoop()
	t.set(Loop, 0)
}

// Local3 is AT&T1 and AT&T8: loop 3, the pump's own signal.
//
//   - selfTest: V.52's pattern in place of the DTE's data (AT&T8).
func (t *LoopTest) Local3(selfTest bool) {
	t.self = selfTest
	t.gen = NewPrbs9()
	t.check.Reset()
	t.set(Local3, 0)
}

// End is AT&T0: A sends TERM; the other tests stop at once.
func (t *LoopTest) End() {
	switch t.phase {
	case Prep, WaitAck, Settle, Test:
		t.scr = NewScrambler()
		if t.pump {
			// The pump's end; Term until it is over.
			t.pumpCmd = PumpEnd
			t.set(Term, 0)
			break
		}
		t.set(Term, TermBits)
	case Loop, Local3:
		if t.phase == Loop && t.asked {
			break // the far end's loop: its TERM ends it
		}
		t.clearLoop()
		t.set(Idle, 0)
	}
}

// Phase returns where the test is.
func (t *LoopTest) Phase() Phase { return t.phase }

// Active tells whether a test runs.
func (t *LoopTest) Active() bool { return t.phase != Idle }

// SelfTest tells whether V.52's pattern goes in place of the DTE's
// data.
func (t *LoopTest) SelfTest() bool { return t.self }

// LinkTx tells whether the link has the bits: no test, or a test that
// carries the DTE's data. LinkRx is the same for the received bits.
func (t *LoopTest) LinkTx() bool {
	switch t.phase {
	case Idle:
		return true
	case Test, Local3:
		return !t.self
	}
	return false
}

// LinkRx: see LinkTx.
func (t *LoopTest) LinkRx() bool { return t.LinkTx() }

// DTECut tells whether the DTE's data goes nowhere (B loops).
func (t *LoopTest) DTECut() bool { return t.phase == Ack || t.phase == Loop }

// Asked tells whether the far end asked for the loop here (B, not
// AT&T3).
func (t *LoopTest) Asked() bool { return t.asked }

// LoopUp tells whether a loop of ours runs that a pattern can go
// round: the test phase of A's loop 2, or loop 3.
func (t *LoopTest) LoopUp() bool { return t.phase == Test || t.phase == Local3 }

// Tx returns a bit for the line: the link's bit or the test's.
//
//   - linkBit: the bit of the link.
func (t *LoopTest) Tx(linkBit uint8) uint8 {
	if t.pump {
		// The pump sends its own signals in these phases.
		switch t.phase {
		case Prep, WaitAck, Settle, Term, TermOnes, Ack:
			return 1
		}
	}
	switch t.phase {
	case Idle:
		return linkBit
	case Prep:
		o := t.scr.Bit(0)
		if t.left--; t.left <= 0 {
			t.set(WaitAck, AckWaitBits)
		}
		return o
	case WaitAck:
		if t.left--; t.left <= 0 {
			t.set(Idle, 0)
			t.event = EvNoAck
		}
		return 1
	case Settle:
		if t.left--; t.left <= 0 {
			t.set(Test, 0)
			t.check.Reset()
			t.event = EvStarted
		}
		return 1
	case Test, Local3:
		if t.self {
			return t.gen.Bit()
		}
		return linkBit
	case Term:
		o := t.scr.Bit(1)
		if t.left--; t.left <= 0 {
			t.set(TermOnes, TermOnesBits)
		}
		return o
	case TermOnes:
		if t.left--; t.left <= 0 {
			t.set(Idle, 0)
			t.event = EvEnded
		}
		return 1
	case Ack:
		o := t.scr.Bit(1)
		if t.left--; t.left <= 0 {
			t.clearLoop()
			t.term.Reset()
			t.ones = 0
			t.set(Loop, 0)
		}
		return o
	case Loop:
		if t.loopHead == len(t.loop) {
			t.clearLoop()
			return 1
		}
		o := t.loop[t.loopHead]
		t.loopHead++
		return o
	}
	return 1
}

// Rx takes a bit from the line.
func (t *LoopTest) Rx(b uint8) {
	b &= 1
	switch t.phase {
	case Idle:
		if !t.pump && t.grant && t.plain && t.prep.Bit(b) {
			t.prep.Reset()
			t.asked = true
			t.scr = NewScrambler()
			t.set(Ack, AckBits)
			t.event = EvLooping
		}
	case WaitAck:
		if t.ack.Bit(b) {
			t.set(Settle, SettleBits)
		}
	case Test, Local3:
		if t.self {
			t.check.Bit(b)
		}
		if t.ber.On {
			t.berCount()
		}
	case Loop:
		if len(t.loop)-t.loopHead < LoopMax {
			if t.loopHead > 0 && len(t.loop) == cap(t.loop) {
				// Move the bits not sent to the front.
				n := copy(t.loop, t.loop[t.loopHead:])
				t.loop, t.loopHead = t.loop[:n], 0
			}
			t.loop = append(t.loop, b)
		}
		if !t.asked || t.pump {
			break
		}
		if !t.term.Seen() {
			t.term.Bit(b)
			break
		}
		if b != 0 {
			t.ones++
		} else {
			t.ones = 0
		}
		if t.ones >= 32 {
			t.clearLoop()
			t.prep.Reset()
			t.set(Idle, 0)
			t.event = EvUnlooped
		}
	}
}

// TakeEvent returns what happened since the last call.
func (t *LoopTest) TakeEvent() Event {
	e := t.event
	t.event = EvNone
	return e
}

// BerStart is V.250's error rate test (+TTER) on the loop that runs:
// V.52's pattern in place of the DTE's data, for a number of blocks
// (the bits of the pattern once the checker has synchronised). It
// returns false when no loop runs.
//
//   - typ: 1 bit errors, 2 block errors, 3 both (both are counted).
//   - blockLen: the bits of a block.
//   - blocks: the blocks of the test.
func (t *LoopTest) BerStart(typ int, blockLen, blocks uint32) bool {
	if !t.LoopUp() {
		return false
	}
	t.ber = Ber{On: true, Type: typ, BlockLen: blockLen, Left: blocks}
	if !t.self {
		t.self = true
		t.ber.ownSelf = true
	}
	t.gen = NewPrbs9()
	t.check.Reset()
	return true
}

// BerStop is +TTER=0: the test stops, and its counts stay.
func (t *LoopTest) BerStop() {
	if t.ber.ownSelf {
		t.self = false
	}
	t.ber.On, t.ber.ownSelf = false, false
}

// berCount counts the bits of the error rate test from the checker.
func (t *LoopTest) berCount() {
	bits, errors := t.check.Bits(), t.check.Errors()
	for ; t.ber.seenBits < bits; t.ber.seenBits++ {
		if errors > t.ber.seenErrors {
			// (the error of this bit, when one came)
			t.ber.BitErrors++
			t.ber.seenErrors++
			t.ber.blockBad = true
		}
		if t.ber.inBlock++; t.ber.inBlock < t.ber.BlockLen {
			continue
		}
		if t.ber.blockBad {
			t.ber.BlockErrors++
		}
		t.ber.inBlock = 0
		t.ber.blockBad = false
		if t.ber.Left--; t.ber.Left == 0 {
			t.BerStop()
			return
		}
	}
}

// Ber returns the error rate test and its counts.
func (t *LoopTest) Ber() Ber { return t.ber }

// Errors returns the bit errors of the self-test so far.
func (t *LoopTest) Errors() uint32 { return t.check.Errors() }

// Checker returns the checker of the self-test.
func (t *LoopTest) Checker() *Checker { return &t.check }
