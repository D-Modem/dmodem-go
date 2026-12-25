// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/t38"
)

// Class 1 over T.38 is a port of the T.38 part of dsp/fax_class1.cpp.
// The DTE gives the same commands and gets the same results. The
// signals go as IFP packets in their time, which the samples of
// Process still tell (the audio is not used).
//
// The data of the fast modulations is T.4 data, or the HDLC frames of
// the DTE (ECM: the fax software frames the ECM blocks itself). These go
// as HDLC frames: the engine takes them out of the bits of the DTE, and
// puts them in the bits to the DTE. With local TCF (T.38 method 1,
// clause 8) no TCF goes over T.38: the +FTM of the DTE after its DCS
// goes in its time but is not sent, and the +FRM after a DCS gets 1.5 s
// of zeros that the engine makes.

// The kinds of transmission on T.38.
const (
	c1tNone = iota
	c1tV21
	c1tFast
)

// The steps of a transmission on T.38.
const (
	c1tTrain = iota // the indicator went, the training has its time
	c1tData         // the octets go at the bit rate
	c1tTail         // after the data, then no-signal
)

// The data of +FTM on T.38.
const (
	c1fUnknown = iota
	c1fT4
	c1fHDLC // the DTE sends HDLC flags first: ECM frames
)

const (
	c1t38V21Max   = 7   // V.21 octets in a packet (T.38 7.5)
	c1t38DataMax  = 300 // data octets in a packet
	c1t38HdlcTail = 100 // ms after HDLC data before no-signal
	c1t38T4Tail   = 60  // ms after T.4 data before no-signal
	c1EcmMax      = 262 // an ECM frame (4 + 256 octets) and its FCS
	c1EcmQueue    = 8
)

// c1NoCarrier is no carrier: no-signal, the tones, V.8 and V.34.
const c1NoCarrier Mod = -1

// ecmOut is an ECM frame of the DTE for T.38 (without its FCS, in the
// T.38 bit order).
type ecmOut struct {
	data []byte
	ok   bool // the FCS of the DTE was good
}

// c1T38 is the T.38 state of a class 1 engine.
type c1T38 struct {
	on       bool
	tx       func(p *t38.IFP)
	maxData  int
	localTCF bool
	lastInd  int // the last indicator sent, -1

	// the transmission
	kind   int
	step   int
	mod    Mod
	long   bool // the V.17 long training
	wait   int  // samples left in the step
	acc    int  // the bit time, in 1/rate
	due    int  // octets that the line had time for
	debt   int  // octets of time that are owed (an FCS)
	close  bool // +FTH: no more frames
	hbuf   []byte
	hpos   int // in hbuf; -1: no frame goes out
	final  bool
	fmode  int
	eq     []ecmOut // +FTM: the ECM frames from the bits of the DTE
	eqPos  int      // octets of eq[0] that went
	ecmRx  HdlcRx
	mute   bool // the TCF of the DTE with local TCF: not sent
	dcsOut bool // the last frame of the DTE was a DCS

	// the reception
	rxV21   bool // V.21 frames are taken
	sig     bool // a signal is on
	v21Sig  bool // V.21's, since its preamble
	rframe  []byte
	rover   bool
	rlost   bool // a packet of the frame was lost
	eframe  []byte
	eover   bool
	elost   bool
	hdlcOut bool // +FRM: the DTE has had flags
	ones    int  // +FRM: ones in a row to the DTE
	dcsIn   bool // the last frame to the DTE was a good DCS
	tcfWait int  // +FRM with local TCF: samples of the training left
	tcfBits int  // the zeros of the TCF left
	tcfAcc  int
}

// c1ModT38 returns the T.38 data type of a fast modulation and its
// training indicator (V.17: long or short); false for V.21 and the
// modulations that T.38 does not have.
func c1ModT38(m Mod, long bool) (t38.DataType, t38.Indicator, bool) {
	for _, r := range gwRates {
		if r.mod == m {
			ind := r.ind
			if r.v17 && long {
				ind++
			}
			return r.data, ind, true
		}
	}
	return 0, 0, false
}

// c1IndMod returns the carrier of a T.38 indicator: ModNone for V.33
// (class 1 has no code for it), c1NoCarrier for no-signal, the tones,
// V.8 and V.34.
func c1IndMod(ind t38.Indicator) Mod {
	switch ind {
	case t38.IndV21Preamble:
		return ModV21
	case t38.IndV33_12000, t38.IndV33_14400:
		return ModNone
	}
	if r, _ := gwRateOfInd(ind); r >= 0 {
		return gwRates[r].mod
	}
	return c1NoCarrier
}

// c1DataMod returns the carrier of a data packet, as c1IndMod, when
// it has data octets (not only the end of a frame or of the signal).
func c1DataMod(p *t38.IFP) Mod {
	any := false
	for _, f := range p.Fields {
		if (f.Type == t38.HdlcData || f.Type == t38.T4Data) && len(f.Data) > 0 {
			any = true
		}
	}
	switch t := t38.DataType(p.Type); {
	case !any:
		return c1NoCarrier
	case t == t38.DataV21:
		return ModV21
	case t == t38.DataV33_12000 || t == t38.DataV33_14400:
		return ModNone
	default:
		if r := gwRateOfData(t); r >= 0 {
			return gwRates[r].mod
		}
	}
	return c1NoCarrier
}

// c1TrainMs returns the ms of the training of m (V.21: the flags
// before the first frame).
func c1TrainMs(m Mod, long bool) int {
	switch {
	case m == ModV21:
		return 1000
	case m == ModV27_2400:
		return 943
	case m == ModV27_4800:
		return 708
	case m.isV29():
		return 234
	case long:
		return 1393
	}
	return 142
}

// t38Ind sends an indicator, unless it is the last one sent.
func (c *Class1) t38Ind(ind t38.Indicator) {
	t := &c.t38
	if t.mute || int(ind) == t.lastInd {
		return
	}
	t.lastInd = int(ind)
	if t.tx != nil {
		p := t38.Indication(ind)
		t.tx(&p)
	}
}

// t38Data sends a data packet of the modulation of the transmission.
//
//   - ftype: the field type of d.
//   - d: the data; no field when it is empty.
//   - end: a field without data after it; -1 for none.
func (c *Class1) t38Data(ftype t38.FieldType, d []byte, end t38.FieldType) {
	t := &c.t38
	if t.mute {
		return
	}
	p := t38.IFP{Data: true, Type: int(t38.DataV21)}
	if t.kind == c1tFast {
		typ, _, _ := c1ModT38(t.mod, false)
		p.Type = int(typ)
	}
	if len(d) > 0 {
		p.Fields = append(p.Fields, t38.Field{Type: ftype, Data: d})
	}
	if end >= 0 {
		p.Fields = append(p.Fields, t38.Field{Type: end})
	}
	t.lastInd = -1
	if t.tx != nil {
		t.tx(&p)
	}
}

// t38TxStart starts a transmission: its indicator now, its data once
// the training (V.21: the flags) had its time.
//
//   - kind: c1tV21 or c1tFast.
//   - m: the modulation.
//   - long: the V.17 long training.
func (c *Class1) t38TxStart(kind int, m Mod, long bool) {
	t := &c.t38
	// Local TCF: the +FTM after a DCS is the TCF of the DTE. It goes in
	// its time but not over T.38. The frames of the far end are taken
	// meanwhile, as its CFR can come before the end of the TCF.
	t.mute = kind == c1tFast && t.localTCF && t.dcsOut
	t.dcsOut = false
	t.rxV21 = t.mute
	t.kind, t.mod, t.long = kind, m, long
	ind := t38.IndV21Preamble
	if kind == c1tV21 {
		t.mod = ModV21
	} else if _, i, ok := c1ModT38(m, long); ok {
		ind = i
	}
	c.t38Ind(ind)
	t.step = c1tTrain
	t.wait = c.ms(c1TrainMs(t.mod, long))
	t.acc, t.due, t.debt = 0, 0, 0
	t.close = false
	t.hpos = -1
	t.fmode = c1fUnknown
	t.eq, t.eqPos = t.eq[:0], 0
	t.ecmRx.Reset()
}

// t38TxStop stops the transmission where it is: no-signal.
func (c *Class1) t38TxStop() {
	t := &c.t38
	if t.kind != c1tNone {
		c.t38Ind(t38.IndNoSignal)
	}
	t.kind = c1tNone
	t.mute = false
}

// t38Tail ends the data: ms of tail, then no-signal and OK.
func (c *Class1) t38Tail(ms int) {
	t := &c.t38
	t.step = c1tTail
	t.wait = c.ms(ms)
	t.due = 0
}

// t38TxSample runs a sample of the time of the transmission: the
// training, the bit time of the data (the octets that the line had time
// for), the tail.
func (c *Class1) t38TxSample() {
	t := &c.t38
	switch t.step {
	case c1tTrain:
		if t.wait--; t.wait <= 0 {
			t.step = c1tData
		}
	case c1tData:
		t.acc += t.mod.Bps()
		if t.acc >= 8*c.rate {
			t.acc -= 8 * c.rate
			if t.debt > 0 {
				t.debt--
			} else if t.due < 4*c1t38DataMax {
				t.due++
			}
		}
	case c1tTail:
		if t.wait--; t.wait <= 0 {
			c.t38Ind(t38.IndNoSignal)
			t.kind = c1tNone
			t.mute = false
			if c.state == c1FTH || c.state == c1FTM {
				c.setState(c1Idle)
				c.report(C1OK)
			}
		}
	}
}

// t38Flush sends the octets that are due, in packets.
func (c *Class1) t38Flush() {
	t := &c.t38
	switch {
	case t.kind == c1tNone || t.step != c1tData:
	case t.kind == c1tV21:
		c.t38FlushV21()
	default:
		c.t38FlushFast()
	}
}

// t38FlushV21 sends the frames of +FTH as they come, an octet each
// 8/300 s, the end of each with FCS-OK (and sig-end after the final
// one). A frame that is taken lets the DTE send the next (CONNECT), as
// on the audio.
func (c *Class1) t38FlushV21() {
	t := &c.t38
	for t.due > 0 {
		if t.hpos < 0 {
			switch {
			case c.hready:
				t.hbuf = append(t.hbuf[:0], c.hframe...)
				t38.Reverse(t.hbuf, t.hbuf)
				t.final = len(c.hframe) >= 2 && c.hframe[1]&hdlcFinal != 0
				t.dcsOut = len(c.hframe) >= 3 && c.hframe[2]&0xfe == fcfDCS
				c.hready = false
				c.hframe = c.hframe[:0]
				t.hpos = 0
				if !t.final {
					c.report(C1Connect)
				}
			case t.close:
				// An empty frame: the end.
				c.t38Data(0, nil, t38.HdlcSigEnd)
				c.t38Tail(c1t38HdlcTail)
				return
			default:
				// The next frame of the DTE is not there yet:
				// flags.
				t.due = 0
				return
			}
		}
		left := len(t.hbuf) - t.hpos
		n := min(t.due, c1t38V21Max)
		if n < left {
			c.t38Data(t38.HdlcData, t.hbuf[t.hpos:t.hpos+n], -1)
			t.hpos += n
			t.due -= n
			continue
		}
		end := t38.HdlcFcsOK
		if t.final {
			end = t38.HdlcFcsOKSigEnd
		}
		c.t38Data(t38.HdlcData, t.hbuf[t.hpos:], end)
		t.due -= left
		t.debt = 3 // its FCS and a flag
		t.hpos = -1
		if t.final {
			c.t38Tail(c1t38HdlcTail)
			return
		}
	}
}

// t38MaxData returns the most data octets in a packet.
func (c *Class1) t38MaxData() int { return min(c.t38.maxData, c1t38DataMax) }

// t38FlushFast sends the octets of +FTM at the rate of the modulation:
// T.4 data (in the T.38 bit order), or the HDLC frames that are taken
// out of them when they start with HDLC flags. The end after DLE ETX.
func (c *Class1) t38FlushFast() {
	t := &c.t38
	if t.fmode == c1fUnknown {
		switch {
		case len(c.buf) >= 2 && c.buf[0] == 0x7e && c.buf[1] == 0x7e:
			t.fmode = c1fHDLC
		case len(c.buf) >= 2 || c.eod:
			t.fmode = c1fT4
		default:
			return
		}
	}
	var d [c1t38DataMax]byte
	for t.due > 0 {
		n := copy(d[:min(c.t38MaxData(), t.due)], c.buf)
		c.buf = c.buf[n:]
		ended := c.eod && len(c.buf) == 0
		if n == 0 && !ended {
			// The DTE is behind: nothing goes for now.
			t.due = 0
			return
		}
		t.due -= n
		if t.fmode == c1fT4 {
			t38.Reverse(d[:n], d[:n])
			typ := t38.T4Data
			if ended {
				typ = t38.T4SigEnd
			}
			c.t38Data(typ, d[:n], -1)
		} else {
			for _, b := range d[:n] {
				for k := range 8 {
					t.ecmRx.Bit(int(b>>k) & 1)
				}
			}
			c.t38SendECM()
			if ended {
				c.t38Data(0, nil, t38.HdlcSigEnd)
			}
		}
		if ended {
			tail := c1t38HdlcTail
			if t.fmode == c1fT4 {
				tail = c1t38T4Tail
			}
			c.t38Tail(tail)
			return
		}
	}
}

// ecmFrame takes a frame out of the bits of the DTE (+FTM, ECM), at a
// flag: whole octets, with the address, the control field and the FCS
// at least.
func (c *Class1) ecmFrame(d []byte, whole bool) {
	t := &c.t38
	if !whole || len(d) < 4 || len(t.eq) >= c1EcmQueue-1 {
		return
	}
	f := ecmOut{data: make([]byte, len(d)-2), ok: link.FCS16(d) == link.FCS16Good}
	t38.Reverse(f.data, d[:len(d)-2])
	t.eq = append(t.eq, f)
}

// t38SendECM sends the frames that came out of the bits of the DTE,
// each in packets, its end FCS-OK (FCS-BAD when the FCS of the DTE was
// wrong).
func (c *Class1) t38SendECM() {
	t := &c.t38
	limit := c.t38MaxData()
	for len(t.eq) > 0 {
		f := &t.eq[0]
		if left := len(f.data) - t.eqPos; left > limit {
			c.t38Data(t38.HdlcData, f.data[t.eqPos:t.eqPos+limit], -1)
			t.eqPos += limit
			continue
		}
		end := t38.HdlcFcsBad
		if f.ok {
			end = t38.HdlcFcsOK
		}
		c.t38Data(t38.HdlcData, f.data[t.eqPos:], end)
		t.eqPos = 0
		t.eq = t.eq[:copy(t.eq, t.eq[1:])]
	}
}

// t38V21End ends the V.21 signal (sig-end, no-signal).
func (c *Class1) t38V21End() {
	t := &c.t38
	t.sig, t.v21Sig = false, false
	t.rframe, t.rover, t.rlost = t.rframe[:0], false, false
}

// t38FastEnd ends the signal of a fast modulation: the data of +FRM
// ends (closing flags after HDLC), NO CARRIER.
func (c *Class1) t38FastEnd() {
	t := &c.t38
	t.sig = false
	if c.state != c1FRM || !c.rxTrained || t.tcfBits > 0 {
		return
	}
	if t.hdlcOut {
		c.outFlag()
		c.outFlag()
	}
	c.outEnd()
	c.setState(c1Idle)
	c.report(C1NoCarrier)
	c.rxTrained = false
}

// outBit gives a bit to the DTE, the first of an octet lowest.
func (c *Class1) outBit(bit int) {
	c.rbyte |= (bit & 1) << c.rbitn
	if c.rbitn++; c.rbitn == 8 {
		c.outByte(byte(c.rbyte))
		c.rbyte, c.rbitn = 0, 0
	}
}

// outFlag gives a flag to the DTE (+FRM, ECM), without stuffed zeros.
func (c *Class1) outFlag() {
	for k := range 8 {
		c.outBit(0x7e >> k & 1)
	}
	c.t38.ones = 0
}

// outHdlcFrame gives an ECM frame to the DTE as HDLC (+FRM): flags
// first, then the frame (its octets back in the bit order of the line)
// with its FCS and the stuffed zeros, then a flag. A bad frame has its
// FCS spoilt.
//
//   - d: the frame, in the T.38 bit order.
//   - ok: the frame is good.
func (c *Class1) outHdlcFrame(d []byte, ok bool) {
	t := &c.t38
	if !t.hdlcOut {
		for range 4 {
			c.outFlag()
		}
		t.hdlcOut = true
	}
	fr := make([]byte, len(d), len(d)+2)
	t38.Reverse(fr, d)
	crc := link.FCS16(fr) ^ 0xffff
	if !ok {
		crc ^= 0x5a5a
	}
	fr = append(fr, byte(crc), byte(crc>>8))
	for _, b := range fr {
		for k := range 8 {
			bit := int(b>>k) & 1
			c.outBit(bit)
			if bit == 0 {
				t.ones = 0
			} else if t.ones++; t.ones == 5 {
				c.outBit(0)
				t.ones = 0
			}
		}
	}
	c.outFlag()
}

// t38Trained starts the data of +FRM on T.38 (its first data came):
// CONNECT.
func (c *Class1) t38Trained() {
	t := &c.t38
	c.rxTrained = true
	t.rxV21 = false
	c.rbyte, c.rbitn = 0, 0
	t.hdlcOut, t.ones = false, 0
	// (elost stays: a lost packet since the training can have held
	// this data)
	t.eframe, t.eover = t.eframe[:0], false
	c.report(C1Connect)
}

// t38RxFast takes the data of a fast modulation: to the DTE while +FRM
// waits for it or takes it (its first data gives CONNECT), T.4 octets
// as they are, HDLC frames as bits.
func (c *Class1) t38RxFast(p *t38.IFP) {
	t := &c.t38
	for _, f := range p.Fields {
		take := c.state == c1FRM && t.tcfBits == 0
		if take && !c.rxTrained && f.Type != t38.HdlcSigEnd && f.Type != t38.T4SigEnd {
			c.t38Trained()
		}
		switch f.Type {
		case t38.T4Data, t38.T4SigEnd:
			if take && c.rxTrained {
				for _, b := range f.Data {
					var o [1]byte
					t38.Reverse(o[:], []byte{b})
					c.outByte(o[0])
				}
			}
			if f.Type == t38.T4SigEnd {
				c.t38FastEnd()
			}
		case t38.HdlcData:
			if len(t.eframe)+len(f.Data) <= c1EcmMax-2 {
				t.eframe = append(t.eframe, f.Data...)
			} else {
				t.eover = true
			}
		case t38.HdlcFcsOK, t38.HdlcFcsBad, t38.HdlcFcsOKSigEnd, t38.HdlcFcsBadSigEnd:
			if take && c.rxTrained && len(t.eframe) >= 2 && !t.eover {
				c.outHdlcFrame(t.eframe, !t.elost && (f.Type == t38.HdlcFcsOK || f.Type == t38.HdlcFcsOKSigEnd))
			}
			t.eframe, t.eover, t.elost = t.eframe[:0], false, false
			if f.Type == t38.HdlcFcsOKSigEnd || f.Type == t38.HdlcFcsBadSigEnd {
				c.t38FastEnd()
			}
		case t38.HdlcSigEnd:
			t.eframe, t.eover, t.elost = t.eframe[:0], false, false
			c.t38FastEnd()
		}
	}
}

// t38TCFSample runs a sample of the TCF that the engine makes (+FRM
// after a DCS, local TCF): the time of the training, CONNECT, its zeros
// to the DTE at the rate of the modulation for 1.5 s, then the end of
// the carrier (NO CARRIER).
func (c *Class1) t38TCFSample() {
	t := &c.t38
	if t.tcfWait > 0 {
		if t.tcfWait--; t.tcfWait > 0 {
			return
		}
		c.rxTrained = true
		t.rxV21 = false
		c.rbyte, c.rbitn = 0, 0
		c.report(C1Connect)
		return
	}
	for t.tcfAcc += c.rxMod.Bps(); t.tcfAcc >= c.rate && t.tcfBits > 0; t.tcfAcc -= c.rate {
		c.outBit(0)
		t.tcfBits--
	}
	if t.tcfBits > 0 {
		return
	}
	c.outEnd()
	c.setState(c1Idle)
	c.report(C1NoCarrier)
	c.rxTrained = false
}

// t38Signal handles a carrier that came, from its indicator or its
// data: for +FRH before its CONNECT a different signal unless V.21,
// for +FRM before its CONNECT unless its modulation.
//
//   - m: the carrier; ModNone for one that class 1 has no code for,
//     c1NoCarrier for none.
func (c *Class1) t38Signal(m Mod) {
	switch {
	case m == c1NoCarrier:
	case c.state == c1FRH && !c.frhConnected && m != ModV21:
		c.otherSignal()
	case c.state == c1FRM && !c.rxTrained && m != c.rxMod:
		if m == ModV21 {
			c.frmV21()
		} else {
			c.otherSignal()
		}
	}
}

// T38Rx takes an IFP packet that came: the signals on and off, the
// V.21 frames into the queue (while +FRH takes them), the data of the
// fast modulations to +FRM. It does nothing on the audio.
//
//   - p: the packet.
func (c *Class1) T38Rx(p *t38.IFP) {
	t := &c.t38
	if !t.on {
		return
	}
	if !p.Data {
		switch ind := t38.Indicator(p.Type); {
		case ind == t38.IndNoSignal:
			c.t38V21End()
			c.t38FastEnd()
		case ind == t38.IndV21Preamble:
			t.sig, t.v21Sig = true, true
			t.rframe, t.rover, t.rlost = t.rframe[:0], false, false
		default:
			t.sig = true
			// A fast training: a loss before it is not in its frames.
			if m := c1IndMod(ind); m == ModNone || (m != c1NoCarrier && m != ModV21) {
				t.elost = false
			}
		}
		c.t38Signal(c1IndMod(t38.Indicator(p.Type)))
		return
	}
	t.sig = true
	c.t38Signal(c1DataMod(p))
	if p.Type != int(t38.DataV21) {
		c.t38RxFast(p)
		return
	}
	t.v21Sig = true
	for _, f := range p.Fields {
		switch f.Type {
		case t38.HdlcData:
			if len(t.rframe)+len(f.Data) <= c1HdlcMax-2 {
				t.rframe = t38Append(t.rframe, f.Data, c1HdlcMax-2)
			} else {
				t.rover = true
			}
		case t38.HdlcFcsOK, t38.HdlcFcsBad, t38.HdlcFcsOKSigEnd, t38.HdlcFcsBadSigEnd:
			if t.rxV21 && len(t.rframe) >= 2 && !t.rover {
				// With its FCS, as the DTE has frames.
				good := !t.rlost && (f.Type == t38.HdlcFcsOK || f.Type == t38.HdlcFcsOKSigEnd)
				crc := link.FCS16(t.rframe) ^ 0xffff
				if !good {
					crc ^= 0x5a5a
				}
				c.queueFrame(append(t.rframe, byte(crc), byte(crc>>8)), good)
			}
			t.rframe, t.rover, t.rlost = t.rframe[:0], false, false
			if f.Type == t38.HdlcFcsOKSigEnd || f.Type == t38.HdlcFcsBadSigEnd {
				c.t38V21End()
			}
		case t38.HdlcSigEnd:
			c.t38V21End()
		}
	}
}

// T38Lost tells that an IFP packet did not come: the frames that it was
// in go to the DTE with a bad FCS (the engine makes the FCS of a frame
// that came over T.38, so a gap in it would have a good one).
func (c *Class1) T38Lost() {
	if c.t38.on {
		c.t38.rlost, c.t38.elost = true, true
	}
}

// T38Start puts the line on T.38, also in the middle of a call: the
// transmission that goes on starts again on it (the frame or data that
// did not go yet), and the receiver takes the packets.
//
//   - tx: takes each IFP packet when it is due.
//   - maxData: the most data octets in a packet (0: 300).
//   - localTCF: T.38 method 1, no TCF over T.38.
func (c *Class1) T38Start(tx func(p *t38.IFP), maxData int, localTCF bool) {
	t := &c.t38
	t.tx = tx
	t.maxData = c1t38DataMax
	if maxData > 0 {
		t.maxData = maxData
	}
	t.localTCF = localTCF
	if t.on {
		return
	}
	wasTx := c.txOn
	c.txOn = false
	c.rxOn, c.vrxOn = false, false
	if c.state == c1FRM && c.rxTrained {
		// The data that came is cut off.
		c.outEnd()
		c.setState(c1Idle)
		c.report(C1NoCarrier)
	}
	t.on = true
	t.ecmRx.Init(c1EcmMax, c.ecmFrame)
	t.lastInd = -1
	t.kind = c1tNone
	t.sig, t.v21Sig = false, false
	t.rframe, t.rover = t.rframe[:0], false
	c.rxTrained = false
	c.cng = -1
	switch c.state {
	case c1CED:
		if c.count >= c.ms(ansSilenceMs) {
			c.t38Ind(t38.IndCED)
		} else {
			c.t38Ind(t38.IndNoSignal)
		}
	case c1FTH:
		c.t38TxStart(c1tV21, ModV21, false)
	case c1FTM:
		if wasTx {
			c.t38TxStart(c1tFast, c.txMod, !c.txShort)
		}
	case c1FRH:
		t.rxV21 = true
	case c1FRM:
		t.rxV21 = true
		c.t38Ind(t38.IndNoSignal)
	default:
		c.t38Ind(t38.IndNoSignal)
	}
}

// T38Stop puts the line back on the audio: a transmission ends (OK), a
// receiver starts again on the audio.
func (c *Class1) T38Stop() {
	t := &c.t38
	if !t.on {
		return
	}
	t.on = false
	t.kind = c1tNone
	t.rxV21, t.mute = false, false
	t.tcfBits = 0
	switch c.state {
	case c1FTH, c1FTM:
		c.setState(c1Idle)
		c.report(C1OK)
	case c1FRH:
		c.startRx(ModV21, false, c.hrx.Bit)
		c.hrx.Reset()
	case c1FRM:
		c.frmListen(c.rxMod, false)
	}
}

// T38 tells that the line is T.38.
func (c *Class1) T38() bool { return c.t38.on }
