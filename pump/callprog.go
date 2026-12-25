// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
)

// Call progress: the caller's part between going off hook and the
// handshake of the modulation. A port of dsp/dp_callprog.cpp. It waits
// for a dial tone (on an analogue line with X2 and X4), dials in DTMF,
// sends the V.25 calling tone, and listens for a busy tone (X3 and X4),
// the special information tone, and the answer tone. On the answer
// tone it hands the call to the pump of the modulation (ChangeDP), with
// the tone in Runtime.AnswerTone. A ';' in the dial string gives Dialed
// and holds the line, silent, until the dial string grows.
//
// It leaves out pulse dialling (the line of a Go modem has no hook to
// break: DTMF, as the C++ pump does on such a line). With
// Runtime.V8bis it hands an initiating signal of V.8 bis to the V8bis
// pump.

// DialSettings are the settings of call progress (Config.Dial).
type DialSettings struct {
	// Number returns the dial string as it is now: it grows after a ';'
	// (ATD again). nil, or a network-dialled line: the network dials it.
	Number func() string
	// Analog tells that the modem dials the number (an analogue line).
	// Else the network dials it, up to a ';', and there is no dial tone.
	Analog bool
	// XCode is ATX: 2 and 4 wait for a dial tone (on an analogue line),
	// 3 and 4 report a busy tone.
	XCode int
	// DialToneWait is S6 in seconds: the wait for a dial tone, and the
	// wait before a blind dial (2.7 s at least).
	DialToneWait int
	// DTMFMs is S11: each DTMF digit and the gap after it (0: 95 ms).
	DTMFMs int
	// PauseS is S8: the pause of a ',' in seconds (0: 2).
	PauseS int
	// CallingTone sends the V.25 calling tone (1300 Hz) while it waits.
	CallingTone bool
	// Listen tells that the next pump listens for the answer itself (a
	// text telephone, Contact ID, SMS, K56flex, PEP, V.29 FastPOS): the
	// call goes to it at the end of the dialling.
	Listen bool
	// Next is the pump to hand the call to.
	Next ID
	// BusyTones are the cadences of the country's busy and congestion
	// tones (seconds on and off in turn): an on or off within 15 % or
	// 80 ms of a part of one is a part of a busy tone.
	BusyTones [][]float32
	// BusyBounds are the bounds of the busy cadence of the country's
	// parameters, ms: the least and the most on, the least and the
	// most off. They apply only when there are no BusyTones. With
	// neither, the bounds are 0.2 to 0.8 s.
	BusyBounds [4]int
	// BusyCycles is the cycles of the cadence that make a busy tone, 2
	// to 8 (else 4).
	BusyCycles int
}

// The states of call progress.
const (
	cpDialTone     = iota // the wait for a dial tone, or a blind dial
	cpDial                // dialling
	cpWaitDialTone        // W
	cpWaitQuiet           // @
	cpHold                // ;
	cpWaitAnswer          // the wait for the answer tone
	cpDone
)

// The detectors of call progress and their times.
const (
	cpBlockMs = 10
	cpBlindMs = 2700
	// the special information tone (E.180 6, Q.35): 950, 1400 and
	// 1800 Hz in order, each 200 to 450 ms, with gaps of 50 ms at most
	cpSitMinMs = 200
	cpSitMaxMs = 450
	cpSitGapMs = 50
	// a tone heard for 300 ms is an answer tone
	cpAnsMs = 300
	// the busy tone with no bounds of the country: on and off of 0.2
	// to 0.8 s, 4 cycles
	cpBusyMinMs = 200
	cpBusyMaxMs = 800
	cpBusyNeed  = 4
)

// cpTone is one tone detector on blocks.
type cpTone struct {
	g      dsp.Goertzel
	blocks int // blocks in a row with the tone on
}

// on counts a block in which the tone has half the power at least.
func (t *cpTone) on(bp, min float32) int {
	if t.g.Power > min && t.g.Power > 0.5*bp {
		t.blocks++
	} else {
		t.blocks = 0
	}
	return t.blocks
}

// callProgPump is call progress.
type callProgPump struct {
	Base
	set DialSettings

	// dialling
	dial                 string
	pos                  int
	dialOn               int
	digitLeft, pauseLeft int
	digitOn              bool
	dtmf                 dsp.DtmfGen
	dialed               bool // a ';' to report
	netDialed            bool // the network dialed: a ';' in it holds
	// @: the remote rang (0.5 s of sound), blocks of sound and of quiet
	rang                bool
	soundRun, quietRun  int
	needTone, busyOn    bool
	blindMs, dialWaitMs int

	// the detectors
	blockLen, blockN  int
	energy            float32
	dialTone          [4]cpTone // 330, 440, 425, 480 Hz
	ans2100, ans2225  cpTone
	usb1              cpTone // V.22's unscrambled ones, 2250 Hz
	fine2225          dsp.Goertzel
	fine2250          dsp.Goertzel
	sit               [3]cpTone
	sitTone, sitStep  int
	sitBlocks, sitGap int
	toneRun, toneGap  int // blocks of dial tone (gaps of 1 s at most), blocks since
	cptBP             dsp.Biquad
	energyHP          [2]dsp.Biquad
	cptEnergy         float32
	cptOn             bool
	cptRun            int
	busyCycles        int

	ct dsp.Osc // the calling tone

	// V.8 bis (Runtime.V8bis): an initiating signal hands the call to
	// the V8bis pump
	v8b v8bisSigRx
}

// init registers call progress.
func init() { Register(newCallProg, CallProg) }

// newCallProg makes call progress for a caller.
func newCallProg(cfg *Config) (Pump, error) {
	p := &callProgPump{}
	p.setup(cfg, "callprog")
	if cfg.Dial != nil {
		p.set = *cfg.Dial
	}
	p.rt.AnswerTone = AnsToneNone
	p.blockLen = p.ms(cpBlockMs)
	for k, f := range []float32{330, 440, 425, 480} {
		p.dialTone[k].g.Init(f, p.blockLen, p.rate)
	}
	p.ans2100.g.Init(2100, p.blockLen, p.rate)
	p.ans2225.g.Init(2225, p.blockLen, p.rate)
	p.usb1.g.Init(2250, p.blockLen, p.rate)
	for k, f := range []float32{950, 1400, 1800} {
		p.sit[k].g.Init(f, p.blockLen, p.rate)
	}
	p.sitTone = -1
	// (2225 Hz and 2250 Hz are too close for the blocks: 200 ms ones)
	p.fine2225.Init(2225, p.rate/5, p.rate)
	p.fine2250.Init(2250, p.rate/5, p.rate)
	p.cptBP.Bandpass(480, 1.2, p.rate)
	// (Butterworth, 4th order)
	p.energyHP[0].Highpass(200, 0.5412, p.rate)
	p.energyHP[1].Highpass(200, 1.3066, p.rate)
	p.dialOn = p.ms(95)
	if p.set.DTMFMs > 40 {
		p.dialOn = p.ms(p.set.DTMFMs)
	}
	// X2 and X4 wait for a dial tone, the others dial blindly; X3 and
	// X4 report a busy tone. A network-dialled line has no dial tone.
	x := p.set.XCode
	p.needTone = p.set.Analog && (x == 2 || x == 4)
	p.busyOn = x >= 3
	p.blindMs, p.dialWaitMs = cpBlindMs, max(p.set.DialToneWait, 2)*1000
	if p.set.DialToneWait > 2 {
		p.blindMs = p.set.DialToneWait * 1000
	}
	p.ct.SetFreq(1300, p.rate)
	if p.rt.V8bis {
		p.v8b.init(p.rate, v8bisPairInit)
	}
	if p.set.Analog && p.number() != "" || p.needTone {
		p.state = cpDialTone
	} else {
		p.state, p.netDialed = cpWaitAnswer, true
	}
	p.logf("create, dial %q (analogue line %v), X%d", p.number(), p.set.Analog, x)
	return p, nil
}

// number returns the dial string as it is now.
func (p *callProgPump) number() string {
	if p.set.Number == nil {
		return ""
	}
	return p.set.Number()
}

// Process runs a block of samples.
func (p *callProgPump) Process(in, out []int16) Status {
	if p.netDialed {
		// the network dialed the number up to a ';': held at once
		p.netDialed = false
		if i := strings.IndexByte(p.number(), ';'); i >= 0 {
			p.pos, p.dialed = i+1, true
			p.setState(cpHold)
		}
	}
	return p.loop(p, in, out)
}

// inData is true: call progress has its own time limits (none while it
// holds the line), and no carrier to watch.
func (p *callProgPump) inData() bool { return true }

// sample runs the detectors on a sample, then the state.
func (p *callProgPump) sample(x float32) (float32, Status) {
	for k := range p.dialTone {
		p.dialTone[k].g.Run(x)
	}
	p.ans2100.g.Run(x)
	p.ans2225.g.Run(x)
	p.usb1.g.Run(x)
	for k := range p.sit {
		p.sit[k].g.Run(x)
	}
	p.fine2225.Run(x)
	p.fine2250.Run(x)
	b := p.cptBP.Run(x)
	p.cptEnergy += b * b
	// (no tone of ours is under 200 Hz: hum and a ring signal beside
	// are not in the energy of the block)
	b = p.energyHP[1].Run(p.energyHP[0].Run(x))
	p.energy += b * b
	ret := OK
	if p.blockN++; p.blockN >= p.blockLen {
		p.blockN = 0
		if ret = p.block(); ret == ChangeDP {
			return 0, ret
		}
	}
	y := float32(0)
	switch p.state {
	case cpDialTone:
		// (blind: 2.7 s at least after off hook, TBR 21 4.8.1.1;
		// more with S6 over 2)
		switch {
		case p.toneRun*cpBlockMs >= 1000 || (!p.needTone && p.count >= p.ms(p.blindMs)):
			p.setState(cpDial)
		case p.needTone && p.count >= p.ms(p.dialWaitMs) &&
			// (a dial tone in a cadence that is heard: 2 s more)
			(p.toneRun == 0 || p.count >= p.ms(p.dialWaitMs+2000)) && ret == OK:
			p.logf("no dial tone")
			ret = NoDialtone
		}
	case cpDial:
		y = p.dialSample()
	case cpWaitDialTone:
		if p.toneRun*cpBlockMs >= 1000 {
			p.setState(cpDial)
		} else if p.count >= p.timeout && ret == OK {
			p.logf("no dial tone (W)")
			ret = NoDialtone
		}
	case cpWaitQuiet:
		if p.quietRun*cpBlockMs >= 5000 {
			p.setState(cpDial)
		} else if p.count >= p.timeout && ret == OK {
			p.logf("no quiet answer (@)")
			ret = NoAnswer
		}
	case cpHold:
		if p.dialed {
			if ret == OK {
				p.dialed = false
				ret = Dialed
			}
		} else if p.pos < len(p.number()) {
			p.setState(cpDial)
		}
	case cpWaitAnswer:
		// the initiating signal of V.8 bis (10.2.1): its pump answers
		// it, then hands over to the modulation
		if p.rt.V8bis && ret == OK {
			if sig := p.v8b.run(x); sig != SigNone {
				p.logf("V.8 bis %s", SigName(sig))
				p.rt.V8bisSig, p.rt.V8bisNext = sig, p.set.Next
				p.setState(cpDone)
				return 0, p.handOver(V8bis, false)
			}
		}
		if p.set.Listen && ret == OK {
			// (the next pump listens for its answer itself)
			p.setState(cpDone)
			return 0, p.handOver(p.set.Next, false)
		}
		if p.set.CallingTone && p.count >= p.ms(500) && p.count%p.ms(2500) < p.ms(600) {
			y = 0.5 * dsp.TxAmplitude * p.ct.Next()
		}
		if p.count >= p.timeout && ret == OK {
			p.logf("no answer")
			ret = NoAnswer
		}
	}
	return y, ret
}

// block decides a block of the detectors. It returns ChangeDP on the
// answer tone, SIT, Busy or OK.
func (p *callProgPump) block() Status {
	bp := p.energy / float32(p.blockLen)
	p.energy = 0
	const min = 150 * 150 / 2 // about -43 dBm0
	// dial tone: any of the usual tones, steady or in a cadence with
	// gaps of 1 s at most (Italy's)
	dt := float32(0)
	for k := range p.dialTone {
		dt += p.dialTone[k].g.Power
	}
	if dt > 0.6*bp && bp > min {
		p.toneRun, p.toneGap = p.toneRun+1, 0
	} else if p.toneGap++; p.toneGap*cpBlockMs > 1000 {
		p.toneRun = 0
	}
	// @: the remote rang (0.5 s of sound at least), then quiet
	if p.state == cpWaitQuiet {
		if bp > min {
			p.quietRun = 0
			if p.soundRun++; p.soundRun >= 500/cpBlockMs {
				p.rang = true
			}
		} else {
			p.soundRun = 0
			if p.rang {
				p.quietRun++
			}
		}
	}
	if p.state != cpWaitAnswer {
		return OK
	}
	if p.sitBlock(bp, min) {
		p.logf("special information tone")
		p.setState(cpDone)
		return SIT
	}
	// answer tones: 300 ms of 2100 Hz, 2225 Hz or V.22's unscrambled
	// ones (all three detectors run on each block)
	a, b, c := p.ans2100.on(bp, min), p.ans2225.on(bp, min), p.usb1.on(bp, min)
	if n := cpAnsMs / cpBlockMs; a >= n || b >= n || c >= n {
		p.rt.AnswerTone = AnsTone2100
		if b >= n && p.fine2225.Power > p.fine2250.Power {
			p.rt.AnswerTone = AnsTone2225
		}
		p.logf("answer tone %d detected", map[int]int{AnsTone2100: 2100, AnsTone2225: 2225}[p.rt.AnswerTone])
		p.setState(cpDone)
		return p.handOver(p.set.Next, false)
	}
	// busy: cpBusyNeed cycles of the cadence on and off
	on := p.cptEnergy/float32(p.blockLen) > min && p.cptEnergy > 0.5*float32(p.blockLen)*bp
	p.cptEnergy = 0
	if on == p.cptOn {
		p.cptRun++
		return OK
	}
	if p.busyPart(p.cptOn, p.cptRun*cpBlockMs) {
		if p.cptOn {
			p.busyCycles++
		}
	} else {
		p.busyCycles = 0
	}
	p.cptOn, p.cptRun = on, 1
	if p.busyOn && p.busyCycles >= p.busyNeed() {
		p.logf("busy")
		return Busy
	}
	return OK
}

// busyNeed returns the cycles of the cadence that make a busy tone.
func (p *callProgPump) busyNeed() int {
	if n := p.set.BusyCycles; n >= 2 && n <= 8 {
		return n
	}
	return cpBusyNeed
}

// busyPart tells that an on (or off) of ms is a part of a busy tone:
// near a part of the country's busy or congestion tone, or within the
// bounds.
//
//   - on: the part is on.
//   - ms: its length.
func (p *callProgPump) busyPart(on bool, ms int) bool {
	b := p.set.BusyBounds
	if len(p.set.BusyTones) == 0 {
		if b[1] <= 0 || b[3] <= 0 || b[0] > b[1] || b[2] > b[3] {
			return ms >= cpBusyMinMs && ms <= cpBusyMaxMs
		}
		// the country's bounds, two blocks wider either way
		lo, hi := b[0], b[1]
		if !on {
			lo, hi = b[2], b[3]
		}
		return ms >= lo-2*cpBlockMs && ms <= hi+2*cpBlockMs
	}
	k := map[bool]int{true: 0, false: 1}[on]
	for _, c := range p.set.BusyTones {
		for i := k; i < len(c); i += 2 {
			t := int(c[i]*1000 + 0.5)
			tol := max(t*15/100, 80)
			if ms >= t-tol && ms <= t+tol {
				return true
			}
		}
	}
	return false
}

// sitBlock follows the special information tone on a block. It tells
// that its third tone is complete after the first two in order.
func (p *callProgPump) sitBlock(bp, min float32) bool {
	now := -1
	for k := range p.sit {
		if t := p.sit[k].g.Power; t > min && t > 0.5*bp {
			now = k
		}
	}
	if now == p.sitTone && now >= 0 {
		p.sitBlocks++
	} else {
		// the tone that stopped: the next of the sequence, if its
		// length and the gap before it are right
		if p.sitTone >= 0 {
			ms := p.sitBlocks * cpBlockMs
			fits := ms >= cpSitMinMs && ms <= cpSitMaxMs
			switch {
			case fits && p.sitTone == p.sitStep && (p.sitStep == 0 || p.sitGap*cpBlockMs <= cpSitGapMs):
				p.sitStep++
			case fits && p.sitTone == 0:
				p.sitStep = 1
			default:
				p.sitStep = 0
			}
			p.sitGap = 0
		}
		if now < 0 && p.sitStep > 0 {
			if p.sitGap++; p.sitGap*cpBlockMs > cpSitGapMs {
				p.sitStep = 0
			}
		}
		p.sitTone, p.sitBlocks = now, 0
		if now >= 0 {
			p.sitBlocks = 1
		}
	}
	// (the third tone is complete when it is long enough: the
	// announcement follows it)
	return p.sitStep == 2 && p.sitTone == 2 && p.sitBlocks*cpBlockMs >= cpSitMinMs &&
		p.sitGap*cpBlockMs <= cpSitGapMs
}

// dialSample returns the next sample of the dialling: DTMF digits (S11
// on and off), ',' a pause of S8, 'W' the wait for a dial tone, '@' the
// wait for quiet, ';' the hold. Other characters (P and T among them)
// are skipped. At the end of the string it waits for the answer.
func (p *callProgPump) dialSample() float32 {
	for {
		if p.pauseLeft > 0 {
			p.pauseLeft--
			return 0
		}
		if p.digitLeft > 0 {
			p.digitLeft--
			if !p.digitOn {
				return 0
			}
			if p.digitLeft == 0 {
				p.digitOn, p.digitLeft = false, p.dialOn
			}
			return p.dtmf.Next()
		}
		s := p.number()
		if p.pos >= len(s) {
			p.setState(cpWaitAnswer)
			return 0
		}
		ch := s[p.pos]
		p.pos++
		switch ch {
		case ',':
			p.pauseLeft = max(p.set.PauseS, 0) * p.rate
			if p.set.PauseS <= 0 {
				p.pauseLeft = 2 * p.rate
			}
		case 'W', 'w':
			p.toneRun, p.toneGap = 0, 0
			p.setState(cpWaitDialTone)
			return 0
		case '@':
			p.rang, p.soundRun, p.quietRun = false, 0, 0
			p.setState(cpWaitQuiet)
			return 0
		case ';':
			p.dialed = true
			p.setState(cpHold)
			return 0
		default:
			if p.dtmf.Set(ch, p.rate, false) {
				p.digitOn, p.digitLeft = true, p.dialOn
			}
		}
	}
}
