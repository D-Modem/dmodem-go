// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"sort"
)

// The low-density parity-check code of V.ARC/QAM on a wide line, and its
// grid of cells (11.10), as varc_ldpc.cpp.

// The plan of the code.
const (
	LDPCSide       = 248                                 // the side of each square of the check matrix
	LDPCRows       = 5                                   // its rows of squares
	LDPCColumns    = 32                                  // its columns of squares
	LDPCLength     = LDPCColumns * LDPCSide              // the bits of a codeword
	LDPCData       = (LDPCColumns - LDPCRows) * LDPCSide // the data bits of a codeword
	ldpcFirstCheck = LDPCColumns - LDPCRows              // the first column of checks
	ldpcTurns      = 40                                  // the turns a reading is given
	ldpcScale      = 0.8                                 // what the least of the others is multiplied by (min-sum)
)

// The plan of the grid of cells.
const (
	CellsFrame   = ShellFrame                                // the symbols of a frame of the shell mapper
	CellsBlock   = LDPCLength / 4                            // the symbols of a block (one codeword at four bits a symbol)
	CellsFrames  = CellsBlock / CellsFrame                   // the frames of a block
	CellsCoded   = LDPCData / CellsFrames                    // the code's data bits of a frame
	CellsListed  = 80                                        // the most free bits a frame of a listed grid
	cellsQuarter = 2 * CellsFrame                            // the bits that a frame gains each time a cell becomes 4
	CellsLeast   = CellsCoded + 9                            // the fewest data bits a frame
	CellsMost    = CellsCoded + CellsListed + 6*cellsQuarter // the most data bits a frame
)

// LDPCSquare is one square of the check matrix: in its row of squares,
// the column of squares and the turn of the identity.
type LDPCSquare struct{ Column, Turn uint8 }

// ldpcMatrix is the check matrix of 11.10: for each row of squares, the
// column and the turn of each square.
var ldpcMatrix = [LDPCRows][]LDPCSquare{
	{{0, 226}, {2, 34}, {3, 125}, {5, 200}, {6, 11}, {9, 208}, {10, 226}, {12, 237}, {13, 151}, {15, 177},
		{16, 118}, {19, 154}, {20, 58}, {22, 55}, {23, 124}, {25, 114}, {26, 30}, {27, 1}, {28, 0}},
	{{0, 201}, {1, 168}, {3, 172}, {4, 143}, {6, 149}, {8, 221}, {10, 140}, {11, 245}, {13, 208}, {14, 98},
		{16, 61}, {18, 183}, {20, 49}, {21, 114}, {23, 114}, {24, 169}, {26, 239}, {28, 0}, {29, 0}},
	{{0, 92}, {1, 97}, {2, 241}, {7, 186}, {8, 240}, {9, 226}, {10, 14}, {11, 26}, {12, 149}, {17, 219},
		{18, 131}, {19, 195}, {20, 35}, {21, 126}, {22, 81}, {27, 0}, {29, 0}, {30, 0}},
	{{3, 13}, {4, 9}, {5, 201}, {7, 221}, {8, 9}, {9, 154}, {13, 69}, {14, 200}, {15, 73}, {17, 213},
		{18, 121}, {19, 9}, {23, 6}, {24, 139}, {25, 188}, {30, 0}, {31, 0}},
	{{1, 105}, {2, 245}, {4, 112}, {5, 0}, {6, 210}, {7, 179}, {11, 4}, {12, 201}, {14, 194}, {15, 124},
		{16, 183}, {17, 62}, {21, 170}, {22, 218}, {24, 245}, {25, 67}, {26, 189}, {27, 1}, {31, 0}},
}

// The kind (0 to 3) along an axis of two bits (the first bit as bit 1),
// and the two bits of a kind: neighbours differ in one bit.
var (
	cellKind  = [4]int{0, 1, 3, 2}
	cellLabel = [4]int{0, 1, 3, 2}
)

// LDPCRow returns the squares of row r (0 to LDPCRows-1) of the check
// matrix.
func LDPCRow(r int) []LDPCSquare { return ldpcMatrix[r] }

// bit returns the bit of the square of row z of its row of squares.
func (sq LDPCSquare) bit(z int) int {
	return int(sq.Column)*LDPCSide + (z+int(sq.Turn))%LDPCSide
}

// LDPCEncode returns the codeword of data (LDPCData bits, one a value):
// the data, then the check bits.
func LDPCEncode(data []byte) []byte {
	// what the data's columns add up to in each row of squares
	var sum [LDPCRows][LDPCSide]byte
	for r := range LDPCRows {
		for _, sq := range ldpcMatrix[r] {
			if sq.Column < ldpcFirstCheck {
				for z := range LDPCSide {
					sum[r][z] ^= data[sq.bit(z)] & 1
				}
			}
		}
	}
	word := make([]byte, LDPCData, LDPCLength)
	for i := range word {
		word[i] = data[i] & 1
	}
	// the first check column: the sum of all the rows (its squares in
	// rows 0 and 4 cancel, and its square in row 2 is left)
	var lead [LDPCSide]byte
	for z := range LDPCSide {
		for r := range LDPCRows {
			lead[z] ^= sum[r][z]
		}
	}
	word = append(word, lead[:]...)
	// then down the staircase: column 28 meets row 0, 29 row 1, 30 row
	// 2 and 31 row 3 (and row 4 holds by itself)
	var last [LDPCSide]byte
	for z := range LDPCSide {
		last[z] = sum[0][z] ^ lead[(z+1)%LDPCSide]
	}
	word = append(word, last[:]...)
	for r := 1; r < LDPCRows-1; r++ {
		for z := range LDPCSide {
			last[z] ^= sum[r][z]
			if r == LDPCRows/2 {
				last[z] ^= lead[z]
			}
		}
		word = append(word, last[:]...)
	}
	return word
}

// LDPCHolds tells that word (LDPCLength bits) meets every check.
func LDPCHolds(word []byte) bool {
	for r := range LDPCRows {
		for z := range LDPCSide {
			var s byte
			for _, sq := range ldpcMatrix[r] {
				s ^= word[sq.bit(z)] & 1
			}
			if s != 0 {
				return false
			}
		}
	}
	return true
}

// LDPCDecode returns the codeword nearest to sure (LDPCLength values:
// how sure the receiver is of each bit, positive for a 0), and true if
// it meets every check: layered min-sum, where each check of a row in
// turn tells each of its bits the least sure of the others.
func LDPCDecode(sure []float32) ([]byte, bool) {
	total := append([]float32(nil), sure...)
	var told [LDPCRows][]float32
	for r := range LDPCRows {
		told[r] = make([]float32, len(ldpcMatrix[r])*LDPCSide)
	}
	var q [LDPCColumns]float32
	word := make([]byte, LDPCLength)
	for range ldpcTurns {
		for r := range LDPCRows {
			row := ldpcMatrix[r]
			width := len(row)
			for z := range LDPCSide {
				t := told[r][z*width : (z+1)*width]
				least, next := float32(math.MaxFloat32), float32(math.MaxFloat32)
				where, odd := 0, false
				for e, sq := range row {
					q[e] = total[sq.bit(z)] - t[e]
					m := q[e]
					if m < 0 {
						m = -m
					}
					if m < least {
						next, least, where = least, m, e
					} else if m < next {
						next = m
					}
					odd = odd != (q[e] < 0)
				}
				for e, sq := range row {
					m := least
					if e == where {
						m = next
					}
					m *= ldpcScale
					if odd != (q[e] < 0) {
						m = -m
					}
					t[e] = m
					total[sq.bit(z)] = q[e] + m
				}
			}
		}
		for i := range word {
			word[i] = 0
			if total[i] < 0 {
				word[i] = 1
			}
		}
		if LDPCHolds(word) {
			return word, true
		}
	}
	return word, false
}

// axisSure sets out[0] and out[1] to how sure the receiver is of the two
// bits of an axis (the first as out[0]), positive for a 0.
//
//   - t: where the symbol fell, in steps between points.
//   - sharp: what a squared step is worth.
func axisSure(t, sharp float64, out []float32) {
	var off [4]float64
	for k := range 4 {
		// t - k to -2 ... 2 (mod 4)
		d := t - float64(k) + 2
		d -= 4 * math.Floor(d/4)
		d -= 2
		off[k] = d * d
	}
	for bit := 1; bit >= 0; bit-- {
		least := [2]float64{math.MaxFloat64, math.MaxFloat64}
		for k := range 4 {
			v := cellLabel[k] >> bit & 1
			least[v] = min(least[v], off[k])
		}
		out[1-bit] = float32(sharp * (least[1] - least[0]))
	}
}

// floorDiv returns a/d rounded down (d > 0).
func floorDiv(a, d int) int {
	if a >= 0 {
		return a / d
	}
	return -((-a + d - 1) / d)
}

// cell is a listed cell of the grid.
type cell struct{ a, b int16 }

// CellGrid is the grid of the code for one number of data bits a frame.
type CellGrid struct {
	shellMapper
	innerBits, shellBits, fine uint32
	cells                      []cell // the listed cells, innermost first
	rank                       []int  // of each cell of the square of 2 half a side, -1 if not listed
	half                       int
	scale                      float64
}

// NewCellGrid returns the grid of frameBits data bits a frame (limited
// to CellsLeast to CellsMost).
func NewCellGrid(frameBits int) *CellGrid {
	frameBits = min(max(frameBits, CellsLeast), CellsMost)
	g := &CellGrid{}
	free := uint32(frameBits - CellsCoded)
	// past a list, each cell becomes a tile of 4^fine cells
	if free > CellsListed {
		g.fine = (free - CellsListed + cellsQuarter - 1) / cellsQuarter
	}
	rest := free - g.fine*cellsQuarter
	if rest/CellsFrame > 3 {
		g.innerBits = rest/CellsFrame - 3
	}
	g.shellBits = rest - CellsFrame*g.innerBits
	g.shellMapper = newShellMapper(g.shellBits)
	each := g.rings << g.innerBits

	// the cells near the middle, by the distance of their middles
	g.half = (int(math.Ceil(math.Sqrt(float64(each)/math.Pi))) + 3) &^ 1
	for a := -g.half; a < g.half; a++ {
		for b := -g.half; b < g.half; b++ {
			g.cells = append(g.cells, cell{int16(a), int16(b)})
		}
	}
	dist := func(c cell) int {
		x, y := 8*int(c.a)+4, 8*int(c.b)+4
		return x*x + y*y
	}
	sort.Slice(g.cells, func(i, j int) bool {
		p, q := g.cells[i], g.cells[j]
		if dp, dq := dist(p), dist(q); dp != dq {
			return dp < dq
		}
		if p.a != q.a {
			return p.a < q.a
		}
		return p.b < q.b
	})
	g.cells = g.cells[:each]
	side := 2 * g.half
	g.rank = make([]int, side*side)
	for i := range g.rank {
		g.rank[i] = -1
	}
	for i, c := range g.cells {
		g.rank[(int(c.a)+g.half)*side+int(c.b)+g.half] = i
	}

	// a tile's points are the odd numbers across it each way: their
	// energy is that of its middle and their spread about it
	use := g.ringUse(g.shellBits)
	across := float64(uint32(4) << g.fine)
	spread := 2 * (across*across - 1) / 3
	grown := float64(uint32(1) << (2 * g.fine))
	power := 0.0
	for ring := range g.rings {
		energy := 0.0
		for i := ring << g.innerBits; i < (ring+1)<<g.innerBits; i++ {
			c := g.cells[i]
			x, y := float64(8*int(c.a)+4), float64(8*int(c.b)+4)
			energy += grown*(x*x+y*y) + spread
		}
		power += use[ring] * energy / float64(uint32(1)<<g.innerBits)
	}
	g.scale = 1 / math.Sqrt(power)
	return g
}

// CellsBlockBits returns the data bits of a block of frameBits bits a
// frame.
func CellsBlockBits(frameBits int) int { return CellsFrames * frameBits }

// ShellBits returns the bits that select the rings of a frame.
func (g *CellGrid) ShellBits() uint32 { return g.shellBits }

// Scale returns what a point of whole odd numbers is multiplied by for
// unit power.
func (g *CellGrid) Scale() float64 { return g.scale }

// Encode returns the CellsBlock symbols of a block from the bits of r:
// the code's data first, then frame by frame the cells.
func (g *CellGrid) Encode(r *BitReader) []complex128 {
	data := make([]byte, LDPCData)
	for i := range data {
		data[i] = byte(r.Take(1))
	}
	word := LDPCEncode(data)
	out := make([]complex128, 0, CellsBlock)
	places := 1<<g.fine - 1
	for f := range CellsFrames {
		rings := g.RingsFor(uint64(r.Take(g.shellBits)))
		for i := range CellsFrame {
			at := f*CellsFrame + i
			inner := int(r.Take(g.innerBits))
			place := int(r.Take(2 * g.fine))
			c := g.cells[rings[i]<<g.innerBits|inner]
			a := int(c.a)<<g.fine + (place>>g.fine)&places
			b := int(c.b)<<g.fine + place&places
			w := word[4*at:]
			ka, kb := cellKind[w[0]<<1|w[1]], cellKind[w[2]<<1|w[3]]
			out = append(out, complex(float64(8*a+2*ka+1)*g.scale, float64(8*b+2*kb+1)*g.scale))
		}
	}
	return out
}

// rankAt returns the rank of cell (a, b), -1 if it is not listed.
func (g *CellGrid) rankAt(a, b int) int {
	if a < -g.half || a >= g.half || b < -g.half || b >= g.half {
		return -1
	}
	return g.rank[(a+g.half)*2*g.half+b+g.half]
}

// Decode writes the bits of a block from its symbols heard (CellsBlock,
// at unit power, with noise of power noise) to w, and returns true if
// the codeword met every check.
func (g *CellGrid) Decode(heard []complex128, noise float64, w *BitWriter) bool {
	// a step between points is twice the scale
	sharp := 4 * g.scale * g.scale / max(noise, 1e-30)
	sure := make([]float32, LDPCLength)
	for i := range CellsBlock {
		z := heard[i]
		axisSure((real(z)/g.scale-1)/2, sharp, sure[4*i:])
		axisSure((imag(z)/g.scale-1)/2, sharp, sure[4*i+2:])
	}
	word, read := LDPCDecode(sure)
	for i := range LDPCData {
		w.Put(uint32(word[i]), 1)
	}
	mask := uint32(1)<<g.innerBits - 1
	places := 1<<g.fine - 1
	tile := 1 << g.fine
	grown := float64(tile)
	for f := range CellsFrames {
		var ranks, rings [CellsFrame]int
		var tiles [CellsFrame]uint32
		for i := range CellsFrame {
			at := f*CellsFrame + i
			wd := word[4*at:]
			ka, kb := cellKind[wd[0]<<1|wd[1]], cellKind[wd[2]<<1|wd[3]]
			u, v := real(heard[at])/g.scale, imag(heard[at])/g.scale
			// the nearest point of this kind, by its cell
			a := int(math.Round((u - float64(2*ka+1)) / 8))
			b := int(math.Round((v - float64(2*kb+1)) / 8))
			rank := g.rankAt(floorDiv(a, tile), floorDiv(b, tile))
			if rank < 0 {
				// outside: the nearest listed cell, and the nearest
				// place in its tile
				best := math.MaxFloat64
				for k, c := range g.cells {
					du := u - grown*float64(8*int(c.a)+4)
					dv := v - grown*float64(8*int(c.b)+4)
					if d := du*du + dv*dv; d < best {
						best, rank = d, k
					}
				}
				c := g.cells[rank]
				a = min(max(a, int(c.a)*tile), int(c.a)*tile+places)
				b = min(max(b, int(c.b)*tile), int(c.b)*tile+places)
			}
			ranks[i] = rank
			rings[i] = min(rank>>g.innerBits, g.rings-1)
			tiles[i] = uint32((a&places)<<g.fine | b&places)
		}
		w.Put(uint32(g.NumberOf(rings)), g.shellBits)
		for i := range CellsFrame {
			w.Put(uint32(ranks[i])&mask, g.innerBits)
			w.Put(tiles[i], 2*g.fine)
		}
	}
	return read
}
