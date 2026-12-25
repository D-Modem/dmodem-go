// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import "github.com/D-Modem/dmodem-go/fax/t4"

// Generic region coding (6.2) and generic refinement region coding
// (6.3).

// dec is the state of the decoding of one segment: the tape of Recode,
// or nil.
type dec struct {
	tape *tape
}

// template is the pels of a context, in the order of the context bits
// (the first one is the most significant).
type template struct {
	dx, dy [16]int
	n      int
}

// the generic templates; 127 marks an AT pel, its index in the second
// value
var (
	genT0 = [16][2]int8{
		{127, 3}, {-1, -2}, {0, -2}, {1, -2}, {127, 2}, {127, 1},
		{-2, -1}, {-1, -1}, {0, -1}, {1, -1}, {2, -1}, {127, 0},
		{-4, 0}, {-3, 0}, {-2, 0}, {-1, 0},
	}
	// the extended template: each AT pel at the place of the pel of
	// genT0 that is at its nominal location, so that the SLTP context
	// of TPGD is the same
	genT0x = [16][2]int8{
		{127, 10}, {127, 3}, {127, 1}, {127, 4}, {127, 8}, {127, 11},
		{127, 2}, {-1, -1}, {0, -1}, {1, -1}, {127, 5}, {127, 9},
		{127, 7}, {127, 6}, {127, 0}, {-1, 0},
	}
	genT1 = [][2]int8{
		{-1, -2}, {0, -2}, {1, -2}, {2, -2}, {-2, -1}, {-1, -1},
		{0, -1}, {1, -1}, {2, -1}, {127, 0}, {-3, 0}, {-2, 0}, {-1, 0},
	}
	genT2 = [][2]int8{
		{-1, -2}, {0, -2}, {1, -2}, {-2, -1}, {-1, -1}, {0, -1},
		{1, -1}, {127, 0}, {-2, 0}, {-1, 0},
	}
	genT3 = [][2]int8{
		{-3, -1}, {-2, -1}, {-1, -1}, {0, -1}, {1, -1}, {127, 0},
		{-4, 0}, {-3, 0}, {-2, 0}, {-1, 0},
	}
)

// genTemplate returns the generic region template tmpl with its AT pels;
// with ext and template 0, the extended template of the 2018 edition
// (Figure 3(b): 4 fixed pels and 12 AT pels).
func genTemplate(tmpl int, ext bool, atx, aty *[12]int16) template {
	var src [][2]int8
	switch {
	case tmpl == 0 && ext:
		src = genT0x[:]
	case tmpl == 0:
		src = genT0[:]
	case tmpl == 1:
		src = genT1
	case tmpl == 2:
		src = genT2
	default:
		src = genT3
	}
	t := template{n: len(src)}
	for i, s := range src {
		if s[0] == 127 {
			t.dx[i], t.dy[i] = int(atx[s[1]]), int(aty[s[1]])
		} else {
			t.dx[i], t.dy[i] = int(s[0]), int(s[1])
		}
	}
	return t
}

// context returns the context of pel (x, y) of b with template t.
func context(b *Bitmap, x, y int, t *template) uint32 {
	cx := uint32(0)
	for i := range t.n {
		cx = cx<<1 | uint32(b.At(x+t.dx[i], y+t.dy[i]))
	}
	return cx
}

// sltpCx are the SLTP contexts of TPGD (6.2.5.7).
var sltpCx = [4]uint32{0x9b25, 0x0795, 0x00e5, 0x0195}

// genParams are the parameters of a generic region (Table 2).
type genParams struct {
	mmr       bool
	tmpl      int
	tpgd, ext bool
	w, h      int
	atx, aty  [12]int16
	skip      *Bitmap
}

// genNcx returns the number of contexts of a generic template.
func genNcx(tmpl int) int {
	return 1 << [4]int{16, 13, 10, 10}[tmpl]
}

// growCx makes the contexts at least n long, at their start state.
func growCx(cx *[]mqCx, n int) {
	if len(*cx) < n {
		*cx = make([]mqCx, n)
	}
}

// genericDecode decodes an arithmetically coded generic region (6.2.5)
// with the contexts cx. It returns nil when the data is not valid.
func (d *dec) genericDecode(m *mqDec, cx *[]mqCx, p *genParams) *Bitmap {
	out := NewBitmap(p.w, p.h, 0)
	if out == nil {
		return nil
	}
	growCx(cx, genNcx(p.tmpl))
	var cx0 []mqCx
	if d.tape != nil && d.tape.first(cx) {
		cx0 = append([]mqCx(nil), *cx...)
	}
	t := genTemplate(p.tmpl, p.ext, &p.atx, &p.aty)
	c := *cx
	ltp := 0
	for y := range p.h {
		row := out.Px[y*p.w : (y+1)*p.w]
		if m.overrun() {
			return nil
		}
		if p.tpgd {
			if ltp ^= m.decode(&c[sltpCx[p.tmpl]]); ltp != 0 {
				if y > 0 {
					copy(row, out.Px[(y-1)*p.w:])
				}
				continue
			}
		}
		for x := range p.w {
			if p.skip != nil && p.skip.At(x, y) != 0 {
				continue
			}
			row[x] = byte(m.decode(&c[context(out, x, y, &t)]))
		}
	}
	if d.tape != nil {
		d.tape.gen(cx, cx0, p, out)
	}
	return out
}

// genericEncode encodes a generic region with arithmetic coding (6.2.5),
// with the contexts cx: with the TPGD decisions if p.tpgd, and without
// the pels of the skip mask p.skip (if not nil).
func genericEncode(e *mqEnc, cx *[]mqCx, p *genParams, b *Bitmap) {
	growCx(cx, genNcx(p.tmpl))
	c := *cx
	t := genTemplate(p.tmpl, p.ext, &p.atx, &p.aty)
	ltp := 0
	for y := range b.H {
		row := b.Px[y*b.W : (y+1)*b.W]
		if p.tpgd {
			// a row is typical if it is the same as the row above
			// it (all 0 above the first row)
			typ := 1
			for x := 0; x < b.W && typ != 0; x++ {
				above := byte(0)
				if y > 0 {
					above = b.Px[(y-1)*b.W+x]
				}
				if row[x] != above {
					typ = 0
				}
			}
			e.encode(typ^ltp, &c[sltpCx[p.tmpl]])
			if ltp = typ; ltp != 0 {
				continue
			}
		}
		for x := range b.W {
			if p.skip != nil && p.skip.At(x, y) != 0 {
				continue
			}
			e.encode(int(row[x]), &c[context(b, x, y, &t)])
		}
	}
}

// genericMMR decodes an MMR coded generic region (6.2.6) of w by h pels.
// It returns the region (nil when it is not valid), and the octets that
// it took.
func (d *dec) genericMMR(data []byte, w, h int) (*Bitmap, int) {
	out := NewBitmap(w, h, 0)
	if out == nil {
		return nil, 0
	}
	used := 0
	if w > 0 && h > 0 {
		bits, rows, n := t4.MMRDecode(data, w, h)
		if rows < 0 {
			return nil, 0
		}
		unpack(bits, out)
		used = n
	}
	if d.tape != nil {
		d.tape.mmr(out, used)
	}
	return out, used
}

// refParams are the parameters of a refinement region (Table 6).
type refParams struct {
	tmpl     int
	tpgr     bool
	w, h     int
	ref      *Bitmap
	dx, dy   int
	atx, aty [2]int16
	// sample: the template 0 of the T.88 sample software (Annex K),
	// which has the reference row above the pel in the place of the
	// reference row below it
	sample bool
}

// refNcx returns the number of contexts of a refinement template.
func refNcx(tmpl int) int {
	if tmpl != 0 {
		return 1 << 10
	}
	return 1 << 13
}

// refContext returns the context of pel (x, y) of the refinement region
// b (6.3.5.3): the reference pels first, then the pels of b, each in
// reading order.
func refContext(b *Bitmap, p *refParams, x, y int) uint32 {
	r := p.ref
	rx, ry := x-p.dx, y-p.dy
	var cx uint32
	bit := func(v byte) { cx = cx<<1 | uint32(v) }
	if p.tmpl == 0 {
		bit(r.At(rx+int(p.atx[1]), ry+int(p.aty[1])))
		bit(r.At(rx, ry-1))
		bit(r.At(rx+1, ry-1))
		bit(r.At(rx-1, ry))
		bit(r.At(rx, ry))
		bit(r.At(rx+1, ry))
		below := ry + 1
		if p.sample {
			below = ry - 1
		}
		bit(r.At(rx-1, below))
		bit(r.At(rx, below))
		bit(r.At(rx+1, below))
		bit(b.At(x+int(p.atx[0]), y+int(p.aty[0])))
		bit(b.At(x, y-1))
		bit(b.At(x+1, y-1))
		bit(b.At(x-1, y))
	} else {
		bit(r.At(rx, ry-1))
		bit(r.At(rx-1, ry))
		bit(r.At(rx, ry))
		bit(r.At(rx+1, ry))
		bit(r.At(rx, ry+1))
		bit(r.At(rx+1, ry+1))
		bit(b.At(x-1, y-1))
		bit(b.At(x, y-1))
		bit(b.At(x+1, y-1))
		bit(b.At(x-1, y))
	}
	return cx
}

// sltpGr are the SLTP contexts of TPGR (6.3.5.6, Figures 14 and 15): only
// the reference pel at the place of the current pel is 1. In the bit
// order of refContext, that pel is bit 8 (template 0) or bit 7 (template
// 1).
var sltpGr = [2]uint32{0x0100, 0x0080}

// refUniform tells that the 3 by 3 reference pels around the pel (x, y)
// of a refinement region are all the same (TPGRPIX, 6.3.5.6), and their
// value.
func refUniform(p *refParams, x, y int) (bool, byte) {
	rx, ry := x-p.dx, y-p.dy
	v := p.ref.At(rx, ry)
	for j := -1; j <= 1; j++ {
		for i := -1; i <= 1; i++ {
			if p.ref.At(rx+i, ry+j) != v {
				return false, v
			}
		}
	}
	return true, v
}

// refineDecode decodes a refinement region (6.3.5) with the contexts cx.
// It returns nil when the data is not valid.
func (d *dec) refineDecode(m *mqDec, cx *[]mqCx, p *refParams) *Bitmap {
	out := NewBitmap(p.w, p.h, 0)
	if out == nil {
		return nil
	}
	growCx(cx, refNcx(p.tmpl))
	var cx0 []mqCx
	if d.tape != nil && d.tape.first(cx) {
		cx0 = append([]mqCx(nil), *cx...)
	}
	c := *cx
	ltp := 0
	for y := range p.h {
		if m.overrun() {
			return nil
		}
		if p.tpgr {
			ltp ^= m.decode(&c[sltpGr[p.tmpl]])
		}
		for x := range p.w {
			if ltp != 0 {
				// TPGR: the 3 by 3 reference pels all equal
				if same, v := refUniform(p, x, y); same {
					out.Px[y*p.w+x] = v
					continue
				}
			}
			out.Px[y*p.w+x] = byte(m.decode(&c[refContext(out, p, x, y)]))
		}
	}
	if d.tape != nil {
		d.tape.ref(cx, cx0, p, out)
	}
	return out
}

// refineEncode encodes the refinement region b (6.3.5) with the contexts
// cx, and with the TPGR decisions if p.tpgr.
func refineEncode(e *mqEnc, cx *[]mqCx, p *refParams, b *Bitmap) {
	growCx(cx, refNcx(p.tmpl))
	c := *cx
	ltp := 0
	for y := range b.H {
		row := b.Px[y*b.W : (y+1)*b.W]
		if p.tpgr {
			// the row is typical if each pel with uniform reference
			// pels has their value
			typ := 1
			for x := 0; x < b.W && typ != 0; x++ {
				if same, v := refUniform(p, x, y); same && row[x] != v {
					typ = 0
				}
			}
			e.encode(typ^ltp, &c[sltpGr[p.tmpl]])
			ltp = typ
		}
		for x := range b.W {
			if ltp != 0 {
				if same, _ := refUniform(p, x, y); same {
					continue
				}
			}
			e.encode(int(row[x]), &c[refContext(b, p, x, y)])
		}
	}
}
