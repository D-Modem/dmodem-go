// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t44"
)

// Pages in T.44 (mixed raster content) with ECM: the text of a colour or
// grey page sharp in a mask, the rest in JPEG; and black and white pages
// as the mask alone (MRCbw, T.4 H.5.5).

// mrcModeMax is the highest T.44 mode that the coders have.
const mrcModeMax = 4

// worthCache keeps the last answer of t44.Worth, by the page samples
// that it looked at: postCommand and pageSettings ask about each page
// more than one time, and the look costs as much as a coding.
type worthCache struct {
	pix   *byte  // the first sample of the page
	n     int    // the count of samples
	sum   uint32 // a hash of some of the samples (another page in the same memory)
	mode  int
	worth bool
}

// mrcMax returns the highest T.44 mode that the machine offers and sends
// in: Config.MRCMax, 1 to mrcModeMax (0, or more: mrcModeMax).
func (m *Machine) mrcMax() int {
	if m.cfg.MRCMax >= 1 && m.cfg.MRCMax < mrcModeMax {
		return m.cfg.MRCMax
	}
	return mrcModeMax
}

// disMRCMode returns the T.44 mode to send in, from the mode of the
// remote's DIS (bits 92 to 94, bit 92 the LSB) and mrcMax: 0 none, 1 or
// 2 (as offered), 3 (it offers mode 3 or more, but not what our mode 4
// uses), or 4 (it also offers a SharedDataMemory level, bits 117 and
// 118, T.89 profile 2, bits 124 to 126, and T.45, bit 116).
//
//   - bw: for black and white pages (MRCbw): 0 when the remote has no
//     DIS bit 115. Mode 4 does not need T.45 (there are no image
//     layers).
func (m *Machine) disMRCMode(bw bool) int {
	if bw && getBit(m.dis, 115) == 0 {
		return 0
	}
	mode := min(getBit(m.dis, 92)|getBit(m.dis, 93)<<1|getBit(m.dis, 94)<<2, m.mrcMax())
	if mode <= 1 {
		return mode
	}
	// bits 124 to 126 (bit 126 the LSB): 2 profile 2, 4 profiles 2
	// and 3
	prof := getBit(m.dis, 124)<<2 | getBit(m.dis, 125)<<1 | getBit(m.dis, 126)
	if mode >= 4 && (bw || getBit(m.dis, 116) != 0) && getBit(m.dis, 117)|getBit(m.dis, 118) != 0 &&
		(prof == 2 || prof == 4) {
		return 4
	}
	return min(mode, 3)
}

// pageMRC returns how a page goes in T.44: 3 a black and white page in
// MRCbw (Config.MRCBW), 2 in colour, 1 in grey (a grey page, or the
// remote without colour), 0 not (the remote has no T.44, the page has
// few colours for T.43, or too little text for T.44).
//
//   - p: the page.
func (m *Machine) pageMRC(p *t4.Page) int {
	if p.Comps == 0 {
		if m.ecmOn && m.cfg.MRCBW && !m.cfg.NoMRC && !m.cfg.Host && p.File == nil &&
			p.Rows > 0 && getBit(m.dis, 15) != 0 && m.disMRCMode(true) != 0 {
			return 3
		}
		return 0
	}
	if !m.colourOK(p) || m.cfg.NoMRC || m.disMRCMode(false) == 0 || len(p.Pix) == 0 ||
		m.pageT43(p) != 0 {
		return 0
	}
	mode := 1
	if p.Comps == 3 && getBit(m.dis, 69) != 0 {
		mode = 2
	}
	sum := uint32(2166136261)
	for i := 0; i < len(p.Pix); i += 61 {
		sum = (sum ^ uint32(p.Pix[i])) * 16777619
	}
	w := &m.worth
	if w.pix != &p.Pix[0] || w.n != len(p.Pix) || w.sum != sum || w.mode != mode {
		*w = worthCache{&p.Pix[0], len(p.Pix), sum, mode, t44.Worth(pageT44Image(p, mode))}
	}
	if !w.worth {
		return 0
	}
	return mode
}

// pageT44Image returns the page as a T.44 image at 200 pels an inch: its
// colour, or its grey (mode 1). A black and white page is 0 and 255,
// each row two times at standard resolution.
//
//   - p: the page.
//   - mode: 2 colour, else grey.
func pageT44Image(p *t4.Page, mode int) *t44.Image {
	img := &t44.Image{Width: p.Width, Height: p.Rows, Comps: 1, DPI: 200}
	if mode == 2 && p.Comps == 3 {
		img.Comps, img.Pix = 3, p.Pix[:p.Width*p.Rows*3]
	} else {
		img.Pix = p.Grey()
	}
	if p.Comps == 0 && !p.Fine {
		w := img.Width
		two := make([]byte, 0, len(img.Pix)*2)
		for y := range img.Height {
			row := img.Pix[y*w : (y+1)*w]
			two = append(append(two, row...), row...)
		}
		img.Pix, img.Height = two, img.Height*2
	}
	return img
}

// mrcSettings sets the T.44 coding of the page to send: the mode, and
// the image layers in YCC when Config.MRCYCC asks for it and the remote
// takes it (DIS bit 119).
func (m *Machine) mrcSettings() {
	m.mrc = m.pageMRC(m.page)
	m.mrcMode = 0
	if m.mrc != 0 {
		m.mrcMode = m.disMRCMode(m.mrc == 3)
	}
	m.mrcYCC = m.mrc != 0 && m.mrc != 3 && m.cfg.MRCYCC && getBit(m.dis, 119) != 0
}

// mrcDoc returns the page coded in T.44: the mask in T.85 when the
// remote has it (DIS bit 78), else MH.
func (m *Machine) mrcDoc() []byte {
	o := t44.DefaultOptions()
	o.MaskCoder = t44.MaskMH
	if getBit(m.dis, 78) != 0 {
		o.MaskCoder = t44.MaskJBIG
	}
	o.Mode, o.YCC, o.BW = m.mrcMode, m.mrcYCC, m.mrc == 3
	o.SharedID = uint32(m.pages + 1)
	o.JBIG2 = m.cfg.MRCJBIG2 & (t44.JBIG2Match | t44.JBIG2Refine | t44.JBIG2Halftone)
	return t44.Encode(pageT44Image(m.page, m.mrc), o)
}

// mrcPage returns the received T.44 page, as samples at the page width
// (MRCbw: a black and white page).
func (m *Machine) mrcPage() *t4.Page {
	if m.mrcShared == nil {
		m.mrcShared = &t44.Shared{Items: map[uint32]*t44.SharedItem{}}
	}
	img, r := t44.Decode(m.docRx, t43MaxRows, m.mrc == 3, m.mrcShared)
	cut := ""
	switch {
	case r < 0:
		cut = "(no MRC)"
	case r > 0:
		cut = "(cut short)"
	}
	var w, h, comps int
	if img != nil {
		w, h, comps = img.Width, img.Height, img.Comps
	}
	m.log("t30: T.44 page of %d octets: %d by %d, %d components %s", len(m.docRx), w, h, comps, cut)
	m.docRx = m.docRx[:0]
	p := t4.NewPage(t4.Width, true)
	if r >= 0 && w > 0 && h > 0 {
		p.SetPix(img.Pix, comps, w, h)
		if m.mrc == 3 {
			// MRCbw: a black and white page (its rows, from the
			// 0 and 255 of the decoder)
			p.Comps, p.Pix = 0, nil
		}
	}
	if r != 0 && p.Rows > 0 {
		p.BadRows = 1
	}
	return p
}

// mrcDCS sets the DCS bits of a T.44 page: the mask in T.85 when the
// remote has it, else MH; the images in JPEG (T.30 J.6: all the coders
// that the page uses); the mode; and the image layers in YCC.
//
//   - fif: the DCS's FIF, which it extends.
func (m *Machine) mrcDCS(fif *[]byte) {
	f := fifExtend(*fif, 12)
	if m.mrc != 3 {
		// (MRCbw: no image coders; bit 115 0)
		setBit(f, 68)
		if m.mrc == 2 {
			setBit(f, 69)
		}
		setBit(f, 70)
	}
	if getBit(m.dis, 78) != 0 {
		setBit(f, 78)
	}
	setBit(f, 80)
	setBit(f, 88)
	for k := range 3 {
		if m.mrcMode>>k&1 != 0 {
			setBit(f, 92+k)
		}
	}
	if m.mrcMode >= 4 {
		// T.45 (bit 116), SharedDataMemory level 1 (bits 117 and 118:
		// 0, 1), T.89 profile 2 (bits 124 to 126: 0, 1, 0: Huffman
		// coded symbols, shared)
		f = fifExtend(f, 16)
		setBit(f, 96)
		setBit(f, 104)
		setBit(f, 112)
		if m.mrc != 3 {
			setBit(f, 116)
		}
		setBit(f, 118)
		setBit(f, 120)
		setBit(f, 125)
	}
	if m.mrcYCC {
		f = fifExtend(f, 15)
		setBit(f, 119)
	}
	*fif = f
}
