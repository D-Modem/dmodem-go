// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package cid is the caller ID receiver of the modem, a port of
// CallerId in dsp/dsp_glue.cpp of the C++ modem.
//
// The receiver listens for three kinds of caller ID at the same time:
//
//   - Bell 202 FSK (1200 and 2200 Hz, GR-30) and V.23 FSK (1300 and
//     2100 Hz, EN 300 659-2), 1200 bit/s, after the channel seizure and
//     the marks. It takes the messages SDMF 0x04 (call setup), SDMF
//     0x06 (message waiting), MDMF 0x80 (call setup), 0x82 (message
//     waiting), 0x86 (advice of charge) and 0x89 (SMS). A message with a
//     bad checksum is dropped.
//   - DTMF (EN 300 659-1 Annex B): A or D and the number, or B or D and
//     a reason of two digits (00 not available, 01 or 10 private), then
//     C or # (or 0.5 s with no digit). The receiver makes an MDMF
//     message of it, as for FSK.
//
// Report gives the message to the DTE: the fields DATE, TIME, NMBR,
// NAME, MWI and MSGS with format 1, else all of the message in hex
// (MESG). In voice mode the report is a packet between <DLE>X and
// <DLE>. (V.253 7.1.2), else it comes after an empty line.
package cid

import (
	"fmt"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// MaxMsg is the longest message, with its type, length and checksum.
const MaxMsg = 258

// The message types.
const (
	TypeSDMF    = 0x04 // SDMF call setup: MMDDHHMM and the number
	TypeSDMFMWI = 0x06 // SDMF message waiting: 0x42 on, 0x6F off
	TypeMDMF    = 0x80 // MDMF call setup
	TypeMWI     = 0x82 // MDMF message waiting
	TypeAOC     = 0x86 // advice of charge
	TypeSMS     = 0x89 // SMS
)

// The MDMF parameters.
const (
	ParamDate       = 0x01 // MMDDHHMM
	ParamNumber     = 0x02 // the number
	ParamNoNumber   = 0x04 // the reason there is no number: 'O' or 'P'
	ParamName       = 0x07 // the name
	ParamNoName     = 0x08 // the reason there is no name
	ParamMsgWaiting = 0x0B // the visual indicator of a message waiting
)

// The DLE octets of the voice mode's packet.
const dle = 0x10

// takes tells whether the receiver takes a message of type t.
func takes(t byte) bool {
	switch t {
	case TypeSDMF, TypeSDMFMWI, TypeMDMF, TypeMWI, TypeAOC, TypeSMS:
		return true
	}
	return false
}

// fskChannel is one FSK channel: its demodulator, its asynchronous
// receiver and its message.
type fskChannel struct {
	fsk   pump.FskDemod
	in    bool // in a character
	nbits int
	shift int
	marks int
	msg   []byte
}

// init sets up the channel.
//
//   - mark, space: the tones in Hz.
//   - rate: the sample rate.
func (c *fskChannel) init(mark, space float32, rate int) {
	c.fsk.Init(mark, space, 1200, rate)
	c.msg = make([]byte, 0, MaxMsg)
}

// octet takes one octet of a message. It returns 1 when msg is a whole
// message with a good checksum, -1 for a bad checksum or an overflow
// (the message is dropped and the channel waits for the next), else 0.
func (c *fskChannel) octet(b byte) int {
	if len(c.msg) == 0 && !takes(b) {
		return 0
	}
	c.msg = append(c.msg, b)
	if len(c.msg) < 2 || len(c.msg) < int(c.msg[1])+3 {
		if len(c.msg) >= MaxMsg {
			c.msg = c.msg[:0]
			return -1
		}
		return 0
	}
	if sum(c.msg) != 0 {
		c.msg = c.msg[:0]
		return -1
	}
	return 1
}

// sample runs one sample through the demodulator and an asynchronous
// 8N1 receiver. Before the first octet, a start bit counts only after
// 10 marks. An octet with a framing error is dropped. It returns as
// octet does.
func (c *fskChannel) sample(x float32) int {
	bit := c.fsk.Run(x)
	if bit < 0 || !c.fsk.Carrier {
		return 0
	}
	switch {
	case !c.in:
		// A start bit after the marks.
		if bit != 0 {
			c.marks++
			return 0
		}
		if c.marks < 10 && len(c.msg) == 0 {
			return 0
		}
		c.in, c.nbits, c.shift = true, 0, 0
		return 0
	case c.nbits < 8:
		c.shift |= bit << c.nbits
		c.nbits++
		return 0
	}
	// The stop bit.
	c.in, c.marks = false, 0
	if bit == 0 {
		return 0
	}
	return c.octet(byte(c.shift))
}

// Receiver is a caller ID receiver on the samples of the line.
type Receiver struct {
	format int
	packet bool
	bell   fskChannel
	v23    fskChannel
	dtmf   dsp.DtmfDetect
	// The DTMF segment so far (its start code first; empty before
	// one), the samples since the last digit went (-1 while one is on),
	// and the samples of the pause that ends the digits.
	dtmfGot   []byte
	dtmfQuiet int
	dtmfPause int
	// The number and the reason of the segments before it (0: none).
	dtmfNumber []byte
	dtmfReason byte
	msg        []byte
}

// NewReceiver returns a receiver.
//
//   - rate: the sample rate.
//   - format: +VCID: 1 reports the fields, other values the message in
//     hex.
//   - packet: the report is a packet of the voice mode.
func NewReceiver(rate, format int, packet bool) *Receiver {
	r := &Receiver{format: format, packet: packet, dtmfPause: rate / 2}
	r.bell.init(1200, 2200, rate)
	r.v23.init(1300, 2100, rate)
	r.dtmf.Init(rate, 205)
	return r
}

// Message returns the last message that the receiver reported, from
// its type octet to its checksum, or nil.
func (r *Receiver) Message() []byte { return r.msg }

// Process runs the samples through the receivers. It returns the report
// for the DTE and true when a message came. A bad message of one FSK
// channel is dropped: the other channel can have the good one.
func (r *Receiver) Process(in []int16) (string, bool) {
	for _, s := range in {
		x := float32(s)
		var got *fskChannel
		for _, c := range []*fskChannel{&r.bell, &r.v23} {
			if c.sample(x) > 0 {
				got = c
			}
		}
		if got != nil {
			r.msg = append([]byte(nil), got.msg...)
			got.msg = got.msg[:0]
			return Report(r.format, r.packet, r.msg), true
		}
		switch r.dtmf.Sample(x) {
		case dsp.DtmfOn:
			if r.dtmfDigit(r.dtmf.Key) {
				return Report(r.format, r.packet, r.msg), true
			}
			r.dtmfQuiet = -1
		case dsp.DtmfOff:
			r.dtmfQuiet = 0
		default:
			if len(r.dtmfGot) > 0 && r.dtmfQuiet >= 0 {
				r.dtmfQuiet++
				if r.dtmfQuiet >= r.dtmfPause && r.dtmfDone() {
					return Report(r.format, r.packet, r.msg), true
				}
			}
		}
	}
	return "", false
}

// dtmfDigit takes a DTMF digit. A, B or D starts a segment (the one
// before it is kept). C or # ends the information. It returns true
// when a message is ready in r.msg.
func (r *Receiver) dtmfDigit(d byte) bool {
	switch {
	case d == 'A' || d == 'B' || d == 'D':
		r.dtmfSegment()
		r.dtmfGot = append(r.dtmfGot[:0], d)
	case len(r.dtmfGot) == 0:
	case d == 'C' || d == '#':
		return r.dtmfDone()
	case d >= '0' && d <= '9' && len(r.dtmfGot) < 40:
		r.dtmfGot = append(r.dtmfGot, d)
	}
	return false
}

// dtmfSegment keeps the segment so far (Annex B of EN 300 659-1), then
// clears it. A, or D with more than two digits, is the number, unless
// there is one (a second number redirects). B, or D with two digits or
// fewer, is the reason that the number is absent: 'P' (private) for 01
// or 10, else 'O' (not available).
func (r *Receiver) dtmfSegment() {
	if len(r.dtmfGot) < 2 {
		r.dtmfGot = r.dtmfGot[:0]
		return
	}
	code, what := r.dtmfGot[0], r.dtmfGot[1:]
	r.dtmfGot = r.dtmfGot[:0]
	if code == 'A' || (code == 'D' && len(what) > 2) {
		if len(r.dtmfNumber) == 0 {
			r.dtmfNumber = append(r.dtmfNumber, what...)
		}
		return
	}
	if r.dtmfReason == 0 {
		r.dtmfReason = 'O'
		if s := string(what); len(s) >= 2 && (s[:2] == "01" || s[:2] == "10") {
			r.dtmfReason = 'P'
		}
	}
}

// dtmfDone makes the DTMF segments so far an MDMF message in r.msg:
// the number, else the reason that it is absent. It returns false when
// there was neither.
func (r *Receiver) dtmfDone() bool {
	r.dtmfSegment()
	if len(r.dtmfNumber) == 0 && r.dtmfReason == 0 {
		return false
	}
	var p []Param
	if len(r.dtmfNumber) > 0 {
		p = append(p, Param{ParamNumber, string(r.dtmfNumber)})
	} else {
		p = append(p, Param{ParamNoNumber, string(r.dtmfReason)})
	}
	r.msg = Build(TypeMDMF, p...)
	r.dtmfNumber, r.dtmfReason = r.dtmfNumber[:0], 0
	return true
}

// Param is a parameter of an MDMF message.
type Param struct {
	Type  byte
	Value string
}

// Build returns a message of type typ with the parameters p and its
// checksum. The caller keeps the message under MaxMsg.
func Build(typ byte, p ...Param) []byte {
	m := []byte{typ, 0}
	for _, q := range p {
		m = append(m, q.Type, byte(len(q.Value)))
		m = append(m, q.Value...)
	}
	m[1] = byte(len(m) - 2)
	return append(m, -sum(m))
}

// FromLine returns the MDMF message of a caller that the line (SIP)
// gives: the date and time when it has 8 characters, the number and
// the name. A nil field is withheld ('P'), an empty one is not known
// ('O'). Each field is cut to 64 octets.
func FromLine(date string, number, name *string) []byte {
	var p []Param
	if len(date) == 8 {
		p = append(p, Param{ParamDate, date})
	}
	field := func(typ, absent byte, v *string) {
		switch {
		case v == nil:
			p = append(p, Param{absent, "P"})
		case *v == "":
			p = append(p, Param{absent, "O"})
		default:
			p = append(p, Param{typ, (*v)[:min(len(*v), 64)]})
		}
	}
	field(ParamNumber, ParamNoNumber, number)
	field(ParamName, ParamNoName, name)
	return Build(TypeMDMF, p...)
}

// Valid tells whether msg is a whole message of a type that the
// receiver takes. It does not check the checksum.
func Valid(msg []byte) bool {
	return len(msg) >= 3 && len(msg) <= MaxMsg && int(msg[1])+3 == len(msg) && takes(msg[0])
}

// Report returns the text of the message msg for the DTE: after an
// empty line, or as a packet of the voice mode.
//
//   - format: 1 reports the fields, other values the message in hex.
//   - packet: the report is a packet of the voice mode.
//   - msg: a whole message (see Valid).
func Report(format int, packet bool, msg []byte) string {
	var b strings.Builder
	if packet {
		b.WriteString("\x10X")
	} else {
		b.WriteString("\r\n")
	}
	Fields(&b, format, msg)
	if packet {
		b.WriteString("\x10.")
	}
	return b.String()
}

// Fields writes the lines of the message msg to b: all of it in hex
// (MESG) when format is not 1, else DATE, TIME, NMBR and NAME of an
// SDMF message or of the MDMF parameters, and MWI and MSGS of a
// message waiting indicator. Advice of charge and SMS have no fields
// of their own: they are in hex.
func Fields(b *strings.Builder, format int, msg []byte) {
	typ, p := msg[0], msg[2:min(len(msg), int(msg[1])+2)]
	if format != 1 || typ == TypeAOC || typ == TypeSMS {
		b.WriteString("MESG = ")
		for _, c := range msg {
			fmt.Fprintf(b, "%02X", c)
		}
		b.WriteString("\r\n")
		return
	}
	switch typ {
	case TypeSDMFMWI:
		// 0x42 three times on, 0x6F three times off.
		if len(p) >= 1 && (p[0] == 0x42 || p[0] == 0x6F) {
			on := byte(0)
			if p[0] == 0x42 {
				on = 0xFF
			}
			mwi(b, on)
		}
		return
	case TypeSDMF:
		if len(p) >= 8 {
			field(b, "DATE", p[:4])
			field(b, "TIME", p[4:8])
			field(b, "NMBR", p[8:])
		}
		return
	}
	for len(p) >= 2 {
		t, l := p[0], int(p[1])
		if l+2 > len(p) {
			break
		}
		v := p[2 : 2+l]
		// The reason that a field is absent: 'O' (out of area) or 'P'
		// (private).
		reason := func() []byte {
			if l >= 1 {
				return v[:1]
			}
			return []byte("O")
		}
		switch t {
		case ParamDate:
			if l >= 8 {
				field(b, "DATE", v[:4])
				field(b, "TIME", v[4:8])
			}
		case ParamNumber:
			field(b, "NMBR", v)
		case ParamNoNumber:
			field(b, "NMBR", reason())
		case ParamName:
			field(b, "NAME", v)
		case ParamNoName:
			field(b, "NAME", reason())
		case ParamMsgWaiting:
			if l >= 1 {
				mwi(b, v[0])
			}
		}
		p = p[l+2:]
	}
}

// field writes "tag = value\r\n" with the octets of v, an unprintable
// one as '?', cut to fit 128 octets.
func field(b *strings.Builder, tag string, v []byte) {
	room := 128 - 3 - len(tag) - 3
	b.WriteString(tag)
	b.WriteString(" = ")
	for _, c := range v[:min(len(v), room)] {
		if c < 0x20 || c >= 0x7f {
			c = '?'
		}
		b.WriteByte(c)
	}
	b.WriteString("\r\n")
}

// mwi writes the message waiting indicator v (EN 300 659-3: 0 off,
// 0xFF on, 1 to 254 on with that number of messages): "MWI = ON" or
// "MWI = OFF", and "MSGS = n" with a number.
func mwi(b *strings.Builder, v byte) {
	if v == 0 {
		field(b, "MWI", []byte("OFF"))
		return
	}
	field(b, "MWI", []byte("ON"))
	if v != 0xFF {
		field(b, "MSGS", fmt.Appendf(nil, "%d", v))
	}
}

// sum returns the sum of the octets of m, modulo 256.
func sum(m []byte) byte {
	var s byte
	for _, c := range m {
		s += c
	}
	return s
}
