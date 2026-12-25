// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// This file has the synchronous access mode of V.80 (8.8/V.80): the
// octets of the DTE, with in-band commands after an EM (19h), as a
// synchronous bit stream on the line.
//
// The DTE changes between two sub-modes. In the transparent sub-mode,
// the octets of the DTE go out as they are, the least significant bit
// first, and the bits of the line come back as octets. In the framed
// sub-mode, the DTE marks the end of each HDLC frame with <EM><flag>.
// The DCE adds the zero insertion, the flags and, if asked, the FCS. It
// gives the octets of the received frames back with <EM><flag> after a
// good frame and <EM><err> after a bad one. A call starts transparent.
//
// The EM, 99h (EM with bit 7 set) and, with DC1/DC3 flow control, DC1
// and DC3 of the DTE come shielded: <EM><t1> and so on (Table 9/V.80).
// The commands that the DCE does itself (<EM><ecs>, <EM><eot>,
// <EM><rate>, <EM><rtn>, <EM><rrn>) go to the owner (SyncOwner).
//
// Transmit: the characters of the DTE are decoded one at a time. Their
// octets, flags and aborts wait in a short list and go out one at a
// time. When the DTE has nothing, the line gets SYN octets
// (transparent) or flags or marks (framed), after an abort or a flag
// for a frame cut short (<framed_un_ov> of +ESA).
//
// Receive: the bits of the line as octets (transparent; with
// <trans_idle> 1 or 2 of +ESA only from the first SYN sequence on, the
// octets aligned on it), or HDLC frames (framed). In the framed
// sub-mode the receiver hunts for a flag and reports it with <EM><err>.
// Then it gives the octets of each frame (the FCS held back and dropped
// when the DCE checks it) and <EM><flag> or <EM><err> at its end. Seven
// 1s are <EM><mark> and a new hunt. What goes to the DTE waits in a
// ring until the DTE takes it. When the ring is full, the octets are
// lost and <EM><rover> marks the place.

// The in-band codes of V.80 (Table 9/V.80): after EM in each
// direction.
const (
	V80EM  = 0x19 // the escape
	V80EM8 = 0x99 // the escape with bit 7 set
	v80DC1 = 0x11
	v80DC3 = 0x13
	// one shielded octet: 19h, 99h, DC1, DC3
	v80T1, v80T2, v80T3, v80T4 = 0x5c, 0x76, 0xa0, 0xa1
	// the same octet twice
	v80T5, v80T6, v80T7, v80T8 = 0x5d, 0x77, 0xa2, 0xa3
	// the other pairs, T9 (19h 99h) to T20 (DC3 DC1)
	v80T9, v80T20 = 0xa4, 0xaf

	V80Mark   = 0xb0 // DTE: transparent; DCE: an abort (7 ones)
	V80Flag   = 0xb1 // DTE: a flag (framed); DCE: a good frame
	V80Err    = 0xb2 // DTE: an abort; DCE: a bad frame, or a flag after the hunt
	V80Hunt   = 0xb3 // DTE: the receiver hunts
	V80Under  = 0xb4 // DCE: transmit underrun
	V80TOver  = 0xb5 // DCE: transmit overrun
	V80ROver  = 0xb6 // DCE: receive overrun
	V80Resume = 0xb7 // DTE: after an underrun (<framed_un_ov> 1)
	V80BNum   = 0xb8 // DCE: the octets in the transmit buffer (2 more)
	V80UNum   = 0xb9 // DCE: the octets discarded (2 more)
	V80EOT    = 0xba // DTE: end the carrier; DCE: the carrier is gone
	V80ECS    = 0xbb // DTE: online command state; DCE: confirmed
	V80RRN    = 0xbc // a rate renegotiation, asked or seen
	V80RTN    = 0xbd // a retrain, asked or seen
	V80Rate   = 0xbe // DTE: the highest tx and rx rates; DCE: the rates (2 more)
)

// v80Shielded are the octets of the shielding codes: T1 to T4 one, T5
// to T8 the same twice, T9 to T20 each ordered pair of two different
// ones.
var (
	v80Shielded = [4]byte{V80EM, V80EM8, v80DC1, v80DC3}
	v80Single   = [4]byte{v80T1, v80T2, v80T3, v80T4}
	v80Twice    = [4]byte{v80T5, v80T6, v80T7, v80T8}
)

// V80RateCode returns the <tx> or <rx> code of a rate (Table 10/V.80):
// 20h 1200 bit/s, 21h 2400, 22h 4800 and up in steps of 2400 to 2Eh
// 33600. The faster rates are 2Eh.
//
//   - rate: the rate in bit/s.
func V80RateCode(rate int) byte {
	switch {
	case rate < 2400:
		return 0x20
	case rate < 4800:
		return 0x21
	}
	return byte(0x22 + min((rate-4800)/2400, 12))
}

// V80CodeRate returns the rate in bit/s of a <tx> or <rx> code, 0 for
// none.
//
//   - code: the code.
func V80CodeRate(code byte) int {
	switch {
	case code == 0x20:
		return 1200
	case code == 0x21:
		return 2400
	case code >= 0x22 && code <= 0x2e:
		return 4800 + int(code-0x22)*2400
	}
	return 0
}

// v80Unshield returns the octets that a shielding code stands for (one
// or two), and false for a code that is not one.
//
//   - code: the octet after EM.
func v80Unshield(code byte) ([]byte, bool) {
	for i := range 4 {
		switch code {
		case v80Single[i]:
			return v80Shielded[i : i+1], true
		case v80Twice[i]:
			return []byte{v80Shielded[i], v80Shielded[i]}, true
		}
	}
	if code < v80T9 || code > v80T20 {
		return nil, false
	}
	k := int(code - v80T9)
	a, b := k/3, k%3
	if b >= a {
		b++
	}
	return []byte{v80Shielded[a], v80Shielded[b]}, true
}

// v80CommandChar tells that c can be an in-band command (6.1.1/V.80):
// 20h to 7Eh, A0h to FEh.
func v80CommandChar(c byte) bool { return c >= 0x20 && c <= 0x7e || c >= 0xa0 && c <= 0xfe }

// SyncConfig is what +ESA and +ITF (8.2, 8.4/V.80) and +IFC ask of the
// synchronous access mode.
type SyncConfig struct {
	// FramedIdle is what goes between frames: 0 flags, 1 marks.
	FramedIdle int
	// FramedUnOv is what an underrun in a frame does: 0 an abort; 1 a
	// flag, then the octets of the DTE are dropped until
	// <EM><resume>.
	FramedUnOv int
	// CRC is the FCS of the framed sub-mode: 0 none, 1 FCS-16, 2
	// FCS-32.
	CRC int
	// TransIdle is the transparent sub-mode: 0 Syn1 on an underrun,
	// the receiver as it is; 1 the same, the receiver hunts for Syn1;
	// 2 Syn1 and Syn2 on an underrun, the receiver hunts for both.
	TransIdle int
	// Syn1 and Syn2 are the octets sent on an underrun (Syn2 only with
	// TransIdle 2).
	Syn1, Syn2 byte
	// ReportPeriod is the time between two <EM><bnum> in 10 ms, 0 for
	// none.
	ReportPeriod int
	// ShieldDC shields DC1 and DC3 to the DTE (it has DC1/DC3 flow
	// control from us).
	ShieldDC bool
	// DCFlow tells that DC1 and DC3 of the DTE are its flow control,
	// not data.
	DCFlow bool
}

// SyncCommand is what the DTE asks of the DCE in band.
type SyncCommand int

// The commands.
const (
	SyncEcs     SyncCommand = iota // online command state
	SyncEot                        // end the carrier
	SyncRate                       // the highest rates (two codes)
	SyncRetrain                    // a retrain
	SyncReneg                      // a rate renegotiation
)

// SyncOwner is an Owner that takes the in-band commands of the
// synchronous access mode. The commands of an Owner without it are
// dropped.
type SyncOwner interface {
	// SyncCommand takes one command of the DTE.
	//
	//   - c: the command.
	//   - tx, rx: the codes of <EM><rate> (V80CodeRate), else 0.
	SyncCommand(c SyncCommand, tx, rx byte)
}

// v80Input is what nextInput found.
type v80Input int

const (
	v80None v80Input = iota // the DTE has nothing more now
	v80Data                 // an octet of data
	v80Done                 // an in-band command was done
)

// The HDLC flag, and the octet of an abort and of marks.
const v80Ones = 0xff

// v80Pend is the length of the list of items for the line.
const v80Pend = 8

// v80OutSize is the size of the ring to the DTE.
const v80OutSize = 2048

// syncAccess is the framer of the synchronous access mode.
type syncAccess struct {
	bitFramer
	cfg    SyncConfig
	framed bool
	// the input of the DTE: after EM (1), after <EM><rate> (2 and 3);
	// the codes of <EM><rate> so far; the second octet of a pair
	esc     int
	rate    [2]byte
	pairN   int
	pairOct byte
	// the items for the line, oldest first: each with zero insertion
	// or as it is (raw)
	pend     [v80Pend]byte
	pendRaw  [v80Pend]bool
	pendHead int
	pendN    int
	// transmit: the underrun reported, Syn2 next on an underrun, a
	// frame begun (its FCS so far), a flag due before the next octet,
	// the 1s in a row, the octets of the DTE dropped since the underrun
	// (<framed_un_ov> 1)
	underrun   bool
	synSecond  bool
	inFrame    bool
	txFCS      uint32
	needFlag   bool
	txOnes     int
	discard    bool
	discarded  int
	reportLeft int // the bits until the next <EM><bnum>
	// receive (framed): hunting for a flag, the 1s in a row, the octet
	// so far and its bits, the bits since the flag, the octets of the
	// frame and its FCS so far, the octets of the FCS held back
	hunt    bool
	rxOnes  int
	rxOct   byte
	rxN     int
	rxBits  int
	rxCount int
	rxFCS   uint32
	held    [4]byte
	heldN   int
	// receive (transparent, <trans_idle> 1 or 2): hunting for the SYN,
	// the last 16 bits (the latest at the top) and their number
	synHunting bool
	synReg     uint16
	synBits    int
	// to the DTE: a ring of octets, an overrun to report
	out      [v80OutSize]byte
	outHead  int
	outCount int
	rover    bool
}

// start starts the synchronous access mode after CONNECT: transparent
// both ways, nothing decoded, the first idle octet an underrun to
// report.
//
//   - l: the link.
//   - cfg: the configuration.
func (s *syncAccess) start(l *Link, cfg SyncConfig) {
	*s = syncAccess{cfg: cfg}
	s.framerStart(l)
	s.rxReset(true)
	s.synHunt()
	l.setTimer(0, timerNone)
	idle, unov := "flags", "abort on underrun"
	if cfg.FramedIdle != 0 {
		idle = "marks"
	}
	if cfg.FramedUnOv != 0 {
		unov = "flag on underrun"
	}
	l.logf("v80: synchronous access, transparent; idle %s, %s, crc %d, syn 0x%02x 0x%02x (trans_idle %d).",
		idle, unov, cfg.CRC, cfg.Syn1, cfg.Syn2, cfg.TransIdle)
}

// synHunts tells that the transparent receiver hunts for the SYN
// sequence (8.8.1.2/V.80).
func (s *syncAccess) synHunts() bool { return s.cfg.TransIdle == 1 || s.cfg.TransIdle == 2 }

// synHunt starts the hunt of the transparent receiver for the SYN
// sequence, when <trans_idle> asks for it: nothing goes to the DTE
// until it comes.
func (s *syncAccess) synHunt() {
	s.synHunting = s.synHunts()
	s.synReg, s.synBits = 0, 0
}

// enterFramed changes from the transparent sub-mode to the framed one
// (<EM><flag>): no frame begun, the receiver hunts, its buffer flushed.
func (s *syncAccess) enterFramed() {
	s.link.logf("v80: framed.")
	s.framed = true
	s.inFrame, s.needFlag = false, false
	s.txOnes = 0
	s.rxReset(true)
	s.outCount, s.rover = 0, false
}

// enterTransparent changes to the transparent sub-mode (<EM><mark>): a
// frame that is sent stays as it is, the octets of the receiver from
// here, its buffer flushed.
func (s *syncAccess) enterTransparent() {
	s.link.logf("v80: transparent.")
	s.framed = false
	s.inFrame, s.discard = false, false
	s.underrun, s.synSecond = false, false
	s.rx.clear()
	s.synHunt()
	s.outCount, s.rover = 0, false
}

// clock counts the bits that went out, and sends <EM><bnum> with the
// octets that the DTE buffer holds each report_period 10 ms at the
// rate of the pump.
//
//   - bits: the bits that went out.
func (s *syncAccess) clock(bits int) {
	if s.cfg.ReportPeriod == 0 {
		return
	}
	if s.reportLeft -= bits; s.reportLeft > 0 {
		return
	}
	rate := s.link.owner.TxRate()
	if rate <= 0 {
		rate = 28800
	}
	period := max(rate*s.cfg.ReportPeriod/100, 1)
	if s.reportLeft += period; s.reportLeft <= 0 {
		s.reportLeft = period
	}
	s.indicate(V80BNum, v80Octnum(s.link.owner.TxBuffered())...)
}

// v80Octnum returns v (0 to 16383) as <octnum0> <octnum1> (8.4/V.80):
// seven bits in each, above a 0.
func v80Octnum(v int) []byte {
	v = min(max(v, 0), 16383)
	return []byte{byte(v&0x7f) << 1, byte(v>>7&0x7f) << 1}
}

// push adds an item for the line after those that wait.
//
//   - c: the octet.
//   - raw: as it is (flags, aborts, transparent octets), else with zero
//     insertion.
func (s *syncAccess) push(c byte, raw bool) {
	i := (s.pendHead + s.pendN) % v80Pend
	s.pend[i], s.pendRaw[i] = c, raw
	s.pendN++
}

// emit puts the oldest item into the bit queue: the least significant
// bit first, a 0 after each fifth 1 in a row unless raw.
func (s *syncAccess) emit() {
	c, raw := s.pend[s.pendHead], s.pendRaw[s.pendHead]
	s.pendHead = (s.pendHead + 1) % v80Pend
	s.pendN--
	if raw {
		s.tx.put(uint32(reverse(c)), 8)
		s.txOnes = 0
		return
	}
	for range 8 {
		b := uint32(c & 1)
		c >>= 1
		s.tx.put(b, 1)
		if b == 0 {
			s.txOnes = 0
		} else if s.txOnes++; s.txOnes == 5 {
			s.tx.put(0, 1)
			s.txOnes = 0
		}
	}
}

// txFill queues the next item for the line: what waits, else the next
// octet or command of the DTE, else the idle pattern. It always has
// something.
func (s *syncAccess) txFill() bool {
	for s.pendN == 0 {
		switch c, in := s.nextInput(); in {
		case v80Data:
			s.data(c)
		case v80None:
			s.idle()
		}
	}
	s.emit()
	return true
}

// nextInput returns the next octet of the DTE (v80Data), or tells that
// an in-band command was done (v80Done: there may be bits to send), or
// that the DTE has nothing more now (v80None). An EM and what follows
// it may come in separate reads.
func (s *syncAccess) nextInput() (byte, v80Input) {
	if s.pairN != 0 {
		s.pairN = 0
		return s.pairOct, v80Data
	}
	var b [1]byte
	for {
		if s.link.readChars(b[:]) != 1 {
			return 0, v80None
		}
		c := b[0]
		switch {
		case s.esc >= 2:
			// <EM><rate><tx><rx>
			s.rate[s.esc-2] = c
			if s.esc++; s.esc == 3 {
				continue
			}
			s.esc = 0
			s.command(SyncRate, s.rate[0], s.rate[1])
			return 0, v80Done
		case s.esc == 1:
			s.esc = 0
			if o, ok := v80Unshield(c); ok {
				if len(o) == 2 {
					s.pairOct, s.pairN = o[1], 1
				}
				return o[0], v80Data
			}
			if !v80CommandChar(c) {
				// 6.1.6/V.80: not a command, the octet is data
				s.link.logf("v80: EM 0x%02x: no command.", c)
				return c, v80Data
			}
			if c == V80Rate {
				s.esc = 2
				continue
			}
			s.dteCommand(c)
			return 0, v80Done
		case c == V80EM || c == V80EM8:
			s.esc = 1
		case s.cfg.DCFlow && (c == v80DC1 || c == v80DC3):
		default:
			return c, v80Data
		}
	}
}

// command gives a command to the owner, if it takes them.
//
//   - c: the command.
//   - tx, rx: the codes of <EM><rate>.
func (s *syncAccess) command(c SyncCommand, tx, rx byte) {
	if o, ok := s.link.owner.(SyncOwner); ok {
		o.SyncCommand(c, tx, rx)
	}
}

// dteCommand does the in-band command <EM><code> of the DTE (Table
// 9/V.80).
//
//   - code: the octet after EM.
func (s *syncAccess) dteCommand(code byte) {
	switch code {
	case V80Mark:
		if s.framed {
			s.enterTransparent()
		}
	case V80Flag:
		if !s.framed {
			s.enterFramed()
		}
		if s.inFrame {
			// the FCS, inverted, the low octet first
			f := ^s.txFCS
			for i := range s.fcsLen() {
				s.push(byte(f>>(8*i)), false)
			}
		}
		s.push(flag, true)
		s.inFrame, s.needFlag = false, false
	case V80Err:
		if !s.framed {
			break
		}
		s.push(v80Ones, true)
		s.inFrame, s.needFlag = false, true
	case V80Hunt:
		// framed, or transparent with a SYN to hunt for (else nothing,
		// 8.8.1.2/V.80): the buffer flushed
		if s.framed {
			s.rxReset(true)
			s.outCount = 0
		} else if s.synHunts() {
			s.synHunt()
			s.outCount = 0
		}
	case V80Resume:
		if s.discard {
			s.discard = false
			s.link.logf("v80: resume, %d octets dropped.", s.discarded)
			s.indicate(V80UNum, v80Octnum(s.discarded)...)
		}
	case V80ECS:
		s.command(SyncEcs, 0, 0)
	case V80EOT:
		s.command(SyncEot, 0, 0)
	case V80RTN:
		s.command(SyncRetrain, 0, 0)
	case V80RRN:
		s.command(SyncReneg, 0, 0)
	default:
		s.link.logf("v80: EM 0x%02x ignored.", code)
	}
}

// fcsLen returns the octets of the FCS of a frame: 0, 2 or 4.
func (s *syncAccess) fcsLen() int { return [3]int{0, 2, 4}[min(max(s.cfg.CRC, 0), 2)] }

// fcsInit returns the FCS register at the start of a frame.
func (s *syncAccess) fcsInit() uint32 {
	if s.cfg.CRC == 2 {
		return fcs32Init
	}
	return fcs16Init
}

// fcsAdd returns the FCS register after one more octet.
//
//   - fcs: the register.
//   - c: the octet.
func (s *syncAccess) fcsAdd(fcs uint32, c byte) uint32 {
	if s.cfg.CRC == 2 {
		return fcs32Add(fcs, c)
	}
	return uint32(fcs16Add(uint16(fcs), c))
}

// data takes one octet of the DTE for the line: as it is
// (transparent), in a frame (framed: a flag before it after marks or
// an abort, the FCS begun with it), or dropped while <EM><resume> is
// due.
//
//   - c: the octet.
func (s *syncAccess) data(c byte) {
	if s.discard {
		s.discarded++
		return
	}
	s.underrun, s.synSecond = false, false
	if !s.framed {
		s.push(c, true)
		return
	}
	if !s.inFrame {
		if s.needFlag {
			s.push(flag, true)
		}
		s.needFlag, s.inFrame = false, true
		s.txFCS = s.fcsInit()
	}
	s.txFCS = s.fcsAdd(s.txFCS, c)
	s.push(c, false)
}

// idle fills the line when the DTE has nothing (8.8.1.1, 8.8.2.1/V.80).
// Transparent: Syn1 (Syn1 and Syn2 in turn with <trans_idle> 2), and
// <EM><under> the first time. Framed: a frame cut short ends in an
// abort or a flag (no FCS) with <EM><under> (after the flag the octets
// of the DTE are dropped until <EM><resume>), then flags or marks.
func (s *syncAccess) idle() {
	if !s.framed {
		if !s.underrun {
			s.underrun = true
			s.indicate(V80Under)
		}
		syn := s.cfg.Syn1
		if s.synSecond {
			syn = s.cfg.Syn2
		}
		s.push(syn, true)
		s.synSecond = s.cfg.TransIdle == 2 && !s.synSecond
		return
	}
	if s.inFrame {
		s.inFrame = false
		if s.cfg.FramedUnOv != 0 {
			s.push(flag, true)
			s.discard, s.discarded = true, 0
		} else {
			s.push(v80Ones, true)
			s.needFlag = true
		}
		s.link.logf("v80: tx underrun in a frame.")
		s.indicate(V80Under)
	}
	if s.cfg.FramedIdle != 0 {
		s.push(v80Ones, true)
		s.needFlag = true
	} else {
		s.push(flag, true)
		s.needFlag = false
	}
}

// rxScan takes the bits of the line: octets as they come (transparent,
// the least significant bit first, after the SYN when it hunts for it),
// or bit by bit to the HDLC receiver.
func (s *syncAccess) rxScan() {
	if !s.framed {
		s.synScan()
		for !s.synHunting && s.rx.n >= 8 {
			c := reverse(s.rx.peekOctet())
			s.rx.n -= 8
			s.put(c)
		}
		return
	}
	for s.rx.n > 0 {
		s.rxBit(s.rx.take())
	}
}

// synScan is the hunt of the transparent receiver: the bits one at a
// time until the last 8 are Syn1 (<trans_idle> 1) or the last 16 Syn1
// then Syn2 (2, Syn1 first on the line). The SYN goes to the DTE, and
// the octets from there on are aligned on it.
func (s *syncAccess) synScan() {
	n := 8
	want := uint16(s.cfg.Syn1)
	if s.cfg.TransIdle == 2 {
		n, want = 16, uint16(s.cfg.Syn1)|uint16(s.cfg.Syn2)<<8
	}
	for s.synHunting && s.rx.n > 0 {
		s.synReg = s.synReg>>1 | uint16(s.rx.take())<<15
		s.synBits = min(s.synBits+1, 16)
		got := s.synReg
		if n == 8 {
			got >>= 8
		}
		if s.synBits < n || got != want {
			continue
		}
		s.synHunting = false
		s.link.logf("v80: rx SYN found.")
		s.put(s.cfg.Syn1)
		if n == 16 {
			s.put(s.cfg.Syn2)
		}
	}
}

// rxReset sets the receiver to wait for a frame, with nothing received.
//
//   - hunt: it hunts for a flag first.
func (s *syncAccess) rxReset(hunt bool) {
	s.hunt = hunt
	s.rxOnes, s.rxOct, s.rxN = 0, 0, 0
	s.rxBits, s.rxCount = 0, 0
	s.rxFCS = s.fcsInit()
	s.heldN = 0
}

// rxBit takes one bit of a frame. The 0 after five 1s is dropped,
// 0 111111 0 is a flag, seven 1s an abort; the sixth 1 waits to see
// which. The others are data, the least significant first (the first
// six bits of a flag come in as data too, and rxFlag takes them out).
//
//   - b: the bit.
func (s *syncAccess) rxBit(b byte) {
	if b != 0 {
		if s.rxOnes++; s.rxOnes == 7 {
			s.rxAbort()
		}
		if s.rxOnes >= 6 {
			return
		}
	} else {
		ones := s.rxOnes
		s.rxOnes = 0
		if ones == 6 {
			s.rxFlag()
			return
		}
		if ones >= 5 {
			return
		}
	}
	if s.hunt {
		return
	}
	s.rxBits++
	s.rxOct |= b << s.rxN
	if s.rxN++; s.rxN == 8 {
		s.rxOctet(s.rxOct)
		s.rxOct, s.rxN = 0, 0
	}
}

// rxOctet takes one octet of a frame: to the DTE, but for the last two
// or four while the DCE checks the FCS (they can be the FCS).
//
//   - c: the octet.
func (s *syncAccess) rxOctet(c byte) {
	s.rxCount++
	n := s.fcsLen()
	if n == 0 {
		s.put(c)
		return
	}
	s.rxFCS = s.fcsAdd(s.rxFCS, c)
	if s.heldN == n {
		s.put(s.held[0])
		copy(s.held[:n-1], s.held[1:n])
		s.heldN--
	}
	s.held[s.heldN] = c
	s.heldN++
}

// rxFlag takes a flag. After the hunt it sends <EM><err>
// (8.8.2.2/V.80). Else it ends the frame before it, if that had data:
// <EM><flag> for a frame of whole octets with a good FCS (if checked),
// <EM><err> for the others. Then the next frame starts.
func (s *syncAccess) rxFlag() {
	if s.hunt {
		s.indicate(V80Err)
		s.rxReset(false)
		return
	}
	// The 0 and five 1s of the flag came in as data (only the 1s when
	// its 0 closed the flag before).
	extra := min(s.rxBits, 6)
	if s.rxBits > extra {
		good := s.rxN == extra
		switch s.cfg.CRC {
		case 1:
			good = good && s.rxCount > 2 && uint16(s.rxFCS) == fcs16Good
		case 2:
			good = good && s.rxCount > 4 && s.rxFCS == fcs32Good
		}
		code := byte(V80Flag)
		if good {
			s.link.stats.RxFrames++
		} else {
			s.link.logf("v80: rx bad frame (%d octets, %d bits).", s.rxCount, s.rxN-extra)
			s.link.stats.RxErrors++
			code = V80Err
		}
		s.indicate(code)
	}
	s.rxReset(false)
}

// rxAbort takes seven 1s: an abort, or the marks of the remote after a
// frame. It sends <EM><mark> (not while it hunts) and hunts.
func (s *syncAccess) rxAbort() {
	if !s.hunt {
		s.indicate(V80Mark)
	}
	s.rxReset(true)
	s.rxOnes = 7
}

// put gives a received octet to the DTE, shielded if it is EM (either
// form) or, with DC1/DC3 flow control of the DTE, DC1 or DC3.
//
//   - c: the octet.
func (s *syncAccess) put(c byte) {
	for i, sh := range v80Shielded {
		if c == sh && (i < 2 || s.cfg.ShieldDC) {
			s.putRaw(V80EM, v80Single[i])
			return
		}
	}
	s.putRaw(c)
}

// indicate sends the indication <EM><code> with its parameter octets to
// the DTE.
//
//   - code: the code.
//   - par: up to two parameter octets.
func (s *syncAccess) indicate(code byte, par ...byte) {
	s.putRaw(append([]byte{V80EM, code}, par[:min(len(par), 2)]...)...)
}

// putRaw puts octets into the ring to the DTE, all or none. They are
// dropped while not online (the online command state discards what
// comes, 8.8.3/V.80). Before the first ones that fit after some were
// lost goes <EM><rover>.
//
//   - p: the octets.
func (s *syncAccess) putRaw(p ...byte) {
	if !s.link.online {
		return
	}
	if s.rover && s.outCount+2+len(p) <= v80OutSize {
		s.rover = false
		s.ringAdd(V80EM, V80ROver)
	}
	if s.rover || s.outCount+len(p) > v80OutSize {
		if !s.rover {
			s.link.logf("v80: rx overrun.")
		}
		s.rover = true
		return
	}
	s.ringAdd(p...)
}

// ringAdd adds octets to the ring to the DTE, which has room.
//
//   - p: the octets.
func (s *syncAccess) ringAdd(p ...byte) {
	for _, c := range p {
		s.out[(s.outHead+s.outCount)%v80OutSize] = c
		s.outCount++
	}
}

// flush gives the ring to the DTE, as much as it takes now. The ring is
// emptied when not online.
func (s *syncAccess) flush() {
	if !s.link.online {
		s.outCount = 0
		return
	}
	for s.outCount > 0 {
		run := min(v80OutSize-s.outHead, s.outCount)
		w := s.link.writeChars(s.out[s.outHead : s.outHead+run])
		if w <= 0 {
			break
		}
		s.outHead = (s.outHead + w) % v80OutSize
		s.outCount -= w
	}
}
