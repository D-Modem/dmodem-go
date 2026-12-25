// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import "github.com/D-Modem/dmodem-go/fax/t4"

// A machine paced by its host (Config.Host): a class 2 modem, whose DTE
// gives the pages one at a time. It is the host part of dsp/t30.cpp.

// hostMs is how long the machine waits for its host.
const hostMs = 30000

// The events that a machine tells its host (Config.Event).
const (
	// EvDIS: calling, the DIS came (Status has what it offers). The
	// machine waits to send the DCS (WaitDCS).
	EvDIS = iota
	// EvTrained: the CFR. Sending, it came; receiving, it went out.
	EvTrained
	// EvPost: receiving, a page came whole (PageReceived had it). The
	// argument is the command after it: PostMPS, PostEOM or PostEOP,
	// plus 3 for its PRI-Q (Config.Interrupts: the machine waits for
	// the host, WaitResponse).
	EvPost
	// EvPageSent: sending, the receiver confirmed a page (MCF). The
	// argument is the command after it, as for EvPost.
	EvPageSent
	// EvInterrupt: a procedure interrupt was agreed. The argument is 1
	// after PIP (the page went), 2 after PIN. The machine waits for
	// the host (WaitResume): Restart, or Abort.
	EvInterrupt
)

// The commands after a page, as Config.PostPage and the events give
// them.
const (
	PostMPS = 0
	PostEOM = 1
	PostEOP = 2
)

// What a machine paced by its host waits for, until Resume
// (Status.Waiting).
const (
	WaitNone = iota
	WaitDCS  // to send the DCS (Session first)
	WaitPage // the page: HostPage said not yet
	WaitPost // the command after the page: PostPage said not yet
	// WaitResponse: receiving, after a PRI-Q (or with HoldPost, after
	// a good page's command): the response, at Resume, is PIP or PIN
	// if the host called Interrupt first, else MCF or RTN. T3 at most.
	WaitResponse
	// WaitResume: the procedure interrupt; no time limit. Restart goes
	// on.
	WaitResume
)

// postArg returns the event argument of a post-page command (or its
// PRI-Q).
func postArg(fcf int) int {
	switch fcf & 0xfe {
	case fcfMPS, fcfPRIMPS:
		return PostMPS
	case fcfEOM, fcfPRIEOM:
		return PostEOM
	}
	return PostEOP
}

// isPRI tells that fcf is PRI-MPS, PRI-EOM or PRI-EOP.
func isPRI(fcf int) bool {
	fcf &= 0xfe
	return fcf == fcfPRIMPS || fcf == fcfPRIEOM || fcf == fcfPRIEOP
}

// priOf returns the PRI-Q of MPS, EOM or EOP.
func priOf(fcf int) int {
	switch fcf & 0xfe {
	case fcfMPS:
		return fcfPRIMPS
	case fcfEOM:
		return fcfPRIEOM
	}
	return fcfPRIEOP
}

// suspend stops the machine for the host after an agreed procedure
// interrupt (WaitResume, no time limit).
func (m *Machine) suspend() {
	m.log("t30: procedure interrupt (%d)", m.interrupt)
	m.setState(sHost)
	m.waiting = WaitResume
	m.afterHost = nil
	m.timer = 0
	m.hostEvent(EvInterrupt, m.interrupt)
}

// priResponse is the host's answer to a PRI-Q (or T3 went by): PIP or
// PIN if it asked for the interrupt (Interrupt), else MCF or RTN.
func (m *Machine) priResponse() { m.postRespond(m.priFCF, m.priReq) }

// Interrupt asks for a procedure interrupt at the next post-page
// command or response (at once, when the machine waits for the host
// after a PRI-Q).
//
//   - pin: PIN (the page is not taken), else PIP.
func (m *Machine) Interrupt(pin bool) {
	m.priReq = true
	m.priPin = pin
}

// Restart starts phase B again after a procedure interrupt
// (WaitResume).
//
//   - answer: we answer (our DIS) and receive; else we call (the
//     remote's DIS) and send.
func (m *Machine) Restart(answer bool) {
	if m.state != sHost || m.waiting != WaitResume {
		return
	}
	m.waiting = WaitNone
	m.interrupt = 0
	m.priReq, m.priSent = false, false
	m.tries = 0
	m.restartV21()
	if answer {
		m.cfg.Sending = false
		m.xBit = 0
		if m.cfg.ECM && m.ecmRx == nil {
			m.ecmRx = make([]byte, ecmFrames*ecmSize)
		}
		m.gapThen(responseGapMs, m.sendDIS)
		return
	}
	m.cfg.Sending = true
	m.xBit = 1
	m.cng = false
	m.setState(sCNG)
	m.startTimer(t1Ms)
}

// hostEvent tells the host of ev, with arg.
func (m *Machine) hostEvent(ev, arg int) {
	if m.cfg.Host && m.cfg.Event != nil {
		m.cfg.Event(ev, arg)
	}
}

// hostWait waits for the host (w), then f (Resume). The call ends if
// it takes hostMs.
func (m *Machine) hostWait(w int, f func()) {
	m.log("t30: waits for the host (%d)", w)
	m.setState(sHost)
	m.waiting = w
	m.afterHost = f
	m.startTimer(hostMs)
}

// hostDIS tells the host what the DIS offers, and waits for it to say
// how to go on.
func (m *Machine) hostDIS() {
	m.remoteBps = 0
	for k := range rates {
		if disRateOK(m.dis, &rates[k]) {
			m.remoteBps = rates[k].bps
			break
		}
	}
	if m.v34On && m.hdx != nil {
		m.remoteBps = m.hdx.Rate()
	}
	m.hostEvent(EvDIS, 0)
	m.hostWait(WaitDCS, m.hostDCS)
}

// hostDCS sends the TSI and the DCS of the host's session (Session),
// after the gap.
func (m *Machine) hostDCS() {
	if !m.choose() {
		m.sendDCN(ErrIncompatible)
		return
	}
	m.fine = m.cfg.Fine && getBit(m.dis, 15) != 0
	m.width = m.fitWidth(m.hostWidth)
	m.tries = 0
	m.gapThen(responseGapMs, m.sendDCS)
}

// hostPage gets the host's next page into page. It tells that it has
// one; if not, the machine waits for it (then f), or ends the call when
// there are no more.
func (m *Machine) hostPage(f func()) bool {
	var p *t4.Page
	wait := false
	if m.cfg.HostPage != nil {
		p, wait = m.cfg.HostPage()
	}
	switch {
	case p != nil:
		m.page = p
		return true
	case wait:
		m.hostWait(WaitPage, f)
	default:
		m.sendDCN(ErrDocument)
	}
	return false
}

// Resume tells the machine that the host has what it waits for: on it
// goes.
func (m *Machine) Resume() {
	if m.state != sHost || m.afterHost == nil {
		return
	}
	m.waiting = WaitNone
	m.timer = 0
	m.afterHost()
}

// Session sets the session of the host's next DCS (before the Resume
// of WaitDCS).
//
//   - fine: the pages in fine resolution.
//   - maxBps: the fastest rate (0: 14400).
//   - ecm: error correction mode.
//   - width: the page width in pels (narrower if the remote or
//     Config.Wide does not take it).
func (m *Machine) Session(fine bool, maxBps int, ecm bool, width int) {
	m.hostWidth = width
	m.cfg.Fine = fine
	if maxBps == 0 {
		maxBps = 14400
	}
	m.cfg.MaxBps = maxBps
	m.cfg.ECM = ecm
}

// Abort ends the call for the host: a DCN, unless the call is over or
// one is going out.
func (m *Machine) Abort() {
	if m.state == sDone || (m.state == sTxFrames && m.afterTx == sDone) {
		return
	}
	m.stopFast()
	m.txOn = false
	m.sendDCN(ErrHost)
}
