// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"fmt"
	"math"
	"strings"
)

// Clock maps the far end's sample clock to our samples: the line time
// of the far sample v is T0 + (v - V0) R.
type Clock struct {
	T0, V0, R float64
	// Freq is the estimate of the timing loop: samples a symbol.
	Freq float64
}

// Line returns the line time of the far time v.
func (c *Clock) Line(v float64) float64 { return c.T0 + (v-c.V0)*c.R }

// Virt returns the far time of the line time t.
func (c *Clock) Virt(t float64) float64 { return c.V0 + (t-c.T0)/c.R }

// Loop runs one step of the timing loop. The mapping stays
// continuous: the correction of the phase is also a change of rate over
// the next symbol, because a jump would put a step into the samples of a
// symbol.
//
//   - v: the far time now.
//   - e: how late the far symbols are, in far samples.
//   - s: the samples of a symbol.
//   - alpha: the part of e corrected over the next symbol.
//   - beta: the part of e added to the frequency.
func (c *Clock) Loop(v, e float64, s int, alpha, beta float64) {
	c.T0 = c.Line(v)
	c.V0 = v
	c.Freq += beta * e
	c.R = 1 + (c.Freq+alpha*e)/float64(s)
}

// SetPPM sets R to 1 + ppm/1e6 from the far time v on, and the
// frequency of the loop with it.
//
//   - v: the far time now.
//   - ppm: the clock offset.
//   - s: the samples of a symbol.
func (c *Clock) SetPPM(v, ppm float64, s int) {
	c.T0 = c.Line(v)
	c.V0 = v
	c.Freq = ppm * 1e-6 * float64(s)
	c.R = 1 + c.Freq/float64(s)
}

// grayIndex returns the level index of the Gray code g of a PAM axis.
func grayIndex(g uint32) int {
	i := g
	for s := uint32(1); s < 16; s <<= 1 {
		i ^= i >> s
	}
	return int(i)
}

// qamAxes returns the bits on I and Q of a QAM of b bits (ceil(b/2)
// and floor(b/2)), their levels, and the power of the constellation at
// unit spacing.
func qamAxes(b int) (mi, mq, li, lq int, p float32) {
	mi, mq = (b+1)/2, b/2
	li, lq = 1<<mi, 1<<mq
	p = float32((li*li-1)+(lq*lq-1)) / 3
	return
}

// QamMap returns the point of a tone's QAM of b bits (1 to 12) for its
// bits (the first in bit 0: those of I, then those of Q). Each axis is
// Gray coded; the constellation has unit power.
//
//   - b: the bits of the tone.
//   - bits: the bits to send.
func QamMap(b int, bits uint32) complex64 {
	mi, _, li, lq, p := qamAxes(b)
	sc := 1 / float32(math.Sqrt(float64(p)))
	ii := grayIndex(bits & (1<<mi - 1))
	iq := grayIndex(bits >> mi)
	return complex(float32(2*ii-(li-1))*sc, float32(2*iq-(lq-1))*sc)
}

// QamSlice returns the bits of the point of a QAM of b bits that is
// nearest z.
//
//   - b: the bits of the tone.
//   - z: the received point, at unit power.
func QamSlice(b int, z complex64) uint32 {
	mi, mq, li, lq, p := qamAxes(b)
	sc := float32(math.Sqrt(float64(p)))
	axis := func(x float32, l int) uint32 {
		i := int(math.Round(float64((x + float32(l-1)) / 2)))
		i = min(max(i, 0), l-1)
		return uint32(i ^ i>>1)
	}
	gi := axis(real(z)*sc, li)
	var gq uint32
	if mq > 0 {
		gq = axis(imag(z)*sc, lq)
	}
	return gi | gq<<mi
}

// QamSNRNeeded returns the SNR (a ratio) that a QAM of b bits needs:
// its points (d/2) q sigma apart.
//
//   - b: the bits of the tone.
//   - q: the distance in units of sigma; 4.75 is the default.
func QamSNRNeeded(b int, q float32) float32 {
	_, _, _, _, p := qamAxes(b)
	return q * q * p / 2
}

// snrNeeded is QamSNRNeeded with the default q.
func snrNeeded(b int) float32 { return QamSNRNeeded(b, 4.75) }

// The codes of a tone in a Loading.
const (
	// Pilot is the code of a pilot tone.
	Pilot = 15
	// MaxBits is the most bits on a tone.
	MaxBits = 12
)

// Loading tells how the tones of one direction are used.
type Loading struct {
	// Code is, by tone (0 to N/2), 0 for unused, 1 to 12 for its bits,
	// or Pilot.
	Code []uint8
	// Gain is the linear gain of each tone.
	Gain []float32
	// Bits is the data bits of a symbol.
	Bits int
	// Lo and Hi are the tones of the band, [Lo, Hi).
	Lo, Hi int
}

// Band sets a band of b bits on each tone, gain 1, with npilots pilots
// evenly through it.
//
//   - n: the points of the FFT.
//   - lo, hi: the band's tones, [lo, hi).
//   - b: the bits of each tone (2 for the message channel).
//   - npilots: the pilots.
func (l *Loading) Band(n, lo, hi, b, npilots int) {
	l.Code = make([]uint8, n/2)
	l.Gain = make([]float32, n/2)
	l.Lo, l.Hi = lo, hi
	for k := lo; k < hi; k++ {
		l.Code[k] = uint8(b)
		l.Gain[k] = 1
	}
	for i := 0; i < npilots && hi > lo; i++ {
		l.Code[lo+((2*i+1)*(hi-lo))/(2*npilots)] = Pilot
	}
	l.Count()
}

// Count sets Bits from the codes.
func (l *Loading) Count() {
	l.Bits = 0
	for _, c := range l.Code {
		if c != 0 && c != Pilot {
			l.Bits += int(c)
		}
	}
}

// String returns a summary of the loading, for the log.
func (l *Loading) String() string {
	var n [16]int
	for k := l.Lo; k < l.Hi; k++ {
		n[l.Code[k]&15]++
	}
	var s strings.Builder
	fmt.Fprintf(&s, "tones %d-%d:", l.Lo, l.Hi-1)
	for b := 1; b <= MaxBits; b++ {
		if n[b] != 0 {
			fmt.Fprintf(&s, " b%dx%d", b, n[b])
		}
	}
	fmt.Fprintf(&s, " pilots %d, off %d, %d bits a symbol", n[Pilot], n[0], l.Bits)
	return s.String()
}
