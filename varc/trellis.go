// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"sort"
)

// The trellis code and the shell mapper of V.ARC/QAM (11.6), as
// varc_trellis.cpp: a code of 64 states on eight subsets of the points
// of odd whole numbers, frames of eight symbols whose rings a shell
// mapper selects, and a tail of four symbols that brings the code back
// to state 0 at the end of each block.

// The plan of the trellis code.
const (
	TrellisFrame   = 8                                // the symbols of a frame
	TrellisTail    = 4                                // the symbols that end a block in state 0
	TrellisLeast   = 24                               // the fewest data bits a frame
	TrellisListed  = 100                              // the most data bits a frame of a listed grid
	TrellisMost    = TrellisListed + 6*2*TrellisFrame // the most data bits a frame
	trellisNu      = 6                                // the delay elements of the encoder
	trellisH0      = 0o105                            // the parity-check polynomials
	trellisH1      = 0o32
	trellisH2      = 0o60
	trellisQuarter = 2 * TrellisFrame // the bits that a frame gains each time a point becomes 4
	trellisStates  = 1 << trellisNu
	trellisFar     = 1e300 // a metric that no way reaches
)

// TrellisSubset returns the subset (0 to 7) of the point (x, y) of odd
// whole numbers.
func TrellisSubset(x, y int) int {
	a, b := (x-1)>>1, (y-1)>>1
	alpha, beta := a&1, b&1
	gamma := ((a >> 1) + (b >> 1)) & 1
	return (alpha ^ beta) | alpha<<1 | gamma<<2
}

// TrellisStep does one step of the encoder from state with the two bits
// read, and returns the bit that it adds and the next state.
func TrellisStep(state, read byte) (added, next byte) {
	z1, z2, z0 := uint32(read&1), uint32(read>>1&1), uint32(state&1)
	n := uint32(state >> 1)
	for k := uint32(1); k <= trellisNu; k++ {
		bit := (trellisH0 >> k & 1 & z0) ^ (trellisH1 >> k & 1 & z1) ^ (trellisH2 >> k & 1 & z2)
		n ^= bit << (k - 1)
	}
	return byte(z0), byte(n)
}

// subsetBits returns the three bits of subset w: the column of a pair,
// the row, and the colour of the chessboard of pairs.
func subsetBits(w int) (alpha, beta, gamma int) {
	return (w >> 1) & 1, ((w >> 1) ^ w) & 1, (w >> 2) & 1
}

// squareOf returns the point (x, y) of subset w as a square (u, v) of
// its chessboard.
func squareOf(w, x, y int) (u, v int) {
	al, be, ga := subsetBits(w)
	a, b := (x-2*al-1)>>2, (y-2*be-1)>>2
	return (a + b - ga) >> 1, (a - b - ga) >> 1
}

// pointOf is squareOf in reverse.
func pointOf(w, u, v int) (x, y int) {
	al, be, ga := subsetBits(w)
	return 4*(u+v+ga) + 2*al + 1, 4*(u-v) + 2*be + 1
}

// tiled returns the point of a wide grid: the listed point (x, y) of
// subset w, place (px, py) in its tile of 2^fine points a side.
func tiled(w int, fine uint32, x, y, px, py int) (int, int) {
	if fine == 0 {
		return x, y
	}
	u, v := squareOf(w, x, y)
	half := 1 << (fine - 1)
	return pointOf(w, u<<fine+px-half, v<<fine+py-half)
}

// middle returns twice the middle of the tile of a listed point.
func middle(w int, fine uint32, x, y int) (int, int) {
	if fine == 0 {
		return 2 * x, 2 * y
	}
	half := 1 << (fine - 1)
	lx, ly := tiled(w, fine, x, y, half-1, half-1)
	hx, hy := tiled(w, fine, x, y, half, half)
	return lx + hx, ly + hy
}

// trellisPoint is a listed point of whole odd numbers.
type trellisPoint struct{ x, y int16 }

// TrellisGrid is the grid of one number of data bits a frame.
type TrellisGrid struct {
	shellMapper
	frameBits                  int
	shellBits, innerBits, fine uint32
	points                     [8][]trellisPoint
	scale                      float64
	home                       [][TrellisTail]byte
	rank                       []int // of each listed point of the square of 2 half points a side, -1 if none
	half                       int
}

// NewTrellisGrid returns the grid of frameBits data bits a frame
// (limited to TrellisLeast to TrellisMost).
func NewTrellisGrid(frameBits int) *TrellisGrid {
	frameBits = min(max(frameBits, TrellisLeast), TrellisMost)
	g := &TrellisGrid{frameBits: frameBits}
	// past a list, each point becomes a tile of 4^fine points
	if frameBits > TrellisListed {
		g.fine = uint32((frameBits - TrellisListed + trellisQuarter - 1) / trellisQuarter)
	}
	listed := uint32(frameBits) - g.fine*trellisQuarter
	// two bits a symbol for the code; of the rest, about three a symbol
	// select the rings
	rest := listed - 2*TrellisFrame
	if rest/TrellisFrame > 3 {
		g.innerBits = rest/TrellisFrame - 3
	}
	g.shellBits = rest - TrellisFrame*g.innerBits
	g.shellMapper = newShellMapper(g.shellBits)
	each := g.rings << g.innerBits

	// the points near the middle, by subset, then by energy
	half := (int(math.Ceil(math.Sqrt(4*float64(each)*8/math.Pi)))/2 + 6) &^ 1
	for a := -half; a < half; a++ {
		for b := -half; b < half; b++ {
			x, y := 2*a+1, 2*b+1
			s := TrellisSubset(x, y)
			g.points[s] = append(g.points[s], trellisPoint{int16(x), int16(y)})
		}
	}
	for w := range 8 {
		ps := g.points[w]
		energy := func(p trellisPoint) int {
			mx, my := middle(w, g.fine, int(p.x), int(p.y))
			return mx*mx + my*my
		}
		sort.Slice(ps, func(i, j int) bool {
			ei, ej := energy(ps[i]), energy(ps[j])
			if ei != ej {
				return ei < ej
			}
			if ps[i].x != ps[j].x {
				return ps[i].x < ps[j].x
			}
			return ps[i].y < ps[j].y
		})
		g.points[w] = ps[:each]
	}
	g.half = half
	g.rank = make([]int, 4*half*half)
	for i := range g.rank {
		g.rank[i] = -1
	}
	for w := range 8 {
		for i, p := range g.points[w] {
			a, b := (int(p.x)-1)/2+half, (int(p.y)-1)/2+half
			g.rank[a*2*half+b] = i
		}
	}

	g.scale = 1 / math.Sqrt(g.power())

	// the four reads that bring each state back to 0
	for from := range trellisStates {
		for run := range 1 << (2 * TrellisTail) {
			var way [TrellisTail]byte
			s := byte(from)
			for i := range TrellisTail {
				way[i] = byte(run >> (2 * i) & 3)
				_, s = TrellisStep(s, way[i])
			}
			if s == 0 {
				g.home = append(g.home, way)
				break
			}
		}
	}
	return g
}

// power returns the mean power of the points at a scale of 1.
func (g *TrellisGrid) power() float64 {
	use := g.ringUse(g.shellBits)
	power := 0.0
	spread := 32 * (float64(uint32(1)<<(2*g.fine)) - 1) / 6
	for ring := range g.rings {
		energy := 0.0
		for w := range 8 {
			for i := ring << g.innerBits; i < (ring+1)<<g.innerBits; i++ {
				p := g.points[w][i]
				mx, my := middle(w, g.fine, int(p.x), int(p.y))
				energy += (float64(mx)*float64(mx)+float64(my)*float64(my))/4 + spread
			}
		}
		power += use[ring] * energy / float64(int(8)<<g.innerBits)
	}
	return power
}

// TrellisBlockBits returns the data bits of a block of symbols symbols
// of frameBits bits a frame.
func TrellisBlockBits(frameBits, symbols int) int {
	return max(symbols/TrellisFrame*frameBits-2*TrellisTail, 0)
}

// Scale returns what a point of whole odd numbers is multiplied by for
// unit power.
func (g *TrellisGrid) Scale() float64 { return g.scale }

// ShellBits returns the bits that select the rings of a frame.
func (g *TrellisGrid) ShellBits() uint32 { return g.shellBits }

// Point returns the point of subset s, rank rank (in the subset) and
// place place (in its tile), at unit power.
func (g *TrellisGrid) Point(s, rank int, place uint32) complex128 {
	p := g.points[s][rank]
	mask := uint32(1)<<g.fine - 1
	x, y := tiled(s, g.fine, int(p.x), int(p.y), int(place>>g.fine&mask), int(place&mask))
	return complex(float64(x)*g.scale, float64(y)*g.scale)
}

// nearest returns the point of subset w (whole odd numbers, any
// distance out) nearest to (u, v) (in steps of the scale), and its
// distance squared.
func (g *TrellisGrid) nearest(w int, u, v float64) (x, y int, d2 float64) {
	al, be, ga := subsetBits(w)
	// x = 4A + 2 alpha + 1, y = 4B + 2 beta + 1, A + B even for gamma
	// 0 and odd for 1
	a0 := int(math.Round((u - float64(2*al) - 1) / 4))
	b0 := int(math.Round((v - float64(2*be) - 1) / 4))
	d2 = trellisFar
	for a := a0 - 1; a <= a0+1; a++ {
		for b := b0 - 1; b <= b0+1; b++ {
			if (a+b)&1 != ga {
				continue
			}
			px, py := 4*a+2*al+1, 4*b+2*be+1
			du, dv := u-float64(px), v-float64(py)
			if d := du*du + dv*dv; d < d2 {
				d2, x, y = d, px, py
			}
		}
	}
	return x, y, d2
}

// placeOf returns the rank and the place of the point (x, y) of subset
// w, which is nearest to (u, v); outside the grid, those of the listed
// tile nearest to (u, v).
func (g *TrellisGrid) placeOf(w int, u, v float64, x, y int) (int, uint32) {
	mask := 1<<g.fine - 1
	half := 0
	if g.fine != 0 {
		half = 1 << (g.fine - 1)
	}
	lx, ly, px, py := x, y, 0, 0
	if g.fine != 0 {
		su, sv := squareOf(w, x, y)
		tu, tv := (su+half)>>g.fine, (sv+half)>>g.fine
		px, py = (su+half)&mask, (sv+half)&mask
		lx, ly = pointOf(w, tu, tv)
	}
	a, b := (lx-1)/2+g.half, (ly-1)/2+g.half
	if a >= 0 && b >= 0 && a < 2*g.half && b < 2*g.half {
		if r := g.rank[a*2*g.half+b]; r >= 0 {
			return r, uint32(px<<g.fine | py)
		}
	}
	// outside: the listed tile with its middle nearest
	best, at := trellisFar, 0
	for i, p := range g.points[w] {
		mx, my := middle(w, g.fine, int(p.x), int(p.y))
		du, dv := u-float64(mx)/2, v-float64(my)/2
		if d := du*du + dv*dv; d < best {
			best, at = d, i
		}
	}
	if g.fine == 0 {
		return at, 0
	}
	// the place in that tile nearest to the point
	p := g.points[w][at]
	tu, tv := squareOf(w, int(p.x), int(p.y))
	su, sv := squareOf(w, x, y)
	px = min(max(su+half-tu<<g.fine, 0), mask)
	py = min(max(sv+half-tv<<g.fine, 0), mask)
	return at, uint32(px<<g.fine | py)
}

// Decode writes the bits of a block of symbols symbols heard (at unit
// power) to w: the Viterbi decoder of the code, then the nearest point
// of each subset that it gives.
func (g *TrellisGrid) Decode(heard []complex128, symbols int, w *BitWriter) {
	frames := symbols / TrellisFrame
	n := frames * TrellisFrame
	// the way into each state at each symbol: the state before and the
	// two bits read
	from := make([]byte, n*trellisStates)
	read := make([]byte, n*trellisStates)
	var m, next [trellisStates]float64
	for i := range m {
		m[i] = trellisFar
	}
	m[0] = 0
	for t := range n {
		u, v := real(heard[t])/g.scale, imag(heard[t])/g.scale
		var bm [8]float64
		for s := range 8 {
			_, _, bm[s] = g.nearest(s, u, v)
		}
		for i := range next {
			next[i] = trellisFar
		}
		for s := range trellisStates {
			if m[s] >= trellisFar/10 {
				continue
			}
			for r := range byte(4) {
				added, to := TrellisStep(byte(s), r)
				if c := m[s] + bm[added|r<<1]; c < next[to] {
					next[to] = c
					k := t*trellisStates + int(to)
					from[k], read[k] = byte(s), r
				}
			}
		}
		m = next
	}
	// back from state 0, where the block ends
	reads, subsets := make([]byte, n), make([]byte, n)
	s := byte(0)
	if m[0] >= trellisFar/10 {
		for i := range m {
			if m[i] < m[s] {
				s = byte(i)
			}
		}
	}
	for t := n - 1; t >= 0; t-- {
		k := t*trellisStates + int(s)
		reads[t] = read[k]
		s = from[k]
		subsets[t] = s&1 | read[k]<<1
	}
	mask := uint32(1)<<g.innerBits - 1
	for f := range frames {
		var rings, ranks [TrellisFrame]int
		var places [TrellisFrame]uint32
		for i := range TrellisFrame {
			at := f*TrellisFrame + i
			sub := int(subsets[at])
			u, v := real(heard[at])/g.scale, imag(heard[at])/g.scale
			x, y, _ := g.nearest(sub, u, v)
			ranks[i], places[i] = g.placeOf(sub, u, v, x, y)
			rings[i] = min(ranks[i]>>g.innerBits, g.rings-1)
		}
		w.Put(uint32(g.NumberOf(rings)), g.shellBits)
		for i := range TrellisFrame {
			if at := f*TrellisFrame + i; at+TrellisTail < n {
				w.Put(uint32(reads[at]), 2)
			}
			w.Put(uint32(ranks[i])&mask, g.innerBits)
			w.Put(places[i], 2*g.fine)
		}
	}
}

// put appends one symbol: the code reads read, the rest of its bits
// come from r.
func (g *TrellisGrid) put(out []complex128, r *BitReader, state *byte, read byte, ring int) []complex128 {
	var added byte
	added, *state = TrellisStep(*state, read)
	inner := int(r.Take(g.innerBits))
	place := r.Take(2 * g.fine)
	return append(out, g.Point(int(added|read<<1), ring<<g.innerBits|inner, place))
}

// Encode returns the symbols of a block of symbols symbols from the bits
// of r.
func (g *TrellisGrid) Encode(r *BitReader, symbols int) []complex128 {
	out := make([]complex128, 0, symbols)
	var state byte
	frames := symbols / TrellisFrame
	for f := range frames {
		rings := g.RingsFor(uint64(r.Take(g.shellBits)))
		for i := range TrellisFrame {
			at := f*TrellisFrame + i
			if at+TrellisTail >= frames*TrellisFrame {
				// the way home: the code reads what brings it to
				// state 0
				way := g.home[state]
				for k := range TrellisTail {
					out = g.put(out, r, &state, way[k], rings[i+k])
				}
				break
			}
			out = g.put(out, r, &state, byte(r.Take(2)), rings[i])
		}
	}
	return out
}
