// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// The characters of the detection phase: the ODP (DC1 with even, then
// odd parity) and the ADP ('E', then 'C' for V.42 or NUL for no error
// correction).
const (
	dc1Even = 0x11
	dc1Odd  = 0x91
	adpE    = 'E'
	adpC    = 'C'
	adpNUL  = 0x00

	// mnpStart is the start of an MNP frame: SYN DLE STX.
	mnpStart = mnpSYN<<16 | mnpDLE<<8 | mnpSTX
)

const (
	detectMarks = 512              // the marks of the originator before its ODPs
	patternBits = 36               // one ODP or ADP: two characters, each with 8 marks after its stop bit
	adpBits     = 16 * patternBits // the ADPs that answer an ODP
	nominalRate = 28800            // bit/s when the rate of the pump is not known
)

// The states of the receiver of the detection phase.
const (
	rxNone    = iota // no pattern character yet
	rxFirst          // the first character of a pattern
	rxDecided        // a pattern decided
)

// detector runs the detection phase (7.2/V.42). The originator sends
// ODPs; the answerer sends ADPs when it has seen two. HDLC flags from
// the remote also end the phase.
type detector struct {
	bitFramer
	txCount   int
	txPattern [2]byte
	rxCount   int
	rxPattern byte
	ecEnable  bool   // V.42 seen at the other end
	refused   bool   // ADP "E" NUL: no error correction
	rxChars   uint32 // the last four characters
}

// t400 returns T400 (750 ms, 9.1.1/V.42) in bits at the rate of the
// pump.
func t400(l *Link) int {
	rate := l.owner.TxRate()
	if rate == 0 {
		rate = nominalRate
	}
	return rate * 3 / 4
}

// start begins the phase: marks out, nothing seen. The originator sends
// its ODPs after 512 marks and waits for an ADP. The answerer waits for
// ODPs (and answers them with "EC") until three times T400.
func (d *detector) start(l *Link) {
	d.framerStart(l)
	d.txCount = 0
	d.rxCount = rxNone
	d.ecEnable, d.refused = false, false
	d.rxChars = 0
	if l.caller {
		d.txPattern = [2]byte{dc1Even, dc1Odd}
		d.rxPattern = adpE
		l.setTimer(detectMarks, timerDetectBegin)
	} else {
		d.txPattern = [2]byte{adpE, adpC}
		d.rxPattern = dc1Even
		// Three times T400, as the C++ modem waits when it can take
		// MNP (its default): at 1200 bit/s and less the answerer
		// connects some hundreds of ms before the caller, whose ODPs
		// come after 512 marks.
		l.setTimer(3*t400(l), timerDetectEnd)
	}
}

// begin is the end of the marks of the originator: its ODPs from now
// on, until an ADP or T400. T400 is three times longer when the two
// directions of the pump can start far apart (after V.8).
func (d *detector) begin() {
	t := t400(d.link)
	if d.link.detectFar {
		t *= 3
	}
	d.link.logf("detect: ODPs, T400 %d bits.", t)
	d.txCount = 1
	d.link.setTimer(t, timerDetectEnd)
}

// finish ends the phase: LAPM if it saw V.42 at the other end, else
// MNP unless the answerer refused error correction.
func (d *detector) finish() {
	switch {
	case d.ecEnable:
		d.link.logf("detect: done, V.42.")
	case d.refused:
		d.link.logf("detect: done, no error correction.")
	default:
		d.link.logf("detect: done, no V.42.")
	}
	d.link.detected(d.ecEnable, !d.refused)
}

// txFill queues a unit of 9 marks. With the patterns on, one character
// of the pair follows them, whose stop bit is the first mark of the
// next unit.
func (d *detector) txFill() bool {
	if d.txCount == 0 {
		d.tx.put(0x1ff, 9)
		return true
	}
	c := d.txPattern[d.txCount&1]
	d.txCount++
	d.tx.put(0x1ff<<9|uint32(reverse(c)), 18)
	return true
}

// rxScan looks at the received characters. SYN DLE STX at an answerer
// that can take MNP starts MNP. Two HDLC flags in a row mean
// V.42 and end the phase 36 bits later. A pattern counts only when the
// same pattern came just before it (two adjacent, 7.2/V.42): an ADP
// decides at the originator ('E' 'C': V.42, 'E' NUL: refused), an ODP
// at the answerer (answered with ADPs for 16 patterns).
func (d *detector) rxScan() {
	l := d.link
	for {
		c, ok := d.rx.takeChar(false)
		if !ok {
			return
		}
		l.logf("detect: rx 0x%02x.", c)
		d.rxChars = d.rxChars<<8 | uint32(c)
		// An LR of MNP at an answerer that can take it: the rest of
		// the frame goes to MNP at once.
		if d.rxChars&0xffffff == mnpStart && !l.caller && l.asked.MNP {
			l.logf("mnp: LR in the detection phase.")
			l.startMNP(false, &d.rx)
			return
		}
		// Two flags in a row: one alone can be noise while the
		// receiver settles.
		if c == flag {
			if d.rxChars>>8&0xff != flag {
				continue
			}
			l.logf("detect: HDLC flags.")
			d.ecEnable = true
			if l.timerWhat != timerDetectEnd || l.timer > patternBits {
				l.setTimer(patternBits, timerDetectEnd)
			}
			continue
		}
		switch d.rxCount {
		case rxNone:
			if c == d.rxPattern {
				d.rxCount = rxFirst
			}
		case rxFirst:
			d.rxCount = rxNone
			if c != dc1Odd && c != adpNUL && c != adpC {
				if c == d.rxPattern {
					d.rxCount = rxFirst
				}
				break
			}
			// The first of two patterns: the next one decides.
			if d.rxChars>>16&0xffff != uint32(d.rxPattern)<<8|uint32(c) {
				break
			}
			switch c {
			case dc1Odd:
				if l.caller || !l.asked.EC {
					break
				}
				d.txCount = 1
				d.rxCount = rxDecided
				d.ecEnable = true
				l.setTimer(adpBits, timerDetectEnd)
			case adpNUL:
				d.rxCount = rxDecided
				d.ecEnable = false
				d.refused = true
				l.setTimer(patternBits, timerDetectEnd)
			case adpC:
				d.rxCount = rxDecided
				d.ecEnable = true
				l.setTimer(patternBits, timerDetectEnd)
			}
		}
	}
}
