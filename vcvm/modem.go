// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"github.com/D-Modem/dmodem-go/dsp"
)

// This file has one V.cvm DCE after V.8 (clauses 8 to 11), sample by
// sample: the start-up, then phase 4 in each direction, its
// renegotiations and its retrains (9.5). It is a port of
// dsp/vcvm_modem.cpp.
//
// Phase 4: each transmitter starts as its start-up ends. Each receiver
// looks for the phase 4 of the peer from the end of the last message
// that it received, and takes it as data once a block decodes. Until
// then the first MP of the peer is its last of the exchange (the
// receiver starts again at its end). A further one, the peer having
// lost our last, gets another MP and phase 4 starts again.
//
// A renegotiation: the control sequence, then the MP exchange in the
// message mode with the new loadings, then phase 4 again (the scrambler
// and the interleaver started again). The DCE that asks sends the
// control sequence and its MP; the other, on the control sequence,
// answers with its own and its MP. A retrain is a renegotiation whose
// MP asks for one: after the exchange both go back to phase 2, the
// INFO0 of the calling DCE after 3 s.
//
// What asks for them (9.5): the phase error of a loaded tone over the
// threshold of its order, or codewords that fail, for a renegotiation;
// no codeword decoded for 2 s (or the signal lost), for a retrain; and
// in the parametric mode, or in no data mode, a retrain 30 s on and
// each 60 s after, none while c-bar is under 0.85, at once when it
// rises to it.

// ModemConfig is the configuration of a DCE.
type ModemConfig struct {
	Startup       StartupConfig
	NoAutoReneg   bool // no renegotiations of 9.5
	NoRetrainTime bool // no retrain timers of the parametric mode
}

// The states of a DCE.
const (
	ModemStartup = iota
	ModemData
	ModemReneg
	ModemFailed
)

// Modem is one V.cvm DCE.
type Modem struct {
	c             ModemConfig
	src           func() int
	sink          func([]byte)
	state         int
	why           string
	su            *Startup
	suAt          int // where it started
	dtx           DataTx
	drx           DataRx
	mtx           MsgTx
	mrx           MsgRx
	msgp          bool
	rxl, txl      Loading
	rttMs         int
	txData        bool // the transmitter in phase 4
	rxOn, mrxOn   bool
	wantReneg     bool
	wantRetrain   bool
	retrain       bool
	peerRetrain   bool
	gotMP, gotAck bool
	sentAck       bool
	mps, mpsHeard int
	deadline      int
	lastRxEnd     int
	p4MPs         int  // the MPs of the peer in phase 4 (the first its last of the exchange)
	mpEnd         int  // where our last MP ends (sent)
	mpResent      bool // phase 4: ours sent again
	renegs        int
	retrains      int
	dataAt        int // phase 4 (re)entered
	watchAt       int // that, or our MP sent again: the data of the peer due to decode since
	confirmedAt   int // the data of the peer decoding since
	unconfirmed   int // renegotiations since it last decoded
	nextCheck     int
	words, failed int // at the last check
	nextRetrain   int // the timer of the parametric mode
	cbarLow       bool
	dce
}

// Init starts the DCE of c: it sends the octets from src (the next, or
// -1 for none now) and gives those it decodes to sink. It returns an
// error if the configuration will not go.
func (m *Modem) Init(c *ModemConfig, src func() int, sink func([]byte)) error {
	*m = Modem{c: *c, src: src, sink: sink, rttMs: -1, dce: dce{fs: c.Startup.Fs}}
	m.msgp = c.Startup.Own.Param && c.Startup.Peer.Param
	if err := m.mtx.Init(m.fs, m.msgp, c.Startup.Calling); err != nil {
		return err
	}
	if err := m.mrx.Init(m.fs, m.msgp, !c.Startup.Calling); err != nil {
		return err
	}
	return m.startStartup(false)
}

// Renegotiate asks for a renegotiation (with the loading measured in
// phase 4), or a retrain, at the next symbol.
func (m *Modem) Renegotiate() { m.wantReneg = true }

// Retrain asks for a retrain at the next symbol.
func (m *Modem) Retrain() { m.wantRetrain = true }

// State returns the state.
func (m *Modem) State() int { return m.state }

// Why returns the reason of a failure.
func (m *Modem) Why() string { return m.why }

// Connected tells that phase 4 runs both ways: the transmitter in it,
// the data of the peer decoding.
func (m *Modem) Connected() bool {
	return m.state == ModemData && m.txData && m.rxOn && m.drx.Confirmed()
}

// RxWaiting tells that the DCE is in phase 4, transmitting, with the
// data of the peer not decoding (yet, or since a renegotiation): what
// the link sends now goes unanswered.
func (m *Modem) RxWaiting() bool {
	return m.state == ModemData && m.txData && m.rxOn && !m.drx.Confirmed()
}

// RxLoading returns the loading received.
func (m *Modem) RxLoading() *Loading { return &m.rxl }

// TxLoading returns the loading sent.
func (m *Modem) TxLoading() *Loading { return &m.txl }

// RTTMs returns the round trip that the start-up measured, ms (-1
// before).
func (m *Modem) RTTMs() int { return m.rttMs }

// V44Preset tells that both DCEs indicated V.44's preset dictionary.
func (m *Modem) V44Preset() bool { return m.su != nil && m.su.V44Preset() }

// Zstd tells that both DCEs indicated zstd.
func (m *Modem) Zstd() bool { return m.su != nil && m.su.Zstd() }

// Renegotiations returns the renegotiations completed.
func (m *Modem) Renegotiations() int { return m.renegs }

// Retrains returns the retrains.
func (m *Modem) Retrains() int { return m.retrains }

// RxStats returns what the receiver has measured of the data.
func (m *Modem) RxStats() *DataStats { return m.drx.Stats() }

// Startup returns the start-up now (or the last one).
func (m *Modem) Startup() *Startup { return m.su }

// fail ends the DCE (once) for the reason why and stops the
// transmitter.
func (m *Modem) fail(why string) {
	if m.state == ModemFailed {
		return
	}
	m.why, m.state, m.txData = why, ModemFailed, false
	m.note("failed: %s", why)
}

// startStartup starts the start-up again from phase 2 (after a retrain:
// the INFO0 of the calling DCE 3 s late).
func (m *Modem) startStartup(afterRetrain bool) error {
	k := m.c.Startup
	if afterRetrain && k.Calling {
		k.DelayMs = 3000
	}
	k.AfterRetrain = afterRetrain
	m.su = &Startup{}
	m.suAt = m.t
	if err := m.su.Init(&k); err != nil {
		m.fail("the start-up's configuration")
		return err
	}
	m.state = ModemStartup
	m.txData, m.rxOn, m.mrxOn = false, false, false
	if afterRetrain {
		m.note("retrain: phase 2")
	} else {
		m.note("phase 2")
	}
	return nil
}

// taps returns the scramblers of this DCE and of the peer.
func (m *Modem) taps() (own, peer int) {
	if m.c.Startup.Calling {
		return dsp.ScrGPC, dsp.ScrGPA
	}
	return dsp.ScrGPA, dsp.ScrGPC
}

// startTx starts the transmitter of phase 4 with the loading that the
// peer asked for (none: it stays silent).
func (m *Modem) startTx() {
	m.txData = false
	if m.txl.Kind == KindNone {
		return
	}
	own, _ := m.taps()
	if m.dtx.Init(&m.txl, m.fs, own, m.src) != nil {
		m.fail("the transmitter's loading")
		return
	}
	m.txq = m.dtx.Start(m.txq)
	m.txData = true
}

// restartRx starts the receiver of phase 4 again from the sample from,
// the samples kept given to it again.
func (m *Modem) restartRx(from int) {
	m.drx.Start(from)
	m.replay(&m.drx, from)
}

// restartMsg starts the receiver of the messages again from the sample
// from, the samples kept given to it again.
func (m *Modem) restartMsg(from int) {
	m.mrx.Restart(from)
	m.replay(&m.mrx, from)
	m.mrxOn = true
}

// startRx starts the receivers from the sample from: that of phase 4
// with the loading of this DCE, that of the messages for a further MP.
func (m *Modem) startRx(from int) {
	m.rxOn = false
	if m.rxl.Kind != KindNone {
		_, peer := m.taps()
		if m.drx.Init(&m.rxl, m.fs, peer, m.sink) != nil {
			m.fail("the receiver's loading")
			return
		}
		m.restartRx(from)
		m.rxOn = true
	}
	// until the data of the peer decodes, a further MP of the peer
	m.restartMsg(from)
}

// resetWatch starts the watch of phase 4 again: the next check in 3 s.
func (m *Modem) resetWatch() {
	m.nextCheck = m.t + 3*m.fs
	m.words, m.failed = 0, 0
}

// startData starts phase 4 both ways, the watch set.
func (m *Modem) startData() {
	m.state = ModemData
	m.startTx()
	m.startRx(m.lastRxEnd)
	m.p4MPs = 0
	m.mpResent = false
	m.dataAt, m.watchAt = m.t, m.t
	m.resetWatch()
}

// enterData enters phase 4 at the end of the start-up: its loadings and
// round trip, both directions started, the watch and the retrain timer
// of the parametric mode set.
func (m *Modem) enterData() {
	m.rxl, m.txl = *m.su.RxLoading(), *m.su.TxLoading()
	m.rttMs = m.su.RTTMs()
	// the samples of the start-up counted from its own start
	m.lastRxEnd = m.suAt + m.su.LastRxEnd()
	m.note("phase 4: transmitting %s, receiving %s", m.txl.String(), m.rxl.String())
	m.startData()
	m.cbarLow = false
	m.nextRetrain = -1
	if !m.c.NoRetrainTime && m.rxl.Kind != KindComb {
		m.nextRetrain = m.t + 30*m.fs
	}
}

// sendMP queues an MP (the loading of this DCE, the round trip, ack and
// retrain) and 100 ms of silence; before it 6.25 ms of silence for each
// MP before it up to the fourth (P20 through AMR-WB loses a message at
// some positions in the frame of the codec: a repeated MP must not land
// on the same one).
func (m *Modem) sendMP() {
	mp := Mp{Ack: m.gotMP, Retrain: m.retrain || m.peerRetrain, RTT: 255, L: m.rxl}
	if m.rttMs >= 0 {
		mp.RTT = min(m.rttMs/10, 254)
	}
	m.txq = append(m.txq, make([]float32, (m.mps&3)*m.fs/160)...)
	m.txq = m.mtx.Send(mp.Encode(), m.txq)
	m.mpEnd = m.queued()
	m.silence(100)
	m.sentAck = mp.Ack && m.gotAck
	m.mps++
}

// rttSamples returns the round trip in samples (that of the start-up;
// 200 ms if none).
func (m *Modem) rttSamples() int {
	r := m.rttMs
	if r < 0 {
		r = 200
	}
	return r * m.fs / 1000
}

// rechoose returns the loading that the measurements of phase 4 allow:
// the order of each loaded tone no higher than its phase error now
// allows, no rings where it grew, the code rate a step down where
// codewords failed. It also tells to retrain where fewer than four
// tones are left (or in the parametric mode: nothing in phase 4
// measures the combs).
func (m *Modem) rechoose() (Loading, bool) {
	l := m.rxl
	if l.Kind != KindComb {
		return l, true
	}
	st := m.drx.Stats()
	allowed := Allowed(&m.c.Startup.Own, &m.c.Startup.Peer, m.c.Startup.Modes)
	for k := range l.Tones {
		pb := l.Load.Phase[k]
		if pb == 0 {
			continue
		}
		s := st.Sigma[k]
		var rule uint8
		switch {
		case s <= 9 && allowed&M8DPSK != 0:
			rule = 3
		case s <= 20:
			rule = 2
		}
		npb := min(pb, rule)
		lim := float32(15)
		if pb == 3 {
			lim = 7
		}
		if npb != pb || s > lim || npb == 0 {
			l.Load.Ring[k] = 0
		}
		l.Load.Phase[k] = npb
	}
	if st.Words > 0 && st.Failed*100 > st.Words && l.Rate > 0 {
		l.Rate--
	}
	return l, l.Loaded() < 4
}

// beginReneg starts a renegotiation (or a retrain): asked for here (the
// new loading chosen again) or on the control sequence of the peer
// (remote). The control sequence goes out, the messages are looked
// for, 25 s to finish.
func (m *Modem) beginReneg(remote, retrain bool) {
	m.wantReneg, m.wantRetrain = false, false
	m.state = ModemReneg
	m.retrain, m.peerRetrain = retrain, false
	m.gotMP, m.gotAck, m.sentAck = false, false, false
	m.mps, m.mpsHeard = 0, 0
	if !remote && !retrain {
		if l, rt := m.rechoose(); rt {
			m.retrain = true
		} else {
			m.rxl = l
		}
	}
	what := "a renegotiation"
	if m.retrain {
		what = "a retrain"
	}
	switch {
	case remote:
		m.note("the peer's control sequence: %s", what)
	case m.retrain:
		m.note("asking for %s", what)
	default:
		m.note("asking for %s, receiving %s", what, m.rxl.String())
	}
	// the control sequence after the symbol going out, then MP
	if m.txData {
		m.txq = m.dtx.Control(m.txq)
	}
	m.txData = false
	from := m.t
	if remote {
		from = m.drx.Position()
	}
	m.rxOn = false
	m.restartMsg(from)
	m.deadline = m.t + 25*m.fs
}

// finishReneg goes on once the MPs are acknowledged both ways: phase 4
// again with the new loadings, or after a retrain the start-up again.
func (m *Modem) finishReneg() {
	if m.retrain || m.peerRetrain {
		m.retrains++
		m.startStartup(true)
		return
	}
	m.renegs++
	m.note("renegotiated: transmitting %s, receiving %s", m.txl.String(), m.rxl.String())
	m.startData()
}

// onMsg takes a received message: in phase 4 the last MP of the peer
// (or a transmission without a good frame in its place), a repeated one
// (answered), or one of a renegotiation; in a renegotiation the MP of
// the peer.
func (m *Modem) onMsg(g *Msg) {
	var mp Mp
	if !g.OK && m.state == ModemData && m.rxOn && !m.drx.Confirmed() {
		// a transmission without a good frame, the data of the peer
		// not decoding yet: one of its MPs, lost. Its data starts
		// after its last MP all the same: the receiver at the end of
		// this one
		m.lastRxEnd = g.End
		if m.p4MPs == 0 {
			m.note("the peer's last MP in phase 4 (no good frame)")
		} else {
			m.note("another MP of the peer's, no good frame")
		}
		m.p4MPs++
		m.restartRx(g.End)
		m.resetWatch()
		return
	}
	if !g.OK || !mp.Decode(g.Octets) {
		return
	}
	m.lastRxEnd = g.End
	if m.state == ModemData {
		plain := mp.Ack && !mp.Retrain
		switch {
		case plain && m.mpResent && g.Start < m.mpEnd+m.rttSamples():
			// begun before our MP sent again could reach the peer:
			// one already on its way, which says nothing of ours
			m.note("an MP of the peer's sent before ours reached it")
			if m.rxOn {
				m.restartRx(g.End)
				m.resetWatch()
			}
			return
		case plain && m.p4MPs == 0:
			// the one more MP of the peer after our acknowledgement
			// (9.4), which ends after we have started phase 4: its
			// phase 4 starts at the end of that MP
			m.p4MPs++
			m.note("the peer's last MP in phase 4")
			if m.rxOn {
				m.restartRx(g.End)
				m.resetWatch()
			}
			return
		case plain:
			// MPs go on: the peer lost our last MP; another, and
			// phase 4 again
			m.note("an MP of the peer's in phase 4: ours again")
			m.p4MPs = 0
			m.txq = m.txq[:min(len(m.txq), m.txpos)]
			m.txData = false
			m.gotMP, m.gotAck = true, true
			m.sendMP()
			m.mpResent = true
			m.watchAt = m.t
			m.startTx()
			if m.rxOn {
				m.restartRx(g.End)
			}
			return
		}
		// a renegotiation or a retrain whose control sequence we did
		// not see
		m.beginReneg(true, false)
		m.restartMsg(g.End)
	}
	if m.state != ModemReneg {
		return
	}
	m.txl = mp.L
	m.gotMP = true
	m.gotAck = m.gotAck || mp.Ack
	m.peerRetrain = m.peerRetrain || mp.Retrain
	ack, rt := "", ""
	if mp.Ack {
		ack = " (ack)"
	}
	if mp.Retrain {
		rt = " (retrain)"
	}
	m.note("MP%s%s: the peer asks for %s", ack, rt, mp.L.String())
	// the peer still there: ten more of ours, and the time for them,
	// up to 30
	m.mpsHeard = m.mps
	m.deadline = max(m.deadline, m.t+17*m.fs)
}

// checkData is the watch of phase 4 (9.5): a retrain on the signal
// lost, the c-bar and timers of the parametric mode; a renegotiation,
// each 2 s, on codewords that fail or the phase error of a tone over
// the threshold of its order; and a renegotiation (then a retrain) when
// the data of the peer has not started to decode 6 s into phase 4.
func (m *Modem) checkData() {
	fs := m.fs
	if m.rxOn && !m.drx.Confirmed() && m.t-m.watchAt > 6*fs {
		// its last MP lost where the receiver could not tell where its
		// data starts, or the data not taking the line: renegotiate;
		// retrain if a renegotiation did not bring it either
		m.note("the peer's data not decoding after 6 s")
		m.unconfirmed++
		m.beginReneg(false, m.unconfirmed > 1)
		return
	}
	if !m.rxOn || !m.drx.Confirmed() {
		// no data mode: the periodic retrain alone
		if m.nextRetrain >= 0 && m.t >= m.nextRetrain && m.rxl.Kind == KindNone {
			m.beginReneg(false, true)
		}
		return
	}
	if m.drx.Lost() {
		m.note("no codeword for 2 s")
		m.beginReneg(false, true)
		return
	}
	st := m.drx.Stats()
	if m.nextRetrain >= 0 && m.t-m.confirmedAt > 2*fs {
		// none while c-bar is under 0.85, at once when it rises to it,
		// else each 60 s; with 0.02 of hysteresis either way, and not
		// in the first 30 s of phase 4
		if st.CBar < 0.83 {
			m.cbarLow = true
		} else if m.cbarLow && st.CBar >= 0.87 && m.t-m.dataAt > 30*fs {
			m.note("c-bar %.3f: a better codec mode", st.CBar)
			m.beginReneg(false, true)
			return
		}
		if m.t >= m.nextRetrain {
			m.nextRetrain = m.t + 60*fs
			if !m.cbarLow {
				m.beginReneg(false, true)
				return
			}
		}
	}
	if m.c.NoAutoReneg || m.t < m.nextCheck {
		return
	}
	m.nextCheck = m.t + 2*fs
	bad := st.Failed-m.failed >= 2
	m.words, m.failed = st.Words, st.Failed
	if m.rxl.Kind == KindComb {
		for k := range m.rxl.Tones {
			pb := m.rxl.Load.Phase[k]
			lim := float32(12)
			if pb == 2 {
				lim = 24
			}
			if pb != 0 && st.Sigma[k] > lim {
				bad = true
			}
		}
	}
	if bad {
		m.beginReneg(false, false)
	}
}

// advance takes what a block of samples leads to: the messages, the
// renegotiations started, the MPs sent until both are acknowledged.
func (m *Modem) advance() {
	if m.state == ModemData {
		m.advanceData()
	}
	if m.state != ModemReneg {
		return
	}
	for {
		g, ok := m.mrx.Get()
		if !ok {
			break
		}
		m.onMsg(&g)
	}
	if m.txpos >= len(m.txq) && !m.mrx.Busy() {
		if m.gotAck && m.sentAck {
			m.finishReneg()
			return
		}
		if m.mps-m.mpsHeard >= 10 || m.mps >= 30 {
			m.fail("no acknowledgement of MP")
			return
		}
		m.sendMP()
	}
	if m.t > m.deadline {
		m.fail("the renegotiation")
	}
}

// advanceData takes a block in phase 4: the messages, the data of the
// peer confirmed, its control sequence, what was asked for, the watch.
func (m *Modem) advanceData() {
	for m.mrxOn && m.state == ModemData {
		g, ok := m.mrx.Get()
		if !ok {
			break
		}
		m.onMsg(&g)
	}
	if m.state != ModemData {
		return
	}
	if m.rxOn && m.mrxOn && m.drx.Confirmed() {
		m.mrxOn = false
		m.confirmedAt = m.t
		m.unconfirmed = 0
		m.note("the peer's data decoding")
	}
	switch {
	case m.rxOn && m.drx.Control():
		m.beginReneg(true, false)
	case m.wantRetrain || m.wantReneg:
		m.beginReneg(false, m.wantRetrain)
	default:
		m.checkData()
	}
}

// Process takes samples from the line and writes as many to out, 10 ms
// at a time: those of the start-up, then those of phase 4 and of the
// renegotiations.
func (m *Modem) Process(in, out []float32) {
	b := m.fs / 100
	for len(in) > 0 {
		k := min(len(in), b)
		m.keep(in[:k], 4, 3)
		if m.state == ModemStartup {
			m.su.Process(in[:k], out[:k])
			m.t += k
			switch m.su.State() {
			case StartupDone:
				m.enterData()
			case StartupFailed:
				m.fail(m.su.Why())
			}
		} else {
			if m.state != ModemFailed {
				if m.rxOn && m.state == ModemData {
					m.drx.Push(in[:k])
				}
				if m.mrxOn {
					m.mrx.Push(in[:k])
				}
			}
			// a symbol ahead of what goes out
			for m.txData && m.queued() < m.t+k {
				m.txq = m.dtx.Symbol(m.txq)
			}
			m.send(out[:k])
			m.t += k
			m.advance()
		}
		in, out = in[k:], out[k:]
	}
}
