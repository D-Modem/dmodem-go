// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"cmp"
	"slices"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t42"
	"github.com/D-Modem/dmodem-go/fax/t43"
)

// Colour and grey pages with ECM: T.42 (JPEG) and T.43 (lossless JBIG
// bit-planes). A page with samples (t4.Page Comps) goes in one of them
// when the remote takes it, else in black and white, dithered.

const (
	t43MaxRows    = 4800 // rows in a T.43 or JPEG page at most (A3 is 3307 at 200 dpi)
	t43MaxColours = 4096 // colours in a T.43 palette (12 bits)
	t43MaxGreys   = 16   // grey levels in a T.43 grey page
)

// colourCoded tells that the pages go in JPEG, T.43 or T.44.
func (m *Machine) colourCoded() bool { return m.jpeg != 0 || m.t43 != 0 || m.mrc != 0 }

// colourOK tells that a page can go in colour or grey: it has samples,
// ECM is on, the remote takes JPEG (DIS bit 68, which T.43 also needs)
// and fine (bit 15), and the configuration permits colour.
//
//   - p: the page.
func (m *Machine) colourOK(p *t4.Page) bool {
	return p.Comps != 0 && m.ecmOn && !m.cfg.NoColour && !m.cfg.Host &&
		getBit(m.dis, 68) != 0 && getBit(m.dis, 15) != 0
}

// pageJPEG returns how a page goes in JPEG: 2 in colour, 1 in grey (a
// grey page, or the remote without colour), 0 not in JPEG.
//
//   - p: the page.
func (m *Machine) pageJPEG(p *t4.Page) int {
	if !m.colourOK(p) || m.pageT43(p) != 0 || m.pageMRC(p) != 0 {
		return 0
	}
	if p.Comps == 3 && getBit(m.dis, 69) != 0 {
		return 2
	}
	return 1
}

// pageT43 returns how a page goes in T.43 instead of JPEG (lossless,
// and smaller for few colours): 2 in colour, a palette of at most
// t43MaxColours; 1 in grey, at most t43MaxGreys levels; 0 not.
//
//   - p: the page.
func (m *Machine) pageT43(p *t4.Page) int {
	if !m.colourOK(p) || m.cfg.NoT43 || getBit(m.dis, 36) == 0 {
		return 0
	}
	mode := 1
	if p.Comps == 3 && getBit(m.dis, 69) != 0 {
		mode = 2
	}
	if pageT43Image(p, mode, false) == nil {
		return 0
	}
	return mode
}

// pageT43Image returns the page as a T.43 image, or nil when it has more
// colours or grey levels than T.43 is worth.
//
//   - p: the page.
//   - mode: 2 for a palette of its colours, the most frequent first, in
//     CIELAB; 1 for its grey levels as L*.
//   - build: false only counts; the image it returns is then empty.
func pageT43Image(p *t4.Page, mode int, build bool) *t43.Image {
	n := p.Width * p.Rows
	img := &t43.Image{Width: p.Width, Height: p.Rows, DPI: 200}
	if mode == 1 {
		grey := p.Grey()
		var seen [256]bool
		levels := 0
		for _, g := range grey {
			if !seen[g] {
				seen[g] = true
				if levels++; levels > t43MaxGreys {
					return nil
				}
			}
		}
		if !build {
			return img
		}
		img.Type, img.Bits[0] = t43.Grey, 8
		l := grey // (in place: GreyToL reads each sample before it writes it)
		t42.GreyToL(grey, l)
		img.Pix = widen(l)
		return img
	}
	if p.Comps != 3 {
		return nil
	}
	count := map[uint32]int{}
	for i := range n {
		s := p.Pix[i*3:]
		c := uint32(s[0])<<16 | uint32(s[1])<<8 | uint32(s[2])
		if count[c]++; count[c] == 1 && len(count) > t43MaxColours {
			return nil
		}
	}
	if !build {
		return img
	}
	type col struct {
		rgb uint32
		n   int
	}
	cols := make([]col, 0, len(count)+1)
	for c, k := range count {
		cols = append(cols, col{c, k})
	}
	slices.SortFunc(cols, func(a, b col) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.rgb, b.rgb))
	})
	if len(cols) < 2 {
		cols = append(cols, col{0xffffff, 0}) // (T.43: more than 2^(N-1))
	}
	index := map[uint32]uint16{}
	rgb := make([]byte, 0, len(cols)*3)
	for k, c := range cols {
		index[c.rgb] = uint16(k)
		rgb = append(rgb, byte(c.rgb>>16), byte(c.rgb>>8), byte(c.rgb))
	}
	lab := make([]byte, len(rgb))
	t42.RGBToLab(rgb, lab)
	img.Type, img.Bits[0] = t43.Palette, 1
	for 1<<img.Bits[0] < len(cols) {
		img.Bits[0]++
	}
	img.Palette = widen(lab)
	img.Pix = make([]uint16, n)
	for i := range n {
		s := p.Pix[i*3:]
		img.Pix[i] = index[uint32(s[0])<<16|uint32(s[1])<<8|uint32(s[2])]
	}
	return img
}

// widen returns octets as 16-bit samples.
func widen(b []byte) []uint16 {
	w := make([]uint16, len(b))
	for i, v := range b {
		w[i] = uint16(v)
	}
	return w
}

// colourSettings sets the coding of the page to send: JPEG (in sYCC or
// 12 bits when both take it) or T.43. It returns true when the page goes
// in one of them; such a page goes at 200 by 200 pels an inch.
func (m *Machine) colourSettings() bool {
	p := m.page
	m.jpeg = m.pageJPEG(p)
	m.jpegYCC = m.jpeg != 0 && m.cfg.JPEGYCC && getBit(m.dis, 127) != 0
	m.jpegBits = 8
	if m.jpeg != 0 && !m.jpegYCC && m.cfg.JPEGBits == 12 && getBit(m.dis, 71) != 0 {
		m.jpegBits = 12
	}
	m.t43 = m.pageT43(p)
	m.mrcSettings()
	if !m.colourCoded() {
		return false
	}
	m.fine = true
	m.width = t4.Width
	return true
}

// colourDoc returns the page coded in JPEG or T.43, as the ECM frames
// carry it.
func (m *Machine) colourDoc() []byte {
	p := m.page
	if m.mrc != 0 {
		return m.mrcDoc()
	}
	if m.t43 != 0 {
		return t43.Encode(pageT43Image(p, m.t43, true), t43.Options{})
	}
	// T.42: the colour (or grey) of the page in CIELAB
	n := p.Width * p.Rows
	img := &t42.Image{Width: p.Width, Height: p.Rows, Comps: 1, Colour: t42.DefaultColour()}
	src := p.Pix
	if m.jpeg == 2 {
		img.Comps = 3
	} else {
		src = p.Grey()
	}
	opt := t42.DefaultOptions()
	if m.jpegYCC || m.jpegBits == 12 {
		// sYCC (T.4 Annex I: no G3FAX segments) or 12 bits: the
		// samples of that colour
		if m.jpegYCC {
			img.Colour.Space, img.Colour.Illuminant = t42.YCC, t42.D65
			opt.DPI = 0
		}
		img.Colour.Bits = m.jpegBits
		t42.ImageFromRGB(img, src)
	} else {
		lab := make([]byte, n*img.Comps)
		if img.Comps == 3 {
			t42.RGBToLab(src[:n*3], lab)
		} else {
			t42.GreyToL(src[:n], lab)
		}
		img.Pix = widen(lab)
	}
	return t42.Encode(img, opt)
}

// colourPage returns the received JPEG or T.43 page, as samples at the
// page width with the rows dithered.
func (m *Machine) colourPage() *t4.Page {
	if m.mrc != 0 {
		return m.mrcPage()
	}
	var pix []byte
	var w, h, comps, r int
	name := "JPEG"
	if m.t43 != 0 {
		name = "T.43"
		img, _, res := t43.Decode(m.docRx, t43MaxRows)
		r = res
		if img != nil && r >= 0 && img.Width > 0 && img.Height > 0 {
			w, h = img.Width, img.Height
			pix, comps = t43.ToSRGB(img)
		}
	} else {
		img, _, res := t42.Decode(m.docRx, t43MaxRows)
		r = res
		if img != nil && r >= 0 && img.Width > 0 && img.Height > 0 {
			// the bits, gamut and illuminant of the JPEG; the space
			// from the DCS (bit 127: sYCC, D65)
			if m.jpegYCC {
				img.Colour.Space, img.Colour.Illuminant = t42.YCC, t42.D65
			}
			var ok bool
			if pix, ok = t42.ImageToRGB(img); ok {
				w, h, comps = img.Width, img.Height, img.Comps
			} else {
				pix, r = nil, -1
			}
		}
	}
	cut := ""
	switch {
	case r < 0:
		cut = "(no " + name + ")"
	case r > 0:
		cut = "(cut short)"
	}
	m.log("t30: %s page of %d octets: %d by %d, %d components %s", name, len(m.docRx), w, h, comps, cut)
	m.docRx = m.docRx[:0]
	p := t4.NewPage(t4.Width, true)
	if pix != nil {
		p.SetPix(pix, comps, w, h)
	}
	if r != 0 && p.Rows > 0 {
		p.BadRows = 1
	}
	return p
}
