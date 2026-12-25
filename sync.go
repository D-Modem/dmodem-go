// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// This file has the side of the modem of the synchronous access mode of
// V.80 (8.8.3, 8.8.4/V.80): the in-band commands of the DTE, and the
// indications that the modem sends in band (the end of the carrier,
// retrains, renegotiations and the new rates).

// EvSyncCommand tells that the DTE asked for the online command state
// in band (<EM><ecs> of V.80): the modem confirmed it with <EM><ecs>,
// and the AT terminal goes to command mode with OK. What the DTE wrote
// after the command waits in the modem (TakeInput).
const EvSyncCommand EventKind = 9

// syncState is what the modem keeps of the synchronous access mode.
type syncState struct {
	// command tells that the DTE is in the online command state that
	// <EM><ecs> asked for: the link takes no characters of the DTE.
	command bool
	// hold tells that the carrier of the call ended in the mode: the
	// line stays off hook until the DTE hangs up (8.8.4.3/V.80).
	hold bool
	// the retrains and renegotiations that the DTE asked for, those
	// that were reported, and all of them
	dteRt, dteRn int
	rt, rn, all  int
	// rateDue tells that the rates are due after a retrain or a
	// renegotiation, once the pump set new rates after rateMark; tx
	// and rx are the rates reported last.
	rateDue  bool
	rateMark int
	tx, rx   int
}

// syncStart clears the state of the mode for a new call. The lock is
// held.
func (m *Modem) syncStart() { m.sync = syncState{} }

// syncConnect takes the rates and the counts of retrains and
// renegotiations at the connection, so that only the later ones are
// reported. The lock is held.
func (m *Modem) syncConnect() {
	m.sync = syncState{}
	m.sync.tx, m.sync.rx = m.pump.Rates()
	if r, ok := m.pump.(pump.StatsReporter); ok {
		st := r.Stats()
		m.sync.rt, m.sync.rn = st.RetrainsLocal+st.RetrainsRemote, st.RenegsLocal+st.RenegsRemote
		m.sync.all = m.sync.rt + m.sync.rn
	}
}

// SyncCommand takes an in-band command of the DTE in the synchronous
// access mode (link.SyncOwner).
//
//   - c: the command.
//   - tx, rx: the rate codes of <EM><rate>.
func (o *linkOwner) SyncCommand(c link.SyncCommand, tx, rx byte) { o.m.syncCommand(c, tx, rx) }

// syncCommand does an in-band command of the DTE. <EM><ecs> is the
// online command state, confirmed with <EM><ecs> (then OK). <EM><eot>
// ends the carrier, confirmed with <EM><eot> (then NO CARRIER; the line
// stays off hook until the DTE hangs up). <EM><rate> sets the highest
// rates for the next training. <EM><rtn> and <EM><rrn> ask for a
// retrain and a rate renegotiation. The lock is held.
//
//   - c: the command.
//   - tx, rx: the rate codes of <EM><rate>.
func (m *Modem) syncCommand(c link.SyncCommand, tx, rx byte) {
	switch c {
	case link.SyncEcs:
		if m.state != Online || m.sync.command {
			return
		}
		// (the confirmation goes to the DTE before the terminal
		// leaves the data mode)
		m.link.SyncIndicate(link.V80ECS)
		m.deliver()
		m.sync.command = true
		m.event(Event{Kind: EvSyncCommand})
	case link.SyncEot:
		if m.state != Online || m.endAt != 0 {
			return
		}
		m.link.SyncIndicate(link.V80EOT)
		m.deliver()
		m.setCause(CauseLocalHangup)
		m.sync.hold = true
		// (the end comes after this block of the pump)
		m.endAt, m.endWhy = m.clock, "NO CARRIER"
	case link.SyncRate:
		t, r := link.V80CodeRate(tx), link.V80CodeRate(rx)
		m.logf("v80: highest rates %d/%d (0x%02x 0x%02x)", t, r, tx, rx)
		if t != 0 && t >= m.cfg.MinRate {
			m.cfg.MaxRate = t
			m.rt.RateCap = t
		}
	case link.SyncRetrain:
		if m.linkReq(1) == nil {
			m.sync.dteRt++
		}
	case link.SyncReneg:
		if m.linkReq(2) == nil {
			m.sync.dteRn++
		}
	}
}

// SyncOnline ends the online command state that <EM><ecs> asked for
// (ATO): the link takes the characters of the DTE again.
func (m *Modem) SyncOnline() {
	m.mu.Lock()
	m.sync.command = false
	m.mu.Unlock()
}

// SyncMode returns the sub-mode of the synchronous access mode of V.80
// now: 0 when the call is not in it, 1 transparent, 2 framed.
func (m *Modem) SyncMode() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.link.SyncMode()
}

// syncReports sends the retrains and the renegotiations that the DTE
// did not ask for (<EM><rtn>, <EM><rrn>), and the rates after each or
// when they change (<EM><rate>). The lock is held.
func (m *Modem) syncReports() {
	if m.state != Online || !m.link.Sync() {
		return
	}
	if r, ok := m.pump.(pump.StatsReporter); ok {
		st := r.Stats()
		rt, rn := st.RetrainsLocal+st.RetrainsRemote, st.RenegsLocal+st.RenegsRemote
		if rt-m.sync.dteRt != m.sync.rt {
			m.sync.rt = rt - m.sync.dteRt
			m.link.SyncIndicate(link.V80RTN)
		}
		if rn-m.sync.dteRn != m.sync.rn {
			m.sync.rn = rn - m.sync.dteRn
			m.link.SyncIndicate(link.V80RRN)
		}
		if rt+rn != m.sync.all {
			m.sync.all = rt + rn
			m.sync.rateDue, m.sync.rateMark = true, m.rt.RateSets
		}
	}
	tx, rx := m.pump.Rates()
	if m.sync.rateDue && m.rt.RateSets != m.sync.rateMark || tx != m.sync.tx || rx != m.sync.rx {
		m.sync.rateDue = false
		m.sync.tx, m.sync.rx = tx, rx
		m.link.SyncIndicate(link.V80Rate, link.V80RateCode(tx), link.V80RateCode(rx))
	}
}

// syncCarrierLost sends the end of the carrier in band before NO
// CARRIER; the line stays off hook (8.8.4.3/V.80). The lock is held.
func (m *Modem) syncCarrierLost() {
	if m.state == Online && m.link.Sync() {
		m.link.SyncIndicate(link.V80EOT)
		m.deliver()
		m.sync.hold = true
	}
}
