// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import "math"

// The shell mapper of V.ARC/QAM (11.6, and the grid of cells of 11.10),
// as varc_trellis.cpp and varc_ldpc.cpp have it each: the bits of a
// frame of eight symbols select the rings of its symbols, the frames of
// least total first, and those of one total counted off by halves
// (V.34 9.4).

// ShellFrame is the symbols of a frame of the shell mapper.
const ShellFrame = 8

// shellMapper is the shell mapper of one number of rings.
type shellMapper struct {
	rings          int
	g1, g2, g4, g8 []uint64 // the ways to make each total from 1, 2, 4, 8 rings
	below          []uint64 // the frames of each total before it
}

// newShellMapper returns the mapper of shellBits bits a frame: about
// 1.2 * 2^(bits/8) rings.
func newShellMapper(shellBits uint32) shellMapper {
	m := shellMapper{rings: 1}
	if shellBits != 0 {
		m.rings = int(math.Ceil(1.2 * math.Pow(2, float64(shellBits)/8)))
	}
	m.g1 = make([]uint64, m.rings)
	for i := range m.g1 {
		m.g1[i] = 1
	}
	m.g2 = convolve(m.g1, m.g1)
	m.g4 = convolve(m.g2, m.g2)
	m.g8 = convolve(m.g4, m.g4)
	var sum uint64
	for _, c := range m.g8 {
		m.below = append(m.below, sum)
		sum += c
	}
	m.below = append(m.below, sum)
	return m
}

// convolve returns the polynomial product of a and b.
func convolve(a, b []uint64) []uint64 {
	out := make([]uint64, len(a)+len(b)-1)
	for i := range a {
		for j := range b {
			out[i+j] += a[i] * b[j]
		}
	}
	return out
}

// countOf returns ways[part], 0 outside.
func countOf(ways []uint64, part int) uint64 {
	if part >= 0 && part < len(ways) {
		return ways[part]
	}
	return 0
}

// Rings returns the number of rings.
func (m *shellMapper) Rings() int { return m.rings }

// ringUse returns how often each ring is used, from the frames that
// shellBits bits reach (the parts add up to 1).
func (m *shellMapper) ringUse(shellBits uint32) []float64 {
	g7 := convolve(m.g4, convolve(m.g2, m.g1))
	frames := uint64(1) << shellBits
	last := 0
	for t, b := range m.below {
		if b < frames {
			last = t
		}
	}
	last = min(last, len(m.g8)-1)
	part := float64(frames-m.below[last]) / float64(m.g8[last])
	used := make([]float64, m.rings)
	all := 0.0
	for ring := range m.rings {
		for total := ring; total <= last; total++ {
			ways := float64(countOf(g7, total-ring))
			if total == last {
				ways *= part
			}
			used[ring] += ways
		}
		all += used[ring]
	}
	for i := range used {
		used[i] /= all
	}
	return used
}

// RingsFor returns the rings of the frame of number n.
func (m *shellMapper) RingsFor(n uint64) [ShellFrame]int {
	total := 0
	for t, b := range m.below {
		if b <= n {
			total = t
		}
	}
	total = min(total, len(m.g8)-1)
	var out [ShellFrame]int
	m.halve(m.g4, total, n-m.below[total], 4, out[:])
	return out
}

// halve splits total between the two halves of 2*half rings, the nth
// way, and on down to pairs.
//
//   - ways: the ways to make each total from half rings.
func (m *shellMapper) halve(ways []uint64, total int, n uint64, half int, out []int) {
	first := 0
	for {
		here := countOf(ways, first) * countOf(ways, total-first)
		if n < here {
			break
		}
		n -= here
		first++
	}
	// (not 0: here was more than n)
	waysFirst := max(countOf(ways, first), 1)
	low, high := n%waysFirst, n/waysFirst
	if half == 2 {
		m.pair(first, low, out)
		m.pair(total-first, high, out[2:])
	} else {
		m.halve(m.g2, first, low, half/2, out)
		m.halve(m.g2, total-first, high, half/2, out[half:])
	}
}

// pair sets out[0:2] to the nth pair of rings that add up to total.
func (m *shellMapper) pair(total int, n uint64, out []int) {
	least := max(total-(m.rings-1), 0)
	out[0] = least + int(n)
	out[1] = total - out[0]
}

// shellPart is a total of rings and the number of its way.
type shellPart struct {
	total int
	n     uint64
}

// NumberOf returns the number of the frame of rings r (RingsFor in
// reverse).
func (m *shellMapper) NumberOf(r [ShellFrame]int) uint64 {
	pairOf := func(a, b int) shellPart {
		return shellPart{a + b, uint64(a - max(0, a+b-(m.rings-1)))}
	}
	join := func(ways []uint64, x, y shellPart) shellPart {
		total := x.total + y.total
		var before uint64
		for p := range x.total {
			before += countOf(ways, p) * countOf(ways, total-p)
		}
		return shellPart{total, before + x.n + y.n*countOf(ways, x.total)}
	}
	first := join(m.g2, pairOf(r[0], r[1]), pairOf(r[2], r[3]))
	second := join(m.g2, pairOf(r[4], r[5]), pairOf(r[6], r[7]))
	all := join(m.g4, first, second)
	return m.below[all.total] + all.n
}
