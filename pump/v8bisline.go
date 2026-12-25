// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/v8bis"
)

// The signals and the messages of V.8 bis on the line, a port of
// dsp/v8bis.cpp (the messages themselves are in package v8bis).
//
//   - The signals (7.1): segment 1 is a dual tone (one pair for the
//     initiating station, one for the responding station), and segment
//     2 a single tone that names the signal.
//   - The messages (7.2): V.21 (the initiating station on the low
//     channel, the responding station on the high channel), 100 ms of
//     mark, flags, the HDLC frame with its FCS and stuffed zeros, flags.

// The signals of V.8 bis (Tables 1 and 2).
const (
	SigNone = iota
	SigMRe
	SigMRd
	SigCRe
	SigCRd
	SigESi
	SigESr
)

// sigNames are the names of the signals for the log.
var sigNames = [...]string{"none", "MRe", "MRd", "CRe", "CRd", "ESi", "ESr"}

// SigName returns the name of a signal for the log.
//
//   - s: the signal.
func SigName(s int) string {
	if s >= 0 && s < len(sigNames) {
		return sigNames[s]
	}
	return "?"
}

// The levels (peak amplitudes): the messages and the "d" signals at
// the level of V.8, about -14.5 dBm0; MRe and CRe at -22 dBm0, 12 to 15
// dB below the nominal permitted power (7.1.4).
const (
	v8bisAmpMsg = 4225
	v8bisAmpE   = 1773
)

// v8bisSeg2Hz are the tones of segment 2 by signal (Table 2).
var v8bisSeg2Hz = [...]float32{0, 650, 1150, 400, 1900, 980, 1650}

// v8bisRxHz are the tones of the detector: the two pairs of segment 1
// (Table 1), then those of segment 2.
var v8bisRxHz = [v8bisNG]float32{1375, 2002, 1529, 2225, 650, 1150, 400, 1900, 980, 1650}

const v8bisNG = 10

// v8bisSigTx sends a signal: segment 1 (400 ms) on the initiating pair
// or the responding pair, then segment 2 (100 ms) on its tone. ESi and
// ESr have no segment 2: the preamble of the message that follows is it
// (7.2.4).
type v8bisSigTx struct {
	a, b, c       dsp.Osc
	n, seg1, seg2 int
	amp           float32
}

// init starts a signal.
//
//   - s: the signal.
//   - initiating: from the initiating station.
//   - amp: the peak level (each tone of segment 1 half its power).
//   - rate: the sample rate.
func (t *v8bisSigTx) init(s int, initiating bool, amp float32, rate int) {
	*t = v8bisSigTx{amp: amp}
	if initiating {
		t.a.SetFreq(1375, rate)
		t.b.SetFreq(2002, rate)
	} else {
		t.a.SetFreq(1529, rate)
		t.b.SetFreq(2225, rate)
	}
	if s > 0 && s < len(v8bisSeg2Hz) {
		t.c.SetFreq(v8bisSeg2Hz[s], rate)
	}
	t.seg1 = dsp.MsToSamples(400, rate)
	if s != SigESi && s != SigESr {
		t.seg2 = dsp.MsToSamples(100, rate)
	}
}

// done tells that all of the signal went out.
func (t *v8bisSigTx) done() bool { return t.n >= t.seg1+t.seg2 }

// next returns the next sample, 0 when the signal is done.
func (t *v8bisSigTx) next() float32 {
	if t.done() {
		return 0
	}
	var y float32
	if t.n < t.seg1 {
		y = t.amp * 0.7071 * (t.a.Next() + t.b.Next())
	} else {
		y = t.amp * t.c.Next()
	}
	t.n++
	return y
}

// The pairs that the signal detector listens for.
const (
	v8bisPairInit = 1
	v8bisPairResp = 2
)

// v8bisSigRx finds the signals: segment 1 of the pairs that it listens
// for, 180 ms of it at least, then within 80 ms the tone of segment 2
// for 40 ms.
type v8bisSigRx struct {
	g           [v8bisNG]dsp.Goertzel
	len, pairs  int
	pair        int // the pair whose segment 1 is on (0 none)
	seg1, after int // its blocks, the blocks since it ended
	tone, seg2  int // the tone of segment 2 (index in g), its blocks
	energy      float32
}

// init sets the detector up for 10 ms blocks.
//
//   - rate: the sample rate.
//   - pairs: v8bisPairInit, v8bisPairResp or both.
func (r *v8bisSigRx) init(rate, pairs int) {
	*r = v8bisSigRx{len: rate / 100, pairs: pairs}
	for i := range r.g {
		r.g[i].Init(v8bisRxHz[i], r.len, rate)
	}
}

// seg1On tells that segment 1 of a pair is on (180 ms of it).
func (r *v8bisSigRx) seg1On() bool { return r.seg1 >= 18 }

// run takes a sample. It returns a signal when one ended, else SigNone.
//
//   - x: the sample.
func (r *v8bisSigRx) run(x float32) int {
	done := false
	for i := range r.g {
		done = r.g[i].Run(x)
	}
	// the power of the block, from the same samples
	r.energy += x * x
	if !done {
		return SigNone
	}
	s := r.block(r.energy / float32(r.len))
	r.energy = 0
	return s
}

// v8bisInitSig and v8bisRespSig are the signals of the tones of
// segment 2 after the initiating pair and after the responding pair.
var (
	v8bisInitSig = [...]int{SigMRe, SigMRd, SigCRe, SigCRd, SigESi, SigNone}
	v8bisRespSig = [...]int{SigNone, SigMRd, SigNone, SigCRd, SigNone, SigESr}
)

// block decides a 10 ms block: segment 1 is on when both tones of a
// pair have most of the block and neither is weak; segment 2 is one tone
// with most of the block after it.
//
//   - bp: the mean square of the block.
func (r *v8bisSigRx) block(bp float32) int {
	min := dsp.TonePower(150)
	on := 0
	for k := range 2 {
		if r.pairs&(1<<k) == 0 {
			continue
		}
		p1, p2 := r.g[2*k].Power, r.g[2*k+1].Power
		if p1+p2 > 0.7*bp && p1 > 0.15*bp && p2 > 0.15*bp && p1+p2 > min {
			on = k + 1
			break
		}
	}
	if on != 0 {
		if on != r.pair {
			r.seg1 = 0
		}
		r.pair = on
		r.seg1++
		r.after, r.seg2 = 0, 0
		return SigNone
	}
	if !r.seg1On() {
		r.seg1, r.pair = 0, 0
		return SigNone
	}
	t := 4
	for i := 5; i < v8bisNG; i++ {
		if r.g[i].Power > r.g[t].Power {
			t = i
		}
	}
	if r.g[t].Power > 0.7*bp && r.g[t].Power > min {
		if t == r.tone {
			r.seg2++
		} else {
			r.seg2 = 1
		}
		r.tone = t
	} else {
		r.seg2 = 0
	}
	if r.seg2 >= 4 {
		s := v8bisRespSig[r.tone-4]
		if r.pair == 1 {
			s = v8bisInitSig[r.tone-4]
		}
		r.seg1, r.pair, r.seg2 = 0, 0, 0
		return s
	}
	// segment 2 starts within 80 ms of the end of segment 1
	if r.after++; r.after > 8 {
		r.seg1, r.pair, r.seg2 = 0, 0, 0
	}
	return SigNone
}

// v8bisMsgTx sends messages on V.21: each with 100 ms of mark, three
// flags, the frame and two flags, one after another (CL then MS) with
// no gap.
type v8bisMsgTx struct {
	fsk      FskBitTx
	hdlc     link.HdlcTx
	q        [][]byte // the messages to send
	at       int      // the message that goes out
	preamble int      // bits of mark left
	framed   bool     // its frame went to the HDLC transmitter
	amp      float32
	rate     int
	high     bool
}

// init sets up the transmitter.
//
//   - high: the high channel of V.21 (the responding station).
//   - amp: the peak level.
//   - rate: the sample rate.
func (t *v8bisMsgTx) init(high bool, amp float32, rate int) {
	*t = v8bisMsgTx{amp: amp, rate: rate, high: high}
	t.hdlc.Next = func(buf []byte) int {
		if t.framed || t.at >= len(t.q) {
			return -1
		}
		t.framed = true
		return copy(buf, t.q[t.at])
	}
}

// idle tells that there is nothing (more) to send.
func (t *v8bisMsgTx) idle() bool { return t.at >= len(t.q) }

// send queues a message after those before it.
//
//   - m: the information field.
func (t *v8bisMsgTx) send(m []byte) {
	wasIdle := t.idle()
	t.q = append(t.q, m)
	if wasIdle {
		t.start()
	}
}

// start starts the message at t.at: its preamble, then its flags and
// frame.
func (t *v8bisMsgTx) start() {
	t.preamble = 30 // 100 ms of mark
	t.framed = false
	t.hdlc.Start(v8bis.MaxInfo, 24, 16)
	mark, space := float32(980), float32(1180)
	if t.high {
		mark, space = 1650, 1850
	}
	t.fsk.Init(mark, space, t.amp, 300, t.rate)
	t.fsk.SetPhase(1)
}

// bit returns the next bit on the line, -1 at the end of a message.
func (t *v8bisMsgTx) bit() int {
	if t.preamble > 0 {
		t.preamble--
		return 1
	}
	return t.hdlc.Bit() // (link.HdlcBitEnd is -1)
}

// next returns the next sample, 0 when there is nothing to send.
func (t *v8bisMsgTx) next() float32 {
	if t.idle() {
		return 0
	}
	y := t.fsk.Sample(t.bit)
	if t.fsk.Ended {
		// the next message at once (CL-MS)
		if t.at++; t.at < len(t.q) {
			t.start()
		} else {
			t.q, t.at = t.q[:0], 0
		}
	}
	return y
}

// v8bisMsgRx takes messages on the other channel of V.21: a frame with
// a good FCS is a message, a frame with a bad FCS an invalid frame.
type v8bisMsgRx struct {
	demod FskDemod
	hdlc  link.HdlcRx
	msgs  [][]byte
	bad   int
}

// init sets up the receiver.
//
//   - high: the high channel (from the responding station).
//   - rate: the sample rate.
func (r *v8bisMsgRx) init(high bool, rate int) {
	mark, space := float32(980), float32(1180)
	if high {
		mark, space = 1650, 1850
	}
	r.demod.Init(mark, space, 300, rate)
	r.msgs, r.bad = nil, 0
	r.hdlc.Init(v8bis.MaxInfo+2, func(d []byte, whole bool) {
		// (flags back to back, or a few bits before the first flag)
		if len(d) < 3 {
			return
		}
		if !whole || link.FCS16(d) != link.FCS16Good {
			r.bad++
			return
		}
		r.msgs = append(r.msgs, append([]byte(nil), d[:len(d)-2]...))
	})
}

// run takes a sample.
//
//   - x: the sample.
func (r *v8bisMsgRx) run(x float32) {
	b := r.demod.Run(x)
	if b < 0 {
		return
	}
	// (no carrier: marks, which the receiver takes as idle)
	if !r.demod.Carrier {
		b = 1
	}
	r.hdlc.Bit(b)
}
