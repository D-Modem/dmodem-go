// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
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
	} else {
		s.SymRx, s.CarrierRx = v34.SymbolRate(p.prx.Baud), v34.Carrier(p.prx.Baud, p.highRx)
	}
	s.Have |= HaveLine
	s.ID = p.upID()
	if txPCM || rxPCM {
		s.PCMALaw = p.rt.ALaw
		s.Have |= HavePCM
	}
	return s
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
