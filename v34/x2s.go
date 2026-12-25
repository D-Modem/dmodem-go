// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// X2Sym is symmetric x2: USRobotics' x2 between two digital modems (the
// I-modem's "symetric mode"), on the line's G.711 octets. It holds the
// start-up after INFO0 (the source, the capability frame, the end
// sequence), the rate (64000 or 56000 bit/s both ways) and the data
// mode. It is a port of x2s.h and x2s.cpp of D-Modem C++; the section
// numbers are those of docs/dsp/x2-symmetric-details.md there.

import "github.com/D-Modem/dmodem-go/link"

// The events of X2Sym.Rx and X2Sym.Tx.
const (
	X2SNone    = iota
	X2SConnect // data mode both ways
	X2SFail    // no data mode in time, no rate, or the peer has gone
)

const (
	x2sRunN    = 1747              // the source's run, in octets (section 4.1)
	x2sSourceN = x2sRunN + 7 + 256 // the source's whole length
	x2sFrameN  = 12                // the frame's octets (section 6.1)
	// X2SLimit is the start-up's limit in octets sent (4 s; section
	// 10.3): some four times what a start-up takes on a line with
	// 0.5 s of delay.
	X2SLimit = 32000
	// X2SNoPeer: the answering end has no source from the caller in
	// this many octets sent (3 s): V.34 (section 10.3).
	X2SNoPeer = 24000
	// x2sSameMax: the same octet received this long at 64000 bit/s:
	// the peer has gone (1 s).
	x2sSameMax = 8000
	// X2SMask0 is the mask at the start: 64000 (bit 6) and 56000
	// (bit 0).
	X2SMask0 = 0x41
)

// The receiver's states (sections 5.1, 6.3, 6.6).
const (
	x2srRun    = iota // 7 of 7e / 7f
	x2srZero          // 7 of 00 to 03
	x2srPair1         // k
	x2srPair2         // ff - k
	x2srFStart        // 2 of 80 / 81
	x2srFWord         // w0 to w4
	x2srFCRC          // 4 nibbles of the check value
	x2srEnd           // 4 of 80 / 81
	x2srData
)

// The transmitter's states (sections 4.2, 6.1, 6.6).
const (
	x2stIdle   = iota // ff (the originating end, at first)
	x2stSource        //
	x2stFrame         //
	x2stEnd           // ff 81 81 81 81
	x2stData          //
)

// X2SRate returns the rate (section 7.3) for these values after the
// merge: 64000, 56000, or 0 for none. The originating end, and an
// answering end whose peer is D-Modem, go by the merged map; an
// answering end whose peer is an I-modem by its own map, which is what
// that I-modem goes by (it has only our first frame). 64000 needs mask
// bit 6, 56000 bit 0.
//
//   - orig: we are the originating end.
//   - dmPeer: the peer's w1 has D-Modem's mark.
//   - own: our receiver's map.
//   - merged: the map after the merge.
//   - mask: the mask after it.
func X2SRate(orig, dmPeer bool, own, merged, mask uint16) int {
	m := own
	if orig || dmPeer {
		m = merged
	}
	if m == 0 && mask&0x40 != 0 {
		return 64000
	}
	if mask&0x01 != 0 {
		return 56000
	}
	return 0
}

// x2sReverse reverses the 8 bits of an octet.
func x2sReverse(c byte) byte {
	var r byte
	for i := 0; i < 8; i++ {
		if c&(1<<i) != 0 {
			r |= 0x80 >> i
		}
	}
	return r
}

// X2Sym is one end of symmetric x2.
type X2Sym struct {
	Orig bool // we are the originating end
	// GetBits and PutBits are the link's data bits.
	GetBits func([]byte)
	PutBits func([]byte)
	DMMark  byte // our w1: 03 (D-Modem), test: 01
	IModem  bool // test: the I-modem's rate rule (7.2) and its w1

	// the transmitter
	txState int
	tn      int // octets of the source or the frame
	frame   [x2sFrameN]byte
	Sent    int // octets since the start

	// the receiver
	rxState int
	phase   int // 0 to 5 (section 5.3)
	count   int
	k       int    // the pair
	Map     uint16 // our map, then the merged map
	OwnMap  uint16 // ours at the merge
	Mask    uint16
	crc     uint16 // the frame's check value as it comes
	w       [5]byte
	fcs     uint16 // the 4 nibbles
	Merged  bool   // a good frame came
	DMPeer  bool   // with D-Modem's mark

	// the rate and the data mode
	Rate      int // 64000 or 56000 (0: not yet)
	width     int // 8 or 7
	wmask     byte
	Scr       bool // the scrambler is on
	thist     uint32
	rhist     uint32 // the GPC histories, s[n-1] in bit 0
	connected bool
	lastRx    byte
	same      int // how many in a row (in data mode)
}

// Init sets the start. The answering end sends the source at once; the
// originating end sends the idle octet until it has the answering
// end's source. The receivers of both look for the run.
//
//   - orig: we are the originating end.
func (x *X2Sym) Init(orig bool) {
	*x = X2Sym{Orig: orig, GetBits: x.GetBits, PutBits: x.PutBits, DMMark: 0x03,
		Mask: X2SMask0, crc: 0xffff, width: 8, wmask: 0xff, Scr: true}
	x.txState = x2stSource
	if orig {
		x.txState = x2stIdle
	}
	x.rxRestart()
}

// Synced tells whether the receiver has the run and the zeros (the
// originating end then stops tone B: 7 of 7e alone can be a quiet
// line).
func (x *X2Sym) Synced() bool { return x.rxState >= x2srPair1 }

// Data tells whether data mode is on both ways.
func (x *X2Sym) Data() bool { return x.txState == x2stData && x.rxState == x2srData }

// rxRestart starts the run state again (section 5.2): the map 0, the
// phase 4, the count 0.
func (x *X2Sym) rxRestart() {
	x.rxState = x2srRun
	x.Map = 0
	x.phase = 4
	x.count = 0
}

// rxPhase moves the phase on by one (modulo 6), before each octet of
// the source is examined.
//
//   - err: set the phase's bit of the map (an error in bit 0).
func (x *X2Sym) rxPhase(err bool) {
	x.phase = (x.phase + 1) % 6
	if err {
		x.Map |= 1 << x.phase
	}
}

// makeFrame makes the octets of our frame with the map and the mask of
// now (sections 6.1 and 6.2): ff 81 81 w0..w4 and the complement of the
// CRC in 4 nibbles, the least significant first.
func (x *X2Sym) makeFrame() {
	var f [5]byte
	f[0] = 0x01
	f[1] = x.DMMark
	f[2] = byte((x.Map<<1)&0x7e) | 1
	f[3] = 1
	if x.Map == 0 {
		f[3] |= 0x02 | 0x08
	}
	if x.Map&x.Mask&0x40 != 0 {
		f[3] |= 0x04
	}
	f[4] = byte((x.Mask<<1)&0x7e) | 1
	x.frame[0] = 0xff
	x.frame[1], x.frame[2] = 0x81, 0x81
	c := uint16(0xffff)
	for i, v := range f {
		x.frame[3+i] = v
		c = link.FCS16Add(c, v)
	}
	c = ^c
	for i := 0; i < 4; i++ {
		x.frame[8+i] = byte((c>>(4*i))&15)<<1 | 1
	}
}

// merge takes the received w0 to w4 (section 6.4): the maps together,
// the masks together, and the rate (7.3). Our scrambler follows the
// rate. It returns false for no rate.
func (x *X2Sym) merge() bool {
	peer := uint16(x.w[2]>>1)&0x3f | uint16(x.w[3]&0x04)<<4
	pmask := uint16(x.w[4]>>1)&0x3f | uint16(x.w[3]&0x02)<<5
	ownMask := x.Mask
	x.OwnMap = x.Map
	x.Map |= peer
	x.Mask &= 0xff80 | pmask
	x.DMPeer = x.w[1]&0x02 != 0
	x.Merged = true
	switch {
	case x.IModem:
		// (test) section 7.2: mask bit 6, then bit 0
		x.Rate = 0
		if x.Mask&0x40 != 0 {
			x.Rate = 64000
		} else if x.Mask&0x01 != 0 {
			x.Rate = 56000
		}
	case x.Orig || x.DMPeer:
		x.Rate = X2SRate(x.Orig, x.DMPeer, x.OwnMap, x.Map, x.Mask)
	default:
		// an I-modem originating end: its bit 6 of the mask is from
		// our first frame, so ours is from before the merge too
		x.Rate = X2SRate(x.Orig, x.DMPeer, x.OwnMap, x.Map, x.Mask&^0x40|ownMask&0x40)
	}
	if x.Rate == 0 {
		return false
	}
	x.width, x.wmask = 7, 0x7f
	if x.Rate == 64000 {
		x.width, x.wmask = 8, 0xff
	}
	if x.IModem {
		x.Scr = x.w[3]&0x08 != 0
	} else {
		x.Scr = x.Rate == 64000
	}
	return true
}

// checkConnect returns X2SConnect the first time both directions are in
// data mode.
func (x *X2Sym) checkConnect() int {
	if !x.connected && x.Data() {
		x.connected = true
		return X2SConnect
	}
	return X2SNone
}

// txData returns an octet of the data mode (section 8.1): width bits of
// the link, scrambled (GPC) when on, then the octet's bits reversed.
func (x *X2Sym) txData() byte {
	b := [8]byte{1, 1, 1, 1, 1, 1, 1, 1}
	if x.GetBits != nil {
		x.GetBits(b[:x.width])
	}
	var word byte
	for i := 0; i < x.width; i++ {
		bit := uint32(b[i] & 1)
		if x.Scr {
			bit ^= ((x.thist >> 17) ^ (x.thist >> 22)) & 1
			x.thist = x.thist<<1 | bit
		}
		word |= byte(bit) << i
	}
	return x2sReverse(word & x.wmask)
}

// rxData takes an octet of the data mode (section 8.2): the inverse of
// txData, the bits to the link.
func (x *X2Sym) rxData(c byte) {
	var b [8]byte
	word := x2sReverse(c) & x.wmask
	for i := 0; i < x.width; i++ {
		bit := uint32(word>>i) & 1
		if x.Scr {
			in := bit
			bit ^= ((x.rhist >> 17) ^ (x.rhist >> 22)) & 1
			x.rhist = x.rhist<<1 | in
		}
		b[i] = byte(bit)
	}
	if x.PutBits != nil {
		x.PutBits(b[:x.width])
	}
}

// Tx returns the next octet to send: the idle octet, the source
// (section 4.1), the frame, the end sequence or data; and an event:
// X2SConnect the first time both ways are in data mode, X2SFail past
// the start-up's limit.
func (x *X2Sym) Tx() (byte, int) {
	c := byte(0xff)
	ev := X2SNone
	if x.txState != x2stData {
		if x.Sent++; x.Sent > X2SLimit {
			return c, X2SFail
		}
	}
	switch x.txState {
	case x2stSource:
		switch {
		case x.tn < x2sRunN:
			c = 0x7e
		case x.tn < x2sRunN+7:
			c = 0x00
		default:
			i := x.tn - x2sRunN - 7
			c = byte(i / 2)
			if i&1 != 0 {
				c = byte(0xff - i/2)
			}
		}
		if x.tn++; x.tn == x2sSourceN {
			x.tn = 0
		}
	case x2stFrame:
		// the map and the mask as they are at each new frame
		if x.tn == 0 {
			x.makeFrame()
		}
		c = x.frame[x.tn]
		x.tn = (x.tn + 1) % x2sFrameN
	case x2stEnd:
		if x.tn != 0 {
			c = 0x81
		}
		if x.tn++; x.tn == 5 {
			// our data from the next octet, the scrambler's
			// history from 0
			x.txState = x2stData
			x.thist = 0
			ev = x.checkConnect()
		}
	case x2stData:
		c = x.txData()
	}
	return c, ev
}

// Rx takes an octet received: the source's receiver (section 5.1), the
// frame's (6.3), the end sequence's (6.6), or data. It returns an event.
func (x *X2Sym) Rx(c byte) int {
	switch x.rxState {
	case x2srRun:
		x.rxPhase(c == 0x7f)
		if c != 0x7e && c != 0x7f {
			x.rxRestart()
			break
		}
		if x.count++; x.count == 7 {
			x.rxState = x2srZero
			x.count = 0
		}
	case x2srZero:
		switch {
		case c <= 0x03:
			x.rxPhase(c&1 != 0)
			if c&2 != 0 {
				x.Map |= 0x40
			}
		case c == 0x7e || c == 0x7f:
			// the run again: the zeros from 0
			x.rxPhase(c == 0x7f)
			x.Map &^= 0x40
			x.count = 0
			return X2SNone
		default:
			x.rxRestart()
			return X2SNone
		}
		if x.count++; x.count == 7 {
			x.rxState = x2srPair1
			x.k = 0
		}
	case x2srPair1:
		x.rxPhase(false)
		k := byte(x.k)
		switch {
		case c == k:
		case c|1 == k|1:
			x.Map |= 1 << x.phase
		case k == 0 && c == 0x02:
			x.Map |= 0x40
		default:
			x.rxRestart()
			return X2SNone
		}
		x.rxState = x2srPair2
	case x2srPair2:
		e := byte(0xff - x.k)
		x.rxPhase(false)
		if c != e && c|1 == e|1 {
			x.Map |= 1 << x.phase
		} else if c != e {
			x.rxRestart()
			break
		}
		if x.k++; x.k < 128 {
			x.rxState = x2srPair1
			break
		}
		// the peer's source is complete (section 4.2)
		x.rxState = x2srFStart
		x.count = 0
		x.txState = x2stFrame
		if x.Orig {
			x.txState = x2stSource
		}
		x.tn = 0
	case x2srFStart:
		if c|1 != 0x81 {
			x.count = 0
			break
		}
		if x.count++; x.count == 2 {
			x.rxState = x2srFWord
			x.count = 0
			x.crc = 0xffff
		}
	case x2srFWord:
		x.w[x.count] = c
		x.crc = link.FCS16Add(x.crc, c)
		if x.count++; x.count == 5 {
			x.rxState = x2srFCRC
			x.count = 0
			x.fcs = 0
		}
	case x2srFCRC:
		x.fcs = x.fcs>>4 | uint16((c>>1)&15)<<12
		if x.count++; x.count < 4 {
			break
		}
		x.crc = link.FCS16Add(x.crc, byte(x.fcs))
		x.crc = link.FCS16Add(x.crc, byte(x.fcs>>8))
		x.count = 0
		if x.crc != 0xf0b8 {
			x.rxState = x2srFStart
			break
		}
		if !x.merge() {
			return X2SFail
		}
		// section 6.4, step 5
		x.rxState = x2srEnd
		x.txState = x2stEnd
		if x.Orig {
			x.txState = x2stFrame
		}
		x.tn = 0
	case x2srEnd:
		if c|1 != 0x81 {
			x.count = 0
			break
		}
		if x.count++; x.count < 4 {
			break
		}
		x.rxState = x2srData
		x.rhist = 0
		x.same = 0
		// the originating end: the end sequence from the next
		// octet, then data
		if x.Orig {
			x.txState = x2stEnd
			x.tn = 0
		}
		return x.checkConnect()
	case x2srData:
		x.rxData(c)
		// at 64000 bit/s (scrambled) the same octet for 1 s: the
		// peer has gone
		if c == x.lastRx {
			x.same++
		} else {
			x.same = 0
		}
		x.lastRx = c
		if x.Scr && x.same >= x2sSameMax {
			return X2SFail
		}
	}
	return X2SNone
}
