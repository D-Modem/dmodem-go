// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package pep is Telebit's PEP (Packetized Ensemble Protocol, the
// TrailBlazer's of 1985) as the D-Modem C++ modem has it (dsp/pep.h,
// dsp/pep.cpp): many carriers, each with the bits that the line
// permits, half duplex in packets with their own retransmission.
//
// Telebit never published PEP. The C++ modem takes the numbers of its
// patents and manuals, and fills in the rest with choices of its own.
// So this modem talks to another D-Modem, not to a TrailBlazer.
//
//   - The ensemble: a 1024 point FFT at 8000 Hz, 511 carriers 7.8125 Hz
//     apart. An epoch is the 1024 samples and a guard after them. A
//     carrier has 0, 2, 4, 5 or 6 bits, in Telebit's constellations.
//   - The start-up: the answerer's epoch of 1437.5 and 1687.5 Hz, then
//     its comb of all carriers; both measure the line's noise in
//     silence; the caller's tones and comb; the caller's epochs of the
//     carriers that carry 2 bits the answerer's way; the answerer's of
//     those that carry 2 bits both ways. Then each sends the other, in
//     packets on those carriers, the bits and power of each carrier its
//     way (Hughes-Hartogs's allocation).
//   - Packets: one an epoch, a CRC-16 each, a sliding window with
//     selective retransmission.
//   - Adaptive Duplex: the modems take turns, each a turn of 1 to N
//     packets. A turn with little to send is a micro turn: short
//     epochs on fewer carriers.
package pep

import (
	"fmt"
	"math"
)

// The ensemble's values.
const (
	FS       = 8000       // the sample rate
	N        = 1024       // the FFT
	Guard    = 61         // the start-up epoch's guard
	Epoch    = N + Guard  // 1085 samples, 135.6 ms: the start-up's
	TGuard   = 56         // a turn epoch's guard
	TEpoch   = N + TGuard // 1080 samples: a turn's epoch
	Carriers = 511        // bins 1 to 511
	Tone1    = 184        // 1437.5 Hz: the bins of the timing tones
	Tone2    = 216        // 1687.5 Hz
	MaxBits  = 6          // the most bits of a carrier
	Pilot    = 15         // a loading's code for a pilot
)

// Loading is how the carriers of one direction are used.
type Loading struct {
	// Bits are the bits of each carrier by bin (0 to 511): 0, 2, 4, 5,
	// 6, or Pilot.
	Bits []uint8
	// Gain is the amplitude of each carrier against the comb's.
	Gain []float32
	// Total is the data bits of an epoch.
	Total int
}

// Clear turns every carrier off, the pilots on at the comb's level.
func (l *Loading) Clear() {
	l.Bits = make([]uint8, Carriers+1)
	l.Gain = make([]float32, Carriers+1)
	l.Bits[Tone1], l.Bits[Tone2] = Pilot, Pilot
	l.Gain[Tone1], l.Gain[Tone2] = 1, 1
	l.count()
}

// uniform puts b bits on the carriers of mask (by bin) at the comb's
// level.
func (l *Loading) uniform(mask []uint8, b int) {
	l.Clear()
	for k := 1; k <= Carriers; k++ {
		if mask[k] != 0 && l.Bits[k] != Pilot {
			l.Bits[k] = uint8(b)
			l.Gain[k] = 1
		}
	}
	l.count()
}

// count counts Total.
func (l *Loading) count() {
	l.Total = 0
	for _, b := range l.Bits {
		if b != Pilot {
			l.Total += int(b)
		}
	}
}

// Octets returns the octets of a packet in an epoch.
func (l *Loading) Octets() int { return l.Total / 8 }

// String returns the loading as "b2x10 b6x300 1838 bits an epoch".
func (l *Loading) String() string {
	var n [16]int
	for k := 1; k <= Carriers; k++ {
		n[l.Bits[k]&15]++
	}
	s := ""
	for b := 1; b <= MaxBits; b++ {
		if n[b] != 0 {
			s += fmt.Sprintf("b%dx%d ", b, n[b])
		}
	}
	return s + fmt.Sprintf("%d bits an epoch", l.Total)
}

// crc16 returns the CRC-16 of X.25 (0x1021, the highest bit first, the
// register all ones at the start) of p.
func crc16(p []byte) uint16 {
	crc := uint16(0xffff)
	for _, c := range p {
		crc ^= uint16(c) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// scramble XORs the packet's scrambler on p: a 16 bit LFSR (x^16 +
// x^14 + x^13 + x^11 + 1) from the same seed for every packet.
func scramble(p []byte) {
	s := uint16(0xace1)
	for i := range p {
		var v byte
		for k := range 8 {
			bit := (s ^ s>>2 ^ s>>3 ^ s>>5) & 1
			s = s>>1 | bit<<15
			v |= byte(s&1) << k
		}
		p[i] ^= v
	}
}

// seqDiff returns b - a of two sequence numbers.
func seqDiff(b, a uint8) uint8 { return b - a }

// inWindow tells whether b is in [a, a + window).
func inWindow(b, a uint8) bool { return seqDiff(b, a) < window }

// steps are the bits a carrier may take, fewest first.
var steps = [...]int{0, 2, 4, 5, 6}

// Telebit's constellations, as the T3000's PEP DSP program has them: of
// a carrier's b bits v, the two lowest the quadrant (bit 1 x negative,
// bit 0 y negative), the rest the point in it, from a nested table of
// the first quadrant's (each axis Gray coded); 5 and 7 bits the cross
// constellations through tables of their own into it, 3 an eight point
// star.
var (
	tbQuad = [64][2]int8{
		{1, 1}, {1, 3}, {3, 1}, {3, 3}, {1, 7}, {1, 5}, {3, 7}, {3, 5},
		{7, 1}, {7, 3}, {5, 1}, {5, 3}, {7, 7}, {7, 5}, {5, 7}, {5, 5},
		{1, 15}, {1, 13}, {3, 15}, {3, 13}, {1, 9}, {1, 11}, {3, 9}, {3, 11},
		{7, 15}, {7, 13}, {5, 15}, {5, 13}, {7, 9}, {7, 11}, {5, 9}, {5, 11},
		{15, 1}, {15, 3}, {13, 1}, {13, 3}, {15, 7}, {15, 5}, {13, 7}, {13, 5},
		{9, 1}, {9, 3}, {11, 1}, {11, 3}, {9, 7}, {9, 5}, {11, 7}, {11, 5},
		{15, 15}, {15, 13}, {13, 15}, {13, 13}, {15, 9}, {15, 11}, {13, 9}, {13, 11},
		{9, 15}, {9, 13}, {11, 15}, {11, 13}, {9, 9}, {9, 11}, {11, 9}, {11, 11},
	}
	tbCross32  = [8]uint8{0, 1, 2, 3, 10, 5, 11, 7}
	tbCross128 = [32]uint8{
		0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
		40, 41, 42, 43, 20, 21, 22, 23, 44, 45, 46, 47, 28, 29, 30, 31,
	}
	tbStar = [8][2]int8{{1, 1}, {-1, 1}, {1, -1}, {-1, -1}, {0, 3}, {-3, 0}, {3, 0}, {0, -3}}

	// tbPts are the points of b bits (2 to 8) at a mean power of 1, by
	// value; tbDmin the least squared distance of the odd ones.
	tbPts  [9][]complex64
	tbDmin [9]float32
)

// init makes the constellations.
func init() {
	for b := 2; b <= 8; b++ {
		n := 1 << b
		p := make([]complex64, n)
		e := 0.0
		for v := range n {
			var x, y float32
			if b == 3 {
				x, y = float32(tbStar[v][0]), float32(tbStar[v][1])
			} else {
				i := v >> 2
				switch b {
				case 5:
					i = int(tbCross32[i])
				case 7:
					i = int(tbCross128[i])
				}
				x, y = float32(tbQuad[i][0]), float32(tbQuad[i][1])
				if v&2 != 0 {
					x = -x
				}
				if v&1 != 0 {
					y = -y
				}
			}
			p[v] = complex(x, y)
			e += float64(x*x + y*y)
		}
		sc := float32(1 / math.Sqrt(e/float64(n)))
		for v := range p {
			p[v] *= complex(sc, 0)
		}
		tbPts[b] = p
		if b&1 != 0 {
			d := float32(1e30)
			for i := range p {
				for j := i + 1; j < n; j++ {
					d = min(d, norm(p[i]-p[j]))
				}
			}
			tbDmin[b] = d
		}
	}
}

// norm returns |z|^2.
func norm(z complex64) float32 { return real(z)*real(z) + imag(z)*imag(z) }

// tbMap returns Telebit's point of b bits v.
func tbMap(b int, v uint32) complex64 { return tbPts[b][v&(1<<b-1)] }

// tbSlice returns the value of the point of b bits nearest z.
func tbSlice(b int, z complex64) uint32 {
	best, d := 0, float32(1e30)
	for v, p := range tbPts[b] {
		if e := norm(z - p); e < d {
			d, best = e, v
		}
	}
	return uint32(best)
}

// qamSNRNeeded returns the SNR (a ratio) that a square QAM (or BPSK)
// of b bits needs: (d/2) q sigma apart.
func qamSNRNeeded(b int, q float32) float32 {
	mi, mq := (b+1)/2, b/2
	li, lq := 1<<mi, 1<<mq
	p := float32((li*li-1)+(lq*lq-1)) / 3
	return q * q * p / 2
}

// tbSNRNeeded returns the SNR (a ratio) that b bits need: the points'
// mean power (1) against their half distance squared, times q^2 / 2.
func tbSNRNeeded(b int) float32 {
	const q = 4.75
	if b < 3 || b&1 == 0 {
		return qamSNRNeeded(b, q)
	}
	return q * q / (tbDmin[b] / 4) / 2
}
