// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import "math/bits"

// V.ARC's LZ (12.2), as varc_lz.cpp: matches against the last 256 KiB of
// the stream and a range coder with adaptive probabilities, in blocks
// that the far end can read as soon as each arrives. The encoder's
// search for matches is D-Modem's; the format is the specification's.

// The plan of LZ.
const (
	LZWindow      = 1 << 18          // the history
	LZMinMatch    = 3                // the shortest match
	LZMaxMatch    = LZMinMatch + 255 // the longest match
	LZStoredUnder = 24               // a shorter block goes as it is
	LZBlock       = LZWindow / 4     // the most octets in a block
	lzMask        = LZWindow - 1     // a place in the history
	lzTop         = 1 << 24          // the range coder's least range
	lzMove        = 5                // how fast a probability moves
	lzHashBits    = 16               // the bits of the hash of three octets
	lzChain       = 48               // the places that the encoder tries
	lzHalf        = 1024             // a probability of one half, in 2048ths
	lzVarintMost  = 5                // the most octets of a varint
	lzBadVarint   = ^uint64(0)       // a varint longer than lzVarintMost
)

// lzModel is what both ends learn of the stream: the same at each end.
type lzModel struct {
	isMatch, isRep, lenChoice [2]uint16
	lenLow, lenMid            [8]uint16
	lenHigh                   [256]uint16
	literal                   [8][256]uint16
	distBits                  [4][32]uint16
	distNext                  [32]uint16
	distLow                   [16]uint16
	rep                       uint32 // the last distance
	afterMatch                int    // 1 if the last item was a match
	before                    byte   // the last octet
}

// init sets the model at the start: each probability one half.
func (m *lzModel) init() {
	fill := func(p []uint16) {
		for i := range p {
			p[i] = lzHalf
		}
	}
	fill(m.isMatch[:])
	fill(m.isRep[:])
	fill(m.lenChoice[:])
	fill(m.lenLow[:])
	fill(m.lenMid[:])
	fill(m.lenHigh[:])
	for i := range m.literal {
		fill(m.literal[i][:])
	}
	for i := range m.distBits {
		fill(m.distBits[i][:])
	}
	fill(m.distNext[:])
	fill(m.distLow[:])
	m.rep, m.afterMatch, m.before = 1, 0, 0
}

// moveProb moves the probability *p of a 0 toward bit b.
func moveProb(p *uint16, b uint32) {
	if b == 0 {
		*p += (2048 - *p) >> lzMove
	} else {
		*p -= *p >> lzMove
	}
}

// rangeOut is the range coder's encoder.
type rangeOut struct {
	low     uint64
	rng     uint32
	cache   byte
	pending uint64
	out     []byte
}

// newRangeOut returns an encoder at the start.
func newRangeOut() *rangeOut { return &rangeOut{rng: 0xFFFFFFFF, pending: 1} }

// bit codes bit b with the probability *p of a 0 (in 2048ths), which
// then moves toward b.
func (r *rangeOut) bit(p *uint16, b uint32) {
	bound := (r.rng >> 11) * uint32(*p)
	if b == 0 {
		r.rng = bound
	} else {
		r.low += uint64(bound)
		r.rng -= bound
	}
	moveProb(p, b)
	r.normalize()
}

// direct codes the low n bits of v, each with even odds, the highest
// first.
func (r *rangeOut) direct(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		r.rng >>= 1
		if v>>i&1 != 0 {
			r.low += uint64(r.rng)
		}
		r.normalize()
	}
}

// tree codes the low n bits of v through the tree of probabilities p,
// the highest bit first.
func (r *rangeOut) tree(p []uint16, n int, v uint32) {
	node := uint32(1)
	for i := n - 1; i >= 0; i-- {
		b := v >> i & 1
		r.bit(&p[node], b)
		node = node<<1 | b
	}
}

// finish returns what was coded.
func (r *rangeOut) finish() []byte {
	for range 5 {
		r.shift()
	}
	return r.out
}

// normalize brings the range back to 2^24 or more, an octet out for
// each 8 bits.
func (r *rangeOut) normalize() {
	for r.rng < lzTop {
		r.rng <<= 8
		r.shift()
	}
}

// shift puts the top octet of low out (held while a carry can change
// it).
func (r *rangeOut) shift() {
	if r.low < 0xFF000000 || r.low > 0xFFFFFFFF {
		carry := byte(r.low >> 32)
		o := r.cache
		for {
			r.out = append(r.out, o+carry)
			o = 0xFF
			if r.pending--; r.pending == 0 {
				break
			}
		}
		r.cache = byte(r.low >> 24)
	}
	r.pending++
	r.low = (r.low & 0x00FFFFFF) << 8
}

// rangeIn is the range coder's decoder.
type rangeIn struct {
	in        []byte
	at        int
	rng, code uint32
}

// newRangeIn returns a decoder of coded. The first octet is the
// encoder's cache, always 0.
func newRangeIn(coded []byte) *rangeIn {
	r := &rangeIn{in: coded, at: 1, rng: 0xFFFFFFFF}
	for range 4 {
		r.code = r.code<<8 | uint32(r.next())
	}
	return r
}

// bit returns a bit with the probability *p of a 0, which then moves.
func (r *rangeIn) bit(p *uint16) uint32 {
	bound := (r.rng >> 11) * uint32(*p)
	var b uint32
	if r.code < bound {
		r.rng = bound
	} else {
		r.code -= bound
		r.rng -= bound
		b = 1
	}
	moveProb(p, b)
	r.normalize()
	return b
}

// direct returns n bits with even odds, the highest first.
func (r *rangeIn) direct(n int) uint32 {
	var v uint32
	for range n {
		r.rng >>= 1
		var b uint32
		if r.code >= r.rng {
			r.code -= r.rng
			b = 1
		}
		v = v<<1 | b
		r.normalize()
	}
	return v
}

// tree returns n bits through the tree p.
func (r *rangeIn) tree(p []uint16, n int) uint32 {
	node := uint32(1)
	for range n {
		node = node<<1 | r.bit(&p[node])
	}
	return node - 1<<n
}

// overran tells that the decoder read more than the block holds.
func (r *rangeIn) overran() bool { return r.at > len(r.in)+4 }

// next returns the next octet of the block, 0 past its end.
func (r *rangeIn) next() byte {
	var o byte
	if r.at < len(r.in) {
		o = r.in[r.at]
	}
	r.at++
	return o
}

// normalize brings the range back to 2^24 or more, an octet in for each
// 8 bits.
func (r *rangeIn) normalize() {
	for r.rng < lzTop {
		r.rng <<= 8
		r.code = r.code<<8 | uint32(r.next())
	}
}

// putVarint appends v as 7 bits an octet, the lowest first, bit 7 set
// on all but the last.
func putVarint(out []byte, v uint64) []byte {
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// getVarint returns the varint at q[from] and its octets, and false if
// it is not all there. The value is lzBadVarint if it is longer than
// lzVarintMost octets.
func getVarint(q []byte, from int) (v uint64, used int, ok bool) {
	for i := range lzVarintMost {
		if from+i >= len(q) {
			return 0, 0, false
		}
		o := q[from+i]
		v |= uint64(o&0x7F) << (7 * i)
		if o&0x80 == 0 {
			return v, i + 1, true
		}
	}
	return lzBadVarint, lzVarintMost, true
}

// hash3 returns the hash of three octets.
func hash3(a, b, c byte) uint32 {
	key := uint32(a) | uint32(b)<<8 | uint32(c)<<16
	return key * 2654435761 >> (32 - lzHashBits)
}

// LZEncoder is the encoder of V.ARC's LZ.
type LZEncoder struct {
	m    lzModel
	ring []byte
	pos  uint64
	head []int64
	prev []int64
}

// NewLZEncoder returns an encoder at the start of the stream.
func NewLZEncoder() *LZEncoder {
	e := &LZEncoder{ring: make([]byte, LZWindow), head: make([]int64, 1<<lzHashBits), prev: make([]int64, LZWindow)}
	e.m.init()
	for i := range e.head {
		e.head[i] = -1
	}
	for i := range e.prev {
		e.prev[i] = -1
	}
	return e
}

// keep puts octets into the history, each three a place to find a
// match.
func (e *LZEncoder) keep(in []byte) {
	for _, o := range in {
		e.ring[e.pos&lzMask] = o
		e.pos++
		if e.pos >= 3 {
			p := e.pos - 3
			h := hash3(e.ring[p&lzMask], e.ring[(p+1)&lzMask], e.ring[(p+2)&lzMask])
			e.prev[p&lzMask] = e.head[h]
			e.head[h] = int64(p)
		}
	}
}

// at returns octet pos of the stream: in the history, or in[i] on (pos
// is the place of in[i]).
func (e *LZEncoder) at(pos uint64, in []byte, i int) byte {
	if pos < e.pos {
		return e.ring[pos&lzMask]
	}
	return in[i+int(pos-e.pos)]
}

// longest returns the length of the longest match for in[i] on (0 for
// none) and its distance.
func (e *LZEncoder) longest(in []byte, i int) (best int, dist uint32) {
	left := len(in) - i
	if left < LZMinMatch {
		return 0, 0
	}
	most := min(left, LZMaxMatch)
	try := func(from uint64) {
		// a match that differs at the length of the best so far is not
		// longer: most candidates go on one octet
		if best > 0 && e.at(from+uint64(best), in, i) != in[i+best] {
			return
		}
		k := 0
		for k < most && e.at(from+uint64(k), in, i) == in[i+k] {
			k++
		}
		if k >= LZMinMatch && k > best {
			best, dist = k, uint32(e.pos-from)
		}
	}
	// the last distance first: it costs the least
	if uint64(e.m.rep) <= e.pos && e.m.rep < LZWindow {
		try(e.pos - uint64(e.m.rep))
	}
	from := e.head[hash3(in[i], in[i+1], in[i+2])]
	for c := 0; c < lzChain && best < most; c++ {
		if from < 0 || uint64(from) >= e.pos || e.pos-uint64(from) >= LZWindow-LZMaxMatch {
			break
		}
		try(uint64(from))
		from = e.prev[uint64(from)&lzMask]
	}
	return best, dist
}

// Encode appends the blocks for the octets in to out, and returns it.
func (e *LZEncoder) Encode(out, in []byte) []byte {
	for i := 0; i < len(in); i += LZBlock {
		out = e.block(out, in[i:min(len(in), i+LZBlock)])
	}
	return out
}

// codeLength codes the length of a match less LZMinMatch.
func (e *LZEncoder) codeLength(rc *rangeOut, k uint32) {
	m := &e.m
	switch {
	case k < 8:
		rc.bit(&m.lenChoice[0], 0)
		rc.tree(m.lenLow[:], 3, k)
	case k < 16:
		rc.bit(&m.lenChoice[0], 1)
		rc.bit(&m.lenChoice[1], 0)
		rc.tree(m.lenMid[:], 3, k-8)
	default:
		rc.bit(&m.lenChoice[0], 1)
		rc.bit(&m.lenChoice[1], 1)
		rc.tree(m.lenHigh[:], 8, k-16)
	}
}

// codeDistance codes a new distance of a match of length k+LZMinMatch.
func (e *LZEncoder) codeDistance(rc *rangeOut, k, dist uint32) {
	m := &e.m
	n := bits.Len32(dist)
	rc.tree(m.distBits[min(k, 3)][:], 5, uint32(n))
	if n < 2 {
		return
	}
	below := n - 1
	rest := dist & (1<<below - 1)
	rc.bit(&m.distNext[n], rest>>(below-1)&1)
	left := below - 1
	low := rest & (1<<left - 1)
	if left > 4 {
		rc.direct(low>>4, left-4)
		rc.tree(m.distLow[:], 4, low&15)
	} else if left > 0 {
		rc.direct(low, left)
	}
}

// block appends one block of the octets in to out.
func (e *LZEncoder) block(out, in []byte) []byte {
	n := len(in)
	if n == 0 {
		return out
	}
	m := &e.m
	if n < LZStoredUnder {
		out = putVarint(out, uint64(n)<<1)
		out = append(out, in...)
		e.keep(in)
		m.before, m.afterMatch = in[n-1], 0
		return out
	}
	rc := newRangeOut()
	for i := 0; i < n; {
		l, dist := e.longest(in, i)
		st := m.afterMatch
		if l == 0 {
			rc.bit(&m.isMatch[st], 0)
			rc.tree(m.literal[m.before>>5][:], 8, uint32(in[i]))
			e.keep(in[i : i+1])
			m.before, m.afterMatch = in[i], 0
			i++
			continue
		}
		rc.bit(&m.isMatch[st], 1)
		again := dist == m.rep
		var r uint32
		if again {
			r = 1
		}
		rc.bit(&m.isRep[st], r)
		k := uint32(l - LZMinMatch)
		e.codeLength(rc, k)
		if !again {
			e.codeDistance(rc, k, dist)
			m.rep = dist
		}
		e.keep(in[i : i+l])
		i += l
		m.before, m.afterMatch = in[i-1], 1
	}
	coded := rc.finish()
	out = putVarint(out, uint64(n)<<1|1)
	out = putVarint(out, uint64(len(coded)))
	return append(out, coded...)
}

// LZDecoder is the decoder of V.ARC's LZ.
type LZDecoder struct {
	m       lzModel
	ring    []byte
	pos     uint64
	waiting []byte
	broken  bool
}

// NewLZDecoder returns a decoder at the start of the stream.
func NewLZDecoder() *LZDecoder {
	d := &LZDecoder{ring: make([]byte, LZWindow)}
	d.m.init()
	return d
}

// put puts one octet of the stream out, and into the history.
func (d *LZDecoder) put(out []byte, o byte) []byte {
	d.ring[d.pos&lzMask] = o
	d.pos++
	return append(out, o)
}

// Decode takes octets as they arrived, cut anywhere, and appends the
// stream of each whole block to out. It returns false if the octets
// are not a stream of this format (the decoder then stays broken).
func (d *LZDecoder) Decode(out, in []byte) ([]byte, bool) {
	if d.broken {
		return out, false
	}
	d.waiting = append(d.waiting, in...)
	for {
		q := d.waiting
		head, used, ok := getVarint(q, 0)
		if !ok {
			return out, true
		}
		n := head >> 1
		if head == lzBadVarint || n == 0 || n > LZBlock {
			d.broken = true
			return out, false
		}
		if head&1 == 0 {
			if uint64(len(q)) < uint64(used)+n {
				return out, true
			}
			for _, o := range q[used : used+int(n)] {
				out = d.put(out, o)
				d.m.before = o
			}
			d.m.afterMatch = 0
			d.consume(used + int(n))
			continue
		}
		size, more, ok := getVarint(q, used)
		if !ok {
			return out, true
		}
		if size == lzBadVarint || size > 2*n+64 {
			d.broken = true
			return out, false
		}
		if uint64(len(q)) < uint64(used+more)+size {
			return out, true
		}
		start := used + more
		coded := q[start : start+int(size)]
		if out, ok = d.block(out, coded, int(n)); !ok {
			d.broken = true
			return out, false
		}
		d.consume(start + int(size))
	}
}

// consume drops the first n octets that wait, and keeps the rest at
// the start of the buffer.
func (d *LZDecoder) consume(n int) {
	rest := copy(d.waiting, d.waiting[n:])
	d.waiting = d.waiting[:rest]
}

// block appends one coded block of n octets of the stream to out; false
// if it is not one.
func (d *LZDecoder) block(out, coded []byte, n int) ([]byte, bool) {
	m := &d.m
	rc := newRangeIn(coded)
	for done := 0; done < n; {
		st := m.afterMatch
		if rc.bit(&m.isMatch[st]) == 0 {
			o := byte(rc.tree(m.literal[m.before>>5][:], 8))
			out = d.put(out, o)
			m.before, m.afterMatch = o, 0
			done++
			continue
		}
		again := rc.bit(&m.isRep[st]) == 1
		var k uint32
		switch {
		case rc.bit(&m.lenChoice[0]) == 0:
			k = rc.tree(m.lenLow[:], 3)
		case rc.bit(&m.lenChoice[1]) == 0:
			k = 8 + rc.tree(m.lenMid[:], 3)
		default:
			k = 16 + rc.tree(m.lenHigh[:], 8)
		}
		count := int(k) + LZMinMatch
		if !again {
			nb := rc.tree(m.distBits[min(k, 3)][:], 5)
			var dist uint32
			if nb >= 1 {
				dist = 1
			}
			if nb >= 2 {
				below := nb - 1
				rest := rc.bit(&m.distNext[nb]) << (below - 1)
				left := int(below) - 1
				if left > 4 {
					rest |= rc.direct(left-4) << 4
					rest |= rc.tree(m.distLow[:], 4)
				} else if left > 0 {
					rest |= rc.direct(left)
				}
				dist = 1<<below | rest
			}
			m.rep = dist
		}
		dist := uint64(m.rep)
		if dist == 0 || dist > d.pos || dist >= LZWindow || done+count > n || rc.overran() {
			return out, false
		}
		for range count {
			out = d.put(out, d.ring[(d.pos-dist)&lzMask])
		}
		m.before, m.afterMatch = d.ring[(d.pos-1)&lzMask], 1
		done += count
	}
	return out, !rc.overran()
}
