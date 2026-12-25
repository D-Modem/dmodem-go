// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import "sort"

// The encoder.

// Dict is a symbol dictionary that pages share (T.44 SDMc): its symbols
// in dictionary order (by height, then by width), and its segment
// number.
type Dict struct {
	Syms    []*Bitmap
	Segment uint32
}

// EncOptions are the options of the encoder.
type EncOptions struct {
	// Huffman is Huffman coding and MMR (T.89 profiles 1 and 2); else
	// arithmetic coding (T.89 profile 3).
	Huffman bool
	// Text is symbol coding (a symbol dictionary and text regions);
	// else one generic region a stripe.
	Text bool
	// File writes the file header of D.4 (sequential organisation)
	// before the segments, and an end of file segment after them; else
	// the segments only (D.3, embedded).
	File       bool
	XRes, YRes uint32 // pels a metre, 0 if not known
	// Stripe is the rows of a stripe (T.89 requires 2 or more stripes
	// a page); 0: half of the page height.
	Stripe int
	// Dict, if not nil, is a dictionary that the decoder has (from
	// EncodeDict). The text regions use its symbols, the page's own
	// dictionary has the others, and the segment numbers start after
	// its segment.
	Dict *Dict
	// Lossy is lossy symbol coding (pattern matching and
	// substitution): symbols that are almost the same (refer to Match)
	// are one dictionary symbol. Only with Text.
	Lossy bool
	// Match is the largest difference between two symbols that match,
	// in pels a 1000 pels of the symbol. Each pel that is different
	// counts 1, and 1 more for each of its 8 neighbours that is
	// different too. 0: the default (60).
	Match int
	// Refine is refinement (T.89 profiles 4 and 5), with symbol
	// matching as for Lossy. The page is then lossless.
	//   - 0: no refinement.
	//   - 1: the text regions refine each symbol instance that is not
	//     the same as its dictionary symbol.
	//   - 2: each stripe is an intermediate text region (lossy), then a
	//     generic refinement region changes it to the exact stripe.
	//     The instances of these intermediate regions are not given.
	Refine int
	// Halftone finds the halftone (dithered) areas of the page and codes
	// each one as a halftone region; else only HalftoneAreas.
	Halftone bool
	// HalftoneAreas are the halftone areas to use. If not empty, the
	// encoder does not find areas. Each area is coded with cells of Cell
	// by Cell pels from its top left pel. The area is lossless if it has
	// 256 different cells or fewer. If not, each cell becomes a gray
	// level (its count of black pels) and an ordered dither pattern of
	// that level.
	HalftoneAreas []Area
	// Cell is the halftone cell size in pels, 2 to 16; 0: 4.
	Cell int
	// ExtTemplate: the generic regions that have arithmetic coding use
	// the extended template (GBTEMPLATE 0, EXTTEMPLATE 1, T.88
	// Amendment 2) with the nominal AT pels of Table 5; else GBTEMPLATE
	// 2.
	ExtTemplate bool
	// Colour, if not nil, is the colour (0xRRGGBB) of each pel of the
	// page, a row after another (only the colour of the pels of value 1
	// has an effect). The page is then coloured (T.88 Amendment 3): each
	// text region and each generic region has COLEXTFLAG 1. A part of
	// one colour is a symbol instance of that colour. The pels of parts
	// of more than one colour go in generic regions, one for each colour
	// in each stripe. Colours that are not in the default colour set go
	// in a colour palette segment. At most 224 such colours, Refine 0 or
	// 1, and no halftone regions.
	Colour []uint32
}

// DefaultEncOptions returns the default options: arithmetic symbol
// coding in a file.
func DefaultEncOptions() EncOptions { return EncOptions{Text: true, File: true} }

// Encode encodes bm as one page. It returns the data and the symbol
// instances that the text regions draw, in the order that a decoder
// finds them, or false when bm cannot be encoded.
func Encode(bm *Bitmap, opt *EncOptions) ([]byte, []Instance, bool) {
	var out, d []byte
	var instances []Instance
	shared := opt.Text && opt.Dict != nil && len(opt.Dict.Syms) > 0
	refine := 0
	if opt.Text {
		refine = opt.Refine
	}
	lossy := opt.Text && (opt.Lossy || refine != 0)
	cell := opt.Cell
	if cell == 0 {
		cell = 4
	}
	number, nshared := uint32(0), 0
	if shared {
		number = opt.Dict.Segment + 1
	}
	lossless := !lossy || refine != 0
	if bm.W < 1 || bm.H < 1 || len(bm.Px) != bm.W*bm.H {
		return nil, nil, false
	}
	if refine < 0 || refine > 2 || cell < 2 || cell > 16 || opt.Match < 0 {
		return nil, nil, false
	}
	stripe := opt.Stripe
	if stripe <= 0 {
		stripe = (bm.H + 1) / 2
	}
	stripe = max(1, min(stripe, 0x7fff))
	var pelCol []byte
	var extra []uint32
	if opt.Colour != nil {
		if len(opt.Colour) != len(bm.Px) || refine == 2 || opt.Halftone || len(opt.HalftoneAreas) > 0 {
			return nil, nil, false
		}
		var ok bool
		if pelCol, extra, ok = colourIDs(bm, opt.Colour); !ok {
			return nil, nil, false
		}
	}

	// the halftone areas: coded as halftone regions, and not as symbols
	// or generic regions
	var areas []Area
	for _, a := range opt.HalftoneAreas {
		c := Area{X: max(0, a.X), Y: max(0, a.Y)}
		c.W, c.H = min(bm.W, a.X+a.W)-c.X, min(bm.H, a.Y+a.H)-c.Y
		if c.W > 0 && c.H > 0 {
			areas = append(areas, c)
		}
	}
	if len(opt.HalftoneAreas) == 0 && opt.Halftone {
		areas = FindHalftone(bm, cell)
	}
	src := bm
	var half []*halfArea
	if len(areas) > 0 {
		src = cloneBitmap(bm)
		for _, a := range areas {
			h := halfBuild(bm, a, cell)
			if h == nil || (opt.Huffman && h.gw > 32000) {
				return nil, nil, false
			}
			half = append(half, h)
			lossless = lossless && h.lossless
			for y := a.Y; y < a.Y+a.H; y++ {
				clear(src.Px[y*bm.W+a.X : y*bm.W+a.X+a.W])
			}
		}
	}

	if opt.File {
		out = append(out, fileID...)
		// sequential, the pages known; coloured regions (D.4.2)
		flags := byte(0x01)
		if opt.Colour != nil {
			flags = 0x09
		}
		out = put32(append(out, flags), 1)
	}
	// the page information segment (7.4.8): eventually lossless,
	// refinement regions and auxiliary buffers, default pel 0, OR
	d = put32(d, uint32(bm.W))
	d = put32(d, uint32(bm.H))
	d = put32(d, opt.XRes)
	d = put32(d, opt.YRes)
	pf := byte(b2u(lossless))
	if refine == 2 {
		pf |= 0x22
	}
	if opt.Colour != nil {
		pf |= 0x80
	}
	d = put16(append(d, pf), uint32(0x8000|stripe))
	out = putSegment(out, &number, segPageInfo, 1, nil, d)
	var palRefs []uint32
	if len(extra) > 0 {
		// the colour palette segment (7.4.16): RGB, 3 components of 1
		// octet
		d = put32([]byte{0, 3, 1}, uint32(len(extra)))
		for _, c := range extra {
			d = append(d, byte(c>>16), byte(c>>8), byte(c))
		}
		palRefs = append(palRefs, number)
		out = putSegment(out, &number, segColourPalette, 1, nil, d)
	}

	var parts []part
	var found, reps, syms []*Bitmap
	var cls, rank, refs, partCol []uint32
	var residue *Bitmap
	if opt.Text {
		var ok bool
		if parts, found, ok = findParts(src); !ok {
			return nil, nil, false
		}
		if shared {
			reps = append(reps, opt.Dict.Syms...)
			nshared = len(reps)
			refs = append(refs, opt.Dict.Segment)
		}
		permille := 0
		if lossy {
			permille = opt.Match
			if permille == 0 {
				permille = 60
			}
		}
		cls = matchSyms(found, permille, &reps)
		if opt.Colour != nil {
			// the colour of each part; the parts of more than one
			// colour go to the generic regions
			residue = NewBitmap(bm.W, bm.H, 0)
			for _, p := range parts {
				f := found[p.sym]
				c := uint32(NoColour)
				for y := range f.H {
					for x := range f.W {
						if f.Px[y*f.W+x] == 0 {
							continue
						}
						pc := uint32(pelCol[(p.y+y)*bm.W+p.x+x])
						if c == NoColour {
							c = pc
						} else if c != pc {
							c = mixedColours
						}
					}
				}
				if c == mixedColours {
					for y := range f.H {
						for x := range f.W {
							if f.Px[y*f.W+x] != 0 {
								residue.Px[(p.y+y)*bm.W+p.x+x] = 1
							}
						}
					}
				}
				partCol = append(partCol, c)
			}
		}
		if len(reps) > maxSymbols {
			return nil, nil, false
		}
		// the page's own symbols in dictionary order: by height, then
		// by width
		syms = append(syms, reps[:nshared]...)
		rank = make([]uint32, len(reps))
		for i := range nshared {
			rank[i] = uint32(i)
		}
		var order []uint32
		for i := nshared; i < len(reps); i++ {
			order = append(order, uint32(i))
		}
		sort.SliceStable(order, func(i, j int) bool {
			a, b := reps[order[i]], reps[order[j]]
			if a.H != b.H {
				return a.H < b.H
			}
			return a.W < b.W
		})
		var local []*Bitmap
		for i, o := range order {
			rank[o] = uint32(nshared + i)
			local = append(local, reps[o])
			syms = append(syms, reps[o])
		}
		if len(local) > 0 {
			refs = append(refs, number)
			out = putSegment(out, &number, segSymbolDict, 1, nil, putDict(local, opt.Huffman))
		}
		refs = append(refs, palRefs...)
	} else if opt.Colour != nil {
		residue = bm
	}
	var one *Bitmap
	for top := 0; top < bm.H; top += stripe {
		rows := min(stripe, bm.H-top)
		for _, h := range half {
			y0, y1 := max(top, h.a.Y), min(top+rows, h.a.Y+h.a.H)
			if y0 >= y1 {
				continue
			}
			if !h.sent {
				h.segment, h.sent = number, true
				out = putSegment(out, &number, segPatternDict, 1, nil, putPatterns(h, opt.Huffman))
			}
			out = putSegment(out, &number, segHalftone, 1, []uint32{h.segment}, putHalftone(h, y0, y1-y0, opt.Huffman))
		}
		switch {
		case opt.Text:
			var ins []textInst
			for i, p := range parts {
				f := found[p.sym]
				sym := rank[cls[p.sym]]
				r := syms[sym]
				if opt.Colour != nil && partCol[i] == mixedColours {
					continue // in the generic regions
				}
				ti := textInst{bm: r}
				if opt.Colour != nil {
					ti.col = partCol[i]
				}
				x, y := p.x, p.y
				if r != f {
					if refine == 1 {
						ti.ri, ti.bm = true, f
					} else {
						// the symbol on the centre of the part
						// that it replaces
						x += int(halfDown(int32(f.W - r.W)))
						y += int(halfDown(int32(f.H - r.H)))
					}
				}
				if y >= top+rows || y+ti.bm.H <= top {
					continue
				}
				ti.s, ti.t = x, y+ti.bm.H-1-top
				if ti.t >= 0 {
					ti.strip = ti.t / 4
				} else {
					ti.strip = -((-ti.t + 3) / 4)
				}
				ti.sym, ti.order = sym, i
				ins = append(ins, ti)
			}
			switch {
			case len(ins) == 0:
				// nothing to draw
			case refine == 2:
				// an intermediate text region, and a generic
				// refinement region of it (7.4.7)
				tseg := number
				out = putSegment(out, &number, segTextIntermediate, 1, refs,
					putText(ins, bm.W, rows, top, syms, opt.Huffman, false, false))
				lossyBm := NewBitmap(bm.W, rows, 0)
				for _, t := range ins {
					compose(lossyBm, t.bm, t.s, t.t-t.bm.H+1, opOr)
				}
				exact := crop(src, 0, top, bm.W, rows)
				rp := refParams{tpgr: true, w: bm.W, h: rows, ref: lossyBm,
					atx: [2]int16{-1, -1}, aty: [2]int16{-1, -1}}
				d = putRegion(nil, bm.W, rows, 0, top, opOr)
				d = append(d, 0x02, 0xff, 0xff, 0xff, 0xff) // GRTEMPLATE 0, TPGRON
				var e mqEnc
				var cx []mqCx
				e.init()
				refineEncode(&e, &cx, &rp, exact)
				out = putSegment(out, &number, segRefine, 1, []uint32{tseg}, e.flush(d, false))
			default:
				out = putSegment(out, &number, segText, 1, refs,
					putText(ins, bm.W, rows, top, syms, opt.Huffman, refine == 1, opt.Colour != nil))
				for _, t := range ins {
					j := Instance{X: t.s, Y: top + t.t - t.bm.H + 1, Bm: syms[t.sym], Colour: NoColour}
					if opt.Colour != nil {
						if t.col < 32 {
							j.Colour = defaultColours[t.col]
						} else {
							j.Colour = extra[t.col-32]
						}
					}
					if t.ri {
						j.Bm = found[parts[t.order].sym]
					}
					instances = append(instances, j)
				}
			}
		case opt.Colour == nil:
			g := putGeneric(src, top, rows, opt.Huffman, opt.ExtTemplate, NoColour)
			if g == nil {
				return nil, nil, false
			}
			out = putSegment(out, &number, segGeneric, 1, nil, g)
		}
		if opt.Colour != nil {
			// the pels of residue in this stripe: a coloured generic
			// region for each colour
			var used [256]bool
			for i := top * bm.W; i < (top+rows)*bm.W; i++ {
				if residue.Px[i] != 0 {
					used[pelCol[i]] = true
				}
			}
			for c := range 256 {
				if !used[c] {
					continue
				}
				if one == nil {
					one = NewBitmap(bm.W, bm.H, 0)
				}
				// (each colour sets all the pels of the stripe)
				for i := top * bm.W; i < (top+rows)*bm.W; i++ {
					one.Px[i] = byte(b2u(residue.Px[i] != 0 && int(pelCol[i]) == c))
				}
				g := putGeneric(one, top, rows, opt.Huffman, opt.ExtTemplate, uint32(c))
				if g == nil {
					return nil, nil, false
				}
				out = putSegment(out, &number, segGeneric, 1, palRefs, g)
			}
		}
		out = putSegment(out, &number, segEndOfStripe, 1, nil, put32(nil, uint32(top+rows-1)))
	}
	out = putSegment(out, &number, segEndOfPage, 1, nil, nil)
	if opt.File {
		out = putSegment(out, &number, segEndOfFile, 0, nil, nil)
	}
	return out, instances, true
}

// EncodeDict makes a dictionary of the symbols (connected parts, as
// Encode finds them) that are in two or more of pages. It returns the
// dictionary and its symbol dictionary segment (number 0, of no page;
// empty if there are no such symbols), or false.
func EncodeDict(pages []*Bitmap, huffman bool) (*Dict, []byte, bool) {
	pagesOf := map[string]int{}
	dict := &Dict{}
	for _, pg := range pages {
		_, found, ok := findParts(pg)
		if !ok {
			return nil, nil, false
		}
		for _, f := range found {
			k := symKey(f)
			if pagesOf[k]++; pagesOf[k] == 2 {
				dict.Syms = append(dict.Syms, f)
			}
		}
	}
	if len(dict.Syms) > maxSymbols {
		return nil, nil, false
	}
	sort.SliceStable(dict.Syms, func(i, j int) bool {
		a, b := dict.Syms[i], dict.Syms[j]
		if a.H != b.H {
			return a.H < b.H
		}
		return a.W < b.W
	})
	if len(dict.Syms) == 0 {
		return dict, nil, true
	}
	number := uint32(0)
	return dict, putSegment(nil, &number, segSymbolDict, 0, nil, putDict(dict.Syms, huffman)), true
}
