// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package jbig is ITU-T T.82 (JBIG1) bi-level image coding as T.85
// profiles it for fax, with more bit-planes as T.43 uses them, and
// progressive coding (differential layers, TPDON and DPON).
//
// A T.85 page is one bi-level image entity (BIE): a 20 byte header
// (BIH) and the image in stripes of L0 lines. The QM arithmetic coder
// codes each stripe. The context of a pixel comes from a template of
// ten pixels coded before it (three lines, or two with LRLTWO). One of
// them, the AT pixel, can move. With TPBON, a line that is the same as
// the line above is sent as one "typical" pseudo-pixel. Each 0xff of
// the coded bytes is escaped as ff 00, and the stripe ends with ff 02
// (or ff 03, which also resets the probabilities). Marker segments
// between stripes move the AT pixel (ATMOVE), make the page shorter
// (NEWLEN), carry comments, or end the image (ABORT).
//
// T.43 codes an image of more bit-planes in one BIE. Each plane has its
// own probabilities. Their stripes come one plane after another, or a
// stripe of each plane in turn.
//
// Progressive coding (D differential layers) halves the image D times
// with the resolution reduction of Table 17, codes the lowest layer as
// above, then each differential layer from the layer below it.
package jbig

import (
	"bytes"
	"math"
)

// The options byte of the BIH (T.82 Table 8).
const (
	LRLTWO  = 0x40 // the two line template
	VLENGTH = 0x20 // NEWLEN can follow
	TPDON   = 0x10 // typical prediction, differential layers
	TPBON   = 0x08 // typical prediction, lowest layer
	DPON    = 0x04 // deterministic prediction
	DPPRIV  = 0x02 // a private DP table
	DPLAST  = 0x01 // ... the one used last
)

// The order byte of the BIH (T.82 Table 7).
const (
	HITOLO = 0x08 // the differential layers high to low
	SEQ    = 0x04
	ILEAVE = 0x02 // the bit-planes interleaved
	SMID   = 0x01 // ... a stripe of each in turn
)

// The limits of the decoder for a progressive BIE from the far end.
const (
	// MaxLayers is the most differential layers (D).
	MaxLayers = 31
	// MaxPels is the most pels in the bitmap of a layer and the layer
	// below it together. 8192 by 4800 lines, the longest T.43 page,
	// needs less than 48 Mi for the two.
	MaxPels = 64 << 20
	// MaxWidth is the widest image.
	MaxWidth = 8192
)

// Marker codes (T.82 Table 2).
const (
	mESC     = 0xff
	mSTUFF   = 0x00
	mSDNORM  = 0x02
	mSDRST   = 0x03
	mABORT   = 0x04
	mNEWLEN  = 0x05
	mATMOVE  = 0x06
	mCOMMENT = 0x07
)

const (
	contexts     = 1024 // of the lowest layer
	diffContexts = 4096 // of a differential layer
	bihLen       = 20
	dpTableLen   = 1728
	// The contexts of the TP pseudo-pixel (T.82 Figures 11 and 12) in
	// the bit order of tmpl(), and of LNTP in a differential layer
	// (Figure 8) in the bit order of diffCx().
	cxTP3 = 0x0e5
	cxTP2 = 0x195
	cxTPD = 0xff0
	// Room left of a line for the largest lag of the AT pixel, and
	// right of it for the template.
	lpad = 132
	rpad = 4
)

// AtMove is a move of the adaptive template pixel, for the tests of the
// encoder.
type AtMove struct {
	Y  int // the first line it applies to, in the image of its layer
	TX int // its lag to the left; 0 for the default place
	D  int // its resolution layer (0: the lowest)
}

// LayerStats is what the encoder did in one resolution layer (all its
// planes): the columns of T.82 Table 30.
type LayerStats struct {
	TPLines      int // lines (line pairs in a differential layer) with LNTP 0
	TPExceptions int // high resolution pixels not the colour of a typical low resolution pixel
	TPPixels     int // pixels that TP predicts
	DPPixels     int // pixels that DP predicts
	CodedPixels  int // pixels the coder codes (not the pseudo-pixels)
	SCDBytes     int // the SCD of all its stripes
}

// Options tells how an image is coded.
type Options struct {
	L0      int      // lines in a stripe (0: 128, the basic value of T.85)
	Options byte     // LRLTWO, TPBON, TPDON, DPON, VLENGTH
	MX      int      // the largest lag of the AT pixel
	Moves   []AtMove // moves of the AT pixel
	Order   byte     // HITOLO, SEQ, ILEAVE, SMID
	Layers  int      // D: the differential layers (0: sequential coding)
	// Stats, when not nil, gets Layers + 1 entries, the lowest layer
	// first.
	Stats []LayerStats
}

// T85 returns the options of the basic T.85 coding: stripes of 128
// lines and TPBON.
func T85() Options { return Options{L0: 128, Options: TPBON} }

// Image is an image of bit-planes, the first the most significant. Each
// plane holds its rows one after another, packed, the leftmost pixel
// in the top bit of a byte, 1 for black.
type Image struct {
	Width, Height int
	Planes        int
	Bits          [][]byte
}

// Stride returns the bytes in a row.
func (m *Image) Stride() int { return (m.Width + 7) / 8 }

// get32 returns a big-endian 32 bit number.
func get32(p []byte) int {
	return int(uint32(p[0])<<24 | uint32(p[1])<<16 | uint32(p[2])<<8 | uint32(p[3]))
}

// put32 appends a big-endian 32 bit number.
func put32(out []byte, v int) []byte {
	return append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// header returns the 20 octets of a BIH.
//
//   - layers, planes: D and P.
//   - w, h, l0: XD, YD and L0.
//   - mx: the largest lag of the AT pixel.
//   - order, options: the order and options bytes.
func header(layers, planes, w, h, l0, mx int, order, options byte) []byte {
	b := []byte{0, byte(layers), byte(planes), 0}
	b = put32(b, w)
	b = put32(b, h)
	b = put32(b, l0)
	return append(b, byte(mx), 0, order, options)
}

// putSDE appends an escaped SCD and its end marker. The trailing 0x00
// bytes of the SCD are cut first.
//
//   - bie: the BIE so far.
//   - scd: the stripe coded data.
func putSDE(bie, scd []byte) []byte {
	scd = bytes.TrimRight(scd, "\x00")
	for _, b := range scd {
		bie = append(bie, b)
		if b == mESC {
			bie = append(bie, mSTUFF)
		}
	}
	return append(bie, mESC, mSDNORM)
}

// putATMove appends an ATMOVE marker segment.
//
//   - bie: the BIE so far.
//   - y: the line, from the top of the stripe that follows.
//   - tx: the new lag.
func putATMove(bie []byte, y, tx int) []byte {
	bie = append(bie, mESC, mATMOVE)
	bie = put32(bie, y)
	return append(bie, byte(tx), 0)
}

// unpack spreads a packed row into a line of one byte a pixel.
func unpack(src []byte, width int, line []byte) {
	for x := range width {
		line[x] = (src[x>>3] >> (7 - x&7)) & 1
	}
}

// pack packs a line of one byte a pixel into a row.
func pack(line []byte, width int, row []byte) {
	clear(row[:(width+7)/8])
	for x := range width {
		if line[x] != 0 {
			row[x>>3] |= 0x80 >> (x & 7)
		}
	}
}

// lines are three lines (current, one above, two above), one byte a
// pixel, with white borders: pixel x of line k is buf[k][lpad+x].
type lines struct{ buf [3][]byte }

// init makes the lines width pixels wide, all white.
func (l *lines) init(width int) {
	for i := range l.buf {
		l.buf[i] = make([]byte, lpad+width+rpad)
	}
}

// next makes the current line the one above, and a new white line
// current.
func (l *lines) next(width int) {
	l.buf[0], l.buf[1], l.buf[2] = l.buf[2], l.buf[0], l.buf[1]
	clear(l.buf[0][lpad : lpad+width])
}

// cur returns the pixels of the current line.
func (l *lines) cur(width int) []byte { return l.buf[0][lpad : lpad+width] }

// tmpl returns the context of pixel x of the current line.
//
//   - two: the two line template.
//   - tx: the lag of the AT pixel (0: its default place).
func (l *lines) tmpl(x int, two bool, tx int) int {
	r0, r1, r2 := l.buf[0], l.buf[1], l.buf[2]
	o := lpad + x
	a := int(r1[o+2])
	if tx != 0 {
		a = int(r0[o-tx])
	}
	if two {
		return int(r1[o-3])<<9 | int(r1[o-2])<<8 | int(r1[o-1])<<7 | int(r1[o])<<6 |
			int(r1[o+1])<<5 | a<<4 | int(r0[o-4])<<3 | int(r0[o-3])<<2 |
			int(r0[o-2])<<1 | int(r0[o-1])
	}
	return int(r2[o-1])<<9 | int(r2[o])<<8 | int(r2[o+1])<<7 | int(r1[o-2])<<6 |
		int(r1[o-1])<<5 | int(r1[o])<<4 | int(r1[o+1])<<3 | a<<2 |
		int(r0[o-2])<<1 | int(r0[o-1])
}

// encodeLine codes the current line with the AT pixel at its default
// place. It keeps the bits of tmpl() for each line as windows that move
// one pixel on, which is much faster than tmpl() for each pixel.
//
//   - enc: the coder.
//   - st: the states of the contexts.
//   - width: the pixels in the line.
//   - two: the two line template.
func (l *lines) encodeLine(enc *Encoder, st []State, width int, two bool) {
	r0, r1, r2 := l.buf[0][lpad:], l.buf[1][lpad-4:], l.buf[2][lpad-4:]
	// r1 and r2 start 4 pixels to the left: r1[x+4] is pixel x
	if two {
		w1 := int(r1[1])<<4 | int(r1[2])<<3 | int(r1[3])<<2 | int(r1[4])<<1 | int(r1[5])
		w0 := int(l.buf[0][lpad-4])<<3 | int(l.buf[0][lpad-3])<<2 | int(l.buf[0][lpad-2])<<1 | int(l.buf[0][lpad-1])
		for x := range width {
			w1 = (w1<<1 | int(r1[x+6])) & 63
			enc.code(&st[w1<<4|w0], int(r0[x]))
			w0 = (w0<<1 | int(r0[x])) & 15
		}
		return
	}
	w2 := int(r2[3])<<1 | int(r2[4])
	w1 := int(r1[2])<<3 | int(r1[3])<<2 | int(r1[4])<<1 | int(r1[5])
	w0 := int(l.buf[0][lpad-2])<<1 | int(l.buf[0][lpad-1])
	for x := range width {
		w2 = (w2<<1 | int(r2[x+5])) & 7
		w1 = (w1<<1 | int(r1[x+6])) & 31
		enc.code(&st[w2<<7|w1<<2|w0], int(r0[x]))
		w0 = (w0<<1 | int(r0[x])) & 3
	}
}

// decodeLine decodes the current line with the AT pixel at its default
// place, with the windows of encodeLine.
//
//   - dec: the decoder.
//   - st: the states of the contexts.
//   - width: the pixels in the line.
//   - two: the two line template.
func (l *lines) decodeLine(dec *Decoder, st []State, width int, two bool) {
	r0, r1, r2 := l.buf[0][lpad:], l.buf[1][lpad-4:], l.buf[2][lpad-4:]
	if two {
		w1 := int(r1[1])<<4 | int(r1[2])<<3 | int(r1[3])<<2 | int(r1[4])<<1 | int(r1[5])
		w0 := 0 // (the pixels left of the line are white)
		for x := range width {
			w1 = (w1<<1 | int(r1[x+6])) & 63
			pix := dec.Decode(&st[w1<<4|w0])
			r0[x] = byte(pix)
			w0 = (w0<<1 | pix) & 15
		}
		return
	}
	w2 := int(r2[3])<<1 | int(r2[4])
	w1 := int(r1[2])<<3 | int(r1[3])<<2 | int(r1[4])<<1 | int(r1[5])
	w0 := 0
	for x := range width {
		w2 = (w2<<1 | int(r2[x+5])) & 7
		w1 = (w1<<1 | int(r1[x+6])) & 31
		pix := dec.Decode(&st[w2<<7|w1<<2|w0])
		r0[x] = byte(pix)
		w0 = (w0<<1 | pix) & 3
	}
}

// code is Code with the most frequent case here: the more probable
// pixel and no renormalization, which only makes A smaller.
func (e *Encoder) code(st *State, pix int) {
	if pix == int(*st>>7) {
		if na := e.a - qmTable[*st&0x7f].lsz; na >= 0x8000 {
			e.a = na
			return
		}
	}
	e.Code(st, pix)
}

// stripeOuter tells the order of the SDEs (T.82 Table 11) for one layer:
// 1 when the stripe is the outer loop (each stripe in every plane, then
// the next), 0 when the plane is, -1 for the two combinations that are
// not allowed.
func stripeOuter(order byte) int {
	seq, il, smid := order&SEQ != 0, order&ILEAVE != 0, order&SMID != 0
	switch {
	case smid && seq == il:
		return -1
	case seq && !smid, !seq && il && smid:
		return 1
	}
	return 0
}

// EncodeImage returns an image as a BIE of its planes: the header, then
// the stripe data entities in opt.Order. With opt.Layers, the lowest
// resolution layer comes with the differential layers.
//
//   - img: the image.
//   - opt: how to code it.
func EncodeImage(img *Image, opt *Options) []byte {
	if opt.Layers > 0 {
		return encodeProgressive(img, opt)
	}
	width, rows := img.Width, img.Height
	l0 := cmpOr(opt.L0, 128)
	planes := max(img.Planes, 1)
	two, tp := opt.Options&LRLTWO != 0, opt.Options&TPBON != 0
	order := opt.Order & (SEQ | ILEAVE | SMID)
	if stripeOuter(order) < 0 {
		order = 0
	}
	stride := img.Stride()
	bie := header(0, planes, width, rows, l0, opt.MX, order, opt.Options&(LRLTWO|TPBON|VLENGTH))

	type plane struct {
		st       []State
		l        lines
		lntpPrev int
		tx       int
	}
	pl := make([]plane, planes)
	for i := range pl {
		pl[i].st = make([]State, contexts)
		pl[i].l.init(width)
		pl[i].lntpPrev = 1
	}
	var stats *LayerStats
	if opt.Stats != nil {
		opt.Stats[0] = LayerStats{}
		stats = &opt.Stats[0]
	}
	var enc Encoder
	stripes := (rows + l0 - 1) / l0
	outer := stripeOuter(order) == 1
	for k := range stripes * planes {
		s, i := k%stripes, k/stripes
		if outer {
			s, i = k/planes, k%planes
		}
		p := &pl[i]
		var bits []byte
		if i < len(img.Bits) {
			bits = img.Bits[i]
		}
		y0, y1 := s*l0, min(rows, s*l0+l0)
		for _, mv := range opt.Moves {
			if mv.Y >= y0 && mv.Y < y1 {
				bie = putATMove(bie, mv.Y-y0, mv.TX)
			}
		}
		enc.Out = enc.Out[:0]
		enc.Init()
		for y := y0; y < y1; y++ {
			for _, mv := range opt.Moves {
				if mv.Y == y {
					p.tx = mv.TX
				}
			}
			p.l.next(width)
			if bits != nil {
				unpack(bits[y*stride:], width, p.l.cur(width))
			}
			if tp {
				lntp := 0
				if !bytes.Equal(p.l.cur(width), p.l.buf[1][lpad:lpad+width]) {
					lntp = 1
				}
				enc.Code(&p.st[tpContext(two)], 1-(lntp^p.lntpPrev))
				p.lntpPrev = lntp
				if lntp == 0 {
					if stats != nil {
						stats.TPLines++
						stats.TPPixels += width
					}
					continue
				}
			}
			if p.tx == 0 {
				p.l.encodeLine(&enc, p.st, width, two)
			} else {
				r0 := p.l.cur(width)
				for x := range width {
					enc.Code(&p.st[p.l.tmpl(x, two, p.tx)], int(r0[x]))
				}
			}
			if stats != nil {
				stats.CodedPixels += width
			}
		}
		enc.Flush()
		if stats != nil {
			stats.SCDBytes += len(bytes.TrimRight(enc.Out, "\x00"))
		}
		bie = putSDE(bie, enc.Out)
	}
	return bie
}

// tpContext returns the context of the TP pseudo-pixel.
func tpContext(two bool) int {
	if two {
		return cxTP2
	}
	return cxTP3
}

// cmpOr returns v, or def when v is 0.
func cmpOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// sdeReader reads the marker segments and stripe data entities of a
// BIE.
type sdeReader struct {
	data []byte
	pos  int
	mx   int
	yd   int // the lines of the image: NEWLEN can make them fewer
	// pending holds the ATMOVEs for the next SDE: the line from the top
	// of that stripe, and the lag.
	pending []lineMove
}

// lineMove is a move of the AT pixel at a line.
type lineMove struct{ y, tx int }

// Results of markers().
const (
	atSDE   = 0  // an SDE follows
	cut     = 1  // the data ended, or ABORT came
	allDone = 2  // the lines of the image are all there
	bad     = -1 // a marker that is not allowed
)

// markers reads marker segments up to anything else and returns atSDE,
// cut, allDone or bad.
//
//   - trail: after the last SDE, where an unknown marker ends them
//     (atSDE).
//   - y0: the first line of the stripe that follows; allDone when the
//     image (made shorter by NEWLEN) ends above it. -1: not checked.
func (r *sdeReader) markers(trail bool, y0 int) int {
	d := r.data
	for {
		if y0 >= 0 && y0 >= r.yd {
			return allDone
		}
		if r.pos >= len(d) {
			return cut
		}
		if d[r.pos] != mESC || r.pos+1 >= len(d) || d[r.pos+1] == mSTUFF ||
			d[r.pos+1] == mSDNORM || d[r.pos+1] == mSDRST {
			return atSDE
		}
		switch d[r.pos+1] {
		case mATMOVE:
			if r.pos+8 > len(d) {
				return cut
			}
			tx := int(d[r.pos+6])
			if d[r.pos+7] != 0 || tx > r.mx || tx > 127 || (tx != 0 && tx < 3) {
				return bad
			}
			r.pending = append(r.pending, lineMove{get32(d[r.pos+2:]), tx})
			r.pos += 8
		case mNEWLEN:
			if r.pos+6 > len(d) {
				return cut
			}
			r.yd = min(r.yd, get32(d[r.pos+2:]))
			r.pos += 6
		case mCOMMENT:
			if r.pos+6 > len(d) {
				return cut
			}
			n := get32(d[r.pos+2:])
			if n > len(d)-r.pos-6 {
				return cut
			}
			r.pos += 6 + n
		case mABORT:
			return cut
		default:
			if trail {
				return atSDE
			}
			return bad
		}
	}
}

// sde reads the SCD of an SDE, unescaped, and returns it with its end
// marker (mSDNORM, mSDRST, 0 when the data ended first, or bad).
//
//   - scd: a buffer to reuse.
func (r *sdeReader) sde(scd []byte) ([]byte, int) {
	d := r.data
	scd = scd[:0]
	for r.pos < len(d) {
		b := d[r.pos]
		r.pos++
		if b != mESC {
			scd = append(scd, b)
			continue
		}
		if r.pos >= len(d) {
			break
		}
		b = d[r.pos]
		r.pos++
		if b == mSTUFF {
			scd = append(scd, mESC)
			continue
		}
		if b != mSDNORM && b != mSDRST {
			return scd, bad
		}
		return scd, int(b)
	}
	return scd, 0
}

// trailer reads the marker segments after the last SDE and returns cut
// when ABORT ended the image there.
func (r *sdeReader) trailer() int {
	if r.markers(true, -1) == cut && r.pos < len(r.data) {
		return cut
	}
	return 0
}

// DecodeImage decodes a BIE (DL 0, any D) of at most maxPlanes planes
// into an image of at most maxRows lines at its highest resolution. It
// returns the image, the octets up to the end of the BIE (and the
// marker segments after its last stripe), and 0 when the BIE is whole,
// 1 when the data ended (or ABORT came) early, with the lines that
// every plane has so far, or -1 when it is no BIE.
//
//   - data: the BIE.
//   - maxRows: the most lines to keep.
//   - maxPlanes: the most planes to take.
func DecodeImage(data []byte, maxRows, maxPlanes int) (*Image, int, int) {
	img := &Image{}
	if len(data) < bihLen || data[0] != 0 || data[2] == 0 || int(data[2]) > maxPlanes {
		return img, 0, -1
	}
	planes := int(data[2])
	xd, yd, l0 := get32(data[4:]), get32(data[8:]), get32(data[12:])
	options := data[19]
	outer := stripeOuter(data[18] & 7)
	if xd == 0 || xd > MaxWidth || l0 == 0 || data[17] != 0 || outer < 0 {
		return img, 0, -1
	}

	// A private DP table follows the header (DPLAST 0), or is the table
	// of an earlier BIE (DPLAST 1: not kept here, so used only when DP
	// is not).
	hdr := bihLen
	dpt := DPTable[:]
	if options&DPON != 0 && options&DPPRIV != 0 {
		if options&DPLAST != 0 {
			if data[1] != 0 {
				return img, 0, -1
			}
		} else {
			if len(data) < bihLen+dpTableLen {
				return img, 0, -1
			}
			dpt = data[bihLen : bihLen+dpTableLen]
			hdr += dpTableLen
		}
	}
	img.Width, img.Planes = xd, planes
	rd := &sdeReader{data: data, pos: hdr, mx: int(data[16]), yd: yd}
	if data[1] != 0 {
		r := decodeProgressive(rd, int(data[1]), l0, maxRows, dpt, img)
		return img, rd.pos, r
	}
	two, tp := options&LRLTWO != 0, options&TPBON != 0
	stride := (xd + 7) / 8
	img.Bits = make([][]byte, planes)

	type plane struct {
		st       []State
		l        lines
		moves    []lineMove
		lntpPrev int
		tx       int
		rows     int
	}
	pl := make([]plane, planes)
	for i := range pl {
		pl[i].st = make([]State, contexts)
		pl[i].l.init(xd)
		pl[i].lntpPrev = 1
	}
	var scd []byte
	var dec Decoder

	// stripe decodes stripe s of plane i and returns as markers(), or
	// allDone when no stripe can follow.
	stripe := func(i, s int) int {
		y0 := s * l0
		if r := rd.markers(false, y0); r != atSDE {
			return r
		}
		p := &pl[i]
		for _, m := range rd.pending {
			p.moves = append(p.moves, lineMove{y0 + m.y, m.tx})
		}
		rd.pending = rd.pending[:0]
		var end int
		scd, end = rd.sde(scd)
		if end == bad {
			return bad
		}
		dec.Init(scd)
		y1 := min(rd.yd, maxRows, y0+l0)
		if y1 > y0 && y0 == p.rows {
			img.Bits[i] = append(img.Bits[i], make([]byte, (y1-y0)*stride)...)
			for y := y0; y < y1; y++ {
				for _, m := range p.moves {
					if m.y == y {
						p.tx = m.tx
					}
				}
				p.l.next(xd)
				r0 := p.l.cur(xd)
				copyAbove := false
				if tp {
					lntp := 1 - (dec.Decode(&p.st[tpContext(two)]) ^ p.lntpPrev)
					p.lntpPrev = lntp
					copyAbove = lntp == 0
				}
				switch {
				case copyAbove:
					copy(r0, p.l.buf[1][lpad:lpad+xd])
				case p.tx == 0:
					p.l.decodeLine(&dec, p.st, xd, two)
				default:
					for x := range xd {
						r0[x] = byte(dec.Decode(&p.st[p.l.tmpl(x, two, p.tx)]))
					}
				}
				pack(r0, xd, img.Bits[i][y*stride:])
				p.rows = y + 1
			}
		}
		if end == 0 {
			return cut
		}
		if end == mSDRST {
			// The next stripe starts as the top of the image does
			// (6.2.5): the lines above it are background too.
			clear(p.st)
			p.tx, p.lntpPrev = 0, 1
			p.l.init(xd)
		}
		return atSDE
	}

	r := atSDE
	if outer == 1 {
		for s := 0; r == atSDE && s*l0 < min(rd.yd, maxRows); s++ {
			for i := 0; r == atSDE && i < planes; i++ {
				r = stripe(i, s)
			}
		}
	} else {
		// (the stripes of the last plane past the cap are not read)
		for i := 0; r == atSDE && i < planes; i++ {
			lim := rd.yd
			if i == planes-1 {
				lim = min(rd.yd, maxRows)
			}
			for s := 0; r == atSDE && s*l0 < lim; s++ {
				r = stripe(i, s)
			}
			if r == allDone {
				r = atSDE
			}
		}
	}
	if r == allDone {
		r = atSDE
	}
	if r == bad {
		return img, rd.pos, -1
	}
	if r == atSDE {
		r = rd.trailer()
	}
	h := min(rd.yd, maxRows)
	for _, p := range pl {
		h = min(h, p.rows)
	}
	img.Height = h
	for i := range img.Bits {
		img.Bits[i] = img.Bits[i][:h*stride]
	}
	return img, rd.pos, r
}

// limitsOK tells whether a progressive header is one the decoder can
// take: D at most MaxLayers and a top layer stripe of L0 2^D lines that
// fits in 32 bits. Then no shift goes past 63 bits and no stripe is 0
// lines high.
func limitsOK(layers, l0 int) bool {
	return layers <= MaxLayers && uint64(l0)<<layers <= math.MaxUint32
}
