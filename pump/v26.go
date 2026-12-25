// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The V.26 ter pump: 2400 and 1200 bit/s duplex on a 2-wire line (the
// switched network).
//
// 1200 baud differential PSK on an 1800 Hz carrier both ways (100%
// raised cosine), the two directions kept apart by an echo canceller: a
// dibit a symbol at 2400 bit/s (phase changes 0, 90, 180 and 270 degrees
// for 00, 01, 11, 10, Table 1), a bit at 1200 (0 or 180, Table 2). The
// data is scrambled, the caller with GPC, the answerer with GPA, as in
// V.32.
//
// Start-up (6.3, Figure 1/V.26 ter):
//
//	A  answerer: silence, ANS (2100 Hz), 75 ms of silence
//	B  half duplex, at 1200 bit/s:
//	   answerer: the synchronizing signal (32 phase reversals, then
//	             scrambled ones) and 256 bits of its rate pattern, then
//	             silence until the caller's (again after 2 s without)
//	   caller:   on 4 octets of the answerer's pattern, 250 ms of
//	             silence, the synchronizing signal and the pattern of
//	             the rate chosen
//	   answerer: 250 ms of silence, 2100 Hz for 500 ms (echo
//	             suppressors off), 75 ms of silence
//	C  at the rate chosen:
//	   answerer: its echo cancelling sequence (scrambled ones), 25 ms of
//	             silence, the synchronizing signal and scrambled zeros;
//	             silent once the caller's signal has come for 50 ms
//	   caller:   on 64 of those zeros, its own echo cancelling sequence,
//	             25 ms of silence, the synchronizing signal and zeros
//	   answerer: on 64 of them, the synchronizing signal and zeros
//	             again (both send now), on 64 more ones
//	   caller:   on 64 zeros, 109 ON: ones for 128 bits, then data
//	   answerer: on 64 ones, 109 ON: data
//
// The received data goes to the link once ones have come. V.26 ter has
// no retrain: a bad line ends the call (S10). The half duplex mode
// (clause 7) is not done.

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

const (
	v26Baud        = 1200
	v26Carrier     = 1800
	v26Alpha       = 1.0 // 100% raised cosine (2.4)
	v26Span        = 4
	v26EqLen       = 16
	v26Power       = 2.0 // the points (+-1, +-1)
	v26EcLen       = 128
	v26TxAmplitude = 2000 * 1.41421

	// The lengths of the start-up: segment 1 of the synchronizing
	// signal (symbols), segment 2 (bits), the rate pattern (bits), the
	// echo cancelling sequence (ms: 650 at least for the network's
	// cancellers, note 3 of 6.3), the caller's canceller's wait (the
	// far end still sends as ours starts), the runs of zeros and ones,
	// the ones before the caller's data.
	v26Seg1     = 32
	v26Seg2     = 64
	v26Pattern  = 256
	v26EcMs     = 1000
	v26EcHoldMs = 150
	v26EcMu     = 0.1
	v26Run      = 64
	v26Ones     = 128

	// Circuit 109 in data (3.3.2): the levels, the time to OFF, the
	// time back to ON after a dropout, the meters.
	v26OnAmp  = 150
	v26OffAmp = 90
	v26OffMs  = 5
	v26BackMs = 40
	v26SlowTC = 0.005
	v26FastTC = 0.0005
)

// The rate pattern octets (Table 7): 1200, 2400, both; 4800 alone and
// 2400 with 4800 (those of a 4800 bit/s modem).
const (
	rp1200      = 0x01
	rp2400      = 0x03
	rpBoth      = 0x07
	rp4800      = 0x05
	rp2400_4800 = 0x09
)

// v26Points are the 4 points, counterclockwise: a phase change of 90
// degrees is one step.
var v26Points = [4]dsp.Cplx{{Re: 1, Im: 1}, {Re: -1, Im: 1}, {Re: -1, Im: -1}, {Re: 1, Im: -1}}

// The transmit signals.
const (
	v26TxSilence = iota
	v26TxTone    // 2100 Hz: ANS, and the one of G.164
	v26TxRev     // segment 1: phase reversals
	v26TxBits    // scrambled bits from txSrc
)

// What v26TxBits sends.
const (
	v26SrcOnes = iota
	v26SrcZeros
	v26SrcPattern // the octet txOctet, LSB first
	v26SrcData    // the link's
)

// The states.
const (
	// answerer
	v26ASilence = iota
	v26AAns
	v26AGap
	v26APattern     // sync and our rate pattern
	v26AWaitPattern // the caller's
	v26AQuiet1      // 250 ms
	v26ATone        // 500 ms of 2100 Hz
	v26AQuiet2      // 75 ms
	v26AEc          // our echo cancelling sequence
	v26AQuiet3      // 25 ms
	v26AZeros1      // sync and zeros until the caller's signal
	v26AWaitZeros   // silent: the caller's zeros
	v26AZeros2      // sync and zeros, both ways
	v26AOnes        // ones until the caller's
	// caller
	v26CWaitPattern
	v26CQuiet1  // 250 ms
	v26CPattern // sync and the rate chosen
	v26CWaitZeros
	v26CEc
	v26CQuiet2 // 25 ms
	v26CZeros  // sync and zeros until the answerer's
	v26COnes   // 128 ones
	// both
	v26Data
)

// v26Pump is the V.26 ter pump.
type v26Pump struct {
	Base
	qamRxCore
	offer byte // our rates: rp1200, rp2400 or rpBoth
	nbits int  // bits a symbol: 1 (1200) or 2 (2400)
	bps   int  // the rate chosen (0: none yet)

	// transmitter
	tx       dsp.QamTx
	txm      int
	txSrc    int
	txSyms   int // symbols sent in the current transmit signal
	txBits   int // of them, bits (v26TxBits)
	txSeg2   int // bits of segment 2 still to send
	txK      int // the last point (v26Points index)
	txNbits  int // bits a symbol now
	txOctet  byte
	txScr    uint32
	txScrTap int
	tone     dsp.Osc
	lastTx   float32

	// receiver
	ec        dsp.EchoCanceller
	ecMu      float32
	c109      dsp.Circuit109 // the carrier in data (3.3.2)
	rxOn      bool           // decoding (the far end's carrier)
	rxK       int            // the last point decided
	rxLast    dsp.Cplx       // and the symbol
	rxNbits   int
	rxScr     uint32
	rxScrTap  int
	rxHist    uint32 // the last 32 descrambled bits, newest in bit 0
	rxCount   int    // bits since the carrier came
	run0      int    // zeros in a row
	run1      int    // ones in a row
	rxPattern int    // a rate pattern seen (its octet), -1 for none
	rxOnes    bool   // the data goes to the link
	onesSeen  bool   // answerer: the caller's ones came
	rxMSE     float32
	rxZpow    float32 // the power of the last symbols
	rxGood    int     // symbols of the far end's signal ...
	rxGap     int     // ... and of a gap after them
	dataPower float32
}

// v26Src gives the symbols of a v26Pump to its QamTx.
type v26Src v26Pump

// NextSymbol returns the next symbol to send.
func (s *v26Src) NextSymbol() dsp.Cplx { return (*v26Pump)(s).txSymbol() }

// init registers V.26 ter.
func init() { Register(newV26, V26ter) }

// newV26 makes the V.26 ter pump. +MS's rates limit the rates offered.
func newV26(cfg *Config) (Pump, error) {
	p := &v26Pump{}
	p.setup(cfg, "V26ter")
	p.statLineBoth(v26Baud, v26Carrier)
	r := p.rate
	switch {
	case cfg.MaxRate > 0 && cfg.MaxRate < 2400:
		p.offer = rp1200
	case cfg.MinRate > 1200:
		p.offer = rp2400
	default:
		p.offer = rpBoth
	}
	p.tx.Init(r, v26Carrier, v26Baud, v26Alpha, v26Span, float32(math.Sqrt(v26Power)), v26TxAmplitude)
	p.tone.SetFreq(2100, r)
	p.carrier.Init(v26OnAmp, v26OffAmp)
	p.rx.Init(r, v26Carrier, v26Baud, v26Alpha, v26Span, v26EqLen, v26Power)
	p.ec.Init(v26EcLen)
	// The caller scrambles with GPC, the answerer with GPA (6.1.1).
	p.txScrTap, p.rxScrTap = dsp.ScrGPA, dsp.ScrGPC
	if p.caller {
		p.txScrTap, p.rxScrTap = dsp.ScrGPC, dsp.ScrGPA
	}
	p.txNbits, p.rxNbits, p.nbits = 1, 1, 1
	p.rxPattern = -1
	switch {
	case p.caller:
		p.state = v26CWaitPattern
	case p.rt.AnsSent:
		p.rt.AnsSent = false
		p.state = v26AGap
	default:
		p.state = v26ASilence
	}
	p.logf("create %s, rates %02X", side(p.caller), p.offer)
	return p, nil
}

// Process runs a block of samples.
func (p *v26Pump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *v26Pump) inData() bool { return p.state == v26Data }

// patternOctet returns the octet of Table 7 that o is a rotation of (a
// rotation stands for the octet, 6.1.3), or -1.
//
//   - o: the octet received.
func patternOctet(o byte) int {
	known := [...]byte{rp1200, rp2400, rpBoth, rp4800, rp2400_4800}
	for r := range 8 {
		x := o>>r | o<<(8-r)
		for _, k := range known {
			if x == k {
				return int(k)
			}
		}
	}
	return -1
}

// patternRate returns the faster rate of 1200 and 2400 that the pattern
// octet allows and that we offer too, 0 for none.
//
//   - pat: the pattern octet.
//   - offer: our pattern octet.
func patternRate(pat int, offer byte) int {
	r1200 := pat == rp1200 || pat == rpBoth
	r2400 := pat == rp2400 || pat == rpBoth || pat == rp2400_4800
	if r2400 && offer != rp1200 {
		return 2400
	}
	if r1200 && offer != rp2400 {
		return 1200
	}
	return 0
}

// setTx sends the transmit signal m from its first symbol.
func (p *v26Pump) setTx(m int) {
	p.txm = m
	p.txSyms = 0
	p.txBits = 0
}

// sendSync sends the synchronizing signal (2.7): 32 reversals, then
// segment 2 (64 scrambled ones), then the bits of src.
func (p *v26Pump) sendSync(src int) {
	p.setTx(v26TxRev)
	p.txSrc = src
}

// txBit returns the next data bit to scramble.
func (p *v26Pump) txBit() int {
	if p.txSeg2 > 0 {
		p.txSeg2--
		return 1
	}
	b := 1
	switch p.txSrc {
	case v26SrcZeros:
		b = 0
	case v26SrcPattern:
		b = int(p.txOctet>>(p.txBits&7)) & 1
	case v26SrcData:
		one := p.scratch[:1]
		p.getBits(one)
		b = int(one[0] & 1)
	}
	p.txBits++
	return b
}

// txSymbol returns the next symbol of the current transmit signal.
func (p *v26Pump) txSymbol() dsp.Cplx {
	c := 0
	switch p.txm {
	case v26TxSilence, v26TxTone:
		p.txSyms++
		return dsp.Cplx{}
	case v26TxRev:
		c = 2
		if p.txSyms+1 >= v26Seg1 {
			// Segment 2 next, from the register of Appendix I: the
			// one listed, a step on (its first output bit is the
			// register's own).
			p.txm = v26TxBits
			p.txBits = 0
			p.txSeg2 = v26Seg2
			p.txScr = 0x307070
			if p.caller {
				p.txScr = 0x4FFF83
			}
			dsp.Scramble(&p.txScr, p.txScrTap, 1)
		}
	case v26TxBits:
		if p.txNbits == 2 {
			b1 := dsp.Scramble(&p.txScr, p.txScrTap, p.txBit())
			b2 := dsp.Scramble(&p.txScr, p.txScrTap, p.txBit())
			// 00 0, 01 90, 11 180, 10 270 degrees
			c = dibitStep(b1, b2)
		} else if dsp.Scramble(&p.txScr, p.txScrTap, p.txBit()) != 0 {
			c = 2
		}
	}
	p.txK = (p.txK + c) & 3
	p.txSyms++
	return v26Points[p.txK]
}

// dibitStep returns the phase change of a dibit in quarter turns (Table
// 1/V.26 ter): 00 0, 01 1, 11 2, 10 3.
func dibitStep(b1, b2 int) int {
	switch {
	case b1 != 0 && b2 != 0:
		return 2
	case b1 != 0:
		return 3
	case b2 != 0:
		return 1
	}
	return 0
}

// rxReset sets the receiver back to waiting for the far end's carrier.
func (p *v26Pump) rxReset() {
	p.qamRxReset()
	p.rxZpow = v26Power
	p.rxGood, p.rxGap = 0, 0
	p.rxOn = false
	p.rxCount = 0
	p.run0, p.run1 = 0, 0
	p.rxHist = 0
}

// listening tells that we hear the far end now: not while we send in a
// half duplex part of the start-up (our echo, the canceller not yet
// trained).
func (p *v26Pump) listening() bool {
	switch p.state {
	case v26APattern, v26ATone, v26AEc, v26CPattern, v26CEc:
		return false
	}
	return true
}

// rxBit takes one descrambled bit: the runs of zeros and ones, the rate
// pattern (4 octets alike: 32 bits), and the data to the link once ones
// have come.
func (p *v26Pump) rxBit(bit int) {
	p.rxHist = p.rxHist<<1 | uint32(bit&1)
	p.rxCount++
	if bit != 0 {
		p.run1++
		p.run0 = 0
	} else {
		p.run0++
		p.run1 = 0
	}
	if p.rxCount >= 32 && p.rxHist>>8&0xffffff == p.rxHist&0xffffff {
		// The octet in the order sent: its first bit is the oldest.
		var o byte
		for i := range 8 {
			o |= byte(p.rxHist>>(7-i)&1) << i
		}
		if pat := patternOctet(o); pat >= 0 && pat != p.rxPattern {
			p.logf("rate pattern %02X", pat)
			p.rxPattern = pat
		}
	}
	if p.state != v26Data && p.state != v26COnes {
		return
	}
	if !p.rxOnes && p.run1 >= 16 {
		p.rxOnes = true
	}
	// No data to the link while 109 is OFF in data (3.3.2).
	if p.state == v26Data && !p.c109.On() {
		return
	}
	if p.rxOnes {
		b := p.scratch[1:2]
		b[0] = byte(bit & 1)
		p.putBits(b)
	}
}

// rxSymbol takes one received symbol (rx.Z): the point decided, the
// receiver adapted to it, the phase change decoded and descrambled.
func (p *v26Pump) rxSymbol() {
	z := p.rx.Z
	if !p.listening() || !p.rxOn {
		p.rxK = dsp.NearestPoint(v26Points[:], 4, z, 1)
		p.rxLast = z
		return
	}
	// A gap in the far end's signal (the 25 ms of silence in sequence
	// C, while the carrier detector holds ON): the gain, the equalizer
	// and the decisions held, so that the signal that comes back is not
	// overdriven.
	p.rxZpow += 0.5 * (z.Pow() - p.rxZpow)
	if p.rxZpow < 0.2*v26Power && p.rxGood >= 100 {
		p.rxGap++
		if p.rxGap < 200 {
			p.rx.AgcHold = true
			p.rxLast = z
			return
		}
	}
	if p.rxGap != 0 {
		p.rxGap = 0
		p.rxGood = 0
	}
	p.rxGood++
	if p.state != v26Data {
		p.rx.AgcHold = false
	}
	k := dsp.NearestPoint(v26Points[:], 4, z, 1)
	p.rxMSE += 0.02 * (z.Sub(v26Points[k]).Pow()/v26Power - p.rxMSE)
	mu := float32(0.01)
	if p.rx.Symbols < 64 {
		mu = 0.03
	}
	p.rx.Adapt(v26Points[k], mu, 0.05, 0.0005)
	c := (k - p.rxK) & 3
	p.rxK = k
	last := p.rxLast
	p.rxLast = z
	if p.rxNbits == 2 {
		p.rxBit(dsp.Descramble(&p.rxScr, p.rxScrTap, b2i(c >= 2)))
		p.rxBit(dsp.Descramble(&p.rxScr, p.rxScrTap, b2i(c == 1 || c == 2)))
		return
	}
	// 0 or 180 degrees; a quarter turn (an error) by the nearer.
	b := b2i(c == 2)
	if c&1 != 0 {
		b = b2i(z.MulConj(last).Re < 0)
	}
	p.rxBit(dsp.Descramble(&p.rxScr, p.rxScrTap, b))
}

// rxSample takes one received sample: the echo canceller, the receiver
// and the carrier (the detector of the start-up, then circuit 109 in
// data).
func (p *v26Pump) rxSample(x float32) {
	x = p.ec.Run(p.lastTx, x, p.ecMu)
	if p.state != v26Data {
		p.qamRx(p, &p.Base, x)
		return
	}
	if p.rx.Sample(x) {
		p.rxSymbol()
	}
	switch p.c109.Run(x, v26OffMs, true, v26BackMs) {
	case 1:
		p.logf("carrier back at %d", p.total)
	case -1:
		p.logf("carrier off at %d", p.total)
	}
	p.carrierTick(p.c109.On())
}

// carrierCame takes the far end's carrier: decoding, the receiver from
// its start before data.
func (p *v26Pump) carrierCame() {
	if p.state != v26Data {
		p.rxReset()
	}
	p.rxOn = true
}

// carrierWent takes the loss of the far end's carrier: the receiver from
// its start before data (S10 times a loss in data).
func (p *v26Pump) carrierWent() {
	if p.state != v26Data {
		p.rxReset()
	}
}

// useRate sets both directions to the rate r from sequence C on.
func (p *v26Pump) useRate(r int) {
	p.bps = r
	p.nbits = 1
	if r == 2400 {
		p.nbits = 2
	}
	p.txNbits, p.rxNbits = p.nbits, p.nbits
}

// connect goes to data: circuit 109 ON (6.3.1.3), its meters at the
// level now. It returns Connect.
func (p *v26Pump) connect() Status {
	p.setState(v26Data)
	p.dataPower = p.rx.Power
	p.c109.Init(v26OnAmp, v26OffAmp, p.rate, v26SlowTC, v26FastTC)
	p.c109.Preset(p.rx.Power)
	return p.connectAt(p.bps, p.bps)
}

// handshake runs the state machine of the start-up. It runs once a
// symbol (and each sample in silence or a tone), before the symbol is
// made. It returns Connect at the start of data, Error when the rates
// do not agree, else OK.
func (p *v26Pump) handshake() Status {
	switch p.state {
	// answerer: sequence A
	case v26ASilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(v26AAns)
			p.setTx(v26TxTone)
		}
	case v26AAns:
		if p.count >= p.ms(ansToneMs) {
			p.setState(v26AGap)
			p.setTx(v26TxSilence)
		}
	case v26AGap:
		if p.count >= p.ms(ansGapMs) {
			p.setState(v26APattern)
			p.txNbits, p.rxNbits = 1, 1
			p.txOctet = p.offer
			p.sendSync(v26SrcPattern)
		}
	// sequence B
	case v26APattern:
		if p.txm == v26TxBits && p.txSeg2 == 0 && p.txBits >= v26Pattern {
			p.setState(v26AWaitPattern)
			p.setTx(v26TxSilence)
			p.rxPattern = -1
		}
	case v26AWaitPattern:
		if p.rxPattern >= 0 {
			r := patternRate(p.rxPattern, p.offer)
			if r == 0 {
				p.logf("the caller's pattern %02X is no rate of ours", p.rxPattern)
				return Error
			}
			p.useRate(r)
			p.logf("rate %d", r)
			p.setState(v26AQuiet1)
		} else if p.count >= p.ms(2000) {
			// Again from the start of sequence B.
			p.setState(v26APattern)
			p.sendSync(v26SrcPattern)
		}
	case v26AQuiet1:
		if p.count >= p.ms(250) {
			p.setState(v26ATone)
			p.setTx(v26TxTone)
		}
	case v26ATone:
		if p.count >= p.ms(500) {
			p.setState(v26AQuiet2)
			p.setTx(v26TxSilence)
		}
	case v26AQuiet2:
		if p.count >= p.ms(75) {
			// Sequence C: our canceller learns on our scrambled ones
			// while the caller is silent.
			p.setState(v26AEc)
			p.setTx(v26TxBits)
			p.txSrc = v26SrcOnes
			p.ecMu = v26EcMu
		}
	case v26AEc, v26CEc:
		// The caller's canceller learns once the answerer, which goes
		// silent 50 ms after it hears us, is quiet.
		if p.state == v26CEc && p.ecMu == 0 && p.count >= p.ms(v26EcHoldMs) {
			p.ecMu = v26EcMu
		}
		if p.count >= p.ms(v26EcMs) {
			erle := p.ec.Judge()
			p.logf("echo canceller took %.1f dB away (off %v)", erle, p.ec.Off())
			p.ecMu = 0
			if p.state == v26AEc {
				p.setState(v26AQuiet3)
			} else {
				p.setState(v26CQuiet2)
			}
			p.setTx(v26TxSilence)
		}
	case v26AQuiet3:
		if p.count >= p.ms(25) {
			p.setState(v26AZeros1)
			p.sendSync(v26SrcZeros)
		}
	case v26AZeros1:
		// The caller's echo cancelling sequence for 50 ms.
		if p.carrier.On && p.carrierRun >= p.ms(50) {
			p.setState(v26AWaitZeros)
			p.setTx(v26TxSilence)
		}
	case v26AWaitZeros:
		if p.run0 >= v26Run {
			p.setState(v26AZeros2)
			p.sendSync(v26SrcZeros)
			p.run0 = 0
		}
	case v26AZeros2:
		// 64 more zeros, both sending (or the caller's ones: it has had
		// 64 of ours); 256 of ours at least, for the caller to find 64
		// of them after our synchronizing signal.
		if (p.run0 >= v26Run || p.run1 >= v26Run) && p.txm == v26TxBits &&
			p.txSeg2 == 0 && p.txBits >= 4*v26Run {
			p.setState(v26AOnes)
			p.txSrc = v26SrcOnes
			p.txBits = 0
			p.onesSeen = p.run1 >= v26Run
		}
	case v26AOnes:
		// The caller's 64 ones (they may have come already), and 64 of
		// ours, for the caller to know where our data starts.
		if p.run1 >= v26Run {
			p.onesSeen = true
		}
		if p.onesSeen && p.txBits >= v26Run {
			p.rxOnes = true
			p.txSrc = v26SrcData
			return p.connect()
		}

	// caller: sequence B
	case v26CWaitPattern:
		if p.rxPattern >= 0 {
			r := patternRate(p.rxPattern, p.offer)
			if r == 0 {
				p.logf("no common rate in the answerer's pattern %02X", p.rxPattern)
				return Error
			}
			p.useRate(r)
			p.logf("rate %d", r)
			p.setState(v26CQuiet1)
		}
	case v26CQuiet1:
		if p.count >= p.ms(250) {
			p.setState(v26CPattern)
			p.txNbits = 1
			p.txOctet = rp1200
			if p.bps == 2400 {
				p.txOctet = rp2400
			}
			p.sendSync(v26SrcPattern)
		}
	case v26CPattern:
		if p.txm == v26TxBits && p.txSeg2 == 0 && p.txBits >= v26Pattern {
			p.setState(v26CWaitZeros)
			p.setTx(v26TxSilence)
			p.txNbits, p.rxNbits = p.nbits, p.nbits
			p.run0 = 0
		}
	// sequence C
	case v26CWaitZeros:
		if p.run0 >= v26Run {
			p.setState(v26CEc)
			p.setTx(v26TxBits)
			p.txSrc = v26SrcOnes
		}
	case v26CQuiet2:
		if p.count >= p.ms(25) {
			p.setState(v26CZeros)
			p.sendSync(v26SrcZeros)
			p.run0 = 0
		}
	case v26CZeros:
		// The answerer's zeros again (it sends while we do).
		if p.run0 >= v26Run && p.txm == v26TxBits && p.txSeg2 == 0 {
			p.setState(v26COnes)
			p.txSrc = v26SrcOnes
			p.txBits = 0
		}
	case v26COnes:
		if p.txBits >= v26Ones {
			p.txSrc = v26SrcData
			return p.connect()
		}

	case v26Data:
		if p.count%p.ms(100) == 0 && p.rx.Power > 0.5*p.dataPower {
			p.snr = snrDB(p.rxMSE)
			p.statQam(&p.rx, v26Baud)
		}
	}
	return OK
}

// sample takes one received sample and returns the sample to send: the
// handshake (at the symbol boundaries, and each sample in silence or a
// tone), the transmitter, the receiver.
func (p *v26Pump) sample(x float32) (float32, Status) {
	r := OK
	if p.txm == v26TxSilence || p.txm == v26TxTone || p.tx.T+1/p.tx.Sps() >= 1 {
		r = p.handshake()
		if r == Error {
			return 0, r
		}
	}
	var y float32
	if p.txm == v26TxTone {
		y = dsp.TxAmplitude * p.tone.Next()
	} else {
		y = p.tx.Sample((*v26Src)(p))
	}
	p.lastTx = y
	p.rxSample(x)
	return y, r
}
