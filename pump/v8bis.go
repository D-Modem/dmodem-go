// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/v8bis"
)

// The transactions of V.8 bis at the start of a call, before V.8
// (9.9.1/V.8 bis). A port of dsp/dp_v8bis.cpp for the data mode.
//
// The answering modem is the initiating station (9.3, 10.2.2): after
// 400 ms of silence it sends MRe and listens for 3 s for the answer of
// the calling modem:
//
//   - ESr MS: transaction 1, ACK(1) back when the MS asks for it (NAK(3)
//     for a mode that we do not have).
//   - CRd: transaction 10, our CL, the MS of the caller, ACK(1).
//   - MRd: transaction 7 (which is not done here).
//
// Then it hands over to V.8 (Runtime.V8bisNext). Nothing heard, MRd, a
// NAK, an invalid frame (NAK(1) back, 9.8) or a message out of turn
// gives the same start-up of V.8 without V.8 bis.
//
// The calling modem is the responding station: its call progress heard
// an initiating signal (Runtime.V8bisSig) and handed over. To MRe, CRe,
// MRd or CRd it sends CRd and waits for the CL; to ESi, for the message
// after it. From the CL it selects its MS: the data mode, the best
// modulation of both, V.42 and V.42 bis where both have them, the V.8
// start-up when the answerer has it, and ACK(1) asked for. At the
// ACK(1) (or at ANSam: the ACK was lost) it hands over to V.8 as the
// caller. A NAK, a CL with nothing in common, an MS or CLR after ESi,
// or 5 s without an answer: it waits for the answer tone as call
// progress does.
//
// With Runtime.V8bisDSVD the CL and the MS offer V.70's DSVD (on the
// V.8 start-up after this), with Runtime.V8bisASVD V.61's ASVD; the
// caller chooses DSVD when both ends have it, else ASVD when both have
// that. DSVD goes on to V.8 as data does, and the modem starts the
// multiplexer of V.76 when the data pump connects. ASVD has no V.8: at
// the ACK(1) both ends go on to the start-up of V.61 (its answer tone
// first), the caller when the ACK(1) comes or when it hears the answer
// tone.
//
// With V.ARC offered (+MS=VARC, VARCQ, VARCP or +VARCBIS), the CL has
// BinModem's V.ARC block in its non-standard field (3.4 of the
// specification). When the CL of the far end has it too, the caller's
// MS selects V.ARC: the data mode, transparent, the block and no
// modulation. V.8 follows the ACK(1) as for data, and the V.ARC
// handshake follows V.8. The answerer refuses (NAK(3)) an MS for V.ARC
// when it offers none.

// The states of the pump.
const (
	vbSilence = iota // answerer: the silence before MRe
	vbMR             // answerer: MRe, then the answer of the caller
	vbCL             // answerer: our CL, then the MS
	vbStart          // caller: a moment before our answer
	vbESi            // caller: the message after ESi
	vbWaitCL         // caller: our CRd, then the CL
	vbWaitACK        // caller: our MS, then ACK(1) or a NAK
	vbAnswer         // caller: the answer tone
	vbFinish         // ours goes out, then V.8
)

// The modes that V.8 bis chooses (Runtime.V8bisMode).
const (
	V8bisData = 1
	V8bisDSVD = 2
	V8bisASVD = 3
)

// v8bisOurs are our caps: the V.8 start-up, and data with these.
var v8bisOurs = v8bis.Caps{
	ID: v8bis.IDV8, Modes: v8bis.ModeData,
	Data: v8bis.DataV42 | v8bis.DataV42bis | v8bis.DataV34 | v8bis.DataV32bis |
		v8bis.DataV32 | v8bis.DataV22bis | v8bis.DataV22 | v8bis.DataV21,
}

// What DSVD needs of the other end (5.8/V.70): V.70 with the
// multiplexer of V.76, on V.34 or V.32 bis.
const (
	v8bisDSVDNeed = v8bis.SVDV70 | v8bis.SVDV76
	v8bisDSVDMods = v8bis.SVDV34 | v8bis.SVDV32bis
)

// v8bisASVDNeed is what ASVD needs of the other end: V.61 (its data
// channel V.42's or V.14's).
const v8bisASVDNeed = v8bis.SVDV61

// v8bisBest are the modulations of the data mode, the best first.
var v8bisBest = [...]uint32{v8bis.DataV34, v8bis.DataV32bis, v8bis.DataV32,
	v8bis.DataV22bis, v8bis.DataV22, v8bis.DataV21}

// v8bisPump runs the transactions.
type v8bisPump struct {
	Base
	sigTx    v8bisSigTx
	sigOn    bool
	msgTx    v8bisMsgTx
	sigRx    v8bisSigRx
	msgRx    v8bisMsgRx
	fallback bool // V.8 without V.8 bis after vbFinish
	heard    int  // the caller: the signal that call progress heard
	// the answer tone (caller): 10 ms blocks of 2100 and 2225 Hz
	g2100, g2225     dsp.Goertzel
	blkE             float32
	run2100, run2225 int
	acked            bool // the ACK(1) of the answerer came
	dsvd             bool // DSVD offered (Runtime.V8bisDSVD)
	asvd             bool // ASVD offered (Runtime.V8bisASVD)
	toASVD           bool // ASVD chosen: V.61 after the transaction
	varc             ID   // the mode of V.ARC offered (Runtime.VARCOffer), 0 for none
	varcWires        bool // its block tells one pair of wires (Runtime.VARCWires)
}

func init() { Register(newV8bis, V8bis) }

// newV8bis makes the pump: the MRe of the answerer after its silence, or
// the answer of the caller to the signal that call progress heard.
func newV8bis(cfg *Config) (Pump, error) {
	p := &v8bisPump{}
	p.setup(cfg, "V8BIS")
	// The initiating station (the answerer) sends on the low channel
	// of V.21 and hears the high one; the responding station the
	// reverse.
	p.msgTx.init(p.caller, v8bisAmpMsg, p.rate)
	p.msgRx.init(!p.caller, p.rate)
	pairs := v8bisPairResp
	if p.caller {
		pairs = v8bisPairInit
	}
	p.sigRx.init(p.rate, pairs)
	p.g2100.Init(2100, p.rate/100, p.rate)
	p.g2225.Init(2225, p.rate/100, p.rate)
	p.state = vbSilence
	p.dsvd = p.rt.V8bisDSVD
	p.asvd = p.rt.V8bisASVD
	if p.rt.VARCOffer.IsVARC() {
		p.varc, p.varcWires = p.rt.VARCOffer, p.rt.VARCWires
	}
	if p.caller {
		p.heard = p.rt.V8bisSig
		p.rt.V8bisSig = SigNone
		p.state = vbStart
		p.logf("start, caller after %s", SigName(p.heard))
	} else {
		p.logf("start, answerer")
	}
	return p, nil
}

// Process runs a block, one sample at a time.
func (p *v8bisPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData is false: the pump is never in data.
func (p *v8bisPump) inData() bool { return false }

// ours returns our caps: v8bisOurs, with DSVD (V.70 on V.34 or V.32
// bis, its data channel the characters of V.14) and ASVD when they are
// offered.
func (p *v8bisPump) ours() v8bis.Caps {
	c := v8bisOurs
	if p.dsvd {
		c.Modes |= v8bis.ModeSVD
		c.SVD |= v8bisDSVDNeed | v8bisDSVDMods | v8bis.SVDV14
	}
	if p.asvd {
		c.Modes |= v8bis.ModeSVD
		c.SVD |= v8bisASVDNeed | v8bis.SVDV42 | v8bis.SVDV14
	}
	return c
}

// toV61 hands both ends over to the start-up of V.61 (ASVD).
func (p *v8bisPump) toV61() Status {
	p.logf("on to V.61")
	return p.handOver(V61, false)
}

// signal starts a signal.
//
//   - s: the signal.
//   - initiating: the initiating pair (else the responding pair).
//   - amp: the peak level.
func (p *v8bisPump) signal(s int, initiating bool, amp float32) {
	p.logf("%s out", SigName(s))
	p.sigTx.init(s, initiating, amp, p.rate)
	p.sigOn = true
}

// send queues a message after those that go out.
//
//   - m: the message.
func (p *v8bisPump) send(m v8bis.Msg) {
	with := ""
	if m.VARC() >= 0 {
		with = " (with V.ARC)"
	}
	p.logf("%s out%s", v8bis.TypeName(m.Type), with)
	p.msgTx.send(m.Encode())
}

// ourCL returns our CL: ours(), and V.ARC's block when V.ARC is offered
// (3.4 of the specification).
func (p *v8bisPump) ourCL() v8bis.Msg {
	m := v8bis.MsgOf(v8bis.CL, p.ours())
	if p.varc != 0 {
		m.AddVARC(varcFlags(p.varc, p.varcWires))
	}
	return m
}

// sendType queues a message of one octet (ACK, NAK).
//
//   - t: the type.
func (p *v8bisPump) sendType(t byte) { p.send(v8bis.MsgOf(t, v8bis.Caps{})) }

// tx returns our next sample: the signal, then the messages.
func (p *v8bisPump) tx() float32 {
	if p.sigOn {
		if !p.sigTx.done() {
			return p.sigTx.next()
		}
		p.sigOn = false
	}
	return p.msgTx.next()
}

// finish ends the transaction of the answerer once ours went out.
//
//   - fallback: V.8 without V.8 bis.
//   - why: the reason for the log.
func (p *v8bisPump) finish(fallback bool, why string) Status {
	p.logf("%s", why)
	p.fallback = fallback
	p.setState(vbFinish)
	return OK
}

// toV8 hands over to V.8: the caller with the answer tone that it
// heard.
//
//   - tone: the answer tone (AnsToneNone ...).
func (p *v8bisPump) toV8(tone int) Status {
	if p.caller {
		p.rt.AnswerTone = tone
	}
	p.logf("on to V.8")
	return p.handOver(p.rt.V8bisNext, false)
}

// chosen tells the modem the mode chosen.
//
//   - mode: V8bisData ...
func (p *v8bisPump) chosen(mode int) {
	p.logf("%s chosen", [...]string{V8bisData: "data", V8bisDSVD: "DSVD", V8bisASVD: "ASVD"}[mode])
	p.rt.V8bisMode = mode
}

// answerMS takes the MS of the caller (the answerer): V.ARC when the MS
// has its block and we offered V.ARC, ASVD or DSVD when we offered it
// and the MS has what it needs, or data with a modulation that we have;
// NAK(3) for another mode.
//
//   - m: the MS.
func (p *v8bisPump) answerMS(m *v8bis.Msg) Status {
	c := v8bis.CapsOf(m)
	mods := c.Data & v8bis.DataMods
	switch {
	case m.VARC() >= 0 && mods == 0:
		if p.varc == 0 || c.Modes&v8bis.ModeData == 0 {
			p.sendType(v8bis.NAK3)
			return p.finish(true, "MS: a V.ARC that we do not have")
		}
		if c.ID&v8bis.IDACK1 != 0 {
			p.sendType(v8bis.ACK1)
		}
		p.chosen(V8bisData)
		return p.finish(false, "MS: V.ARC, V.8 next")
	case c.Modes&v8bis.ModeSVD != 0 && c.SVD&v8bis.SVDV70 == 0 && c.SVD&v8bisASVDNeed != 0:
		if !p.asvd || c.Modes&v8bis.ModeData != 0 || c.ID&v8bis.IDShortV8 != 0 {
			p.sendType(v8bis.NAK3)
			return p.finish(true, "MS: an ASVD that we do not have")
		}
		if c.ID&v8bis.IDACK1 != 0 {
			p.sendType(v8bis.ACK1)
		}
		p.chosen(V8bisASVD)
		p.toASVD = true
		return p.finish(false, "MS: ASVD")
	case c.Modes&v8bis.ModeSVD != 0:
		if !p.dsvd || c.Modes&v8bis.ModeData != 0 || c.SVD&v8bisDSVDNeed != v8bisDSVDNeed ||
			c.SVD&v8bisDSVDMods == 0 || c.ID&v8bis.IDShortV8 != 0 {
			p.sendType(v8bis.NAK3)
			return p.finish(true, "MS: a DSVD that we do not have")
		}
		if c.ID&v8bis.IDACK1 != 0 {
			p.sendType(v8bis.ACK1)
		}
		p.chosen(V8bisDSVD)
		return p.finish(false, "MS: DSVD")
	case c.Modes&v8bis.ModeData == 0 || c.ID&v8bis.IDShortV8 != 0 ||
		(mods != 0 && mods&v8bisOurs.Data == 0):
		p.sendType(v8bis.NAK3)
		return p.finish(true, "MS: a mode that we do not have")
	}
	if c.ID&v8bis.IDACK1 != 0 {
		p.sendType(v8bis.ACK1)
	}
	p.chosen(V8bisData)
	return p.finish(false, "MS: data")
}

// callerCL takes the CL of the answerer (the caller) and sends our MS:
// V.ARC when both offer it, else DSVD when both offer it (V.70, V.76, the faster modulation that both
// have, V.14 if both have it), else ASVD when both offer it (V.61, V.42
// and V.14 where both have them), else the data mode with the best
// modulation of both.
//
//   - cl: the CL.
func (p *v8bisPump) callerCL(cl *v8bis.Msg) Status {
	c := v8bis.CapsOf(cl)
	// V.ARC at both ends: an MS with the block and no modulation
	if p.varc != 0 && cl.VARC() >= 0 && c.Modes&v8bis.ModeData != 0 {
		m := v8bis.MsgOf(v8bis.MS, v8bis.Caps{ID: v8bis.IDACK1, Modes: v8bis.ModeData, Data: v8bis.DataTransparent})
		m.AddVARC(varcFlags(p.varc, p.varcWires))
		p.send(m)
		p.logf("CL: V.ARC at both ends, V.8 next")
		p.chosen(V8bisData)
		p.setState(vbWaitACK)
		return OK
	}
	svd := c.SVD & p.ours().SVD
	if p.dsvd && c.Modes&v8bis.ModeSVD != 0 && svd&v8bisDSVDNeed == v8bisDSVDNeed && svd&v8bisDSVDMods != 0 {
		mod := uint32(v8bis.SVDV32bis)
		if svd&v8bis.SVDV34 != 0 {
			mod = v8bis.SVDV34
		}
		ms := v8bis.Caps{ID: v8bis.IDACK1 | c.ID&v8bis.IDV8, Modes: v8bis.ModeSVD,
			SVD: v8bisDSVDNeed | svd&v8bis.SVDV14 | mod}
		p.send(v8bis.MsgOf(v8bis.MS, ms))
		p.chosen(V8bisDSVD)
		p.setState(vbWaitACK)
		return OK
	}
	if p.asvd && c.Modes&v8bis.ModeSVD != 0 && svd&v8bisASVDNeed != 0 {
		// (no V.8 after it: IDV8 clear)
		ms := v8bis.Caps{ID: v8bis.IDACK1, Modes: v8bis.ModeSVD,
			SVD: v8bisASVDNeed | svd&(v8bis.SVDV42|v8bis.SVDV14)}
		p.send(v8bis.MsgOf(v8bis.MS, ms))
		p.chosen(V8bisASVD)
		p.toASVD = true
		p.setState(vbWaitACK)
		return OK
	}
	if c.Modes&v8bis.ModeData == 0 {
		p.logf("CL: no data mode")
		p.setState(vbAnswer)
		return OK
	}
	both := c.Data & v8bisOurs.Data
	var ms v8bis.Caps
	for _, b := range v8bisBest {
		if both&b != 0 {
			ms.Data = b
			break
		}
	}
	if ms.Data == 0 {
		p.logf("CL: no modulation in common")
		p.setState(vbAnswer)
		return OK
	}
	ms.ID = v8bis.IDACK1 | c.ID&v8bis.IDV8
	ms.Modes = v8bis.ModeData
	ms.Data |= both & (v8bis.DataV42 | v8bis.DataV42bis)
	p.send(v8bis.MsgOf(v8bis.MS, ms))
	p.chosen(V8bisData)
	p.setState(vbWaitACK)
	return OK
}

// message takes a message of the remote.
//
//   - m: the message.
func (p *v8bisPump) message(m *v8bis.Msg) Status {
	c := v8bis.CapsOf(m)
	with := ""
	if m.VARC() >= 0 {
		with = ", V.ARC"
	}
	p.logf("%s in (revision %d, I %02x, modes %02x, data %06x%s)", v8bis.TypeName(m.Type), m.Rev, c.ID, c.Modes, c.Data, with)
	switch p.state {
	case vbMR, vbCL:
		if m.Type == v8bis.MS {
			return p.answerMS(m)
		}
		return p.finish(true, "a message out of turn")
	case vbESi, vbWaitCL:
		if m.Type == v8bis.CL {
			return p.callerCL(m)
		}
		// (MS, CLR: the answering modem would be the caller of V.8)
		p.logf("%s: not done here", v8bis.TypeName(m.Type))
		p.setState(vbAnswer)
	case vbWaitACK:
		// the caller of V.8 when it hears ANSam
		if m.Type == v8bis.ACK1 {
			p.acked = true
			// ASVD: the start-up of V.61, its answer tone next
			if p.toASVD {
				return p.toV61()
			}
		} else {
			// a NAK: the MS (DSVD, ASVD) is not taken
			p.logf("no ACK(1)")
			p.chosen(V8bisData)
			p.toASVD = false
		}
		p.setState(vbAnswer)
	}
	return OK
}

// answerTone runs the answer tone detector of the caller. It returns
// AnsTone2100 or AnsTone2225 when one was on for 100 ms (after our MS)
// or 300 ms, else AnsToneNone.
//
//   - x: the sample.
func (p *v8bisPump) answerTone(x float32) int {
	p.blkE += x * x
	p.g2225.Run(x)
	if !p.g2100.Run(x) {
		return AnsToneNone
	}
	bp, min := p.blkE/float32(p.g2100.Len), dsp.TonePower(150)
	p.blkE = 0
	p.run2100 = count(p.g2100.Power > 0.6*bp && bp > min, p.run2100)
	p.run2225 = count(p.g2225.Power > 0.6*bp && bp > min, p.run2225)
	need := 30
	if p.state == vbWaitACK || p.acked {
		need = 10
	}
	switch {
	case p.run2100 >= need:
		return AnsTone2100
	case p.run2225 >= need:
		return AnsTone2225
	}
	return AnsToneNone
}

// inTransaction tells that the state takes messages: an invalid frame
// there gets NAK(1).
func (p *v8bisPump) inTransaction() bool {
	switch p.state {
	case vbMR, vbCL, vbESi, vbWaitCL, vbWaitACK:
		return true
	}
	return false
}

// sample takes a sample and returns ours: the receivers, then the step
// of the transaction.
func (p *v8bisPump) sample(x float32) (float32, Status) {
	sig := p.sigRx.run(x)
	tone := AnsToneNone
	if p.caller {
		tone = p.answerTone(x)
	}
	p.msgRx.run(x)
	y := p.tx()

	if p.state == vbFinish {
		if p.sigOn || !p.msgTx.idle() {
			return y, OK
		}
		if p.fallback {
			p.logf("V.8 without V.8 bis")
		}
		if p.toASVD {
			return y, p.toV61()
		}
		return y, p.toV8(AnsToneNone)
	}
	// an invalid frame (9.8): NAK(1)
	if p.msgRx.bad != 0 && p.inTransaction() {
		p.msgRx.bad, p.msgRx.msgs = 0, nil
		p.sendType(v8bis.NAK1)
		return y, p.finish(true, "an invalid frame")
	}
	p.msgRx.bad = 0
	for len(p.msgRx.msgs) > 0 {
		f := p.msgRx.msgs[0]
		p.msgRx.msgs = p.msgRx.msgs[1:]
		m, ok := v8bis.Decode(f)
		if !ok {
			p.logf("a message that we cannot read")
			// a known type with fields that we cannot read: NAK(1)
			// (6.8, 9.8); an unknown type is ignored (8.3.1)
			if v8bis.TypeName(f[0]&0x0f) != "?" && p.inTransaction() {
				p.msgRx.msgs = nil
				p.sendType(v8bis.NAK1)
				return y, p.finish(true, "a message that we cannot read")
			}
			continue
		}
		if r := p.message(&m); r != OK {
			return y, r
		}
	}

	switch p.state {
	case vbSilence:
		// 400 ms at least (10.2.2)
		if p.count >= p.ms(400) {
			p.signal(SigMRe, true, v8bisAmpE)
			p.setState(vbMR)
		}
	case vbMR:
		switch {
		case sig == SigCRd:
			p.logf("CRd in")
			p.send(p.ourCL())
			p.setState(vbCL)
		case sig == SigMRd:
			return y, p.finish(true, "MRd in: not done here")
		case p.count >= p.ms(3500):
			return y, p.finish(true, "no answer to MRe")
		}
	case vbCL:
		if p.count >= p.ms(5000) {
			return y, p.finish(true, "no MS")
		}
	case vbStart:
		// the end of its segment 2
		if p.count < p.ms(100) {
			break
		}
		switch p.heard {
		case SigESi:
			p.setState(vbESi)
		case SigMRe, SigCRe, SigMRd, SigCRd:
			p.signal(SigCRd, false, v8bisAmpMsg)
			p.setState(vbWaitCL)
		default:
			p.setState(vbAnswer)
		}
	case vbESi:
		if p.count >= p.ms(2000) {
			p.logf("no message after ESi")
			p.setState(vbAnswer)
		}
	case vbWaitCL:
		if p.count >= p.ms(5000) {
			p.logf("no CL")
			p.setState(vbAnswer)
		}
	case vbWaitACK:
		// ANSam (V.61's ANS): the ACK(1) was lost
		if tone == AnsTone2100 && p.toASVD {
			return y, p.toV61()
		}
		if tone == AnsTone2100 {
			return y, p.toV8(AnsTone2100)
		}
		if p.count >= p.ms(5000) {
			p.logf("no ACK(1)")
			p.setState(vbAnswer)
		}
	case vbAnswer:
		if tone != AnsToneNone {
			return y, p.toV8(tone)
		}
	}
	return y, OK
}
