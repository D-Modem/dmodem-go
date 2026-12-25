// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
	"math/bits"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// TestPoints checks that each value of a ladder and of a grid has its
// own point, which slices back; that neighbouring levels differ in one
// bit; and that the mean power of a grid is 1.
func TestPoints(t *testing.T) {
	for b := uint32(1); b <= 12; b++ {
		m := int32(1) << b
		byLevel := make([]uint32, m)
		for v := range uint32(m) {
			l := PamLevel(v, b)
			if got, back := PamSlice(float64(l)+0.4, b); got != v || back != l {
				t.Fatalf("bits %d value %d: %d %d", b, v, got, back)
			}
			byLevel[(l+m-1)/2] = v
		}
		for i := 1; i < len(byLevel); i++ {
			if bits.OnesCount32(byLevel[i]^byLevel[i-1]) != 1 {
				t.Fatalf("bits %d: levels %d and %d", b, i-1, i)
			}
		}
	}
	for b := byte(1); b <= 14; b++ {
		p := 0.0
		for v := range uint32(1) << b {
			z := QamPoint(v, b)
			p += norm(z)
			if got, _ := QamSlice(z, b); got != v {
				t.Fatalf("grid %d value %d: %d", b, v, got)
			}
		}
		if p /= float64(uint32(1) << b); math.Abs(p-1) > 1e-9 {
			t.Fatalf("grid %d: power %v", b, p)
		}
	}
	if z := QamPoint(2, 2); math.Abs(real(z)-math.Sqrt(0.5)) > 1e-12 || math.Abs(imag(z)+math.Sqrt(0.5)) > 1e-12 {
		t.Fatalf("point 2 of 2 bits: %v", z)
	}
}

// TestDMTPlan checks the plan at 8000 Hz (9.1), the starting table and
// its rate, and the first known points.
func TestDMTPlan(t *testing.T) {
	p := DMTPlanFor(8000)
	if p.N != 512 || p.CP != 32 || p.Top() != 220 {
		t.Fatalf("plan %+v, top %d", p, p.Top())
	}
	s := p.Spread()
	if s[1] != -1 || s[2] != 0 || s[16] != -1 || s[17] != 14 || s[221] != -1 {
		t.Fatalf("spread %v", s[:24])
	}
	tb := p.StartTable()
	l, ok := p.Layout(&tb)
	if TableBits(&tb) != 96 || p.Group(&tb) != 32 || !ok || l.Room != 384 || l.Payload != 256 || p.Net(&tb) != 912 {
		t.Fatalf("start table: %d bits, group %d, layout %+v, %d bit/s", TableBits(&tb), p.Group(&tb), l, p.Net(&tb))
	}
	signs := func(row []complex128) string {
		var o []byte
		for _, z := range row[:8] {
			for _, v := range []float64{real(z), imag(z)} {
				if v > 0 {
					o = append(o, '+')
				} else {
					o = append(o, '-')
				}
			}
		}
		return string(o)
	}
	k := p.Known()
	if len(k) != 36 || signs(k[0]) != "+-++++--+++-+-++" || signs(k[1]) != "-++-++++++++-+-+" {
		t.Fatalf("colour 0: %d rows, %s %s", len(k), signs(k[0]), signs(k[1]))
	}
	p.Colour = 8
	k = p.Known()
	if signs(k[0]) != "+-+-+++-+++---+-" || signs(k[1]) != "----++-++-+++-+-" {
		t.Fatalf("colour 8: %s %s", signs(k[0]), signs(k[1]))
	}
	if ChecksFor(1.0, 765) != 0 || ChecksFor(0.99, 765) != 2 {
		t.Fatal("ChecksFor of the high rates")
	}
}

// TestDMTStations checks two V.ARC/DMT ends back to back at 8000 Hz
// through mu-law, one way with a delay: they load the line and carry a
// stream each way.
func TestDMTStations(t *testing.T) {
	plan := DMTPlanFor(8000)
	wavePair(t, func(int) (Sender, Receiver) { return NewDMTTx(plan), NewDMTRx(plan) }, 37, 40, 20001)
}

// wavePair runs two ends back to back at 8000 Hz through mu-law, one way
// with delay samples of delay. ends gives the transmitter and the
// receiver of end k. It fails the test unless both ends load the line
// in less than half of seconds, each sends at least bps bit/s, and each
// stream arrives whole.
func wavePair(t *testing.T, ends func(k int) (Sender, Receiver), delay int, seconds float64, bps int) {
	t.Helper()
	var s [2]*Station
	for i := range s {
		tx, rx := ends(i)
		s[i] = &Station{}
		s[i].Init(tx, rx, 8000, LineKindWave)
	}
	d0, d1 := stream(1, 20000), stream(2, 15000)
	var r0, r1 []byte
	line := make([]float64, delay)
	var x [2]float64
	law := func(v float64) float64 {
		c := int32(math.Round(v * 32767))
		return float64(g711.DecodeOctet(g711.ULaw, g711.EncodeSM(g711.ULaw, c))) / 32768
	}
	var loadedAt uint64
	for n := uint64(0); n < uint64(8000*seconds); n++ {
		if n == 8000*2 {
			s[0].Arq.Write(d0)
			s[1].Arq.Write(d1)
		}
		y0, y1 := s[0].Step(x[1]), s[1].Step(x[0])
		line = append(line, law(y0))
		x[0], line = line[0], line[1:]
		x[1] = law(y1)
		r1 = append(r1, s[0].Arq.Read()...)
		r0 = append(r0, s[1].Arq.Read()...)
		if loadedAt == 0 && s[0].Loaded() && s[1].Loaded() {
			loadedAt = n
		}
		if len(r0) == len(d0) && len(r1) == len(d1) {
			break
		}
	}
	t.Logf("loaded at %.1f s, %d and %d bit/s, SNR %.1f and %.1f dB, %d failed, %d lost", float64(loadedAt)/8000,
		s[0].TxBps(), s[1].TxBps(), s[0].Health().SNRdB, s[1].Health().SNRdB, s[0].Failed+s[1].Failed, s[0].Lost+s[1].Lost)
	if loadedAt == 0 || float64(loadedAt) >= 8000*seconds/2 || s[0].TxBps() < bps || s[1].TxBps() < bps {
		t.Fatal("not loaded")
	}
	if !bytes.Equal(r0, d0) || !bytes.Equal(r1, d1) {
		t.Fatalf("streams: %d of %d, %d of %d", len(r0), len(d0), len(r1), len(d1))
	}
}

// TestSlowedDMT checks two V.ARC/DMT ends at speed 1 (each sample of
// the mode two of the line): they load the line at half the rate.
func TestSlowedDMT(t *testing.T) {
	plan := DMTPlanFor(4000)
	var s [2]*Station
	for i := range s {
		s[i] = &Station{}
		s[i].Init(NewFaster(NewDMTTx(plan), 2, 1), NewSlower(NewDMTRx(plan), 2, 1), 8000, LineKindWave)
	}
	d := stream(3, 5000)
	var r []byte
	var x [2]float64
	for n := 0; n < 8000*60 && len(r) < len(d); n++ {
		if n == 8000*2 {
			s[0].Arq.Write(d)
		}
		x[0], x[1] = s[0].Step(x[1]), s[1].Step(x[0])
		r = append(r, s[1].Arq.Read()...)
	}
	if !bytes.Equal(r, d) || !s[0].Loaded() {
		t.Fatalf("%d of %d octets, loaded %v, %d bit/s", len(r), len(d), s[0].Loaded(), s[0].TxBps())
	}
}

// TestWatchMessages checks SLOWED and AGAIN on the handshake's
// carrier: said three times, heard at least once.
func TestWatchMessages(t *testing.T) {
	for k := range 2 {
		var a, b Watch
		a.Init(k == 0, 8000)
		b.Init(k != 0, 8000)
		a.Tell(2)
		slowed, again := 0, 0
		for i := range 2 * 8000 {
			if i == 8000 {
				a.TellAgain()
			}
			switch said, speed := b.Hear(a.Say()); {
			case said == SaidSlowed && speed == 2:
				slowed++
			case said == SaidAgain:
				again++
			}
		}
		if slowed < 1 || slowed > 3 || again < 1 || a.Saying() {
			t.Fatalf("caller %v: %d SLOWED, %d AGAIN", k == 0, slowed, again)
		}
	}
}
