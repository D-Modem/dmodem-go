// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import "math"

// A mode at a rate other than the line's (11.8): a direction slowed by
// SLOWED (4.7) sends each sample of its mode as times samples of the
// line, through a low-pass, and the receiver takes one of each times.

// besselI0 returns I0, the modified Bessel function of order 0.
func besselI0(x float64) float64 {
	sum, term, q := 1.0, 1.0, x*x/4
	for k := 1; k < 60; k++ {
		term *= q / float64(k*k)
		sum += term
		if term < sum*1e-17 {
			break
		}
	}
	return sum
}

// PaceFilter returns the low-pass between a rate and times that rate:
// a Kaiser windowed sinc of 64 times + 1 taps that adds up to 1.
func PaceFilter(times int) []float64 {
	n := 64*times + 1
	mid := float64(n / 2)
	cutoff := 0.93 * 0.5 / float64(times)
	norm, sum := besselI0(7), 0.0
	taps := make([]float64, n)
	for i := range taps {
		x := float64(i) - mid
		sinc := 2 * cutoff
		if x != 0 {
			sinc = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x)
		}
		r := x / mid
		taps[i] = sinc * besselI0(7*math.Sqrt(max(0, 1-r*r))) / norm
		sum += taps[i]
	}
	for i := range taps {
		taps[i] /= sum
	}
	return taps
}

// recent holds the last n values, the newest first, in one run of
// memory: a filter reads them with no wrap.
type recent struct {
	n, head int
	buf     []float64
}

// newRecent returns n zero values.
func newRecent(n int) recent { return recent{n: n, buf: make([]float64, 2*n)} }

// push makes v the newest; the oldest goes.
func (r *recent) push(v float64) {
	if r.head == 0 {
		r.head = r.n
	}
	r.head--
	r.buf[r.head], r.buf[r.head+r.n] = v, v
}

// newest returns the values, the newest first.
func (r *recent) newest() []float64 { return r.buf[r.head : r.head+r.n] }

// dot returns the sum of a[i] b[i] over a.
func dot(a, b []float64) float64 {
	s := 0.0
	for i, x := range a {
		s += x * b[i]
	}
	return s
}

// Faster is a transmitter times times slower: each sample of the mode
// becomes times samples of the line. It passes the rest to the one it
// wraps.
type Faster struct {
	Sender
	times, phase int
	scale        float64
	phased       [][]float64 // the taps of each phase (a polyphase filter)
	past         recent
}

// NewFaster wraps inner, times (1 or more) samples a sample; its rate
// is inner's times scale (1/times for a mode that does not know that
// it is slowed).
func NewFaster(inner Sender, times int, scale float64) *Faster {
	times = max(times, 1)
	f := &Faster{Sender: inner, times: times, scale: scale}
	taps := PaceFilter(times)
	f.phased = make([][]float64, times)
	for i, t := range taps {
		f.phased[i%times] = append(f.phased[i%times], t)
	}
	f.past = newRecent(len(taps)/times + 1)
	return f
}

// Next implements Sender.
func (f *Faster) Next() float64 {
	if f.times == 1 {
		return f.Sender.Next()
	}
	if f.phase == 0 {
		f.past.push(f.Sender.Next())
	}
	y := dot(f.phased[f.phase], f.past.newest())
	f.phase = (f.phase + 1) % f.times
	return y * float64(f.times)
}

// Bps implements Sender.
func (f *Faster) Bps() int { return int(float64(f.Sender.Bps()) * f.scale) }

// Slower is the receiver of Faster: times samples of the line become
// one of the mode's.
type Slower struct {
	Receiver
	times, count int
	scale        float64
	taps         []float64
	past         recent
}

// NewSlower wraps inner, times (1 or more) samples a sample; its rate
// is inner's times scale (see NewFaster).
func NewSlower(inner Receiver, times int, scale float64) *Slower {
	times = max(times, 1)
	taps := PaceFilter(times)
	return &Slower{Receiver: inner, times: times, scale: scale, taps: taps, past: newRecent(len(taps))}
}

// Feed implements Receiver.
func (s *Slower) Feed(x float64) {
	if s.times == 1 {
		s.Receiver.Feed(x)
		return
	}
	s.past.push(x)
	if s.count++; s.count < s.times {
		return
	}
	s.count = 0
	s.Receiver.Feed(dot(s.taps, s.past.newest()))
}

// Bps implements Receiver.
func (s *Slower) Bps() int { return int(float64(s.Receiver.Bps()) * s.scale) }
