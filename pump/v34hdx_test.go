// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// hdxEnd is one side of a half-duplex test call: its modem, and the
// host that sends and keeps the bits.
type hdxEnd struct {
	h      *V34Hdx
	in     []int16
	ccTx   []byte // control channel bits to send
	ccGot  strings.Builder
	priTx  []byte // primary channel bits to send (then -1)
	priGot strings.Builder
	events []HdxEvent
}

// GetBit gives the next bit to send (HdxHost).
func (e *hdxEnd) GetBit(primary bool) int {
	q := &e.ccTx
	if primary {
		q = &e.priTx
	}
	if len(*q) == 0 {
		if primary {
			return -1
		}
		return 1
	}
	b := (*q)[0]
	*q = (*q)[1:]
	return int(b)
}

// PutBit keeps a received bit (HdxHost).
func (e *hdxEnd) PutBit(primary bool, bit int) {
	if primary {
		e.priGot.WriteByte(byte('0' + bit))
	} else {
		e.ccGot.WriteByte(byte('0' + bit))
	}
}

// Event keeps an event (HdxHost).
func (e *hdxEnd) Event(ev HdxEvent) { e.events = append(e.events, ev) }

// count returns how many times ev came.
func (e *hdxEnd) count(ev HdxEvent) int {
	n := 0
	for _, x := range e.events {
		if x == ev {
			n++
		}
	}
	return n
}

// randBits returns n random bits, framed by a zero after ones so that
// they stand out of the idle ones.
func randBits(rng *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.IntN(2))
	}
	b[0] = 0
	return b
}

// bitString returns bits as text.
func bitString(b []byte) string {
	var s strings.Builder
	for _, x := range b {
		s.WriteByte('0' + x)
	}
	return s.String()
}

// TestV34Hdx runs a half-duplex call between two Go modems: V.8, phase
// 2, the source's training, the control channel both ways, a document
// on the primary channel, and the control channel again.
func TestV34Hdx(t *testing.T) {
	for _, tc := range []struct {
		sending bool
		noise   float64
		delay   int // more samples each way
	}{{true, 20, 0}, {false, 20, 0}, {true, 60, 0}, {false, 60, 0}, {true, 20, 640}, {false, 20, 640}} {
		t.Run(fmt.Sprintf("sending_%v_noise_%v_delay_%d", tc.sending, tc.noise, tc.delay), func(t *testing.T) {
			runHdx(t, tc.sending, tc.noise, tc.delay)
		})
	}
}

// TestV34HdxSilence runs half-duplex calls on digital silence (no line
// noise), at each phase of the line's delay to a symbol of the control
// channel (16 samples at 9600 Hz: about 13 at 8000 Hz), the caller
// sending and polling. The control channel's receiver must find the
// phases of its timing and its carrier, where its loops do not move
// without noise.
func TestV34HdxSilence(t *testing.T) {
	for _, sending := range []bool{true, false} {
		for k := range 14 {
			t.Run(fmt.Sprintf("sending_%v_delay_%d", sending, k), func(t *testing.T) {
				runHdx(t, sending, 0, k)
			})
		}
	}
}

// runHdx runs one half-duplex call.
//
//   - sending: the caller sends the document (else it polls: the
//     answerer sends).
//   - noise: the line noise rms.
//   - delay: the samples that the line adds each way.
func runHdx(t *testing.T, sending bool, noise float64, delay int) {
	rng := rand.New(rand.NewPCG(3, 4))
	ends := [2]*hdxEnd{{in: make([]int16, 160)}, {in: make([]int16, 160)}}
	for i, e := range ends {
		var err error
		side := i
		e.h, err = NewV34Hdx(Config{Caller: i == 0, Log: func(f string, a ...any) {
			if testing.Verbose() {
				t.Logf("%d: "+f, append([]any{side}, a...)...)
			}
		}}, sending, e)
		if err != nil {
			t.Fatal(err)
		}
	}
	src, rec := ends[0], ends[1]
	if !sending {
		src, rec = rec, src
	}
	var l callLine = &line{rng: rand.New(rand.NewPCG(1, 2)), noise: noise, oct: make([]byte, 160)}
	if delay > 0 {
		l = newDelayLine(l, delay)
	}
	out := [2][]int16{make([]int16, 160), make([]int16, 160)}
	ccA, ccB := randBits(rng, 300), randBits(rng, 300)
	doc := randBits(rng, 20000)
	ccC := randBits(rng, 200)
	step := 0
	for frame := range 50 * 40 {
		for i, e := range ends {
			if s := e.h.Process(e.in, out[i]); s == Error {
				t.Fatalf("side %d: Error at frame %d (events %v)", i, frame, e.events)
			}
		}
		l.exchange(ends[0].in, ends[1].in, out[0], out[1])
		switch {
		case step == 0 && src.count(HdxCCUp) == 1 && rec.count(HdxCCUp) == 1:
			// the control channel both ways
			src.ccTx, rec.ccTx = append([]byte(nil), ccA...), append([]byte(nil), ccB...)
			step = 1
		case step == 1 && strings.Contains(rec.ccGot.String(), bitString(ccA)) &&
			strings.Contains(src.ccGot.String(), bitString(ccB)):
			// the document
			src.priTx = append([]byte(nil), doc...)
			src.h.Primary()
			step = 2
		case step == 2 && rec.count(HdxPrimaryDown) == 1 && src.count(HdxCCUp) == 2 && rec.count(HdxCCUp) == 2:
			// the control channel again
			rec.ccTx = append([]byte(nil), ccC...)
			step = 3
		case step == 3 && strings.Contains(src.ccGot.String(), bitString(ccC)):
			step = 4
		}
		if step == 4 {
			break
		}
	}
	if !src.h.Source() || rec.h.Source() || !rec.h.On() {
		t.Fatalf("roles: source %v %v, on %v", src.h.Source(), rec.h.Source(), rec.h.On())
	}
	if step < 4 {
		t.Fatalf("stopped at step %d (source events %v, recipient %v)", step, src.events, rec.events)
	}
	if !strings.Contains(rec.priGot.String(), bitString(doc)) {
		t.Errorf("the document did not come whole (%d bits)", rec.priGot.Len())
	}
	if r := src.h.Rate(); r < 28800 {
		t.Errorf("primary channel at %d bit/s", r)
	}
	t.Logf("primary channel %d bit/s", src.h.Rate())
}

// delayLine adds a delay each way to a line.
type delayLine struct {
	l    callLine
	c, a []int16 // the samples in flight to the caller and to the answerer
}

// newDelayLine returns l with n more samples of delay each way.
func newDelayLine(l callLine, n int) *delayLine {
	return &delayLine{l: l, c: make([]int16, n), a: make([]int16, n)}
}

// exchange passes the frames through the line, then through the delay.
func (d *delayLine) exchange(cIn, aIn, cOut, aOut []int16) {
	c, a := make([]int16, len(cIn)), make([]int16, len(aIn))
	d.l.exchange(c, a, cOut, aOut)
	d.c, d.a = append(d.c, c...), append(d.a, a...)
	copy(cIn, d.c)
	copy(aIn, d.a)
	d.c, d.a = d.c[len(cIn):], d.a[len(aIn):]
}
