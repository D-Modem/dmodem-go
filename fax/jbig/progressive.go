// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig

import "bytes"

// bitmap is one plane of one resolution layer, a byte a pixel (0 or 1),
// each line after the other.
type bitmap struct {
	w, h int
	px   []byte
}

// newBitmap returns a bitmap of w by h pixels, all background.
func newBitmap(w, h int) *bitmap { return &bitmap{w, h, make([]byte, w*h)} }

// row returns line y.
func (b *bitmap) row(y int) []byte { return b.px[y*b.w : (y+1)*b.w] }

// view reads a bitmap with the edge rules of T.82 6.1.2: background
// left, right and above line top; line last copied below it.
type view struct {
	b         *bitmap
	top, last int
}

// at returns pixel (x, y).
func (v *view) at(x, y int) int {
	if x < 0 || x >= v.b.w || y < v.top {
		return 0
	}
	y = min(y, v.last)
	if y < 0 {
		return 0
	}
	return int(v.b.px[y*v.b.w+x])
}

// rrBit returns bit idx of Table 17: the low resolution pixel.
func rrBit(idx int) int { return int(RRTable[idx>>3]>>(7-idx&7)) & 1 }

// dpEntry returns entry e of a DPTABLE: 0, 1, or 2 (no prediction; 3
// is read as 2).
func dpEntry(t []byte, e int) int { return min(int(t[e>>2]>>(6-2*(e&3)))&3, 2) }

// reduce returns the low resolution image of hi (T.82 6.3, Figure 4 and
// Table 17).
func reduce(hi *bitmap) *bitmap {
	lo := newBitmap((hi.w+1)/2, (hi.h+1)/2)
	h, l := view{hi, 0, hi.h - 1}, view{lo, 0, lo.h - 1}
	for j := range lo.h {
		y := 2 * j
		for i := range lo.w {
			x := 2 * i
			idx := h.at(x+1, y+1) | h.at(x, y+1)<<1 | h.at(x-1, y+1)<<2 |
				h.at(x+1, y)<<3 | h.at(x, y)<<4 | h.at(x-1, y)<<5 |
				h.at(x+1, y-1)<<6 | h.at(x, y-1)<<7 | h.at(x-1, y-1)<<8 |
				l.at(i-1, j)<<9 | l.at(i, j-1)<<10 | l.at(i-1, j-1)<<11
			lo.px[j*lo.w+i] = byte(rrBit(idx))
		}
	}
	return lo
}

// lowCx returns the context of a lowest-layer pixel, as tmpl() (Figures
// 14 and 15).
//
//   - two: the two line template.
//   - tx: the lag of the AT pixel (0: its default place).
func (v *view) lowCx(x, y int, two bool, tx int) int {
	a := v.at(x+2, y-1)
	if tx != 0 {
		a = v.at(x-tx, y)
	}
	if two {
		return v.at(x-3, y-1)<<9 | v.at(x-2, y-1)<<8 | v.at(x-1, y-1)<<7 |
			v.at(x, y-1)<<6 | v.at(x+1, y-1)<<5 | a<<4 | v.at(x-4, y)<<3 |
			v.at(x-3, y)<<2 | v.at(x-2, y)<<1 | v.at(x-1, y)
	}
	return v.at(x-1, y-2)<<9 | v.at(x, y-2)<<8 | v.at(x+1, y-2)<<7 |
		v.at(x-2, y-1)<<6 | v.at(x-1, y-1)<<5 | v.at(x, y-1)<<4 |
		v.at(x+1, y-1)<<3 | a<<2 | v.at(x-2, y)<<1 | v.at(x-1, y)
}

// diffCx returns the context of a differential-layer pixel (Figure 16):
// the phase in bits 10 and 11, six high resolution pixels (the AT pixel
// in bit 8), then four low resolution pixels.
//
//   - h, l: the high and low resolution layers.
//   - tx: the lag of the AT pixel (0: its default place).
func diffCx(h, l *view, x, y, tx int) int {
	i, j := x>>1, y>>1
	i0 := i - 1
	if x&1 != 0 {
		i0 = i
	}
	a := h.at(x-1, y-1)
	if tx != 0 {
		a = h.at(x-tx, y)
	}
	return ((y&1)<<1|x&1)<<10 | h.at(x, y-2)<<9 | a<<8 |
		h.at(x, y-1)<<7 | h.at(x+1, y-1)<<6 | h.at(x-2, y)<<5 |
		h.at(x-1, y)<<4 | l.at(i0, j)<<3 | l.at(i0+1, j)<<2 |
		l.at(i0, j+1)<<1 | l.at(i0+1, j+1)
}

// The DP table of each phase: where it starts, and the reference
// pixels it uses.
var (
	dpBase = [4]int{0, 256, 768, 2816}
	dpBits = [4]int{8, 9, 11, 12}
)

// dpValue returns DPVALUE for pixel (x, y) (6.6): the table entry that
// the reference pixels of Figure 13 select for its phase.
//
//   - t: the DP table.
//   - h, l: the high and low resolution layers.
func dpValue(t []byte, h, l *view, x, y int) int {
	i, j := x>>1, y>>1
	hx, hy := 2*i, 2*j
	p := l.at(i-1, j-1) | l.at(i, j-1)<<1 | l.at(i-1, j)<<2 | l.at(i, j)<<3 |
		h.at(hx-1, hy-1)<<4 | h.at(hx, hy-1)<<5 | h.at(hx+1, hy-1)<<6 |
		h.at(hx-1, hy)<<7 | h.at(hx, hy)<<8 | h.at(hx+1, hy)<<9 |
		h.at(hx-1, hy+1)<<10 | h.at(hx, hy+1)<<11
	ph := (y&1)<<1 | x&1
	return dpEntry(t, dpBase[ph]+p&(1<<dpBits[ph]-1))
}

// tpColour returns the colour of low resolution pixel (i, j) when it
// and its 8 neighbours (Figure 5) have one colour, else 2.
func (v *view) tpColour(i, j int) int {
	c := v.at(i, j)
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if v.at(i+dx, j+dy) != c {
				return 2
			}
		}
	}
	return c
}

// codec is the arithmetic coder of an encoder or of a decoder.
type codec struct {
	enc *Encoder
	dec *Decoder
}

// code codes pix in the state of a context, or returns the decoded
// pixel.
func (c codec) code(st *State, pix int) int {
	if c.enc != nil {
		c.enc.Code(st, pix)
		return pix
	}
	return c.dec.Decode(st)
}

// layerCoder is the state of one bit-plane of one resolution layer: the
// probabilities of its coder, the AT pixel and the TP state, from one
// stripe to the next.
type layerCoder struct {
	st       []State
	tx       int
	lntpPrev int
	// reset (SDRST): the next stripe starts as the top of the image.
	reset bool
}

// init sets the state at the top of the image.
//
//   - n: the contexts.
func (lc *layerCoder) init(n int) {
	lc.st = make([]State, n)
	lc.tx, lc.lntpPrev, lc.reset = 0, 1, false
}

// progParams are the parameters of a progressive BIE that do not
// change.
type progParams struct {
	two, tpb, tpd, dp bool
	dpTable           []byte
}

// newProgParams returns the parameters of an options byte.
//
//   - options: the options byte of the BIH.
//   - dpTable: the DP table.
func newProgParams(options byte, dpTable []byte) progParams {
	return progParams{options&LRLTWO != 0, options&TPBON != 0, options&TPDON != 0, options&DPON != 0, dpTable}
}

// stripeJob is one stripe of one layer to code or decode.
type stripeJob struct {
	hi, lo   *bitmap // the layer, and the layer below it (nil: d is 0)
	y0, y1   int     // its lines
	ly0, ly1 int     // its lines in the layer below
	moves    []lineMove
	stats    *LayerStats
}

// codeStripe codes lines y0 to y1 - 1 of a layer with c, or decodes them
// into hi.
//
//   - pp: the parameters of the BIE.
//   - lc: the state of the layer.
//   - c: the coder.
//   - j: the stripe.
func codeStripe(pp *progParams, lc *layerCoder, c codec, j *stripeJob) {
	hi, lo := j.hi, j.lo
	top := 0
	ltop := 0
	if lc.reset {
		top, ltop = j.y0, j.ly0
	}
	h := view{hi, top, hi.h - 1}
	l := view{lo, ltop, j.ly1 - 1}
	lc.reset = false
	enc := c.enc != nil
	w := hi.w
	var tpv []int
	lntp := 1
	stats := j.stats
	for y := j.y0; y < j.y1; y++ {
		for _, m := range j.moves {
			if m.y == y {
				lc.tx = m.tx
			}
		}
		r := hi.row(y)
		if lo == nil {
			// The lowest layer: TPB (6.5), then the pixels.
			if pp.tpb {
				nt := 0
				if enc {
					for x := 0; x < w && nt == 0; x++ {
						if int(r[x]) != h.at(x, y-1) {
							nt = 1
						}
					}
				}
				sl := c.code(&lc.st[tpContext(pp.two)], 1-(nt^lc.lntpPrev))
				nt = 1 - (sl ^ lc.lntpPrev)
				lc.lntpPrev = nt
				if nt == 0 {
					for x := range w {
						r[x] = byte(h.at(x, y-1))
					}
					if stats != nil {
						stats.TPLines++
						stats.TPPixels += w
					}
					continue
				}
			}
			for x := range w {
				r[x] = byte(c.code(&lc.st[h.lowCx(x, y, pp.two, lc.tx)], int(r[x])))
			}
			if stats != nil {
				stats.CodedPixels += w
			}
			continue
		}

		// A differential layer: LNTP at the start of each line pair
		// (6.4), then TP, DP and the coder for each pixel.
		jy := y >> 1
		if pp.tpd && y&1 == 0 {
			tpv = tpv[:0]
			ex := 0
			for i := range lo.w {
				tpv = append(tpv, l.tpColour(i, jy))
			}
			if enc {
				for i, t := range tpv {
					if t == 2 {
						continue
					}
					x := 2 * i
					for _, p := range [4][2]int{{x, 2 * jy}, {x + 1, 2 * jy}, {x, 2*jy + 1}, {x + 1, 2*jy + 1}} {
						if h.at(p[0], p[1]) != t {
							ex++
						}
					}
				}
				lntp = 0
				if ex != 0 {
					lntp = 1
				}
			}
			lntp = c.code(&lc.st[cxTPD], lntp)
			if stats != nil {
				stats.TPExceptions += ex
				if lntp == 0 {
					stats.TPLines++
				}
			}
		}
		h.last = y
		for x := range w {
			if pp.tpd && lntp == 0 && tpv[x>>1] != 2 {
				r[x] = byte(tpv[x>>1])
				if stats != nil {
					stats.TPPixels++
				}
				continue
			}
			if pp.dp {
				if v := dpValue(pp.dpTable, &h, &l, x, y); v != 2 {
					r[x] = byte(v)
					if stats != nil {
						stats.DPPixels++
					}
					continue
				}
			}
			r[x] = byte(c.code(&lc.st[diffCx(&h, &l, x, y, lc.tx)], int(r[x])))
			if stats != nil {
				stats.CodedPixels++
			}
		}
		h.last = hi.h - 1
	}
}

// sdeOrder is the order of the SDEs (T.82 Table 11). Its loops run as
// the data comes: s, d and p, the loop over s to the stripes there are
// now (a NEWLEN can make them fewer).
type sdeOrder struct {
	loop         [3]int // outer to inner: 0 s, 1 d, 2 p
	idx          [3]int
	limD, limP   int
	started, end bool
}

// orderLoops are the loops of Table 11 for each order byte; -1 for the
// two combinations that are not allowed.
var orderLoops = [8][3]int{
	{2, 1, 0}, {-1, 0, 0}, {1, 2, 0}, {1, 0, 2},
	{0, 2, 1}, {2, 0, 1}, {0, 1, 2}, {-1, 0, 0},
}

// init sets the loops for an order byte. It returns false when the byte
// is one of the two combinations that are not allowed.
//
//   - order: the order byte.
//   - layers, planes: D + 1 and P.
func (o *sdeOrder) init(order byte, layers, planes int) bool {
	r := orderLoops[order&7]
	if r[0] < 0 {
		return false
	}
	*o = sdeOrder{loop: r, limD: layers, limP: planes}
	return true
}

// lim returns the limit of loop k with the given stripes.
func (o *sdeOrder) lim(k, stripes int) int {
	switch o.loop[k] {
	case 0:
		return stripes
	case 1:
		return o.limD
	}
	return o.limP
}

// valid tells whether the indexes are valid with the given stripes.
func (o *sdeOrder) valid(stripes int) bool {
	for k := range 3 {
		if o.idx[k] >= o.lim(k, stripes) {
			return false
		}
	}
	return true
}

// next steps to the next SDE with the given stripes. It returns false
// after the last.
func (o *sdeOrder) next(stripes int) bool {
	if o.end {
		return false
	}
	if o.started {
		o.idx[2]++
	}
	o.started = true
	for {
		k := 0
		for k < 3 && o.idx[k] < o.lim(k, stripes) {
			k++
		}
		if k == 3 {
			return true
		}
		if k == 0 {
			o.end = true
			return false
		}
		for m := k; m < 3; m++ {
			o.idx[m] = 0
		}
		o.idx[k-1]++
	}
}

// get returns the index of the loop over s (0), d (1) or p (2).
func (o *sdeOrder) get(v int) int {
	for k := range 3 {
		if o.loop[k] == v {
			return o.idx[k]
		}
	}
	return 0
}

// layerSizes returns the lines of each layer up to layer D: Y(d-1) =
// ceil(Y(d) / 2).
func layerSizes(top, layers int) []int {
	v := make([]int, layers+1)
	v[layers] = top
	for d := layers; d > 0; d-- {
		v[d-1] = (v[d] + 1) / 2
	}
	return v
}

// stripeCount returns S, the stripes of the lowest layer: Y0 / L0
// rounded up.
func stripeCount(y0, l0 int) int { return (y0 + l0 - 1) / l0 }

// stripeLine returns the first line of stripe s in a layer of stripes
// of ld lines, at most h.
func stripeLine(s, ld, h int) int { return min(s*ld, h) }

// layerOf returns the layer of loop index dn.
func layerOf(order byte, dn, layers int) int {
	if order&HITOLO != 0 {
		return layers - dn
	}
	return dn
}

// encodeProgressive codes an image with opt.Layers differential layers:
// the layers that resolution reduction makes, then the SDEs in
// opt.Order (T.82 progressive coding).
//
//   - img: the image.
//   - opt: how to code it.
func encodeProgressive(img *Image, opt *Options) []byte {
	layers := min(opt.Layers, 255)
	planes := max(img.Planes, 1)
	l0 := cmpOr(opt.L0, 128)
	order := opt.Order & (HITOLO | SEQ | ILEAVE | SMID)
	var ord sdeOrder
	if !ord.init(order, layers+1, planes) {
		order &= HITOLO
		ord.init(order, layers+1, planes)
	}
	options := opt.Options & (LRLTWO | TPDON | TPBON | DPON)
	pp := newProgParams(options, DPTable[:])
	bie := header(layers, planes, img.Width, img.Height, l0, opt.MX, order, options)

	// Each plane at each resolution, the lowest first.
	ys := layerSizes(img.Height, layers)
	bm := make([][]*bitmap, planes)
	lc := make([][]layerCoder, planes)
	stride := img.Stride()
	for i := range planes {
		bm[i] = make([]*bitmap, layers+1)
		lc[i] = make([]layerCoder, layers+1)
		top := newBitmap(img.Width, img.Height)
		if i < len(img.Bits) {
			for y := range img.Height {
				unpack(img.Bits[i][y*stride:], img.Width, top.row(y))
			}
		}
		bm[i][layers] = top
		for d := layers; d > 0; d-- {
			bm[i][d-1] = reduce(bm[i][d])
		}
		for d := range layers + 1 {
			lc[i][d].init(contextsOf(d))
		}
	}
	if opt.Stats != nil {
		clear(opt.Stats[:layers+1])
	}

	stripes := stripeCount(ys[0], l0)
	var enc Encoder
	c := codec{enc: &enc}
	for ord.next(stripes) {
		s := ord.get(0)
		d := layerOf(order, ord.get(1), layers)
		i := ord.get(2)
		j := stripeAt(s, d, l0, ys)
		j.hi = bm[i][d]
		if d > 0 {
			j.lo = bm[i][d-1]
		}
		for _, mv := range opt.Moves {
			if mv.D != d || mv.Y < j.y0 || mv.Y >= j.y1 {
				continue
			}
			bie = putATMove(bie, mv.Y-j.y0, mv.TX)
			j.moves = append(j.moves, lineMove{mv.Y, mv.TX})
		}
		if opt.Stats != nil {
			j.stats = &opt.Stats[d]
		}
		enc.Out = enc.Out[:0]
		enc.Init()
		codeStripe(&pp, &lc[i][d], c, &j)
		enc.Flush()
		if j.stats != nil {
			j.stats.SCDBytes += len(bytes.TrimRight(enc.Out, "\x00"))
		}
		bie = putSDE(bie, enc.Out)
	}
	return bie
}

// contextsOf returns the contexts of layer d.
func contextsOf(d int) int {
	if d > 0 {
		return diffContexts
	}
	return contexts
}

// stripeAt returns the lines of stripe s of layer d, and of the layer
// below it.
//
//   - l0: the lines of a stripe in the lowest layer.
//   - ys: the lines of each layer.
func stripeAt(s, d, l0 int, ys []int) stripeJob {
	ld := l0 << d
	j := stripeJob{y0: stripeLine(s, ld, ys[d]), y1: stripeLine(s+1, ld, ys[d])}
	if d > 0 {
		j.ly0 = stripeLine(s, ld/2, ys[d-1])
		j.ly1 = stripeLine(s+1, ld/2, ys[d-1])
	}
	return j
}

// sde is one SDE of a progressive BIE, as it came.
type sde struct {
	scd   []byte
	moves []lineMove // the lines from the top of the stripe
	end   int        // mSDNORM, mSDRST, or 0: cut
	have  bool
}

// decodeProgressive decodes a progressive BIE (D more than 0) after its
// header: it collects all its SDEs, then decodes each plane from the
// lowest layer up. It returns as DecodeImage.
//
//   - rd: the reader, at the end of the header.
//   - layers: D.
//   - l0: the lines of a stripe in the lowest layer.
//   - maxRows: the most lines to keep.
//   - dpTable: the DP table.
//   - img: the image, with its width and planes set.
func decodeProgressive(rd *sdeReader, layers, l0, maxRows int, dpTable []byte, img *Image) int {
	data := rd.data
	planes, xd := img.Planes, img.Width
	order := data[18] & 0x0f
	pp := newProgParams(data[19], dpTable)
	if !limitsOK(layers, l0) {
		return -1
	}
	var ord sdeOrder
	if !ord.init(order, layers+1, planes) {
		return -1
	}

	// The SDEs by plane, layer and stripe.
	sdes := make([][][]sde, planes)
	for i := range sdes {
		sdes[i] = make([][]sde, layers+1)
	}
	stripes := func() int { return stripeCount(layerSizes(rd.yd, layers)[0], l0) }
	r := 0
	for r == 0 && ord.next(stripes()) {
		if r = rd.markers(false, -1); r != atSDE {
			break
		}
		if !ord.valid(stripes()) {
			continue // (a NEWLEN before it made it go)
		}
		v := &sdes[ord.get(2)][layerOf(order, ord.get(1), layers)]
		s := ord.get(0)
		for len(*v) <= s {
			*v = append(*v, sde{})
		}
		e := &(*v)[s]
		e.moves, rd.pending = rd.pending, nil
		e.have = true
		e.scd, e.end = rd.sde(nil)
		if e.end == bad {
			return -1
		}
		if e.end == 0 {
			r = cut
		}
	}
	if r == bad {
		return -1
	}
	if r == 0 {
		r = rd.trailer()
	}

	// The stripes that the lines asked for need, in each layer.
	ys := layerSizes(rd.yd, layers)
	want := min(rd.yd, maxRows)
	ltop := l0 << layers
	need := min((want+ltop-1)/ltop, stripes())
	stride := (xd + 7) / 8
	h := want
	xs := make([]int, layers+1)
	xs[layers] = xd
	for d := layers; d > 0; d-- {
		xs[d-1] = (xs[d] + 1) / 2
	}
	// The bitmap of each layer and the bitmap of the layer below it are
	// kept at once: at most MaxPels pels for the two.
	for d := range layers + 1 {
		pels := xs[d] * stripeLine(need, l0<<d, ys[d])
		if d > 0 {
			pels += xs[d-1] * stripeLine(need, l0<<(d-1), ys[d-1])
		}
		if pels > MaxPels {
			return -1
		}
	}
	img.Bits = make([][]byte, planes)
	var dec Decoder
	c := codec{dec: &dec}
	for i := range planes {
		bm := make([]*bitmap, layers+1)
		have := need // the stripes decoded in the layer below
		for d := range layers + 1 {
			bm[d] = newBitmap(xs[d], stripeLine(have, l0<<d, ys[d]))
			var lc layerCoder
			lc.init(contextsOf(d))
			s := 0
			for ; s < have; s++ {
				if s >= len(sdes[i][d]) || !sdes[i][d][s].have {
					break
				}
				e := &sdes[i][d][s]
				j := stripeAt(s, d, l0, ys)
				j.hi = bm[d]
				if d > 0 {
					j.lo = bm[d-1]
				}
				for _, m := range e.moves {
					j.moves = append(j.moves, lineMove{j.y0 + m.y, m.tx})
				}
				dec.Init(e.scd)
				codeStripe(&pp, &lc, c, &j)
				if e.end == mSDRST {
					lc.init(len(lc.st))
					lc.reset = true
				}
				if e.end == 0 {
					s++
					break
				}
			}
			if s < have && r == 0 {
				r = cut
			}
			have = s
			if d > 0 {
				bm[d-1] = nil // (the layer below is no longer needed)
			}
		}
		rows := min(want, stripeLine(have, ltop, ys[layers]))
		h = min(h, rows)
		img.Bits[i] = make([]byte, rows*stride)
		for y := range rows {
			pack(bm[layers].row(y), xd, img.Bits[i][y*stride:])
		}
	}
	img.Height = h
	for i := range img.Bits {
		img.Bits[i] = img.Bits[i][:h*stride]
	}
	return r
}

// Reduce returns the image at half its resolution, as T.82 6.3 reduces
// it: each plane reduced with Table 17.
func Reduce(hi *Image) *Image {
	lo := &Image{Width: (hi.Width + 1) / 2, Height: (hi.Height + 1) / 2, Planes: hi.Planes}
	hs, ls := hi.Stride(), lo.Stride()
	for _, bits := range hi.Bits {
		a := newBitmap(hi.Width, hi.Height)
		for y := range hi.Height {
			unpack(bits[y*hs:], hi.Width, a.row(y))
		}
		b := reduce(a)
		out := make([]byte, ls*lo.Height)
		for y := range lo.Height {
			pack(b.row(y), lo.Width, out[y*ls:])
		}
		lo.Bits = append(lo.Bits, out)
	}
	return lo
}
