// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The answerer's start (4.3/V.25, 8.2/V.8): 200 ms of silence, the
// 2100 Hz answer tone, and 75 ms of silence.
const (
	ansSilenceMs = 200
	ansToneMs    = 3300
	ansGapMs     = 75
)

// FskMod is a phase continuous FSK modulator.
type FskMod struct {
	osc         dsp.Osc
	mark, space float32
	amp         float32
	rate        int
}

// Init sets the tones and the amplitude.
//
//   - mark, space: the tones of a 1 and a 0 bit in Hz.
//   - amp: the peak amplitude.
//   - rate: the sample rate.
func (m *FskMod) Init(mark, space, amp float32, rate int) {
	*m = FskMod{mark: mark, space: space, amp: amp, rate: rate}
}

// Next returns the next sample of the tone for bit (1 mark, 0 space).
func (m *FskMod) Next(bit int) float32 {
	if bit != 0 {
		m.osc.SetFreq(m.mark, m.rate)
	} else {
		m.osc.SetFreq(m.space, m.rate)
	}
	return m.amp * m.osc.Next()
}

// FskDemod is an FSK demodulator: a band pass, a complex down conversion
// to the centre of the channel, a low pass, a phase difference
// discriminator and a bit clock that locks to the data transitions.
type FskDemod struct {
	rate          int
	sign          float32 // +1 if the mark is above the space
	halfShift     float32
	pre           dsp.Biquad
	lo            dsp.Osc
	lpRe, lpIm    [2]dsp.Biquad
	prev          dsp.Cplx
	pwr, fast     dsp.PowerMeter
	lowN, lowMax  int
	onN, onMin    int
	devAvg        float32
	devAlpha      float32
	onLvl, offLvl float32
	// Carrier tells that a carrier is present.
	Carrier bool
	// the bit clock
	bitPhase, bitInc, bitGain float32
	// LastDec is the decision of the last sample (1: mark).
	LastDec int
}

// Init sets up the demodulator.
//
//   - mark, space: the tones in Hz.
//   - baud: the bit rate.
//   - rate: the sample rate.
func (d *FskDemod) Init(mark, space, baud float32, rate int) {
	fc := (mark + space) / 2
	shift := float32(math.Abs(float64(mark - space)))
	bw := shift/2 + baud*0.6
	*d = FskDemod{rate: rate, sign: -1, halfShift: shift / 2}
	if mark > space {
		d.sign = 1
	}
	d.pre.Bandpass(fc, fc/(2*bw+1), rate)
	d.lo.SetFreq(-fc, rate)
	for i := range 2 {
		d.lpRe[i].Lowpass(bw, 0.707, rate)
		d.lpIm[i].Lowpass(bw, 0.707, rate)
	}
	// The level meter: 8 bits, 20 ms at least and 50 ms at most.
	tc := min(max(8/baud, 0.02), 0.05)
	d.pwr.Init(tc, rate)
	// The end of the carrier on a meter of one bit (4 ms at most), held
	// for 5.4 bits (20 ms at most).
	hold := min(5.4/baud, 0.02)
	d.fast.Init(min(1/baud, 0.004), rate)
	d.lowMax = int(hold * float32(rate))
	// At 600 baud and more: ON after 12 ms of the fast meter over the
	// ON level.
	if baud >= 600 {
		d.onMin = int(0.012 * float32(rate))
	}
	d.devAlpha = 1 / (0.02 * float32(rate))
	// The base band power of a tone of amplitude A is A^2/4.
	d.onLvl = 145.0 * 145.0 / 4
	d.offLvl = 100.0 * 100.0 / 4
	d.bitInc = baud / float32(rate)
	d.bitGain = 0.25
	d.devAvg = d.halfShift * 4
}

// Run takes one sample. It updates Carrier and LastDec, and returns the
// bit decided at the centre of a bit, or -1.
func (d *FskDemod) Run(x float32) int {
	x = d.pre.Run(x)
	z := d.lo.NextCplx().Scale(x)
	for i := range 2 {
		z.Re = d.lpRe[i].Run(z.Re)
		z.Im = d.lpIm[i].Run(z.Im)
	}
	// The instantaneous frequency against the channel centre.
	c := z.MulConj(d.prev)
	d.prev = z
	dev := dsp.Atan2f(c.Im, c.Re) * float32(d.rate) / (2 * math.Pi)

	// Carrier: the level and a deviation near +-shift/2, so that a
	// 2100 Hz answer tone is not taken for a V.21 carrier.
	mag := float32(math.Sqrt(float64(z.Pow())))
	p := d.pwr.Run(mag)
	f := d.fast.Run(mag)
	if f < d.offLvl {
		d.lowN++
	} else {
		d.lowN = 0
	}
	if f > d.onLvl {
		d.onN++
	} else {
		d.onN = 0
	}
	absDev := float32(math.Abs(float64(dev)))
	d.devAvg += d.devAlpha * (float32(math.Abs(float64(absDev-d.halfShift))) - d.devAvg)
	if !d.Carrier {
		on := p > d.onLvl
		if d.onMin > 0 {
			on = d.onN >= d.onMin
		}
		if on && d.devAvg < d.halfShift*0.75+40 {
			d.Carrier = true
		}
	} else if d.lowN >= d.lowMax || d.devAvg > d.halfShift*1.5+80 {
		d.Carrier = false
	}

	dec := 0
	if dev*d.sign > 0 {
		dec = 1
	}
	// The bit clock: the transitions come at phase 0.
	if dec != d.LastDec {
		if d.bitPhase < 0.5 {
			d.bitPhase -= d.bitGain * d.bitPhase
		} else {
			d.bitPhase += d.bitGain * (1 - d.bitPhase)
		}
		d.LastDec = dec
	}
	bit := -1
	old := d.bitPhase
	d.bitPhase += d.bitInc
	if old < 0.5 && d.bitPhase >= 0.5 {
		bit = dec
	}
	if d.bitPhase >= 1 {
		d.bitPhase--
	}
	return bit
}

// FskBitTx is an FSK transmitter with its own bit clock.
type FskBitTx struct {
	mod        FskMod
	phase, inc float32
	bit        int
	// Ended tells that next gave a negative bit: the source has no
	// more.
	Ended bool
}

// Init sets up the transmitter. It sends a mark until the first bit.
func (t *FskBitTx) Init(mark, space, amp, baud float32, rate int) {
	t.mod.Init(mark, space, amp, rate)
	t.phase = 0
	t.inc = baud / float32(rate)
	t.bit = 1
	t.Ended = false
}

// SetPhase sets the bit clock: 1 sends the first bit with the next
// sample.
func (t *FskBitTx) SetPhase(phase float32) { t.phase = phase }

// Edge tells that the next sample begins a bit.
func (t *FskBitTx) Edge() bool { return t.phase+t.inc >= 1 }

// Sample returns the next sample. At each bit boundary it calls next for
// the bit to send. A negative bit sets Ended, and the sample is 0.
func (t *FskBitTx) Sample(next func() int) float32 {
	t.phase += t.inc
	if t.phase >= 1 {
		t.phase--
		b := next()
		if b < 0 {
			t.Ended = true
			return 0
		}
		t.bit = b & 1
	}
	return t.mod.Next(t.bit)
}

// Bell103Detect finds a Bell 103 caller: its mark and space (1270 and
// 1070 Hz) hold most of the power, in blocks of 20 ms.
type Bell103Detect struct {
	g1270, g1070 dsp.Goertzel
	energy       float32
	blocks       int
}

// Init sets up the detector.
func (b *Bell103Detect) Init(rate int) {
	*b = Bell103Detect{}
	b.g1270.Init(1270, rate/50, rate)
	b.g1070.Init(1070, rate/50, rate)
}

// Run takes one sample.
func (b *Bell103Detect) Run(x float32) {
	b.energy += x * x
	b.g1070.Run(x)
	if b.g1270.Run(x) {
		mean := b.energy / float32(b.g1270.Len)
		if b.g1270.Power+b.g1070.Power > 0.6*mean && mean > dsp.TonePower(150) {
			b.blocks++
		} else {
			b.blocks = 0
		}
		b.energy = 0
	}
}

// Found tells that 100 ms of a Bell 103 caller were heard.
func (b *Bell103Detect) Found() bool { return b.blocks >= 5 }

// The states of the FSK pump.
const (
	fskAnsSilence = iota
	fskAnsTone
	fskAnsGap
	fskWaitCarrier
	fskTrain
	fskData
)

// fskParams are the channels of one FSK modulation, for one side.
type fskParams struct {
	name                    string
	txMark, txSpace, txBaud float32
	rxMark, rxSpace, rxBaud float32
}

// The channels: index 0 the caller, 1 the answerer.
var (
	v21Params  = [2]fskParams{{"V21", 980, 1180, 300, 1650, 1850, 300}, {"V21", 1650, 1850, 300, 980, 1180, 300}}
	b103Params = [2]fskParams{{"Bell103", 1270, 1070, 300, 2225, 2025, 300}, {"Bell103", 2225, 2025, 300, 1270, 1070, 300}}
	// V.23: the answerer sends the 1200 bit/s forward channel.
	v23Params = [2]fskParams{{"V23", 390, 450, 75, 1300, 2100, 1200}, {"V23", 1300, 2100, 1200, 390, 450, 75}}
	// Bell 202 on 4 wires: each end sends 1200 bit/s on its own pair.
	b202Params = [2]fskParams{{"Bell202", 1200, 2200, 1200, 1200, 2200, 1200}, {"Bell202", 1200, 2200, 1200, 1200, 2200, 1200}}
)

// fskPump is the pump of V.21, V.23, Bell 103 and Bell 202.
type fskPump struct {
	Base
	id        ID
	par       *fskParams
	markCount int // samples of steady mark in a row
	ans       dsp.Osc
	tx        FskBitTx
	rx        FskDemod
	automode  bool // answering after V.22bis: V.23 and Bell 103 next
	afterV8   bool // calling after V.8
	faxTold   bool // Fax returned
	bell      Bell103Detect
	// The caller checks that the mark is at its frequency: another
	// answerer's mark also demodulates as a mark.
	gMark, gLo, gHi dsp.Goertzel
	markTrue        bool
}

// init registers the FSK modulations.
func init() { Register(newFsk, V21, V23, Bell103, Bell202) }

// newFsk makes an FSK pump for cfg.ID.
func newFsk(cfg *Config) (Pump, error) {
	var tab *[2]fskParams
	switch cfg.ID {
	case V21:
		tab = &v21Params
	case V23:
		tab = &v23Params
	case Bell103:
		tab = &b103Params
	case Bell202:
		tab = &b202Params
	default:
		return nil, ErrUnknownID
	}
	p := &fskPump{id: cfg.ID, par: &tab[1]}
	if cfg.Caller {
		p.par = &tab[0]
	}
	p.setup(cfg, p.par.name)
	r := cfg.Rate
	p.tx.Init(p.par.txMark, p.par.txSpace, dsp.TxAmplitude, p.par.txBaud, r)
	p.rx.Init(p.par.rxMark, p.par.rxSpace, p.par.rxBaud, r)
	p.ans.SetFreq(2100, r)
	p.gMark.Init(p.par.rxMark, r/100, r)
	p.gLo.Init(p.par.rxMark-350, r/100, r)
	p.gHi.Init(p.par.rxMark+350, r/100, r)

	rt := p.rt
	switch {
	case cfg.ID == Bell202:
		// The ends of a leased line are alike: the mark at once.
		p.state = fskTrain
	case cfg.Caller:
		p.state = fskWaitCarrier
		if rt.AfterV8 {
			rt.AfterV8 = false
			p.afterV8 = true
			p.state = fskTrain
		} else if rt.AnsSent && cfg.ID == Bell103 {
			// Bell 212A fell back: the 2225 Hz mark was heard.
			rt.AnsSent = false
			p.state = fskTrain
		}
	default:
		p.state = fskAnsSilence
		if rt.AfterV8 {
			rt.AfterV8, rt.AnsSent = false, false
			p.state = fskTrain
		} else if rt.AnsSent {
			// The automode fallback: the answer tone was sent.
			rt.AnsSent = false
			p.state = fskAnsGap
			p.automode = true
			p.bell.Init(r)
		}
	}
	p.logf("create %s", side(cfg.Caller))
	return p, nil
}

// side returns "caller" or "answerer" for the log.
func side(caller bool) string {
	if caller {
		return "caller"
	}
	return "answerer"
}

// Process runs a block of samples.
func (p *fskPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *fskPump) inData() bool { return p.state == fskData }

// itu tells that the modulation is V.21 or V.23 (with the times of
// 8.2.2/V.21 and 8.3.2/V.23).
func (p *fskPump) itu() bool { return p.id == V21 || p.id == V23 }

// trainMs is the least time in fskTrain: 350 ms for an ITU caller, so
// that it links up after the answerer; else 200 ms.
func (p *fskPump) trainMs() int {
	if p.caller && p.itu() && !p.afterV8 {
		return 350
	}
	return 200
}

// markMs is the time of the far mark that fskTrain waits for: 400 ms
// after V.8, 300 ms for a V.21 answerer, else 150 ms.
func (p *fskPump) markMs() int {
	switch {
	case p.afterV8:
		return 400
	case !p.caller && p.id == V21:
		return 300
	}
	return 150
}

// txSample returns the next sample to send: data bits when data is
// set, else marks.
func (p *fskPump) txSample(data bool) float32 {
	return p.tx.Sample(func() int {
		if !data {
			return 1
		}
		p.getBits(p.scratch[:1])
		return int(p.scratch[0])
	})
}

// sample takes one received sample and returns the sample to send. It
// runs the receiver and the detectors, then the handshake and data.
func (p *fskPump) sample(x float32) (float32, Status) {
	var y float32
	ret := OK
	bit := p.rx.Run(x)
	p.carrierTick(p.rx.Carrier)

	if p.automode && !p.caller {
		p.bell.Run(x)
	}
	p.gLo.Run(x)
	p.gHi.Run(x)
	if p.gMark.Run(x) {
		p.markTrue = p.gMark.Power > 4*p.gLo.Power && p.gMark.Power > 4*p.gHi.Power
	}
	if p.rx.Carrier && p.rx.LastDec != 0 && (!p.caller || p.state != fskWaitCarrier || p.markTrue) {
		p.markCount++
	} else {
		p.markCount = 0
	}

	switch p.state {
	case fskAnsSilence:
		if p.count >= p.ms(ansSilenceMs) {
			// Bell 103 uses its 2225 Hz mark as the answer tone.
			if p.id == Bell103 {
				p.setState(fskTrain)
			} else {
				p.setState(fskAnsTone)
			}
		}
	case fskAnsTone:
		y = dsp.TxAmplitude * p.ans.Next()
		if p.count >= p.ms(ansToneMs) {
			p.setState(fskAnsGap)
		}
	case fskAnsGap:
		if p.count >= p.ms(ansGapMs) {
			p.setState(fskTrain)
		}
	case fskWaitCarrier:
		// The caller is silent until it hears a steady mark.
		if p.markCount >= p.ms(150) {
			p.setState(fskTrain)
		}
	case fskTrain:
		y = p.txSample(false)
		run := p.markCount
		if (p.caller && !p.afterV8) || (p.automode && p.id == Bell103) {
			run = p.carrierRun
		}
		switch {
		case p.count >= p.ms(p.trainMs()) && run >= p.ms(p.markMs()):
			p.setState(fskData)
			ret = p.connectAt(int(p.par.txBaud), int(p.par.rxBaud))
		case !p.caller && p.automode && p.id != Bell103 &&
			(p.bell.Found() || (p.count >= p.ms(3000) && !p.rx.Carrier)):
			// A Bell 103 caller, or no caller: after V.21 a V.23
			// caller can wait, after V.23 a Bell 103 caller.
			next := V23
			if p.bell.Found() || p.id == V23 {
				next = Bell103
			}
			p.logf("falling back to %v", next)
			return 0, p.handOver(next, true)
		case !p.caller && p.automode && p.rt.Adaptive && !p.faxTold &&
			p.id == Bell103 && !p.bell.Found() && p.count >= p.ms(3000) &&
			!p.rx.Carrier && p.carrierRun <= 0:
			// No caller answered any stage: a fax machine.
			p.faxTold = true
			ret = Fax
		}
	case fskData:
		// The answerer keeps its mark for a second, so that the
		// caller does not miss the first characters.
		y = p.txSample(p.caller || p.count >= p.ms(1000))
		if bit >= 0 && p.rx.Carrier {
			p.scratch[0] = byte(bit)
			p.putBits(p.scratch[:1])
		}
	}
	return y, ret
}

// Uart is an asynchronous character receiver on the decisions of a
// demodulator (the text telephones, fixed-line SMS).
type Uart struct {
	bitLen float32 // samples a bit
	nbits  int     // data bits a character (parity among them)
	busy   bool    // in a character
	n      int     // the bit due next, -1 the start bit
	prev   int     // the last decision
	pos    float32 // samples into the character
	bits   int
}

// Init sets up the receiver, idle.
//
//   - baud: the bit rate.
//   - nbits: the data bits of a character.
//   - rate: the sample rate.
func (u *Uart) Init(baud float32, nbits, rate int) {
	*u = Uart{bitLen: float32(rate) / baud, nbits: nbits, prev: 1}
}

// Run takes the decision dec (1: mark) of one sample, while on (a
// carrier, the receiver listening). It returns the bits of a character
// when its stop bit is good, else -1.
func (u *Uart) Run(dec int, on bool) int {
	if !on {
		u.busy, u.prev = false, 1
		return -1
	}
	if !u.busy {
		if u.prev != 0 && dec == 0 {
			u.busy, u.pos, u.n, u.bits = true, 0, -1, 0
		}
		u.prev = dec
		return -1
	}
	u.prev = dec
	u.pos++
	// Each bit at its middle.
	if u.pos < (float32(u.n)+1.5)*u.bitLen {
		return -1
	}
	if u.n < 0 {
		if dec != 0 {
			u.busy = false // a glitch, not a start bit
		} else {
			u.n = 0
		}
		return -1
	}
	if u.n < u.nbits {
		u.bits |= (dec & 1) << u.n
		u.n++
		return -1
	}
	u.busy = false
	if dec != 0 {
		return u.bits
	}
	return -1
}
