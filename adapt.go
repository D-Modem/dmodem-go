// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/fax"
)

// Adaptive answer (+FAA=1, and class 6 always), a port of fax_found and
// its callers in core/modem.cpp. The modem answers as a data modem. A
// calling fax machine is found by its CNG, by a CNG burst cut short by
// our answer tone, by a V.8 CM of a fax call, by a caller silent
// through the whole automode chain, or by T.38. The call then goes to
// the fax engine as the answerer: class 1 (EvFaxFound "FAX", then the
// CONNECT of the implied +FTH=3), or the class 6 engine. A data caller
// gets a data call (DATA before CONNECT, not from class 6).

// The states of an adaptive answer.
const (
	adaptOff  = iota // none, or it is over
	adaptData        // from data mode
	adaptFax         // from fax mode (class 1 or 6)
)

// EvFaxFound tells that an adaptive answer found a fax caller: the call
// is a fax call now. Text is "FAX" (class 1), or "" (class 6, whose
// engine gives CONNECT FAX later).
const EvFaxFound EventKind = 7

// adaptState is the adaptive answer of a call.
type adaptState struct {
	next  bool // the next answer is adaptive (SetAdaptive)
	state int  // adaptOff, adaptData or adaptFax
	class int  // the fax class of a fax caller: 1 or 6
	cng   dsp.CngDetect
	cut   int   // the bursts cut short so far
	ansAt int64 // the clock when our answer tone starts
	data  bool  // the pump connected: DATA before the CONNECT
}

// SetAdaptive sets the adaptive answer (+FAA) of the calls that the
// modem answers in data mode or fax class 1: on, the modem answers as a
// data modem and takes a fax caller in class 1. Class 6 answers so
// always, as the ZyXEL modems do. A leased line does not.
func (m *Modem) SetAdaptive(on bool) {
	m.mu.Lock()
	m.ad.next = on
	m.mu.Unlock()
}

// adaptStart starts the adaptive answer of a call, if one was asked
// for. It returns the class to start the call in: 0 (data) when
// adaptive, else fclass. The lock is held.
//
//   - caller: the modem calls.
func (m *Modem) adaptStart(caller bool) int {
	m.ad.state, m.ad.data = adaptOff, false
	on := m.fclass == 6 || (m.ad.next && (m.fclass == 0 || m.fclass == 1 || m.fclass == 10))
	if caller || !on || m.S.Leased || m.cfg.Relay != nil || m.clearChannel() {
		return m.fclass
	}
	// (class 1.0 answers adaptively as class 1, with no V.34)
	m.ad.class = max(m.fclass, 1)
	if m.fclass == 10 {
		m.ad.class = 1
	}
	if m.t38.on {
		// (a call on T.38 from the start is a fax call)
		m.fclass = m.ad.class
		return m.fclass
	}
	m.ad.state = adaptData
	if m.fclass != 0 {
		m.ad.state = adaptFax
	}
	m.ad.cng.Init(8000, 0)
	m.ad.cut = 0
	// (the answering pump's answer tone after its 0.2 s of silence)
	m.ad.ansAt = m.clock + 8000/5
	m.rt.Adaptive = true
	from := "data"
	if m.fclass != 0 {
		from = "fax"
	}
	m.logf("dmodem: adaptive answer (from %s mode)", from)
	return 0
}

// adaptListen looks for a fax caller's CNG in the samples that came,
// while the data handshake runs. It tells that it found one (the call
// is a fax call now). The lock is held.
func (m *Modem) adaptListen(in []int16) bool {
	if m.ad.state == adaptOff || m.state != Connecting {
		return false
	}
	for _, x := range in {
		m.ad.cng.Sample(float32(x))
	}
	if m.ad.cng.Bursts > 0 {
		m.faxFound("CNG")
		return true
	}
	// A burst cut short as our answer tone starts: a fax machine that
	// stops its CNG when it hears it, silent until the DIS.
	if m.ad.cng.Cut != m.ad.cut {
		m.ad.cut = m.ad.cng.Cut
		if m.clock >= m.ad.ansAt && m.clock-m.ad.ansAt <= 8000*3/2 {
			m.faxFound("CNG cut short by the answer tone")
			return true
		}
	}
	return false
}

// adaptConnect takes the data connection of an adaptive answer: DATA
// before its CONNECT (not from class 6, which stays class 6). The lock
// is held.
func (m *Modem) adaptConnect() {
	if m.ad.state == adaptOff {
		return
	}
	m.ad.data = !(m.ad.state == adaptFax && m.ad.class == 6)
	m.ad.state = adaptOff
}

// faxFound makes the call a fax call: the fax engine answers, with the
// answer tone that the data pump sent already counted in its CED. The
// lock is held.
//
//   - why: what showed the fax caller, for the log.
func (m *Modem) faxFound(why string) {
	if m.ad.state == adaptOff {
		return
	}
	sent := 0
	if m.clock > m.ad.ansAt {
		sent = int((m.clock - m.ad.ansAt) * 1000 / 8000)
	}
	m.ad.state = adaptOff
	m.fclass = m.ad.class
	m.logf("dmodem: adaptive answer: a fax call (%s)", why)
	m.pump = nil
	m.link.Stop()
	m.state = Online
	m.statsFax()
	text := "FAX"
	if m.fclass == 6 {
		s := m.c2set
		s.Class = 6
		m.c2hangup, m.c2ps = -1, -1
		m.fax = fax.NewClass2(false, 8000, faxDTE{m}, s, m.cfg.Log)
		text = ""
	} else {
		c1 := fax.NewClass1(false, 8000, faxDTE{m}, true)
		c1.AnswerTone(sent)
		m.fax = c1
	}
	if m.t38.on {
		m.fax.T38Start(m.t38.tx, m.t38.maxData, m.t38.localTCF)
	}
	m.event(Event{Kind: EvFaxFound, Text: text})
}
