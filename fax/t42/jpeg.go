// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t42 is ITU-T T.81 sequential JPEG as T.4 Annex E uses it for
// colour and grey-scale fax (8-bit baseline, 12-bit extended, the
// G3FAX APP1 segments), and the conversions between sRGB and the
// CIELAB of T.42 (any gamut and illuminant of T.4 E.6.6 and E.6.7) and
// ITU-YCC, in 8 or 12 bits.
//
// The encoder writes what T.4 E.6.2 lists: SOI, the G3FAX APP1 (version
// 1994, the resolution), G3FAX1 and G3FAX2 (E.6.6, E.6.7) for a gamut
// or an illuminant that is not the default, DQT (the tables of T.81 K.1
// and K.2 scaled for the quality), DHT, SOF0 or SOF1, one interleaved
// scan of 8x8 DCT blocks (L* in four blocks and a*, b* in one each for
// the 4:1:1 of T.4), and EOI. DRI with RSTn, and DNL in place of the
// line count of the frame header, are options. 8-bit samples are
// baseline (SOF0) with the tables of K.3 to K.6, the "preferred" tables
// of DCS bit 70. 12-bit samples (DCS bit 71) are extended (SOF1) with
// tables made for the image (T.81 K.2), because K.3 to K.6 do not have
// the larger categories. The decoder takes any baseline or extended
// Huffman sequential frame of 8 or 12 bits: sampling factors up to 4,
// scans of some of the components, 8 or 16-bit quantisation tables,
// restarts, DNL and the G3FAX segments. It skips other APPn and COM.
package t42

import (
	"bytes"
	"math"
)

// The markers of T.81.
const (
	mSOF0 = 0xc0
	mSOF1 = 0xc1
	mDHT  = 0xc4
	mRST0 = 0xd0
	mSOI  = 0xd8
	mEOI  = 0xd9
	mSOS  = 0xda
	mDQT  = 0xdb
	mDNL  = 0xdc
	mDRI  = 0xdd
	mAPP1 = 0xe1
)

// Image is an image of Comps (1 or 3) samples a pel, a row after
// another, each of Colour.Bits bits.
type Image struct {
	Width, Height int
	Comps         int
	Pix           []uint16
	// DPI is the resolution in the G3FAX APP1 (0: none).
	DPI int
	// Colour tells what the samples mean. The decoder sets the bits,
	// and the gamut and illuminant of G3FAX1 and G3FAX2 (else the
	// defaults). It cannot know YCC (T.30 tells it): the caller sets
	// it.
	Colour Colour
}

// Options tells how an image is coded.
type Options struct {
	Quality int // 1 to 100, which scales T.81 K.1 and K.2
	// Subsample codes a* and b* of 3 components at half the pels each
	// way (the 4:1:1 of T.4).
	Subsample bool
	DPI       int // in the G3FAX APP1 (0: none)
	Restart   int // MCUs between RSTn (0: none)
	// DNL gives the lines in DNL after the scan, and Y 0 in the frame
	// header.
	DNL bool
	// ColourInfo writes G3FAX1 and G3FAX2 for CIELAB also for the
	// default gamut and D50 (without it, only for others).
	ColourInfo bool
}

// DefaultOptions returns the options of a fax page: quality 75, 4:1:1
// and 200 dpi.
func DefaultOptions() Options { return Options{Quality: 75, Subsample: true, DPI: 200} }

// huff is a Huffman table: for the encoder the code of each value, for
// the decoder MAXCODE, VALPTR and MINCODE of T.81 F.2.2.3.
type huff struct {
	bits    [16]byte
	vals    [256]byte
	n       int
	code    [256]uint16
	size    [256]byte
	maxcode [18]int32
	mincode [17]int32
	valptr  [17]int32
}

// init makes the table from its counts and values (T.81 Annex C). It
// returns false when they do not make a code.
func (h *huff) init(bits, vals []byte) bool {
	copy(h.bits[:], bits[:16])
	h.n = 0
	for _, b := range h.bits {
		h.n += int(b)
	}
	if h.n > 256 || len(vals) < h.n {
		return false
	}
	copy(h.vals[:], vals[:h.n])
	h.size = [256]byte{}
	c, k := uint32(0), 0
	for l := 1; l <= 16; l++ {
		h.valptr[l] = int32(k)
		h.mincode[l] = int32(c)
		for range h.bits[l-1] {
			h.code[h.vals[k]] = uint16(c)
			h.size[h.vals[k]] = byte(l)
			c++
			k++
		}
		h.maxcode[l] = -1
		if h.bits[l-1] != 0 {
			h.maxcode[l] = int32(c) - 1
		}
		if c > 1<<l {
			return false
		}
		c <<= 1
	}
	h.maxcode[17] = math.MaxInt32
	return true
}

// basis is the DCT basis of T.81 A.3.3: C(u)/2 cos((2x + 1) u pi / 16).
var basis [8][8]float32

func init() {
	for u := range 8 {
		for x := range 8 {
			c := 0.5
			if u == 0 {
				c = 0.5 / math.Sqrt2
			}
			basis[u][x] = float32(c * math.Cos(float64((2*x+1)*u)*math.Pi/16))
		}
	}
}

// fdct returns the forward DCT of 8x8 samples (level shifted), in the
// natural order.
func fdct(s *[64]float32, f *[64]float32) {
	var t [64]float32
	for v := range 8 {
		for x := range 8 {
			var a float32
			for y := range 8 {
				a += basis[v][y] * s[y*8+x]
			}
			t[v*8+x] = a
		}
	}
	for v := range 8 {
		for u := range 8 {
			var a float32
			for x := range 8 {
				a += basis[u][x] * t[v*8+x]
			}
			f[v*8+u] = a
		}
	}
}

// idct writes the inverse DCT into 8x8 samples.
//
//   - f: the coefficients, natural order.
//   - out, stride: the first sample and the samples in a row.
//   - mid: the level shift.
//   - top: the largest sample.
func idct(f *[64]float32, out []uint16, stride, mid, top int) {
	var t [64]float32
	for v := range 8 {
		for x := range 8 {
			var a float32
			for u := range 8 {
				a += basis[u][x] * f[v*8+u]
			}
			t[v*8+x] = a
		}
	}
	for y := range 8 {
		for x := range 8 {
			a := float32(mid)
			for v := range 8 {
				a += basis[v][y] * t[v*8+x]
			}
			out[y*stride+x] = uint16(clamp(roundInt(float64(a)), 0, top))
		}
	}
}

// roundInt rounds to the nearest integer, ties to even (as lrint).
func roundInt(v float64) int { return int(math.RoundToEven(v)) }

// clamp returns v limited to lo to hi.
func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// bitOut writes entropy-coded bits, 0xff stuffed with 0x00.
type bitOut struct {
	out []byte
	acc uint32
	n   int
}

// put writes the n low bits of v, the highest first.
func (b *bitOut) put(v uint32, n int) {
	b.acc = b.acc<<n | v&(1<<n-1)
	b.n += n
	for b.n >= 8 {
		c := byte(b.acc >> (b.n - 8))
		b.out = append(b.out, c)
		if c == 0xff {
			b.out = append(b.out, 0)
		}
		b.n -= 8
	}
	b.acc &= 1<<b.n - 1
}

// flush fills the last byte with ones.
func (b *bitOut) flush() {
	if b.n != 0 {
		b.put(0x7f, 8-b.n)
	}
}

// marker appends a marker and the length of its segment (0: none).
func marker(out []byte, m, n int) []byte {
	out = append(out, 0xff, byte(m))
	if n != 0 {
		out = append(out, byte(n>>8), byte(n))
	}
	return out
}

// put16 appends a 16-bit number.
func put16(out []byte, v int) []byte { return append(out, byte(v>>8), byte(v)) }

// category returns the magnitude category of v: the bits of |v|.
func category(v int) int {
	a, s := max(v, -v), 0
	for a != 0 {
		s++
		a >>= 1
	}
	return s
}

// sink is where an encoder pass puts the symbols of a block: the bits
// out (with the tables), or only the count of each symbol.
type sink struct {
	bo       *bitOut
	dc, ac   *huff
	cdc, cac []uint32
}

// sym puts a DC (isAC false) or AC symbol, then n bits of v.
func (s *sink) sym(isAC bool, sym int, v uint32, n int) {
	if s.cdc != nil {
		if isAC {
			s.cac[sym]++
		} else {
			s.cdc[sym]++
		}
		return
	}
	h := s.dc
	if isAC {
		h = s.ac
	}
	s.bo.put(uint32(h.code[sym]), int(h.size[sym]))
	if n != 0 {
		s.bo.put(v, n)
	}
}

// encodeBlock codes one block: its DC as a difference from pred, then
// the run-lengths of its AC coefficients.
//
//   - out: where the symbols go.
//   - s: the samples, level shifted.
//   - q: the quantisation table, natural order.
//   - pred: the DC of the last block of the component.
//   - acmax: the largest category of an AC coefficient (10 for 8 bits,
//     14 for 12).
func encodeBlock(out *sink, s *[64]float32, q *[64]uint16, pred *int, acmax int) {
	var f [64]float32
	var c [64]int
	lim := 1<<acmax - 1
	fdct(s, &f)
	for k := range 64 {
		c[k] = roundInt(float64(f[zigzag[k]] / float32(q[zigzag[k]])))
		if k > 0 {
			c[k] = clamp(c[k], -lim, lim)
		}
	}
	d := c[0] - *pred
	t := category(d)
	*pred = c[0]
	out.sym(false, t, magBits(d), t)
	run := 0
	for k := 1; k < 64; k++ {
		if c[k] == 0 {
			run++
			continue
		}
		for run > 15 {
			out.sym(true, 0xf0, 0, 0)
			run -= 16
		}
		sz := category(c[k])
		out.sym(true, run<<4|sz, magBits(c[k]), sz)
		run = 0
	}
	if run != 0 {
		out.sym(true, 0, 0, 0)
	}
}

// magBits returns the bits that follow a symbol for v (one less for a
// negative v, T.81 F.1.2.1).
func magBits(v int) uint32 {
	if v < 0 {
		return uint32(v - 1)
	}
	return uint32(v)
}

// optimalTable returns BITS and HUFFVAL of a table for the counts of the
// symbols (T.81 K.2): the codes at most 16 bits and none of all ones (a
// reserved symbol of count 1 takes it, as in Figure K.1).
func optimalTable(count []uint32) (bits [16]byte, vals []byte) {
	var freq [257]int64
	var size, next [257]int
	anySym := false
	for i := range 256 {
		freq[i] = int64(count[i])
		anySym = anySym || count[i] != 0
	}
	if !anySym {
		freq[0] = 1
	}
	freq[256] = 1
	for i := range next {
		next[i] = -1
	}
	for {
		// the two least counts (the higher symbol first on a tie)
		c1, c2 := -1, -1
		for i := range 257 {
			if freq[i] != 0 && (c1 < 0 || freq[i] <= freq[c1]) {
				c1 = i
			}
		}
		for i := range 257 {
			if freq[i] != 0 && i != c1 && (c2 < 0 || freq[i] <= freq[c2]) {
				c2 = i
			}
		}
		if c2 < 0 {
			break
		}
		freq[c1] += freq[c2]
		freq[c2] = 0
		size[c1]++
		for next[c1] >= 0 {
			c1 = next[c1]
			size[c1]++
		}
		next[c1] = c2
		size[c2]++
		for next[c2] >= 0 {
			c2 = next[c2]
			size[c2]++
		}
	}
	var n [258]int
	for i := range 257 {
		if size[i] != 0 {
			n[size[i]]++
		}
	}
	// Figure K.3: the codes longer than 16 bits moved up
	for i := 257; i > 16; i-- {
		for n[i] > 0 {
			j := i - 2
			for n[j] == 0 {
				j--
			}
			n[i] -= 2
			n[i-1]++
			n[j+1] += 2
			n[j]--
		}
	}
	i := 16
	for n[i] == 0 {
		i--
	}
	n[i]-- // (the code of the reserved symbol)
	for l := 1; l <= 16; l++ {
		bits[l-1] = byte(n[l])
	}
	for l := 1; l <= 256; l++ {
		for v := range 256 {
			if size[v] == l {
				vals = append(vals, byte(v))
			}
		}
	}
	return
}

// scaleQ returns the quantisation table for a quality, as libjpeg scales
// the tables of T.81.
func scaleQ(base []byte, quality int) (q [64]uint16) {
	s := 200 - quality*2
	switch {
	case quality < 1:
		s = 5000
	case quality < 50:
		s = 5000 / quality
	case quality > 100:
		s = 0
	}
	for i := range 64 {
		q[i] = uint16(clamp((int(base[i])*s+50)/100, 1, 255))
	}
	return
}

// Encode returns a JPEG of img.Colour.Bits samples: SOI, the G3FAX APP1
// (and G3FAX1, G3FAX2 for a CIELAB gamut or illuminant that is not the
// default), DQT, DHT, SOF0 (8 bits, the tables of T.81 K.3 to K.6) or
// SOF1 (12 bits, Huffman tables made for the image, T.81 K.2), one
// interleaved scan, EOI. It returns nil when the bits are not 8 or 12,
// or the samples are too few.
//
//   - img: the image.
//   - opt: how to code it.
func Encode(img *Image, opt Options) []byte {
	w, h := img.Width, img.Height
	nc := 1
	if img.Comps == 3 {
		nc = 3
	}
	sub := nc == 3 && opt.Subsample
	hmax := 1
	if sub {
		hmax = 2
	}
	p := img.Colour.Bits
	if (p != 8 && p != 12) || len(img.Pix) < w*h*nc {
		return nil
	}
	mid := 1 << (p - 1)
	q := [2][64]uint16{scaleQ(qLum, opt.Quality), scaleQ(qChr, opt.Quality)}
	nt := 1
	if nc == 3 {
		nt = 2
	}

	// The samples of a component at its own size (a* and b* averaged
	// over 2x2 when subsampled), the edges repeated.
	mw := 8 * hmax
	mcux, mcuy := (w+mw-1)/mw, (h+mw-1)/mw
	sample := func(c, x, y int) float32 {
		if c == 0 || !sub {
			return float32(img.Pix[(min(y, h-1)*w+min(x, w-1))*nc+c])
		}
		s := 0
		for dy := range 2 {
			for dx := range 2 {
				s += int(img.Pix[(min(2*y+dy, h-1)*w+min(2*x+dx, w-1))*nc+c])
			}
		}
		return float32(s) / 4
	}
	var dc, ac [2]huff
	var out []byte
	bo := &bitOut{}
	// scan puts the MCUs of the scan into the sinks (one for each
	// table), with RSTn between them (only counted when emit is false).
	scan := func(sinks *[2]sink, emit bool) {
		var pred [3]int
		mcus, rst := 0, 0
		var s [64]float32
		for my := 0; my < mcuy && w > 0 && h > 0; my++ {
			for mx := range mcux {
				if opt.Restart != 0 && mcus != 0 && mcus%opt.Restart == 0 {
					if emit {
						bo.flush()
						bo.out = marker(bo.out, mRST0+rst&7, 0)
					}
					rst++
					pred = [3]int{}
				}
				mcus++
				for c := range nc {
					f, t := 1, min(c, 1)
					if c == 0 {
						f = hmax
					}
					for by := range f {
						for bx := range f {
							x0, y0 := (mx*f+bx)*8, (my*f+by)*8
							for y := range 8 {
								for x := range 8 {
									s[y*8+x] = sample(c, x0+x, y0+y) - float32(mid)
								}
							}
							encodeBlock(&sinks[t], &s, &q[t], &pred[c], p+2)
						}
					}
				}
			}
		}
	}
	if p == 8 {
		dc[0].init(dcLumBits, dcVals)
		ac[0].init(acLumBits, acLumVals)
		dc[1].init(dcChrBits, dcVals)
		ac[1].init(acChrBits, acChrVals)
	} else {
		var cs [2]sink
		for t := range cs {
			cs[t].cdc, cs[t].cac = make([]uint32, 256), make([]uint32, 256)
		}
		scan(&cs, false)
		for t := range nt {
			bits, vals := optimalTable(cs[t].cdc)
			dc[t].init(bits[:], vals)
			bits, vals = optimalTable(cs[t].cac)
			ac[t].init(bits[:], vals)
		}
	}

	out = marker(out, mSOI, 0)
	if opt.DPI != 0 {
		out = marker(out, mAPP1, 12)
		out = append(out, 'G', '3', 'F', 'A', 'X', 0)
		out = put16(out, 0x07ca)
		out = put16(out, opt.DPI)
	}
	col := &img.Colour
	if col.Space == CIELAB && (opt.ColourInfo || col.Gamut != DefaultGamut()) {
		// E.6.6: G3FAX1, offset and range of L*, a*, b*
		out = marker(out, mAPP1, 20)
		out = append(out, 'G', '3', 'F', 'A', 'X', 1)
		for i := range 3 {
			out = put16(out, col.Gamut.Offset[i])
			out = put16(out, col.Gamut.Range[i])
		}
	}
	if col.Space == CIELAB && (opt.ColourInfo || col.Illuminant != D50) {
		// E.6.7: G3FAX2, the code of the illuminant
		out = marker(out, mAPP1, 12)
		out = append(out, 'G', '3', 'F', 'A', 'X', 2)
		out = put16(out, int(col.Illuminant>>16))
		out = put16(out, int(col.Illuminant&0xffff))
	}
	out = marker(out, mDQT, 2+65*nt)
	for t := range nt {
		out = append(out, byte(t))
		for k := range 64 {
			out = append(out, byte(q[t][zigzag[k]]))
		}
	}
	dl := 2
	for t := range nt {
		dl += 2*17 + dc[t].n + ac[t].n
	}
	out = marker(out, mDHT, dl)
	for t := range nt {
		for k, hf := range []*huff{&dc[t], &ac[t]} {
			out = append(out, byte(k<<4|t))
			out = append(out, hf.bits[:]...)
			out = append(out, hf.vals[:hf.n]...)
		}
	}
	if opt.Restart != 0 {
		out = marker(out, mDRI, 4)
		out = put16(out, opt.Restart)
	}
	sof := mSOF0
	if p != 8 {
		sof = mSOF1
	}
	out = marker(out, sof, 8+3*nc)
	out = append(out, byte(p))
	if opt.DNL {
		out = put16(out, 0)
	} else {
		out = put16(out, h)
	}
	out = put16(out, w)
	out = append(out, byte(nc))
	for c := range nc {
		f := 1
		if c == 0 {
			f = hmax
		}
		out = append(out, byte(c), byte(f<<4|f), byte(min(c, 1)))
	}
	out = marker(out, mSOS, 6+2*nc)
	out = append(out, byte(nc))
	for c := range nc {
		out = append(out, byte(c), byte(0x11*min(c, 1)))
	}
	out = append(out, 0, 63, 0)

	bo.out = out
	var es [2]sink
	for t := range es {
		es[t] = sink{bo: bo, dc: &dc[t], ac: &ac[t]}
	}
	scan(&es, true)
	bo.flush()
	out = bo.out
	if opt.DNL {
		out = marker(out, mDNL, 4)
		out = put16(out, h)
	}
	return marker(out, mEOI, 0)
}

// bitIn reads entropy-coded bits as T.81 F.2.2.5 does: 0xff 0x00 is
// 0xff, and a marker gives zeros (and is left there).
type bitIn struct {
	d        []byte
	pos      int
	acc      uint32
	n        int
	atMarker bool
	ended    bool
}

// bit returns one bit.
func (b *bitIn) bit() int {
	if b.n == 0 {
		var c byte
		switch {
		case b.pos >= len(b.d):
			b.ended = true
		case b.d[b.pos] != 0xff:
			c = b.d[b.pos]
			b.pos++
		case b.pos+1 < len(b.d) && b.d[b.pos+1] == 0:
			c = 0xff
			b.pos += 2
		default:
			b.atMarker = true
		}
		b.acc, b.n = uint32(c), 8
	}
	b.n--
	return int(b.acc>>b.n) & 1
}

// bits returns s bits, the highest first.
func (b *bitIn) bits(s int) int {
	v := 0
	for range s {
		v = v<<1 | b.bit()
	}
	return v
}

// scanEnd tells that the data of the scan has ended at a marker other
// than RSTn: only padding is left before it.
func (b *bitIn) scanEnd() bool {
	if b.pos >= len(b.d) {
		return true
	}
	return b.n < 8 && b.d[b.pos] == 0xff && b.pos+1 < len(b.d) && b.d[b.pos+1] != 0 &&
		b.d[b.pos+1]&0xf8 != mRST0
}

// huffDecode returns a Huffman-coded value, -1 when no code matches.
func huffDecode(b *bitIn, h *huff) int {
	code := int32(0)
	for l := 1; l <= 16; l++ {
		code = code<<1 | int32(b.bit())
		if h.maxcode[l] >= 0 && code <= h.maxcode[l] && code >= h.mincode[l] {
			return int(h.vals[h.valptr[l]+code-h.mincode[l]])
		}
	}
	return -1
}

// extend is EXTEND of T.81 F.2.2.1.
func extend(v, t int) int {
	if t != 0 && v < 1<<(t-1) {
		return v - 1<<t + 1
	}
	return v
}

// comp is a frame component.
type comp struct {
	id, h, v, tq int
	td, ta       int
	pred         int
	pw           int // the width of the plane (padded)
	plane        []uint16
}

// decodeBlock decodes one block of P-bit samples into its place. It
// returns false when its codes are broken.
//
//   - b: the bits.
//   - c: the component.
//   - dc, ac: the tables.
//   - q: the quantisation table, natural order.
//   - bx, by: the block in the plane.
//   - p: the bits of a sample.
func decodeBlock(b *bitIn, c *comp, dc, ac *huff, q *[64]uint16, bx, by, p int) bool {
	var f [64]float32
	t := huffDecode(b, dc)
	if t < 0 || t > p+3 {
		return false
	}
	if t != 0 {
		c.pred += extend(b.bits(t), t)
	}
	f[0] = float32(c.pred * int(q[0]))
	for k := 1; k < 64; {
		rs := huffDecode(b, ac)
		if rs < 0 {
			return false
		}
		r, s := rs>>4, rs&15
		if s > p+2 {
			return false
		}
		if s == 0 {
			if r != 15 {
				break
			}
			k += 16
			continue
		}
		k += r
		if k > 63 {
			return false
		}
		f[zigzag[k]] = float32(extend(b.bits(s), s) * int(q[zigzag[k]]))
		k++
	}
	need := (by*8 + 8) * c.pw
	mid := 1 << (p - 1)
	if n := len(c.plane); n < need {
		c.plane = append(c.plane, make([]uint16, need-n)...)
		for i := n; i < need; i++ {
			c.plane[i] = uint16(mid)
		}
	}
	idct(&f, c.plane[by*8*c.pw+bx*8:], c.pw, mid, 1<<p-1)
	return true
}

// Decode decodes the first frame of a baseline (SOF0) or extended
// Huffman (SOF1, 8 or 12-bit) JPEG, its components brought to the full
// size. It returns the image, the octets up to its EOI, and 0 when it
// is whole, 1 when the data ended early (the lines so far, the rest at
// mid level), or -1 when it is no JPEG.
//
//   - data: the JPEG.
//   - maxRows: the most lines to keep.
func Decode(data []byte, maxRows int) (*Image, int, int) {
	img := &Image{Colour: DefaultColour()}
	var q [4][64]uint16
	var dc, ac [4]huff
	var haveQ, haveDC, haveAC [4]bool
	var comps [4]comp
	nf, hmax, vmax, p := 0, 1, 1, 8
	x, y, ri, rows := 0, 0, 0, 0
	frame, scanned, early, yOpen := false, false, false, false
	used := 0

	if len(data) < 4 || data[0] != 0xff || data[1] != mSOI {
		return img, 0, -1
	}
	pos := 2
	for {
		for pos < len(data) && data[pos] != 0xff {
			pos++ // (junk between markers)
		}
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos >= len(data) {
			early = true
			break
		}
		m := int(data[pos])
		pos++
		if m == mEOI {
			used = pos
			break
		}
		if m&0xf8 == mRST0 || m == 0x01 {
			continue
		}
		if pos+2 > len(data) {
			early = true
			break
		}
		sl := int(data[pos])<<8 | int(data[pos+1])
		if sl < 2 || pos+sl > len(data) {
			early = true
			break
		}
		seg := data[pos+2 : pos+sl]
		pos += sl
		switch m {
		case mAPP1:
			// T.4 E.6.5 to E.6.7: G3FAX (the resolution), G3FAX1
			// (the gamut), G3FAX2 (the illuminant)
			if len(seg) < 6 || !bytes.HasPrefix(seg, []byte("G3FAX")) {
				break
			}
			switch {
			case seg[5] == 0 && len(seg) >= 10:
				img.DPI = int(seg[8])<<8 | int(seg[9])
			case seg[5] == 1 && len(seg) >= 18:
				for i := range 3 {
					img.Colour.Gamut.Offset[i] = int(int16(uint16(seg[6+4*i])<<8 | uint16(seg[7+4*i])))
					img.Colour.Gamut.Range[i] = int(int16(uint16(seg[8+4*i])<<8 | uint16(seg[9+4*i])))
				}
			case seg[5] == 2 && len(seg) >= 10:
				img.Colour.Illuminant = uint32(seg[6])<<24 | uint32(seg[7])<<16 | uint32(seg[8])<<8 | uint32(seg[9])
			}
		case mDQT:
			for len(seg) > 0 {
				pq, tq := seg[0]>>4, seg[0]&3
				seg = seg[1:]
				n := 64
				if pq != 0 {
					n = 128
				}
				if len(seg) < n {
					return img, 0, -1
				}
				for k := range 64 {
					if pq != 0 {
						q[tq][zigzag[k]] = uint16(seg[2*k])<<8 | uint16(seg[2*k+1])
					} else {
						q[tq][zigzag[k]] = uint16(seg[k])
					}
				}
				seg = seg[n:]
				haveQ[tq] = true
			}
		case mDHT:
			for len(seg) > 0 {
				tc, th := seg[0]>>4, seg[0]&3
				seg = seg[1:]
				if len(seg) < 16 || tc > 1 {
					return img, 0, -1
				}
				n := 0
				for _, b := range seg[:16] {
					n += int(b)
				}
				if len(seg) < 16+n {
					return img, 0, -1
				}
				hf := &dc[th]
				if tc != 0 {
					hf = &ac[th]
				}
				if !hf.init(seg[:16], seg[16:16+n]) {
					return img, 0, -1
				}
				if tc != 0 {
					haveAC[th] = true
				} else {
					haveDC[th] = true
				}
				seg = seg[16+n:]
			}
		case mDRI:
			if len(seg) >= 2 {
				ri = int(seg[0])<<8 | int(seg[1])
			}
		case mSOF0, mSOF1:
			// baseline: 8 bits; extended: 8 or 12
			if frame || len(seg) < 6 || (seg[0] != 8 && (m == mSOF0 || seg[0] != 12)) {
				return img, 0, -1
			}
			p = int(seg[0])
			y = int(seg[1])<<8 | int(seg[2])
			x = int(seg[3])<<8 | int(seg[4])
			nf = int(seg[5])
			if (nf != 1 && nf != 3) || len(seg) < 6+3*nf || x == 0 || x > 16384 {
				return img, 0, -1
			}
			for c := range nf {
				cp := &comps[c]
				cp.id = int(seg[6+3*c])
				cp.h, cp.v = int(seg[7+3*c]>>4), int(seg[7+3*c]&15)
				cp.tq = int(seg[8+3*c] & 3)
				if cp.h < 1 || cp.h > 4 || cp.v < 1 || cp.v > 4 {
					return img, 0, -1
				}
				hmax, vmax = max(hmax, cp.h), max(vmax, cp.v)
			}
			if y == 0 {
				yOpen = true
				y = maxRows
			}
			y = min(y, maxRows)
			for c := range nf {
				comps[c].pw = (x + 8*hmax - 1) / (8 * hmax) * comps[c].h * 8
			}
			frame = true
		case mDNL:
			if len(seg) >= 2 && yOpen {
				if n := int(seg[0])<<8 | int(seg[1]); n != 0 && n < rows {
					rows = n
				}
				y = rows
				yOpen = false
			}
		case mSOS:
			if !frame || len(seg) < 1 {
				return img, 0, -1
			}
			ns := int(seg[0])
			if ns < 1 || ns > nf || len(seg) < 4+2*ns {
				return img, 0, -1
			}
			var sc [4]*comp
			for i := range ns {
				id, k := int(seg[1+2*i]), 0
				for k < nf && comps[k].id != id {
					k++
				}
				if k == nf {
					return img, 0, -1
				}
				c := &comps[k]
				sc[i] = c
				c.td, c.ta, c.pred = int(seg[2+2*i]>>4&3), int(seg[2+2*i]&3), 0
				if !haveDC[c.td] || !haveAC[c.ta] || !haveQ[c.tq] {
					return img, 0, -1
				}
			}
			bi := &bitIn{d: data, pos: pos}
			// The MCUs: of all ns components (each its h by v
			// blocks) if interleaved, else one block each.
			var mcux, mcuy, lines int
			if ns > 1 {
				mcux = (x + 8*hmax - 1) / (8 * hmax)
				mcuy = (y + 8*vmax - 1) / (8 * vmax)
				lines = 8 * vmax
			} else {
				cw := (x*sc[0].h + hmax - 1) / hmax
				ch := (y*sc[0].v + vmax - 1) / vmax
				mcux, mcuy = (cw+7)/8, (ch+7)/8
				lines = 8 * vmax / sc[0].v
			}
			mcus, doneRows, rst := 0, 0, 0
			broken := false
			for my := 0; my < mcuy && !broken; my++ {
				for mx := 0; mx < mcux && !broken; mx++ {
					if ri != 0 && mcus != 0 && mcus%ri == 0 {
						// RSTn: the bits up to it dropped
						bi.n = 0
						k := bi.pos
						for k+1 < len(data) && (data[k] != 0xff || int(data[k+1]) != mRST0+rst&7) {
							k++
						}
						bi.pos = k + 2
						bi.atMarker = false
						rst++
						for i := range ns {
							sc[i].pred = 0
						}
					}
					mcus++
					for i := 0; i < ns && !broken; i++ {
						c := sc[i]
						bh, bv := 1, 1
						if ns > 1 {
							bh, bv = c.h, c.v
						}
						for by := 0; by < bv && !broken; by++ {
							for bx := 0; bx < bh && !broken; bx++ {
								broken = !decodeBlock(bi, c, &dc[c.td], &ac[c.ta], &q[c.tq], mx*bh+bx, my*bv+by, p)
							}
						}
					}
				}
				if bi.ended {
					early = true
					break
				}
				if !broken {
					doneRows = min(y, (my+1)*lines)
				}
				if yOpen && bi.scanEnd() {
					break
				}
			}
			if broken {
				early = true
			}
			if scanned {
				rows = min(rows, doneRows)
			} else {
				rows = doneRows
			}
			scanned = true
			// on to the marker after the data of the scan
			pos = min(bi.pos, len(data))
			for pos+1 < len(data) && (data[pos] != 0xff || data[pos+1] == 0 || data[pos+1]&0xf8 == mRST0) {
				pos++
			}
		default:
			if m >= 0xc2 && m <= 0xcf && m != mDHT && m != 0xc8 && m != 0xcc {
				return img, 0, -1 // (progressive, lossless, arithmetic)
			}
			// APPn, COM and the rest skipped
		}
		if early {
			break
		}
	}
	if !frame || !scanned {
		return img, 0, -1
	}
	if early {
		used = len(data)
	}
	if yOpen && rows > y {
		rows = y
	}
	img.Width, img.Height = x, min(rows, y)
	img.Comps = 1
	if nf == 3 {
		img.Comps = 3
	}
	img.Colour.Bits = p
	img.Pix = make([]uint16, img.Width*img.Height*img.Comps)
	for i := range img.Pix {
		img.Pix[i] = uint16(1 << (p - 1))
	}
	for c := range nf {
		cp := &comps[c]
		prows := 0
		if cp.pw != 0 {
			prows = len(cp.plane) / cp.pw
		}
		for yy := range img.Height {
			sy := yy * cp.v / vmax
			if sy >= prows {
				continue
			}
			row := cp.plane[sy*cp.pw:]
			o := yy*x*img.Comps + c
			for xx := range x {
				img.Pix[o] = row[xx*cp.h/hmax]
				o += img.Comps
			}
		}
	}
	r := 0
	if early {
		r = 1
	}
	return img, used, r
}
