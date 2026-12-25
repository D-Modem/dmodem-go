// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"
	"os"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The V.32, V.32bis and V.32terbo pump: 2400 baud QAM on an 1800 Hz
// carrier in both directions, kept apart by an echo canceller. 4800
// bit/s is differentially coded QPSK; 7200 to 19200 bit/s use the 8
// state trellis code; V.32's 9600 bit/s without the trellis code is
// there too. V.32terbo adds 16800 and 19200 bit/s: B13 and B14 of the
// rate words, 256 and 512 points through a non-linear encoder
// (dsp.V32Points16800, dsp.V32Points19200). ZyXEL's ZyX modes are
// V.32bis after AA, AC and CC at 2400 x 8/7 = 2742.857 baud on a
// 12800/7 Hz carrier: ZyX 19200 7 bits a symbol through the trellis
// code, ZyX 16800 to 7200 an 8 symbol frame with a ring table
// (dsp.ZyxFrameRate). It is a port of dsp/dp_v32.cpp without the far
// echo canceller.
//
// ZyXEL's peer markers (S115 1): after CC the caller sends A and C in
// turn every 2 symbols (lines at 1200 and 2400 Hz) for 192 symbols; an
// answerer that hears them answers with A and C every 4 symbols (1500
// and 2100 Hz), and both go on in ZyX. Without the markers the call is
// V.32bis.
//
// The start-up:
//
//	answerer: ANS, AC, CA (on AA), AC (on CC), silence,
//	          S S-bar TRN R1 ... (until the caller's S), silence,
//	          S S-bar TRN R3 ... (after R2, until E), E, data
//	caller:   AA (after ANS), CC (64 symbols after AC -> CA),
//	          silence (on CA -> AC),
//	          S S-bar TRN R2 ... (after R1, until R3), E, data
//
// TRN is 256 symbols of A/C (one scrambled bit a symbol), then A/B/C/D
// (two bits a symbol). The rate words R1, R2, R3 and E go out scrambled
// with the 4800 bit/s coding, most significant bit first. The caller
// scrambles with 1 + x^-18 + x^-23, the answerer with 1 + x^-5 + x^-23.
//
// A rate renegotiation (8/V.32bis) in data, either modem first:
//
//	initiator: preamble, R4 ... (64 symbols at least, until R5), E,
//	           B1 (24 symbols), data
//	responder: data (on the preamble, until R4), preamble, R5 (64
//	           symbols), E, B1 (24 symbols), data
//
// The caller's preamble is AA for 56 symbols and CC for 8, the
// answerer's AC for 56 and CA for 8.

// The constants of the pump.
const (
	v32Baud = 2400
	// zyxBaud is ZyX's symbol rate, 2400 x 8/7; zyxCarrier its
	// carrier, 2/3 of the symbol rate. Its roll off keeps the band in
	// the telephone channel.
	zyxBaud    = 2400.0 * 8 / 7
	zyxCarrier = 12800.0 / 7
	zyxAlpha   = 0.20
	zyxSpan    = 8
	// zmarkSyms is our peer marker's symbols; zmarkSeen the symbols
	// of the remote's that tell it is a ZyXEL.
	zmarkSyms = 192
	zmarkSeen = 24
	v32Alpha  = 0.25
	v32Span   = 6
	v32EqLen  = 32
	// v32Power is the mean power of all the constellations.
	v32Power = 40.0
	// v32TrnLen is the number of 4 point TRN symbols that we send.
	v32TrnLen = 2048
	v32EcLen  = 128
	// v32TxAmplitude: the C++ modem sends all V.32 signals at about
	// 2000 rms.
	v32TxAmplitude = 2000 * 1.41421
	// v32B1Syms is B1, the scrambled ones that start the data (5.4/V.32bis);
	// v32RnB1Syms is B1 in a rate renegotiation (8.1/V.32bis).
	v32B1Syms   = 128
	v32RnB1Syms = 24
	// v32PreRun is the symbols in a row that show the remote's
	// renegotiation preamble in its data.
	v32PreRun = 24
	// v32TurnSyms is the symbols from our detector's phase reversal
	// to our own transition: the detector sees a reversal about 12
	// symbols after it arrives, and the pulse shaping puts our
	// transition on the line about 3 symbols after we make it. Thus
	// the transition is on the line 64 symbols after the reversal
	// (5.4/V.32).
	v32TurnSyms = 49
)

// The bits of a rate word. B0 is the most significant bit.
const (
	rbHeader = 0xF000 // 0000: R1/R2/R3, 1111: E
	rbSync   = 0x0111
	rbB4     = 0x0800
	rb4800   = 0x0400
	rb9600   = 0x0200
	rbTCM    = 0x0080
	rb7200   = 0x0040
	rb12000  = 0x0020
	rb14400  = 0x0008
	rb16800  = 0x0004 // V.32terbo (B13, reserved in V.32bis)
	rb19200  = 0x0002 // V.32terbo (B14, reserved in V.32bis)
	rbTerbo  = rb16800 | rb19200
	rbRates  = rb4800 | rb9600 | rbTCM | rb7200 | rb12000 | rb14400 | rbTerbo
)

// v32Cleardown tells that the rate word w calls for a cleardown: it
// has no rate (Table 6/V.32, Table 5/V.32bis, and B13 and B14 of
// V.32terbo).
func v32Cleardown(w uint16) bool {
	return w&(rb4800|rb9600|rb7200|rb12000|rb14400|rbTerbo) == 0
}

// v32Rate is one rate of the pump.
type v32Rate struct {
	bps    int
	bits   uint16 // the bits of the rate in the rate words
	nbits  int    // data bits a symbol
	points []dsp.Cplx
	// minSNR is the training SNR in dB that the rate takes (the
	// slowest: 0, any line).
	minSNR float32
	// frame is the frame of ZyX 16800 to 7200, nil for the others.
	frame *dsp.ZyxFrameRate
}

// uncoded tells that the rate has no trellis code (4800, and 9600 of
// 2.4.1.1/V.32): Q1 Q2 coded by the quadrant (Table 1/V.32).
func (r *v32Rate) uncoded() bool { return r.bits&rbTCM == 0 }

// lostLimit returns the data mse (of v32Power) past which a receiver
// at the rate has lost its equalization: 4 dB short of the SNR that the
// rate takes (the slowest: 7 dB).
func (r *v32Rate) lostLimit() float32 { return rateLostLimit(r.minSNR) }

// rateLostLimit returns the data mse (of the constellation's power) past
// which a receiver has lost its equalization: 4 dB short of the training
// SNR that its rate takes, so that a line that only just took the rate
// does not retrain again and again (the slowest rate: 7 dB).
//
//   - minSNR: the training SNR in dB of the rate, 0 for the slowest.
func rateLostLimit(minSNR float32) float32 {
	snr := float32(7)
	if minSNR > 0 {
		snr = minSNR - 4
	}
	return float32(math.Pow(10, float64(-snr/10)))
}

// v32Points9600nr are the 16 points of 9600 bit/s without the trellis
// code (2.4.1.1/V.32): index (the 4800 coding state of Y1 Y2) * 4 +
// (Q3 << 1 | Q4).
var v32Points9600nr = [16]dsp.Cplx{
	// A's quadrant (Y1 Y2 00): Q3 Q4 00, 01, 10, 11
	{Re: -2, Im: -2}, {Re: -6, Im: -2}, {Re: -2, Im: -6}, {Re: -6, Im: -6},
	// D's (10)
	{Re: -2, Im: 2}, {Re: -2, Im: 6}, {Re: -6, Im: 2}, {Re: -6, Im: 6},
	// B's (01)
	{Re: 2, Im: -2}, {Re: 2, Im: -6}, {Re: 6, Im: -2}, {Re: 6, Im: -6},
	// C's (11)
	{Re: 2, Im: 2}, {Re: 6, Im: 2}, {Re: 2, Im: 6}, {Re: 6, Im: 6},
}

// v32Rates are the rates, the fastest first. The training SNRs are
// those of the C++ modem (9600 without the trellis code: 4 dB more).
// The training estimate of V.32terbo has its maximum near 31 dB: 19200
// is clean from about 32 dB of line SNR (an estimate of 29.6), 16800
// from 24 dB (25.6).
var v32Rates = []v32Rate{
	{19200, rbTCM | rb19200, 8, dsp.V32Points19200, 29.5, nil},
	{16800, rbTCM | rb16800, 7, dsp.V32Points16800, 26.5, nil},
	{14400, rbTCM | rb14400, 6, dsp.V32Points14400[:], 25, nil},
	{12000, rbTCM | rb12000, 5, dsp.V32Points12000[:], 22, nil},
	{9600, rbTCM | rb9600, 4, dsp.V32Points9600[:], 19, nil},
	{7200, rbTCM | rb7200, 3, dsp.V32Points7200[:], 16, nil},
	{9600, rb9600, 4, v32Points9600nr[:], 23, nil},
	{4800, rb4800, 2, dsp.V32Points4800[:], 0, nil},
}

// zyxRates are ZyX's rates, all at zyxBaud and without 4800. The bits
// in the rate words are those of V.32terbo; nbits is the bits a symbol
// of the trellis encoder. The training SNRs are those of the C++
// modem: each rate is clean from about 1.5 dB under its estimate, and
// the framed rates are about 3 dB better than the V.32bis rates of the
// same bits a symbol.
var zyxRates = zyxScaled([]v32Rate{
	{19200, rbTCM | rb19200, 7, dsp.ZyxPoints19200[:], 26.5, nil},
	{16800, rbTCM | rb16800, 7, dsp.ZyxPoints256[:], 26, &dsp.Zyx16800},
	{14400, rbTCM | rb14400, 6, dsp.ZyxPoints128[:], 23, &dsp.Zyx14400},
	{12000, rbTCM | rb12000, 5, dsp.ZyxPoints64[:], 19.5, &dsp.Zyx12000},
	{9600, rbTCM | rb9600, 4, dsp.ZyxPoints32[:], 18, &dsp.Zyx9600},
	{7200, rbTCM | rb7200, 4, dsp.ZyxPoints32[:], 0, &dsp.Zyx7200},
})

// zyxScaled returns the rates with their points scaled to v32Power.
// The power of a framed rate is the mean of its rings as the rows of
// dsp.ZyxRings give them: the inner rings are more frequent.
//
//   - rates: the rates with the points of the C++ tables.
func zyxScaled(rates []v32Rate) []v32Rate {
	for i := range rates {
		r := &rates[i]
		n := 1 << (r.nbits + 1)
		ringP := [4]float64{0.25, 0.25, 0.25, 0.25}
		if r.frame != nil {
			rows := 1 << r.frame.K
			var c [4]float64
			for _, w := range dsp.ZyxRings[:rows] {
				for k := range dsp.ZyxFrame {
					c[w>>(2*k)&3]++
				}
			}
			for g := range ringP {
				ringP[g] = c[g] / float64(rows*dsp.ZyxFrame)
			}
		}
		// Each ring is a quarter of the points: label bits 3 and 4.
		pw := 0.0
		for j, z := range r.points[:n] {
			pw += ringP[j>>3&3] * 4 / float64(n) * float64(z.Pow())
		}
		g := float32(math.Sqrt(v32Power / pw))
		pts := make([]dsp.Cplx, n)
		for j, z := range r.points[:n] {
			pts[j] = dsp.Cplx{Re: z.Re * g, Im: z.Im * g}
		}
		r.points = pts
	}
	return rates
}

// v32Enc4800 is the 4800 bit/s differential code: the next point index
// from the index before and the dibit (first bit in bit 0).
var v32Enc4800 = [4][4]int{
	{2, 3, 0, 1}, {0, 2, 1, 3}, {3, 1, 2, 0}, {1, 0, 3, 2},
}

// abcdTo4800 maps A B C D to their index in V32Points4800;
// trnDibitABCD maps a TRN dibit (first bit << 1 | second bit) to A B C D.
var (
	abcdTo4800   = [4]int{0, 2, 3, 1}
	trnDibitABCD = [4]int{0, 1, 3, 2}
)

// The signals of the transmitter.
const (
	txmSilence = iota
	txmANS
	txmAA
	txmCC
	txmAC
	txmS
	txmSbar
	txmTRN2
	txmTRN4
	txmR
	txmE
	txmData
	// ZyXEL's peer markers: A and C in turn every 2 symbols (the
	// caller's) or every 4 (the answerer's)
	txmZmarkC
	txmZmarkA
)

// The states of the handshake.
const (
	// answerer
	v32ASilence = iota
	v32AANS
	v32AGap
	v32AAC
	v32ACA
	v32AAC2
	v32AQuiet
	v32AZmark  // our ZyXEL marker, then ZyX
	v32ATrain1 // S S-bar TRN
	v32AR1
	v32AWaitR2
	v32ATrain2
	v32AR3
	v32AE
	// caller
	v32CAA
	v32CAADelay
	v32CCC
	v32CZmark // our ZyXEL marker, listening
	v32CWaitR1
	v32CTrain
	v32CR2
	v32CE
	// a rate renegotiation (8/V.32bis), either modem
	v32RnWaitR4 // responder: data, the remote's R4 awaited
	v32RnPre    // the preamble: AA CC, or AC CA
	v32RnR      // R4 (initiator) or R5 (responder)
	v32RnE
	// both
	v32Data
)

// The phases of the receiver.
const (
	rxIdle = iota // waiting for S
	rxS
	rxTRN // S-bar seen: training, looking for R
	rxR   // R seen, looking for E (or the next R)
	rxData
)

// v32Pump is the V.32 and V.32bis pump.
type v32Pump struct {
	Base
	id       ID
	automode bool   // fall back to V.22bis, V.21 or V.23
	caps     uint16 // the rate bits we offer
	r2Caps   uint16 // caller: the rates in R2

	// transmitter
	tx         dsp.QamTx
	txm        int
	txSyms     int // symbols sent in the current signal
	txACPhase  int
	txReverse  bool // repeat one AC symbol: a phase reversal
	caRev      bool // answerer: the caller's CC reversal seen
	ntSyms     int  // caller: the round trip delay NT in symbols
	txScr      uint32
	txScrTap   int
	tx4800     int // the 4800 coding state (V32Points4800 index)
	txLastABCD int
	txWord     uint16
	txWordBit  int
	txTrellis  dsp.TrellisEnc
	txRate     *v32Rate
	txB1       int // our B1 symbols
	ans        dsp.Osc
	lastTx     float32
	bits       [8]byte // data bits to and from the link layer

	// receiver
	rx      dsp.QamRx
	carrier dsp.CarrierDetect
	ec      dsp.EchoCanceller
	ecMu    float32
	// fec cancels the far echo (from the hybrid at the other end of
	// the network, a round trip late): V.34's canceller after ours, on
	// what ours leaves. It trains with ours (ecMu), finds the delay of
	// the far echo in our TRN and takes the echo away. When it takes
	// away less than 3 dB (no far echo), it is off. nil with
	// DSP_V32_FAR=0 (for tests). fecWas: ecMu was on at the last
	// sample.
	fec                    *dsp.EchoV34
	fecWas                 bool
	aa, ac, usb1, ans2100  dsp.ToneTrk
	v21m, v23m             dsp.ToneTrk // the marks of FSK answerers
	rxp                    int
	runS                   int
	lastSgn, sMiss         int
	lastZ                  dsp.Cplx
	rxScr                  uint32
	rxScrTap               int
	rx4800                 int
	rxBits                 uint32 // the last 32 descrambled bits
	rxNBits                int
	rxRWord                uint16
	rxWordAlign            int
	rxMSE                  float32
	dataPower              float32 // the input's power as data began
	rxESeen                bool
	rxRateP                *v32Rate
	vit                    dsp.Viterbi
	b1Scr                  uint32
	b1Enc                  [32]dsp.TrellisEnc
	b1Err                  [32]float32
	b1Best, b1Syms, b1Out  int
	rxB1                   int // the remote's B1 symbols
	preRun, preK           int
	evPre                  bool
	rnGotR                 bool // initiator: R5 (or the remote's R4) in
	clearing               bool // answerer: our R3 calls for a cleardown
	noTCM                  bool // test: no trellis code offered
	agcFree                int  // symbols the AGC still follows the input
	evAA, evAC, evRev, evS bool
	evR, evE, evUSB1       bool
	retraining             bool // a retrain in data (no new Connect)
	retrains, renegs       int
	reneg                  int // a rate renegotiation: 1 ours, 2 the remote's
	renegEnd               int // its time limit (samples)
	rnWord                 uint16
	renegAt, retrainAt     int // test: our own, this far into the data (samples)
	renegTo                int // test: the renegotiation to this rate at most
	lostMSE                float32
	lostSyms               int
	lostOff                bool // test: no retrain on a lost equalization
	rWord, peerWord        uint16

	// ZyX: its rates, at zyxBaud after AA, AC and CC (baud the symbol
	// rate now); zpeer: we send the peer markers and go to ZyX on the
	// remote's (S115 1); zlisten: the remote's markers are listened
	// for, zseen the symbols they have been heard.
	zyx, zpeer, zlisten        bool
	zseen                      int
	baud                       float32
	z1200, z2400, z1500, z2100 dsp.ToneTrk
	// The frames of ZyX 16800 to 7200: the symbol of the frame that
	// we send and receive, the data bits of the symbols of the frames
	// that we send, receive, and of the remote's B1.
	txFpos, rxFpos   int
	txFq, rxFq, b1Fq [dsp.ZyxFrame]int
	frameBits        [dsp.ZyxMaxBits]byte
}

// farEcho takes the far echo away from x, what our echo canceller left
// of the sample of the line, and returns the rest. The far canceller
// trains while ours does (ecMu on: our TRN, the remote silent).
func (p *v32Pump) farEcho(x float32) float32 {
	e := p.fec
	training := p.ecMu > 0
	if training && !p.fecWas {
		e.Start(false)
	}
	if training {
		e.TrainStep(p.rate)
	} else if p.fecWas {
		// The end of the training: what it took away. (3 dB: on a
		// line with much loss the far echo is not far above the
		// noise, and still too much for 14400 bit/s.)
		erle := 10 * math.Log10(float64(e.PwRx+1)/float64(e.PwErr+1))
		e.Mu = 0
		e.Judged = true
		e.Bypass = erle < 3 || !e.FarOn
		if e.FarOn {
			off := ""
			if e.Bypass {
				off = ": off"
			}
			p.logf("far echo canceller took %.1f dB away%s", erle, off)
		}
		if e.Bypass {
			e.HoldRoll()
		} else if hz := e.RollDecide(p.rate); hz != 0 {
			p.logf("the far echo's phase rolls at %.2f Hz", hz)
		}
	}
	p.fecWas = training
	if !e.On || e.Bypass {
		return x
	}
	return e.Run(p.lastTx, x)
}

// init registers V.32, V.32bis, V.32terbo and ZyX.
func init() { Register(newV32, V32, V32bis, V32Terbo, ZyX) }

// newV32 makes the V.32, V.32bis, V.32terbo or ZyX pump.
func newV32(cfg *Config) (Pump, error) {
	p := &v32Pump{id: cfg.ID}
	p.setup(cfg, dpNames[cfg.ID])
	p.statLineBoth(v32Baud, 1800)
	p.automode = p.rt.V32Automode
	r := cfg.Rate
	// ZyXEL's markers (S115 1): ZyX only once they say so.
	p.zpeer = (cfg.ID == V32bis || cfg.ID == ZyX) && cfg.ZyxPeer
	p.zyx = cfg.ID == ZyX && !p.zpeer
	p.caps = p.offeredCaps()
	p.baud = v32Baud
	p.tx.Init(r, 1800, v32Baud, v32Alpha, v32Span, float32(math.Sqrt(v32Power)), v32TxAmplitude)
	// Symbol centres a quarter symbol off the sample grid, as the C++
	// modem has them.
	p.tx.T = 0.25
	p.ans.SetFreq(2100, r)
	p.carrier.Init(150, 90)
	p.rx.Init(r, 1800, v32Baud, v32Alpha, v32Span, v32EqLen, v32Power)
	p.ec.Init(v32EcLen)
	if os.Getenv("DSP_V32_FAR") != "0" {
		p.fec = &dsp.EchoV34{Log: func(f string, a ...any) { p.logf(f, a...) }}
		p.fec.Init()
	}
	p.aa.Init(1800, r)
	p.ac.Init(600, r)
	p.usb1.Init(2250, r)
	p.ans2100.Init(2100, r)
	p.v21m.Init(1650, r)
	p.v23m.Init(1300, r)
	p.z1200.Init(1200, r)
	p.z2400.Init(2400, r)
	p.z1500.Init(1500, r)
	p.z2100.Init(2100, r)
	// The caller scrambles with the GPC, the answerer with the GPA.
	p.txScrTap, p.rxScrTap = dsp.ScrGPA, dsp.ScrGPC
	if cfg.Caller {
		p.txScrTap, p.rxScrTap = dsp.ScrGPC, dsp.ScrGPA
	}
	p.txRate = p.slowest()
	p.rxRateP = p.txRate
	p.txB1 = v32B1Syms
	switch {
	case cfg.Caller:
		p.state, p.txm = v32CAA, txmAA
	case p.rt.AnsSent:
		// From V.8: the answer tone (ANSam) is sent already.
		p.rt.AnsSent, p.rt.AfterV8 = false, false
		p.state, p.txm = v32AGap, txmSilence
	default:
		p.state, p.txm = v32ASilence, txmSilence
	}
	p.logf("create %s, rates %04X", side(cfg.Caller), p.caps)
	return p, nil
}

// Process runs a block of samples.
func (p *v32Pump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode.
func (p *v32Pump) inData() bool { return p.state == v32Data }

// rates returns our rate table: ZyX's or V.32's.
func (p *v32Pump) rates() []v32Rate {
	if p.zyx {
		return zyxRates
	}
	return v32Rates
}

// slowest returns the slowest rate of our table: 4800, or ZyX 7200.
func (p *v32Pump) slowest() *v32Rate {
	t := p.rates()
	return &t[len(t)-1]
}

// rateOfWord returns the fastest rate of our table whose bits are all
// set in the rate word w, or nil.
func (p *v32Pump) rateOfWord(w uint16) *v32Rate {
	t := p.rates()
	for i := range t {
		if r := &t[i]; w&r.bits == r.bits {
			return r
		}
	}
	return nil
}

// lineCarrier returns the carrier at the symbol rate now: 1800 Hz, or
// ZyX's at zyxBaud.
func (p *v32Pump) lineCarrier() float32 {
	if p.baud == v32Baud {
		return 1800
	}
	return zyxCarrier
}

// setBaud sets the transmitter and the receiver to b baud (ZyX:
// v32Baud for AA, AC and CC, zyxBaud from S). The transmitter keeps its
// timing; the receiver starts again.
//
//   - b: the symbol rate.
func (p *v32Pump) setBaud(b float32) {
	if b == p.baud {
		return
	}
	p.baud = b
	alpha, span := float32(v32Alpha), v32Span
	if b != v32Baud {
		alpha, span = zyxAlpha, zyxSpan
	}
	t := p.tx.T
	p.tx.Init(p.rate, p.lineCarrier(), b, alpha, span, float32(math.Sqrt(v32Power)), v32TxAmplitude)
	p.tx.T = t
	p.rx.Init(p.rate, p.lineCarrier(), b, alpha, span, v32EqLen, v32Power)
	p.logf("%.3f baud", b)
}

// zyxSwitch goes to ZyX's rates: the remote is a ZyXEL. The symbol
// rate changes where the start-up has it.
//
//   - why: the remote's side, for the log.
func (p *v32Pump) zyxSwitch(why string) {
	p.zyx = true
	p.caps = p.offeredCaps()
	p.statDP(ZyX)
	p.logf("a ZyXEL %s: ZyX", why)
}

// statDP notes the modulation that came up when it is not the one that
// the pump started as: ZyX after the markers, V.32bis without them.
//
//   - id: the modulation.
func (p *v32Pump) statDP(id ID) {
	p.stats.ID = id
	p.name = dpNames[id]
}

// zmarkHeard counts the symbols of the remote's ZyXEL marker (both its
// lines, no AA or AC) and tells that it has been heard for zmarkSeen
// symbols.
//
//   - fromCaller: the caller's marker (1200 and 2400 Hz), not the
//     answerer's (1500 and 2100 Hz).
func (p *v32Pump) zmarkHeard(fromCaller bool) bool {
	on := p.z1500.On && p.z2100.On
	if fromCaller {
		on = p.z1200.On && p.z2400.On
	}
	if on && !p.aa.On && !p.ac.On {
		p.zseen++
	} else {
		p.zseen = 0
	}
	return p.zseen >= zmarkSeen
}

// zyxFrame makes the next ZyX frame of rate r: its 7N bits from the
// link layer (or ones), scrambled in their order, to the data bits of
// its 8 symbols.
//
//   - scr: the scrambler's register.
//   - tap: the scrambler's tap.
//   - r: the rate.
//   - ones: ones in place of the link layer's bits (B1).
//   - q: the 8 symbols' data bits for the trellis encoder.
func (p *v32Pump) zyxFrame(scr *uint32, tap int, r *v32Rate, ones bool, q *[dsp.ZyxFrame]int) {
	bits := p.frameBits[:r.frame.FrameBits()]
	if ones {
		for k := range bits {
			bits[k] = 1
		}
	} else {
		p.getBits(bits)
	}
	for k, b := range bits {
		bits[k] = byte(dsp.Scramble(scr, tap, int(b&1)))
	}
	r.frame.Encode(bits, q)
}

// bisWords tells that our rate words are V.32bis's: B4 and B8 set in
// all of them (Table 5/V.32bis). Not for V.32, and not to a V.32 peer.
func (p *v32Pump) bisWords() bool {
	return p.id != V32 && !p.noTCM &&
		(p.peerWord == 0 || p.peerWord&(rbB4|rbTCM) == rbB4|rbTCM)
}

// rateWord returns our rate word with the rates rates.
func (p *v32Pump) rateWord(rates uint16) uint16 {
	w := rbSync | rates
	if p.bisWords() {
		w |= rbB4 | rbTCM
	}
	return w
}

// offeredCaps returns the rates we offer: V.32's 9600 and 4800 alone,
// or all (16800 and 19200 for V.32terbo and ZyX only), within the
// limits of the configuration; the slowest rate at least.
func (p *v32Pump) offeredCaps() uint16 {
	var c uint16
	t := p.rates()
	for i := range t {
		r := &t[i]
		switch {
		case p.id == V32 && r.bps != 9600 && r.bps != 4800:
		case p.id != V32Terbo && !p.zyx && r.bits&rbTerbo != 0:
			// (the rates of V.32terbo only when +MS asks for them)
		case p.noTCM && r.bits&rbTCM != 0:
		case p.rateLimit() > 0 && r.bps > p.rateLimit():
		case p.cfg.MinRate > 0 && r.bps < p.cfg.MinRate:
		default:
			c |= r.bits
		}
	}
	if c == 0 {
		c = p.slowest().bits
	}
	return c
}

// qualityCaps returns the rates that our receiver can take, judged by
// the decision error on the training signal, for a remote whose rate
// word is w: without B8 in it (no trellis code), the uncoded rates
// alone.
func (p *v32Pump) qualityCaps(w uint16) uint16 {
	snr := p.trainSNR()
	var c uint16
	t := p.rates()
	for i := range t {
		r := &t[i]
		if snr >= r.minSNR && (r.uncoded() || w&rbTCM != 0) {
			c |= r.bits
		}
	}
	return p.caps & (c | p.slowest().bits)
}

// trainSNR returns the receiver's SNR in dB from its decision error.
func (p *v32Pump) trainSNR() float32 {
	return float32(-10 * math.Log10(float64(p.rxMSE+1e-6)))
}

// choose returns the best common rate of our capabilities and the
// remote's word w.
func (p *v32Pump) choose(w uint16) *v32Rate { return p.rateOfWord(w & p.qualityCaps(w)) }

// setTx starts the transmit signal m from its first symbol.
func (p *v32Pump) setTx(m int) {
	p.txm = m
	p.txSyms = 0
}

// abcdPoint returns training point k (A B C D: 0 to 3) and remembers it
// for the 4800 coding state that follows TRN.
func (p *v32Pump) abcdPoint(k int) dsp.Cplx {
	p.txLastABCD = k
	return dsp.V32ABCD[k]
}

// txBit returns the next data bit to send: from the link layer, or a
// one during B1.
func (p *v32Pump) txBit() int {
	if p.txSyms < p.txB1 {
		return 1
	}
	p.getBits(p.bits[:1])
	return int(p.bits[0] & 1)
}

// txWordSymbol returns one 4800 bit/s symbol: two scrambled bits,
// differentially coded. They are the next two bits of the rate word
// (MSB first), or with data two data bits.
//
//   - word: the rate word.
//   - data: send data bits, not the word.
func (p *v32Pump) txWordSymbol(word uint16, data bool) dsp.Cplx {
	var b [2]int
	for k := range b {
		var bit int
		if data {
			bit = p.txBit()
		} else {
			bit = int(word>>(15-p.txWordBit)) & 1
			p.txWordBit = (p.txWordBit + 1) & 15
		}
		b[k] = dsp.Scramble(&p.txScr, p.txScrTap, bit)
	}
	p.tx4800 = v32Enc4800[p.tx4800][b[0]|b[1]<<1]
	return dsp.V32Points4800[p.tx4800]
}

// txDataSymbol returns one data symbol at the transmit rate: nbits data
// bits, scrambled, through the trellis encoder (7200 and up).
func (p *v32Pump) txDataSymbol() dsp.Cplx {
	r := p.txRate
	if r.nbits == 2 {
		return p.txWordSymbol(0, true)
	}
	if r.uncoded() {
		// 9600 without the trellis code: Q1 Q2 the quadrant, Q3 Q4
		// the point in it.
		var b [4]int
		for k := range b {
			b[k] = dsp.Scramble(&p.txScr, p.txScrTap, p.txBit())
		}
		p.tx4800 = v32Enc4800[p.tx4800][b[0]|b[1]<<1]
		return r.points[p.tx4800*4+(b[2]<<1|b[3])]
	}
	if r.frame != nil {
		// ZyX 16800 to 7200: a frame of 8 symbols at a time.
		if p.txFpos == 0 {
			p.zyxFrame(&p.txScr, p.txScrTap, r, p.txSyms < p.txB1, &p.txFq)
		}
		q := p.txFq[p.txFpos]
		p.txFpos = (p.txFpos + 1) % dsp.ZyxFrame
		return r.points[p.txTrellis.Encode(q, r.nbits)]
	}
	bits := p.bits[:r.nbits]
	if p.txSyms < p.txB1 {
		for k := range bits {
			bits[k] = 1
		}
	} else {
		p.getBits(bits)
	}
	q := 0
	for k, b := range bits {
		q |= dsp.Scramble(&p.txScr, p.txScrTap, int(b&1)) << k
	}
	return r.points[p.txTrellis.Encode(q, r.nbits)]
}

// NextSymbol returns the next symbol of the current transmit signal
// (for the QamTx) and counts it.
func (p *v32Pump) NextSymbol() dsp.Cplx {
	var z dsp.Cplx
	switch p.txm {
	case txmAA:
		z = p.abcdPoint(0)
	case txmCC:
		z = p.abcdPoint(2)
	case txmAC:
		if p.txReverse {
			p.txReverse = false
		} else {
			p.txACPhase ^= 1
		}
		z = p.abcdPoint(2 * p.txACPhase)
	case txmZmarkC:
		z = p.abcdPoint(2 * (p.txSyms >> 1 & 1))
	case txmZmarkA:
		z = p.abcdPoint(2 * (p.txSyms >> 2 & 1))
	case txmS:
		z = p.abcdPoint(p.txSyms & 1)
	case txmSbar:
		z = p.abcdPoint(2 + p.txSyms&1)
	case txmTRN2:
		z = p.abcdPoint(2 * dsp.Scramble(&p.txScr, p.txScrTap, 1))
	case txmTRN4:
		b1 := dsp.Scramble(&p.txScr, p.txScrTap, 1)
		b2 := dsp.Scramble(&p.txScr, p.txScrTap, 1)
		z = p.abcdPoint(trnDibitABCD[b1<<1|b2])
		p.tx4800 = abcdTo4800[p.txLastABCD]
	case txmR, txmE:
		z = p.txWordSymbol(p.txWord, false)
	case txmData:
		z = p.txDataSymbol()
	}
	p.txSyms++
	return z
}

// rxReset sets the receiver back to waiting for S.
func (p *v32Pump) rxReset() {
	p.rx.Reset()
	p.rx.AgcHold = false
	p.agcFree = 0
	p.rxp = rxIdle
	p.runS = 0
	p.rxNBits = 0
	p.rxESeen = false
}

// b1Start starts the data receiver (E received): the remote sends B1,
// scrambled ones, for rxB1 symbols, from the register that our
// descrambler has now. Its trellis encoder's state is not known: all
// 32 are followed.
func (p *v32Pump) b1Start() {
	p.b1Scr = p.rxScr
	for i := range p.b1Enc {
		p.b1Enc[i] = dsp.TrellisEnc{Diff: i & 3, Conv: i >> 2}
		p.b1Err[i] = 0
	}
	p.b1Best = -1
	p.b1Syms = 0
	p.b1Out = p.rxB1
	p.rxFpos = 0
}

// b1Point returns, during B1, the point that the remote sent for the
// received z, once its encoder's state is known (the one of the 32
// nearest z over the first 8 symbols, if near enough). ok tells that d
// is that point.
//
//   - n: the data bits a symbol.
//   - z: the received point.
func (p *v32Pump) b1Point(n int, z dsp.Cplx) (d dsp.Cplx, ok bool) {
	pts := p.rxRateP.points
	if p.b1Syms >= p.rxB1 {
		return d, false
	}
	q := 0
	if f := p.rxRateP.frame; f != nil {
		if p.b1Syms%dsp.ZyxFrame == 0 {
			p.zyxFrame(&p.b1Scr, p.rxScrTap, p.rxRateP, true, &p.b1Fq)
		}
		q = p.b1Fq[p.b1Syms%dsp.ZyxFrame]
	} else {
		for k := range n {
			q |= dsp.Scramble(&p.b1Scr, p.rxScrTap, 1) << k
		}
	}
	p.b1Syms++
	if p.b1Best >= 0 {
		return pts[p.b1Enc[p.b1Best].Encode(q, n)], true
	}
	for i := range p.b1Enc {
		p.b1Err[i] += z.Sub(pts[p.b1Enc[i].Encode(q, n)]).Pow()
	}
	if p.b1Syms < 8 {
		return d, false
	}
	k := 0
	for i := 1; i < 32; i++ {
		if p.b1Err[i] < p.b1Err[k] {
			k = i
		}
	}
	// Not B1 (or not where we expect it): the decisions alone.
	if p.b1Err[k] > 8*0.05*v32Power {
		p.logf("no B1 (error %.3f)", p.b1Err[k]/(8*v32Power))
		p.b1Syms = p.rxB1
		return d, false
	}
	p.b1Best = k
	p.logf("B1 found, trellis state %d", k)
	return d, false
}

// rxWordBit takes one descrambled bit of the 4800 bit/s rate word
// stream. A new R word (seen twice in a row) sets evR and rWord; E on
// the same 16 bit boundaries, with one rate and a clean signal, sets
// evE and starts the data receiver at that rate.
func (p *v32Pump) rxWordBit(bit int) {
	p.rxBits = p.rxBits<<1 | uint32(bit&1)
	if p.rxNBits++; p.rxNBits < 32 {
		return
	}
	w := uint16(p.rxBits)
	if w&rbSync != rbSync {
		return
	}
	twice := w&rbHeader == 0 && uint16(p.rxBits>>16) == w
	switch {
	case twice && p.rxp == rxR && w == p.rxRWord:
		// E has to come on the same 16 bit boundaries as R: follow
		// them, a clock offset can slip a symbol.
		p.rxWordAlign = p.rxNBits & 15
	case twice && w != p.rxRWord:
		// 5.3.1/V.32: the sync bits twice; a cleardown has no rate.
		p.rxWordAlign = p.rxNBits & 15
		p.rxRWord = w
		p.rWord = w
		p.evR = true
		p.rxp = rxR
		p.logf("R word %04X, mse %.4f (%.1f dB)", w, p.rxMSE, p.trainSNR())
	case p.rxp == rxR && w&rbHeader == rbHeader && p.rxNBits&15 == p.rxWordAlign &&
		!p.rxESeen && p.rxMSE < 0.1:
		// One rate; B8, the trellis code, may come with 4800.
		r := p.rateOfWord(w)
		if r == nil || w&rbRates&^rbTCM != r.bits&^rbTCM {
			return
		}
		p.rxESeen = true
		p.rxRateP = r
		p.rxB1 = v32B1Syms
		if p.reneg != 0 {
			p.rxB1 = v32RnB1Syms
		}
		p.evE = true
		p.rxp = rxData
		// (The uncoded rates decide on their own points.)
		if !r.uncoded() {
			p.vit.Init(r.points, r.nbits)
		}
		p.lostMSE = r.lostLimit()
		p.lostSyms = 0
		// Trained: a slow timing loop (its jitter hurts the dense
		// constellations), and the gain held.
		p.rx.KtP = 0.004 * p.rx.Sps()
		p.rx.KtGi = 0.003
		p.rx.AgcHold = true
		p.logf("E word %04X, rx rate %d", w, r.bps)
	}
}

// nearestABCD returns the index (A B C D: 0 to 3) of the training point
// nearest to z.
func nearestABCD(z dsp.Cplx) int { return dsp.NearestPoint(dsp.V32ABCD[:], 4, z, 1) }

// rxSymbol takes one received symbol (rx.Z): S and S-bar detection,
// the training on the ABCD grid with the R and E words, or the data
// decisions, the adaption and the data bits to the link layer.
func (p *v32Pump) rxSymbol() {
	z := p.rx.Z
	// While we send our own training the line carries mostly our echo
	// (the echo canceller still learns): do not listen.
	if p.reneg == 0 && (p.txm == txmS || p.txm == txmSbar || p.txm == txmTRN2 || p.txm == txmTRN4) {
		p.runS = 0
		p.lastZ = z
		return
	}
	// The signal quality: the mean squared distance to the ABCD grid.
	if p.rxp != rxData {
		k := nearestABCD(z)
		p.rxMSE += 0.05 * (z.Sub(dsp.V32ABCD[k]).Pow()/v32Power - p.rxMSE)
	}
	if p.rxp != rxData && p.reneg == 0 {
		p.detectS(z)
	}
	switch p.rxp {
	case rxIdle, rxS:
		// The phase locked on the ABCD grid, no equalizer training on
		// the two tones of S.
		p.rx.Adapt(dsp.V32ABCD[nearestABCD(z)], 0, 0.05, 0)
	case rxTRN, rxR:
		p.rxTrain(z)
	case rxData:
		p.rxDataSymbol(z)
	}
	p.lastZ = z
}

// detectS finds S (steps of +-90 degrees with an alternating sign) and
// the first symbol of S-bar (C, which repeats the sign). S can start
// again at any time before data (a new training).
//
//   - z: the received point.
func (p *v32Pump) detectS(z dsp.Cplx) {
	st := z.MulConj(p.lastZ)
	a := dsp.Atan2f(st.Im, st.Re)
	sgn := -1
	if a > 0 {
		sgn = 1
	}
	if abs32(a) > 0.9 && abs32(a) < 2.2 && p.carrier.On {
		switch {
		case sgn != p.lastSgn:
			if p.runS++; p.runS >= 24 && p.rxp != rxS {
				// What was learned on silence or noise is of no
				// use: start again.
				if p.rxp != rxIdle {
					p.rx.Reset()
				}
				p.rxESeen = false
				p.rx.AgcHold = false
				p.rxp = rxS
				p.evS = true
				p.logf("S detected")
			}
		case p.rxp == rxS && p.runS >= 24:
			// S-bar: this symbol is C.
			p.rx.AlignPhase(dsp.V32ABCD[2])
			p.startWords(abcdTo4800[2])
			p.runS = 0
			p.logf("S-bar detected")
		default:
			p.runS = 0
		}
	} else {
		p.runS = 0
	}
	p.lastSgn = sgn
	// Noise can hide the step from S to S-bar: once S is clearly
	// over, go on with the training (all after it is differential).
	if p.rxp == rxS {
		if p.runS >= 24 {
			p.sMiss = 0
		} else if p.sMiss++; p.sMiss >= 24 {
			p.rxp = rxTRN
			p.rxNBits = 0
			p.rxRWord = 0
			p.logf("end of S")
		}
	}
}

// startWords starts the receiver of the rate words (training, looking
// for R).
//
//   - state: the 4800 coding state of the symbol before the words.
func (p *v32Pump) startWords(state int) {
	p.rxp = rxTRN
	p.rx4800 = state
	p.rxNBits = 0
	p.rxRWord = 0
}

// rxTrain trains on the ABCD grid and decodes the R and E words.
//
//   - z: the received point.
func (p *v32Pump) rxTrain(z dsp.Cplx) {
	k := nearestABCD(z)
	// No training on noise while the remote is silent.
	if p.rxMSE < 0.15 {
		// The line's phase jitter: the predictor from the scrambled
		// training on.
		if !p.rx.JitOn {
			p.rx.Jitter(true)
		}
		p.rx.Adapt(dsp.V32ABCD[k], 0.02, 0.05, 0.0005)
	} else {
		p.rx.Adapt(dsp.V32ABCD[k], 0.002, 0.05, 0)
	}
	// The 4800 bit/s decoding of the R and E words.
	q := p.decode4800(abcdTo4800[k])
	p.rxWordBit(dsp.Descramble(&p.rxScr, p.rxScrTap, q&1))
	p.rxWordBit(dsp.Descramble(&p.rxScr, p.rxScrTap, q>>1))
	if p.rxp == rxData {
		p.b1Start()
	}
}

// decode4800 returns the dibit of the differential code that goes to
// the 4800 coding state quad from the state before.
func (p *v32Pump) decode4800(quad int) int {
	q := 0
	for ; q < 4; q++ {
		if v32Enc4800[p.rx4800][q] == quad {
			break
		}
	}
	p.rx4800 = quad
	return q
}

// rxDataSymbol decides on one data symbol (the 4800 differential code,
// 9600 uncoded, or the Viterbi decoder), adapts the receiver and gives
// the descrambled bits to the link layer in data.
//
//   - z: the received point.
func (p *v32Pump) rxDataSymbol(z dsp.Cplx) {
	r := p.rxRateP
	n := r.nbits
	uncoded := r.uncoded()
	// The remote's renegotiation preamble (8.2/V.32bis): a caller's AA
	// (one training point again and again), an answerer's AC (two
	// opposite points in turn), at any of the four phases.
	preMu := float32(1)
	if p.preWatch() {
		a := nearestABCD(z)
		want := p.preK
		if p.caller {
			want = (p.preK + 2) & 3
		}
		on := z.Sub(dsp.V32ABCD[a]).Pow() < 0.1*v32Power && a == want
		if on {
			p.preRun++
		} else {
			p.preRun = 0
		}
		p.preK = a
		if p.preRun >= v32PreRun {
			// The rate signal follows: the 4800 bit/s coding from
			// this symbol.
			p.preRun = 0
			p.startWords(abcdTo4800[a])
			p.rxESeen = false
			p.evPre = true
			p.logf("renegotiation preamble")
			return
		}
		// No training on its first symbols: they are no data points.
		if p.preRun >= 4 {
			preMu = 0
		}
	}
	var k int
	if uncoded {
		k = dsp.NearestPoint(r.points, 1<<n, z, 1)
	} else {
		k = p.vit.Nearest(z)
	}
	d := r.points[k]
	b1 := false
	if !uncoded {
		var bd dsp.Cplx
		if bd, b1 = p.b1Point(n, z); b1 {
			d = bd
		}
	}
	// The gain held only while the level stays within 3 dB of data's:
	// through a burst of noise or a level step the AGC follows, and for
	// 100 ms after.
	if p.rx.Hold {
		// (the decisions on a drop are no data: no error, no AGC)
	} else if p.state == v32Data && p.dataPower > 0 {
		if p.rx.Power > 2*p.dataPower || p.rx.Power < 0.5*p.dataPower {
			p.rx.AgcHold = false
			p.agcFree = int(p.baud / 10)
		} else if p.agcFree > 0 {
			if p.agcFree--; p.agcFree == 0 {
				p.rx.AgcHold = true
			}
		}
	}
	if !p.rx.Hold {
		p.rxMSE += 0.01 * (z.Sub(d).Pow()/v32Power - p.rxMSE)
		if p.rxMSE > p.lostMSE {
			p.lostSyms++
		} else {
			p.lostSyms = 0
		}
	}
	// A line's phase jitter is for the predictor, not the loop.
	if !p.rx.JitOn {
		p.rx.Jitter(true)
	}
	mu := float32(0.004)
	if b1 {
		mu = 0.01
	}
	p.rx.Adapt(d, preMu*mu, preMu*0.02, preMu*0.0002)
	var q int
	if uncoded {
		// Q1 Q2 from the change of quadrant (Table 1/V.32), 9600's
		// Q3 Q4 from the point in it.
		quad := k
		if n == 4 {
			quad = k >> 2
		}
		q = p.decode4800(quad)
		if n == 4 {
			q |= (k>>1)&1<<2 | (k&1)<<3
		}
	} else {
		q, _ = p.vit.DecodeNearest()
	}
	if q < 0 {
		return
	}
	if r.frame != nil {
		p.rxFrame(r, q)
		return
	}
	bits := p.bits[:n]
	for k := range bits {
		bits[k] = byte(dsp.Descramble(&p.rxScr, p.rxScrTap, q>>k))
	}
	// In a renegotiation: the remote's data until its preamble, and
	// from its E.
	if p.state != v32Data && p.reneg == 0 {
		return
	}
	// B1 is ones: the decoder's first symbols may be wrong, and would
	// give the DTE a few octets of junk.
	if p.b1Out > 0 {
		p.b1Out--
		for k := range bits {
			bits[k] = 1
		}
	}
	p.putBits(bits)
}

// rxFrame takes the data bits of one symbol of ZyX 16800 to 7200; at
// the 8th symbol of the frame it gives the frame's 7N bits to the link
// layer, descrambled.
//
//   - r: the receive rate.
//   - q: the symbol's data bits from the Viterbi decoder.
func (p *v32Pump) rxFrame(r *v32Rate, q int) {
	p.rxFq[p.rxFpos] = q
	if p.rxFpos++; p.rxFpos < dsp.ZyxFrame {
		return
	}
	p.rxFpos = 0
	bits := p.frameBits[:r.frame.FrameBits()]
	if !r.frame.Decode(&p.rxFq, bits) {
		p.logf("ZyX frame: its rings are no row")
	}
	for k, b := range bits {
		bits[k] = byte(dsp.Descramble(&p.rxScr, p.rxScrTap, int(b)))
	}
	if p.state == v32Data || p.reneg != 0 {
		p.putBits(bits)
	}
}

// preWatch tells that the remote's renegotiation preamble is watched
// for in its data (not V.32's, which has none).
func (p *v32Pump) preWatch() bool {
	return p.id != V32 && p.rxp == rxData && (p.state == v32Data || p.reneg == 1)
}

// remoteRetrain tells that the remote retrains (5.5/V.32): AA alone
// from a caller, AC alone from an answerer, for more than 128 symbols.
func (p *v32Pump) remoteRetrain() bool {
	t, o := &p.aa, &p.ac
	if p.caller {
		t, o = &p.ac, &p.aa
	}
	return t.On && !o.On && float32(t.OnCount) > float32(p.rate)*128/p.baud
}

// rxSample takes one received sample: the echo canceller, the tone
// trackers (AA and AC with their reversals, V.22's unscrambled ones,
// 2100 Hz, the FSK marks), the QAM receiver and the carrier detector.
func (p *v32Pump) rxSample(x float32) {
	x = p.ec.Run(p.lastTx, x, p.ecMu)
	if p.fec != nil {
		x = p.farEcho(x)
	}
	if p.ac.Run(x, p.rx.Power, p.rate) && p.caller {
		p.evRev = true
	}
	if p.aa.Run(x, p.rx.Power, p.rate) && !p.caller {
		p.evRev = true
	}
	// Only the caller's AA state with automode reads these.
	fbTones := p.automode && p.state != v32Data
	if fbTones {
		p.usb1.Run(x, p.rx.Power, p.rate)
		p.ans2100.Run(x, p.rx.Power, p.rate)
	}
	if p.zlisten {
		for _, t := range []*dsp.ToneTrk{&p.z1200, &p.z2400, &p.z1500, &p.z2100} {
			t.Run(x, p.rx.Power, p.rate)
		}
	}
	if p.caller && p.automode {
		p.v21m.Run(x, p.rx.Power, p.rate)
		p.v23m.Run(x, p.rx.Power, p.rate)
	}
	p.evAC = p.ac.On
	p.evAA = p.aa.On
	// V.22's unscrambled ones (2250 Hz), not the 2100 Hz answer tone.
	p.evUSB1 = fbTones && p.usb1.On && !p.ac.On && p.usb1.LP2.Pow() > 4*p.ans2100.LP2.Pow()

	// A short drop in data holds the receiver.
	p.rx.Hold = p.drop.Run(x, p.rate, p.state == v32Data)
	if p.rx.Sample(x) {
		p.rxSymbol()
	}
	switch p.carrier.Run(p.rx.Power) {
	case 1:
		// The receiver from its start if it waits for S.
		if p.rxp == rxIdle {
			p.rx.Reset()
		}
	case -1:
		// Back to waiting for S, but in data (S10 times the loss).
		if p.rxp != rxData {
			p.rxReset()
		}
	}
	p.carrierTick(p.carrier.On)
}

// startWord starts the transmit signal m (txmR or txmE) with the word w
// from its first bit.
func (p *v32Pump) startWord(m int, w uint16) {
	p.txWord = w
	p.txWordBit = 0
	p.setTx(m)
}

// connect goes to data. It returns Connect, or OK after a retrain or a
// renegotiation (the link goes on).
func (p *v32Pump) connect() Status {
	p.setState(v32Data)
	p.dataPower = p.rx.Power
	p.preRun = 0
	p.evPre = false
	if !p.retraining {
		return p.connectAt(p.txRate.bps, p.rxRateP.bps)
	}
	p.setRates(p.txRate.bps, p.rxRateP.bps)
	p.retraining = false
	if p.reneg != 0 {
		p.logf("renegotiated, %d/%d", p.txRate.bps, p.rxRateP.bps)
		// The tones of S gone: data's own band near 1800 Hz keeps a
		// tracker on once on.
		for _, t := range []*dsp.ToneTrk{&p.aa, &p.ac} {
			t.On, t.OnCount = false, 0
		}
	} else {
		p.logf("retrained, %d/%d", p.txRate.bps, p.rxRateP.bps)
	}
	p.reneg = 0
	return OK
}

// retrain starts a retrain (5.5/V.32): the start-up again from AA (the
// caller) or AC (the answerer). The other modem answers the same way
// when it hears the signal.
//
//   - remote: the other modem started it.
func (p *v32Pump) retrain(remote bool) {
	p.retrains++
	p.statRetrain(remote)
	p.logf("retrain %d (remote %v)", p.retrains, remote)
	p.retraining = true
	p.reneg = 0
	p.automode = false
	p.caps = p.offeredCaps()
	// ZyX: AA, AC and CC at 2400 baud again.
	p.setBaud(v32Baud)
	p.rxReset()
	p.evRev, p.evR, p.evE, p.evS, p.evPre = false, false, false, false, false
	p.caRev = false
	p.ntSyms = 0
	p.timeout = p.total + p.ms(15000)
	p.txSyms = 0
	if p.caller {
		p.setState(v32CAA)
		p.setTx(txmAA)
	} else {
		p.setState(v32AAC)
		p.txACPhase = 1 // A first
		p.setTx(txmAC)
	}
}

// renegotiate starts a rate renegotiation (8/V.32bis): the remote's
// (its preamble heard in data) or ours. The equalizer and the echo
// canceller stay as they are. It ends in a retrain if it is not over in
// 3 s.
//
//   - remote: the other modem started it.
func (p *v32Pump) renegotiate(remote bool) {
	if !remote {
		p.renegs++
		p.statReneg(false)
		p.logf("rate renegotiation %d (ours)", p.renegs)
	}
	p.retraining = true
	p.reneg = 1
	if remote {
		p.reneg = 2
	}
	p.caps = p.offeredCaps()
	p.evR, p.evE, p.evS = false, false, false
	p.rnWord = 0
	p.rnGotR = false
	p.renegEnd = p.total + p.ms(3000)
	p.timeout = p.total + p.ms(15000)
	if remote {
		p.setState(v32RnWaitR4)
	} else {
		p.preamble()
	}
}

// preamble starts our renegotiation preamble: AA for 56 symbols and CC
// for 8 (the caller), or AC for 56 and CA for 8 (the answerer).
func (p *v32Pump) preamble() {
	p.setState(v32RnPre)
	if p.caller {
		p.setTx(txmAA)
		return
	}
	p.txACPhase = 1 // A first
	p.txReverse = false
	p.setTx(txmAC)
}

// fallbackTo hands over to the pump id. An answerer's answer tone is
// marked as sent.
func (p *v32Pump) fallbackTo(id ID) Status {
	p.logf("remote is not V.32, falling back to %v", id)
	return p.handOver(id, !p.caller)
}

// startTraining starts S S-bar TRN.
func (p *v32Pump) startTraining(s int) {
	p.setState(s)
	p.setTx(txmS)
	p.evS = false
}

// handshake runs once a transmitted symbol, before the symbol is made,
// and on each sample of silence and of the answer tone.
func (p *v32Pump) handshake() Status {
	sym := p.txSyms
	switch p.state {
	case v32ASilence:
		if p.count >= p.ms(ansSilenceMs) {
			p.setState(v32AANS)
			p.setTx(txmANS)
		}
	case v32AANS:
		if p.count >= p.ms(ansToneMs) {
			p.setState(v32AGap)
			p.setTx(txmSilence)
		}
	case v32AGap:
		if p.count >= p.ms(ansGapMs) {
			p.setState(v32AAC)
			p.txACPhase = 1 // A first
			p.setTx(txmAC)
		}
	case v32AAC:
		// AC for an even number of symbols, 128 at least, until AA is
		// heard for 64 symbols (5.4.2/V.32).
		if sym >= 128 && p.txACPhase == 1 && p.evAA && p.aa.OnCount*v32Baud >= p.rate*64 {
			p.setState(v32ACA)
			p.txReverse = true
			p.evRev = false
		} else if p.automode && p.count >= p.ms(3000) {
			return p.fallbackTo(V22bis)
		}
	case v32ACA:
		// The caller answers with CC; our AC again 64 symbols after
		// its reversal arrives (6.2/V.32bis).
		switch {
		case p.evRev && !p.caRev:
			p.evRev = false
			p.caRev = true
			p.txSyms = 0
		case p.caRev && sym >= v32TurnSyms && p.txACPhase == 0:
			p.caRev = false
			p.setState(v32AAC2)
			p.txReverse = true
			p.txSyms = 0
		case p.count >= p.ms(2000):
			p.logf("no CC")
			return Error
		}
	case v32AAC2:
		// AC after CC's reversal until the caller's tone drops, 64
		// symbols at least and 1024 at most.
		if (sym >= 64 && !p.aa.On) || sym >= 1024 {
			p.setState(v32AQuiet)
			p.setTx(txmSilence)
			// ZyX: the training and data at zyxBaud; else (V.32bis, or
			// ZyX by the markers) a ZyXEL caller's marker heard in the
			// quiet.
			if p.zyx && !p.zpeer {
				p.setBaud(zyxBaud)
			} else if p.id == V32bis || p.id == ZyX {
				p.zlisten = true
				p.zseen = 0
			}
		}
	case v32AQuiet:
		return p.answererQuiet(sym)
	case v32AZmark:
		// Our marker, then the quiet before S at ZyX's rate.
		if sym >= zmarkSyms {
			p.setState(v32AQuiet)
			p.setTx(txmSilence)
			p.setBaud(zyxBaud)
		}
	case v32ATrain1, v32ATrain2, v32CTrain:
		p.train(sym)
	case v32AR1:
		// R1 until the caller starts its training.
		if p.evS && p.txWordBit == 0 {
			p.setState(v32AWaitR2)
			p.setTx(txmSilence)
			p.evR = false
		}
	case v32AWaitR2:
		if p.evR {
			p.evR = false
			p.peerWord = p.rWord
			r := p.choose(p.rWord)
			// R2 calls for a cleardown, or no rate of it suits us:
			// R3 calls for one (5.4.2/V.32).
			p.clearing = r == nil || v32Cleardown(p.rWord)
			if p.clearing {
				p.logf("no common rate in %04X: cleardown", p.rWord)
			} else {
				p.txRate = r
			}
			p.setState(v32ATrain2)
			p.setTx(txmS)
		}
	case v32AR3:
		// A cleardown: R3 for 64 symbols at least, then the line is
		// cleared.
		if p.clearing {
			if sym >= 64 && p.txWordBit == 0 {
				return Error
			}
			break
		}
		if p.evE && p.txWordBit == 0 {
			p.setState(v32AE)
			p.startWord(txmE, p.rateWord(p.txRate.bits)|rbHeader)
		}
	case v32RnWaitR4, v32RnPre, v32RnR:
		return p.renegotiation(sym)
	case v32RnE, v32AE, v32CE:
		if p.state == v32RnE && p.total >= p.renegEnd {
			p.retrain(false)
			break
		}
		if p.txm == txmE && sym >= 8 {
			p.setTx(txmData)
			p.txB1 = v32B1Syms
			if p.reneg != 0 {
				p.txB1 = v32RnB1Syms
			}
			p.txTrellis = dsp.TrellisEnc{}
			p.txFpos = 0
		}
		if p.txm == txmData && p.rxp == rxData {
			return p.connect()
		}
	case v32CAA:
		return p.callerAA()
	case v32CAADelay:
		// CC goes out 64 symbols after the reversal arrives
		// (6.1/V.32bis). The answerer measures the round trip delay
		// from this.
		if sym >= v32TurnSyms {
			p.setState(v32CCC)
			p.setTx(txmCC)
			p.evRev = false
		}
	case v32CCC:
		if p.evRev {
			// NT (5.4.1): from our reversal to the answerer's, less
			// its 64 symbols.
			p.ntSyms = max(sym-64, 0)
			p.setState(v32CWaitR1)
			p.setTx(txmSilence)
			// ZyX: the training and data at zyxBaud, NT in its
			// symbols; by the markers (S115 1): ours, and the
			// answerer's decides.
			if p.zpeer {
				p.setState(v32CZmark)
				p.setTx(txmZmarkC)
				p.zlisten = true
				p.zseen = 0
			} else if p.zyx {
				p.ntSyms = p.ntSyms * 8 / 7
				p.setBaud(zyxBaud)
			}
			p.evR = false
		} else if p.count >= p.ms(2000) {
			p.logf("no AC after CC")
			return Error
		}
	case v32CZmark, v32CWaitR1:
		// (S115 1) The answerer's marker: ZyX; its R1 first: V.32bis.
		if p.zlisten && p.zmarkHeard(false) {
			p.zlisten = false
			p.zyxSwitch("answerer")
			p.ntSyms = p.ntSyms * 8 / 7
			p.setBaud(zyxBaud)
			p.evR = false
		}
		if p.state == v32CZmark {
			if sym >= zmarkSyms {
				p.setState(v32CWaitR1)
				p.setTx(txmSilence)
			}
			break
		}
		if p.evR && p.zlisten {
			p.zlisten = false
			p.statDP(V32bis)
		}
		if p.evR {
			p.evR = false
			p.peerWord = p.rWord
			p.r2Caps = p.qualityCaps(p.rWord)
			p.logf("rates we can receive: %04X", p.r2Caps)
			p.setState(v32CTrain)
			p.setTx(txmS)
		}
	case v32CR2:
		return p.callerR2()
	case v32Data:
		p.dataMode()
	}
	return OK
}

// answererQuiet runs the answerer's quiet before its training. With
// the markers listened for, it waits for a ZyXEL caller's marker: ZyX
// with S115 1 (our marker in answer), V.32bis without.
//
//   - sym: the symbols of the quiet so far.
func (p *v32Pump) answererQuiet(sym int) Status {
	if p.zlisten {
		heard := p.zmarkHeard(true)
		wait := 16
		if p.zpeer {
			wait = 96
		}
		switch {
		case heard:
			p.zlisten = false
			p.logf("a ZyXEL caller's marker (S115 %v)", p.zpeer)
			if p.zpeer {
				p.zyxSwitch("caller")
				p.setState(v32AZmark)
				p.setTx(txmZmarkA)
				return OK
			}
		case sym < wait || ((p.z1200.On || p.z2400.On) && sym < 256):
			// (its lines may be coming: with S115 0 the quiet is
			// V.32's own, unless they are on)
			return OK
		default:
			p.zlisten = false
		}
	}
	if sym >= 16 {
		if p.zpeer && !p.zyx {
			p.statDP(V32bis)
		}
		p.startTraining(v32ATrain1)
	}
	return OK
}

// train sends S, S-bar and TRN, then the first rate word. Our echo
// canceller learns while the remote is silent.
//
//   - sym: the symbols sent in the current signal.
func (p *v32Pump) train(sym int) {
	// The caller's S is NT longer than 256 symbols (5.4.1), NT to the
	// next even number: S-bar's C has to follow a B.
	sLen := 256
	if p.state == v32CTrain {
		sLen += (p.ntSyms + 1) &^ 1
	}
	switch {
	case p.txm == txmS && sym >= sLen:
		p.setTx(txmSbar)
	case p.txm == txmSbar && sym >= 16:
		p.setTx(txmTRN2)
		if p.state != v32ATrain2 {
			p.ecMu = 0.05
		}
		// TRN starts from a fixed scrambler state, as the C++ modem
		// (and the library it follows) sends it.
		p.txScr = 0x0FF800
		if p.caller {
			p.txScr = 0x673800
		}
	case p.txm == txmTRN2 && sym >= 256:
		p.setTx(txmTRN4)
		p.txScr = 0x683C9F
		if p.caller {
			p.txScr = 0x221837
		}
		if p.state != v32ATrain2 {
			p.ecMu = 0.05
		}
	case p.txm == txmTRN4 && sym >= v32TrnLen:
		if p.ecMu > 0 {
			// With a far echo, judge on what both cancellers left:
			// the far echo stays in the output of ours.
			var erle float32
			if p.fec != nil && p.fec.FarOn {
				erle = p.ec.JudgeOut(p.fec.PwErr)
			} else {
				erle = p.ec.Judge()
			}
			p.logf("echo canceller took %.1f dB away (off %v)", erle, p.ec.Off())
		}
		p.ecMu = 0
		switch p.state {
		case v32ATrain1:
			p.setState(v32AR1)
			p.startWord(txmR, p.rateWord(p.caps))
		case v32ATrain2:
			p.setState(v32AR3)
			// A cleardown: no rate.
			if p.clearing {
				p.startWord(txmR, p.rateWord(0))
			} else {
				p.startWord(txmR, p.rateWord(p.txRate.bits))
			}
			p.evE = false
		default:
			p.setState(v32CR2)
			p.startWord(txmR, p.rateWord(p.rWord&p.r2Caps))
			p.evR = false
			p.evS = false
		}
	}
}

// callerAA sends AA until the answerer's AC turns to CA. With automode
// it falls back on V.22's unscrambled ones or on an FSK answerer's
// mark.
func (p *v32Pump) callerAA() Status {
	switch {
	case p.evRev && p.evAC:
		p.evRev = false
		p.setState(v32CAADelay)
		p.txSyms = 0
	case p.automode && p.evUSB1 && p.usb1.OnCount > p.ms(100):
		return p.fallbackTo(V22bis)
	case p.automode && p.v21m.OnCount > p.ms(300):
		return p.fallbackTo(V21)
	case p.automode && !p.ans2100.On && p.v23m.OnCount > p.ms(300):
		return p.fallbackTo(V23)
	}
	return OK
}

// callerR2 sends R2 until R3 arrives, then E.
func (p *v32Pump) callerR2() Status {
	if p.evR && v32Cleardown(p.rWord) {
		// R3 calls for a cleardown (5.4.1/V.32).
		p.logf("R word %04X: cleardown", p.rWord)
		return Error
	}
	if !p.evR || p.txWordBit != 0 {
		return OK
	}
	p.evR = false
	// Among the rates that our R2 offered: the answerer chose from R2.
	r := p.rateOfWord(p.rWord & p.r2Caps)
	// R1 again, until the answerer's second training; after it R3,
	// which may name all the common rates: the fastest of them.
	if r == nil || (!p.evS && p.rWord&rbRates&^rbTCM != r.bits&^rbTCM) {
		return OK
	}
	p.txRate = r
	p.setState(v32CE)
	p.startWord(txmE, p.rateWord(r.bits)|rbHeader)
	return OK
}

// renegotiation runs the states of a rate renegotiation before E.
//
//   - sym: the symbols sent in the current signal.
func (p *v32Pump) renegotiation(sym int) Status {
	if p.remoteRetrain() {
		p.retrain(true)
		return OK
	}
	if p.total >= p.renegEnd {
		p.retrain(false)
		return OK
	}
	switch p.state {
	case v32RnWaitR4:
		// The responder (8.2/V.32bis): data until R4 is in, then our
		// preamble.
		if p.evR {
			p.evR = false
			p.renegs++
			p.statReneg(true)
			p.logf("rate renegotiation %d (remote)", p.renegs)
			p.preamble()
		}
	case v32RnPre:
		switch {
		case p.txm == txmAA && sym >= 56:
			p.setTx(txmCC)
		case p.txm == txmAC && sym == 56:
			// CA: the next symbol repeats this one.
			p.txReverse = true
		case (p.txm == txmCC && sym >= 8) || (p.txm == txmAC && sym >= 64):
			// R4 or R5: the rates we can take now, the scrambler
			// from zeros, the differential code from the preamble's
			// last symbol (8/V.32bis).
			p.rnWord = p.rateWord(p.qualityCaps(p.peerWord))
			for _, t := range p.rates() {
				if p.reneg == 1 && p.renegTo > 0 && t.bps > p.renegTo {
					p.rnWord &^= t.bits &^ rbTCM
				}
			}
			p.logf("R%d %04X", 3+p.reneg, p.rnWord)
			p.txScr = 0
			p.tx4800 = abcdTo4800[p.txLastABCD]
			p.setState(v32RnR)
			p.startWord(txmR, p.rnWord)
			p.evE = false
		}
	case v32RnR:
		// The initiator's R5 (or the remote's own R4).
		if p.reneg == 1 && p.evR {
			p.evR = false
			p.rnGotR = true
		}
		// E after 64 symbols of R4 or R5 at least, at the end of a
		// word: the fastest rate of R4 and R5.
		if p.txWordBit != 0 || sym < 64 || (p.reneg == 1 && !p.rnGotR) {
			break
		}
		r := p.rateOfWord(p.rWord & p.rnWord)
		if r == nil {
			p.logf("no common rate in %04X", p.rWord)
			p.retrain(false)
			break
		}
		p.txRate = r
		p.setState(v32RnE)
		p.startWord(txmE, p.rateWord(r.bits)|rbHeader)
	}
	return OK
}

// dataMode watches the data: the remote's renegotiation or retrain,
// our own tests, a lost equalization, and the SNR for the statistics.
func (p *v32Pump) dataMode() {
	switch {
	case p.evPre:
		p.evPre = false
		p.renegotiate(true)
	case p.remoteRetrain():
		p.retrain(true)
	case p.retrainAt > 0 && p.count >= p.retrainAt && p.retrains == 0:
		p.retrain(false)
	case p.renegAt > 0 && p.count >= p.renegAt && p.renegs == 0:
		p.renegotiate(false)
	case p.rt.LinkReq > 0:
		// The modem's retrain (1) or rate renegotiation (2: ATO3,
		// MNP 10's rate shifts), at the rates its limits allow now.
		// (V.32 has no renegotiation.)
		q := p.rt.LinkReq
		p.rt.LinkReq = 0
		if q == 2 && p.id != V32 {
			p.renegotiate(false)
		} else {
			p.retrain(false)
		}
	case float32(p.lostSyms) >= 2*p.baud && p.rx.Power > 0.5*p.dataPower && !p.lostOff:
		// Our receiver has lost its equalization (5.5/V.32): its
		// error past its rate's limit for 2 s, the far end's signal
		// still there.
		p.logf("equalization lost (mse %.4f)", p.rxMSE)
		p.lostSyms = 0
		p.retrain(false)
	case p.rx.Power > 0.5*p.dataPower:
		p.snr = p.trainSNR()
		p.statLineBoth(p.baud, p.lineCarrier())
		p.statQam(&p.rx, p.baud)
	}
}

// sample takes one received sample and returns the sample to send. The
// handshake runs at the symbol boundaries, and on each sample of
// silence and of the answer tone.
func (p *v32Pump) sample(x float32) (float32, Status) {
	r := OK
	if p.txm != txmANS && p.tx.T+1/p.tx.Sps() >= 1 {
		r = p.handshake()
	} else if p.txm == txmANS || p.txm == txmSilence {
		r = p.handshake()
	}
	if r == ChangeDP || r == Error {
		return 0, r
	}
	var y float32
	if p.txm == txmANS {
		y = dsp.TxAmplitude * p.ans.Next()
	} else {
		y = p.tx.Sample(p)
	}
	p.lastTx = y
	p.rxSample(x)
	return y, r
}
