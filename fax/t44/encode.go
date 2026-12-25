// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t44

import (
	"cmp"
	"slices"

	"github.com/D-Modem/dmodem-go/fax/jbig"
	"github.com/D-Modem/dmodem-go/fax/jbig2"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t42"
	"github.com/D-Modem/dmodem-go/fax/t45"
)

// encLayer is a layer of a stripe as the encoder makes it.
type encLayer struct {
	number int
	coded  bool
	image  bool // a coder of Table 2 (else of Table 1)
	bit    int  // the bit number of the coder
	res    int
	off    [2]uint32
	w, h   int // in mask pels
	base   [3]byte
	extra  []byte // mode 4: segments after the SLC
	data   []byte
}

// layerColour returns the mean of the pels of a stripe (rows y0 to
// y0+h) where the mask is sel, and whether all are within flat of it
// (max: the furthest, else on average). ok is false when there are
// none.
func layerColour(img *Image, mask []byte, y0, h int, sel byte, flat int, worst bool) (mean [3]byte, isFlat, ok bool) {
	nc := img.Comps
	var sum [3]uint64
	n := uint64(0)
	a, b := y0*img.Width, (y0+h)*img.Width
	for i := a; i < b; i++ {
		if mask[i] == sel {
			for c := range nc {
				sum[c] += uint64(img.Pix[i*nc+c])
			}
			n++
		}
	}
	if n == 0 {
		return mean, false, false
	}
	for c := range nc {
		mean[c] = byte((sum[c] + n/2) / n)
	}
	var dev [3]uint64
	far := 0
	for i := a; i < b; i++ {
		if mask[i] == sel {
			for c := range nc {
				d := int(img.Pix[i*nc+c]) - int(mean[c])
				d = max(d, -d)
				dev[c] += uint64(d)
				far = max(far, d)
			}
		}
	}
	if worst {
		isFlat = far <= flat
	} else {
		f := uint64(flat) * n
		isFlat = dev[0] <= f && dev[1] <= f && dev[2] <= f
	}
	return mean, isFlat, true
}

// imageLayer appends an image layer of the stripe in JPEG: its pels
// where the mask is sel (all, sel 2), f by f of them averaged, the
// others filled from the left (or above, or the mean).
//
//   - mean: the fill when there is nothing to the left or above.
//   - dpi: the resolution in the JPEG.
func imageLayer(img *Image, mask []byte, y0, h int, sel byte, f int, mean []byte, opt *Options, dpi int, out []byte) []byte {
	nc := img.Comps
	lw, lh := (img.Width+f-1)/f, (h+f-1)/f
	s := make([]byte, lw*lh*nc)
	have := make([]bool, lw*lh)
	for ly := range lh {
		for lx := range lw {
			var sum [3]int
			n := 0
			for y := ly * f; y < min(h, ly*f+f); y++ {
				for x := lx * f; x < min(img.Width, lx*f+f); x++ {
					i := (y0+y)*img.Width + x
					if sel != 2 && mask[i] != sel {
						continue
					}
					for c := range nc {
						sum[c] += int(img.Pix[i*nc+c])
					}
					n++
				}
			}
			if o := ly*lw + lx; n > 0 {
				have[o] = true
				for c := range nc {
					s[o*nc+c] = byte((sum[c] + n/2) / n)
				}
			}
		}
	}
	for ly := range lh {
		for lx := range lw {
			o := ly*lw + lx
			if have[o] {
				continue
			}
			from := mean
			if lx > 0 && have[o-1] {
				from = s[(o-1)*nc:]
			} else if ly > 0 && have[o-lw] {
				from = s[(o-lw)*nc:]
			}
			copy(s[o*nc:(o+1)*nc], from)
			have[o] = true
		}
	}
	j := &t42.Image{Width: lw, Height: lh, Comps: nc, Colour: t42.DefaultColour()}
	n := lw * lh
	switch {
	case opt.YCC:
		// Table 2 bit 3: the samples in ITU-YCC
		j.Colour = yccColour()
		t42.ImageFromRGB(j, s)
	case customLab(opt):
		// G3FAX1 and G3FAX2: the samples in the gamut and the
		// illuminant of opt
		lab := make([]byte, n*3)
		toLab(s, nc, lab, n)
		j.Colour = labColour(opt)
		o := make([]byte, len(s))
		labToCustom(opt, lab, nc, o, n)
		j.Pix = widen(o)
	default:
		o := make([]byte, len(s))
		if nc == 3 {
			t42.RGBToLab(s, o)
		} else {
			t42.GreyToL(s, o)
		}
		j.Pix = widen(o)
	}
	jo := t42.DefaultOptions()
	jo.Quality, jo.DPI = opt.Quality, dpi
	return append(out, t42.Encode(j, jo)...)
}

// widen returns octets as 16-bit samples.
func widen(b []byte) []uint16 {
	w := make([]uint16, len(b))
	for i, v := range b {
		w[i] = uint16(v)
	}
	return w
}

// codeBitmap appends a bitmap coded as Table 1 bit coder (bitMH, else
// bitJBIG).
//
//   - m: a pel an octet, 0 or 1, stride octets a row.
//   - x0, y0, w, h: the pels to code.
func codeBitmap(m []byte, stride, x0, y0, w, h, coder int, out []byte) []byte {
	p := t4.NewPage(w, true)
	row := make([]byte, t4.Stride(w))
	for y := range h {
		clear(row)
		r := m[(y0+y)*stride+x0:]
		for x := range w {
			if r[x] != 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		p.AddRow(row)
	}
	if coder == bitMH {
		// EOLs and RTC, the bits from the top of the first octet
		var b t4.Bits
		p.EncodeMH(&b, 0, false, true)
		return append(out, b.Bytes()...)
	}
	return append(out, jbig.EncodePage(p, jbig.T85())...)
}

// textColours finds the colours of the mask pels of a stripe (mode 3): a
// pel near the mean of a colour (colourNear) is in it, else in a new
// colour. It returns the number of colours (the most pels first), the
// colour of each mask pel of the stripe (0xff for the other pels), and
// the sRGB or grey means. The number is 0 when there are more than
// maxTextColours, or a colour is not flat (fgFlat).
func textColours(img *Image, mask []byte, y0, h int) (int, []byte, [maxTextColours][3]byte) {
	nc := img.Comps
	a, n := y0*img.Width, h*img.Width
	var sum [maxTextColours][3]uint64
	var cnt [maxTextColours]uint64
	var means [maxTextColours][3]byte
	k := 0
	id := make([]byte, n)
	for i := range id {
		id[i] = 0xff
	}
	for i := range n {
		if mask[a+i] == 0 {
			continue
		}
		s := img.Pix[(a+i)*nc:]
		best, bd := -1, 0
		for c := range k {
			d := 0
			for j := range nc {
				v := int(s[j]) - int((sum[c][j]+cnt[c]/2)/cnt[c])
				d += max(v, -v)
			}
			if best < 0 || d < bd {
				best, bd = c, d
			}
		}
		if best < 0 || bd > colourNear {
			if k == maxTextColours {
				return 0, nil, means
			}
			best = k
			k++
		}
		for j := range nc {
			sum[best][j] += uint64(s[j])
		}
		cnt[best]++
		id[i] = byte(best)
	}
	// the most pels first
	order := make([]int, k)
	var rank [maxTextColours]int
	for c := range order {
		order[c] = c
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(cnt[y], cnt[x]) })
	for c, o := range order {
		rank[o] = c
		for j := range nc {
			means[c][j] = byte((sum[o][j] + cnt[o]/2) / cnt[o])
		}
	}
	var dev [maxTextColours][3]uint64
	for i := range n {
		if id[i] == 0xff {
			continue
		}
		c := rank[id[i]]
		id[i] = byte(c)
		for j := range nc {
			d := int(img.Pix[(a+i)*nc+j]) - int(means[c][j])
			dev[c][j] += uint64(max(d, -d))
		}
	}
	for c := range k {
		for j := range nc {
			if dev[c][j] > fgFlat*cnt[order[c]] {
				return 0, nil, means
			}
		}
	}
	return k, id, means
}

// putSOP appends the SOP of mode 1, or of modes 2 and up.
func putSOP(out []byte, mode, coder, res, w int) []byte {
	out = segment(append(out, 0xff, mSOI), 2+4+6+4, idSOP)
	v := byte(mrcVersionA)
	if mode == 1 {
		v = mrcVersion
	}
	out = append(out, v, byte(mode), byte(coder), ImageJPEG)
	out = put32(put16(out, uint32(res)), uint32(w))
	return append(out, 0xff, mEOI) // the termination number
}

// putStripeMode1 appends a stripe in mode 1: the SOSt (the layers with
// coded data, the colours of the background and the foreground, no
// offsets), the mask, the background, the foreground; the colours in
// YCC (ycc) or CIELAB.
func putStripeMode1(out []byte, ls []encLayer, rows int, ycc bool) []byte {
	white, black := labWhite, labBlack
	if ycc {
		white, black = yccWhite, yccBlack
	}
	var l1, l2, l3 *encLayer
	for i := range ls {
		switch ls[i].number {
		case 1:
			l1 = &ls[i]
		case 2:
			l2 = &ls[i]
		default:
			l3 = &ls[i]
		}
	}
	typ := byte(0)
	for k, l := range []*encLayer{l1, l2, l3} {
		if l != nil && l.coded {
			typ |= 1 << k
		}
	}
	out = append(segment(out, 2+4+1+3+3+8+8+4+4, idSOSt), typ)
	bg, fg := white, black
	if l1 != nil {
		bg = l1.base
	}
	if l3 != nil {
		fg = l3.base
	}
	out = append(append(out, bg[:]...), fg[:]...)
	for range 4 {
		out = put32(out, 0) // the offsets
	}
	out = put32(out, uint32(rows))
	ml := 0
	if l2 != nil && l2.coded {
		ml = len(l2.data)
	}
	out = put32(out, uint32(ml))
	for _, l := range []*encLayer{l2, l1, l3} {
		if l != nil && l.coded {
			out = append(out, l.data...)
		}
	}
	return out
}

// putStripeSLC appends a stripe in modes 2 and up: the SOSt (the layers
// there), then the SLC, EOH and coded data of each layer: the main mask,
// the background, the foreground, the others in their order.
func putStripeSLC(out []byte, ls []encLayer) []byte {
	ls = slices.Clone(ls)
	key := func(n int) int {
		switch n {
		case 2:
			return 0
		case 1:
			return 1
		}
		return n
	}
	slices.SortStableFunc(ls, func(a, b encLayer) int { return cmp.Compare(key(a.number), key(b.number)) })
	typ := uint32(0)
	for _, l := range ls {
		typ |= 1 << (l.number - 1)
	}
	t := putCoders(nil, typ)
	out = append(segment(out, 2+4+len(t), idSOSt), t...)
	for _, l := range ls {
		c1 := byte(0)
		if l.coded {
			c1 |= 0x01
		}
		if l.image {
			c1 |= 0x02
		}
		out = append(segment(out, slcLen, idSLC), byte(l.number), c1, byte(l.bit))
		out = put32(put32(put16(out, uint32(l.res)), uint32(l.w)), uint32(l.h))
		out = append(out, l.base[:]...)
		out = put32(put32(out, l.off[0]), l.off[1])
		out = append(out, l.extra...)
		out = put32(segment(out, eohLen, idEOH), uint32(len(l.data)))
		out = append(out, l.data...)
	}
	return out
}

// putOMS appends the OMSgl (9.2.2.1) and OMSi (9.2.2.2) segments of a
// CIELAB that is not the default: each one only when it is not the
// default.
func putOMS(out []byte, opt *Options) []byte {
	if opt.Gamut != t42.DefaultGamut() {
		out = segment(out, 2+4+12, idOMSgl)
		for i := range 3 {
			out = put16(put16(out, uint32(uint16(opt.Gamut.Offset[i]))), uint32(uint16(opt.Gamut.Range[i])))
		}
	}
	if opt.Illuminant != t42.D50 {
		out = put32(segment(out, 2+4+4, idOMSi), opt.Illuminant)
	}
	return out
}

// putSDMc appends an SDMc segment of mode 4 (B.6.4.1) that creates the
// shared data d with the ID sid, for the page (scope 1). It uses the
// optional 4-octet length when 2 octets are not sufficient.
func putSDMc(out []byte, sid uint32, d []byte) []byte {
	n := 2 + 4 + 4 + 1 + len(d)
	if n <= 0xffff {
		out = segment(out, n, idSDMc)
	} else {
		out = put32(segment(out, 0, idSDMc), uint32(n+4))
	}
	out = append(put32(out, sid), scopePage)
	return append(out, d...)
}

// putSDMd appends an SDMd segment of mode 4 (B.6.4.2) with the
// disposition disp (bit 0 use, bit 1 forget) of the shared data sid.
func putSDMd(out []byte, disp byte, sid uint32) []byte {
	out = append(segment(out, 2+4+1+2+4, idSDMd), disp)
	return put32(put16(out, 1), sid)
}

// putJB2e appends a JB2e segment of mode 4 (B.6.3) with the T88Options
// bits opts.
func putJB2e(out []byte, opts uint32) []byte {
	t := putCoders(nil, opts)
	return append(segment(out, 2+4+len(t), idJB2e), t...)
}

// putCLIe appends a CLIe segment of mode 4 (B.6.5.1) with the colour
// interpreter cli.
func putCLIe(out []byte, cli byte) []byte {
	return append(segment(out, 2+4+1, idCLIe), cli)
}

// maskBitmap returns the rows y0 to y0+rows of the mask (w pels a row)
// as a JBIG2 bitmap.
func maskBitmap(mask []byte, w, y0, rows int) *jbig2.Bitmap {
	bm := jbig2.NewBitmap(w, rows, 0)
	copy(bm.Px, mask[y0*w:(y0+rows)*w])
	return bm
}

// tagColours returns the colour tags of mode 4 (B.5.2) for the symbol
// instances ins of the stripe from row y0 (rows lines): for each one the
// mean colour of the image under its black pels that are also in the
// mask of the page (with lossy symbol matching, a symbol can have pels
// outside the text), as T.45 CIELAB values (one component, L, for grey),
// or with ycc as YCC values (grey: Y). A value is the one before it when
// its mean is within colourSame of that one, which makes the runs
// longer. ok is false when an instance is not of one colour (fgFlat).
func tagColours(img *Image, mask []byte, y0, rows int, ins []jbig2.Instance, ycc bool) (v *t45.Values, ok bool) {
	nc := 1
	if img.Comps == 3 {
		nc = 3
	}
	v = &t45.Values{NComp: nc, CompLen: 1}
	var last [3]byte
	have := false
	for _, s := range ins {
		// each calls f with the samples of each pel of the instance
		each := func(f func(p []byte)) {
			for y := range s.Bm.H {
				for x := range s.Bm.W {
					px, py := s.X+x, s.Y+y
					if s.Bm.At(x, y) == 0 || px < 0 || py < 0 || px >= img.Width || py >= rows {
						continue
					}
					if i := (y0+py)*img.Width + px; mask[i] != 0 {
						f(img.Pix[i*nc : i*nc+nc])
					}
				}
			}
		}
		var sum [3]uint64
		cnt := uint64(0)
		each(func(p []byte) {
			for k := range nc {
				sum[k] += uint64(p[k])
			}
			cnt++
		})
		var mean [3]byte
		switch {
		case cnt > 0:
			for k := range nc {
				mean[k] = byte((sum[k] + cnt/2) / cnt)
			}
			var dev [3]uint64
			each(func(p []byte) {
				for k := range nc {
					dev[k] += uint64(abs(int(p[k]) - int(mean[k])))
				}
			})
			for k := range nc {
				if dev[k] > fgFlat*cnt {
					return nil, false
				}
			}
		case have:
			mean = last
		}
		same := have
		for k := 0; k < nc && same; k++ {
			same = abs(int(mean[k])-int(last[k])) <= colourSame
		}
		if !same {
			last, have = mean, true
		}
		lab := labOf(last[:], nc, ycc, nil)
		for k := range nc {
			v.Vals = append(v.Vals, uint32(lab[k]))
		}
	}
	return v, true
}

// jbig2Coder is the JBIG2 coding of the masks of a page in mode 4.
type jbig2Coder struct {
	mask []byte
	w    int
	o    jbig2.EncOptions
	opt  *Options
	dict *jbig2.Dict
}

// newJBIG2Coder returns the coder of the masks of mode 4 (T.89 profiles 1
// and 2), and appends to out an SDMc with the symbols of two or more
// stripes (of sh rows), in a dictionary that the stripes share (B.6.4).
func newJBIG2Coder(mask []byte, w, h, sh, res int, opt *Options, out []byte) (*jbig2Coder, []byte) {
	xres := uint32((res*10000 + 127) / 254)
	c := &jbig2Coder{mask: mask, w: w, opt: opt, o: jbig2.EncOptions{
		Huffman: true, Text: true, XRes: xres, YRes: xres,
		Lossy: opt.JBIG2&JBIG2Match != 0, Match: opt.JBIG2Limit,
	}}
	if opt.JBIG2&JBIG2Refine != 0 {
		c.o.Refine = 1
	}
	var pages []*jbig2.Bitmap
	for y0 := 0; y0 < h; y0 += sh {
		pages = append(pages, maskBitmap(mask, w, y0, min(sh, h-y0)))
	}
	if len(pages) >= 2 {
		if dict, sd, ok := jbig2.EncodeDict(pages, true); ok && len(dict.Syms) > 0 {
			out = putSDMc(out, opt.SharedID, sd)
			c.dict, c.o.Dict = dict, dict
		}
	}
	return c, out
}

// stripe codes the mask of the rows y0 to y0+rows into l (with halftone
// regions for its dithered areas, if asked), with its SDMd. It returns
// the symbol instances, and true when the mask has text regions only
// (colour tags can follow).
func (c *jbig2Coder) stripe(y0, rows int, l *encLayer) ([]jbig2.Instance, bool) {
	bm := maskBitmap(c.mask, c.w, y0, rows)
	o := c.o
	if c.opt.JBIG2&JBIG2Halftone != 0 {
		o.HalftoneAreas = jbig2.FindHalftone(bm, 4)
	}
	var ins []jbig2.Instance
	l.data, ins, _ = jbig2.Encode(bm, &o)
	if c.dict != nil {
		l.extra = putSDMd(l.extra, 1, c.opt.SharedID)
	}
	return ins, len(o.HalftoneAreas) == 0
}

// jb2e appends the JB2e of a mask to l: T.89 profiles 1 and 2, or only 2
// with halftone regions (or refinement, which no profile of 1 to 3 has);
// with tags, bit 6 (colour tags follow).
func (c *jbig2Coder) jb2e(l *encLayer, textOnly, tags bool) {
	opts := uint32(0x03)
	if !textOnly || c.o.Refine != 0 {
		opts = 0x02
	}
	if tags {
		opts |= t88Tags
	}
	l.extra = putJB2e(l.extra, opts)
}

// Worth tells that the page has a mask of at least 0.1% of its pels:
// text or lines over the rest.
func Worth(img *Image) bool {
	if img.Width == 0 || img.Height == 0 || (img.Comps != 1 && img.Comps != 3) {
		return false
	}
	n := 0
	mask := findMask(img)
	for _, m := range mask {
		n += int(m)
	}
	return n*1000 >= len(mask)
}

// Encode returns the page (at img.DPI, its width that of the mask) as
// MRC in opt.Mode: SOP, its stripes (mode 1: SOSt, the mask, background,
// foreground; modes 2 and up: SOSt, then an SLC, EOH and the coded data
// for each layer), EOP. With opt.YCC the image layers are in YCC; mode 1
// with no coded image layer is in CIELAB (its SOP then has no image
// coder that tells YCC). Mode 4 adds an SDMc before the stripes, and an
// SDMd, JB2e or CLIe between the SLC and the EOH of a layer.
func Encode(img *Image, opt Options) []byte {
	w, h := img.Width, img.Height
	nc := 1
	if img.Comps == 3 {
		nc = 3
	}
	mode := opt.Mode
	if mode < 1 || mode > 4 {
		mode = 1
	}
	coder, bit := MaskJBIG, bitJBIG
	switch {
	case mode == 4:
		coder, bit = MaskJBIG2, bitJBIG2
	case opt.MaskCoder == MaskMH:
		coder, bit = MaskMH, bitMH
	}
	res := img.DPI
	if res <= 0 {
		res = 200
	}
	ycc := opt.YCC
	ibit := bitJPEGLab // the images'
	if ycc {
		ibit = bitJPEGYCC
	}
	// white and black in the colour of the base colours
	white, black := labWhite, labBlack
	switch {
	case customLab(&opt):
		white = labOf([]byte{255, 255, 255}, 3, false, &opt)
		black = labOf([]byte{0, 0, 0}, 3, false, &opt)
	case ycc:
		white, black = yccWhite, yccBlack
	}
	idpi := res
	if opt.ImageDPI > 0 && opt.ImageDPI <= res && res%opt.ImageDPI == 0 {
		idpi = opt.ImageDPI
	}
	f := res / idpi
	var mask []byte
	if opt.BW {
		mask = bwMask(img)
	} else {
		mask = findMask(img)
	}
	out := putSOP(nil, mode, coder, res, w)
	if customLab(&opt) && !opt.BW {
		out = putOMS(out, &opt)
	}
	sh := opt.Stripe
	if sh <= 0 {
		sh = 256
	}
	anyMask := false
	imageCoders := uint32(0)
	var jc *jbig2Coder
	if mode == 4 {
		jc, out = newJBIG2Coder(mask, w, h, sh, res, &opt, out)
	}
	for y0 := 0; y0 < h; y0 += sh {
		rows := min(sh, h-y0)
		if opt.BW {
			// MRCbw: the mask (layer 2) alone, its pels black on
			// white (T.4 H.5.5)
			l2 := encLayer{number: 2, coded: true, bit: bit, res: res, w: w, h: rows}
			if jc != nil {
				_, textOnly := jc.stripe(y0, rows, &l2)
				jc.jb2e(&l2, textOnly, false)
			} else {
				l2.data = codeBitmap(mask, w, 0, y0, w, rows, bit, nil)
			}
			if mode == 1 {
				out = putStripeMode1(out, []encLayer{l2}, rows, false)
			} else {
				out = putStripeSLC(out, []encLayer{l2})
			}
			anyMask = true
			continue
		}
		fgm, fgFlatOK, anyFG := layerColour(img, mask, y0, rows, 1, fgFlat, false)
		bgm, bgFlatOK, anyBG := layerColour(img, mask, y0, rows, 0, bgFlat, true)
		if !anyFG {
			fgFlatOK = true
		}
		if !anyBG {
			bgm, bgFlatOK = [3]byte{255, 255, 255}, true
		}
		// the layers: 1 the background, 2 the main mask, 3 the
		// foreground, and in mode 3 more pairs for text colours
		ls := []encLayer{
			{number: 1, image: true, bit: ibit},
			{number: 2},
			{number: 3, image: true, bit: ibit},
		}
		for i := range ls {
			ls[i].res, ls[i].w, ls[i].h = res, w, rows
		}
		l1, l2, l3 := &ls[0], &ls[1], &ls[2]
		l1.base, l3.base = white, black
		if anyBG {
			l1.base = labOf(bgm[:], nc, ycc, &opt)
		}
		if anyFG {
			l3.base = labOf(fgm[:], nc, ycc, &opt)
		}
		var more []encLayer
		if !anyFG && !bgFlatOK {
			// no text: the background alone, at full resolution
			l1.coded = true
			l1.data = imageLayer(img, mask, y0, rows, 2, 1, bgm[:], &opt, res, nil)
			l3.number = 0 // (no foreground)
		} else {
			k := 0
			var id []byte
			var means [maxTextColours][3]byte
			if mode == 3 && anyFG && !fgFlatOK {
				k, id, means = textColours(img, mask, y0, rows)
			}
			l2.coded, l2.bit = true, bit
			if k >= 2 {
				// a mask and a colour for each text colour: the
				// first in the main mask and the foreground
				m := make([]byte, len(id))
				for i, v := range id {
					m[i] = b2u(v == 0)
				}
				l2.data = codeBitmap(m, w, 0, 0, w, rows, bit, nil)
				l3.base = labOf(means[0][:], nc, ycc, &opt)
				for c := 1; c < k; c++ {
					x0, y1, x1, y2 := w, rows, 0, 0
					for y := range rows {
						for x := range w {
							if id[y*w+x] == byte(c) {
								x0, x1 = min(x0, x), max(x1, x)
								y1, y2 = min(y1, y), max(y2, y)
							}
						}
					}
					for i, v := range id {
						m[i] = b2u(v == byte(c))
					}
					lm := encLayer{number: 2*c + 2, coded: true, bit: bit, res: res,
						off: [2]uint32{uint32(x0), uint32(y1)}, w: x1 - x0 + 1, h: y2 - y1 + 1}
					lm.data = codeBitmap(m, w, x0, y1, lm.w, lm.h, bit, nil)
					li := encLayer{number: lm.number + 1, image: true, bit: ibit, res: res, w: w, h: rows,
						base: labOf(means[c][:], nc, ycc, &opt)}
					more = append(more, lm, li)
				}
			} else if jc != nil {
				// a JBIG2 mask, and for text of flat colours a
				// foreground of colour tags (B.5.2)
				ins, textOnly := jc.stripe(y0, rows, l2)
				var tags *t45.Values
				tagged := textOnly && anyFG && !fgFlatOK && len(ins) > 0
				if tagged {
					tags, tagged = tagColours(img, mask, y0, rows, ins, ycc)
				}
				jc.jb2e(l2, textOnly, tagged)
				switch {
				case tagged:
					l3.coded, l3.bit, l3.res, l3.w, l3.h = true, bitT45Lab, 0, 0, 0
					cli := byte(cliLab8)
					if ycc {
						l3.bit, cli = bitT45YCC, cliYCC8
					}
					l3.extra = putCLIe(l3.extra, cli)
					l3.data = t45.Encode(tags, nil)
				case anyFG && !fgFlatOK:
					l3.coded, l3.res = true, idpi
					l3.data = imageLayer(img, mask, y0, rows, 1, f, fgm[:], &opt, idpi, nil)
				}
			} else {
				l2.data = codeBitmap(mask, w, 0, y0, w, rows, bit, nil)
				if anyFG && !fgFlatOK {
					l3.coded, l3.res = true, idpi
					l3.data = imageLayer(img, mask, y0, rows, 1, f, fgm[:], &opt, idpi, nil)
				}
			}
			if anyBG && !bgFlatOK {
				l1.coded, l1.res = true, idpi
				l1.data = imageLayer(img, mask, y0, rows, 0, f, bgm[:], &opt, idpi, nil)
			}
		}
		if l3.number == 0 {
			ls = ls[:2]
		}
		ls = append(ls, more...)
		if mode == 1 {
			out = putStripeMode1(out, ls, rows, ycc)
		} else {
			out = putStripeSLC(out, ls)
		}
		for _, l := range ls {
			anyMask = anyMask || (l.coded && !l.image)
			if l.coded && l.image {
				imageCoders |= 1 << l.bit
			}
		}
	}
	if mode == 1 && ycc && imageCoders == 0 {
		// The image coder of the SOP is 0, which cannot tell YCC:
		// the colours of the SOSt in CIELAB (there is no image to
		// code).
		opt.YCC = false
		return Encode(img, opt)
	}
	// The coders of the SOP: those that the stripes use, 0 for a layer
	// that no stripe codes (T.44 9.2.1).
	if !anyMask {
		out[sopMaskCoder] = 0
	}
	out[sopMaskCoder+1] = byte(imageCoders)
	if jc != nil && jc.dict != nil {
		out = putSDMd(out, 2, opt.SharedID) // forget it
	}
	return append(out, 0xff, mEOI, 0xff, mEOI)
}

// b2u returns 1 for true, else 0.
func b2u(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// abs returns the absolute value of v.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
