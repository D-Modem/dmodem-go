// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pep

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// line is a pair of modems back to back: each one's output, delayed,
// is the other's input, with noise added.
type line struct {
	c, a      *Modem
	ca, ac    []int16 // the delay lines
	noise     float64
	rng       *rand.Rand
	sent, got [2][]byte // by direction: caller to answerer, back
	src       [2][]byte
}

// newLine makes a line of delay samples and noise of the given RMS.
func newLine(delay int, noise float64, data [2][]byte) *line {
	l := &line{noise: noise, rng: rand.New(rand.NewPCG(1, 2)), src: data,
		ca: make([]int16, delay), ac: make([]int16, delay)}
	source := func(d int) Source {
		return func(buf []byte) int {
			n := copy(buf, l.src[d])
			l.sent[d] = append(l.sent[d], l.src[d][:n]...)
			l.src[d] = l.src[d][n:]
			return n
		}
	}
	sink := func(d int) Sink {
		return func(p []byte) { l.got[d] = append(l.got[d], p...) }
	}
	l.c = New(DefaultConfig(true), source(0), sink(1))
	l.a = New(DefaultConfig(false), source(1), sink(0))
	return l
}

// run runs n samples.
func (l *line) run(n int) {
	const blk = 80
	var cin, ain, cout, aout [blk]int16
	for range n / blk {
		for i := range blk {
			cin[i] = l.ac[i] + l.n()
			ain[i] = l.ca[i] + l.n()
		}
		l.c.Process(cin[:], cout[:])
		l.a.Process(ain[:], aout[:])
		l.ca = append(l.ca[blk:], cout[:]...)
		l.ac = append(l.ac[blk:], aout[:]...)
	}
}

// n returns a sample of the noise.
func (l *line) n() int16 {
	if l.noise == 0 {
		return 0
	}
	return int16(l.rng.NormFloat64() * l.noise)
}

// TestPEPConnect connects two modems and moves data both ways.
func TestPEPConnect(t *testing.T) {
	cases := []struct {
		name  string
		delay int
		noise float64
		min   int // the least rate each way (bit/s)
	}{
		{"clean", 160, 0, 15000},
		{"noise", 400, 20, 9000},
		{"loud noise", 400, 150, 6000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var data [2][]byte
			for d := range data {
				data[d] = make([]byte, 6000)
				for i := range data[d] {
					data[d][i] = byte(i*7 + d*3)
				}
			}
			l := newLine(tc.delay, tc.noise, data)
			for i := 0; i < 60*FS/8000 && !(l.c.Connected() && l.a.Connected()); i++ {
				l.run(8000)
			}
			if !l.c.Connected() || !l.a.Connected() {
				t.Fatalf("no connection: caller %v %q, answerer %v %q\n%s%s",
					l.c.State(), l.c.Why(), l.a.State(), l.a.Why(),
					l.c.TakeLog(), l.a.TakeLog())
			}
			t.Logf("rates: %d out, %d in; duplex %d", l.c.TxRate(), l.c.RxRate(), l.c.DuplexRate(false))
			if l.c.TxRate() < tc.min || l.c.RxRate() < tc.min {
				t.Errorf("rates %d and %d, want %d at least", l.c.TxRate(), l.c.RxRate(), tc.min)
			}
			for i := 0; i < 30 && (len(l.got[0]) < 6000 || len(l.got[1]) < 6000); i++ {
				l.run(8000)
			}
			for d := range 2 {
				want := make([]byte, 6000)
				for i := range want {
					want[i] = byte(i*7 + d*3)
				}
				if !bytes.Equal(l.got[d], want) {
					t.Errorf("way %d: %d octets, want %d (equal: %v)", d, len(l.got[d]), len(want),
						bytes.HasPrefix(want, l.got[d]))
				}
			}
		})
	}
}

// TestLoadingRecord checks that a loading goes through its record.
func TestLoadingRecord(t *testing.T) {
	var l, g Loading
	l.Clear()
	for k := 1; k <= Carriers; k++ {
		if l.Bits[k] == Pilot {
			continue
		}
		l.Bits[k] = uint8(steps[k%len(steps)])
		if l.Bits[k] != 0 {
			l.Gain[k] = codeGain(k % 64)
		}
	}
	l.count()
	if !loadFrom(loadBytes(&l), &g) {
		t.Fatal("not a loading record")
	}
	if g.Total != l.Total || g.String() != l.String() {
		t.Errorf("got %s, want %s", g.String(), l.String())
	}
	for k := range l.Gain {
		if l.Gain[k] != g.Gain[k] {
			t.Fatalf("carrier %d: gain %v, want %v", k, g.Gain[k], l.Gain[k])
		}
	}
}

// TestConstellations checks Telebit's points: a mean power of 1, and
// each value sliced back to itself.
func TestConstellations(t *testing.T) {
	for b := 2; b <= 8; b++ {
		e := 0.0
		for v := range 1 << b {
			p := tbMap(b, uint32(v))
			e += float64(norm(p))
			if got := tbSlice(b, p); got != uint32(v) {
				t.Errorf("%d bits: %d sliced to %d", b, v, got)
			}
		}
		if e /= float64(int(1) << b); e < 0.999 || e > 1.001 {
			t.Errorf("%d bits: mean power %v", b, e)
		}
	}
}

// BenchmarkWindow measures the receiver's hot spot: an epoch's window
// (1024 interpolated samples and the FFT).
func BenchmarkWindow(b *testing.B) {
	m := New(DefaultConfig(true), nil, nil)
	for i := range 4096 {
		m.in.Push(float32(i % 97))
	}
	y := make([]complex64, Carriers+1)
	for b.Loop() {
		m.window(1000.37, y)
	}
}
