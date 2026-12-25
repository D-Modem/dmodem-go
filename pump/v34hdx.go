// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"errors"

	"github.com/D-Modem/dmodem-go/v34"
)

// V.34 half-duplex (clause 12/V.34) for a fax machine (T.30 Annex F):
// V.8 with a fax call's CM, phase 2's probing one way, the source's
// training, then the control channel, and the primary channel from the
// source when it asks for it. This is a port of the half-duplex parts
// of dsp/dp_v34.cpp (hdx_step and v34_hdx_*).

// hdxTrn is the TRN of phase 3 that the recipient asks for in INFOh,
// in 35 ms units: about 1.5 s.
const hdxTrn = 43

// HdxEvent is what happens on a half-duplex modem.
type HdxEvent int

// The events of the half-duplex modem.
const (
	HdxCCUp        HdxEvent = iota // the control channel carries data
	HdxPrimaryUp                   // the primary channel does (both sides)
	HdxPrimaryDown                 // and has stopped
)

// HdxHost takes the bits and the events of a half-duplex modem.
type HdxHost interface {
	// GetBit returns the next bit to send: on the control channel
	// (primary false), or on the primary channel, -1 at its end.
	GetBit(primary bool) int
	// PutBit takes a received bit of the control channel or of the
	// primary channel.
	PutBit(primary bool, bit int)
	// Event tells what happened.
	Event(ev HdxEvent)
}

// hdxPart is the half-duplex modem's part of the V.34 pump.
type hdxPart struct {
	host      HdxHost
	hdxOn     bool // both have it (V.8)
	hdxSource bool // we send the primary channel
	hdxTrn    int  // phase 3's TRN, 35 ms units
	rinfoh    v34.Infoh
	hccTx     v34.CcTx
	hccRx     v34.CcRx
	hccRxInit bool
	hccRxOn   bool
	hdxP      v34.Params // the primary channel's data mode
	hdxRate   int
	hdxUp     bool // the control channel has been up
	// hdxMaxp and hdxMinp are the host's primary channel rates, in
	// units of 2400 bit/s (0: no limit).
	hdxMaxp, hdxMinp int
	hdxPriReq        bool // the host asks for the primary channel
	hdxPriDone       bool // and its GetBit said -1
	hdxPriUp         bool // the recipient: the primary's data is in
	hdxB1Tx, hdxB1Rx int  // B1's ones still to send, the B1 bits to drop
	hdxQuiet         int  // samples without the primary signal
}

// V34Hdx is a half-duplex V.34 modem for a fax machine.
type V34Hdx struct{ p *v34Pump }

// ErrHdxHost tells that a half-duplex modem has no host.
var ErrHdxHost = errors.New("pump: a half-duplex V.34 modem needs a host")

// NewV34Hdx makes a half-duplex V.34 modem that calls or answers.
//
//   - cfg: the configuration (ID, Source and Sink are not used; the
//     bits go to host). MaxRate limits the primary channel.
//   - sending: the caller sends the document (else it polls).
//   - host: takes the bits and the events.
func NewV34Hdx(cfg Config, sending bool, host HdxHost) (*V34Hdx, error) {
	if host == nil {
		return nil, ErrHdxHost
	}
	cfg.ID = V34
	cfg.Source, cfg.Sink = nil, nil
	if cfg.Runtime == nil {
		cfg.Runtime = &Runtime{}
	}
	if cfg.Rate == 0 {
		cfg.Rate = 8000
	}
	p, err := newV34Pump(&cfg, v8Opts{caller: cfg.Caller, hdx: true, hdxSend: sending})
	if err != nil {
		return nil, err
	}
	p.host = host
	return &V34Hdx{p}, nil
}

// Process takes the received samples and writes the samples to send.
// It returns OK, Connect once the control channel is up, or Error.
func (h *V34Hdx) Process(in, out []int16) Status { return h.p.Process(in, out) }

// Primary asks for the primary channel (the source alone), until the
// host's GetBit says -1; then the control channel again.
func (h *V34Hdx) Primary() {
	if h.p.hdxSource {
		h.p.hdxPriReq = true
	}
}

// SetRates limits the primary channel's rates to minp to maxp times
// 2400 bit/s (0: no limit), as T.31's +F34.
func (h *V34Hdx) SetRates(maxp, minp int) { h.p.hdxMaxp, h.p.hdxMinp = maxp, minp }

// On tells that both modems agreed on half-duplex V.34 in V.8.
func (h *V34Hdx) On() bool { return h.p.hdxOn }

// Source tells that we send the primary channel.
func (h *V34Hdx) Source() bool { return h.p.hdxOn && h.p.hdxSource }

// Rate returns the primary channel's rate in bit/s.
func (h *V34Hdx) Rate() int { return h.p.hdxRate }

// hdxTrnSyms returns phase 3's TRN (INFOh's length) in symbols.
func (p *v34Pump) hdxTrnSyms() int {
	b := p.baudRx
	if p.hdxSource {
		b = p.baudTx
	}
	return int(float32(p.hdxTrn*35) * v34.SymbolRate(b) / 1000)
}

// hdxChooseBaud picks, as the recipient after the source's L2, the
// symbol rate (the fastest that the probing allows, of those that both
// INFO0s have) and the carrier of the primary channel, and the most
// that it can take (maxRateRx).
func (p *v34Pump) hdxChooseBaud() {
	p.probe.Analyse(8000)
	best, bestRate, bestHigh := v34.Baud2400, 0, false
	for b := v34.Baud2400; b <= v34.Baud3429; b++ {
		rate := p.probe.RateOfBaud[b]
		if b == v34.Baud2743 || b == v34.Baud2800 {
			continue
		}
		if b == v34.Baud3429 && !(p.rinfo0.Allow3429 && p.rinfo0.Rates&p.info0Rates&0x04 != 0) {
			continue
		}
		// a carrier that the source's transmitter has
		high := v34.CallerCarrier(p.rinfo0.Rates, b)
		if high < 0 || rate == 0 {
			continue
		}
		if rate >= bestRate {
			best, bestRate, bestHigh = b, rate, high > 0
		}
	}
	p.baudRx, p.highRx = best, bestHigh
	p.maxRateRx = bestRate
	if bestRate == 0 {
		p.maxRateRx = v34.MinRate(best)
	}
	p.hdxTrn = hdxTrn
	p.logf("half-duplex: %d baud, high carrier %v, up to %d bit/s",
		int(v34.SymbolRate(best)+0.5), bestHigh, p.maxRateRx*2400)
}

// hdxCCGet fills bits with the host's control channel bits.
func (p *v34Pump) hdxCCGet(bits []byte) {
	for i := range bits {
		bits[i] = 1
		if p.host.GetBit(false) == 0 {
			bits[i] = 0
		}
	}
}

// hdxCCPut gives the received control channel bits to the host.
func (p *v34Pump) hdxCCPut(bits []byte) {
	for _, b := range bits {
		p.host.PutBit(false, int(b&1))
	}
}

// hdxPriGet fills bits with the primary channel's bits: B1's ones, the
// host's, then ones after their end.
func (p *v34Pump) hdxPriGet(bits []byte) {
	for i := range bits {
		b := 1
		switch {
		case p.hdxB1Tx > 0:
			p.hdxB1Tx--
		case !p.hdxPriDone:
			if b = p.host.GetBit(true); b < 0 {
				p.hdxPriDone = true
				b = 1
			}
		}
		bits[i] = b2byte(b != 0)
	}
}

// hdxPriPut gives the received primary channel bits to the host, B1's
// dropped.
func (p *v34Pump) hdxPriPut(bits []byte) {
	for _, b := range bits {
		if p.hdxB1Rx > 0 {
			p.hdxB1Rx--
			continue
		}
		p.host.PutBit(true, int(b&1))
	}
}

// hdxEvent tells the host what happened.
func (p *v34Pump) hdxEvent(ev HdxEvent) {
	p.logf("half-duplex event %d", ev)
	p.host.Event(ev)
}

// hdxCCStart starts the control channel's modem, silent, with its
// receiver listening.
func (p *v34Pump) hdxCCStart() {
	p.hccTx.Get, p.hccTx.Log = p.hdxCCGet, p.cfg.Log
	p.hccTx.Init(p.caller)
	if !p.hccRxInit {
		p.hccRx.Put, p.hccRx.Log = p.hdxCCPut, p.cfg.Log
		p.hccRx.Init(p.caller)
		p.hccRxInit = true
	}
	p.hccRx.Resync()
	p.hccRxOn = true
	p.setTx(v34TxHcc)
}

// rateCap returns the most rate N that the configuration and the rate
// shift of MNP 10 allow (14 with no limit).
func (p *v34Pump) rateCap() int {
	r := p.rateLimit()
	if r <= 0 || r >= 14*2400 {
		return 14
	}
	return r / 2400
}

// hdxMakeMP sets our MPh (Table 23/V.34): the most that the source
// sends or the recipient receives, the control channel at 1200 bit/s.
// The recipient asks for the trellis code and the expanded
// constellation, with no precoding.
func (p *v34Pump) hdxMakeMP() {
	mp := &p.hccTx.MP
	*mp = v34.MP{}
	if p.hdxSource {
		mp.RateCA = p.rateCap()
	} else {
		p.maxRateRx = min(p.maxRateRx, p.rateCap())
		mp.RateCA = p.maxRateRx
		mp.Trellis = v34Trellis
		mp.Expanded = 1
	}
	mp.RateMask = 0x3FFF
	// the host's limits (T.31's +F34)
	if p.hdxMaxp > 0 && mp.RateCA > p.hdxMaxp {
		mp.RateCA = p.hdxMaxp
	}
	if p.hdxMinp > 1 {
		mp.RateMask &= 0x3FFF << (p.hdxMinp - 1) & 0x3FFF
	}
}

// hdxParams sets the primary channel's data mode up from both MPh (the
// recipient's says how the source sends). It returns false when there
// is no common rate.
func (p *v34Pump) hdxParams() bool {
	l, r := &p.hccTx.MP, &p.hccRx.MP
	rec, b := l, p.baudRx
	if p.hdxSource {
		rec, b = r, p.baudTx
	}
	n := pickRate(b, min(l.RateCA, r.RateCA), l.RateMask&r.RateMask)
	if n == 0 || rec.Trellis > 2 || p.hdxP.Init(b, n, rec.Expanded != 0, false) != nil {
		return false
	}
	if rec.Nonlinear != 0 {
		p.hdxP.SetNonlinear(0.3125)
	}
	p.hdxP.States = 16 << rec.Trellis
	p.hdxP.SetPrecoder([6]int{})
	p.statCoding(!p.hdxSource, Coding{States: p.hdxP.States, Nonlinear: rec.Nonlinear != 0, Shaping: rec.Expanded != 0})
	p.hdxRate = p.hdxP.Rate
	p.logf("half-duplex primary channel %d bit/s, %d states", p.hdxRate, p.hdxP.States)
	return true
}

// hdxCCUp tells the host that the control channel carries data (E both
// ways), with a Connect the first time.
func (p *v34Pump) hdxCCUp() Status {
	p.setState(cchData)
	p.hdxEvent(HdxCCUp)
	if p.hdxUp {
		return OK
	}
	p.hdxUp, p.connected = true, true
	if p.hdxSource {
		return p.connectAt(p.hdxRate, 1200)
	}
	return p.connectAt(1200, p.hdxRate)
}

// hdxFail logs why the half-duplex modem stops and returns Error.
func (p *v34Pump) hdxFail(why string) Status {
	p.logf("half-duplex: %s", why)
	p.fail = why
	return Error
}

// hdxStep runs one sample of the half-duplex states.
//
//   - c: the samples in the state.
func (p *v34Pump) hdxStep(c int) Status {
	switch {
	case p.state <= p2hSInfoh:
		return p.hdxP2Source(c)
	case p.state <= p2hRInfoh:
		return p.hdxP2Recipient(c)
	case p.state <= p3hREnd:
		return p.hdxP3(c)
	case p.state <= cchOff:
		return p.hdxCC(c)
	}
	return p.hdxPrimary(c)
}

// hdxP2Source runs phase 2 of the source: our tone, a reversal 40 ms
// after the recipient's, L1 and L2, our tone, then the recipient's
// INFOh.
func (p *v34Pump) hdxP2Source(c int) Status {
	switch p.state {
	case p2hSTone:
		if p.info0Resend(c) {
			break
		}
		if p.evInfo0 && p.evRev {
			p.setState(p2hS40)
			p.count = p.total - p.revTime
		}
	case p2hS40:
		if c >= p.revWait() {
			p.setState(p2hSRev)
			p.ccRev = true
		}
	case p2hSRev:
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2hSL1)
			p.startProbe()
		}
	case p2hSL1:
		if c >= p.ms(l1Ms) {
			p.setState(p2hSL2)
			p.probeGain = 1
		}
	case p2hSL2:
		if p.toneBlocks >= 3 || c >= p.ms(l2MaxMs) {
			p.setState(p2hSInfoh)
			p.ccTone()
		}
	case p2hSInfoh:
		if p.evInfo1 {
			if p.rinfoh.Baud >= v34.NBauds {
				return p.hdxFail("INFOh: no such symbol rate")
			}
			p.baudTx, p.highTx, p.hdxTrn = p.rinfoh.Baud, p.rinfoh.High, p.rinfoh.Trn
			p.ptx.Init(p.baudTx, p.highTx, p.caller)
			p.ptx.SetPreemph(p.rinfoh.Preemph)
			p.setTx(v34TxPrimary)
			p.setState(p3hSilence)
		} else if c >= p.ms(3000) {
			return p.hdxFail("no INFOh")
		}
	}
	return OK
}

// hdxP2Recipient runs phase 2 of the recipient: our tone, a reversal
// on the source's INFO0, silence through its L1 and L2, then the
// symbol rate, our tone and INFOh.
func (p *v34Pump) hdxP2Recipient(c int) Status {
	switch p.state {
	case p2hRTone:
		if p.info0Resend(c) {
			break
		}
		if c >= p.ms(50) && p.evInfo0 {
			p.setState(p2hRRev)
			p.ccRev = true
			p.evRev = false
		}
	case p2hRRev:
		if p.revOnLine() >= p.ms(10) {
			p.setState(p2hRProbe)
			p.ccSilence()
		}
	case p2hRProbe:
		if p.l1Start != 0 && p.total-p.l1Start >= p.ms(probeEndMs) {
			p.hdxChooseBaud()
			p.setState(p2hRTone2)
			p.ccTone()
		} else if c >= p.ms(3000) {
			return p.hdxFail("no L1")
		}
	case p2hRTone2:
		if p.toneBlocks >= 3 {
			p.setState(p2hR25)
		} else if c >= p.ms(3000) {
			return p.hdxFail("no tone after L2")
		}
	case p2hR25:
		if c >= p.ms(25) {
			p.setState(p2hRInfoh)
			p.cctx.b = v34.MakeInfoh(p.cctx.b, p.hdxTrn, p.highRx, p.baudRx)
			p.cctx.pos = 0
			p.ccSend()
		}
	case p2hRInfoh:
		if !p.ccBusy() {
			p.ccSilence()
			p.prx.Init(p.baudRx, p.highRx, p.caller)
			p.prx.Hdx = true
			p.prxOn = true
			p.setState(p3hRTrain)
		}
	}
	return OK
}

// hdxP3 runs phase 3: the source's S, S-bar, PP and TRN, then the
// control channel; the recipient trains on them.
func (p *v34Pump) hdxP3(c int) Status {
	switch p.state {
	// the source
	case p3hSilence:
		if c >= p.ms(70) {
			p.txNext(p3hS, v34.TxS)
		}
	case p3hS:
		if p.ptx.N >= 128 {
			p.txNext(p3hSBar, v34.TxSBar)
		}
	case p3hSBar:
		if p.ptx.N >= 16 {
			p.txNext(p3hPP, v34.TxPP)
		}
	case p3hPP:
		if p.ptx.N >= 288 {
			p.txNext(p3hTRN, v34.TxTRN)
		}
	case p3hTRN:
		if p.ptx.N >= p.hdxTrnSyms() {
			p.txNext(p3hEnd, v34.TxSilence)
		}
	case p3hEnd:
		// the control channel after 70 ms (12.4.1.1/V.34)
		if c >= p.ms(70) {
			p.hdxCCStart()
			p.hdxMakeMP()
			p.hccTx.Segment(v34.CcPPh)
			p.setState(cchStart)
		}
	// the recipient
	case p3hRTrain:
		r := &p.prx
		if r.Stage == v34.RxTRN && r.N >= p.hdxTrnSyms()-16 {
			// the equalizer for the resynchronizations
			r.SaveGood()
			p.logf("half-duplex TRN in, mse %.4f", r.MSE)
			p.setState(p3hREnd)
		} else if c >= p.ms(4000)+p.hdxTrnSyms()*1000/int(v34.SymbolRate(p.baudRx))*v34Srate/1000 {
			return p.hdxFail("no phase 3 training")
		}
	case p3hREnd:
		// the control channel once the training has gone (the primary
		// receiver is still on the line: its symbol timing goes on)
		if !p.prx.On || c >= p.ms(100) {
			p.hdxCCStart()
			p.setState(cchWait)
		}
	}
	return OK
}

// hdxCC runs the control channel: its start-up (12.4/V.34), its
// resynchronization (12.6/V.34), its data, and the source's turn-off.
func (p *v34Pump) hdxCC(c int) Status {
	tx, rx := &p.hccTx, &p.hccRx
	minAlt := 32
	if p.hdxSource {
		minAlt = 16
	}
	switch p.state {
	case cchWait:
		switch {
		case rx.EvPPh:
			p.hdxMakeMP()
			tx.Segment(v34.CcPPh)
			p.setState(cchStart)
		case rx.EvShBar:
			tx.Segment(v34.CcSh)
			p.setState(cchResync)
		case c >= p.ms(3000):
			return p.hdxFail("no control channel")
		}
	case cchStart:
		// PPh, ALT (16 T at least, until the remote's PPh), MPh until
		// the remote's is in, E
		if tx.Seg == v34.CcPPh && tx.N >= 32 {
			tx.Segment(v34.CcALT)
		}
		if tx.Seg == v34.CcALT && rx.EvPPh && tx.N >= minAlt {
			tx.Segment(v34.CcMPh)
		}
		if tx.Seg == v34.CcMPh && rx.EvMP {
			tx.MPToE = true
		}
		if tx.Seg == v34.CcData && rx.EvE {
			if !p.hdxParams() {
				return p.hdxFail("no common rate")
			}
			return p.hdxCCUp()
		}
		if c >= p.ms(6000) {
			return p.hdxFail("control channel start-up failed")
		}
	case cchResync:
		// Sh, S-bar h, ALT (16 T at least, and the remote's Sh, S-bar
		// h), E
		if tx.Seg == v34.CcSh && tx.N >= 24 {
			tx.Segment(v34.CcShBar)
		}
		if tx.Seg == v34.CcShBar && tx.N >= 8 {
			tx.Segment(v34.CcALT)
		}
		if tx.Seg == v34.CcALT && rx.EvShBar && tx.N >= minAlt {
			tx.Segment(v34.CcE)
		}
		if tx.Seg == v34.CcData && rx.EvE {
			return p.hdxCCUp()
		}
		if c >= p.ms(3000) {
			return p.hdxFail("control channel resync failed")
		}
	case cchData:
		r := &p.prx
		switch {
		case p.hdxSource && p.hdxPriReq:
			// the turn-off: 4 T of ones
			p.hdxPriReq = false
			tx.Segment(v34.CcOnes)
			p.setState(cchOff)
		case !p.hdxSource && !r.DataOn:
			// The primary receiver waits for the source's S
			// meanwhile (its resynchronization, 12.5/V.34).
			r.Data.Put = p.hdxPriPut
			r.StartData(&p.hdxP)
			r.Idle()
		case !p.hdxSource && !rx.On && tx.Seg != v34.CcSilence:
			// the source turned its control channel off
			tx.Segment(v34.CcSilence)
		case !p.hdxSource && r.Stage != v34.RxIdle:
			// its S: the primary channel, ours silent
			tx.Segment(v34.CcSilence)
			p.hccRxOn, p.hdxPriUp = false, false
			p.hdxQuiet = 0
			p.setState(priRWait)
		}
	case cchOff:
		if tx.Seg == v34.CcOnes && tx.N >= 4 {
			tx.Segment(v34.CcSilence)
			p.hccRxOn = false
			p.setState(priGap)
		}
	}
	return OK
}

// hdxPrimary runs the primary channel: the source's S, S-bar, PP, B1
// and data, then the control channel again; the recipient takes the
// data until the signal goes.
func (p *v34Pump) hdxPrimary(c int) Status {
	switch p.state {
	// the source
	case priGap:
		if c >= p.ms(70) {
			p.setTx(v34TxPrimary)
			p.txNext(priS, v34.TxS)
		}
	case priS:
		if p.ptx.N >= 128 {
			p.txNext(priSBar, v34.TxSBar)
		}
	case priSBar:
		if p.ptx.N >= 16 {
			p.txNext(priPP, v34.TxPP)
		}
	case priPP:
		if p.ptx.N >= 288 {
			// B1: a data frame of ones, twice
			p.hdxB1Tx = 2 * p.hdxP.B * p.hdxP.P
			p.hdxPriDone = false
			p.ptx.Data.Get = p.hdxPriGet
			p.ptx.StartData(&p.hdxP)
			// (hdxPriGet sends this B1: not the data encoder's own)
			p.ptx.Data.B1Left = 0
			p.txNext(priData, v34.TxData)
			p.hdxEvent(HdxPrimaryUp)
		}
	case priData:
		if p.hdxPriDone {
			p.setState(priOnes)
		}
	case priOnes:
		if c >= p.ms(35) {
			p.txNext(priEnd, v34.TxSilence)
		}
	case priEnd:
		// the control channel again after 70 ms (12.6.1.1/V.34)
		if c >= p.ms(70) {
			p.hdxEvent(HdxPrimaryDown)
			p.setTx(v34TxHcc)
			p.hccTx.Segment(v34.CcSh)
			p.hccRx.Resync()
			p.hccRxOn = true
			p.setState(cchResync)
		}
	// the recipient
	case priRWait:
		r := &p.prx
		if !p.hdxPriUp && r.Stage == v34.RxData {
			p.hdxPriUp = true
			p.hdxB1Rx = p.hdxP.B * p.hdxP.P
			p.hdxEvent(HdxPrimaryUp)
		}
		if !p.hdxPriUp {
			if c >= p.ms(10000) {
				return p.hdxFail("no primary channel")
			}
			break
		}
		if r.On {
			p.hdxQuiet = 0
		} else {
			p.hdxQuiet++
		}
		if p.hdxQuiet >= p.ms(20) {
			r.DataOn = false
			r.Idle()
			p.hdxEvent(HdxPrimaryDown)
			p.hccRx.Resync()
			p.hccRxOn = true
			p.setState(cchWait)
		}
	}
	return OK
}

// hdxRxSample takes a received sample from phase 3 on: no echo to
// cancel, one receiver at a time. The control channel's receiver keeps
// its timing while the primary channel is on.
func (p *v34Pump) hdxRxSample(x float32) {
	if p.hccRxInit {
		p.hccRx.Hold = !p.hccRxOn
		p.hccRx.Sample(x)
	}
	if p.prxOn {
		p.prx.Sample(x)
	}
}

// hdxRole names the half-duplex role for the log.
func hdxRole(source bool) string {
	if source {
		return "source"
	}
	return "recipient"
}
