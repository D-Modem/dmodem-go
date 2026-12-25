// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/v34"
)

// The control channel of phase 2 (10.1.2/V.34): DPSK at 600 baud on
// 1200 Hz (the caller) and 2400 Hz (the answerer). It carries the INFO
// frames and the tone reversals. This is a port of CcRx and V34Cc of
// dsp/dp_v34.cpp.

// The constants of the control channel.
const (
	ccBaud  = 600
	ccSps   = v34Srate / ccBaud // samples a symbol
	ccHist  = 128               // the decisions kept
	ccMarks = 24                // ones in a row (40 ms): INFOMARKS
	// ccMarksToneB is tone B that stops our INFOMARKSa: 267 ms in
	// probe periods, longer than an INFO1c.
	ccMarksToneB = 40
	// The delay of our reversal from the decision to the line (the
	// pulse), and of the remote's from the line to our decision; the
	// converters to 8000 Hz add rsPathDelay each way.
	ccTxDelay   = 4 * ccSps
	ccRxDelay   = ccSps
	rsPathDelay = 49
	ccOnPower   = 300 * 300 / 4 // |b|^2 of a tone of amplitude 300
)

// ccRx is the receiver of the control channel: non-coherent DPSK. A
// box-car filter of one symbol at each of the 16 sampling phases gives
// the phase step from one symbol to the next.
type ccRx struct {
	lo     dsp.Osc
	box    [ccSps]dsp.Cplx
	old    [ccSps]dsp.Cplx
	acc    dsp.Cplx
	pos    int
	phaseE [ccSps]float32 // the phase steps' size at each phase
	best   int            // the sampling phase of the decisions
	n      int            // samples
	last   int            // the sample of the last decision
	dmin   float32
	rmin   float32 // the most reversed step of a steady tone
	rminAt int     // at this phase
	snap   bool    // set the timing at a reversal of the tone
	rbit   bool    // a reversal of the tone in the last symbol
	ones   int
	p      float32 // |b|^2 of the last symbol
	on     bool
	onN    int
	zeros  int // 0 decisions in a row (a tone)
	marks  int // 1 decisions in a row (INFOMARKS)
	sr     uint32
	revAt  int // a 1 after a tone: a reversal when a 0 follows
	inLen  int // > 0: within an INFO frame
	frame  [128]byte
	hist   [ccHist]byte
	histN  int
	// The decisions at each sampling phase, for the INFO frames
	// whatever the symbol timing does.
	ph     [ccSps][ccHist]byte
	phN    [ccSps]int
	phLast int // the phase of the last sample
}

// init clears the receiver for the remote's carrier fc.
func (r *ccRx) init(fc float32) {
	*r = ccRx{}
	r.lo.SetFreq(-fc, v34Srate)
}

// sample takes one sample. It returns a decision (0 or 1) at the centre
// of a symbol, else -1.
func (r *ccRx) sample(x float32) int {
	z := r.lo.NextCplx().Scale(x)
	i, bit := r.pos, -1
	r.acc = r.acc.Add(z.Sub(r.box[i]))
	r.box[i] = z
	b := r.acc.Scale(1.0 / ccSps)
	o := r.old[i]
	d := b.MulConj(o)
	r.old[i] = b
	bp, op := b.Pow(), o.Pow()
	// The most reversed phase step of this symbol at any phase: a
	// reversal of a tone is clear at one of them.
	if bp > 0 && d.Re < r.dmin*bp {
		r.dmin = d.Re / bp
	}
	if r.snap && bp > ccOnPower && op > ccOnPower {
		if c := d.Re / float32(math.Sqrt(float64(bp*op))); c < r.rmin {
			r.rmin, r.rminAt = c, i
		}
	}
	// (the timing: fast between frames, slow within them)
	k := float32(0.2)
	if r.inLen > 0 {
		k = 0.02
	}
	r.phaseE[i] += k * (float32(math.Sqrt(float64(d.Pow()))) - r.phaseE[i])
	r.ph[i][r.phN[i]%ccHist] = b2byte(bp > ccOnPower && d.Re < 0)
	r.phN[i]++
	r.phLast = i
	if r.pos++; r.pos == ccSps {
		r.pos = 0
	}
	if i == r.best && r.n-r.last > ccSps/2 {
		bit = r.decide(b, d)
	}
	r.n++
	return bit
}

// decide makes the decision of a symbol from the filter's output b and
// its phase step d, and follows the symbol timing.
func (r *ccRx) decide(b, d dsp.Cplx) int {
	bit := -1
	r.last = r.n
	// (a tone of amplitude A gives |b| = A / 2)
	r.p = b.Pow()
	if r.p > ccOnPower {
		r.onN = max(r.onN, 0) + 1
		bit = int(b2byte(d.Re < 0))
	} else {
		r.onN = min(r.onN, 0) - 1
	}
	switch {
	case r.onN >= 4:
		r.on = true
	case r.onN <= -4:
		r.on = false
	}
	r.rbit = r.dmin < -0.5
	// The remote's symbols end where its tone reverses most clearly:
	// the timing from there at once, outside a frame. Its symbol clock
	// stops while it sends L1 and L2, so INFO1 comes at a new phase.
	if r.snap && r.rmin < -0.8 && r.inLen <= 0 {
		if e := (r.rminAt-r.best+ccSps+ccSps/2)%ccSps - ccSps/2; e > 2 || e < -2 {
			r.best = r.rminAt
		}
	}
	r.dmin, r.rmin = 0, 0
	// Follow the timing, two samples a symbol at most: a jump would
	// lose or repeat a decision. Only where the phase steps show the
	// timing: on a tone all phases look alike.
	nb, lo := r.best, r.phaseE[0]
	for i := range ccSps {
		if r.phaseE[i] > r.phaseE[nb]*1.2 {
			nb = i
		}
		lo = min(lo, r.phaseE[i])
	}
	if r.phaseE[nb] < 1.5*lo {
		nb = r.best
	}
	step := max(-2, min(2, (nb-r.best+ccSps+ccSps/2)%ccSps-ccSps/2))
	r.best = (r.best + step + ccSps) % ccSps
	return bit
}

// b2byte returns 1 for true.
func b2byte(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// ccPart is the control channel of the pump: its transmitter (the
// tones, INFO, the reversals), its receiver and the INFO frames that
// came.
type ccPart struct {
	cc      dsp.QamTx
	ccSym   float32 // +-1, 0: silence
	ccRev   bool    // reverse at the next symbol
	ccMarks bool    // INFOMARKS: after the bits, reverse at each symbol
	cctx    bitQ    // INFO bits: a 1 reverses the phase
	ccr     ccRx
	evInfo0 bool
	evInfo1 bool
	evRev   bool
	revTime int
	revSent int // when our reversal went out
	rtd     int // the round trip delay, in samples
	rinfo0  v34.Info0
	rinfo1c v34.Info1c
	rinfo1a v34.Info1a
}

// info0Part is our INFO0 and the remote's (11.2/V.34): its repetition,
// its acknowledgement, and phase 2's recovery from a lost one
// (11.2.2/V.34).
type info0Part struct {
	info0Again     bool // our INFO0 again, acknowledging the remote's
	info0Sent      int  // our INFO0s in this phase 2
	info0Rep       int  // the remote's INFO0 again
	info0RepAck    bool // the last one's bit 28
	info0Rec       bool // recovering: our INFO0s back to back
	info0Recovered bool
	info0Acked     bool
	info0TxAt      int // when ours last went out
	info0TxEnd     int // when our first in phase 2 ended (caller)
	info0At        int // when the remote's last came
	info0Rates     int // our INFO0's bits 12:19
}

// ccSource gives the control channel's symbols to its transmitter.
type ccSource struct{ p *v34Pump }

// NextSymbol returns the next symbol: the next INFO bit (a 1 reverses
// the phase), else the tone, reversed once when ccRev asks, or at each
// symbol for INFOMARKS (10.1.2.3.6/V.34).
func (s ccSource) NextSymbol() dsp.Cplx {
	p := s.p
	switch {
	case p.cctx.pos < len(p.cctx.b):
		if p.cctx.b[p.cctx.pos] != 0 {
			p.ccSym = -p.ccSym
		}
		p.cctx.pos++
	case p.ccRev:
		p.ccSym = -p.ccSym
		p.ccRev = false
		p.revSent = p.total
	case p.ccMarks:
		p.ccSym = -p.ccSym
	}
	return dsp.Cplx{Re: p.ccSym}
}

// ccInit starts the control channel's transmitter on fc.
func (p *v34Pump) ccInit(fc float32) {
	p.cc.Init(v34Srate, fc, ccBaud, 0.5, 4, 1, v34ToneAmp)
}

// ccTone starts the tone (A or B), or keeps it going.
func (p *v34Pump) ccTone() {
	if p.txm != v34TxCC || p.ccSym == 0 {
		p.ccSym = 1
		p.setTx(v34TxCC)
	}
}

// ccSend sends the bits in cctx, on the tone.
func (p *v34Pump) ccSend() {
	p.ccTone()
	p.cctx.pos = 0
}

// ccBusy tells that INFO bits or a reversal are still to go out.
func (p *v34Pump) ccBusy() bool { return p.cctx.pos < len(p.cctx.b) || p.ccRev }

// ccSilence sends zero symbols: the pulses in flight die away.
func (p *v34Pump) ccSilence() { p.ccSym = 0 }

// ccTxDelay returns the delay of our reversal to the line, and
// ccRxDelay that of the remote's to our decision, in samples.
func (p *v34Pump) ccTxDelay() int { return ccTxDelay + rsPathDelay }
func (p *v34Pump) ccRxDelay() int { return ccRxDelay + rsPathDelay }

// revWait returns the time from our decision on the remote's reversal
// to our decision on the reversal that answers it 40 ms later.
func (p *v34Pump) revWait() int { return p.ms(40) - p.ccTxDelay() - p.ccRxDelay() }

// revOnLine returns how long our last reversal has been on the line
// (-1: not yet out).
func (p *v34Pump) revOnLine() int {
	if p.ccRev {
		return -1
	}
	return p.total - p.revSent - p.ccTxDelay()
}

// infoExpected returns the length of the INFO frame that comes next, up
// to the end of its CRC.
func (p *v34Pump) infoExpected() int {
	switch {
	case !p.evInfo0:
		return p.info0RxLen()
	case p.hdxOn:
		return v34.InfohLen
	case p.state == p2aX2Mark:
		return v34.X2MarkerLen
	case p.caller:
		return v34.Info1aLen
	}
	return v34.Info1cLen
}

// info0RxLen returns the length of the remote's INFO0, up to the end of
// its CRC: the digital modem's INFO0d is longer.
func (p *v34Pump) info0RxLen() int {
	if p.v90aOn {
		return v34.Info0dLen
	}
	return v34.Info0Len
}

// makeInfo0 puts our INFO0 in cctx; it acknowledges the remote's when
// info0Again is set.
func (p *v34Pump) makeInfo0() {
	if p.pcm {
		// INFO0d, Table 7/V.90
		// (short phase 2 not in a retrain, where we do the full one)
		short2 := p.v92 && p.short2OK && !p.retraining
		p.cctx.b = v34.MakeInfo0d(p.cctx.b, p.info0Rates, p.info0Again, p.rt.ALaw, short2, p.v92)
	} else if p.v90aOn {
		// INFO0a (Table 16/V.92): V.92 when we offer it, and the short
		// phase 2 where we go for PCM upstream (9.4/V.92), not in a
		// retrain
		p.v92aS2Req = p.v92a && p.v92aUp && !p.v92aNoUp && p.short2OK && !p.retraining
		p.cctx.b = v34.MakeInfo0a(p.cctx.b, p.info0Rates, p.info0Again, p.v92a, p.v92aS2Req)
	} else {
		// (with x2's marks)
		pr, diff, cme := p.x2Info0()
		p.cctx.b = v34.MakeInfo0X(p.cctx.b, p.info0Rates, p.info0Again, pr, diff, cme)
	}
	p.cctx.pos = 0
	p.info0TxAt = p.total
	p.info0Sent++
}

// ccRxSample takes one sample into the control channel's receiver.
func (p *v34Pump) ccRxSample(x float32) {
	if bit := p.ccr.sample(x); bit >= 0 {
		p.ccRxBit(bit)
	}
	p.ccPhaseFrame()
}

// lastBits copies the last n bits of the history h (hn bits so far)
// into f, the first 4 (fill) as ones.
func lastBits(f []byte, h *[ccHist]byte, hn, n int) {
	for k := range n {
		if k < 4 {
			f[k] = 1
		} else {
			f[k] = h[(hn-n+k)%ccHist]
		}
	}
}

// ccRxBit takes one decision: INFO frames (a few of the fill bits may be
// missing), and a reversal of the remote's tone (evRev at revTime): a
// reversed symbol after six or more steady ones, then a steady one.
func (p *v34Pump) ccRxBit(bit int) {
	r := &p.ccr
	r.sr = r.sr<<1 | uint32(bit)
	if bit != 0 {
		r.marks++
	} else {
		r.marks = 0
	}
	r.hist[r.histN%ccHist] = byte(bit)
	r.histN++
	p.info0RepeatFrame(&r.hist, r.histN)
	p.rtInfo0Frame(&r.hist, r.histN)
	p.mhCheck(&r.hist, r.histN)
	if r.inLen > 0 {
		r.inLen--
	}
	// A frame sync: slow timing for the rest of the frame.
	if r.sr&0xFF == 0x72 {
		r.inLen = p.infoExpected()
	}
	if !p.evInfo1 {
		if n := p.infoExpected(); r.histN >= n-3 {
			lastBits(r.frame[:], &r.hist, r.histN, n)
			if p.isFrame(r.frame[:], n) {
				p.infoFrame()
				return
			}
		}
	}
	// A reversal after a tone; its phase steps can fall into two
	// decisions.
	if r.rbit {
		switch {
		case r.zeros >= 6:
			r.revAt = p.total
			r.ones = 1
		case r.revAt != 0 && r.ones == 1:
			r.ones = 2
		default:
			r.revAt = 0
		}
		r.zeros = 0
		return
	}
	if r.revAt != 0 && r.zeros == 0 {
		p.evRev = true
		p.revTime = r.revAt
		p.logf("reversal at %d ms", r.revAt*1000/v34Srate)
	}
	r.revAt = 0
	r.zeros++
}

// isFrame tells whether f is an INFO frame of n bits up to its CRC's
// end: the sync and the CRC; and not the remote's INFO0 again when an
// INFO1 is expected.
func (p *v34Pump) isFrame(f []byte, n int) bool {
	if !v34.InfoSyncOK(f) || !v34.InfoCRCOK(f, n-16) {
		return false
	}
	l := p.info0RxLen()
	return !(p.evInfo0 && n > l && v34.InfoCRCOK(f, l-16))
}

// ccPhaseFrame looks for a frame at the phase of the last sample: the
// frames do not depend on the tracked timing, which may slip at the
// start of one (INFO1 comes at a new phase after L1 and L2).
func (p *v34Pump) ccPhaseFrame() {
	r := &p.ccr
	i := r.phLast
	n, h := r.phN[i], &r.ph[i]
	p.info0RepeatFrame(h, n)
	if p.evInfo1 {
		return
	}
	l := p.infoExpected()
	if n < l {
		return
	}
	lastBits(r.frame[:], h, n, l)
	if !p.isFrame(r.frame[:], l) {
		return
	}
	r.inLen = 0
	p.infoFrame()
}

// infoFrame takes the INFO frame in ccr.frame.
func (p *v34Pump) infoFrame() {
	r := &p.ccr
	l := p.infoExpected()
	// (no reversals within the frame)
	if p.evRev && p.total-p.revTime < l*ccSps {
		p.evRev = false
	}
	// The reversal of the tone always comes after the remote's first
	// INFO0 in phase 2: one heard before it was the tone starting (it
	// gave the caller a round trip of 0 ms).
	if !p.evInfo0 && !p.retraining {
		p.evRev = false
	}
	r.zeros, r.revAt, r.histN = 0, 0, 0
	r.phN = [ccSps]int{}
	switch {
	case !p.evInfo0 && p.v90aOn:
		// the digital modem's INFO0d: its network's law is what our
		// PCM receiver decodes
		p.rinfo0.ParseD(r.frame[:])
		p.evInfo0 = true
		p.info0At = p.total
		r.snap = true
		i := p.rinfo0
		p.v90aLaw = g711.ULaw
		if i.ALaw {
			p.v90aLaw = g711.ALaw
		}
		p.logf("INFO0d rates %02x, %s, phase 2 at %d dBm0, at most %.1f dBm0, 3429 upstream %v, ack %v",
			i.Rates, map[bool]string{true: "A-law", false: "u-law"}[i.ALaw], -6-i.P2Power,
			-0.5-float64(i.MaxPower)/2, i.Up3429, i.Ack)
		// V.92 both ways
		if p.v92a && i.V92 && !p.v92aOn {
			p.v92aOn = true
			p.logf("INFO0d V.92: V.92 as the analogue modem")
		}
		p.v92aShort2 = p.v92aOn && p.v92aS2Req && i.Short2
		if p.v92aShort2 {
			p.logf("V.92 short phase 2")
		}
	case !p.evInfo0:
		p.rinfo0.Parse(r.frame[:])
		p.evInfo0 = true
		p.info0At = p.total
		r.snap = true
		i := p.rinfo0
		p.logf("INFO0 rates %02x 3429 %v diff %d, power reduction %v, CME %v, 1664 %v, clock %d, ack %v",
			i.Rates, i.Allow3429, i.MaxDiff, i.PowerRed, i.CME, i.C1664, i.Clock, i.Ack)
		// V.92 both ways (INFO0a, Table 16/V.92)
		p.v92On = p.pcm && p.v92 && i.V92
		p.short2 = p.v92On && i.Short2 && p.short2OK && !p.retraining
		if p.pcm {
			p.logf("INFO0a: V.92 %v, short phase 2 %v", i.V92, i.Short2)
		}
		p.x2RemoteInfo0()
	case p.hdxOn:
		p.rinfoh.Parse(r.frame[:])
		p.evInfo1 = true
		i := p.rinfoh
		p.logf("INFOh: symbol rate %d, high %v, TRN %d ms, power reduction %d", i.Baud, i.High, i.Trn*35, i.PowerRed)
	case p.caller:
		p.rinfo1a.Parse(r.frame[:])
		if p.pcm {
			p.ia92.Parse(r.frame[:])
		}
		i := p.rinfo1a
		p.logf("INFO1a: power reduction %d (+%d) dB, preemph %d, max rate %d, md %d",
			i.PowerRed, i.AddPowerRed, i.Preemph, i.MaxRate, i.MD)
		p.evInfo1 = true
	case p.state == p2aX2Mark:
		p.x2MarkerFrame()
	default:
		p.rinfo1c.Parse(r.frame[:])
		for b, x := range p.rinfo1c.R {
			p.logf("INFO1c baud %d high %v preemph %d rate %d", b, x.High, x.Preemph, x.MaxRate)
		}
		p.evInfo1 = true
	}
}

// info0RepeatFrame takes the remote's INFO0 again in phase 2, after its
// first and before INFO1: it has not taken ours (its bit 28, the
// acknowledgement, 0; 11.2.2/V.34), or repeats it a little longer
// having taken it (1).
//
//   - h, n: a history of decisions and their count.
func (p *v34Pump) info0RepeatFrame(h *[ccHist]byte, n int) {
	l := p.info0RxLen()
	if p.retraining || !p.evInfo0 || p.evInfo1 || n < l || p.total-p.info0At < p.ms(60) {
		return
	}
	var fb [v34.Info0dLen]byte
	f := fb[:l]
	lastBits(f, h, n, l)
	if !v34.InfoSyncOK(f) || !v34.InfoCRCOK(f, l-16) {
		return
	}
	if p.evRev && p.total-p.revTime < l*ccSps {
		p.evRev = false
	}
	p.info0At = p.total
	p.info0Rep++
	p.info0RepAck = f[28] != 0
	p.info0Acked = p.info0Acked || p.info0RepAck
	p.logf("INFO0 again from the remote (acknowledging ours: %v)", p.info0RepAck)
}

// info0Resend runs phase 2's recovery (11.2.2.1.1 and 11.2.2.2.1/V.34)
// in our tone before the reversals: the remote's INFO0 again (not those
// that it sent before ours could reach it), or its tone a while without
// its INFO0: ours again, back to back, acknowledging the remote's once
// we have it. It returns whether ours went out again.
//
//   - c: the time in the tone, in samples.
func (p *v34Pump) info0Resend(c int) bool {
	// After the quick connect the analogue modem may come to phase 2
	// after our INFO0d is over: ours once more after its first. Both
	// start 75 ms after TONEq, so its INFO0a ends with ours when it
	// came in time (and has taken ours); then a resend would hide
	// its reversal, and ours, in the frame.
	qcLate := p.qcDone && p.evInfo0 && !p.info0Again && p.info0At-p.info0TxEnd > p.ms(30)
	// A repeat of the remote's INFO0 that acknowledges ours, when our
	// last one already acknowledged the remote's, crossed ours on the
	// line: it counts only 1200 ms after our last INFO0 (on a long line
	// the answerer saw a stale repeat after its A-bar and reversed A
	// again).
	wait := p.ms(400)
	if p.info0RepAck && p.info0Again {
		wait = p.ms(1200)
	}
	repeated := p.info0Rep > 0 && p.total-p.info0TxAt >= wait
	missed := !p.evInfo0 && p.toneBlocks >= 3 && c >= p.ms(500)
	p.info0Rep = 0
	if p.retraining || p.short2 || p.info0Sent >= 16 || !(qcLate || repeated || missed) {
		return false
	}
	switch {
	case qcLate:
		p.logf("INFO0 again (after QC)")
	case !repeated:
		p.logf("INFO0 again (no INFO0 from the remote)")
	case p.info0RepAck:
		p.logf("INFO0 again (the remote's acknowledges ours)")
	default:
		p.logf("INFO0 again (the remote has not taken ours)")
	}
	p.info0Rec, p.info0Recovered = true, true
	p.info0Acked = qcLate || (repeated && p.info0RepAck)
	p.info0Again = p.evInfo0
	p.ccRev = false
	if p.caller {
		p.setState(p2cInfo0)
	} else {
		p.setState(p2aInfo0)
	}
	p.makeInfo0()
	p.ccSend()
	return true
}

// info0More sends another of our INFO0s at the end of one in the
// recovery, until the remote acknowledges ours or stops repeating its
// own (250 ms without it). It returns whether one went out.
func (p *v34Pump) info0More() bool {
	if !p.info0Rec {
		return false
	}
	if p.info0Acked || p.info0Sent >= 16 || (p.evInfo0 && p.total-p.info0At > p.ms(250)) {
		p.info0Rec = false
		return false
	}
	p.info0Again = p.evInfo0
	p.makeInfo0()
	p.ccSend()
	return true
}
