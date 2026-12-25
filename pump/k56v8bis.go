// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/link"
)

// K56flex's phase 1 in the V.34 pump, as v34_k56.h of the C++ modem:
// V.8bis before V.8.
//
// The digital modem (the answerer) sends CRe (1375 + 2002 Hz for 400
// ms, then 400 Hz for 100 ms; MRe has 650 Hz), waits for the analogue
// modem's CRd (1529 + 2225 Hz, then 1900 Hz), sends its CL 220 ms after
// CRd ends, takes the MS and sends ACK(1). The messages are HDLC frames
// on V.21: the digital modem's on channel 1, the analogue modem's on
// channel 2. V.8 follows, for V.34 alone when the MS selects K56flex.
//
// The analogue modem (the caller) hears CRe or MRe in place of an
// answer tone, sends CRd 150 ms after it, takes the CL, sends its MS and
// takes ACK(1). Then the digital modem's ANSam starts V.8.

// The types of the V.8bis messages (7/V.8bis): the low 4 bits of
// octet 0.
const (
	k8MsgMS   = 1
	k8MsgCL   = 2
	k8MsgACK1 = 4
)

// The I field's NPar(1) bit for a non-standard field (Table 5-1/V.8bis).
const k8IDNS = 0x40

var (
	// k8CLMsg is our CL (the capabilities list): K56flex's non-standard
	// block, as the SM56 client's own with 0x40 in its last octet (the
	// digital modem) and 0x80 there too: the octet is the last of the
	// block.
	k8CLMsg = []byte{0x12, 0xc9, 0x80, 0x80, 0x80, 0x07, 0xb5, 0x02, 0x00, 0x94, 0x81, 0x83, 0xe1}
	// k8MS is the MS of the analogue modem: the SM56 client's. Its last
	// octet is the version octet (k8MSFrom).
	k8MS = []byte{0x11, 0xc9, 0x80, 0x80, 0x80, 0x07, 0xb5, 0x02, 0x00, 0x94, 0x81, 0x83, 0x21}
)

// k8MSVer is the index of the version octet in k8MS.
const k8MSVer = 12

// k8MSFrom returns our MS for the version octet ver of the CL: SM56
// echoes it without 0x40 (the digital modem) and 0x80 (the delimiter).
//
//   - ver: the version octet of the CL.
func k8MSFrom(ver byte) []byte {
	ms := append([]byte(nil), k8MS...)
	ms[k8MSVer] = ver & 0x3f
	return ms
}

// k8Block returns the octets of a block of a parameter tree at pos in
// p: up to and with the first octet that has a bit of delim. It returns
// the last octet of the block and the position after it; ok is false
// when p ends first.
//
//   - p: the message.
//   - pos: where the block starts.
//   - delim: the delimiting bit (0x80 or 0x40).
func k8Block(p []byte, pos int, delim byte) (last byte, next int, setBits int, ok bool) {
	mask := byte(0x7f)
	if delim == 0x40 {
		mask = 0x3f
	}
	for pos < len(p) {
		o := p[pos]
		pos++
		for b := o & mask; b != 0; b &= b - 1 {
			setBits++
		}
		if o&delim != 0 {
			return o, pos, setBits, true
		}
	}
	return 0, pos, setBits, false
}

// k8Tree skips a parameter tree (8.2/V.8bis) at pos in p: NPar(1),
// SPar(1), and a level 2 block (NPar(2), SPar(2), its NPar(3) blocks)
// for each bit of SPar(1). It returns the position after it, and the
// first octet of its NPar(1); ok is false when p ends first.
//
//   - p: the message.
//   - pos: where the tree starts.
func k8Tree(p []byte, pos int) (next int, npar1 byte, ok bool) {
	if pos < len(p) {
		npar1 = p[pos]
	}
	if _, pos, _, ok = k8Block(p, pos, 0x80); !ok {
		return pos, npar1, false
	}
	var blocks int
	if _, pos, blocks, ok = k8Block(p, pos, 0x80); !ok {
		return pos, npar1, false
	}
	for range blocks {
		var last byte
		if last, pos, _, ok = k8Block(p, pos, 0x40); !ok {
			return pos, npar1, false
		}
		if last&0x80 != 0 {
			continue
		}
		var n int
		if last, pos, n, ok = k8Block(p, pos, 0x40); !ok {
			return pos, npar1, false
		}
		if last&0x80 != 0 {
			n = 0
		}
		for range n {
			if last, pos, _, ok = k8Block(p, pos, 0x40); !ok {
				return pos, npar1, false
			}
			if last&0x80 != 0 {
				break
			}
		}
	}
	return pos, npar1, true
}

// k56flexBlock returns where K56flex's block starts in the
// non-standard field of the message p of type typ (as
// v8bis::k56flex_block of the C++ modem), -1 when it has none. The I
// and S fields are parsed as trees, so a level 2 block in the S field
// is skipped.
//
//   - p: the message, without its FCS.
//   - typ: the message type (k8MsgMS or k8MsgCL).
func k56flexBlock(p []byte, typ byte) int {
	if len(p) < 2 || p[0]&0x0f != typ || p[1]&k8IDNS == 0 {
		return -1
	}
	pos, _, ok := k8Tree(p, 1)
	if !ok {
		return -1
	}
	if pos, _, ok = k8Tree(p, pos); !ok {
		return -1
	}
	// the NS field: blocks of a length octet L and L octets
	for pos < len(p) {
		n := int(p[pos])
		if pos+n >= len(p) {
			return -1
		}
		if n > 6 && p[pos+1] == 0xb5 && p[pos+2] == 0x02 && p[pos+6]&1 != 0 {
			return pos
		}
		pos += n + 1
	}
	return -1
}

// k8Part is the state of V.8bis.
type k8Part struct {
	k8Tried bool // V.8bis done (or given up) this call
	// the tones that we send (CRe, MRe or CRd)
	k8O1, k8O2 dsp.Osc
	k8A1, k8A2 float32
	k8Seg2     float32 // CRe's second segment: 400 Hz (650 Hz: MRe)
	// the answerer: 1529, 2225, 1900 Hz (CRd); the caller: 1375, 2002,
	// 650, 400 Hz (MRe or CRe)
	k8G      [4]dsp.Goertzel
	k8Dual   int // blocks of the remote's tone in a row
	k8Crd    int // 1 its tone heard, 2 then it ended
	k8CrdEnd int // where it ended (total)
	// the remote's messages on V.21: HDLC frames
	k8Rx   FskDemod
	k8Hdlc link.HdlcRx
	k8Msg  []byte // the last good frame (no FCS)
	k8Ev   bool   // a good frame came
	k8Ans  int    // the caller: samples of ANSam after V.8bis
}

// k8Init sets V.8bis up for a new call.
func (p *v34Pump) k8Init() {
	p.k56On, p.k56Ms7 = false, false
	p.k8Seg2 = 400
	p.k8Dual, p.k8Crd, p.k8CrdEnd = 0, 0, 0
	if p.caller {
		// MRe's or CRe's tones; the CL and the ACK on V.21 channel 1
		for i, f := range [4]float32{1375, 2002, 650, 400} {
			p.k8G[i].Init(f, 96, v34Srate)
		}
		p.k8Rx.Init(v8CMLow, v8CMHigh, v8FskBaud, v34Srate)
	} else {
		for i, f := range [3]float32{1529, 2225, 1900} {
			p.k8G[i].Init(f, 96, v34Srate)
		}
		p.k8Rx.Init(v8JMLow, v8JMHigh, v8FskBaud, v34Srate)
	}
	p.k56cOn, p.k56RxOn = false, false
	p.k8Hdlc.Init(64, func(d []byte, whole bool) {
		// a message of one octet at least, when its FCS is good
		if !whole || len(d) < 3 || link.FCS16(d) != link.FCS16Good {
			return
		}
		p.k8Msg = append(p.k8Msg[:0], d[:len(d)-2]...)
		p.k8Ev = true
	})
	p.k8Msg = p.k8Msg[:0]
	p.k8Ev = false
}

// k8CReStart starts our initiating signal (the digital modem): the
// tones of its first segment, at the level of the SM56 tests. It is
// CRe (400 Hz in its second segment), as a Rockwell server sends it;
// hooks.K56.MRe sends MRe (650 Hz).
func (p *v34Pump) k8CReStart() {
	p.k8Seg2 = 400
	name := "CRe"
	if p.k56MRe {
		p.k8Seg2, name = 650, "MRe"
	}
	p.k8O1.SetFreq(1375, v34Srate)
	p.k8O2.SetFreq(2002, v34Srate)
	p.k8A1, p.k8A2 = v34ToneAmp/2, v34ToneAmp/2
	p.logf("V.8bis %s", name)
}

// k8Frame puts the HDLC frame of the message o in the V.8 transmitter's
// queue (7.1/V.8bis): ones, three flags, the frame (its octets least
// significant bit first, a zero stuffed after five ones, the FCS), two
// flags. It sends it on V.21 at mark and space.
//
//   - o: the message.
//   - mark, space: the V.21 channel.
func (p *v34Pump) k8Frame(o []byte, mark, space float32) {
	var h link.HdlcTx
	sent := false
	h.Next = func(buf []byte) int {
		if sent || len(o) > len(buf) {
			return -1
		}
		sent = true
		return copy(buf, o)
	}
	q := &p.tx
	q.reset()
	q.put(0xFFFFFFFF, 32)
	h.Start(64, 3*8, 2*8)
	for b := h.Bit(); b != link.HdlcBitEnd; b = h.Bit() {
		q.put(uint32(b), 1)
	}
	p.repeat = false
	p.fsk.Init(mark, space, v34ToneAmp, v8FskBaud, v34Srate)
	p.fsk.SetPhase(1)
	p.setTx(v34TxFsk)
}

// k8TxSample returns the next sample of our V.8bis tones.
func (p *v34Pump) k8TxSample() float32 {
	return p.k8A1*p.k8O1.Next() + p.k8A2*p.k8O2.Next()
}

// k8RxSample takes one line sample in V.8bis: the remote's messages on
// V.21, and its tones in blocks of 10 ms.
func (p *v34Pump) k8RxSample(x float32) {
	if bit := p.k8Rx.Run(x); bit >= 0 && p.k8Rx.Carrier {
		p.k8Hdlc.Bit(bit)
	}
	p.k8G[2].Run(x)
	if p.caller {
		p.k8G[3].Run(x)
	}
	p.k8G[1].Run(x)
	if !p.k8G[0].Run(x) {
		return
	}
	t := dsp.TonePower(300)
	g := &p.k8G
	if p.caller {
		// MRe or CRe: its two tones, then 650 Hz or 400 Hz; ended when
		// none
		on := (g[0].Power > t && g[1].Power > t) || g[2].Power > t || g[3].Power > t
		p.k8Dual = count(on, p.k8Dual)
		if p.k8Dual >= 3 && p.k8Crd == 0 {
			p.k8Crd = 1
		}
		if p.k8Crd == 1 && !on {
			p.k8Crd, p.k8CrdEnd = 2, p.total
		}
		return
	}
	dual := g[0].Power > t && g[1].Power > t
	p.k8Dual = count(dual, p.k8Dual)
	if p.k8Dual >= 15 {
		p.k8Crd = 1
	}
	if p.k8Crd == 1 && !dual {
		p.k8Crd, p.k8CrdEnd = 2, p.total
	}
}

// k8LogMsg logs the last message.
func (p *v34Pump) k8LogMsg() {
	var b strings.Builder
	for _, o := range p.k8Msg {
		fmt.Fprintf(&b, " %02x", o)
	}
	p.logf("V.8bis message:%s", b.String())
}

// k8NoPCM leaves the PCM modes out of V.8: K56flex goes on from phase 2
// of V.34.
func (p *v34Pump) k8NoPCM() {
	p.opts.v90, p.opts.v90a, p.opts.v91 = false, false, false
	p.v92, p.v92a = false, false
}

// k8Step runs one sample of V.8bis.
//
//   - c: the samples in the state.
func (p *v34Pump) k8Step(c int) Status {
	switch p.state {
	case k8CRe:
		// CRe or MRe (7.1/V.8bis): the two tones 400 ms, then one
		// 100 ms
		if c == p.ms(400) {
			p.k8O1.SetFreq(p.k8Seg2, v34Srate)
			p.k8A1, p.k8A2 = v34ToneAmp, 0
		}
		if c >= p.ms(500) {
			p.k8A1 = 0
			p.setState(k8CRd)
			p.setTx(v34TxSilence)
		}
	case k8CRd:
		// its CRd; our CL 120 ms after it
		switch {
		case p.k8Crd == 2 && p.total-p.k8CrdEnd >= p.ms(220):
			p.logf("V.8bis CRd; CL")
			p.k8Frame(k8CLMsg, v8CMLow, v8CMHigh)
			p.k8Ev = false
			p.setState(k8CL)
		case c >= p.ms(1500) && p.k8Crd == 0:
			p.logf("V.8bis: no CRd, V.8")
			p.setTx(v34TxSilence)
			p.setState(v8aSilence)
		}
	case k8CL:
		if p.tx.done() && p.fsk.Edge() {
			p.setTx(v34TxSilence)
		}
		switch {
		case p.k8Ev:
			p.k8Ev = false
			p.k8LogMsg()
			if p.k8Msg[0]&0x0f != k8MsgMS {
				break
			}
			b := k56flexBlock(p.k8Msg, k8MsgMS)
			p.k56On = b >= 0
			p.k56Ms7 = b >= 0 && p.k8Msg[b] == 7
			switch {
			case !p.k56On:
				p.logf("V.8bis MS: no K56flex")
			case p.k56Ms7:
				p.logf("V.8bis MS: K56flex (a 7-octet block: TRN2A + - - +)")
			default:
				p.logf("V.8bis MS: K56flex")
			}
			p.setTx(v34TxSilence)
			p.setState(k8AckGap)
		case c >= p.ms(2500):
			p.logf("V.8bis: no MS, V.8")
			p.setTx(v34TxSilence)
			p.setState(v8aSilence)
		}
	case k8AckGap:
		if c >= p.ms(180) {
			p.k8Frame([]byte{0x14}, v8CMLow, v8CMHigh)
			p.setState(k8Ack)
		}
	case k8Ack:
		if p.tx.done() && p.fsk.Edge() {
			p.setTx(v34TxSilence)
			if p.k56On {
				p.k8NoPCM()
			}
			p.setState(v8aSilence)
		}

	// the analogue modem, calling: the digital modem's CRe or MRe, our
	// CRd 150 ms after it, its CL, our MS, its ACK(1); then V.8 from
	// its ANSam
	case kc8MRe:
		switch {
		case p.k8Crd == 2 && p.total-p.k8CrdEnd >= p.ms(150):
			p.logf("V.8bis MRe; CRd")
			p.k8O1.SetFreq(1529, v34Srate)
			p.k8O2.SetFreq(2225, v34Srate)
			p.k8A1, p.k8A2 = v34ToneAmp/2, v34ToneAmp/2
			p.setTx(v34TxK8)
			p.setState(kc8CRd)
		case c >= p.ms(2000):
			p.logf("V.8bis: MRe does not end, V.8")
			p.setState(kc8Ans)
		}
	case kc8CRd:
		// CRd (8.2/V.8bis): 1529 + 2225 Hz 400 ms, 1900 Hz 100 ms
		if c == p.ms(400) {
			p.k8O1.SetFreq(1900, v34Srate)
			p.k8A1, p.k8A2 = v34ToneAmp, 0
		}
		if c >= p.ms(500) {
			p.k8A1 = 0
			p.setTx(v34TxSilence)
			p.k8Ev = false
			p.setState(kc8CL)
		}
	case kc8CL:
		switch {
		case p.k8Ev:
			p.k8Ev = false
			p.k8LogMsg()
			if p.k8Msg[0]&0x0f != k8MsgCL {
				break
			}
			b := k56flexBlock(p.k8Msg, k8MsgCL)
			if b < 0 || b+7 >= len(p.k8Msg) {
				p.logf("V.8bis CL: no K56flex, V.8")
				p.setState(kc8Ans)
				break
			}
			ms := k8MSFrom(p.k8Msg[b+7])
			p.logf("V.8bis CL: K56flex (version octet %02x); MS %02x", p.k8Msg[b+7], ms[k8MSVer])
			p.k8Frame(ms, v8JMLow, v8JMHigh)
			p.setState(kc8MS)
		case c >= p.ms(3000):
			p.logf("V.8bis: no CL, V.8")
			p.setState(kc8Ans)
		}
	case kc8MS:
		if p.tx.done() && p.fsk.Edge() {
			p.setTx(v34TxSilence)
			p.k8Ev = false
			p.setState(kc8Ack)
		}
	case kc8Ack:
		switch {
		case p.k8Ev:
			p.k8Ev = false
			if p.k8Msg[0]&0x0f != k8MsgACK1 {
				break
			}
			p.k56cOn = true
			// V.8 for V.34 alone: K56flex goes on from phase 2
			p.k8NoPCM()
			p.logf("V.8bis ACK(1): K56flex")
			p.setState(kc8Ans)
		case c >= p.ms(2000):
			p.logf("V.8bis: no ACK(1), V.8")
			p.setState(kc8Ans)
		}
	case kc8Ans:
		// its ANSam there 200 ms: V.8 as the call modem
		p.k8Ans = count(p.ansPeak > 300 && p.ansGone == 0, p.k8Ans)
		switch {
		case p.k8Ans >= p.ms(200):
			p.ansPeak = 0
			p.envSum, p.env15Re, p.env15Im = 0, 0, 0
			p.envCos, p.envSin = 0, 0
			p.envN = 0
			p.ansAt = p.total
			p.setState(v8cListen)
		case c >= p.ms(5000):
			p.logf("V.8bis: no ANSam after it")
			return Error
		}
	}
	return OK
}
