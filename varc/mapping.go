// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import "math"

// The points of V.ARC (9.2): the Gray-coded ladder of levels, the
// square or 2:1 grid of a QAM point, and the bits of a block in the
// order that the modulations take them.

// MaxBits is the most bits on one carrier or symbol.
const MaxBits = 24

// PamLevel returns the level (odd, -(2^bits - 1) to 2^bits - 1) of the
// Gray-coded value on a ladder of 2^bits levels.
func PamLevel(value, bits uint32) int32 {
	if bits == 0 {
		return 0
	}
	index := value
	for shift := uint32(1); shift < bits; shift <<= 1 {
		index ^= index >> shift
	}
	return 2*int32(index) - (int32(1)<<bits - 1)
}

// PamSlice returns the value of the level nearest to x on a ladder of
// 2^bits levels, and that level.
func PamSlice(x float64, bits uint32) (value uint32, level int32) {
	if bits == 0 {
		return 0, 0
	}
	m := int64(1) << bits
	index := int64(math.Round((x + float64(m-1)) / 2))
	index = min(max(index, 0), m-1)
	return uint32(index ^ index>>1), int32(2*index - (m - 1))
}

// qamSplit returns the bits on the I axis and on the Q axis of a point
// of bits bits.
func qamSplit(bits byte) (bi, bq uint32) { return (uint32(bits) + 1) / 2, uint32(bits) / 2 }

// qamScales holds the factor that gives a grid of each size a mean
// power of 1.
var qamScales = func() (s [MaxBits + 1]float64) {
	for b := range s {
		bi, bq := qamSplit(byte(b))
		mi, mq := float64(uint64(1)<<bi), float64(uint64(1)<<bq)
		p := ((mi*mi - 1) + (mq*mq - 1)) / 3
		s[b] = 1
		if p > 0 {
			s[b] = 1 / math.Sqrt(p)
		}
	}
	return s
}()

// QamPoint returns the point of value on a grid of bits bits: the high
// bits on the I axis, the low bits on the Q axis.
func QamPoint(value uint32, bits byte) complex128 {
	bi, bq := qamSplit(bits)
	s := qamScales[bits]
	q := PamLevel(value&(1<<bq-1), bq)
	i := PamLevel(value>>bq, bi)
	return complex(float64(i)*s, float64(q)*s)
}

// QamSlice returns the value of the point of a grid of bits bits
// nearest to z, and that point.
func QamSlice(z complex128, bits byte) (uint32, complex128) {
	bi, bq := qamSplit(bits)
	s := qamScales[bits]
	vi, li := PamSlice(real(z)/s, bi)
	vq, lq := PamSlice(imag(z)/s, bq)
	return vi<<bq | vq, complex(float64(li)*s, float64(lq)*s)
}

// BitReader reads the bits of a block, the first bit of a value first,
// each octet from its bit 0.
type BitReader struct {
	octets []byte
	at     int
}

// Init reads from the octets o.
func (r *BitReader) Init(o []byte) {
	r.octets = append(r.octets[:0], o...)
	r.at = 0
}

// Take returns the next count bits (0 after the end).
func (r *BitReader) Take(count uint32) uint32 {
	var v uint32
	for i := range count {
		if b := r.at / 8; b < len(r.octets) && r.octets[b]>>(r.at%8)&1 != 0 {
			v |= 1 << i
		}
		r.at++
	}
	return v
}

// BitWriter is the reverse of BitReader.
type BitWriter struct {
	octets []byte
	at     int
}

// Put writes the count low bits of value.
func (w *BitWriter) Put(value, count uint32) {
	for i := range count {
		if w.at%8 == 0 {
			w.octets = append(w.octets, 0)
		}
		if value>>i&1 != 0 {
			w.octets[len(w.octets)-1] |= 1 << (w.at % 8)
		}
		w.at++
	}
}

// Finish returns the octets so far, to n octets (cut or filled with
// 0); the writer starts again.
func (w *BitWriter) Finish(n int) []byte {
	o := make([]byte, n)
	copy(o, w.octets)
	w.octets, w.at = w.octets[:0], 0
	return o
}
