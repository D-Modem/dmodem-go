// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The text telephone pumps (V.18), a port of dsp/dp_text.cpp: the
// 5-bit (Baudot) mode of the TTYs (and telex and RTTY with other tones
// and rates, Annex A), DTMF (Annex B), EDT (Annex C), Bell 103 (Annex
// D), the Minitel and Prestel of V.23 (Annex E), the V.21 text
// telephones of the Nordic countries and the UK (Annex F), the own mode
// of V.18 between two V.18 modems (Annex G), and the automoding of V.18
// (V18), which finds the mode that the remote uses.
//
// The carrierless modes (5-bit, DTMF, EDT) are half duplex: a signal
// only while characters go out (for the 5-bit mode and EDT 150 ms of
// mark before them, 300 ms after), and the receiver is deaf meanwhile.
// The carrier modes (Bell 103, V.23, V.21 and that of V.18) are duplex
// FSK on a continuous carrier. The pump frames the characters itself (5
// bits and 1.5 stop bits; 7 bits, even parity and 2 stop bits; 7 bits,
// even parity and a stop bit; 8 bits and a stop bit, the mode of V.18;
// or a DTMF digit or up to four) and gives them to the asynchronous link
// of the core as 8N1 characters. A call in a text mode is up whether or
// not a side sends: no carrier is no reason to hang up (clause 4/V.18).

// TextSettings are the settings of the text telephone pumps
// (+MV18S, +MV18AM, +MBAUDOT).
type TextSettings struct {
	// Baud100 is the rate of the 5-bit mode in 1/100 bit/s (4545:
	// 45.45).
	Baud100 int
	// Mark and Space are its tones in Hz (1400, 1800).
	Mark, Space int
	// ITA2 selects the figures of ITA2 (telex), else those of the US
	// TTY.
	ITA2 bool
	// Probe makes the automoding answerer probe a silent remote.
	Probe bool
	// AnswerMsg makes the answerer send Msg once connected.
	AnswerMsg bool
	// Msg is the answer message (+MV18AM), 63 characters at most.
	Msg string
}

// DefaultTextSettings are the settings of a modem that has set none:
// the US TTY at 45.45 bit/s, 1400 and 1800 Hz, with probes.
var DefaultTextSettings = TextSettings{Baud100: 4545, Mark: 1400, Space: 1800, Probe: true}

// The states of the text pump.
const (
	txtListen = iota // automoding: the remote's signal (the caller sends CI and XCI meanwhile)
	txtProbe         // automoding, answering: a probe goes out, listening
	txtAns           // answering: CI or XCI heard, our answer tone, listening for TXP (Tt)
	txtTxpGap        // answering: TXP heard, 75 ms of silence
	txtTxpOut        // answering: our three TXPs, then V.18
	txtAnsGap        // calling: an answer tone heard, its end or 0.5 s of silence
	txtTxp           // calling: our TXPs while the answer tone lasts, listening for the answerer's
	txtData
)

// The text modes.
const (
	tmBaudot = iota // the carrierless modes
	tmEDT
	tmDTMF
	tmV21 // the carrier modes
	tmB103
	tmV23
	tmV18
)

// tmNames are the names of the text modes for the log.
var tmNames = [...]string{"5-bit", "EDT", "DTMF", "V.21", "Bell 103", "V.23", "V.18"}

// The probes of the automoding answerer, in their sequence.
const (
	prBaudot = iota // the answer message in 5-bit
	prEDT           // in EDT
	prDTMF          // in DTMF
	prV21           // our V.21 mark
	prB103          // our Bell 103 mark
	prV23           // our V.23 mark
	prCount
)

// The signals of the caller (5.1.1/V.18).
const (
	csSilence = iota
	csCI
	csXCI
)

// callCycle is the cycle of the caller's signals and their times in ms.
var callCycle = [...]struct{ sig, ms int }{
	{csSilence, 1000}, {csCI, 400}, {csSilence, 2000},
	{csCI, 400}, {csSilence, 2000}, {csCI, 400},
	{csSilence, 2000}, {csXCI, 3000},
}

// The times of the text pump (ms) and its rates.
const (
	// the automoding answerer: listening before the first probe (Ta,
	// 5.2.1/V.18), after a message probe (Tm, 5.2.12.1), and the
	// ANSam of a carrier probe, the silence after it and its carrier
	// (Tc, 5.2.12.2: the defaults)
	txtListenMs      = 3000
	txtProbeListenMs = 3000
	txtProbeAnsamMs  = 1000
	txtProbeGapMs    = 75
	txtProbeToneMs   = 6000
	txtProbeBaud     = 47.6 // the rate of the 5-bit probe (A.3/V.18)
	// the lead and hang of a carrier (A.1/V.18, TIA-825-A: 150 and 300
	// ms of mark); the lead of EDT (C.1/V.18: 300 ms)
	txtLeadMs    = 150
	txtEDTLeadMs = 300
	txtHangMs    = 300
	// the receiver is deaf after our carrier stops, and after a DTMF
	// character (B.1/V.18)
	txtDeafMs     = 100
	txtDTMFDeafMs = 300
	// a DTMF digit and the silence after it (B.3/V.18: 70 and 50 ms at
	// least)
	txtDTMFOnMs  = 75
	txtDTMFOffMs = 55
	txtTtMs      = 3000 // the answering V.18's answer tone, waiting for TXP (Tt, 5.2.2)
	// the calling V.18 after an answer tone: silence before TXP
	// (5.1.3), and the time it listens once the tone is gone
	txtTxpGapMs    = 500
	txtTxpListenMs = 5000
	txtAnsMs       = 400 // an answer tone heard this long
)

// The receivers of automoding on the channels of the carrier modes.
const (
	rxCh1   = iota // channel 1 of V.21
	rxCh2          // and 2
	rxV23F         // the 1200 bit/s channel of V.23
	rxV23B         // its 75 bit/s channel
	rxB103L        // the originating channel of Bell 103
	rxB103H        // its answering channel
	rxCount
)

// textChan is one channel receiver of automoding: its demodulator, its
// character receiver and the latest characters it had (kept for the
// link when the remote's mode is the channel's).
type textChan struct {
	dem  FskDemod
	uart bitUart
	pre  []byte
}

// put keeps c (a character, or -1 for none) among the latest.
func (c *textChan) put(v int) {
	if v < 0 {
		return
	}
	if len(c.pre) == 16 {
		copy(c.pre, c.pre[1:])
		c.pre = c.pre[:15]
	}
	c.pre = append(c.pre, byte(v))
}

// reset clears the character receiver and the latest characters.
func (c *textChan) reset() { c.uart, c.pre = bitUart{}, c.pre[:0] }

// run takes x while on (and the carrier is there).
func (c *textChan) run(x float32, on bool) {
	b := c.dem.Run(x)
	if !on || !c.dem.Carrier {
		c.reset()
	} else if b >= 0 {
		c.put(c.uart.put(b))
	}
}

// heldMax is the most characters held while the remote's mode is found.
const heldMax = 64

// textPump is the text telephone pump.
type textPump struct {
	Base
	set      TextSettings
	mode     int
	automode bool // V18
	// low: a carrier mode sends in the low channel (the originating
	// channel of V.21 and Bell 103, the 75 bit/s channel of V.23)
	low bool

	// the transmitter of the 5-bit mode and EDT: half bits at its rate
	mod            FskMod
	txPhase, txInc float32
	halves         []byte // the half bits to go, marks for 1
	hAt            int
	cur            int  // the half bit that goes out
	txOn           bool // the signal of a carrierless mode is out
	leadLeft       int  // half bits of mark before the frame
	hangLeft       int  // half bits of mark before the carrier stops
	deaf           int  // samples that the receiver still ignores
	codes          []byte
	cAt            int // the characters to send before the DTE's
	txShift        int // 5-bit: 0 letters, 1 figures, -1 not sent yet in this burst
	txCount        int // 5-bit: characters since the last shift code
	firstCode      bool
	rxShift        int
	baudProbe      float32 // the rate of the 5-bit probe (0: that of the mode)

	// the DTMF mode
	dgen   dsp.DtmfGen
	dSeq   string // the digits of the character that go out
	dLeft  int    // samples of its tone or gap still to go
	dTone  bool
	ddet   dsp.DtmfDetect
	dRx    []byte // the remote's digits of a character
	dSince int    // samples since its last digit

	// the carrier modes
	ctx    FskBitTx
	crx    FskDemod
	cuart  bitUart
	cFrame int // the bits of the frame that goes out
	cBits  int
	seven  bool // 7 bits even parity (8 bits: that of V.18)

	// the receiver of the carrierless modes
	dem  FskDemod
	uart Uart

	// the detectors of automoding
	dBaudot           FskDemod
	uBaudot, uEDT     Uart
	uBaudot2          Uart // the 5-bit receiver at the other rate of V.18
	rateAlt           int  // that rate, 0 for none
	held2             []byte
	rxShiftAuto2      int
	rf                rateFind
	ch                [rxCount]textChan
	rxShiftAuto       int
	ch1Run, ch1Min    int
	ch1Runs, ch1On    int
	ch1Prev           int
	ch2On             int
	ch1Other          int // V.21 characters in a row that are not CI or TXP
	ch1Last           int // the last one on channel 1 (CI: 0x00, then the call function)
	ch1Txp, ch2Txp    int // the characters of TXP heard in a row
	xciFF             int // the marker octets of XCI in a row
	xciSeen           int // samples since an XCI marker (0: none yet)
	dDtmf             dsp.DtmfDetect
	bell              Bell103Detect
	g                 [14]dsp.Goertzel
	ctBlocks, ctQuiet int  // a V.25 calling tone and the silence after it, in blocks
	probeNow          bool // the probes at once (after a calling tone)
	ansamLeft         int  // samples of the first probe's ANSam and the silence after it
	v23bBlocks        int
	v23fBlocks        int
	b2225Blocks       int
	ansBlocks         int
	b1270Blocks       int
	ansGone           int     // blocks without the answer tone
	blkEnergy         float32 // of the block of the tones so far
	probe             int
	tone              dsp.Osc // the tone of a mark probe, the answer tone
	ansamAM           dsp.Osc // the 15 Hz of ANSam
	ansamSign         float32

	// the caller's CI and XCI, the TXPs
	sig     FskBitTx
	sigBit  int // the next bit of the signal
	seg     int // in callCycle
	segLeft int
	sigOn   bool // our CI or TXP is out: channel 1 or 2 is deaf to it
	xciOn   bool // our XCI is out (1300 Hz)
	txpDone bool // calling: our TXPs are over
	txpSkip int  // the mode of V.18: samples in which the remote's TXPs can still come

	connected bool
	// reply: answering, automoding found a carrierless mode: our
	// answer goes in it once the remote is quiet (another automoding
	// modem, whose probe this was, finds us by it)
	reply    bool
	rxBusy   bool // the remote's carrier or tone: no burst of ours starts
	quiet    int  // samples without the remote's carrier
	listened int  // samples since a message probe went out
	foundAt  int  // samples of data before the held characters go to the link
	held     []byte
}

// The Goertzel filters of automoding, in textPump.g.
const (
	g390 = iota
	g300
	g500
	g1300
	g1100
	g1500
	g2100
	g2225
	g2050
	g1270
	g1070
	g1650
	g980
	g1180
)

// gFreqs are the tones of textPump.g.
var gFreqs = [14]float32{390, 300, 500, 1300, 1100, 1500, 2100, 2225, 2050, 1270, 1070, 1650, 980, 1180}

// init registers the text telephones.
func init() {
	Register(newText, V18, Baudot, EDT, DTMFText, V21Text, B103Text, V23Text)
}

// newText makes the pump. V18 listens first (the caller sends CI and
// XCI, the answerer probes); the others are up at once (V.21 and Bell
// 103 in the caller's channel when calling; the 75 bit/s channel of
// V.23 when calling, as a Minitel does).
func newText(cfg *Config) (Pump, error) {
	modes := map[ID]int{V18: tmBaudot, Baudot: tmBaudot, EDT: tmEDT, DTMFText: tmDTMF,
		V21Text: tmV21, B103Text: tmB103, V23Text: tmV23}
	p := &textPump{halves: make([]byte, 0, 48), codes: make([]byte, 0, 96)}
	p.setup(cfg, "text")
	p.set = DefaultTextSettings
	if cfg.Text != nil {
		p.set = *cfg.Text
	}
	if len(p.set.Msg) > 63 {
		p.set.Msg = p.set.Msg[:63]
	}
	if p.set.Baud100 < 1000 || p.set.Baud100 > 30000 {
		p.set.Baud100 = DefaultTextSettings.Baud100
	}
	s := &p.set
	if s.Mark < 300 || s.Mark > 3400 || s.Space < 300 || s.Space > 3400 || s.Mark == s.Space {
		s.Mark, s.Space = DefaultTextSettings.Mark, DefaultTextSettings.Space
	}
	p.automode = cfg.ID == V18
	p.setMode(modes[cfg.ID], p.caller)
	p.state = txtData
	if p.automode {
		p.state = txtListen
		p.initDetectors()
	} else if p.carrierMode() {
		p.rt.TextMode = p.reportID()
	}
	who := "answerer"
	if p.caller {
		who = "caller"
	}
	p.logf("create %s %s, %d.%02d bit/s, %d/%d Hz", cfg.ID, who, s.Baud100/100, s.Baud100%100, s.Mark, s.Space)
	return p, nil
}

// initDetectors sets up the detectors of automoding.
func (p *textPump) initDetectors() {
	s := &p.set
	b := float32(s.Baud100) / 100
	p.dBaudot.Init(float32(s.Mark), float32(s.Space), b, p.rate)
	p.uBaudot.Init(b, 5, p.rate)
	// The two rates of V.18: the one set, and the other.
	switch {
	case abs(s.Baud100-4545) <= 20:
		p.rateAlt = 5000
	case abs(s.Baud100-5000) <= 20:
		p.rateAlt = 4545
	}
	if p.rateAlt != 0 {
		p.uBaudot2.Init(float32(p.rateAlt)/100, 5, p.rate)
		p.rf.init(float64(b), float64(p.rateAlt)/100, p.rate)
	}
	p.uEDT.Init(110, 8, p.rate)
	chans := [rxCount][3]float32{
		{980, 1180, 300}, {1650, 1850, 300}, {1300, 2100, 1200},
		{390, 450, 75}, {1270, 1070, 300}, {2225, 2025, 300},
	}
	for i, c := range chans {
		p.ch[i].dem.Init(c[0], c[1], c[2], p.rate)
		p.ch[i].pre = make([]byte, 0, 16)
	}
	p.dDtmf.Init(p.rate, 128)
	p.bell.Init(p.rate)
	for i, f := range gFreqs {
		p.g[i].Init(f, p.rate/50, p.rate)
	}
	p.ctQuiet = -1
	p.ch1Min = 1 << 30
	p.ch1Last = -1
	p.seg = 0
	p.segLeft = p.ms(callCycle[0].ms)
}

// abs returns the absolute value of v.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Process runs a block of samples.
func (p *textPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the call is up: no time limit, and the carrier is
// not watched.
func (p *textPump) inData() bool { return p.state == txtData }

// carrierMode tells that the mode is a carrier mode (duplex, a
// continuous carrier).
func (p *textPump) carrierMode() bool { return p.mode >= tmV21 }

// baud returns the rate of the mode in bit/s: that of a carrierless
// mode in the two directions, that of a carrier mode (V.23) in one.
//
//   - rx: the receive direction, else the transmit direction.
func (p *textPump) baud(rx bool) float32 {
	switch p.mode {
	case tmBaudot:
		if p.baudProbe > 0 {
			return p.baudProbe
		}
		return float32(p.set.Baud100) / 100
	case tmEDT:
		return 110
	case tmDTMF:
		return 10 // a character in about 0.1 s
	case tmV23:
		if p.low != rx {
			return 75
		}
		return 1200
	}
	return 300
}

// setMode sets the tones, the rate and the framing of a mode on the two
// sides: the transmitter silent (the mark of a carrier mode at once),
// the receiver listening.
//
//   - mode: the text mode.
//   - low: a carrier mode sends in the low channel.
func (p *textPump) setMode(mode int, low bool) {
	p.mode, p.low = mode, low
	p.halves, p.hAt = p.halves[:0], 0
	p.cur = 1
	p.txOn = false
	p.txShift, p.txCount, p.firstCode = -1, 0, true
	p.dSeq, p.dLeft, p.dTone = "", 0, false
	p.dRx = p.dRx[:0]
	p.cBits = 0
	if p.carrierMode() {
		// (mark, space) of the low channel, then of the high one
		ch := [3][4]float32{
			{980, 1180, 1650, 1850},  // V.21
			{1270, 1070, 2225, 2025}, // Bell 103
			{390, 450, 1300, 2100},   // V.23
		}
		f := ch[0]
		switch mode {
		case tmB103:
			f = ch[1]
		case tmV23:
			f = ch[2]
		}
		t, r := f[2:], f[:2]
		if low {
			t, r = f[:2], f[2:]
		}
		p.ctx.Init(t[0], t[1], dsp.TxAmplitude, p.baud(false), p.rate)
		p.crx.Init(r[0], r[1], p.baud(true), p.rate)
		p.cuart = bitUart{}
		p.seven = mode != tmV18
		return
	}
	b := p.baud(false)
	if mode == tmDTMF {
		p.ddet.Init(p.rate, 128)
		return
	}
	mark, space := float32(980), float32(1180)
	if mode == tmBaudot {
		mark, space = float32(p.set.Mark), float32(p.set.Space)
		p.uart.Init(b, 5, p.rate)
	} else {
		p.uart.Init(b, 8, p.rate)
	}
	p.mod.Init(mark, space, dsp.TxAmplitude, p.rate)
	p.dem.Init(mark, space, b, p.rate)
	p.txInc = 2 * b / float32(p.rate)
	p.txPhase = 0
}

// pushHalves adds n half bits of bit to the frame that goes out.
func (p *textPump) pushHalves(bit, n int) {
	for ; n > 0 && len(p.halves) < cap(p.halves); n-- {
		p.halves = append(p.halves, byte(bit))
	}
}

// frame makes the frame of a character: 5-bit, a start bit, 5 bits and
// 1.5 stop bits; EDT, a start bit, 8 bits (the parity the last) and 2
// stop bits.
func (p *textPump) frame(code int) {
	nb, stop := 8, 4
	if p.mode == tmBaudot {
		nb, stop = 5, 3
	}
	p.pushHalves(0, 2)
	for i := range nb {
		p.pushHalves(code>>i&1, 2)
	}
	p.pushHalves(1, stop)
}

// queueText queues s to go out in the mode before the DTE's characters
// (in the 5-bit mode and DTMF, the characters that they have).
func (p *textPump) queueText(s string) {
	for i := range len(s) {
		if len(p.codes) >= cap(p.codes) {
			return
		}
		c := s[i]
		if code, _ := baudotCode(c, p.set.ITA2); p.mode == tmBaudot && code < 0 {
			continue
		}
		if p.mode == tmDTMF && dtmfSeq(c) == "" {
			continue
		}
		p.codes = append(p.codes, c)
	}
}

// queueMsg queues the answer message and a new line.
func (p *textPump) queueMsg() {
	p.queueText(p.set.Msg)
	p.queueText("\r\n")
}

// clearCodes empties the queue.
func (p *textPump) clearCodes() { p.codes, p.cAt = p.codes[:0], 0 }

// nextChar returns the next character to send: the queue's, then (in
// data) the DTE's; -1 for none. A carrierless mode starts none while
// the remote's signal is on (half duplex).
func (p *textPump) nextChar() int {
	if p.cAt < len(p.codes) {
		p.cAt++
		return int(p.codes[p.cAt-1])
	}
	p.clearCodes()
	if p.state != txtData || (!p.carrierMode() && !p.txOn && p.rxBusy) {
		return -1
	}
	return p.dteChar()
}

// nextCode returns the next 5-bit or EDT code to frame: the shift that
// a character needs, the queue's, then the DTE's (those that the mode
// does not have are dropped); -1 for none.
func (p *textPump) nextCode() int {
	for {
		var c int
		if p.cAt < len(p.codes) {
			c = int(p.codes[p.cAt])
		} else {
			if c = p.nextChar(); c < 0 {
				return -1
			}
			// Back into the queue: a shift code can go first.
			p.codes, p.cAt = append(p.codes, byte(c)), 0
		}
		if p.mode == tmEDT {
			p.cAt++
			return evenParity(c)
		}
		// DEL: the remote's converter to letters (A.4/V.18).
		if c == 0x7F {
			p.cAt++
			p.txShift, p.txCount, p.firstCode = 0, 0, false
			return baudotLtrs
		}
		code, sh := baudotCode(byte(c), p.set.ITA2)
		if code < 0 {
			p.cAt++
			continue
		}
		// LTRS before the first character (A.4/V.18).
		if p.firstCode {
			p.txShift, p.txCount, p.firstCode = 0, 0, false
			return baudotLtrs
		}
		if sh < 0 && p.txShift < 0 {
			sh = 0
		}
		if sh >= 0 && sh != p.txShift {
			p.txShift, p.txCount = sh, 0
			return p.shiftCode()
		}
		// The shift again after each 72 characters (A.4/V.18).
		if p.txCount >= 72 {
			p.txShift = max(p.txShift, 0)
			p.txCount = 0
			return p.shiftCode()
		}
		p.txCount++
		p.cAt++
		// A US TTY goes back to letters after a space.
		if code == baudotSpace && !p.set.ITA2 && p.txShift == 1 {
			p.txShift = -1
		}
		return code
	}
}

// shiftCode returns the shift code of txShift.
func (p *textPump) shiftCode() int {
	if p.txShift == 1 {
		return baudotFigs
	}
	return baudotLtrs
}

// rxChar gives the remote's character c to the link in data, after
// the characters held from the detection (behind them until they go).
func (p *textPump) rxChar(c byte) {
	switch {
	case len(p.held) == 0:
		p.toLink(string(c))
	case len(p.held) < heldMax:
		p.held = append(p.held, c)
	}
}

// hold keeps the remote's character c while the mode is found.
func (p *textPump) hold(c byte) {
	if len(p.held) < heldMax {
		p.held = append(p.held, c)
	}
}

// dtmfTxSample returns the next sample of a DTMF character: each of its
// digits for txtDTMFOnMs and txtDTMFOffMs of silence after it, the
// receiver deaf txtDTMFDeafMs after the last (B.1/V.18).
func (p *textPump) dtmfTxSample() float32 {
	if p.dLeft <= 0 {
		switch {
		case p.dTone:
			p.dTone, p.dLeft = false, p.ms(txtDTMFOffMs)
		case p.dSeq != "":
			p.dtmfKey()
		default:
			for c := p.nextChar(); c >= 0; c = p.nextChar() {
				if p.dSeq = dtmfSeq(byte(c)); p.dSeq != "" {
					break
				}
			}
			if p.dSeq != "" {
				p.txOn = true
				p.dtmfKey()
			} else if p.txOn {
				p.txOn, p.deaf = false, p.ms(txtDTMFDeafMs)
			}
		}
	}
	if p.dLeft > 0 {
		p.dLeft--
	}
	if p.dTone {
		return p.dgen.Next()
	}
	return 0
}

// dtmfKey starts the tone of the next digit of dSeq.
func (p *textPump) dtmfKey() {
	p.dgen.Set(p.dSeq[0], p.rate, false)
	p.dSeq = p.dSeq[1:]
	p.dTone, p.dLeft = true, p.ms(txtDTMFOnMs)
}

// carrierTxSample returns the next sample of a carrier mode: at each
// bit the next bit of the frame, the frame of a new character (7 bits
// and even parity, or the 8 bits of V.18), or a mark.
func (p *textPump) carrierTxSample() float32 {
	return p.ctx.Sample(func() int {
		if p.cBits == 0 {
			c := p.nextChar()
			if c < 0 {
				return 1
			}
			v := c & 0xFF
			if p.seven {
				v = evenParity(c)
			}
			p.cFrame, p.cBits = v<<1|1<<9, 10
		}
		b := p.cFrame & 1
		p.cFrame >>= 1
		p.cBits--
		return b
	})
}

// txSample returns the next transmit sample of the mode. In the 5-bit
// mode and EDT: at each half bit the next of the frame, the frame of a
// new character after the marks of the lead if the carrier was off, or
// the marks of the hang and then silence.
func (p *textPump) txSample() float32 {
	if p.carrierMode() {
		return p.carrierTxSample()
	}
	if p.mode == tmDTMF {
		return p.dtmfTxSample()
	}
	p.txPhase += p.txInc
	if p.txPhase >= 1 {
		p.txPhase--
		p.nextHalf()
	}
	if !p.txOn {
		return 0
	}
	p.deaf = p.ms(txtDeafMs)
	return p.mod.Next(p.cur)
}

// nextHalf goes to the next half bit of the 5-bit mode or EDT.
func (p *textPump) nextHalf() {
	switch {
	case p.leadLeft > 0:
		p.leadLeft--
		p.cur = 1
		return
	case p.hAt < len(p.halves):
		p.cur = int(p.halves[p.hAt])
		p.hAt++
		return
	}
	p.halves, p.hAt = p.halves[:0], 0
	code := p.nextCode()
	halfMs := func(ms int) int { return int(2 * p.baud(false) * float32(ms) / 1000) }
	switch {
	case code >= 0:
		p.frame(code)
		p.hangLeft = halfMs(txtHangMs)
		if !p.txOn {
			lead := txtLeadMs
			if p.mode == tmEDT {
				lead = txtEDTLeadMs
			}
			p.txOn, p.leadLeft, p.cur = true, halfMs(lead), 1
		} else {
			p.cur = int(p.halves[0])
			p.hAt = 1
		}
	case p.txOn && p.hangLeft > 0:
		p.hangLeft--
		p.cur = 1
	case p.txOn:
		p.txOn, p.txShift = false, -1
	}
}

// dtmfDigit takes the remote's DTMF digit d: a character once a digit
// ends its * and # (to the link, or held while the mode is found); a
// new line, which has no CR in DTMF, as CR LF.
//
//   - d: the digit.
//   - detecting: the mode is not found yet.
func (p *textPump) dtmfDigit(d byte, detecting bool) {
	if len(p.dRx) >= 4 {
		p.dRx = p.dRx[:0]
	}
	p.dRx = append(p.dRx, d)
	p.dSince = 0
	if d < '0' || d > '9' {
		return
	}
	c := dtmfChar(string(p.dRx))
	p.dRx = p.dRx[:0]
	if c == 0 {
		return
	}
	s := string(c)
	if c == '\n' {
		s = "\r\n"
	}
	for i := range len(s) {
		if detecting {
			p.hold(s[i])
		} else {
			p.rxChar(s[i])
		}
	}
}

// rxSample takes a received sample in data: the characters go to the
// link (in the carrierless modes none while we send and just after).
func (p *textPump) rxSample(x float32) {
	if p.carrierMode() {
		if p.txpSkip > 0 {
			p.txpSkip--
		}
		b := p.crx.Run(x)
		if b < 0 || !p.crx.Carrier {
			return
		}
		v := p.cuart.put(b)
		c := byte(v)
		if p.seven {
			c &= 0x7F
		}
		// The rest of the remote's TXPs, the mode of V.18 just up.
		if p.txpSkip > 0 && (v == 0xD4 || v == 0xD8 || v == 0x50) {
			return
		}
		if v >= 0 && c != 0 {
			p.rxChar(c)
		}
		return
	}
	listening := p.deaf <= 0 && !p.txOn
	if p.deaf > 0 {
		p.deaf--
	}
	if p.mode == tmDTMF {
		ev := p.ddet.Sample(x)
		p.rxBusy = p.ddet.Key != 0
		if ev == dsp.DtmfOn && listening {
			p.dtmfDigit(p.ddet.Key, false)
		}
		// The digits of a character come within a second.
		if p.dSince++; p.dSince >= p.rate {
			p.dRx = p.dRx[:0]
		}
		return
	}
	p.dem.Run(x)
	on := p.dem.Carrier && listening
	p.rxBusy = on
	v := p.uart.Run(p.dem.LastDec, on)
	if v < 0 {
		return
	}
	var c byte
	if p.mode == tmEDT {
		c = byte(v & 0x7F)
	} else {
		c = baudotChar(v, &p.rxShift, p.set.ITA2)
	}
	if c != 0 {
		p.rxChar(c)
	}
}

// reportID returns the mode found as the statistics of the call name
// it: V21, V23 and Bell103 for their text telephones, V18 for the own
// mode of V.18.
func (p *textPump) reportID() ID {
	return [...]ID{Baudot, EDT, DTMFText, V21, Bell103, V23, V18}[p.mode]
}

// rates returns the rates of the mode for connectAt.
func (p *textPump) rates() (tx, rx int) {
	return int(math.Round(float64(p.baud(false)))), int(math.Round(float64(p.baud(true))))
}

// connectNow goes to data at once (Connect), at the rates of the mode.
func (p *textPump) connectNow() Status {
	p.rt.TextMode = p.reportID()
	p.setState(txtData)
	p.connected = true
	p.foundAt = p.ms(100)
	return p.connectAt(p.rates())
}

// found takes the remote's mode that automoding found and goes to data
// in it. The receiver of a carrierless mode goes on where the detector
// is, in the middle of the remote's characters.
//
//   - mode: the text mode.
//   - low: a carrier mode sends in the low channel.
func (p *textPump) found(mode int, low bool) Status {
	side := ""
	if mode >= tmV21 && mode != tmV18 {
		side = ", sending high"
		if low {
			side = ", sending low"
		}
	}
	p.logf("the remote is %s%s", tmNames[mode], side)
	p.baudProbe = 0
	p.setMode(mode, low)
	p.clearCodes()
	p.sigOn, p.xciOn = false, false
	switch {
	case mode == tmBaudot:
		p.dem = p.dBaudot
		p.uart = p.uBaudot
		if p.rateAlt != 0 && p.set.Baud100 == p.rateAlt {
			p.uart = p.uBaudot2
		}
		p.rxShift = p.rxShiftAuto
	case mode == tmEDT:
		p.dem = p.ch[rxCh1].dem
		p.uart = p.uEDT
	case p.carrierMode():
		// The receiver of the channel that we do not send in.
		var ch int
		switch {
		case mode == tmB103 && low:
			ch = rxB103H
		case mode == tmB103:
			ch = rxB103L
		case mode == tmV23 && low:
			ch = rxV23F
		case mode == tmV23:
			ch = rxV23B
		case low:
			ch = rxCh2
		default:
			ch = rxCh1
		}
		p.crx, p.cuart = p.ch[ch].dem, p.ch[ch].uart
		// (V.18's: the characters were its TXPs)
		for _, c := range p.ch[ch].pre {
			if c &= 0x7F; mode != tmV18 && c != 0 {
				p.hold(c)
			}
		}
	}
	if mode == tmV18 {
		p.txpSkip = p.ms(1000)
	}
	p.reply = !p.caller && mode <= tmDTMF
	return p.connectNow()
}

// sample takes one received sample and returns the sample to send:
// the listening, the signals and the probes of automoding, then the
// data of the text mode.
func (p *textPump) sample(x float32) (float32, Status) {
	var y float32
	switch p.state {
	case txtListen:
		if p.caller {
			y = p.callSample()
		}
		if r := p.detect(x); r != OK {
			return y, r
		}
		if p.state == txtListen && !p.caller && p.set.Probe && (p.count >= p.ms(txtListenMs) || p.probeNow) {
			p.probeNow = false
			p.probe = prBaudot
			p.baudProbe = txtProbeBaud
			p.setMode(tmBaudot, false)
			p.clearCodes()
			p.queueMsg()
			p.listened = 0
			p.ansamLeft = p.ms(txtProbeAnsamMs + txtProbeGapMs)
			p.setState(txtProbe)
		}
	case txtProbe:
		return p.probeState(x)
	case txtAns:
		// 5.2.2: the answer tone (that of V.25, so that a V.18 caller
		// goes on with TXP: 5.1.3) until TXP, or Tt.
		p.tone.SetFreq(2100, p.rate)
		y = dsp.TxAmplitude * p.tone.Next()
		if r := p.detect(x); r != OK {
			return y, r
		}
		if p.state == txtAns && p.count >= p.ms(txtTtMs) {
			p.xciSeen = 0
			p.setState(txtListen)
		}
	case txtTxpGap:
		if p.count >= p.ms(75) {
			p.setState(txtTxpOut)
		}
	case txtTxpOut:
		// 5.2.2.2: three TXPs in channel 2 of V.21, then V.18.
		y = p.sigSample(1650, 1850, 300, txpBits)
		p.sigOn = true
		if p.sigBit >= 3*txpBits && p.sig.Edge() {
			return y, p.found(tmV18, false)
		}
	case txtAnsGap:
		// 5.1.3: 0.5 s of silence after the answer tone came.
		if r := p.detect(x); r != OK {
			return y, r
		}
		if p.state == txtAnsGap && p.count >= p.ms(txtTxpGapMs) {
			p.sigOn, p.txpDone = false, false
			p.setState(txtTxp)
		}
	case txtTxp:
		return p.txpState(x)
	case txtData:
		return p.dataState(x)
	}
	return y, OK
}

// probeState runs the state txtProbe on one sample: the ANSam and
// silence at the start, then a message probe or a carrier probe.
func (p *textPump) probeState(x float32) (float32, Status) {
	var y float32
	done := false
	switch {
	case p.ansamLeft > 0:
		// The start of the probes: ANSam, a silence (5.2.12).
		n := p.ms(txtProbeAnsamMs+txtProbeGapMs) - p.ansamLeft
		p.ansamLeft--
		if n < p.ms(txtProbeAnsamMs) {
			y = p.ansamSample(n)
		}
	case p.probe <= prDTMF:
		y, done = p.probeSample()
	default:
		// ANSam, a silence, then the carrier (5.2.12.2).
		ans := p.ms(txtProbeAnsamMs)
		gap := ans + p.ms(txtProbeGapMs)
		f := float32(1300)
		switch p.probe {
		case prV21:
			f = 1650
		case prB103:
			f = 2225
		}
		switch {
		case p.count < ans:
			y = p.ansamSample(p.count)
		case p.count >= gap:
			p.tone.SetFreq(f, p.rate)
			y = dsp.TxAmplitude * p.tone.Next()
		}
		done = p.count >= gap+p.ms(txtProbeToneMs)
	}
	if r := p.detect(x); r != OK {
		return y, r
	}
	if p.state == txtProbe && done {
		p.probe = (p.probe + 1) % prCount
		p.baudProbe = 0
		if p.probe == prBaudot {
			p.baudProbe = txtProbeBaud
		}
		if p.probe <= prDTMF {
			p.setMode([...]int{tmBaudot, tmEDT, tmDTMF}[p.probe], false)
			p.clearCodes()
			p.queueMsg()
			p.listened = 0
		}
		p.setState(txtProbe)
	}
	return y, OK
}

// txpState runs the state txtTxp on one sample (5.1.3, 5.1.3.1): TXP
// in channel 1 of V.21 while the answer tone lasts (the TXP that goes
// out finished), listening for the answerer's TXP, 1650 Hz and 1300 Hz.
func (p *textPump) txpState(x float32) (float32, Status) {
	var y float32
	if !p.txpDone {
		if !p.sigOn || p.ansGone < 2 || p.sigBit%txpBits != 0 {
			y = p.sigSample(980, 1180, 300, txpBits)
			p.sigOn = true
		} else {
			p.sigOn, p.txpDone = false, true
		}
	}
	if r := p.detect(x); r != OK {
		return y, r
	}
	if p.state == txtTxp && !p.sigOn && p.ansGone >= p.ms(txtTxpListenMs)/p.ms(20) {
		// Nothing came: CI and XCI again.
		p.seg, p.segLeft = 0, p.ms(callCycle[0].ms)
		p.setState(txtListen)
	}
	return y, OK
}

// dataState runs the state txtData on one sample.
func (p *textPump) dataState(x float32) (float32, Status) {
	p.carrierTick(true)
	if !p.connected {
		p.connected = true
		if !p.caller && p.set.AnswerMsg && p.set.Msg != "" {
			p.queueMsg()
		}
		y := p.txSample()
		p.rxSample(x)
		return y, p.connectAt(p.rates())
	}
	var on bool
	switch {
	case p.carrierMode():
		on = p.crx.Carrier
	case p.mode == tmDTMF:
		on = p.ddet.Key != 0
	default:
		on = p.dem.Carrier
	}
	p.quiet++
	if on {
		p.quiet = 0
	}
	if p.reply && p.quiet >= p.ms(500) {
		p.reply = false
		p.queueMsg()
	}
	if len(p.held) > 0 && p.count >= p.foundAt {
		p.toLink(string(p.held))
		p.held = p.held[:0]
	}
	y := p.txSample()
	p.rxSample(x)
	return y, OK
}

// ansamSample returns sample n of ANSam (V.8: 2100 Hz, 15 Hz amplitude
// modulation of 20 per cent, its phase reversed each 450 ms), for a
// probe (5.2.12).
func (p *textPump) ansamSample(n int) float32 {
	if n == 0 {
		p.ansamSign = 1
		p.ansamAM.SetFreq(15, p.rate)
	} else if n%p.ms(450) == 0 {
		p.ansamSign = -p.ansamSign
	}
	p.tone.SetFreq(2100, p.rate)
	return p.ansamSign * dsp.TxAmplitude * (1 + 0.2*p.ansamAM.Next()) / 1.2 * p.tone.Next()
}

// probeSample returns a sample of a message probe: its text, then done
// when it has gone out and the listening after it is over.
func (p *textPump) probeSample() (float32, bool) {
	y := p.txSample()
	if !p.txOn && p.cAt >= len(p.codes) && p.hAt >= len(p.halves) && p.dSeq == "" {
		// Listening after it: counted from its end.
		p.listened++
		return y, p.listened >= p.ms(txtProbeListenMs)
	}
	p.listened = 0
	return y, false
}

// sigSample returns a sample of a V.18 signal on its own bit clock: the
// bits of CI, TXP or XCI by sigBit.
//
//   - mark, space, baud: the FSK of the signal.
//   - bits: the bits of the signal (ciBits, txpBits or xciBits).
func (p *textPump) sigSample(mark, space, baud float32, bits int) float32 {
	if !p.sigOn && !p.xciOn {
		p.sig.Init(mark, space, dsp.TxAmplitude, baud, p.rate)
		p.sig.SetPhase(1)
		p.sigBit = 0
	}
	return p.sig.Sample(func() int {
		i := p.sigBit
		p.sigBit++
		switch bits {
		case xciBits:
			if i < bits {
				return xciBit(i)
			}
			return 1
		case ciBits:
			return ciBit(i % ciBits)
		}
		return txpBit(i % txpBits)
	})
}

// callSample returns a sample of the calling V.18 while it listens: CI
// and XCI in their cycle (5.1.1). The mark of XCI stays on while a 390
// Hz answer lasts (5.1.7).
func (p *textPump) callSample() float32 {
	var y float32
	switch callCycle[p.seg].sig {
	case csCI:
		y = p.sigSample(980, 1180, 300, ciBits)
		p.sigOn = true
	case csXCI:
		y = p.sigSample(1300, 2100, 1200, xciBits)
		p.xciOn = true
	}
	if p.segLeft--; p.segLeft <= 0 {
		if callCycle[p.seg].sig == csXCI && p.v23bBlocks > 0 {
			// 390 Hz: more mark.
			p.segLeft = 1
			return y
		}
		p.sigOn, p.xciOn = false, false
		p.seg = (p.seg + 1) % len(callCycle)
		p.segLeft = p.ms(callCycle[p.seg].ms)
	}
	return y
}
