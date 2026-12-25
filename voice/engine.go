// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package voice

import (
	"github.com/D-Modem/dmodem-go/cid"
	"github.com/D-Modem/dmodem-go/dsp"
)

// The engine of the voice mode (V.253), a port of Voice in
// dsp/dsp_glue.cpp of the C++ modem. It streams the samples of the
// line to and from the DTE in the format and at the rate of +VSM, with
// <DLE> shielding. It plays the tones of +VTS. It reports the events of
// the line to the DTE: DTMF, the call progress tones, the calling
// tones, and Type II caller ID.

// The octets of the shielding.
const (
	DLE = 0x10
	ETX = 0x03
	CAN = 0x18
)

// txAmplitude is the peak of a tone of +VTS (DSP_TX_AMPLITUDE).
const txAmplitude = 8000

// Cmd is a command to the engine.
type Cmd int

// The commands, as VOICE_CMD of the C++ modem.
const (
	CmdCommand Cmd = iota // back to the command state
	CmdRx                 // receive samples (+VRX)
	CmdTx                 // transmit samples (+VTX)
	CmdDuplex             // both (+VTR)
	CmdSpeaker            // the speaker (not used)
	CmdBeep               // a tone of +VTS
	CmdDTMF               // a DTMF digit of +VTS
	CmdAbort              // stop
)

// Status is what Process reports.
type Status int

// The statuses, as VOICE_STATUS of the C++ modem.
const (
	StatusNone    Status = iota
	StatusOK             // the command or the stream is over
	StatusError          // (not used by the engine)
	StatusConnect        // the stream starts
)

// The states of the stream, as bits.
const (
	stateCommand = 0
	stateRx      = 1
	stateTx      = 2
	stateDuplex  = stateRx | stateTx
)

// Settings are the settings of the voice mode that the engine reads
// (voice_info of the C++ modem).
type Settings struct {
	CML      int  // +VSM: the format (Formats)
	Rate     int  // +VSM: the rate of the DTE's samples
	DTMF     byte // the DTMF digit of CmdDTMF
	Tone1    int  // the frequencies of CmdBeep in Hz (0: none)
	Tone2    int
	ToneTime int // the time of a tone in 10 ms
	CID      int // #CID, +VCID: Type II caller ID on the call when not 0, its format
	// RingAfter (+VRA, 100 ms) and RingNever (+VRN, s) are the timers
	// of a voice dial's ringing tone (V.253 10.2.5, 10.2.6). The modem
	// reads them, not the engine.
	RingAfter int
	RingNever int
	Digital   bool // the levels of DTMF on a digital line
}

// Tones are the call progress tones that the engine heard (VOICE_tones
// of the C++ modem).
type Tones struct {
	Rings   int  // the rings of a ringing tone
	Ringing bool // a ring sounds now
	QuietMs int  // the ms since a ring sounded last (since the start if none did)
	Busy    int  // the busy cadences
	Ans2100 int  // the answer tones of 2100 Hz
	Ans2225 int  // the answer tones of 2225 Hz
	CNG     int  // the bursts of a fax machine's CNG (1100 Hz)
	CT      int  // the bursts of the V.25 calling tone (1300 Hz)
}

// DTE is the side of the DTE that the engine reads from.
type DTE interface {
	// Next returns the next octet from the DTE, and false when
	// there is none now.
	Next() (byte, bool)
}

// Engine is the voice engine of one line.
type Engine struct {
	rate    int
	set     *Settings
	state   int
	pending Status
	// The DTE's format both ways, and its rate (+VSM).
	tx, rx Codec
	vsr    int
	// Resampling between rate and vsr: the DTE's samples, the next
	// decoded ones that wait; the last sample of the line, and where
	// the next sample of the DTE falls after it, in samples of the line.
	txPos          float64
	txPrev, txCur  float32
	txMore         [MaxSamples]int16
	txNMore, txNxt int
	rxT            float64
	rxPrev         float32
	// The octets to the DTE of this Process.
	out   []byte
	dle   bool
	txEnd bool
	// The tones of +VTS.
	toneLeft     int
	t1, t2       dsp.Osc
	tone1, tone2 bool
	dtmf         dsp.DtmfGen
	toneDTMF     bool
	// DTMF on the line: the detector, the samples since the digit was
	// last reported, and whether it is held off (our own tone plays).
	rxDTMF    dsp.DtmfDetect
	dtmfSince int
	dtmfHeld  bool
	// The call progress tones on the line, and what was reported.
	cpt       dsp.CallToneDetect
	ringsTold int
	busyTold  int
	ansTold   [2]int
	// The calling tones (a fax machine's CNG, V.25's CT), each reported
	// 4 s apart at least (V.253 7.3, events 6 and 7).
	ct      [2]dsp.CngDetect
	ctTold  [2]int
	ctSince [2]int
	// Type II caller ID (GR-30's: the caller of a call waiting, on the
	// call): the CPE alerting signal (2130 + 2750 Hz, 80 ms) in blocks
	// of 10 ms, the blocks of it in a row; our DTMF A for 60 ms, the
	// samples of it left; then the caller ID receiver for 1 s, the
	// samples left. The audio of the line to the DTE is silent while
	// these run.
	cas       [2]dsp.Goertzel
	casEnergy float32
	casBlocks int
	ack       dsp.DtmfGen
	ackLeft   int
	cid2      *cid.Receiver
	cid2Left  int
	one       [1]int16 // the sample for cid2
}

// NewEngine returns an engine in the command state. Its first Process
// gives StatusOK: the OK of AT+VLS=1, which takes the line.
//
//   - rate: the sample rate of the line.
//   - set: the settings of the voice mode, which the engine reads when
//     it needs them. They must not change during a Process.
func NewEngine(rate int, set *Settings) *Engine {
	e := &Engine{rate: rate, set: set, pending: StatusOK}
	e.setFormat()
	e.rxDTMF.Init(rate, 205)
	e.cpt.Init(rate)
	e.cas[0].Init(2130, rate/100, rate)
	e.cas[1].Init(2750, rate/100, rate)
	for k, f := range []int{1100, 1300} {
		e.ct[k].Init(rate, f)
		e.ctSince[k] = 4 * rate
	}
	return e
}

// Command runs a +V command: a stream (CONNECT with the next Process),
// a beep or a DTMF tone of Settings.ToneTime (OK when it is over), or
// the end of a stream (OK). It returns false for an unknown command.
//
//   - cmd: the command.
func (e *Engine) Command(cmd Cmd) bool {
	switch cmd {
	case CmdRx, CmdTx, CmdDuplex:
		e.state = map[Cmd]int{CmdRx: stateRx, CmdTx: stateTx, CmdDuplex: stateDuplex}[cmd]
		e.dle, e.txEnd = false, false
		e.setFormat()
		e.pending = StatusConnect
	case CmdBeep, CmdDTMF:
		e.toneLeft = e.set.ToneTime * e.rate / 100
		e.toneDTMF = cmd == CmdDTMF
		if e.toneDTMF {
			if !e.dtmf.Set(e.set.DTMF, e.rate, e.set.Digital) {
				e.toneLeft = 0
			}
		} else {
			e.t1.SetFreq(float32(e.set.Tone1), e.rate)
			e.t2.SetFreq(float32(e.set.Tone2), e.rate)
			e.tone1, e.tone2 = e.set.Tone1 != 0, e.set.Tone2 != 0
		}
		if e.toneLeft == 0 {
			e.pending = StatusOK
		}
	case CmdAbort, CmdCommand:
		e.state, e.toneLeft, e.pending = stateCommand, 0, StatusOK
	default:
		return false
	}
	return true
}

// Tones returns the call progress tones that the engine heard.
func (e *Engine) Tones() Tones {
	d := &e.cpt
	return Tones{Rings: d.Rings, Ringing: d.Ringing, QuietMs: d.QuietMs(), Busy: d.Busy,
		Ans2100: d.Answer[0], Ans2225: d.Answer[1], CNG: e.ct[0].Bursts, CT: e.ct[1].Bursts}
}

// Streaming tells whether a stream runs.
func (e *Engine) Streaming() bool { return e.state != stateCommand }

// setFormat sets the DTE's format and rate from +VSM (8-bit unsigned at
// 8000 Hz when the engine does not have the format), and starts the
// coders and the resamplers again.
func (e *Engine) setFormat() {
	f := FormatOf(e.set.CML)
	c := Unsigned8
	if f != nil {
		c = f.Coding
	}
	e.vsr = 8000
	if f != nil && RunsAt(e.set.CML, e.set.Rate) {
		e.vsr = e.set.Rate
	}
	e.tx.Reset(c)
	e.rx.Reset(c)
	e.txPos, e.txPrev, e.txCur = 0, 0, 0
	e.txNMore, e.txNxt = 0, 0
	e.rxT, e.rxPrev = 1, 0
}

// txSample returns the next sample from the DTE, decoded from the format
// of +VSM, and true; or false when there is none (now or any more). It
// takes out the <DLE> codes: <DLE><DLE> is an octet 0x10. In the
// transmit state <DLE><ETX>, <DLE>! and <DLE><CAN> end the stream; in
// the duplex state <DLE>^ does, and the others are passed over (V.253
// 10.1.4.1).
func (e *Engine) txSample(dte DTE) (float32, bool) {
	if e.txNxt < e.txNMore {
		e.txNxt++
		return float32(e.txMore[e.txNxt-1]), true
	}
	for !e.txEnd {
		c, ok := dte.Next()
		if !ok {
			break
		}
		if e.dle {
			e.dle = false
			if c != DLE {
				if e.state == stateDuplex && c == '^' || e.state != stateDuplex && (c == ETX || c == '!' || c == CAN) {
					e.txEnd = true
					break
				}
				continue
			}
		} else if c == DLE {
			e.dle = true
			continue
		}
		e.txNMore, e.txNxt = e.tx.Decode(c, e.txMore[:]), 0
		if e.txNMore > 0 {
			e.txNxt = 1
			return float32(e.txMore[0]), true
		}
	}
	return 0, false
}

// txDone ends the DTE's stream: the transmit state goes back to the
// command state; the duplex state too, its samples to the DTE ended
// with <DLE><ETX>. OK is due.
func (e *Engine) txDone() {
	if e.state == stateDuplex {
		e.out = append(e.out, DLE, ETX)
	}
	e.state, e.pending = stateCommand, StatusOK
}

// type2 runs Type II caller ID (with Settings.CID on) on the sample x
// of the line: 60 ms or more of the CPE alerting signal, then its end,
// starts our acknowledgement (DTMF A, GR-30's for a CPE without ADSI),
// then the caller ID receiver, whose report is a <DLE>X packet. It
// returns the sample of our acknowledgement, 0 when none.
func (e *Engine) type2(x int16) float32 {
	if e.ackLeft > 0 {
		y := e.ack.Next()
		if e.ackLeft--; e.ackLeft == 0 {
			format := e.set.CID
			if format == 0 {
				format = 1
			}
			e.cid2, e.cid2Left = cid.NewReceiver(e.rate, format, true), e.rate
		}
		return y
	}
	if e.cid2 != nil {
		e.one[0] = x
		text, ok := e.cid2.Process(e.one[:])
		if ok {
			e.out = append(e.out, text...)
		}
		if e.cid2Left--; ok || e.cid2Left <= 0 {
			e.cid2 = nil
		}
		return 0
	}
	if e.set.CID == 0 {
		return 0
	}
	f := float32(x)
	e.casEnergy += f * f
	e.cas[1].Run(f)
	if !e.cas[0].Run(f) {
		return 0
	}
	ms := e.casEnergy / float32(e.cas[0].Len)
	e.casEnergy = 0
	p0, p1 := e.cas[0].Power, e.cas[1].Power
	if ms > 30000 && p0+p1 > 0.6*ms && p0 > 0.2*ms && p1 > 0.2*ms {
		e.casBlocks++
		return 0
	}
	if e.casBlocks >= 6 {
		e.ack.Set('A', e.rate, false)
		e.ackLeft = e.rate * 60 / 1000
	}
	e.casBlocks = 0
	return 0
}

// report adds the event <DLE>c for the DTE.
func (e *Engine) report(c byte) { e.out = append(e.out, DLE, c) }

// toDTE adds a sample for the DTE in its format, <DLE> doubled.
func (e *Engine) toDTE(y float32) {
	var b [2]byte
	n := e.rx.Encode(clip16(y), b[:])
	for _, c := range b[:n] {
		e.out = append(e.out, c)
		if c == DLE {
			e.out = append(e.out, DLE)
		}
	}
}

// clip16 returns y held to 16 bits, truncated (dsp_clip16).
func clip16(y float32) int16 {
	switch {
	case y > 32767:
		return 32767
	case y < -32768:
		return -32768
	}
	return int16(y)
}

// Process runs the samples both ways. Out has a tone of ours, or the
// DTE's samples (interpolated from its rate). In goes to the DTE in the
// format and at the rate of +VSM, <DLE> doubled. In the receive state,
// any octet from the DTE ends the stream with <DLE><ETX>.
//
// In all states it reports these events of the line (V.253 7.5):
//
//   - DTMF: <DLE><digit> when a digit comes on, and each 70 ms while
//     it lasts; <DLE>~ when it goes. The audio to the DTE is silent
//     from the report on (7.6, method 2). Not while a tone of ours
//     plays.
//   - The rings of a ringing tone (<DLE>r, as one comes on), busy
//     cadences (<DLE>b), answer tones (<DLE>a for 2100 Hz, <DLE>f for
//     2225 Hz). The line is quiet for these while a tone of ours plays.
//   - Calling tones: a fax machine's CNG (<DLE>c) and V.25's 1300 Hz
//     (<DLE>e), each burst when it ends, 4 s apart at least.
//
// It returns the octets for the DTE (valid until the next Process) and
// the status that is due.
//
//   - in, out: the samples of the line, the same length.
//   - dte: the DTE's octets.
func (e *Engine) Process(in, out []int16, dte DTE) ([]byte, Status) {
	step := float64(e.vsr) / float64(e.rate)
	rxStep := float64(e.rate) / float64(e.vsr)
	repeat := e.rate * 70 / 1000
	e.out = e.out[:0]

	for i, xs := range in {
		var y float32
		xIn := xs
		switch {
		case e.toneLeft > 0:
			// A frequency of 0 is no tone: [0,0,d] is silence.
			switch {
			case e.toneDTMF:
				y = e.dtmf.Next()
			case e.tone1 && e.tone2:
				y = 0.5 * txAmplitude * (e.t1.Next() + e.t2.Next())
			case e.tone1:
				y = txAmplitude * e.t1.Next()
			case e.tone2:
				y = txAmplitude * e.t2.Next()
			}
			if e.toneLeft--; e.toneLeft == 0 {
				e.pending = StatusOK
			}
		case e.state&stateTx != 0 && !e.txEnd:
			// Linear interpolation from vsr.
			for e.txPos += step; e.txPos >= 1; {
				e.txPos--
				e.txPrev = e.txCur
				if x, ok := e.txSample(dte); ok {
					e.txCur = x
				} else if e.txEnd {
					e.txDone()
					break
				} else {
					// an underrun: silence (V.253's event 23)
					e.txCur = 0
				}
			}
			y = e.txPrev + float32(e.txPos)*(e.txCur-e.txPrev)
		}
		// Type II caller ID: our acknowledgement out, the audio of the
		// line to the DTE silent while it runs.
		was := e.ackLeft > 0 || e.cid2 != nil
		if a := e.type2(xs); was || e.ackLeft > 0 || e.cid2 != nil {
			y, xIn = a, 0
		}
		out[i] = clip16(y)
		e.events(xIn, repeat)

		// The samples after the CONNECT, which the modem writes when
		// this returns.
		if e.state&stateRx != 0 && e.pending != StatusConnect {
			// The DTE's samples between the last sample of the line
			// and this one, interpolated (this one's own at rxT 1).
			cur := float32(xIn)
			if e.rxDTMF.Key != 0 {
				cur = 0
			}
			for ; e.rxT <= 1+1e-9; e.rxT += rxStep {
				e.toDTE(e.rxPrev + float32(e.rxT)*(cur-e.rxPrev))
			}
			e.rxT--
			e.rxPrev = cur
		}
	}

	// Any octet from the DTE ends the receive state.
	if e.state == stateRx {
		if _, ok := dte.Next(); ok {
			e.out = append(e.out, DLE, ETX)
			e.state, e.pending = stateCommand, StatusOK
		}
	}
	st := e.pending
	e.pending = StatusNone
	return e.out, st
}

// events runs the detectors of the events on one sample of the line,
// and reports what they find.
//
//   - x: the sample of the line (0 while Type II caller ID runs).
//   - repeat: the samples between the reports of a DTMF digit.
func (e *Engine) events(x int16, repeat int) {
	heard := float32(x)
	if e.toneLeft > 0 {
		heard = 0
	}
	e.cpt.Sample(heard)
	if e.cpt.Rings != e.ringsTold {
		e.ringsTold = e.cpt.Rings
		e.report('r')
	}
	if e.cpt.Busy != e.busyTold {
		e.busyTold = e.cpt.Busy
		e.report('b')
	}
	for k, c := range [2]byte{'a', 'f'} {
		if e.cpt.Answer[k] != e.ansTold[k] {
			e.ansTold[k] = e.cpt.Answer[k]
			e.report(c)
		}
	}
	for k, c := range [2]byte{'c', 'e'} {
		e.ct[k].Sample(heard)
		e.ctSince[k]++
		if e.ct[k].Bursts == e.ctTold[k] {
			continue
		}
		e.ctTold[k] = e.ct[k].Bursts
		if e.ctSince[k] < 4*e.rate {
			continue
		}
		e.ctSince[k] = 0
		e.report(c)
	}

	if e.toneLeft > 0 {
		if !e.dtmfHeld {
			if e.rxDTMF.Key != 0 {
				e.report('~')
			}
			e.rxDTMF.Init(e.rate, 205)
			e.dtmfHeld = true
		}
		return
	}
	e.dtmfHeld = false
	switch e.rxDTMF.Sample(float32(x)) {
	case dsp.DtmfOn:
		e.report(e.rxDTMF.Key)
		e.dtmfSince = 0
	case dsp.DtmfOff:
		e.report('~')
	default:
		if e.rxDTMF.Key != 0 {
			if e.dtmfSince++; e.dtmfSince >= repeat {
				e.report(e.rxDTMF.Key)
				e.dtmfSince = 0
			}
		}
	}
}
