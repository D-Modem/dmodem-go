// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
	"github.com/D-Modem/dmodem-go/t38"
)

// V.34 half-duplex fax over T.38 (T.38 clause 10). The machine runs as
// on the audio (t30hdx.go), but its modem is this one: V.8's CM and JM,
// the control channel and the primary channel go as IFP packets. It is
// a port of T38V34 of dsp/t38.cpp.

const (
	tvFrameMax  = 300  // an HDLC frame, octets
	tvCCBps     = 1200 // the control channel
	tvCMWaitMs  = 6000 // answering: the time for the CM
	tvJMWaitMs  = 5000 // calling: the time for the JM, then for the control channel
	tvMaxBps    = 33600
	tvRateParts = 3 // the digits of the V34rate field (units of 100 bit/s)
)

// The states of the modem.
const (
	tvWaitAnsam = iota // calling: before the ANSam
	tvWaitCM           // answering: the ANSam went
	tvWaitJM           // calling: the CM went
	tvWaitCC           // calling: V.34 was chosen
	tvCC               // the control channel
	tvPriTx            // we send the primary channel
	tvPriRx            // the remote sends it
	tvFailed
)

// hdxModem is the half-duplex modem of a machine: the V.34 pump on the
// audio (pump.V34Hdx), or t38V34 over T.38.
type hdxModem interface {
	// Process runs the modem on the samples (on T.38 only their time).
	Process(in, out []int16) pump.Status
	// Primary starts our primary channel.
	Primary()
	// Source tells that we send the primary channel.
	Source() bool
	// Rate returns the rate of the primary channel in bit/s.
	Rate() int
}

// t38V34 is the V.34 half-duplex modem over T.38: the bits of the host
// to HDLC frames to IFP packets, and back.
type t38V34 struct {
	host    pump.HdxHost
	tx      func(p *t38.IFP)
	maxData int
	srate   int
	maxBps  int
	rate    int
	sending bool // the call function: the caller sends (else it polls)
	source  bool // we send the primary channel
	state   int
	count   int // samples in the state
	acc     int // the time of the bits: bits x sample rate
	// the frames of the host on the control channel (0) and on the
	// primary channel (1)
	hrx [2]HdlcRx
	// the frame that comes on each channel, in the T.30 bit order; lost:
	// a packet of it was lost
	in     [2][]byte
	inLost [2]bool
}

// newT38V34 makes the modem.
//
//   - caller: we call.
//   - sending: the caller sends (V.8's call function), else it polls.
//   - srate: the sample rate of the time (0: 8000).
//   - host: takes the bits and the events.
//   - tx: sends the IFP packets.
//   - maxData: the most data octets in a packet (0: tvFrameMax).
func newT38V34(caller, sending bool, srate int, host pump.HdxHost, tx func(p *t38.IFP), maxData int) *t38V34 {
	v := &t38V34{host: host, tx: tx, maxData: tvFrameMax, srate: srate, maxBps: tvMaxBps, sending: sending}
	if maxData > 0 && maxData < tvFrameMax {
		v.maxData = maxData
	}
	if v.srate <= 0 {
		v.srate = 8000
	}
	v.rate = v.maxBps
	// (the caller sends, unless it polls)
	v.source = caller == sending
	v.to(tvWaitCM)
	if caller {
		v.to(tvWaitAnsam)
	}
	for ch := range v.hrx {
		v.hrx[ch].Init(tvFrameMax+2, func(d []byte, whole bool) { v.frameOut(ch == 1, d, whole) })
	}
	return v
}

// to goes to the state s, with its time from 0.
func (v *t38V34) to(s int) { v.state, v.count = s, 0 }

// ms returns a time in samples.
func (v *t38V34) ms(t int) int { return t * v.srate / 1000 }

// ind sends an indicator.
func (v *t38V34) ind(i t38.Indicator) {
	p := t38.Indication(i)
	v.tx(&p)
}

// data sends a data packet.
//
//   - typ: the data type.
//   - ftype: the field type of d.
//   - d: the data; no field when it is empty.
//   - end: a field without data after it; -1 for none.
func (v *t38V34) data(typ t38.DataType, ftype t38.FieldType, d []byte, end t38.FieldType) {
	p := t38.IFP{Data: true, Type: int(typ)}
	if len(d) > 0 {
		p.Fields = append(p.Fields, t38.Field{Type: ftype, Data: d})
	}
	if end >= 0 {
		p.Fields = append(p.Fields, t38.Field{Type: end})
	}
	v.tx(&p)
}

// frameOut sends a frame of the host on its channel: its octets in
// packets of maxData at most, then FCS-OK (on the control channel after
// the final frame of a message: FCS-OK-sig-end).
//
//   - primary: the frame is of the primary channel.
//   - d: the frame with its FCS, in the T.30 bit order.
//   - whole: d is a whole number of octets that fit.
func (v *t38V34) frameOut(primary bool, d []byte, whole bool) {
	if !whole || len(d) < 5 || link.FCS16(d) != link.FCS16Good {
		return
	}
	typ, end := t38.DataV34CC1200, t38.HdlcFcsOK
	if primary {
		typ = t38.DataV34PriCh
	} else if d[1]&hdlcFinal != 0 {
		end = t38.HdlcFcsOKSigEnd
	}
	line := make([]byte, len(d)-2)
	t38.Reverse(line, d[:len(line)])
	for len(line) > v.maxData {
		v.data(typ, t38.HdlcData, line[:v.maxData], -1)
		line = line[v.maxData:]
	}
	v.data(typ, t38.HdlcData, line, end)
}

// putOctet gives an octet to the host on the channel, least significant
// bit first, with a zero after five ones.
//
//   - primary: the channel.
//   - c: the octet.
//   - ones: the ones in a row so far.
func (v *t38V34) putOctet(primary bool, c byte, ones *int) {
	for k := range 8 {
		b := int(c >> k & 1)
		v.host.PutBit(primary, b)
		if b == 0 {
			*ones = 0
		} else if *ones++; *ones == 5 {
			v.host.PutBit(primary, 0)
			*ones = 0
		}
	}
}

// putFlag gives a flag to the host on the channel.
func (v *t38V34) putFlag(primary bool) {
	for k := range 8 {
		v.host.PutBit(primary, 0x7e>>k&1)
	}
}

// frameIn gives the frame that came on the channel to the host as the
// line would have it: two flags, its octets and FCS with the stuffed
// zeros, a flag. A frame with a lost packet is dropped.
//
//   - ch: the channel (0 control, 1 primary).
func (v *t38V34) frameIn(ch int) {
	d, lost := v.in[ch], v.inLost[ch]
	v.in[ch], v.inLost[ch] = v.in[ch][:0], false
	if len(d) == 0 || lost {
		return
	}
	primary := ch == 1
	fcs := link.FCS16(d) ^ 0xffff
	v.putFlag(primary)
	v.putFlag(primary)
	ones := 0
	for _, c := range d {
		v.putOctet(primary, c, &ones)
	}
	v.putOctet(primary, byte(fcs), &ones)
	v.putOctet(primary, byte(fcs>>8), &ones)
	v.putFlag(primary)
}

// hdlcIn takes the fields of an HDLC data packet of the channel.
//
//   - ch: the channel (0 control, 1 primary).
//   - p: the packet.
func (v *t38V34) hdlcIn(ch int, p *t38.IFP) {
	for _, f := range p.Fields {
		switch f.Type {
		case t38.HdlcData:
			if len(v.in[ch])+len(f.Data) > tvFrameMax {
				v.inLost[ch] = true
				break
			}
			v.in[ch] = t38Append(v.in[ch], f.Data, tvFrameMax)
		case t38.HdlcFcsOK, t38.HdlcFcsOKSigEnd:
			v.frameIn(ch)
		case t38.HdlcFcsBad, t38.HdlcFcsBadSigEnd:
			v.in[ch], v.inLost[ch] = v.in[ch][:0], false
		}
	}
}

// ccUp goes to the control channel and tells the host.
func (v *t38V34) ccUp() {
	v.to(tvCC)
	v.acc = 0
	v.in[0], v.inLost[0] = v.in[0][:0], false
	v.host.Event(pump.HdxCCUp)
}

// Process lets the time of the samples go by: the bits of the host at
// the rate of the channel, and the timeouts. It writes silence to out.
// It returns pump.Error once the modem failed.
//
//   - in: the samples from the line (only their number counts).
//   - out: the samples to the line.
func (v *t38V34) Process(in, out []int16) pump.Status {
	clear(out)
	for range max(len(in), len(out)) {
		if v.state == tvFailed {
			break
		}
		v.count++
		switch v.state {
		case tvWaitCM:
			if v.count > v.ms(tvCMWaitMs) {
				v.to(tvFailed)
			}
		case tvWaitJM, tvWaitCC:
			if v.count > v.ms(tvJMWaitMs) {
				v.to(tvFailed)
			}
		case tvCC:
			for v.acc += tvCCBps; v.acc >= v.srate && v.state == tvCC; v.acc -= v.srate {
				v.hrx[0].Bit(max(v.host.GetBit(false), 0))
			}
		case tvPriTx:
			for v.acc += v.rate; v.acc >= v.srate && v.state == tvPriTx; v.acc -= v.srate {
				b := v.host.GetBit(true)
				if b < 0 {
					// The end: a flag for the last frame, then the
					// control channel.
					for k := range 8 {
						v.hrx[1].Bit(0x7e >> k & 1)
					}
					v.ind(t38.IndV34Cntl1200)
					v.ccUp()
					break
				}
				v.hrx[1].Bit(b)
			}
		}
	}
	if v.state == tvFailed {
		return pump.Error
	}
	return pump.OK
}

// Primary starts our primary channel: its indicator, then the bits of
// the host at its rate.
func (v *t38V34) Primary() {
	if v.state != tvCC {
		return
	}
	v.ind(t38.IndV34Pri)
	v.to(tvPriTx)
	v.acc = 0
	v.hrx[1].Reset()
}

// Source tells that we send the primary channel.
func (v *t38V34) Source() bool { return v.source }

// Rate returns the rate of the primary channel in bit/s.
func (v *t38V34) Rate() int { return v.rate }

// field returns the first field of p of the type with data, nil if
// none.
func field(p *t38.IFP, ftype t38.FieldType) *t38.Field {
	for k := range p.Fields {
		if f := &p.Fields[k]; f.Type == ftype && len(f.Data) > 0 {
			return f
		}
	}
	return nil
}

// rx takes a packet that came. It returns true when the packet was the
// modem's (V.8 and V.34), else the machine takes it.
//
//   - p: the packet.
func (v *t38V34) rx(p *t38.IFP) bool {
	if !p.Data {
		return v.rxInd(t38.Indicator(p.Type))
	}
	switch t38.DataType(p.Type) {
	case t38.DataV8:
		v.rxV8(p)
	case t38.DataV34PriRate:
		if f := field(p, t38.V34Rate); f != nil && len(f.Data) == tvRateParts {
			r := 0
			for _, c := range f.Data {
				r = r*10 + int(c-'0')
			}
			if r *= 100; r >= 2400 && r <= tvMaxBps {
				v.rate = min(r, v.maxBps)
			}
		}
	case t38.DataV34CC1200:
		if v.state == tvCC {
			v.hdlcIn(0, p)
		}
	case t38.DataV34PriCh:
		if v.state == tvPriRx {
			v.hdlcIn(1, p)
		}
	case t38.DataV21:
		// calling: the remote has no V.8
		if v.state == tvWaitAnsam || v.state == tvWaitJM {
			v.to(tvFailed)
		}
		return false
	default:
		return false
	}
	return true
}

// rxInd takes an indicator that came. It returns true when it was the
// modem's.
//
//   - ind: the indicator.
func (v *t38V34) rxInd(ind t38.Indicator) bool {
	switch ind {
	case t38.IndV8Ansam:
		if v.state == tvWaitAnsam {
			// the call function as T.38 has it: '3' the caller
			// sends, '4' it polls
			prof := byte('4')
			if v.sending {
				prof = '3'
			}
			v.data(t38.DataV8, t38.CMMessage, []byte{prof}, -1)
			v.to(tvWaitJM)
		}
	case t38.IndV8Signal:
	case t38.IndV34Cntl1200, t38.IndV34CCRetrain:
		switch v.state {
		case tvWaitCC:
			v.ind(t38.IndV34Cntl1200)
			v.ccUp()
		case tvPriRx:
			v.in[1], v.inLost[1] = v.in[1][:0], false
			v.host.Event(pump.HdxPrimaryDown)
			v.ccUp()
		}
	case t38.IndV34Pri:
		if v.state == tvCC {
			v.to(tvPriRx)
			v.in[1], v.inLost[1] = v.in[1][:0], false
			v.host.Event(pump.HdxPrimaryUp)
		}
	case t38.IndCED, t38.IndV21Preamble:
		// calling: the remote has no V.8
		if v.state == tvWaitAnsam || v.state == tvWaitJM {
			v.to(tvFailed)
		}
		return false
	default:
		return false
	}
	return true
}

// rxV8 takes V.8's CM (answering: JM and the rate, then the control
// channel) or JM (calling).
//
//   - p: the packet.
func (v *t38V34) rxV8(p *t38.IFP) {
	switch f := field(p, t38.CMMessage); {
	case v.state == tvWaitCM && f != nil:
		prof := f.Data[0]
		if prof < '3' || prof > '6' {
			v.data(t38.DataV8, t38.JMMessage, []byte("N1"), -1)
			v.to(tvFailed)
			return
		}
		// (profiles 3 and 5: the caller sends)
		v.source = (prof-'0')&1 == 0
		v.data(t38.DataV8, t38.JMMessage, []byte("A0"), -1)
		r := v.rate / 100
		v.data(t38.DataV34PriRate, t38.V34Rate, []byte{byte('0' + r/100%10), byte('0' + r/10%10), byte('0' + r%10)}, -1)
		v.ind(t38.IndV34Cntl1200)
		v.ccUp()
	case v.state == tvWaitJM:
		if j := field(p, t38.JMMessage); j != nil {
			if j.Data[0] == 'A' {
				v.to(tvWaitCC)
			} else {
				v.to(tvFailed)
			}
		}
	}
}

// lost tells that a packet was lost: the frames that come now are
// dropped.
func (v *t38V34) lost() { v.inLost = [2]bool{true, true} }
