// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// pppSync carries PPP on an ISDN B-channel (RFC 1618, CAPI's B2
// protocol 5): the frames go in synchronous HDLC on the line, and in
// the asynchronous HDLC-like framing of RFC 1662 to the DTE, where an
// ordinary pppd runs.
//
// From the DTE: frames between flags (7Eh), with the control escapes
// (7Dh, then the next octet XOR 20h) removed, their FCS-16 checked and
// removed. The HDLC framer of the line adds its own FCS. To the DTE:
// each good frame from the line with its FCS-16, flags, and escapes
// for 7Eh, 7Dh and every control character. Bad frames are dropped,
// because the PPP at the other end tries again.
type pppSync struct {
	link *Link
	// From the DTE: the frame that is collected (with its FCS), an
	// escape seen, a frame too long, a frame ready to go.
	txFrame Frame
	txBuf   [pppMaxFrame + 2]byte
	txCount int
	escape  bool
	drop    bool
	ready   bool
	// The characters of the DTE that were read and not looked at.
	in             [256]byte
	inHead, inLeft int
	// To the DTE: a frame in the asynchronous framing, and the part
	// that the DTE did not take.
	out              [2*(pppMaxFrame+2) + 2]byte
	outHead, outLeft int
}

const (
	pppMaxFrame = 2048 // the longest frame in each direction (without FCS)
	pppEsc      = 0x7d
)

// start starts a call over l: nothing collected, nothing held for the
// DTE. Frames go as soon as the DTE sends them.
//
//   - l: the link.
func (p *pppSync) start(l *Link) {
	*p = pppSync{link: l}
	p.txFrame.buf = p.txBuf[:]
	l.hdlc.setFramer(p, true)
	l.pushPending = false
}

// pushRest gives the rest of the frame for the DTE.
func (p *pppSync) pushRest() { p.pushOut() }

// dteOctet takes one octet of the DTE. A flag ends the frame before it
// (a good frame is ready, without its FCS; a frame too short or with a
// bad FCS is dropped). An escape changes the next octet. The others are
// octets of the frame (a frame too long is dropped at its end).
//
//   - c: the octet.
func (p *pppSync) dteOctet(c byte) {
	switch {
	case c == flag:
		switch {
		case p.drop:
			p.link.logf("err: ppp: a frame from the DTE over %d octets dropped.", pppMaxFrame)
		case p.txCount != 0 && !p.escape:
			if p.txCount >= 4 && FCS16(p.txBuf[:p.txCount]) == fcs16Good {
				p.txFrame.size = p.txCount - 2
				p.ready = true
			} else {
				p.link.logf("err: ppp: a frame of %d octets from the DTE with a bad FCS.", p.txCount)
			}
		}
		p.txCount = 0
		p.escape, p.drop = false, false
		return
	case c == pppEsc:
		p.escape = true
		return
	case p.escape:
		c ^= 0x20
		p.escape = false
	}
	if p.drop {
		return
	}
	if p.txCount == len(p.txBuf) {
		p.drop = true
		return
	}
	p.txBuf[p.txCount] = c
	p.txCount++
}

// nextTxFrame returns the next frame for the framer: the characters of
// the DTE are looked at until a frame is ready (those after it are
// kept). It returns nil while none is.
func (p *pppSync) nextTxFrame() *Frame {
	for !p.ready {
		if p.inLeft == 0 {
			p.inHead = 0
			if p.inLeft = p.link.readChars(p.in[:]); p.inLeft <= 0 {
				p.inLeft = 0
				return nil
			}
		}
		for p.inLeft != 0 && !p.ready {
			p.inLeft--
			p.dteOctet(p.in[p.inHead])
			p.inHead++
		}
	}
	return &p.txFrame
}

// txComplete tells that the frame is out: the next one can be
// collected in the same buffer.
func (p *pppSync) txComplete(*Frame) { p.ready = false }

// rxComplete takes a good frame from the line: to the DTE in the
// asynchronous framing, with its FCS. It is dropped while the DTE did
// not take all of the last one.
//
//   - f: the frame.
func (p *pppSync) rxComplete(f *Frame) {
	if p.outLeft != 0 && !p.pushOut() {
		p.link.logf("err: ppp: the DTE is busy: a frame of %d octets dropped.", f.count)
		return
	}
	if f.count > pppMaxFrame {
		p.link.logf("err: ppp: a frame of %d octets dropped.", f.count)
		return
	}
	n := 0
	put := func(c byte) {
		if c == flag || c == pppEsc || c < 0x20 {
			p.out[n] = pppEsc
			n++
			c ^= 0x20
		}
		p.out[n] = c
		n++
	}
	p.out[n] = flag
	n++
	d := f.buf[:f.count]
	for _, c := range d {
		put(c)
	}
	fcs := ^FCS16(d)
	put(byte(fcs))
	put(byte(fcs >> 8))
	p.out[n] = flag
	n++
	p.outHead, p.outLeft = 0, n
	if !p.pushOut() {
		p.link.pushPending = true
	}
}

// pushOut gives the frame for the DTE, as much as it takes. It returns
// true when the DTE has it all.
func (p *pppSync) pushOut() bool {
	for p.outLeft != 0 {
		w := p.link.writeChars(p.out[p.outHead : p.outHead+p.outLeft])
		if w <= 0 {
			return false
		}
		p.outHead += w
		p.outLeft -= w
	}
	p.link.pushPending = false
	return true
}
