// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// K56flex in the V.34 pump, as v34_k56.h of the C++ modem: Rockwell's
// PCM modem of before V.90.
//
// The digital modem (the answerer) agrees on K56flex in V.8bis
// (k56v8bis.go), then runs V.8 and phase 2 of V.34; its INFO1a marks
// K56flex in the frequency offset field, for a caller whose INFO1c did
// in our law. Phases 3 and 4: our PCM training (v34.K56Train) down, the
// caller's V.34 signals up (S, S-bar, PP, TRN, J of 24 bits with the
// robbed bits of the line; J', TRN, MP, MP', E). Then the data:
// v34.K56Enc's frames down, V.34 up. Either end can renegotiate the
// downstream rate: the digital modem with R, the analogue modem with S.
//
// The analogue modem (the caller) is the V.34 caller up to INFO1a; then
// its PCM receiver (v34.K56Rx) takes the line at 8000 Hz, with our echo
// taken away, and its V.34 transmitter sends S to J once the digital
// modem's Js is in.

// The marks of K56flex in the frequency offset field of INFO1: 1 in
// bits 0 and 1; the law of INFO1c in bit 3, of INFO1a in bit 2 (1:
// A-law).
const (
	k56FOMark = 1
	k56FOLawA = 2
	k56FOLawC = 3
)

// k56Part is the state of K56flex.
type k56Part struct {
	k8Part
	k56    bool // offer K56flex (V.8bis before V.8)
	k56On  bool // K56flex agreed (our ACK(1) to its MS)
	k56MRe bool // send MRe, not CRe (hooks.K56.MRe)
	// k56Ms7: the K56flex block of the MS has 7 octets, as SM56's: our
	// TRN2A then starts + - - + (SM56's sync); with any other block it
	// is the standard one
	k56Ms7 bool

	// the digital modem's phases 3 and 4, and the data
	k56t      v34.K56Train
	k56e      v34.K56Enc
	k56Codes  [8]byte
	k56FPos   int // the next code of k56Codes
	k56Frames int // data frames sent (the first B1's ones)
	k56Down   int // the downstream rate (1: 32000 bit/s .. 13: 56000)
	k56Up     int // the upstream's, N
	k56MPIn   bool
	k56T0     int  // when the state began (total)
	k56Pad    int  // the caller's J: the pad (0, 1: 3 dB, 2: 6 dB)
	k56Rob    byte // and its robbed symbols in 6
	k56Bits   [v34.K56MaxBits]byte
	// k56Reneg: a rate renegotiation; the digital modem 1 (R at the
	// next frame), 2 (R sent); the analogue modem 1 (ours, or our
	// answer to its R)
	k56Reneg  int
	k56RnAt   int // test: a renegotiation this far into the data mode
	k56RnTo   int // and the most the analogue modem then asks for
	k56RnTest bool
	// the analogue modem's watch on the data's error, as SM56's: its
	// mean every 500 ms; checks in a row over the retrain limit (bad)
	// and over the rate down or under the rate up limits (cnt: up -,
	// down +); renegotiations down; the rate we went down to; the most
	// our next MP asks for
	k56Em                                               float64
	k56EmN                                              int
	k56RnBad, k56RnCnt, k56RnDowns, k56RnFrom, k56RnCap int

	// the analogue modem (calling): K56flex offered, agreed (the
	// digital modem's ACK(1) to our MS), the PCM receiver on the line
	k56c     bool
	k56cOn   bool
	k56cLaw  bool // we know our law (else we take the digital modem's)
	k56RxOn  bool
	k56rx    v34.K56Rx
	k56Quiet int // data mode samples without the signal
	k56Rx    [64]byte
}

// k56Init sets K56flex up when the pump is made.
//
//   - cfg: the pump's configuration.
func (p *v34Pump) k56Init(cfg *Config) {
	k56 := cfg.ID == K56 && !hooks.K56.Off
	p.k56 = k56 && !cfg.Caller
	p.k56c = k56 && cfg.Caller && !hooks.K56.NoAnalogue
	p.k56MRe = hooks.K56.MRe
	// (the Go modem has the line's G.711 itself: it knows its law)
	p.k56cLaw = !hooks.K56.UnknownLaw
	p.k8Tried = false
	p.k56rx.Logf = p.logf
	p.k8Init()
}

// k56Analogue tells that the pump is in the analogue modem's phases 3
// and 4 or its data mode.
func (p *v34Pump) k56Analogue() bool { return p.state >= kc3Wait && p.state <= kc5TRN }

// k56Digital tells that the pump is in the digital modem's phases 3
// and 4 or its data mode.
func (p *v34Pump) k56Digital() bool { return p.state >= k3Train && p.state <= k4Data }

// k56Info1c returns the frequency offset field of the analogue modem's
// INFO1c: 0 without K56flex; else 1, and bit 3 set if its known law is
// A-law (an unknown law says mu-law).
func (p *v34Pump) k56Info1c() int {
	if !p.k56cOn {
		return 0
	}
	if p.k56cLaw && p.rt.ALaw {
		return k56FOMark | 1<<k56FOLawC
	}
	return k56FOMark
}

// k56Info1a returns the frequency offset field of the digital modem's
// INFO1a: 1, and bit 2 the law, when K56flex goes on (k56Bauds).
func (p *v34Pump) k56Info1a() int {
	if !p.k56On {
		return 0
	}
	m := k56FOMark
	if p.rt.ALaw {
		m |= 1 << k56FOLawA
	}
	p.logf("INFO1a: K56flex (%#x)", m)
	return m
}

// k56Bauds runs as the digital modem picks the symbol rates: K56flex
// goes on when the caller's INFO1c asks for it in our law. A client in
// the other law then goes on with V.34 (INFO1a leaves K56flex out). The
// caller sends at 3200 baud.
func (p *v34Pump) k56Bauds() {
	if !p.k56On {
		return
	}
	fo := p.rinfo1c.FreqOffset
	if fo&^(1<<k56FOLawC) != k56FOMark {
		p.k56On = false
		return
	}
	if law := (fo >> k56FOLawC) & 1; (law != 0) != p.rt.ALaw {
		p.logf("K56flex: the caller's law is not the line's; V.34")
		p.k56On = false
		return
	}
	h := v34.CallerCarrier(p.rinfo0.Rates, v34.Baud3200)
	p.baudRx = v34.Baud3200
	p.highRx = h > 0
	p.maxRateRx = p.probe.RateOfBaud[p.baudRx]
	if p.maxRateRx == 0 {
		p.maxRateRx = v34.MinRate(p.baudRx)
	}
}

// k56Info1aOK tells, for the analogue modem, that the digital modem's
// INFO1a frequency offset fo says K56flex in a law that we take (ours
// if we know it, else its own, which we then use).
//
//   - fo: the frequency offset field.
func (p *v34Pump) k56Info1aOK(fo int) bool {
	if fo&3 != k56FOMark {
		return false
	}
	law := (fo>>k56FOLawA)&1 != 0
	if p.k56cLaw && law != p.rt.ALaw {
		p.logf("K56flex: the digital modem's law is not ours")
		return false
	}
	p.rt.ALaw = law
	return true
}

// k56Start starts the digital modem's phase 3 after our INFO1a: the
// caller's V.34 transmitter (at the symbol rate our INFO1a asked for),
// our PCM training.
func (p *v34Pump) k56Start() {
	p.prxStart(p.highRx)
	// its J: J's 16 bits and an octet
	p.prx.J24 = true
	p.setTx(v34TxSilence)
	p.k56t.Init(p.law())
	// TRN2A's start: + - - + for SM56's form of MS, the standard one
	// for others
	p.k56t.AsISDN = !p.k56Ms7
	p.k56t.Js = 0x89b0
	if hooks.K56.Js != 0 {
		p.k56t.Js = uint16(hooks.K56.Js)
	}
	// its phase 4 of 16 points when our Js asks (bit 5)
	p.prx.Trn16 = (p.k56t.Js>>5)&1 != 0
	p.k56FPos, p.k56Frames = 0, 0
	p.k56Down, p.k56Up = 0, 0
	p.k56MPIn = false
	p.k56Pad, p.k56Rob = 0, 0
	p.k56Reneg = 0
	if !p.connected {
		p.k56RnTest = false
	}
	p.k56T0 = p.total
	// PCM once INFO1a is out of the converters (their delay)
	p.pcmTx = false
	p.refFifo = p.refFifo[:0]
	p.setState(k3Train)
	p.logf("K56flex phase 3, the caller at %d baud", v34.Bauds[p.baudRx].Nominal)
}

// k56MakeMP makes our MP and MP' (as V.34's, type 0): the upstream rate
// (N) and the downstream's (1 to 13 in the answerer to caller field).
func (p *v34Pump) k56MakeMP() { p.k56t.SetMP(p.k56Up, p.k56Down) }

// k56DataSetup takes the caller's MP: the rates both ways, the upstream
// receiver's data mode. It returns false when there is no common rate.
func (p *v34Pump) k56DataSetup() bool {
	r := &p.prx.MP
	mask := r.RateMask & 0x3FFF
	n := min(p.maxRateRx, r.RateCA)
	for ; n >= 1; n-- {
		if mask>>(n-1)&1 != 0 && v34.RateAllowed(p.prx.Baud, n) {
			break
		}
	}
	var pr v34.Params
	if n < 1 || pr.Init(p.prx.Baud, n, false, false) != nil {
		return false
	}
	pr.States = 16
	p.prx.StartData(&pr)
	p.k56Up = n
	p.rateRx = pr.Rate
	// downstream: what the caller asks for, at most hooks.K56.Max
	p.k56Down = r.RateAC
	if m := hooks.K56.Max; m > 0 {
		p.k56Down = min(p.k56Down, m)
	}
	if p.k56Down < 1 || p.k56Down > v34.K56NRates {
		return false
	}
	// the robbed symbols on the data's own cycle: the data start on
	// TRN1B's grid of 24, so they are the J's
	if !p.k56e.Init(v34.K56Line{Rate: 30000 + 2000*p.k56Down, Pad: p.k56Pad, Law: p.law(), Robbed: p.k56Rob}) {
		return false
	}
	p.rateTx = 30000 + 2000*p.k56Down
	p.k56MakeMP()
	p.logf("K56flex rates: down %d, up %d (the caller's MP: %d, %d)", p.rateTx, p.rateRx, r.RateAC, r.RateCA)
	return true
}

// k56Sample returns the next PCM sample down: the code of the training,
// then the data frames (B1: 6 frames of ones first).
func (p *v34Pump) k56Sample() int16 {
	t := &p.k56t
	var code byte
	switch {
	case t.Seg == v34.K56Data && p.k56FPos == 0 && p.k56Reneg == 1:
		// our renegotiation: R at a frame's start, then TRN2A, MARK
		// and TRN2B until the caller's MP, as in phase 4
		t.Rn = true
		t.Segment(v34.K56R2)
		p.k56Reneg = 2
		p.k56Frames = 0
		p.setState(k3Trn2)
		p.logf("K56flex: R (renegotiation)")
		code = t.Next()
	case t.Seg != v34.K56Data:
		s0 := t.Seg
		code = t.Next()
		if t.Seg != s0 {
			p.logf("K56flex: segment %d", t.Seg)
		}
	default:
		// (the codes counted on: the data start again on TRN1B's grid
		// of 24 after a renegotiation)
		t.Total++
		if p.k56FPos == 0 {
			nb := p.k56e.FrameBits()
			b := p.k56Bits[:nb]
			if p.k56Frames < 6 {
				for i := range b {
					b[i] = 1
				}
			} else {
				p.getBits(b)
			}
			p.k56e.Frame(b, &p.k56Codes)
			p.k56Frames++
		}
		code = p.k56Codes[p.k56FPos]
		p.k56FPos = (p.k56FPos + 1) & 7
	}
	v := v34.V90UcodeLinear(p.law(), int(code&0x7f))
	if code&0x80 != 0 {
		return v
	}
	return -v
}

// k56Step runs one sample of the digital modem's phases 3 and 4 and its
// data mode.
//
//   - c: the samples in the state.
func (p *v34Pump) k56Step(c int) Status {
	t, r := &p.k56t, &p.prx
	switch p.state {
	case k3Train:
		if !p.pcmTx && c >= p.ms(40) {
			p.pcmTx = true
		}
		// the silence after Js until the caller's J (its S, S-bar, PP
		// and TRN came after our Js)
		if t.Seg == v34.K56Sil2 && t.Len >= 0 {
			t.Len = -1
			p.k56T0 = p.total
		}
		if t.Seg == v34.K56Sil2 && (r.EvJ || p.total-p.k56T0 >= p.ms(3000)) {
			if r.EvJ {
				p.logf("K56flex: the caller's J (16 point %v, robbed bits %#04x); R", r.J16, r.JRbs)
				// its J's octet: the pad in bits 6 and 7, the robbed
				// symbols in bits 0 to 5; TRN2B's and MP's
				// magnitudes are then the pad's
				o := int(r.JRbs)
				if hooks.K56.Rbs >= 0 && hooks.K56.RbsSet {
					o = hooks.K56.Rbs
				}
				p.k56Pad = (o >> 6) & 3
				if p.k56Pad > 2 {
					p.k56Pad = 0
				}
				p.k56Rob = byte(o & 63)
				t.Pad = p.k56Pad
			} else {
				p.logf("K56flex: no J from the caller; R")
			}
			// R on the grid of the symbols: the silence 12288 at
			// least, in eights
			t.Len = max((t.N+7)&^7, v34.K56SegLen[v34.K56Sil2])
			p.setState(k3Trn2)
		}
	case k3Trn2:
		// a renegotiation's TRN2A: K56RnTrn2A
		if p.k56Reneg != 0 && t.Seg == v34.K56Trn2A && t.Len == v34.K56SegLen[v34.K56Trn2A] {
			t.Len = v34.K56RnTrn2A
		}
		// TRN2B until the caller's MP
		if t.Seg == v34.K56Trn2B && t.Len >= 0 {
			t.Len = -1
			p.k56T0 = p.total
		}
		// (a renegotiation of ours: the caller's S, its answer)
		r.EvReng = false
		if r.EvMP && !p.k56MPIn {
			p.k56MPIn = true
			if !p.k56DataSetup() {
				p.logf("K56flex: no common rate")
				return p.k56Fail("no common data rate")
			}
		}
		// (MP, MP' and E are 1420 codes, 1432 in a renegotiation: the
		// data start on TRN1B's grid of 24, where the caller's J
		// counts its robbed symbols from)
		mpe := 1420
		if t.Rn {
			mpe = 1432
		}
		switch {
		case t.Seg == v34.K56Trn2B && p.k56MPIn && t.N >= 2048 && (t.Total+mpe-t.T1B)%24 == 0:
			t.Segment(v34.K56MP)
			p.setState(k4MP)
		case t.Seg == v34.K56Trn2B && p.total-p.k56T0 >= p.ms(8000):
			p.logf("K56flex: no MP from the caller")
			return p.k56Fail("no MP")
		}
	case k4MP:
		// MP, MP', E and B1 down; the caller's MP', E
		r.EvReng = false
		if t.Seg != v34.K56Data || !r.EvE {
			break
		}
		p.setState(k4Data)
		p.setRates(p.rateTx, p.rateRx)
		p.rtBlocks = 0
		switch {
		case p.k56Reneg != 0:
			p.k56Reneg = 0
			p.renegotiating = false
			p.logf("K56flex renegotiated %d/%d", p.rateTx, p.rateRx)
		case p.retraining && p.connected:
			p.retraining = false
			p.logf("K56flex retrained %d/%d", p.rateTx, p.rateRx)
		default:
			p.retraining = false
			p.connected = true
			p.logf("K56flex connect %d/%d", p.rateTx, p.rateRx)
			p.k56TestInit()
			return p.connectAt(p.rateTx, p.rateRx)
		}
	case k4Data:
		// the caller's tone B: its retrain; its S: its renegotiation;
		// or ours (tests)
		switch {
		case p.rtBlocks >= 6 && p.k56Reneg == 0:
			return p.retrain("tone B")
		case r.EvReng:
			r.EvReng = false
			if p.k56Reneg == 0 {
				p.k56RenegStart("the caller's")
			}
		case p.k56RnAt > 0 && c >= p.k56RnAt && !p.k56RnTest && p.k56Reneg == 0:
			p.k56RnTest = true
			p.k56RenegStart("test")
		case p.retrainAt > 0 && c >= p.retrainAt && p.retrains == 0 && p.k56Reneg == 0:
			return p.retrain("test")
		}
	}
	return OK
}

// k56TestInit sets the test's renegotiation up at the connect.
func (p *v34Pump) k56TestInit() {
	side := 0
	if p.caller {
		side = 1
	}
	p.k56RnAt = p.ms(hooks.K56.RenegMs[side])
	p.k56RnTo = v34.K56NRates
	if hooks.K56.RenegTo > 0 {
		p.k56RnTo = hooks.K56.RenegTo
	}
}

// k56RenegStart starts a rate renegotiation of the digital modem: R at
// the next frame's start (k56Sample), then as phase 4 from R; the
// caller's S, S-bar, TRN, MP, MP' and E up.
//
//   - why: the reason, for the log.
func (p *v34Pump) k56RenegStart(why string) {
	p.logf("K56flex renegotiation (%s), upstream mse %.3f", why, p.prx.MSE)
	p.k56Reneg = 1
	p.renegotiating = true
	p.k56MPIn = false
	p.prx.EvMP, p.prx.EvE = false, false
}

// k56Fail ends phases 3 and 4 that failed: in a retrain once more (at
// most 4 times); else the fallback; in a renegotiation the end of the
// call.
//
//   - why: the reason, for the log.
func (p *v34Pump) k56Fail(why string) Status {
	if p.retraining && p.connected {
		if p.retrains >= 4 {
			p.logf("K56flex: %s, %d retrains, giving up", why, p.retrains)
			p.fail = why
			return Error
		}
		return p.retrain(why)
	}
	if p.k56Reneg == 0 {
		return p.fallback(why)
	}
	p.logf("K56flex renegotiation failed (%s)", why)
	p.fail = why
	return Error
}

// k56Stop takes K56flex off the line for a retrain: phase 2 is V.34's,
// its phases 3 and 4 come again after it.
func (p *v34Pump) k56Stop() {
	p.k56RxOn = false
	p.k56Reneg = 0
}

// k56cStart starts the analogue modem's phase 3 after the digital
// modem's INFO1a marked K56flex: our V.34 transmitter at the symbol
// rate it asked for, the PCM receiver on the line; silent until its Js.
func (p *v34Pump) k56cStart() {
	p.ptx.Data.Get = p.getBits
	p.ptx.Init(p.baudTx, p.highTx, true)
	p.ptx.SetPreemph(p.preemphTx)
	// our J: 0x89b0 (16 point), then an octet of robbed bits: none yet
	p.ptx.J24 = true
	p.ptx.JWord = 0x89b0
	p.ptx.JRbs = 0
	p.setTx(v34TxPrimary)
	p.k56rx.Init(p.law(), 8000)
	p.k56RxOn = true
	p.k56Quiet = 0
	p.k56Reneg = 0
	if !p.connected {
		p.k56RnTest = false
	}
	p.k56RnDowns, p.k56RnFrom = 0, 0
	p.k56RnCap = v34.K56NRates
	p.k56T0 = p.total
	p.setState(kc3Wait)
	law := "u-law"
	if p.rt.ALaw {
		law = "A-law"
	}
	p.logf("K56flex phase 3, the analogue modem at %d baud, %s", v34.Bauds[p.baudTx].Nominal, law)
}

// k56cDataSetup takes the digital modem's MP: the rates both ways, our
// data encoder. It returns false when there is no common rate.
func (p *v34Pump) k56cDataSetup() bool {
	m := &p.k56rx.MP
	n := m.RateCA
	var pt v34.Params
	if p.k56rx.Bad || n < 1 || n > 14 || !v34.RateAllowed(p.ptx.Baud, n) || pt.Init(p.ptx.Baud, n, false, false) != nil {
		return false
	}
	pt.States = 16
	p.ptx.StartData(&pt)
	p.rateTx = pt.Rate
	p.rateRx = 30000 + 2000*m.RateAC
	p.logf("K56flex rates: up %d, down %d", p.rateTx, p.rateRx)
	return true
}

// k56cMP sends our MP: the most we send, and the most we take down (what
// the pad, the robbed bits and the error allow, at most hooks.K56.Max
// and k56RnCap).
func (p *v34Pump) k56cMP() {
	mp := &p.ptx.MP
	*mp = v34.MP{}
	mp.RateCA = 14
	if p.cfg.MaxRate > 0 {
		mp.RateCA = max(1, min(14, p.cfg.MaxRate/2400))
	}
	rd := p.k56rx.MaxRate()
	if m := hooks.K56.Max; m > 0 {
		rd = min(rd, m)
	}
	rd = max(1, min(rd, p.k56RnCap))
	mp.RateAC = rd
	p.logf("K56flex: down at most %d bit/s (equaliser mse %.5f)", 30000+2000*rd, p.k56rx.MSE)
	mp.RateMask = 0x3FFF
	mp.Asym = 1
	p.txNext(kc4MP, v34.TxMP)
	p.k56T0 = p.total
}

// k56cReneg starts a rate renegotiation as the analogue modem, ours or
// our answer to the digital modem's R: S 128 T, S-bar 16 T, TRN (4
// points), then MP (at most cap down), MP' and E, as phase 4.
//
//   - why: the reason, for the log.
//   - cap: the most our MP asks for down.
func (p *v34Pump) k56cReneg(why string, cap int) {
	p.logf("K56flex renegotiation (%s): down at most %d, error %.2f", why, 30000+2000*cap, p.k56rx.DataErr())
	p.k56Reneg = 1
	p.renegotiating = true
	p.k56RnCap = cap
	p.ptx.Renegotiate()
	p.k56T0 = p.total
	p.txNext(kc5S, v34.TxS)
}

// k56cWatch watches the data's error, as SM56's
// SC_A56_Data_setRtrnOrRnego (rate r): every 500 ms against limits from
// the error each rate allows (Lim, L(r)): down (L(r) + L(r - 1)) / 2,
// none at 32000 bit/s; retrain 4 times that; up 0.8 L(r + 1) + 0.2
// L(r + 2), none at the top or from the rate a renegotiation went down
// to. 3 checks in a row over the retrain limit, or a 6th renegotiation
// down: a retrain; 4 over the down limit: down one rate; 17 under the up
// limit: up.
func (p *v34Pump) k56cWatch() Status {
	p.k56Em += p.k56rx.DataErr()
	if p.k56EmN++; p.k56EmN < p.ms(500) {
		return OK
	}
	e := p.k56Em / float64(p.k56EmN)
	p.k56Em, p.k56EmN = 0, 0
	r := (p.rateRx - 30000) / 2000
	if r < 1 || r > v34.K56NRates {
		return OK
	}
	L := &p.k56rx.Lim
	dmax := v34.K56NRates
	if hooks.K56.Max > 0 {
		dmax = hooks.K56.Max
	}
	down := 1e30
	if r > 1 {
		l2 := L[r-2]
		if l2 <= 0 {
			l2 = 2 * L[r-1]
		}
		down = (L[r-1] + l2) / 2
	}
	up := 0.0
	if r < v34.K56NRates && r < dmax && r != p.k56RnFrom {
		up = 0.8*L[r] + 0.2*L[min(r+1, v34.K56NRates-1)]
	}
	p.k56RnBad = count(e > 4*down, p.k56RnBad)
	switch {
	case e > down:
		p.k56RnCnt = max(p.k56RnCnt, 0) + 1
	case e < up:
		p.k56RnCnt = min(p.k56RnCnt, 0) - 1
	default:
		p.k56RnCnt = 0
	}
	switch {
	case p.k56RnBad > 2:
		p.k56RnBad, p.k56RnCnt, p.k56RnFrom = 0, 0, 0
		return p.retrain("errors")
	case p.k56RnCnt > 3:
		p.k56RnCnt = 0
		if p.k56RnDowns++; p.k56RnDowns > 5 {
			p.k56RnDowns, p.k56RnFrom = 0, 0
			return p.retrain("too many renegotiations")
		}
		p.k56RnFrom = r - 1
		p.k56cReneg("rate down", r-1)
	case p.k56RnCnt < -16:
		p.k56RnCnt = 0
		p.k56cReneg("rate up", v34.K56NRates)
	}
	return OK
}

// k56cDataStart goes to the analogue modem's data mode: a Connect after
// the start-up; after a retrain or a renegotiation the new rates.
func (p *v34Pump) k56cDataStart() Status {
	p.setState(kc4Data)
	p.setRates(p.rateTx, p.rateRx)
	p.k56Em, p.k56EmN = 0, 0
	p.k56RnBad, p.k56RnCnt = 0, 0
	p.rtBlocks = 0
	switch {
	case p.k56Reneg != 0:
		p.k56Reneg = 0
		p.renegotiating = false
		p.logf("K56flex renegotiated %d/%d (analogue modem)", p.rateTx, p.rateRx)
		return OK
	case p.retraining && p.connected:
		p.retraining = false
		p.logf("K56flex retrained %d/%d (analogue modem)", p.rateTx, p.rateRx)
		return OK
	}
	p.retraining = false
	p.connected = true
	p.logf("K56flex connect %d/%d (analogue modem)", p.rateTx, p.rateRx)
	p.k56TestInit()
	return p.connectAt(p.rateTx, p.rateRx)
}

// k56cStep runs one sample of the analogue modem's phases 3 and 4 and
// its data mode.
//
//   - c: the samples in the state.
func (p *v34Pump) k56cStep(c int) Status {
	t, rx := &p.ptx, &p.k56rx
	switch p.state {
	case kc3Wait:
		// the digital modem's training until its Js, then our S
		switch {
		case rx.EvJs:
			// our J's octet: TRN1B's pad and robbed bits
			t.JRbs = rx.JRbs
			p.logf("K56flex: Js %#06x; S (our J's robbed bits %#04x)", rx.Js, rx.JRbs)
			p.txNext(kc3S, v34.TxS)
		case p.total-p.k56T0 >= p.ms(10000):
			p.logf("K56flex: no training from the digital modem")
			return p.fallback("no K56flex training")
		}
	case kc3S:
		if t.N >= 128 {
			p.txNext(kc3SBar, v34.TxSBar)
		}
	case kc3SBar:
		if t.N >= 16 {
			p.txNext(kc3PP, v34.TxPP)
		}
	case kc3PP:
		if t.N >= 288 {
			p.txNext(kc3TRN, v34.TxTRN)
		}
	case kc3TRN:
		if t.N >= 2048 {
			p.txNext(kc3J, v34.TxJ)
			p.k56T0 = p.total
		}
	case kc3J:
		// J until its TRN2A, then J' after a whole J; our phase 4 of
		// 16 points if its Js asked
		switch {
		case rx.EvTrn2A && t.N%12 == 0:
			t.Trn16 = (rx.Js>>5)&1 != 0
			p.logf("K56flex: TRN2A; J'")
			p.txNext(kc4TRN, v34.TxJDash)
		case p.total-p.k56T0 >= p.ms(8000):
			p.logf("K56flex: no R after our J")
			return p.fallback("no K56flex phase 4")
		}
	case kc4TRN:
		if t.Seg == v34.TxTRN && t.N >= 2048 {
			p.k56cMP()
		}
	case kc4MP:
		if rx.EvMP && !t.AckMP {
			if !p.k56cDataSetup() {
				p.logf("K56flex: no common rate")
				return p.k56Fail("no common data rate")
			}
			t.AckMP = true
		}
		// E after a whole MP' once its MP' has come
		switch {
		case rx.EvMPAck && t.MPSent >= 1 && t.MP.Ack != 0 && t.MPDone():
			p.txNext(kc4E, v34.TxE)
		case p.total-p.k56T0 >= p.ms(8000):
			p.logf("K56flex: no MP from the digital modem")
			return p.k56Fail("no MP")
		}
	case kc4E:
		if t.Seg == v34.TxData && rx.EvData {
			return p.k56cDataStart()
		}
	case kc4Data:
		// the PCM signal gone: carrier lost
		p.k56Quiet = count(rx.DPow < 1e-3*rx.Level*rx.Level, p.k56Quiet)
		p.carrierTick(p.k56Quiet == 0)
		if c%p.ms(1000) == 0 {
			p.logf("K56flex data: error %.2f rms (%.1f dB), %d code errors, timing %+.2f ppm",
				math.Sqrt(float64(rx.DeMSE)), 10*math.Log10(float64(rx.DPow/(rx.DeMSE+1e-6))), rx.Errors(), rx.PPM())
		}
		switch {
		case p.rtBlocks >= 6:
			// the digital modem's retrain (its tone A)
			return p.retrain("tone A")
		case rx.EvRenegR:
			// the digital modem's renegotiation (its R)
			rx.EvRenegR = false
			p.k56cReneg("the digital modem's", v34.K56NRates)
			return OK
		case p.k56RnAt > 0 && c >= p.k56RnAt && !p.k56RnTest:
			p.k56RnTest = true
			p.k56cReneg("test", p.k56RnTo)
			return OK
		case p.retrainAt > 0 && c >= p.retrainAt && p.retrains == 0:
			return p.retrain("test")
		}
		return p.k56cWatch()
	case kc5S:
		if t.N >= 128 {
			p.txNext(kc5SBar, v34.TxSBar)
		}
	case kc5SBar:
		if t.N >= 16 {
			p.txNext(kc5TRN, v34.TxTRN)
		}
	case kc5TRN:
		// TRN until the digital modem's R and 4096 symbols of its TRN2A
		// (the error measured again for our MP)
		rx.EvRenegR = false
		switch {
		case t.N >= 2048 && rx.KTrn2A() >= 0 && rx.K() >= rx.KTrn2A()+4096:
			p.k56cMP()
		case p.total-p.k56T0 >= p.ms(6000):
			return p.k56Fail("no R after our S")
		}
	}
	return OK
}

// k56cLine takes one line sample at 8000 Hz for the PCM receiver: our
// echo (of y, what goes out with it) taken away. In the data mode the
// receiver's bits go to the link.
//
//   - x: the line sample.
//   - y: our sample on the line.
func (p *v34Pump) k56cLine(x, y float32) {
	p.ecSchedule()
	if !p.ec.Bypass {
		x = p.ec.Run(y, x)
	}
	p.k56rx.Line(x)
	if p.state != kc4Data && (p.state < kc5S || p.state > kc5TRN) {
		return
	}
	for {
		n := p.k56rx.Take(p.k56Rx[:])
		if n == 0 {
			return
		}
		p.putBits(p.k56Rx[:n])
	}
}

// k56Law returns the law as the K56flex blocks take it.
func k56Law(alaw bool) g711.Law {
	if alaw {
		return g711.ALaw
	}
	return g711.ULaw
}
