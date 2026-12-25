// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"bytes"
	"sort"

	"github.com/D-Modem/dmodem-go/fax/t45"
)

// Segments and pages (clauses 7 and 8), and the decoder.

// segment is a segment that the decoder knows, and what decoding it
// gave.
type segment struct {
	number uint32
	typ    uint8
	page   uint32
	refs   []uint32
	// symbol dictionary exports, or the patterns of a pattern dictionary
	syms []*Bitmap
	// the coding contexts that a symbol dictionary retained
	retained bool
	gb, gr   []mqCx
	table    *huffTable // a code table segment
	colours  []uint32   // the colours (0xRRGGBB) of a colour palette segment (CPEXCOLS)
	aux      *Bitmap    // the auxiliary buffer of an intermediate region
}

// pageState is what the decoder keeps of a page beyond Page.
type pageState struct {
	defaultPixel  byte
	unknownHeight bool
	endRow        int // of the last end of stripe (-1: none)
}

// state is the state of a decoder.
type state struct {
	segs      map[uint32]*segment
	pageState map[uint32]*pageState
	eof       bool
	// for the streams of the T.88 sample software (Annex K): sample is
	// true when a segment decoded only as that software decodes it;
	// sampleSyms are the new symbols of all the symbol dictionaries, in
	// their order (from the last dictionary of no page, if it was not
	// the first), which are the symbols that the sample software uses
	sample     bool
	sampleSyms []*Bitmap
	dec
}

// regionInfo is the region segment information field (7.4.1).
type regionInfo struct {
	w, h, x, y int
	op         int
	colext     bool // COLEXTFLAG (Amendment 3)
}

// regionParse returns a region segment information field, or false.
func regionParse(d []byte) (regionInfo, bool) {
	if len(d) < 17 {
		return regionInfo{}, false
	}
	w, h := be32(d), be32(d[4:])
	ri := regionInfo{w: int(w), h: int(h), x: int(int32(be32(d[8:]))), y: int(int32(be32(d[12:]))),
		op: int(d[16] & 7), colext: d[16]>>3&1 != 0}
	return ri, w <= 0x7fffffff && h <= 0x7fffffff && ri.op <= opReplace
}

// pageOf returns the page that a segment belongs to, nil if it has
// none.
func pageOf(pages []*Page, number uint32) *Page {
	for _, p := range pages {
		if p.Number == number && !p.Done {
			return p
		}
	}
	return nil
}

// pageGrow makes a page of unknown height at least rows pels high. It
// returns false when the page would be too large.
func pageGrow(pg *Page, ps *pageState, rows int64) bool {
	b := &pg.Bitmap
	if !ps.unknownHeight || rows <= int64(b.H) {
		return true
	}
	if rows*int64(b.W) > MaxPels {
		return false
	}
	n := int(rows) * b.W
	old := len(b.Px)
	b.Px = append(b.Px, make([]byte, n-old)...)
	if ps.defaultPixel != 0 {
		for i := old; i < n; i++ {
			b.Px[i] = 1
		}
	}
	if len(pg.Colour) > 0 {
		for len(pg.Colour) < n {
			pg.Colour = append(pg.Colour, NoColour)
		}
	}
	b.H = int(rows)
	return true
}

// regionColour is the colour of a coloured region (Amendment 3): one
// colour for all its pels (a generic region), or the colour of each
// symbol instance (a text region; the instance positions are in the
// region).
type regionColour struct {
	fg   uint32
	inst []Instance
	text bool
}

// colourDraw draws the coloured region bm (ri.colext) on page pg: each
// pel of value 1 sets the page pel to 1 and gives it its colour. The
// pels of value 0 are transparent (6.2.7 and 6.4.12), so the external
// combination operator has no effect.
func colourDraw(pg *Page, bm *Bitmap, ri *regionInfo, rc *regionColour) {
	pb := &pg.Bitmap
	if len(pg.Colour) == 0 {
		pg.Colour = make([]uint32, len(pb.Px))
		for i := range pg.Colour {
			pg.Colour[i] = NoColour
		}
	}
	paint := func(px, py int, c uint32) {
		qx, qy := px+ri.x, py+ri.y
		if px < 0 || py < 0 || px >= bm.W || py >= bm.H || qx < 0 || qy < 0 || qx >= pb.W || qy >= pb.H ||
			bm.Px[py*bm.W+px] == 0 {
			return
		}
		pb.Px[qy*pb.W+qx] = 1
		pg.Colour[qy*pb.W+qx] = c
	}
	if !rc.text {
		for y := range bm.H {
			for x := range bm.W {
				paint(x, y, rc.fg)
			}
		}
		return
	}
	// the instances in their order: a later one is on top
	for _, i := range rc.inst {
		x0, y0 := max(0, i.X), max(0, i.Y)
		x1, y1 := min(bm.W, i.X+i.Bm.W), min(bm.H, i.Y+i.Bm.H)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if i.Bm.Px[(y-i.Y)*i.Bm.W+x-i.X] != 0 {
					paint(x, y, i.Colour)
				}
			}
		}
	}
}

// regionDone ends the decoding of a region segment: it keeps its bitmap
// as an auxiliary buffer (intermediate), or draws it on its page (with
// its colour rc if it is coloured). It returns false when the segment
// has no page.
func (st *state) regionDone(pages []*Page, s *segment, ri *regionInfo, bm *Bitmap, intermediate bool, rc *regionColour) bool {
	if intermediate {
		s.aux = bm
		return true
	}
	pg := pageOf(pages, s.page)
	if pg == nil || !pageGrow(pg, st.pageStateOf(s.page), int64(ri.y)+int64(bm.H)) {
		return false
	}
	if rc != nil {
		colourDraw(pg, bm, ri, rc)
	} else {
		compose(&pg.Bitmap, bm, ri.x, ri.y, ri.op)
	}
	return true
}

// pageStateOf returns the state of a page, made when there is none.
func (st *state) pageStateOf(page uint32) *pageState {
	ps := st.pageState[page]
	if ps == nil {
		ps = &pageState{endRow: -1}
		st.pageState[page] = ps
	}
	return ps
}

// defaultColours is the default colour set CPDEFCOLS (Amendment 3, Table
// 30).
var defaultColours = [32]uint32{
	0x000000, 0x808080, 0xc0c0c0, 0xffffff, 0xff0000, 0x00ff00, 0x0000ff,
	0xffff00, 0x00ffff, 0xff00ff, 0x800000, 0x008000, 0x000080, 0x808000,
	0x008080, 0x800080, 0xffa500, 0xcccc00, 0x990000, 0x00cc00, 0x009900,
	0xcccc00, 0x999900, 0x660000, 0x0000cc, 0x000099, 0xcc00cc, 0x990099,
	0x00cccc, 0x009999, 0x666666, 0x999999,
}

// DefaultColour returns colour i (0 to 31) of the default colour set of
// T.88 Amendment 3 (CPDEFCOLS, Table 30) as 0xRRGGBB, else NoColour.
func DefaultColour(i uint32) uint32 {
	if i < 32 {
		return defaultColours[i]
	}
	return NoColour
}

// toRGB returns the RGB value (0xRRGGBB) of a colour of ncomp components
// of complen octets each (the most significant octet of each is used):
// one component is a gray level, three or more are R, G and B (the
// colour space is not used).
func toRGB(c []uint32, ncomp, complen int) uint32 {
	sh := 8 * uint(complen-1)
	r := c[0] >> sh & 0xff
	g, b := r, r
	if ncomp >= 3 {
		g, b = c[1]>>sh&0xff, c[2]>>sh&0xff
	}
	return r<<16 | g<<8 | b
}

// referred returns the segments that s refers to, of a type (in the
// order referred to).
func (st *state) referred(s *segment, typ uint8) []*segment {
	var v []*segment
	for _, r := range s.refs {
		if t := st.segs[r]; t != nil && t.typ == typ {
			v = append(v, t)
		}
	}
	return v
}

// regionColours returns the colours of a coloured region (GBCOLS,
// SBCOLS): the default colour set, then the colours of the colour
// palette segments that s refers to, in the order that it refers to
// them.
func (st *state) regionColours(s *segment) []uint32 {
	cols := append([]uint32(nil), defaultColours[:]...)
	for _, c := range st.referred(s, segColourPalette) {
		cols = append(cols, c.colours...)
	}
	return cols
}

// segPalette decodes a colour palette segment (7.4.16): its colours to
// s.colours.
func segPalette(s *segment, d []byte) bool {
	pos := 0
	// the flags: bit 0 tells that one more octet of flags follows
	for {
		if pos >= len(d) {
			return false
		}
		pos++
		if d[pos-1]&1 == 0 {
			break
		}
	}
	if len(d) < pos+6 {
		return false
	}
	ncomp, complen := int(d[pos]), int(d[pos+1])
	nvals := be32(d[pos+2:])
	pos += 6
	if ncomp < 1 || (complen != 1 && complen != 2 && complen != 4) ||
		uint64(nvals)*uint64(ncomp)*uint64(complen) > uint64(len(d)-pos) {
		return false
	}
	s.colours = s.colours[:0]
	c := make([]uint32, ncomp)
	for range nvals {
		for i := range c {
			v := uint32(0)
			for range complen {
				v = v<<8 | uint32(d[pos])
				pos++
			}
			c[i] = v
		}
		s.colours = append(s.colours, toRGB(c, ncomp, complen))
	}
	return true
}

// nextTable returns the next custom table (of the tables segments that a
// segment refers to), or nil.
func nextTable(tabs []*segment, k *int) *huffTable {
	if *k >= len(tabs) || tabs[*k].table == nil {
		return nil
	}
	*k++
	return tabs[*k-1].table
}

// segDict decodes a symbol dictionary segment (7.4.2).
func (st *state) segDict(s *segment, d []byte, budget *int64) bool {
	dicts := st.referred(s, segSymbolDict)
	tabs := st.referred(s, segTables)
	if len(d) < 2 {
		return false
	}
	f := be16(d)
	p := dictParams{huff: f&1 != 0, refagg: f>>1&1 != 0, tmpl: int(f >> 10 & 3), rtemplate: int(f >> 12 & 1)}
	pos, k := 2, 0
	if !p.huff {
		n := 4
		if p.tmpl != 0 {
			n = 1
		}
		if len(d) < pos+2*n {
			return false
		}
		for i := range n {
			p.atx[i], p.aty[i] = int16(int8(d[pos])), int16(int8(d[pos+1]))
			pos += 2
		}
	}
	if p.refagg && p.rtemplate == 0 {
		if len(d) < pos+4 {
			return false
		}
		for i := range 2 {
			p.ratx[i], p.raty[i] = int16(int8(d[pos])), int16(int8(d[pos+1]))
			pos += 2
		}
	}
	if len(d) < pos+8 {
		return false
	}
	p.nex, p.nnew = be32(d[pos:]), be32(d[pos+4:])
	pos += 8
	var in []*Bitmap
	for _, ds := range dicts {
		in = append(in, ds.syms...)
	}
	if len(in) > maxSymbols {
		return false
	}
	p.in = in
	if p.huff {
		pick := func(sel uint32, a, b int) *huffTable {
			switch sel {
			case 0:
				return stdTable(a)
			case 1:
				return stdTable(b)
			case 3:
				return nextTable(tabs, &k)
			}
			return nil
		}
		p.dh = pick(f>>2&3, 4, 5)
		p.dw = pick(f>>4&3, 2, 3)
		p.bmsize, p.agginst = stdTable(1), stdTable(1)
		if f>>6&1 != 0 {
			p.bmsize = nextTable(tabs, &k)
		}
		if f>>7&1 != 0 {
			p.agginst = nextTable(tabs, &k)
		}
		if p.dh == nil || p.dw == nil || p.bmsize == nil || p.agginst == nil {
			return false
		}
	}
	// the bitmap coding contexts (7.4.2.2 steps 3 and 4)
	var gb, gr []mqCx
	if f>>8&1 != 0 {
		if len(dicts) == 0 || !dicts[len(dicts)-1].retained {
			return false
		}
		last := dicts[len(dicts)-1]
		gb, gr = append([]mqCx(nil), last.gb...), append([]mqCx(nil), last.gr...)
	}
	gb0, gr0 := append([]mqCx(nil), gb...), append([]mqCx(nil), gr...)
	if s.page == 0 {
		st.sampleSyms = nil // (as the sample software)
	}
	st.tape.rangeOf(pos, len(d))
	ex, news, rest, ok := st.dictDecode(d[pos:], &p, &gb, &gr, budget)
	if ok {
		s.syms = ex
	}
	if !ok || rest > 0 {
		// The dictionaries of the T.88 sample software (Annex K): if
		// the dictionary does not decode (or its Huffman data does not
		// end at the end of the segment data), decode it again as that
		// software does, with its symbols if the dictionary refers to
		// no dictionary.
		q := p
		q.sample = true
		if len(dicts) == 0 {
			q.in = st.sampleSyms
		}
		var first []tapeEv
		if st.tape != nil {
			first = append([]tapeEv(nil), st.tape.ev...)
			st.tape.clear()
		}
		gb1, gr1 := gb0, gr0
		ex1, news1, _, ok1 := st.dictDecode(d[pos:], &q, &gb1, &gr1, budget)
		switch {
		case ok1:
			st.sample = true
			gb, gr, s.syms, news = gb1, gr1, ex1, news1
		case !ok:
			return false
		case st.tape != nil:
			st.tape.ev = first
		}
	}
	st.sampleSyms = append(st.sampleSyms, news...)
	if len(st.sampleSyms) > maxSymbols {
		return false
	}
	if f>>9&1 != 0 {
		s.retained, s.gb, s.gr = true, gb, gr
	}
	return true
}

// earlierDicts returns the symbols of the symbol dictionaries that came
// before segment s, of its page or of no page, in the order of their
// segment numbers, and false if there are none.
func (st *state) earlierDicts(s *segment) ([]*Bitmap, bool) {
	nums := make([]uint32, 0, len(st.segs))
	for n := range st.segs {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	var syms []*Bitmap
	for _, n := range nums {
		t := st.segs[n]
		if n < s.number && t.typ == segSymbolDict && (t.page == 0 || t.page == s.page) {
			syms = append(syms, t.syms...)
		}
	}
	return syms, len(syms) > 0 && len(syms) <= maxSymbols
}

// textColours returns the colour of each instance of a text region from
// the colour palette IDs of its colour section (6.4.12.2): T.45 data
// with ninst values. The IDs index SBCOLS.
func (st *state) textColours(s *segment, d []byte, ninst uint32) ([]uint32, bool) {
	v, used := t45.Decode(d, int(ninst))
	if used < 0 || v == nil || v.Count() != int(ninst) {
		return nil, false
	}
	if st.tape != nil {
		st.tape.hasT45, st.tape.t45 = true, v
	}
	var cols []uint32
	if v.NComp == 1 {
		sbcols := st.regionColours(s)
		for i := range ninst {
			if v.Vals[i] >= uint32(len(sbcols)) {
				return nil, false
			}
			cols = append(cols, sbcols[v.Vals[i]])
		}
		return cols, true
	}
	// NCOMP must be 1. The T.88 sample software (Annex K, conformance
	// stream TT8) codes the RGB values of the instances (NCOMP 3) in the
	// place of palette IDs: use them as colours.
	if v.NComp < 3 {
		return nil, false
	}
	for i := range int(ninst) {
		cols = append(cols, toRGB(v.Vals[i*v.NComp:], v.NComp, v.CompLen))
	}
	return cols, true
}

// textTables sets the Huffman tables of a text region from its flags
// (7.4.3.1.2), and returns false when one that it needs is missing.
func textTables(p *textParams, hf uint32, tabs []*segment) bool {
	k := 0
	pick := func(sel int) *huffTable {
		switch {
		case sel > 0:
			return stdTable(sel)
		case sel < 0:
			return nextTable(tabs, &k)
		}
		return nil
	}
	p.fs = pick([4]int{6, 7, 0, -1}[hf&3])
	p.ds = pick([4]int{8, 9, 10, -1}[hf>>2&3])
	p.dt = pick([4]int{11, 12, 13, -1}[hf>>4&3])
	for j, t := range []**huffTable{&p.rdw, &p.rdh, &p.rdx, &p.rdy} {
		*t = pick([4]int{14, 15, 0, -1}[hf>>(6+2*j)&3])
	}
	p.rsize = stdTable(1)
	if hf>>14&1 != 0 {
		p.rsize = nextTable(tabs, &k)
	}
	return p.fs != nil && p.ds != nil && p.dt != nil && p.rsize != nil &&
		(!p.refine || (p.rdw != nil && p.rdh != nil && p.rdx != nil && p.rdy != nil))
}

// segText decodes a text region segment (7.4.3).
func (st *state) segText(pages []*Page, s *segment, d []byte, budget *int64) bool {
	ri, ok := regionParse(d)
	if !ok || len(d) < 19 {
		return false
	}
	f := be16(d[17:])
	ds := int(f >> 10 & 31)
	if ds >= 16 {
		ds -= 32
	}
	p := textParams{huff: f&1 != 0, refine: f>>1&1 != 0, strips: 1 << (f >> 2 & 3),
		refcorner: int(f >> 4 & 3), transposed: f>>6&1 != 0, combop: int(f >> 7 & 3),
		defpixel: byte(f >> 9 & 1), dsoffset: ds, rtemplate: int(f >> 15 & 1)}
	pos := 19
	hf := uint32(0)
	if p.huff {
		if len(d) < pos+2 {
			return false
		}
		hf = be16(d[pos:])
		pos += 2
	}
	if p.refine && p.rtemplate == 0 {
		if len(d) < pos+4 {
			return false
		}
		for i := range 2 {
			p.ratx[i], p.raty[i] = int16(int8(d[pos+2*i])), int16(int8(d[pos+2*i+1]))
		}
		pos += 4
	}
	if len(d) < pos+4 {
		return false
	}
	p.ninst = be32(d[pos:])
	pos += 4
	var sbfgcol []uint32
	if ri.colext {
		// the colour section (6.4.12) is at the end of the data:
		// SBCOLSECTSIZE (its size with this field) is the last 4 octets
		if len(d) < pos+4 {
			return false
		}
		csz := int(be32(d[len(d)-4:]))
		if csz < 4 || csz > len(d)-pos {
			return false
		}
		if sbfgcol, ok = st.textColours(s, d[len(d)-csz:len(d)-4], p.ninst); !ok {
			return false
		}
		d = d[:len(d)-csz]
	}
	var syms []*Bitmap
	for _, dd := range st.referred(s, segSymbolDict) {
		syms = append(syms, dd.syms...)
	}
	if len(syms) > maxSymbols {
		return false
	}
	p.w, p.h = ri.w, ri.h
	tabs := st.referred(s, segTables)
	st.tape.rangeOf(pos, len(d))
	var bm, looseBm *Bitmap
	var inst, looseInst []Instance
	var looseTape []tapeEv
	haveLoose := false
	for pass := 0; ; pass++ {
		p.syms = syms
		if st.tape != nil {
			st.tape.clear()
		}
		var gr []mqCx
		cx := textCx{gr: &gr}
		inst = inst[:0]
		var in bitIn
		var m mqDec
		bad := false
		if p.huff {
			if !textTables(&p, hf, tabs) {
				return false
			}
			in = bitIn{d: d[pos:], tape: st.tape}
			if p.sample {
				p.sids = sampleSymCodes(&in, uint32(len(syms)))
				bad = p.sids == nil
			} else {
				p.symcodes = symCodesParse(&in, uint32(len(syms)))
				bad = p.symcodes == nil
			}
		} else {
			if p.codelen = log2up(uint64(len(syms))); p.codelen > maxSymCodeLen {
				return false
			}
			m.init(d[pos:])
		}
		if !bad {
			if bm = st.textDecode(&m, &in, &cx, &p, &inst, budget); bm != nil {
				// Huffman data must end at the end of the segment
				// data. If it does not, the region can be from the
				// sample software: keep this result for the case
				// that the other passes do not decode.
				if !p.huff || p.sample || (in.pos+7)/8 == len(in.d) {
					break
				}
				if !haveLoose {
					haveLoose, looseBm, looseInst = true, bm, append([]Instance(nil), inst...)
					if st.tape != nil {
						looseTape = append([]tapeEv(nil), st.tape.ev...)
					}
				}
			}
		}
		// A text region must refer to its symbol dictionaries. Some
		// encoders (the T.88 sample software of Annex K) do not. If
		// such a region does not decode, decode it again with the
		// dictionaries that came before it, of its page or of no page,
		// in the order of their segment numbers (pass 1). If it still
		// does not decode (or an earlier segment decoded only as the
		// sample software decodes it), decode it as the sample
		// software does, with the symbols of that software (pass 2;
		// refer to textDecode).
		if pass == 0 && len(s.refs) == 0 && !st.sample {
			var any bool
			if syms, any = st.earlierDicts(s); any {
				continue
			}
		}
		if pass < 2 && len(st.sampleSyms) > 0 {
			pass = 1
			p.sample = true
			syms = append([]*Bitmap(nil), st.sampleSyms...)
			continue
		}
		if !haveLoose {
			return false
		}
		bm, inst = looseBm, looseInst
		if st.tape != nil {
			st.tape.ev = looseTape
		}
		p.sample = false
		break
	}
	if p.sample {
		st.sample = true
	}
	if ri.colext {
		if len(inst) != len(sbfgcol) {
			return false
		}
		for i := range inst {
			inst[i].Colour = sbfgcol[i]
		}
	}
	if s.typ == segTextIntermediate {
		// (an intermediate region keeps no colour)
		return st.regionDone(pages, s, &ri, bm, true, nil)
	}
	pg := pageOf(pages, s.page)
	if pg == nil {
		return false
	}
	var rc *regionColour
	if ri.colext {
		rc = &regionColour{inst: inst, text: true}
	}
	r := st.regionDone(pages, s, &ri, bm, false, rc)
	for _, i := range inst {
		i.X += ri.x
		i.Y += ri.y
		pg.Instances = append(pg.Instances, i)
	}
	return r
}

// segPattern decodes a pattern dictionary segment (7.4.4).
func (st *state) segPattern(s *segment, d []byte) bool {
	if len(d) < 7 {
		return false
	}
	st.tape.rangeOf(7, len(d))
	s.syms = st.patternDecode(d[7:], d[0]&1 != 0, int(d[0]>>1&3), int(d[1]), int(d[2]), be32(d[3:]))
	return s.syms != nil
}

// segHalftone decodes a halftone region segment (7.4.5).
func (st *state) segHalftone(pages []*Page, s *segment, d []byte, budget *int64) bool {
	ri, ok := regionParse(d)
	pd := st.referred(s, segPatternDict)
	if !ok || len(d) < 38 || len(pd) == 0 || len(pd[0].syms) == 0 {
		return false
	}
	p := halfParams{w: ri.w, h: ri.h, mmr: d[17]&1 != 0, tmpl: int(d[17] >> 1 & 3), skip: d[17]>>3&1 != 0,
		combop: int(d[17] >> 4 & 7), defpixel: d[17] >> 7 & 1,
		gw: be32(d[18:]), gh: be32(d[22:]), gx: int32(be32(d[26:])), gy: int32(be32(d[30:])),
		rx: int32(int16(be16(d[34:]))), ry: int32(int16(be16(d[36:]))), pats: pd[0].syms}
	if p.combop > opReplace {
		return false
	}
	st.tape.rangeOf(38, len(d))
	bm := st.halftoneDecode(d[38:], &p, budget)
	if bm == nil {
		return false
	}
	inter := s.typ == segHalftoneIntermediate
	if pg := pageOf(pages, s.page); !inter && pg != nil {
		pg.TextOnly = false
	}
	return st.regionDone(pages, s, &ri, bm, inter, nil)
}

// segGeneric decodes a generic region segment (7.4.6); rows is the row
// count of a segment of unknown length (-1 if not). Its pels count
// against *budget.
func (st *state) segGeneric(pages []*Page, s *segment, d []byte, rows int, budget *int64) bool {
	ri, ok := regionParse(d)
	if !ok || len(d) < 18 {
		return false
	}
	pos := 18
	var rc *regionColour
	if ri.colext {
		// GBFGCOLID (6.2.7): the last 4 octets
		if len(d) < pos+4 {
			return false
		}
		id := be32(d[len(d)-4:])
		d = d[:len(d)-4]
		cols := st.regionColours(s)
		if id >= uint32(len(cols)) {
			return false
		}
		rc = &regionColour{fg: cols[id]}
	}
	if rows >= 0 && rows < ri.h {
		ri.h = rows
	}
	p := genParams{mmr: d[17]&1 != 0, tmpl: int(d[17] >> 1 & 3), tpgd: d[17]>>3&1 != 0, w: ri.w, h: ri.h}
	// EXTTEMPLATE (2018 edition): template 0 only
	p.ext = p.tmpl == 0 && d[17]>>4&1 != 0
	// (the pels of the region count against the work limit)
	if *budget -= int64(p.w)*int64(p.h) + 1; *budget < 0 {
		return false
	}
	var bm *Bitmap
	if p.mmr {
		st.tape.rangeOf(pos, len(d))
		bm, _ = st.genericMMR(d[pos:], p.w, p.h)
	} else {
		n := 4
		switch {
		case p.tmpl != 0:
			n = 1
		case p.ext:
			n = 12
		}
		if len(d) < pos+2*n {
			return false
		}
		for i := range n {
			p.atx[i], p.aty[i] = int16(int8(d[pos])), int16(int8(d[pos+1]))
			pos += 2
		}
		st.tape.rangeOf(pos, len(d))
		var m mqDec
		var cx []mqCx
		m.init(d[pos:])
		bm = st.genericDecode(&m, &cx, &p)
	}
	if bm == nil {
		return false
	}
	pg := pageOf(pages, s.page)
	inter := s.typ == segGenericIntermediate
	// the T.88 sample software (Annex K) does not draw a generic region
	// that is not coloured on a coloured page
	if st.sample && pg != nil && pg.Coloured && !ri.colext && !inter {
		return true
	}
	if !inter && pg != nil {
		pg.TextOnly = false
	}
	return st.regionDone(pages, s, &ri, bm, inter, rc)
}

// segRefine decodes a generic refinement region segment (7.4.7). Its
// pels count against *budget.
func (st *state) segRefine(pages []*Page, s *segment, d []byte, budget *int64) bool {
	ri, ok := regionParse(d)
	pg := pageOf(pages, s.page)
	if !ok || len(d) < 18 || pg == nil {
		return false
	}
	pos := 18
	p := refParams{tmpl: int(d[17] & 1), tpgr: d[17]>>1&1 != 0, w: ri.w, h: ri.h}
	if p.tmpl == 0 {
		if len(d) < pos+4 {
			return false
		}
		for i := range 2 {
			p.atx[i], p.aty[i] = int16(int8(d[pos+2*i])), int16(int8(d[pos+2*i+1]))
		}
		pos += 4
	}
	if *budget -= int64(p.w)*int64(p.h) + 1; *budget < 0 {
		return false
	}
	for _, r := range s.refs {
		if t := st.segs[r]; t != nil && t.aux != nil {
			p.ref, t.aux = t.aux, nil
			break
		}
	}
	if p.ref == nil {
		if p.ref = crop(&pg.Bitmap, ri.x, ri.y, ri.w, ri.h); p.ref == nil {
			return false
		}
	}
	st.tape.rangeOf(pos, len(d))
	var m mqDec
	var cx []mqCx
	m.init(d[pos:])
	bm := st.refineDecode(&m, &cx, &p)
	if bm == nil {
		return false
	}
	inter := s.typ == segRefineIntermediate
	if !inter {
		pg.TextOnly = false
	}
	return st.regionDone(pages, s, &ri, bm, inter, nil)
}

// segPage decodes a page information segment (7.4.8).
func (st *state) segPage(pages *[]*Page, s *segment, d []byte) bool {
	if len(d) < 19 || pageOf(*pages, s.page) != nil {
		return false
	}
	w, h := be32(d), be32(d[4:])
	pg := &Page{Number: s.page, XRes: be32(d[8:]), YRes: be32(d[12:]), TextOnly: true, Coloured: d[16]>>7&1 != 0}
	ps := &pageState{defaultPixel: d[16] >> 2 & 1, endRow: -1}
	striping := be16(d[17:])
	if h == 0xffffffff {
		ps.unknownHeight, h = true, 0
		if striping&0x8000 == 0 {
			return false
		}
	}
	if w > 0x7fffffff || h > 0x7fffffff {
		return false
	}
	b := NewBitmap(int(w), int(h), ps.defaultPixel)
	if b == nil || len(*pages) >= 1024 {
		return false
	}
	pg.Bitmap = *b
	*pages = append(*pages, pg)
	st.pageState[s.page] = ps
	return true
}

// segDecode decodes a segment.
func (st *state) segDecode(pages *[]*Page, s *segment, d []byte, rows int, budget *int64) bool {
	switch s.typ {
	case segSymbolDict:
		return st.segDict(s, d, budget)
	case segTextIntermediate, segText, segTextLossless:
		return st.segText(*pages, s, d, budget)
	case segPatternDict:
		return st.segPattern(s, d)
	case segHalftoneIntermediate, segHalftone, segHalftoneLossless:
		return st.segHalftone(*pages, s, d, budget)
	case segGenericIntermediate, segGeneric, segGenericLossless:
		return st.segGeneric(*pages, s, d, rows, budget)
	case segRefineIntermediate, segRefine, segRefineLossless:
		return st.segRefine(*pages, s, d, budget)
	case segPageInfo:
		return st.segPage(pages, s, d)
	case segEndOfPage:
		pg := pageOf(*pages, s.page)
		if pg == nil {
			return false
		}
		ps := st.pageStateOf(s.page)
		if b := &pg.Bitmap; ps.unknownHeight && ps.endRow >= 0 && ps.endRow+1 < b.H {
			b.H = ps.endRow + 1
			b.Px = b.Px[:b.H*b.W]
			if len(pg.Colour) > 0 {
				pg.Colour = pg.Colour[:len(b.Px)]
			}
		}
		pg.Done = true
		return true
	case segEndOfStripe:
		pg := pageOf(*pages, s.page)
		if pg == nil || len(d) < 4 {
			return false
		}
		ps := st.pageStateOf(s.page)
		ps.endRow = int(min(be32(d), 0x7ffffffe))
		return pageGrow(pg, ps, int64(ps.endRow)+1)
	case segEndOfFile:
		st.eof = true
		return true
	case segTables:
		s.table = tableParse(d)
		return s.table != nil
	case segColourPalette:
		return segPalette(s, d)
	}
	return true // profiles, extensions, ...
}

// headerParse parses a segment header (7.2). It returns the segment, its
// data length and the header length, or false.
func headerParse(d []byte) (s segment, dlen uint32, hlen int, ok bool) {
	if len(d) < 11 {
		return s, 0, 0, false
	}
	s.number, s.typ = be32(d), d[4]&63
	pa4 := d[4]>>6&1 != 0
	nref := uint32(d[5] >> 5)
	p := 5
	if nref == 7 {
		if len(d) < p+4 {
			return s, 0, 0, false
		}
		if nref = be32(d[p:]) & 0x1fffffff; nref > uint32(len(d)) {
			return s, 0, 0, false
		}
		p += 4 + int(nref+8)/8
	} else {
		p++
	}
	rsize := 4
	switch {
	case s.number <= 256:
		rsize = 1
	case s.number <= 65536:
		rsize = 2
	}
	pl := 1
	if pa4 {
		pl = 4
	}
	if uint64(p)+uint64(nref)*uint64(rsize)+uint64(pl)+4 > uint64(len(d)) {
		return s, 0, 0, false
	}
	for range nref {
		var r uint32
		switch rsize {
		case 1:
			r = uint32(d[p])
		case 2:
			r = be16(d[p:])
		default:
			r = be32(d[p:])
		}
		s.refs = append(s.refs, r)
		p += rsize
	}
	if pa4 {
		s.page = be32(d[p:])
	} else {
		s.page = uint32(d[p])
	}
	p += pl
	return s, be32(d[p:]), p + 4, true
}

// unknownLength returns the data length of an immediate generic region
// segment of unknown length (7.2.7), and its row count, or false.
func unknownLength(d []byte) (dlen uint32, rows int, ok bool) {
	if len(d) < 18 {
		return 0, 0, false
	}
	mmr := d[17]&1 != 0
	start := 18
	switch {
	case mmr:
	case d[17]>>1&3 != 0:
		start += 2
	case d[17]>>4&1 != 0:
		start += 24
	default:
		start += 8
	}
	for i := start; i+6 <= len(d); i++ {
		if (mmr && d[i] == 0 && d[i+1] == 0) || (!mmr && d[i] == 0xff && d[i+1] == 0xac) {
			r := be32(d[i+2:])
			if r > 0x7fffffff {
				return 0, 0, false
			}
			// a coloured region: GBFGCOLID follows
			n := i + 6
			if d[16]&8 != 0 {
				n += 4
			}
			return uint32(n), int(r), n <= len(d)
		}
	}
	return 0, 0, false
}

// RGB returns the page as RGB, 3 octets a pel, a row after another: the
// colour of each coloured pel, black for the other pels of value 1,
// white for the other pels of value 0.
func (pg *Page) RGB() []byte {
	b := &pg.Bitmap
	col := len(pg.Colour) == len(b.Px)
	rgb := make([]byte, len(b.Px)*3)
	for i, v := range b.Px {
		c := uint32(0xffffff)
		if v != 0 {
			c = 0
		}
		if col && pg.Colour[i] != NoColour {
			c = pg.Colour[i]
		}
		rgb[3*i], rgb[3*i+1], rgb[3*i+2] = byte(c>>16), byte(c>>8), byte(c)
	}
	return rgb
}

// Decoder is a T.88 decoder. Each call to Decode gives it more data: a
// file (D.1 or D.2 organisation, found by its ID string) or a string of
// segments (D.3, embedded). Segments that a call decodes stay known to
// the next calls, so shared data (T.44 SDMc) can come first.
type Decoder struct {
	// Pages are the pages decoded so far.
	Pages []*Page
	st    state
}

// NewDecoder returns a decoder with no segments and no pages.
func NewDecoder() *Decoder {
	return &Decoder{st: state{segs: map[uint32]*segment{}, pageState: map[uint32]*pageState{}}}
}

// Decode decodes more data. It returns true if all the segments in it
// decoded, false for data that is not valid or not complete. Pages
// decoded so far stay in Pages.
func (dc *Decoder) Decode(data []byte) bool {
	st := &dc.st
	budget := int64(16 * MaxPels)
	p := 0
	random := false
	if len(data) >= 9 && bytes.Equal(data[:8], fileID) {
		flags := data[8]
		p = 9
		if flags&2 == 0 {
			p += 4
		}
		random = flags&1 == 0
		if p > len(data) {
			return false
		}
	}
	// keep stores a segment as the decoder knows it
	keep := func(h segment) *segment {
		s := new(segment)
		*s = h
		st.segs[h.number] = s
		return s
	}
	if random {
		// D.2: all the headers, then all the data
		type head struct {
			s    segment
			dlen uint32
		}
		var heads []head
		for p < len(data) {
			s, dlen, hlen, ok := headerParse(data[p:])
			if !ok || dlen == 0xffffffff {
				return false
			}
			p += hlen
			heads = append(heads, head{s, dlen})
			if s.typ == segEndOfFile || len(heads) > 65536 {
				break
			}
		}
		if len(heads) == 0 || heads[len(heads)-1].s.typ != segEndOfFile {
			return false // (D.2: it must end with one)
		}
		q := p
		for _, h := range heads {
			s := keep(h.s)
			if uint64(h.dlen) > uint64(len(data)-q) {
				return false
			}
			if !st.segDecode(&dc.Pages, s, data[q:q+int(h.dlen)], -1, &budget) {
				return false
			}
			q += int(h.dlen)
		}
		return true
	}
	// D.1 and D.3: each header with its data
	for p < len(data) && !st.eof {
		hs, dlen, hlen, ok := headerParse(data[p:])
		if !ok {
			return false
		}
		p += hlen
		rows := -1
		if dlen == 0xffffffff {
			if hs.typ != segGeneric {
				return false
			}
			if dlen, rows, ok = unknownLength(data[p:]); !ok {
				return false
			}
		}
		if uint64(dlen) > uint64(len(data)-p) {
			return false
		}
		s := keep(hs)
		if !st.segDecode(&dc.Pages, s, data[p:p+int(dlen)], rows, &budget) {
			return false
		}
		p += int(dlen)
	}
	return true
}
