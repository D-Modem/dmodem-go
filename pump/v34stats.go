// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"
	"slices"
	"strings"

	"github.com/D-Modem/dmodem-go/v34"
)

// remoteWhy tells that the reason of a retrain or a rate renegotiation
// of the V.34 pump is the remote's request: its tone A or B, or its S.
//
//   - why: the reason, as the pump logs it.
func remoteWhy(why string) bool {
	return strings.HasPrefix(why, "tone ") || strings.HasPrefix(why, "the remote")
}

// Stats returns the statistics of the V.34 pump (stat_link() of the C++
// modem): the statistics of Base, and in data mode the symbol rate and
// the carrier of each direction (8000 and 0 for PCM) and the law of a
// PCM call.
func (p *v34Pump) Stats() Stats {
	s := p.Base.Stats()
	if p.ok && len(p.own) > 1 && len(p.remote) > 1 {
		// (without the sync octet: the call function first)
		s.V8CM, s.V8JM = slices.Clone(p.own[1:]), slices.Clone(p.remote[1:])
		if !p.opts.caller {
			s.V8CM, s.V8JM = s.V8JM, s.V8CM
		}
	}
	if !p.connected && p.state != v91Run {
		return s
	}
	pcmBoth := p.state == v91Run || p.state == v92Run
	txPCM := pcmBoth || p.pcm
	if p.v90aOn {
		txPCM = pcmBoth || p.v92aUpOn
	}
	rxPCM := pcmBoth || p.v90aOn
	s.SymTx, s.CarrierTx, s.SymRx, s.CarrierRx = 8000, 0, 8000, 0
	if txPCM {
		s.Have &^= HaveCodingTx
	} else {
		s.SymTx, s.CarrierTx = v34.SymbolRate(p.ptx.Baud), v34.Carrier(p.ptx.Baud, p.ptx.High)
	}
	if rxPCM {
		s.Have &^= HaveCodingRx
		// the analogue modem's PCM receiver: the network's clock
		// against ours
		if p.v90aOn {
			s.TimingOffset = float32(-p.v90rx.PPM())
			s.Have |= HaveTimingOffset
		}
	} else {
		s.SymRx, s.CarrierRx = v34.SymbolRate(p.prx.Baud), v34.Carrier(p.prx.Baud, p.highRx)
		if p.prx.DataOn {
			q := &p.prx.Qam
			s.FreqOffset = q.DTheta * s.SymRx / (2 * math.Pi)
			// (the equalizer's clock once trained; the timing loop's
			// integrator before)
			dt := q.TAdj
			if p.prx.Fixed {
				dt = p.prx.TFreq
			}
			if sps := q.Sps(); sps > 0 {
				s.TimingOffset = -1e6 * dt / sps
				s.Have |= HaveTimingOffset
			}
			s.Have |= HaveFreqOffset
		}
	}
	s.Have |= HaveLine
	s.ID = p.upID()
	if txPCM || rxPCM {
		s.PCMALaw = p.rt.ALaw
		s.Have |= HavePCM
	}
	if p.v90aOn && p.v90rx.DilDone {
		s.DigitalLoss, s.RobbedBits = p.v90rx.DilPadDB, p.v90rx.DilRobbed
		s.Have |= HaveDIL
	}
	p.echoStats(&s)
	if p.evInfo1 && !pcmBoth {
		s.InfoBits = p.infoBits()
		s.Have |= HaveInfo
	}
	return s
}

// echoStats adds the levels of the echoes that the echo canceller takes
// away, and the delay of the far echo: the place of the largest tap of
// the far part.
//
//   - s: the statistics to fill.
func (p *v34Pump) echoStats(s *Stats) {
	e := &p.ec
	if !e.On || !e.Judged || e.Bypass {
		return
	}
	s.NearEcho = dBm0Of(e.PwNear)
	s.Have |= HaveNearEcho
	if !e.FarOn {
		return
	}
	s.FarEcho = dBm0Of(e.PwFar)
	peak := 0
	for i := range e.Wf {
		if abs32(e.Wf[i]) > abs32(e.Wf[peak]) {
			peak = i
		}
	}
	s.FarEchoDelay = (e.FarDelay + peak) * 1000 / v34Srate
	s.Have |= HaveFarEcho | HaveFarDelay
}

// infoBits returns the INFO bits that AT#UD reports (key 18, Table 5 of
// Unimodem's diagnostics): the remote's INFO0 bit 20 (bit 31); INFO1c's
// frequency offset (bits 20-29) and its pre-emphasis for the answerer's
// symbol rate (16-19); INFO1a's pre-emphasis (12-15); the remote's MP
// bit 50 (11); INFO1a's frequency offset (0-9).
func (p *v34Pump) infoBits() uint32 {
	var m uint32
	if p.rinfo0.PowerRed {
		m = 1 << 31
	}
	if p.opts.caller {
		m |= uint32(p.rinfo1a.Preemph&0xf) << 12
		m |= uint32(p.rinfo1a.FreqOffset & 0x3ff)
	} else {
		m |= uint32(p.rinfo1c.FreqOffset&0x3ff) << 20
		if p.baudTx >= 0 && p.baudTx < len(p.rinfo1c.R) {
			m |= uint32(p.rinfo1c.R[p.baudTx].Preemph&0xf) << 16
		}
	}
	return m | uint32(p.prx.MP.Asym&1)<<11
}

// upID returns the modulation that came up in the V.34 pump.
func (p *v34Pump) upID() ID {
	switch {
	case p.state == v91Run:
		return V91
	case p.state == k4Data || p.state == kc4Data:
		return K56
	case p.state == x4Data || p.x2ClientData() || p.state == x2sRun:
		return X2
	case p.state == v92Run || (p.v92On && (p.pcm || p.v90aOn)):
		return V92
	case p.pcm || p.v90aOn:
		return V90
	}
	return V34
}
