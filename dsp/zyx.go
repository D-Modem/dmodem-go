// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "sync"

// The frames of ZyXEL's ZyX 16800 to ZyX 7200 (dsp/zyx.h of the C++
// modem). A frame of 8 symbols carries 7 groups of N bits (N = 7 to 3
// for 16800 to 7200): the 7N bits in order, the first K the index of a
// row of ZyxRings (the least significant bit first), then M bits for
// each symbol, its Q1 Q2 first and its uncoded bits after. The row gives
// each symbol its ring (0 to 3), label bits 3 and 4. Inner rings are
// more frequent than outer rings (shell mapping).

const (
	// ZyxFrame is the symbols of a frame.
	ZyxFrame = 8
	// ZyxGroups is the groups of N bits of a frame.
	ZyxGroups = 7
	// ZyxMaxBits is the bits of the frame of ZyX 16800 (7 x 7).
	ZyxMaxBits = 49
)

// ZyxFrameRate is a framed rate: N bits a group, K index bits, M bits
// a symbol (Q1 Q2 and M - 2 uncoded). Its points are 2^(M + 3).
type ZyxFrameRate struct {
	N, K, M int
}

// The framed rates: ZyX 16800, 14400, 12000, 9600 and 7200.
var (
	Zyx16800 = ZyxFrameRate{7, 9, 5}
	Zyx14400 = ZyxFrameRate{6, 10, 4}
	Zyx12000 = ZyxFrameRate{5, 11, 3}
	Zyx9600  = ZyxFrameRate{4, 12, 2}
	Zyx7200  = ZyxFrameRate{3, 5, 2}
)

// FrameBits returns the bits that a frame carries: 7N.
func (f *ZyxFrameRate) FrameBits() int { return ZyxGroups * f.N }

// SymBits returns the data bits of the trellis encoder for each
// symbol: Q1 Q2, the ring, the uncoded bits.
func (f *ZyxFrameRate) SymBits() int { return f.M + 2 }

// Encode puts the 7N bits of a frame into the data bits of its 8
// symbols for TrellisEnc.Encode: Q1 Q2 in bits 0-1, the ring in bits
// 2-3, the uncoded bits from bit 4.
//
//   - bits: the bits (0 or 1), in order.
//   - q: the 8 symbols' data bits.
func (f *ZyxFrameRate) Encode(bits []byte, q *[ZyxFrame]int) {
	i, row := 0, 0
	for b := range f.K {
		row |= int(bits[i]&1) << b
		i++
	}
	rings := int(ZyxRings[row])
	for s := range ZyxFrame {
		v := 0
		for b := range f.M {
			v |= int(bits[i]&1) << b
			i++
		}
		q[s] = v&3 | (rings>>(2*s))&3<<2 | v>>2<<4
	}
}

// Decode is the inverse of Encode: the 8 decoded symbols' data bits to
// the 7N bits. It returns false when the rings are no row of the rate
// (the index bits are then 0).
//
//   - q: the 8 symbols' data bits.
//   - bits: the bits, in order.
func (f *ZyxFrameRate) Decode(q *[ZyxFrame]int, bits []byte) bool {
	rings, i := 0, f.K
	for s := range ZyxFrame {
		rings |= (q[s] >> 2 & 3) << (2 * s)
		v := q[s]&3 | q[s]>>4<<2
		for b := range f.M {
			bits[i] = byte(v >> b & 1)
			i++
		}
	}
	row := f.rowOf(rings)
	for b := range f.K {
		bits[b] = 0
		if row >= 0 {
			bits[b] = byte(row >> b & 1)
		}
	}
	return row >= 0
}

// zyxRingRows maps a word of rings to its row of ZyxRings, -1 for
// none. It is made at its first use.
var (
	zyxRingRows     [65536]int16
	zyxRingRowsOnce sync.Once
)

// rowOf returns the row of rings among the first 2^K rows of the rate,
// or -1.
//
//   - rings: the rings of the 8 symbols, 2 bits each.
func (f *ZyxFrameRate) rowOf(rings int) int {
	zyxRingRowsOnce.Do(func() {
		for j := range zyxRingRows {
			zyxRingRows[j] = -1
		}
		for j, r := range ZyxRings {
			zyxRingRows[r] = int16(j)
		}
	})
	r := int(zyxRingRows[rings&0xFFFF])
	if r >= 0 && r < 1<<f.K {
		return r
	}
	return -1
}
