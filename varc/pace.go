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
type recent[T any] struct {
	n, head int
	buf     []T
}

// newRecent returns n zero values.
func newRecent[T any](n int) recent[T] { return recent[T]{n: n, buf: make([]T, 2*n)} }

// push makes v the newest; the oldest goes.
func (r *recent[T]) push(v T) {
	if r.head == 0 {
		r.head = r.n
	}
	r.head--
	r.buf[r.head], r.buf[r.head+r.n] = v, v
}

// newest returns the values, the newest first.
func (r *recent[T]) newest() []T { return r.buf[r.head : r.head+r.n] }

// dotC returns the sum of h[i] m[i] over h: a real filter on complex
// values.
func dotC(h []float64, m []complex128) complex128 {
	var re, im float64
	for i, x := range h {
		re += x * real(m[i])
		im += x * imag(m[i])
	}
	return complex(re, im)
}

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
	past         recent[float64]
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
	f.past = newRecent[float64](len(taps)/times + 1)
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
	past         recent[float64]
}

// NewSlower wraps inner, times (1 or more) samples a sample; its rate
// is inner's times scale (see NewFaster).
func NewSlower(inner Receiver, times int, scale float64) *Slower {
	times = max(times, 1)
	taps := PaceFilter(times)
	return &Slower{Receiver: inner, times: times, scale: scale, taps: taps, past: newRecent[float64](len(taps))}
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

// Twice is a transmitter twice as fast: every other sample of the mode,
// after the low-pass. It passes the rest to the one it wraps.
type Twice struct {
	Sender
	taps []float64
	past recent[float64]
}

// NewTwice wraps inner.
func NewTwice(inner Sender) *Twice {
	taps := PaceFilter(2)
	return &Twice{Sender: inner, taps: taps, past: newRecent[float64](len(taps))}
}

// Next implements Sender.
func (t *Twice) Next() float64 {
	t.past.push(t.Sender.Next())
	t.past.push(t.Sender.Next())
	return dot(t.taps, t.past.newest())
}

// Half is the receiver of Twice: each sample becomes two of the mode's.
type Half struct {
	Receiver
	phased [2][]float64
	past   recent[float64]
}

// NewHalf wraps inner.
func NewHalf(inner Receiver) *Half {
	taps := PaceFilter(2)
	h := &Half{Receiver: inner, past: newRecent[float64](len(taps)/2 + 1)}
	for i, t := range taps {
		h.phased[i%2] = append(h.phased[i%2], t)
	}
	return h
}

// Feed implements Receiver.
func (h *Half) Feed(x float64) {
	h.past.push(x)
	p := h.past.newest()
	for _, taps := range h.phased {
		h.Receiver.Feed(2 * dot(taps, p))
	}
}

// The resampler of a fit: a Kaiser windowed sinc in a table of phases.
const (
	resampleReach  = 72  // the taps each side at a cutoff of 1
	resamplePhases = 256 // the phases of the table
	resampleBeta   = 7.0 // the window
)

// Resampler goes from one rate to another, at any ratio.
type Resampler struct {
	table    []float64
	half     int
	past     []float64 // the samples kept, the oldest first
	step, at float64
}

// NewResampler returns a resampler from from samples a second to to.
func NewResampler(from, to float64) *Resampler {
	cutoff := min(to/from, 1)
	r := &Resampler{half: int(math.Ceil(resampleReach / cutoff)), step: from / to}
	taps := 2 * r.half
	norm := besselI0(resampleBeta)
	r.table = make([]float64, (resamplePhases+1)*taps)
	for ph := 0; ph <= resamplePhases; ph++ {
		frac := float64(ph) / resamplePhases
		for j := range taps {
			// tap j is the input j - (half - 1) samples on from the
			// one at or before the point
			x := float64(j) - (float64(r.half) - 1) - frac
			sinc := 1.0
			if math.Abs(x) >= 1e-12 {
				sinc = math.Sin(math.Pi*cutoff*x) / (math.Pi * cutoff * x)
			}
			w := 0.0
			if q := x / float64(r.half); math.Abs(q) < 1 {
				w = besselI0(resampleBeta*math.Sqrt(1-q*q)) / norm
			}
			r.table[ph*taps+j] = cutoff * sinc * w
		}
	}
	r.past = make([]float64, taps)
	r.at = float64(r.half - 1)
	return r
}

// Feed takes one sample in and appends the samples that it completes
// to out.
func (r *Resampler) Feed(x float64, out []float64) []float64 {
	r.past = append(r.past, x)
	taps := 2 * r.half
	for int(math.Floor(r.at))+r.half < len(r.past) {
		whole := math.Floor(r.at)
		place := (r.at - whole) * resamplePhases
		ph := min(int(math.Floor(place)), resamplePhases-1)
		part := place - float64(ph)
		first := int(whole) + 1 - r.half
		low := r.table[ph*taps : (ph+1)*taps]
		high := r.table[(ph+1)*taps : (ph+2)*taps]
		y := 0.0
		for j, v := range r.past[first : first+taps] {
			y += v * (low[j] + part*(high[j]-low[j]))
		}
		out = append(out, y)
		r.at += r.step
	}
	// let go of what no later output reaches
	if spare := int(math.Floor(r.at)) + 1 - r.half; spare > 0 {
		r.past = r.past[spare:]
		r.at -= float64(spare)
		if cap(r.past) > 8192 && len(r.past) < cap(r.past)/2 {
			r.past = append(make([]float64, 0, 2*len(r.past)+taps), r.past...)
		}
	}
	return out
}

// Wants tells that one more sample in is necessary for the next out.
func (r *Resampler) Wants() bool { return int(math.Floor(r.at))+r.half >= len(r.past) }

// Fitted is a mode at its own rate on a line of another rate (a fit,
// 11.8). It passes the rest to the one it wraps.
type Fitted struct {
	Sender
	r     *Resampler
	ready []float64 // the samples of the line made, from head on
	head  int
}

// NewFitted wraps inner, a mode at own samples a second, on a line of
// line samples a second.
func NewFitted(inner Sender, own, line float64) *Fitted {
	return &Fitted{Sender: inner, r: NewResampler(own, line)}
}

// Next implements Sender: one sample of the mode at a time, so that it
// asks for its next block no sooner than it would.
func (f *Fitted) Next() float64 {
	if f.head == len(f.ready) {
		f.ready, f.head = f.ready[:0], 0
		if f.r.Wants() {
			f.ready = f.r.Feed(f.Sender.Next(), f.ready)
		}
		for len(f.ready) == 0 {
			f.ready = f.r.Feed(f.Sender.Next(), f.ready)
		}
	}
	y := f.ready[f.head]
	f.head++
	return max(-1, min(1, y))
}

// Unfitted is the receiver of Fitted.
type Unfitted struct {
	Receiver
	r   *Resampler
	out []float64
}

// NewUnfitted wraps inner, a mode at own samples a second, on a line of
// line samples a second.
func NewUnfitted(inner Receiver, own, line float64) *Unfitted {
	return &Unfitted{Receiver: inner, r: NewResampler(line, own)}
}

// Feed implements Receiver.
func (u *Unfitted) Feed(x float64) {
	u.out = u.r.Feed(x, u.out[:0])
	for _, y := range u.out {
		u.Receiver.Feed(y)
	}
}
