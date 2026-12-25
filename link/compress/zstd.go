// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"container/heap"
	"slices"
)

// Zstandard compression (RFC 8878) for the link layer (Annex F of
// V.cvm), one direction: an encoder or a decoder. It is a port of
// link/zstd_codec.cpp of the C++ modem, and its encoder gives the same
// octets.
//
// The decoder takes any Zstandard frame: raw, RLE and compressed
// blocks; literals raw, RLE or Huffman coded; sequences with
// predefined, RLE, FSE coded or repeated tables; the repeat offsets; a
// raw content or a formatted dictionary; skippable frames. It skips the
// checksum (the link has its FCS). A far end controls the octets, so
// the decoder sets limits: a block gives 128 kB at the most, a frame
// gives no more than its content size, and the window of a frame is not
// larger than the one of Init (the window agreed in XID).
//
// The encoder is small: a hash chain over the window with a lazy match,
// the repeat offsets, literals raw, RLE or Huffman coded, and each
// sequence table the predefined one, the last one again or a new one,
// whichever costs least. It sends one frame from the start of the call
// that does not end: a block at each flush (and each block size of
// characters).

// The limits of zstd.
const (
	ZstdWindowLog    = 15   // the window of V.cvm: 32 kB
	ZstdBlock        = 1024 // the largest block of the encoder
	ZstdMaxWindowLog = 23   // the largest window of the decoder (8 MB)
	ZstdDictID       = 0x56434D01
	zstdMagic        = 0xFD2FB528
	zstdDictMagic    = 0xEC30A437
	zstdMaxBlock     = 128 * 1024
	hufMax           = 11
)

// hbit returns the highest set bit of v (-1 for 0).
func hbit(v uint32) int {
	n := -1
	for v != 0 {
		v >>= 1
		n++
	}
	return n
}

// The literals length codes and the match length codes (Tables 15 and
// 16 of RFC 8878): the baseline and the extra bits of each code.
var (
	llBase = [36]uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 18,
		20, 22, 24, 28, 32, 40, 48, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536}
	llBits = [36]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3,
		4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	mlBase = [53]uint32{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30,
		31, 32, 33, 34, 35, 37, 39, 41, 43, 47, 51, 59, 67, 83,
		99, 131, 259, 515, 1027, 2051, 4099, 8195, 16387, 32771, 65539}
	mlBits = [53]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3, 4, 4,
		5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
)

// The predefined distributions (3.1.1.3.2.2): literals lengths, match
// lengths and offsets.
var (
	llDef = []int16{4, 3, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2,
		2, 3, 2, 1, 1, 1, 1, 1, -1, -1, -1, -1}
	mlDef = []int16{1, 4, 3, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, -1, -1, -1, -1, -1, -1, -1}
	ofDef = []int16{1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1}
)

// fwdBits reads a forward bit stream (FSE table descriptions): the
// lowest bits first. A read past the end sets bad.
type fwdBits struct {
	p   []byte
	pos int
	bad bool
}

// peek returns the next nb bits without taking them.
func (f *fwdBits) peek(nb int) uint32 {
	var v uint32
	for k := range nb {
		if q := f.pos + k; q < 8*len(f.p) {
			v |= uint32(f.p[q>>3]>>(q&7)&1) << k
		}
	}
	return v
}

// read returns the next nb bits and takes them.
func (f *fwdBits) read(nb int) uint32 {
	v := f.peek(nb)
	f.pos += nb
	if f.pos > 8*len(f.p) {
		f.bad = true
	}
	return v
}

// bytes returns the octets taken so far.
func (f *fwdBits) bytes() int { return (f.pos + 7) / 8 }

// backBits reads a backward bit stream (Huffman and FSE coded data):
// from the bit under the highest 1 of the last octet toward the start,
// each value its highest bit first. Bits before the start read as 0.
type backBits struct {
	p   []byte
	off int
}

// init finds the start (the marker of the last octet). It returns false
// when there is none.
func (b *backBits) init() bool {
	n := len(b.p)
	if n == 0 || b.p[n-1] == 0 {
		return false
	}
	b.off = 8*(n-1) + hbit(uint32(b.p[n-1]))
	return true
}

// read returns the next nb bits, the highest first.
func (b *backBits) read(nb int) uint64 {
	var v uint64
	b.off -= nb
	for k := nb - 1; k >= 0; k-- {
		v <<= 1
		if q := b.off + k; q >= 0 {
			v |= uint64(b.p[q>>3] >> (q & 7) & 1)
		}
	}
	return v
}

// over tells that a read went past the start.
func (b *backBits) over() bool { return b.off < 0 }

// bitW writes a forward bit stream: the lowest bits first.
type bitW struct {
	b   []byte
	acc uint64
	n   int
}

// put writes the low nb bits of v, the lowest first.
func (w *bitW) put(v uint64, nb int) {
	for nb > 0 {
		m := min(nb, 32)
		w.acc |= (v & (1<<m - 1)) << w.n
		w.n += m
		v >>= m
		nb -= m
		for w.n >= 8 {
			w.b = append(w.b, byte(w.acc))
			w.acc >>= 8
			w.n -= 8
		}
	}
}

// close ends the stream: a 1, then zeros to the octet.
func (w *bitW) close() {
	w.put(1, 1)
	if w.n != 0 {
		w.put(0, 8-w.n)
	}
}

// zstdFse is an FSE decoding table: the symbol, the bits and the
// baseline of each state.
type zstdFse struct {
	log  int
	sym  []byte
	nb   []byte
	base []uint16
}

// zstdHuf is a Huffman decoding table: by maxBits bits, the symbol and
// its length. It is empty when there is none yet.
type zstdHuf struct {
	maxBits int
	sym, nb []byte
}

// fseBuild makes an FSE decoding table from the counts (-1: "less than
// 1") at accuracy log al (4.1.1). It returns false when the counts do
// not fill the table.
//
//   - t: the table.
//   - cnt: the count of each symbol.
//   - al: the accuracy log.
func fseBuild(t *zstdFse, cnt []int16, al int) bool {
	size := 1 << al
	high := size - 1
	t.log = al
	t.sym = make([]byte, size)
	t.nb = make([]byte, size)
	t.base = make([]uint16, size)
	next := make([]uint16, len(cnt))
	for s, c := range cnt {
		if c == -1 {
			t.sym[high] = byte(s)
			high--
			next[s] = 1
		} else {
			next[s] = uint16(max(c, 0))
		}
	}
	step, mask, pos := size>>1+size>>3+3, size-1, 0
	for s, c := range cnt {
		for range int(c) {
			t.sym[pos] = byte(s)
			for {
				pos = (pos + step) & mask
				if pos <= high {
					break
				}
			}
		}
	}
	if pos != 0 {
		return false
	}
	for i := range size {
		d := next[t.sym[i]]
		next[t.sym[i]]++
		nb := al - hbit(uint32(d))
		t.nb[i] = byte(nb)
		t.base[i] = uint16(int(d)<<nb - size)
	}
	return true
}

// fseDesc reads an FSE table description (4.1.1). It returns the
// counts, the accuracy log and the octets used; the octets are -1 for a
// bad description.
//
//   - p: the description and what follows it.
//   - maxAL: the highest accuracy log.
//   - maxSym: the most symbols.
func fseDesc(p []byte, maxAL, maxSym int) (cnt []int16, al, used int) {
	in := fwdBits{p: p}
	al = 5 + int(in.read(4))
	if al > maxAL {
		return nil, al, -1
	}
	remaining := 1 << al
	bits := al + 1
	for remaining > 0 && len(cnt) < maxSym {
		lower := uint32(1)<<(bits-1) - 1
		thr := uint32(1)<<bits - 1 - uint32(remaining+1)
		var val uint32
		if in.peek(bits-1)&lower < thr {
			val = in.read(bits - 1)
		} else {
			val = in.read(bits)
			if val > lower {
				val -= thr
			}
		}
		c := int16(int(val) - 1)
		remaining -= int(max(c, -c))
		cnt = append(cnt, c)
		if c == 0 {
			for {
				rep := in.read(2)
				for k := uint32(0); k < rep && len(cnt) < maxSym; k++ {
					cnt = append(cnt, 0)
				}
				if rep != 3 {
					break
				}
			}
		}
		bits = hbit(uint32(remaining+1)) + 1
		if in.bad {
			return nil, al, -1
		}
	}
	if remaining != 0 || in.bad {
		return nil, al, -1
	}
	return cnt, al, in.bytes()
}

// hufRanks returns the first code of each length, as the decoding table
// places them, for the lengths of the symbols (0: no code).
//
//   - bits: the length of each symbol.
//   - mb: the longest length.
func hufRanks(bits []byte, mb int) [hufMax + 2]uint32 {
	var cnt, idx [hufMax + 2]uint32
	for _, b := range bits {
		if b != 0 {
			cnt[b]++
		}
	}
	for i := mb; i >= 1; i-- {
		idx[i-1] = idx[i] + cnt[i]*(1<<(mb-i))
	}
	return idx
}

// hufBuild makes a Huffman decoding table from the weights of symbols 0
// to n-1, the weight of the last symbol (n) implied (4.2.1). It returns
// false for bad weights.
func hufBuild(h *zstdHuf, w []byte) bool {
	var sum uint32
	for _, x := range w {
		if x > hufMax+1 {
			return false
		}
		if x != 0 {
			sum += 1 << (x - 1)
		}
	}
	if sum == 0 || len(w) > 255 {
		return false
	}
	mb := hbit(sum) + 1
	left := uint32(1)<<mb - sum
	if mb > hufMax || left&(left-1) != 0 {
		return false
	}
	bits := make([]byte, len(w)+1)
	for s, x := range w {
		if x != 0 {
			bits[s] = byte(mb + 1 - int(x))
		}
	}
	bits[len(w)] = byte(mb + 1 - (hbit(left) + 1))
	idx := hufRanks(bits, mb)
	h.maxBits = mb
	h.sym = make([]byte, 1<<mb)
	h.nb = make([]byte, 1<<mb)
	for s, b := range bits {
		if b == 0 {
			continue
		}
		n, at := uint32(1)<<(mb-int(b)), idx[b]
		for k := range n {
			h.sym[at+k] = byte(s)
			h.nb[at+k] = b
		}
		idx[b] += n
	}
	return true
}

// hufDesc reads a Huffman tree description (4.2.1.1) into h. It returns
// its octets, or -1.
func hufDesc(p []byte, h *zstdHuf) int {
	if len(p) < 1 {
		return -1
	}
	var w []byte
	var used int
	if p[0] >= 128 {
		nw := int(p[0]) - 127
		used = 1 + (nw+1)/2
		if used > len(p) {
			return -1
		}
		for i := range nw {
			if i&1 != 0 {
				w = append(w, p[1+i/2]&15)
			} else {
				w = append(w, p[1+i/2]>>4)
			}
		}
	} else {
		cs := int(p[0])
		used = 1 + cs
		if used > len(p) || cs == 0 {
			return -1
		}
		cnt, al, d := fseDesc(p[1:1+cs], 6, 255)
		if d < 0 || d >= cs {
			return -1
		}
		var t zstdFse
		if !fseBuild(&t, cnt, al) {
			return -1
		}
		in := backBits{p: p[1+d : 1+cs]}
		if !in.init() {
			return -1
		}
		// Two states interleaved on one table, until a read runs off
		// the start.
		s := [2]uint32{uint32(in.read(al)), uint32(in.read(al))}
		for k := 0; ; k ^= 1 {
			if len(w) > 254 {
				return -1
			}
			w = append(w, t.sym[s[k]])
			s[k] = uint32(t.base[s[k]]) + uint32(in.read(int(t.nb[s[k]])))
			if in.over() {
				w = append(w, t.sym[s[k^1]])
				break
			}
		}
	}
	if !hufBuild(h, w) {
		return -1
	}
	return used
}

// hufStream decodes count symbols of a Huffman coded stream into out.
// It returns false for a bad stream.
func hufStream(h *zstdHuf, p []byte, count int, out []byte) ([]byte, bool) {
	in := backBits{p: p}
	if !in.init() {
		return out, false
	}
	mask := uint32(1)<<h.maxBits - 1
	st := uint32(in.read(h.maxBits))
	for range count {
		out = append(out, h.sym[st])
		nb := int(h.nb[st])
		st = st<<nb&mask | uint32(in.read(nb))
	}
	// All of it, and no more than the last look ahead of the table.
	return out, in.off+h.maxBits == 0
}

// lenCode returns the literals length code or the match length code of
// v.
func lenCode(v uint32, base []uint32) int {
	c := 0
	for c+1 < len(base) && base[c+1] <= v {
		c++
	}
	return c
}

// fseEnc is an FSE encoder: the states of each symbol in order (by the
// decoding table).
type fseEnc struct {
	al     int
	cnt    []int16
	states [][]uint16
}

// build makes the encoder from the counts at the accuracy log.
func (e *fseEnc) build(c []int16, log int) {
	var t zstdFse
	fseBuild(&t, c, log)
	e.al = log
	e.cnt = c
	// One array for all the states, cut into the states of each
	// symbol (a symbol has max(count, 1) states).
	flat := make([]uint16, 1<<log)
	e.states = make([][]uint16, len(c))
	at := 0
	for s, n := range c {
		k := max(int(n), 0)
		if n == -1 {
			k = 1
		}
		e.states[s] = flat[at : at : at+k]
		at += k
	}
	for i := range 1 << log {
		s := t.sym[i]
		e.states[s] = append(e.states[s], uint16(i))
	}
}

// start returns the state that ends on symbol s (the first of the
// encoder).
func (e *fseEnc) start(s int) uint32 { return uint32(e.states[s][0]) }

// step writes the bits of symbol s before the next state st of the
// decoder, and returns the state that gives s.
func (e *fseEnc) step(st uint32, s int, w *bitW) uint32 {
	c := uint32(max(e.cnt[s], 1)) // "less than 1" counts 1
	x := st + 1<<e.al
	nb := hbit(x) - hbit(c)
	if x>>nb < c {
		nb--
	}
	d := x >> nb
	w.put(uint64(x&(1<<nb-1)), nb)
	return uint32(e.states[s][d-c])
}

// applyOffset updates the repeat offsets after the offset value of a
// sequence (3.2.2.3), the same in the encoder and the decoder. It
// returns the offset; 0 if it is not one.
//
//   - rep: the repeat offsets.
//   - ov: the offset value.
//   - ll: the literals length of the sequence.
func applyOffset(rep *[3]uint32, ov, ll uint32) uint32 {
	if ov > 3 {
		rep[2], rep[1], rep[0] = rep[1], rep[0], ov-3
		return rep[0]
	}
	idx := ov - 1
	if ll == 0 {
		idx++
	}
	if idx == 0 {
		return rep[0]
	}
	var off uint32
	if idx == 3 {
		off = rep[0] - 1
	} else {
		off = rep[idx]
	}
	if idx > 1 {
		rep[2] = rep[1]
	}
	rep[1], rep[0] = rep[0], off
	return off
}

// hufNode is a node of the Huffman tree: a leaf (l < 0, r the symbol)
// or the parent of two nodes.
type hufNode struct {
	w    uint64
	l, r int
}

// hufHeap is the heap of live nodes: the lightest first, then the
// oldest.
type hufHeap struct {
	nodes []hufNode
	live  []int
}

func (h *hufHeap) Len() int { return len(h.live) }
func (h *hufHeap) Less(i, j int) bool {
	a, b := h.live[i], h.live[j]
	if h.nodes[a].w != h.nodes[b].w {
		return h.nodes[a].w < h.nodes[b].w
	}
	return a < b
}
func (h *hufHeap) Swap(i, j int) { h.live[i], h.live[j] = h.live[j], h.live[i] }
func (h *hufHeap) Push(x any)    { h.live = append(h.live, x.(int)) }
func (h *hufHeap) Pop() any {
	x := h.live[len(h.live)-1]
	h.live = h.live[:len(h.live)-1]
	return x
}

// hufLengths gives the Huffman code lengths of the counts, none over
// hufMax (the counts halved until so). It returns false with fewer than
// two symbols.
//
//   - freq: the count of each of the 256 symbols.
//   - bits: the lengths.
func hufLengths(freq []uint32, bits []byte) bool {
	f := slices.Clone(freq[:256])
	for {
		h := &hufHeap{}
		for s, x := range f {
			if x != 0 {
				h.nodes = append(h.nodes, hufNode{uint64(x), -1, s})
				h.live = append(h.live, len(h.nodes)-1)
			}
		}
		if len(h.live) < 2 {
			return false
		}
		heap.Init(h)
		for h.Len() > 1 {
			a := heap.Pop(h).(int)
			b := heap.Pop(h).(int)
			h.nodes = append(h.nodes, hufNode{h.nodes[a].w + h.nodes[b].w, a, b})
			heap.Push(h, len(h.nodes)-1)
		}
		// The depths, down from the root.
		clear(bits[:256])
		type item struct{ i, d int }
		stack := []item{{h.live[0], 0}}
		mx := 0
		for len(stack) > 0 {
			it := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			n := h.nodes[it.i]
			if n.l < 0 {
				bits[n.r] = byte(it.d)
				mx = max(mx, it.d)
			} else {
				stack = append(stack, item{n.l, it.d + 1}, item{n.r, it.d + 1})
			}
		}
		if mx <= hufMax {
			return true
		}
		for i, x := range f {
			if x != 0 {
				f[i] = (x + 1) / 2
			}
		}
	}
}

// hufCodes gives the code of each symbol from the lengths, as the
// decoding table has them.
func hufCodes(bits []byte, code *[256]uint16) {
	mb := int(slices.Max(bits[:256]))
	idx := hufRanks(bits[:256], mb)
	for s := range 256 {
		code[s] = 0
		b := int(bits[s])
		if b == 0 {
			continue
		}
		code[s] = uint16(idx[b] >> (mb - b))
		idx[b] += 1 << (mb - b)
	}
}

// hufEncode returns a Huffman coded stream of the literals, the last
// first.
func hufEncode(lit []byte, bits []byte, code *[256]uint16) []byte {
	var w bitW
	for k := len(lit) - 1; k >= 0; k-- {
		w.put(uint64(code[lit[k]]), int(bits[lit[k]]))
	}
	w.close()
	return w.b
}

// litHeader appends a literals section header (3.1.1.3.1.1).
//
//   - o: the output.
//   - typ: the type (0 raw, 1 RLE, 2 compressed, 3 the last table).
//   - regen: the size of the literals.
//   - comp: the compressed size (types 2 and 3).
//   - oneStream: one stream (else four).
func litHeader(o []byte, typ, regen, comp int, oneStream bool) []byte {
	if typ < 2 {
		switch {
		case regen < 32:
			return append(o, byte(typ|regen<<3))
		case regen < 4096:
			return append(o, byte(typ|1<<2|(regen&15)<<4), byte(regen>>4))
		default:
			return append(o, byte(typ|3<<2|(regen&15)<<4), byte(regen>>4), byte(regen>>12))
		}
	}
	var sf, nb, hs int
	switch {
	case oneStream:
		sf, nb, hs = 0, 10, 3
	case regen < 1024 && comp < 1024:
		sf, nb, hs = 1, 10, 3
	case regen < 16384 && comp < 16384:
		sf, nb, hs = 2, 14, 4
	default:
		sf, nb, hs = 3, 18, 5
	}
	h := uint64(typ) | uint64(sf)<<2 | uint64(regen)<<4 | uint64(comp)<<(4+nb)
	for k := range hs {
		o = append(o, byte(h>>(8*k)))
	}
	return o
}

// hufSection returns the literals coded with the lengths: one stream up
// to 1023, else four with the jump table. It returns nil when a stream
// is too large.
func hufSection(lit []byte, bits []byte) []byte {
	var code [256]uint16
	hufCodes(bits, &code)
	n := len(lit)
	if n < 1024 {
		return hufEncode(lit, bits, &code)
	}
	seg := (n + 3) / 4
	var s [4][]byte
	o := make([]byte, 6)
	for k := range 4 {
		s[k] = hufEncode(lit[min(n, k*seg):min(n, (k+1)*seg)], bits, &code)
	}
	for k := range 3 {
		if len(s[k]) > 65535 {
			return nil
		}
		o[2*k], o[2*k+1] = byte(len(s[k])), byte(len(s[k])>>8)
	}
	for _, x := range s {
		o = append(o, x...)
	}
	return o
}

// fseNormalize returns the counts normalized to 2^al, each symbol that
// is there counted at least 1.
func fseNormalize(f []uint32, al int) []int16 {
	var total uint64
	for _, x := range f {
		total += uint64(x)
	}
	size, sum, big := 1<<al, 0, 0
	c := make([]int16, len(f))
	for s, x := range f {
		if x == 0 {
			continue
		}
		v := (uint64(x)*uint64(size) + total/2) / total
		c[s] = int16(max(1, v))
		sum += int(c[s])
		if c[s] > c[big] {
			big = s
		}
	}
	// The difference off the largest (or on it), then off any above 1.
	c[big] = int16(int(c[big]) + size - sum)
	for c[big] < 1 {
		need := 1 - c[big]
		c[big] = 1
		for s := 0; s < len(c) && need != 0; s++ {
			for s != big && c[s] > 1 && need != 0 {
				c[s]--
				need--
			}
		}
	}
	return c
}

// fseDescWrite appends an FSE table description (4.1.1) of the counts
// at accuracy log al.
func fseDescWrite(c []int16, al int, o []byte) []byte {
	var w bitW
	w.put(uint64(al-5), 4)
	remaining := 1 << al
	n := len(c)
	for s := 0; s < n && remaining > 0; {
		bits := hbit(uint32(remaining+1)) + 1
		lower := uint32(1)<<(bits-1) - 1
		thr := uint32(1)<<bits - 1 - uint32(remaining+1)
		val := uint32(c[s] + 1)
		switch {
		case val < thr:
			w.put(uint64(val), bits-1)
		case val <= lower:
			w.put(uint64(val), bits)
		default:
			w.put(uint64(val+thr), bits)
		}
		remaining -= int(max(c[s], -c[s]))
		s++
		if c[s-1] == 0 {
			z := 0
			for s+z < n && c[s+z] == 0 {
				z++
			}
			s += z
			for ; z >= 3; z -= 3 {
				w.put(3, 2)
			}
			w.put(uint64(z), 2)
		}
	}
	if w.n != 0 {
		w.put(0, 8-w.n)
	}
	return append(o, w.b...)
}

// hufDescFse appends a Huffman tree description with FSE coded weights
// (4.2.1.2): the weights (the one of the last symbol left out), two
// states interleaved on one table, as hufDesc decodes them. It returns
// false when it does not fit (127 octets) or the weights cannot be
// coded.
func hufDescFse(w []byte, o []byte) ([]byte, bool) {
	nw := len(w)
	if nw < 2 {
		return o, false
	}
	var f [16]uint32
	nsym := 0
	for _, x := range w {
		f[x]++
		nsym = max(nsym, int(x)+1)
	}
	const al = 6
	cnt := fseNormalize(f[:nsym], al)
	var t zstdFse
	if !fseBuild(&t, cnt, al) {
		return o, false
	}
	var enc fseEnc
	enc.build(cnt, al)
	// The last two states of the decoder: any for the last weight, one
	// with bits to read for the weight before it (that read runs off
	// the start and ends it).
	var st [2]uint32
	st[(nw-1)&1] = enc.start(int(w[nw-1]))
	found := false
	for _, s := range enc.states[w[nw-2]] {
		if t.nb[s] != 0 {
			st[(nw-2)&1] = uint32(s)
			found = true
			break
		}
	}
	if !found {
		return o, false
	}
	var bw bitW
	for i := nw - 3; i >= 0; i-- {
		st[i&1] = enc.step(st[i&1], int(w[i]), &bw)
	}
	bw.put(uint64(st[1]), al)
	bw.put(uint64(st[0]), al)
	bw.close()
	d := fseDescWrite(cnt, al, nil)
	cs := len(d) + len(bw.b)
	if cs > 127 {
		return o, false
	}
	o = append(o, byte(cs))
	o = append(o, d...)
	return append(o, bw.b...), true
}

// fseCost returns the estimated bits of the symbols on the counts (a
// table of accuracy log al); -1 when one of them is not in it.
func fseCost(cnt []int16, al int, sym []int16) float64 {
	var bits float64
	for _, s := range sym {
		if int(s) >= len(cnt) || cnt[s] == 0 {
			return -1
		}
		c := uint32(max(cnt[s], 1))
		h := hbit(c)
		bits += float64(al) - (float64(h) + float64(int(c)-1<<h)/float64(int(1)<<h))
	}
	return bits
}

// ZstdStats counts what the blocks of the encoder code: the literals
// and the codes of the sequences.
type ZstdStats struct {
	Lit [256]uint32
	LL  [36]uint32
	ML  [53]uint32
	OF  [32]uint32
}

// zstdCur is a table of the sequences that the decoder has: the counts
// and the accuracy log (none: no counts).
type zstdCur struct {
	cnt []int16
	al  int
}

// The states of the decoder.
const (
	zstMagic = iota
	zstHeader
	zstBlockHeader
	zstBlock
	zstSkip
	zstDone
	zstError
)

// Zstd is a zstd encoder or decoder. Init prepares it.
type Zstd struct {
	stats *ZstdStats

	// The ID, the tables and the repeat offsets of a formatted
	// dictionary: the start of the frame.
	dictID     uint32
	dictTables bool
	dictHuf    zstdHuf
	dictLL     zstdFse
	dictOF     zstdFse
	dictML     zstdFse
	dictRep    [3]uint32
	dictCur    [3]zstdCur
	dictBits   []byte

	window    int
	maxWindow int // the window of Init: the decoder refuses a larger one
	rep       [3]uint32
	hist      []byte // the characters of the window and after it (the encoder's: not coded yet)
	dictN     int
	obuf      []byte
	ohead     int
	rawBits   uint32
	cmpBits   uint32

	// The encoder.
	block     int
	coded     int  // the characters of hist that are coded
	started   bool // the frame header is out
	head      []int32
	chain     []int32 // the hash chains: positions + 1
	chainBase int     // the position of hist[0]
	ins       int     // the next position for the hash chains
	encBits   []byte  // the lengths of the last Huffman table (nil: none)
	cur       [3]zstdCur

	// The decoder.
	st                     int
	in                     []byte
	need                   int
	lastBlock              bool
	blockType              int
	blockSize              int
	skip                   int
	checksum               bool
	frameLeft              uint64 // the octets of the frame still to come (no limit: ^0)
	huf                    zstdHuf
	ll, of, ml             zstdFse
	haveLL, haveOF, haveML bool
}

var _ Coder = (*Zstd)(nil)

// Init prepares an encoder or a decoder. It returns false for a value
// out of range or a bad dictionary.
//
//   - windowLog: the log of the window (of the encoder; the largest of
//     the decoder).
//   - dict: a raw content dictionary or a formatted one (nil: none).
//   - block: the largest block of the encoder.
func (z *Zstd) Init(windowLog int, dict []byte, block int) bool {
	z.Exit()
	if windowLog < 10 || windowLog > ZstdMaxWindowLog || len(dict) > 1<<windowLog ||
		block < 64 || block > zstdMaxBlock {
		return false
	}
	z.window = 1 << windowLog
	z.maxWindow = z.window
	z.block = block
	z.dictID = 0
	z.dictTables = false
	z.dictRep = [3]uint32{1, 4, 8}
	at := 0
	if len(dict) >= 8 {
		if at = z.parseDict(dict); at < 0 {
			z.window = 0
			return false
		}
	}
	dict = dict[at:]
	z.hist = append([]byte(nil), dict...)
	z.dictN = len(dict)
	z.coded = len(dict)
	z.chainBase = 0
	z.chain = make([]int32, len(z.hist))
	z.head = make([]int32, 1<<14)
	z.ins = 0
	z.started = false
	z.frameStart()
	z.st = zstMagic
	z.need = 4
	z.rawBits, z.cmpBits = 0, 0
	return true
}

// Exit frees it all (not Ready any more).
func (z *Zstd) Exit() {
	stats := z.stats
	*z = Zstd{stats: stats}
}

// Ready tells that Init was done.
func (z *Zstd) Ready() bool { return z.window > 0 }

// SetStats counts the statistics of the encoder into s (nil: not).
func (z *Zstd) SetStats(s *ZstdStats) { z.stats = s }

// RawBits returns the bits of the characters (the encoder).
func (z *Zstd) RawBits() uint32 { return z.rawBits }

// CmpBits returns the compressed bits (the encoder).
func (z *Zstd) CmpBits() uint32 { return z.cmpBits }

// HasOut tells that output waits.
func (z *Zstd) HasOut() bool { return z.ohead < len(z.obuf) }

// FrameDone tells that the decoder has a whole frame (its last block).
func (z *Zstd) FrameDone() bool { return z.st == zstDone }

// Out moves output into buf and returns its length.
func (z *Zstd) Out(buf []byte) int {
	k := copy(buf, z.obuf[z.ohead:])
	z.ohead += k
	if z.ohead == len(z.obuf) {
		z.obuf, z.ohead = z.obuf[:0], 0
	}
	return k
}

// frameStart sets the start of a frame: the repeat offsets and the
// tables of the dictionary (or none).
func (z *Zstd) frameStart() {
	z.rep = z.dictRep
	z.haveLL, z.haveOF, z.haveML = z.dictTables, z.dictTables, z.dictTables
	z.huf = zstdHuf{}
	z.encBits = nil
	z.cur = [3]zstdCur{}
	if z.dictTables {
		z.huf = z.dictHuf
		z.ll, z.of, z.ml = z.dictLL, z.dictOF, z.dictML
		z.encBits = z.dictBits
		z.cur = z.dictCur
	}
}

// parseDict reads a formatted dictionary (5/RFC 8878) and keeps its ID,
// tables and repeat offsets. It returns the offset of its content, 0
// for raw content, or -1 for a bad one.
func (z *Zstd) parseDict(d []byte) int {
	z.dictRep = [3]uint32{1, 4, 8}
	if le32(d) != zstdDictMagic {
		return 0
	}
	z.dictID = le32(d[4:])
	at := 8
	h := hufDesc(d[at:], &z.dictHuf)
	if h < 0 {
		return -1
	}
	at += h
	z.dictBits = make([]byte, 256)
	for k, s := range z.dictHuf.sym {
		z.dictBits[s] = z.dictHuf.nb[k]
	}
	// Offsets, match lengths, literals lengths.
	tabs := [3]*zstdFse{&z.dictOF, &z.dictML, &z.dictLL}
	curs := [3]*zstdCur{&z.dictCur[1], &z.dictCur[2], &z.dictCur[0]}
	maxAL, nsym := [3]int{8, 9, 9}, [3]int{32, 53, 36}
	for t := range 3 {
		cnt, al, k := fseDesc(d[at:], maxAL[t], nsym[t])
		if k < 0 || !fseBuild(tabs[t], cnt, al) {
			return -1
		}
		*curs[t] = zstdCur{cnt, al}
		at += k
	}
	if at+12 > len(d) {
		return -1
	}
	for r := range 3 {
		if z.dictRep[r] = le32(d[at:]); z.dictRep[r] == 0 {
			return -1
		}
		at += 4
	}
	z.dictTables = true
	return at
}

// le32 returns the 32-bit little-endian value at p.
func le32(p []byte) uint32 {
	return uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16 | uint32(p[3])<<24
}

// ZstdMakeDict returns a formatted dictionary of the content with the
// ID: the entropy tables of the statistics of the content as this
// encoder codes it (each 7-bit literal, each length code and the offset
// codes of a 64 kB window possible), and the repeat offsets 1, 4 and 8.
func ZstdMakeDict(content []byte, id uint32) []byte {
	var st ZstdStats
	var e Zstd
	e.SetStats(&st)
	e.Init(ZstdWindowLog, nil, ZstdBlock)
	for _, c := range content {
		e.Encode(c)
	}
	e.Finish()
	// Each literal, length code and offset code of the window (and the
	// content before it) at least once.
	for i := range st.Lit {
		st.Lit[i]++
	}
	for i := range st.LL {
		st.LL[i]++
	}
	for i := range st.ML {
		st.ML[i]++
	}
	for s := 0; s <= 16; s++ {
		st.OF[s]++
	}
	o := []byte{0x37, 0xA4, 0x30, 0xEC, byte(id), byte(id >> 8), byte(id >> 16), byte(id >> 24)}
	var bits [256]byte
	hufLengths(st.Lit[:], bits[:])
	mb := slices.Max(bits[:])
	// The weights of symbols 0 to 254 (that of 255 follows from them).
	var w [255]byte
	for s := range 255 {
		if bits[s] != 0 {
			w[s] = mb + 1 - bits[s]
		}
	}
	o, ok := hufDescFse(w[:], o)
	if !ok {
		return nil
	}
	o = fseDescWrite(fseNormalize(st.OF[:], 8), 8, o)
	o = fseDescWrite(fseNormalize(st.ML[:], 9), 9, o)
	o = fseDescWrite(fseNormalize(st.LL[:], 9), 9, o)
	for _, r := range []uint32{1, 4, 8} {
		o = append(o, byte(r), byte(r>>8), byte(r>>16), byte(r>>24))
	}
	return append(o, content...)
}

// The encoder.

// hash3 returns the hash of the three characters at p.
func hash3(p []byte) uint32 {
	return (uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])) * 2654435761 >> 18
}

// insert puts position i (absolute) into the hash chains.
func (z *Zstd) insert(i int) {
	idx := i - z.chainBase
	if idx < 0 || idx+2 >= len(z.hist) {
		return
	}
	h := hash3(z.hist[idx:])
	z.chain[idx] = z.head[h]
	z.head[h] = int32(i + 1)
}

// bestMatch returns the longest match at position i (absolute) up to
// end, and its offset: the repeat offsets first. The length is 0 when
// there is no match of 3.
func (z *Zstd) bestMatch(i, end int) (best, off int) {
	idx := i - z.chainBase
	lim := min(end-i, 65536)
	p := z.hist[idx:]
	lenAt := func(d int) int {
		q := z.hist[idx-d:]
		l := 0
		for l < lim && q[l] == p[l] {
			l++
		}
		return l
	}
	for r := range 3 {
		d := int(z.rep[r])
		if d <= 0 || d > idx || d > z.window {
			continue
		}
		if l := lenAt(d); l > best {
			best, off = l, d
		}
	}
	repBest := best
	if lim >= 3 {
		c := z.head[hash3(p)]
		for depth := 48; c != 0 && depth > 0; depth-- {
			cand := int(c) - 1
			d := i - cand
			if cand < z.chainBase || d > z.window || d <= 0 {
				break
			}
			// A new offset over a repeated one: two characters more
			// for its cost.
			if l := lenAt(d); l > best && (l > repBest+1 || best < 3) && (l > 3 || d <= 1024) {
				best, off = l, d
			}
			if best == lim {
				break
			}
			c = z.chain[cand-z.chainBase]
		}
	}
	if best < 3 {
		return 0, off
	}
	return best, off
}

// slide drops what is a window behind the characters not coded yet.
func (z *Zstd) slide() {
	drop := z.coded - z.window
	if drop < z.window {
		return
	}
	z.hist = append(z.hist[:0], z.hist[drop:]...)
	z.chain = append(z.chain[:0], z.chain[drop:]...)
	z.chainBase += drop
	z.coded -= drop
}

// putBlock writes the header and the body of a block (and the frame
// header first).
func (z *Zstd) putBlock(body []byte, typ, size int, last bool) {
	if !z.started {
		z.started = true
		fh := []byte{0x28, 0xB5, 0x2F, 0xFD, 0, byte((hbit(uint32(z.window)) - 10) << 3)}
		if z.dictID != 0 {
			fh[4] = 3
			fh = append(fh, byte(z.dictID), byte(z.dictID>>8), byte(z.dictID>>16), byte(z.dictID>>24))
		}
		z.obuf = append(z.obuf, fh...)
		z.cmpBits += 8 * uint32(len(fh))
	}
	h := uint32(typ)<<1 | uint32(size)<<3
	if last {
		h |= 1
	}
	z.obuf = append(z.obuf, byte(h), byte(h>>8), byte(h>>16))
	z.obuf = append(z.obuf, body...)
	z.cmpBits += 8 * (3 + uint32(len(body)))
}

// zstdSeq is one sequence: the literals length, the offset value and
// the match length.
type zstdSeq struct{ ll, ov, ml uint32 }

// encBlock codes the characters not coded yet as a block: the sequences
// by the hash chains (a lazy match), the literals and the sequences
// coded, or the characters raw (or RLE) when that is no larger.
//
//   - last: the last block of the frame.
func (z *Zstd) encBlock(last bool) {
	z.slide()
	n := len(z.hist) - z.coded
	if n <= 0 {
		if last {
			z.putBlock(nil, 0, 0, true)
		}
		return
	}
	base := z.chainBase
	start := z.coded + base
	end := start + n
	repSaved := z.rep
	var seqs []zstdSeq
	var lit []byte
	i, litAt := start, start
	catchUp := func(upto int) {
		for z.ins < upto {
			z.insert(z.ins)
			z.ins++
		}
	}
	z.ins = max(z.ins, base)
	for i+3 <= end {
		catchUp(i)
		length, off := z.bestMatch(i, end)
		if length != 0 && i+1+3 <= end {
			catchUp(i + 1)
			if len2, _ := z.bestMatch(i+1, end); len2 > length+1 {
				i++
				continue
			}
		}
		if length == 0 {
			i++
			continue
		}
		ll, o := uint32(i-litAt), uint32(off)
		var ov uint32
		if ll != 0 {
			switch o {
			case z.rep[0]:
				ov = 1
			case z.rep[1]:
				ov = 2
			case z.rep[2]:
				ov = 3
			default:
				ov = o + 3
			}
		} else {
			switch o {
			case z.rep[1]:
				ov = 1
			case z.rep[2]:
				ov = 2
			case z.rep[0] - 1:
				ov = 3
			default:
				ov = o + 3
			}
		}
		applyOffset(&z.rep, ov, ll)
		lit = append(lit, z.hist[litAt-base:i-base]...)
		seqs = append(seqs, zstdSeq{ll, ov, uint32(length)})
		i += length
		litAt = i
	}
	lit = append(lit, z.hist[litAt-base:end-base]...)
	catchUp(max(z.ins, end-2))

	body, newBits := z.encLiterals(lit)
	curSaved := z.cur
	body = z.encSequences(body, seqs)

	block := z.hist[z.coded:]
	coded := false
	switch {
	case n > 1 && allSame(block):
		z.putBlock(block[:1], 1, n, last)
	case len(body) < n:
		z.putBlock(body, 2, len(body), last)
		if newBits != nil {
			z.encBits = newBits
		}
		coded = true
	default:
		z.putBlock(block, 0, n, last)
	}
	if !coded {
		// The decoder saw none of it: as before.
		z.rep, z.cur = repSaved, curSaved
	} else if z.stats != nil {
		for _, c := range lit {
			z.stats.Lit[c]++
		}
		for _, q := range seqs {
			z.stats.LL[lenCode(q.ll, llBase[:])]++
			z.stats.ML[lenCode(q.ml, mlBase[:])]++
			z.stats.OF[hbit(q.ov)]++
		}
	}
	z.coded += n
}

// allSame tells that the characters of b are all the same.
func allSame(b []byte) bool {
	for _, c := range b {
		if c != b[0] {
			return false
		}
	}
	return true
}

// encLiterals returns the literals section of a block, whichever is
// smallest: raw, RLE, Huffman with a new table or with the last one. It
// also returns the lengths of the new table when it is the one chosen.
func (z *Zstd) encLiterals(lit []byte) (best, newBits []byte) {
	nl := len(lit)
	var freq [256]uint32
	for _, c := range lit {
		freq[c]++
	}
	kinds, lastSym := 0, 0
	for s, f := range freq {
		if f != 0 {
			kinds++
			lastSym = s
		}
	}
	best = append(litHeader(nil, 0, nl, 0, false), lit...)
	if kinds == 1 && nl > 1 {
		if r := append(litHeader(nil, 1, nl, 0, false), lit[0]); len(r) < len(best) {
			best = r
		}
		return best, nil
	}
	if kinds <= 1 || nl < 16 {
		return best, nil
	}
	// A new table, its weights direct (symbols up to 128).
	var bits [256]byte
	if lastSym <= 128 && hufLengths(freq[:], bits[:]) {
		mb := slices.Max(bits[:])
		weight := func(s int) byte {
			if s < lastSym && bits[s] != 0 {
				return mb + 1 - bits[s]
			}
			return 0
		}
		desc := []byte{byte(127 + lastSym)}
		for s := 0; s < lastSym; s += 2 {
			desc = append(desc, weight(s)<<4|weight(s+1))
		}
		if st := hufSection(lit, bits[:]); st != nil {
			comp := len(desc) + len(st)
			if !(nl < 1024 && comp >= 1024) {
				r := litHeader(nil, 2, nl, comp, nl < 1024 && comp < 1024)
				r = append(append(r, desc...), st...)
				if len(r) < len(best) {
					best, newBits = r, slices.Clone(bits[:])
				}
			}
		}
	}
	// The last table again, if it has every symbol.
	if z.encBits != nil {
		for s, f := range freq {
			if f != 0 && z.encBits[s] == 0 {
				return best, newBits
			}
		}
		if st := hufSection(lit, z.encBits); st != nil && !(nl < 1024 && len(st) >= 1024) {
			r := append(litHeader(nil, 3, nl, len(st), nl < 1024), st...)
			if len(r) < len(best) {
				best, newBits = r, nil
			}
		}
	}
	return best, newBits
}

// encSequences appends the sequences section of a block: the count,
// the table modes and descriptions, and the FSE coded sequences. Each
// table is whichever costs least: the predefined one, the last one of
// the decoder again (if it has each code), or a new one of the codes of
// the block with its description.
func (z *Zstd) encSequences(body []byte, seqs []zstdSeq) []byte {
	ns := len(seqs)
	switch {
	case ns < 128:
		body = append(body, byte(ns))
	case ns < 0x7F00:
		body = append(body, byte(ns>>8+128), byte(ns))
	default:
		body = append(body, 255, byte(ns-0x7F00), byte((ns-0x7F00)>>8))
	}
	if ns == 0 {
		return body
	}
	llc, mlc, ofc := make([]int16, ns), make([]int16, ns), make([]int16, ns)
	for k, q := range seqs {
		llc[k] = int16(lenCode(q.ll, llBase[:]))
		mlc[k] = int16(lenCode(q.ml, mlBase[:]))
		ofc[k] = int16(hbit(q.ov))
	}
	codes := [3][]int16{llc, ofc, mlc}
	defs := [3][]int16{llDef, ofDef, mlDef}
	dal, maxAL := [3]int{6, 5, 6}, [3]int{9, 8, 9}
	var enc [3]fseEnc
	var modes byte
	var descs []byte
	for t := range 3 {
		cp, cr := fseCost(defs[t], dal[t], codes[t]), -1.0
		if z.cur[t].cnt != nil {
			cr = fseCost(z.cur[t].cnt, z.cur[t].al, codes[t])
		}
		var f [53]uint32
		nsym, kinds := 0, 0
		for _, c := range codes[t] {
			if f[c] == 0 {
				kinds++
			}
			f[c]++
			nsym = max(nsym, int(c)+1)
		}
		al := min(maxAL[t], max(5, hbit(uint32(ns))-1, hbit(uint32(kinds))+1))
		nc := fseNormalize(f[:nsym], al)
		d := fseDescWrite(nc, al, nil)
		cn := 8*float64(len(d)) + fseCost(nc, al, codes[t])
		mode := 0
		switch {
		case cr >= 0 && (cp < 0 || cr <= cp) && cr <= cn:
			mode = 3
		case cp >= 0 && cp <= cn:
			z.cur[t] = zstdCur{defs[t], dal[t]}
		default:
			mode = 2
			z.cur[t] = zstdCur{nc, al}
			descs = append(descs, d...)
		}
		enc[t].build(z.cur[t].cnt, z.cur[t].al)
		modes |= byte(mode << (6 - 2*t))
	}
	body = append(body, modes)
	body = append(body, descs...)
	fl, fo, fm := &enc[0], &enc[1], &enc[2]
	var w bitW
	extras := func(k int) {
		q := seqs[k]
		w.put(uint64(q.ll-llBase[llc[k]]), int(llBits[llc[k]]))
		w.put(uint64(q.ml-mlBase[mlc[k]]), int(mlBits[mlc[k]]))
		w.put(uint64(q.ov-1<<ofc[k]), int(ofc[k]))
	}
	sl, sm, so := fl.start(int(llc[ns-1])), fm.start(int(mlc[ns-1])), fo.start(int(ofc[ns-1]))
	extras(ns - 1)
	for k := ns - 2; k >= 0; k-- {
		so = fo.step(so, int(ofc[k]), &w)
		sm = fm.step(sm, int(mlc[k]), &w)
		sl = fl.step(sl, int(llc[k]), &w)
		extras(k)
	}
	w.put(uint64(sm), fm.al)
	w.put(uint64(so), fo.al)
	w.put(uint64(sl), fl.al)
	w.close()
	return append(body, w.b...)
}

// Encode takes one character to send; a block once there are a block
// size of them.
func (z *Zstd) Encode(ch byte) int {
	if !z.Ready() {
		return -1
	}
	z.hist = append(z.hist, ch)
	z.chain = append(z.chain, 0)
	z.rawBits += 8
	if len(z.hist)-z.coded >= z.block {
		z.encBlock(false)
	}
	return 0
}

// FlushEncoder codes the characters so far as a block.
func (z *Zstd) FlushEncoder() int {
	if z.Ready() && len(z.hist) > z.coded {
		z.encBlock(false)
	}
	return 0
}

// Finish ends the frame: the characters so far, then the last block
// (for a whole frame, as a test makes it).
func (z *Zstd) Finish() int {
	if !z.Ready() {
		return -1
	}
	z.encBlock(true)
	return 0
}

// The decoder.

// emit puts a character out, into the window.
func (z *Zstd) emit(c byte) {
	z.hist = append(z.hist, c)
	z.obuf = append(z.obuf, c)
}

// trim drops the characters before the window.
func (z *Zstd) trim() {
	if len(z.hist) > 2*z.window+zstdMaxBlock {
		z.hist = append(z.hist[:0], z.hist[len(z.hist)-z.window:]...)
	}
}

// literals decodes the literals section at p (the octets of a block).
// It returns the literals and the octets of the section, or -1.
func (z *Zstd) literals(p []byte) ([]byte, int) {
	n := len(p)
	if n < 1 {
		return nil, -1
	}
	typ, sf := p[0]&3, p[0]>>2&3
	if typ < 2 {
		var regen, hs int
		switch {
		case sf&1 == 0:
			regen, hs = int(p[0]>>3), 1
		case sf == 1:
			if n < 2 {
				return nil, -1
			}
			regen, hs = int(p[0]>>4)|int(p[1])<<4, 2
		default:
			if n < 3 {
				return nil, -1
			}
			regen, hs = int(p[0]>>4)|int(p[1])<<4|int(p[2])<<12, 3
		}
		if regen > zstdMaxBlock {
			return nil, -1
		}
		if typ == 0 {
			if hs+regen > n {
				return nil, -1
			}
			return slices.Clone(p[hs : hs+regen]), hs + regen
		}
		if hs+1 > n {
			return nil, -1
		}
		return slices.Repeat(p[hs:hs+1], regen), hs + 1
	}
	streams, hs, nb := 4, 5, 18
	switch sf {
	case 0:
		streams, hs, nb = 1, 3, 10
	case 1:
		hs, nb = 3, 10
	case 2:
		hs, nb = 4, 14
	}
	if n < hs {
		return nil, -1
	}
	var h uint64
	for k := range hs {
		h |= uint64(p[k]) << (8 * k)
	}
	mask := uint64(1)<<nb - 1
	regen, comp := int(h>>4&mask), int(h>>(4+nb)&mask)
	if hs+comp > n || regen > zstdMaxBlock {
		return nil, -1
	}
	q := p[hs : hs+comp]
	if typ == 2 {
		d := hufDesc(q, &z.huf)
		if d < 0 {
			return nil, -1
		}
		q = q[d:]
	} else if z.huf.sym == nil {
		return nil, -1
	}
	lit := make([]byte, 0, regen)
	ok := true
	if streams == 1 {
		lit, ok = hufStream(&z.huf, q, regen, lit)
	} else {
		if len(q) < 6 {
			return nil, -1
		}
		sz := [4]int{int(q[0]) | int(q[1])<<8, int(q[2]) | int(q[3])<<8, int(q[4]) | int(q[5])<<8, 0}
		sz[3] = len(q) - 6 - sz[0] - sz[1] - sz[2]
		if sz[3] < 0 {
			return nil, -1
		}
		seg := (regen + 3) / 4
		q = q[6:]
		for k := 0; k < 4 && ok; k++ {
			cnt := seg
			if k == 3 {
				cnt = regen - 3*seg
			}
			if cnt < 0 {
				return nil, -1
			}
			lit, ok = hufStream(&z.huf, q[:sz[k]], cnt, lit)
			q = q[sz[k]:]
		}
	}
	if !ok {
		return nil, -1
	}
	return lit, hs + comp
}

// zstdTab is one of the sequence tables of the decoder, as a block
// gives it.
type zstdTab struct {
	t                  *zstdFse
	have               *bool
	def                []int16
	nsym, defAL, maxAL int
	mode               int
}

// sequences carries out the sequences section at p (the rest of the
// block) with the literals. It returns false for a bad section.
//
//   - p: the section.
//   - lit: the literals of the block.
//   - room: the most octets out (the limit of a block).
func (z *Zstd) sequences(p []byte, lit []byte, room uint32) bool {
	n := len(p)
	if n < 1 {
		return false
	}
	var ns, at int
	switch {
	case p[0] < 128:
		ns, at = int(p[0]), 1
	case p[0] < 255:
		if n < 2 {
			return false
		}
		ns, at = (int(p[0])-128)<<8+int(p[1]), 2
	default:
		if n < 3 {
			return false
		}
		ns, at = int(p[1])+int(p[2])<<8+0x7F00, 3
	}
	li := 0
	if ns != 0 {
		if at >= n {
			return false
		}
		modes := p[at]
		at++
		if modes&3 != 0 {
			return false
		}
		tabs := [3]zstdTab{
			{&z.ll, &z.haveLL, llDef, 36, 6, 9, int(modes >> 6)},
			{&z.of, &z.haveOF, ofDef, 32, 5, 8, int(modes >> 4 & 3)},
			{&z.ml, &z.haveML, mlDef, 53, 6, 9, int(modes >> 2 & 3)},
		}
		for _, t := range tabs {
			switch t.mode {
			case 0:
				fseBuild(t.t, t.def, t.defAL)
			case 1:
				if at >= n || int(p[at]) >= t.nsym {
					return false
				}
				*t.t = zstdFse{sym: []byte{p[at]}, nb: []byte{0}, base: []uint16{0}}
				at++
			case 2:
				cnt, al, d := fseDesc(p[at:], t.maxAL, t.nsym)
				if d < 0 || !fseBuild(t.t, cnt, al) {
					return false
				}
				at += d
			case 3:
				if !*t.have {
					return false
				}
			}
			*t.have = true
		}
		in := backBits{p: p[at:]}
		if !in.init() {
			return false
		}
		sl, so, sm := uint32(in.read(z.ll.log)), uint32(in.read(z.of.log)), uint32(in.read(z.ml.log))
		for k := range ns {
			llc, ofc, mlc := z.ll.sym[sl], z.of.sym[so], z.ml.sym[sm]
			if llc > 35 || mlc > 52 || ofc > 31 {
				return false
			}
			ov := 1<<ofc + uint32(in.read(int(ofc)))
			ml := mlBase[mlc] + uint32(in.read(int(mlBits[mlc])))
			ll := llBase[llc] + uint32(in.read(int(llBits[llc])))
			if k+1 < ns {
				sl = uint32(z.ll.base[sl]) + uint32(in.read(int(z.ll.nb[sl])))
				sm = uint32(z.ml.base[sm]) + uint32(in.read(int(z.ml.nb[sm])))
				so = uint32(z.of.base[so]) + uint32(in.read(int(z.of.nb[so])))
			}
			if in.over() || li+int(ll) > len(lit) {
				return false
			}
			// The output of the block kept to its limit (3.1.1.2):
			// ll and ml are each below 2^18, so their sum does not
			// wrap.
			if ll+ml > room {
				return false
			}
			room -= ll + ml
			for range ll {
				z.emit(lit[li])
				li++
			}
			off := applyOffset(&z.rep, ov, ll)
			if off == 0 || int(off) > len(z.hist) || int(off) > z.window+z.dictN {
				return false
			}
			from := len(z.hist) - int(off)
			for j := range int(ml) {
				z.emit(z.hist[from+j])
			}
		}
	}
	if uint32(len(lit)-li) > room {
		return false
	}
	for _, c := range lit[li:] {
		z.emit(c)
	}
	return true
}

// header reads a frame header at p (all of it). It returns false for a
// frame that the decoder does not take.
func (z *Zstd) header(p []byte) bool {
	fhd := p[0]
	single := fhd&0x20 != 0
	if fhd&0x08 != 0 {
		return false
	}
	z.checksum = fhd&0x04 != 0
	did := int(fhd & 3)
	if did == 3 {
		did = 4
	}
	fcs := 0
	switch f := fhd >> 6; {
	case f != 0:
		fcs = 1 << f
	case single:
		fcs = 1
	}
	at := 1
	var win uint64
	if !single {
		wd := p[at]
		at++
		wb := uint64(1) << (10 + wd>>3)
		win = wb + wb/8*uint64(wd&7)
	}
	at += did
	z.frameLeft = ^uint64(0)
	if fcs != 0 {
		var v uint64
		for k := range fcs {
			v |= uint64(p[at+k]) << (8 * k)
		}
		if fcs == 2 {
			v += 256
		}
		if single {
			win = v
		}
		z.frameLeft = v
	}
	// The frame cannot take a window larger than that of Init (the one
	// agreed in XID).
	if win > uint64(z.maxWindow) {
		return false
	}
	z.window = int(max(win, 1))
	return true
}

// blockRoom returns the octets that the next block can give at the
// most: Block_Maximum_Size (3.1.1.2), or less when the content size of
// the frame has less left.
func (z *Zstd) blockRoom() uint32 {
	return uint32(min(zstdMaxBlock, z.frameLeft))
}

// decodeBlock carries out the octets of a block (of type blockType). It
// returns false for a bad block.
func (z *Zstd) decodeBlock(p []byte) bool {
	room := z.blockRoom()
	before := len(z.hist)
	switch z.blockType {
	case 0:
		if uint32(len(p)) > room {
			return false
		}
		for _, c := range p {
			z.emit(c)
		}
	case 1:
		if uint32(z.blockSize) > room {
			return false
		}
		for range z.blockSize {
			z.emit(p[0])
		}
	case 2:
		lit, l := z.literals(p)
		if l < 0 || !z.sequences(p[l:], lit, room) {
			return false
		}
	default:
		return false
	}
	if z.frameLeft != ^uint64(0) {
		z.frameLeft -= uint64(len(z.hist) - before)
	}
	z.trim()
	return true
}

// afterBlock goes on after the last octets of a block: the checksum or
// the end of the frame after the last block, else the next block.
func (z *Zstd) afterBlock() {
	switch {
	case !z.lastBlock:
		z.st, z.need = zstBlockHeader, 3
	case z.checksum:
		z.st, z.need, z.skip = zstSkip, 4, 4
	default:
		z.st, z.need = zstDone, 0
	}
}

// Decode takes one received octet and keeps it until a step has all of
// its octets. It returns -1 on an error of the stream.
func (z *Zstd) Decode(octet byte) int {
	if !z.Ready() || z.st == zstError {
		return -1
	}
	if z.st == zstDone {
		// Another frame: the history again (the dictionary kept).
		z.hist = z.hist[:z.dictN]
		z.st, z.need = zstMagic, 4
	}
	z.in = append(z.in, octet)
	for len(z.in) >= z.need && z.st != zstDone {
		p := z.in
		used := z.need
		switch z.st {
		case zstMagic:
			switch m := le32(p); {
			case m == zstdMagic:
				z.st, z.need = zstHeader, 1
				z.frameStart()
			case m&0xFFFFFFF0 == 0x184D2A50:
				z.st, z.need, z.skip = zstSkip, 4, -1
			default:
				z.st = zstError
				return -1
			}
		case zstHeader:
			fhd := p[0]
			single := fhd&0x20 != 0
			did := int(fhd & 3)
			if did == 3 {
				did = 4
			}
			hs := 1 + did
			if !single {
				hs++
			}
			switch f := fhd >> 6; {
			case f != 0:
				hs += 1 << f
			case single:
				hs++
			}
			if len(z.in) < hs {
				z.need = hs
				return 0
			}
			if !z.header(p[:hs]) {
				z.st = zstError
				return -1
			}
			used = hs
			z.st, z.need = zstBlockHeader, 3
		case zstBlockHeader:
			h := uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16
			z.lastBlock = h&1 != 0
			z.blockType = int(h >> 1 & 3)
			z.blockSize = int(h >> 3)
			if z.blockType == 3 || z.blockSize > zstdMaxBlock {
				z.st = zstError
				return -1
			}
			z.st, z.need = zstBlock, z.blockSize
			if z.blockType == 1 {
				z.need = 1
			}
			if z.need == 0 {
				// An empty raw block.
				z.in = z.in[used:]
				used = 0
				z.afterBlock()
			}
		case zstBlock:
			if !z.decodeBlock(p[:z.need]) {
				z.st = zstError
				return -1
			}
			z.afterBlock()
		case zstSkip:
			if z.skip < 0 {
				// The size of a skippable frame.
				z.skip = int(int32(le32(p)))
				z.need = max(z.skip, 0)
				z.skip = 0
				if z.need != 0 {
					break
				}
			}
			z.st, z.need = zstDone, 0
		}
		if used != 0 {
			z.in = append(z.in[:0], z.in[used:]...)
		}
		if z.st == zstDone {
			break
		}
	}
	return 0
}

// FlushDecoder does nothing: the decoder has nothing to flush.
func (z *Zstd) FlushDecoder() int { return 0 }
