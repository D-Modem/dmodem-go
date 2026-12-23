// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// ShellMap is the shell mapper (9.4/V.34). It returns the rings of the
// 8 symbols of a mapping frame from the value r0 of its shell mapping
// bits.
func (p *Params) ShellMap(r0 uint32) (m [8]int) {
	mm := p.M
	a := 1
	for ; a < 8*mm-6 && p.z8[a] <= uint64(r0); a++ {
	}
	a--
	r1 := uint64(r0) - p.z8[a]
	b := 0
	for ; ; b++ {
		t := p.g4p(b) * p.g4p(a-b)
		if r1 < t {
			break
		}
		r1 -= t
	}
	r2, r3 := r1%p.g4p(b), r1/p.g4p(b)
	c := 0
	for ; ; c++ {
		t := p.g2p(c) * p.g2p(b-c)
		if r2 < t {
			break
		}
		r2 -= t
	}
	d := 0
	for ; ; d++ {
		t := p.g2p(d) * p.g2p(a-b-d)
		if r3 < t {
			break
		}
		r3 -= t
	}
	// pair sets m[i], m[i+1]: the ring pair of index v among those
	// with the sum.
	pair := func(i, sum, v int) {
		if sum < mm {
			m[i], m[i+1] = v, sum-v
		} else {
			m[i+1] = mm - 1 - v
			m[i] = sum - m[i+1]
		}
	}
	pair(0, c, int(r2%p.g2p(c)))
	pair(2, b-c, int(r2/p.g2p(c)))
	pair(4, d, int(r3%p.g2p(d)))
	pair(6, a-b-d, int(r3/p.g2p(d)))
	return m
}

// pairIndex returns the index of the ring pair (x, y) among the pairs
// with its sum, as ShellMap numbers them.
func (p *Params) pairIndex(x, y int) uint64 {
	if x+y < p.M {
		return uint64(x)
	}
	return uint64(p.M - 1 - y)
}

// ShellDemap is the inverse of ShellMap: r0 from the 8 rings m.
func (p *Params) ShellDemap(m *[8]int) uint32 {
	a := 0
	for _, v := range m {
		a += v
	}
	b, c, d := m[0]+m[1]+m[2]+m[3], m[0]+m[1], m[4]+m[5]
	r := p.z8[a]
	for i := 0; i < b; i++ {
		r += p.g4p(i) * p.g4p(a-i)
	}
	// r1 = r2 + r3 g4(b)
	var r2, r3 uint64
	for i := 0; i < c; i++ {
		r2 += p.g2p(i) * p.g2p(b-i)
	}
	r2 += p.pairIndex(m[0], m[1]) + p.pairIndex(m[2], m[3])*p.g2p(c)
	for i := 0; i < d; i++ {
		r3 += p.g2p(i) * p.g2p(a-b-i)
	}
	r3 += p.pairIndex(m[4], m[5]) + p.pairIndex(m[6], m[7])*p.g2p(d)
	r += r2 + r3*p.g4p(b)
	return uint32(r)
}
