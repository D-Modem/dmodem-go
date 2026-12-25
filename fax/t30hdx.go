// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import "github.com/D-Modem/dmodem-go/pump"

// V.34 half-duplex (T.30 Annex F). The modem has the line from the
// start: V.8 in place of CNG and CED. When V.8 finds no V.34 fax at the
// other end, the modem goes and the call goes on with V.21 and the fax
// modulations. Once the control channel is up, the messages go on it as
// HDLC frames, and the ECM blocks go on the primary channel. There is
// no TCF, and the rate is the modem's.

// hdxBlock is the samples that the modem takes at a time.
const hdxBlock = 160

// hdxHost gives the machine's bits and events to the half-duplex modem,
// so that the machine itself does not show the modem's interface.
type hdxHost struct{ m *Machine }

// GetBit returns the machine's next bit (pump.HdxHost).
func (h hdxHost) GetBit(primary bool) int { return h.m.hdxGetBit(primary) }

// PutBit takes a bit from the modem (pump.HdxHost).
func (h hdxHost) PutBit(primary bool, bit int) { h.m.hdxPutBit(primary, bit) }

// Event takes an event of the modem (pump.HdxHost).
func (h hdxHost) Event(ev pump.HdxEvent) { h.m.hdxEvent(ev) }

// hdxStart makes the half-duplex modem, if the configuration asks for
// V.34 (or V.34 over T.38) and ECM. Without a modem the call goes on with V.21.
func (m *Machine) hdxStart() {
	if m.cfg.T38 && m.cfg.T38V34 && m.cfg.ECM && m.cfg.T38Tx != nil {
		// (over T.38: its V.8 and V.34 packets in place of the pump)
		m.hdx = newT38V34(m.cfg.Sending, !m.cfg.V34Poll, m.cfg.Rate, hdxHost{m}, m.cfg.T38Tx, m.cfg.T38MaxData)
		return
	}
	if !m.cfg.V34 || !m.cfg.ECM || m.cfg.T38 {
		return
	}
	pc := pump.Config{Caller: m.cfg.Sending, Rate: m.cfg.Rate, MaxRate: m.cfg.V34MaxBps, Log: m.cfg.Log}
	// (V.8's call function: the caller sends, or it polls)
	h, err := pump.NewV34Hdx(pc, !m.cfg.V34Poll, hdxHost{m})
	if err != nil {
		m.log("t30: no V.34 half-duplex modem: %v", err)
		return
	}
	m.hdx = h
}

// hdxDrop removes the modem when V.8 found no V.34 half-duplex fax at
// the other end. The call goes on with V.21: answering, our DIS (the
// ANSam was the CED); calling, the DIS that came, or CNG until it
// comes.
func (m *Machine) hdxDrop() {
	m.log("t30: no V.34 half-duplex: V.21 and the fax modulations")
	m.hdx = nil
	if !m.cfg.Sending && m.state == sCED {
		m.gapThen(responseGapMs, m.sendDIS)
	}
}

// hdxGetBit returns the modem's next bit.
//
//   - primary: on the primary channel, the ECM block's bits (-1 at its
//     end); else our frames on the control channel, or flags.
func (m *Machine) hdxGetBit(primary bool) int {
	if primary {
		if m.state != sECMTx || m.priEnd {
			return -1
		}
		b := m.ecmTx.Bit()
		if b == BitEnd {
			m.priEnd = true
			return -1
		}
		return b
	}
	if m.ccTx {
		if b := m.v21Tx.Bit(); b != BitEnd {
			return b
		}
		// The frames went: the next step may start a new message.
		m.ccTx = false
		m.txDone()
		if m.ccTx {
			return m.v21Tx.Bit()
		}
	}
	b := 0x7e >> m.ccFlag & 1
	m.ccFlag = (m.ccFlag + 1) & 7
	return b
}

// hdxPutBit takes a bit from the modem.
//
//   - primary: the bit is of the ECM block, else of the remote's frames
//     on the control channel.
//   - bit: the bit.
func (m *Machine) hdxPutBit(primary bool, bit int) {
	if m.state == sDone {
		return
	}
	if primary {
		if m.state == sRxECM {
			m.ecmRxHdlc.Bit(bit)
			// A block can take longer than T2: the timer is for its
			// start, and for the bits that stop.
			m.startTimer(t2Ms)
		}
		return
	}
	m.v21Rx.Bit(bit)
	if m.msgDone {
		m.takeMessage()
	}
}

// hdxEvent takes an event of the modem.
//
//   - ev: the control channel is up (the first time: answering, our DIS
//     on it; after the primary channel: the PPS), or the primary
//     channel stopped (receiving: the command follows).
func (m *Machine) hdxEvent(ev pump.HdxEvent) {
	if m.state == sDone {
		return
	}
	switch ev {
	case pump.HdxCCUp:
		if !m.v34On {
			m.v34On = true
			m.cng = false
			m.restartV21()
			m.log("t30: V.34 half-duplex, the primary channel at %d bit/s", m.hdx.Rate())
			if !m.cfg.Sending {
				m.sendDIS()
			}
		} else if m.state == sECMTx {
			m.txDone()
		}
	case pump.HdxPrimaryDown:
		if m.state == sRxECM {
			m.ecmBlockEnd()
		}
	}
}

// hdxProcess runs the modem on n samples. It writes the modem's samples
// to out and returns true while the modem has the line. A modem that
// fails before its control channel was up goes (hdxDrop); after, the
// call ends.
//
//   - in: the samples from the line (nil: silence).
//   - out: the samples to the line (nil: none wanted).
//   - n: the number of samples.
func (m *Machine) hdxProcess(in, out []int16, n int) bool {
	var none, tmp [hdxBlock]int16
	for i := 0; i < n && m.hdx != nil; {
		k := min(n-i, hdxBlock)
		x, y := none[:k], tmp[:k]
		if in != nil {
			x = in[i : i+k]
		}
		if out != nil {
			y = out[i : i+k]
		}
		if m.hdx.Process(x, y) == pump.Error {
			if m.v34On {
				m.log("t30: V.34 failed")
				m.finish(ErrNoResponse)
				break
			}
			m.hdxDrop()
			break
		}
		i += k
	}
	return m.hdx != nil
}

// gotDCSV34 takes a DCS on V.34: the page settings that the sender
// chose. The rate is the modem's and there is no TCF: the CFR goes at
// once. Without ECM the call ends (T.30 Annex F).
//
//   - fif: the DCS's FIF.
func (m *Machine) gotDCSV34(fif []byte) {
	m.fine = getBit(fif, 15) != 0
	m.mr = getBit(fif, 16) != 0
	m.width = dcsWidth(fif)
	m.length = dcsLength(fif)
	m.duplex = dcsDuplex(fif)
	m.dcsCoding(fif)
	m.log("t30: DCS on V.34: fine %v, %s, ECM %v", m.fine, m.codingName(), m.ecmOn)
	if !m.ecmOn {
		m.sendDCN(ErrIncompatible)
		return
	}
	m.tries = 0
	m.newFrames()
	m.addFrame(fcfCFR, nil)
	m.hostEvent(EvTrained, 0)
	m.sendFrames(sRxPage) // startPageRx after
}

// sendECMBurstV34 sends the frames of ecmSend on the primary channel.
// We must be its source.
func (m *Machine) sendECMBurstV34() {
	if !m.hdx.Source() {
		m.log("t30: V.34: the remote sends the primary channel")
		m.sendDCN(ErrIncompatible)
		return
	}
	m.ecmTx.Start(4+ecmSize, 8*8, 3*8)
	m.priEnd = false
	m.hdx.Primary()
	m.ecmLongTrain = false
	m.setState(sECMTx)
	m.log("t30: ECM page %d block %d: %d frames (V.34)", m.ecmPage, m.ecmBlock, m.ecmFrames)
}
