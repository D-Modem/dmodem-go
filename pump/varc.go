// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/varc"
)

// The V.ARC pump, as dsp/dp_varc.cpp of the C++ modem: what V.8 hands
// the call to when CM and JM both carry V.ARC's block. It keeps the
// line quiet to 0.4 s after V.8, does the handshake (package varc),
// then V.ARC/G.711: the codewords of the call are the data. The stream
// goes to and from the link as start-stop characters (8N1), as the
// relay pump's does: V.ARC's link layer corrects the errors itself.
//
// This port runs on a SIP call at 8000 Hz. When the handshake selects
// V.ARC/DMT, or the path changes the codewords of V.ARC/G.711 (no sync
// word in 4 s, or the channel not loaded in 10 s), the call goes on as
// V.ARC/DMT at 8000 Hz (7.5, 9; varcwave.go). When it selects PCM
// locked to G.711, the call is V.ARC/PCM locked (10); when that cannot
// start, the call goes on as the PCM waveform (10.6). When it selects
// QAM or the PCM waveform, the call is that waveform (11).

// The states of the V.ARC pump.
const (
	varcQuiet = iota
	varcHello
	varcRun
)

const (
	varcQuietMs = 325 // the 0.4 s after V.8, of which V.8 kept 75 ms (3.3)
	varcSyncS   = 4   // no sync word in so long: not V.ARC/G.711 (7.5)
	varcLoadS   = 10  // not loaded in so long: not V.ARC/G.711 (7.5)
	varcWaveS   = 120 // a modulated mode not loaded in so long: the end
)

// varcPump is the V.ARC pump.
type varcPump struct {
	Base
	law      g711.Law
	own      varc.Caps
	hello    varc.Hello
	st       *varc.Station
	inbox    []byte // the stream that arrived, for the DTE
	up       bool   // Connect reported
	moving   bool   // the data moves (a block after Connect)
	txBps    int
	rxBps    int
	resets   uint64
	chars    []byte // (scratch: the DTE's characters of a block)
	mode     string // the mode, for the log
	direct   bool   // the codewords are the data: V.ARC/G.711 or PCM locked
	locked   bool   // V.ARC/PCM locked (10)
	squeeze  varc.Squeeze
	loggedZ  byte // the methods of compression last logged, out << 4 | in
	varcWave      // the modulated mode
}

func init() { Register(newVARC, VARC, VARCQ, VARCP) }

// newVARC makes the pump of a mode of V.ARC: V.8 with V.ARC's block
// (the V.34 pump) first, then, once V.8 agrees on V.ARC
// (Runtime.VARCOn), the V.ARC pump.
//
//   - cfg: the configuration of the pump.
func newVARC(cfg *Config) (Pump, error) {
	if !cfg.Runtime.VARCOn {
		return newV34Pump(cfg, v8Opts{caller: cfg.Caller, varc: cfg.ID})
	}
	cfg.Runtime.VARCOn = false
	p := &varcPump{}
	p.setup(cfg, cfg.ID.String())
	if cfg.Rate != 8000 {
		p.logf("sample rate %d not supported", cfg.Rate)
		return nil, ErrUnknownID
	}
	p.law, p.own = g711.ULaw, varc.DefaultCaps()
	p.own.Line = varc.LineULaw
	if cfg.Runtime.ALaw {
		p.law, p.own.Line = g711.ALaw, varc.LineALaw
	}
	switch cfg.ID {
	case VARCQ:
		p.own.Mod = varc.ModQAM
	case VARCP:
		p.own.Mod = varc.ModPCM
	}
	// +VARC: what this end asks the far end to send with (QAM and PCM)
	if p.own.Mod != varc.ModDMT {
		p.own.Baud = cfg.Runtime.VARCBaud
		p.askCode, p.askBits = cfg.Runtime.VARCCode, cfg.Runtime.VARCBits
	}
	p.setState(varcQuiet)
	p.logf("start, %s, %s, set to %s", side(cfg.Caller), lawName(cfg.Runtime.ALaw), []string{"multicarrier", "QAM", "PCM"}[p.own.Mod])
	return p, nil
}

// lawName returns the name of the G.711 law for the log.
func lawName(alaw bool) string {
	if alaw {
		return "A-law"
	}
	return "mu-law"
}

// Process runs a block of the line: the quiet time, the handshake,
// then V.ARC/G.711.
func (p *varcPump) Process(in, out []int16) Status {
	clear(out)
	i := 0
	for ; i < len(in) && p.state == varcQuiet; i++ {
		if p.count >= p.ms(varcQuietMs) {
			p.hello.Init(p.caller, float32(p.rate), p.own)
			p.setState(varcHello)
			p.logf("handshake")
			break
		}
		p.count++
		p.total++
	}
	for ; i < len(in) && p.state == varcHello; i++ {
		y := p.hello.Sample(float32(in[i]) / 32768)
		out[i] = dsp.Clip16(y * 32767)
		p.count++
		p.total++
		switch p.hello.State() {
		case varc.HelloFailed:
			p.logf("handshake failed: %s", p.hello.Why())
			return Error
		case varc.HelloDone:
			if st := p.selected(); st != OK {
				return st
			}
		}
		if p.total >= p.timeout {
			p.logf("handshake timeout")
			return Error
		}
	}
	if i < len(in) && p.state == varcRun {
		n := len(in) - i
		st := p.run(in[i:], out[i:])
		p.count += n
		p.total += n
		return st
	}
	return OK
}

// selected starts the mode that the handshake selected.
func (p *varcPump) selected() Status {
	sel := p.hello.Selected()
	p.logf("%s; mode %02x", p.hello.Why(), sel)
	mod := varc.Mod(sel & 3)
	locked := mod == varc.ModPCM && sel&varc.SelLocked != 0
	// rule 7: fits only for V.ARC/QAM with both directions at 16000 Hz
	// or less, no conversion; the far end's fit is what this end sends
	// with (4.5)
	far := p.hello.Far()
	fits := mod == varc.ModQAM && p.own.RxRate == far.TxRate && p.own.TxRate == far.RxRate &&
		p.own.RxRate == p.own.TxRate && p.own.RxRate <= 16000
	p.fit, p.ownFit = 0, 0
	if fits {
		p.ownFit = p.hello.OwnFit()
		if far.Fit <= 3 {
			p.fit = far.Fit
		}
		p.logProbe()
	}
	p.st = varc.NewG711Station(p.law == g711.ALaw, float64(p.rate))
	p.offerSqueeze()
	p.setState(varcRun)
	p.direct, p.mode = true, "V.ARC/G.711"
	switch {
	case locked:
		p.toLocked()
	case mod == varc.ModQAM:
		p.toWave(false)
	case mod == varc.ModPCM:
		p.toWave(true)
	case sel&varc.SelDirect == 0:
		p.toDMT()
	default:
		p.logf("V.ARC/G.711")
	}
	return OK
}

// offerSqueeze offers the far end the compression that the modem
// allows (Runtime.VARCZ), in SQUEEZE frames (6.7, 12).
func (p *varcPump) offerSqueeze() {
	can := p.rt.VARCZ
	p.squeeze.Offer(can)
	p.st.Arq.Squeeze = &p.squeeze
	names := ""
	for _, m := range []byte{varc.ZLZ, varc.ZV44, varc.ZV42bis} {
		if can&m != 0 {
			names += " " + varc.SqueezeName(m)
		}
	}
	if names == "" {
		names = " none"
	}
	p.logf("compression offered:%s", names)
}

// logProbe logs the far end's probe tones (4.2) and the fits.
func (p *varcPump) logProbe() {
	pr := p.hello.Probe()
	if !p.hello.Probed() {
		p.logf("no probe tones of the far end: fit 0")
		return
	}
	p.logf("the far end's probe, its edges against its middle: %.0f, %.0f, %.0f, %.0f, %.0f dB; fit %d asked for, fit %d sent",
		pr.LevelDB(2), pr.LevelDB(3), pr.LevelDB(4), pr.LevelDB(5), pr.LevelDB(6), p.ownFit, p.fit)
}

// toLocked goes on as V.ARC/PCM locked to G.711 (10), on the same
// link: each sample is a codeword of a set that the receiver selects.
func (p *varcPump) toLocked() {
	law := varc.LineKindMu
	if p.law == g711.ALaw {
		law = varc.LineKindALaw
	}
	p.st.Change(varc.NewLockedTx(), varc.NewLockedRx(p.law == g711.ALaw), law)
	p.locked, p.mode = true, "V.ARC/PCM locked"
	p.logf("V.ARC/PCM locked to G.711")
}

// run runs a block of V.ARC/G.711: Connect once the channel is loaded,
// then the stream each way; Error when the mode cannot start.
func (p *varcPump) run(in, out []int16) Status {
	st := p.st
	if p.moving {
		// the DTE's characters while the link has room: two seconds of
		// the stream at most wait
		limit := max(p.txBps, 8000) / 4
		p.chars = p.chars[:0]
		for st.Arq.Pending()+len(p.chars) < limit {
			c := p.dteChar()
			if c < 0 {
				break
			}
			p.chars = append(p.chars, byte(c))
		}
		if len(p.chars) > 0 {
			st.Arq.Write(p.chars)
		}
	}
	for k, x := range in {
		if p.direct {
			cw := g711.EncodeSM(p.law, int32(x))
			out[k] = g711.DecodeOctet(p.law, st.G711Step(cw))
		} else {
			out[k] = p.waveSample(st, x)
		}
	}
	// the DTE asks for a retrain (ATO1): AGAIN in a modulated mode;
	// V.ARC has no renegotiation (the tables follow the line)
	if r := p.rt.LinkReq; r > 0 && p.moving {
		p.rt.LinkReq = 0
		if r == 1 && !p.direct {
			p.askAgain("asked for")
		}
	}
	if p.moving {
		p.inbox = append(p.inbox, st.Arq.Read()...)
		// to the DTE at twice the receiving rate at most
		n := min(max(64, p.rxBps*len(in)/p.rate/4), len(p.inbox))
		if n > 0 {
			p.toLink(string(p.inbox[:n]))
			p.inbox = p.inbox[n:]
		}
	}
	z := &p.squeeze
	if zs := z.MethodOut()<<4 | z.MethodIn(); zs != p.loggedZ {
		p.loggedZ = zs
		p.logf("compression %s out, %s in", varc.SqueezeName(z.MethodOut()), varc.SqueezeName(z.MethodIn()))
	}
	if z.Broken() {
		// nothing after the first wrong octet can be read (12.1)
		p.logf("the far end's compressed stream is not readable")
		return Error
	}
	if st.Resets != p.resets {
		p.resets = st.Resets
		p.logf("the link starts again from mark 0")
		p.statRetrain(false)
	}
	if p.up {
		p.moving = true
		if (st.TxBps() != p.txBps || st.RxBps() != p.rxBps) && st.Loaded() && st.RxBps() > 0 {
			p.txBps, p.rxBps = st.TxBps(), st.RxBps()
			p.logf("rates %d/%d", p.txBps, p.rxBps)
			p.statReneg(false)
			p.setRates(p.txBps, p.rxBps)
		}
		return OK
	}
	if st.Loaded() {
		p.up = true
		p.txBps, p.rxBps = st.TxBps(), st.RxBps()
		p.statLineBoth(float32(p.rate), 0)
		p.logf("%s loaded: transmitting %d, receiving %d", p.mode, p.txBps, p.rxBps)
		return p.connectAt(p.txBps, p.rxBps)
	}
	t := st.InMode()
	rate := uint64(p.rate)
	switch {
	case p.direct && ((st.FirstSync() == 0 && t >= varcSyncS*rate) || t >= varcLoadS*rate):
		why := "no sync word in 4 s"
		if st.FirstSync() != 0 {
			why = "the channel is not loaded in 10 s"
		}
		// 10.6: PCM locked goes on as the PCM waveform; 7.5:
		// V.ARC/G.711 goes on as V.ARC/DMT
		if p.locked {
			p.logf("%s: %s: on as V.ARC/PCM, the waveform", p.mode, why)
			p.toWave(true)
			break
		}
		p.logf("%s: %s: on as V.ARC/DMT", p.mode, why)
		p.toDMT()
	case !p.direct && t >= varcWaveS*rate:
		p.logf("%s: the channel is not loaded in 120 s", p.mode)
		return Error
	}
	return OK
}
