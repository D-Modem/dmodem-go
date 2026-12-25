// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"fmt"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
)

// This file has the start-up of V.cvm after V.8, one DCE's (clauses 8
// and 9): phase 2 (INFO0, L1 to L3, INFO1) and phase 3 (MP), sample by
// sample. It is a port of dsp/vcvm_startup.cpp.
//
//	calling    INFO0 L1 L2 L3 .............................. INFO1 MP..
//	answering  ............. INFO0 L1 L2 L3 INFO1 ........... MP..
//
// Each part comes 100 ms after the last (the INFO0 of the answering DCE
// 50 ms after the end of the L3 of the calling DCE, the INFO1 of the
// calling DCE 50 ms after the answering one's), so that each INFO1
// carries what its DCE measured of the probing of its peer. Then the MP
// exchange, at once in both directions, until each DCE has the
// acknowledgement of its peer. The outcome: the loading that each
// direction is to use, and the round trip delay.

// StartupConfig is the configuration of a start-up.
type StartupConfig struct {
	Calling   bool
	Fs        int  // the signal interface (of both DCEs)
	Own, Peer Caps // from CM and JM
	Modes     int  // of +CVM (M*)
	Level     int  // the transmit level of INFO0
	// DelayMs is the silence of the calling DCE before INFO0 (after
	// V.8; longer after a retrain, while the peer finishes its MP).
	DelayMs int
	// AfterRetrain tells that phase 2 runs again: the last MP of the
	// peer may still come.
	AfterRetrain bool
	// NoV44Dict and NoZstd leave V.44's preset dictionary and zstd out
	// of INFO0 (for the tests).
	NoV44Dict, NoZstd bool
}

// DefaultStartupConfig returns the configuration with no setting.
func DefaultStartupConfig() StartupConfig {
	return StartupConfig{Calling: true, Fs: 8000, Own: DefaultCaps(), Peer: DefaultCaps(), Modes: MAll,
		Level: 6, DelayMs: 100}
}

// The states of a start-up.
const (
	StartupRunning = iota
	StartupDone
	StartupFailed
)

// The steps of a start-up.
const (
	stWaitInfo0 = iota // the INFO0 of the peer
	stProbe            // its L1 to L3
	stWaitInfo1        // its INFO1
	stMP               // the MP exchange
)

// info0Modes returns the modes that octet 1 of INFO0 says this DCE
// will use (allowed).
func info0Modes(a int) uint8 {
	return 0xC0 | b2u8(a&MWide != 0, 0x20) | b2u8(a&MWide400 != 0, 0x10) | b2u8(a&M8DPSK != 0, 0x08) |
		b2u8(a&MSym22 != 0, 0x04) | b2u8(a&MParam != 0, 0x01)
}

// info0Allowed returns what the peer will use, from its INFO0.
func info0Allowed(i *Info0) int {
	m := i.Modes
	a := MRobust | MNarrow
	for _, f := range []struct {
		on  bool
		bit int
	}{{i.Rings, MRings}, {m&0x20 != 0, MWide}, {m&0x10 != 0, MWide400}, {m&0x08 != 0, M8DPSK},
		{m&0x04 != 0, MSym22}, {m&0x01 != 0, MParam}} {
		if f.on {
			a |= f.bit
		}
	}
	return a
}

// Startup is the start-up of one DCE.
type Startup struct {
	c            StartupConfig
	allowed      int
	msgp         bool
	state        int
	step         int
	why          string
	mtx          MsgTx
	mrx          MsgRx
	prx          ProbeRx
	info0, peer0 Info0
	rxl, txl     Loading
	txq          []float32
	txpos        int
	hist         []float32 // received, from hbase
	hbase        int
	t            int // samples so far, both ways
	probeEndTx   int // the end of our L3, sent
	info1EndTx   int // the end of our INFO1, sent
	gotMP        bool
	gotAck       bool
	sentAck      bool // an MP with the acknowledgement sent after the peer's came
	mpOn         bool
	rttMs        int
	deadline     int
	doneAt       int
	lastRxEnd    int
	mps          int
	mpsHeard     int // ours sent when the last of the peer came
	log          strings.Builder
}

// Init starts the start-up of c: the modes allowed, INFO0, and (the
// calling DCE) INFO0 and the probing queued after the delay. It
// returns an error if the rate, the combs or the message mode will not
// go.
func (s *Startup) Init(c *StartupConfig) error {
	*s = Startup{c: *c, probeEndTx: -1, info1EndTx: -1, rttMs: -1, doneAt: -1}
	if c.Fs != 8000 && c.Fs != 16000 {
		return ErrComb
	}
	s.allowed = Allowed(&c.Own, &c.Peer, c.Modes)
	// the message mode: P20 where both indicated the parametric mode
	s.msgp = c.Own.Param && c.Peer.Param
	s.info0 = DefaultInfo0()
	s.info0.Modes = info0Modes(s.allowed)
	s.info0.Combs = ProbeCombs(c.Fs, s.allowed)
	s.info0.Rings = s.allowed&MRings != 0
	s.info0.V44Dict = !c.NoV44Dict
	s.info0.Zstd = !c.NoZstd
	s.info0.Level = c.Level
	if s.info0.Combs == 0 {
		return ErrComb
	}
	if err := s.mtx.Init(c.Fs, s.msgp, c.Calling); err != nil {
		return err
	}
	if err := s.mrx.Init(c.Fs, s.msgp, !c.Calling); err != nil {
		return err
	}
	who, mm := "answering", "V.21"
	if c.Calling {
		who = "calling"
	}
	if s.msgp {
		mm = "P20"
	}
	s.note("%s, %d Hz, messages in %s, modes %#x", who, c.Fs, mm, s.allowed)
	s.step = stWaitInfo0
	if c.Calling {
		s.silence(c.DelayMs)
		s.sendMsg(s.info0.Encode())
		s.silence(100)
		s.sendProbing()
		s.deadline = s.probeEndTx + 6*c.Fs
	} else {
		s.deadline = 6 * c.Fs
	}
	return nil
}

// State returns the state: StartupRunning, StartupDone or
// StartupFailed.
func (s *Startup) State() int { return s.state }

// Why returns the reason of a failure.
func (s *Startup) Why() string { return s.why }

// RxLoading returns the loading that this DCE asked for (it receives
// with it).
func (s *Startup) RxLoading() *Loading { return &s.rxl }

// TxLoading returns the loading that the peer asked for (this DCE
// transmits with it).
func (s *Startup) TxLoading() *Loading { return &s.txl }

// RTTMs returns the round trip delay measured in ms (-1 not yet).
func (s *Startup) RTTMs() int { return s.rttMs }

// Meas returns what this DCE measured of the probing of the peer.
func (s *Startup) Meas() *ProbeMeas { return s.prx.Meas() }

// ParamMessages tells that the messages are in P20 (both have the
// parametric mode).
func (s *Startup) ParamMessages() bool { return s.msgp }

// DoneAt returns the sample at which the start-up was done (-1 before).
func (s *Startup) DoneAt() int { return s.doneAt }

// LastRxEnd returns the end of the last message received (the signal of
// phase 4 is looked for from there).
func (s *Startup) LastRxEnd() int { return s.lastRxEnd }

// V44Preset tells that both INFO0s have V.44's preset dictionary
// (Annex E).
func (s *Startup) V44Preset() bool { return s.info0.V44Dict && s.peer0.V44Dict }

// Zstd tells that both INFO0s have zstd (Annex F).
func (s *Startup) Zstd() bool { return s.info0.Zstd && s.peer0.Zstd }

// Log returns what happened, a line a step.
func (s *Startup) Log() string { return s.log.String() }

// note adds a line to the log, the time in seconds before it.
func (s *Startup) note(format string, args ...any) {
	fmt.Fprintf(&s.log, "%7.3f %s\n", float64(s.t)/float64(s.c.Fs), fmt.Sprintf(format, args...))
}

// fail ends the start-up (once, while it runs) for the reason why.
func (s *Startup) fail(why string) {
	if s.state != StartupRunning {
		return
	}
	s.why, s.state = why, StartupFailed
	s.note("failed: %s", why)
}

// queued returns the sample after what is queued to send.
func (s *Startup) queued() int { return s.t + len(s.txq) - s.txpos }

// silence queues ms of silence.
func (s *Startup) silence(ms int) {
	s.txq = append(s.txq, make([]float32, ms*s.c.Fs/1000)...)
}

// silenceUntil queues silence until the sample at (what is queued
// counted).
func (s *Startup) silenceUntil(at int) {
	if q := s.queued(); at > q {
		s.txq = append(s.txq, make([]float32, at-q)...)
	}
}

// sendMsg queues a message in the message mode.
func (s *Startup) sendMsg(m []byte) { s.txq = s.mtx.Send(m, s.txq) }

// rtt10 returns the round trip delay as MP gives it: 10 ms, 255
// unknown.
func (s *Startup) rtt10() int {
	if s.rttMs < 0 {
		return 255
	}
	return min(s.rttMs/10, 254)
}

// sendProbing queues the L1 to L3 of this DCE (the parts that INFO0
// said) and notes its end.
func (s *Startup) sendProbing() {
	p := Probe{Fs: s.c.Fs, Combs: s.info0.Combs, L2: s.info0.L2(), L3: s.info0.L3(), Tap: dsp.ScrGPA}
	if s.c.Calling {
		p.Tap = dsp.ScrGPC
	}
	s.txq = ProbeSend(&p, s.txq)
	s.probeEndTx = s.queued()
}

// sendMP queues an MP (the loading of this DCE, the round trip, the
// acknowledgement once the peer's came) and 100 ms of silence.
func (s *Startup) sendMP() {
	mp := Mp{Ack: s.gotMP, RTT: s.rtt10(), L: s.rxl}
	s.sendMsg(mp.Encode())
	s.silence(100)
	s.sentAck = mp.Ack && s.gotAck
	s.mps++
}

// replay gives a receiver the received samples from `from` to now.
func (s *Startup) replay(r interface{ Push(x []float32) }, from int) {
	from = max(from, s.hbase)
	if e := s.hbase + len(s.hist); from < e {
		r.Push(s.hist[from-s.hbase:])
	}
}

// secs returns the sample n in seconds, for the log.
func (s *Startup) secs(n int) float64 { return float64(n) / float64(s.c.Fs) }

// onMsg takes a received message, by the step: the INFO0 of the peer
// (the round trip, its probing looked for), its INFO1 (the loading to
// send, ours after it), or an MP.
func (s *Startup) onMsg(m *Msg) {
	s.lastRxEnd = m.End
	if !m.OK {
		s.note("a transmission without a good frame (%.3f to %.3f s)", s.secs(m.Start), s.secs(m.End))
		// a lost INFO1 is the layout of MP, which comes again until it
		// is acknowledged: on to the MP exchange, its timing kept for
		// the round trip
		if s.step != stWaitInfo1 {
			return
		}
	}
	switch s.step {
	case stWaitInfo0:
		// the INFO0 of the peer follows our probing (calling), or our
		// INFO0 3 s late after a retrain (answering): what began before
		// is the last MP of the peer of the retrain, still coming in
		// when phase 2 began (the first octet of an MP can pass for
		// INFO0's)
		if (s.c.Calling && m.Start < s.probeEndTx) || (!s.c.Calling && s.c.AfterRetrain && m.Start < s.c.Fs) {
			s.note("the peer's last MP, not its INFO0 (%.3f to %.3f s)", s.secs(m.Start), s.secs(m.End))
			return
		}
		if !s.peer0.Decode(m.Octets) {
			s.note("not an INFO0")
			return
		}
		if s.c.Calling && s.probeEndTx >= 0 {
			s.rttMs = max(0, (m.Start-s.probeEndTx-s.c.Fs/20)*1000/s.c.Fs)
		}
		s.note("INFO0: modes %#x, combs %#x (%.3f to %.3f s)", s.peer0.Modes, s.peer0.Combs,
			s.secs(m.Start), s.secs(m.End))
		p := Probe{Fs: s.c.Fs, Combs: s.peer0.Combs & ProbeCombs(s.c.Fs, MAll|MWide400),
			L2: s.peer0.L2(), L3: s.peer0.L3(), Tap: dsp.ScrGPC}
		if s.c.Calling {
			p.Tap = dsp.ScrGPA
		}
		s.prx.Init(&p)
		s.prx.Start(m.End)
		s.replay(&s.prx, m.End)
		s.step = stProbe
		// the probing, 5 s at most, then (the calling DCE) the INFO1
		// of the answering DCE
		if s.c.Calling {
			s.deadline = s.t + 10*s.c.Fs
		} else {
			s.deadline = s.t + 7*s.c.Fs
		}
	case stWaitInfo1:
		var mp Mp
		if m.OK && !mp.Decode(m.Octets) {
			s.note("not an INFO1")
			return
		}
		if m.OK {
			s.txl = mp.L
			s.note("INFO1: the peer asks for %s", s.txl.String())
		} else {
			s.note("INFO1 lost: the peer's loading from its MP")
		}
		if s.c.Calling {
			s.silenceUntil(m.End + s.c.Fs/20)
			i1 := Mp{RTT: s.rtt10(), L: s.rxl}
			s.sendMsg(i1.Encode())
			s.silence(100)
		} else {
			s.rttMs = max(0, (m.Start-s.info1EndTx-s.c.Fs/20-s.c.Fs/100)*1000/s.c.Fs)
		}
		s.step = stMP
		s.mpOn = true
		// MP, 2.5 s at most each way (W200's), a few times
		s.deadline = s.t + 20*s.c.Fs
	case stMP:
		var mp Mp
		if !mp.Decode(m.Octets) {
			s.note("not an MP")
			return
		}
		s.txl = mp.L
		s.gotMP = true
		s.gotAck = s.gotAck || mp.Ack
		ack := ""
		if mp.Ack {
			ack = " (ack)"
		}
		s.note("MP%s: %s", ack, s.txl.String())
		// the peer still there: ten more of ours, and the time for
		// them (a lossy codec loses MPs both ways), up to 30
		s.mpsHeard = s.mps
		s.deadline = max(s.deadline, s.t+17*s.c.Fs)
	}
}

// advance takes what a block of samples leads to: the messages, the
// outcome of the probing (the loading asked for, the INFO0, probing and
// INFO1 of the answering DCE), the MPs until both are acknowledged, the
// deadlines.
func (s *Startup) advance() {
	for s.state == StartupRunning {
		m, ok := s.mrx.Get()
		if !ok {
			break
		}
		s.onMsg(&m)
	}
	if s.state != StartupRunning {
		return
	}
	if s.step == stProbe {
		if s.prx.Failed() {
			s.fail("the peer's probing not received")
			return
		}
		if s.prx.Done() {
			pm := s.prx.Meas()
			s.rxl = Choose(pm, s.allowed&info0Allowed(&s.peer0))
			l3 := "missing"
			if pm.L3 {
				l3 = "in"
			}
			s.note("probing received (L3 %s, P20 %d/%d, P10 %d/%d in error, c %.3f): asking for %s",
				l3, pm.E20, pm.N20, pm.E10, pm.N10, pm.CBar, s.rxl.String())
			if s.c.Calling {
				s.mrx.Restart(s.prx.End())
				s.replay(&s.mrx, s.prx.End())
			} else {
				s.silenceUntil(s.prx.End() + s.c.Fs/20)
				s.sendMsg(s.info0.Encode())
				s.silence(100)
				s.sendProbing()
				s.silence(100)
				i1 := Mp{RTT: 255, L: s.rxl}
				s.sendMsg(i1.Encode())
				s.info1EndTx = s.queued()
				s.silence(100)
				s.mrx.Restart(s.t)
				s.deadline = s.info1EndTx + 6*s.c.Fs
			}
			s.step = stWaitInfo1
		}
	}
	// the next MP when ours is out, and the peer's that is coming in
	// (it may be the acknowledgement) is in
	if s.mpOn && s.txpos >= len(s.txq) && !s.mrx.Busy() {
		// done once an MP of ours with the acknowledgement has gone
		// out after the acknowledgement of the peer came: the peer has
		// one more if it lost the last
		if s.gotAck && s.sentAck {
			s.state = StartupDone
			s.doneAt = s.t
			s.note("done: receiving %s, transmitting %s, round trip %d ms", s.rxl.String(), s.txl.String(), s.rttMs)
			return
		}
		if s.mps-s.mpsHeard >= 10 || s.mps >= 30 {
			s.fail("no acknowledgement of MP")
			return
		}
		s.sendMP()
	}
	if s.t > s.deadline {
		why := map[int]string{stWaitInfo0: "no INFO0", stProbe: "the probing", stWaitInfo1: "no INFO1",
			stMP: "the MP exchange"}
		s.fail(why[s.step])
	}
}

// Process takes n samples from the line (to the receiver of the probing
// or of the messages) and writes n from the queue to out, 10 ms at a
// time.
func (s *Startup) Process(in, out []float32) {
	b := s.c.Fs / 100
	for len(in) > 0 {
		k := min(len(in), b)
		s.hist = append(s.hist, in[:k]...)
		if len(s.hist) > 3*s.c.Fs {
			cut := len(s.hist) - 2*s.c.Fs
			s.hist = append(s.hist[:0], s.hist[cut:]...)
			s.hbase += cut
		}
		if s.state == StartupRunning {
			if s.step == stProbe {
				s.prx.Push(in[:k])
			} else {
				s.mrx.Push(in[:k])
			}
		}
		for i := range k {
			out[i] = 0
			if s.txpos < len(s.txq) {
				out[i] = s.txq[s.txpos]
				s.txpos++
			}
		}
		if s.txpos >= len(s.txq) && s.txpos > 0 {
			s.txq = s.txq[:0]
			s.txpos = 0
		}
		s.t += k
		if s.state == StartupRunning {
			s.advance()
		}
		in, out = in[k:], out[k:]
	}
}
