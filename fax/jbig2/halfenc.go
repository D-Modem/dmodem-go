// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"math"
	"sort"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// The halftone coding of the encoder.

// Area is a rectangle of the page, in pels.
type Area struct {
	X, Y, W, H int
}

// halfArea is the halftone coding of an area: its grid of cells, the
// patterns and the gray level of each cell.
type halfArea struct {
	a        Area
	cell     int
	gw, gh   uint32
	pats     []*Bitmap
	gray     []uint32 // gw * gh, a row after another
	lossless bool
	sent     bool   // its pattern dictionary is sent
	segment  uint32 // the number of that segment
}

// halfMaxPats is the largest number of patterns for a lossless halftone
// area.
const halfMaxPats = 256

// bayer returns the position of pel (i, j) in the ordered dither of a
// cell: its value in a 16 by 16 Bayer matrix.
func bayer(i, j uint32) uint32 {
	v := uint32(0)
	for k := range uint32(4) {
		a, b := i>>k&1, j>>k&1
		v |= ((a^b)<<1 | a) << (2 * (3 - k))
	}
	return v
}

// halfBuild returns the halftone coding of area a of bm with cells of
// cell pels, or nil.
func halfBuild(bm *Bitmap, a Area, cell int) *halfArea {
	h := &halfArea{a: a, cell: cell, lossless: true}
	h.gw, h.gh = uint32((a.W+cell-1)/cell), uint32((a.H+cell-1)/cell)
	h.gray = make([]uint32, h.gw*h.gh)
	index := map[string]uint32{}
	var cells []*Bitmap
	var count []uint32
	for mg := range h.gh {
		for ng := range h.gw {
			c := NewBitmap(cell, cell, 0)
			if c == nil {
				return nil
			}
			x, y := a.X+int(ng)*cell, a.Y+int(mg)*cell
			n := uint32(0)
			// the pels of the cell that are in the area
			for j := 0; j < cell && y+j < a.Y+a.H; j++ {
				for i := 0; i < cell && x+i < a.X+a.W; i++ {
					c.Px[j*cell+i] = bm.At(x+i, y+j)
					n += uint32(c.Px[j*cell+i])
				}
			}
			count = append(count, n)
			key := symKey(c)
			id, ok := index[key]
			if !ok {
				id = uint32(len(cells))
				index[key] = id
				cells = append(cells, c)
			}
			h.gray[mg*h.gw+ng] = id
		}
	}
	if len(cells) <= halfMaxPats {
		// lossless: the different cells, by their black pels
		order, rank, black := make([]uint32, len(cells)), make([]uint32, len(cells)), make([]uint32, len(cells))
		for k, c := range cells {
			order[k] = uint32(k)
			for _, v := range c.Px {
				black[k] += uint32(v)
			}
		}
		sort.SliceStable(order, func(p, q int) bool { return black[order[p]] < black[order[q]] })
		for k, o := range order {
			rank[o] = uint32(k)
			h.pats = append(h.pats, cells[o])
		}
		for i, g := range h.gray {
			h.gray[i] = rank[g]
		}
		return h
	}
	// lossy: a gray level a cell (its black pels), and an ordered
	// dither pattern for each level
	pos := make([]uint32, cell*cell)
	for k := range pos {
		pos[k] = uint32(k)
	}
	c := uint32(cell)
	sort.SliceStable(pos, func(p, q int) bool {
		return bayer(pos[p]%c, pos[p]/c) < bayer(pos[q]%c, pos[q]/c)
	})
	h.lossless = false
	for g := 0; g <= len(pos); g++ {
		pt := NewBitmap(cell, cell, 0)
		for _, k := range pos[:g] {
			pt.Px[k] = 1
		}
		h.pats = append(h.pats, pt)
	}
	copy(h.gray, count)
	return h
}

// putPatterns returns the data part of the pattern dictionary segment
// (7.4.4) of h.
func putPatterns(h *halfArea, mmr bool) []byte {
	n := len(h.pats)
	all := NewBitmap(n*h.cell, h.cell, 0)
	for g, p := range h.pats {
		compose(all, p, g*h.cell, 0, opOr)
	}
	o := []byte{byte(b2u(mmr)), byte(h.cell), byte(h.cell)} // HDMMR, HDTEMPLATE 0
	o = put32(o, uint32(n-1))
	if mmr {
		return append(o, t4.MMREncode(pack(all), all.W, all.H, true)...)
	}
	gp := genParams{tmpl: 0}
	gp.atx[0], gp.aty[0] = int16(-h.cell), 0
	gp.atx[1], gp.aty[1] = -3, -1
	gp.atx[2], gp.aty[2] = 2, -2
	gp.atx[3], gp.aty[3] = -2, -2
	var e mqEnc
	var cx []mqCx
	e.init()
	genericEncode(&e, &cx, &gp, all)
	return e.flush(o, false)
}

// putHalftone returns the data part of a halftone region segment (7.4.5)
// for the rows top to top + rows - 1 of the area of h (the rows must be
// in the area).
func putHalftone(h *halfArea, top, rows int, mmr bool) []byte {
	bpp := int(log2up(uint64(len(h.pats))))
	c0 := uint32((top - h.a.Y) / h.cell)
	c1 := uint32((top + rows - 1 - h.a.Y) / h.cell)
	gh := c1 - c0 + 1
	o := putRegion(nil, h.a.W, rows, h.a.X, top, opOr)
	o = append(o, byte(b2u(mmr))) // HMMR, HTEMPLATE 0, no skip, OR
	o = put32(o, h.gw)
	o = put32(o, gh)
	o = put32(o, 0)                                      // HGX
	o = put32(o, uint32((h.a.Y+int(c0)*h.cell-top)*256)) // HGY
	o = put16(o, uint32(h.cell*256))                     // HRX
	o = put16(o, 0)                                      // HRY
	// the gray-scale image as Gray-coded bitplanes (C.5), the most
	// significant first
	planes := make([]*Bitmap, bpp)
	for j := range planes {
		planes[j] = NewBitmap(int(h.gw), int(gh), 0)
		for mg := range gh {
			for ng := range h.gw {
				g := h.gray[(c0+mg)*h.gw+ng]
				planes[j].Px[mg*h.gw+ng] = byte((g ^ g>>1) >> j & 1)
			}
		}
	}
	if mmr {
		for j := bpp - 1; j >= 0; j-- {
			o = append(o, t4.MMREncode(pack(planes[j]), planes[j].W, planes[j].H, true)...)
		}
		return o
	}
	gp := genParams{tmpl: 0}
	gp.atx[0], gp.aty[0] = 3, -1
	gp.atx[1], gp.aty[1] = -3, -1
	gp.atx[2], gp.aty[2] = 2, -2
	gp.atx[3], gp.aty[3] = -2, -2
	var e mqEnc
	var cx []mqCx
	e.init()
	for j := bpp - 1; j >= 0; j-- {
		genericEncode(&e, &cx, &gp, planes[j])
	}
	return e.flush(o, false)
}

// FindHalftone returns the halftone (dithered) areas of bm, on a grid of
// cell pels (2 to 16). Text and line art are not halftone.
func FindHalftone(bm *Bitmap, cell int) []Area {
	if cell < 2 || cell > 16 || bm.W < 1 || bm.H < 1 {
		return nil
	}
	t := cell * max(1, 32/cell) // a tile
	tw, th := (bm.W+t-1)/t, (bm.H+t-1)/t
	mark := make([]bool, tw*th)
	// A tile is halftone if it is not near white or black and has many
	// isolated pels and 2 by 2 checker patterns, which text does not
	// have.
	for ty := range th {
		for tx := range tw {
			var black, texture, n int64
			for y := ty * t; y < min(bm.H, (ty+1)*t); y++ {
				for x := tx * t; x < min(bm.W, (tx+1)*t); x++ {
					v := bm.At(x, y)
					black += int64(v)
					n++
					if bm.At(x-1, y) != v && bm.At(x+1, y) != v && bm.At(x, y-1) != v && bm.At(x, y+1) != v {
						texture++
					}
					if bm.At(x+1, y+1) == v && bm.At(x+1, y) != v && bm.At(x, y+1) != v {
						texture++
					}
				}
			}
			mark[ty*tw+tx] = n >= 64 && black*100 >= n*3 && black*100 <= n*97 && texture*100 >= n*4
		}
	}
	// the groups of 4 or more halftone tiles (4-connected), each as its
	// bounding rectangle
	var found []Area
	seen := make([]bool, len(mark))
	for i0 := range mark {
		if !mark[i0] || seen[i0] {
			continue
		}
		x0, y0, x1, y1, n := math.MaxInt32, math.MaxInt32, -1, -1, 0
		stack := []int{i0}
		seen[i0] = true
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := i%tw, i/tw
			n++
			x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
			for k := range 4 {
				nx, ny := x+[4]int{1, -1, 0, 0}[k], y+[4]int{0, 0, 1, -1}[k]
				if nx < 0 || ny < 0 || nx >= tw || ny >= th {
					continue
				}
				if j := ny*tw + nx; mark[j] && !seen[j] {
					seen[j] = true
					stack = append(stack, j)
				}
			}
		}
		if n < 4 {
			continue
		}
		a := Area{X: x0 * t, Y: y0 * t}
		a.W, a.H = min(bm.W, (x1+1)*t)-a.X, min(bm.H, (y1+1)*t)-a.Y
		found = append(found, a)
	}
	// join the rectangles that overlap
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(found) && !changed; i++ {
			for j := i + 1; j < len(found); j++ {
				a, b := found[i], found[j]
				if a.X >= b.X+b.W || b.X >= a.X+a.W || a.Y >= b.Y+b.H || b.Y >= a.Y+a.H {
					continue
				}
				x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
				found[i] = Area{x0, y0, max(a.X+a.W, b.X+b.W) - x0, max(a.Y+a.H, b.Y+b.H) - y0}
				found = append(found[:j], found[j+1:]...)
				changed = true
				break
			}
		}
	}
	return found
}

// mixedColours is the colour of a part that has pels of more than one
// colour.
const mixedColours = 0xfffffffe

// colourIDs returns the palette ID (GBCOLS, SBCOLS) of each pel of value
// 1 of bm, from its colour in cols (0 for the pels of value 0): the
// default colours (0 to 31), then the colours of extra (32 and up, in
// the order of the pels). It returns false if there are more than 224
// extra colours (an ID must fit in one octet of T.45 data).
func colourIDs(bm *Bitmap, cols []uint32) (ids []byte, extra []uint32, ok bool) {
	index := map[uint32]uint32{}
	for i := 31; i >= 0; i-- {
		index[defaultColours[i]] = uint32(i) // the first of two the same
	}
	ids = make([]byte, len(bm.Px))
	for i, v := range bm.Px {
		if v == 0 {
			continue
		}
		c := cols[i] & 0xffffff
		id, found := index[c]
		if !found {
			if len(extra) >= 224 {
				return nil, nil, false
			}
			id = 32 + uint32(len(extra))
			index[c] = id
			extra = append(extra, c)
		}
		ids[i] = byte(id)
	}
	return ids, extra, true
}
