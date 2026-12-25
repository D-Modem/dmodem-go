// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package h245

// The aligned variant of X.691 (PER), as far as these messages need
// it: the extension bit of a SEQUENCE and the bits of its optional
// components, the extension bit of a CHOICE and its index in as few
// bits as its root alternatives need, and a constrained whole number.
// A constrained whole number goes in a bit field (a range up to 255),
// in an aligned octet (256) or two (up to 65536), or in as many aligned
// octets as a 2-bit length before them gives (INTEGER (0..4294967295)).
// BOOLEAN is a bit and NULL is nothing. What an encoder of a later
// H.245 adds in the extension of a SEQUENCE or a CHOICE (an open type,
// its length first) is passed over.

// fieldBits returns the bits that a constrained whole number of range
// values takes in a bit field.
func fieldBits(rng uint64) int {
	n := 0
	for n < 32 && uint64(1)<<uint(n) < rng {
		n++
	}
	return n
}

// octets returns the octets that v takes, at least 1.
func octets(v uint32) int {
	n := 1
	for n < 4 && v>>(8*uint(n)) != 0 {
		n++
	}
	return n
}

// writer writes the bits of aligned PER.
type writer struct {
	buf []byte
	n   int
}

// bit writes the bit b.
func (w *writer) bit(b bool) {
	if w.n&7 == 0 {
		w.buf = append(w.buf, 0)
	}
	if b {
		w.buf[len(w.buf)-1] |= 0x80 >> uint(w.n&7)
	}
	w.n++
}

// bits writes the k low bits of v, the most significant first.
func (w *writer) bits(v uint32, k int) {
	for i := k - 1; i >= 0; i-- {
		w.bit(v>>uint(i)&1 != 0)
	}
}

// align moves on to the start of an octet.
func (w *writer) align() { w.n = (w.n + 7) &^ 7 }

// cint writes v in lo..hi, a constrained whole number (X.691 11.5.7).
func (w *writer) cint(v, lo, hi uint32) {
	rng := uint64(hi) - uint64(lo) + 1
	v -= lo
	switch {
	case rng == 1:
	case rng <= 255:
		w.bits(v, fieldBits(rng))
	case rng <= 65536:
		w.align()
		if rng == 256 {
			w.bits(v, 8)
		} else {
			w.bits(v, 16)
		}
	default:
		max := octets(uint32(rng - 1))
		k := octets(v)
		w.cint(uint32(k), 1, uint32(max))
		w.align()
		w.bits(v, 8*k)
	}
}

// choice writes root alternative i of n of a CHOICE with an extension
// marker.
func (w *writer) choice(i, n uint32) {
	w.bit(false)
	w.cint(i, 0, n-1)
}

// done returns the octets, at least one (X.691 11.1).
func (w *writer) done() []byte {
	if len(w.buf) == 0 {
		w.buf = append(w.buf, 0)
	}
	return w.buf
}

// reader reads the bits of aligned PER. ok becomes false when it reads
// past the end, or when the input is not what was expected.
type reader struct {
	p   []byte
	pos int
	ok  bool
}

// newReader returns a reader of p.
func newReader(p []byte) *reader { return &reader{p: p, ok: true} }

// bit reads the next bit (0 past the end).
func (r *reader) bit() bool {
	if r.pos >= 8*len(r.p) {
		r.ok = false
		return false
	}
	b := r.p[r.pos>>3]>>uint(7-r.pos&7)&1 != 0
	r.pos++
	return b
}

// bits reads k bits, the most significant first.
func (r *reader) bits(k int) uint32 {
	var v uint32
	for i := 0; i < k; i++ {
		v <<= 1
		if r.bit() {
			v |= 1
		}
	}
	return v
}

// align moves on to the start of an octet.
func (r *reader) align() { r.pos = (r.pos + 7) &^ 7 }

// cint reads a constrained whole number in lo..hi.
func (r *reader) cint(lo, hi uint32) uint32 {
	rng := uint64(hi) - uint64(lo) + 1
	switch {
	case rng == 1:
		return lo
	case rng <= 255:
		return lo + r.bits(fieldBits(rng))
	case rng <= 65536:
		r.align()
		if rng == 256 {
			return lo + r.bits(8)
		}
		return lo + r.bits(16)
	}
	max := octets(uint32(rng - 1))
	k := int(r.cint(1, uint32(max)))
	r.align()
	return lo + r.bits(8*k)
}

// length reads a length determinant (X.691 11.9.3.6 and 11.9.3.7,
// without fragments).
func (r *reader) length() uint32 {
	r.align()
	if !r.bit() {
		return r.bits(7)
	}
	if !r.bit() {
		return r.bits(14)
	}
	r.ok = false
	return 0
}

// small reads a normally small non-negative whole number (11.6).
func (r *reader) small() uint32 {
	if !r.bit() {
		return r.bits(6)
	}
	if r.length() != 0 {
		return r.bits(8)
	}
	return 0
}

// skipOpen passes over an open type.
func (r *reader) skipOpen() {
	r.pos += 8 * int(r.length())
	if r.pos > 8*len(r.p) {
		r.ok = false
	}
}

// skipExt passes over the extension additions of a SEQUENCE whose
// extension bit is set.
func (r *reader) skipExt() {
	n := r.small() + 1
	present := 0
	for i := uint32(0); i < n; i++ {
		if r.bit() {
			present++
		}
	}
	for i := 0; i < present && r.ok; i++ {
		r.skipOpen()
	}
}

// choice reads a CHOICE with an extension marker: its root alternative,
// or -1 for an alternative of the extension (passed over).
func (r *reader) choice(n uint32) int {
	if r.bit() {
		r.small()
		r.skipOpen()
		return -1
	}
	return int(r.cint(0, n-1))
}
