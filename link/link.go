// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package link is the data link layer of the modem: what goes on
// between the characters of the DTE and the bits of the data pump.
//
// After the data pump connects, Link runs the V.42 detection phase
// (ODP and ADP, or the HDLC flags of a modem that skips it). Then it
// runs V.42 LAPM error correction over HDLC frames, with V.42bis
// compression when both modems agree on it, or plain start-stop
// characters when the other modem has no V.42.
//
// It is the Go form of link/link.cpp, hdlc.cpp and lapm.cpp of the C++
// modem, and it behaves the same on the line. MNP, V.44 and the other
// protocols of the C++ link layer come in later phases.
package link

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/link/compress"
)

// Config is what the link negotiates and what it is asked for.
type Config struct {
	// EC asks for V.42 LAPM.
	EC bool
	// Detect asks for the V.42 detection phase. Without it, LAPM
	// starts at once.
	Detect bool
	// Required makes the link fail when no error correction is agreed,
	// in place of plain characters.
	Required bool
	// TxWin and RxWin are the windows k (frames); TxInfo and RxInfo
	// the information fields N401 (octets). 0 means the largest.
	TxWin, RxWin, TxInfo, RxInfo int
	// T401s is the base of T401 in seconds. 0 means 2.
	T401s int
	// FCS32 offers the 32-bit FCS (the originator) or agrees to it
	// (the answerer). After XID it tells what the link has.
	FCS32 bool
	// Comp is the V.42bis compression: bit 0 the decoder (what we
	// receive), bit 1 the encoder. After XID it tells what was agreed.
	Comp int
	// DictSize and MaxString are the V.42bis N2 and N7. 0 means the
	// largest.
	DictSize, MaxString int
}

// DefaultConfig is the configuration of a modem with no AT commands:
// V.42 with detection and V.42bis both ways, the plain characters when
// the other modem has no V.42.
func DefaultConfig() Config {
	return Config{EC: true, Detect: true, FCS32: true, Comp: 3}
}

// Protocol is the error correction of a call.
type Protocol int

// The protocols.
const (
	None Protocol = iota // plain characters
	LAPM                 // V.42 LAPM
)

// String returns the name of the protocol, as CONNECT shows it.
func (p Protocol) String() string {
	if p == LAPM {
		return "LAPM"
	}
	return "NONE"
}

// Status is a change of the link for the owner.
type Status int

// The changes.
const (
	Detected Status = iota // the detection phase is over (Protocol tells the result)
	Up                     // data can flow: LAPM is connected, or plain characters
	Released               // LAPM is disconnected
	Error                  // LAPM or V.42bis failed
)

// String returns the name of the change.
func (s Status) String() string {
	return [...]string{"Detected", "Up", "Released", "Error"}[s]
}

// Stats are the counts of a call.
type Stats struct {
	TxChars, RxChars   uint32 // the characters of the DTE in each direction
	TxFrames, TxAgain  uint32 // the frames sent, and the I frames sent again
	RxFrames, RxErrors uint32 // the frames received good, and with a bad FCS
	Timeouts, Naks     uint32 // T401 ran out; the remote asked for frames again
	RxLost             uint32 // received plain characters that the DTE did not take
	// Failed tells that the link released the call itself: the remote
	// did not answer our polls (N400).
	Failed bool
}

// Owner is the modem core: it gives and takes the characters of the
// DTE and hears the changes of the link.
type Owner interface {
	// ReadChars fills buf with the characters of the DTE to send and
	// returns their number, 0 if none.
	ReadChars(buf []byte) int
	// WriteChars gives received characters to the DTE and returns the
	// number that it took.
	WriteChars(buf []byte) int
	// Status tells a change of the link.
	Status(s Status)
	// TxRate returns the transmit rate of the pump in bit/s, 0 if not
	// known. The bit timers use it.
	TxRate() int
}

// mode is what the link does now.
type mode int

const (
	modeIdle mode = iota
	modeDetect
	modeLapm
	modeAsync
)

// timerFn is what the bit timer does when it runs out.
type timerFn int

const (
	timerNone        timerFn = iota
	timerDetectBegin         // the ODPs of the originator
	timerDetectEnd           // the end of the detection phase
	timerT401                // T401 of LAPM
	timerNegotiate           // the XID of the originator
)

// Link is the data link layer of one modem. The data pump calls
// GetBits and PutBits; the modem core is the Owner.
type Link struct {
	owner     Owner
	caller    bool
	online    bool
	stats     Stats
	cfg       Config // what was asked for, then what XID agreed
	asked     Config // what was asked for
	mode      mode
	proto     Protocol
	phaseV42  bool
	detectFar bool
	timer     int // the bits before the bit timer runs out, 0 if it does not run
	timerWhat timerFn

	// pushPending tells that LAPM keeps characters that the DTE did
	// not take.
	pushPending bool

	det   detector
	hdlc  Hdlc
	async asyncFramer
	lapm  lapm
	enc   compress.V42bis
	dec   compress.V42bis

	// decOut holds decoded characters that the DTE has not taken yet.
	decOut           [256]byte
	decHead, decLeft int
	one              [1]byte

	// Log, when not nil, gets the debug lines of the link.
	Log func(format string, args ...any)
}

// Init prepares a call: the configuration, the V.42bis coders at the
// largest sizes that XID can agree on, the LAPM frames.
//
//   - owner: the modem core.
//   - caller: we are the originator.
//   - cfg: what the link is asked for.
func (l *Link) Init(owner Owner, caller bool, cfg Config) error {
	if cfg.DictSize == 0 {
		cfg.DictSize = compress.V42bisMaxCodewords
	}
	if cfg.MaxString == 0 {
		cfg.MaxString = compress.V42bisMaxString
	}
	if cfg.T401s == 0 {
		cfg.T401s = 2
	}
	l.owner = owner
	l.caller = caller
	l.cfg, l.asked = cfg, cfg
	l.stats = Stats{}
	l.online = false
	l.mode = modeIdle
	l.proto = None
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.decHead, l.decLeft = 0, 0
	l.enc.Exit()
	l.dec.Exit()
	if cfg.EC && cfg.Comp != 0 {
		if !l.enc.Init(cfg.DictSize, cfg.MaxString) || !l.dec.Init(cfg.DictSize, cfg.MaxString) {
			l.enc.Exit()
			return fmt.Errorf("link: V.42bis %d/%d out of range", cfg.DictSize, cfg.MaxString)
		}
	}
	if cfg.EC {
		l.lapm.init(l, cfg.TxWin, cfg.RxWin, cfg.TxInfo, cfg.RxInfo)
	}
	return nil
}

// logf writes one debug line.
func (l *Link) logf(format string, args ...any) {
	if l.Log != nil {
		l.Log(format, args...)
	}
}

// status gives a change of the link to the owner.
func (l *Link) status(s Status) { l.owner.Status(s) }

// Start is the connection of the data pump.
//
//   - on: error correction is possible.
//   - detect: run the detection phase (else LAPM starts at once).
//   - far: the two directions of the pump can start far apart (after
//     V.8); the originator waits three times T400 for ADPs.
func (l *Link) Start(on, detect, far bool) {
	l.detectFar = far
	l.phaseV42 = false
	l.proto = None
	if !on || !l.asked.EC {
		l.noEC()
		return
	}
	if detect {
		l.cfg.EC = l.asked.EC
		l.mode = modeDetect
		l.det.start(l)
	} else {
		l.detected(true)
	}
}

// detected ends the detection phase (or replaces it): Detected, then
// LAPM when ec and asked for, else plain characters.
func (l *Link) detected(ec bool) {
	if ec && l.asked.EC {
		l.phaseV42 = l.mode == modeDetect
		l.cfg.EC = true
		l.proto = LAPM
		l.status(Detected)
		l.mode = modeLapm
		l.hdlc.start(l)
		l.lapm.start()
		return
	}
	l.noEC()
}

// noEC starts a call with no error correction: Detected, then plain
// characters and Up, or (Required) the link fails.
func (l *Link) noEC() {
	l.cfg.EC = false
	l.proto = None
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.status(Detected)
	if l.asked.Required {
		l.logf("no error correction: the link fails.")
		l.mode = modeIdle
		l.status(Released)
		return
	}
	l.mode = modeAsync
	l.async.start(l)
	l.status(Up)
}

// endDetect stops a detection phase that has no result, so that its
// timer cannot report the link up after the hang-up.
func (l *Link) endDetect() {
	if l.mode != modeDetect {
		return
	}
	l.timer, l.timerWhat = 0, timerNone
	l.mode = modeIdle
}

// Stop tells that the data pump is gone: marks out, bits in dropped.
func (l *Link) Stop() {
	l.endDetect()
	l.mode = modeIdle
}

// Disconnect is our hang-up: LAPM sends DISC. In the other modes it
// does nothing.
func (l *Link) Disconnect() {
	l.endDetect()
	if l.mode != modeLapm {
		return
	}
	l.timer = 0
	l.pushPending = false
	l.lapm.disconnect()
}

// SetOnline sets whether characters flow: only while the DTE is in data
// mode.
func (l *Link) SetOnline(on bool) { l.online = on }

// Online tells whether characters flow.
func (l *Link) Online() bool { return l.online }

// Config returns what was asked for, then what XID agreed.
func (l *Link) Config() Config { return l.cfg }

// Protocol returns the error correction of the call.
func (l *Link) Protocol() Protocol { return l.proto }

// Compression returns the name of the compression, as CONNECT shows it.
func (l *Link) Compression() string {
	if l.cfg.EC && l.cfg.Comp != 0 {
		return "V42bis"
	}
	return "NONE"
}

// Stats returns the counts of the call so far.
func (l *Link) Stats() Stats { return l.stats }

// TxPending tells that LAPM has frames not sent yet or not
// acknowledged.
func (l *Link) TxPending() bool { return l.mode == modeLapm && l.lapm.txPending() }

// setTimer sets the bit timer: what runs when bits more bits went out
// (0: none).
func (l *Link) setTimer(bits int, what timerFn) { l.timer, l.timerWhat = bits, what }

// GetBits fills buf with the bits to send, one bit in each byte: from
// the framer of the mode, marks when idle. The bit timer counts them.
func (l *Link) GetBits(buf []byte) {
	n := len(buf)
	var done int
	switch l.mode {
	case modeDetect:
		done = getBits(&l.det, &l.det.bitFramer, buf)
	case modeLapm:
		done = getBits(&l.hdlc, &l.hdlc.bitFramer, buf)
	case modeAsync:
		done = getBits(&l.async, &l.async.bitFramer, buf)
	}
	for i := done; i < n; i++ {
		buf[i] = 1
	}
	if l.timer != 0 {
		if l.timer -= n; l.timer <= 0 {
			l.timer = 0
			l.runTimer()
		}
	}
	// The decoder's output that the DTE did not take when the last
	// frame came: to it again, as no frame may come after it.
	if l.decLeft != 0 && l.online {
		l.compFlushOutput()
	}
	if l.pushPending && l.mode == modeLapm {
		l.lapm.pushRest()
	}
}

// runTimer runs what the bit timer was set for.
func (l *Link) runTimer() {
	switch l.timerWhat {
	case timerDetectBegin:
		l.det.begin()
	case timerDetectEnd:
		l.det.finish()
	case timerT401:
		l.lapm.t401Timeout()
	case timerNegotiate:
		l.lapm.negotiate()
	}
}

// PutBits takes the received bits, one bit in each byte, to the framer
// of the mode (dropped when idle). The detection phase takes one bit at
// a time, so that the rest goes to the next mode when it ends.
func (l *Link) PutBits(buf []byte) {
	switch l.mode {
	case modeDetect:
		for i := range buf {
			putBits(&l.det, &l.det.bitFramer, buf[i:i+1])
			if l.mode != modeDetect {
				l.PutBits(buf[i+1:])
				return
			}
		}
	case modeLapm:
		putBits(&l.hdlc, &l.hdlc.bitFramer, buf)
	case modeAsync:
		putBits(&l.async, &l.async.bitFramer, buf)
	}
}

// updateConfig takes what the XID of the remote asks for (its V.42bis
// part, already from our side) and decides the compression: the
// directions that both want, the smaller N2 and N7 of the two modems
// (5.1/V.42bis). It returns false on a procedural error (a parameter
// less than its minimum): the connection stops.
func (l *Link) updateConfig(remote Config) bool {
	dir := remote.Comp & l.cfg.Comp
	l.cfg.Comp = 0
	if dir == 0 {
		return true
	}
	if remote.DictSize < compress.V42bisMinCodewords || remote.MaxString < compress.V42bisMinString {
		l.logf("err: v42bis: P1 %d, P2 %d: out of range", remote.DictSize, remote.MaxString)
		return false
	}
	n2 := min(l.cfg.DictSize, remote.DictSize)
	n7 := min(l.cfg.MaxString, remote.MaxString)
	if l.enc.Config(n2, n7) && l.dec.Config(n2, n7) {
		l.cfg.Comp = dir
		l.cfg.DictSize = n2
		l.cfg.MaxString = n7
		l.logf("v42bis: directions %d, N2 %d, N7 %d", dir, n2, n7)
	} else {
		l.logf("err: v42bis: setup failed (%d/%d).", n2, n7)
	}
	return true
}

// compRestart is C-INIT in the call (LAPM up again, a destructive
// break): the compression starts again, its output not taken yet
// discarded.
func (l *Link) compRestart() {
	if l.cfg.Comp == 0 {
		return
	}
	l.enc.CInit()
	l.dec.CInit()
	l.decHead, l.decLeft = 0, 0
	l.logf("ec: the compression starts again (C-INIT).")
}

// readChars fills buf with characters for an I frame or the async
// framer: those of the DTE, through the encoder when we compress. It
// returns 0 while not online.
func (l *Link) readChars(buf []byte) int {
	if !l.online {
		return 0
	}
	if l.cfg.EC && l.cfg.Comp&2 != 0 && l.enc.Ready() {
		return l.compRead(buf)
	}
	return l.dteRead(buf)
}

// writeChars gives received characters to the DTE, through the decoder
// when the remote compresses. It returns the number taken (0 while not
// online).
func (l *Link) writeChars(buf []byte) int {
	if !l.online {
		return 0
	}
	if l.cfg.EC && l.cfg.Comp&1 != 0 && l.dec.Ready() {
		return l.compWrite(buf)
	}
	return l.dteWrite(buf)
}

// dteRead reads characters of the DTE and counts them.
func (l *Link) dteRead(buf []byte) int {
	r := l.owner.ReadChars(buf)
	if r > 0 {
		l.stats.TxChars += uint32(r)
	}
	return r
}

// dteWrite writes characters to the DTE and counts those that it took.
func (l *Link) dteWrite(buf []byte) int {
	w := l.owner.WriteChars(buf)
	if w > 0 {
		l.stats.RxChars += uint32(w)
	}
	return w
}

// compRead fills buf through the encoder: as many characters as fit,
// then a flush when the DTE has no more.
func (l *Link) compRead(buf []byte) int {
	n := 0
	for n < len(buf) {
		n += l.enc.Out(buf[n:])
		if n == len(buf) {
			break
		}
		if l.dteRead(l.one[:]) != 1 {
			break
		}
		l.enc.Encode(l.one[0])
	}
	if n < len(buf) {
		l.enc.FlushEncoder()
		n += l.enc.Out(buf[n:])
	}
	return n
}

// compFlushOutput gives the decoded characters to the DTE. It returns
// false while the DTE has not taken them all.
func (l *Link) compFlushOutput() bool {
	for {
		if l.decLeft == 0 {
			l.decHead = 0
			if l.decLeft = l.dec.Out(l.decOut[:]); l.decLeft == 0 {
				return true
			}
		}
		w := l.dteWrite(l.decOut[l.decHead : l.decHead+l.decLeft])
		if w <= 0 {
			return false
		}
		l.decHead += w
		l.decLeft -= w
	}
}

// compWrite decodes the received characters in buf. It returns the
// number that it took; LAPM keeps the rest until the DTE takes the
// output.
func (l *Link) compWrite(buf []byte) int {
	if !l.compFlushOutput() {
		return 0
	}
	i := 0
	for i < len(buf) {
		c := buf[i]
		i++
		if l.dec.Decode(c) < 0 {
			l.logf("decoder error. %d(%d)", i, len(buf))
			l.status(Error)
			break
		}
		if !l.compFlushOutput() {
			break
		}
	}
	if i == len(buf) {
		l.dec.FlushDecoder()
		l.compFlushOutput()
	}
	return i
}
