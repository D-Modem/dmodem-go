// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// lapb is the acknowledged link layer of ISDN data calls on a
// B-channel: X.75 SLP (LAPB, basic mode, CAPI's B2 protocol 0) and
// V.120 (the frames of LAPD in extended mode with the terminal adaption
// header of V.120, CAPI's B2 protocol 9).
//
// X.75 has a window of 7 frames, REJ recovery, T1 of 1 s counted in
// transmitted bits and N2 of 4 tries. An error that a retransmission
// cannot correct gives an FRMR (X.75 2.3.4.10) and the frame rejection
// condition until the remote resets the link. The calling end sends
// its commands at address B (0x01) and the called end at A (0x03). The
// calling end sends the SABM.
//
// V.120 uses the same procedures modulo 128 with SABME and the two
// octet address of Q.921: logical link 256, every command with C/R 0.
// Each I frame starts with the terminal adaption header 0x83.
//
// Control frames (S and U) wait in a ring of their own and go out
// first. I frames are filled with the characters of the DTE only when
// one can go out, and stay in their ring until the remote acknowledges
// them.
type lapb struct {
	link    *Link
	v120    bool
	tag     string
	mask    byte // the sequence modulus less 1: 7 basic, 127 extended
	alen    int  // the octets of the address
	infoAt  int  // where the information of our I frames starts
	sabm    byte // SABM or SABME
	state   int
	reject  bool // a REJ of ours is outstanding
	busy    bool // we cannot take more
	peerBsy bool
	heard   bool // a frame came from the remote
	discard bool // I frames were dropped while busy
	frmr    bool // the frame rejection condition
	frmrInf [3]byte
	nrSent  byte // the last N(R) that we sent
	cmdAddr [2]byte
	rspAddr [2]byte
	vs      byte
	va      byte
	vr      byte
	tries   int
	// The I frames: from sent (not acknowledged) over next (to send)
	// to free, in ring order. The control frames: from ctrlTx to
	// ctrlFree.
	sent, next, free int
	ctrlTx, ctrlFree int
	info             [lapbInfoFrames]Frame
	infoBuf          [lapbInfoFrames][lapbHeadMax + lapbTxInfo]byte
	ctrlF            [lapbCtrlFrames]Frame
	ctrlBuf          [lapbCtrlFrames][5]byte
	held             backlog
	z                zdesLink // the encryption of ZyXEL (lapbzdes.go)
}

// The limits of X.75 and V.120.
const (
	lapbWin        = 7    // k
	lapbTxInfo     = 256  // the largest information field that we send
	lapbRxInfo     = 2048 // the largest that we take (N1 of CAPI and isdn4linux)
	lapbInfoFrames = lapbWin + 1
	lapbCtrlFrames = 8
	lapbN2         = 4
	lapbHeadMax    = 2 + 2 + 1 // the largest address, control field and header
	lapbT1NoRate   = 64000     // T1 when the rate is not known: a 64 kbit/s B-channel
)

// The states of the link.
const (
	lapbIdle = iota
	lapbEstab
	lapbData
	lapbDisc
)

// The addresses of X.75 (2.4.2): B (0x01) for the commands of the
// calling end and the responses of the called end, A (0x03) for the
// others. The address octets of logical link 256 of V.120 with C/R 0
// and 1, and its terminal adaption header (E 1, BR 0, C2 C1 0, B and
// F 1).
const (
	addrA      = 0x03
	addrB      = 0x01
	v120Header = 0x83
)

var (
	v120Lli0 = [2]byte{0x08, 0x01}
	v120Lli1 = [2]byte{0x0a, 0x01}
)

// The control octets of LAPM (lapm.go) serve here too, with SABM, the
// P/F bit of basic mode (pf) and that of the second octet of extended
// mode.
const (
	uSABM = 0x2f
	pfExt = 0x01
)

// The W, X, Y and Z bits of an FRMR (X.75 Table 12): the control field
// is not defined, an information field is not permitted, the
// information field is too long, N(R) is not valid.
const (
	frW = 0x01
	frX = 0x02
	frY = 0x04
	frZ = 0x08
)

// init prepares a call over l with the frames of X.75 or V.120:
// disconnected, the addresses of our end, the rings empty.
//
//   - l: the link.
//   - v120: V.120 in place of X.75.
func (b *lapb) init(l *Link, v120 bool) {
	*b = lapb{link: l, v120: v120, held: b.held}
	b.z.init(l.asked.ZDES)
	if v120 {
		b.tag, b.mask, b.alen, b.infoAt, b.sabm = "v120", 127, 2, 2+2+1, uSABME
		b.cmdAddr, b.rspAddr = v120Lli0, v120Lli1
	} else {
		b.tag, b.mask, b.alen, b.infoAt, b.sabm = "x75", 7, 1, 2, uSABM
		b.cmdAddr[0], b.rspAddr[0] = addrA, addrB
		if l.caller {
			b.cmdAddr[0], b.rspAddr[0] = addrB, addrA
		}
	}
	for i := range b.info {
		b.info[i].buf = b.infoBuf[i][:]
	}
	for i := range b.ctrlF {
		b.ctrlF[i].buf = b.ctrlBuf[i][:]
	}
	b.held.clear()
}

// start is the link up at the bit level: our frames to the HDLC
// framer. The calling end sets the link up at once. The called end
// waits for the SABM, and sends its own if none comes in 4 T1.
func (b *lapb) start() {
	b.link.hdlc.setFramer(b, true)
	b.link.pushPending = false
	if b.link.caller {
		b.establish()
		return
	}
	b.tries = 0
	b.link.setTimer(4*b.t1Bits(), timerT1)
}

// disconnect is our hang-up: DISC (which ends the frame rejection
// condition), and T1 for its answer.
func (b *lapb) disconnect() {
	b.state = lapbDisc
	b.frmr = false
	b.ctrl(b.cmdAddr[:], uDISC|pf, nil)
	b.timerStart()
}

// pushRest gives the held characters to the DTE again. When it has them
// all, our receiver is not busy: an RR tells it, or a REJ when I frames
// were dropped while busy (X.75 2.4.5.8). No S frame goes in the frame
// rejection condition.
func (b *lapb) pushRest() {
	if b.state != lapbData || b.held.empty() || !b.held.push(b.link) {
		return
	}
	b.busy = false
	switch {
	case b.frmr:
	case b.discard:
		b.discard = false
		b.reject = true
		b.super(b.cmdAddr[:], sREJ, false)
	default:
		b.super(b.cmdAddr[:], sRR, false)
	}
}

// txPending tells that I frames are not sent or not acknowledged.
func (b *lapb) txPending() bool { return b.sent != b.free }

// seq returns n modulo 8 or 128.
func (b *lapb) seq(n byte) byte { return n & b.mask }

// seqDiff returns x - y modulo 8 or 128.
func (b *lapb) seqDiff(x, y byte) int { return int((x - y) & b.mask) }

// reset is the sequence reset: V(S), V(A) and V(R) 0, neither side
// busy, no frame rejection condition, the I frames dropped.
func (b *lapb) reset() {
	b.vs, b.va, b.vr, b.nrSent = 0, 0, 0, 0
	b.reject, b.busy, b.peerBsy, b.discard, b.frmr = false, false, false, false, false
	b.sent, b.next, b.free = 0, 0, 0
	b.z.wait, b.z.on = false, false
}

// connect starts the data phase (again).
func (b *lapb) connect() {
	b.reset()
	b.state = lapbData
	b.timerStop()
	b.link.logf("%s: connected.", b.tag)
	b.link.status(Up)
	b.zdesStart()
}

// establish sets the link up from our end: SABM, and T1 for the UA.
func (b *lapb) establish() {
	b.reset()
	b.state = lapbEstab
	b.ctrl(b.cmdAddr[:], b.sabm|pf, nil)
	b.timerStart()
}

// release is the link down: disconnected, Released.
//
//   - why: the reason for the log.
func (b *lapb) release(why string) {
	b.reset()
	b.state = lapbIdle
	b.timerStop()
	b.link.logf("%s: released (%s).", b.tag, why)
	b.link.status(Released)
}

// t1Bits returns T1 in bits: 1 s at the rate of the pump, and the time
// of our longest frame and two of the longest of the remote before the
// answer.
func (b *lapb) t1Bits() int {
	rate := b.link.owner.TxRate()
	if rate == 0 {
		rate = lapbT1NoRate
	}
	return rate + (lapbTxInfo+2*lapbRxInfo+24)*8
}

// timerStart starts T1 again, with the tries from 0.
func (b *lapb) timerStart() {
	b.tries = 0
	b.link.setTimer(b.t1Bits(), timerT1)
}

// timerStop stops T1.
func (b *lapb) timerStop() {
	b.tries = 0
	b.link.setTimer(0, timerNone)
}

// t1Timeout is T1 run out. The called end that heard nothing sets the
// link up itself. Below N2 tries the frame that waits for an answer
// goes again (SABM, DISC, our FRMR, or a poll in the data phase). At N2
// the link is down, or in the data phase it is set up again (X.75
// 2.4.5.9, 2.4.8.3).
func (b *lapb) t1Timeout() {
	if b.state == lapbIdle {
		b.tries = 0
		if !b.heard {
			b.link.logf("%s: no SABM from the caller: ours.", b.tag)
			b.establish()
		}
		return
	}
	if b.tries < lapbN2 {
		b.tries++
		switch {
		case b.state == lapbEstab:
			b.ctrl(b.cmdAddr[:], b.sabm|pf, nil)
		case b.state == lapbDisc:
			b.ctrl(b.cmdAddr[:], uDISC|pf, nil)
		case b.frmr:
			b.frmrSend(false)
		case b.z.wait:
			b.zdesXID(true)
		case b.busy:
			b.super(b.cmdAddr[:], sRNR, true)
		default:
			b.super(b.cmdAddr[:], sRR, true)
		}
		b.link.setTimer(b.t1Bits(), timerT1)
		return
	}
	switch b.state {
	case lapbEstab:
		b.release("no answer to SABM")
	case lapbDisc:
		b.release("no answer to DISC")
	case lapbData:
		if b.z.wait {
			b.link.logf("%s: no answer to XID.", b.tag)
			b.zdesAgree()
			return
		}
		if b.frmr {
			b.link.logf("%s: no reset after our FRMR: link reset.", b.tag)
		} else {
			b.link.logf("%s: no answer to %d polls: link reset.", b.tag, lapbN2)
		}
		b.establish()
	}
}

// ctrl queues a control frame. It is dropped when the ring is full.
//
//   - addr: the address.
//   - c: the control octet.
//   - ext: the octets after it (the second control octet of an S
//     frame in extended mode, the information field of an FRMR).
func (b *lapb) ctrl(addr []byte, c byte, ext []byte) {
	nf := (b.ctrlFree + 1) % lapbCtrlFrames
	if nf == b.ctrlTx {
		b.link.logf("err: %s: control queue full: frame dropped.", b.tag)
		return
	}
	f := &b.ctrlF[b.ctrlFree]
	n := copy(f.buf, addr[:b.alen])
	f.buf[n] = c
	n += 1 + copy(f.buf[n+1:], ext)
	f.size = n
	b.ctrlFree = nf
}

// super queues an S frame with N(R) = V(R).
//
//   - addr: the address.
//   - fn: the function (sRR, sRNR, sREJ).
//   - poll: the P/F bit.
func (b *lapb) super(addr []byte, fn byte, poll bool) {
	b.nrSent = b.vr
	if b.mask == 7 {
		c := b.vr<<5 | fn
		if poll {
			c |= pf
		}
		b.ctrl(addr, c, nil)
		return
	}
	c2 := b.vr << 1
	if poll {
		c2 |= pfExt
	}
	b.ctrl(addr, fn, []byte{c2})
}

// frameReject is the frame rejection condition of X.75 (2.3.5.4) for a
// frame that a retransmission cannot correct: our FRMR (F 1 for a
// command with P 1), and T1 for the reset of the remote. Only in the
// data phase of X.75: else (and in V.120) the frame is dropped.
//
//   - f: the frame.
//   - cmd: f is a command.
//   - why: the W, X, Y and Z bits.
func (b *lapb) frameReject(f *Frame, cmd bool, why byte) {
	if b.v120 || b.state != lapbData {
		return
	}
	c := f.buf[b.alen]
	cr := byte(0x10)
	if cmd {
		cr = 0
	}
	b.frmrInf = [3]byte{c, b.vs<<1 | cr | b.vr<<5, why}
	b.link.logf("err: %s: FRMR for 0x%02x (W%d X%d Y%d Z%d).", b.tag, c,
		why&frW, why&frX>>1, why&frY>>2, why&frZ>>3)
	b.frmr = true
	b.frmrSend(cmd && c&pf != 0)
	b.timerStart()
}

// frmrSend queues our FRMR (again) with the same information field.
//
//   - fin: the F bit.
func (b *lapb) frmrSend(fin bool) {
	c := byte(uFRMR)
	if fin {
		c |= pf
	}
	b.ctrl(b.rspAddr[:], c, b.frmrInf[:])
}

// txInfo tells that an I frame can go: the remote is not busy, fewer
// than k are outstanding, and one waits to go (again, after a go back)
// or is filled now with the characters of the DTE.
func (b *lapb) txInfo() bool {
	if b.z.wait || b.peerBsy || b.seqDiff(b.vs, b.va) >= lapbWin {
		return false
	}
	if b.next != b.free {
		return true
	}
	f := &b.info[b.free]
	n := b.link.readChars(f.buf[b.infoAt : b.infoAt+lapbTxInfo])
	if n <= 0 {
		return false
	}
	f.size = b.infoAt + n
	if b.z.on {
		b.z.tx.run(f.buf[b.infoAt:f.size], false)
	}
	b.free = (b.free + 1) % lapbInfoFrames
	return true
}

// nextTxFrame returns the next frame for the framer: a control frame
// that waits, else in the data phase an I frame if one can go (N(S) =
// V(S), which advances; N(R) = V(R)), with T1 started if it does not
// run. It returns nil for flags.
func (b *lapb) nextTxFrame() *Frame {
	if b.ctrlTx != b.ctrlFree {
		f := &b.ctrlF[b.ctrlTx]
		b.ctrlTx = (b.ctrlTx + 1) % lapbCtrlFrames
		return f
	}
	if f := b.z.nextXID(); f != nil {
		return f
	}
	if b.state != lapbData || b.frmr || !b.txInfo() {
		return nil
	}
	f := &b.info[b.next]
	copy(f.buf, b.cmdAddr[:b.alen])
	if b.mask == 7 {
		f.buf[b.alen] = b.vr<<5 | b.vs<<1
	} else {
		f.buf[b.alen], f.buf[b.alen+1] = b.vs<<1, b.vr<<1
	}
	if b.v120 {
		f.buf[b.infoAt-1] = v120Header
	}
	b.nrSent = b.vr
	b.vs = b.seq(b.vs + 1)
	b.next = (b.next + 1) % lapbInfoFrames
	if b.link.timer == 0 {
		b.timerStart()
	}
	return f
}

// txComplete tells that a frame is out. I frames are freed by their
// acknowledgement.
func (b *lapb) txComplete(*Frame) {}

// nrOK tells that the remote can send nr: from V(A) to the last N(S)
// that we sent. Else the error is logged and counted.
//
//   - nr: the N(R) of a received frame.
func (b *lapb) nrOK(nr byte) bool {
	// Each I frame in the ring went out at least once, also those that
	// wait to go again after a go back (2.3.4.10).
	sent := (b.free - b.sent + lapbInfoFrames) % lapbInfoFrames
	if b.seqDiff(nr, b.va) <= max(b.seqDiff(b.vs, b.va), sent) {
		return true
	}
	b.link.logf("err: %s: N(R) %d past V(S) %d (V(A) %d): ignored.", b.tag, nr, b.vs, b.va)
	b.link.stats.RxErrors++
	return false
}

// ack frees our I frames up to N(R) - 1 (also those that wait to go
// again after a go back). Out of timer recovery T1 stops when some
// were acknowledged, and runs on while others are outstanding.
//
//   - nr: the N(R) of a received frame.
func (b *lapb) ack(nr byte) {
	n := b.seqDiff(nr, b.va)
	out := b.seqDiff(b.vs, b.va)
	b.sent = (b.sent + n) % lapbInfoFrames
	b.va = nr
	if n > out {
		b.vs = b.va
		b.next = b.sent
	}
	if n != 0 && b.tries == 0 && b.state == lapbData {
		b.timerStop()
		if b.vs != b.va {
			b.timerStart()
		}
	}
}

// goBack sends the outstanding I frames again from the oldest.
func (b *lapb) goBack() {
	n := b.seqDiff(b.vs, b.va)
	b.vs = b.va
	b.next = b.sent
	b.link.stats.TxAgain += uint32(n)
}

// parse reads the control field of a frame (one octet in basic mode,
// two in extended mode). It returns false (logged) for a frame too
// short for it.
//
//   - f: the frame.
//
// It returns the function of an S frame, the N(S) of an I frame, N(R)
// and P/F.
func (b *lapb) parse(f *Frame) (fn, ns, nr byte, poll, ok bool) {
	c := f.buf[b.alen]
	if b.mask == 7 {
		return c & 0x0f, c >> 1 & 7, c >> 5, c&pf != 0, true
	}
	if f.count < b.alen+2 {
		b.link.logf("err: %s: frame of %d octets: no N(R).", b.tag, f.count)
		return 0, 0, 0, false, false
	}
	c2 := f.buf[b.alen+1]
	return c, c >> 1, c2 >> 1, c2&pfExt != 0, true
}

// ctrlLen returns the octets of the control field.
func (b *lapb) ctrlLen() int {
	if b.mask == 7 {
		return 1
	}
	return 2
}

// rxInfo takes an I frame in the data phase. An N(R) that is not valid
// gives the FRMR of X.75. The frame is dropped while we are busy (a
// REJ when the busy condition ends) or out of sequence (one REJ until
// the frame comes). In X.75 an N(S) past the window that we gave gives
// an FRMR. Else its information goes to the DTE (the rest is held, and
// our receiver is busy), V(R) advances, and an RR goes unless an I
// frame of ours acknowledges it.
//
//   - f: the frame.
//   - poll: its P bit.
func (b *lapb) rxInfo(f *Frame, poll bool) {
	_, ns, nr, _, ok := b.parse(f)
	if !ok {
		return
	}
	if !b.nrOK(nr) {
		b.frameReject(f, true, frZ)
		return
	}
	b.ack(nr)
	if b.busy {
		b.discard = true
		if poll {
			b.super(b.rspAddr[:], sRNR, true)
		}
		return
	}
	// (before the options of the remote: dropped, the remote sends it
	// again)
	if b.z.wait {
		return
	}
	if !b.v120 && ns == b.vr && b.seqDiff(b.vr, b.nrSent) >= lapbWin {
		b.link.logf("err: %s: N(S) %d past our window.", b.tag, ns)
		b.frameReject(f, true, frW)
		return
	}
	if ns != b.vr {
		if !b.reject {
			b.reject = true
			b.super(b.rspAddr[:], sREJ, poll)
		} else if poll {
			b.super(b.rspAddr[:], sRR, true)
		}
		return
	}
	b.reject = false
	// The information: after the control field, and in V.120 after the
	// terminal adaption header (its octets up to the one with E 1).
	at := b.alen + b.ctrlLen()
	if b.v120 {
		for at < f.count && f.buf[at]&0x80 == 0 {
			at++
		}
		at++
	}
	if at < f.count && b.z.on {
		b.z.rx.run(f.buf[at:f.count], true)
	}
	if at < f.count && b.held.deliver(b.link, f.buf[at:f.count]) {
		b.busy = true
	}
	b.vr = b.seq(b.vr + 1)
	if b.busy {
		b.super(b.rspAddr[:], sRNR, poll)
	} else if poll || b.peerBsy || !b.txInfo() {
		b.super(b.rspAddr[:], sRR, poll)
	}
}

// rxSuper takes an S frame in the data phase. RR and REJ clear the busy
// condition of the remote, RNR sets it, and all acknowledge. A REJ (out
// of timer recovery) or a final response in timer recovery sends the
// outstanding frames again. A poll gets the state of our receiver.
//
//   - f: the frame.
//   - cmd: f is a command.
func (b *lapb) rxSuper(f *Frame, cmd bool) {
	fn, _, nr, poll, ok := b.parse(f)
	if !ok {
		return
	}
	if !b.nrOK(nr) {
		b.frameReject(f, cmd, frZ)
		return
	}
	switch fn {
	case sRR, sREJ:
		b.peerBsy = false
	case sRNR:
		b.peerBsy = true
	default:
		b.link.logf("err: %s: unknown S frame 0x%02x.", b.tag, f.buf[b.alen])
		b.frameReject(f, cmd, frW)
		return
	}
	b.ack(nr)
	switch {
	case !cmd && poll && b.tries != 0:
		// the end of timer recovery
		b.goBack()
		b.timerStop()
		if b.peerBsy {
			b.timerStart()
		}
	case fn == sREJ && b.tries == 0:
		b.goBack()
		b.timerStop()
	case fn == sRNR && b.link.timer == 0:
		// the polls go on while the remote is busy
		b.timerStart()
	}
	if cmd && poll {
		r := byte(sRR)
		if b.busy {
			r = sRNR
		}
		b.super(b.rspAddr[:], r, true)
	}
}

// rxUnnum takes a U frame. The SABM of our mode (SABME in V.120) sets
// the link up (again); DISC releases it (a DM while disconnected); UA
// ends our set-up or release; DM ends the link; FRMR sets it up again;
// the set-up of the other mode gets a DM. A SABM and a DISC that cross
// give a DM and the disconnected phase; two SABMs that cross give a UA
// each and the data phase on the UA (X.75 2.4.4.5). While disconnected
// another command with P 1 gets a DM (2.4.4.4.1). In the data phase of
// X.75 an unknown U frame, or one with an information field, gets an
// FRMR. XID is the exchange of the ZyXEL encryption.
//
//   - f: the frame.
//   - cmd: f is a command.
func (b *lapb) rxUnnum(f *Frame, cmd bool) {
	c := f.buf[b.alen]
	pfBit := c & pf
	t := c &^ pf
	if t == uXID {
		b.zdesRxXID(f, cmd)
		return
	}
	if !b.v120 && t != uFRMR && f.count != b.alen+1 {
		b.link.logf("err: %s: U frame 0x%02x of %d octets.", b.tag, c, f.count)
		b.frameReject(f, cmd, frW|frX)
		return
	}
	rsp := b.rspAddr[:]
	if cmd {
		switch {
		case t == uSABM || t == uSABME:
			switch {
			case t != b.sabm:
				b.ctrl(rsp, uDM|pfBit, nil)
			case b.state == lapbDisc:
				b.ctrl(rsp, uDM|pfBit, nil)
				b.release("SABM and DISC crossed")
			case b.state == lapbEstab:
				b.ctrl(rsp, uUA|pfBit, nil)
				b.link.logf("%s: SABMs crossed.", b.tag)
			default:
				b.ctrl(rsp, uUA|pfBit, nil)
				b.connect()
			}
		case t == uDISC:
			switch b.state {
			case lapbIdle:
				b.ctrl(rsp, uDM|pfBit, nil)
			case lapbEstab:
				b.ctrl(rsp, uDM|pfBit, nil)
				b.release("SABM and DISC crossed")
			default:
				b.ctrl(rsp, uUA|pfBit, nil)
				b.release("by the remote")
			}
		case b.state == lapbIdle:
			if pfBit != 0 {
				b.ctrl(rsp, uDM|pf, nil)
			}
		default:
			b.link.logf("%s: U command 0x%02x ignored.", b.tag, c)
			b.frameReject(f, cmd, frW)
		}
		return
	}
	switch t {
	case uUA:
		switch b.state {
		case lapbEstab:
			b.connect()
		case lapbDisc:
			b.release("by us")
		}
	case uDM:
		// (a DM that asks for a SABM while ours is out is ignored)
		if b.state != lapbIdle && (b.state != lapbEstab || pfBit != 0) {
			b.release("DM")
		}
	case uFRMR:
		if f.count >= b.alen+4 {
			b.link.logf("err: %s: FRMR %02x %02x %02x: set up again.", b.tag,
				f.buf[b.alen+1], f.buf[b.alen+2], f.buf[b.alen+3])
		} else {
			b.link.logf("err: %s: FRMR: set up again.", b.tag)
		}
		if b.state == lapbData {
			b.establish()
		}
	default:
		b.link.logf("%s: U response 0x%02x ignored.", b.tag, c)
		b.frameReject(f, cmd, frW)
	}
}

// rxComplete takes a good frame from the framer. A frame at neither of
// our addresses, or too short, is dropped. I and S frames count only in
// the data phase (a poll while disconnected gets a DM); U frames count
// in every state. In X.75 the commands of the remote come at our
// response address. In the frame rejection condition of X.75 only a
// SABM, a DISC or an FRMR is taken, and each other frame gets our FRMR
// again (2.4.8.3). An I frame with too long an information field, an I
// frame as a response, or an S frame of the wrong length gets an FRMR
// (in V.120 it is dropped).
//
//   - f: the frame.
func (b *lapb) rxComplete(f *Frame) {
	if f.count <= b.alen {
		b.link.logf("err: %s: frame of %d octets dropped.", b.tag, f.count)
		return
	}
	atRsp := string(f.buf[:b.alen]) == string(b.rspAddr[:b.alen])
	atCmd := string(f.buf[:b.alen]) == string(b.cmdAddr[:b.alen])
	if !atRsp && !atCmd {
		b.link.logf("err: %s: frame of %d octets at 0x%02x dropped.", b.tag, f.count, f.buf[0])
		return
	}
	b.heard = true
	// X.75: the commands of the remote have the address of our
	// responses. V.120: every command has C/R 0, as ours.
	cmd := atRsp
	if b.v120 {
		cmd = atCmd
	}
	c := f.buf[b.alen]
	if b.frmr {
		t := c &^ pf
		reset := c&3 == 3 && (cmd && (t == b.sabm || t == uDISC) || !cmd && t == uFRMR)
		if !reset {
			b.frmrSend(cmd && c&pf != 0)
			return
		}
	}
	if c&3 == 3 {
		b.rxUnnum(f, cmd)
		return
	}
	_, _, _, poll, ok := b.parse(f)
	if !ok {
		return
	}
	if b.state != lapbData {
		if b.state == lapbIdle && cmd && poll {
			b.ctrl(b.rspAddr[:], uDM|pf, nil)
		}
		return
	}
	head := b.alen + b.ctrlLen()
	if c&1 == 0 {
		if b.v120 {
			head++
		}
		if f.count-head > lapbRxInfo {
			b.link.logf("err: %s: I frame of %d octets dropped.", b.tag, f.count-head)
			b.frameReject(f, cmd, frY)
			return
		}
		if cmd {
			b.rxInfo(f, poll)
		} else {
			b.frameReject(f, cmd, frW)
		}
		return
	}
	if f.count != head {
		b.link.logf("err: %s: S frame of %d octets.", b.tag, f.count)
		b.frameReject(f, cmd, frW|frX)
		return
	}
	b.rxSuper(f, cmd)
}
