// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/sms"
)

// The fixed-line SMS pump (ETSI ES 201 912, protocol 1): short messages
// between a telephone and a service centre over an ordinary call.
//
// The line is the forward channel of V.23 in the two directions, half
// duplex: 1200 bit/s FSK, 1300 Hz mark, 2100 Hz space. A message is a
// pause (300 ms before the first, T10; 100 ms before each other, T11),
// 80 bits of mark, its octets (each a start bit, 8 bits from the lowest,
// a stop bit) and 10 bits of mark. Then the carrier stops. Its octets
// are its type, its length (176 at most), that many octets of payload
// and a checksum that makes the sum of all of them 0 (mod 256). The top
// bit of the type is the extension bit: 1, the payload is complete; a
// segment (0) is refused with cause 4. The types:
//
//	0x91 SMS_DATA   a TPDU (package sms): SMS-SUBMIT or SMS-DELIVER
//	0x92 SMS_ERROR  the last message was bad (1 checksum, 2 length,
//	                3 type, 4 extension): it goes again; after a
//	                second SMS_ERROR the call ends
//	0x93 SMS_EST    the first message of the answerer: send yours
//	0x94 SMS_REL    no more: hang up
//	0x95 SMS_ACK    the data is accepted (0, 0)
//	0x96 SMS_NACK   the data is refused (0, its cause, 0)
//
// The answerer sends SMS_EST first, then SMS_ACK for each SMS_DATA, with
// the report of the transfer layer. The lines of each message go to the
// DTE (+CMT: for a delivery, +SUBMIT: for a submission). SMS_REL ends
// the call.
//
// The caller sends, after SMS_EST, each line that the DTE types (the
// next after the SMS_ACK of the last), and SMS_REL when the DTE has no
// line for 3 s. A line is <number>,<text> (an SMS-SUBMIT to number),
// <<number>,<text> (an SMS-DELIVER from number, stamped now) or :<hex>
// (a TPDU as it is). Each line gets OK (SMS_ACK), +CMS ERROR: <cause>
// (the cause of SMS_NACK) or ERROR (no message, a message of more than
// 176 octets, no answer in 4 s, or two SMS_ERROR).
//
// Each side hangs up when nothing comes back to its message within T12,
// 4 s. Neither side listens while it sends. The characters of the DTE
// and the lines to it go on the asynchronous link of the core (8N1, no
// error correction). The call is up (CONNECT 1200) from the start of
// the answerer and from SMS_EST at the caller.

// The timing and the sizes of fixed-line SMS.
const (
	smsMark     = 1300 // the forward channel of V.23
	smsSpace    = 2100
	smsBaud     = 1200
	smsSyncBits = 80  // the mark before the octets of a message
	smsTailBits = 10  // and after them
	smsEstPause = 300 // ms, T10: n x 100 ms, n = 3
	smsPause    = 100 // ms, T11 at least
	smsDeafMs   = 20  // the receiver is deaf after our carrier stops
	// smsReplyMs: nothing heard after our message ends the call (T12;
	// the SMS_REL of the caller comes smsRelMs after the last message
	// of the answerer, before T12).
	smsReplyMs = 4000
	smsTries   = 2    // a message refused this many times ends the call
	smsRelMs   = 3000 // the caller: no line from the DTE, SMS_REL
	smsEndMs   = 100  // after SMS_REL, the time for its end to arrive
	smsGapBits = 30   // an octet late by 30 bits loses the message
	smsQueue   = 8    // the messages of the DTE that wait
	smsLine    = 512  // the longest line
	smsMsg     = 258  // the octets of a message at most
	smsPayload = 176  // the payload of a message at most (5.3.2.1)
	smsExt     = 0x80 // the extension bit of the type
)

// The message types (protocol 1).
const (
	smsData  = 0x91
	smsError = 0x92
	smsEst   = 0x93
	smsRel   = 0x94
	smsAck   = 0x95
	smsNack  = 0x96
)

// The causes of SMS_ERROR.
const (
	smsBadChecksum = 1
	smsBadLength   = 2
	smsBadType     = 3
	smsBadExt      = 4
)

// The states of the SMS pump.
const (
	smsListen = iota // for the message of the far end
	smsPauseS        // the pause before ours
	smsSend          // ours goes out
	smsEnd           // SMS_REL sent or heard: the call is over
)

// smsPump is the fixed-line SMS pump, the caller or the answerer.
type smsPump struct {
	Base

	// the line
	tx   FskBitTx
	dem  FskDemod
	uart Uart
	deaf int // samples that the receiver still ignores

	// ours: the last message (for SMS_ERROR or no reply), its bits
	omsg     []byte
	obits    []byte
	obi      int
	pause    int
	endAfter bool // SMS_REL: the call is over when it is out
	tries    int  // the times our last message went out

	// theirs
	imsg      []byte
	sinceByte int // samples since the last octet
	quiet     int // samples since we heard or sent something

	// the caller
	est       bool // SMS_EST heard
	waiting   bool // for the reply to SMS_DATA
	line      []byte
	queue     [][]byte
	mr        byte // the next TP-MR
	connected bool
}

// init registers SMS.
func init() { Register(newSMS, SMS) }

// newSMS makes the pump: the answerer starts with SMS_EST, the caller
// listens for it.
func newSMS(cfg *Config) (Pump, error) {
	p := &smsPump{
		omsg:  make([]byte, 0, smsMsg),
		obits: make([]byte, 0, smsSyncBits+smsMsg*10+smsTailBits),
		imsg:  make([]byte, 0, smsMsg),
	}
	p.setup(cfg, "sms")
	p.dem.Init(smsMark, smsSpace, smsBaud, p.rate)
	p.uart.Init(smsBaud, 8, p.rate)
	p.state = smsListen
	who := "caller"
	if !p.caller {
		who = "answerer"
		p.send(smsEst, nil, smsEstPause)
	}
	p.logf("create %s", who)
	return p, nil
}

// Process runs a block of samples.
func (p *smsPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the call is up: no time limit, and the carrier is
// not watched.
func (p *smsPump) inData() bool { return p.connected }

// dteLine takes the end of the DTE's line at the caller: its TPDU goes
// in the queue, or ERROR.
func (p *smsPump) dteLine() {
	s := string(p.line)
	p.line = p.line[:0]
	if s == "" {
		return
	}
	var pdu []byte
	ok := false
	if s[0] == ':' {
		pdu, ok = sms.FromHex(s[1:])
	} else if comma := strings.IndexByte(s, ','); comma >= 0 {
		dlv := s[0] == '<'
		from := 0
		if dlv {
			from = 1
		}
		number, text := s[from:comma], s[comma+1:]
		if dlv {
			pdu, ok = sms.Deliver(number, text, sms.Now())
		} else if pdu, ok = sms.Submit(number, text, p.mr); ok {
			p.mr++
		}
	}
	if !ok || len(pdu) > smsPayload || len(p.queue) >= smsQueue {
		p.toLink("ERROR\r\n")
		return
	}
	p.queue = append(p.queue, pdu)
}

// send makes a message our last and sends it after a pause.
//
//   - typ: the message type.
//   - payload: its payload.
//   - pauseMs: the pause before it.
func (p *smsPump) send(typ byte, payload []byte, pauseMs int) {
	p.omsg = append(append(p.omsg[:0], typ, byte(len(payload))), payload...)
	sum := byte(0)
	for _, b := range p.omsg {
		sum += b
	}
	p.omsg = append(p.omsg, -sum)
	p.tries = 0
	p.endAfter = typ == smsRel
	p.pause = p.ms(pauseMs)
	p.again()
}

// again sends our last message again (its pause first).
func (p *smsPump) again() {
	b := p.obits[:0]
	for range smsSyncBits {
		b = append(b, 1)
	}
	for _, o := range p.omsg {
		b = append(b, 0)
		for i := range 8 {
			b = append(b, o>>i&1)
		}
		b = append(b, 1)
	}
	for range smsTailBits {
		b = append(b, 1)
	}
	p.obits, p.obi = b, 0
	p.tries++
	p.tx.Init(smsMark, smsSpace, dsp.TxAmplitude, smsBaud, p.rate)
	p.tx.SetPhase(1)
	p.imsg = p.imsg[:0]
	p.setState(smsPauseS)
}

// fail sends SMS_ERROR with a cause.
func (p *smsPump) fail(cause byte) {
	p.logf("error %d", cause)
	p.send(smsError, []byte{cause}, smsPause)
}

// next sends the next message of the caller. When the DTE has none,
// sample sends SMS_REL after a while.
func (p *smsPump) next() {
	p.waiting = len(p.queue) > 0
	if p.waiting {
		p.send(smsData, p.queue[0], smsPause)
	}
}

// gotMessage answers a whole message in imsg. It returns Error to end
// the call.
func (p *smsPump) gotMessage() Status {
	m := p.imsg
	p.imsg = p.imsg[:0]
	sum := byte(0)
	for _, b := range m {
		sum += b
	}
	typ, n := m[0], int(m[1])
	switch {
	case sum != 0:
		p.fail(smsBadChecksum)
		return OK
	case n > smsPayload:
		p.fail(smsBadLength)
		return OK
	case typ&smsExt == 0 && typ|smsExt >= smsData && typ|smsExt <= smsNack:
		p.fail(smsBadExt)
		return OK
	}
	p.logf("message 0x%02x, %d octets", typ, n)
	switch typ {
	case smsRel:
		p.setState(smsEnd)
		return Error
	case smsError:
		// Refused twice: the call is over.
		if p.tries >= smsTries {
			p.logf("refused twice")
			if p.caller && p.waiting {
				p.toLink("ERROR\r\n")
			}
			p.setState(smsEnd)
			return Error
		}
		p.again()
		return OK
	}
	payload := m[2 : 2+n]
	if !p.caller {
		if typ != smsData {
			p.fail(smsBadType)
			return OK
		}
		p.toLink(sms.ToDTE(payload))
		// The report of the transfer layer: SMS-SUBMIT-REPORT for a
		// submission, SMS-DELIVER-REPORT for a delivery.
		p.send(smsAck, sms.Report(payload, sms.Now()), smsPause)
		return OK
	}
	switch typ {
	case smsEst:
		// Again, if it did not hear our first: ours again.
		if p.est && p.waiting {
			p.again()
			return OK
		}
		p.est = true
		p.next()
	case smsAck, smsNack:
		if !p.waiting {
			return OK
		}
		if typ == smsAck {
			p.toLink("OK\r\n")
		} else {
			cause := 255
			if n >= 2 {
				cause = int(m[3])
			}
			p.toLink("+CMS ERROR: " + strconv.Itoa(cause) + "\r\n")
		}
		p.queue = p.queue[1:]
		p.next()
	default:
		p.fail(smsBadType)
	}
	return OK
}

// rxSample takes one received sample: its octets go into imsg, and a
// whole message is answered. It returns Error to end the call.
func (p *smsPump) rxSample(x float32) Status {
	p.dem.Run(x)
	on := p.dem.Carrier && p.deaf <= 0
	if p.deaf > 0 {
		p.deaf--
	}
	if on {
		p.quiet = 0
	}
	c := p.uart.Run(p.dem.LastDec, on)
	p.sinceByte++
	in := len(p.imsg)
	if in > 0 && (!on || p.sinceByte > smsGapBits*p.rate/smsBaud) {
		p.logf("%d octets, then none", in)
		if in >= 2 && in < int(p.imsg[1])+3 {
			p.fail(smsBadLength)
		}
		p.imsg = p.imsg[:0]
		return OK
	}
	if c < 0 {
		return OK
	}
	p.sinceByte = 0
	p.imsg = append(p.imsg, byte(c))
	if len(p.imsg) >= 2 && len(p.imsg) == int(p.imsg[1])+3 {
		return p.gotMessage()
	}
	return OK
}

// txSample returns the next sample of our message (silence in its
// pause).
func (p *smsPump) txSample() float32 {
	if p.state == smsPauseS {
		if p.count < p.pause {
			return 0
		}
		p.setState(smsSend)
	}
	y := p.tx.Sample(func() int {
		if p.obi < len(p.obits) {
			p.obi++
			return int(p.obits[p.obi-1])
		}
		return -1
	})
	if !p.tx.Ended {
		return y
	}
	p.deaf, p.quiet = p.ms(smsDeafMs), 0
	p.imsg = p.imsg[:0]
	if p.endAfter {
		p.setState(smsEnd)
	} else {
		p.setState(smsListen)
	}
	return 0
}

// listen runs the state smsListen on one sample: the receiver, then
// the timers. It returns Error to end the call.
func (p *smsPump) listen(x float32) Status {
	p.quiet++
	if r := p.rxSample(x); r != OK || p.state != smsListen || len(p.imsg) > 0 {
		return r
	}
	switch {
	case p.caller && p.est && !p.waiting:
		// The caller: a line waits, or none for long: SMS_REL.
		if len(p.queue) > 0 {
			p.next()
		} else if p.quiet >= p.ms(smsRelMs) {
			p.send(smsRel, nil, smsPause)
		}
	case p.caller && !p.est:
	case p.quiet >= p.ms(smsReplyMs):
		p.logf("no reply")
		if p.caller {
			p.toLink("ERROR\r\n")
		}
		return Error
	}
	return OK
}

// sample takes one received sample and returns the sample to send.
func (p *smsPump) sample(x float32) (float32, Status) {
	p.carrierTick(true)
	// The caller's DTE types its messages; the answerer's is dropped.
	for c := p.dteChar(); c >= 0; c = p.dteChar() {
		switch {
		case !p.caller:
		case c == '\r' || c == '\n':
			p.dteLine()
		case len(p.line) < smsLine:
			p.line = append(p.line, byte(c))
		}
	}
	y, r := float32(0), OK
	switch p.state {
	case smsPauseS, smsSend:
		y = p.txSample()
	case smsEnd:
		if p.count >= p.ms(smsEndMs) {
			return 0, Error
		}
	case smsListen:
		r = p.listen(x)
	}
	if r == OK && !p.connected && (!p.caller || p.est) {
		p.connected = true
		return y, p.connectAt(smsBaud, smsBaud)
	}
	return y, r
}
