// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// x2 in the V.34 pump, as v34_x2.h and the symmetric x2 of dp_v34.cpp
// of the C++ modem: USRobotics' PCM modem of before V.90.
//
// The server (the digital modem, answering) runs V.8 with its JM's
// carrier turned over between its messages, and V.34's phase 2 with its
// INFO0 marked as an x2 server's (bits 20 to 24), L1 alone, then the
// client's 7 bit marker in place of its probing and INFO1c. Phases 3 and
// 4: the client's V.34 signals up (S, S-bar, PP, TRN, J; after a
// silence S, S-bar, TRN, its MP and E at 16 points); our PCM training
// (v34.X2Train) down from its J. Then the data: v34.X2Map's frames
// down, V.34 (expanded shaping, 64 states) up. The client (the analogue
// modem, calling) is the other end: its PCM receiver (v34.X2Rx) takes
// the line at 8000 Hz, with our echo taken away.
//
// Symmetric x2 runs between two digital modems on the line's octets
// (v34.X2Sym), after phase 2's INFO0s offered it.

// The server's data mode: the I-modem's marker 12.7 s into the data
// (frames from the first in the data levels), its records after it, its
// next rate one frame after them, and ones in place of the data from
// that frame to x2OnesAfter into the next rate. x2MarkWait: without the
// client's MP that many frames (12 s) after the I-modem's marker.
const (
	x2MarkAt     = 16882
	x2MarkN      = 9
	x2SwitchAft  = x2MarkN + 43*4 + 1
	x2OnesAfter  = 681
	x2MarkWait   = 16000
	x2Never      = 0x3fffffff
	x2StartFr    = 680 // the data's first frame by that count
	x2NonLinear  = 0.3125
	x2cMPW0      = 0x0344 // the Courier's MP: the start-up's rate (1) down, 13 up
	x2cMPMask    = 0x03fe // its upstream mask
	x2cMPW3      = 0x0500 // 5 signs
	x2cUpMax     = 12     // the upstream rate the server's record allows at most
	x2cRenegMs   = 12700  // the Courier's renegotiation into the data
	x2cRnMask    = 0x1ffe // and its mask then
	x2cRnTrn     = 512    // TRN symbols of the renegotiation
	x2ServerMark = 6      // INFO0's symbol rate difference of x2's server and of symmetric x2
)

// x2Part is the state of x2.
type x2Part struct {
	x2      bool // offer x2 as the server
	x2On    bool // the client's marker came
	x2Mark  int  // its 7 bits: the carrier (bit 0), its symbol rate (bits 4 to 6)
	x2t     v34.X2Train
	x2T0    int  // when the state began (total)
	x2Quiet bool // the client went quiet after its J
	x2MPIn  bool // its MP is in
	x2Up    int  // the upstream's rate, N
	x2RecE  int  // our records sent at its E (-1 before)
	x2Reneg bool // the client renegotiates its rate
	// x2RecOut: our record in the data, 4 frames of it (its bit next),
	// -1 none
	x2RecOut   int
	x2Rec      [96]byte
	x2Fr       int // frames since the first in the data levels
	x2RecLeft  int // records still to send (at the marker)
	x2MarkFr   int // our marker's frame (sooner as the answer to the client's MP)
	x2SwitchFr int // our next rate's frame
	x2Cur      *v34.X2Rate
	x2Next     *v34.X2Rate // the next rate's (at x2SwitchFr)
	x2Down     int         // the client's MP: the most it takes
	x2Mode     int         // and the digital pad it measured
	x2Ones     int         // frames of ones still to send
	x2Raw      [v34.X2Frame]byte
	x2Bits     [v34.X2MaxBits]byte

	// the client (calling): x2 offered, the server's INFO0 marked so,
	// the PCM receiver on the line
	x2c      bool
	x2cOn    bool
	x2RxOn   bool
	x2rx     v34.X2Rx
	x2cT0    int
	x2cQuiet int // data mode samples without the signal
	x2cRnAt  int // our renegotiation, samples into the data (-1 none)
	x2cRnN   int // the rate it asks for
	x2cRx    [256]byte

	// symmetric x2: offered (both ends on digital lines), agreed by
	// the answerer, looked for by the caller
	x2s     bool
	x2sOn   bool
	x2sHunt bool
	xs      v34.X2Sym
}

// x2Init sets x2 up when the pump is made.
//
//   - cfg: the pump's configuration.
func (p *v34Pump) x2Init(cfg *Config) {
	h := &hooks.X2
	x2 := cfg.ID == X2 && !h.Off
	p.x2 = x2 && !cfg.Caller
	p.x2c = x2 && cfg.Caller && !h.NoClient
	// (both ends of the Go modem are on the 8000 Hz digital line)
	p.x2s = (p.x2 || p.x2c) && !h.NoSym
	p.x2rx.Logf = p.logf
	p.xs.GetBits = p.getBits
	p.xs.PutBits = p.putBits
}

// x2Server tells that the pump is in the server's phases 3 and 4 or its
// data mode.
func (p *v34Pump) x2Server() bool { return p.state >= x3Wait && p.state <= x4Data }

// x2Client tells that the pump is in the client's phases 3 and 4 or its
// data mode.
func (p *v34Pump) x2Client() bool { return p.state >= xc2Mark && p.state <= xc5E }

// x2ClientData tells that the client is in its data mode (or its
// renegotiation).
func (p *v34Pump) x2ClientData() bool { return p.state >= xc4Data && p.state <= xc5E }

// x2Info0 returns bits 20 to 24 of our INFO0 (power reduction, the
// symbol rate difference, CME): x2's server sets all three; its client
// power reduction, and a difference of 6 to offer symmetric x2 (no
// CME, so that a server without it still takes us as its client).
func (p *v34Pump) x2Info0() (powerRed bool, diff int, cme bool) {
	if p.x2 && !p.caller && !p.pcm {
		return true, x2ServerMark, true
	}
	c := p.x2c && p.caller && !p.retraining
	if c && p.x2s {
		diff = x2ServerMark
	}
	return c, diff, false
}

// x2RemoteInfo0 takes the remote's INFO0: an x2 server's mark (a
// difference of 4 or more and CME), and symmetric x2's gate (the
// remote's 3200 high and difference bits, and ours). The answerer
// decides here; the caller looks for the answerer's source from now on,
// as an x2 server without the symmetric mode sends the bit too.
func (p *v34Pump) x2RemoteInfo0() {
	i := &p.rinfo0
	if p.x2c && p.caller && !p.retraining && i.MaxDiff&4 != 0 && i.CME && !p.x2cOn {
		p.x2cOn = true
		p.logf("INFO0a: an x2 server")
	}
	if !p.x2s || p.retraining || p.pcm || i.Rates&0x40 == 0 || i.MaxDiff&4 == 0 {
		return
	}
	switch {
	case !p.caller && p.x2 && !p.x2sOn:
		p.x2sOn = true
		p.logf("INFO0c: symmetric x2")
	case p.caller && p.x2c && !p.x2sHunt && !hooks.X2.NoHunt:
		p.x2sHunt = true
		p.xs.Init(true)
		p.logf("INFO0a: symmetric x2 possible, its source looked for")
	}
}

// x2MarkerFrame takes the client's marker: the carrier and its symbol
// rate.
func (p *v34Pump) x2MarkerFrame() {
	p.x2Mark = v34.Field(p.ccr.frame[:], 12, 7)
	p.evInfo1 = true
	p.logf("x2 marker %#04x", p.x2Mark)
}

// x2Start starts the server's phase 3 at the client's marker: its V.34
// transmitter at the symbol rate and on the carrier it says (GPA, as an
// answerer's), our PCM silent until its J.
func (p *v34Pump) x2Start() {
	b := (p.x2Mark >> 4) & 7
	if b >= v34.NBauds {
		b = v34.Baud3200
	}
	p.baudRx = b
	p.highRx = p.x2Mark&1 != 0
	p.prxInit(p.highRx, true)
	p.prx.X2 = true
	p.setTx(v34TxSilence)
	p.x2t.Init()
	p.x2t.DataRate = &v34.X2RateB
	p.x2On = true
	p.x2Quiet, p.x2MPIn, p.x2Reneg = false, false, false
	p.x2Up = 0
	p.x2RecE, p.x2RecOut, p.x2RecLeft = -1, -1, 0
	p.x2Fr = x2StartFr - 1
	p.x2MarkFr = x2MarkAt + x2MarkWait
	if hooks.X2.MarkAt > 0 {
		p.x2MarkFr = hooks.X2.MarkAt
	}
	p.x2SwitchFr = p.x2MarkFr + x2SwitchAft
	p.x2Cur = &v34.X2RateB
	// (without an MP that says, the rate of the tests' Courier)
	p.x2Next = v34.X2RateFor(14, 0)
	p.x2Down, p.x2Mode, p.x2Ones = 0, 0, 0
	p.x2T0 = p.total
	// PCM once our tone is out of the converters
	p.pcmTx = false
	p.refFifo = p.refFifo[:0]
	p.setState(x3Wait)
	carrier := "low"
	if p.highRx {
		carrier = "high"
	}
	p.logf("x2 marker %#04x: phase 3, the client at %d baud, %s carrier", p.x2Mark, v34.Bauds[b].Nominal, carrier)
}

// x2DataSetup takes the client's MP (four words): the rates both ways.
// Down: its word 0's bits 2 to 5, the most it takes (1 to 15), and bits
// 11 to 14, the pad it measured. Up: the highest rate of its word 1's
// mask that our record allows (12), at expanded shaping, 64 states and
// non-linear encoding. It returns false when there is no common rate.
func (p *v34Pump) x2DataSetup() bool {
	w := &p.prx.X2W
	down, mode, md := int(w[0]>>2)&15, int(w[0]>>11)&15, int(w[3]>>8)
	mask := int(w[1] & 0x0fff)
	// (the Quad's firmware builds no levels for another pad)
	if down < 1 || md != v34.X2RateB.MD || mode >= v34.X2Modes {
		return false
	}
	if m := hooks.X2.DownMax; m > 0 && down > m {
		down = m
	}
	p.x2Down, p.x2Mode = down, mode
	// (no line probing to go by: our record's 12 at most)
	n := 12
	for ; n >= 1; n-- {
		if mask>>(n-1)&1 != 0 && v34.RateAllowed(p.prx.Baud, n) {
			break
		}
	}
	var pr v34.Params
	if n < 1 || pr.Init(p.prx.Baud, n, true, false) != nil {
		return false
	}
	pr.States = 64
	// the client's encoder is non-linear (9.7/V.34)
	pr.SetNonlinear(x2NonLinear)
	p.prx.StartData(&pr)
	p.x2Up = n
	p.rateRx = pr.Rate
	p.rateTx = (p.x2Cur.B + p.x2Cur.MD) * 8000 / v34.X2Frame
	p.logf("x2 rates: down %d, up %d (the client's MP: down %d, mask %04x, %d signs, pad %d)",
		p.rateTx, p.rateRx, down, w[1], md, mode)
	return true
}

// x2Sample returns the next PCM sample down: the training's code, then
// the data frames with the marker, the records and the next rate of a
// rate change. The code's mu-law value goes out whatever the network's
// law: on an A-law line the codec sends the A-law octet nearest it.
func (p *v34Pump) x2Sample() int16 {
	t := &p.x2t
	s0 := t.Seg
	var code byte
	if t.Seg == v34.X2Data {
		p.x2DataFrame()
		code = t.Next(p.x2Bits[:])
		if t.Pos() == 1 && p.x2Fr == p.x2MarkFr+x2MarkN-1 {
			// the scrambler from zero after the marker, and the
			// records and the frame after them in the start-up's data
			// levels (B) at any rate: so the I-modem sends them after
			// a second marker too
			t.Map.Restart()
			t.Map.Init(v34.X2RateFor(1, p.x2Mode))
		}
	} else {
		code = t.Next(nil)
	}
	if t.Seg != s0 {
		p.logf("x2: segment %d", t.Seg)
	}
	v := v34.V90UcodeLinear(g711.ULaw, int(code&0x7f))
	if code&0x80 != 0 {
		return v
	}
	return -v
}

// x2DataFrame sets up the data mode's next frame, at its start: the
// next rate, the marker, our record in place of the data, ones about
// the next rate, or the link's bits.
func (p *v34Pump) x2DataFrame() {
	t := &p.x2t
	if t.Pos() != 0 {
		return
	}
	p.x2Fr++
	if p.x2Fr == p.x2SwitchFr-1 {
		p.x2Ones = 1 + x2OnesAfter
	}
	if p.x2Fr == p.x2SwitchFr {
		p.x2Cur = p.x2Next
		t.Map.Init(p.x2Cur)
		p.rateTx = t.Map.FrameBits() * 8000 / v34.X2Frame
		p.setRates(p.rateTx, p.rateRx)
		p.logf("x2: down %d from here (%d ms)", p.rateTx, p.total*1000/v34Srate)
	}
	nb := t.Map.FrameBits()
	switch {
	case p.x2Fr >= p.x2MarkFr && p.x2Fr < p.x2MarkFr+x2MarkN:
		// the I-modem's: 8 frames + + + - - -, one - - - + + +, at
		// the rate's largest level in each position
		last := p.x2Fr == p.x2MarkFr+x2MarkN-1
		for i := range p.x2Raw {
			p.x2Raw[i] = p.x2Cur.Code(i, 0)
			if (i < 3) == last {
				p.x2Raw[i] &= 0x7f
			}
		}
		t.Raw = &p.x2Raw
		if p.x2Fr == p.x2MarkFr {
			p.logf("x2: our marker (%d ms)", p.total*1000/v34Srate)
		}
		if last {
			// then our record: 10 without the acknowledgement bit,
			// 33 with it
			w := [3]uint16{t.RecW[0] & 0x7fff, t.RecW[1], t.RecW[2]}
			p.x2Rec = [96]byte{}
			v34.X2Record(w[:], p.x2Rec[:])
			p.x2RecOut, p.x2RecLeft = 0, 43
		}
	case p.x2RecOut >= 0:
		// our record in place of the data (a renegotiation)
		for i := 0; i < nb; i++ {
			p.x2Bits[i] = p.x2Rec[(p.x2RecOut+i)%len(p.x2Rec)]
		}
		p.x2RecOut = (p.x2RecOut + nb) % len(p.x2Rec)
		switch {
		case p.x2RecOut == 0 && p.x2RecLeft > 0:
			if p.x2RecLeft--; p.x2RecLeft == 33 {
				p.x2Rec = [96]byte{}
				v34.X2Record(t.RecW[:], p.x2Rec[:])
			}
			if p.x2RecLeft == 0 {
				p.logf("x2: our records sent (%d ms)", p.total*1000/v34Srate)
				p.x2RecOut = -1
			}
		case !p.x2Reneg && p.x2RecOut == 0 && p.x2RecLeft == 0:
			// the client's E: the data again after the record
			p.x2RecOut = -1
		}
	case p.x2Ones > 0:
		// ones about the next rate
		p.x2Ones--
		for i := 0; i < nb; i++ {
			p.x2Bits[i] = 1
		}
	default:
		p.getBits(p.x2Bits[:nb])
	}
}

// x2Fail ends the server's or the client's start-up that failed, or
// (in the data mode) the call.
//
//   - why: the reason, for the log.
func (p *v34Pump) x2Fail(why string) Status {
	if !p.connected {
		return p.fallback(why)
	}
	p.logf("x2: %s", why)
	p.fail = why
	return Error
}

// x2Step runs one sample of the server's phases 3 and 4 and its data
// mode.
//
//   - c: the samples in the state.
func (p *v34Pump) x2Step(c int) Status {
	r, t := &p.prx, &p.x2t
	switch p.state {
	case p2aX2Mark:
		// the client's marker after our L1 (it has neither L1 nor
		// INFO1c); a V.34 caller waits for L2 instead
		switch {
		case p.evInfo1:
			p.x2Start()
		case c >= p.ms(800):
			p.logf("x2: no marker, V.34 (L2)")
			p.x2 = false
			p.setTx(v34TxProbe)
			p.setState(p2aL2)
		}
	case x3Wait:
		if !p.pcmTx && c >= p.ms(40) {
			p.pcmTx = true
		}
		// the client's phase 3 to its J (or its end)
		switch {
		case r.EvJ || (r.Phase4() && r.Stage == v34.RxIdle):
			p.logf("x2: the client's J %v; our training", r.EvJ)
			t.Segment(v34.X2Pre)
			p.x2T0 = p.total
			p.setState(x3Train)
		case p.total-p.x2T0 >= p.ms(6000):
			p.logf("x2: no phase 3 from the client")
			return p.fallback("no x2 phase 3")
		}
	case x3Train:
		// the client quiet after its J: its phase 4 at 16 points
		if !p.x2Quiet && r.Stage == v34.RxIdle {
			p.x2Quiet = true
			r.X2Phase4()
		}
		// TRN, then 09B0: the client's phase 4
		switch {
		case t.Seg > v34.X2Trn:
			p.setState(x3Seq)
		case p.total-p.x2T0 >= p.ms(8000):
			p.logf("x2: no phase 4 from the client")
			return p.fallback("no x2 phase 4")
		}
	case x3Seq:
		if r.EvMP && !p.x2MPIn {
			p.x2MPIn = true
			if !p.x2DataSetup() {
				p.logf("x2: no common rate")
				return p.fallback("no common data rate")
			}
			// the start-up's data levels (B) across its pad
			p.x2Cur = v34.X2RateFor(1, p.x2Mode)
			t.DataRate = p.x2Cur
			p.x2Next = v34.X2RateFor(14, p.x2Mode)
		}
		// frames of ones (X2SyncMin codes at least) until its MP; then
		// our record
		switch {
		case t.Seg == v34.X2Sync && p.x2MPIn && !t.Go:
			t.Go = true
			p.x2T0 = p.total
			p.setState(x4Rec)
		case p.total-p.x2T0 >= p.ms(12000):
			p.logf("x2: no MP from the client")
			return p.fallback("no MP")
		}
	case x4Rec:
		// our record until its E
		if t.Seg == v34.X2Rec && r.EvE && p.x2RecE < 0 {
			p.logf("x2: the client's E after %d records", t.RecN)
			p.x2RecE = t.RecN
		}
		if p.x2RecE >= 0 && !t.Go {
			t.Go = true
		}
		if t.Seg == v34.X2Data {
			p.setState(x4Data)
			p.setRates(p.rateTx, p.rateRx)
			p.connected = true
			p.logf("x2 connect %d/%d", p.rateTx, p.rateRx)
			return p.connectAt(p.rateTx, p.rateRx)
		}
		if !t.Go && p.total-p.x2T0 >= p.ms(8000) {
			p.logf("x2: no E from the client")
			return p.fallback("no E")
		}
	case x4Data:
		return p.x2DataStep()
	}
	return OK
}

// x2DataStep runs the server's data mode: the client's renegotiation
// (its S, S-bar, TRN, MP and E on 4 points, its upstream rate); our
// downstream goes on. The rate it takes, when we know its levels, gets
// our answer: our marker, records and that rate, as the I-modem does at
// each renegotiation; for one we do not know, our record until its E.
func (p *v34Pump) x2DataStep() Status {
	r := &p.prx
	if r.EvReng {
		p.logf("x2: the client renegotiates (%d ms)", p.total*1000/v34Srate)
		r.EvReng = false
		p.x2Reneg = true
		p.x2MPIn = false
		p.x2T0 = p.total
	}
	if !p.x2Reneg {
		return OK
	}
	if r.EvMP && !p.x2MPIn {
		p.x2MPIn = true
		if !p.x2DataSetup() {
			return p.x2Fail("no common rate")
		}
		nr := v34.X2RateFor(p.x2Down, p.x2Mode)
		if p.x2Fr+1 < p.x2MarkFr && nr == nil {
			// none: no marker, and no next rate
			p.x2MarkFr, p.x2SwitchFr = x2Never, x2Never
		}
		switch {
		case nr != nil && (p.x2Fr+1 < p.x2MarkFr || p.x2Fr >= p.x2SwitchFr+x2OnesAfter):
			p.x2Next = nr
			p.x2MarkFr = p.x2Fr + 1
			p.x2SwitchFr = p.x2MarkFr + x2SwitchAft
		case (p.x2MarkFr == x2Never || p.x2Fr >= p.x2MarkFr+x2MarkN) && p.x2RecLeft == 0:
			// our record (its acknowledgement bit set) in the data
			// until its E
			p.x2Rec = [96]byte{}
			v34.X2Record(p.x2t.RecW[:], p.x2Rec[:])
			p.x2RecOut = 0
		}
	}
	switch {
	case p.x2MPIn && r.EvE:
		p.x2Reneg = false
		p.setRates(p.rateTx, p.rateRx)
		p.logf("x2 renegotiated %d/%d", p.rateTx, p.rateRx)
	case p.total-p.x2T0 >= p.ms(5000):
		return p.x2Fail("the client's renegotiation timed out")
	}
	return OK
}

// x2cMP sets our MP's words: the rate down (1 to 15), 13 up, the pad we
// measured, the mask up, 5 signs.
//
//   - down: the rate down.
//   - mask: the mask up.
func (p *v34Pump) x2cMP(down int, mask uint16) {
	t := &p.ptx
	m := uint16(p.x2rx.Mode)
	t.X2W[0] = x2cMPW0&^0x783c | uint16(down)<<2 | m<<11
	t.X2W[1] = mask
	// (the Courier's behind a pad)
	t.X2W[2], t.X2W[3] = 0, x2cMPW3
	if m != 0 {
		t.X2W[2], t.X2W[3] = 0x8888, x2cMPW3|0x88
	}
	t.AckMP = false
	t.MPSent = 0
}

// x2cMarker sends our marker in place of L1, L2 and INFO1c, once the
// server's L1 is over: the high carrier (bit 0), 6 (bits 1 to 3), our
// symbol rate (bits 4 to 6), 3200 baud as the Courier's: 4d.
func (p *v34Pump) x2cMarker() {
	m := 1 | 6<<1 | v34.Baud3200<<4
	p.cctx.b = v34.MakeX2Marker(p.cctx.b, m)
	p.ccSend()
	p.logf("x2: our marker %#04x", m)
}

// x2cStart starts the client's phase 3 after our marker: our V.34
// transmitter at 3200 baud on the high carrier with the answerer's
// scrambler (GPA), J asking for 16 points; the PCM receiver on the
// line.
func (p *v34Pump) x2cStart() {
	p.baudTx, p.highTx = v34.Baud3200, true
	p.ptx.Data.Get = p.getBits
	p.ptx.Init(p.baudTx, p.highTx, false)
	p.ptx.JWord = 0x89b0
	p.ptx.X2 = true
	p.setTx(v34TxPrimary)
	p.x2rx.Init(8000, nil)
	p.x2RxOn = true
	p.x2cQuiet = 0
	p.x2cT0 = p.total
	p.setState(xc3Wait)
	p.logf("x2 phase 3, the client at %d baud, high carrier", v34.Bauds[p.baudTx].Nominal)
}

// x2cDataSetup takes the server's record: the rates both ways. Up: the
// highest of our mask that the record allows, at expanded shaping, 64
// states and non-linear encoding, B1 first; down: the start-up's. It
// returns false when there is no common rate.
func (p *v34Pump) x2cDataSetup() bool {
	mask := int(p.ptx.X2W[1] & 0x0fff)
	n := x2cUpMax
	for ; n >= 1; n-- {
		if mask>>(n-1)&1 != 0 && v34.RateAllowed(p.ptx.Baud, n) {
			break
		}
	}
	var pt v34.Params
	if n < 1 || pt.Init(p.ptx.Baud, n, true, false) != nil {
		return false
	}
	pt.States = 64
	pt.SetNonlinear(x2NonLinear)
	p.ptx.StartData(&pt)
	p.rateTx = pt.Rate
	if !p.connected {
		p.rateRx = p.x2rx.DataRate()
	}
	w := p.x2rx.RecW
	p.logf("x2 rates: up %d, down %d (the server's record %04x %04x %04x)", p.rateTx, p.rateRx, w[0], w[1], w[2])
	return true
}

// x2cReneg runs our renegotiation in the data: S, S-bar, TRN, our MP
// until a record of the server's after its marker, MP', E; then the
// data again.
func (p *v34Pump) x2cReneg() Status {
	t, rx := &p.ptx, &p.x2rx
	switch p.state {
	case xc5S:
		if t.N >= 128 {
			p.txNext(xc5SBar, v34.TxSBar)
		}
	case xc5SBar:
		if t.N >= 16 {
			p.txNext(xc5TRN, v34.TxTRN)
		}
	case xc5TRN:
		if t.N >= x2cRnTrn {
			p.txNext(xc5MP, v34.TxMP)
		}
	case xc5MP:
		// our MP until the server's marker and a record after it;
		// then MP' and E
		if rx.EvRnRec && !t.AckMP {
			if !p.x2cDataSetup() {
				return p.x2Fail("no common rate")
			}
			t.AckMP = true
		}
		if t.AckMP && t.MP.Ack != 0 && t.MPDone() {
			p.txNext(xc5E, v34.TxE)
		}
	case xc5E:
		if t.Seg == v34.TxData {
			rx.EvRnRec = false
			p.setState(xc4Data)
			p.setRates(p.rateTx, p.rateRx)
			p.logf("x2: renegotiated, up %d", p.rateTx)
		}
	}
	if p.state != xc4Data && p.total-p.x2cT0 >= p.ms(5000) {
		return p.x2Fail("our renegotiation timed out")
	}
	return OK
}

// x2cStep runs one sample of the client's phases 3 and 4 and its data
// mode.
//
//   - c: the samples in the state.
func (p *v34Pump) x2cStep(c int) Status {
	t, rx := &p.ptx, &p.x2rx
	switch p.state {
	case xc2Mark:
		// our tone for the marker's phase reference, then it
		switch {
		case !p.ccBusy() && len(p.cctx.b) == 0 && c >= 2*v34Srate/ccBaud:
			p.x2cMarker()
		case len(p.cctx.b) > 0 && !p.ccBusy():
			p.ccSilence()
			p.cctx.b, p.cctx.pos = p.cctx.b[:0], 0
			p.x2cStart()
		}
	case xc3Wait:
		if c >= p.ms(70) {
			p.txNext(xc3S, v34.TxS)
		}
	case xc3S:
		if t.N >= 128 {
			p.txNext(xc3SBar, v34.TxSBar)
		}
	case xc3SBar:
		if t.N >= 16 {
			p.txNext(xc3PP, v34.TxPP)
		}
	case xc3PP:
		if t.N >= 288 {
			p.txNext(xc3TRN, v34.TxTRN)
		}
	case xc3TRN:
		if t.N >= trn3Len {
			p.txNext(xc3J, v34.TxJ)
			p.x2cT0 = p.total
		}
	case xc3J:
		// J until the server's preamble has begun (the Courier's
		// about 150 ms into it), then silence
		switch {
		case rx.EvPre && t.N%8 == 0 && p.total-p.x2cT0 >= p.ms(150):
			p.x2cT0 = p.total
			p.txNext(xc3Quiet, v34.TxSilence)
			p.logf("x2: the server's preamble; quiet")
		case !rx.EvPre:
			p.x2cT0 = p.total
			if c >= p.ms(3000) {
				p.logf("x2: no preamble after our J")
				return p.fallback("no x2 training")
			}
		}
	case xc3Quiet:
		// the server's TRN until its J words: our phase 4 (16 points)
		switch {
		case rx.K() >= v34.X2rxKJs:
			t.Trn16 = true
			p.x2cMP(1, x2cMPMask)
			p.txNext(xc4S, v34.TxS)
		case c >= p.ms(5000):
			p.logf("x2: no TRN from the server")
			return p.fallback("no x2 TRN")
		}
	case xc4S:
		if rx.EvJs < 0 {
			p.logf("x2: the J words do not decode")
			return p.fallback("no x2 J words")
		}
		if t.N >= 128 {
			p.txNext(xc4SBar, v34.TxSBar)
		}
	case xc4SBar:
		if t.N >= 16 {
			p.txNext(xc4TRN, v34.TxTRN)
		}
	case xc4TRN:
		if t.N >= trn4Len {
			// the pad the sync frames show, in our MP
			rx.MeasurePad()
			p.x2cMP(1, x2cMPMask)
			p.txNext(xc4MP, v34.TxMP)
			p.x2cT0 = p.total
		}
	case xc4MP:
		// our MP until the server's record, then MP' and E after a
		// whole one
		if rx.EvRec && !t.AckMP {
			if !p.x2cDataSetup() {
				p.logf("x2: no common rate")
				return p.fallback("no common data rate")
			}
			t.AckMP = true
		}
		switch {
		case t.AckMP && t.MP.Ack != 0 && t.MPDone():
			p.txNext(xc4E, v34.TxE)
			rx.ESent = true
			p.x2cT0 = p.total
		case p.total-p.x2cT0 >= p.ms(10000):
			p.logf("x2: no record from the server")
			return p.fallback("no x2 record")
		}
	case xc4E:
		switch {
		case t.Seg == v34.TxData && rx.EvData:
			p.setState(xc4Data)
			p.setRates(p.rateTx, p.rateRx)
			p.connected = true
			p.logf("x2 connect %d/%d (client)", p.rateTx, p.rateRx)
			// our renegotiation
			ms := x2cRenegMs
			if m := hooks.X2.ClientRenegMs; m != 0 {
				ms = m
			}
			p.x2cRnAt = -1
			if ms > 0 {
				p.x2cRnAt = p.ms(ms)
			}
			return p.connectAt(p.rateTx, p.rateRx)
		case p.total-p.x2cT0 >= p.ms(4000):
			p.logf("x2: no start from the server")
			return p.fallback("no x2 start")
		}
	case xc4Data, xc5S, xc5SBar, xc5TRN, xc5MP, xc5E:
		return p.x2cData(c)
	}
	return OK
}

// x2cData runs the client's data mode and its renegotiation: the PCM
// signal's loss, the next rate's data (ours or the server's own), and
// our renegotiation at x2cRnAt to the rate that the noise allows.
//
//   - c: the samples in the state.
func (p *v34Pump) x2cData(c int) Status {
	t, rx := &p.ptx, &p.x2rx
	p.x2cQuiet = count(rx.DPow < 1e-3*rx.Level*rx.Level, p.x2cQuiet)
	p.carrierTick(p.x2cQuiet == 0)
	if rx.EvRnData {
		rx.EvRnData = false
		p.rateRx = rx.DataRate()
		p.setRates(p.rateTx, p.rateRx)
		p.logf("x2: down %d from here", p.rateRx)
	}
	if p.state != xc4Data {
		return p.x2cReneg()
	}
	if c%p.ms(1000) == 0 {
		p.logf("x2 data: error %.2f rms (%.1f dB), timing %+.2f ppm",
			math.Sqrt(float64(rx.DeMSE)), 10*math.Log10(float64(rx.DPow/(rx.DeMSE+1e-6))), rx.PPM())
	}
	if p.x2cRnAt < 0 || c < p.x2cRnAt || !rx.RnIdle() {
		return OK
	}
	n := rx.BestRate()
	if hooks.X2.ClientDown != 0 {
		n = hooks.X2.ClientDown
	}
	p.x2cRnAt = -1
	r := v34.X2RateFor(n, rx.Mode)
	if r == nil {
		return OK
	}
	p.x2cRnN = n
	rx.RnWant = n
	p.x2cMP(n, x2cRnMask)
	t.Trn16 = false
	p.x2cT0 = p.total
	p.logf("x2: our renegotiation: down %d (%d bit/s; the decisions' error %.2f rms)", n,
		(r.B+5)*8000/v34.X2Frame, math.Sqrt(float64(rx.DeMSE)))
	p.txNext(xc5S, v34.TxS)
	return OK
}

// x2cLine takes one line sample at 8000 Hz for the client's PCM
// receiver: our echo (of y, what goes out with it) taken away. In the
// data mode the receiver's bits go to the link.
//
//   - x: the line sample.
//   - y: our sample on the line.
func (p *v34Pump) x2cLine(x, y float32) {
	p.ecSchedule()
	if !p.ec.Bypass {
		x = p.ec.Run(y, x)
	}
	p.x2rx.Line(x)
	if !p.x2ClientData() {
		return
	}
	for {
		n := p.x2rx.Take(p.x2cRx[:])
		if n == 0 {
			return
		}
		p.putBits(p.x2cRx[:n])
	}
}

// x2sStart starts symmetric x2, at 8000 Hz on the line's octets: the
// answerer's source at once; the caller's receiver goes on from the run
// that it found, its transmitter idle until the answerer's source is in.
func (p *v34Pump) x2sStart() {
	if p.caller {
		p.logf("symmetric x2, the answerer's source found")
	} else {
		p.logf("symmetric x2, the source")
		p.xs.Init(false)
	}
	p.xs.Mask = v34.X2SMask0
	if hooks.X2.SymMaskSet {
		p.xs.Mask = uint16(hooks.X2.SymMask)
	}
	p.x2sHunt = false
	p.setTx(v34TxSilence)
	p.setState(x2sRun)
}

// x2sEscape goes to V.34 from phase 2 when symmetric x2's start-up
// fails before the data mode: our INFO0 again, with no offer of
// symmetric x2. A V.34 peer takes it as phase 2's recovery, and a peer
// in the start-up does the same in its turn.
//
//   - why: the reason, for the log.
func (p *v34Pump) x2sEscape(why string) {
	p.logf("symmetric x2: %s, V.34", why)
	p.x2s, p.x2sOn, p.x2sHunt = false, false, false
	// (the start-up of V.34 from here: the time of a retrain's)
	p.deadline = p.total + p.ms(30000)
	if p.caller {
		p.startP2(p2cInfo0, 1200)
	} else {
		p.startP2(p2aInfo0, 2400)
	}
}

// x2sSample runs one 8000 Hz line sample of symmetric x2: an octet out,
// an octet in. Before the data mode a failure goes to V.34 (no rate,
// the start-up's limit, or for the answerer no source from the caller in
// 3 s: a caller that sent the bit without the symmetric mode); after it
// the call ends.
//
//   - x: the received sample.
func (p *v34Pump) x2sSample(x float32) (float32, Status) {
	law := p.law()
	o, ev := p.xs.Tx()
	y := float32(g711.DecodeOctet(law, o))
	ev2 := p.xs.Rx(g711.EncodeOctet(law, dsp16(x)))
	failed := ev == v34.X2SFail || ev2 == v34.X2SFail
	switch {
	case failed && p.connected:
		p.logf("symmetric x2 ends: the peer has gone")
		p.fail = "symmetric x2: the peer has gone"
		return y, Error
	case failed && p.xs.Merged && p.xs.Rate == 0:
		p.x2sEscape("no rate")
	case failed:
		p.x2sEscape("no data mode in time")
	case !p.caller && !p.xs.Synced() && p.xs.Sent >= v34.X2SNoPeer:
		p.x2sEscape("no source from the caller")
	case ev == v34.X2SConnect || ev2 == v34.X2SConnect:
		p.rateTx, p.rateRx = p.xs.Rate, p.xs.Rate
		p.setRates(p.rateTx, p.rateRx)
		p.connected = true
		peer := "I-modem"
		if p.xs.DMPeer {
			peer = "D-Modem"
		}
		p.logf("symmetric x2 connect %d/%d (map %02x, ours %02x, mask %02x, %s)",
			p.rateTx, p.rateRx, p.xs.Map, p.xs.OwnMap, p.xs.Mask, peer)
		return y, p.connectAt(p.rateTx, p.rateRx)
	}
	return y, OK
}

// x2sHuntSample gives the caller's line sample to symmetric x2's
// receiver while it looks for the answerer's source (in tone B), and
// starts symmetric x2 when it finds it.
//
//   - x: the received sample.
func (p *v34Pump) x2sHuntSample(x float32) {
	p.xs.Rx(g711.EncodeOctet(p.law(), dsp16(x)))
	if p.xs.Synced() {
		p.x2sStart()
	}
}
