// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import "github.com/D-Modem/dmodem-go/t38"

// With Config.T38 the machine runs on IFP packets in place of the
// modulations, as a T.38 terminal. It is a port of the T.38 part of
// dsp/t30.cpp.
//
// Each transmission is a no-signal indicator and 75 ms, the indicator of
// the modulation and the time of its training (V.21: a second of
// flags), then its data, paced as the modulation would send it (HDLC
// frames without their FCS, T.4 data and the zeros of the TCF). The
// last data has the end of the signal, then a tail and no-signal follow.
// What comes in is taken the same way: a sig-end or a no-signal is the
// end of the carrier.

// The transmissions over T.38.
const (
	t38TxNone = iota
	t38TxV21
	t38TxTCF
	t38TxPage
	t38TxECM
)

// The steps of a transmission over T.38.
const (
	t38StepSilence = iota // no-signal, 75 ms
	t38StepTrain          // the indicator, the training
	t38StepData
	t38StepTail // after the end, then no-signal
)

const (
	t38ChunkMax = 300 // data octets in a packet
	t38V21Max   = 7   // V.21 octets in a packet (T.38 7.5)
)

// t38Term is the state of the T.38 terminal of a machine.
type t38Term struct {
	// sending
	kind      int
	step      int
	wait      int  // samples left in the step, -1: not started
	acc       int  // the time of the data: bits x sample rate
	due       int  // octets that the line had time for
	debt      int  // octets of time to go first (an FCS and a flag)
	lastInd   int  // the indicator sent last
	longTrain bool // V.17: the long training
	frame     []byte
	next      []byte
	framePos  int
	haveFrame bool
	t4Pos     int // T.4 octets sent
	t4Len     int
	// receiving
	hdlc     []byte // the V.21 frame so far
	ecm      []byte // the ECM frame so far
	hdlcLost bool   // a packet of the frame was lost
	ecmLost  bool
	heard    bool // the fast modulation came
}

// rxStart starts the reception of a fast modulation.
func (t *t38Term) rxStart() {
	t.heard = false
	t.ecm = t.ecm[:0]
	t.ecmLost = false
}

// t38Start starts a transmission of kind. Its packets go by
// t38TxSample. V.17 pages and ECM blocks use the short training (not
// after CTC), and the TCF the long training.
func (m *Machine) t38Start(kind int) {
	t := &m.t38
	t.kind = kind
	t.step = t38StepSilence
	t.wait = -1
	t.acc, t.due, t.debt = 0, 0, 0
	t.longTrain = kind == t38TxTCF || (kind == t38TxECM && m.ecmLongTrain)
	t.haveFrame = false
	t.framePos = 0
	t.t4Pos = 0
	switch kind {
	case t38TxTCF:
		t.t4Len = m.tcfBits / 8
	case t38TxPage:
		t.t4Len = (m.pageBits.N + 7) / 8
	default:
		t.t4Len = 0
	}
}

// t38Ind sends an indicator, unless it is the last one sent.
func (m *Machine) t38Ind(ind t38.Indicator) {
	if int(ind) == m.t38.lastInd {
		return
	}
	m.t38.lastInd = int(ind)
	if m.cfg.T38Tx != nil {
		p := t38.Indication(ind)
		m.cfg.T38Tx(&p)
	}
}

// t38Data sends a data packet of the modulation of the transmission.
//
//   - typ: the field type of d.
//   - d: the data; no field when it is empty.
//   - end: a field without data after it; -1 for none.
func (m *Machine) t38Data(typ t38.FieldType, d []byte, end t38.FieldType) {
	p := t38.IFP{Data: true, Type: int(rates[m.rateIdx].t38Data)}
	if m.t38.kind == t38TxV21 {
		p.Type = int(t38.DataV21)
	}
	if len(d) > 0 {
		p.Fields = append(p.Fields, t38.Field{Type: typ, Data: d})
	}
	if end >= 0 {
		p.Fields = append(p.Fields, t38.Field{Type: end})
	}
	if m.cfg.T38Tx != nil {
		m.cfg.T38Tx(&p)
	}
}

// t38GetFrame returns the next HDLC frame of the transmission, with
// its octets in the T.38 bit order: our V.21 frames, or the frames of
// the ECM block (FCD, RCP). It returns nil after the last one.
func (m *Machine) t38GetFrame() []byte {
	buf := make([]byte, 4+ecmSize)
	var n int
	if m.t38.kind == t38TxV21 {
		n = m.nextV21Frame(buf)
	} else {
		n = m.nextECMFrame(buf)
	}
	if n < 0 {
		return nil
	}
	t38.Reverse(buf[:n], buf[:n])
	return buf[:n]
}

// t38Flush sends the data that the line had time for (due octets), in
// packets of the size for the modulation; the last one with its end,
// then the tail.
func (m *Machine) t38Flush() {
	t := &m.t38
	limit := t38ChunkMax
	switch {
	case t.kind == t38TxV21:
		limit = t38V21Max
	case m.cfg.T38MaxData > 0 && m.cfg.T38MaxData < t38ChunkMax:
		limit = m.cfg.T38MaxData
	}
	for m.txOn && t.step == t38StepData && t.due > 0 {
		n := min(t.due, limit)
		if t.kind == t38TxV21 || t.kind == t38TxECM {
			if !t.haveFrame {
				t.frame = m.t38GetFrame()
				t.framePos = 0
				t.haveFrame = true
				if t.frame == nil {
					// No frame at all.
					m.t38Data(0, nil, t38.HdlcSigEnd)
					m.t38Tail(100)
					break
				}
			}
			left := len(t.frame) - t.framePos
			if n < left {
				m.t38Data(t38.HdlcData, t.frame[t.framePos:t.framePos+n], -1)
				t.framePos += n
				t.due -= n
				continue
			}
			// The rest of the frame: is it the last one?
			t.next = m.t38GetFrame()
			end := t38.HdlcFcsOK
			if t.next == nil {
				end = t38.HdlcFcsOKSigEnd
			}
			m.t38Data(t38.HdlcData, t.frame[t.framePos:], end)
			t.due -= left
			t.debt = 3 // its FCS and a flag
			if t.next == nil {
				m.t38Tail(100)
				break
			}
			t.frame, t.framePos = t.next, 0
			continue
		}
		// T.4: the zeros of the TCF, or the octets of the page.
		last := n >= t.t4Len-t.t4Pos
		if last {
			n = t.t4Len - t.t4Pos
		}
		buf := make([]byte, n)
		if t.kind == t38TxPage {
			for k := range n * 8 {
				b := (t.t4Pos+k/8)*8 + k%8
				if b < m.pageBits.N && m.pageBits.Get(b) != 0 {
					buf[k/8] |= 0x80 >> (k % 8)
				}
			}
		}
		typ := t38.T4Data
		if last {
			typ = t38.T4SigEnd
		}
		m.t38Data(typ, buf, -1)
		t.t4Pos += n
		t.due -= n
		if last {
			m.t38Tail(60)
			break
		}
	}
	if t.step != t38StepData {
		t.due = 0
	}
}

// t38Tail starts the tail of ms after the end of the data.
func (m *Machine) t38Tail(ms int) {
	m.t38.step = t38StepTail
	m.t38.wait = m.ms(ms)
}

// t38TxSample is the time of a sample in a transmission: its steps,
// and in its data the octets that the modulation would have sent by
// then.
func (m *Machine) t38TxSample() {
	t := &m.t38
	r := &rates[m.rateIdx]
	fast := t.kind != t38TxV21
	if t.step == t38StepData {
		if fast {
			t.acc += r.bps
		} else {
			t.acc += 300
		}
		if t.acc >= 8*m.cfg.Rate {
			t.acc -= 8 * m.cfg.Rate
			if t.debt > 0 {
				t.debt--
			} else {
				t.due++
			}
			if t.due >= t38ChunkMax {
				m.t38Flush()
			}
		}
		return
	}
	if t.step == t38StepSilence && t.wait < 0 {
		m.t38Ind(t38.IndNoSignal)
		t.wait = m.ms(75)
	}
	if t.wait--; t.wait > 0 {
		return
	}
	switch t.step {
	case t38StepSilence:
		// The indicator, and the time of the training (HDLC: and of
		// its flags; V.21 a second, ECM 200 ms).
		if !fast {
			m.t38Ind(t38.IndV21Preamble)
			t.wait = m.ms(1000)
			break
		}
		ind, ms := r.t38Ind, r.trainMs
		if t.longTrain {
			ms = r.longTrainMs
			if r.family == 2 {
				ind++
			}
		}
		if t.kind == t38TxECM {
			ms += 200
		}
		m.t38Ind(ind)
		t.wait = m.ms(ms)
	case t38StepTrain:
		t.step = t38StepData
		return
	default:
		// The tail is over.
		m.t38Ind(t38.IndNoSignal)
		t.kind = t38TxNone
		m.txDone()
		return
	}
	t.step = t38StepTrain
}

// t38Sample is the time of a sample on T.38: the transmission, else
// CED as its indicator (after 200 ms of no-signal), and the end of a
// gap. There is no CNG: the call is on T.38 because it is a fax call,
// and a gateway that plays a CNG can hold what comes after it until it
// hears the V.21 of the other machine.
func (m *Machine) t38Sample() {
	if m.txOn {
		m.t38TxSample()
		return
	}
	c := m.count
	if m.hdx != nil {
		// V.34 over T.38: the packets of the modem; answering, the
		// ANSam in place of CED; only the gaps go by
		switch {
		case m.state == sCED && c == m.ms(ansSilenceMs):
			m.t38Ind(t38.IndV8Ansam)
		case m.state == sGap:
			if m.gap--; m.gap <= 0 {
				m.afterGap()
			}
		}
		return
	}
	switch m.state {
	case sCNG:
		if m.cng && c == 0 {
			m.t38Ind(t38.IndNoSignal)
		}
	case sCED:
		switch {
		case c == 0:
			m.t38Ind(t38.IndNoSignal)
		case c == m.ms(ansSilenceMs):
			m.t38Ind(t38.IndCED)
		case c >= m.ms(ansSilenceMs+cedMs+ansGapMs):
			m.sendDIS()
		}
	case sGap:
		if m.gap--; m.gap <= 0 {
			m.afterGap()
		}
	}
}

// t38FrameIn takes a V.21 frame that came whole (the far end found its
// FCS good) into the message. The final frame makes the message ready.
func (m *Machine) t38FrameIn(d []byte) {
	if len(d) < 3 || len(m.msg) >= maxFrames*2 || d[0] != hdlcAddr {
		return
	}
	m.msg = append(m.msg, append([]byte(nil), d...))
	if d[1]&hdlcFinal != 0 {
		m.msgDone = true
	}
}

// t38T4In takes T.4 octets (the first bit at the top): the longest run
// of zeros of the TCF, or the bits of the page up to its RTC.
func (m *Machine) t38T4In(d []byte) {
	for k := range len(d) * 8 {
		bit := int(d[k/8]>>(7-k%8)) & 1
		switch {
		case m.state == sRxTCF:
			m.tcfTrained = true
			if bit != 0 {
				m.zeroRun = 0
			} else if m.zeroRun++; m.zeroRun > m.maxZeroRun {
				m.maxZeroRun = m.zeroRun
			}
		case m.state == sRxPage && m.rxPage != nil:
			m.pageHeard = true
			m.t4rx.Bit(bit)
			if m.t4rx.LineTooLong(rates[m.rateIdx].bps) {
				// A scan line of more than 13 s: disconnect.
				m.rxPage = nil
				m.stopFast()
				m.sendDCN(ErrPage)
				return
			}
			if m.t4rx.Done {
				// RTC: the rest is no page.
				m.pageDone()
				return
			}
		default:
			return
		}
	}
	if m.state == sRxPage {
		m.startTimer(t2Ms) // a page can take minutes
	}
}

// t38SignalEnd handles the end of the carrier (a sig-end, or a
// no-signal): the TCF, the page or the ECM block is over, and a message
// without its final frame ends.
func (m *Machine) t38SignalEnd() {
	switch {
	case m.state == sRxTCF && m.tcfTrained:
		m.tcfDone()
	case m.state == sRxPage && m.rxPage != nil && m.pageHeard:
		m.pageDone()
	case m.state == sRxECM && m.t38.heard:
		m.ecmBlockEnd()
	}
	if len(m.msg) > 0 {
		m.takeMessage()
	}
}

// t38Append appends the data of a field to a frame so far, in the T.30
// bit order, when the frame stays below limit octets.
func t38Append(frame, d []byte, limit int) []byte {
	if len(frame)+len(d) > limit {
		return frame
	}
	at := len(frame)
	frame = append(frame, d...)
	t38.Reverse(frame[at:], frame[at:])
	return frame
}

// T38Rx takes an IFP packet that came: the indicators for the carrier,
// the V.21 frames into messages, and the data of the fast modulation to
// the TCF, the page or the ECM block.
//
//   - p: the packet.
func (m *Machine) T38Rx(p *t38.IFP) {
	if m.state == sDone {
		return
	}
	// (V.34 over T.38: the V.8 and V.34 packets are the modem's)
	if v, ok := m.hdx.(*t38V34); ok && m.cfg.T38 && v.rx(p) {
		return
	}
	t := &m.t38
	if !p.Data {
		switch ind := t38.Indicator(p.Type); {
		case ind == t38.IndNoSignal:
			m.t38SignalEnd()
		case ind == t38.IndV21Preamble:
			t.hdlc, t.hdlcLost = t.hdlc[:0], false
			// The answer has begun (its flags): T4 again for its
			// frames, as a gateway between can be late with them.
			if m.timer > 0 && m.timer < m.ms(t4Ms) {
				m.startTimer(t4Ms)
			}
		case ind >= t38.IndV27_2400 && ind <= t38.IndV17_14400Long:
			t.heard = true
			if m.state == sRxPage {
				m.pageHeard = true
			}
		}
		return
	}
	if p.Type == int(t38.DataV21) {
		end := false
		for _, f := range p.Fields {
			switch f.Type {
			case t38.HdlcData:
				t.hdlc = t38Append(t.hdlc, f.Data, rxFrameMax)
			case t38.HdlcFcsOK, t38.HdlcFcsOKSigEnd:
				if t.hdlcLost {
					m.log("t30: T.38 frame: a packet of it lost")
				} else {
					m.t38FrameIn(t.hdlc)
				}
				t.hdlc, t.hdlcLost = t.hdlc[:0], false
				end = end || f.Type == t38.HdlcFcsOKSigEnd
			case t38.HdlcFcsBad, t38.HdlcFcsBadSigEnd, t38.HdlcSigEnd:
				m.log("t30: T.38 frame: end or bad FCS")
				t.hdlc, t.hdlcLost = t.hdlc[:0], false
				end = end || f.Type != t38.HdlcFcsBad
			}
		}
		if m.msgDone || (end && len(m.msg) > 0) {
			m.takeMessage()
		}
		return
	}
	// The fast modulation. An ECM block has HDLC data only: T.4 data
	// then is late (the end of a TCF made again from the redundancy
	// after a burst of lost packets). It does not count as the signal
	// of the block, and its end does not end the block.
	for _, f := range p.Fields {
		if m.state == sDone {
			break
		}
		t4 := f.Type == t38.T4Data || f.Type == t38.T4SigEnd
		if t4 && m.state == sRxECM {
			continue
		}
		t.heard = true
		switch f.Type {
		case t38.T4Data, t38.T4SigEnd:
			m.t38T4In(f.Data)
			if f.Type == t38.T4SigEnd {
				m.t38SignalEnd()
			}
		case t38.HdlcData:
			if m.state == sRxECM && len(t.ecm)+len(f.Data) <= ecmRxMax {
				t.ecm = t38Append(t.ecm, f.Data, ecmRxMax)
				m.startTimer(t2Ms)
			}
		case t38.HdlcFcsOK, t38.HdlcFcsOKSigEnd:
			if m.state == sRxECM && !t.ecmLost {
				m.ecmFrameIn(t.ecm)
			}
			t.ecm, t.ecmLost = t.ecm[:0], false
			if f.Type == t38.HdlcFcsOKSigEnd {
				m.t38SignalEnd()
			}
		case t38.HdlcFcsBad, t38.HdlcFcsBadSigEnd, t38.HdlcSigEnd:
			t.ecm, t.ecmLost = t.ecm[:0], false
			if f.Type != t38.HdlcFcsBad {
				m.t38SignalEnd()
			}
		}
	}
	// RCP: the block is over.
	if m.state == sRxECM && m.ecmRCP > 0 {
		m.ecmBlockEnd()
	}
}

// T38Lost tells that an IFP packet was lost: the HDLC frames that it
// was in are not taken (a missing ECM frame is asked for again with
// PPR, and a V.21 frame by the timers), rather than taken with a gap at
// their FCS-OK. This holds until the end of the frame.
func (m *Machine) T38Lost() {
	m.t38.hdlcLost = true
	m.t38.ecmLost = true
	if v, ok := m.hdx.(*t38V34); ok && m.cfg.T38 {
		v.lost()
	}
}

// T38Time lets n samples of time go by on T.38: what goes out by then,
// and the timers.
//
//   - n: the number of samples.
func (m *Machine) T38Time(n int) {
	// V.34 over T.38: the time of the modem first (its calls move the
	// machine)
	if m.hdx != nil && m.cfg.T38 && m.state != sDone {
		m.hdxProcess(nil, nil, n)
	}
	for range n {
		if m.state == sDone {
			return
		}
		m.t38Sample()
		m.step()
	}
	if m.state != sDone {
		m.t38Flush()
	}
}

// SetT38 changes the line to T.38 from now on, or back to the audio (a
// re-INVITE of the call). What was going out starts again from its
// start. The machine stays on the audio when V.34 half-duplex has the
// line.
//
//   - on: T.38 from now on; false: the audio.
//   - maxData: as Config.T38MaxData (used when on).
//   - localTCF: as Config.T38LocalTCF (used when on).
func (m *Machine) SetT38(on bool, maxData int, localTCF bool) {
	if on {
		m.cfg.T38MaxData, m.cfg.T38LocalTCF = maxData, localTCF
	}
	if on == m.cfg.T38 {
		return
	}
	if m.hdx != nil {
		m.log("t30: on V.34 half-duplex: no T.38")
		return
	}
	m.log("t30: T.38 %v from now on, in %v", on, m.state)
	wasFast := m.fastOn
	m.stopFast()
	m.cfg.T38 = on
	m.t38.kind = t38TxNone
	m.t38.lastInd = -1
	m.restartV21()
	if wasFast {
		m.startFast(false)
	}
	switch {
	case m.txOn:
		// What was going out, again from its start.
		m.txOn = false
		switch m.state {
		case sTxFrames:
			m.sendFrames(m.afterTx)
		case sTCF:
			// Local TCF: none on T.38, the CFR next.
			if on && localTCF {
				m.txOn = true
				m.txDone()
			} else {
				m.sendTCF()
			}
		case sPage:
			m.sendPage()
		case sECMTx:
			m.sendECMBurst()
		}
	case on && m.state == sCED && m.count >= m.ms(ansSilenceMs):
		m.t38Ind(t38.IndCED)
	}
}
