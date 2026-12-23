// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// The link of USRobotics HST: the link that a Courier runs after the
// change to HST, a port of link/hst_link.cpp. It uses HDLC frames
// without an address. The first octet is the type of the frame:
//
//	04 ns <data>          data (64 octets at first, up to 224)
//	08 ns nr 08 <data>    data with an acknowledgement
//	05 nr 08              acknowledgement (RR)
//	03 nr 08              reject: send again from nr + 1
//	06 k 04               the back channel's side asks to turn the
//	                      channels around (k counts its asks)
//	06 k 3x               the forward channel's receiver asks for
//	                      rate x (ASL)
//	07 k                  ask k is granted
//	s<<4|8|l <data>       short data: s is the low 4 bits of N(S), l
//	                      (1 to 7) the octets of data
//
// Each side numbers its data frames from 1, modulo 256. nr is the last
// frame of the other side received in order (0: none yet). Both sides
// start with an RR of 0, and send one again while idle. The side on the
// back channel with data to send asks to turn the channels around. The
// side on the forward channel grants it when its frames are out and
// its DTE has nothing more, or when it sent 32 frames since it got the
// channel. Then both pumps turn (Owner.HSTTurn): the side that granted
// after the flags that follow its grant, the other side when it
// receives the grant. Rate changes (ASL) are not asked for or granted.
// Go back N with a window of 8. When nothing comes after our grant
// turned the channels, the remote did not get it: we turn them back.

// The limits of the link.
const (
	hstWin       = 8   // data frames outstanding
	hstInfo      = 64  // the largest information of our data frames
	hstRxInfo    = 256 // the largest that we take (a Courier's grow to 224)
	hstInfoSlots = hstWin + 1
	hstCtrlSlots = 8
	hstN2        = 10  // T1s with no answer
	hstBackRate  = 300 // the rate of the back channel in bit/s
	hstFwdLimit  = 32  // our data frames on the forward channel before a grant
)

// The types of the frames (the first octet).
const (
	hstREJ     = 0x03
	hstData    = 0x04
	hstRR      = 0x05
	hstAsk     = 0x06
	hstGrant   = 0x07
	hstDataAck = 0x08
	// hstAckTail is the octet after N(R) in an RR, a REJ and a data
	// frame with an acknowledgement (a Courier's is always 8).
	hstAckTail = 0x08
	// hstAskTurn is the code of an ask to turn the channels around
	// (the others are ASL's rates, 0x30 + the index of the rate).
	hstAskTurn = 0x04
)

// The states of the link.
const (
	hstIdle = iota
	hstWait // our RR is out, nothing from the remote yet
	hstUp   // the data phase
	hstDisc // we hung up
)

// hstLink is the link of HST. It is a framer of Hdlc.
type hstLink struct {
	link  *Link
	state int
	// vs is N(S) of our next new frame, va of our oldest
	// unacknowledged frame, vr the last frame of the remote received in
	// order.
	vs, va, vr byte
	ackDue     bool // an RR to send
	reject     bool // our REJ is outstanding
	asksLogged bool
	fwd        bool // we send the forward channel
	asked      bool // our ask to turn the channels is out
	askK       byte // the count of our asks
	grantK     int  // the ask of the remote to grant, -1 for none
	grantFrame *Frame
	turnWait   bool // our grant is out: we turn after its flags
	fwdFrames  int  // our data frames since we got the forward channel
	granted    bool // our last turn was the one of our grant
	heard      bool // a frame came since the last turn
	quiet      int  // timeouts since the last turn without a frame
	tries      int
	sent, next int // data frames: sent (unacknowledged) to next (to send)
	free       int // to free, in ring order
	ctrlTx     int // control frames: ctrlTx (to send) to ctrlFree
	ctrlFree   int
	info       [hstInfoSlots]Frame
	infoBuf    [hstInfoSlots][4 + hstInfo]byte
	ctrlFrame  [hstCtrlSlots]Frame
	ctrlBuf    [hstCtrlSlots][3]byte
	held       backlog
}

// hstDiff returns b - a modulo 256.
func hstDiff(b, a byte) int { return int(b - a) }

// init prepares a call over l: nothing heard, sent or held.
func (h *hstLink) init(l *Link) {
	*h = hstLink{link: l, vs: 1, va: 1, grantK: -1, fwd: !l.caller}
	for i := range h.info {
		h.info[i].buf = h.infoBuf[i][:]
	}
	for i := range h.ctrlFrame {
		h.ctrlFrame[i].buf = h.ctrlBuf[i][:]
	}
}

// start is the connection of the HST pump: our frames go to Hdlc, our
// first RR (of nothing), and T1 for the first frame of the remote.
func (h *hstLink) start() {
	l := h.link
	l.hdlc.setFramer(h, true)
	l.pushPending = false
	if l.caller {
		l.logf("hst: the link, calling end.")
	} else {
		l.logf("hst: the link, called end.")
	}
	h.state = hstWait
	h.ackDue = true
	h.tries = 0
	l.setTimer(h.t1Bits(), timerHst)
}

// disconnect is our hang-up. A Courier sends no frame for it (its
// carrier stops), thus we do not too: Released after 100 ms.
func (h *hstLink) disconnect() {
	h.state = hstDisc
	h.link.setTimer(h.rate()/10, timerHst)
}

// pushRest gives the received characters that the DTE did not take to
// it again. When it has all of them, the next frames are taken again.
func (h *hstLink) pushRest() {
	if h.state == hstUp && !h.held.empty() {
		h.held.push(h.link)
	}
}

// txPending tells that data frames are not sent yet or not
// acknowledged.
func (h *hstLink) txPending() bool { return h.sent != h.free }

// rate returns the rate of our side in bit/s, for the timers: the back
// channel's, or the forward channel's that XID agreed (else the rate of
// the pump).
func (h *hstLink) rate() int {
	if !h.fwd {
		return hstBackRate
	}
	r := h.link.hstBps
	if r == 0 {
		r = h.link.owner.TxRate()
	}
	if r <= 0 {
		return hstBackRate
	}
	return r
}

// t1Bits returns T1 in bits: 4 s (two of the longest frames of the
// remote on the back channel, and its delay), and the time of our
// longest frame.
func (h *hstLink) t1Bits() int { return 4*h.rate() + (4+hstInfo+4)*8 }

// idleBits returns the interval of the idle RR (a Courier's is about
// 1.5 s).
func (h *hstLink) idleBits() int { return h.rate() * 3 / 2 }

// timerRestart sets the timer for what is outstanding: T1 while data
// frames are, else the idle RR.
func (h *hstLink) timerRestart() {
	if h.sent != h.next {
		h.link.setTimer(h.t1Bits(), timerHst)
	} else {
		h.link.setTimer(h.idleBits(), timerHst)
	}
}

// timeout is the end of the timer. While we wait: our RR again
// (Released after N2). In the data phase: the outstanding frames again
// from the oldest (Released after N2 without an answer), else the idle
// RR. After our hang-up: Released.
func (h *hstLink) timeout() {
	l := h.link
	switch h.state {
	case hstIdle:
		return
	case hstDisc:
		h.release("by us")
		return
	case hstWait:
		if h.tries++; h.tries >= hstN2 {
			h.release("nothing from the remote")
			return
		}
		h.ackDue = true
		l.setTimer(h.t1Bits(), timerHst)
		return
	}
	if h.turnWait {
		h.turn()
		return
	}
	// Nothing heard since our grant turned the channels: the remote
	// did not get it, and still sends the back channel. We send the
	// forward channel again (the remote asks again).
	if h.granted && !h.heard {
		if h.quiet++; h.quiet >= 3 {
			l.logf("hst: nothing heard since our grant: the channels back.")
			h.turn()
			return
		}
	}
	// Our ask again, as a Courier does.
	if h.asked && !h.fwd {
		h.ctrl(hstAsk, h.askK, hstAskTurn, 2)
	}
	if h.sent == h.next {
		h.ackDue = true
		h.timerRestart()
		return
	}
	if h.tries++; h.tries > hstN2 {
		h.release("no answer")
		return
	}
	l.stats.Timeouts++
	h.goBack()
	h.ackDue = true
	l.setTimer(h.t1Bits(), timerHst)
}

// up is the first frame of the remote: data can flow.
func (h *hstLink) up() {
	h.state = hstUp
	h.tries = 0
	h.link.logf("hst: connected.")
	h.timerRestart()
	h.link.status(Up)
}

// granting tells that the side on the forward channel, asked to turn
// the channels around, grants it now: its DTE has nothing more, or it
// had the channel for hstFwdLimit frames (no new frames then).
func (h *hstLink) granting() bool {
	return h.fwd && h.grantK >= 0 && (h.link.owner.TxBuffered() <= 0 || h.fwdFrames >= hstFwdLimit)
}

// grantReady tells that the grant can go: our frames are all out (none
// waits to go, and no control frame).
func (h *hstLink) grantReady() bool {
	return h.granting() && h.grantFrame == nil && h.next == h.free && h.ctrlTx == h.ctrlFree
}

// turn turns the channels around: the pump is told, our side becomes
// the other one, and an RR goes first on the new channel.
func (h *hstLink) turn() {
	h.granted = h.fwd && h.grantFrame != nil
	h.heard = false
	h.quiet = 0
	h.fwd = !h.fwd
	h.asked, h.turnWait = false, false
	h.grantK = -1
	h.grantFrame = nil
	h.fwdFrames = 0
	h.ackDue = true
	h.reject = false
	side := "back"
	if h.fwd {
		side = "forward"
	}
	h.link.logf("hst: the channels turn around: we send the %s channel.", side)
	h.link.owner.HSTTurn()
	h.tries = 0
	h.timerRestart()
}

// release ends the link: Released.
//
//   - why: the reason, for the log.
func (h *hstLink) release(why string) {
	h.state = hstIdle
	h.link.setTimer(0, timerNone)
	h.link.logf("hst: released (%s).", why)
	h.link.status(Released)
}

// ctrl queues a control frame. It is dropped when the ring is full.
//
//   - typ: the type of the frame.
//   - a, b: the octets after the type.
//   - n: the octets of a and b to send (1 or 2).
func (h *hstLink) ctrl(typ, a, b byte, n int) {
	nf := (h.ctrlFree + 1) % hstCtrlSlots
	if nf == h.ctrlTx {
		h.link.logf("err: hst: control queue full: frame dropped.")
		return
	}
	f := &h.ctrlFrame[h.ctrlFree]
	f.buf[0], f.buf[1], f.buf[2] = typ, a, b
	f.size = 1 + n
	h.ctrlFree = nf
}

// txInfo tells whether a data frame can go: one waits to go (again,
// after a go back), or fewer than hstWin are outstanding and one is
// filled now with the characters of the DTE (N(S) is V(S), which
// advances).
func (h *hstLink) txInfo() bool {
	if h.next != h.free {
		return true
	}
	if hstDiff(h.vs, h.va) >= hstWin {
		return false
	}
	f := &h.info[h.free]
	n := h.link.readChars(f.buf[2 : 2+hstInfo])
	if n <= 0 {
		return false
	}
	f.buf[0], f.buf[1] = hstData, h.vs
	f.size = 2 + n
	h.vs++
	h.free = (h.free + 1) % hstInfoSlots
	return true
}

// nextTxFrame returns the next frame for the framer: a control frame
// that waits, else an RR that is due (with V(R) now), else in the data
// phase a data frame if one can go (T1 starts for it); nil for flags.
func (h *hstLink) nextTxFrame() *Frame {
	if h.ackDue && h.state != hstIdle && h.state != hstDisc {
		h.ackDue = false
		h.ctrl(hstRR, h.vr, hstAckTail, 2)
	}
	if h.state == hstUp && !h.fwd && !h.asked && (h.next != h.free || h.link.owner.TxBuffered() > 0) {
		h.asked = true
		h.askK++
		h.ctrl(hstAsk, h.askK, hstAskTurn, 2)
	}
	if h.state == hstUp && h.grantReady() {
		h.grantFrame = &h.ctrlFrame[h.ctrlFree]
		h.ctrl(hstGrant, byte(h.grantK), 0, 1)
	}
	if h.ctrlTx != h.ctrlFree {
		f := &h.ctrlFrame[h.ctrlTx]
		h.ctrlTx = (h.ctrlTx + 1) % hstCtrlSlots
		return f
	}
	if h.state != hstUp || h.turnWait || (h.granting() && h.next == h.free) || !h.txInfo() {
		return nil
	}
	if h.fwd {
		h.fwdFrames++
	} else if h.asked {
		// Our ask again before each data frame while it is not
		// granted, as a Courier does: the first can come before the
		// receiver of the remote is up.
		h.ctrl(hstAsk, h.askK, hstAskTurn, 2)
	}
	first := h.sent == h.next
	f := &h.info[h.next]
	h.next = (h.next + 1) % hstInfoSlots
	if first {
		h.tries = 0
		h.link.setTimer(h.t1Bits(), timerHst)
	}
	return f
}

// txComplete tells that the frame f is out. After our grant, the
// channels turn when the flags after it are out too (50 ms of them: the
// receiver of the remote decides with a delay). Data frames are freed
// by their acknowledgement.
func (h *hstLink) txComplete(f *Frame) {
	if f == h.grantFrame && !h.turnWait {
		h.turnWait = true
		h.link.setTimer(h.rate()/20+8, timerHst)
	}
}

// ack takes the acknowledgement of our frames up to nr: they are freed
// (with those that wait to go again), and T1 starts again for the rest.
// An nr after what we sent is noise.
func (h *hstLink) ack(nr byte) {
	n := hstDiff(nr+1, h.va)
	if n == 0 {
		return
	}
	if n > hstDiff(h.vs, h.va) {
		h.link.logf("err: hst: N(R) %d past V(S) %d (V(A) %d): ignored.", nr, h.vs, h.va)
		h.link.stats.RxErrors++
		return
	}
	waiting := (h.next - h.sent + hstInfoSlots) % hstInfoSlots
	h.sent = (h.sent + n) % hstInfoSlots
	if waiting < n {
		h.next = h.sent
	}
	h.va = nr + 1
	h.tries = 0
	h.timerRestart()
}

// goBack sends the outstanding frames again from the oldest.
func (h *hstLink) goBack() {
	h.link.stats.TxAgain += uint32((h.next - h.sent + hstInfoSlots) % hstInfoSlots)
	h.next = h.sent
}

// rxInfo takes the information of a data frame. The next frame in
// order goes to the DTE (dropped, not acknowledged, while the DTE did
// not take the last one), and an RR follows. An old frame gets an RR
// again. A frame after a gap gets a REJ, once until the next frame in
// order comes.
//
//   - d: the information.
//   - ns: N(S) of the frame.
func (h *hstLink) rxInfo(d []byte, ns byte) {
	if ns == h.vr+1 {
		if !h.held.empty() {
			return
		}
		if len(d) > 0 {
			h.held.deliver(h.link, d)
		}
		h.vr = ns
		h.reject = false
		h.ackDue = true
		return
	}
	if hstDiff(h.vr, ns) < 128 {
		h.ackDue = true
		return
	}
	if !h.reject {
		h.reject = true
		h.link.stats.Naks++
		h.ctrl(hstREJ, h.vr, hstAckTail, 2)
	}
}

// rxComplete takes a good frame from Hdlc. The first frame of the
// remote puts the link up. Then by its type (a frame that is too short
// is dropped): data (short too), an RR, a REJ (our frames from its N(R)
// + 1 again), the ask of the remote to turn the channels (granted when
// our frames are out) or for another rate (not granted), and its grant
// of our ask (the channels turn).
func (h *hstLink) rxComplete(f *Frame) {
	if h.state == hstIdle || h.state == hstDisc || f.count < 2 {
		return
	}
	h.heard = true
	if h.state == hstWait {
		h.up()
	}
	b := f.buf[:f.count]
	n := len(b)
	switch b[0] {
	case hstData:
		if n-2 <= hstRxInfo {
			h.rxInfo(b[2:], b[1])
			return
		}
	case hstDataAck:
		if n >= 4 && n-4 <= hstRxInfo {
			h.ack(b[2])
			h.rxInfo(b[4:], b[1])
			return
		}
	case hstRR:
		h.ack(b[1])
		return
	case hstREJ:
		h.ack(b[1])
		h.goBack()
		h.link.stats.Naks++
		return
	case hstAsk:
		if n > 2 && b[2] == hstAskTurn {
			if h.fwd && h.grantFrame == nil {
				h.grantK = int(b[1])
			}
			return
		}
		if !h.asksLogged {
			h.asksLogged = true
			code := byte(0)
			if n > 2 {
				code = b[2]
			}
			h.link.logf("hst: the remote asks for another rate (0x%02x): not granted.", code)
		}
		return
	case hstGrant:
		if !h.fwd && h.asked && b[1] == h.askK {
			h.turn()
		}
		return
	default:
		if b[0]&0x08 != 0 && int(b[0]&0x07) == n-1 {
			// Short data: N(S) is the nearest to V(R) + 1 with
			// these low bits.
			next := h.vr + 1
			d := int((b[0]>>4 - next&15) & 15)
			if d >= 8 {
				d -= 16
			}
			h.rxInfo(b[1:], next+byte(d))
			return
		}
	}
	h.link.logf("err: hst: frame of %d octets (type 0x%02x) dropped.", n, b[0])
}
