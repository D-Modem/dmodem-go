// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

// Polling (T.30 5.3.6.1.4: CIG and DTC), the subaddress, selective
// polling and password frames, and the non-standard frames. It is a
// part of dsp/t30.cpp.

// nsfMax is the most octets of a non-standard frame's FIF that we send
// or keep.
const nsfMax = 90

// addNSF adds our non-standard frame (NSF, NSC or NSS: fcf) to the
// message, if Config.NSF has one.
func (m *Machine) addNSF(fcf int) {
	if len(m.cfg.NSF) > 0 {
		m.addFrame(fcf, m.cfg.NSF[:min(len(m.cfg.NSF), nsfMax)])
	}
}

// takeIdents keeps what the frames of a message tell of the remote:
// its identity (TSI, CSI or CIG), its non-standard frames, and the
// SUB, SEP and PWD (or SID) that we take.
func (m *Machine) takeIdents() {
	for _, f := range m.msg {
		if len(f) <= 3 {
			continue
		}
		raw, d := f[2], f[3:]
		switch {
		case raw == fcfNSF:
			m.remoteNSF = keepNSF(d)
		case raw == fcfNSC:
			m.remoteNSC = keepNSF(d)
		case raw&0xfe == fcfNSS:
			m.remoteNSS = keepNSF(d)
		// (the DTC's group: no X bit, the whole octet)
		case raw == fcfSEP:
			if m.cfg.TakeSep {
				m.remoteSep = getIdent(d)
			}
		case raw == fcfPWD:
			if m.cfg.TakePwd {
				m.remotePwd = getIdent(d)
			}
		case raw&0xfe == fcfTSI, raw&0xfe == fcfCSI:
			m.remoteID = getIdent(d)
		case raw&0xfe == fcfSUB:
			if m.cfg.TakeSub {
				m.remoteSub = getIdent(d)
			}
		case raw&0xfe == fcfSID:
			if m.cfg.TakePwd {
				m.remotePwd = getIdent(d)
			}
		}
	}
}

// keepNSF returns a copy of a non-standard frame's FIF, nsfMax octets
// at most.
func keepNSF(d []byte) []byte {
	return append([]byte(nil), d[:min(len(d), nsfMax)]...)
}

// sendDTC polls: CIG and DTC, what we receive as the DIS tells. We are
// the receiver from now on.
func (m *Machine) sendDTC() {
	m.cfg.Sending = false
	if m.cfg.ECM && m.ecmRx == nil {
		m.ecmRx = make([]byte, ecmFrames*ecmSize)
	}
	m.sendDISDTC(true)
}

// Poll polls the remote in place of the DCS: the machine, calling and
// waiting for its host after the DIS (WaitDCS), sends the CIG and the
// DTC, and then receives the remote's document. It tells that it
// polls: false when the remote has no document to be polled, or the
// machine does not wait there.
func (m *Machine) Poll() bool {
	if m.state != sHost || m.waiting != WaitDCS || m.xBit == 0 || getBit(m.dis, 9) == 0 {
		return false
	}
	// (V.34: V.8 said who sends)
	if m.v34On && m.hdx != nil && m.hdx.Source() {
		return false
	}
	m.waiting = WaitNone
	m.timer = 0
	m.tries = 0
	m.gapThen(responseGapMs, m.sendDTC)
	return true
}

// SetNSF sets the FIF of our next NSF, NSC or NSS, as Config.NSF (nil:
// none). The machine keeps a copy.
func (m *Machine) SetNSF(d []byte) {
	m.cfg.NSF = append([]byte(nil), d[:min(len(d), nsfMax)]...)
}
