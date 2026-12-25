// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// V.29 FastPOS (pump.V29FP), a port of dsp/dp_v29fp.cpp: V.29 (9600
// bit/s, or 7200 and 4800) half duplex on the switched network, for
// point of sale terminals and their hosts.
//
// FastPOS is Hypercom's. No Recommendation describes it, and D-Modem
// follows what is published of it (Silicon Labs' AN93, Appendix D):
// the calling terminal sends a 980 Hz calling tone, the host answers
// with a 2225 Hz answer tone, and then each side sends in turn, one
// burst of V.29 at a time. Each burst has its training (as the V.29 of
// fax, about 250 ms) and then the data. The DTEs frame their data as
// HDLC (SDLC) frames; plain characters go too.
//
// The answerer: silence, the answer tone (400 ms), 75 ms of silence,
// CONNECT. The caller: CONNECT at once (the host heard its call
// progress). Neither side sends until its DTE has data.
//
// The turns: a side whose line is quiet (no signal for 25 ms) takes the
// bits of its link at the rate of the line and looks at them. Idle bits
// (marks, or HDLC flags) are dropped. At the first data (a 0 that is no
// part of a flag) the burst starts: the training, then the last 32 bits
// taken, then the bits of the link as they come, until 32 of them in a
// row are idle. The receiver is deaf while its own side sends, and
// starts again after each burst. The data of the far end goes to the
// link while its signal lasts, until its shutdown (64 ones in a row).
//
// In data the call stays up with no carrier: the DTE ends it.

// The times and the bit counts of FastPOS.
const (
	fpAnsMs      = 400  // the answer tone (S50 0)
	fpAnsHz      = 2225 // its frequency
	fpSilenceMs  = 200  // the silence before it
	fpGapMs      = 75   // the silence after it
	fpLeadBits   = 32   // the bits kept from before the data of a burst
	fpEndIdle    = 32   // idle bits that end a burst
	fpRxEndOnes  = 64   // received ones in a row that end the far end's burst
	fpQuietMs    = 25   // the line quiet this long before we send
	fpEchoMs     = 30   // after our burst, the receiver starts this much later
	fpRampUpMs   = 20   // the level is not judged before this
	fpBusyAmp    = 80   // a signal: over this level ...
	fpBusyFactor = 6    // ... and this times the noise floor
	fpIdleAmp    = 60   // no signal: under this level ...
	fpIdleFactor = 3    // ... or this times the noise floor
)

// The states of the FastPOS pump.
const (
	fpCStart  = iota // caller: CONNECT
	fpASilent        // answerer: before the answer tone
	fpATone
	fpAGap
	fpData // CONNECT reported: turns
)

// The turns of a side in the data.
const (
	fpListen = iota // the receiver on, the link watched
	fpSend          // our burst
	fpEcho          // after it, before the receiver starts again
)

// idleWatch watches the bits of the link as they go by: idle (marks or
// HDLC flags) or data.
type idleWatch struct {
	bits    uint32 // the last 32, the newest in bit 0
	flagEnd uint32 // bit k: a flag ended k bits ago
	seen    int    // bits in all, up to 8
	idleRun int    // bits since the last data
}

// push takes a bit. It returns true when the bit 7 back is data: a 0
// that is neither the last bit of a flag nor the first bit of a flag
// that ends now.
func (w *idleWatch) push(bit int) bool {
	w.bits = w.bits<<1 | uint32(bit&1)
	w.flagEnd <<= 1
	if w.bits&0xFF == 0x7E {
		w.flagEnd |= 1
	}
	w.seen = min(w.seen+1, 8)
	w.idleRun++
	if w.seen < 8 || w.bits>>7&1 != 0 || w.flagEnd>>7&1 != 0 || w.flagEnd&1 != 0 {
		return false
	}
	w.idleRun = 0
	return true
}

// v29fpPump is the V.29 FastPOS pump.
type v29fpPump struct {
	cfg    *pump.Config
	mod    Mod
	bps    int
	ansMs  int
	tone   dsp.Osc
	state  int
	count  int // samples in the state
	total  int // samples since the start
	status pump.Status

	turn     int
	turnAt   int // total when the turn began
	tx       Tx
	rx       Rx
	level    dsp.PowerMeter // the power of the line (10 ms) ...
	floor    float32        // ... its noise floor ...
	busy     bool           // ... and a signal on it
	quiet    int            // samples without a signal
	rxMute   bool           // the far end's burst is over
	rxOnes   int            // received ones in a row
	watch    idleWatch
	lead     [fpLeadBits]byte // the last bits taken, a ring
	leadPos  int
	leadN    int
	leadOut  int // of them still to send
	bitClock float32
	sent     int // bursts sent
	heard    int // bursts heard
	bit      [1]byte
}

// init registers V.29 FastPOS.
func init() { pump.Register(newV29fp, pump.V29FP) }

// newV29fp makes the pump at the highest rate of +MS (9600, 7200 or
// 4800 bit/s: V.29 has no rate signal, so the two ends must agree).
func newV29fp(cfg *pump.Config) (pump.Pump, error) {
	if cfg.Rate == 0 {
		cfg.Rate = 8000
	}
	p := &v29fpPump{cfg: cfg, mod: ModV29_9600, ansMs: fpAnsMs, state: fpASilent}
	switch {
	case cfg.MaxRate > 0 && cfg.MaxRate < 7200:
		p.mod = ModV29_4800
	case cfg.MaxRate > 0 && cfg.MaxRate < 9600:
		p.mod = ModV29_7200
	}
	p.bps = p.mod.Bps()
	if cfg.FastAnsTone > 0 {
		p.ansMs = 10 * cfg.FastAnsTone
	}
	p.tone.SetFreq(fpAnsHz, cfg.Rate)
	who := "answerer"
	if cfg.Caller {
		p.state, who = fpCStart, "caller"
	}
	p.logf("create %s, %d bit/s", who, p.bps)
	return p, nil
}

// Name returns the name of the modulation for the log.
func (p *v29fpPump) Name() string { return "V29FP" }

// Rates returns the rates of the connection.
func (p *v29fpPump) Rates() (tx, rx int) { return p.bps, p.bps }

// Hangup ends the call at once: there is no cleardown.
func (p *v29fpPump) Hangup() int { return 0 }

// logf writes a line of the log.
func (p *v29fpPump) logf(format string, args ...any) {
	if p.cfg.Log != nil {
		p.cfg.Log("V29FP: " + fmt.Sprintf(format, args...))
	}
}

// ms returns the samples in ms milliseconds.
func (p *v29fpPump) ms(ms int) int { return dsp.MsToSamples(ms, p.cfg.Rate) }

// setState goes to state s and counts from 0.
func (p *v29fpPump) setState(s int) { p.state, p.count = s, 0 }

// Process takes the received samples and writes the samples to send.
// It returns Connect in the block in which the call goes to data.
func (p *v29fpPump) Process(in, out []int16) pump.Status {
	p.status = pump.OK
	for i, s := range in {
		out[i] = dsp.Clip16(p.sample(float32(s)))
		p.count++
		p.total++
	}
	return p.status
}

// takeBit takes a bit from the link and keeps it with the last
// fpLeadBits. It returns true when it shows data (a burst starts).
func (p *v29fpPump) takeBit() bool {
	p.bit[0] = 1
	if p.cfg.Source != nil {
		p.cfg.Source.GetBits(p.bit[:])
	}
	b := p.bit[0] & 1
	p.lead[p.leadPos] = b
	p.leadPos = (p.leadPos + 1) % fpLeadBits
	p.leadN = min(p.leadN+1, fpLeadBits)
	return p.watch.push(int(b))
}

// txBit returns the next data bit of the burst: the bits kept from
// before it, then the bits of the link, BitEnd once fpEndIdle of them
// in a row were idle.
func (p *v29fpPump) txBit() int {
	if p.leadOut > 0 {
		k := (p.leadPos - p.leadOut + fpLeadBits) % fpLeadBits
		p.leadOut--
		return int(p.lead[k])
	}
	p.takeBit()
	if p.watch.idleRun >= fpEndIdle {
		return BitEnd
	}
	return int(p.lead[(p.leadPos+fpLeadBits-1)%fpLeadBits])
}

// rxBit takes a bit of the far end's burst: to the link, until its
// shutdown.
func (p *v29fpPump) rxBit(bit int) {
	if p.rxMute {
		return
	}
	p.rxOnes++
	if bit&1 == 0 {
		p.rxOnes = 0
	}
	if p.rxOnes >= fpRxEndOnes {
		p.rxMute = true
		return
	}
	if p.cfg.Sink != nil {
		p.bit[0] = byte(bit & 1)
		p.cfg.Sink.PutBits(p.bit[:])
	}
}

// rxRestart starts the receiver again for the next burst.
func (p *v29fpPump) rxRestart() {
	p.rx.Init(p.mod, false, p.cfg.Rate, p.rxBit, nil)
	p.rxMute, p.rxOnes, p.quiet = false, 0, 0
}

// connect goes to data and returns Connect.
func (p *v29fpPump) connect() pump.Status {
	p.setState(fpData)
	p.turn, p.turnAt = fpListen, p.total
	p.rxRestart()
	p.level.Init(0.01, p.cfg.Rate)
	p.floor = 1e12
	p.busy = false
	p.logf("connect %d", p.bps)
	return pump.Connect
}

// listen takes a sample while we listen: the receiver, and the bits of
// the link while the line is quiet (a burst of ours when they show
// data).
func (p *v29fpPump) listen(x float32) {
	pw := p.level.Run(x)
	p.rx.Sample(x)
	if p.count < p.ms(fpRampUpMs) {
		return
	}
	// A signal is well over the noise floor, which follows the quiet
	// line (down at once, up slowly: it doubles in about 0.7 s).
	if pw < p.floor {
		p.floor = pw
	} else {
		p.floor += p.floor / float32(p.cfg.Rate)
	}
	switch {
	case !p.busy && pw > dsp.TonePower(fpBusyAmp) && pw > fpBusyFactor*p.floor:
		p.busy = true
		p.logf("signal on at %d ms", p.total*1000/p.cfg.Rate)
	case p.busy && (pw < dsp.TonePower(fpIdleAmp) || pw < fpIdleFactor*p.floor):
		p.busy = false
		p.logf("signal off at %d ms", p.total*1000/p.cfg.Rate)
		if p.rx.Trained {
			p.heard++
		}
		p.rxRestart()
	}
	p.quiet++
	if p.busy {
		p.quiet = 0
	}
	if p.quiet < p.ms(fpQuietMs) {
		return
	}
	p.bitClock += float32(p.bps) / float32(p.cfg.Rate)
	for p.bitClock >= 1 {
		p.bitClock--
		if !p.takeBit() {
			continue
		}
		// Data: our burst, the bits before it first.
		p.leadOut = p.leadN
		p.watch.idleRun = 0
		p.tx.Init(p.mod, false, p.cfg.Rate, p.txBit)
		p.turn, p.turnAt = fpSend, p.total
		p.logf("burst %d at %d ms", p.sent+1, p.total*1000/p.cfg.Rate)
		break
	}
}

// sample takes one received sample and returns the sample to send: the
// tones of the answerer, then the turns.
func (p *v29fpPump) sample(x float32) float32 {
	ms := p.count * 1000 / p.cfg.Rate
	switch p.state {
	case fpCStart:
		p.status = p.connect()
	case fpASilent:
		if ms >= fpSilenceMs {
			p.setState(fpATone)
		}
	case fpATone:
		if ms >= p.ansMs {
			p.setState(fpAGap)
		}
		return dsp.TxAmplitude * p.tone.Next()
	case fpAGap:
		if ms >= fpGapMs {
			p.status = p.connect()
		}
	case fpData:
		return p.turnSample(x)
	}
	return 0
}

// turnSample runs the turns of the data on one sample.
func (p *v29fpPump) turnSample(x float32) float32 {
	switch p.turn {
	case fpListen:
		p.listen(x)
	case fpSend:
		y := p.tx.Sample()
		if p.tx.Done {
			p.sent++
			p.logf("burst %d sent, %d ms", p.sent, (p.total-p.turnAt)*1000/p.cfg.Rate)
			p.turn, p.turnAt = fpEcho, p.total
		}
		return y
	case fpEcho:
		if p.total-p.turnAt >= p.ms(fpEchoMs) {
			p.rxRestart()
			p.leadN, p.bitClock = 0, 0
			p.turn, p.turnAt = fpListen, p.total
		}
	}
	return 0
}
