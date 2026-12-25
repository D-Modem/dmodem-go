// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/v110"
)

// The clear channel pump (AT+MS=CLEAR), a port of dsp/dp_clear.cpp: a
// 64 kbit/s digital channel with no modulation, such as the
// unrestricted digital bearer of an ISDN B-channel (a SIP call in
// CLEARMODE, RFC 4040, or a data call of a PBX). Each octet of the line
// carries 8 bits of the link each way, the first the most significant
// (I.460, RFC 4040): 64000 bit/s both ways. Or V.110's rate adaption on
// it, at a user rate of 300 to 56000 bit/s (Runtime.V110).
//
// The samples of the line are its octets through the G.711 law of the
// line. A-law gives each octet back as it was; mu-law has one sample for
// both its zeros, so 0xFF arrives for 0x7F.
//
// The start at 64 kbit/s is D-Modem's own: each end sends HDLC flags
// until it has heard clearHear of the far end's in a row, then
// clearTail more, then clearMark octets of ones, then the bits of the
// link, with Connect. What the far end sends from its ones goes to the
// link. A far end that sends something else after its flags (other ISDN
// equipment, whose link starts with them: X.75's SABM) is taken from
// there, a flag first. No flags within S7 is Error. Nothing tells a
// carrier from none: the line ends the call.
//
// V.110: each end sends frames with S and X OFF and its D bits ones
// until it is in frame sync with the far end, then S and X ON. Connect
// comes at the user rate in sync with the far end's X ON. The user's
// bits go to the link while their S bits are ON. 56000 bit/s has no
// frames and connects at once. The data phase ends as 7.1.4/V.110 has
// it (S OFF, X ON and the D bits 0, until the far end answers with S
// OFF), or after 3 s out of sync (7.1.5). An answerer with no V.110
// rate of its own looks for frames at each intermediate rate while it
// waits for flags: the first in sync, by its E bits, gives the rate.

// The start, the exit and the limits of the clear channel pump.
const (
	clearSync = iota
	clearData

	clearRate  = 64000
	clearHear  = 32 // the far end's flags in a row that start the call (4 ms)
	clearTail  = 64 // our flags after them (8 ms)
	clearMark  = 64 // our ones after those (8 ms)
	clearFlag  = 0x7e
	clearOnes  = 0xff
	clearHunts = 4 // the intermediate rates that an answerer looks at

	clearExitFrames = 3        // the frames of our exit before the end
	clearExitHeard  = 2        // the far end's exit frames in a row
	clearExitMs     = 1000     // the longest wait for the answer to ours
	clearLost       = 3 * 8000 // octets out of sync in data before our exit
)

// The exits of V.110's data phase (7.1.4, 7.1.5).
const (
	exitNone   = iota
	exitOurs   // we hang up
	exitTheirs // the far end hangs up: we answer
	exitLost   // ours, after the frames were lost too long
)

// clearPump is the clear channel pump.
type clearPump struct {
	Base
	law      g711.Law
	run      int  // the far end's flags in a row
	heard    bool // clearHear of them came
	open     bool // its ones came: data from it
	reported bool // the modem has our Connect
	tail     int
	mark     int
	held     []byte // the far end's bits before the modem had our Connect
	bits     [8]byte

	// V.110
	vr           *v110.Rate
	hunting      bool
	hunt         [clearHunts]v110.Sync
	adapt        v110.Adapt
	rx           v110.Sync
	irBits       int
	tx           [80]byte
	txPos        int
	exit         int
	exitSent     int
	exitHeard    int
	exitAnswered bool
	lost         int
	user         [48]byte
}

// init registers the clear channel pump.
func init() { Register(newClear, Clear) }

// newClear makes the pump at 8000 Hz (a clear channel has no other
// rate): V.110 at the rate that Runtime.V110 asks for, or looked for by
// the answerer.
func newClear(cfg *Config) (Pump, error) {
	if cfg.Rate != 8000 {
		return nil, ErrUnknownID
	}
	p := &clearPump{law: g711.ULaw}
	p.setup(cfg, "CLEAR")
	p.statLineBoth(8000, 0)
	if p.rt.ALaw {
		p.law = g711.ALaw
	}
	p.rt.V110Rate = 0
	p.state = clearSync
	p.logf("start, caller %v, A-law %v", p.caller, p.rt.ALaw)
	if asked := p.rt.V110; asked != 0 {
		r := v110.ByUser(asked)
		if r == nil {
			p.logf("V.110 has no %d bit/s", asked)
			return nil, ErrUnknownID
		}
		p.v110Start(r, nil)
	} else if !p.caller {
		p.hunting = true
		for k := range p.hunt {
			p.hunt[k].Init()
		}
	}
	return p, nil
}

// source returns an octet of the link's bits, the first the most
// significant (ones when it has none).
func (p *clearPump) source() byte {
	b := p.bits[:]
	for i := range b {
		b[i] = 1
	}
	p.getBits(b)
	v := byte(0)
	for i, x := range b {
		v |= (x & 1) << (7 - i)
	}
	return v
}

// putLink gives received bits to the link, or holds them until the
// modem has our Connect.
func (p *clearPump) putLink(b []byte) {
	if p.reported {
		p.putBits(b)
		return
	}
	p.held = append(p.held, b...)
}

// sink gives a received octet to the link, the first bit the most
// significant.
func (p *clearPump) sink(v byte) {
	var b [8]byte
	for k := range b {
		b[k] = v >> (7 - k) & 1
	}
	p.putLink(b[:])
}

// v110Start runs V.110 at the rate r from now on.
//
//   - synced: the frame sync that the answerer's hunt found, kept (nil
//     for none).
func (p *clearPump) v110Start(r *v110.Rate, synced *v110.Sync) {
	p.vr, p.hunting = r, false
	p.adapt.Init(r)
	p.irBits = r.IR / 8000
	if synced != nil {
		p.rx = *synced
	} else {
		p.rx.Init()
	}
	p.txPos = 80
	p.logf("V.110 at %d bit/s (intermediate rate %d), found %v", r.User, r.IR, synced != nil)
}

// huntOctet looks for V.110 frames in the first 1, 2, 4 and 8 bits of
// the octet r at each intermediate rate. The first rate in sync whose E
// bits name a user rate is the call's. It tells that it found one.
func (p *clearPump) huntOctet(r byte) bool {
	for h := range p.hunt {
		k := 1 << h
		for i := range k {
			if !p.hunt[h].Put(r >> (7 - i) & 1) {
				continue
			}
			f := p.hunt[h].Frame()
			rate := v110.Found(8000*k, f.E[0]|f.E[1]<<1|f.E[2]<<2)
			if rate == nil {
				continue
			}
			s := p.hunt[h]
			p.v110Start(rate, &s)
			// (the bits after the end of this frame are the next's)
			for j := i + 1; j < k; j++ {
				p.rx.Put(r >> (7 - j) & 1)
			}
			return true
		}
	}
	return false
}

// v110Rx takes an octet of V.110: the bits of its intermediate rate to
// the frame sync, the user's bits of a frame to the link while its S
// bits are ON. It returns Connect in sync with the far end's X ON, and
// Error at the end of the exit.
func (p *clearPump) v110Rx(r byte) Status {
	ret := OK
	if p.vr.Fill == v110.Octet56 {
		if p.state == clearData {
			var b [7]byte
			for i := range b {
				b[i] = r >> (7 - i) & 1
			}
			p.putLink(b[:])
		}
		return ret
	}
	for i := range p.irBits {
		if !p.rx.Put(r >> (7 - i) & 1) {
			continue
		}
		f := p.rx.Frame()
		if p.state == clearData {
			p.exitRx(f)
		}
		if p.state == clearSync && f.X == 0 {
			p.setState(clearData)
			p.rt.V110Rate = p.vr.User
			p.logf("V.110 in sync, the far end's X ON")
			ret = p.connectAt(p.vr.User, p.vr.User)
		}
		if p.state != clearData {
			continue
		}
		u := p.user[:p.vr.UserBits]
		p.adapt.FromFrame(u, f)
		if f.S != 0 {
			for k := range u {
				u[k] = 1
			}
		}
		p.putLink(u)
	}
	if p.state == clearData {
		p.lost++
		if p.rx.Synced() {
			p.lost = 0
		}
		if p.lost >= clearLost && p.exit == exitNone {
			p.logf("V.110 out of sync for 3 s: our disconnect")
			p.exit = exitLost
		}
		if p.exit == exitOurs && p.lost > 0 {
			p.exitAnswered = true
		}
		if p.exit != exitNone && p.exitSent >= clearExitFrames && (p.exit != exitOurs || p.exitAnswered) {
			p.logf("V.110 disconnected")
			ret = Error
		}
	}
	return ret
}

// exitRx takes a frame of the data phase: the far end's disconnect (S
// OFF and its D bits 0, clearExitHeard frames in a row), answered with
// ours, or its answer to ours (S OFF).
func (p *clearPump) exitRx(f *v110.Frame) {
	zeros := true
	for _, b := range f.D {
		zeros = zeros && b == 0
	}
	if f.S != 0 && zeros {
		p.exitHeard++
	} else {
		p.exitHeard = 0
	}
	if p.exit == exitOurs && f.S != 0 {
		p.exitAnswered = true
	}
	if p.exit == exitNone && p.exitHeard >= clearExitHeard {
		p.logf("V.110: the far end disconnects")
		p.exit = exitTheirs
	}
}

// Hangup starts our disconnect in V.110's data phase (S OFF, X ON, the
// D bits 0) until the far end answers, for up to clearExitMs.
func (p *clearPump) Hangup() int {
	if p.vr == nil || p.vr.Fill == v110.Octet56 || p.state != clearData || p.exit != exitNone {
		return 0
	}
	p.logf("V.110: our disconnect")
	p.exit = exitOurs
	return clearExitMs
}

// v110Tx returns an octet of V.110 to send: the next bits of our frames
// (S and X ON in sync, the link's bits in data, else ones), or the 7
// bits of 56000 and a one.
func (p *clearPump) v110Tx() byte {
	b := p.bits[:]
	if p.vr.Fill == v110.Octet56 {
		for i := range b {
			b[i] = 1
		}
		if p.state == clearData {
			p.getBits(b[:7])
		}
		return v110.RA2Octet(b, 8)
	}
	if p.txPos >= 80 {
		var f v110.Frame
		u := p.user[:]
		fill := byte(1)
		if p.exit != exitNone {
			fill = 0
		}
		for k := range u {
			u[k] = fill
		}
		synced := p.rx.Synced()
		if p.exit == exitNone && p.state == clearData && synced {
			p.getBits(u[:p.vr.UserBits])
		}
		p.adapt.ToFrame(&f, u)
		switch {
		case p.exit != exitNone:
			// 7.1.4.1: S OFF, X ON; 7.1.5 e): all OFF
			f.S, f.X = 1, 0
			if p.exit == exitLost {
				f.X = 1
			}
			p.exitSent++
		case p.state == clearData:
			// 7.1.5 b): out of sync, X OFF alone
			f.S, f.X = 0, 0
			if !synced {
				f.X = 1
			}
		default:
			f.S, f.X = 1, 1
			if synced {
				f.S, f.X = 0, 0
			}
		}
		f.Bits(&p.tx)
		p.txPos = 0
	}
	o := v110.RA2Octet(p.tx[p.txPos:], p.irBits)
	p.txPos += p.irBits
	return o
}

// clearRx takes an octet at 64 kbit/s: the far end's flags counted, its
// data (from its ones, or what follows its flags) to the link.
func (p *clearPump) clearRx(r byte) {
	switch {
	case !p.heard:
		p.run++
		if r != clearFlag {
			p.run = 0
		}
		if p.run >= clearHear {
			p.heard, p.hunting = true, false
			p.logf("the far end's flags at %d ms", p.total*1000/p.Base.rate)
		}
	case !p.open && r != clearFlag:
		// its ones, or the frames of another device after its flags
		// (with a flag before them for the link's framer)
		p.open = true
		if r != clearOnes {
			p.logf("the far end's data after its flags, no ones")
			p.sink(clearFlag)
		}
	}
	if p.open {
		p.sink(r)
	}
}

// clearTx returns an octet at 64 kbit/s to send: flags until we heard
// the far end's and clearTail more, clearMark octets of ones, then the
// link's bits (Connect then).
func (p *clearPump) clearTx() (byte, Status) {
	if !p.heard || p.tail < clearTail {
		if p.heard {
			p.tail++
		}
		return clearFlag, OK
	}
	if p.mark < clearMark {
		p.mark++
		return clearOnes, OK
	}
	ret := OK
	if p.state == clearSync {
		p.setState(clearData)
		ret = p.connectAt(clearRate, clearRate)
	}
	return p.source(), ret
}

// Process takes a block of octets each way: the start, Connect, the
// data; Error when the far end is not there within S7.
func (p *clearPump) Process(in, out []int16) Status {
	ret := OK
	if p.reported && len(p.held) > 0 {
		p.putBits(p.held)
		p.held = p.held[:0]
	}
	if p.vr != nil && p.vr.Fill == v110.Octet56 && p.state == clearSync {
		p.setState(clearData)
		p.rt.V110Rate = p.vr.User
		ret = p.connectAt(p.vr.User, p.vr.User)
	}
	for i, x := range in {
		r := g711.EncodeOctet(p.law, x)
		var t byte
		st := OK
		found := p.hunting && p.huntOctet(r)
		switch {
		case p.vr != nil:
			if !found {
				st = p.v110Rx(r)
			}
			t = p.v110Tx()
		default:
			p.clearRx(r)
			t, st = p.clearTx()
		}
		if st != OK {
			ret = st
		}
		out[i] = g711.DecodeOctet(p.law, t)
	}
	p.total += len(in)
	p.count += len(in)
	if ret == Connect {
		p.reported = true
	}
	if p.state == clearSync && p.total >= p.timeout {
		p.logf("no flags or V.110 frames from the far end")
		return Error
	}
	return ret
}
