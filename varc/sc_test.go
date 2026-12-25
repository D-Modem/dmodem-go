// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
	"math/rand"
	"testing"
)

// scEnds returns the ends of a single-carrier pair: end k sends with
// colour 0 (k = 0) or 8 (k = 1), and hears the other colour. wrap puts
// the wrappers of the line's rate around them.
func scEnds(s SCShape, wrap func(Sender, Receiver) (Sender, Receiver)) func(int) (Sender, Receiver) {
	return func(k int) (Sender, Receiver) {
		tx, rx := s, s
		tx.Colour, rx.Colour = byte(8*k), byte(8-8*k)
		return wrap(NewSCTx(tx), NewSCRx(rx))
	}
}

// bare puts no wrapper around the ends.
func bare(tx Sender, rx Receiver) (Sender, Receiver) { return tx, rx }

// TestQAMStations checks V.ARC/QAM as built at 8000 Hz (2667 baud).
func TestQAMStations(t *testing.T) {
	s := SCShapeQAM()
	s.Pace = 8000 / SCBuilt
	wavePair(t, scEnds(s, bare), 29, 60, 18000)
}

// TestPCMWaveStations checks V.ARC/PCM as a waveform at 8000 Hz (5333
// baud): each sample of the mode is two of the line.
func TestPCMWaveStations(t *testing.T) {
	s := SCShapePCM()
	s.Pace = 2 * 8000 / SCBuilt
	wavePair(t, scEnds(s, func(tx Sender, rx Receiver) (Sender, Receiver) {
		return NewTwice(tx), NewHalf(rx)
	}), 29, 60, 18000)
}

// TestQAMFittedStations checks V.ARC/QAM with fit 1 (3700 baud).
func TestQAMFittedStations(t *testing.T) {
	f := Fits[0]
	own := 3 * f.Baud * 8000
	s := SCShapeFitted(SCBaud*f.Carrier/f.Baud, f.Rolloff)
	s.Pace = own / SCBuilt
	wavePair(t, scEnds(s, func(tx Sender, rx Receiver) (Sender, Receiver) {
		return NewFitted(tx, own, 8000), NewUnfitted(rx, own, 8000)
	}), 29, 60, 24000)
}

// TestSCPulseEven checks that the shaping filter is even about its
// middle tap.
func TestSCPulseEven(t *testing.T) {
	for _, s := range []SCShape{SCShapeQAM(), SCShapePCM(), SCShapeFitted(10500, 0.05)} {
		h := s.Pulse(0)
		if len(h)%2 != 0 {
			t.Fatalf("%d taps", len(h))
		}
		mid := len(h) / 2
		for j := 1; j < mid; j++ {
			if math.Abs(h[mid-j]-h[mid+j]) > 1e-12 {
				t.Fatalf("rolloff %v: tap %d", s.Rolloff, j)
			}
		}
	}
}

// TestQAMLDPCReceiver checks V.ARC/QAM at 48000 Hz through noise 50 dB
// down: the receiver asks for the low-density code, and reads each
// block of it.
func TestQAMLDPCReceiver(t *testing.T) {
	if testing.Short() {
		t.Skip("long")
	}
	s := SCShapeQAM()
	tx, rx := NewSCTx(s), NewSCRx(s)
	tx.Reset()
	rng := rand.New(rand.NewSource(11))
	given := map[string]bool{}
	sigma := SCLevel * math.Pow(10, -50.0/20)
	asked := false
	after, read, unread := 0, 0, 0
	for n := 0; n < 48000*8 && after < 48000*3; n++ {
		if l, ok := tx.Wants(); ok {
			line := make([]byte, l.Room)
			rng.Read(line)
			tx.Give(line)
			given[string(line)] = true
		}
		rx.Feed(tx.Next() + sigma*rng.NormFloat64())
		if tb, ok := rx.Proposal(); ok && !asked {
			if len(tb.Entries) != 3 || tb.Entries[2] != 1 || tb.Check != 0 || 8*int(tb.Entries[0])+int(tb.Entries[1]) < 104 {
				t.Fatalf("asked for %+v at %.1f dB", tb, rx.Health().SNRdB)
			}
			rx.Expect(1, tb)
			tx.Adopt(1, tb)
			asked = true
		}
		if asked {
			after++
		}
		for a, ok := rx.Take(); ok; a, ok = rx.Take() {
			switch {
			case a.Lost || rx.ID() != 1:
			case a.Erased != nil:
				unread++
			case given[string(a.Line)]:
				read++
			}
		}
	}
	t.Logf("SNR %.1f dB, %d bit/s, %d blocks read, %d not", rx.Health().SNRdB, rx.Bps(), read, unread)
	if !asked || read <= 20 || unread != 0 || rx.LDPCUnread != 0 || rx.Bps() <= 230000 {
		t.Fatal("not read")
	}
}

// TestSCRoundTrip checks a plain table of each size both ways on a
// clean line at the rate of the mode: each block arrives as sent.
func TestSCRoundTrip(t *testing.T) {
	// PCM carries half the bits of QAM at one SNR
	for _, s := range []SCShape{SCShapeQAM(), SCShapePCM()} {
		sizes := []byte{2, 6, 10}
		if s.Real {
			sizes = []byte{1, 3, 5}
		}
		for _, bits := range sizes {
			tx, rx := NewSCTx(s), NewSCRx(s)
			tb := Table{Check: 16, Entries: []byte{bits}}
			tx.Adopt(1, tb)
			rx.Expect(1, tb)
			rng := rand.New(rand.NewSource(int64(bits)))
			var sent [][]byte
			got := 0
			for n := 0; n < 48000 && got < 4; n++ {
				if l, ok := tx.Wants(); ok {
					line := make([]byte, l.Room)
					rng.Read(line)
					tx.Give(line)
					if tx.id == 1 && tx.next < 0 {
						sent = append(sent, line)
					}
				}
				rx.Feed(tx.Next())
				for a, ok := rx.Take(); ok; a, ok = rx.Take() {
					if a.Lost || rx.ID() != 1 {
						continue
					}
					if got >= len(sent) || !bytes.Equal(a.Line, sent[got]) {
						t.Fatalf("real %v, %d bits: block %d", s.Real, bits, got)
					}
					got++
				}
			}
			if got < 4 {
				t.Fatalf("real %v, %d bits: %d blocks", s.Real, bits, got)
			}
		}
	}
}

// BenchmarkSCReceiver measures the receiver of V.ARC/QAM at 8000 Hz.
func BenchmarkSCReceiver(b *testing.B) {
	s := SCShapeQAM()
	s.Pace = 8000 / SCBuilt
	tx, rx := NewSCTx(s), NewSCRx(s)
	line := make([]float64, 8000)
	for i := range line {
		line[i] = tx.Next()
	}
	b.ResetTimer()
	for i := range b.N {
		rx.Feed(line[i%len(line)])
	}
}

// TestResampler checks a tone through the resampler of fit 1: it comes
// out at the same frequency and level, with little else.
func TestResampler(t *testing.T) {
	const from, to, hz = 8000.0, 11100.0, 1000.0
	r := NewResampler(from, to)
	var out []float64
	for n := range 8000 {
		out = r.Feed(math.Sin(2*math.Pi*hz*float64(n)/from), out)
	}
	// the tone's part, and what is left, after the filter has filled
	out = out[2000:10000]
	var c, s float64
	for n, y := range out {
		w := 2 * math.Pi * hz * float64(n+2000) / to
		c += y * math.Cos(w)
		s += y * math.Sin(w)
	}
	c, s = 2*c/float64(len(out)), 2*s/float64(len(out))
	rest := 0.0
	for n, y := range out {
		w := 2 * math.Pi * hz * float64(n+2000) / to
		e := y - c*math.Cos(w) - s*math.Sin(w)
		rest += e * e
	}
	level := math.Hypot(c, s)
	snr := 10 * math.Log10(level*level/2/(rest/float64(len(out))))
	if math.Abs(level-1) > 0.01 || snr < 60 {
		t.Fatalf("level %.4f, %.1f dB", level, snr)
	}
}
