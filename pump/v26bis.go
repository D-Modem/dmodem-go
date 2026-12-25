// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The V.26 bis pump: 2400 or 1200 bit/s one way on the switched network,
// with the 75 baud backward channel the other way.
//
// The forward channel is 1200 baud differential PSK on an 1800 Hz
// carrier (2.1): at 2400 bit/s a dibit a symbol, alternative B of V.26
// (phase changes of 45, 135, 225 and 315 degrees for 00, 01, 11 and 10,
// Table 1); at 1200 bit/s a bit a symbol, 90 degrees for 0 and 270 for 1
// (2.5.1). The data is not scrambled. The backward channel is FSK at 75
// baud, 390 Hz for a mark and 450 Hz for a space (4.1), the mark when
// there is nothing to send.
//
// The pump runs V.26 bis one way, as V.23: the answerer sends the
// forward channel and the caller the backward channel, both for the
// whole call, so that there is no turnaround.
//
// Start-up (the answerer: silence, the answer tone, 75 ms of silence):
//
//	answerer: the synchronizing signal (2.4.2: the continuous dibit 11,
//	          225 degrees a symbol; at 1200 bit/s, where V.26 bis gives
//	          none, continuous ones, 270 degrees a symbol) for 1 s, and
//	          on until the caller's mark has come for 150 ms; then
//	          CONNECT and the data
//	caller:   on 32 symbols of the synchronizing signal in a row, the
//	          rate that it shows (V.26 bis has no rate signal: the
//	          answerer's +MS picks it); the backward channel's mark,
//	          CONNECT once it has gone out for 340 ms, and the link's
//	          data 1.5 s later (the mark until then)
//
// The forward channel's receiver uses no training: its equalizer and
// carrier loop adapt to its decisions on the eight points from the
// synchronizing signal on.

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

const (
	v26bBaud    = 1200
	v26bCarrier = 1800
	v26bAlpha   = 1.0
	v26bSpan    = 4
	v26bEqLen   = 16
	v26bPower   = 2.0 // the points' radius sqrt(2)

	// the backward channel (4.1)
	v26bBcMark  = 390
	v26bBcSpace = 450
	v26bBcBaud  = 75

	// The answerer's synchronizing signal at least (ms); the caller's
	// mark that it waits for (ms); the caller's mark after its CONNECT
	// (ms: the answerer takes the data after it); the symbols of the
	// synchronizing signal in a row that find it; the caller's mark
	// before its CONNECT (ms: circuit 109 ON about 370 ms after the
	// signal starts, 300 to 700 ms in Table 3).
	v26bSyncMs     = 1000
	v26bMarkMs     = 150
	v26bHoldMs     = 1500
	v26bSyncRun    = 32
	v26bCallMarkMs = 340

	// Circuit 109 in data: ON 8 ms after a dropout (Table 3: 5 to 15
	// ms), on the forward channel's band.
	v26bBackMs = 8
)

// v26bPoints are the 8 points at 45 degree steps, radius sqrt(2): the
// phase changes are odd steps at 2400 bit/s, even ones at 1200.
var v26bPoints = [8]dsp.Cplx{
	{Re: 1.41421}, {Re: 1, Im: 1}, {Im: 1.41421}, {Re: -1, Im: 1},
	{Re: -1.41421}, {Re: -1, Im: -1}, {Im: -1.41421}, {Re: 1, Im: -1},
}

// The states.
const (
	// answerer
	v26bSilence = iota
	v26bAns
	v26bGap
	v26bSync // the synchronizing signal
	// caller
	v26bWaitSync // the answerer's synchronizing signal
	v26bMark     // our mark before CONNECT
	// both
	v26bData
)

// v26bisPump is the V.26 bis pump.
type v26bisPump struct {
	Base
	qamRxCore
	bps int // the forward channel's rate

	// the forward channel's transmitter (the answerer's)
	tx   dsp.QamTx
	txK  int // the last point (v26bPoints index)
	tone dsp.Osc

	// its receiver (the caller's)
	rxOn      bool     // the far end's carrier
	rxK       int      // the last point decided
	rxLast    dsp.Cplx // and the symbol
	run225    int      // symbols of either synchronizing signal ...
	run270    int      // ... in a row
	rxMSE     float32
	dataPower float32
	dataSym   int            // rx.Symbols at CONNECT
	c109BP    dsp.Biquad     // the forward channel's band
	c109      dsp.Circuit109 // the carrier in data

	// the backward channel: the caller's transmitter, the answerer's
	// receiver
	bcTx     FskBitTx
	bcRx     FskDemod
	markRun  int  // samples of the caller's mark in a row
	markSeen bool // 150 ms of it
}

// v26bSrc gives the symbols of a v26bisPump to its QamTx.
type v26bSrc v26bisPump

// NextSymbol returns the next symbol to send.
func (s *v26bSrc) NextSymbol() dsp.Cplx { return (*v26bisPump)(s).txSymbol() }

// init registers V.26 bis.
func init() { Register(newV26bis, V26bis) }

// newV26bis makes the V.26 bis pump. The answerer sends the forward
// channel at +MS's highest rate (1200 when that is below 2400), the
// caller the backward channel.
func newV26bis(cfg *Config) (Pump, error) {
	p := &v26bisPump{bps: 2400}
	p.setup(cfg, "V26bis")
	r := p.rate
	if cfg.MaxRate > 0 && cfg.MaxRate < 2400 {
		p.bps = 1200
	}
	if p.caller {
		// (the answerer measures nothing, as the C++ modem)
		p.statLine(v26bBcBaud, 0, v26bBaud, v26bCarrier)
		p.carrier.Init(v26OnAmp, v26OffAmp)
		p.c109BP.Bandpass(v26bCarrier, 0.75, r)
		p.rx.Init(r, v26bCarrier, v26bBaud, v26bAlpha, v26bSpan, v26bEqLen, v26bPower)
		p.bcTx.Init(v26bBcMark, v26bBcSpace, dsp.TxAmplitude, v26bBcBaud, r)
		p.state = v26bWaitSync
	} else {
		p.tx.Init(r, v26bCarrier, v26bBaud, v26bAlpha, v26bSpan, float32(math.Sqrt(v26bPower)), v26TxAmplitude)
		p.tone.SetFreq(2100, r)
		p.bcRx.Init(v26bBcMark, v26bBcSpace, v26bBcBaud, r)
		if p.rt.AnsSent {
			p.rt.AnsSent = false
			p.state = v26bGap
		} else {
			p.state = v26bSilence
		}
	}
	p.logf("create %s, %d bit/s", side(p.caller), p.bps)
	return p, nil
}

// Process runs a block of samples.
func (p *v26bisPump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *v26bisPump) inData() bool { return p.state == v26bData }

// linkBit returns the link's next bit: ones until the data (the
// caller's until 1.5 s into it).
func (p *v26bisPump) linkBit() int {
	if p.state != v26bData || p.caller && p.count < p.ms(v26bHoldMs) {
		return 1
	}
	one := p.scratch[:1]
	p.getBits(one)
	return int(one[0] & 1)
}

// txSymbol returns the forward channel's next symbol: the synchronizing
// signal (dibit 11, or ones at 1200) until the data, then the link's
// bits as phase changes in 45 degree steps.
func (p *v26bisPump) txSymbol() dsp.Cplx {
	var c int
	if p.bps == 2400 {
		b1 := p.linkBit()
		b2 := p.linkBit()
		// 00 45, 01 135, 11 225, 10 315 degrees
		c = 2*dibitStep(b1, b2) + 1
	} else {
		c = 2 + 4*p.linkBit()
	}
	p.txK = (p.txK + c) & 7
	return v26bPoints[p.txK]
}

// v26bDibits are the dibits of the quadrants of the phase change (45,
// 135, 225, 315 degrees).
var v26bDibits = [4][2]byte{{0, 0}, {0, 1}, {1, 1}, {1, 0}}

// rxSymbol takes one received symbol of the forward channel (rx.Z): the
// receiver adapted to the point decided; the phase change found (the
// synchronizing signal's before the data) and decoded.
func (p *v26bisPump) rxSymbol() {
	z := p.rx.Z
	k := dsp.NearestPoint(v26bPoints[:], 8, z, 1)
	if !p.rxOn {
		p.rxK = k
		p.rxLast = z
		return
	}
	p.rxMSE += 0.02 * (z.Sub(v26bPoints[k]).Pow()/v26bPower - p.rxMSE)
	// The synchronizing signal is a tone (a steady phase change): the
	// carrier loop alone on it, the equalizer from the data on.
	var mu float32
	switch {
	case p.state != v26bData:
	case p.rx.Symbols-p.dataSym < 256:
		mu = 0.03
	default:
		mu = 0.01
	}
	p.rx.Adapt(v26bPoints[k], mu, 0.05, 0.0005)
	p.rxK = k
	d := z.MulConj(p.rxLast)
	p.rxLast = z
	// the phase change in degrees, 0 to 360
	a := dsp.Atan2f(d.Im, d.Re) * (180 / math.Pi)
	if a < 0 {
		a += 360
	}

	if p.state == v26bWaitSync {
		p.run225 = runIf(p.run225, abs32(a-225) < 22.5)
		p.run270 = runIf(p.run270, abs32(a-270) < 22.5)
		return
	}
	// No data to the link while 109 is OFF.
	if p.state != v26bData || !p.c109.On() {
		return
	}
	b := p.scratch[1:3]
	if p.bps == 2400 {
		q := int(a/90) & 3
		b[0], b[1] = v26bDibits[q][0], v26bDibits[q][1]
		p.putBits(b)
		return
	}
	// 90 or 270
	b[0] = byte(b2i(a >= 180))
	p.putBits(b[:1])
}

// runIf returns run + 1 when ok, else 0.
func runIf(run int, ok bool) int {
	if ok {
		return run + 1
	}
	return 0
}

// handshake runs the start-up, once a sample. It returns Connect at the
// start of data, else OK.
func (p *v26bisPump) handshake() Status {
	switch p.state {
	// answerer
	case v26bSilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(v26bAns)
		}
	case v26bAns:
		if p.count >= p.ms(ansToneMs) {
			p.setState(v26bGap)
		}
	case v26bGap:
		if p.count >= p.ms(ansGapMs) {
			p.setState(v26bSync)
		}
	case v26bSync:
		if p.markRun >= p.ms(v26bMarkMs) {
			p.markSeen = true
		}
		if p.count >= p.ms(v26bSyncMs) && p.markSeen {
			p.setState(v26bData)
			return p.connectAt(p.bps, v26bBcBaud)
		}

	// caller
	case v26bWaitSync:
		if p.run225 >= v26bSyncRun || p.run270 >= v26bSyncRun {
			p.bps = 1200
			if p.run225 >= v26bSyncRun {
				p.bps = 2400
			}
			p.logf("the synchronizing signal, %d bit/s", p.bps)
			p.setState(v26bMark)
		}
	case v26bMark:
		if p.count >= p.ms(v26bCallMarkMs) {
			p.setState(v26bData)
			p.dataPower = p.rx.Power
			p.dataSym = p.rx.Symbols
			// 109 ON, its meters at the level now.
			p.c109.Init(v26OnAmp, v26OffAmp, p.rate, v26SlowTC, v26FastTC)
			p.c109.Preset(p.rx.Power)
			return p.connectAt(v26bBcBaud, p.bps)
		}

	case v26bData:
		if p.caller && p.count%p.ms(100) == 0 && p.rx.Power > 0.5*p.dataPower {
			p.snr = snrDB(p.rxMSE)
			p.statQam(&p.rx, v26bBaud)
		}
	}
	return OK
}

// sample takes one received sample and returns the sample to send: the
// handshake, then the answerer's forward channel and backward channel
// receiver, or the caller's forward channel receiver and backward
// channel.
func (p *v26bisPump) sample(x float32) (float32, Status) {
	r := p.handshake()
	var y float32
	if !p.caller {
		switch p.state {
		case v26bAns:
			y = dsp.TxAmplitude * p.tone.Next()
		case v26bSync, v26bData:
			y = p.tx.Sample((*v26bSrc)(p))
		}
		bit := p.bcRx.Run(x)
		p.carrierTick(p.bcRx.Carrier)
		p.markRun = runIf(p.markRun, p.bcRx.Carrier && p.bcRx.LastDec != 0)
		if p.state == v26bData && bit >= 0 && p.bcRx.Carrier {
			b := p.scratch[1:2]
			b[0] = byte(bit)
			p.putBits(b)
		}
		return y, r
	}

	if p.state == v26bMark || p.state == v26bData {
		y = p.bcTx.Sample(p.linkBit)
	}
	if p.state != v26bData {
		p.qamRx(p, &p.Base, x)
		return y, r
	}
	// In data, circuit 109 on the forward channel's band.
	if p.rx.Sample(x) {
		p.rxSymbol()
	}
	p.c109.Run(p.c109BP.Run(x), v26OffMs, true, v26bBackMs)
	p.carrierTick(p.c109.On())
	return y, r
}

// carrierCame takes the far end's carrier: decoding; before data, the
// receiver and the runs of the synchronizing signal from their start.
func (p *v26bisPump) carrierCame() {
	if p.state != v26bData {
		p.rx.Reset()
		p.run225, p.run270 = 0, 0
	}
	p.rxOn = true
}

// carrierWent takes the loss of the far end's carrier: before data, no
// decoding and the runs from their start (S10 times a loss in data).
func (p *v26bisPump) carrierWent() {
	if p.state != v26bData {
		p.rxOn = false
		p.run225, p.run270 = 0, 0
	}
}
