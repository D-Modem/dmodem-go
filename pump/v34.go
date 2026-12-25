// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
	"github.com/D-Modem/dmodem-go/vcvm"
)

// The V.34 pump, as dsp/dp_v34.cpp of the C++ modem: V.8, then the V.34
// start-up and data mode when both modems have V.34, else a hand-over to
// the modulation that V.8 agreed on. It runs at 9600 Hz, through sample
// rate converters on an 8000 Hz line.
//
// This part of the port has V.8 and full-duplex V.34: the start-up, the
// data mode, the echo canceller, retrains, rate renegotiation and the
// cleardown; and half-duplex V.34 for fax (v34hdx.go). V.8 agrees on
// V.34 when both modems have it, else on V.32bis or a slower
// modulation.

// The states of the V.34 pump that are ported.
const (
	// V.8 answerer
	v8aSilence = iota
	v8aAnsam
	v8aJM
	v8aGap
	// V.8 caller
	v8cAnsWait // (the call progress of the C++ modem: an answer tone)
	v8cListen  // is the answer tone ANSam?
	v8cWait
	v8cCM
	v8cCJ
	v8cGap
	// V.92's quick connect, the digital modem (qc.go): QCA1d, silence,
	// QTS and ANSpcm until TONEq, TONEq until it ends, silence
	qcaQca1d
	qcaGap
	qcaAnspcm
	qcaToneq
	qcaGap2
	// V.92's quick connect, the analogue modem calling (qc.go): QC1a
	// ahead of CM; after the digital modem's QCA1d silence until its
	// ANSpcm, TONEq until ANSpcm ends, 75 ms, phase 2
	qccQC1a
	qccWait
	qccToneq
	qccGap
	// phase 2 answerer (11.2/V.34): INFO0a, A, A-bar on INFO0c, A
	// (40 ms after B-bar), L1, L2, A, A-bar, silence, A (once the
	// caller's L2 is in), INFO1a (on INFO1c), silence
	p2aInfo0
	p2aA
	p2aABar
	p2aABar40
	p2aA10
	p2aL1
	p2aL2
	p2aA50
	p2aABar10
	p2aSilence
	p2aA2
	p2aInfo1
	p2aS240 // V.92 short phase 2 (analogue modem): our reversal 40 ms after B's
	p2aS210 // and 10 ms after it on the line, INFO1a
	// phase 2 caller: INFO0c, B, B-bar (40 ms after A-bar), silence,
	// B (once the answerer's L2 is in), B-bar 40 ms after A-bar, L1,
	// L2, B (two symbols), INFO1c, silence
	p2cInfo0
	p2cB
	p2cB40
	p2cBBar10
	p2cSilence
	p2cB2
	p2cB240
	p2cBBar210
	p2cL1
	p2cL2
	p2cB3
	p2cInfo1
	p2cWaitInfo1
	// phase 3 answerer (11.3/V.34): silence, S, S-bar, PP, TRN, J
	// until the caller's S, silence until its J; phase 4: S, S-bar,
	// TRN, then MP and E
	p3aSilence
	p3aS
	p3aSBar
	p3aPP
	p3aTRN
	p3aJ
	p3aWait
	p4aS
	p4aSBar
	p4aTRN
	// phase 3 caller: the answerer's training, then S, S-bar, PP, TRN,
	// J until the answerer's S; phase 4: J', TRN, then MP and E
	p3cWait
	p3cS
	p3cSBar
	p3cPP
	p3cTRN
	p3cJ
	p4cTRN
	// phase 4, both: MP and MP' until the remote's, then E
	p4MP
	p4E
	v34Data
	// a rate renegotiation: S, S-bar, TRN, then p4MP and p4E
	rnS
	rnSBar
	rnTRN
	// a retrain: silence, then phase 2 from tone A or B
	rtSilence
	// The V.90 digital modem (v90.go), phase 3: Ja, then a pause; Sd,
	// Sd-bar, TRN1d; Jd until the remote's S; Jd' and the DIL until its
	// next S-bar. Phase 4: Ri until CPt; TRN2d, MP, MP', Ed, B1d.
	p3dWaitJa
	p3dPause
	p3dSd
	p3dJd
	p3dJdp
	p3dDilEnd
	p4dStart
	p4dRi
	p4dTrain
	// V.92 modem-on-hold (moh.go): our answer to the remote's MH
	// sequence, repeated; our MHreq until its answer; the remote on
	// hold; back from the hold (its ANSam, then V.8 as the call modem)
	mohResp
	mohReq
	mohHeld
	mohBackState
	// V.92's PCM upstream (v92.go): phases 3 and 4 and the data mode
	// in v34.V92Up, on the 8000 Hz samples
	v92Run
	// V.91 (v91.go): the start-up and the data mode in v34.V91, on the
	// 8000 Hz samples
	v91Run
	// The V.90 analogue modem (v90a.go), phase 3: silence, S, S-bar,
	// PP, TRN, Ja until the digital modem's Sd-bar; silence until its
	// Jd; S until its Jd'; S-bar; silence through its DIL; S, S-bar.
	// Phase 4: CPt until its Ri-bar, SCR until its TRN2d, CP, CP', E.
	// The data mode, and a renegotiation's S and S-bar.
	p3vSilence
	p3vS
	p3vSBar
	p3vPP
	p3vTRN
	p3vJa
	p3vWaitJd
	p3vS2
	p3vSBar2
	p3vDil
	p3vS3
	p3vSBar3
	p4vCPt
	p4vSCR
	p4vCP
	p4vCPAck
	p4vE
	v90aData
	v90aRnS
	v90aRnSBar
	// V.92's PCM upstream as the analogue modem (v92a.go), phase 3:
	// silence; Ru to Ja until the digital modem's Sd-bar; silence until
	// its Jd; Su until its Jp; Su-bar and TRN1u through its DIL; CPt
	// until its Ri; E1u. Phase 4: TRN2u, the sequences, E2u and B1u;
	// a renegotiation's Ru; a fast parameter exchange's sequences and
	// FB1u.
	p3uSilence
	p3uJa
	p3uWaitJd
	p3uSu
	p3uTrn1
	p3uCPt
	p3uE1u
	p4uTrn2
	p4uSeq
	p4uData
	p4uRn
	p4uFSeq
	p4uFData
	// K56flex's phase 1 before V.8 (k56v8bis.go), the digital modem
	// answering: CRe (or MRe), until the caller's CRd, our CL until its
	// MS, a gap, ACK(1)
	k8CRe
	k8CRd
	k8CL
	k8AckGap
	k8Ack
	// and the analogue modem calling: the digital modem's CRe until it
	// ends, CRd, its CL, our MS, its ACK(1), its ANSam
	kc8MRe
	kc8CRd
	kc8CL
	kc8MS
	kc8Ack
	kc8Ans
	// K56flex's digital modem, phases 3 and 4 (k56.go): our training to
	// Js and the silence until the caller's J; R, TRN2A, MARK and TRN2B
	// until its MP; MP, MP', E and B1; the data mode
	k3Train
	k3Trn2
	k4MP
	k4Data
	// K56flex's analogue modem, phases 3 and 4: silence until the
	// digital modem's Js; S, S-bar, PP, TRN, J until its TRN2A; J' and
	// TRN; MP until its MP'; E; the data mode; a renegotiation's S,
	// S-bar and TRN (then kc4MP and kc4E)
	kc3Wait
	kc3S
	kc3SBar
	kc3PP
	kc3TRN
	kc3J
	kc4TRN
	kc4MP
	kc4E
	kc4Data
	kc5S
	kc5SBar
	kc5TRN
	// x2's server (x2.go): silence after L1 until the client's marker;
	// phases 3 and 4: silence until its J; the preamble and TRN until
	// its phase 4; 09B0, ones, the alignment and frames of ones until
	// its MP; our record until its E; the data
	p2aX2Mark
	x3Wait
	x3Train
	x3Seq
	x4Rec
	x4Data
	// and its client: our tone and marker after the server's L1;
	// silence, S, S-bar, PP, TRN, J until its preamble, silence until
	// its J words; S, S-bar, TRN, our MP until its record, MP', E until
	// its start; the data; our renegotiation's S, S-bar, TRN, MP, E
	xc2Mark
	xc3Wait
	xc3S
	xc3SBar
	xc3PP
	xc3TRN
	xc3J
	xc3Quiet
	xc4S
	xc4SBar
	xc4TRN
	xc4MP
	xc4E
	xc4Data
	xc5S
	xc5SBar
	xc5TRN
	xc5MP
	xc5E
	// symmetric x2 (x2.go) on the 8000 Hz line's octets, from the end
	// of phase 2's tones
	x2sRun
	// Half-duplex (clause 12/V.34), the last states: phase 2 of the
	// source (its tone, a reversal 40 ms after the recipient's, L1,
	// L2, its tone until INFOh) and of the recipient (its tone, a
	// reversal, silence through L1 and L2, its tone, INFOh)
	p2hSTone
	p2hS40
	p2hSRev
	p2hSL1
	p2hSL2
	p2hSInfoh
	p2hRTone
	p2hRRev
	p2hRProbe
	p2hRTone2
	p2hR25
	p2hRInfoh
	// phase 3: the source's silence, S, S-bar, PP, TRN, silence; the
	// recipient trains
	p3hSilence
	p3hS
	p3hSBar
	p3hPP
	p3hTRN
	p3hEnd
	p3hRTrain
	p3hREnd
	// the control channel
	cchWait   // the recipient, silent: the source's PPh or Sh
	cchStart  // PPh, ALT, MPh until the remote's is in, E
	cchResync // Sh, S-bar h, ALT, E
	cchData   // its data both ways
	cchOff    // the source: 4 T of ones, then silence
	// the primary channel: the source's gap, S, S-bar, PP, data, ones,
	// silence; the recipient takes the source's S to the end of its
	// data
	priGap
	priS
	priSBar
	priPP
	priData
	priOnes
	priEnd
	priRWait
)

// The transmitter's modes.
const (
	v34TxSilence = iota
	v34TxAnsam
	v34TxFsk
	v34TxCC      // the control channel
	v34TxProbe   // L1 and L2
	v34TxPrimary // the primary channel
	v34TxHcc     // the half-duplex control channel
	v34TxK8      // K56flex's V.8bis tones
)

// The time limits of V.8, in ms.
const (
	v8AnsWaitMs = 200  // the answerer's silence before ANSam (8.2/V.8)
	v8CMWaitMs  = 5000 // the answerer waits this long for a CM
	v8JMWaitMs  = 5000 // the caller waits this long for a JM
	// v8JMWaitVARCMs is the wait for a JM when the CM has V.ARC's
	// block: a CM and a JM with it take 0.8 s a copy.
	v8JMWaitVARCMs = 8000
	v8ListenMs     = 500  // the caller looks at the answer tone this long
	v8CMStartMs    = 1000 // the caller's CM starts after this much of ANSam
	v8GapMs        = 75   // the silence after CJ (8.1.2 and 8.2.3/V.8)
	p2L1WaitMs     = 3000 // the remote's L1 at most this long into our silence
	l1Ms           = 160  // L1, 6 dB up
	l2MaxMs        = 2000 // L2 until the remote's tone, at most
	probeEndMs     = 465  // the remote's L1 and L2 are in this long after L1 starts
)

// v34Pump is the V.34 pump.
type v34Pump struct {
	Base
	v8Part
	id    ID
	state int
	count int // samples in the state, at 9600 Hz
	total int // samples since the start, at 9600 Hz
	txm   int
	txN   int // samples in the transmitter's mode
	up    dsp.Resampler
	down  dsp.Resampler
	fifo  []float32
	// ansAt is the sample (total) where the caller heard the answer
	// tone.
	ansAt int
	ansG  dsp.Goertzel
	ansN  int // 20 ms blocks of the answer tone in a row
	ccPart
	info0Part
	p2Part
	p34Part
	rtPart
	hdxPart
	v90Part
	v90aPart
	// auxReq asks for the auxiliary channel in MP (Config.V34Aux), and
	// auxOn tells that the data mode has it (both MPs asked).
	auxReq, auxOn bool
	v92aPart
	mohPart
	v92upPart
	v91Part
	qcPart
	k56Part
	x2Part
}

// p2Part is the rest of phase 2: the line probing both ways, the
// remote's tone, and the symbol rates and data rates chosen.
type p2Part struct {
	probeSig    [v34.ProbePeriod]float32
	probePos    int
	probeGain   float32
	probe       v34.Probe
	toneG       dsp.Goertzel // the remote's tone A or B
	toneBlocks  int
	quietBlocks int
	probeBlocks int
	l1Start     int // where the remote's L1 started (0: not yet)
	toneBAt     int
	baudTx      int
	baudRx      int
	highTx      bool
	highRx      bool
	preemphTx   int
	maxRateRx   int // the most rate N that we receive
	info1Tries  int // our INFO1c again
	info1Gap    bool
	p2Gap       int // waiting for INFO1a: 1 tone, 2 then a gap
	fail        string

	// l1Early: the caller took the remote's L1 before the answer to
	// its B-bar (no round trip from a reversal; its own L1 is the
	// probe). probeAt: when our own L1 started.
	l1Early bool
	probeAt int
	// test: as phase 2's answerer, L1 with no A-bar this many samples
	// into tone A, once (earlyL1From: when that tone A began to count)
	earlyL1, earlyL1From int
}

func init() { Register(newV34, V8, V34, V90, V92, V91, K56, X2) }

// newV34 makes the V.34 pump: V.8 first.
func newV34(cfg *Config) (Pump, error) {
	// V.90 as the digital modem (the server) and as the analogue modem
	// (the client), on a digital line; S117 can leave one end out
	// (K56flex offers V.90 too, for a remote without K56flex)
	pcm := cfg.ID == V90 || cfg.ID == V92 || cfg.ID == K56 || cfg.ID == X2
	opts := v8Opts{caller: cfg.Caller, v90: pcm && cfg.PcmEnd != 2, v90a: pcm && cfg.PcmEnd != 1, v91: v91Offer(cfg)}
	// x2's client: V.8 for V.34 alone (its CM as the Courier's)
	if cfg.ID == X2 && cfg.Caller && !hooks.X2.Off && !hooks.X2.NoClient {
		opts.x2c = true
		opts.v90, opts.v90a, opts.v91 = false, false, false
	}
	p, err := newV34Pump(cfg, opts)
	if err != nil {
		return nil, err
	}
	// automode off: the K56flex client has no V.90 to fall back to
	if (p.k56c || p.x2c) && p.opts.only {
		p.opts.v90a = false
	}
	return p, nil
}

// newV34Pump makes the V.34 pump with the V.8 options opts.
func newV34Pump(cfg *Config, opts v8Opts) (*v34Pump, error) {
	p := &v34Pump{id: cfg.ID, auxReq: cfg.V34Aux}
	p.setup(cfg, "V34")
	if err := p.up.Init(6, 5); err != nil {
		return nil, err
	}
	if err := p.down.Init(5, 6); err != nil {
		return nil, err
	}
	if err := p.v90Init(); err != nil {
		return nil, err
	}
	p.mohInit(cfg)
	p.v92upInit()
	p.v91Init()
	p.qcInit()
	p.v90aInit()
	p.v92aInit(cfg.ID == V92 && opts.v90a)
	// Two samples in the FIFO, so that it never runs dry.
	p.fifo = make([]float32, 2, 8)
	opts.only = !p.rt.V32Automode
	// +VARCBIS: V.ARC offered beside the modulation of the call
	if opts.varc == 0 && !opts.vcvm && !opts.hdx && p.rt.VARCOffer.IsVARC() {
		opts.varc = p.rt.VARCOffer
	}
	opts.varcWires = opts.varc != 0 && p.rt.VARCWires
	p.init(opts, v34Srate)
	// (2100 Hz, else away from a router that replaces ANSam with a tone
	// without its AM: ansamHz)
	var log func(string, ...any)
	if !cfg.Caller {
		log = p.logf
	}
	p.ansam.SetFreq(float32(ansamHz(cfg.Quirks, log)), v34Srate)
	p.k56Init(cfg)
	p.x2Init(cfg)
	p.adaptive = !cfg.Caller && p.rt.Adaptive && !opts.hdx
	p.ansG.Init(v8AnsHz, v34Srate/50, v34Srate)
	p.info0Rates = 0xFF
	p.probeSig = v34.ProbeSignal()
	p.probe.Init()
	p.ec.Log = p.logf
	p.ec.Init()
	p.rtInit()
	tone := float32(1200)
	if cfg.Caller {
		tone = 2400
	}
	p.toneG.Init(tone, v34.ProbePeriod, v34Srate)
	if cfg.Caller {
		p.state = v8cAnsWait
	} else {
		p.state = v8aSilence
	}
	p.txm = v34TxSilence
	p.logf("create %s", side(cfg.Caller))
	return p, nil
}

// Process runs a block of 8000 Hz line samples: the pump runs at 9600
// Hz in between.
func (p *v34Pump) Process(in, out []int16) Status { return p.loop(p, in, out) }

// inData tells that the pump is in data mode (half-duplex: once the
// control channel has been up).
func (p *v34Pump) inData() bool {
	return p.state == v34Data || p.state == v90aData || p.hdxUp || (p.state == v92Run && p.v92u.Connected) ||
		(p.state == v91Run && p.v91m.Connected) || p.state == k4Data || p.state == kc4Data ||
		p.state == x4Data || p.x2ClientData() || (p.state == x2sRun && p.connected) ||
		(p.connected && p.k56Reneg != 0)
}

// sample takes one line sample and returns the sample to send: six
// samples at 9600 Hz for each five at 8000 Hz.
func (p *v34Pump) sample(x float32) (float32, Status) {
	y, r := p.sample8000(x)
	p.outN++
	return y, r
}

// sample8000 is sample without the count of the samples sent.
func (p *v34Pump) sample8000(x float32) (float32, Status) {
	var up, down [2]float32
	ret := OK
	// V.92's PCM upstream: all at 8000 Hz
	if p.state == v92Run {
		return p.v92Sample(x)
	}
	if p.state == v91Run {
		return p.v91Sample(x)
	}
	// symmetric x2's caller: the answerer's source in place of its
	// tone A's reversal (the sample then goes on to x2sSample too)
	if p.x2sHunt && p.state == p2cB {
		p.x2sHuntSample(x)
	}
	if p.state == x2sRun {
		return p.x2sSample(x)
	}
	// V.90: our PCM codes go out at 8000 Hz as they are
	pcm, pcmTx := float32(0), p.pcmTx
	if pcmTx {
		pcm = p.pcmSample()
	}
	n := p.up.Run(x, &up)
	for k := 0; k < n; k++ {
		ref := float32(0)
		if pcmTx {
			ref = p.pcmRef()
		}
		y, r := p.sample9600(up[k], ref, pcmTx)
		if r == ChangeDP || r == Error {
			return 0, r
		}
		if r != OK {
			ret = r
		}
		if p.down.Run(y, &down) > 0 && len(p.fifo) < 8 {
			p.fifo = append(p.fifo, down[0])
		}
	}
	var y float32
	if len(p.fifo) > 0 {
		y = p.fifo[0]
		p.fifo = append(p.fifo[:0], p.fifo[1:]...)
	}
	if pcmTx {
		y = pcm
	}
	// V.92's PCM upstream as the analogue modem: PAM at 8000 Hz, not
	// through the converter. The converter's own output (silent by
	// now) adds to it: the end of INFO1a is still in its filter.
	if p.pamTx {
		y += p.pamSample()
	}
	// V.90's analogue modem: the PCM receiver on the line's samples,
	// our echo (of what goes out with them) taken away at 8000 Hz
	if p.v90aRx {
		p.v90aLine(x, float32(dsp.Clip16(y)))
	}
	if p.k56RxOn {
		p.k56cLine(x, float32(dsp.Clip16(y)))
	}
	if p.x2RxOn {
		p.x2cLine(x, float32(dsp.Clip16(y)))
	}
	return y, ret
}

// sample9600 runs the pump for one sample at 9600 Hz.
//
//   - x: the received sample.
//   - ref, useRef: what goes out on the line in place of our sample
//     (V.90's PCM codes), for the echo canceller.
func (p *v34Pump) sample9600(x, ref float32, useRef bool) (float32, Status) {
	r := p.handshake()
	if r == ChangeDP || r == Error {
		return 0, r
	}
	if r2 := p.rtDeadline(); r2 == Error {
		return 0, r2
	}
	y := float32(dsp.Clip16(p.txSample()))
	p.lastTx = y
	if useRef {
		p.lastTx = ref
	}
	p.rxSample(x)
	if r2 := p.clearSample(); r2 == Error {
		return 0, r2
	}
	p.count++
	p.total++
	return y, r
}

// ms returns the samples at 9600 Hz in ms milliseconds.
func (p *v34Pump) ms(ms int) int { return dsp.MsToSamples(ms, v34Srate) }

// setState goes to state s and counts from 0.
func (p *v34Pump) setState(s int) {
	p.logf("state %d -> %d at %d ms", p.state, s, p.total*1000/v34Srate)
	p.state = s
	p.count = 0
}

// setTx sets the transmitter's mode.
func (p *v34Pump) setTx(m int) {
	p.txm = m
	p.txN = 0
}

// txSample returns the next sample to send.
func (p *v34Pump) txSample() float32 {
	var y float32
	switch p.txm {
	case v34TxAnsam:
		y = p.ansamSample(p.txN)
	case v34TxFsk:
		// (x2's server: its JM's carrier turned over after each
		// message)
		p.jmFlip = p.x2 && p.state == v8aJM && !p.pcm
		y = p.fskSample()
	case v34TxCC:
		y = p.cc.Sample(ccSource{p})
	case v34TxPrimary:
		y = p.ptx.Sample()
		// (and the control channel's symbol clock)
		if p.hdxOn && p.hccRxInit {
			p.hccTx.Sample()
		}
	case v34TxHcc:
		y = p.hccTx.Sample()
		// The primary channel's symbol clock goes on (silent): the
		// recipient's timing stays as it trained it.
		if p.hdxSource && p.state >= p3hEnd {
			p.ptx.Sample()
		}
	case v34TxK8:
		y = p.k8TxSample()
	case v34TxProbe:
		y = p.probeGain * p.probeSig[p.probePos]
		if p.probePos++; p.probePos == v34.ProbePeriod {
			p.probePos = 0
		}
	}
	p.txN++
	return y
}

// rxSample takes one received sample at 9600 Hz.
func (p *v34Pump) rxSample(x float32) {
	switch p.state {
	case v8cAnsWait:
		// The call progress of the C++ modem starts the pump on an
		// answer tone: 3 blocks of 20 ms of 2100 Hz.
		if p.ansG.Run(x) {
			if p.ansG.Power > v8AAMinAmp*v8AAMinAmp/2 {
				p.ansN++
			} else {
				p.ansN = 0
			}
		}
		// (and K56flex's CRe or MRe)
		if p.k56c {
			p.k8RxSample(x)
		}
		return
	}
	if p.hdxOn && p.state >= p3hSilence {
		p.hdxRxSample(x)
		return
	}
	// K56flex: V.8bis; the analogue modem's PCM receiver takes the line
	// at 8000 Hz, here only the digital modem's tone A
	if p.state >= k8CRe && p.state <= kc8Ack {
		p.k8RxSample(x)
		return
	}
	if p.state == kc8Ans {
		p.v8Part.rxSample(x, true, false)
		return
	}
	if p.k56RxOn {
		if p.state == kc4Data {
			p.rtTone(x)
		}
		return
	}
	// x2's client: its PCM receiver takes the line at 8000 Hz
	if p.x2RxOn {
		return
	}
	// V.90's analogue modem: the digital modem's tone B (its PCM goes
	// to the receiver at 8000 Hz)
	if p.v90aRx {
		p.rtTone(x)
		return
	}
	if p.prxOn {
		p.p3RxSample(x)
		return
	}
	// back from our hold: the remote's ANSam
	if p.state == mohBackState {
		p.v8Part.rxSample(x, true, false)
		return
	}
	if p.retraining {
		p.rtTone(x)
	}
	if p.state < p2aInfo0 {
		p.v8Part.rxSample(x, p.state == v8cListen || p.state == qccWait || p.state == qccToneq, p.state == v8aJM)
		// (the remote's INFO0 follows CJ by only 75 ms)
		switch p.state {
		case v8aJM, v8aGap, v8cCJ, v8cGap, qcaToneq, qcaGap2, qccGap:
			p.ccRxSample(x)
		}
		p.qcRxSample(x)
		return
	}
	p.p2RxSample(x)
}

// p2RxSample takes one received sample in phase 2: the control channel,
// the remote's tone, and its L1 and L2.
func (p *v34Pump) p2RxSample(x float32) {
	p.ccRxSample(x)
	if p.toneG.Run(x) {
		p.toneBlocks = count(p.toneG.Power > dsp.TonePower(150), p.toneBlocks)
		p.quietBlocks = count(p.toneG.Power < dsp.TonePower(30), p.quietBlocks)
	}
	// The probe takes the samples through its high pass; the detector
	// of L1 only the energy that its tones are held against (the
	// filter's delay would be in L1's time).
	xh := p.probe.HighPass(x)
	if k := p.probe.Detect(x, xh); k >= 0 {
		p.probeBlocks = count(k > 0, p.probeBlocks)
		if p.probeBlocks == 2 && p.l1Start == 0 && (p.state == p2aSilence || p.state == p2cSilence || p.state == p2hRProbe || p.l1EarlyState()) {
			p.l1Start = p.total - 2*v34.ProbePeriod
			p.l1Early = p.l1EarlyState()
			why := ""
			if p.l1Early {
				why = ", before the answer to our B-bar"
			}
			p.logf("remote L1 at %d ms%s", p.l1Start*1000/v34Srate, why)
		}
	}
	// L2: from 20 ms after L1 to the end of our wait. After an early
	// L1, our tone B cuts the remote's L2 short: L1 itself, from 30
	// to 150 ms.
	from, to := p.ms(180), p.ms(460)
	if p.l1Early {
		from, to = p.ms(30), p.ms(150)
	}
	if p.l1Start != 0 && p.total-p.l1Start >= from && p.total-p.l1Start < to {
		p.probe.Collect(xh)
	}
}

// count returns n+1 when on, else 0: a count of blocks in a row.
func count(on bool, n int) int {
	if on {
		return n + 1
	}
	return 0
}

// fallback goes to another modulation when V.34 does not come: back to
// the low speed modulation that V.8 ran for, Bell 212A after a 2225 Hz
// answer tone, else V.32bis (automode).
//
//   - why: the reason, for the log.
func (p *v34Pump) fallback(why string) Status {
	if p.opts.hdx {
		p.logf("%s: no V.34 half-duplex", why)
		return Error
	}
	if p.opts.low != 0 {
		return p.v8Back(why)
	}
	if p.caller && p.rt.AnswerTone == AnsTone2225 {
		p.logf("%s, Bell answer tone: Bell 212A", why)
		return p.handOver(Bell212A, false)
	}
	p.logf("%s, falling back to V.32bis", why)
	p.rt.V32Automode = true
	return p.handOver(V32bis, !p.caller)
}

// v8Back goes back to the low speed modulation that V.8 ran for, its
// pump without V.8.
func (p *v34Pump) v8Back(why string) Status {
	p.logf("%s: back to %v without V.8", why, p.opts.low)
	return p.handOver(p.opts.low, false)
}

// jmWaitMs returns how long the caller waits for a JM.
func (p *v34Pump) jmWaitMs() int {
	if p.opts.varc != 0 {
		return v8JMWaitVARCMs
	}
	return v8JMWaitMs
}

// v8Handover goes to the modulation that V.8 agreed on without V.34,
// 75 ms after CJ: its pump sends its first signal at once.
func (p *v34Pump) v8Handover() Status {
	p.rt.AfterV8 = !p.caller || p.dp == V21 || p.dp == V23
	switch {
	case !p.caller:
		p.rt.AnsSent = true
	case p.dp == V32bis:
		p.rt.V32Automode = true
	}
	// V.cvm: the information field of the remote for its pump
	p.rt.VCVMPeer = nil
	if c, ok := vcvm.V8Find(p.remote); ok && p.dp == VCVM {
		f := make([]byte, vcvm.FieldOctets)
		c.Encode(f)
		p.rt.VCVMPeer = f
	}
	// V.ARC: its pump, not V.8 again
	p.rt.VARCOn = p.dp.IsVARC()
	p.logf("V.8 agreed on %v%s", p.dp, p.v8varcWires())
	return p.handOver(p.dp, false)
}

// handshake runs the state machine for one sample at 9600 Hz.
func (p *v34Pump) handshake() Status {
	p.mohReqTest()
	p.linkReqPoll()
	if p.evMH {
		p.evMH = false
		p.mhEvent()
	}
	c := p.count
	switch p.state {
	// V.8 answerer
	case v8aSilence:
		// V.8's 0.2 s at least (8.2/V.8); K56flex: V.8bis first
		if c >= p.ms(v8AnsWaitMs) && p.k56 && !p.k8Tried {
			p.k8Tried = true
			p.k8CReStart()
			p.setTx(v34TxK8)
			p.setState(k8CRe)
			break
		}
		if c >= p.ms(v8AnsWaitMs) {
			p.setState(v8aAnsam)
			p.setTx(v34TxAnsam)
		}
	case v8aAnsam:
		// V.92's QC1a in place of CM: the quick connect
		if done, r := p.qcAnswer(); done {
			return r
		}
		switch {
		case p.ok && p.opts.hdx:
			// a fax machine's half-duplex V.34 (its CM a fax call's
			// with V.34 half-duplex), or nothing
			if !p.faxCall() || p.remoteMod(0)&v8Mod1HDX == 0 {
				return p.hdxFail("V.8: no V.34 half-duplex fax in CM")
			}
			p.hdxOn = true
			// T.30 receiving: the caller polls, we send
			p.hdxSource = p.remoteCat(v8CatCallf)>>5 == 5
			p.logf("V.8: V.34 half-duplex fax, we are the %s modem", hdxRole(p.hdxSource))
			p.dp = 0
			p.setState(v8aJM)
			p.ccr.init(1200)
			p.makeMsg()
			p.startFsk()
			p.setTx(v34TxFsk)
		case p.ok && p.adaptive && p.faxCall():
			p.logf("V.8: a fax call's CM")
			return Fax
		case p.ok && p.mohEnd != 0 && !p.remoteV34():
			// back from hold with a CM of no modulations: a
			// cleardown (9.10.2.1/V.92)
			p.fail = "on hold: CM without modulations"
			return Error
		case p.ok:
			p.dp = 0
			p.pcm = p.v90()
			p.v90aOn = p.v90a()
			p.v91On = p.v91()
			if p.pcm {
				p.logf("V.8: V.90 with us as the digital modem")
			}
			if p.v90aOn {
				p.logf("V.8: V.90 with us as the analogue modem")
			}
			if p.v8varc() || (!p.remoteV34() && !p.pcm && !p.v90aOn) {
				// JM (what both have), CJ, then the best of it;
				// V.ARC before V.34.
				p.pcm, p.v90aOn, p.v91On = false, false, false
				p.dp = p.choice()
				if p.dp == 0 {
					return p.fallback("no common modulation in CM")
				}
			}
			p.setState(v8aJM)
			// (the caller's INFO0c follows its CJ by only 75 ms; with
			// V.90 the analogue modem's INFO0a)
			p.ccr.init(map[bool]float32{true: 2400, false: 1200}[p.pcm])
			p.makeMsg()
			p.startFsk()
			p.setTx(v34TxFsk)
		case p.mohEnd != 0:
			// on hold: until T1, for phase 1 only
			if p.mohEnd > 0 && p.total >= p.mohEnd {
				p.fail = "on hold for T1"
				return Error
			}
		case p.aaBlocks >= 10:
			return p.fallback("V.32 caller")
		case c >= p.ms(v8CMWaitMs):
			// A caller silent through ANSam: a V.32, V.22, V.21 or
			// Bell 103 modem that waits for its own answer tone, or
			// a fax machine.
			return p.fallback("no CM")
		}
	case v8aJM:
		// V.cvm: the CM of the caller gone quiet is its CJ too. A codec
		// can garble the three zero octets of CJ, and the INFO0 of the
		// caller follows only 175 ms after CJ.
		if !p.cj && p.dp == VCVM && p.quiet >= 3 {
			p.logf("CM ended without a CJ: taken as CJ")
			p.cj = true
		}
		if p.cj {
			p.setState(v8aGap)
			p.setTx(v34TxSilence)
		}
	case v8aGap:
		if c >= p.ms(v8GapMs) && p.dp != 0 {
			return p.v8Handover()
		}
		if c >= p.ms(v8GapMs) && p.v91On {
			p.v91Start()
			break
		}
		if c >= p.ms(v8GapMs) && p.pcm {
			p.pcmCaller()
			break
		}
		if c >= p.ms(v8GapMs) {
			p.startP2(p2aInfo0, 2400)
		}
	// V.8 caller
	case v8cAnsWait:
		// K56flex's digital modem: its CRe or MRe
		if p.k56c && p.k8Crd != 0 && !p.k8Tried {
			p.k8Tried = true
			p.logf("V.8bis MRe heard")
			p.setState(kc8MRe)
			break
		}
		if p.ansN >= 3 {
			p.ansAt = p.total
			p.setState(v8cListen)
		}
	case v8cListen:
		// A forced low speed caller: a tone that ends before 500 ms
		// is ANS, and the answerer's modulation comes at once.
		if p.opts.low != 0 && p.ansGone >= p.ms(20) {
			return p.v8Back("answer tone ended")
		}
		if c >= p.ms(v8ListenMs) {
			d := p.ansAmDepth()
			p.logf("answer tone AM depth %.2f", d)
			if d < 0.1 {
				return p.fallback("answer tone is not ANSam")
			}
			p.setState(v8cWait)
		}
	case v8cWait:
		if p.total-p.ansAt >= p.ms(v8CMStartMs) && p.qccStart() {
			break
		}
		if p.total-p.ansAt >= p.ms(v8CMStartMs) {
			p.setState(v8cCM)
			p.makeMsg()
			p.startFsk()
			p.setTx(v34TxFsk)
		}
	case v8cCM:
		// V.92's QCA1d: CM ends at once (9.2.1.1/V.92)
		if p.qccSent && p.evQC && p.qcFrame&6 == 6 {
			p.qccAnswered()
			break
		}
		// Finish the octet, then CJ.
		if p.ok && p.fsk.Edge() && p.tx.pos%10 == 0 {
			p.dp = 0
			// (the V.34 caller's part, the digital modem's too)
			p.pcm = p.v90()
			p.v90aOn = p.v90a()
			p.v91On = p.v91()
			if p.pcm {
				p.logf("V.8: V.90 with us as the digital modem")
			}
			if p.v90aOn {
				p.logf("V.8: V.90 with us as the analogue modem")
			}
			if p.opts.hdx {
				if p.remoteMod(0)&v8Mod1HDX == 0 {
					return p.hdxFail("V.8: no V.34 half-duplex in JM")
				}
				p.hdxOn = true
				p.hdxSource = p.opts.hdxSend
				p.logf("V.8: V.34 half-duplex fax, we are the %s modem", hdxRole(p.hdxSource))
			} else if p.v8varc() || (!p.remoteV34() && !p.pcm && !p.v90aOn) {
				// (V.ARC before V.34)
				p.pcm, p.v90aOn, p.v91On = false, false, false
				p.dp = p.choice()
				if p.dp == 0 {
					return p.fallback("no common modulation in JM")
				}
			}
			p.setState(v8cCJ)
			p.tx.makeCJ()
			p.repeat = false
			// (the analogue modem is the V.34 answerer: the digital
			// modem's INFO0d comes at 1200 Hz)
			p.ccr.init(map[bool]float32{true: 1200, false: 2400}[p.v90aOn])
		} else if c >= p.ms(p.jmWaitMs()) {
			return p.fallback("no JM")
		}
	case v8cCJ:
		if p.tx.done() && p.fsk.Edge() {
			p.setState(v8cGap)
			p.setTx(v34TxSilence)
		}
	case v8cGap:
		// 75 ms without signal after CJ, then the modulation
		// (8.1.2/V.8).
		if c >= p.ms(v8GapMs) && p.dp != 0 {
			return p.v8Handover()
		}
		if c >= p.ms(v8GapMs) && p.v91On {
			p.v91Start()
			break
		}
		if c >= p.ms(v8GapMs) && p.v90aOn {
			p.pcmAnswerer()
			break
		}
		if c >= p.ms(v8GapMs) {
			p.startP2(p2cInfo0, 1200)
		}
	case qcaQca1d, qcaGap, qcaAnspcm, qcaToneq, qcaGap2, qccQC1a, qccWait, qccToneq, qccGap:
		return p.qcStep(c)
	case k8CRe, k8CRd, k8CL, k8AckGap, k8Ack, kc8MRe, kc8CRd, kc8CL, kc8MS, kc8Ack, kc8Ans:
		return p.k8Step(c)
	case k3Train, k3Trn2, k4MP, k4Data:
		return p.k56Step(c)
	case kc3Wait, kc3S, kc3SBar, kc3PP, kc3TRN, kc3J, kc4TRN, kc4MP, kc4E, kc4Data, kc5S, kc5SBar, kc5TRN:
		return p.k56cStep(c)
	case p2aX2Mark, x3Wait, x3Train, x3Seq, x4Rec, x4Data:
		return p.x2Step(c)
	case xc2Mark, xc3Wait, xc3S, xc3SBar, xc3PP, xc3TRN, xc3J, xc3Quiet, xc4S, xc4SBar, xc4TRN, xc4MP, xc4E,
		xc4Data, xc5S, xc5SBar, xc5TRN, xc5MP, xc5E:
		return p.x2cStep(c)
	case x2sRun:
		// (sample8000 runs it)
	default:
		if p.state >= p2hSTone {
			return p.hdxStep(c)
		}
		if p.state >= p3aSilence {
			return p.phase34(c)
		}
		return p.phase2(c)
	}
	return OK
}

// pcmCaller starts phase 2 of the digital modem of V.90, after V.8 or
// V.92's quick connect: it takes the part of the V.34 caller, with
// tone B, and the analogue modem's tone A.
func (p *v34Pump) pcmCaller() {
	p.caller = true
	p.toneG.Init(2400, v34.ProbePeriod, v34Srate)
	p.rtInit()
	p.startP2(p2cInfo0, 1200)
}
