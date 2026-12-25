// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The V.FC pump: Rockwell's V.Fast Class, with its own start-up. It is
// the Go form of dsp/dp_vfc.cpp. V.FC was never published: the pump
// sends what the DSP of a USRobotics Courier V.Everything sends. The
// start-up has four phases:
//
//  1. The answerer sends ANS (2100 Hz). The caller, about 1.4 s into
//     it, sends 800 Hz for 300 ms. The answerer hears it and stops.
//  2. Both sides at 800 baud, full duplex, differential QPSK:
//     reversals, a probe, then repeated 40-bit messages (the symbol
//     rates of each side, and other values), until each side has the
//     last message of the other.
//  3. At the symbol rate chosen (the highest that both have): the
//     answerer trains the caller's receiver, then the caller trains
//     the answerer's.
//  4. Both sides again at once: a short training, a table, the data
//     rates that each side allows, and the rate chosen. Then the data
//     (v34/vfc.go).

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/v34"
)

// The states of the V.FC pump.
const (
	vfcSilence  = iota // the answerer: before ANS
	vfcAns             // the answerer: ANS until the 800 Hz tone
	vfcAnsEnd          // and 250 ms after the tone was heard
	vfcWaitAns         // the caller: for ANS
	vfcAnsHeard        // the caller: ANS for 1.4 s
	vfcTone            // the caller: 800 Hz
	vfcP2              // phase 2
	vfcP3Tx            // phase 3: we train the other side
	vfcP3Rx            // phase 3: the other side trains us
	vfcP4              // phase 4
	vfcData            // the data
)

// The states of the receiver from phase 3 on.
const (
	vrOff  = iota
	vrWait // for S
	vrS    // in S: looking for the 2-phase training
	vrTrn  // on the known training
	vrDD   // trained: decisions, the bits decoded
	vrData // the data
)

// vfcPump is the V.FC pump.
type vfcPump struct {
	Base

	maxN       int // the rate limit of +MS, in units of 2400 bit/s
	baud       int // the vfcBauds index
	tone       dsp.Osc
	gAns, g800 dsp.Goertzel
	pw         dsp.PowerMeter
	toneBlks   int
	toneAt     int // the answerer: the count when the 800 Hz tone came, -1 none
	ansWait    int // the caller: from ANS heard to the tone
	ownT0      int // our type 0 message: the symbol rates we have
	states     int // the states of the data's trellis code (8 or 32)

	// Phase 2: the transmitter.
	tx2    dsp.QamTx
	p2     []p2Step
	p2I    int
	p2N    int // symbols (or frames) of the step sent
	p2Frm  [20]int
	p2FPos int
	p2Scr  vfcScr
	p2Prev int
	p2Rev  int
	// Phase 2: the receiver.
	rx2                        dsp.QamRx
	rx2Last                    dsp.Cplx
	rx2Scr                     vfcScr
	rx2SR                      uint32 // the last 16 bits descrambled
	rx2FBits                   int    // bits of a message after its sync, -1 none
	rx2FWord                   uint32
	rx2RevRun, rx2Gap, rx2Revs int
	heard, gotT0, gotT7        bool
	rMsg                       [8]int // the other side's messages, -1 none

	// Phases 3 and 4: the transmitter.
	tx                 dsp.QamTx
	tp                 []trnStep
	tpI, tpN           int
	gen                vfcTrn
	txOn               bool
	ownMask, finalWord uint16
	trainedAt          int // total when our receiver was trained
	tableAt            int // and when the other side's table came
	// The receiver.
	rx                dsp.QamRx
	carrier           dsp.CarrierDetect
	rxp               int
	p4                bool // the receiver is in phase 4
	altRun, lastSgn   int
	lastZ             dsp.Cplx
	hist              [vfcMatchWin + vfcMatchFind]dsp.Cplx
	known             [vfcKnown]int
	rxSyms, trnPos    int
	rxMSE             float32
	rxPrev            int
	rxScr             vfcScr
	zeroRun           int
	onesSeen          int    // phase 3: the other side's ones
	rxSR              uint32 // the last 16 bits
	tabN              int    // table entries, -1 none yet
	tabBits           int    // bits of the entry after its sync, -1 none
	tabByte           int
	cand              uint16 // a rate mask, to be seen twice
	gotTable, gotMask bool
	gotFinal          bool
	rMask             uint16
	rRate, tRate      int  // data rate indices (0: 14400)
	wordBits          int  // after the mask: bits to the word's end, -1 none
	dataAt            int  // rxSyms when the data begins
	zeros             bool // phase 3: the other side's zeros
	trained           bool

	// The data.
	ptx, prx       v34.Params
	dtx            v34.DataTx
	drx            v34.DataRx
	dscrTx, dscrRx uint32
	txData, rxData bool
}

// vfcP2Src gives the symbols of phase 2 to the transmitter.
type vfcP2Src vfcPump

// NextSymbol returns the next symbol of phase 2.
func (s *vfcP2Src) NextSymbol() dsp.Cplx { return (*vfcPump)(s).p2Symbol() }

// vfcTrnSrc gives the symbols of phases 3 and 4 and of the data to the
// transmitter.
type vfcTrnSrc vfcPump

// NextSymbol returns the next symbol of phases 3 and 4, or of the data.
func (s *vfcTrnSrc) NextSymbol() dsp.Cplx { return (*vfcPump)(s).trnSymbol() }

// init registers V.FC.
func init() { Register(newVFC, VFC) }

// newVFC makes the V.FC pump. The answerer sends ANS, the caller
// listens for it. The symbol rates are all six, the data rates go up to
// the limit of +MS (Config.MaxRate).
func newVFC(cfg *Config) (Pump, error) {
	p := &vfcPump{}
	p.setup(cfg, "VFC")
	r := cfg.Rate
	p.maxN = 12
	if cfg.MaxRate > 0 {
		p.maxN = max(6, min(cfg.MaxRate/2400, 12))
	}
	p.ownT0 = vfcT0Other | 0x3f
	p.states = 32

	p.tx2.Init(r, 1025, vfcP2Baud, vfcP2Alpha, vfcP2Span, float32(math.Sqrt(vfcPower)), vfcTxAmplitude)
	rxc := float32(1025)
	if p.caller {
		rxc = 2400
	}
	p.rx2.Init(r, rxc, vfcP2Baud, vfcP2Alpha, vfcP2Span, 4, vfcPower)
	p.rx2Scr.tap = vfcTap(!p.caller)
	p.p2Scr.tap = vfcTap(p.caller)
	p.rx2FBits = -1
	p.rx2Gap = 1000
	for i := range p.rMsg {
		p.rMsg[i] = -1
	}
	p.toneAt = -1
	p.rxp = vrOff
	p.pw.Init(0.02, r)
	p.gAns.Init(2100, r/100, r)
	p.g800.Init(800, r/100, r)
	p.tone.SetFreq(2100, r)
	// ANS is heard 100 ms after it began, or by the call progress about
	// 340 ms after.
	p.ansWait = p.ms(1330)
	switch {
	case p.caller && p.rt.AnswerTone == AnsTone2100:
		p.ansWait = p.ms(1090)
		p.state = vfcAnsHeard
	case p.caller:
		p.state = vfcWaitAns
	case p.rt.AnsSent:
		p.rt.AnsSent = false
		p.state = vfcAns
	default:
		p.state = vfcSilence
	}
	p.logf("create, up to %d bit/s", p.maxN*2400)
	return p, nil
}

// Process runs the pump on one block of samples.
func (p *vfcPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in the data mode.
func (p *vfcPump) inData() bool { return p.state == vfcData }

// msNow returns the time since the start in ms, for the log.
func (p *vfcPump) msNow() int64 { return int64(p.total) * 1000 / int64(p.rate) }

// until tells whether what a step waits for has come.
//
//   - u: the condition.
func (p *vfcPump) until(u vfcUntil) bool {
	switch u {
	case uRev2:
		return p.rx2Revs >= 2
	case uHeard:
		return p.heard
	case uT0:
		return p.gotT0
	case uT7:
		return p.gotT7
	case uTrained:
		return p.trained
	case uTable:
		// The other side's table, or a time after we were trained (two
		// D-Modems: the caller waits longer).
		if p.gotTable {
			return p.total-p.tableAt >= p.ms(20)
		}
		wait := 500
		if p.caller {
			wait = 1000
		}
		return p.trained && p.total-p.trainedAt > p.ms(wait)
	case uMask:
		return p.gotMask
	}
	return true
}

// p2Start starts phase 2 with the steps of our side.
func (p *vfcPump) p2Start() {
	p.p2 = vfcP2Answerer
	if p.caller {
		p.p2 = vfcP2Caller
	}
	p.p2I = -1
	p.p2NextStep()
	p.setState(vfcP2)
}

// p2NextStep goes to the next step of phase 2.
func (p *vfcPump) p2NextStep() {
	p.p2I++
	p.p2N = 0
	p.p2FPos = 0
	s := &p.p2[p.p2I]
	if s.carrier != 0 {
		p.tx2.SetCarrier(s.carrier, p.rate)
	}
	if s.op == p2Ones0 {
		p.p2Scr.r = 0
	}
	p.logf("phase 2 step %d (%d) at %d ms", p.p2I, s.op, p.msNow())
}

// p2Symbol returns the next symbol of phase 2.
func (p *vfcPump) p2Symbol() dsp.Cplx {
	var s *p2Step
	// A step done goes to the next; a message only at its end.
	for {
		s = &p.p2[p.p2I]
		if s.op == p2End {
			return dsp.Cplx{}
		}
		if s.op == p2Msg && p.p2FPos != 0 {
			break
		}
		done := s.count != 0 && p.p2N >= s.count
		if s.until != uNone {
			done = p.p2N >= s.count && p.until(s.until)
		}
		if !done {
			break
		}
		p.p2NextStep()
	}
	var idx int
	switch s.op {
	case p2Sil:
		p.p2N++
		return dsp.Cplx{}
	case p2Rev:
		p.p2Rev ^= 1
		idx = 3 * p.p2Rev
		p.p2N++
	case p2Probe:
		idx = vfcProbe[p.p2N&15]
		p.p2N++
	case p2Ones0:
		idx = p.p2Scr.scramble(3, 2)
		p.p2N++
	case p2Ones:
		idx = vfcDiff[p.p2Scr.scramble(3, 2)<<2|p.p2Prev]
		p.p2N++
	case p2Msg:
		if p.p2FPos == 0 {
			v := s.value
			if v < 0 {
				v = p.ownT0
			}
			vfcFrame(s.typ, v, &p.p2Frm)
		}
		idx = vfcDiff[p.p2Scr.scramble(p.p2Frm[p.p2FPos], 2)<<2|p.p2Prev]
		if p.p2FPos++; p.p2FPos == 20 {
			p.p2FPos = 0
			p.p2N++
		}
	}
	p.p2Prev = idx
	return vfcQPSK[idx]
}

// rx2Message takes a message received: the 24 bits after its sync.
// A message whose check fails is dropped.
//
//   - w: the bits, the first in bit 0.
func (p *vfcPump) rx2Message(w uint32) {
	var d [12]int
	for k := range d {
		d[k] = int(w >> (2 * k) & 3)
	}
	t := d[0] | d[1]<<2
	v := d[2] | d[3]<<2 | d[6]<<4 | d[7]<<6 | d[8]<<8 | d[9]<<10
	c := d[10] | d[11]<<2
	if d[4] != 2 || d[5] != 3 || c != ^(v>>4+v>>8+v+t)&0xf {
		return
	}
	if p.rMsg[t&7] != v || !p.heard {
		p.logf("message type %d value 0x%03x at %d ms", t, v, p.msNow())
	}
	p.heard = true
	if t < 8 {
		p.rMsg[t] = v
	}
	if t == 0 {
		p.gotT0 = true
	}
	if t == 7 && v == vfcT7Done {
		p.gotT7 = true
	}
}

// rx2Symbol takes a symbol of phase 2: it counts the reversals and
// decodes the messages.
func (p *vfcPump) rx2Symbol() {
	z := p.rx2.Z
	st := z.MulConj(p.rx2Last)
	p.rx2Last = z
	a := dsp.Atan2f(st.Im, st.Re)
	k := int(math.RoundToEven(float64(a/(math.Pi/2)))) & 3

	// Reversals: steps of 180 degrees, closely.
	if abs32(abs32(a)-math.Pi) < 0.26 && p.rx2.Power > dsp.TonePower(100) {
		if p.rx2RevRun++; p.rx2RevRun == 24 && p.rx2Gap >= 40 {
			p.rx2Revs++
			p.logf("reversals %d at %d ms", p.rx2Revs, p.msNow())
		}
		if p.rx2RevRun >= 24 {
			p.rx2Gap = 0
		}
	} else {
		p.rx2RevRun = 0
		if p.rx2Gap < 1000 {
			p.rx2Gap++
		}
	}

	d := p.rx2Scr.descramble(vfcTurnDibit[k], 2)
	for i := range 2 {
		b := uint32(d >> i & 1)
		if p.rx2FBits >= 0 {
			p.rx2FWord |= b << p.rx2FBits
			if p.rx2FBits++; p.rx2FBits == 24 {
				p.rx2Message(p.rx2FWord)
				p.rx2FBits = -1
				p.rx2SR = 0
			}
			continue
		}
		p.rx2SR = p.rx2SR>>1 | b<<15
		if p.rx2SR == vfcSync {
			p.rx2FBits = 0
			p.rx2FWord = 0
		}
	}
}

// p3Start chooses the symbol rate (the highest that both sides have)
// and our data rates, and starts the transmitter and the receiver at
// it.
func (p *vfcPump) p3Start() {
	theirs := 0x3f
	if p.rMsg[0] >= 0 {
		theirs = p.rMsg[0]
	}
	m := p.ownT0 & theirs & 0x3f
	for p.baud = len(vfcBauds) - 1; p.baud > 0; p.baud-- {
		if m&(1<<p.baud) != 0 {
			break
		}
	}
	b := &vfcBauds[p.baud]
	// The data rates that +MS allows and that V.FC has at the symbol
	// rate, up to vfcTopN.
	p.ownMask = vfcMaskFixed
	for r := range 7 {
		if n := r + 6; n <= p.maxN && n <= vfcTopN && n <= v34.VFCMaxN(b.v34) {
			p.ownMask |= vfcRateBit[r]
		}
	}
	p.logf("symbol rate %.1f, carrier %.1f (ours 0x%03x, theirs 0x%03x)", b.baud, b.carrier, p.ownT0, p.rMsg[0])
	p.tx.Init(p.rate, b.carrier, b.baud, vfcAlpha, vfcSpan, float32(math.Sqrt(vfcPower)), vfcTxAmplitude)
	p.gen.init(vfcTap(p.caller))
	p.txOn = false
	p.rxStart(false)
}

// rxStart starts the receiver from nothing, for phase 3 or 4, to wait
// for S. Phase 4 gets a new equalizer too: one kept from phase 3
// trains worse.
//
//   - phase4: the receiver is for phase 4.
func (p *vfcPump) rxStart(phase4 bool) {
	b := &vfcBauds[p.baud]
	p.rx.Init(p.rate, b.carrier, b.baud, vfcAlpha, vfcSpan, vfcEqLen, vfcPower)
	p.carrier.Init(150, 90)
	p.p4 = phase4
	p.rxp = vrWait
	p.altRun, p.lastSgn = 0, 0
	p.rxSyms, p.zeroRun, p.onesSeen = 0, 0, 0
	p.zeros, p.trained = false, false
	p.gotTable, p.gotMask, p.gotFinal = false, false, false
	p.tabN, p.tabBits = -1, -1
	p.rxSR = 0
	p.wordBits = -1
	p.dataAt = math.MaxInt32
	// The other side's training.
	var g vfcTrn
	g.init(vfcTap(!p.caller))
	for i := range p.known {
		op := tFour
		switch {
		case i < 16:
			op = tSB
		case i < 16+256:
			op = tTwo
		}
		p.known[i] = g.next(op, 0, 0)
	}
	p.rxPrev = p.known[vfcKnown-1]
	p.rxScr = g.scr
}

// trnStart starts the transmitter on the steps steps.
func (p *vfcPump) trnStart(steps []trnStep) {
	p.tp = steps
	p.tpI = -1
	p.trnNextStep()
	p.txOn = true
}

// trnNextStep goes to the next step of phase 3 or 4. The rate is chosen
// at the final word, and the data starts at its step.
func (p *vfcPump) trnNextStep() {
	p.tpI++
	p.tpN = 0
	switch p.tp[p.tpI].op {
	case tTwo:
		p.gen.scr.r = 0
	case tMask:
		p.logf("our rate mask 0x%04x", p.ownMask)
	case tFinal:
		m := p.ownMask & p.rMask & vfcRateBits
		for p.tRate = 6; p.tRate > 0; p.tRate-- {
			if m&vfcRateBit[p.tRate] != 0 {
				break
			}
		}
		p.finalWord = vfcFinal[p.tRate]
		p.logf("our rate %d bit/s (word 0x%04x)", (p.tRate+6)*2400, p.finalWord)
	case tData:
		if err := p.ptx.VFCInit(vfcBauds[p.baud].v34, p.tRate+6, p.states); err != nil {
			p.logf("no data mode at %d", p.tRate)
		}
		p.dtx.Get = p.getBits
		p.dtx.Init(&p.ptx)
		// The quadrant goes on from the training's last point.
		p.dtx.SetQuadrant(p.gen.prev)
		p.dscrTx = p.gen.scr.v34()
		p.txData = true
		p.logf("our data at %d ms", p.msNow())
	}
}

// trnSymbol returns the next symbol of phase 3 or 4, or of the data.
func (p *vfcPump) trnSymbol() dsp.Cplx {
	if p.txData {
		return p.dtx.Symbol(&p.dscrTx, vfcV34Tap(p.caller))
	}
	var s *trnStep
	for {
		s = &p.tp[p.tpI]
		if s.op == tEnd {
			return dsp.Cplx{}
		}
		if s.op == tData {
			return p.dtx.Symbol(&p.dscrTx, vfcV34Tap(p.caller))
		}
		word := s.op == tWord || s.op == tMask || s.op == tFinal
		// A word that waits for something ends only at a word's end.
		if p.tpN >= s.count && (!word || s.until == uNone || p.tpN%8 == 0) && p.until(s.until) {
			p.trnNextStep()
			continue
		}
		break
	}
	w := s.param
	cnt := s.count - p.tpN%s.count
	switch s.op {
	case tMask:
		w = p.ownMask
		cnt = 8 - p.tpN%8
	case tFinal:
		w = p.finalWord
	}
	p.tpN++
	if s.op == tSil {
		return dsp.Cplx{}
	}
	return vfcQPSK[p.gen.next(s.op, w, cnt)]
}

// dataStart starts the data's receiver; the data begins with this
// symbol.
func (p *vfcPump) dataStart() {
	if err := p.prx.VFCInit(vfcBauds[p.baud].v34, p.rRate+6, p.states); err != nil {
		p.logf("no data mode at %d (receiver)", p.rRate)
	}
	p.drx.Put = p.putBits
	p.drx.Init(&p.prx)
	// Only the first symbol's quadrant: the decoder finds the rest.
	p.drx.SetQuadrant(p.rxPrev)
	p.dscrRx = p.rxScr.v34()
	p.rxp = vrData
	p.rxData = true
	p.rx.AgcHold = true
	p.rx.KtP = 0.004 * p.rx.Sps()
	p.rx.KtGi = 0.003
	p.logf("their data at %d ms, %d bit/s (dtheta %.6f, mse %.5f)", p.msNow(), (p.rRate+6)*2400, p.rx.DTheta, p.rxMSE)
}

// rxBit takes a bit decoded after the training, and finds the other
// side's table, rate mask and final word in them.
//
//   - b: the bit.
func (p *vfcPump) rxBit(b int) {
	p.rxSR = p.rxSR>>1 | uint32(b&1)<<15
	if !p.p4 {
		return
	}
	if p.tabBits >= 0 {
		// The byte and the word after the sync.
		if p.tabBits++; p.tabBits == 24 {
			p.tabN++
			p.tabBits = -1
			p.logf("table entry %d: 0x%02x 0x%04x", p.tabN, p.tabByte, p.rxSR)
			if p.tabByte == 0 || p.tabN >= 5 {
				if !p.gotTable {
					p.logf("their table at %d ms", p.msNow())
				}
				p.gotTable = true
				p.tableAt = p.total
			}
		} else if p.tabBits == 8 {
			p.tabByte = int(p.rxSR >> 8)
		}
		return
	}
	if p.rxSR == 0xd9ab && !p.gotTable {
		p.tabBits = 0
		return
	}
	if !p.gotTable {
		return
	}
	if p.wordBits > 0 {
		if p.wordBits--; p.wordBits != 0 {
			return
		}
		p.wordBits = 16
		if !p.gotMask {
			// The same mask again a word later.
			if p.rxSR == uint32(p.cand) {
				p.rMask = p.cand
				p.gotMask = true
				p.logf("their rate mask 0x%04x at %d ms", p.rMask, p.msNow())
			} else {
				p.wordBits = -1
			}
			return
		}
		if p.rxSR&^vfcRateBits&0xffff == vfcFinalFixed && !p.gotFinal {
			for p.rRate = 6; p.rRate > 0; p.rRate-- {
				if p.rxSR&uint32(vfcRateBit[p.rRate]) != 0 {
					break
				}
			}
			p.gotFinal = true
			// Four words of it, this the first.
			p.dataAt = p.rxSyms + 24
			p.logf("their rate word 0x%04x: %d bit/s", p.rxSR, (p.rRate+6)*2400)
		}
		return
	}
	if p.rxSR&^vfcRateBits&0xffff == vfcMaskFixed {
		p.cand = uint16(p.rxSR)
		p.wordBits = 16
	}
}

// rxKnown finds the place of the received symbols in the known
// training: the best match of the last symbols with its 2-phase part.
// On a good match, the carrier phase is turned to it and the receiver
// trains on the known symbols.
func (p *vfcPump) rxKnown() {
	var e, best float32
	bp := -1
	var bc dsp.Cplx
	for i := range vfcMatchWin {
		e += p.hist[i].Pow()
	}
	for at := 16; at < 16+vfcMatchFind; at++ {
		var c dsp.Cplx
		// hist[0] is the newest: known[at+W-1].
		for i := range vfcMatchWin {
			c = c.Add(p.hist[i].MulConj(vfcQPSK[p.known[at+vfcMatchWin-1-i]]))
		}
		if m := c.Pow(); m > best {
			best, bp, bc = m, at, c
		}
	}
	// |c|^2 against a perfect match: (W * 2)^2 at power 2, e = W * 2.
	full := e * vfcMatchWin * vfcPower
	if bp < 0 || best < 0.85*0.85*full {
		return
	}
	p.rx.Theta = float32(math.Remainder(float64(p.rx.Theta+dsp.Atan2f(bc.Im, bc.Re)), 2*math.Pi))
	p.trnPos = bp + vfcMatchWin
	p.rxp = vrTrn
	p.rxMSE = 0
	ph := "phase 3"
	if p.p4 {
		ph = "phase 4"
	}
	p.logf("%s training found (symbol %d, match %.2f) at %d ms", ph, p.trnPos, math.Sqrt(float64(best/full)), p.msNow())
}

// rxSymbol takes a symbol received in phases 3 and 4 and in the data.
func (p *vfcPump) rxSymbol() {
	if p.rxp == vrOff {
		return
	}
	z := p.rx.Z
	copy(p.hist[1:], p.hist[:len(p.hist)-1])
	p.hist[0] = z

	switch p.rxp {
	case vrWait, vrS:
		p.rxWaitS(z)
	case vrTrn:
		d := vfcQPSK[p.known[p.trnPos]]
		p.rxMSE += 0.02 * (z.Sub(d).Pow()/vfcPower - p.rxMSE)
		n := p.trnPos
		mu, k2 := float32(0.01), float32(0.00005)
		switch {
		case n < 300:
			mu = 0.08
		case n < 800:
			mu = 0.03
		}
		if n < 400 {
			k2 = 0.0005
		}
		p.rx.Adapt(d, mu, 0.05, k2)
		if p.trnPos++; p.trnPos >= vfcKnown {
			p.logf("trained, mse %.4f (%.1f dB) at %d ms", p.rxMSE, snrDB(p.rxMSE), p.msNow())
			p.rxp = vrDD
			p.rxSyms = 0
			p.rx.KtP = 0.01 * p.rx.Sps()
			p.rx.KtGi = 0.01
			if p.p4 {
				p.trained = true
				p.trainedAt = p.total
			}
		}
	case vrDD:
		p.rxDecide(z)
	case vrData:
		d := p.drx.Symbol(z, &p.dscrRx, vfcV34Tap(!p.caller))
		if !p.rx.Hold {
			p.rxMSE += 0.01 * (z.Sub(d).Pow()/vfcPower - p.rxMSE)
		}
		p.rx.Adapt(d, 0.002, 0.02, 0.00002)
		// (the log only when there is one: its arguments allocate)
		if p.rxSyms++; p.rxSyms%1000 == 0 && p.cfg.Log != nil {
			p.logf("data %d mse %.5f", p.rxSyms, p.rxMSE)
		}
	}
	p.lastZ = z
}

// rxWaitS waits for S (steps of +-90 degrees, the sign alternating),
// then trains on S until the 2-phase training is found.
//
//   - z: the symbol received.
func (p *vfcPump) rxWaitS(z dsp.Cplx) {
	if p.rx.Power < dsp.TonePower(150) {
		p.altRun = 0
		if p.rxp == vrS {
			p.rxp = vrWait
		}
		return
	}
	st := z.MulConj(p.lastZ)
	a := dsp.Atan2f(st.Im, st.Re)
	sgn := -1
	if a > 0 {
		sgn = 1
	}
	switch {
	case abs32(a) > 0.9 && abs32(a) < 2.2 && sgn != p.lastSgn:
		p.altRun++
	case p.rxp == vrWait:
		p.altRun = max(p.altRun-4, 0)
	}
	if p.rxp == vrWait && p.altRun == 4 {
		p.rx.TAdj = 0
	}
	p.lastSgn = sgn
	if p.rxp == vrWait && p.altRun >= 24 {
		ph := "phase 3"
		if p.p4 {
			ph = "phase 4"
		}
		p.logf("%s S at %d ms", ph, p.msNow())
		p.rxp = vrS
		p.rxSyms = 0
	}
	if p.rxp == vrS {
		// A step of -90 degrees ends on point 0.
		d := vfcQPSK[2]
		if sgn < 0 {
			d = vfcQPSK[0]
		}
		if p.rxSyms == 0 {
			p.rx.AlignPhase(d)
		}
		p.rx.Adapt(d, 0, 0.05, 0)
		if p.rxSyms++; p.rxSyms >= 8 {
			p.rxKnown()
		}
	}
}

// rxDecide takes a symbol after the training: a decision, the
// differential and scrambled bits decoded. In phase 3 it watches for
// the other side's zeros, in phase 4 for its words.
//
//   - z: the symbol received.
func (p *vfcPump) rxDecide(z dsp.Cplx) {
	k := dsp.NearestPoint(vfcQPSK[:], 4, z, 1)
	d := vfcQPSK[k]
	p.rxMSE += 0.02 * (z.Sub(d).Pow()/vfcPower - p.rxMSE)
	p.rx.Adapt(d, 0.005, 0.05, 0.00002)
	t := 0
	for t < 4 && vfcDiff[t<<2|p.rxPrev] != k {
		t++
	}
	p.rxPrev = k
	b := p.rxScr.descramble(t&3, 2)
	p.rxSyms++
	if !p.p4 {
		if b == 0 {
			if p.zeroRun++; p.zeroRun == 32 {
				p.zeros = true
				p.logf("their zeros at %d ms (ones %d)", p.msNow(), p.onesSeen)
			}
		} else {
			p.zeroRun = 0
			if b == 3 {
				p.onesSeen++
			}
		}
	}
	p.rxBit(b & 1)
	p.rxBit(b >> 1)
	if p.rxSyms >= p.dataAt {
		p.dataStart()
	}
}

// snrDB returns the SNR in dB of a mean square error.
func snrDB(mse float32) float32 { return -10 * float32(math.Log10(float64(mse+1e-6))) }

// handshake runs the state machine of the start-up, once a sample. It
// returns Connect when the data begins, else OK.
func (p *vfcPump) handshake() Status {
	switch p.state {
	case vfcSilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(vfcAns)
		}
	case vfcAns:
		if p.toneAt >= 0 {
			p.setState(vfcAnsEnd)
		}
	case vfcAnsEnd:
		if p.count >= p.ms(250) {
			p.p2Start()
		}
	case vfcAnsHeard:
		// The tone 1.43 s after ANS began, as the Courier sends it: the
		// answerer takes the round trip delay from when it comes.
		if p.count >= p.ansWait {
			p.tone.SetFreq(800, p.rate)
			p.setState(vfcTone)
		}
	case vfcTone:
		if p.count >= p.ms(300) {
			p.p2Start()
		}
	case vfcP2:
		if p.p2[p.p2I].op == p2End {
			if p.caller {
				p.setState(vfcP3Rx)
			} else {
				p.setState(vfcP3Tx)
			}
			p.p3Start()
			if !p.caller {
				p.trnStart(vfcP3Answerer)
			}
		}
	case vfcP3Tx:
		end := p.tp[p.tpI].op == tEnd
		if end {
			p.txOn = false
		}
		switch {
		case !p.caller && end && p.zeros && p.zeroRun >= 32+170:
			// The answerer: its training sent, the caller's received
			// until its zeros (then 50 ms).
			p.trnStart(vfcP4Steps)
			p.rxStart(true)
			p.setState(vfcP4)
		case p.caller && end:
			// The caller: after its zeros, phase 4 (its receiver
			// already waits for it).
			p.trnStart(vfcP4Steps)
			p.setState(vfcP4)
		}
	case vfcP3Rx:
		// The caller: the answerer's training received until its
		// zeros; then its own, 50 ms into them.
		if p.zeros && p.zeroRun >= 32+140 {
			p.trnStart(vfcP3Caller)
			p.rxStart(true)
			p.setState(vfcP3Tx)
		}
	case vfcP4:
		if p.txData && p.rxData {
			p.setState(vfcData)
			b := vfcBauds[p.baud]
			p.statLineBoth(b.baud, b.carrier)
			p.statLineBoth(vfcBauds[p.baud].baud, vfcBauds[p.baud].carrier)
			p.statCoding(false, Coding{States: p.states})
			p.statCoding(true, Coding{States: p.states})
			return p.connectAt((p.tRate+6)*2400, (p.rRate+6)*2400)
		}
	case vfcData:
		if p.count%p.ms(100) == 0 {
			p.snr = snrDB(p.rxMSE)
			p.statQam(&p.rx, vfcBauds[p.baud].baud)
		}
	}
	return OK
}

// sample takes one line sample and returns the sample to send.
func (p *vfcPump) sample(x float32) (float32, Status) {
	r := p.handshake()
	var y float32
	switch p.state {
	case vfcAns, vfcAnsEnd:
		y = dsp.TxAmplitude * p.tone.Next()
		if p.state == vfcAns && p.g800.Run(x) {
			pw := p.pw.Power
			if p.g800.Power > 0.5*pw && pw > dsp.TonePower(100) {
				if p.toneBlks++; p.toneBlks == 4 {
					p.toneAt = p.count
					p.logf("800 Hz heard at %d ms", p.msNow())
				}
			} else {
				p.toneBlks = 0
			}
		}
		p.pw.Run(x)
	case vfcWaitAns:
		p.pw.Run(x)
		if p.gAns.Run(x) {
			pw := p.pw.Power
			if p.gAns.Power > 0.5*pw && pw > dsp.TonePower(100) {
				if p.toneBlks++; p.toneBlks == 10 {
					p.logf("ANS heard at %d ms", p.msNow())
					p.setState(vfcAnsHeard)
				}
			} else {
				p.toneBlks = 0
			}
		}
	case vfcTone:
		y = 0.7 * dsp.TxAmplitude * p.tone.Next()
	case vfcP2:
		y = p.tx2.Sample((*vfcP2Src)(p))
		if p.rx2.Sample(x) {
			p.rx2Symbol()
		}
	case vfcP3Tx, vfcP3Rx, vfcP4, vfcData:
		if p.txOn {
			y = p.tx.Sample((*vfcTrnSrc)(p))
		}
		// A short drop in data holds the receiver.
		p.rx.Hold = p.drop.Run(x, p.rate, p.rxp == vrData)
		if p.rx.Sample(x) {
			p.rxSymbol()
		}
		p.carrier.Run(p.rx.Power)
		p.carrierTick(p.carrier.On)
	}
	return y, r
}
