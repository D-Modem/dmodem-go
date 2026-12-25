// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// MNP 2 to 4 is the alternative procedure of V.42 (Annex A of V.42
// (10/96)): the error correction of the modems from before LAPM. It is
// a port of link/mnp.cpp of the C++ modem without MNP 7 and MNP 10.
//
// The establishment (LR, LR, LA) goes in start-stop octets (mnpAsync:
// SYN DLE STX, the header and the information with each DLE doubled,
// DLE ETX, an FCS of x^16 + x^15 + x^2 + 1). The data phase uses what
// the LRs agreed: octets (framing mode 2) or HDLC frames (mode 3, Hdlc:
// flags, zero insertion, the FCS-16 of LAPM). LT frames carry the data,
// numbered modulo 256. LA frames acknowledge them and give credit (up to
// k frames outstanding). LN and LNA carry a break. LD ends the
// connection. The timers count transmitted bits at the rate of the
// pump, as T401 of LAPM does.

const (
	mnpMaxK    = 8   // the LT frames outstanding that we offer
	mnpMaxInfo = 256 // the largest information field (N401)
	mnpDflInfo = 64  // N401 without parameter 4

	mnpN400     = 12 // the retransmissions of one LT
	mnpEstTries = 3  // the LRs sent before the establishment stops
)

// The octets of the start-stop framing (A.3/V.42).
const (
	mnpSYN = 0x16
	mnpDLE = 0x10
	mnpSTX = 0x02
	mnpETX = 0x03
)

// The frame types.
const (
	mnpLR  = 1
	mnpLD  = 2
	mnpLT  = 4
	mnpLA  = 5
	mnpLN  = 6
	mnpLNA = 7
)

// The parts of an LR about compression. Parameter 9 has MNP 5 (0x01),
// MNP 7 (0x02) and the short form of V.42bis (0x04, 0x08, 0x10: both
// directions, N2 512, 1024 or 2048, N7 32). Parameter 14 (0x0E) is the
// long form of V.42bis: P0 (0x01: the initiator to the responder, 0x02:
// back), P1 (N2, the high octet first) and P2 (N7).
const (
	mnpParamV42bis = 0x0E
	mnpP9MNP5      = 0x01
	mnpP9MNP7      = 0x02
	mnpP9V42bis    = 0x1C
	mnpShortN7     = 32
)

// crcMNP returns the FCS of A.3.6 (x^16 + x^15 + x^2 + 1, bits
// reflected, from 0) after one more octet.
func crcMNP(crc uint16, c byte) uint16 {
	crc ^= uint16(c)
	for range 8 {
		if crc&1 != 0 {
			crc = crc>>1 ^ 0xa001
		} else {
			crc >>= 1
		}
	}
	return crc
}

// mnpParam returns the first octet of the variable parameter typ in a
// header h, from the octet start; -1 if it has none.
func mnpParam(h []byte, start int, typ byte) int {
	for i := start; i+2 <= len(h); i += 2 + int(h[i+1]) {
		if i+2+int(h[i+1]) > len(h) {
			break
		}
		if h[i] == typ && h[i+1] >= 1 {
			return int(h[i+2])
		}
	}
	return -1
}

// mnpParamN returns the value of the parameter typ in an LR h if its
// length is n; nil if not.
func mnpParamN(h []byte, typ byte, n int) []byte {
	for i := 3; i+2 <= len(h) && i+2+int(h[i+1]) <= len(h); i += 2 + int(h[i+1]) {
		if h[i] == typ {
			if int(h[i+1]) == n {
				return h[i+2 : i+2+n]
			}
			return nil
		}
	}
	return nil
}

// mnpAsync is the start-stop framing of MNP (A.3/V.42): each frame is
// SYN DLE STX, its body (header and information) with each DLE doubled,
// DLE ETX and the FCS (over the body and the ETX, its low octet first).
// There are marks between the frames.
type mnpAsync struct {
	bitFramer
	mnp *mnp

	txFrame *Frame
	txState int
	txStep  int  // the octet within the start and the end
	txDLE   bool // a DLE to double
	txFCS   uint16

	rxState int
	rxFrame Frame
	rxBuf   [3 + 300]byte
	rxFCS   uint16
	rxFCSLo byte
}

// The states of the transmitter of mnpAsync.
const (
	mtxIdle = iota
	mtxStart
	mtxBody
	mtxEnd
	mtxDone
)

// The states of the receiver of mnpAsync.
const (
	mrxHunt = iota
	mrxSyn
	mrxDle
	mrxBody
	mrxBodyDle
	mrxFCS1
	mrxFCS2
)

// start starts the framing of a call: no frame going out, the receiver
// hunting for SYN.
func (a *mnpAsync) start(l *Link, m *mnp) {
	a.framerStart(l)
	a.mnp = m
	a.txFrame = nil
	a.txState = mtxIdle
	a.rxFrame = Frame{buf: a.rxBuf[:], size: len(a.rxBuf)}
	a.rxRestart(mrxHunt)
}

// startInFrame is the end of a detection phase that took SYN DLE STX:
// the body of the frame follows.
//
//   - rx: the bits of the detection phase after the STX.
func (a *mnpAsync) startInFrame(rx bitQueue) {
	a.rx = rx
	a.rxRestart(mrxBody)
	a.rxScan()
}

// txFill queues the next character of the frame of mnp: SYN DLE STX,
// the body with each DLE doubled, DLE ETX, the FCS. mnp hears that the
// frame is out after its last character. It returns false when there
// is no frame (marks).
func (a *mnpAsync) txFill() bool {
	switch a.txState {
	case mtxIdle:
		if a.txFrame = a.mnp.nextOctetFrame(); a.txFrame == nil {
			return false
		}
		a.link.stats.TxFrames++
		a.txFrame.count = 0
		a.txFCS, a.txDLE, a.txStep = 0, false, 0
		a.txState = mtxStart
		fallthrough
	case mtxStart:
		a.tx.putChar([3]byte{mnpSYN, mnpDLE, mnpSTX}[a.txStep])
		if a.txStep++; a.txStep == 3 {
			a.txState = mtxBody
		}
		return true
	case mtxBody:
		if a.txDLE {
			a.txDLE = false
			a.tx.putChar(mnpDLE)
			return true
		}
		if f := a.txFrame; f.count < f.size {
			c := f.buf[f.count]
			f.count++
			a.txFCS = crcMNP(a.txFCS, c)
			a.txDLE = c == mnpDLE
			a.tx.putChar(c)
			return true
		}
		a.txStep = 0
		a.txState = mtxEnd
		fallthrough
	case mtxEnd:
		switch a.txStep {
		case 0:
			a.tx.putChar(mnpDLE)
		case 1:
			a.txFCS = crcMNP(a.txFCS, mnpETX)
			a.tx.putChar(mnpETX)
		case 2:
			a.tx.putChar(byte(a.txFCS))
		default:
			a.tx.putChar(byte(a.txFCS >> 8))
			a.txState = mtxDone
		}
		a.txStep++
		return true
	case mtxDone:
		// The frame is out. The next one, if mnp still sends octets.
		f := a.txFrame
		a.txFrame = nil
		a.txState = mtxIdle
		a.mnp.txComplete(f)
		return a.txFill()
	}
	return false
}

// rxRestart starts a new frame from the state s (mrxHunt, or mrxBody
// when its start is in).
func (a *mnpAsync) rxRestart(s int) {
	a.rxState = s
	a.rxFrame.count = 0
	a.rxFCS = 0
}

// rxScan takes the received characters after their marks.
func (a *mnpAsync) rxScan() {
	for {
		c, ok := a.rx.takeChar(false)
		if !ok {
			return
		}
		a.rxChar(c)
	}
}

// rxChar takes one received character. SYN DLE STX starts a frame, DLE
// DLE in it is a DLE, DLE ETX ends it and the FCS follows. A good frame
// of two octets or more goes to mnp; a bad one is counted.
func (a *mnpAsync) rxChar(c byte) {
	switch a.rxState {
	case mrxHunt:
		if c == mnpSYN {
			a.rxState = mrxSyn
		}
	case mrxSyn:
		switch c {
		case mnpDLE:
			a.rxState = mrxDle
		case mnpSYN:
		default:
			a.rxState = mrxHunt
		}
	case mrxDle:
		switch c {
		case mnpSTX:
			a.rxRestart(mrxBody)
		case mnpSYN:
			a.rxState = mrxSyn
		default:
			a.rxState = mrxHunt
		}
	case mrxBody:
		if c == mnpDLE {
			a.rxState = mrxBodyDle
			return
		}
		a.rxBody(c)
	case mrxBodyDle:
		switch c {
		case mnpDLE:
			a.rxState = mrxBody
			a.rxBody(c)
		case mnpETX:
			a.rxFCS = crcMNP(a.rxFCS, mnpETX)
			a.rxState = mrxFCS1
		default:
			a.link.logf("mnp: DLE 0x%02x in a frame.", c)
			a.mnp.rxBadFrame(false)
			if c == mnpSTX {
				a.rxRestart(mrxBody) // a new frame
			} else {
				a.rxRestart(mrxHunt)
			}
		}
	case mrxFCS1:
		a.rxFCSLo = c
		a.rxState = mrxFCS2
	case mrxFCS2:
		switch {
		case uint16(a.rxFCSLo)|uint16(c)<<8 != a.rxFCS:
			a.link.logf("mnp: rx frame fcs error.")
			a.link.stats.RxErrors++
			a.mnp.rxBadFrame(false)
		case a.rxFrame.count < 2:
			a.link.logf("mnp: rx frame too short.")
			a.mnp.rxBadFrame(false)
		default:
			a.link.stats.RxFrames++
			a.mnp.rxFrame(&a.rxFrame, false)
		}
		a.rxRestart(mrxHunt)
	}
}

// rxBody adds one octet to the body of the received frame.
func (a *mnpAsync) rxBody(c byte) {
	f := &a.rxFrame
	if f.count == f.size {
		a.link.logf("mnp: rx frame overflow.")
		a.mnp.rxBadFrame(false)
		a.rxRestart(mrxHunt)
		return
	}
	f.buf[f.count] = c
	f.count++
	a.rxFCS = crcMNP(a.rxFCS, c)
}

// The phases of mnp.
const (
	mnpIdle    = iota
	mnpInit    // the marks of the initiator before its LR
	mnpRequest // the LR of the initiator is out; it waits for one
	mnpConfirm // its LA is to go (then the data phase)
	mnpListen  // the responder waits for an LR
	mnpRespond // its LR is out; it waits for the LA
	mnpData    // the data phase
	mnpDisc    // LD to go, then released
)

// mnpSlot is the buffer of one LT frame.
type mnpSlot struct {
	frame Frame
	buf   [5 + mnpMaxInfo]byte
}

// mnp is the procedure of MNP: the establishment as initiator (the
// originator) or responder, the data phase and LD.
type mnp struct {
	link      *Link
	phase     int
	initiator bool
	bitTx     bool // the frames go out in HDLC (mode 3, data phase)

	// Our offer.
	ourMode, ourK, ourN401, ourOpt int
	ourMNP5, ourMNP7               bool
	ourV42                         int  // the V.42bis directions (Config.Comp), 0: not offered
	offerV42                       bool // the initiator offers V.42bis in its LR
	ourN2, ourN7                   int

	// What the LRs agreed.
	mode, k, n401, opt int
	mnp5, mnp7         bool
	v42Comp            int // the V.42bis directions, as Config.Comp
	v42N2, v42N7       int
	v42Long            bool // the responder answers with parameter 14
	lrN401             int  // N401 agreed, before the 256-octet optimization
	lrOpt              bool // the LR of the initiator had parameter 8

	// The establishment.
	tries     int
	heard     bool // a frame came, good or bad
	dataHeard bool // a frame came in the data phase
	relr      bool // our LR again (t404Expired)
	relrDone  bool // (once in a call)
	ldReason  int
	lrDue     bool
	ldDue     bool

	// The timers: the bits left, 0 when stopped.
	tStart, t401, t402, t404 int

	// Sending: V(S) the next new N(S), the oldest not acknowledged,
	// the next to send (again); the last N(R) and N(k) of the remote.
	vs, una, nxt byte
	nr, nk       byte
	haveLA       bool // an LA came in the data phase
	rtxCount     int
	dupIgnore    int // duplicate LAs from the frames sent before our retransmission

	// Receiving: V(R), the LTs not acknowledged, an LA due, V(R) - 1
	// seen once, the DTE busy (no credit).
	vr, vra byte
	unacked int
	laDue   bool
	dupSeen bool
	busy    bool
	lnaDue  bool
	lnaNR   byte
	backlog backlog
	ltSent  int
	ltAgain int
	ltRcvd  int
	ctrl    Frame
	ctrlBuf [96]byte
	slot    [mnpMaxK]mnpSlot

	mnp10
}

// rate returns the rate of the pump (a nominal 28800 bit/s if not
// known).
func (m *mnp) rate() int {
	if r := m.link.owner.TxRate(); r != 0 {
		return r
	}
	return nominalRate
}

// t401Est returns T401 of the establishment (0.5 to 9 s): 2 s, and the
// time of three LRs (at 300 bit/s an LR takes a second).
func (m *mnp) t401Est() int { return m.rate()*2 + 3*40*10 }

// t401Data returns T401 of the data phase (A.7.5.1): k frames of N401
// octets and an LA at the rate of the line, and a round trip of 1 s.
func (m *mnp) t401Data() int {
	lb, lf := 10, 7
	if m.mode == 3 {
		lb, lf = 8, 4
	}
	llt, lla := 5, 8
	if m.opt&2 != 0 {
		llt, lla = 3, 4
	}
	return m.k*lb*(lf+llt+m.n401) + lb*(lf+lla) + m.rate()
}

// t404 returns T404 (A.7.5.4): 3 s at 2400 bit/s and above, else 7 s.
func t404(rate int) int {
	if rate >= 2400 {
		return rate * 3
	}
	return rate * 7
}

// init prepares a call: our offer from cfg and the buffers of the LT
// frames.
func (m *mnp) init(l *Link, cfg Config) {
	m.link = l
	m.phase = mnpIdle
	m.ourMode = 3
	if cfg.MNPMode == 2 {
		m.ourMode = 2
	}
	m.ourK = clampDefault(cfg.MNPK, mnpMaxK)
	m.ourN401 = clampDefault(cfg.MNPInfo, mnpMaxInfo)
	// The 256-octet optimization only with N401 256.
	m.ourOpt = 2
	if m.ourN401 == mnpMaxInfo {
		m.ourOpt = 3
	}
	m.ourMNP5, m.ourMNP7 = cfg.MNP5, cfg.MNP7
	// V.42bis with the coders of the link, at what an LR can carry
	// (P1 512 or more, P2 6 to 32).
	m.ourN2 = min(cfg.DictSize, 0xffff)
	m.ourN7 = min(cfg.MaxString, mnpShortN7)
	m.ourV42 = 0
	if l.enc.Ready() && m.ourN2 >= 512 && m.ourN7 >= 6 {
		m.ourV42 = cfg.Comp & cfg.Comp42 & 3
	}
	m.offerV42 = cfg.MNPV42bis
	m.v42Comp, m.v42Long = 0, false
	for i := range m.slot {
		m.slot[i].frame = Frame{buf: m.slot[i].buf[:]}
	}
	m.ctrl = Frame{buf: m.ctrlBuf[:]}
	m.t401, m.t402, m.t404, m.tStart = 0, 0, 0, 0
	m.m10Init(cfg)
}

// clampDefault returns v within 1 and top, top when v is 0.
func clampDefault(v, top int) int {
	if v <= 0 || v > top {
		return top
	}
	return v
}

// exit ends the call: what the data phase did goes to the log.
func (m *mnp) exit() {
	if m.link != nil && (m.ltSent != 0 || m.ltRcvd != 0) {
		m.link.logf("mnp: %d LTs sent (%d again), %d received.", m.ltSent, m.ltAgain, m.ltRcvd)
	}
	if m.link != nil {
		m.m10Exit()
	}
	m.ltSent, m.ltAgain, m.ltRcvd = 0, 0, 0
	m.phase = mnpIdle
	m.t401, m.t402, m.t404, m.tStart = 0, 0, 0, 0
	m.backlog.clear()
}

// start begins the establishment: the initiator sends its LR after
// some marks, the responder waits for one. The defaults are agreed
// until the LRs tell more.
func (m *mnp) start(initiator bool) {
	m.initiator = initiator
	m.tries = 0
	m.heard = false
	m.relr, m.relrDone = false, false
	m.bitTx = false
	m.ldReason = 0
	m.lrDue, m.laDue, m.ldDue, m.lnaDue = false, false, false, false
	m.mode, m.k, m.n401, m.opt = 2, 1, mnpDflInfo, 0
	m.mnp5, m.mnp7, m.lrOpt = false, false, false
	m.v42Comp, m.v42N2, m.v42N7, m.v42Long = 0, 0, 0, false
	m.vr = 1
	m.busy = false
	m.m10StartLink()
	m.t401, m.t402, m.t404, m.tStart = 0, 0, 0, 0
	if initiator {
		m.phase = mnpInit
		// 64 characters of marks first, as before the ODPs.
		m.tStart = 64 * 10
	} else {
		m.phase = mnpListen
		m.tries = 1
		m.t401 = m.t401Est()
	}
}

// clock counts bits more that went out, and runs the timers that run
// out. With MNP 10 nothing runs while the pumps change.
func (m *mnp) clock(bits int) {
	if !m.m10Clock(bits) {
		return
	}
	if m.tStart > 0 {
		if m.tStart -= bits; m.tStart <= 0 {
			// The LR of the initiator after the marks.
			m.tStart = 0
			if m.phase == mnpInit {
				m.phase = mnpRequest
				m.tries = 1
				m.lrDue = true
				m.t401 = m.t401Est()
			}
		}
	}
	if m.t402 > 0 {
		if m.t402 -= bits; m.t402 <= 0 {
			m.t402 = 0
			if m.unacked != 0 {
				m.laDue = true
			}
		}
	}
	if m.t404 > 0 {
		if m.t404 -= bits; m.t404 <= 0 {
			m.t404 = 0
			if m.phase == mnpData {
				m.t404Expired()
			}
		}
	}
	if m.t401 > 0 {
		if m.t401 -= bits; m.t401 <= 0 {
			m.t401 = 0
			m.t401Expired()
		}
	}
}

// t404Expired is the end of T404 in the data phase: an LA (A.7.3.3).
// Once in a call, an initiator that has heard nothing from the
// responder in the data phase and has sent no LT sends its LR again in
// place of the LA: some modems retrain just after the connection, and
// then wait for a new LR. A responder that is in the data phase
// answers with an LA or an LT, and the data phase goes on (resumeData).
func (m *mnp) t404Expired() {
	if m.initiator && !m.upgraded && !m.dataHeard && !m.relrDone && m.vs == 1 {
		m.link.logf("mnp: nothing from the responder: the LR again.")
		m.relr, m.relrDone = true, true
		m.phase = mnpRequest
		m.bitTx = false
		m.tries = 1
		m.lrDue = true
		m.t401 = m.t401Est()
		return
	}
	m.laDue = true
}

// resumeData goes back to the data phase after the LR again: the
// responder did not answer it, or it sent a frame of the data phase.
func (m *mnp) resumeData() {
	m.link.logf("mnp: the data phase continues.")
	m.relr = false
	m.phase = mnpData
	m.bitTx = m.mode == 3
	m.lrDue = false
	m.t401 = 0
	m.laDue = true
}

// t401Expired is the end of T401. In the establishment, the LR again;
// after mnpEstTries of them, plain characters when no frame came at all
// (or the responder waited as long for an LR), else LD. In the data
// phase, the LTs again from the first not acknowledged (not without
// credit; after N400 of them, LD). In the disconnect phase, released.
func (m *mnp) t401Expired() {
	switch m.phase {
	case mnpListen, mnpRequest, mnpRespond:
		if m.relr && m.tries >= mnpEstTries {
			m.resumeData()
			return
		}
		if m.tries >= mnpEstTries {
			m.link.logf("mnp: no answer to the establishment.")
			if !m.heard || m.phase == mnpListen {
				m.fallback()
			} else {
				m.fail(1)
			}
			return
		}
		m.tries++
		if m.phase != mnpListen {
			m.lrDue = true
		}
		m.t401 = m.t401Est()
	case mnpData:
		if m.vs == m.una {
			return
		}
		if !m.canSend(m.una) {
			// No credit: the LA of the remote will tell when.
			m.t401 = m.t401Data()
			return
		}
		if m.rtxCount++; m.rtxCount > mnpN400 {
			m.link.logf("mnp: LT %d sent %d times: disconnect.", m.una, mnpN400)
			m.fail(4)
			return
		}
		m.link.logf("mnp: T401: LT %d again.", m.una)
		m.link.stats.Timeouts++
		m.nxt = m.una
		m.dupIgnore = 0
		m.t401 = m.t401Data()
	case mnpDisc:
		// The LD did not go out.
		m.phase = mnpIdle
		m.link.status(Released)
	}
}

// ctrlFrame returns the control frame for a header of n octets (with
// the length indication).
func (m *mnp) ctrlFrame(n int) *Frame {
	m.ctrl.size = n
	m.ctrlBuf[0] = byte(n - 1)
	return &m.ctrl
}

// shortBit returns the bit of parameter 9 for the largest N2 of 512,
// 1024 and 2048 within n2 (0 for none).
func shortBit(n2 int) byte {
	switch {
	case n2 >= 2048:
		return 0x10
	case n2 >= 1024:
		return 0x08
	case n2 >= 512:
		return 0x04
	}
	return 0
}

// shortMask returns the bits of parameter 9 for each of 512, 1024 and
// 2048 within n2, as the initiator sends them.
func shortMask(n2 int) byte {
	var b byte
	for _, x := range []int{512, 1024, 2048} {
		if n2 >= x {
			b |= shortBit(x)
		}
	}
	return b
}

// shortN2 returns N2 of the short form in parameter 9 (its largest
// bit).
func shortN2(p9 int) int {
	switch {
	case p9&0x10 != 0:
		return 2048
	case p9&0x08 != 0:
		return 1024
	}
	return 512
}

// lrCompression adds the compression parameters to our LR and returns
// its new length. The initiator offers MNP 5, and V.42bis in both forms
// (as the C++ modem does: some modems take only one). The responder
// answers in the form of the LR of the initiator.
//
//   - b: the LR.
//   - n: its length so far.
func (m *mnp) lrCompression(b []byte, n int) int {
	long := func(dirs int) int {
		b[n], b[n+1], b[n+2] = mnpParamV42bis, 4, byte(dirs)
		b[n+3], b[n+4], b[n+5] = byte(m.v42N2>>8), byte(m.v42N2), byte(m.v42N7)
		return n + 6
	}
	if m.initiator {
		v42 := 0
		if m.offerV42 {
			v42 = m.ourV42
		}
		var p9 byte
		if m.ourMNP5 {
			p9 = mnpP9MNP5
		}
		if m.ourMNP7 {
			p9 |= mnpP9MNP7
		}
		if v42 == 3 && m.ourN7 >= mnpShortN7 {
			p9 |= shortMask(m.ourN2)
		}
		if p9 != 0 {
			b[n], b[n+1], b[n+2] = 9, 1, p9
			n += 3
		}
		if v42 != 0 {
			m.v42N2, m.v42N7 = m.ourN2, m.ourN7
			n = long(swapDirs(v42))
			m.v42N2, m.v42N7 = 0, 0
		}
		return n
	}
	switch {
	case m.v42Comp != 0 && m.v42Long:
		n = long(m.v42Comp)
	case m.v42Comp != 0:
		b[n], b[n+1], b[n+2] = 9, 1, shortBit(m.v42N2)
		n += 3
	case m.mnp7:
		b[n], b[n+1], b[n+2] = 9, 1, mnpP9MNP7
		n += 3
	case m.mnp5:
		b[n], b[n+1], b[n+2] = 9, 1, mnpP9MNP5
		n += 3
	}
	return n
}

// rxLRV42bis takes V.42bis from the LR of the remote, when we offer
// it. The responder takes the directions of parameter 14 that both have
// and the smaller N2 and N7, else the largest N2 of the short form
// within ours. The initiator takes the answer, and refuses one that asks
// for more than we offered (false: the LR is refused).
//
//   - h: the LR.
//   - p9: its parameter 9, -1 if none.
func (m *mnp) rxLRV42bis(h []byte, p9 int) bool {
	m.v42Comp, m.v42N2, m.v42N7, m.v42Long = 0, 0, 0, false
	if m.ourV42 == 0 {
		return true
	}
	e := mnpParamN(h, mnpParamV42bis, 4)
	short := p9 > 0 && p9&mnpP9V42bis != 0
	if !m.initiator {
		if e != nil {
			dirs := int(e[0]) & m.ourV42
			n2 := min(int(e[1])<<8|int(e[2]), m.ourN2)
			n7 := min(int(e[3]), m.ourN7)
			if dirs != 0 && n2 >= 512 && n7 >= 6 {
				m.v42Comp, m.v42N2, m.v42N7, m.v42Long = dirs, n2, n7, true
			}
		} else if short && m.ourV42 == 3 && m.ourN7 >= mnpShortN7 {
			if bit := shortBit(min(shortN2(p9), m.ourN2)); bit != 0 {
				m.v42Comp, m.v42N2, m.v42N7 = 3, shortN2(int(bit)), mnpShortN7
			}
		}
		return true
	}
	// An answer to an LR that did not offer it: none.
	if !m.offerV42 {
		return true
	}
	var dirs, n2, n7 int
	switch {
	case e != nil:
		dirs = swapDirs(int(e[0]) & 3)
		n2, n7 = int(e[1])<<8|int(e[2]), int(e[3])
		m.v42Long = true
	case short:
		dirs, n2, n7 = 3, shortN2(p9), mnpShortN7
	}
	if dirs == 0 {
		return true
	}
	if dirs&^m.ourV42 != 0 || n2 > m.ourN2 || n2 < 512 || n7 > m.ourN7 || n7 < 6 {
		m.link.logf("mnp: LR: V.42bis directions %d, N2 %d, N7 %d not offered.", dirs, n2, n7)
		m.v42Long = false
		return false
	}
	m.v42Comp, m.v42N2, m.v42N7 = dirs, n2, n7
	return true
}

// buildLR makes our LR (A.6.4.1): the offer of the initiator (N401 64
// with the 256-octet optimization, as other modems send it), or the
// answer of the responder with what was agreed and only the parameters
// that the LR of the initiator had.
func (m *mnp) buildLR() *Frame {
	b := m.ctrlBuf[:]
	mode, k, n401 := m.mode, m.k, m.lrN401
	if m.initiator {
		mode, k, n401 = m.ourMode, m.ourK, m.ourN401
		if m.ourOpt&1 != 0 {
			n401 = mnpDflInfo
		}
	}
	p8 := -1
	n := copy(b[1:], []byte{mnpLR, 2, 1, 6, 1, 0, 0, 0, 0, 255,
		2, 1, byte(mode), 3, 1, byte(k), 4, 2, byte(n401), byte(n401 >> 8)}) + 1
	if m.initiator || m.lrOpt {
		opt := m.opt
		if m.initiator {
			opt = m.ourOpt
		}
		if m.initiator && m.m10Offer {
			opt |= m10OptM10
		}
		p8 = n + 2
		b[n], b[n+1], b[n+2] = 8, 1, byte(opt)
		n += 3
	}
	n = m.lrCompression(b, n)
	n = m.m10LR(b, n)
	if m.initiator && m.m10Cut && p8 >= 0 {
		b[p8] &^= m10OptM10
	}
	return m.ctrlFrame(n)
}

// buildLA makes an LA (A.6.4.2): N(R) = V(R) - 1, our credit (none
// while the DTE has not taken the data of the last LT), with fixed or
// variable fields as agreed. The LTs received are acknowledged, and
// T404 starts again.
func (m *mnp) buildLA() *Frame {
	nr := m.vr - 1
	nk := byte(m.k)
	if m.busy {
		nk = 0
	}
	var f *Frame
	if m.opt&2 != 0 {
		f = m.ctrlFrame(4)
		m.ctrlBuf[1], m.ctrlBuf[2], m.ctrlBuf[3] = mnpLA, nr, nk
	} else {
		f = m.ctrlFrame(8)
		copy(m.ctrlBuf[1:], []byte{mnpLA, 1, 1, nr, 2, 1, nk})
	}
	m.unacked = 0
	m.laDue = false
	m.t402 = 0
	if m.phase == mnpData {
		m.t404 = t404(m.rate())
	}
	return f
}

// buildLD makes an LD (A.6.5.1) with ldReason.
func (m *mnp) buildLD() *Frame {
	f := m.ctrlFrame(5)
	copy(m.ctrlBuf[1:], []byte{mnpLD, 1, 1, byte(m.ldReason)})
	return f
}

// buildLNA makes an LNA (A.6.7.2) for the LN numbered lnaNR.
func (m *mnp) buildLNA() *Frame {
	f := m.ctrlFrame(5)
	copy(m.ctrlBuf[1:], []byte{mnpLNA, 1, 1, m.lnaNR})
	return f
}

// canSend tells whether the LT numbered ns can go: after N(R), within
// the credit N(k).
func (m *mnp) canSend(ns byte) bool {
	d := ns - m.nr
	return d >= 1 && d <= m.nk
}

// ltHeader returns the length of the header of an LT.
func (m *mnp) ltHeader() int {
	if m.opt&2 != 0 {
		return 3
	}
	return 5
}

// nextLT returns the next LT: one again from nxt (retransmission), else
// a new one with the characters of the DTE (V(S) its N(S)) while fewer
// than k are outstanding; nil if none can go.
func (m *mnp) nextLT() *Frame {
	var s *mnpSlot
	if m.nxt != m.vs {
		if !m.canSend(m.nxt) {
			return nil
		}
		s = &m.slot[m.nxt%mnpMaxK]
		m.nxt++
		m.ltAgain++
		m.link.stats.TxAgain++
		m.m10LTAgain()
	} else {
		if int(m.vs-m.una) >= m.k || !m.canSend(m.vs) {
			return nil
		}
		s = &m.slot[m.vs%mnpMaxK]
		hdr := m.ltHeader()
		n := m.link.readChars(s.buf[hdr : hdr+m.ltSize()])
		if n <= 0 {
			return nil
		}
		if hdr == 3 {
			s.buf[0], s.buf[1], s.buf[2] = 2, mnpLT, m.vs
		} else {
			copy(s.buf[:], []byte{4, mnpLT, 1, 1, m.vs})
		}
		s.frame.size = hdr + n
		m.vs++
		m.nxt = m.vs
		m.ltSent++
	}
	// T401 from the start of the LT (k > 1).
	if m.t401 == 0 {
		m.t401 = m.t401Data()
	}
	return &s.frame
}

// nextFrame returns the next frame for the framing in use: the LR or
// the LA of the establishment, the LD; in the data phase an LNA, an LA
// when one is due (or k / 2 LTs are not acknowledged), an LT, else an
// LA for any LT not acknowledged (A.7.3.3: no data to send). nil for
// none.
func (m *mnp) nextFrame() *Frame {
	switch m.phase {
	case mnpRequest, mnpRespond:
		if !m.lrDue {
			return nil
		}
		m.lrDue = false
		return m.buildLR()
	case mnpConfirm:
		// N(R) 0, the credit of the LR of the responder (k).
		return m.buildLA()
	case mnpDisc:
		if !m.ldDue {
			return nil
		}
		m.ldDue = false
		return m.buildLD()
	case mnpData:
	default:
		return nil
	}
	if m.m10Pumping() {
		return nil
	}
	if m.lnaDue {
		m.lnaDue = false
		return m.buildLNA()
	}
	if m.m10 {
		if f := m.m10Frame(); f != nil {
			return f
		}
	}
	if m.laDue || (m.unacked != 0 && m.unacked >= max(1, m.k/2)) {
		return m.buildAck()
	}
	if f := m.nextLT(); f != nil {
		return f
	}
	if m.unacked != 0 {
		return m.buildAck()
	}
	return nil
}

// nextOctetFrame returns the next frame of mnpAsync (none once HDLC
// frames are the framing).
func (m *mnp) nextOctetFrame() *Frame {
	if m.bitTx {
		return nil
	}
	return m.nextFrame()
}

// nextTxFrame returns the next frame of Hdlc (in the data phase of
// framing mode 3).
func (m *mnp) nextTxFrame() *Frame {
	if !m.bitTx {
		return nil
	}
	return m.nextFrame()
}

// txComplete tells that a frame is out: the LA of the initiator starts
// its data phase, the LD releases the link.
func (m *mnp) txComplete(f *Frame) {
	m.m10Sent(f)
	if f != &m.ctrl {
		return
	}
	switch m.ctrlBuf[1] {
	case mnpLA:
		if m.phase == mnpConfirm {
			m.dataPhase()
		}
	case mnpLD:
		if m.phase == mnpDisc {
			m.phase = mnpIdle
			m.t401 = 0
			m.link.status(Released)
		}
	}
}

// rxComplete takes a good HDLC frame (only while HDLC frames are the
// framing of the data phase).
func (m *mnp) rxComplete(f *Frame) { m.rxFrame(f, true) }

// rxError takes an HDLC frame with a bad FCS.
func (m *mnp) rxError() { m.rxBadFrame(true) }

// rxLR compares the parameters of an LR with ours (A.7.1.5): constant
// parameter 1 must be 2; the lower framing mode, k and N401; the
// optimizations that both have (256-octet information fields with bit
// 0); MNP 5 or V.42bis if both want it. Unknown parameters are ignored.
// It returns false (ldReason set) if they cannot be agreed.
func (m *mnp) rxLR(h []byte) bool {
	if len(h) < 3 || h[2] != 2 {
		m.ldReason = 2
		return false
	}
	mode := mnpParam(h, 3, 2)
	k := mnpParam(h, 3, 3)
	opt := mnpParam(h, 3, 8)
	p9 := mnpParam(h, 3, 9)
	n401 := mnpDflInfo
	for i := 3; i+2 <= len(h) && i+2+int(h[i+1]) <= len(h); i += 2 + int(h[i+1]) {
		if h[i] != 4 {
			continue
		}
		switch h[i+1] {
		case 1:
			n401 = int(h[i+2])
		default:
			if h[i+1] >= 2 {
				n401 = int(h[i+2]) | int(h[i+3])<<8
			}
		}
	}
	if mode < 0 {
		mode = 2
	}
	if k < 0 {
		k = 1
	}
	mode, k, n401 = min(mode, m.ourMode), min(k, m.ourK), min(n401, m.ourN401)
	if mode < 2 || k < 1 || n401 < 1 {
		m.link.logf("mnp: LR: mode %d, k %d, N401 %d not supported.", mode, k, n401)
		m.ldReason = 3
		return false
	}
	m.lrOpt = opt >= 0
	m.opt = 0
	if opt >= 0 {
		m.opt = opt & m.ourOpt & 3
		if m.m10Offer {
			m.opt |= opt & m10OptM10
		}
	}
	m.lrN401 = n401
	if m.opt&1 != 0 {
		n401 = mnpMaxInfo
	}
	m.mode, m.k, m.n401 = mode, k, n401
	// MNP 7 in place of MNP 5 when both are had, as the QX/12K
	// chooses.
	m.mnp7 = p9 > 0 && p9&mnpP9MNP7 != 0 && m.ourMNP7
	m.mnp5 = !m.mnp7 && p9 > 0 && p9&mnpP9MNP5 != 0 && m.ourMNP5
	if !m.rxLRV42bis(h, p9) {
		m.ldReason = 3
		return false
	}
	// V.42bis in place of MNP 5 or 7 when both are had.
	if m.v42Comp != 0 {
		m.mnp5, m.mnp7 = false, false
	}
	mnp5 := ""
	switch {
	case m.mnp7:
		mnp5 = ", MNP 7"
	case m.mnp5:
		mnp5 = ", MNP 5"
	}
	m.link.logf("mnp: LR: framing mode %d, k %d, N401 %d, optimization %d%s.", m.mode, m.k, m.n401, m.opt, mnp5)
	if m.v42Comp != 0 {
		m.link.logf("mnp: LR: V.42bis, directions %d, N2 %d, N7 %d.", m.v42Comp, m.v42N2, m.v42N7)
	}
	m.m10RxLR(h)
	if !m.m10Agree(m.initiator) {
		m.ldReason = 3
		return false
	}
	return true
}

// rxLT takes an LT in the data phase (A.7.3.2). In sequence and with
// credit, its data goes to the DTE (what the DTE does not take is kept,
// with no credit until it has). V(R) - 1 is ignored once; others out of
// sequence or without credit are dropped, with an LA. One with no data
// is in sequence all the same.
//
//   - h: the header.
//   - info: the information field.
func (m *mnp) rxLT(h, info []byte) {
	ns := mnpParam(h, 2, 1)
	if len(h) == 3 {
		ns = int(h[2])
	}
	if ns < 0 || len(info) > mnpMaxInfo {
		m.link.logf("mnp: bad LT (header %d, N(S) %d, %d octets).", len(h), ns, len(info))
		m.laDue = true
		return
	}
	if m.t402 == 0 {
		m.t402 = m.t401Data() / 2
	}
	if byte(ns) != m.vr {
		if byte(ns) == m.vr-1 && !m.dupSeen {
			m.dupSeen = true
			return
		}
		m.laDue = true
		return
	}
	if m.busy {
		m.laDue = true
		return
	}
	m.dupSeen = false
	m.vr++
	m.unacked++
	m.ltRcvd++
	if len(info) == 0 {
		return
	}
	// The rest is kept: no credit until the DTE takes it.
	if m.backlog.deliver(m.link, info) {
		m.busy = true
		m.laDue = true
	}
}

// rxLA takes an LA in the data phase (A.7.3.4): our LTs up to N(R) are
// acknowledged (T401 again for any still out), and it gives the credit.
// The same N(R) again sends from the first not acknowledged (A.7.3.5),
// but not for the LAs that the LTs sent before can still bring.
func (m *mnp) rxLA(h []byte) {
	nr, nk := mnpParam(h, 2, 1), mnpParam(h, 2, 2)
	if len(h) == 4 {
		nr, nk = int(h[2]), int(h[3])
	}
	if nr < 0 || nk < 0 {
		m.link.logf("mnp: bad LA.")
		return
	}
	out := m.vs - m.una
	acked := byte(nr) - (m.una - 1)
	if acked > out {
		m.link.logf("mnp: LA N(R) %d out of %d..%d.", nr, m.una-1, m.vs-1)
		return
	}
	dup := m.haveLA && byte(nr) == m.nr
	m.haveLA = true
	m.nr, m.nk = byte(nr), byte(nk)
	switch {
	case acked != 0:
		// Those still to send again from below N(R) are not.
		if m.nxt-m.una < acked {
			m.nxt = byte(nr) + 1
		}
		m.una = byte(nr) + 1
		m.rtxCount, m.dupIgnore = 0, 0
		m.t401 = 0
		if m.una != m.vs {
			m.t401 = m.t401Data()
		}
	case dup && m.una != m.vs:
		if m.dupIgnore > 0 {
			m.dupIgnore--
			return
		}
		m.link.stats.Naks++
		if m.rtxCount++; m.rtxCount > mnpN400 {
			m.link.logf("mnp: LT %d sent %d times: disconnect.", m.una, mnpN400)
			m.fail(4)
			return
		}
		// Each LT that went out after the lost one brings its LA.
		m.dupIgnore = int(m.nxt-m.una) - 1
		m.nxt = m.una
		m.t401 = m.t401Data()
	}
}

// rxLN takes an LN (A.7.4.3): an LNA, and the break (in sequence) goes
// to the log. The DTE gets no break.
func (m *mnp) rxLN(h []byte) {
	nsa := mnpParam(h, 2, 1)
	if nsa < 0 {
		m.link.logf("mnp: bad LN.")
		return
	}
	if byte(nsa) == m.vra {
		m.vra++
		m.link.logf("mnp: break (type %d).", mnpParam(h, 2, 2))
	}
	m.lnaNR = byte(nsa)
	m.lnaDue = true
}

// rxLD takes an LD: the connection is over.
func (m *mnp) rxLD(h []byte) {
	m.link.logf("mnp: LD, reason %d.", mnpParam(h, 2, 1))
	m.phase = mnpIdle
	m.t401, m.t402, m.t404 = 0, 0, 0
	m.link.status(Released)
}

// rxFrame takes a frame of either framing, by the phase.
//
//   - f: the frame.
//   - bit: it is an HDLC frame.
func (m *mnp) rxFrame(f *Frame, bit bool) {
	b := f.buf[:f.count]
	n := int(b[0]) + 1
	if b[0] == 255 || n < 2 || n > len(b) {
		m.link.logf("mnp: bad header (%d of %d).", b[0], len(b))
		m.rxBadFrame(bit)
		return
	}
	h := b[:n]
	typ := h[1]
	// The framing of the data phase.
	data := bit == (m.mode == 3)
	m.heard = true
	if typ == mnpLD && m.phase != mnpIdle && m.phase != mnpDisc {
		m.rxLD(h)
		return
	}
	switch m.phase {
	case mnpListen:
		if typ != mnpLR || bit {
			return
		}
		if !m.rxLR(h) {
			m.fail(m.ldReason)
			return
		}
		m.phase = mnpRespond
		m.tries = 1
		m.lrDue = true
		m.t401 = m.t401Est()
	case mnpRequest:
		if m.relr && data && typ != mnpLR {
			m.resumeData()
			m.rxFrame(f, bit)
			return
		}
		if typ != mnpLR || bit {
			return
		}
		m.relr = false
		if !m.rxLR(h) {
			m.fail(3)
			return
		}
		m.phase = mnpConfirm
		m.t401 = 0
	case mnpRespond:
		switch {
		case typ == mnpLR && !bit:
			// Ours did not arrive.
			m.lrDue = true
			m.t401 = m.t401Est()
		case typ == mnpLA && bit == m.upgraded:
			// (after the XIDs of V.42, in an HDLC frame)
			m.dataPhase()
			nk := mnpParam(h, 2, 2)
			if len(h) == 4 {
				nk = int(h[3])
			}
			if nk >= 0 {
				m.nk = byte(nk)
			}
		case (typ == mnpLT || typ == mnpLA) && data:
			// The LA was lost: the initiator is in the data phase.
			m.link.logf("mnp: data phase without the LA.")
			m.dataPhase()
			m.rxFrame(f, bit)
		}
	case mnpData:
		if !data {
			if typ == mnpLR {
				m.link.logf("mnp: LR in the data phase.")
			}
			return
		}
		if m.m10Pumping() {
			return
		}
		m.dataHeard = true
		if m.m10 {
			m.m10Heard(typ)
		}
		switch typ {
		case mnpLT:
			m.rxLT(h, b[n:])
		case mnpLA:
			m.rxLA(h)
		case mnpLN:
			m.rxLN(h)
		case mnpT8:
			if m.m10 {
				m.rxT8(h)
			}
		case mnpT9:
			m.rxT9(h)
		}
	}
}

// rxBadFrame takes a frame with a bad FCS of the framing in use: our LR
// again in the establishment (A.7.1.2, A.7.1.3), an LA in the data
// phase (A.7.3.3).
//
//   - bit: it is an HDLC frame.
func (m *mnp) rxBadFrame(bit bool) {
	switch m.phase {
	case mnpRequest, mnpRespond:
		if bit {
			return
		}
		m.heard = true
		if m.tries < mnpEstTries {
			m.tries++
			m.lrDue = true
			m.t401 = m.t401Est()
		}
	case mnpListen:
		if !bit {
			m.heard = true
		}
	case mnpData:
		if bit == (m.mode == 3) {
			m.laDue = true
		}
	}
}

// bitRx tells whether HDLC frames are the framing of the received data.
func (m *mnp) bitRx() bool { return m.mode == 3 && m.phase != mnpIdle && m.phase != mnpInit }

// dataPhase starts the data phase (A.6.3): V(S), V(R), V(SA), V(RA) 1,
// the credit k of the remote, T404; HDLC frames in mode 3. The link is
// up.
func (m *mnp) dataPhase() {
	m.phase = mnpData
	m.dataHeard = false
	m.vs, m.una, m.nxt = 1, 1, 1
	m.nr, m.nk = 0, byte(m.k)
	m.haveLA = false
	m.rtxCount, m.dupIgnore = 0, 0
	m.vr, m.vra = 1, 1
	m.unacked = 0
	m.laDue, m.dupSeen, m.busy, m.lnaDue = false, false, false, false
	m.backlog.clear()
	m.t401, m.t402 = 0, 0
	m.t404 = t404(m.rate())
	m.ltSent, m.ltAgain, m.ltRcvd = 0, 0, 0
	m.bitTx = m.mode == 3
	framing := "octet"
	if m.bitTx {
		framing = "HDLC"
	}
	m.link.logf("mnp: data phase, %s frames.", framing)
	m.link.mnpAgreed(m.mnp5, m.mnp7, m.v42Comp, m.v42N2, m.v42N7)
	m.m10Start()
	m.link.status(Up)
}

// fail ends the establishment or the connection: LD with the reason,
// then released.
func (m *mnp) fail(reason int) {
	m.link.logf("mnp: disconnect, reason %d.", reason)
	m.ldReason = reason
	m.ldDue = true
	m.phase = mnpDisc
	m.t402, m.t404 = 0, 0
	m.t401 = m.t401Est()
}

// fallback is the end of an establishment that heard no frame at all
// (A.7.2.2): no LD, the call goes on without error correction.
func (m *mnp) fallback() {
	m.phase = mnpIdle
	m.t401, m.t402, m.t404, m.tStart = 0, 0, 0, 0
	m.link.noEC()
}

// disconnect is our hang-up: LD (user-initiated, 255), then released.
func (m *mnp) disconnect() {
	if m.phase == mnpIdle || m.phase == mnpDisc {
		return
	}
	m.fail(255)
}

// pushRest gives the characters that the DTE did not take to it again.
// Once all are taken, our credit again (LA).
func (m *mnp) pushRest() {
	if m.phase != mnpData || m.backlog.empty() {
		m.link.pushPending = false
		return
	}
	if m.backlog.push(m.link) {
		m.busy = false
		m.laDue = true
	}
}

// txPending tells that LT frames are not acknowledged.
func (m *mnp) txPending() bool { return m.phase == mnpData && m.vs != m.una }
