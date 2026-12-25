// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
)

// Contact ID (SIA DC-05): the DTMF format in which alarm panels report
// events to the receiver of a central station. A port of
// dsp/dp_contactid.cpp.
//
// The answerer is the receiver. It sends its handshake (1400 Hz for 100
// ms, 100 ms of silence, 2300 Hz for 100 ms). Then the panel sends its
// messages, each 16 DTMF digits: the account (4), the message type (18
// or 98), the qualifier (1, 3 or 6), the event code (3), the group or
// partition (2), the zone or user (3) and the checksum (1). The value
// of a digit is its key's, but 0 is 10, * 11 (B), # 12 (C), A 13 (D),
// B 14 (E) and C 15 (F). A message is good when the values add up to a
// multiple of 15. A good message gets the kissoff (1400 Hz for 900 ms),
// and goes to the DTE as a line of 16 digits (0-9, B-F). A bad message
// gets nothing, and the panel sends it again. With no message 3 s after
// a handshake, the receiver sends the handshake again (four in all).
//
// The caller is the panel. After the receiver's handshake, it sends
// the DTE's lines: each line is a message of 16 digits, or 15 and the
// checksum is added (0-9, B-F, and A for 0; spaces and dashes are
// ignored). Each message goes 250 ms after the handshake or the last
// kissoff, and again (four times in all) without a kissoff in 1.25 s
// after its end. The DTE gets "ACK" for each line, "NAK" after four
// times without a kissoff, and "ERROR" for a line that is no message.
//
// The modems send in turn (half duplex). The DTE's characters and the
// lines to it are 8N1 on the link, with no error correction.

// The receiver's tones and times (DC-05), and the panel's.
const (
	cidHsLo        = 1400 // Hz
	cidHsHi        = 2300
	cidHsMs        = 100 // each tone, and the silence between them
	cidKissMs      = 900
	cidHsWaitMs    = 3000 // no message after a handshake: again
	cidHsTimes     = 4
	cidGapMs       = 1000 // between the digits of a message at most
	cidKissDelayMs = 100  // after the end of the last digit
	cidDigitMs     = 55   // on, and off after it
	cidPauseMs     = 250  // after a handshake or a kissoff
	cidKissWaitMs  = 1250 // the end of a message to its kissoff
	cidKissMinMs   = 400  // the shortest kissoff that counts
	cidTries       = 4
	cidBlockMs     = 10 // the blocks of the panel's tone detector
	cidToneBlocks  = 5  // a handshake tone: 50 ms of it
	cidQueue       = 8  // the DTE's lines that wait
	cidDigits      = 16
	cidRate        = 40 // the rate of CONNECT: 10 digits a second
)

// The states of the Contact ID pump.
const (
	cidHandshake = iota // the receiver: its handshake goes out
	cidListen           // the receiver: it listens for the digits
	cidKissoff          // the receiver: its kissoff goes out
	cidWaitHs           // the panel: it waits for the handshake
	cidReady            // the panel: a pause, then a message
	cidSend             // the panel: a message goes out
	cidWaitKiss         // the panel: it waits for the kissoff
	cidKissEnd          // the panel: the kissoff heard, it waits for its end
)

// The DTMF keys of the values 1 to 15, and their digits (10 is 0, as
// Contact ID writes it).
const (
	cidKeys = "1234567890*#ABC"
	cidHex  = "1234567890BCDEF"
)

// cidValue returns the value of a digit (A and 0 both 10), 0 if it is
// none.
func cidValue(h byte) int {
	if h >= 'a' && h <= 'f' {
		h -= 'a' - 'A'
	}
	if h == 'A' {
		return 10
	}
	return strings.IndexByte(cidHex, h) + 1
}

// contactIDPump is the Contact ID pump, the receiver or the panel.
type contactIDPump struct {
	Base

	// the receiver
	dtmf       dsp.DtmfDetect
	rx         []byte // the digits of the message so far
	sinceDigit int    // samples since the end (or the start) of the last digit
	handshakes int
	messages   int

	// the panel
	gLo, gHi           dsp.Goertzel
	level              dsp.PowerMeter
	loBlocks, hiBlocks int
	loSeen             bool
	line               []byte // the DTE's line so far
	queue              [][cidDigits]byte
	tries              int
	gen                dsp.DtmfGen
	txDigit            int  // the digit that goes out
	txTone             bool // its tone (else the pause after it)

	// both: the tone that goes out
	tone      dsp.Osc
	connected bool
	bits      [11]byte
}

// init registers Contact ID.
func init() { Register(newContactID, ContactID) }

// newContactID makes the pump: the receiver sends its handshake at
// once, the panel listens for it.
func newContactID(cfg *Config) (Pump, error) {
	p := &contactIDPump{}
	p.setup(cfg, "contactid")
	p.dtmf.Init(p.rate, 128)
	blk := p.ms(cidBlockMs)
	p.gLo.Init(cidHsLo, blk, p.rate)
	p.gHi.Init(cidHsHi, blk, p.rate)
	p.level.Init(cidBlockMs/1000.0, p.rate)
	p.tone.SetFreq(cidHsLo, p.rate)
	p.state = cidHandshake
	who := "receiver"
	if p.caller {
		p.state, who = cidWaitHs, "panel"
	}
	p.logf("create %s", who)
	return p, nil
}

// Process runs a block of samples.
func (p *contactIDPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the call is up: no time limit, and the carrier is
// not watched.
func (p *contactIDPump) inData() bool { return p.connected }

// toLink gives the DTE a line, one character at a time in 8N1.
func (p *contactIDPump) toLink(s string) {
	for i := range len(s) {
		b := &p.bits
		b[0], b[1], b[10] = 1, 0, 1
		for k := range 8 {
			b[2+k] = s[i] >> k & 1
		}
		p.putBits(b[:])
	}
}

// dteChar returns the DTE's next character from the 8N1 bits of the
// link (its idle ones one at a time), -1 for none.
func (p *contactIDPump) dteChar() int {
	b := p.bits[:1]
	p.getBits(b)
	if b[0]&1 != 0 {
		return -1
	}
	bits := p.bits[:9]
	p.getBits(bits)
	c := 0
	for k := range 8 {
		c |= int(bits[k]&1) << k
	}
	return c
}

// dteLine takes the end of the DTE's line at the panel: its message
// goes in the queue (the checksum added to 15 digits), or ERROR.
func (p *contactIDPump) dteLine() {
	var msg [cidDigits]byte
	n, sum := 0, 0
	for _, c := range p.line {
		if c == ' ' || c == '-' {
			continue
		}
		v := cidValue(c)
		if v == 0 || n >= cidDigits {
			n = -1
			break
		}
		msg[n] = cidHex[v-1]
		n++
		sum += v
	}
	p.line = p.line[:0]
	switch {
	case n == cidDigits-1:
		msg[n] = cidHex[15-sum%15-1]
	case n != cidDigits:
		if n != 0 {
			p.toLink("ERROR\r\n")
		}
		return
	}
	if len(p.queue) >= cidQueue {
		p.toLink("ERROR\r\n")
		return
	}
	p.queue = append(p.queue, msg)
}

// rxDigit takes a key that the receiver heard.
func (p *contactIDPump) rxDigit(key byte) {
	i := strings.IndexByte(cidKeys, key)
	if i < 0 || key == 0 {
		p.logf("key %c is no digit", key)
		p.rx = p.rx[:0]
		return
	}
	if p.rx = append(p.rx, cidHex[i]); len(p.rx) < cidDigits {
		return
	}
	msg := string(p.rx)
	p.rx = p.rx[:0]
	sum := 0
	for i := range len(msg) {
		sum += cidValue(msg[i])
	}
	if sum%15 != 0 {
		p.logf("%s: bad checksum", msg)
		return
	}
	p.logf("message %s", msg)
	p.messages++
	p.toLink(msg + "\r\n")
	p.tone.SetFreq(cidHsLo, p.rate)
	// The kissoff after the end of the digit and a pause.
	p.setState(cidKissoff)
	p.count = -p.ms(cidKissDelayMs)
}

// listenAgain sets the receiver to listen for a message.
func (p *contactIDPump) listenAgain() {
	p.dtmf.Init(p.rate, 128)
	p.rx = p.rx[:0]
	p.sinceDigit = 0
	p.setState(cidListen)
}

// rxSample is the receiver's sample: its tones out, the digits in.
func (p *contactIDPump) rxSample(x float32) float32 {
	hs := p.ms(cidHsMs)
	switch p.state {
	case cidHandshake:
		var y float32
		switch {
		case p.count < hs:
			y = p.tone.Next()
		case p.count < 2*hs:
			if p.count == hs {
				p.tone.SetFreq(cidHsHi, p.rate)
			}
		case p.count < 3*hs:
			y = p.tone.Next()
		default:
			p.handshakes++
			p.listenAgain()
		}
		return y * dsp.TxAmplitude
	case cidKissoff:
		// (A negative count: the pause before it, which still
		// listens for the end of the last digit.)
		if p.count >= 0 && p.count < p.ms(cidKissMs) {
			return p.tone.Next() * dsp.TxAmplitude
		}
		if p.count >= p.ms(cidKissMs) {
			p.listenAgain()
		}
		return 0
	}
	// cidListen
	switch p.dtmf.Sample(x) {
	case dsp.DtmfOn:
		p.rxDigit(p.dtmf.Key)
		p.sinceDigit = 0
	case dsp.DtmfOff:
		p.sinceDigit = 0
	default:
		p.sinceDigit++
	}
	if p.state != cidListen {
		return 0
	}
	if len(p.rx) > 0 && p.dtmf.Key == 0 && p.sinceDigit >= p.ms(cidGapMs) {
		p.logf("%d digits, then none", len(p.rx))
		p.rx = p.rx[:0]
	}
	if p.messages == 0 && len(p.rx) == 0 && p.dtmf.Key == 0 &&
		p.count >= p.ms(cidHsWaitMs) && p.handshakes < cidHsTimes {
		p.tone.SetFreq(cidHsLo, p.rate)
		p.setState(cidHandshake)
	}
	return 0
}

// listenTones counts the receiver's tones at the panel, in blocks of 10
// ms: a tone has half the power of the block or more, and is over -50
// dBFS.
func (p *contactIDPump) listenTones(x float32) {
	e := p.level.Run(x)
	lo, hi := p.gLo.Run(x), p.gHi.Run(x)
	if !lo || !hi {
		return
	}
	const floor = 100 * 100
	count := func(n *int, g *dsp.Goertzel) {
		if g.Power > floor && g.Power > 0.5*e {
			*n++
		} else {
			*n = 0
		}
	}
	count(&p.loBlocks, &p.gLo)
	count(&p.hiBlocks, &p.gHi)
}

// nextKey starts the tone of digit i of the first message.
func (p *contactIDPump) nextKey(i int) {
	p.gen.Set(cidKeys[cidValue(p.queue[0][i])-1], p.rate, false)
}

// popMessage takes the first message off the queue.
func (p *contactIDPump) popMessage() {
	p.queue = p.queue[1:]
	p.tries = 0
}

// txSample is the panel's sample: the receiver's tones in, the
// messages out.
func (p *contactIDPump) txSample(x float32) float32 {
	for c := p.dteChar(); c >= 0; c = p.dteChar() {
		switch {
		case c == '\r' || c == '\n':
			p.dteLine()
		case len(p.line) < 40:
			p.line = append(p.line, byte(c))
		}
	}
	switch p.state {
	case cidWaitHs:
		p.listenTones(x)
		if p.loBlocks >= cidToneBlocks {
			p.loSeen = true
		}
		if p.loSeen && p.hiBlocks >= cidToneBlocks {
			p.logf("handshake")
			p.setState(cidReady)
		}
	case cidReady:
		// (A handshake again, its 2300 Hz still on: from its end.)
		p.listenTones(x)
		if p.hiBlocks > 0 || p.loBlocks > 0 {
			p.count = 0
		}
		if p.count < p.ms(cidPauseMs) || len(p.queue) == 0 {
			return 0
		}
		p.tries++
		p.txDigit, p.txTone = 0, true
		p.nextKey(0)
		p.setState(cidSend)
		return p.gen.Next()
	case cidSend:
		if p.count >= p.ms(cidDigitMs) {
			p.count = 0
			switch {
			case p.txTone:
				p.txTone = false
			case p.txDigit+1 >= cidDigits:
				p.loBlocks, p.hiBlocks = 0, 0
				p.setState(cidWaitKiss)
				return 0
			default:
				p.txDigit++
				p.txTone = true
				p.nextKey(p.txDigit)
			}
		}
		if p.txTone {
			return p.gen.Next()
		}
	case cidWaitKiss:
		p.listenTones(x)
		switch {
		case p.loBlocks*cidBlockMs >= cidKissMinMs:
			p.logf("kissoff")
			p.toLink("ACK\r\n")
			p.popMessage()
			p.setState(cidKissEnd)
		case p.loBlocks == 0 && p.count >= p.ms(cidKissWaitMs+cidKissMinMs):
			p.logf("no kissoff (%d)", p.tries)
			if p.tries >= cidTries {
				p.toLink("NAK\r\n")
				p.popMessage()
			}
			p.setState(cidReady)
		}
	case cidKissEnd:
		p.listenTones(x)
		if p.loBlocks == 0 && p.count >= p.ms(2*cidBlockMs) {
			p.setState(cidReady)
		} else if p.loBlocks > 0 {
			p.count = 0
		}
	}
	return 0
}

// sample takes one received sample and returns the sample to send. The
// call is up from the handshake (the receiver's sent, the panel's
// heard).
func (p *contactIDPump) sample(x float32) (float32, Status) {
	p.carrierTick(true)
	if p.caller {
		y := p.txSample(x)
		if !p.connected && p.state != cidWaitHs {
			p.connected = true
			return y, p.connectAt(cidRate, cidRate)
		}
		return y, OK
	}
	// The receiver drops what its DTE types.
	for p.dteChar() >= 0 {
	}
	y := p.rxSample(x)
	if !p.connected {
		p.connected = true
		return y, p.connectAt(cidRate, cidRate)
	}
	return y, OK
}
