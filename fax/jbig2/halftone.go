// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

// Pattern dictionaries (6.7) and halftone regions (6.6).

// patternDecode decodes a pattern dictionary: graymax + 1 patterns of pw
// by ph pels. It returns nil when the data is not valid.
func (d *dec) patternDecode(data []byte, mmr bool, tmpl, pw, ph int, graymax uint32) []*Bitmap {
	if pw <= 0 || ph <= 0 || graymax >= maxSymbols || int64(graymax+1)*int64(pw)*int64(ph) > MaxPels {
		return nil
	}
	w := int(graymax+1) * pw
	var bhdc *Bitmap
	if mmr {
		bhdc, _ = d.genericMMR(data, w, ph)
	} else {
		gp := genParams{tmpl: tmpl, w: w, h: ph}
		gp.atx[0], gp.aty[0] = int16(-pw), 0
		gp.atx[1], gp.aty[1] = -3, -1
		gp.atx[2], gp.aty[2] = 2, -2
		gp.atx[3], gp.aty[3] = -2, -2
		var m mqDec
		var cx []mqCx
		m.init(data)
		bhdc = d.genericDecode(&m, &cx, &gp)
	}
	if bhdc == nil {
		return nil
	}
	pats := make([]*Bitmap, graymax+1)
	for g := range pats {
		pats[g] = crop(bhdc, g*pw, 0, pw, ph)
	}
	return pats
}

// halfParams are the parameters of a halftone region (Table 20).
type halfParams struct {
	w, h           int
	mmr            bool
	tmpl           int
	skip           bool
	combop         int
	defpixel       byte
	gw, gh         uint32
	gx, gy, rx, ry int32
	pats           []*Bitmap
}

// gridPos returns the position of the pattern of grid cell (ng, mg)
// (6.6.5.1).
func gridPos(p *halfParams, mg, ng int64) (x, y int64) {
	return (int64(p.gx) + mg*int64(p.ry) + ng*int64(p.rx)) >> 8,
		(int64(p.gy) + mg*int64(p.rx) - ng*int64(p.ry)) >> 8
}

// halftoneDecode decodes a halftone region (6.6.5). It returns nil when
// the data is not valid.
func (d *dec) halftoneDecode(data []byte, p *halfParams, budget *int64) *Bitmap {
	npats := uint32(len(p.pats))
	bpp := int(log2up(uint64(npats)))
	out := NewBitmap(p.w, p.h, p.defpixel)
	if out == nil || npats == 0 || uint64(p.gw)*uint64(p.gh) > MaxPels {
		return nil
	}
	pw, ph := p.pats[0].W, p.pats[0].H
	if *budget -= int64(p.gw) * int64(p.gh) * int64(bpp+1); *budget < 0 {
		return nil
	}
	gp := genParams{mmr: p.mmr, tmpl: p.tmpl, w: int(p.gw), h: int(p.gh)}
	if p.skip {
		skip := NewBitmap(int(p.gw), int(p.gh), 0)
		if skip == nil {
			return nil
		}
		for mg := range int64(p.gh) {
			for ng := range int64(p.gw) {
				x, y := gridPos(p, mg, ng)
				if x+int64(pw) <= 0 || x >= int64(p.w) || y+int64(ph) <= 0 || y >= int64(p.h) {
					skip.Px[mg*int64(p.gw)+ng] = 1
				}
			}
		}
		gp.skip = skip
	}
	// the gray-scale image (C.5)
	gp.atx[0], gp.aty[0] = 2, -1
	if p.tmpl <= 1 {
		gp.atx[0] = 3
	}
	gp.atx[1], gp.aty[1] = -3, -1
	gp.atx[2], gp.aty[2] = 2, -2
	gp.atx[3], gp.aty[3] = -2, -2
	var m mqDec
	var cx []mqCx
	if !p.mmr {
		m.init(data)
	}
	planes := make([]*Bitmap, bpp)
	at := 0
	for j := bpp - 1; j >= 0; j-- {
		if p.mmr {
			if at > len(data) {
				return nil
			}
			var used int
			planes[j], used = d.genericMMR(data[at:], gp.w, gp.h)
			at += used
		} else {
			planes[j] = d.genericDecode(&m, &cx, &gp)
		}
		if planes[j] == nil {
			return nil
		}
		if j+1 < bpp {
			for i := range planes[j].Px {
				planes[j].Px[i] ^= planes[j+1].Px[i]
			}
		}
	}
	// the patterns (6.6.5.2)
	for mg := range int64(p.gh) {
		for ng := range int64(p.gw) {
			i := mg*int64(p.gw) + ng
			g := uint32(0)
			for j := range bpp {
				g |= uint32(planes[j].Px[i]) << j
			}
			g = min(g, npats-1)
			x, y := gridPos(p, mg, ng)
			if x <= -int64(pw) || y <= -int64(ph) || x >= int64(p.w) || y >= int64(p.h) {
				continue
			}
			if *budget -= compose(out, p.pats[g], int(x), int(y), p.combop) + 1; *budget < 0 {
				return nil
			}
		}
	}
	return out
}
