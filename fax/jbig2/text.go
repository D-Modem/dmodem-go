// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import "math"

// Text regions (6.4).

// REFCORNER values (7.4.3.1.1)
const (
	cornerBL = iota
	cornerTL
	cornerBR
	cornerTR
)

// sampleCodes are the prefix codes of the T.88 sample software (Annex
// K), which are not the codes of B.3: a code is found in the order of
// order (by length, then by index), each code read bit by bit.
type sampleCodes struct {
	v, l, order []uint32
}

// decode decodes one code from in. It returns its index, or false.
func (s *sampleCodes) decode(in *bitIn) (uint32, bool) {
	data, have := uint32(0), uint32(0)
	ok := true
	for _, k := range s.order {
		if s.l[k] > have {
			data = data<<(s.l[k]-have) | in.bits(int(s.l[k]-have), &ok)
			have = s.l[k]
		}
		if !ok {
			return 0, false
		}
		if data == s.v[k] {
			return k, true
		}
	}
	return 0, false
}

// sort makes order from l: the indexes of lengths 1 to maxlen, by length,
// then by index.
func (s *sampleCodes) sort(maxlen uint32) {
	s.order = s.order[:0]
	for n := uint32(1); n <= maxlen; n++ {
		for k, l := range s.l {
			if l == n {
				s.order = append(s.order, uint32(k))
			}
		}
	}
}

// textCx are the contexts of the text region procedure.
type textCx struct {
	dt, fs, ds, it, ri, rdw, rdh, rdx, rdy iaCx
	id                                     []mqCx  // IAID: 1 << codelen of them
	gr                                     *[]mqCx // the refinement contexts
}

// textParams are the parameters of a text region (Table 9).
type textParams struct {
	huff, refine, transposed bool
	refcorner                int
	combop                   int
	defpixel                 byte
	rtemplate                int
	strips, dsoffset, w, h   int
	ninst                    uint32
	syms                     []*Bitmap
	codelen                  uint32 // IAID bits (arithmetic)
	symcodes                 *huffTable
	fs, ds, dt               *huffTable
	rdw, rdh, rdx, rdy       *huffTable
	rsize                    *huffTable
	ratx, raty               [2]int16
	// sample: decode as the T.88 sample software does (Annex K; refer
	// to textDecode), with the symbol ID codes sids (Huffman)
	sample bool
	sids   *sampleCodes
}

// textValue decodes one value of the text region procedure: with table t
// (Huffman) or the IAx procedure ia. It returns the value, and 0, 1 for
// OOB, or -1.
func (d *dec) textValue(p *textParams, m *mqDec, in *bitIn, t *huffTable, ia *iaCx) (int32, int) {
	if p.huff {
		if t == nil {
			return 0, -1
		}
		return t.decode(in)
	}
	return d.iaDecode(m, ia)
}

// halfDown returns floor(v / 2).
func halfDown(v int32) int32 {
	if v >= 0 {
		return v / 2
	}
	return -((-v + 1) / 2)
}

// textRefine decodes a refinement of ibo that is coded in a text region
// or a symbol dictionary (6.4.11, 6.5.8.2.2): w by h pels, the reference
// at (dx, dy). With Huffman coding, the refinement data is rsize octets
// that start at the next octet of in. It returns nil when the data is
// not valid.
func (d *dec) textRefine(p *textParams, m *mqDec, in *bitIn, cx *textCx, ibo *Bitmap,
	w, h, dx, dy int, rsize int32) *Bitmap {
	rp := refParams{tmpl: p.rtemplate, sample: p.sample, w: w, h: h, ref: ibo, dx: dx, dy: dy,
		atx: p.ratx, aty: p.raty}
	if w < 0 || h < 0 {
		return nil
	}
	if !p.huff {
		return d.refineDecode(m, cx.gr, &rp)
	}
	in.align()
	at := in.octet()
	if rsize < 0 || at+int(rsize) > len(in.d) {
		return nil
	}
	var sub mqDec
	sub.init(in.d[at : at+int(rsize)])
	d.tape.mark(tapeSub)
	bm := d.refineDecode(&sub, cx.gr, &rp)
	if bm == nil {
		return nil
	}
	d.tape.mark(tapeSubEnd)
	in.pos = (at + int(rsize)) * 8
	return bm
}

// fits32 tells that v is within half of the range of an int32.
func fits32(v int64) bool { return v >= math.MinInt32/2 && v <= math.MaxInt32/2 }

// textDecode decodes a text region (6.4.5) into a bitmap. Each symbol
// instance goes to inst (if not nil), its position relative to the
// region. *budget is the number of pels that the drawing may still
// take. It returns nil when the data is not valid.
//
// With p.sample, it decodes as the T.88 sample software (Annex K) codes:
// no IAIT with refinement; T is CURT + SBSTRIPS (Huffman, or arithmetic
// with IAIT) or 0, not STRIPT + CURT; only the first instance of the
// region has IAFS; the Huffman symbol IDs use p.sids.
func (d *dec) textDecode(m *mqDec, in *bitIn, cx *textCx, p *textParams, inst *[]Instance, budget *int64) *Bitmap {
	out := NewBitmap(p.w, p.h, p.defpixel)
	if out == nil || p.ninst > maxInstances {
		return nil
	}
	logstrips := int(log2up(uint64(p.strips)))
	if !p.huff && len(cx.id) < 1<<p.codelen {
		cx.id = make([]mqCx, 1<<p.codelen)
	}
	v, r := d.textValue(p, m, in, p.dt, &cx.dt)
	if r != 0 {
		return nil
	}
	stript := -int64(v) * int64(p.strips)
	var firsts, curs int64
	n := uint32(0)
	ok, regionFirst := true, true
	for n < p.ninst {
		first := true
		if v, r = d.textValue(p, m, in, p.dt, &cx.dt); r != 0 {
			return nil
		}
		stript += int64(v) * int64(p.strips)
		for {
			// the sample software decodes FS for the first instance
			// of the region only, and DS for the first instance of
			// each strip after it
			if (p.sample && regionFirst) || (!p.sample && first) {
				if v, r = d.textValue(p, m, in, p.fs, &cx.fs); r != 0 {
					return nil
				}
				firsts += int64(v)
				curs = firsts
				regionFirst = false
			} else {
				v, r = d.textValue(p, m, in, p.ds, &cx.ds)
				if r == 1 {
					break
				}
				if r < 0 {
					return nil
				}
				curs += int64(v) + int64(p.dsoffset)
			}
			first = false
			// the sample software does not code IAIT with refinement
			var curt int32
			if p.strips > 1 && !(p.sample && p.refine && !p.huff) {
				if p.huff {
					curt = int32(in.bits(logstrips, &ok))
				} else if curt, r = d.iaDecode(m, &cx.it); r != 0 {
					return nil
				}
			}
			if !ok {
				return nil
			}
			ti := stript + int64(curt)
			// the sample software does not add STRIPT: T is CURT +
			// SBSTRIPS (Huffman, or arithmetic with IAIT), or 0
			if p.sample {
				ti = 0
				if p.huff || (!p.refine && p.strips > 1) {
					ti = int64(curt) + int64(p.strips)
				}
			}
			var id uint32
			switch {
			case p.huff && p.sids != nil:
				if id, ok = p.sids.decode(in); !ok {
					return nil
				}
			case p.huff:
				if v, r = p.symcodes.decode(in); r != 0 {
					return nil
				}
				id = uint32(v)
			default:
				id = d.iaidDecode(m, &cx.id, p.codelen)
			}
			if id >= uint32(len(p.syms)) || p.syms[id] == nil {
				return nil
			}
			ri := int32(0)
			if p.refine {
				if p.huff {
					if ri = int32(in.bit()); ri < 0 {
						return nil
					}
				} else if ri, r = d.iaDecode(m, &cx.ri); r != 0 {
					return nil
				}
			}
			ib := p.syms[id]
			if ri != 0 {
				var vals [4]int32
				for k, t := range []*huffTable{p.rdw, p.rdh, p.rdx, p.rdy} {
					ia := [4]*iaCx{&cx.rdw, &cx.rdh, &cx.rdx, &cx.rdy}[k]
					if vals[k], r = d.textValue(p, m, in, t, ia); r != 0 {
						return nil
					}
				}
				rsize := int32(0)
				if p.huff {
					if rsize, r = p.rsize.decode(in); r != 0 {
						return nil
					}
					d.tape.sizeNext()
				}
				rdw, rdh, rdx, rdy := vals[0], vals[1], vals[2], vals[3]
				if ib = d.textRefine(p, m, in, cx, ib, int(int64(ib.W)+int64(rdw)), int(int64(ib.H)+int64(rdh)),
					int(halfDown(rdw)+rdx), int(halfDown(rdh)+rdy), rsize); ib == nil {
					return nil
				}
			}
			right := p.refcorner == cornerTR || p.refcorner == cornerBR
			bottom := p.refcorner == cornerBL || p.refcorner == cornerBR
			switch {
			case !p.transposed && right:
				curs += int64(ib.W) - 1
			case p.transposed && bottom:
				curs += int64(ib.H) - 1
			}
			x, y := curs, ti
			if p.transposed {
				x, y = ti, curs
			}
			if right {
				x -= int64(ib.W) - 1
			}
			if bottom {
				y -= int64(ib.H) - 1
			}
			if !fits32(x) || !fits32(y) {
				return nil
			}
			if *budget -= compose(out, ib, int(x), int(y), p.combop) + 1; *budget < 0 {
				return nil
			}
			if inst != nil {
				*inst = append(*inst, Instance{X: int(x), Y: int(y), Bm: ib, Colour: NoColour})
			}
			switch {
			case !p.transposed && !right:
				curs += int64(ib.W) - 1
			case p.transposed && !bottom:
				curs += int64(ib.H) - 1
			}
			if n++; n > p.ninst {
				return nil
			}
			if !fits32(curs) || !fits32(stript) {
				return nil
			}
		}
	}
	return out
}

// symCodesParse returns the symbol ID Huffman table of a text region
// (7.4.3.1.7), for nsyms symbols, from in (nil when it is not valid); in
// is left at the next octet boundary.
func symCodesParse(in *bitIn, nsyms uint32) *huffTable {
	var rc huffTable
	ok := true
	for k := range 35 {
		rc.lines = append(rc.lines, huffLine{int32(k), uint8(in.bits(4, &ok)), 0, lineNormal})
	}
	if !ok || !rc.build() {
		return nil
	}
	lens := make([]uint8, nsyms)
	for i := uint32(0); i < nsyms; {
		r, res := rc.decode(in)
		if res != 0 {
			return nil
		}
		if r < 32 {
			lens[i] = uint8(r)
			i++
			continue
		}
		var rep uint32
		var n uint8
		switch r {
		case 32:
			if i == 0 {
				return nil
			}
			rep, n = in.bits(2, &ok)+3, lens[i-1]
		case 33:
			rep = in.bits(3, &ok) + 3
		default:
			rep = in.bits(7, &ok) + 11
		}
		if !ok || i+rep > nsyms {
			return nil
		}
		for ; rep > 0; rep-- {
			lens[i] = n
			i++
		}
	}
	in.align()
	t := &huffTable{lines: make([]huffLine, nsyms)}
	for i := range nsyms {
		t.lines[i] = huffLine{int32(i), lens[i], 0, lineNormal}
	}
	if !t.build() {
		return nil
	}
	return t
}

// sampleSymCodes returns the symbol ID codes of a Huffman text region as
// the T.88 sample software codes them (Annex K): the 35 run code lengths
// of 7.4.3.1.7, but with codes that go up by one in each length and
// double one time only from one length to the next length that is used;
// the run code of each symbol is its code length (no repeats); and the
// code of a symbol is the run code of its length, then a count of the
// earlier symbols of that length in that many bits. in is left at the
// next octet boundary. It returns nil when it is not valid.
func sampleSymCodes(in *bitIn, nsyms uint32) *sampleCodes {
	var rc sampleCodes
	cnt := make([]uint32, 35)
	ok := true
	for range 35 {
		rc.l = append(rc.l, in.bits(4, &ok))
	}
	if !ok {
		return nil
	}
	rc.v = make([]uint32, 35)
	rc.sort(15)
	code := uint32(0)
	for k := 0; k < len(rc.order); {
		n := rc.l[rc.order[k]]
		for k < len(rc.order) && rc.l[rc.order[k]] == n {
			rc.v[rc.order[k]] = code
			code++
			k++
		}
		code *= 2
	}
	t := &sampleCodes{v: make([]uint32, nsyms), l: make([]uint32, nsyms)}
	for i := range nsyms {
		r, good := rc.decode(in)
		if !good || rc.l[r]+r > 32 || (r < 32 && cnt[r]>>r != 0) {
			return nil
		}
		t.v[i] = uint32(uint64(rc.v[r])<<r + uint64(cnt[r]))
		cnt[r]++
		t.l[i] = rc.l[r] + r
	}
	t.sort(32)
	in.align()
	return t
}
