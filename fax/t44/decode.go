// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t44

import (
	"bytes"
	"slices"

	"github.com/D-Modem/dmodem-go/fax/jbig"
	"github.com/D-Modem/dmodem-go/fax/jbig2"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t42"
	"github.com/D-Modem/dmodem-go/fax/t43"
	"github.com/D-Modem/dmodem-go/fax/t45"
)

// layer is an image layer decoded into CIELAB octets.
type layer struct {
	w, h  int
	dpi   int
	lab   []byte
	ok    bool
	early bool // it ended early
}

// t43YCCToLab converts a T.43 image whose components are YCC (Table 2
// bit 4: the L*, a*, b* of the colour type are Y, Cb, Cr; the entries of
// a palette too) to CIELAB octets.
func t43YCCToLab(t *t43.Image, lab []byte) {
	n := t.Width * t.Height
	to8 := func(v uint16, bits int) byte {
		switch {
		case bits >= 8:
			return byte(min(255, uint32(v)>>(bits-8)))
		case bits > 0:
			return byte(uint32(v) * 255 / (1<<bits - 1))
		}
		return 0
	}
	ycc := make([]byte, n*3)
	switch t.Type {
	case t43.Grey:
		for i := range n {
			ycc[i*3], ycc[i*3+1], ycc[i*3+2] = to8(t.Pix[i], t.Bits[0]), 0x80, 0x80
		}
	case t43.Palette, t43.Palette12:
		entries := len(t.Palette) / 3
		bits := 8
		if t.Type == t43.Palette12 {
			bits = 12
		}
		for i := range n {
			e := 0
			if int(t.Pix[i]) < entries {
				e = int(t.Pix[i])
			}
			for c := range 3 {
				if entries > 0 {
					ycc[i*3+c] = to8(t.Palette[e*3+c], bits)
				}
			}
		}
	default:
		for i := range n * 3 {
			ycc[i] = to8(t.Pix[i], t.Bits[i%3])
		}
	}
	yccToLab(ycc, lab, n)
}

// imageIn decodes a JPEG (ff d8) or T.43 BCIE (ff a8) layer at the start
// of d into l, its samples in YCC (ycc) or CIELAB. It returns the octets
// that it used; false when it is neither.
func imageIn(d []byte, maxRows int, ycc bool, l *layer) (int, bool) {
	if len(d) >= 2 && d[0] == 0xff && d[1] == mSOI {
		j, used, r := t42.Decode(d, maxRows)
		if r < 0 || j == nil || j.Width == 0 {
			return 0, false
		}
		l.w, l.h, l.dpi, l.early = j.Width, j.Height, j.DPI, r > 0
		n := j.Width * j.Height
		nc := 1
		if j.Comps == 3 {
			nc = 3
		}
		l.lab = make([]byte, n*3)
		switch {
		case ycc:
			// YCC (the conversions of T.42; grey: Y)
			bits := j.Colour.Bits
			j.Colour = yccColour()
			j.Colour.Bits = bits
			s, ok := t42.ImageToRGB(j)
			if !ok {
				return 0, false
			}
			toLab(s, nc, l.lab, n)
		case j.Colour.Bits != 8 || j.Colour.Gamut != t42.DefaultGamut() || j.Colour.Illuminant != t42.D50:
			// CIELAB of 12 bits, or of a gamut (G3FAX1) or an
			// illuminant (G3FAX2) that is not the default: to the
			// default CIELAB, not through sRGB
			if !t42.ToDefaultLab(&j.Colour, j.Pix[:n*nc], nc, l.lab, n) {
				return 0, false
			}
		case nc == 3:
			for i := range n * 3 {
				l.lab[i] = byte(j.Pix[i])
			}
		default:
			for i := range n {
				l.lab[i*3], l.lab[i*3+1], l.lab[i*3+2] = byte(j.Pix[i]), 0x80, 0x60
			}
		}
		l.ok = true
		return used, true
	}
	if len(d) >= 2 && d[0] == 0xff && d[1] == t43Magic {
		t, used, r := t43.Decode(d, maxRows)
		if r < 0 || t == nil || t.Width == 0 {
			return 0, false
		}
		l.w, l.h, l.dpi, l.early = t.Width, t.Height, t.DPI, r > 0
		l.lab = make([]byte, t.Width*t.Height*3)
		if ycc && (t.Type == t43.Grey || t.Type == t43.Colour || t.Type == t43.Palette || t.Type == t43.Palette12) {
			t43YCCToLab(t, l.lab)
		} else {
			s, comps := t43.ToSRGB(t)
			toLab(s, comps, l.lab, t.Width*t.Height)
		}
		l.ok = true
		return used, true
	}
	return 0, false
}

// layerAt returns the pel of a layer at (x, y) of the stripe (mask pels),
// from its offset off and its resolution against that of the mask; nil
// outside it.
func layerAt(l *layer, x, y int, off [2]uint32, res int) []byte {
	if !l.ok || x < int(off[0]) || y < int(off[1]) {
		return nil
	}
	dpi := res
	if l.dpi > 0 && l.dpi <= res {
		dpi = l.dpi
	}
	lx, ly := (x-int(off[0]))*dpi/res, (y-int(off[1]))*dpi/res
	if lx >= l.w || ly >= l.h {
		return nil
	}
	return l.lab[(ly*l.w+lx)*3:]
}

// maskIn decodes a bi-level layer coded with the coder of Table 1 bit
// bit (MH, MR, MMR or JBIG), w by at most h pels (JBIG: the width of the
// BIE), to a pel an octet. It returns the pels, their width and the rows
// decoded, and -1 when the coder is not known or the data is not valid,
// 1 when it ended early, else 0.
func maskIn(d []byte, bit, w, h int) (bits []byte, bw, bh, r int) {
	if bit != bitJBIG && (w == 0 || w > maxWidth) {
		return nil, 0, 0, -1
	}
	var p *t4.Page
	switch bit {
	case bitJBIG:
		if p, r = jbig.DecodePage(d, h, true); r < 0 {
			return nil, 0, 0, -1
		}
	case bitMMR:
		p = t4.NewPage(w, true)
		p.Decode(d, t4.CompT6, 0, true, h)
	case bitMH, bitMR:
		p = t4.NewPage(w, true)
		opts := uint32(0)
		if bit == bitMR {
			opts = 1
		}
		p.Decode(d, t4.CompT4, opts, true, h)
	default:
		return nil, 0, 0, -1 // (JBIG2, or a coder that is not defined)
	}
	bw, bh = p.Width, min(p.Rows, h)
	bits = make([]byte, bw*bh)
	for y := range bh {
		row := p.Row(y)
		for x := range bw {
			bits[y*bw+x] = row[x/8] >> (7 - x%8) & 1
		}
	}
	if r > 0 || bh < h {
		r = 1
	}
	return bits, bw, bh, r
}

// skipSegment returns the octet after the marker segment at data[pos]
// (an ff and a marker): an APP13 segment by its length (and optional
// length), the G3FAX3 of T.43 (APP3) by its 4-octet length, another by
// its 2-octet length. ok is false when it is not whole.
func skipSegment(data []byte, pos int) (next int, ok bool) {
	n := len(data)
	if pos+4 > n || data[pos] != 0xff {
		return 0, false
	}
	var sl int
	switch {
	case data[pos+1] == app13:
		if sl, _, ok = segHead(data, pos); !ok {
			return 0, false
		}
	case data[pos+1] == app3 && pos+11 <= n && string(data[pos+6:pos+11]) == "G3FAX":
		sl = int(get32(data[pos+2:]))
		if sl < 4 || sl > n-pos-2 {
			return 0, false
		}
	default:
		sl = int(get16(data[pos+2:]))
		if sl < 2 || sl > n-pos-2 {
			return 0, false
		}
	}
	return pos + 2 + sl, true
}

// pageColour is the colour of the base colours of a page (9.2.2): the
// CIELAB gamut (OMSgl) and illuminant (OMSi), and the YCC gamut (OMSgy).
type pageColour struct {
	lab       t42.Colour // 8 bits
	labCustom bool       // not the default
	yccOff    [3]int
	yccRange  [3]int // in thousandths
	yccCustom bool
}

// newPageColour returns the default colour of the base colours.
func newPageColour() pageColour {
	return pageColour{lab: t42.DefaultColour(), yccOff: [3]int{0, 128, 128}, yccRange: [3]int{1000, 1000, 1000}}
}

// baseIn converts the base colour c of an image layer in YCC (ycc) or
// CIELAB, in the gamut and illuminant of pc, to the default CIELAB
// octets of T.42.
func baseIn(pc *pageColour, ycc bool, c []byte) {
	if ycc {
		y := [3]byte{c[0], c[1], c[2]}
		if pc.yccCustom {
			// 9.2.2.3: NY = (255 / (Q / 1000)) Y + P; to the full
			// range of T.42 6.2.2
			for i := range 3 {
				v := float64(int(c[i])-pc.yccOff[i]) * (float64(pc.yccRange[i]) / 1000) / 255
				off := 0.0
				if i > 0 {
					off = 128
				}
				y[i] = byte(max(0, min(255, roundEven(v*255+off))))
			}
		}
		yccToLab(y[:], c, 1)
		return
	}
	if !pc.labCustom {
		return
	}
	v := []uint16{uint16(c[0]), uint16(c[1]), uint16(c[2])}
	t42.ToDefaultLab(&pc.lab, v, 3, c, 1)
}

// omsIn reads the optional segments of the page from pos (after the SOP)
// up to its first SOSt: the OMSgl, OMSi and OMSgy (9.2.2). A value that
// we do not convert (a range not above 0, an illuminant that t42.White
// does not know) is ignored.
func omsIn(data []byte, pos int) pageColour {
	pc := newPageColour()
	n := len(data)
scan:
	for pos+4 <= n {
		switch {
		case data[pos] != 0xff:
			pos++ // (fill)
			continue
		case data[pos+1] == mEOI:
			if data[pos+2] == 0xff && data[pos+3] == mEOI {
				break scan // EOP
			}
			pos += 2 // the TN
			continue
		}
		if isMRC(data, pos) {
			id := data[pos+7]
			sl, q, ok := segHead(data, pos)
			if id == idSOSt || !ok {
				break
			}
			gend := pos + 2 + sl
			switch {
			case (id == idOMSgl || id == idOMSgy) && q+12 <= gend:
				var off, rng [3]int
				ok := true
				for i := range 3 {
					off[i] = int(int16(get16(data[q+4*i:])))
					rng[i] = int(int16(get16(data[q+4*i+2:])))
					ok = ok && rng[i] > 0
				}
				if ok && id == idOMSgl {
					c := pc.lab
					c.Gamut = t42.Gamut{Offset: off, Range: rng}
					var t [3]byte
					if t42.ToDefaultLab(&c, []uint16{0, 0, 0}, 3, t[:], 1) {
						pc.lab = c
					}
				} else if ok {
					pc.yccOff, pc.yccRange = off, rng
				}
			case id == idOMSi && q+4 <= gend:
				code := get32(data[q:])
				if _, ok := t42.White(code); ok {
					pc.lab.Illuminant = code
				}
			}
			pos = gend
			continue
		}
		next, ok := skipSegment(data, pos)
		if !ok {
			break
		}
		pos = next
	}
	pc.labCustom = pc.lab.Gamut != t42.DefaultGamut() || pc.lab.Illuminant != t42.D50
	d := newPageColour()
	pc.yccCustom = pc.yccOff != d.yccOff || pc.yccRange != d.yccRange
	return pc
}

// slcLayer is a layer of a stripe in modes 2 and up: the parameters of
// its SLC, and its coded data decoded.
type slcLayer struct {
	there  bool
	coded  bool
	image  bool // a coder of Table 2 (else of Table 1)
	bit    uint32
	res    int
	w, h   int // in main mask pels
	base   [3]byte
	off    [2]uint32
	img    layer  // the pels of an image layer
	bits   []byte // of a mask
	bw, bh int
	// mode 4 (Annex B)
	t88     uint32 // the T88Options of the JB2e
	cli     int    // the interpreter of the CLIe, -1: none
	palette []byte // G3FAX6: 3 octets an entry
	// a JBIG2 mask: its symbol instances, and whether only text
	// regions drew it (B.5.2 colour tags)
	instances []jbig2.Instance
	textOnly  bool
}

// scopeBit returns the bit of a scope for shared.drop; a scope that
// Table B.2 does not give is that of the page.
func scopeBit(scope byte) uint32 {
	if scope > scopeLayer {
		scope = scopePage
	}
	return 1 << scope
}

// shared is the shared data of mode 4 (B.4, B.6.4): the data of each ID
// with its scope (in the store of the document, or of the page), the
// IDs that the next layer uses, and those to forget after it.
type shared struct {
	store       *Shared
	use, forget []uint32
	fresh       []uint32 // created since the last layer ended: for the next stripe too
}

// drop forgets the data of each scope in scopes (a bit for each);
// keepFresh: not the data in fresh.
func (sh *shared) drop(scopes uint32, keepFresh bool) {
	for id, it := range sh.store.Items {
		if scopes&scopeBit(it.Scope) != 0 && !(keepFresh && slices.Contains(sh.fresh, id)) {
			delete(sh.store.Items, id)
		}
	}
}

// segment takes an SDMc or SDMd segment (its identifier id, its
// parameters from q to gend).
func (sh *shared) segment(data []byte, q, gend int, id byte) {
	if id == idSDMc {
		// ID, scope, the shared data stream
		if q+5 > gend {
			return
		}
		sid := get32(data[q:])
		total := gend - q - 5
		for k, d := range sh.store.Items {
			if k != sid {
				total += len(d.Data)
			}
		}
		if total > sharedMax {
			return
		}
		sh.fresh = append(sh.fresh, sid)
		scope := data[q+4]
		if scope > scopeLayer {
			scope = scopePage
		}
		sh.store.Items[sid] = &SharedItem{Data: slices.Clone(data[q+5 : gend]), Scope: scope}
		return
	}
	// SDMd: the disposition (bit 0 use, bit 1 forget), the count, the
	// IDs
	if q+3 > gend {
		return
	}
	disp, n := data[q], int(get16(data[q+1:]))
	for k := 0; k < n && q+3+4*k+4 <= gend; k++ {
		sid := get32(data[q+3+4*k:])
		if disp&1 != 0 {
			sh.use = append(sh.use, sid)
		}
		switch {
		case disp&3 == 3:
			sh.forget = append(sh.forget, sid)
		case disp&2 != 0:
			delete(sh.store.Items, sid)
		}
	}
}

// done ends the data of a layer: the IDs that it used are done, and
// those to forget after it are forgotten, with the data of the scope
// "layer".
func (sh *shared) done() {
	for _, sid := range sh.forget {
		delete(sh.store.Items, sid)
	}
	sh.drop(scopeBit(scopeLayer), false)
	sh.fresh, sh.use, sh.forget = sh.fresh[:0], sh.use[:0], sh.forget[:0]
}

// paletteIn reads a G3FAX6 colour palette (B.6.5.4.1) at data[pos] (its
// ff e3): 3 octets an entry (the 8 most significant bits of 12-bit
// entries); nil when it is not one.
func paletteIn(data []byte, pos int) []byte {
	n := len(data)
	if pos+22 > n || data[pos] != 0xff || data[pos+1] != app3 || data[pos+6] != 'G' ||
		(data[pos+7] != '3' && data[pos+7] != '4') || string(data[pos+8:pos+11]) != "FAX" || data[pos+11] != 6 {
		return nil
	}
	sl, table, entries := int(get32(data[pos+2:])), get16(data[pos+12:]), int(get32(data[pos+14:]))
	mb := 1
	if table == 4 {
		mb = 2
	}
	if sl > n-pos-2 || entries > 65536 || 16+3*entries*mb > sl {
		return nil
	}
	pal := make([]byte, entries*3)
	for i := range pal {
		if mb == 2 {
			pal[i] = byte(get16(data[pos+18+2*i:]) >> 4)
		} else {
			pal[i] = data[pos+18+i]
		}
	}
	return pal
}

// cvalLab returns colour value i of v as CIELAB octets, by the colour
// interpreter cli (Table B.4; -1 as 0) and the palette pal.
func cvalLab(v *t45.Values, i, cli int, pal []byte) [3]byte {
	nc := v.NComp
	c := v.Vals[i*nc : (i+1)*nc]
	comp := func(k int, shift uint) byte {
		x := uint32(0)
		if k < nc {
			x = c[k]
		}
		return byte(min(255, x>>shift))
	}
	var lab, t [3]byte
	shift := uint(0)
	if cli == cliYCC12 || cli == cliLab12 {
		shift = 4
	}
	switch cli {
	case cliYCC8, cliYCC12:
		if nc < 3 {
			t[0] = comp(0, shift)
			t42.GreyToL(t[:1], lab[:1])
			lab[1], lab[2] = 0x80, 0x60
			return lab
		}
		for k := range 3 {
			t[k] = comp(k, shift)
		}
		yccToLab(t[:], lab[:], 1)
	case cliRGB1, cliCMY1, cliCMYK1:
		// one bit a primary: the components, or (NCOMP 1) the bits of
		// one value, the first primary in the highest
		np := 3
		if cli == cliCMYK1 {
			np = 4
		}
		var on [4]bool
		for k := range np {
			if nc >= np {
				on[k] = c[k] != 0
			} else {
				on[k] = c[0]>>(np-1-k)&1 != 0
			}
		}
		for k := range 3 {
			lit := on[k]
			if cli != cliRGB1 {
				lit = !on[k] && !(np == 4 && on[3])
			}
			t[k] = 255 * b2u(lit)
		}
		t42.RGBToLab(t[:], lab[:])
	case cliPalLab, cliPalYCC:
		e := int(c[0])
		switch {
		case (e+1)*3 > len(pal):
			lab = labBlack
		case cli == cliPalYCC:
			yccToLab(pal[e*3:], lab[:], 1)
		default:
			copy(lab[:], pal[e*3:])
		}
	default:
		// CIELAB, 8 or 12 bits a component; one component: L
		lab = [3]byte{comp(0, shift), 0x80, 0x60}
		if nc >= 3 {
			lab[1], lab[2] = comp(1, shift), comp(2, shift)
		}
	}
	return lab
}

// jbig2MaskIn decodes a JBIG2 (T.88) mask: the shared data streams that
// the layer uses first, then d, to the pels of l (w by at most h) and
// its symbol instances. It returns -1 when it is not one, 1 when it
// ended early, else 0.
func jbig2MaskIn(d []byte, sh *shared, w, h int, l *slcLayer) int {
	jd := jbig2.NewDecoder()
	for _, sid := range sh.use {
		if it, ok := sh.store.Items[sid]; ok {
			jd.Decode(it.Data)
		}
	}
	ok := jd.Decode(d)
	if len(jd.Pages) == 0 || w == 0 || w > maxWidth {
		return -1
	}
	pg := jd.Pages[0]
	l.bw, l.bh = w, min(h, pg.Bitmap.H)
	l.bits = make([]byte, l.bw*l.bh)
	for y := range l.bh {
		for x := range l.bw {
			l.bits[y*l.bw+x] = pg.Bitmap.At(x, y)
		}
	}
	l.instances, l.textOnly = pg.Instances, pg.TextOnly
	if !ok || !pg.Done || l.bh < h {
		return 1
	}
	return 0
}

// t45LayerIn decodes a T.45 image layer (B.6.5) at the start of d into
// l. With mask (the layer below: a JBIG2 mask of text only, with as many
// symbol instances as colour values) the values are the colour tags of
// B.5.2: each symbol in its colour, in the area of the mask. Else they
// are in raster order, w by h pels at res. It returns false when it is
// not one.
func t45LayerIn(d []byte, mask *slcLayer, w, h, res int, l *slcLayer) bool {
	v, _ := t45.Decode(d, maxWidth*65536)
	if v == nil || v.NComp < 1 {
		return false
	}
	cli := l.cli
	if cli < 0 {
		cli = cliLab8
		if l.bit == bitT45YCC {
			cli = cliYCC8
		}
	}
	n := v.Count()
	tags := mask != nil && mask.coded && mask.bit == bitJBIG2 && mask.textOnly &&
		len(mask.instances) == n && mask.bw > 0
	img := &l.img
	img.w, img.h, img.dpi = w, h, res
	if tags {
		img.w, img.h = mask.bw, mask.bh
		if mask.res > 0 && mask.res <= res {
			img.dpi = mask.res
		}
	}
	img.lab = make([]byte, img.w*img.h*3)
	for i := range img.w * img.h {
		copy(img.lab[i*3:], l.base[:])
	}
	if tags {
		for i, s := range mask.instances {
			lab := cvalLab(v, i, cli, l.palette)
			for y := range s.Bm.H {
				for x := range s.Bm.W {
					px, py := s.X+x, s.Y+y
					if s.Bm.At(x, y) == 0 || px < 0 || py < 0 || px >= img.w || py >= img.h {
						continue
					}
					copy(img.lab[(py*img.w+px)*3:], lab[:])
				}
			}
		}
		l.off = mask.off
		l.w, l.h = 0, 0
	} else {
		for i := range min(n, img.w*img.h) {
			lab := cvalLab(v, i, cli, l.palette)
			copy(img.lab[i*3:], lab[:])
		}
	}
	img.ok = true
	return true
}

// slcParams reads the parameters of the SLC at data[p] (after its
// identifier) up to end. It returns the layer number; false when they
// are not whole.
func slcParams(data []byte, end, p int, pc *pageColour, l *slcLayer) (int, bool) {
	if p+2 > end {
		return 0, false
	}
	number := int(data[p])
	c1 := data[p+1]
	p += 2
	l.coded, l.image = c1&0x01 != 0, c1&0x02 != 0
	var ok bool
	if l.bit, ok = coders(data[:end], &p); !ok || p+2+4+4+3+8 > end {
		return 0, false
	}
	l.res = int(int16(get16(data[p:])))
	l.w, l.h = int(get32(data[p+2:])), int(get32(data[p+6:]))
	copy(l.base[:], data[p+10:p+13])
	l.off = [2]uint32{get32(data[p+13:]), get32(data[p+17:])}
	if l.image {
		// the base colour in the space of the coder, and in the gamut
		// of the OMSgl or OMSgy of the page
		baseIn(pc, bitYCC(int(l.bit)), l.base[:])
	}
	l.there = true
	return number, true
}

// slcMaskAt returns the pel of a mask layer at (x, y) of the stripe (main
// mask pels): -1 outside its area (or no coded data), else 0 or 1.
func slcMaskAt(l *slcLayer, x, y, res int) int {
	if !l.there || !l.coded || len(l.bits) == 0 || x < int(l.off[0]) || y < int(l.off[1]) {
		return -1
	}
	r := res
	if l.res > 0 && l.res <= res {
		r = l.res
	}
	lx, ly := (x-int(l.off[0]))*r/res, (y-int(l.off[1]))*r/res
	if lx >= l.bw || ly >= l.bh {
		return -1
	}
	return int(l.bits[ly*l.bw+lx])
}

// slcImageAt returns the pel of an image layer at (x, y): nil outside
// its area (or no coded data).
func slcImageAt(l *slcLayer, x, y, res int) []byte {
	if !l.there || !l.coded {
		return nil
	}
	if (l.w != 0 && x >= int(l.off[0])+l.w) || (l.h != 0 && y >= int(l.off[1])+l.h) {
		return nil
	}
	return layerAt(&l.img, x, y, l.off, res)
}

// drawSLC draws the layers of a stripe into lab (its rows, width pels
// each), from layer 1 up (A.7.4). With bw (MRCbw, T.4 H.5.5) the odd
// layers are ignored, the background is white and the pels of each mask
// are black.
func drawSLC(ls []slcLayer, width, sh, res int, bw bool, lab []byte) {
	var none slcLayer
	l1 := &ls[1]
	if bw {
		l1 = &none
	}
	bg := labWhite[:]
	if l1.there {
		bg = l1.base[:]
	}
	for y := range sh {
		for x := range width {
			c := slcImageAt(l1, x, y, res)
			if c == nil {
				c = bg
			}
			copy(lab[(y*width+x)*3:(y*width+x)*3+3], c)
		}
	}
	for k := 3; k < len(ls); k += 2 {
		m, im := &ls[k-1], &ls[k]
		if bw {
			im = &none
		}
		if !m.there && !im.there {
			continue
		}
		base := labBlack[:]
		if im.there {
			base = im.base[:]
		}
		hasMask := m.there && m.coded
		if bw && !hasMask {
			continue
		}
		for y := range sh {
			for x := range width {
				c := slcImageAt(im, x, y, res)
				v := -1
				if hasMask {
					v = slcMaskAt(m, x, y, res)
				}
				// outside the mask (or no mask): the image over its
				// area
				if v == 0 || (v < 0 && c == nil) {
					continue
				}
				if c == nil {
					c = base
				}
				copy(lab[(y*width+x)*3:(y*width+x)*3+3], c)
			}
		}
	}
}

// decoder holds a page being decoded: its stripes so far in CIELAB.
type decoder struct {
	data    []byte
	width   int
	res     int
	maxRows int
	bw      bool
	pc      pageColour
	lab     []byte
	rows    int
	early   bool // the page ended before EOP
}

// grow makes room in lab for sh more rows and returns them.
func (d *decoder) grow(sh int) []byte {
	n := d.width * (d.rows + sh) * 3
	d.lab = slices.Grow(d.lab, n-len(d.lab))[:n]
	return d.lab[d.width*d.rows*3:]
}

// skipFill moves pos past fill octets (not ff) and returns it.
func (d *decoder) skipFill(pos int) int {
	for pos < len(d.data) && d.data[pos] != 0xff {
		pos++
	}
	return pos
}

// slcStripes decodes the stripes of modes 2 and up from pos (after the
// SOP).
//
//   - doc: the shared data of the document (nil: of this page only).
func (d *decoder) slcStripes(pos int, doc *Shared) {
	data, n := d.data, len(d.data)
	var ls []slcLayer // the stripe's, by number
	sh := &shared{store: doc}
	if doc == nil {
		sh.store = &Shared{}
	}
	if sh.store.Items == nil {
		sh.store.Items = map[uint32]*SharedItem{}
	}
	inStripe, first, part := false, true, false
	rows := 0
	d.early = true
	// the stripe so far drawn
	finish := func() {
		if inStripe && rows > 0 {
			drawSLC(ls, d.width, rows, d.res, d.bw, d.grow(rows))
			d.rows += rows
		}
		inStripe = false
	}
stripes:
	for d.rows < d.maxRows && !part {
		pos = d.skipFill(pos)
		if pos+2 > n {
			break
		}
		if data[pos+1] == mEOI {
			// the TN, or EOP
			if pos+4 <= n && data[pos+2] == 0xff && data[pos+3] == mEOI {
				d.early = false
				break
			}
			pos += 2
			continue
		}
		if !isMRC(data, pos) {
			if next, ok := skipSegment(data, pos); ok {
				pos = next
			} else {
				pos++
			}
			continue
		}
		gl, q, ok := segHead(data, pos)
		if !ok {
			break
		}
		id := data[pos+7]
		gend := pos + 2 + gl
		switch {
		case id == idSDMc || id == idSDMd:
			sh.segment(data, q, gend, id)
			pos = gend
			continue
		case id == idSOSt:
			finish()
			// The data of the scopes "stripe" and "layer" is done
			// (B.4), but not the data created after the last layer:
			// that is for this stripe.
			sh.drop(scopeBit(scopeStripe)|scopeBit(scopeLayer), true)
			ls = make([]slcLayer, maxLayer+2)
			inStripe, first, rows = true, true, 0
			pos = gend
			continue
		case id != idSLC || !inStripe:
			pos = gend // (an optional or encoder segment)
			continue
		}
		// a layer: its SLC, the segments up to its EOH, its data
		l := slcLayer{cli: -1}
		number, ok := slcParams(data, gend, q, &d.pc, &l)
		if !ok || number < 1 || number > maxLayer {
			break
		}
		if first {
			// the height of the main mask is that of the stripe
			first = false
			rows = min(l.h, d.maxRows-d.rows)
		}
		pos = gend
		dl, eoh := 0, false
		for !eoh {
			pos = d.skipFill(pos)
			mrc := isMRC(data, pos)
			if mrc && data[pos+7] == idEOH {
				el, eq, ok := segHead(data, pos)
				if !ok || eq+4 > pos+2+el {
					break
				}
				dl = int(get32(data[eq:]))
				pos += 2 + el
				eoh = true
			} else if mrc && (data[pos+7] == idSDMc || data[pos+7] == idSDMd || data[pos+7] == idJB2e || data[pos+7] == idCLIe) {
				// the segments of mode 4 of the layer
				el, eq, ok := segHead(data, pos)
				if !ok {
					break
				}
				ee := pos + 2 + el
				switch data[pos+7] {
				case idJB2e:
					t := eq
					l.t88, _ = coders(data[:ee], &t)
				case idCLIe:
					if eq < ee {
						l.cli = int(data[eq])
					}
				default:
					sh.segment(data, eq, ee, data[pos+7])
				}
				pos = ee
			} else {
				if p := paletteIn(data, pos); p != nil {
					l.palette = p
				}
				next, ok := skipSegment(data, pos)
				if !ok {
					break
				}
				pos = next
			}
		}
		if !eoh {
			break
		}
		if dl > n-pos {
			dl, part = n-pos, true
		}
		if l.coded && rows > 0 {
			ld := data[pos : pos+dl]
			r := d.res
			if l.res > 0 && l.res <= d.res {
				r = l.res
			}
			mw, h := l.w, l.h
			if number == 2 {
				mw, h = d.width, rows
			}
			pw, ph := mw*r/d.res, (h*r+d.res-1)/d.res
			switch {
			case l.image && (l.bit == bitT45Lab || l.bit == bitT45YCC):
				// T.45: colour tags, or a raster of values
				var m *slcLayer
				if number >= 3 && ls[number-1].there {
					m = &ls[number-1]
				}
				if !t45LayerIn(ld, m, d.width, rows, d.res, &l) {
					break stripes
				}
			case l.image:
				ycc := l.bit == bitJPEGYCC || l.bit == bitT43YCC
				if _, ok := imageIn(ld, d.maxRows, ycc, &l.img); !ok {
					break stripes
				}
				if l.res > 0 {
					l.img.dpi = l.res // (the SLC's)
				}
				part = part || l.img.early
			case l.bit == bitJBIG2:
				m := jbig2MaskIn(ld, sh, pw, ph, &l)
				if m < 0 {
					break stripes
				}
				part = part || (m > 0 && number == 2)
			default:
				// the pels of the mask: its width and height at its
				// resolution
				var m int
				if l.bits, l.bw, l.bh, m = maskIn(ld, int(l.bit), pw, ph); m < 0 {
					break stripes
				}
				part = part || (m > 0 && number == 2)
			}
		}
		pos += dl
		sh.done()
		ls[number] = l
	}
	if inStripe && rows > 0 {
		finish()
	}
	// the end of the page: only the data of the scope "global" stays
	// (B.4)
	sh.drop(^scopeBit(scopeGlobal), false)
}

// mode1Stripes decodes the stripes of mode 1 from pos (after the SOP):
// the mask in the first of maskCoders that we have (JBIG, MMR, MR, MH),
// the image layers in YCC if imageCoders tells it.
func (d *decoder) mode1Stripes(pos int, maskCoders, imageCoders uint32) {
	data, n := d.data, len(d.data)
	// the image layers (and the colours of the SOSt) in YCC when the
	// SOP gives YCC coders only
	ycc := imageCoders&imageYCC != 0 && imageCoders&imageLab == 0
	bit := -1
	switch {
	case maskCoders&MaskJBIG != 0:
		bit = bitJBIG
	case maskCoders&MaskMMR != 0:
		bit = bitMMR
	case maskCoders&MaskMR != 0:
		bit = bitMR
	case maskCoders&MaskMH != 0:
		bit = bitMH
	}
	d.early = true
	for d.rows < d.maxRows {
		pos = d.skipFill(pos)
		if pos+2 > n {
			break
		}
		if data[pos+1] == mEOI {
			// the TN, or EOP
			if pos+4 <= n && data[pos+2] == 0xff && data[pos+3] == mEOI {
				d.early = false
				break
			}
			pos += 2
			continue
		}
		if data[pos+1] != app13 {
			pos++
			continue
		}
		gl, q, ok := segHead(data, pos)
		if !ok {
			break
		}
		gend := pos + 2 + gl
		if !isMRC(data, pos) || data[pos+7] != idSOSt {
			pos = gend // (an optional segment, skipped)
			continue
		}
		// a stripe: its SOSt
		typ, ok := coders(data[:gend], &q)
		if !ok || q+6+16+8 > gend {
			break
		}
		bgc, fgc := [3]byte(data[q:q+3]), [3]byte(data[q+3:q+6])
		baseIn(&d.pc, ycc, bgc[:])
		baseIn(&d.pc, ycc, fgc[:])
		bgo := [2]uint32{get32(data[q+6:]), get32(data[q+10:])}
		fgo := [2]uint32{get32(data[q+14:]), get32(data[q+18:])}
		sh, ml := int(get32(data[q+22:])), int(get32(data[q+26:]))
		pos = gend
		sh = min(sh, d.maxRows-d.rows)
		if sh == 0 {
			continue
		}
		// the mask
		var mask []byte
		part := false
		if typ&0x02 != 0 {
			if ml > n-pos {
				ml, part = n-pos, true
			}
			bits, bw, _, m := maskIn(data[pos:pos+ml], bit, d.width, sh)
			if m < 0 || bw != d.width {
				break
			}
			mask = make([]byte, d.width*sh)
			copy(mask, bits)
			part = part || m > 0
			pos += ml
		}
		// the background, the foreground
		var bg, fg layer
		if typ&0x01 != 0 {
			used, ok := imageIn(data[pos:], d.maxRows, ycc, &bg)
			if !ok {
				break
			}
			pos += used
			part = part || bg.early
		}
		if typ&0x04 != 0 {
			used, ok := imageIn(data[pos:], d.maxRows, ycc, &fg)
			if !ok {
				break
			}
			pos += used
			part = part || fg.early
		}
		// drawn
		fixed := b2u(typ&0x02 == 0 && typ&0x04 != 0)
		out := d.grow(sh)
		for y := range sh {
			for x := range d.width {
				m := fixed
				if mask != nil {
					m = mask[y*d.width+x]
				}
				var c []byte
				switch {
				case d.bw && m != 0:
					c = labBlack[:]
				case d.bw:
					c = labWhite[:]
				case m != 0:
					if c = layerAt(&fg, x, y, fgo, d.res); c == nil {
						c = fgc[:]
					}
				default:
					if c = layerAt(&bg, x, y, bgo, d.res); c == nil {
						c = bgc[:]
					}
				}
				copy(out[(y*d.width+x)*3:(y*d.width+x)*3+3], c)
			}
		}
		d.rows += sh
		if part {
			break
		}
	}
}

// Decode decodes an MRC page (modes 1 to 4; the coders of Tables 1 and 2,
// the image layers in CIELAB or YCC, JBIG2 masks and colour tags) to
// an image of at most maxRows lines: grey if all of it is, else sRGB. It
// returns the image, and 0 when it is whole, 1 when it ended early (the
// stripes so far), -1 when it is not MRC.
//
//   - bw: MRCbw (T.4 H.5.5): the odd (image) layers are ignored, the
//     pels of the masks black and the others white.
//   - doc: the shared data of the pages of the document before (nil:
//     none); after the page it keeps the global shared data.
func Decode(data []byte, maxRows int, bw bool, doc *Shared) (*Image, int) {
	if len(data) < 4 || data[0] != 0xff || data[1] != mSOI || data[2] != 0xff || data[3] != app13 {
		return nil, -1
	}
	// the SOP
	sl, p, ok := segHead(data, 2)
	if !ok || !bytes.Equal(data[6:9], []byte("MRC")) || data[9] != idSOP {
		return nil, -1
	}
	end := 2 + 2 + sl
	if p+2 > end {
		return nil, -1
	}
	mode := int(data[p+1])
	if mode < 1 || mode > 4 {
		return nil, -1
	}
	p += 2
	maskCoders, ok1 := coders(data[:end], &p)
	imageCoders, ok2 := coders(data[:end], &p)
	if !ok1 || !ok2 || p+6 > end {
		return nil, -1
	}
	res, width := int(int16(get16(data[p:]))), int(get32(data[p+2:]))
	if res <= 0 || width == 0 || width > maxWidth {
		return nil, -1
	}
	d := &decoder{data: data, width: width, res: res, maxRows: maxRows, bw: bw, pc: omsIn(data, end), early: true}
	if mode == 1 {
		d.mode1Stripes(end, maskCoders, imageCoders)
	} else {
		d.slcStripes(end, doc)
	}
	img := &Image{Width: width, DPI: res}
	if d.rows == 0 {
		if d.early {
			return img, -1
		}
		return img, 0
	}
	img.Height = d.rows
	n := width * d.rows
	grey := true
	for i := 0; i < n && grey; i++ {
		grey = d.lab[i*3+1] == 0x80 && d.lab[i*3+2] == 0x60
	}
	if grey {
		l := make([]byte, n)
		for i := range l {
			l[i] = d.lab[i*3]
		}
		img.Comps, img.Pix = 1, make([]byte, n)
		t42.LToGrey(l, img.Pix)
	} else {
		img.Comps, img.Pix = 3, make([]byte, n*3)
		t42.LabToRGB(d.lab[:n*3], img.Pix)
	}
	if d.early {
		return img, 1
	}
	return img, 0
}
