// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// convNext is the 8 state convolutional encoder of V.17 and V.32bis:
// the next state from the state and the differential state Y1Y2.
var convNext = [8][4]uint8{
	{0, 2, 3, 1}, {4, 7, 5, 6}, {1, 3, 2, 0}, {7, 4, 6, 5},
	{2, 0, 1, 3}, {6, 5, 7, 4}, {3, 1, 0, 2}, {5, 6, 4, 7},
}

// TrellisEnc is the rotationally invariant 8 state trellis encoder of
// V.17 and V.32bis: the differential encoding of Q1Q2 (addition mod 4)
// and the convolutional encoder that makes Y0.
type TrellisEnc struct {
	Diff, Conv int
}

// Encode codes the scrambled bits of one symbol. It returns the
// constellation index: bit 0 Y0, bits 1-2 Y1Y2, bits 3 and up Q3 and up.
//
//   - q: the bits of the symbol, Q1 in bit 0.
//   - bits: the data bits a symbol.
func (t *TrellisEnc) Encode(q, bits int) int {
	t.Diff = (t.Diff + q&3) & 3
	t.Conv = int(convNext[t.Conv][t.Diff])
	return (q<<1)&^7&(1<<(bits+1)-1) | t.Diff<<1 | (t.Conv>>2)&1
}

// NearestPoint returns the index of the point nearest to z among
// pts[0], pts[step], ... below pts[n] (the first of equals): a slicer
// on a constellation table.
func NearestPoint(pts []Cplx, n int, z Cplx, step int) int {
	best := 0
	bd := float32(1e30)
	for k := 0; k < n; k += step {
		if d := z.Sub(pts[k]).Pow(); d < bd {
			bd, best = d, k
		}
	}
	return best
}

// The sizes of the Viterbi decoder.
const (
	ViterbiDepth  = 16 // the symbols of the survivor paths
	viterbiSubMax = 64 // the points of a subset, at most
)

// Viterbi is the decoder of the trellis code: branch metrics from the
// nearest point of each of the 8 subsets, add-compare-select over the 8
// states and a trace back of ViterbiDepth - 1 symbols.
type Viterbi struct {
	nbits   int
	points  []Cplx
	npoints int
	metric  [8]float32
	path    [ViterbiDepth][8]int16 // the decided point of each state
	prev    [ViterbiDepth][8]int8  // the state before
	pos     int
	filled  int
	// LastY12 is the state of the differential decoder.
	LastY12 int
	// The points by subset (index bits 0-2), real and imaginary parts
	// apart: point j * 8 + k is subRe[k][j], subIm[k][j].
	subRe, subIm [8][viterbiSubMax]float32
	// The results of Nearest: the nearest point of each subset and the
	// square of its distance.
	nearD [8]float32
	nearI [8]int
}

// Init makes a new decoder and clears the paths.
//
//   - points: the 2^(nbits + 1) points, indexed as TrellisEnc.Encode
//     gives them.
//   - nbits: the data bits a symbol.
func (v *Viterbi) Init(points []Cplx, nbits int) {
	*v = Viterbi{points: points, nbits: nbits}
	v.npoints = min(1<<(nbits+1), 8*viterbiSubMax)
	// A point far away where a subset has none: its distance is above
	// 1e30 and the decoder never takes it.
	for k := range 8 {
		for j := range viterbiSubMax {
			v.subRe[k][j] = 1e18
		}
	}
	for i := range v.npoints {
		v.subRe[i&7][i>>3] = points[i].Re
		v.subIm[i&7][i>>3] = points[i].Im
	}
}

// Points returns the constellation of the decoder.
func (v *Viterbi) Points() []Cplx { return v.points[:v.npoints] }

// Decode takes one received point. It returns the data bits (Q1 in
// bit 0) of the symbol ViterbiDepth - 1 periods ago and its point, or
// -1 while the paths fill.
func (v *Viterbi) Decode(z Cplx) (int, Cplx) {
	v.Nearest(z)
	return v.DecodeNearest()
}

// Nearest is the first half of Decode: it finds the nearest point of
// each subset to z, and returns the index of the nearest of all points
// (the first of equals, as NearestPoint).
func (v *Viterbi) Nearest(z Cplx) int {
	n := ((v.npoints >> 3) + 3) &^ 3
	for k := range 8 {
		pr, pi := v.subRe[k][:n], v.subIm[k][:n]
		bd, bj := float32(1e30), 0
		for j := range pr {
			dr, di := z.Re-pr[j], z.Im-pi[j]
			if d := dr*dr + di*di; d < bd {
				bd, bj = d, j
			}
		}
		v.nearD[k] = bd
		v.nearI[k] = bj*8 + k
	}
	best := 0
	for k := 1; k < 8; k++ {
		if v.nearD[k] < v.nearD[best] || (v.nearD[k] == v.nearD[best] && v.nearI[k] < v.nearI[best]) {
			best = k
		}
	}
	return v.nearI[best]
}

// DecodeNearest is the second half of Decode, on the point of the last
// Nearest.
func (v *Viterbi) DecodeNearest() (int, Cplx) {
	var m [8]float32
	for s := range m {
		m[s] = 1e30
	}
	pos := v.pos
	prev, path := &v.prev[pos], &v.path[pos]
	for s := range 8 {
		next := &convNext[s]
		for k := range 4 {
			ns := next[k] & 7
			sub := k<<1 | int(ns>>2)&1
			if mt := v.metric[s] + v.nearD[sub]; mt < m[ns] {
				m[ns] = mt
				prev[ns] = int8(s)
				path[ns] = int16(v.nearI[sub])
			}
		}
	}
	bm := m[0]
	for _, x := range m[1:] {
		bm = min(bm, x)
	}
	for s := range m {
		v.metric[s] = m[s] - bm
	}
	ret, pt := -1, Cplx{}
	if v.filled++; v.filled >= ViterbiDepth {
		// The trace back from the best state (the last of equals).
		s := 0
		for k := range 8 {
			if v.metric[k] == 0 {
				s = k
			}
		}
		k := pos
		for range ViterbiDepth - 1 {
			s = int(v.prev[k][s])
			if k == 0 {
				k = ViterbiDepth
			}
			k--
		}
		idx := int(v.path[k][s])
		pt = v.points[idx]
		y12 := (idx >> 1) & 3
		q := (y12 - v.LastY12) & 3
		v.LastY12 = y12
		ret = q | (idx>>3)<<2
		v.filled = ViterbiDepth
	}
	v.pos = (pos + 1) % ViterbiDepth
	return ret, pt
}
