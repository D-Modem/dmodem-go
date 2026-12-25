// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"container/heap"
	"math"
	"sort"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t45"
)

// The parts of the encoder: segments, Huffman code lengths, connected
// parts, symbol dictionaries, text and generic regions, and symbol
// matching.

// putSegment appends a segment (7.2): its header, then data; *number is
// its segment number, and goes up by one.
func putSegment(o []byte, number *uint32, typ uint8, page uint32, refs []uint32, data []byte) []byte {
	n := *number
	*number++
	o = put32(o, n)
	if page > 255 {
		typ |= 0x40
	}
	o = append(o, typ, byte(len(refs)<<5))
	for _, r := range refs {
		switch {
		case n <= 256:
			o = append(o, byte(r))
		case n <= 65536:
			o = put16(o, r)
		default:
			o = put32(o, r)
		}
	}
	if page > 255 {
		o = put32(o, page)
	} else {
		o = append(o, byte(page))
	}
	o = put32(o, uint32(len(data)))
	return append(o, data...)
}

// regionColoured is the region segment flags of a coloured region
// (7.4.1.5): COLEXTFLAG, and the operator REPLACE that Amendment 3
// requires.
const regionColoured = 8 | opReplace

// putRegion appends a region segment information field (7.4.1), with
// the region segment flags.
func putRegion(o []byte, w, h, x, y int, flags byte) []byte {
	o = put32(o, uint32(w))
	o = put32(o, uint32(h))
	o = put32(o, uint32(x))
	o = put32(o, uint32(y))
	return append(o, flags)
}

// nodeHeap is a heap of Huffman tree nodes by weight, then by node
// number (so that the tree is the same as the one of the C++ encoder).
type nodeHeap struct {
	n []uint32
	w []uint64
}

func (h *nodeHeap) Len() int { return len(h.n) }
func (h *nodeHeap) Less(i, j int) bool {
	a, b := h.n[i], h.n[j]
	return h.w[a] < h.w[b] || (h.w[a] == h.w[b] && a < b)
}
func (h *nodeHeap) Swap(i, j int) { h.n[i], h.n[j] = h.n[j], h.n[i] }
func (h *nodeHeap) Push(x any)    { h.n = append(h.n, x.(uint32)) }
func (h *nodeHeap) Pop() any {
	x := h.n[len(h.n)-1]
	h.n = h.n[:len(h.n)-1]
	return x
}

// huffLengths returns Huffman code lengths (up to maxlen bits) for the
// symbols that have a count in freq; 0 for the others.
func huffLengths(freq []uint64, maxlen uint32) []uint8 {
	f := append([]uint64(nil), freq...)
	lens := make([]uint8, len(freq))
	var used []uint32
	for i, v := range f {
		if v != 0 {
			used = append(used, uint32(i))
		}
	}
	if len(used) == 1 {
		lens[used[0]] = 1
	}
	if len(used) < 2 {
		return lens
	}
	for {
		// the Huffman tree: nodes 0 .. n-1 are the leaves
		n := len(used)
		h := &nodeHeap{w: make([]uint64, 2*n)}
		parent := make([]int, 2*n)
		for k := range parent {
			parent[k] = -1
		}
		for k := range n {
			h.w[k] = f[used[k]]
			h.n = append(h.n, uint32(k))
		}
		heap.Init(h)
		next := uint32(n)
		for h.Len() > 1 {
			a, b := heap.Pop(h).(uint32), heap.Pop(h).(uint32)
			h.w[next] = h.w[a] + h.w[b]
			parent[a], parent[b] = int(next), int(next)
			heap.Push(h, next)
			next++
		}
		maxd := uint32(0)
		for k := range n {
			d := uint32(0)
			for q := parent[k]; q >= 0; q = parent[q] {
				d++
			}
			lens[used[k]] = uint8(min(d, 255))
			maxd = max(maxd, d)
		}
		if maxd <= maxlen {
			return lens
		}
		for _, u := range used {
			f[u] = max(1, f[u]/2)
		}
	}
}

// tableOf returns a table of the prefix codes of lens (B.3), for
// encoding.
func tableOf(lens []uint8) *huffTable {
	t := &huffTable{lines: make([]huffLine, len(lens))}
	for i, l := range lens {
		t.lines[i] = huffLine{int32(i), l, 0, lineNormal}
	}
	t.build()
	return t
}

// putSymCodes appends a symbol ID Huffman table (7.4.3.1.7) for symbol
// code lengths lens; the bits end on an octet boundary.
func putSymCodes(b *bitOut, lens []uint8) {
	type run struct{ code, extra, bits uint32 }
	var runs []run
	for i, n := 0, len(lens); i < n; {
		l, cnt := uint32(lens[i]), 1
		for i+cnt < n && uint32(lens[i+cnt]) == l {
			cnt++
		}
		if l == 0 {
			for cnt >= 11 {
				r := min(cnt, 138)
				runs = append(runs, run{34, uint32(r - 11), 7})
				cnt -= r
				i += r
			}
			if cnt >= 3 {
				runs = append(runs, run{33, uint32(cnt - 3), 3})
				i += cnt
				cnt = 0
			}
		} else {
			runs = append(runs, run{l, 0, 0})
			i++
			cnt--
			for cnt >= 3 {
				r := min(cnt, 6)
				runs = append(runs, run{32, uint32(r - 3), 2})
				cnt -= r
				i += r
			}
		}
		for ; cnt > 0; cnt-- {
			runs = append(runs, run{l, 0, 0})
			i++
		}
	}
	freq := make([]uint64, 35)
	for _, r := range runs {
		freq[r.code]++
	}
	rlen := huffLengths(freq, 15)
	for _, l := range rlen {
		b.put(uint32(l), 4)
	}
	rc := tableOf(rlen)
	for _, r := range runs {
		b.put(rc.codes[r.code], int(rc.lines[r.code].plen))
		b.put(r.extra, int(r.bits))
	}
	b.align()
}

// part is a connected part of the image (8 connected black pels).
type part struct {
	x, y int    // the top left of its bitmap
	sym  uint32 // its symbol (dictionary order)
}

// symKey returns a string that is the same for two bitmaps only if they
// are the same.
func symKey(b *Bitmap) string {
	k := make([]byte, 8, 8+len(b.Px))
	k = append(put32(put32(k[:0], uint32(b.W)), uint32(b.H)), b.Px...)
	return string(k)
}

// findParts returns the connected parts of bm, each with its own bitmap
// (the pels of the part only), and the different bitmaps, or false.
func findParts(bm *Bitmap) ([]part, []*Bitmap, bool) {
	seen := make([]bool, len(bm.Px))
	var stack, pels []int
	index := map[string]uint32{}
	var parts []part
	var syms []*Bitmap
	for y := range bm.H {
		for x := range bm.W {
			i0 := y*bm.W + x
			if bm.Px[i0] == 0 || seen[i0] {
				continue
			}
			x0, x1, y0, y1 := x, x, y, y
			stack = append(stack[:0], i0)
			pels = pels[:0]
			seen[i0] = true
			for len(stack) > 0 {
				i := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				px, py := i%bm.W, i/bm.W
				pels = append(pels, i)
				x0, x1, y0, y1 = min(x0, px), max(x1, px), min(y0, py), max(y1, py)
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						nx, ny := px+dx, py+dy
						if nx < 0 || ny < 0 || nx >= bm.W || ny >= bm.H {
							continue
						}
						if j := ny*bm.W + nx; bm.Px[j] != 0 && !seen[j] {
							seen[j] = true
							stack = append(stack, j)
						}
					}
				}
			}
			s := NewBitmap(x1-x0+1, y1-y0+1, 0)
			if s == nil {
				return nil, nil, false
			}
			for _, i := range pels {
				s.Px[(i/bm.W-y0)*s.W+i%bm.W-x0] = 1
			}
			key := symKey(s)
			id, ok := index[key]
			if !ok {
				if id = uint32(len(syms)); id >= maxSymbols {
					return nil, nil, false
				}
				index[key] = id
				syms = append(syms, s)
			}
			parts = append(parts, part{x0, y0, id})
		}
	}
	return parts, syms, true
}

// putDict returns the data part of a symbol dictionary segment of syms
// (in dictionary order: by height, then by width).
func putDict(syms []*Bitmap, huff bool) []byte {
	n := uint32(len(syms))
	var o []byte
	if huff {
		o = put16(o, 1) // SDHUFF
	} else {
		o = put16(o, 2<<10)    // SDTEMPLATE 2
		o = append(o, 2, 0xff) // SDATX1, SDATY1: the nominal A1
	}
	o = put32(o, n)
	o = put32(o, n)
	prevh := 0
	if huff {
		var b bitOut
		for i := uint32(0); i < n; {
			h, prevw := syms[i].H, 0
			first := i
			totw := 0
			stdTable(4).encode(&b, int32(h-prevh), false)
			prevh = h
			for ; i < n && syms[i].H == h; i++ {
				stdTable(2).encode(&b, int32(syms[i].W-prevw), false)
				prevw = syms[i].W
				totw += syms[i].W
			}
			stdTable(2).encode(&b, 0, true)
			bhc := NewBitmap(totw, h, 0)
			totw = 0
			for k := first; k < i; k++ {
				compose(bhc, syms[k], totw, 0, opOr)
				totw += syms[k].W
			}
			bits := pack(bhc)
			var mmr []byte
			if bhc.W <= 32000 {
				mmr = t4.MMREncode(bits, bhc.W, bhc.H, false)
			}
			if len(mmr) > 0 && len(mmr) < len(bits) {
				stdTable(1).encode(&b, int32(len(mmr)), false)
			} else {
				mmr = bits
				stdTable(1).encode(&b, 0, false)
			}
			b.align()
			b.buf = append(b.buf, mmr...)
			b.n += 8 * len(mmr)
		}
		stdTable(1).encode(&b, 0, false)        // none of SDINSYMS
		stdTable(1).encode(&b, int32(n), false) // all the new ones
		return append(o, b.buf...)
	}
	var e mqEnc
	var iadh, iadw, iaex iaCx
	var gb []mqCx
	gp := genParams{tmpl: 2}
	gp.atx[0], gp.aty[0] = 2, -1
	e.init()
	for i := uint32(0); i < n; {
		h, prevw := syms[i].H, 0
		iaEncode(&e, &iadh, int32(h-prevh), false)
		prevh = h
		for ; i < n && syms[i].H == h; i++ {
			iaEncode(&e, &iadw, int32(syms[i].W-prevw), false)
			prevw = syms[i].W
			genericEncode(&e, &gb, &gp, syms[i])
		}
		iaEncode(&e, &iadw, 0, true)
	}
	iaEncode(&e, &iaex, 0, false)
	iaEncode(&e, &iaex, int32(n), false)
	return e.flush(o, false)
}

// textInst is an instance in a text region: its S and T (REFCORNER
// BOTTOMLEFT), symbol, and the bitmap that it draws (the symbol, or the
// refinement of the symbol if ri).
type textInst struct {
	s, t, strip int
	sym         uint32
	col         uint32 // its colour palette ID
	order       int
	ri          bool
	bm          *Bitmap
}

// instRefine returns the parameters of the refinement of instance t of
// symbol ref (6.4.11), and RDW, RDH (RDX and RDY are 0).
func instRefine(t *textInst, ref *Bitmap) (refParams, int32, int32) {
	rdw, rdh := int32(t.bm.W-ref.W), int32(t.bm.H-ref.H)
	rp := refParams{w: t.bm.W, h: t.bm.H, ref: ref, dx: int(halfDown(rdw)), dy: int(halfDown(rdh)),
		atx: [2]int16{-1, -1}, aty: [2]int16{-1, -1}}
	return rp, rdw, rdh
}

// putText returns the data part of a text region segment for instances
// ins of region (0, top) w by rows, with the dictionary symbols syms;
// with refinement (SBREFINE) if refine; coloured (COLEXTFLAG 1, with the
// colour section of 6.4.12) if colour.
func putText(ins []textInst, w, rows, top int, syms []*Bitmap, huff, refine, colour bool) []byte {
	const strips = 4
	nsyms := uint32(len(syms))
	codelen := log2up(uint64(nsyms))
	sort.Slice(ins, func(i, j int) bool {
		a, b := &ins[i], &ins[j]
		if a.strip != b.strip {
			return a.strip < b.strip
		}
		if a.s != b.s {
			return a.s < b.s
		}
		return a.order < b.order
	})
	k0 := math.MaxInt32
	for _, t := range ins {
		k0 = min(k0, t.strip)
	}
	v0 := max(1, 1-k0) // initial STRIPT: -v0 strips
	flags := byte(opOr)
	if colour {
		flags = regionColoured
	}
	o := putRegion(nil, w, rows, 0, top, flags)
	// LOGSBSTRIPS 2, BOTTOMLEFT, OR, SBRTEMPLATE 0
	o = put16(o, uint32(b2u(huff)|b2u(refine)<<1|2<<2))
	if huff { // B.6, B.8, B.11; B.15 for refinement
		hf := uint32(0)
		if refine {
			hf = 0x1540
		}
		o = put16(o, hf)
	}
	if refine { // SBRAT: the nominal pels
		o = append(o, 0xff, 0xff, 0xff, 0xff)
	}
	o = put32(o, uint32(len(ins)))
	// each walks the strips and instances in their order
	type coder struct {
		dt, fs, ds func(v int32, oob bool)
		inst       func(t *textInst, k int)
	}
	walk := func(c coder) {
		firsts := 0
		c.dt(int32(v0), false)
		prevk := -v0
		for i := 0; i < len(ins); {
			k, curs := ins[i].strip, 0
			c.dt(int32(k-prevk), false)
			prevk = k
			for first := true; i < len(ins) && ins[i].strip == k; i++ {
				if first {
					c.fs(int32(ins[i].s-firsts), false)
					firsts, first = ins[i].s, false
				} else {
					c.ds(int32(ins[i].s-curs), false)
				}
				c.inst(&ins[i], k)
				curs = ins[i].s + ins[i].bm.W - 1
			}
			c.ds(0, true)
		}
	}
	if huff {
		var b bitOut
		var gr []mqCx
		freq := make([]uint64, nsyms)
		for _, t := range ins {
			freq[t.sym]++
		}
		lens := huffLengths(freq, 31)
		putSymCodes(&b, lens)
		ids := tableOf(lens)
		tab := func(n int) func(int32, bool) {
			return func(v int32, oob bool) { stdTable(n).encode(&b, v, oob) }
		}
		walk(coder{dt: tab(11), fs: tab(6), ds: tab(8), inst: func(t *textInst, k int) {
			b.put(uint32(t.t-k*strips), 2)
			b.put(ids.codes[t.sym], int(ids.lines[t.sym].plen))
			if refine {
				b.put(uint32(b2u(t.ri)), 1)
			}
			if !t.ri {
				return
			}
			// the refinement data: its own MQ coded octets, after
			// RSIZE (B.1)
			rp, rdw, rdh := instRefine(t, syms[t.sym])
			for _, v := range []int32{rdw, rdh, 0, 0} {
				stdTable(15).encode(&b, v, false)
			}
			var sub mqEnc
			sub.init()
			refineEncode(&sub, &gr, &rp, t.bm)
			rd := sub.flush(nil, false)
			stdTable(1).encode(&b, int32(len(rd)), false)
			b.align()
			b.buf = append(b.buf, rd...)
			b.n += 8 * len(rd)
		}})
		o = append(o, b.buf...)
	} else {
		var e mqEnc
		var dt, fs, ds, it, ri, rdwCx, rdhCx, rdxCx, rdyCx iaCx
		id := make([]mqCx, 1<<codelen)
		var gr []mqCx
		e.init()
		ia := func(c *iaCx) func(int32, bool) {
			return func(v int32, oob bool) { iaEncode(&e, c, v, oob) }
		}
		walk(coder{dt: ia(&dt), fs: ia(&fs), ds: ia(&ds), inst: func(t *textInst, k int) {
			iaEncode(&e, &it, int32(t.t-k*strips), false)
			iaidEncode(&e, id, codelen, t.sym)
			if refine {
				iaEncode(&e, &ri, int32(b2u(t.ri)), false)
			}
			if !t.ri {
				return
			}
			rp, rdw, rdh := instRefine(t, syms[t.sym])
			iaEncode(&e, &rdwCx, rdw, false)
			iaEncode(&e, &rdhCx, rdh, false)
			iaEncode(&e, &rdxCx, 0, false)
			iaEncode(&e, &rdyCx, 0, false)
			refineEncode(&e, &gr, &rp, t.bm)
		}})
		o = e.flush(o, false)
	}
	if colour {
		// the colour section: the palette ID of each instance (T.45,
		// NCOMP 1, COMPLEN 1), then SBCOLSECTSIZE
		v := &t45.Values{NComp: 1, CompLen: 1}
		for _, t := range ins {
			v.Vals = append(v.Vals, t.col)
		}
		cs := t45.Encode(v, nil)
		o = append(o, cs...)
		o = put32(o, uint32(len(cs))+4)
	}
	return o
}

// extAT are the nominal AT pels of the extended template (Table 5).
var extAT = [12][2]int8{
	{-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {1, -2}, {2, -1},
	{-3, 0}, {-4, 0}, {2, -2}, {3, -1}, {-2, -2}, {-3, -1},
}

// putGeneric returns the data part of a generic region segment for the
// stripe rows of bm from top: MMR, or arithmetic coding with GBTEMPLATE
// 2 or (ext) the extended template. If col is not NoColour, the region
// is coloured, with GBFGCOLID col. It returns nil when bm cannot be
// coded.
func putGeneric(bm *Bitmap, top, rows int, mmr, ext bool, col uint32) []byte {
	p := crop(bm, 0, top, bm.W, rows)
	flags := byte(opOr)
	if col != NoColour {
		flags = regionColoured
	}
	o := putRegion(nil, bm.W, rows, 0, top, flags)
	switch {
	case mmr:
		if bm.W > 32000 {
			return nil
		}
		o = append(o, 1)
		o = append(o, t4.MMREncode(pack(p), p.W, p.H, false)...)
	case ext:
		gp := genParams{tmpl: 0, ext: true}
		o = append(o, 0x10) // GBTEMPLATE 0, EXTTEMPLATE, no TPGD
		for i, a := range extAT {
			gp.atx[i], gp.aty[i] = int16(a[0]), int16(a[1])
			o = append(o, byte(a[0]), byte(a[1]))
		}
		var e mqEnc
		var cx []mqCx
		e.init()
		genericEncode(&e, &cx, &gp, p)
		o = e.flush(o, false)
	default:
		gp := genParams{tmpl: 2}
		gp.atx[0], gp.aty[0] = 2, -1
		o = append(o, 2<<1, 2, 0xff) // GBTEMPLATE 2, no TPGD
		var e mqEnc
		var cx []mqCx
		e.init()
		genericEncode(&e, &cx, &gp, p)
		o = e.flush(o, false)
	}
	if col != NoColour {
		o = put32(o, col) // GBFGCOLID
	}
	return o
}

// symDiff returns the weighted difference of a and b, with the pel (i,
// j) of b on the pel (i + ox, j + oy) of a. Each pel that is different
// counts 1, and 1 more for each of its 8 neighbours that is different
// too. It returns -1 as soon as the count is more than limit.
func symDiff(a, b *Bitmap, ox, oy int, limit int64) int64 {
	x0, y0 := min(0, ox), min(0, oy)
	x1, y1 := max(a.W, ox+b.W), max(a.H, oy+b.H)
	w, h := x1-x0, y1-y0
	d := make([]byte, w*h)
	n := int64(0)
	for y := range h {
		for x := range w {
			v := a.At(x+x0, y+y0) ^ b.At(x+x0-ox, y+y0-oy)
			d[y*w+x] = v
			n += int64(v)
		}
		if n > limit {
			return -1
		}
	}
	for y := range h {
		for x := range w {
			if d[y*w+x] == 0 {
				continue
			}
			for j := max(0, y-1); j <= min(h-1, y+1); j++ {
				for i := max(0, x-1); i <= min(w-1, x+1); i++ {
					if (i != x || j != y) && d[j*w+i] != 0 {
						n++
					}
				}
			}
			if n > limit {
				return -1
			}
		}
	}
	return n
}

// matchSyms gives each symbol of found a dictionary symbol: the result i
// is the index in *reps of the symbol for found[i]. *reps starts with
// the symbols of a shared dictionary; the encoder adds the others. With
// permille 0 only the same symbols match; else two symbols match if
// their sizes differ by 2 pels or fewer and their weighted difference
// (symDiff, centres on the same pel) is permille a 1000 pels of the
// symbol or less.
func matchSyms(found []*Bitmap, permille int, reps *[]*Bitmap) []uint32 {
	exact := map[string]uint32{}
	type size struct{ w, h int }
	bySize := map[size][]uint32{}
	for i, r := range *reps {
		if _, ok := exact[symKey(r)]; !ok {
			exact[symKey(r)] = uint32(i)
		}
		bySize[size{r.W, r.H}] = append(bySize[size{r.W, r.H}], uint32(i))
	}
	// black is the count of black pels of each symbol: the difference
	// of two symbols is at least the difference of their counts
	var black []int64
	count := func(b *Bitmap) int64 {
		n := int64(0)
		for _, v := range b.Px {
			n += int64(v)
		}
		return n
	}
	for _, r := range *reps {
		black = append(black, count(r))
	}
	cls := make([]uint32, len(found))
	for i, f := range found {
		if c, ok := exact[symKey(f)]; ok {
			cls[i] = c
			continue
		}
		nf := count(f)
		best, limit := int64(-1), int64(f.W)*int64(f.H)*int64(permille)/1000
		c := uint32(0)
		for dw := -2; permille > 0 && dw <= 2; dw++ {
			for dh := -2; dh <= 2; dh++ {
				for _, r := range bySize[size{f.W + dw, f.H + dh}] {
					rb := (*reps)[r]
					lim := limit
					if best >= 0 {
						lim = best - 1
					}
					if nb := black[r]; nf-nb > lim || nb-nf > lim {
						continue
					}
					d := symDiff(f, rb, int(halfDown(int32(f.W-rb.W))), int(halfDown(int32(f.H-rb.H))), lim)
					if d >= 0 && (best < 0 || d < best) {
						best, c = d, r
					}
				}
			}
		}
		if best < 0 {
			c = uint32(len(*reps))
			*reps = append(*reps, f)
			black = append(black, nf)
			bySize[size{f.W, f.H}] = append(bySize[size{f.W, f.H}], c)
		}
		cls[i] = c
	}
	return cls
}
