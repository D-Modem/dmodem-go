// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"
	"math/cmplx"
	"os"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pep"
)

// The PEP pump (+MS=PEP): one end of package pep's modem, at 8000 Hz
// (9600 Hz resampled to it each way). The link's bits are its octets,
// the first bit the least significant. It connects at the rate each way
// when both sides send all they can.

// The pump's limits.
const (
	// pepFlagsKept is how many of the same flag octet in a row are kept
	// before the rest is idle.
	pepFlagsKept = 16
	// pepTxqTurns is how many turns of the link's octets wait at most.
	pepTxqTurns = 2
)

// pepPump is the PEP pump.
type pepPump struct {
	Base
	mdm      *pep.Modem
	up       bool // the connection reported
	resample bool // 9600 Hz
	down, us dsp.Resampler
	tx       []float32 // at the pump's rate, to send
	logged   string    // the modem's log not yet a whole line

	// The link's octets for PEP, and the state of the idle filter: the
	// ones the last octets end with, the last octet and how many of it
	// in a row.
	txq      []byte
	credit   float64 // pace's bits due
	rxq      []byte  // received, for the link
	rxCredit float64 // deliver's bits due
	ones     int
	last     byte
	same     int

	// Automode: a caller that is not PEP's is handed on. The caller
	// watches the line in 10 ms blocks before PEP's tones: the power in
	// 2100 Hz (an answer tone) and in PEP's two tones.
	automode             bool
	g2100, g1437, g1687  dsp.Goertzel
	blkN                 int
	blkE                 float64
	ans                  int  // blocks of the answer tone
	ansOver              bool // it ended
	after, other, ansGap int
	env                  []float32 // the answer tone's amplitude
	ansTone, ansSilence  int       // the T2000's answer tone still to send (DSP_PEP_ANS)
	ansPh                float64
	bits                 [8]byte
}

// init registers the pump.
func init() { Register(newPEP, PEP) }

// testEnv returns the test setting var for this side: its value when it
// has no side letter, or ends in the side's ("c" or "a"); "" if not.
//
//   - name: the environment variable.
//   - caller: the calling side.
func testEnv(name string, caller bool) string {
	e := os.Getenv(name)
	if e == "" {
		return ""
	}
	i := strings.IndexAny(e, "ac")
	if i < 0 || (e[i] == 'c') == caller {
		return e
	}
	return ""
}

// envInt returns the leading number of a test setting, def if none.
func envInt(e string, def int) int {
	n := 0
	for n < len(e) && e[n] >= '0' && e[n] <= '9' {
		n++
	}
	v, err := strconv.Atoi(e[:n])
	if err != nil {
		return def
	}
	return v
}

// newPEP makes the PEP pump. It runs at 8000 or 9600 Hz.
//
//   - cfg: the pump's configuration.
func newPEP(cfg *Config) (Pump, error) {
	if cfg.Rate != 8000 && cfg.Rate != 9600 {
		return nil, ErrUnknownID
	}
	p := &pepPump{}
	p.setup(cfg, "PEP")
	p.resample = cfg.Rate == 9600
	if p.resample {
		if err := p.down.Init(5, 6); err != nil {
			return nil, err
		}
		if err := p.us.Init(6, 5); err != nil {
			return nil, err
		}
	}
	c := pep.DefaultConfig(cfg.Caller)
	c.Timeout = p.carrierLoss/cfg.Rate + 4
	if e := testEnv("DSP_PEP_MAXBITS", cfg.Caller); e != "" {
		c.MaxBits = envInt(e, c.MaxBits)
	}
	if e := testEnv("DSP_PEP_TURN", cfg.Caller); e != "" {
		c.TurnMax = envInt(e, c.TurnMax)
	}
	p.mdm = pep.New(c, p.source, p.sink)
	p.automode = cfg.Runtime.V32Automode
	if !cfg.Caller && testEnv("DSP_PEP_ANS", false) != "" {
		p.ansTone = cfg.Rate * 31 / 10
		p.ansSilence = cfg.Rate * 7 / 100
	}
	blk := cfg.Rate / 100
	p.g2100.Init(2100, blk, cfg.Rate)
	p.g1437.Init(1437.5, blk, cfg.Rate)
	p.g1687.Init(1687.5, blk, cfg.Rate)
	p.logLines()
	return p, nil
}

// pull returns the link's next octet (the first bit the least
// significant), and whether it was kept (not idle).
func (p *pepPump) pull() (byte, bool) {
	b := p.bits[:]
	for i := range b {
		b[i] = 1
	}
	p.getBits(b)
	var x byte
	for k, v := range b {
		x |= (v & 1) << k
	}
	return x, !p.idle(x)
}

// pace takes the link's bits at its rate, one sample's worth, into txq
// while it holds less than a few turns of them; the idle is left out.
func (p *pepPump) pace() {
	if !p.up {
		return
	}
	p.credit += float64(p.mdm.DuplexRate(false)) / float64(p.rate)
	cap := pepTxqTurns * p.mdm.TurnOctets()
	for p.credit >= 8 {
		p.credit -= 8
		if len(p.txq) >= cap {
			continue
		}
		if v, ok := p.pull(); ok {
			p.txq = append(p.txq, v)
		}
	}
}

// source gives PEP up to len(buf) of the link's octets: what pace took,
// then more at once while the link has them (until its idle).
func (p *pepPump) source(buf []byte) int {
	got := copy(buf, p.txq)
	p.txq = p.txq[got:]
	for got < len(buf) {
		v, ok := p.pull()
		if !ok {
			break
		}
		buf[got] = v
		got++
	}
	return got
}

// isFlag tells whether x is the HDLC flag at any of its 8 phases.
func isFlag(x byte) bool {
	for r := range 8 {
		if 0x7e<<r|0x7e>>(8-r) == x {
			return true
		}
	}
	return false
}

// idle tells whether the link's octet v is idle that can go: ones after
// at least 9 kept (no character or frame has so many), or the flag (at
// any phase) after pepFlagsKept of it kept. If not, v is kept.
func (p *pepPump) idle(v byte) bool {
	if (v == 0xff && p.ones >= 9) || (p.same >= pepFlagsKept && v == p.last && isFlag(v)) {
		return true
	}
	if v == 0xff {
		p.ones += 8
	} else {
		// The ones it ends with, sent last (its top bits).
		t := 0
		for t < 8 && v>>(7-t)&1 != 0 {
			t++
		}
		p.ones = t
	}
	if v == p.last {
		p.same = min(p.same+1, pepFlagsKept)
	} else {
		p.same = 1
	}
	p.last = v
	return false
}

// sink keeps octets received, for the link.
func (p *pepPump) sink(d []byte) { p.rxq = append(p.rxq, d...) }

// deliver gives received octets to the link at the far side's line
// rate, one sample's worth (as a modem's line gives them: the link's
// bit timers see them come).
func (p *pepPump) deliver() {
	if len(p.rxq) == 0 {
		p.rxCredit = 0
		return
	}
	p.rxCredit += float64(p.mdm.RxRate()) / float64(p.rate)
	for p.rxCredit >= 8 && len(p.rxq) > 0 {
		p.rxCredit -= 8
		for k := range p.bits {
			p.bits[k] = p.rxq[0] >> k & 1
		}
		p.rxq = p.rxq[1:]
		p.putBits(p.bits[:])
	}
}

// logLines gives the modem's whole log lines to the pump's log.
func (p *pepPump) logLines() {
	p.logged += p.mdm.TakeLog()
	for {
		i := strings.IndexByte(p.logged, '\n')
		if i < 0 {
			return
		}
		p.logf("%s", p.logged[:i])
		p.logged = p.logged[i+1:]
	}
}

// run8k runs one 8000 Hz sample through the modem, and queues what it
// sends (at the pump's rate).
func (p *pepPump) run8k(x float32) {
	in := [1]int16{dsp.Clip16(x)}
	var o [1]int16
	p.mdm.Process(in[:], o[:])
	if !p.resample {
		p.tx = append(p.tx, float32(o[0]))
		return
	}
	var y [2]float32
	n := p.us.Run(float32(o[0]), &y)
	p.tx = append(p.tx, y[:n]...)
}

// notPEP hands the call to another pump (automode).
//
//   - why: the reason, for the log.
//   - id: the next pump.
func (p *pepPump) notPEP(why string, id ID) Status {
	p.logf("%s: not PEP, pump %v", why, id)
	if id == V32bis {
		p.rt.V32Automode = true
	}
	return p.handOver(id, false)
}

// watch is the automode caller's look at one sample of the line until
// PEP's tones are heard. An answer tone with V.8's 15 Hz modulation
// (ANSam) is a V.8 answerer's; a plain one may be a Telebit's before
// its PEP, so after it ends 150 ms of a signal that is neither, or 1.5
// s of nothing, is an older modem's: V.32bis's automode chain. It
// returns ChangeDP then, else OK.
func (p *pepPump) watch(x float32) Status {
	p.blkE += float64(x) * float64(x)
	done := p.g2100.Run(x)
	p.g1437.Run(x)
	p.g1687.Run(x)
	if !done {
		return OK
	}
	e := float32(p.blkE / float64(p.rate/100))
	p.blkE = 0
	p.blkN++
	const minE = dsp.DBm0Power * 5e-5 // -43 dBm0
	on := e > minE
	ans := on && p.g2100.Power > 0.5*e
	tones := on && p.g1437.Power+p.g1687.Power > 0.5*e
	// ANSam's phase reversals, every 450 ms, take a block or two out
	// of it: its amplitude the last one's there.
	if ans || p.ans == 0 {
		p.ansGap = 0
	} else {
		p.ansGap++
	}
	if !p.ansOver && (ans || (p.ans > 0 && p.ansGap < 5)) {
		p.ans++
		if ans || len(p.env) == 0 {
			p.env = append(p.env, float32(math.Sqrt(float64(p.g2100.Power))))
		} else {
			p.env = append(p.env, p.env[len(p.env)-1])
		}
		// 400 ms of it (6 periods of 15 Hz): its modulation at 15 Hz
		// against its mean.
		if len(p.env) == 40 {
			m := 0.0
			for _, v := range p.env {
				m += float64(v)
			}
			m /= float64(len(p.env))
			var c complex128
			for i, v := range p.env {
				c += complex(float64(v)-m, 0) * cmplx.Rect(1, -2*math.Pi*15*0.01*float64(i))
			}
			depth := 2 * cmplx.Abs(c) / (float64(len(p.env)) * max(m, 1e-9))
			p.logf("answer tone, its AM depth %.2f", depth)
			if depth > 0.1 {
				return p.notPEP("ANSam", V8)
			}
		}
		p.other = 0
		return OK
	}
	if p.ans > 0 && !p.ansOver {
		p.ansOver = true
	}
	if p.ansOver {
		p.after++
	}
	if on && !tones && !ans {
		p.other++
	} else {
		p.other = 0
	}
	if p.other >= 15 {
		return p.notPEP("a signal of another modulation", V32bis)
	}
	if p.after >= 150 || (p.ans == 0 && p.blkN >= 300) {
		return p.notPEP("no PEP tones", V32bis)
	}
	return OK
}

// Process runs a block of samples each way through the modem: Connect
// once both ways are on their own loadings; Error when it fails, or
// with no connection within S7.
func (p *pepPump) Process(in, out []int16) Status {
	ret := OK
	watching := p.automode && p.caller && !p.mdm.FarHeard()
	if watching && p.rt.AnswerTone == AnsTone2225 {
		clear(out)
		return p.notPEP("Bell answer tone", Bell212A)
	}
	for i, x := range in {
		// The T2000's 3.1 s of 2100 Hz at -12 dBm0, 70 ms of silence,
		// then PEP.
		if p.ansTone > 0 || p.ansSilence > 0 {
			var y float64
			if p.ansTone > 0 {
				p.ansTone--
				y = math.Sqrt(2*dsp.DBm0Power*0.063) * math.Sin(p.ansPh)
				p.ansPh += 2 * math.Pi * 2100 / float64(p.rate)
			} else {
				p.ansSilence--
			}
			out[i] = dsp.Clip16(float32(y))
			continue
		}
		if watching && !p.mdm.FarHeard() {
			if r := p.watch(float32(x)); r != OK {
				clear(out[i:])
				return r
			}
		}
		if p.resample {
			var y [2]float32
			n := p.down.Run(float32(x), &y)
			for k := range n {
				p.run8k(y[k])
			}
		} else {
			p.run8k(float32(x))
		}
		p.pace()
		p.deliver()
		var y float32
		if len(p.tx) > 0 {
			y = p.tx[0]
			p.tx = p.tx[1:]
		}
		out[i] = dsp.Clip16(y)
	}
	p.total += len(in)
	p.logLines()
	if p.mdm.State() == pep.Failed {
		p.logf("%s", p.mdm.Why())
		return Error
	}
	if !p.up && p.mdm.Connected() {
		p.up = true
		p.snr = p.mdm.SNRDB()
		ret = p.connectAt(p.mdm.DuplexRate(false), p.mdm.DuplexRate(true))
	} else if p.up {
		p.snr = p.mdm.SNRDB()
	}
	// The automode answerer: no PEP caller 2 s after our tones and
	// comb: V.8's answer, then its automode chain.
	if p.automode && !p.caller && !p.mdm.FarHeard() && p.mdm.State() == pep.StartUp &&
		p.mdm.Now() > p.mdm.FirstEnd()+2*pep.FS {
		return p.notPEP("no PEP caller", V8)
	}
	if !p.up && p.total >= p.timeout {
		p.logf("no connection in time")
		return Error
	}
	return ret
}

// Modem returns the PEP modem, for the statistics and the tests.
func (p *pepPump) Modem() *pep.Modem { return p.mdm }

// Stats returns the statistics of PEP (stats_pep() of the C++ modem):
// the statistics of Base, the counts of the packets and the micro
// turns, and once connected the line rates, the loading and the noise
// of each carrier, the round trip delay and the far side's clock.
func (p *pepPump) Stats() Stats {
	s := p.Base.Stats()
	m := p.mdm
	s.Have |= HavePEP
	s.PEP.Good, s.PEP.Bad = m.PacketsGood(), m.PacketsBad()
	s.PEP.MicroTx, s.PEP.MicroRx = m.MicroTx(), m.MicroRx()
	if !p.up {
		return s
	}
	s.PEP.TxRate, s.PEP.RxRate = m.TxRate(), m.RxRate()
	tl, rl := m.TxLoading(), m.RxLoading()
	bits := func(l *pep.Loading, k int) uint8 {
		if k >= len(l.Bits) || l.Bits[k] == pep.Pilot {
			return 0
		}
		return l.Bits[k]
	}
	for k := 1; k <= pep.Carriers && k < len(s.PEP.TxBits); k++ {
		s.PEP.TxBits[k], s.PEP.RxBits[k] = bits(tl, k), bits(rl, k)
		s.PEP.Noise[k] = m.NoiseDBm0(k)
	}
	// its samples 1 / r long in ours: r - 1 shorter
	s.TimingOffset = float32(m.ClockPPM())
	s.Have |= HaveTimingOffset
	if rtd := m.RTD(); rtd > 0 {
		s.RTD = int(rtd * 1000 / pep.FS)
		s.Have |= HaveRTD
	}
	return s
}
