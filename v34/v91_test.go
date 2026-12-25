// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// v91Line is one direction of a G.711 network between two V.91 modems:
// the sender's law, the receiver's law (a conversion between), robbed
// bits, and a delay.
type v91Line struct {
	from, to g711.Law
	robbed   bool // the low bit of every sixth mu-law octet is lost
	fifo     []int16
	k        int
}

// run sends x into the line and returns what comes out at the far end.
//
//   - x: the sender's linear sample.
func (l *v91Line) run(x int16) int16 {
	c := g711.EncodeSM(l.from, int32(x))
	y := g711.DecodeOctet(l.from, c)
	if l.to != l.from {
		y = g711.DecodeOctet(l.to, g711.EncodeSM(l.to, int32(y)))
	}
	if l.robbed && l.to == g711.ULaw && l.k%6 == 5 {
		y = g711.DecodeOctet(l.to, g711.EncodeSM(l.to, int32(y))|1)
	}
	l.k++
	l.fifo = append(l.fifo, y)
	y = l.fifo[0]
	l.fifo = l.fifo[1:]
	return y
}

// v91Data is a data stream: random bits out, the bits received kept.
type v91Data struct {
	rng  *rand.Rand
	sent []byte
	got  []byte
}

func (d *v91Data) get(b []byte) {
	for i := range b {
		b[i] = byte(d.rng.IntN(2))
	}
	d.sent = append(d.sent, b...)
}

func (d *v91Data) put(b []byte) { d.got = append(d.got, b...) }

// v91End is one modem of a test call.
type v91End struct {
	m       V91
	law     g711.Law
	data    v91Data
	connect int // the symbol of V91Connect, -1 before
	last    int // the last event other than V91None
}

// v91Case is a test call between two V.91 modems.
type v91Case struct {
	name             string
	lawA, lawB       g711.Law // the laws of the two modems
	robbed           bool     // robbed bits towards both
	ccA, ccB         bool     // each asks for the control channel
	optsA, optsB     V91Opts
	ms               int // the length of the call
	delay            int // samples each way
	wantConnect      bool
	wantEv           int // the last event of A when it does not connect
	minRate, maxRate int // of A's receiver
}

// runV91 runs the call of tc and returns its two ends.
func runV91(t *testing.T, tc v91Case) (a, b *v91End) {
	t.Helper()
	a = &v91End{law: tc.lawA, connect: -1}
	b = &v91End{law: tc.lawB, connect: -1}
	for i, e := range []*v91End{a, b} {
		e.data.rng = rand.New(rand.NewPCG(uint64(i+1), 7))
		e.m.GetBits, e.m.PutBits = e.data.get, e.data.put
		if testing.Verbose() {
			name := []string{"A", "B"}[i]
			e.m.Logf = func(f string, args ...any) { t.Logf(name+": "+f, args...) }
		}
	}
	a.m.Init(tc.lawA, true, 0, tc.ccA, false, tc.optsA)
	b.m.Init(tc.lawB, false, 0, tc.ccB, false, tc.optsB)
	ab := &v91Line{from: tc.lawA, to: tc.lawB, robbed: tc.robbed, fifo: make([]int16, tc.delay+1)}
	ba := &v91Line{from: tc.lawB, to: tc.lawA, robbed: tc.robbed, fifo: make([]int16, tc.delay+1)}
	var xa, xb int16
	for n := 0; n < tc.ms*8; n++ {
		ya, eva := a.m.Sample(xa)
		yb, evb := b.m.Sample(xb)
		for _, p := range []struct {
			e  *v91End
			ev int
		}{{a, eva}, {b, evb}} {
			if p.ev == V91Connect && p.e.connect < 0 {
				p.e.connect = n
			}
			if p.ev != V91None {
				p.e.last = p.ev
			}
		}
		if eva == V91Escape || eva == V91Fail || evb == V91Escape || evb == V91Fail {
			break
		}
		xb, xa = ab.run(ya), ba.run(yb)
	}
	return a, b
}

// TestV91 runs calls between two V.91 modems on different networks: the
// rates that they choose, the data both ways, retrains and the escape
// to V.34.
func TestV91(t *testing.T) {
	for _, tc := range []v91Case{
		{name: "mu-law", lawA: g711.ULaw, lawB: g711.ULaw, ms: 4000, delay: 160,
			wantConnect: true, minRate: 56000, maxRate: 62667},
		{name: "A-law", lawA: g711.ALaw, lawB: g711.ALaw, ms: 4000, delay: 160,
			wantConnect: true, minRate: 56000, maxRate: 62667},
		{name: "A-law to mu-law", lawA: g711.ALaw, lawB: g711.ULaw, ms: 4000, delay: 80,
			wantConnect: true, minRate: 28000, maxRate: 62667},
		{name: "robbed bits", lawA: g711.ULaw, lawB: g711.ULaw, robbed: true, ms: 4000, delay: 160,
			wantConnect: true, minRate: 50000, maxRate: 61333},
		{name: "control channel", lawA: g711.ULaw, lawB: g711.ULaw, ccA: true, ccB: true, ms: 4000,
			delay: 40, wantConnect: true, minRate: 56000, maxRate: 62667},
		{name: "retrain", lawA: g711.ULaw, lawB: g711.ULaw, ms: 6000, delay: 160,
			optsA: V91Opts{RetrainMs: 500}, wantConnect: true, minRate: 56000, maxRate: 62667},
		{name: "mute", lawA: g711.ULaw, lawB: g711.ULaw, ms: 4000, delay: 160,
			optsB: V91Opts{Mute: true}, wantEv: V91Escape},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := runV91(t, tc)
			if !tc.wantConnect {
				if a.connect >= 0 || a.last != tc.wantEv {
					t.Fatalf("connect at %d, last event %d; want no connect and event %d", a.connect, a.last, tc.wantEv)
				}
				return
			}
			if a.connect < 0 || b.connect < 0 {
				t.Fatalf("no connect: A at %d, B at %d", a.connect, b.connect)
			}
			if a.last == V91Fail || a.last == V91Escape || b.last == V91Fail || b.last == V91Escape {
				t.Fatalf("the call failed: A %d, B %d", a.last, b.last)
			}
			t.Logf("connect at %d ms, A %d/%d bit/s", a.connect/8, a.m.RateTx(), a.m.RateRx())
			if r := a.m.RateRx(); r < tc.minRate || r > tc.maxRate {
				t.Errorf("A receives at %d bit/s, want %d to %d", r, tc.minRate, tc.maxRate)
			}
			if a.m.RateTx() != b.m.RateRx() || a.m.RateRx() != b.m.RateTx() {
				t.Errorf("the rates do not agree: A %d/%d, B %d/%d", a.m.RateTx(), a.m.RateRx(), b.m.RateTx(), b.m.RateRx())
			}
			if tc.optsA.RetrainMs > 0 {
				if a.m.RetrainsLocal != 1 || b.m.RetrainsRemote != 1 || !a.m.Connected || a.m.retraining || b.m.retraining {
					t.Fatalf("retrain: A local %d, B remote %d, A retraining %v, B retraining %v",
						a.m.RetrainsLocal, b.m.RetrainsRemote, a.m.retraining, b.m.retraining)
				}
				return
			}
			for _, p := range []struct {
				name     string
				from, to *v91End
			}{{"A to B", a, b}, {"B to A", b, a}} {
				got, sent := p.to.data.got, p.from.data.sent
				if len(got) < 8000 {
					t.Fatalf("%s: only %d bits", p.name, len(got))
				}
				if !bytes.Equal(got, sent[:len(got)]) {
					t.Errorf("%s: the bits received are not those sent", p.name)
				}
			}
			if a.m.dec.Errors != 0 || b.m.dec.Errors != 0 {
				t.Errorf("decoding errors: A %d, B %d", a.m.dec.Errors, b.m.dec.Errors)
			}
		})
	}
}

// BenchmarkV91 measures a second of V.91's data mode, both modems.
func BenchmarkV91(b *testing.B) {
	tc := v91Case{lawA: g711.ULaw, lawB: g711.ULaw, ms: 1000, delay: 80}
	t := &testing.T{}
	ea, eb := runV91(t, v91Case{lawA: tc.lawA, lawB: tc.lawB, ms: 3000, delay: 80})
	if ea.connect < 0 {
		b.Fatal("no connect")
	}
	ab := &v91Line{from: tc.lawA, to: tc.lawB, fifo: make([]int16, 81)}
	ba := &v91Line{from: tc.lawB, to: tc.lawA, fifo: make([]int16, 81)}
	var xa, xb int16
	b.ResetTimer()
	for range b.N {
		for range 8000 {
			ya, _ := ea.m.Sample(xa)
			yb, _ := eb.m.Sample(xb)
			xb, xa = ab.run(ya), ba.run(yb)
		}
		ea.data.sent, ea.data.got, eb.data.sent, eb.data.got = nil, nil, nil, nil
	}
}
