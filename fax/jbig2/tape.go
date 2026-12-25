// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import "github.com/D-Modem/dmodem-go/fax/t45"

// The tape of Recode: the coding decisions of a segment, as the decoder
// reads them. Recode codes them again with the coders of the encoder.

// the kinds of tape events
const (
	tapeInt    = iota // an IAx value (or OOB)
	tapeIAID          // an IAID value
	tapeGen           // a generic region, arithmetic coding
	tapeRef           // a refinement region
	tapeHuff          // a value (or OOB) of a Huffman table
	tapeBits          // bits that are not in a Huffman code
	tapeAlign         // to the next octet boundary
	tapeMMR           // an MMR coded bitmap
	tapeRaw           // a bitmap that is not coded (BMSIZE 0)
	tapeSub           // the start of arithmetic data in Huffman data
	tapeSubEnd        // its end
)

// tapeEv is one event of a tape.
type tapeEv struct {
	kind uint8
	// size (on a tapeHuff value): the value is the size in octets of
	// the data of the next events (tapeAlign, then tapeMMR or tapeSub
	// to tapeSubEnd)
	size bool
	oob  bool
	v    int32
	n    uint32 // bits; IAID length; MMR octets
	cx   any    // the decoder's contexts (*iaCx or *[]mqCx)
	cx0  []mqCx // their state at the first use
	tab  *huffTable
	bm   *Bitmap
	gp   *genParams
	rp   *refParams
}

// tape is the coding decisions of one segment, as the decoder reads
// them.
type tape struct {
	ev []tapeEv
	// a copy of each Huffman table, and the contexts used so far
	tables map[*huffTable]*huffTable
	seen   map[any]bool
	// the coded data: octets at to end of the segment data; the octets
	// before at are parameters, and the octets from end are a colour
	// section (t45 if hasT45, or a copy)
	at, end int
	coded   bool
	hasT45  bool
	t45     *t45.Values
}

// clear starts the events again (for one more decoding pass).
func (t *tape) clear() {
	t.ev = t.ev[:0]
	t.tables = map[*huffTable]*huffTable{}
	t.seen = map[any]bool{}
}

// add returns a new event of a kind on the tape.
func (t *tape) add(kind uint8) *tapeEv {
	t.ev = append(t.ev, tapeEv{kind: kind})
	return &t.ev[len(t.ev)-1]
}

// mark puts an event with no data: tapeSub or tapeSubEnd.
func (t *tape) mark(kind uint8) {
	if t != nil {
		t.add(kind)
	}
}

// sizeNext tells that the last value (a tapeHuff) is the size of the
// data that follows.
func (t *tape) sizeNext() {
	if t != nil && len(t.ev) > 0 && t.ev[len(t.ev)-1].kind == tapeHuff {
		t.ev[len(t.ev)-1].size = true
	}
}

// first tells that the contexts cx are not on the tape yet.
func (t *tape) first(cx any) bool { return !t.seen[cx] }

// int puts an IAx value v, or OOB (r 1); r -1 (an error) is not put.
func (t *tape) int(ia *iaCx, v int32, r int) {
	if r < 0 {
		return
	}
	e := t.add(tapeInt)
	e.cx, e.v, e.oob = ia, v, r == 1
}

// iaid puts an IAID value v of n bits.
func (t *tape) iaid(cx *[]mqCx, n, v uint32) {
	e := t.add(tapeIAID)
	e.cx, e.n, e.v = cx, n, int32(v)
}

// bits puts n bits (the value v) that are not in a Huffman code.
func (t *tape) bits(n, v uint32) {
	e := t.add(tapeBits)
	e.n, e.v = n, int32(v)
}

// align puts a skip to the next octet boundary.
func (t *tape) align() { t.add(tapeAlign) }

// huff puts a value v (or OOB, r 1) of table tb; r -1 (an error) is not
// put.
func (t *tape) huff(tb *huffTable, v int32, r int) {
	if r < 0 {
		return
	}
	c := t.tables[tb]
	if c == nil {
		cp := *tb
		c = &cp
		t.tables[tb] = c
	}
	e := t.add(tapeHuff)
	e.tab, e.v, e.oob = c, v, r == 1
}

// cloneBitmap returns a copy of a bitmap (nil: nil).
func cloneBitmap(b *Bitmap) *Bitmap {
	if b == nil {
		return nil
	}
	c := *b
	c.Px = append([]byte(nil), b.Px...)
	return &c
}

// gen puts the generic region bm, decoded with the contexts cx (cx0
// before the first use of cx) and the parameters p.
func (t *tape) gen(cx *[]mqCx, cx0 []mqCx, p *genParams, bm *Bitmap) {
	e := t.add(tapeGen)
	gp := *p
	gp.skip = cloneBitmap(p.skip)
	e.cx = cx
	if t.first(cx) {
		e.cx0 = cx0
	}
	t.seen[cx] = true
	e.gp, e.bm = &gp, cloneBitmap(bm)
}

// ref puts the refinement region bm, decoded with the contexts cx (cx0
// before the first use of cx) and the parameters p.
func (t *tape) ref(cx *[]mqCx, cx0 []mqCx, p *refParams, bm *Bitmap) {
	e := t.add(tapeRef)
	rp := *p
	rp.ref = cloneBitmap(p.ref)
	e.cx = cx
	if t.first(cx) {
		e.cx0 = cx0
	}
	t.seen[cx] = true
	e.rp, e.bm = &rp, cloneBitmap(bm)
}

// mmr puts the MMR coded bitmap bm, of used octets.
func (t *tape) mmr(bm *Bitmap, used int) {
	e := t.add(tapeMMR)
	e.bm, e.n = cloneBitmap(bm), uint32(used)
}

// raw puts the bitmap bm, not coded.
func (t *tape) raw(bm *Bitmap) { t.add(tapeRaw).bm = cloneBitmap(bm) }

// rangeOf tells that the coded data of the segment is the octets at to
// end of its data.
func (t *tape) rangeOf(at, end int) {
	if t != nil {
		t.coded, t.at, t.end = true, at, end
	}
}
