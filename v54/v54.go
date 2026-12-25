// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package v54 has V.54's loop tests and V.52's test pattern, at the bit
// level between the link and the data pump. It is a port of core/v54.h
// and core/v54.cpp of the C++ modem.
//
// Loop 2 is the remote digital loop: the far end's modem sends back
// what it receives. The modems set it up in band, with the simplified
// signals of V.54 6 for point-to-point synchronous modems. The patterns
// are scrambled with 1 + x^-4 + x^-7 and go at the data rate, as if
// they came from the DTE:
//
//	PREP  modem A: 2048 bits of scrambled 0s; it asks for the loop
//	ACK   modem B: 1948 bits of scrambled 1s; B loops after it, and A
//	      starts its test 2148 bits after it recognises it
//	TERM  modem A: 8192 bits of scrambled 1s, then 64 1s; B stops the
//	      loop during the 1s
//
// A pattern is in a block of 256 bits when at least 240 of its bits
// descramble to the bit of the pattern and the raw bits have a run of
// seven of the other value. It is recognised after a number of blocks
// in a row: PREP 4, ACK 3, TERM 16.
//
// The self-test (V.52) sends the 511-bit pseudo-random pattern of
// x^9 + x^5 + 1 in place of the DTE's data. A checker synchronises on
// what comes back and counts the bits in error.
//
// Loop 3 (the local analogue loop) needs a 4-wire leased line. The Go
// modem has none, so LoopTest has loop 3 only for completeness.
package v54

// Scrambler is the scrambler of V.54's patterns (Figure 3/V.54):
// 1 + x^-4 + x^-7.
type Scrambler struct{ s uint8 }

// NewScrambler returns a scrambler in its start state. (The state is
// not all 0s, where 0s stay 0s, and not all 1s, where 1s stay 1s.)
func NewScrambler() Scrambler { return Scrambler{s: 0x55} }

// Bit scrambles one bit.
//
//   - in: the bit, 0 or 1.
func (c *Scrambler) Bit(in uint8) uint8 {
	o := (in ^ c.s>>3 ^ c.s>>6) & 1
	c.s = (c.s<<1 | o) & 0x7f
	return o
}

// Descrambler is the self-synchronising descrambler of Scrambler.
type Descrambler struct{ s uint8 }

// Bit descrambles one bit.
//
//   - in: the bit from the line, 0 or 1.
func (d *Descrambler) Bit(in uint8) uint8 {
	o := (in ^ d.s>>3 ^ d.s>>6) & 1
	d.s = (d.s<<1 | in) & 0x7f
	return o
}

// Recogniser finds one of the patterns in the bits of the line: v
// scrambled, for a number of 256-bit blocks in a row.
type Recogniser struct {
	d                  Descrambler
	v                  uint8
	need               int
	n, ok, run, blocks int
	last               uint8
	runSeen, seen      bool
}

// NewRecogniser returns the recogniser of the pattern of v scrambled.
//
//   - v: the bit of the pattern before the scrambler.
//   - blocks: the blocks of 256 bits in a row that it needs.
func NewRecogniser(v uint8, blocks int) Recogniser {
	return Recogniser{v: v, need: blocks, last: 2}
}

// Bit takes one bit from the line. It returns true when the pattern is
// recognised; after that it stays true until Reset.
func (r *Recogniser) Bit(b uint8) bool {
	d := r.d.Bit(b)
	if r.seen {
		return true
	}
	if d == r.v {
		r.ok++
	}
	if b == r.last {
		r.run++
	} else {
		r.run = 1
	}
	r.last = b
	if b != r.v && r.run >= 7 {
		r.runSeen = true
	}
	if r.n++; r.n < 256 {
		return false
	}
	if r.ok >= 240 && r.runSeen {
		if r.blocks++; r.blocks >= r.need {
			r.seen = true
		}
	} else {
		r.blocks = 0
	}
	r.n, r.ok = 0, 0
	r.runSeen = false
	return r.seen
}

// Reset starts the search again.
func (r *Recogniser) Reset() { *r = NewRecogniser(r.v, r.need) }

// Seen tells whether the pattern is recognised (see Bit).
func (r *Recogniser) Seen() bool { return r.seen }

// Prbs9 is V.52's 511-bit pattern, x^9 + x^5 + 1 (O.153 2.1): a shift
// register of nine stages, the 5th and 9th stages added into the first.
// The bits come out of the 9th stage, so that the pattern starts with
// the first ONE of its 9 ONEs.
type Prbs9 struct{ s uint16 }

// NewPrbs9 returns the pattern at its start.
func NewPrbs9() Prbs9 { return Prbs9{s: 0x1ff} }

// Bit returns the next bit of the pattern.
func (p *Prbs9) Bit() uint8 {
	o := uint8(p.s>>8) & 1
	f := uint16(p.s>>8^p.s>>4) & 1
	p.s = (p.s<<1 | f) & 0x1ff
	return o
}

// Checker checks what comes back of the pattern of Prbs9. It is
// synchronised after 32 bits in a row that follow from the 9 bits
// before them. Then it counts the bits that differ from the pattern.
// It synchronises again when the error ratio is 0.20 or more in an
// interval (O.153 2.6 a: 1 s, SetWindow with the bit rate; 256 bits
// until then).
type Checker struct {
	ref, hist     uint16 // the 9 bits before, as they must be; the bits received
	good          int
	win, winErr   uint32
	window        uint32
	locked        bool
	errors, nbits uint32
}

// NewChecker returns a checker with the interval of 256 bits.
func NewChecker() Checker { return Checker{window: 256} }

// Bit takes one bit that came back.
func (c *Checker) Bit(b uint8) {
	if !c.locked {
		p := uint8(c.hist>>8^c.hist>>4) & 1
		c.hist = (c.hist<<1 | uint16(b)) & 0x1ff
		if p == b {
			c.good++
		} else {
			c.good = 0
		}
		if c.good >= 32 {
			c.locked = true
			c.ref = c.hist
			c.win, c.winErr = 0, 0
		}
		return
	}
	p := uint8(c.ref>>8^c.ref>>4) & 1
	c.ref = (c.ref<<1 | uint16(p)) & 0x1ff
	c.nbits++
	if p != b {
		c.errors++
		c.winErr++
	}
	if c.win++; c.win < c.window {
		return
	}
	if 5*c.winErr >= c.window {
		// A slip: find the pattern again.
		c.locked = false
		c.good = 0
	}
	c.win, c.winErr = 0, 0
}

// Reset makes the checker synchronise again. It keeps the interval.
func (c *Checker) Reset() { *c = Checker{window: c.window} }

// SetWindow sets the interval of the error ratio.
//
//   - bits: the bits of one second (0: 256).
func (c *Checker) SetWindow(bits uint32) {
	if bits == 0 {
		bits = 256
	}
	c.window = bits
}

// Locked tells whether the checker is synchronised on the pattern.
func (c *Checker) Locked() bool { return c.locked }

// Errors returns the bits in error so far.
func (c *Checker) Errors() uint32 { return c.errors }

// Bits returns the bits checked so far.
func (c *Checker) Bits() uint32 { return c.nbits }

// SelfCheck is +TSELF: the test parts check themselves. V.52's pattern
// must be found and checked, without errors and with errors put in.
// V.54's patterns through the scrambler must be recognised, and the
// other patterns not. It returns whether all pass.
func SelfCheck() bool {
	// The pattern as it went: found, no errors.
	g, c := NewPrbs9(), NewChecker()
	for range 4096 {
		c.Bit(g.Bit())
	}
	if !c.Locked() || c.Errors() != 0 || c.Bits() < 4000 {
		return false
	}
	// One bit in 256 wrong: still synchronised, and each one counted.
	h, e := NewPrbs9(), NewChecker()
	var put uint32
	for i := range 8192 {
		b := h.Bit()
		if e.Locked() && i%256 == 100 {
			b ^= 1
			put++
		}
		e.Bit(b)
	}
	if !e.Locked() || e.Errors() != put || put == 0 {
		return false
	}
	// Scrambled 0s (PREP) are PREP, not 1s (ACK).
	s := NewScrambler()
	prep, ack := NewRecogniser(0, 4), NewRecogniser(1, 3)
	var p, a bool
	for range 2048 {
		b := s.Bit(0)
		p = prep.Bit(b)
		a = ack.Bit(b)
	}
	return p && !a
}
