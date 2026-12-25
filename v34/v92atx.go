// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The PCM upstream transmitter of the V.92 analogue modem, a port of
// dsp/v92a.cpp. It sends PAM symbols at 8000 a second, one for each
// sample of the network's codec, on our line at 8000 Hz (or 9600 Hz).
// Each symbol is a sinc pulse cut at 4000 Hz: where the network's codec
// samples it, the pulses of the other symbols are at their zeros. The
// symbol clock is the network's, as our PCM receiver measures it
// (SetPPM). The fractional extensions of Su-bar move the symbols later
// by part of a symbol.
//
// Phase 3 (9.5.2/V.92): Ru, Ru-bar, TRN1u, Ja until JaStop, then
// silence; Su, Su-bar of 24.5 T, Su until JpReq, Su-bar of 24 T and
// Jp's fraction, the second TRN1u (the data frames count from its first
// symbol) until TrnStop, CPt until RiSeen, then E1u. Phase 4
// (9.6.2/V.92): TRN2u on 4 points, then the sequences (SUVu, CPu) on
// them, each the caller's next or the same again, E2u, and the data
// mode: B1u, then the data (6.4/V.92: the modulus encoder, the trellis
// code, the precoder and the prefilter of the digital modem's CPd).

const (
	v92aSpan  = 16   // the symbols of the pulse at each side
	v92aP     = 64   // the points of its table for each symbol
	v92aRing  = 64   // the symbols kept (a power of 2, over 2 v92aSpan + 2)
	v92aKMax  = 72   // the most bits of a data frame: K = 2 (drn + 17), drn 19
	v92aBits  = 2800 // Ja's DIL descriptor, or CPt
	v92aSuCut = 3200 // Hz: the cut of the pulse of Su and Su-bar
	v92aHist  = V92PMax + 1
)

// The segments of the transmitter.
const (
	V92ASil   = iota
	V92ARu    // 384 T, then Ru-bar 24 T
	V92ARuBar //
	V92ATrn1  // TRN1u: 2040 T, then Ja; the second until TrnStop, then CPt
	V92AJa    // until JaStop, at a 12 bit boundary
	V92ASu    // 144 T; the second until JpReq
	V92ASuBar // 24.5 T; the second 24 T and JpFrac
	V92ACPt   // 24 ones, CPt until RiSeen
	V92AE1u   // a data frame of zeros, then TRN2u
	V92ATrn2  // until Trn2Stop, then the sequences
	V92ASeq   // Bits again and again, Nxt (if any) after each; E2u once E2uReq
	V92AE2u   // a data frame of zeros, then data
	V92AData  // B1u, then the link's bits; Ru at a data frame's start once RuReq
)

// The sources of the data mode's frames (V92ATx.Dsrc).
const (
	V92ADLink = iota // B1u's 48 frames of ones, then the link's
	V92ADRm          // RM, RM'
	V92ADSeq         // SUVu, CPus
	V92ADE2u
	V92ADFB1u
)

// V92ACpdOK tells whether the transmitter can take the CPd d (Table
// 30/V.92): drn 1 to 19, trellis 0 to 2, each interval's constellation
// one that the CPd has, its moduli enough for its bits, and each class
// within its points: on the 4th symbol of a trellis frame (3, 7 and 11)
// the classes are 2 M apart, thus M at most LC there.
func V92ACpdOK(d *V92Cpd) bool {
	ok := d.Drn >= 1 && d.Drn <= 19 && d.Trellis >= 0 && d.Trellis <= 2 &&
		d.NCon >= 1 && d.NCon <= 6 && d.G > 0
	for i := 0; i < 6 && ok; i++ {
		ok = d.Con[i] >= 0 && d.Con[i] < d.NCon
	}
	lm := 0.0
	for i := 0; i < 12 && ok; i++ {
		lc := d.Lc[d.Con[i%6]]
		most := 2 * lc
		if i%4 == 3 {
			most = lc
		}
		ok = d.M[i] >= 1 && lc > 0 && d.M[i] <= most
		lm += math.Log2(float64(d.M[i]))
	}
	return ok && lm >= float64(2*(d.Drn+17))-1e-9
}

// V92ATx is the PCM upstream transmitter.
type V92ATx struct {
	rate int     // the line's, 8000 or 9600
	lu   float32 // LU (8.5.7/V.92) on the line
	t    float64 // line samples a symbol
	// pulse is the Blackman windowed sinc of the symbols; pulseSu that
	// of Su and Su-bar, cut at v92aSuCut, thus without Su's 4000 Hz
	// part. Half a symbol from the codec's instants (after the first
	// Su-bar), that part goes over a reversal as a long wave of large
	// samples, and a digital modem that looks for the reversal in 6
	// samples does not find it.
	pulse, pulseSu [2*v92aSpan*v92aP + 2]float32
	// the symbols out, by symbol, at their times (line samples), and
	// whether they have Su's pulse
	a     [v92aRing]float32
	suP   [v92aRing]bool
	at    [v92aRing]float64
	nsym  int
	tnext float64 // the time of the next symbol
	delay float64 // symbols to move it later by
	m     int     // line samples out

	Seg    int // V92ASil...
	N      int // symbols in the segment
	second bool
	suK    int // the position in Su's pattern
	scr    uint32
	lastD  int // the differential encoder: 1 negative
	Bits   []byte
	bn     int // the bits of Ja or CPt sent
	// requests of the pump
	JaStop, JpReq, TrnStop, RiSeen bool
	JpFrac                         float64 // of a symbol
	Next                           bool    // E1u is made
	nextAt                         float64 // the time of its last symbol
	// phase 4
	Trn2Stop bool
	Nxt      []byte // nil: the current sequence again
	pos      int
	Seqs     int // the sequences sent whole
	E2uReq   bool
	// a rate renegotiation (9.8/V.92): Ru at the next data frame's
	// start (RuReq), its Ru-bar then on to TRN2u (rn)
	RuReq, rn bool
	// A fast parameter exchange (9.9/V.92) in the data mode: RM at the
	// next data frame's start (FpeReq), its 32 frames and RM''s 2, then
	// the sequences (Bits, Nxt as in phase 4, each a whole number of
	// data frames) from a cleared scrambler and sign of the modulus
	// encoder, E2u after one once E2uReq, FB1u's 48 frames of ones,
	// then B1u and the data on CpdNew.
	FpeReq   bool
	Dsrc     int // V92AD...
	dsrcN    int
	CpdNew   V92Cpd
	B1uNext  bool
	FpeReset bool // the precoder and the prefilter start anew at SUVu
	// The data mode: the CPd, the link's bits, the frames sent (B1u
	// the first 48), the data frame interval, the modulus encoder's K
	// and the memory of its sign, the trellis encoder's state and the
	// frame's points, the filters' past (u, x, v by symbol).
	Cpd        V92Cpd
	Get        func(bits []byte)
	K          int
	Frames     int
	fi         int
	kq         [12]int
	dprev      int
	tstate     int
	eta        [4]int
	uh, xh, vh [v92aHist]float64
	dn         int
}

// sincCut is a sinc cut at c of the half symbol rate (1: 4000 Hz) with
// unit gain at 0 Hz, at u symbols from its centre.
func sincCut(u, c float64) float64 {
	x := math.Pi * c * u
	if math.Abs(x) < 1e-12 {
		return c
	}
	return c * math.Sin(x) / x
}

// Init makes the transmitter silent on a line.
//
//   - rate: the line's sample rate, 8000 or 9600.
//   - lu: LU on the line.
func (t *V92ATx) Init(rate int, lu float32) {
	*t = V92ATx{rate: rate, lu: lu}
	for i := 0; i <= 2*v92aSpan*v92aP; i++ {
		u := float64(i)/v92aP - v92aSpan
		x := math.Pi * u / v92aSpan
		w := 0.42 + 0.5*math.Cos(x) + 0.08*math.Cos(2*x)
		t.pulse[i] = float32(sincCut(u, 1) * w)
		t.pulseSu[i] = float32(sincCut(u, v92aSuCut/4000.0) * w)
	}
	t.SetPPM(0)
	t.Seg = V92ASil
}

// SetPPM sets the network's clock against ours, in parts per million
// (the PCM receiver's).
func (t *V92ATx) SetPPM(ppm float64) {
	t.t = float64(t.rate) / 8000 * (1 + ppm*1e-6)
}

// Segment starts the segment s from its next symbol: Ru, Su and TRN1u
// restart their patterns (the first Su and the second TRN1u the counts
// of the second ones), Ja and CPt their bits.
func (t *V92ATx) Segment(s int) {
	if s == V92ASu && t.Seg != V92ASuBar {
		t.suK = 0
		t.second = false
	}
	switch s {
	case V92ATrn1, V92ATrn2:
		t.scr = 0
	case V92AJa, V92ACPt:
		t.bn = 0
	case V92ARu:
		t.second = false
	case V92ASeq:
		t.pos = 0
	case V92AData:
		t.fi = 0
		t.dn = 0
		t.dataReset()
	}
	t.Seg = s
	t.N = 0
}

// sign returns the symbol of the level l with the differential
// encoder's sign.
func (t *V92ATx) sign(l float32) float32 {
	if t.lastD != 0 {
		return -l
	}
	return l
}

// dbit returns the symbol of a bit scrambled (GPA) and differentially
// encoded.
func (t *V92ATx) dbit(bit int) float32 {
	t.lastD ^= dsp.Scramble(&t.scr, dsp.ScrGPA, bit)
	return t.sign(t.lu)
}

// trn returns a symbol of TRN1u: scrambled ones, 0 positive.
func (t *V92ATx) trn() float32 {
	t.lastD = dsp.Scramble(&t.scr, dsp.ScrGPA, 1)
	return t.sign(t.lu)
}

// sym4 returns a symbol of the 4 points of TRN2u (Table 28/V.92) from
// two bits in the order of time: the first is the LSB (the magnitude,
// 3 / sqrt 5 for 1), the second the MSB (the sign, differentially
// encoded); both scrambled.
func (t *V92ATx) sym4(first, second int) float32 {
	m := dsp.Scramble(&t.scr, dsp.ScrGPA, first)
	t.lastD ^= dsp.Scramble(&t.scr, dsp.ScrGPA, second)
	l := float32(0.4472136)
	if m != 0 {
		l = 1.3416408
	}
	return t.sign(l * t.lu)
}

// seqBits returns the bit at pos of the sequence, the pattern of 24
// ones before it.
func (t *V92ATx) seqBit() int {
	if t.bn < 24 {
		return 1
	}
	return int(t.Bits[(t.bn-24)%len(t.Bits)])
}

// nextSeq moves the sequences on: a whole one sent, Nxt (if any) in its
// place.
func (t *V92ATx) nextSeq() {
	t.Seqs++
	t.pos = 0
	if t.Nxt != nil {
		t.Bits = append(t.Bits[:0], t.Nxt...)
		t.Nxt = nil
	}
}

// symbol returns the next symbol, and starts the segment after it once
// it is the last.
func (t *V92ATx) symbol() float32 {
	su := [6]float32{1, 0, 1, -1, 0, -1}
	a15 := 1.2247449 * t.lu
	var y float32
	switch t.Seg {
	case V92ASil:
	case V92ARu, V92ARuBar:
		k := t.N % 6
		y = -t.lu
		if (k < 3) == (t.Seg == V92ARu) {
			y = t.lu
		}
		// (TRN2u's differential encoder goes on from its sign)
		t.lastD = b2i(y < 0)
		if t.Seg == V92ARu && t.N+1 == 384 {
			t.Segment(V92ARuBar)
			return y
		}
		if t.Seg == V92ARuBar && t.N+1 == 24 {
			// a renegotiation's: TRN2u (9.8.2/V.92)
			if t.rn {
				t.Segment(V92ATrn2)
			} else {
				t.Segment(V92ATrn1)
			}
			return y
		}
	case V92ATrn1:
		y = t.trn()
		if !t.second && t.N+1 == 2040 {
			t.Segment(V92AJa)
			return y
		}
		if t.second && t.TrnStop && t.N+1 >= 2040 && (t.N+1)%12 == 0 {
			t.Segment(V92ACPt)
			return y
		}
	case V92AJa:
		y = t.dbit(t.seqBit())
		t.bn++
		if t.JaStop && t.bn%12 == 0 {
			t.Segment(V92ASil)
			return y
		}
	case V92ASu, V92ASuBar:
		y = su[t.suK%6] * a15
		if t.Seg == V92ASuBar {
			y = -y
		}
		t.suK++
		if t.Seg == V92ASu && !t.second && t.N+1 == 144 {
			t.Segment(V92ASuBar)
			return y
		}
		if t.Seg == V92ASu && t.second && t.JpReq && t.suK%12 == 0 {
			t.Segment(V92ASuBar)
			return y
		}
		if t.Seg == V92ASuBar && t.N+1 == 24 {
			// the first: half a symbol more, Su again; the second:
			// Jp's fraction, TRN1u
			if !t.second {
				t.delay += 0.5
				t.Segment(V92ASu)
			} else {
				t.delay += t.JpFrac
				t.Segment(V92ATrn1)
			}
			t.second = true
			return y
		}
	case V92ACPt:
		y = t.dbit(t.seqBit())
		t.bn++
		if t.RiSeen && t.bn > 24 && (t.bn-24)%len(t.Bits) == 0 {
			t.Segment(V92AE1u)
			return y
		}
	case V92AE1u:
		y = t.dbit(0)
		if t.N+1 == 12 {
			t.Segment(V92ATrn2)
			t.Next = true
			return y
		}
	case V92ATrn2:
		y = t.sym4(1, 1)
		if t.Trn2Stop && (t.N+1)%12 == 0 {
			t.Segment(V92ASeq)
			return y
		}
	case V92ASeq:
		y = t.sym4(int(t.Bits[t.pos]), int(t.Bits[t.pos+1]))
		t.pos += 2
		if t.pos >= len(t.Bits) {
			t.nextSeq()
			if t.E2uReq {
				t.Segment(V92AE2u)
				return y
			}
		}
	case V92AE2u:
		y = t.sym4(0, 0)
		if t.N+1 == 12+t.Cpd.E2uExtend {
			t.Segment(V92AData)
			return y
		}
	case V92AData:
		if t.RuReq && t.fi == 0 {
			t.RuReq = false
			t.rn = true
			t.Segment(V92ARu)
			return t.symbol()
		}
		return t.dataSymbol()
	}
	t.N++
	return y
}

// point returns the point e (-LC to LC - 1, the negative ones negative)
// of the constellation c.
func (t *V92ATx) point(c, e int) float64 {
	if e >= 0 {
		return float64(t.Cpd.Pts[c][e])
	}
	return -float64(t.Cpd.Pts[c][-e-1])
}

// div sets z to z / m and returns the remainder.
func (z *v92Big) div(m uint32) uint32 {
	var r uint64
	for i := 3; i >= 0; i-- {
		r = r<<32 | uint64(z[i])
		z[i] = uint32(r / uint64(m))
		r %= uint64(m)
	}
	return uint32(r)
}

// dataReset starts B1u (8.7.1/V.92): the scrambler, the modulus
// encoder, the trellis code, the precoder and the prefilter from zero,
// B1u in data frame interval 0.
func (t *V92ATx) dataReset() {
	t.scr = 0
	// (V92ACpdOK refuses a larger drn)
	t.K = min(2*(t.Cpd.Drn+17), v92aKMax)
	t.Frames = 0
	t.dprev = 0
	t.tstate = 0
	t.Dsrc = V92ADLink
	t.filtersReset()
}

// filtersReset clears the past of the precoder and the prefilter.
func (t *V92ATx) filtersReset() {
	t.uh, t.xh, t.vh = [v92aHist]float64{}, [v92aHist]float64{}, [v92aHist]float64{}
}

// dataFrame makes a data frame's K bits (B1u's ones the first 48
// frames; in a fast parameter exchange the sequences', E2u's zeros,
// FB1u's ones; RM and RM' their own Ki) scrambled, through the modulus
// encoder (6.4.1/V.92) into kq: the sign of R (above (M - 1) / 2)
// differentially encoded, R turned over (M - 1 - R) when the last
// frame's was 1.
func (t *V92ATx) dataFrame() {
	// Table 25 and 26/V.92: RM's Ki, 1 for M - 1
	rm := [12]byte{1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 0, 0}
	rmp := [12]byte{0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 0}
	var b [v92aKMax]byte
	if t.B1uNext {
		t.B1uNext = false
		t.Cpd = t.CpdNew
		t.E2uReq = false
		t.dataReset()
	}
	if t.Dsrc == V92ADLink && t.FpeReq {
		t.FpeReq = false
		t.Dsrc = V92ADRm
		t.dsrcN = 0
	}
	if t.Dsrc == V92ADRm {
		// 384 T of RM, 24 T of RM'
		for j := range 12 {
			k := rmp[j]
			if t.dsrcN < 32 {
				k = rm[j]
			}
			t.kq[j] = 0
			if k != 0 {
				t.kq[j] = t.Cpd.M[j] - 1
			}
		}
		if t.dsrcN++; t.dsrcN == 34 {
			// SUVu next, from a cleared scrambler and sign
			t.Dsrc = V92ADSeq
			t.dsrcN = 0
			t.pos = 0
			t.scr = 0
			t.dprev = 0
			if t.FpeReset {
				t.filtersReset()
			}
		}
		return
	}
	bits := b[:t.K]
	switch {
	case t.Dsrc == V92ADSeq:
		for j := range bits {
			bits[j] = t.Bits[t.pos]
			if t.pos++; t.pos >= len(t.Bits) {
				t.nextSeq()
			}
		}
		// (whole sequences end on a frame's end: E2u after)
		if t.E2uReq && t.pos == 0 {
			t.Dsrc = V92ADE2u
			t.dsrcN = 0
		}
	case t.Dsrc == V92ADE2u:
		clear(bits)
		t.Dsrc = V92ADFB1u
		t.dsrcN = 0
	case t.Dsrc == V92ADFB1u:
		for j := range bits {
			bits[j] = 1
		}
		// B1u on the new CPd after the 48th, everything anew
		if t.dsrcN++; t.dsrcN == 48 {
			t.B1uNext = true
		}
	case t.Frames < 48:
		for j := range bits {
			bits[j] = 1
		}
	default:
		t.Get(bits)
	}
	if t.Dsrc == V92ADLink {
		t.Frames++
	}
	var r, mt, m1, r2 v92Big
	for j, bit := range bits {
		if dsp.Scramble(&t.scr, dsp.ScrGPA, int(bit)) != 0 {
			r[j>>5] |= 1 << (j & 31)
		}
	}
	mt[0] = 1
	for j := range 12 {
		mt.mulAdd(uint32(t.Cpd.M[j]), 0)
	}
	// M - 1, and 2 R
	m1[0] = 1
	m1.rsub(&mt)
	r2 = r
	r2.mulAdd(2, 0)
	s := b2i(r2.cmp(&m1) > 0)
	if t.dprev != 0 {
		r.rsub(&m1)
	}
	t.dprev ^= s
	for j := range 12 {
		t.kq[j] = int(r.div(uint32(t.Cpd.M[j])))
	}
}

// shift moves the past h on by one, v the newest.
func shift(h *[v92aHist]float64, v float64) {
	copy(h[1:], h[:v92aHist-1])
	h[0] = v
}

// dataSymbol returns a symbol of the data mode (6.4.2/V.92): of the
// class of its K (on a trellis frame's 4th symbol with the parity that
// the trellis code's Y0 asks for) the point that keeps the precoder's
// output least; the precoder's output through the prefilter, times G,
// in LU.
func (t *V92ATx) dataSymbol() float32 {
	d := &t.Cpd
	z1, p1, z2, p2 := &d.Coef[0], &d.Coef[1], &d.Coef[2], &d.Coef[3]
	// (a new CPd comes in at a frame's start)
	if t.fi == 0 {
		t.dataFrame()
	}
	c := d.Con[t.fi%6]
	lc := d.Lc[c]
	M := d.M[t.fi]
	k := t.fi % 4
	// the past's part of the precoder's output
	var fb float64
	for i := 1; i <= d.Len[0]; i++ {
		fb += float64(z1[i-1]) / 32768 * t.uh[i-1]
	}
	for i := 1; i <= d.Len[1]; i++ {
		fb += float64(p1[i-1]) / 16384 * t.xh[i-1]
	}
	e, step := t.kq[t.fi], M
	if k == 3 {
		e = 2*t.kq[t.fi] + (t.eta[0]+t.eta[1]+t.eta[2]+t.tstate&1)&1
		step = 2 * M
	}
	// the members of the class from -LC up
	e -= (e + lc + step - 1) / step * step
	for e < -lc {
		e += step
	}
	best, bd := e, math.Inf(1)
	for ; e <= lc-1; e += step {
		if dd := math.Abs(t.point(c, e) + fb); dd < bd {
			bd, best = dd, e
		}
	}
	t.eta[k] = best
	u := t.point(c, best)
	x := u + fb
	// the prefilter
	shift(&t.uh, u)
	shift(&t.xh, x)
	var v float64
	for i := 0; i < d.Len[2]; i++ {
		v += float64(z2[i]) / 32768 * t.xh[i]
	}
	for i := 1; i <= d.Len[3]; i++ {
		v += float64(p2[i-1]) / 16384 * t.vh[i-1]
	}
	shift(&t.vh, v)
	if k == 3 {
		l0 := SubsetLabel(2*t.eta[0]+1, 2*t.eta[1]+1)
		l1 := SubsetLabel(2*t.eta[2]+1, 2*t.eta[3]+1)
		t.tstate = TrellisNext(16<<d.Trellis, t.tstate, ConvIn(l0, l1))
	}
	t.fi = (t.fi + 1) % 12
	t.dn++
	t.N++
	return float32(float64(t.lu) * d.G * v)
}

// Sample returns the next line sample: the symbols whose pulses reach it
// made, then their sum at it.
func (t *V92ATx) Sample() float32 {
	reach := v92aSpan * t.t
	for t.tnext <= float64(t.m)+reach {
		r := t.nsym & (v92aRing - 1)
		was := t.Next
		t.suP[r] = t.Seg == V92ASu || t.Seg == V92ASuBar
		t.a[r] = t.symbol()
		t.at[r] = t.tnext
		if t.Next && !was {
			t.nextAt = t.tnext
		}
		t.nsym++
		t.tnext += t.t * (1 + t.delay)
		t.delay = 0
	}
	var y float32
	first := max(t.nsym-v92aRing, 0)
	md := float64(t.m)
	for j := t.nsym - 1; j >= first; j-- {
		r := j & (v92aRing - 1)
		u := (md - t.at[r]) / t.t
		ar := t.a[r]
		if u >= v92aSpan {
			break
		}
		if u <= -v92aSpan || ar == 0 {
			continue
		}
		p := &t.pulse
		if t.suP[r] {
			p = &t.pulseSu
		}
		f := (u + v92aSpan) * v92aP
		i := int(f)
		y += ar * (p[i] + float32(f-float64(i))*(p[i+1]-p[i]))
	}
	t.m++
	return y
}

// E1uSent tells that E1u is on the line, its last pulse out (the
// symbols are made v92aSpan ahead of it).
func (t *V92ATx) E1uSent() bool {
	return t.Next && float64(t.m) > t.nextAt+v92aSpan*t.t
}
