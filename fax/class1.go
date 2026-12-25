// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/t38"
)

// Class 1 (T.31) gives the fax modulations to the DTE: the fax software
// on the DTE runs T.30 itself, with the commands +FTH, +FRH, +FTM, +FRM,
// +FTS and +FRS. Class1 is a port of dsp/fax_class1.cpp: the audio
// part here, the T.38 part in class1t38.go, class 1.0 (V.34
// half-duplex) in class1v34.go.
//
// After dialing, the engine works as if AT+FRH=3 came. After answering,
// it sends CED and then works as if AT+FTH=3 came. The data from and to
// the DTE has its DLE characters doubled and ends with DLE ETX. The HDLC
// frames go to the DTE with their two FCS octets.

// The characters of the DTE data.
const (
	dle = 0x10
	etx = 0x03
)

// Class1Status is a result of the engine for the DTE.
type Class1Status int

// The results.
const (
	C1None       Class1Status = iota
	C1OK                      // OK: the command is over
	C1Connect                 // CONNECT: the data follows
	C1NoCarrier               // NO CARRIER: the carrier went
	C1FrameError              // ERROR: a bad frame, or the DTE too slow; the call stays
	C1FCError                 // +FCERROR: a different signal came (T.31 8.4.1)
)

// String returns the result code of a status.
func (s Class1Status) String() string {
	return [...]string{"", "OK", "CONNECT", "NO CARRIER", "ERROR", "+FCERROR"}[s]
}

// Class1Cmd is a class 1 command.
type Class1Cmd int

// The commands.
const (
	CmdFTS Class1Cmd = iota // stop sending, wait (param: 10 ms units)
	CmdFRS                  // wait for silence (param: 10 ms units)
	CmdFTH                  // send HDLC (param: 3, V.21)
	CmdFRH                  // receive HDLC (param: 3, V.21)
	CmdFTM                  // send data (param: the modulation code)
	CmdFRM                  // receive data (param: the modulation code)
	CmdFAR                  // adaptive reception (param: 0 or 1)
)

// Class1DTE is the DTE side of the engine.
type Class1DTE interface {
	// NextByte returns the next byte from the DTE, false when there is
	// none now. The engine takes nothing after the end of its data, so
	// the next command stays for the command interpreter.
	NextByte() (byte, bool)
	// WriteDTE takes bytes for the DTE.
	WriteDTE(b []byte)
}

// The limits of the engine.
const (
	c1HdlcMax = 260   // address, control, FIF and FCS
	c1Frames  = 8     // received V.21 frames in the queue
	c1TxBuf   = 16384 // +FTM data from the DTE
	c1RxOut   = 4096  // data for the DTE before a flush
	// dteWaitMs: +FTH after its CONNECT, +FTM with its buffer empty: so
	// long without the DTE's data, then ERROR (T.31 8.3.3, 8.3.5).
	dteWaitMs = 5000
	// frhOtherMs: +FRH: so long a V.21 carrier with no two flags in a
	// row (a fast modulation in V.21's band), then +FCERROR.
	frhOtherMs = 500
	// frmV21Flags: +FRM: so many flags in a row on V.21 before the
	// training, then +FCERROR, or +FRH:3 with +FAR=1 (T.31 8.3.4).
	frmV21Flags = 3
	cedEndMs    = ansSilenceMs + cedMs + ansGapMs
)

// The states of the engine.
type c1State int

const (
	c1Idle c1State = iota // command mode
	c1CED
	c1FTH
	c1FRH
	c1FTM
	c1FRM
	c1FTS
	c1FRS
	c1V8  // class 1.0: V.8 and V.34's start-up
	c1V34 // class 1.0: V.34's data mode
)

// rxFrame is a received V.21 frame with its FCS.
type rxFrame struct {
	data []byte
	ok   bool
}

// Class1 is the class 1 fax engine of one call.
type Class1 struct {
	dte      Class1DTE
	rate     int
	caller   bool
	state    c1State
	count    int // samples in the state
	duration int // +FTS, +FRS: in samples
	status   []Class1Status

	// the transmitter
	tx      Tx
	txOn    bool
	txMod   Mod
	txShort bool
	htx     HdlcTx

	// from the DTE
	dleSeen bool
	eod     bool   // DLE ETX came (+FTM)
	buf     []byte // +FTM data
	cur     byte   // +FTM: the octet going out
	nbits   int
	hframe  []byte // +FTH: the frame being built
	hready  bool   // it is whole
	dteIdle int    // samples without the DTE's data
	ftmData bool   // +FTM's first data came

	// the receiver
	rx        Rx
	rxOn      bool
	rxMod     Mod
	mem       Memory // for V.17 short trains
	rxTrained bool
	rxQuiet   int
	inPower   float32
	vrx       Rx // +FRM: V.21 too, for its flags, until the training
	vrxOn     bool
	far       bool // +FAR=1

	cng int // the caller's CNG in its first +FRH: samples into it, -1 off

	hrx          HdlcRx
	rflags       int // flags with the carrier on
	flagRun      int // flags in a row
	v21NoFlag    int
	frames       []rxFrame
	frhConnected bool

	rbyte, rbitn int
	out          []byte // for the DTE

	t38 c1T38 // the line is T.38
	v34 c1Hdx // class 1.0: the line is V.34 half-duplex
}

// NewClass1 makes the engine for a call that is up.
//
//   - caller: the engine dialed (it receives the DIS), else it answered
//     (it sends CED).
//   - rate: the sample rate.
//   - dte: the DTE side.
//   - cng: the caller sends CNG until the answerer's flags come.
func NewClass1(caller bool, rate int, dte Class1DTE, cng bool) *Class1 {
	c := &Class1{dte: dte, rate: rate, caller: caller, cng: -1}
	c.t38.lastInd = -1
	c.htx.Next = c.hdlcNext
	c.hrx.Init(c1HdlcMax, c.hdlcFrame)
	if caller {
		c.beginFRH()
		if cng {
			c.cng = 0
		}
	} else {
		c.setState(c1CED)
	}
	return c
}

// ms returns the samples of ms milliseconds.
func (c *Class1) ms(ms int) int { return ms * c.rate / 1000 }

// report queues a result for Process (4 at most).
func (c *Class1) report(s Class1Status) {
	if len(c.status) < 4 {
		c.status = append(c.status, s)
	}
}

// connectFirst tells that a CONNECT waits: the data after it waits too.
func (c *Class1) connectFirst() bool {
	return len(c.status) > 0 && c.status[0] == C1Connect
}

// flush gives the DTE the data for it.
func (c *Class1) flush() {
	if len(c.out) > 0 {
		c.dte.WriteDTE(c.out)
		c.out = c.out[:0]
	}
}

// outByte adds a byte for the DTE, a DLE doubled.
func (c *Class1) outByte(b byte) {
	if len(c.out) >= c1RxOut {
		c.flush()
	}
	if b == dle {
		c.out = append(c.out, dle)
	}
	c.out = append(c.out, b)
}

// outEnd adds DLE ETX, the end of the data, and flushes (but not
// before a CONNECT that waits).
func (c *Class1) outEnd() {
	c.out = append(c.out, dle, etx)
	if !c.connectFirst() {
		c.flush()
	}
}

// stopRx stops the receiver, its V.17 equalizer kept for a later short
// train (T.38: no more V.21 frames are taken).
func (c *Class1) stopRx() {
	if c.rxOn {
		c.rx.Save(&c.mem)
	}
	c.rxOn, c.rxTrained, c.vrxOn = false, false, false
	c.t38.rxV21 = false
}

// stopTx stops the transmitter (T.38: no-signal).
func (c *Class1) stopTx() {
	c.txOn = false
	if c.t38.on {
		c.t38TxStop()
	}
}

// fthClose ends the frames of +FTH.
func (c *Class1) fthClose() {
	if c.t38.on {
		c.t38.close = true
	} else {
		c.htx.Close()
	}
}

// fthClosing tells that the frames of +FTH are over.
func (c *Class1) fthClosing() bool {
	if c.t38.on {
		return c.t38.close
	}
	return c.htx.Closing()
}

// queueFrame adds a received V.21 frame to the queue, unless it is
// full.
func (c *Class1) queueFrame(d []byte, ok bool) {
	if len(c.frames) >= c1Frames-1 {
		return
	}
	c.frames = append(c.frames, rxFrame{data: append([]byte(nil), d...), ok: ok})
}

// hdlcNext gives the HDLC transmitter the DTE's next frame for +FTH.
// A frame with the final bit closes the transmission; another lets the
// DTE send the next one (CONNECT).
func (c *Class1) hdlcNext(buf []byte) int {
	if c.v34.hdx != nil {
		return c.v34CCNext(buf)
	}
	if !c.hready {
		return 0
	}
	n := copy(buf, c.hframe)
	c.hready = false
	c.hframe = c.hframe[:0]
	if n >= 2 && buf[1]&0x10 != 0 {
		c.htx.Close()
	} else {
		c.report(C1Connect)
	}
	return n
}

// hdlcFrame takes what came before a flag on V.21: into the queue
// when whole octets, at least 4, with its FCS checked.
func (c *Class1) hdlcFrame(d []byte, whole bool) {
	if c.v34.on {
		// class 1.0: the control channel's frames to the DTE
		c.v34Frame(d, whole)
		return
	}
	c.rflags++
	if whole && len(d) == 0 {
		c.flagRun++
	} else {
		c.flagRun = 0
	}
	// (+FRM's V.21 receiver looks for the flags only)
	if !whole || len(d) < 4 || c.state == c1FRM {
		return
	}
	c.queueFrame(d, link.FCS16(d) == link.FCS16Good)
}

// ftmBit gives +FTM's transmitter the DTE's bits, the lowest first:
// ones until the first data, zeros when the DTE falls behind, BitEnd
// after DLE ETX.
func (c *Class1) ftmBit() int {
	if c.nbits == 0 {
		if len(c.buf) == 0 {
			if c.eod {
				return BitEnd
			}
			if c.ftmData {
				return 0
			}
			return 1
		}
		c.ftmData = true
		c.cur = c.buf[0]
		c.buf = c.buf[1:]
		c.nbits = 8
	}
	bit := int(c.cur & 1)
	c.cur >>= 1
	c.nbits--
	return bit
}

// frmBit takes +FRM's received bits for the DTE, the first of an
// octet lowest.
func (c *Class1) frmBit(bit int) {
	if c.state != c1FRM {
		return
	}
	c.rbyte |= (bit & 1) << c.rbitn
	if c.rbitn++; c.rbitn == 8 {
		c.outByte(byte(c.rbyte))
		c.rbyte, c.rbitn = 0, 0
	}
}

// readDTE takes the DTE's data for +FTM and +FTH, without the DLE
// codes. Nothing after DLE ETX is taken. +FTH: an empty frame ends the
// transmission (OK); a frame longer than the limit loses the rest.
func (c *Class1) readDTE() {
	if c.eod {
		return
	}
	for {
		if c.state == c1FTM && len(c.buf) >= c1TxBuf || c.state == c1FTH && (c.hready || c.fthClosing()) {
			return
		}
		b, ok := c.dte.NextByte()
		if !ok {
			return
		}
		if c.dleSeen {
			c.dleSeen = false
			if b == etx {
				switch {
				case c.state == c1FTM:
					c.eod = true
				case len(c.hframe) > 0:
					c.hready = true
				default:
					c.fthClose()
				}
				return
			}
			if b != dle {
				continue
			}
		} else if b == dle {
			c.dleSeen = true
			continue
		}
		if c.state == c1FTM {
			c.buf = append(c.buf, b)
		} else if len(c.hframe) < c1HdlcMax-2 {
			c.hframe = append(c.hframe, b)
		}
	}
}

// startTx starts the transmitter (the receiver stops).
func (c *Class1) startTx(m Mod, shortTrain bool, getBit func() int) {
	c.stopRx()
	c.txMod, c.txShort = m, shortTrain
	c.eod, c.dleSeen = false, false
	if c.t38.on {
		kind := c1tFast
		if m == ModV21 {
			kind = c1tV21
		}
		c.t38TxStart(kind, m, !shortTrain)
		return
	}
	c.tx.Init(m, shortTrain, c.rate, getBit)
	c.txOn = true
}

// startRx starts the receiver; a V.17 short train uses the last long
// one. On T.38 the packets bring the bits.
func (c *Class1) startRx(m Mod, shortTrain bool, putBit func(int)) {
	c.stopRx()
	c.rxMod, c.rxTrained = m, false
	if c.t38.on {
		c.t38.rxV21 = m == ModV21
		return
	}
	c.rx.Init(m, shortTrain, c.rate, putBit, &c.mem)
	c.rxOn = true
}

// setState goes to state s, its count from 0.
func (c *Class1) setState(s c1State) {
	c.state, c.count, c.dteIdle = s, 0, 0
	if s != c1FRM {
		c.t38.tcfBits = 0 // (no TCF made here)
	}
}

// fthWaiting tells that +FTH waits for the DTE's next frame (on T.38
// none goes out: the time of the final frame is not the DTE's).
func (c *Class1) fthWaiting() bool {
	return len(c.hframe) == 0 && !c.hready && !c.dleSeen && !c.fthClosing() &&
		!(c.t38.on && c.t38.hpos >= 0)
}

// dteTimeout ends +FTH or +FTM when the DTE sent nothing for too long:
// the carrier off, ERROR (T.31 8.3.3, 8.3.5 c).
func (c *Class1) dteTimeout() {
	c.stopTx()
	c.buf, c.nbits = c.buf[:0], 0
	c.hframe, c.hready = c.hframe[:0], false
	c.setState(c1Idle)
	c.report(C1FrameError)
}

// beginFTH starts +FTH=3: 1 s of flags, CONNECT at once.
func (c *Class1) beginFTH() {
	c.stopTx()
	c.setState(c1FTH)
	c.hframe, c.hready = c.hframe[:0], false
	c.htx.Start(c1HdlcMax-2, 300, 16)
	c.startTx(ModV21, false, c.htx.Bit)
	c.report(C1Connect)
}

// beginFRH starts +FRH=3: CONNECT once flags come with a carrier.
func (c *Class1) beginFRH() {
	c.stopTx()
	c.setState(c1FRH)
	c.frhConnected = false
	c.v21NoFlag = 0
	c.listenV21()
}

// listenV21 receives V.21 channel 2, its frames queued for +FRH. A V.21
// receiver that runs is kept (frames may be in the queue).
func (c *Class1) listenV21() {
	if c.t38.on {
		c.rxMod = ModV21
		c.t38.rxV21 = true
	} else if !c.rxOn || c.rxMod != ModV21 {
		c.startRx(ModV21, false, c.hrx.Bit)
		c.hrx.Reset()
		c.rflags, c.flagRun = 0, 0
	}
}

// beginFTM starts +FTM: CONNECT at once.
func (c *Class1) beginFTM(m Mod, shortTrain bool) {
	c.stopTx()
	c.setState(c1FTM)
	c.buf, c.nbits, c.ftmData = c.buf[:0], 0, false
	c.startTx(m, shortTrain, c.ftmBit)
	c.report(C1Connect)
}

// beginFRM starts +FRM: CONNECT once trained (T.38: its first data).
func (c *Class1) beginFRM(m Mod, shortTrain bool) {
	c.stopTx()
	c.setState(c1FRM)
	c.rbyte, c.rbitn = 0, 0
	c.frmListen(m, shortTrain)
	// T.38 with local TCF (method 1, T.38 clause 8): the +FRM after a
	// DCS is its TCF, which no packet brings. The engine makes it, as a
	// gateway makes it for its fax machine.
	if c.t38.on && c.t38.localTCF && c.t38.dcsIn {
		c.t38.tcfWait = c.ms(c1TrainMs(m, true))
		c.t38.tcfBits = m.Bps() * 3 / 2
		c.t38.tcfAcc = 0
	}
	c.t38.dcsIn = false
}

// frmListen starts the receivers of +FRM: m's, and V.21 channel 2's
// for its flags until the training (T.31 8.3.4: a different signal).
// T.38: the V.21 frames are taken too, for the +FRH after a +FCERROR.
func (c *Class1) frmListen(m Mod, shortTrain bool) {
	c.startRx(m, shortTrain, c.frmBit)
	if c.t38.on {
		c.t38.rxV21 = true
		return
	}
	c.vrx.Init(ModV21, false, c.rate, c.hrx.Bit, nil)
	c.vrxOn = true
	c.hrx.Reset()
	c.rflags, c.flagRun = 0, 0
}

// frmV21 takes V.21's preamble while +FRM waits: the fast receiver off,
// V.21's kept for the +FRH=3 that follows. +FAR=0: +FCERROR. +FAR=1:
// +FRH:3, then an implied +FRH=3 (T.31 8.5.1).
func (c *Class1) frmV21() {
	if c.t38.on {
		c.stopRx()
		c.t38.rxV21 = true
	} else {
		c.rx, c.vrx = c.vrx, Rx{}
		c.vrxOn, c.rxOn = false, true
	}
	c.rxMod, c.rxTrained = ModV21, false
	if c.far {
		c.out = append(c.out, "\r\n+FRH:3\r\n"...)
		c.flush()
		c.setState(c1FRH)
		c.frhConnected = false
		c.v21NoFlag = 0
		return
	}
	c.setState(c1Idle)
	c.report(C1FCError)
}

// otherSignal ends +FRM or +FRH on a different signal: +FCERROR.
// +FRH's V.21 receiver goes on.
func (c *Class1) otherSignal() {
	if c.state == c1FRM {
		c.stopRx()
	}
	c.setState(c1Idle)
	c.report(C1FCError)
}

// Command runs a class 1 command. It returns 1 when it started (the
// results come from Process; the DTE's bytes are the engine's until
// then), 0 when it is done (OK), -1 for ERROR.
//
//   - cmd: the command.
//   - param: the T.31 modulation code, 3 for HDLC, the time in 10 ms
//     for +FTS and +FRS, or +FAR's value.
func (c *Class1) Command(cmd Class1Cmd, param int) int {
	switch cmd {
	case CmdFTS, CmdFRS:
		c.stopTx()
		c.duration = param * c.rate / 100
		if cmd == CmdFTS {
			c.setState(c1FTS)
			return 1
		}
		c.setState(c1FRS)
		c.rxQuiet = 0
		// The remote's frames that come in the wait go to the +FRH
		// after it.
		c.listenV21()
		return 1
	case CmdFTH, CmdFRH:
		if param != 3 {
			return -1
		}
		if cmd == CmdFTH {
			c.beginFTH()
		} else {
			c.beginFRH()
		}
		return 1
	case CmdFTM, CmdFRM:
		m, short, ok := ModFromCode(param)
		if !ok || m == ModV21 {
			return -1
		}
		if cmd == CmdFTM {
			c.beginFTM(m, short)
		} else {
			c.beginFRM(m, short)
		}
		return 1
	case CmdFAR:
		if param > 1 {
			return -1
		}
		c.far = param == 1
		return 0
	}
	return -1
}

// Busy tells that a command runs: the DTE's bytes are the engine's.
func (c *Class1) Busy() bool { return c.state != c1Idle }

// cngSample returns a sample of the caller's CNG: 1100 Hz, 0.5 s on
// every 3.5 s.
func (c *Class1) cngSample() float32 {
	if c.cng%c.ms(3500) >= c.ms(500) {
		return 0
	}
	return cedRms * 1.41421 * float32(math.Sin(2*math.Pi*1100*float64(c.cng%c.rate)/float64(c.rate)))
}

// cedSample returns a sample of CED, by the state's count: silence,
// 3 s of 2100 Hz, silence.
func (c *Class1) cedSample() float32 {
	t := c.count
	if t < c.ms(ansSilenceMs) || t >= c.ms(ansSilenceMs+cedMs) {
		return 0
	}
	return cedRms * 1.41421 * float32(math.Sin(2*math.Pi*2100*float64(t)/float64(c.rate)))
}

// Process takes a block of line samples, gives the block to send, and
// returns the next result for the DTE (C1None: none). The data for the
// DTE goes out before the result, but the data after a CONNECT goes
// after it, at the next Process.
func (c *Class1) Process(in, out []int16) Class1Status {
	if c.v34.hdx != nil {
		c.v34Process(in, out)
		return c.results()
	}
	if c.state == c1FTH || c.state == c1FTM {
		c.readDTE()
	}
	for i := range in {
		x := float32(in[i])
		if c.t38.on {
			x = 0
		}
		c.inPower += 0.002 * (x*x - c.inPower)
		var y float32
		switch {
		case c.t38.on:
			if c.t38.kind != c1tNone {
				c.t38TxSample()
			}
		case c.state == c1CED:
			y = c.cedSample()
		case c.cng >= 0:
			y = c.cngSample()
			c.cng++
		case c.txOn:
			y = c.tx.Sample()
			if c.tx.Done {
				c.txOn = false
				if c.state == c1FTH || c.state == c1FTM {
					c.setState(c1Idle)
					c.report(C1OK)
				}
			}
		}
		out[i] = dsp.Clip16(y)
		if c.rxOn && !c.txOn {
			c.rx.Sample(x)
		}
		if c.vrxOn && !c.txOn {
			c.vrx.Sample(x)
		}
		c.count++
		// the answerer's flags, or the first +FRH over: no more CNG
		if c.cng >= 0 && (c.state != c1FRH || c.rflags > 0) {
			c.cng = -1
		}
		c.step()
	}
	if c.t38.on {
		c.t38Flush()
	}
	return c.results()
}

// results gives the DTE its data (not before a CONNECT that waits),
// lets the DTE stop a receive command, and returns the next result.
func (c *Class1) results() Class1Status {
	if !c.connectFirst() {
		c.flush()
	}
	// The DTE stops +FRH, +FRM and +FRS with any character but XON and
	// XOFF (T.31 8.3.2, 8.3.4, 8.3.6).
	if c.state == c1FRM || c.state == c1FRH || c.state == c1FRS {
		for {
			b, ok := c.dte.NextByte()
			if !ok {
				break
			}
			if b == 0x11 || b == 0x13 {
				continue
			}
			if c.state == c1FRM {
				c.stopRx()
			}
			c.setState(c1Idle)
			c.report(C1OK)
			break
		}
	}
	if len(c.status) == 0 {
		return C1None
	}
	s := c.status[0]
	c.status = c.status[:copy(c.status, c.status[1:])]
	return s
}

// step runs the state after a sample.
func (c *Class1) step() {
	switch c.state {
	case c1CED:
		if c.t38.on {
			switch c.count {
			case 1:
				c.t38Ind(t38.IndNoSignal)
			case c.ms(ansSilenceMs):
				c.t38Ind(t38.IndCED)
			}
		}
		if c.count >= c.ms(cedEndMs) {
			c.beginFTH()
		}
	case c1FTH, c1FTM:
		busy := !c.fthWaiting()
		if c.state == c1FTM {
			busy = len(c.buf) > 0 || c.eod
		}
		if busy {
			c.dteIdle = 0
		} else if c.dteIdle++; c.dteIdle >= c.ms(dteWaitMs) {
			c.dteTimeout()
		}
	case c1FTS:
		if c.count >= c.duration {
			c.setState(c1Idle)
			c.report(C1OK)
		}
	case c1FRS:
		quiet := c.inPower < dsp.TonePower(150)
		if c.t38.on {
			quiet = !c.t38.sig
		}
		if quiet {
			c.rxQuiet++
		} else {
			c.rxQuiet = 0
		}
		if c.rxQuiet >= c.duration {
			c.setState(c1Idle)
			c.report(C1OK)
		}
	case c1FRH:
		c.stepFRH()
	case c1FRM:
		if c.t38.on {
			if c.t38.tcfBits > 0 {
				c.t38TCFSample()
			}
			return // (else t38RxFast)
		}
		switch {
		case !c.rxTrained && c.vrxOn && c.flagRun >= frmV21Flags && c.vrx.Carrier:
			c.frmV21()
		case !c.rxTrained && c.rx.Trained:
			c.rxTrained = true
			c.vrxOn = false
			c.report(C1Connect)
		case c.rxTrained && !c.rx.Carrier:
			c.outEnd()
			c.stopRx()
			c.setState(c1Idle)
			c.report(C1NoCarrier)
		}
	}
}

// stepFRH runs +FRH: CONNECT with the flags, then the first frame to
// the DTE with OK (ERROR for a bad FCS); NO CARRIER when the carrier
// goes before a frame; +FCERROR for a carrier with no flags.
func (c *Class1) stepFRH() {
	if len(c.status) > 0 {
		return // the CONNECT goes out first
	}
	switch {
	case len(c.frames) > 0:
		if !c.frhConnected {
			c.frhConnected = true
			c.report(C1Connect)
			return
		}
		fr := c.frames[0]
		c.frames = c.frames[:copy(c.frames, c.frames[1:])]
		for _, b := range fr.data {
			c.outByte(b)
		}
		c.outEnd()
		c.t38.dcsIn = c.t38.on && fr.ok && len(fr.data) >= 3 && fr.data[2]&0xfe == fcfDCS
		c.setState(c1Idle)
		if fr.ok {
			c.report(C1OK)
		} else {
			c.report(C1FrameError)
		}
	case !c.frhConnected && (c.t38.on && c.t38.v21Sig || !c.t38.on && c.flagRun >= 1 && c.rx.Carrier):
		c.frhConnected = true
		c.report(C1Connect)
	case !c.frhConnected && c.t38.on:
	case !c.frhConnected:
		// V.21's carrier with no preamble: a fast modulation
		if !c.rx.Carrier {
			c.v21NoFlag = 0
		} else if c.v21NoFlag++; c.v21NoFlag >= c.ms(frhOtherMs) {
			c.otherSignal()
		}
	case c.t38.on && !c.t38.v21Sig || !c.t38.on && c.rx.CarrierRun < -c.ms(200):
		// the carrier went before a frame
		c.outEnd()
		c.setState(c1Idle)
		c.report(C1NoCarrier)
	}
}

// AnswerTone tells an answerer in CED that its answer tone has been on
// the line for ms already (an adaptive answer: the data answer's tone,
// before the call was found to be a fax call). It sends what is left of
// the CED (none past cedMs), then the gap and the frames. A port of
// FAX_answer_tone (dsp/fax_class1.cpp).
//
//   - ms: the ms of the answer tone sent.
func (c *Class1) AnswerTone(ms int) {
	if c.caller || c.state != c1CED {
		return
	}
	c.count = c.ms(ansSilenceMs + min(ms, cedMs))
}
