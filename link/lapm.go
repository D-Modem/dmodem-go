// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"fmt"
	"strings"

	"github.com/D-Modem/dmodem-go/link/compress"
)

// The limits of LAPM.
const (
	lapmMaxWin   = 15  // the largest window that we offer
	lapmMaxInfo  = 128 // the largest information field
	lapmDfltWin  = 15  // the defaults of V.42
	lapmDfltInfo = 128
)

// The address octet (8.2.1, Table 6; DLCI 0): the commands of the
// originator and the responses of the answerer have addrOrig, the
// commands of the answerer and the responses of the originator addrAns.
const (
	addrOrig = 0x03
	addrAns  = 0x01
)

// The first control octet (8.2.2, Tables 7 and 8, modulo 128): S frames
// whole (N(R) and P/F are in the second octet), U frames without their
// P/F bit.
const (
	sRR    = 0x01
	sRNR   = 0x05
	sREJ   = 0x09
	sSREJ  = 0x0d
	uSABME = 0x6f
	uDM    = 0x0f
	uUI    = 0x03
	uDISC  = 0x43
	uUA    = 0x63
	uFRMR  = 0x87
	uXID   = 0xaf
	uTEST  = 0xe3
	pf     = 0x10
)

// The first octet of a UI frame's information field, bit 8 apart
// (Table 12/V.42).
const (
	uiBRK    = 0x40
	uiBRKACK = 0x60
)

// The XID information field (12.2): the format identifier, the groups,
// and their parameters (Tables 11a and 11b).
const (
	fiGeneral    = 0x82
	giParam      = 0x80
	giPrivate    = 0xf0
	giUser       = 0xff
	piHDLCOpt    = 3
	piN401Tx     = 5
	piN401Rx     = 6
	piKTx        = 7
	piKRx        = 8
	piV42bisSet  = 0
	piV42bisP0   = 1
	piV42bisN2   = 2
	piV42bisN7   = 3
	v42bisDfltN2 = 512 // the defaults of V.42bis (5.1)
	v42bisDfltN7 = 6
)

// The private set of zstd (Annex F/V.cvm) in the private parameter
// group: "ZST", P0, the log of the window and the ID of the dictionary
// (0: none).
const (
	piZstdSet  = 0x60
	piZstdP0   = 0x61
	piZstdWin  = 0x62
	piZstdDict = 0x63
)

// V.44 in the user data subfield (7.4/V.44, Table 10/V.44): the set
// "V44", C0, P0, then P1, P2 and P3 for the encoder (T) and the
// decoder (R) of the sender.
const (
	piV44Set  = 0x40
	piV44C0   = 0x41
	piV44P0   = 0x42
	piV44P1T  = 0x43
	piV44P1R  = 0x44
	piV44P2T  = 0x45
	piV44P2R  = 0x46
	piV44P3T  = 0x47
	piV44P3R  = 0x48
	v44DfltP1 = 1024 // the defaults of V.44 (Table 10); P3 is 3 P1
	v44DfltP2 = 255
)

// USRobotics HST in the user data subfield, as a Courier sends it:
// "HST" (PI 0xff), its capability (PI 0xc0: the options, then the
// forward rates of Config.HST), and a PI 0xf1 of 6 that the Courier
// always sends (its meaning is not known). Bit 0 of the options is
// HST, bit 1 its fallback online, bit 2 the 450 bit/s back channel.
const (
	piHSTSet = 0xff
	piHSTCap = 0xc0
	piHSTF1  = 0xf1
	// MNP 10 in the XID (-K1, as a Microcom modem): one parameter
	// 0xff in the user data subfield that holds "MNPI" (PI 1), then
	// the parameters of MNP's LR (mnp.upgradeParams)
	piMNPI   = 0xff
	piMNPIID = 0x01
	hstOpts  = 0x01
	hstF1    = 6
)

// The HDLC optional functions that we send (PL 3): the ISO bit positions
// 2, 4, 8, 9, 12 and 16, so neither SREJ nor TEST is asked for. Position
// 17 asks for or agrees to the 32-bit FCS; a response that agrees clears
// 16 (the 16-bit FCS).
const (
	hdlcOpt      = 0x8a8900
	hdlcOptFCS16 = 0x008000
	hdlcOptFCS32 = 0x000001
)

const (
	seqMask    = 0x7f    // sequence numbers modulo 128
	xidDelay   = 384     // the flags of the originator before its first XID (48 octets)
	noLimit    = 1 << 30 // the largest received value that we keep
	t401NoRate = 57600   // the bits of T401 when the rate of the pump is not known
	infoFrames = lapmMaxWin + 1
	ctrlFrames = 8
	maxRtx     = 5 // N400
	// zstdRetryV8 is the XID after V.8 that offers zstd last: a noisy
	// start of the line can take the first one.
	zstdRetryV8 = 2
	slotSize    = 4 + lapmMaxInfo
	lapmIdle    = 0
	lapmEstab   = 1
	lapmData    = 2
	lapmDisc    = 3
)

// seqDiff returns b - a modulo 128.
func seqDiff(b, a byte) int { return int((b - a) & seqMask) }

// swapDirs exchanges the two direction bits: P0 (V.42bis Annex A) counts
// the directions from the initiator of the negotiation, Config.Comp
// from us.
func swapDirs(d int) int { return (d&1)<<1 | (d >> 1 & 1) }

// settle returns the value of k or N401 when ours and the remote's
// differ (9.2.3, 9.2.4): the default when they are on its two sides,
// else the one nearer to it.
func settle(ours, remote, dflt uint32) uint32 {
	if (ours < dflt) != (remote < dflt) {
		return dflt
	}
	if ours < dflt {
		return max(ours, remote)
	}
	return min(ours, remote)
}

// putParam appends a parameter: PI, PL, and v in pl octets, the most
// significant first.
func putParam(p []byte, pi byte, v uint32, pl int) []byte {
	p = append(p, pi, byte(pl))
	for i := pl - 1; i >= 0; i-- {
		p = append(p, byte(v>>(8*i)))
	}
	return p
}

// putGroup writes the GI and GL of the group whose header starts at g
// in p, which ends with its parameters.
func putGroup(p []byte, g int, gi byte) {
	gl := len(p) - g - 3
	p[g], p[g+1], p[g+2] = gi, byte(gl>>8), byte(gl)
}

// getBE returns a parameter value, the most significant octet first.
func getBE(p []byte) uint32 {
	var v uint32
	for _, c := range p {
		v = v<<8 | uint32(c)
	}
	return v
}

// getLE returns a parameter value, the least significant octet first.
func getLE(p []byte) uint32 {
	var v uint32
	for i := len(p) - 1; i >= 0; i-- {
		v = v<<8 | uint32(p[i])
	}
	return v
}

// bounded returns a received value as a Config field: at most noLimit.
func bounded(v uint32) int { return int(min(v, noLimit)) }

// forEachParam gives each parameter (PI, PL, PV) of p to fn. A
// parameter that runs past the end ends them.
func forEachParam(p []byte, fn func(pi byte, pv []byte)) {
	for i := 0; i+2 <= len(p); {
		pl := int(p[i+1])
		if i+2+pl > len(p) {
			return
		}
		fn(p[i], p[i+2:i+2+pl])
		i += 2 + pl
	}
}

// forEachGroup gives the parameters of the groups of the XID
// information field x (12.2.2), after its format identifier: those of
// the parameter negotiation group to param, of the private group to
// priv, of the user data subfield (the last, with no GL) to user. A
// group that runs past the end ends them.
func forEachGroup(x []byte, param, priv, user func(pi byte, pv []byte)) {
	for i := 1; i < len(x); {
		gi := x[i]
		if gi == giUser {
			forEachParam(x[i+1:], user)
			return
		}
		if i+3 > len(x) {
			return
		}
		gl := int(x[i+1])<<8 | int(x[i+2])
		if i+3+gl > len(x) {
			return
		}
		switch gi {
		case giParam:
			forEachParam(x[i+3:i+3+gl], param)
		case giPrivate:
			forEachParam(x[i+3:i+3+gl], priv)
		}
		i += 3 + gl
	}
}

// backlog holds the received characters that the DTE did not take,
// until it takes them, while LAPM tells the remote that it is busy.
type backlog struct {
	buf         []byte // grows to the largest information field held
	head, count int
}

// clear drops the held characters.
func (b *backlog) clear() { b.head, b.count = 0, 0 }

// empty tells that nothing is held.
func (b *backlog) empty() bool { return b.count == 0 }

// deliver gives d to the DTE through l. The characters that it does not
// take are held, and the link is told to push them later. It returns
// true if some are held.
func (b *backlog) deliver(l *Link, d []byte) bool {
	taken := max(l.writeChars(d), 0)
	if taken >= len(d) {
		return false
	}
	b.head = 0
	b.buf = append(b.buf[:0], d[taken:]...)
	b.count = len(b.buf)
	l.pushPending = true
	return true
}

// push gives the held characters to the DTE again. It returns true when
// they have all gone.
func (b *backlog) push(l *Link) bool {
	if taken := l.writeChars(b.buf[b.head : b.head+b.count]); taken > 0 {
		b.head += taken
		b.count -= taken
	}
	if b.count != 0 {
		return false
	}
	b.head = 0
	l.pushPending = false
	return true
}

// lapm is V.42 LAPM (clause 8): XID negotiation, establishment, the data
// phase with REJ and timer recovery, release. Control frames (S, U, XID)
// wait in a ring of their own and go out first. I frames are filled
// with the characters of the DTE only when one can go out, and stay in
// the other ring until the remote acknowledges them. T401 is the bit
// timer of the Link, which counts transmitted bits.
//
// The 32-bit FCS (8.10.2, 10 c): the originator asks for it in its XID;
// an answerer that agrees checks the frames after its XID response for
// both FCSs and goes on with the FCS of the SABME, while the originator
// sends all from its SABME on with an FCS-32 and checks for both until
// the first one comes back.
type lapm struct {
	link        *Link
	state       int
	config      bool // an XID exchange runs
	wasUp       bool // LAPM was up in this call
	reject      bool
	busy        bool // we cannot take more
	peerBusy    bool
	fcs32Asked  bool   // the XID command of the remote asked for the 32-bit FCS
	fcs32       bool   // the XID exchange agreed to the 32-bit FCS
	xidDone     bool   // the parameters are settled before the link is first up
	xidBad      bool   // the last XID of the remote had a procedural error
	hstPending  bool   // our DM before the change to HST is queued
	mnpAgreed   bool   // the XIDs agreed on MNP 10 (-K1)
	mnpPending  bool   // our XID response that agrees on MNP 10 is queued
	noZstd      bool   // our offer has no zstd any more (zstdLast)
	hayesRx     bool   // the XID of the remote had the Hayes HMP set: our response has the sets
	xidOld      int    // the XIDs that we sent before our offer changed
	xidRsp      int    // the XID responses after our offer changed
	xidHeld     []byte // a response that can answer the earlier offer (xidUnsure)
	ignoreZstd  bool   // (tests) pass over an XID command with zstd, as an older V.42 does
	v76         bool   // a DLC of the multiplexer of V.76 (no XID, FCS-16)
	cmdUD       []byte // the user data of our SABME and DISC (V.76)
	rspUD       []byte // the user data of our UA and DM (V.76)
	vrb         byte   // the break receive state variable V(RB) (8.13.2.3)
	cmdAddr     byte
	rspAddr     byte
	vs, va, vr  byte
	vsHi        byte // the highest V(S) since V(A)
	rtxCount    int
	txWin       uint32
	rxWin       uint32
	txInfo      uint32
	rxInfo      uint32
	sentInfo    *Frame // the first I frame sent and not acknowledged
	txInfoFrame *Frame // the first I frame not sent
	infoList    *Frame // the first free I frame
	txCtrl      *Frame // the first control frame not sent
	ctrlList    *Frame // the first free control frame
	held        backlog
	infoBuf     [infoFrames]Frame
	ctrlBuf     [ctrlFrames]Frame
	slots       [infoFrames + ctrlFrames][slotSize]byte
}

// init prepares a new call over l: disconnected, no negotiation, the
// addresses of our role, our windows and information fields (bounded
// by what the frame slots hold), both rings empty, sequence numbers 0.
func (m *lapm) init(l *Link, txWin, rxWin, txInfo, rxInfo int) {
	*m = lapm{link: l}
	if l.caller {
		m.cmdAddr, m.rspAddr = addrOrig, addrAns
	} else {
		m.cmdAddr, m.rspAddr = addrAns, addrOrig
	}
	bound := func(v, top int) uint32 {
		if v <= 0 || v > top {
			return uint32(top)
		}
		return uint32(v)
	}
	m.txWin, m.rxWin = bound(txWin, lapmMaxWin), bound(rxWin, lapmMaxWin)
	m.txInfo, m.rxInfo = bound(txInfo, lapmMaxInfo), bound(rxInfo, lapmMaxInfo)
	for i := range m.infoBuf {
		m.infoBuf[i] = Frame{buf: m.slots[i][:], next: &m.infoBuf[(i+1)%infoFrames]}
	}
	for i := range m.ctrlBuf {
		m.ctrlBuf[i] = Frame{buf: m.slots[infoFrames+i][:], next: &m.ctrlBuf[(i+1)%ctrlFrames]}
	}
	m.sentInfo, m.txInfoFrame, m.infoList = &m.infoBuf[0], &m.infoBuf[0], &m.infoBuf[0]
	m.txCtrl, m.ctrlList = &m.ctrlBuf[0], &m.ctrlBuf[0]
}

// setDLC makes LAPM a DLC of the multiplexer of V.76, which is the
// framer and gives it its frames. The address octet (6.1/V.76: the
// DLCI, C/R and EA 1) of our commands has C/R 1 at the initiator, 0 at
// the responder.
//
//   - dlci: the DLCI of the data channel.
//   - initiator: we are the initiator of V.76.
//   - txWin, rxWin, txInfo, rxInfo: the windows and the information
//     fields, from 1 to what the frame slots hold.
func (m *lapm) setDLC(dlci byte, initiator bool, txWin, rxWin, txInfo, rxInfo int) {
	m.v76 = true
	a := (dlci&0x3f)<<2 | 1
	if initiator {
		m.cmdAddr, m.rspAddr = a|2, a
	} else {
		m.cmdAddr, m.rspAddr = a, a|2
	}
	m.txWin, m.rxWin = uint32(min(max(txWin, 1), lapmMaxWin)), uint32(min(max(rxWin, 1), lapmMaxWin))
	m.txInfo, m.rxInfo = uint32(min(max(txInfo, 1), lapmMaxInfo)), uint32(min(max(rxInfo, 1), lapmMaxInfo))
}

// open is the L-ESTABLISH of V.76 (7.1/V.76): a sequence reset, our
// SABME with its user data, and T401 for the UA or DM.
func (m *lapm) open() {
	m.reset()
	m.state = lapmEstab
	m.txUnnum(m.cmdAddr, uSABME|pf)
	m.timerStart()
}

// setUserData sets the user data (the message of V.75) of our next U
// frames on a DLC of V.76.
//
//   - cmd: for our SABME and DISC, else for our UA and DM.
//   - u: the user data.
func (m *lapm) setUserData(cmd bool, u []byte) {
	if cmd {
		m.cmdUD = u
	} else {
		m.rspUD = u
	}
}

// txPending tells that I frames are not sent yet or not acknowledged.
func (m *lapm) txPending() bool { return m.sentInfo != m.infoList }

// start is the turn of LAPM after the detection phase. The frames go to
// Hdlc at once at the answerer (which waits for the XID and SABME of
// the originator), after 48 octets of flags at the originator, whose
// XID goes then (negotiate).
func (m *lapm) start() {
	caller := m.link.caller
	m.link.hdlc.setFramer(m, !caller)
	if caller {
		m.link.setTimer(xidDelay, timerNegotiate)
	}
	m.link.pushPending = false
}

// negotiate is the end of the flags of the originator: its frames go
// from now on, the first of them its XID.
func (m *lapm) negotiate() {
	m.link.hdlc.enableTx(true)
	m.configure()
}

// disconnect is our hang-up (L-RELEASE, 8.7) in any state: DISC, and
// T401 for its answer.
func (m *lapm) disconnect() {
	m.state = lapmDisc
	m.txUnnum(m.cmdAddr, uDISC|pf)
	m.timerStart()
}

// pushRest gives the held characters to the DTE again (8.4.7). When it
// has them all, our receiver is not busy any more, which an RR command
// tells.
func (m *lapm) pushRest() {
	if m.state != lapmData || m.held.empty() || !m.held.push(m.link) {
		return
	}
	m.busy = false
	m.txSuper(m.cmdAddr, sRR, false)
}

// reset is the sequence reset (8.2.4.3): neither side busy, V(S), V(A)
// and V(R) 0, the held I frames discarded.
func (m *lapm) reset() {
	m.busy, m.peerBusy = false, false
	m.vs, m.va, m.vr, m.vsHi = 0, 0, 0, 0
	m.sentInfo, m.txInfoFrame = m.infoList, m.infoList
}

// connect begins the data phase after a sequence reset. Up again, the
// compression starts again too (C-INIT on L-ESTABLISH, 5.2/V.42bis), as
// at the other end.
func (m *lapm) connect() {
	m.reset()
	m.state = lapmData
	if m.wasUp && !m.v76 {
		m.link.compRestart()
	}
	m.wasUp = true
	m.link.logf("ec: connected.")
	m.link.status(Up)
}

// configure starts an XID exchange of ours (L-SETPARM, 8.10.2): no I
// frame goes until its answer, for which T401 runs. In the data phase
// our receiver is busy meanwhile (8.10.1).
func (m *lapm) configure() {
	m.config = true
	if m.state == lapmData {
		m.busy = true
		m.txSuper(m.cmdAddr, sRNR, true)
	}
	m.xidHeld = nil
	m.txXID(m.cmdAddr)
	m.timerStart()
	if m.zstdLast(0) {
		m.link.setTimer(2*m.t401Bits(), timerT401)
	}
}

// zstdLast tells whether our XID sent after n retransmissions is the
// last that offers zstd: we negotiate before the link is first up, as
// the originator, with zstd still offered, after the ADP of the remote
// said that it has V.42. An older V.42 passes over an XID with the
// private set of zstd (the USRobotics Courier as the answerer), so
// after this XID the offer has no zstd: after the first XID, or after
// V.8 (whose first XIDs a noisy start of the line can take) after the
// second. Its T401 runs twice as long, so that a late response to it
// comes before an XID with another offer goes: XID responses have no
// sequence number.
func (m *lapm) zstdLast(n int) bool {
	l := m.link
	last := 0
	if l.detectFar {
		last = zstdRetryV8 - 1
	}
	return m.config && !m.wasUp && !m.v76 && l.caller && l.phaseV42 && l.cfg.Zstd && !m.noZstd && n >= last
}

// t401Bits returns T401 (9.2.1) in bits: T401s seconds at the rate of
// the pump and the time of three frames: of the longest N401 in the
// data phase with I frames outstanding, else of 64 octets.
func (m *lapm) t401Bits() int {
	rate := m.link.owner.TxRate()
	if rate == 0 {
		return t401NoRate
	}
	info := 64
	if m.state == lapmData && !m.config && m.vs != m.va {
		info = max(int(m.txInfo), int(m.rxInfo), 128)
	}
	return m.link.cfg.T401s*rate + 3*(info+8)*8
}

// timerStart starts T401 again, the retransmission count from 0.
func (m *lapm) timerStart() {
	m.rtxCount = 0
	m.link.setTimer(m.t401Bits(), timerT401)
}

// timerStop stops T401, the retransmission count back to 0.
func (m *lapm) timerStop() {
	m.rtxCount = 0
	m.link.setTimer(0, timerNone)
}

// t401Timeout runs when T401 runs out. Below N400 retransmissions, the
// frame that waits for an answer goes once more (the XID, 8.10.3;
// SABME, 8.3.2.2; DISC, 8.7.3; a poll in the data phase, 8.4.8 a). At
// N400, LAPM fails: a remote that never answered has no LAPM (the link
// goes on without it), an establishment or release ends disconnected,
// the data phase ends with our DISC (8.4.8 b, 8.4.9).
func (m *lapm) t401Timeout() {
	l := m.link
	if m.state == lapmIdle && !m.config {
		m.rtxCount = 0
		return
	}
	if m.state == lapmData {
		l.stats.Timeouts++
	}
	if m.rtxCount < maxRtx {
		// The last XID with zstd was not answered (zstdLast): a new
		// negotiation (8.10.2) with an XID without the private set
		// of zstd, T401 and N400 from the start.
		if m.zstdLast(m.rtxCount) {
			m.noZstd = true
			m.xidOld, m.xidRsp = m.rtxCount+1, 0
			l.logf("ec: XID unanswered: offered without zstd.")
			m.txXID(m.cmdAddr)
			m.timerStart()
			return
		}
		m.rtxCount++
		switch {
		case m.config:
			m.txXID(m.cmdAddr)
		case m.state == lapmEstab:
			m.txUnnum(m.cmdAddr, uSABME|pf)
		case m.state == lapmDisc:
			m.txUnnum(m.cmdAddr, uDISC|pf)
		case m.busy:
			m.txSuper(m.cmdAddr, sRNR, true)
		default:
			m.txSuper(m.cmdAddr, sRR, true)
		}
		t := m.t401Bits()
		if m.config && m.zstdLast(m.rtxCount) {
			t *= 2
		}
		l.setTimer(t, timerT401)
		return
	}
	// A response held after our offer changed, and no other came: it
	// is the last that the remote sent, and we take it.
	if m.config && m.xidHeld != nil && m.state == lapmIdle && !m.wasUp {
		m.xidCommitHeld()
		return
	}
	m.rtxCount = 0
	if !m.wasUp && !m.v76 && (m.config || m.state == lapmEstab) {
		l.logf("no LAPM from the remote: async")
		m.config = false
		m.state = lapmIdle
		// Before the next mode of the Link sets its own timer.
		m.timerStop()
		l.detected(false, true)
		return
	}
	switch m.state {
	case lapmEstab, lapmDisc:
		l.logf("ec: no answer to %s: disconnected.", map[bool]string{true: "SABME", false: "DISC"}[m.state == lapmEstab])
		m.state = lapmIdle
		l.status(Released)
	case lapmData:
		l.logf("ec: no answer to %d polls: release.", maxRtx)
		// Our release, not the remote's.
		l.stats.Failed = true
		m.disconnect()
	}
}

// ctrlFrame takes the next free slot of the control ring, queued (to be
// filled before the framer asks for a frame). It returns nil when seven
// frames wait already: the eighth slot holds the frame that goes out.
func (m *lapm) ctrlFrame() *Frame {
	if m.ctrlList.next == m.txCtrl {
		m.link.logf("err: ec: control queue full: frame dropped.")
		return nil
	}
	f := m.ctrlList
	m.ctrlList = f.next
	return f
}

// txUnnum queues a U frame: address addr, control octet ctrl with its
// P/F bit. On a DLC of V.76 our SABME and DISC have the user data set
// for them, our UA and DM the user data set for answers (setUserData).
func (m *lapm) txUnnum(addr, ctrl byte) {
	f := m.ctrlFrame()
	if f == nil {
		return
	}
	f.buf[0], f.buf[1] = addr, ctrl
	f.size = 2
	if !m.v76 {
		return
	}
	var ud []byte
	switch u := ctrl &^ pf; {
	case addr == m.cmdAddr && (u == uSABME || u == uDISC):
		ud = m.cmdUD
	case addr == m.rspAddr && (u == uUA || u == uDM):
		ud = m.rspUD
	}
	if len(ud) <= lapmMaxInfo {
		f.size = 2 + copy(f.buf[2:], ud)
	}
}

// txUI queues a UI command with the information field info, in the
// data phase only (the remote feature upgrade). It tells whether the
// frame was queued.
func (m *lapm) txUI(info []byte) bool {
	if m.state != lapmData || len(info) > lapmMaxInfo {
		return false
	}
	f := m.ctrlFrame()
	if f == nil {
		return false
	}
	f.buf[0], f.buf[1] = m.cmdAddr, uUI
	f.size = 2 + copy(f.buf[2:], info)
	return true
}

// txSuper queues an S frame: address addr, function ctrl, N(R) = V(R)
// now and the P/F bit p.
func (m *lapm) txSuper(addr, ctrl byte, p bool) {
	f := m.ctrlFrame()
	if f == nil {
		return
	}
	f.buf[0], f.buf[1], f.buf[2] = addr, ctrl, m.vr<<1
	if p {
		f.buf[2] |= 1
	}
	f.size = 3
}

// txXID queues our XID (12.2): a command (P 0), or with our response
// address a response (F 0). A command offers the compression asked for;
// a response tells what was agreed.
func (m *lapm) txXID(addr byte) {
	f := m.ctrlFrame()
	if f == nil {
		return
	}
	c := &m.link.cfg
	response := addr == m.rspAddr
	// The directions of Table 11a are those of the initiator (Note 2).
	infoI, infoR, winI, winR := m.txInfo, m.rxInfo, m.txWin, m.rxWin
	if response {
		infoI, infoR, winI, winR = m.rxInfo, m.txInfo, m.rxWin, m.txWin
	}
	// P0 counts from the initiator, for V.42bis and V.44 alike. Each
	// set has the directions that its algorithm may have. A response
	// names one algorithm (7.3/V.44).
	dirs42, dirs44 := c.Comp&c.Comp42, c.Comp&c.Comp44
	p042, p044 := swapDirs(dirs42), swapDirs(dirs44)
	if response {
		p042, p044 = dirs42&3, dirs44&3
	}
	v44 := dirs44 != 0 && c.V44
	zstd := c.Comp != 0 && c.Zstd && !(m.noZstd && !response)
	v42bis := dirs42 != 0 && !(response && (c.V44 || c.Zstd))
	p0 := swapDirs(c.Comp)
	if response {
		p0 = c.Comp & 3
	}
	p := append(f.buf[:0], addr, uXID, fiGeneral)
	// The 32-bit FCS: asked for before the link is first up, agreed to
	// when asked for; later what the link has.
	fcs32 := m.fcs32
	if m.state == lapmIdle && !m.wasUp {
		fcs32 = c.FCS32 && !m.v76 && (!response || m.fcs32Asked)
	}
	opt := uint32(hdlcOpt)
	if fcs32 {
		if response {
			opt &^= hdlcOptFCS16
		}
		opt |= hdlcOptFCS32
	}
	g := len(p)
	p = append(p, 0, 0, 0)
	p = putParam(p, piHDLCOpt, opt, 3)
	p = putParam(p, piN401Tx, infoI*8, 2)
	p = putParam(p, piN401Rx, infoR*8, 2)
	p = putParam(p, piKTx, winI, 1)
	p = putParam(p, piKRx, winR, 1)
	putGroup(p, g, giParam)
	if v42bis || zstd {
		g = len(p)
		p = append(p, 0, 0, 0)
		if v42bis {
			p = append(p, piV42bisSet, 3, 'V', '4', '2')
			p = putParam(p, piV42bisP0, uint32(p042), 1)
			p = putParam(p, piV42bisN2, uint32(c.DictSize), 2)
			p = putParam(p, piV42bisN7, uint32(c.MaxString), 1)
		}
		if zstd {
			p = append(p, piZstdSet, 3, 'Z', 'S', 'T')
			p = putParam(p, piZstdP0, uint32(p0), 1)
			p = putParam(p, piZstdWin, uint32(c.ZstdWindow), 1)
			p = putParam(p, piZstdDict, c.ZstdDict, 4)
		}
		putGroup(p, g, giPrivate)
	}
	// The Hayes sets first in the user data subfield, as a Hayes modem
	// has them: in a command when S46 asks for them, in a response when
	// the command of the remote had them too.
	user := false
	if a := &m.link.asked; a.Hayes != 0 && (!response || m.hayesRx) {
		p = putHayesSets(append(p, giUser), hayesOffer(a))
		user = true
	}
	if v44 {
		if !user {
			p = append(p, giUser)
		}
		p = append(p, piV44Set, 3, 'V', '4', '4')
		user = true
		p = putParam(p, piV44C0, 0, 1)
		p = putParam(p, piV44P0, uint32(p044), 1)
		// T: our encoder; R: our decoder (after XID they can differ).
		p = putParam(p, piV44P1T, uint32(c.V44Codewords), 2)
		p = putParam(p, piV44P1R, uint32(orDefault(c.V44CodewordsR, c.V44Codewords)), 2)
		p = putParam(p, piV44P2T, uint32(c.V44MaxString), 1)
		p = putParam(p, piV44P2R, uint32(orDefault(c.V44MaxStringR, c.V44MaxString)), 1)
		p = putParam(p, piV44P3T, uint32(c.V44History), 2)
		p = putParam(p, piV44P3R, uint32(orDefault(c.V44HistoryR, c.V44History)), 2)
	}
	if m.mnpUpgrade() && (!response || m.mnpAgreed) {
		if !user {
			p = append(p, giUser)
		}
		user = true
		at := len(p)
		p = append(p, piMNPI, 0, piMNPIID, 4, 'M', 'N', 'P', 'I')
		p = m.link.mnp.upgradeParams(p, !response)
		p[at+1] = byte(len(p) - at - 2)
	}
	if c.HST != 0 && m.state == lapmIdle && !m.wasUp {
		if !user {
			p = append(p, giUser)
		}
		p = append(p, piHSTSet, 3, 'H', 'S', 'T', piHSTCap, 2, hstOpts, byte(c.HST))
		p = putParam(p, piHSTF1, hstF1, 1)
	}
	f.size = len(p)
}

// fillInfo tells whether an I frame can be sent (8.4.1, 8.4.2.2): the
// remote is not busy, fewer than k frames are outstanding, and one
// waits to be sent (again, after a go back) or is filled now with up
// to N401 characters of the DTE.
func (m *lapm) fillInfo() bool {
	if m.peerBusy || uint32(seqDiff(m.vs, m.va)) >= m.txWin {
		return false
	}
	if m.txInfoFrame != m.infoList {
		return true
	}
	f := m.infoList
	n := m.link.readChars(f.buf[3 : 3+m.txInfo])
	if n <= 0 {
		return false
	}
	f.size = 3 + n
	m.infoList = f.next
	return true
}

// nextTxFrame returns the next frame for the framer: the oldest control
// frame that waits, else in the data phase (no negotiation running) an
// I frame if one can be sent, numbered now; nil for flags.
func (m *lapm) nextTxFrame() *Frame {
	if m.txCtrl != m.ctrlList {
		f := m.txCtrl
		m.txCtrl = f.next
		return f
	}
	if m.state != lapmData || m.config || !m.fillInfo() {
		return nil
	}
	f := m.txInfoFrame
	f.buf[0], f.buf[1], f.buf[2] = m.cmdAddr, m.vs<<1, m.vr<<1
	m.vs = (m.vs + 1) & seqMask
	if seqDiff(m.vs, m.va) > seqDiff(m.vsHi, m.va) {
		m.vsHi = m.vs
	}
	m.txInfoFrame = f.next
	if m.link.timer == 0 {
		m.timerStart()
	}
	return f
}

// txComplete tells that a frame is out. I frames are freed by their
// acknowledgement, control slots by the order of their ring. After the
// last control frame before the change to HST (our DM), the call
// changes to HST; after our XID response that agrees on MNP 10, the
// call changes to MNP.
func (m *lapm) txComplete(*Frame) {
	if m.hstPending && m.txCtrl == m.ctrlList {
		m.hstPending = false
		m.link.hstSwitch()
	}
	if m.mnpPending && m.txCtrl == m.ctrlList {
		m.mnpPending = false
		m.link.mnpUpgrade(false)
	}
}

// mnpUpgrade tells that the XIDs can agree on MNP 10 (-K1): MNP 10
// offered with the upgrade, before the link is first up, not HST, not
// V.76.
func (m *lapm) mnpUpgrade() bool {
	c := &m.link.cfg
	return c.MNP && c.MNP10 && c.MNP10Upgrade && !m.v76 && m.state == lapmIdle && !m.wasUp && m.link.hstBps == 0
}

// rxComplete takes a good frame from Hdlc. A frame that is too short,
// or an I frame longer than our largest information field, is dropped
// (8.1.3, 8.5.4). I and S frames are taken as the state allows, U
// frames in every state.
func (m *lapm) rxComplete(f *Frame) {
	if f.count < 2 {
		m.link.logf("err: ec: frame of %d octets dropped.", f.count)
		return
	}
	cmd := f.buf[0] == m.rspAddr
	ctrl := f.buf[1]
	m.fcsSeen(f, false)
	if ctrl&3 == 3 {
		if cmd {
			m.rxUnnumCmd(f)
		} else {
			m.rxUnnumRsp(f)
		}
		return
	}
	if f.count < 3 {
		m.logFrame("err: ec: I or S frame too short", cmd, f)
		return
	}
	if ctrl&1 == 0 {
		if f.count-3 > lapmMaxInfo {
			m.logFrame("err: ec: I frame too long", cmd, f)
			return
		}
		if m.validDataState() {
			m.rxInfoFrame(f)
		}
		return
	}
	if !m.validDataState() {
		return
	}
	if cmd {
		m.rxSuperCmd(f)
	} else {
		m.rxSuperRsp(f)
	}
}

// validDataState tells whether an I or S frame is for the data phase:
// not while disconnected (8.8). While we wait for the establishment,
// the frame means that the UA to our SABME was lost, so the data phase
// begins (8.3.2.1). While we wait for the release, the link is released
// at once.
func (m *lapm) validDataState() bool {
	switch m.state {
	case lapmEstab:
		m.connect()
		return true
	case lapmData:
		return true
	case lapmDisc:
		m.reset()
		m.state = lapmIdle
		m.link.logf("ec: released (data frame while releasing).")
		m.link.status(Released)
	}
	return false
}

// nrOk tells whether an N(R) is one that we can be sent (8.4.3.2): V(A)
// up to the highest V(S) since then. Else the frame is taken for one
// with a bad FCS: on a noisy line a frame of noise can pass the 16-bit
// FCS.
func (m *lapm) nrOk(nr byte) bool {
	if seqDiff(nr, m.va) <= seqDiff(m.vsHi, m.va) {
		return true
	}
	m.link.logf("err: ec: N(R) %d past V(S) %d (V(A) %d): frame ignored.", nr, m.vsHi, m.va)
	m.link.stats.RxErrors++
	return false
}

// ackInfo takes the N(R) of an I, RR, RNR or REJ frame (8.4.3.2): our I
// frames up to N(R) - 1 are acknowledged and freed. Out of timer
// recovery T401 stops when some were, and starts again while others are
// outstanding or the remote is busy. It returns the number freed.
func (m *lapm) ackInfo(nr byte) int {
	sent := seqDiff(m.vs, m.va)
	n := seqDiff(nr, m.va)
	for range n {
		m.sentInfo = m.sentInfo.next
	}
	m.va = (m.va + byte(n)) & seqMask
	if n > sent {
		m.vs = m.va
		m.txInfoFrame = m.sentInfo
	}
	if n != 0 && m.rtxCount == 0 {
		m.timerStop()
		if m.vs != m.va || m.peerBusy {
			m.timerStart()
		}
	}
	return n
}

// rejectInfo goes back N (8.4.4, 8.4.8): in the data phase the frames
// outstanding wait to be sent again from the oldest, before any new
// one.
func (m *lapm) rejectInfo() {
	if m.state != lapmData {
		return
	}
	n := seqDiff(m.vs, m.va)
	m.vs = m.va
	m.txInfoFrame = m.sentInfo
	m.link.stats.TxAgain += uint32(n)
}

// rxInfoFrame takes an I frame in the data phase (8.4.2, 8.4.7, 8.5.1):
// its N(R) first. It is discarded while we are busy (RNR when polled)
// or out of sequence (one REJ until the frame comes). Else its
// information goes to the DTE, what it does not take is held (our
// receiver busy until pushRest delivers it), V(R) goes on, and an
// answer goes unless an I frame acknowledges it.
func (m *lapm) rxInfoFrame(f *Frame) {
	ns, nr := f.buf[1]>>1, f.buf[2]>>1
	poll := f.buf[2]&1 != 0
	if !m.nrOk(nr) {
		return
	}
	m.ackInfo(nr)
	if m.busy {
		if poll {
			m.txSuper(m.rspAddr, sRNR, true)
		}
		return
	}
	if ns != m.vr {
		if !m.reject {
			m.txSuper(m.rspAddr, sREJ, poll)
			m.reject = true
		} else if poll {
			m.txSuper(m.rspAddr, sRR, true)
		}
		return
	}
	m.reject = false
	if m.held.deliver(m.link, f.buf[3:f.count]) {
		m.busy = true
	}
	m.vr = (m.vr + 1) & seqMask
	switch {
	case m.busy:
		m.txSuper(f.buf[0], sRNR, poll)
	case m.peerBusy || poll || !m.fillInfo():
		m.txSuper(f.buf[0], sRR, poll)
	}
}

// rxSuperCmd takes an S command in the data phase: RR and REJ clear the
// busy condition of the remote, RNR sets it (8.4.6), all acknowledge. A
// REJ out of timer recovery sends again from its N(R) (8.4.4 a). A poll
// is answered with the state of our receiver.
func (m *lapm) rxSuperCmd(f *Frame) {
	nr := f.buf[2] >> 1
	poll := f.buf[2]&1 != 0
	if !m.nrOk(nr) {
		return
	}
	switch f.buf[1] {
	case sRR:
		m.peerBusy = false
		m.ackInfo(nr)
	case sRNR:
		m.peerBusy = true
		m.ackInfo(nr)
		if m.rtxCount == 0 && m.link.timer == 0 {
			m.timerStart()
		}
		if poll {
			m.txSuper(m.rspAddr, m.rnrOrRR(), true)
		}
		return
	case sREJ:
		m.link.stats.Naks++
		m.peerBusy = false
		m.ackInfo(nr)
		if m.rtxCount == 0 {
			m.timerStop()
			m.rejectInfo()
		}
	case sSREJ:
		m.link.stats.Naks++
		m.logFrame("err: ec: SREJ", true, f)
		return
	default:
		m.logFrame("err: ec: unknown S frame", true, f)
		return
	}
	if poll || !m.fillInfo() {
		m.txSuper(m.rspAddr, m.rnrOrRR(), poll)
	}
}

// rnrOrRR returns the S frame that tells the state of our receiver.
func (m *lapm) rnrOrRR() byte {
	if m.busy {
		return sRNR
	}
	return sRR
}

// rxSuperRsp takes an S response in the data phase. With F 1 it ends
// our timer recovery (8.4.8); an unsolicited one is ignored (Table 9).
// An RNR keeps T401 running so that the polls go on (8.4.6). A REJ
// sends again from its N(R) out of timer recovery or with F 1 (8.4.4 a,
// b).
func (m *lapm) rxSuperRsp(f *Frame) {
	nr := f.buf[2] >> 1
	fin := f.buf[2]&1 != 0
	if fin && m.rtxCount == 0 {
		m.logFrame("err: ec: unsolicited final response", false, f)
		return
	}
	if !m.nrOk(nr) {
		return
	}
	switch f.buf[1] {
	case sRR:
		m.peerBusy = false
		m.ackInfo(nr)
		if fin {
			m.rejectInfo()
			m.timerStop()
		}
	case sRNR:
		m.peerBusy = true
		m.ackInfo(nr)
		if fin {
			m.rejectInfo()
			m.timerStop()
		}
		if m.rtxCount == 0 {
			m.timerStart()
		}
	case sREJ:
		m.link.stats.Naks++
		m.peerBusy = false
		m.ackInfo(nr)
		if m.rtxCount == 0 || fin {
			m.rejectInfo()
			m.timerStop()
		}
	case sSREJ:
		m.link.stats.Naks++
		m.logFrame("err: ec: SREJ", false, f)
	default:
		m.logFrame("err: ec: unknown S frame", false, f)
	}
}

// rxUnnumCmd takes a U command in any state. SABME establishes and is
// always accepted (8.3.2.1, 8.4.9.1). DISC releases (8.7.2), or gets a
// DM while disconnected (8.8). An XID is answered with what was agreed
// (8.10). A UI in the data phase can be a break (BRK, 8.13). TEST is
// not implemented.
func (m *lapm) rxUnnumCmd(f *Frame) {
	l := m.link
	p := f.buf[1] & pf
	switch f.buf[1] &^ pf {
	case uSABME:
		// No XID before the first SABME (8.3/V.42: the originator can
		// leave out the negotiation): the defaults of V.42.
		if m.state == lapmIdle && !m.wasUp && !m.xidDone && !m.v76 {
			m.xidDefaults()
		}
		m.fcsSeen(f, true)
		m.connect()
		m.txUnnum(m.rspAddr, uUA|p)
		m.timerStop()
	case uDISC:
		if m.state == lapmIdle {
			m.txUnnum(m.rspAddr, uDM|pf)
			break
		}
		m.reset()
		m.state = lapmIdle
		m.txUnnum(m.rspAddr, uUA|p)
		m.timerStop()
		l.logf("ec: released by the remote.")
		l.status(Released)
	case uXID:
		if m.ignoreZstd && m.xidHasZstd(f) {
			break
		}
		// An XID command that we cannot read, before the link is
		// first up: our response and the link have the defaults.
		if !m.rxXID(f, false) && m.state == lapmIdle && !m.wasUp && !m.v76 {
			m.xidDefaults()
		}
		if m.xidBad {
			m.xidError()
			break
		}
		m.txXID(m.rspAddr)
		// MNP 10 agreed: MNP once our response is out
		if m.mnpAgreed {
			m.mnpPending = true
			break
		}
		// Agreed: either FCS until the SABME tells which.
		if m.state == lapmIdle && !m.wasUp && !m.v76 {
			m.fcs32 = m.fcs32Asked && l.cfg.FCS32
			if m.fcs32 {
				l.hdlc.setRxFCS(rxFCS16 | rxFCS32)
			} else {
				l.hdlc.setRxFCS(rxFCS16)
			}
		}
	case uUI:
		// (a break, or an answer of the remote feature upgrade: a
		// Courier sends them in UI commands)
		switch {
		case m.state != lapmData:
		case f.count >= 3 && f.buf[2]&0x7f == uiBRK:
			m.rxBreak(f.buf[2:f.count], p)
		default:
			m.link.uiRx(f.buf[2:f.count])
		}
	case uTEST:
	default:
		m.logFrame("err: ec: unknown U frame", true, f)
	}
}

// rxUnnumRsp takes a U response. UA completes an establishment or a
// release. DM with F 1 answers our SABME or DISC (or a poll, in timer
// recovery) and ends the link; DM with F 0 asks for the link while it
// has not been up (8.8, Table 9), and ends the data phase (8.4.9.1).
// The XID that answers ours ends the negotiation, then the
// establishment begins. FRMR ends the data phase (8.5.6).
func (m *lapm) rxUnnumRsp(f *Frame) {
	l := m.link
	fin := f.buf[1]&pf != 0
	switch f.buf[1] &^ pf {
	case uUA:
		if m.state == lapmEstab {
			m.connect()
			m.timerStop()
		} else if m.state == lapmDisc {
			m.release(true)
		}
	case uDM:
		switch {
		case fin:
			if m.state == lapmEstab || m.state == lapmDisc {
				m.release(true)
			} else if m.state == lapmData && m.rtxCount != 0 {
				m.release(false)
			}
		case m.state == lapmIdle && !m.wasUp && m.link.hstBps != 0 && !m.link.caller:
			// HST both ways: the DM of the originator, where LAPM
			// establishes, is the change of a Courier to HST.
			m.link.hstSwitch()
		case m.state == lapmIdle && !m.wasUp && !m.hstPending:
			// Our XID sent again: the remote may have agreed to an
			// earlier one in a response that we did not get
			// (Appendix III.3/V.42), so its parameters are not known.
			if m.config && m.rtxCount != 0 && !m.v76 {
				m.config = false
				l.logf("ec: DM after our XID was sent again: parameters not known.")
				m.release(true)
				break
			}
			// Else the remote agreed to nothing: the defaults.
			if !m.xidDone && !m.v76 {
				m.xidDefaults()
			}
			m.config = false
			m.establish()
		case m.state == lapmData:
			m.release(false)
		}
	case uXID:
		m.rxXIDRsp(f)
	case uUI:
		if m.state == lapmData {
			m.link.uiRx(f.buf[2:f.count])
		}
	case uFRMR:
		if m.state == lapmData {
			m.rxFRMR(f)
		}
	default:
		m.logFrame("err: ec: unknown U frame", false, f)
	}
}

// release ends the link: sequence reset, disconnected, Released.
//
//   - stopT401: T401 stops too.
func (m *lapm) release(stopT401 bool) {
	m.reset()
	m.state = lapmIdle
	if stopT401 {
		m.timerStop()
	}
	m.link.logf("ec: released.")
	m.link.status(Released)
}

// rxFRMR takes an FRMR in the data phase: the remote found a frame of
// ours that sending again cannot mend (8.2.4.12), and the connection
// ends (8.5.6, 8.4.9.2), a protocol failure.
func (m *lapm) rxFRMR(f *Frame) {
	m.link.logf("err: ec: FRMR % x: release.", f.buf[2:min(f.count, 7)])
	m.link.stats.Failed = true
	m.release(true)
}

// establish is L-ESTABLISH (8.3): SABME after a sequence reset, T401 for
// the UA.
func (m *lapm) establish() {
	m.reset()
	m.state = lapmEstab
	m.txUnnum(m.cmdAddr, uSABME|pf)
	m.timerStart()
}

// xidUnsure tells whether an XID response that comes now can answer an
// XID that we sent before our offer changed. XID responses have no
// sequence number, but the remote answers each XID command once at
// most, and in the order of the commands: of the responses after the
// change, only the first xidOld can answer an earlier offer. Only
// before the link is first up.
func (m *lapm) xidUnsure() bool {
	return m.noZstd && m.state == lapmIdle && !m.wasUp && !m.v76 && m.xidRsp <= m.xidOld
}

// xidStale tells that the XID response f names zstd after our offer
// changed to one without it.
func (m *lapm) xidStale(f *Frame) bool { return m.noZstd && m.xidHasZstd(f) }

// xidHasZstd tells that the XID f has the private set of zstd.
func (m *lapm) xidHasZstd(f *Frame) bool {
	x := f.buf[2:f.count]
	if len(x) < 1 || x[0] != fiGeneral {
		return false
	}
	zstd := false
	none := func(byte, []byte) {}
	forEachGroup(x, none, func(pi byte, pv []byte) {
		if pi == piZstdSet && string(pv) == "ZST" {
			zstd = true
		}
	}, none)
	return zstd
}

// rxXIDRsp takes the XID response f of the remote to our XID. One that
// names zstd after our offer changed is stale: passed over. One that
// can still answer the earlier offer (xidUnsure) is held, and our XID
// goes again at once with T401 from the start (counted against N400):
// its response comes after those to the earlier offer. A later
// response replaces the held one. Else (or after N400 retransmissions)
// the response settles the negotiation (xidCommit).
func (m *lapm) rxXIDRsp(f *Frame) {
	if !m.config {
		return
	}
	l := m.link
	if m.noZstd && m.state == lapmIdle && !m.wasUp {
		m.xidRsp++
	}
	if m.xidStale(f) {
		l.logf("ec: XID response with zstd after our offer without it: ignored.")
		return
	}
	if m.xidUnsure() && m.rtxCount < maxRtx && f.count >= 3 && f.buf[2] == fiGeneral {
		m.xidHeld = append(m.xidHeld[:0], f.buf[:f.count]...)
		l.logf("ec: XID response %d after our offer changed (%d sent before): it can answer the earlier offer, held; XID sent again.",
			m.xidRsp, m.xidOld)
		m.rtxCount++
		m.txXID(m.cmdAddr)
		l.setTimer(m.t401Bits(), timerT401)
		return
	}
	m.xidCommit(f)
}

// xidCommitHeld settles the negotiation with the held XID response
// (xidCommit): no later response came before N400.
func (m *lapm) xidCommitHeld() {
	held := m.xidHeld
	m.xidHeld = nil
	m.link.logf("ec: no other XID response: the held one taken.")
	m.xidCommit(&Frame{buf: held, count: len(held), size: len(held)})
}

// xidCommit takes the XID response f that settles our negotiation, then
// the establishment begins (or, in the data phase, our receiver is free
// again). Before the link is first up, a response that we cannot read
// ends the link.
func (m *lapm) xidCommit(f *Frame) {
	m.xidHeld = nil
	if !m.rxXID(f, true) && m.state == lapmIdle && !m.wasUp && !m.v76 {
		m.config = false
		m.link.logf("ec: XID response not read: release.")
		m.release(true)
		return
	}
	m.config = false
	if m.xidBad {
		m.xidError()
		return
	}
	m.timerStop()
	switch {
	case m.mnpAgreed:
		// MNP 10 agreed: the LA that confirms the LRs next
		m.mnpAgreed = false
		m.link.mnpUpgrade(true)
	case m.state == lapmIdle && !m.wasUp && m.link.hstBps != 0:
		// HST both ways: a DM (F 0, with the 16-bit FCS) as a
		// Courier sends it, then HST, where the SABME goes.
		m.link.hdlc.setTxFCS32(false)
		m.txUnnum(m.rspAddr, uDM)
		m.hstPending = true
	case m.state == lapmIdle:
		m.establish()
	case m.state == lapmData:
		m.busy = false
		m.txSuper(m.cmdAddr, sRR, false)
	}
}

// rxXID reads the XID of the remote (12.2.2), a response to ours or a
// command. What we do not know is passed over. k and N401 are settled
// by 9.2.3 and 9.2.4; the V.42bis compression that it asks for goes to
// the Link, which decides. It returns false if the XID has no general
// purpose format.
func (m *lapm) rxXID(f *Frame, response bool) bool {
	l := m.link
	x := f.buf[2:f.count]
	kind := "command"
	if response {
		kind = "response"
	}
	if len(x) < 1 || x[0] != fiGeneral {
		l.logf("ec: XID %s without parameters.", kind)
		return false
	}
	if m.state == lapmIdle && !m.wasUp {
		m.xidDone = true
	}
	r := Config{DictSize: v42bisDfltN2, MaxString: v42bisDfltN7}
	hdlc32 := false
	p0 := 0
	// The directions of Table 11a are those of the initiator: ours when
	// this answers our command.
	infoI, infoR, winI, winR := &m.rxInfo, &m.txInfo, &m.rxWin, &m.txWin
	if response {
		infoI, infoR, winI, winR = &m.txInfo, &m.rxInfo, &m.txWin, &m.rxWin
	}
	param := func(pi byte, pv []byte) {
		v := getBE(pv)
		switch pi {
		case piHDLCOpt:
			// Bit position 17: the low-order bit of the third octet.
			hdlc32 = len(pv) >= 3 && pv[2]&1 != 0
		case piN401Tx:
			*infoI = settle(*infoI, v/8, lapmDfltInfo)
		case piN401Rx:
			*infoR = settle(*infoR, v/8, lapmDfltInfo)
		case piKTx:
			*winI = settle(*winI, v, lapmDfltWin)
		case piKRx:
			*winR = settle(*winR, v, lapmDfltWin)
		}
	}
	zstdSet, zstdP0 := false, 0
	r.ZstdWindow = compress.ZstdWindowLog
	priv := func(pi byte, pv []byte) {
		switch pi {
		case piZstdSet:
			zstdSet = string(pv) == "ZST"
		case piZstdP0:
			zstdP0 = bounded(getBE(pv))
		case piZstdWin:
			r.ZstdWindow = min(bounded(getBE(pv)), 31)
		case piZstdDict:
			r.ZstdDict = getBE(pv)
		case piV42bisP0:
			p0 = int(getLE(pv) & 3)
		case piV42bisN2:
			r.DictSize = bounded(getBE(pv))
		case piV42bisN7:
			r.MaxString = bounded(getBE(pv))
		}
	}
	hstSet := false
	var mnpi []byte
	hstOffer, hstRates := 0, 0
	v44Set, v44P0 := false, 0
	// The V.44 P1T, P1R, P2T, P2R, P3T and P3R; 0 when not sent.
	var v44P [6]int
	var hayes hayesSetParser
	user := func(pi byte, pv []byte) {
		hayes.param(pi, pv)
		switch {
		case pi == piV44Set:
			v44Set = string(pv) == "V44"
			return
		case pi == piV44P0:
			v44P0 = bounded(getBE(pv))
			return
		case pi >= piV44P1T && pi <= piV44P3R:
			v44P[pi-piV44P1T] = bounded(getBE(pv))
			return
		}
		switch pi {
		case piHSTSet:
			// (piMNPI too)
			switch {
			case string(pv) == "HST":
				hstSet = true
			case len(pv) >= 6 && pv[0] == piMNPIID && pv[1] == 4 && string(pv[2:6]) == "MNPI":
				mnpi = pv[6:]
			}
		case piHSTCap:
			if len(pv) == 2 {
				hstOffer, hstRates = int(pv[0]), int(pv[1])
			}
		}
	}
	forEachGroup(x, param, priv, user)
	// The Hayes sets: kept for our response, and to the link.
	r.HayesRx = hayes.sets
	if m.hayesRx = hayes.sets.HMP; m.hayesRx {
		h := hayes.sets
		l.logf("ec: XID %s with the Hayes sets: AFT %02x/%02x, HMP %02x/%02x.", kind, h.AftP1, h.AftP2, h.HmpP1, h.HmpP2)
	}
	if hstSet && hstOffer&hstOpts != 0 {
		r.HST = hstRates
	}
	// -K1 at both ends: the parameters of MNP agreed as those of an LR
	// (the MNP of the responder starts now)
	m.mnpAgreed = false
	if mnpi != nil && m.mnpUpgrade() {
		l.mnp.start(response)
		m.mnpAgreed = l.mnp.upgradeRx(mnpi, response)
		then := "not agreed, V.42 on"
		if m.mnpAgreed {
			then = "MNP 10 from now on"
		}
		l.logf("ec: XID %s with MNP's parameters: %s.", kind, then)
	}
	// V.44: T is the encoder of the remote, R its decoder, in a command
	// and in a response (7.4/V.44). Its P0, when it asks for a
	// direction, says which directions the call has.
	r.V44Codewords = orDefault(v44P[0], v44DfltP1)
	r.V44CodewordsR = orDefault(v44P[1], v44DfltP1)
	r.V44MaxString = orDefault(v44P[2], v44DfltP2)
	r.V44MaxStringR = orDefault(v44P[3], v44DfltP2)
	r.V44History = orDefault(v44P[4], 3*r.V44Codewords)
	r.V44HistoryR = orDefault(v44P[5], 3*r.V44CodewordsR)
	// Each set has its own P0: the directions that the remote offers
	// (or agreed to) for that algorithm.
	r.V44 = v44Set && v44P0 != 0
	r.Comp42 = p0
	if r.V44 {
		r.Comp44 = v44P0 & 3
	}
	if response {
		r.Comp42, r.Comp44 = swapDirs(r.Comp42), swapDirs(r.Comp44)
	}
	r.Comp = r.Comp42 | r.Comp44
	// zstd likewise (a response that names it has only it).
	r.Zstd = zstdSet && zstdP0 != 0
	if r.Zstd {
		r.Comp = zstdP0 & 3
		if response {
			r.Comp = swapDirs(r.Comp)
		}
	}

	// The 32-bit FCS before the link is first up: a command asks for
	// it; a response to ours that asked agrees, and our frames have it
	// from the SABME on, while either can come back until the first
	// FCS-32 does.
	if m.state == lapmIdle && !m.wasUp && !m.v76 {
		if !response {
			m.fcs32Asked = hdlc32
		} else {
			m.fcs32 = hdlc32 && l.cfg.FCS32
			l.hdlc.setTxFCS32(m.fcs32)
			if m.fcs32 {
				l.hdlc.setRxFCS(rxFCS16 | rxFCS32)
			} else {
				l.hdlc.setRxFCS(rxFCS16)
			}
		}
	}
	// Once the link has been up, k and N401 only: the compression
	// stays as agreed (Table 11b note 3).
	if m.wasUp {
		m.xidBad = false
		l.logf("ec: XID %s after the link was up: k %d/%d, N401 %d/%d, the compression as agreed.",
			kind, m.txWin, m.rxWin, m.txInfo, m.rxInfo)
		return true
	}
	fcs := ""
	if (response && m.fcs32) || (!response && hdlc32) {
		fcs = ", FCS-32"
	}
	alg := ""
	switch {
	case r.Zstd && r.V44:
		alg = " (zstd, V.44)"
	case r.Zstd:
		alg = " (zstd)"
	case r.V44:
		alg = " (V.44)"
	}
	l.logf("ec: XID %s: compression %d%s, k %d/%d, N401 %d/%d%s.", kind, r.Comp, alg, m.txWin, m.rxWin, m.txInfo, m.rxInfo, fcs)
	m.xidBad = !l.updateConfig(r)
	return true
}

// xidDefaults sets the defaults of V.42 (9.2) when no XID was agreed
// before the link is first up: no compression, the 16-bit FCS, k 15 and
// N401 128, the same at the two ends.
func (m *lapm) xidDefaults() {
	l := m.link
	m.xidDone, m.hayesRx = true, false
	m.fcs32Asked, m.fcs32 = false, false
	m.txWin, m.rxWin = lapmDfltWin, lapmDfltWin
	m.txInfo, m.rxInfo = lapmDfltInfo, lapmDfltInfo
	l.hdlc.setTxFCS32(false)
	l.hdlc.setRxFCS(rxFCS16)
	l.logf("ec: no XID agreed: V.42's defaults.")
	l.updateConfig(Config{})
}

// rxBreak takes a BRK message (8.13.3.2, 12.3.1) in the UI command x.
// A new one (N(SB) = V(RB)) is logged (the DTE interface has no break
// signal) and V(RB) changes. A destructive one resets the state of the
// link (Table 5, note a): the data not delivered and not sent is
// discarded, the sequence variables are 0 and the compression starts
// again. The BRKACK answers new and repeated BRKs.
//
//   - p: the P bit of the command.
func (m *lapm) rxBreak(x []byte, p byte) {
	l := m.link
	if x[0]>>7 == m.vrb {
		discard := len(x) >= 2 && x[1]&0x80 != 0
		l.logf("ec: break (destructive %v): not passed to the DTE.", discard)
		m.vrb ^= 1
		if discard {
			m.reset()
			m.held.clear()
			m.timerStop()
			l.compRestart()
		}
	}
	f := m.ctrlFrame()
	if f == nil {
		return
	}
	f.buf[0], f.buf[1], f.buf[2] = m.rspAddr, uUI|p, m.vrb<<7|uiBRKACK
	f.size = 3
}

// xidError is a procedural error in the XID of the remote before the
// link is first up (a compression parameter less than its minimum): the
// connection stops, no response and no SABME, and the defaults for a
// SABME that comes after it.
func (m *lapm) xidError() {
	m.xidBad = false
	m.link.logf("err: ec: XID with a compression parameter out of range: procedural error, release.")
	if !m.wasUp && !m.v76 {
		m.xidDefaults()
	}
	m.reset()
	m.state = lapmIdle
	m.timerStop()
	m.link.status(Released)
}

// fcsSeen looks at the FCS of a received frame while the 32-bit FCS is
// agreed and Hdlc takes either. At the answerer the FCS of the SABME
// tells which the link has from now on, both ways (8.10.2). At the
// originator, the first frame with an FCS-32 ends the 16-bit checks.
//
//   - sabme: f is the SABME.
func (m *lapm) fcsSeen(f *Frame, sabme bool) {
	h := &m.link.hdlc
	if m.v76 || !m.fcs32 || h.rxFCS != rxFCS16|rxFCS32 {
		return
	}
	if m.link.caller {
		if f.fcs32 {
			h.setRxFCS(rxFCS32)
			m.link.logf("ec: FCS-32 both ways.")
		}
		return
	}
	if !sabme {
		return
	}
	m.fcs32 = f.fcs32
	h.setTxFCS32(m.fcs32)
	if m.fcs32 {
		h.setRxFCS(rxFCS32)
		m.link.logf("ec: SABME with an FCS-32: it both ways.")
	} else {
		h.setRxFCS(rxFCS16)
		m.link.logf("ec: SABME with an FCS-16: it both ways.")
	}
}

// logFrame writes a line about the frame f: title, then its length and
// first octets.
//
//   - cmd: f is a command, else a response.
func (m *lapm) logFrame(title string, cmd bool, f *Frame) {
	kind := "response"
	if cmd {
		kind = "command"
	}
	var b strings.Builder
	for _, c := range f.buf[:min(f.count, 3)] {
		fmt.Fprintf(&b, " %02x", c)
	}
	m.link.logf("%s (%s, %d octets):%s.", title, kind, f.count, b.String())
}
