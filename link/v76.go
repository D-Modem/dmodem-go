// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"github.com/D-Modem/dmodem-go/g729"
	"github.com/D-Modem/dmodem-go/link/h245"
)

// This file is the multiplexer of V.76 and the control of its DLCs by
// V.75, for the data and voice channels of DSVD (V.70).
//
// V.76 shares one HDLC link among data link connections (DLCs). The
// DLCI in the address octet of a frame tells its DLC. A DLC in error
// recovery mode (ERM) is the LAPM of V.42 with that DLCI. A DLC in
// unacknowledged mode (UNERM) has UI frames. V.75 opens a DLC with its
// SABME, which has the OpenLogicalChannel of H.245 in its information
// field. A UA with OpenLogicalChannelAck or a DM with
// OpenLogicalChannelReject answers it. The DISC that ends a DLC has
// CloseLogicalChannel.
//
// Here the data channel is one DLC (ERM, the characters of the DTE,
// the lapm of the Link). The initiator (the station that V.8 bis
// chose) opens it on DLCI 0 after the flags of V.76. The responder
// takes the first data channel that the remote opens. A channel of
// another kind is refused. A capability set (XID) gets
// TerminalCapabilitySetReject (the defaults stay). A frame for a DLC
// that is not open is dropped (a DISC gets a DM).
//
// With a voice path (VoiceOwner) there is a voice channel too: G.729
// Annex A in UNERM, one 10 ms frame (10 octets) in each UI frame, and
// the audio header of V.75 (clause 9) both ways. The initiator opens
// it on DLCI 1 with the data channel. The responder opens one on DLCI
// 63 if the initiator opens none in 1 s, and takes the one of the
// initiator if the two opens cross (6.2.2/V.70). In silence the
// encoder sends the SID frames of G.729 Annex B, so the data channel
// has the line, and the far end makes comfort noise every 10 ms.

// The U frames of V.76 without P/F (6.2.3/V.76) are those of LAPM.

// The constants of the multiplexer.
const (
	muxFlagBits   = 384 // the flags of the initiator before its first frame (clause 7/V.76)
	dlciFirst     = 0   // the first DLCI of the initiator (Annex C)
	dlciLast      = 63  // the first DLCI of the responder (6.1.1/V.76)
	voiceTries    = 4   // the tries of our voice SABME and DISC
	voicePort     = 1   // the port of the voice channel (data: 0)
	voiceCredit   = 4   // the voice frames of line bits saved up at most
	hdrSilence    = 0x01
	hdrSID        = 0x02 // the bits of the audio header (Table 7/V.75)
	muxCtrlFrames = 4
	muxCtrlSize   = 2 + 64
	voiceSize     = 2 + 1 + g729.FrameOctets
	noRateBits    = 28800 // the bits of 1 s when the rate is not known
)

// The states of the voice channel.
const (
	voiceClosed = iota
	voiceOpening
	voiceOpen
	voiceClosing
)

// VoiceOwner is an Owner with a voice path for DSVD. The Link uses it
// when the Owner has these methods.
type VoiceOwner interface {
	// Voice tells whether there is a voice path for a voice channel.
	Voice() bool
	// VoiceOpens tells that the initiator opens a voice channel
	// itself. Else it waits for the one of the responder.
	VoiceOpens() bool
	// VoiceState tells that the voice channel is open (on) or closed.
	VoiceState(on bool)
	// VoiceIn fills pcm with the speech of the near end (16 bit, 8000
	// samples a second) and returns the number of samples.
	VoiceIn(pcm []int16) int
	// VoiceOut gives the speech of the far end.
	VoiceOut(pcm []int16)
}

// frameBits returns the line bits in 10 ms (the time of a voice frame).
//
//   - rate: the rate of the line in bit/s, 0 if not known.
func frameBits(rate int) int {
	if rate > 0 {
		return rate / 100
	}
	return noRateBits / 100
}

// mux is the multiplexer of V.76. It is the framer of Hdlc.
type mux struct {
	link      *Link
	lapm      *lapm
	initiator bool
	dlci      int    // the DLCI of the data channel, -1 for none
	lcn       uint16 // its logical channel number

	// Our own U frames (on DLCs that are not open): a ring.
	slot       [muxCtrlFrames]Frame
	buf        [muxCtrlFrames][muxCtrlSize]byte
	head, tail int

	// The voice channel.
	vstate     int
	vdlci      int // -1 for none
	vlcn       uint16
	vhdrTx     bool // the audio header of V.75 on our frames
	vhdrRx     bool // and on those of the remote
	vseqTx     byte
	vseqRx     int  // the next sequence number expected, -1 if not known
	vcredit    int  // the bits towards our next frame
	vrxCredit  int  // and towards the next comfort noise of the far end
	vsil       bool // the far end is silent
	vtimer     int  // the bits until our SABME or DISC goes again, 0: none
	vwait      int  // the bits until the responder opens a channel, 0: none
	vtries     int
	enc        *g729.Encoder
	dec        *g729.Decoder
	mic        [g729.Frame]int16
	micN       int
	pcm        [g729.Frame]int16
	vframe     Frame
	vbuf       [voiceSize]byte
	vbusy      bool // vframe is with Hdlc
	hasVoice   bool // a voice path (the owner is a VoiceOwner)
	voiceOwner VoiceOwner
}

// init prepares a call: no channel, the ring empty.
//
//   - l: the Link.
//   - m: the LAPM of the data channel (prepared by the Link).
func (x *mux) init(l *Link, m *lapm) {
	enc, dec := x.enc, x.dec
	*x = mux{link: l, lapm: m, dlci: -1, vdlci: -1, lcn: 1, vlcn: 2, enc: enc, dec: dec}
	for i := range x.slot {
		x.slot[i].buf = x.buf[i][:]
	}
	x.vframe.buf = x.vbuf[:]
	x.voiceOwner, x.hasVoice = l.owner.(VoiceOwner)
}

// voice tells whether the owner has a voice path.
func (x *mux) voice() bool { return x.hasVoice && x.voiceOwner.Voice() }

// voiceOpens tells whether we open a voice channel ourselves.
func (x *mux) voiceOpens() bool { return x.voice() && x.voiceOwner.VoiceOpens() }

// rateBits returns the line bits in 1 s (T401 of a voice channel, the
// wait of the responder).
func (x *mux) rateBits() int {
	if r := x.link.owner.TxRate(); r > 0 {
		return r
	}
	return noRateBits
}

// start is the connection of the data pump: our frames go through
// Hdlc. The initiator opens the data channel after its flags (the bit
// timer: timerMux, then opening).
//
//   - initiator: we are the initiator.
func (x *mux) start(initiator bool) {
	x.initiator = initiator
	x.dlci, x.head, x.tail = -1, 0, 0
	x.vstate, x.vdlci = voiceClosed, -1
	x.vbusy = false
	x.vtimer, x.vwait = 0, 0
	if initiator {
		x.link.logf("v76: initiator.")
	} else {
		x.link.logf("v76: responder.")
	}
	x.link.hdlc.setFramer(x, true)
	if initiator {
		x.link.setTimer(muxFlagBits, timerMux)
	}
}

// opening opens our data channel, unless the remote opened one first:
// DLCI 0, ERM both ways with the defaults of V.76 (REJ, k 15, N401 128,
// 16-bit FCS), the buffered characters of V.14, the rate of the line.
// With a voice path that opens, the voice channel too.
func (x *mux) opening() {
	if x.dlci >= 0 {
		return
	}
	x.dlci, x.lcn = dlciFirst, 1
	m := h245.NewMsg(h245.Olc)
	m.Ch.LCN = x.lcn
	m.Ch.Port = 0
	m.Ch.Kind = h245.Data
	m.Ch.Proto = h245.V14Buffered
	m.Ch.MaxRate = uint32(x.link.owner.TxRate() / 100)
	x.lapm.setDLC(byte(x.dlci), x.initiator, lapmDfltWin, lapmDfltWin, lapmDfltInfo, lapmDfltInfo)
	x.lapm.setUserData(true, h245.UserData(&m))
	x.logMsg("out", x.dlci, &m)
	x.lapm.open()
	if x.voiceOpens() {
		x.newVoice()
	}
}

// newDLCI returns the DLCI for a new DLC of ours (6.1.1/V.76): those of
// the initiator count up from 0, those of the responder down from 63.
// The DLCI of the data channel is passed over.
func (x *mux) newDLCI() int {
	if x.initiator {
		if x.dlci == dlciFirst+1 {
			return dlciFirst + 2
		}
		return dlciFirst + 1
	}
	if x.dlci == dlciLast {
		return dlciLast - 1
	}
	return dlciLast
}

// newVoice starts to open a voice channel of ours on a new DLCI.
func (x *mux) newVoice() {
	x.vtries = 0
	x.vdlci = x.newDLCI()
	x.vlcn = x.lcn + 1
	x.openVoice()
}

// openVoice sends the SABME of our voice channel on vdlci (again after
// no answer): G.729 Annex A, one frame a packet, UNERM both ways with a
// 16-bit FCS and the audio header of V.75.
func (x *mux) openVoice() {
	m := h245.NewMsg(h245.Olc)
	m.Ch.LCN = x.vlcn
	m.Ch.Port = voicePort
	m.Ch.Kind = h245.Audio
	m.Ch.Frames = 1
	m.Ch.Fwd.ERM, m.Ch.Rev.ERM = false, false
	m.Ch.Fwd.N401, m.Ch.Rev.N401 = g729.FrameOctets+1, g729.FrameOctets+1
	m.Ch.Fwd.AudioHeader, m.Ch.Rev.AudioHeader = true, true
	x.logMsg("out", x.vdlci, &m)
	x.txUnnum(x.vdlci, true, uSABME|pf, h245.UserData(&m))
	x.vstate = voiceOpening
	x.vhdrTx, x.vhdrRx = false, false
	x.vtimer = x.rateBits()
	x.vtries++
}

// clock counts the bits that went out: the pace of the voice channel
// and the comfort noise of the far end, the wait of the responder for
// the voice channel of the initiator, the timer of our voice SABME or
// DISC.
//
//   - bits: the bits that went out.
func (x *mux) clock(bits int) {
	if x.vstate == voiceOpen {
		per := frameBits(x.link.owner.TxRate())
		x.vcredit = min(x.vcredit+bits, voiceCredit*per)
		// Silence at the far end: comfort noise for each 10 ms that
		// brings no frame.
		if x.vsil {
			for x.vrxCredit += bits; x.vrxCredit >= per; x.vrxCredit -= per {
				x.dec.DecodeOctets(nil, x.pcm[:])
				x.voiceOwner.VoiceOut(x.pcm[:])
			}
		}
	}
	if x.vwait > 0 {
		if x.vwait -= bits; x.vwait <= 0 {
			x.vwait = 0
			if x.vstate == voiceClosed && x.dlci >= 0 {
				x.newVoice()
			}
		}
	}
	if x.vtimer <= 0 {
		return
	}
	if x.vtimer -= bits; x.vtimer > 0 {
		return
	}
	x.vtimer = 0
	switch {
	case x.vstate == voiceClosing && x.vtries < voiceTries:
		// The DISC again (7.3.3/V.76), at N400 closed.
		x.voiceDisc()
	case x.vstate == voiceClosing:
		x.link.logf("v76: DLCI %d: no answer to DISC.", x.vdlci)
		x.vstate, x.vdlci = voiceClosed, -1
	case x.vstate == voiceOpening && x.vtries < voiceTries:
		x.openVoice()
	case x.vstate == voiceOpening:
		x.link.logf("v76: DLCI %d: no answer: no voice channel.", x.vdlci)
		x.vstate, x.vdlci = voiceClosed, -1
	}
}

// voiceClosed closes the voice channel. If it was open, the owner
// hears.
func (x *mux) voiceClosed() {
	was := x.vstate == voiceOpen
	x.vstate, x.vdlci, x.vtimer = voiceClosed, -1, 0
	if was {
		x.voiceOwner.VoiceState(false)
	}
}

// closeVoice closes our voice channel while the data channel goes on:
// the owner hears at once, and the DISC with CloseLogicalChannel goes
// until its UA or DM (7.3/V.76). It does nothing if no voice channel is
// open or opening.
func (x *mux) closeVoice() {
	if x.vstate == voiceClosed || x.vstate == voiceClosing {
		return
	}
	was := x.vstate == voiceOpen
	x.vstate, x.vtries = voiceClosing, 0
	x.voiceDisc()
	if was {
		x.voiceOwner.VoiceState(false)
	}
}

// voiceDisc sends the DISC (P 1) of the voice channel with
// CloseLogicalChannel, and T401 (about 1 s of line bits) for its
// answer.
func (x *mux) voiceDisc() {
	m := h245.NewMsg(h245.Clc)
	m.LCN = x.vlcn
	x.logMsg("out", x.vdlci, &m)
	x.txUnnum(x.vdlci, true, uDISC|pf, h245.UserData(&m))
	x.vtimer = x.rateBits()
	x.vtries++
}

// disconnect is our hang-up: the DISC of the voice channel, then that
// of the data channel with CloseLogicalChannel. It does nothing for a
// data channel that is not open or opening.
func (x *mux) disconnect() {
	x.closeVoice()
	if x.dlci < 0 {
		return
	}
	m := h245.NewMsg(h245.Clc)
	m.LCN = x.lcn
	x.lapm.setUserData(true, h245.UserData(&m))
	x.logMsg("out", x.dlci, &m)
	x.lapm.disconnect()
}

// end is the end of the call: an open voice channel closes (the owner
// hears).
func (x *mux) end() {
	if x.voiceOwner != nil {
		x.voiceClosed()
	}
}

// command tells whether a frame with the address octet a is a command
// of the remote: the commands of the initiator have C/R 1, those of the
// responder C/R 0 (6.1.2/V.76).
func (x *mux) command(a byte) bool { return (a&2 != 0) == !x.initiator }

// addr returns the address octet of our command (cmd) or response on
// dlci.
func (x *mux) addr(dlci int, cmd bool) byte {
	a := byte(dlci&0x3f)<<2 | 1
	if cmd == x.initiator {
		a |= 2
	}
	return a
}

// txUnnum queues a U frame of ours on a DLC that is not open. It is
// dropped when the ring is full.
//
//   - dlci: the DLC.
//   - cmd: a command, else a response.
//   - ctrl: the control octet with its P/F bit.
//   - ud: the user data (nil for none).
func (x *mux) txUnnum(dlci int, cmd bool, ctrl byte, ud []byte) {
	x.txRaw([]byte{x.addr(dlci, cmd)}, ctrl, ud)
}

// txRaw queues a U frame with the address octets a, the control octet
// ctrl and the user data ud. It is dropped when the ring is full.
func (x *mux) txRaw(a []byte, ctrl byte, ud []byte) {
	next := (x.tail + 1) % muxCtrlFrames
	if next == x.head || len(a)+1+len(ud) > muxCtrlSize {
		x.link.logf("err: v76: control queue full: frame dropped.")
		return
	}
	f := &x.slot[x.tail]
	n := copy(f.buf, a)
	f.buf[n] = ctrl
	f.size = n + 1 + copy(f.buf[n+1:], ud)
	x.tail = next
}

// nextTxFrame returns the next frame for Hdlc: ours first, then that of
// the voice channel, then that of the data channel.
func (x *mux) nextTxFrame() *Frame {
	if x.head != x.tail {
		f := &x.slot[x.head]
		x.head = (x.head + 1) % muxCtrlFrames
		return f
	}
	if f := x.nextVoice(); f != nil {
		return f
	}
	if x.dlci >= 0 {
		return x.lapm.nextTxFrame()
	}
	return nil
}

// nextVoice returns the next UI frame of the voice channel when its
// 10 ms are due and the owner gave its 80 samples, else nil. While the
// encoder finds silence that did not change, nothing is sent.
func (x *mux) nextVoice() *Frame {
	if x.vstate != voiceOpen || x.vbusy {
		return nil
	}
	per := frameBits(x.link.owner.TxRate())
	for x.vcredit >= per {
		if x.micN < g729.Frame {
			x.micN += x.voiceOwner.VoiceIn(x.mic[x.micN:])
		}
		if x.micN < g729.Frame {
			return nil
		}
		x.vcredit -= per
		x.micN = 0
		x.vbuf[0], x.vbuf[1] = x.addr(x.vdlci, true), uUI
		hdr := 2
		n := hdr
		if x.vhdrTx {
			n++
		}
		size := x.enc.EncodeOctets(x.mic[:], x.vbuf[n:])
		if size == 0 {
			continue
		}
		if x.vhdrTx {
			// A SID frame (with the silence bit) or speech; the
			// sequence number in bits 2 to 6 (clause 9/V.75).
			h := (x.vseqTx & 0x1f) << 2
			if size == g729.SidOctets {
				h |= hdrSilence | hdrSID
			}
			x.vbuf[hdr] = h
			x.vseqTx = (x.vseqTx + 1) & 0x1f
		}
		x.vframe.size = n + size
		x.vbusy = true
		return &x.vframe
	}
	return nil
}

// txComplete tells that a frame is out. A frame of the data channel
// goes to its LAPM.
func (x *mux) txComplete(f *Frame) {
	if f == &x.vframe {
		x.vbusy = false
		return
	}
	for i := range x.slot {
		if f == &x.slot[i] {
			return
		}
	}
	x.lapm.txComplete(f)
}

// rxComplete takes a good frame from Hdlc. An XID command is answered
// here on any DLC. The frames of the data channel go to its LAPM (the
// messages of V.75 in its U frames are logged and answered). A SABME
// that opens another DLC goes to rxOpen. A DISC on a DLC that is not
// open gets a DM (7.4/V.76). Other frames on such a DLC are dropped.
// Our DLCs have one-octet addresses: a SABME or DISC with a two-octet
// address (6.1.1/V.76) gets a DM at that address, and other frames
// there are dropped.
func (x *mux) rxComplete(f *Frame) {
	if f.count < 2 {
		return
	}
	a := f.buf[0]
	if a&1 == 0 {
		x.rxTwoOctet(f)
		return
	}
	dlci := int(a >> 2)
	cmd := x.command(a)
	ctrl := f.buf[1]
	unnum := ctrl&3 == 3
	u := ctrl &^ pf
	switch {
	case unnum && u == uXID:
		if cmd {
			x.rxXID(f, dlci)
		}
	case x.dlci >= 0 && dlci == x.dlci:
		x.dataFrame(f, cmd, unnum, u)
	case x.vdlci >= 0 && dlci == x.vdlci:
		x.voiceFrame(f, ctrl, cmd)
	case !unnum || !cmd:
	case u == uSABME:
		x.rxOpen(f, dlci)
	case u == uDISC:
		x.txUnnum(dlci, false, uDM|ctrl&pf, nil)
	}
}

// rxTwoOctet takes a frame with a two-octet address: a SABME or DISC
// command gets a DM at the same address (F as P), the rest is dropped.
func (x *mux) rxTwoOctet(f *Frame) {
	a := f.buf[0]
	if f.count >= 3 && f.buf[1]&1 != 0 && x.command(a) {
		ctrl := f.buf[2]
		if u := ctrl &^ pf; ctrl&3 == 3 && (u == uSABME || u == uDISC) {
			x.link.logf("v76: DLCI %d (two-octet address): DM.", int(a>>2)<<7|int(f.buf[1]>>1))
			x.txRaw(f.buf[:2], uDM|ctrl&pf, nil)
			return
		}
	}
	x.link.logf("err: v76: two-octet address: frame dropped.")
}

// dataFrame takes a frame of the data channel: the messages of V.75 in
// its U frames are logged, a SABME or DISC of the remote gets its
// answer (OpenLogicalChannelAck, CloseLogicalChannelAck) set for the UA
// of LAPM, and the frame goes to LAPM.
func (x *mux) dataFrame(f *Frame, cmd, unnum bool, u byte) {
	if unnum && f.count > 2 && (u == uSABME || u == uDISC || u == uUA || u == uDM) {
		var m h245.Msg
		if h245.FromUserData(f.buf[2:f.count], &m) {
			x.logMsg("in", x.dlci, &m)
		}
	}
	if unnum && cmd && (u == uSABME || u == uDISC) {
		t := h245.OlcAck
		if u == uDISC {
			t = h245.ClcAck
		}
		r := h245.NewMsg(t)
		r.LCN = x.lcn
		if u == uDISC {
			x.logMsg("out", x.dlci, &r)
		}
		x.lapm.setUserData(false, h245.UserData(&r))
	}
	x.lapm.rxComplete(f)
}

// suitable tells whether the V.76 parameters of a channel that the
// remote opens are those that we take: ERM (erm) or UNERM both ways,
// with a 16-bit FCS.
func suitable(c *h245.Channel, erm bool) bool {
	if c.Fwd.ERM != erm || c.Fwd.CRC != 16 {
		return false
	}
	return !c.HasRev || c.Rev.ERM == erm && c.Rev.CRC == 16
}

// rxOpen takes the SABME of the remote that opens a DLC (8.1/V.75). The
// first data channel (ERM both ways, a 16-bit FCS) becomes ours, with
// a UA and OpenLogicalChannelAck. An audio channel goes to rxVoice.
// Anything else gets a DM with OpenLogicalChannelReject.
func (x *mux) rxOpen(f *Frame, dlci int) {
	var m h245.Msg
	ok := h245.FromUserData(f.buf[2:f.count], &m)
	if m.Type == h245.Olc {
		x.logMsg("in", dlci, &m)
	}
	c := &m.Ch
	var cause uint8 = h245.Unspecified
	switch {
	case !ok || m.Type != h245.Olc:
		cause = h245.UnknownType
	case c.Kind == h245.Audio:
		if cause = x.rxVoice(f, dlci, &m); cause == h245.Unspecified {
			return
		}
	case c.Kind != h245.Data:
		cause = h245.TypeNotSupported
	case x.dlci >= 0:
		cause = h245.TypeNotAvailable
	case !suitable(c, true):
		cause = h245.UnsuitableReverse
	default:
		x.takeData(f, dlci, &m)
		return
	}
	r := h245.NewMsg(h245.OlcReject)
	r.LCN = 1
	if m.Type == h245.Olc {
		r.LCN = m.LCN
	}
	r.Cause = cause
	x.logMsg("out", dlci, &r)
	x.txUnnum(dlci, false, uDM|f.buf[1]&pf, h245.UserData(&r))
}

// takeData makes the data channel that the remote opens (m, its SABME
// f, on dlci) ours. The forward direction of the opener is what we
// receive, its reverse what we send. With a voice path that opens, a
// voice channel of ours follows if the initiator opens none in 1 s.
func (x *mux) takeData(f *Frame, dlci int, m *h245.Msg) {
	c := &m.Ch
	x.dlci, x.lcn = dlci, m.LCN
	if x.voiceOpens() {
		x.vwait = x.rateBits()
	}
	tx := h245.DefaultV76()
	if c.HasRev {
		tx = c.Rev
	}
	x.lapm.setDLC(byte(dlci), x.initiator, int(tx.Window), int(c.Fwd.Window), int(tx.N401), int(c.Fwd.N401))
	r := h245.NewMsg(h245.OlcAck)
	r.LCN = x.lcn
	x.logMsg("out", dlci, &r)
	x.lapm.setUserData(false, h245.UserData(&r))
	x.lapm.rxComplete(f)
}

// rxVoice takes the SABME f of the remote on dlci that opens an audio
// channel m. With a voice path, the first one (G.729 Annex A, UNERM
// both ways with a 16-bit FCS) becomes the voice channel, with a UA and
// OpenLogicalChannelAck: it returns h245.Unspecified. Else it returns
// the cause of the reject.
func (x *mux) rxVoice(f *Frame, dlci int, m *h245.Msg) uint8 {
	c := &m.Ch
	// Our own open that crosses that of the initiator: the responder
	// gives it up and takes that of the initiator (6.2.2/V.70).
	crossed := !x.initiator && x.vstate == voiceOpening
	switch {
	case !x.voice():
		return h245.TypeNotSupported
	case x.vstate != voiceClosed && !crossed:
		return h245.TypeNotAvailable
	case !suitable(c, false):
		return h245.UnsuitableReverse
	}
	if crossed {
		x.link.logf("v76: DLCI %d: our voice channel crossed the initiator's: ours given up.", x.vdlci)
	}
	x.vdlci, x.vlcn = dlci, m.LCN
	x.vhdrRx = c.Fwd.AudioHeader
	x.vhdrTx = c.HasRev && c.Rev.AudioHeader
	r := h245.NewMsg(h245.OlcAck)
	r.LCN = x.vlcn
	x.logMsg("out", dlci, &r)
	x.txUnnum(dlci, false, uUA|f.buf[1]&pf, h245.UserData(&r))
	x.voiceOpen()
	return h245.Unspecified
}

// voiceOpen opens the voice channel: the coder from its start, with the
// DTX of Annex B when the audio header can tell it. The owner hears.
func (x *mux) voiceOpen() {
	x.vstate, x.vtimer = voiceOpen, 0
	x.vseqTx, x.vseqRx = 0, -1
	x.vcredit, x.vrxCredit = 0, 0
	x.vsil = false
	x.micN = 0
	if x.enc == nil {
		x.enc, x.dec = g729.NewEncoder(), g729.NewDecoder()
	}
	x.enc.SetDTX(x.vhdrTx)
	x.enc.Reset()
	x.dec.Reset()
	x.voiceOwner.VoiceState(true)
}

// voiceFrame takes a frame on the DLC of the voice channel. Speech (a
// UI command) goes to the owner. The UA (open) or DM (refused) of our
// SABME is taken with F 1 only (7.1.2.1/V.76). The DISC of the remote
// closes the channel (a UA with CloseLogicalChannelAck). Its SABME
// again (our UA was lost) gets the UA again. After our DISC only its UA
// or DM (F 1) is taken: a DISC that crosses ours gets a UA, a SABME a
// DM (7.5/V.76), the rest is dropped.
func (x *mux) voiceFrame(f *Frame, ctrl byte, cmd bool) {
	u := ctrl &^ pf
	fin := ctrl&pf != 0
	dlci := x.vdlci
	p := f.buf[2:f.count]
	var m h245.Msg
	msg := ctrl&3 == 3 && u != uUI && len(p) > 0 && h245.FromUserData(p, &m)
	if msg {
		x.logMsg("in", dlci, &m)
	}
	if x.vstate == voiceClosing {
		switch {
		case !cmd && fin && (u == uUA || u == uDM):
			x.vstate, x.vdlci, x.vtimer = voiceClosed, -1, 0
		case cmd && u == uDISC:
			x.txUnnum(dlci, false, uUA|ctrl&pf, nil)
		case cmd && u == uSABME:
			x.txUnnum(dlci, false, uDM|ctrl&pf, nil)
		}
		return
	}
	switch {
	case u == uUI && cmd:
		if x.vstate == voiceOpen {
			x.rxSpeech(p)
		}
	case !cmd && u == uUA && x.vstate == voiceOpening && fin:
		// As asked: the audio header both ways.
		x.vhdrTx, x.vhdrRx = true, true
		x.voiceOpen()
	case !cmd && u == uDM && x.vstate == voiceOpening && fin:
		x.link.logf("v76: DLCI %d: voice channel refused.", dlci)
		x.voiceClosed()
	case cmd && u == uDISC:
		r := h245.NewMsg(h245.ClcAck)
		r.LCN = x.vlcn
		x.logMsg("out", dlci, &r)
		x.txUnnum(dlci, false, uUA|ctrl&pf, h245.UserData(&r))
		x.voiceClosed()
	case cmd && u == uSABME && x.vstate == voiceOpen && !x.initiator && msg && m.Type == h245.Olc:
		r := h245.NewMsg(h245.OlcAck)
		r.LCN = x.vlcn
		x.txUnnum(dlci, false, uUA|ctrl&pf, h245.UserData(&r))
	}
}

// rxSpeech decodes the information field p of a voice UI frame to the
// owner. With the audio header, up to 3 frames lost since the last
// (its sequence number) are concealed, and a silence frame (a SID
// frame, or none) starts the comfort noise that clock makes every
// 10 ms until speech comes.
func (x *mux) rxSpeech(p []byte) {
	silence := false
	if x.vhdrRx {
		if len(p) < 1 {
			return
		}
		silence = p[0]&(hdrSilence|hdrSID) != 0
		seq := int(p[0] >> 2 & 0x1f)
		if x.vseqRx >= 0 {
			for range min((seq-x.vseqRx)&0x1f, 3) {
				x.dec.Erase(x.pcm[:])
				x.voiceOwner.VoiceOut(x.pcm[:])
			}
		}
		x.vseqRx = (seq + 1) & 0x1f
		p = p[1:]
	}
	x.vrxCredit = -frameBits(x.link.owner.TxRate()) / 2
	x.vsil = silence
	if silence {
		if len(p) >= g729.SidOctets {
			p = p[:g729.SidOctets]
		} else {
			p = nil
		}
		x.dec.DecodeOctets(p, x.pcm[:])
		x.voiceOwner.VoiceOut(x.pcm[:])
		return
	}
	for ; len(p) >= g729.FrameOctets; p = p[g729.FrameOctets:] {
		x.dec.DecodeOctets(p[:g729.FrameOctets], x.pcm[:])
		x.voiceOwner.VoiceOut(x.pcm[:])
	}
}

// rxXID takes an XID command of the remote on dlci (L-SETPARM,
// 8.3/V.75). A TerminalCapabilitySet gets TerminalCapabilitySetReject,
// and the defaults stay (6.2.1/V.70). Anything else gets no answer.
func (x *mux) rxXID(f *Frame, dlci int) {
	var m h245.Msg
	if !h245.FromUserData(f.buf[2:f.count], &m) || m.Type != h245.Tcs {
		return
	}
	x.logMsg("in", dlci, &m)
	r := h245.NewMsg(h245.TcsReject)
	r.Seq = m.Seq
	x.logMsg("out", dlci, &r)
	x.txUnnum(dlci, false, uXID|f.buf[1]&pf, h245.UserData(&r))
}

// kindNames are the names of the channel kinds for the log.
var kindNames = [...]string{h245.Data: "data", h245.Audio: "audio", h245.Control: "control", h245.Other: "other"}

// logMsg writes the message m of V.75 on dlci to the log.
//
//   - dir: "in" or "out".
func (x *mux) logMsg(dir string, dlci int, m *h245.Msg) {
	if m.Type != h245.Olc {
		x.link.logf("v76: DLCI %d %s: %v, channel %d.", dlci, dir, m.Type, m.LCN)
		return
	}
	mode := "UNERM"
	if m.Ch.Fwd.ERM {
		mode = "ERM"
	}
	x.link.logf("v76: DLCI %d %s: %v, channel %d, %s, %s.", dlci, dir, m.Type, m.Ch.LCN, kindNames[m.Ch.Kind], mode)
}
