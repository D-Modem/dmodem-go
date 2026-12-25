// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/vcvm"
)

// The V.cvm pump, as dsp/dp_vcvm.cpp of the C++ modem: what V.8 hands
// the call to when CM and JM both carry the information field of V.cvm.
// It runs one DCE of package vcvm at 8000 Hz (a 9600 Hz line through
// converters). The bits of the link are its octets, the first bit the
// least significant. CONNECT comes at the coded rates once data goes
// both ways.

// vcvmPump is the V.cvm pump.
type vcvmPump struct {
	Base
	at8k
	mdm      vcvm.Modem
	up       bool // CONNECT reported
	renegs   int
	retrains int
	in8      []float32
	out8     []float32
	su       *vcvm.Startup
	suLogged int
	logged   int
	bits     [8]byte
}

func init() { Register(newVCVM, VCVM) }

// newVCVM makes the pump of VCVM: V.8 with V.cvm offered (the V.34
// pump) first, then, once V.8 agrees on V.cvm (Runtime.VCVMPeer), the
// V.cvm pump.
//
//   - cfg: the configuration of the pump.
func newVCVM(cfg *Config) (Pump, error) {
	modes := cfg.Runtime.VCVMModes
	if modes == 0 {
		modes = vcvm.MAll
	}
	if cfg.Runtime.VCVMPeer == nil {
		return newV34Pump(cfg, v8Opts{caller: cfg.Caller, vcvm: true, vcvmCaps: vcvm.CapsFor(modes, 8000)})
	}
	p := &vcvmPump{}
	p.setup(cfg, "VCVM")
	if err := p.at8k.init(cfg.Rate); err != nil {
		return nil, err
	}
	c := vcvm.ModemConfig{Startup: vcvm.DefaultStartupConfig()}
	c.Startup.Calling = cfg.Caller
	c.Startup.Modes = modes
	c.Startup.Own = vcvm.CapsFor(modes, 8000)
	c.Startup.Peer = vcvm.DecodeCaps(cfg.Runtime.VCVMPeer)
	// The link of this modem has no V.44 and no zstd: INFO0 does not
	// indicate them.
	c.Startup.NoV44Dict, c.Startup.NoZstd = true, true
	if err := p.mdm.Init(&c, p.source, p.sink); err != nil {
		return nil, err
	}
	p.logf("%s, the peer's field % x", side(cfg.Caller), cfg.Runtime.VCVMPeer)
	cfg.Runtime.VCVMPeer = nil
	cfg.Runtime.VCVM = VCVMReport{}
	return p, nil
}

// source returns an octet of the bits of the link, the first the least
// significant. While the data of the peer does not decode it returns
// HDLC flags and leaves the link alone: its frames would go unanswered,
// and its T401 would run out on polls whose answers cannot come.
func (p *vcvmPump) source() int {
	if p.mdm.RxWaiting() {
		return 0x7e
	}
	p.getBits(p.bits[:])
	v := 0
	for i, b := range p.bits {
		v |= int(b&1) << i
	}
	return v
}

// sink gives the octets that the modem decoded to the link, the first
// bit the least significant.
func (p *vcvmPump) sink(d []byte) {
	for _, o := range d {
		for k := range p.bits {
			p.bits[k] = o >> k & 1
		}
		p.putBits(p.bits[:])
	}
}

// logLines gives what the start-up and the modem have logged since to
// the log of the pump, a whole line at a time.
func (p *vcvmPump) logLines() {
	out := func(l string, at *int) {
		for *at < len(l) {
			e := strings.IndexByte(l[*at:], '\n')
			if e < 0 {
				return
			}
			p.logf("%s", l[*at:*at+e])
			*at += e + 1
		}
	}
	if su := p.mdm.Startup(); su != p.su {
		p.su, p.suLogged = su, 0
	}
	if p.su != nil {
		out(p.su.Log(), &p.suLogged)
	}
	out(p.mdm.Log(), &p.logged)
}

// report puts the figures of the connection into the runtime (+CVM?,
// S44, S45).
func (p *vcvmPump) report() {
	t, r := p.mdm.TxLoading(), p.mdm.RxLoading()
	p.rt.VCVM = VCVMReport{
		On: true, RawTx: t.RawBps(), RawRx: r.RawBps(), CodedTx: t.CodedBps(), CodedRx: r.CodedBps(),
		SymTenths: int(r.SymMs()*10 + 0.5), TonesTx: t.Loaded(), TonesRx: r.Loaded(), CodeRate: r.Rate,
		Renegs: p.mdm.Renegotiations(), Erasures: p.mdm.RxStats().Erasures,
	}
}

// Process runs a block of line samples through the modem at 8000 Hz:
// the renegotiations, retrains and CONNECT reported; Error on a failure
// or no connection in time.
func (p *vcvmPump) Process(in, out []int16) Status {
	ret := OK
	p.in8 = p.in8[:0]
	for _, x := range in {
		p.in(float32(x), func(y float32) { p.in8 = append(p.in8, y) })
	}
	if cap(p.out8) < len(p.in8) {
		p.out8 = make([]float32, len(p.in8))
	}
	p.out8 = p.out8[:len(p.in8)]
	p.mdm.Process(p.in8, p.out8)
	for _, y := range p.out8 {
		p.send(y)
	}
	for i := range out {
		out[i] = dsp.Clip16(p.next())
	}
	p.logLines()
	p.total += len(in)
	if p.mdm.State() == vcvm.ModemFailed {
		p.logf("%s", p.mdm.Why())
		return Error
	}
	if n := p.mdm.Renegotiations(); n != p.renegs {
		p.renegs = n
		p.statReneg(false)
		if p.up {
			p.setRates(p.mdm.TxLoading().CodedBps(), p.mdm.RxLoading().CodedBps())
			p.report()
		}
	}
	if n := p.mdm.Retrains(); n != p.retrains {
		p.retrains = n
		p.statRetrain(false)
	}
	if !p.up && p.mdm.Connected() {
		p.up = true
		if p.mdm.RTTMs() > 0 {
			p.statRTD(p.mdm.RTTMs())
		}
		p.report()
		ret = p.connectAt(p.mdm.TxLoading().CodedBps(), p.mdm.RxLoading().CodedBps())
	}
	if !p.up && p.total >= p.timeout {
		p.logf("no connection in time")
		return Error
	}
	return ret
}
