// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import "math"

// subsetTab holds the 2D subset labels, by ((x - 1) & 6) / 2 + 2 * ((y -
// 1) & 6).
var subsetTab = [16]uint8{0, 7, 4, 3, 5, 2, 1, 6, 4, 3, 0, 7, 1, 6, 5, 2}

// SubsetLabel returns the 2D subset label (0 .. 7) of the point (x, y)
// with odd coordinates (9.6.3/V.34).
func SubsetLabel(x, y int) int {
	return int(subsetTab[((x-1)&6)/2+2*((y-1)&6)])
}

// ConvIn returns the encoder input Y1 | Y2 << 1 | Y3 << 2 | Y4 << 3 of a
// 4D symbol from the subset labels s0 and s1 of its two halves.
func ConvIn(s0, s1 int) int {
	row := [4][8]uint8{
		{0, 0, 1, 1, 0, 0, 1, 1},
		{3, 2, 2, 3, 3, 2, 2, 3},
		{1, 1, 0, 0, 1, 1, 0, 0},
		{2, 3, 3, 2, 2, 3, 3, 2},
	}
	return int(row[s0&3][s1]) | (s0&2)<<1 | ((s0^s1)&4)<<1
}

// trellisCalc returns the next state of the encoder of states (16, 32
// or 64) from the state st with the input y (Figures 10 to 12/V.34).
// The low bit of a state is Y0.
func trellisCalc(states, st, y int) int {
	y0, y1, y2 := st&1, y&1, (y>>1)&1
	y3, y4 := (y>>2)&1, (y>>3)&1
	switch states {
	case 16:
		return (st >> 1) ^ (y1 | y2<<1 | y2<<2) ^ (y0 << 2) ^ (y0 << 3)
	case 32:
		return (st >> 1) ^ (y2 | y4<<1 | y1<<2 | y2<<3 | y0<<4)
	}
	var r [6]int
	for i := range r {
		r[i] = (st >> i) & 1
	}
	return (r[1] ^ r[3] ^ y2) |
		r[0]<<1 |
		r[3]<<2 |
		(r[3]^y1^r[4])<<3 |
		(r[2]^y3^(r[3]&y2)^r[4]^r[5])<<4 |
		(y4^r[4]^r[5]^(r[3]&(y1^r[4])))<<5
}

// trellisTab holds the next states of the three codes and the view of
// the Viterbi decoder. Each code is four groups of states / 4 states:
// every state of a group goes to every state of one group, and to no
// other.
type trellisTab struct {
	// next[c][state][y]: c 0, 1, 2 for 16, 32 and 64 states.
	next [3][64][16]uint8
	// red[c][y]: the input y without the bits that do not change the
	// next state (the 32 state code's Y3).
	red [3][16]uint8
	// pair[n][g]: the label pairs l0 * 8 + l1 of each input and Y0 (g:
	// the input, + ny with Y0 1), lowest first. n 0: the 16 state code
	// (8 pairs each); n 1: the others (2 each).
	pair [2][32][8]uint8
	// grpSrc[c][g]: the states of group g, lowest first.
	// grpDst[c][g][u]: the state that the first of them goes to with
	// the input of red u. grpW[c][g][i]: state i of the group goes to
	// grpDst[c][g][u] with the input of red u ^ (grpW & 15); bit 4 is
	// the state's Y0.
	grpSrc, grpDst, grpW [3][4][16]uint8
	conv                 [64]uint8 // ConvIn(l0, l1) by l0 * 8 + l1
}

// trellis holds the tables of the three codes.
var trellis = makeTrellis()

// codeOf returns the index (0, 1, 2) of the code of states.
func codeOf(states int) int {
	switch states {
	case 16:
		return 0
	case 32:
		return 1
	}
	return 2
}

// makeTrellis builds the tables of the three codes. It panics when a
// code does not have the group form that the decoder uses.
func makeTrellis() *trellisTab {
	t := &trellisTab{}
	ok := true
	for c := 0; c < 3; c++ {
		states := 16 << c
		for st := 0; st < states; st++ {
			for y := 0; y < 16; y++ {
				t.next[c][st][y] = uint8(trellisCalc(states, st, y))
			}
		}
	}
	for c := 0; c < 3; c++ {
		states, ny := 16<<c, 16
		if c == 0 {
			ny = 4
		}
		gs := states / 4
		var key, cnt [4]int
		var seen [64]int
		groups := 0
		for y := 0; y < 16; y++ {
			if c == 1 {
				t.red[c][y] = uint8(y&3 | (y>>3)<<2)
			} else {
				t.red[c][y] = uint8(y)
			}
		}
		// The states that go to the same states are a group.
		for st := 0; st < states; st++ {
			low := 64
			for y := 0; y < ny; y++ {
				low = min(low, int(t.next[c][st][y]))
			}
			g := 0
			for g < groups && key[g] != low {
				g++
			}
			if g == groups {
				if groups == 4 {
					ok = false
					continue
				}
				key[groups] = low
				groups++
			}
			if cnt[g] == gs {
				ok = false
				continue
			}
			t.grpSrc[c][g][cnt[g]] = uint8(st)
			cnt[g]++
		}
		for g := 0; g < 4; g++ {
			if cnt[g] != gs {
				ok = false
				continue
			}
			s0 := t.grpSrc[c][g][0]
			for y := 0; y < ny; y++ {
				t.grpDst[c][g][t.red[c][y]] = t.next[c][s0][y]
			}
			for u := 0; u < gs; u++ {
				seen[t.grpDst[c][g][u]]++
			}
			for i := 0; i < gs; i++ {
				st := t.grpSrc[c][g][i]
				w := -1
				for y := 0; y < ny; y++ {
					if t.next[c][st][y] == t.grpDst[c][g][0] {
						w = int(t.red[c][y])
					}
				}
				if w < 0 {
					ok = false
					continue
				}
				t.grpW[c][g][i] = uint8(w | int(st&1)<<4)
				for y := 0; y < ny; y++ {
					r := int(t.red[c][y])
					if r >= gs || t.next[c][st][y] != t.grpDst[c][g][r^w] {
						ok = false
					}
				}
			}
		}
		for ns := 0; ns < states; ns++ {
			if seen[ns] != 1 {
				ok = false
			}
		}
	}
	for l0 := 0; l0 < 8; l0++ {
		for l1 := 0; l1 < 8; l1++ {
			t.conv[l0*8+l1] = uint8(ConvIn(l0, l1))
		}
	}
	// The decoder's label pairs.
	for n := 0; n < 2; n++ {
		ny := 4
		if n == 1 {
			ny = 16
		}
		var cnt [32]int
		for l := 0; l < 64; l++ {
			g := int(t.conv[l])&(ny-1) + ((l>>3)^l)&1*ny
			if cnt[g] == 32/ny {
				ok = false
				continue
			}
			t.pair[n][g][cnt[g]] = uint8(l)
			cnt[g]++
		}
		for g := 0; g < 2*ny; g++ {
			if cnt[g] != 32/ny {
				ok = false
			}
		}
	}
	if !ok {
		panic("v34: a trellis code without the group form")
	}
	return t
}

// TrellisNext returns the next state of the code of states (16, 32 or
// 64) from the state st with the input y. Its low bit is Y0.
func TrellisNext(states, st, y int) int {
	return int(trellis.next[codeOf(states)][st][y])
}

// rotate turns (x, y) clockwise by k quarter turns.
func rotate(x, y, k int) (int, int) {
	for k &= 3; k > 0; k-- {
		x, y = y, -x
	}
	return x, y
}

// pack returns the point (x, y) as one int32: x in the low 16 bits.
func pack(x, y int) int32 { return int32(uint32(uint16(x)) | uint32(y)<<16) }

// unpack returns the point that pack made.
func unpack(v int32) (int, int) { return int(int16(v)), int(v >> 16) }

// noPath is the metric of a state with no path.
const noPath = float32(1e30)

// Viterbi4d is the Viterbi decoder of the 4D trellis code (9.6.3/V.34;
// V.92's PCM upstream codes the same way), TB 4D symbols behind. Its
// input is the best point of each of the 8 subsets of each 2D half, and
// that point's metric. Its output is the points of the 4D symbol TB - 1
// back on the best path.
type Viterbi4d struct {
	tb     int
	metric [64]float32
	prev   [][64]uint8
	// sel: of the path into each state at each time, the index of
	// that time's points (ga, gb) of the 4D symbol.
	sel    [][64]uint8
	ga, gb [][32]int32
	t      int
	n      int
}

// NewViterbi4d returns a decoder tb 4D symbols behind.
func NewViterbi4d(tb int) *Viterbi4d {
	v := &Viterbi4d{tb: tb}
	v.prev = make([][64]uint8, tb)
	v.sel = make([][64]uint8, tb)
	v.ga = make([][32]int32, tb)
	v.gb = make([][32]int32, tb)
	return v
}

// Init clears the paths. With start < 0 the decoder starts from any
// state: a receiver turned by 90, 180 or 270 degrees sees the code
// sequence of another start state. Else it starts from start alone.
func (v *Viterbi4d) Init(start int) {
	for s := range v.metric {
		if start < 0 || s == start {
			v.metric[s] = 0
		} else {
			v.metric[s] = noPath
		}
	}
	v.t, v.n = 0, 0
}

// Step decodes one 4D symbol of the code of states (16, 32 or 64).
//
//   - v0: 1 inverts Y0 (the superframe sync of V.34), else 0.
//   - da, ca: the first half's metric and best point of each subset.
//   - db, cb: the same for the second half.
//
// It returns true and the points of the 4D symbol TB - 1 back, or false
// while the paths fill.
func (v *Viterbi4d) Step(states, v0 int, da *[8]float32, ca *[8]int32, db *[8]float32, cb *[8]int32) (out [2]int32, ok bool) {
	tt := v.t
	ny := 16
	if states == 16 {
		ny = 4
	}
	// The best pair of subsets for each encoder input and Y0: the
	// first of the smallest.
	var gm [32]float32
	pair := &trellis.pair[0]
	if ny == 16 {
		pair = &trellis.pair[1]
	}
	np := 32 / ny
	for g := 0; g < 2*ny; g++ {
		bp := int(pair[g][0])
		m := da[bp>>3] + db[bp&7]
		for k := 1; k < np; k++ {
			q := int(pair[g][k])
			if mq := da[q>>3] + db[q&7]; mq < m {
				bp, m = q, mq
			}
		}
		gm[g] = m
		v.ga[tt][g] = ca[bp>>3]
		v.gb[tt][g] = cb[bp&7]
	}
	// The inputs that go to the same state (red): the better of them,
	// the lower input when they are equal. gi: its place in gm, by Y0 *
	// 16 + red.
	c := codeOf(states)
	var gr [2][16]float32
	var gi [32]uint8
	for g := 0; g < 2; g++ {
		for y := 0; y < 16; y++ {
			gr[g][y] = float32(math.Inf(1))
		}
		for y := 0; y < ny; y++ {
			r, i := int(trellis.red[c][y]), g*ny+y
			if gm[i] < gr[g][r] {
				gr[g][r] = gm[i]
				gi[g*16+r] = uint8(i)
			}
		}
	}
	// Add, compare and select, a group at a time: each state of the
	// group (lowest first) to each state it goes to; that state keeps
	// the first strictly smallest metric.
	var m2 [64]float32
	gs := (16 << c) / 4
	v0 &= 1
	for grp := 0; grp < 4; grp++ {
		src, dst, wt := &trellis.grpSrc[c][grp], &trellis.grpDst[c][grp], &trellis.grpW[c][grp]
		var bm [16]float32
		var bk [16]int
		for u := 0; u < gs; u++ {
			bm[u], bk[u] = noPath, -1
		}
		for i := 0; i < gs; i++ {
			ms := v.metric[src[i]]
			if ms >= 1e29 {
				continue
			}
			// U0 = Y0 ^ V0 (no precoding: C0 = 0).
			row := &gr[int(wt[i]>>4)^v0]
			w := int(wt[i] & 15)
			for u := 0; u < gs; u++ {
				if cv := ms + row[u^w]; cv < bm[u] {
					bm[u], bk[u] = cv, i
				}
			}
		}
		for u := 0; u < gs; u++ {
			ns := dst[u]
			m2[ns] = bm[u]
			if bk[u] < 0 {
				continue
			}
			v.sel[tt][ns] = gi[(u^int(wt[bk[u]]))^v0<<4]
			v.prev[tt][ns] = src[bk[u]]
		}
	}
	states = 16 << c
	best, bs := m2[0], 0
	for s := 1; s < states; s++ {
		if m2[s] < best {
			best, bs = m2[s], s
		}
	}
	for s := 0; s < states; s++ {
		v.metric[s] = m2[s] - best
	}
	v.t = (tt + 1) % v.tb
	v.n++
	if v.n < v.tb {
		return out, false
	}
	// Trace back from the best state to the oldest symbol kept.
	s := bs
	for k := 0; k < v.tb-1; k++ {
		s = int(v.prev[tt][s])
		tt = (tt + v.tb - 1) % v.tb
	}
	out[0] = v.ga[tt][v.sel[tt][s]]
	out[1] = v.gb[tt][v.sel[tt][s]]
	return out, true
}

// Flush returns the 4D symbols not yet out (up to TB - 1, fewer while
// the paths were still filling) on the best path, oldest first. A
// decoder for a transmitter's encoder that starts again (V.92's B1u in
// a fast parameter exchange) then calls Init(0).
func (v *Viterbi4d) Flush() [][2]int32 {
	m := min(v.n, v.tb-1)
	tt := (v.t + v.tb - 1) % v.tb
	bs := 0
	for s := 1; s < 64; s++ {
		if v.metric[s] < v.metric[bs] {
			bs = s
		}
	}
	out := make([][2]int32, m)
	s := bs
	for k := m - 1; k >= 0; k-- {
		out[k] = [2]int32{v.ga[tt][v.sel[tt][s]], v.gb[tt][v.sel[tt][s]]}
		s = int(v.prev[tt][s])
		tt = (tt + v.tb - 1) % v.tb
	}
	return out
}
