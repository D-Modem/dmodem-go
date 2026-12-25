// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"strings"

	"github.com/D-Modem/dmodem-go/vwb"
)

// The V.wb pump (+MS=VWB or 200): one end of package vwb's wideband
// modem on a bare pair at 48000, 96000 or 192000 Hz, the caller on the
// lower band. The link's bits are its octets, the first bit the least
// significant. It connects once data goes in both directions, and gives
// the rates again after a retrain.

// vwbPump is the V.wb pump.
type vwbPump struct {
	Base
	mdm      *vwb.Modem
	up       bool // the connection reported
	retrains int
	tx, rx   int // the rates that the modem has
	log      modemLog
	bits     [8]byte
}

// init registers the pump.
func init() { Register(newVWB, VWB) }

// newVWB makes the V.wb pump. It refuses the rates under 48000 Hz. S7
// is the time to a data connection, and to one again after a retrain.
func newVWB(cfg *Config) (Pump, error) {
	p := &vwbPump{}
	p.setup(cfg, "VWB")
	c := vwb.Config{Fs: cfg.Rate, Calling: cfg.Caller, TimeoutS: p.timeout / p.rate}
	if e := testEnv("DSP_VWB_MAXBITS", cfg.Caller); e != "" {
		c.MaxBits = envInt(e, 0)
	}
	m, err := vwb.New(c, p.source, p.sink)
	if err != nil {
		p.logf("%d Hz: the wideband mode needs 48000 Hz or more", cfg.Rate)
		return nil, err
	}
	p.mdm = m
	p.log.relay(m.TakeLog(), p.logf)
	return p, nil
}

// source returns an octet of the link's bits, the first bit the least
// significant (ones when the link has none).
func (p *vwbPump) source() byte {
	b := p.bits[:]
	for i := range b {
		b[i] = 1
	}
	p.getBits(b)
	var v byte
	for i, x := range b {
		v |= (x & 1) << i
	}
	return v
}

// sink gives the octets received to the link, the first bit the least
// significant.
func (p *vwbPump) sink(d []byte) {
	for _, o := range d {
		for k := range p.bits {
			p.bits[k] = o >> k & 1
		}
		p.putBits(p.bits[:])
	}
}

// Process runs a block of samples through the modem. It connects when
// data first goes in both directions and gives the rates (and a
// retrain) after; it fails when the modem has no data again within S7.
func (p *vwbPump) Process(in, out []int16) Status {
	ret := OK
	p.mdm.Process(in, out)
	p.total += len(in)
	p.log.relay(p.mdm.TakeLog(), p.logf)
	if p.mdm.State() == vwb.Failed {
		p.logf("%s", p.mdm.Why())
		return Error
	}
	if r := p.mdm.Retrains(); r != p.retrains {
		p.retrains = r
		p.statRetrain(false)
	}
	if !p.mdm.Connected() {
		return ret
	}
	p.snr = p.mdm.SNR()
	if !p.up {
		p.up = true
		ret = p.connectAt(p.mdm.TxRate(), p.mdm.RxRate())
	}
	if tx, rx := p.mdm.TxRate(), p.mdm.RxRate(); tx != p.tx || rx != p.rx {
		p.tx, p.rx = tx, rx
		p.setRates(tx, rx)
	}
	return ret
}

// Modem returns the V.wb modem, for the statistics and the tests.
func (p *vwbPump) Modem() *vwb.Modem { return p.mdm }

// Stats returns the statistics of Base, and the clock of the far end.
func (p *vwbPump) Stats() Stats {
	s := p.Base.Stats()
	s.TimingOffset = float32(p.mdm.ClockPPM())
	s.Have |= HaveTimingOffset
	return s
}

// modemLog relays the log of a modem of its own package (PEP, V.wb) to
// the pump's log, a whole line at a time.
type modemLog struct{ pending string }

// relay adds the text to what waits, and logs each whole line of it.
//
//   - text: the modem's new log text.
//   - logf: the pump's log.
func (l *modemLog) relay(text string, logf func(string, ...any)) {
	l.pending += text
	for {
		i := strings.IndexByte(l.pending, '\n')
		if i < 0 {
			return
		}
		logf("%s", l.pending[:i])
		l.pending = l.pending[i+1:]
	}
}
