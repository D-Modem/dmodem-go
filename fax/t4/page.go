// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t4

// The page widths in pels.
const (
	Width   = 1728 // A4 at 204 pels an inch
	WidthB4 = 2048 // B4 (T.4 2.2)
	WidthA3 = 2432 // A3
)

// Stride returns the bytes of a row of w pels.
func Stride(w int) int { return (w + 7) / 8 }

// Page is a fax page: rows of Width bits, 1 for black, the first pel in
// the top bit of the first byte.
type Page struct {
	Width int
	Rows  int
	// Fine is 196 lines an inch (else 98).
	Fine bool
	// Bits holds the rows, one after the other.
	Bits []byte
	// BadRows counts the rows that came with errors.
	BadRows int
	// Comps is 3 for a colour page (sRGB), 1 for a grey page, 0 for a
	// page in black and white only.
	Comps int
	// Pix holds the 8-bit samples of a colour or grey page, Width by
	// Rows, Comps a pel. Bits then holds the page dithered, for a
	// remote that takes only black and white.
	Pix []byte
	// File, when set, makes this no page but a binary file (T.434,
	// with ECM): the octets of its BINARY-DATA message, no rows.
	File []byte
}

// NewPage returns an empty page.
//
//   - width: the width in pels.
//   - fine: 196 lines an inch.
func NewPage(width int, fine bool) *Page { return &Page{Width: width, Fine: fine} }

// Row returns row y.
func (p *Page) Row(y int) []byte {
	s := Stride(p.Width)
	return p.Bits[y*s : (y+1)*s]
}

// AddRow adds a row at the bottom and returns it.
//
//   - row: the pels of the row; nil for a copy of the last row (white
//     for the first).
func (p *Page) AddRow(row []byte) []byte {
	s := Stride(p.Width)
	switch {
	case row != nil:
		p.Bits = append(p.Bits, row[:s]...)
	case p.Rows > 0:
		p.Bits = append(p.Bits, p.Bits[(p.Rows-1)*s:p.Rows*s]...)
	default:
		p.Bits = append(p.Bits, make([]byte, s)...)
	}
	p.Rows++
	return p.Row(p.Rows - 1)
}

// Bits is a growing string of bits, in the order they go out.
type Bits struct {
	Buf []byte
	// N is the number of bits.
	N int
}

// Bytes returns the bits padded with zeros to a whole byte.
func (b *Bits) Bytes() []byte { return b.Buf[:(b.N+7)/8] }

// Get returns bit i.
func (b *Bits) Get(i int) int { return int(b.Buf[i>>3]>>(7-i&7)) & 1 }

// grow makes room for n more bits.
func (b *Bits) grow(n int) {
	for b.N+n > len(b.Buf)*8 {
		b.Buf = append(b.Buf, make([]byte, max(len(b.Buf), 512))...)
	}
}

// Put adds the len lowest bits of code, the highest first.
func (b *Bits) Put(code uint16, n int) {
	if n <= 0 {
		return
	}
	n = min(n, 16)
	b.grow(n)
	// The bits at the top of 24, moved down past the bits that the first
	// byte holds: then a byte at a time.
	v := (uint32(code) & (1<<n - 1)) << (24 - n)
	v >>= b.N & 7
	i := b.N >> 3
	used := b.N&7 + n
	b.Buf[i] |= byte(v >> 16)
	if used > 8 {
		b.Buf[i+1] |= byte(v >> 8)
	}
	if used > 16 {
		b.Buf[i+2] |= byte(v)
	}
	b.N += n
}

// PutZeros adds count bits of 0.
func (b *Bits) PutZeros(count int) {
	b.grow(count)
	b.N += count
}

// putCode adds a code.
func (b *Bits) putCode(c runCode) { b.Put(c.code, c.len) }

// putString adds a code written as '0' and '1'.
func (b *Bits) putString(bits string) {
	for _, c := range bits {
		b.Put(uint16(c-'0'), 1)
	}
}

// PutRun adds a run of one colour in MH: make-up codes (Table 3 for
// 1792 and up), then the terminating code.
//
//   - run: the length of the run.
//   - black: its colour (1 black).
func (b *Bits) PutRun(run, black int) {
	black &= 1
	run = max(run, 0)
	for run >= 2560 {
		b.putCode(makeup[black][40])
		run -= 2560
	}
	if run >= 64 {
		b.putCode(makeup[black][run/64])
		run %= 64
	}
	b.putCode(term[black][run])
}

// PutEOL adds an EOL.
//
//   - align: zeros before it, so that it ends on a byte boundary.
func (b *Bits) PutEOL(align bool) {
	if align {
		b.PutZeros((8 - (b.N+eolBits)%8) % 8)
	}
	b.Put(1, eolBits)
}

// Append adds the bits of c at the end, a byte at a time.
func (b *Bits) Append(c *Bits) {
	i := 0
	for ; i+8 <= c.N; i += 8 {
		b.Put(uint16(c.Buf[i>>3]), 8)
	}
	if r := c.N - i; r > 0 {
		b.Put(uint16(c.Buf[i>>3]>>(8-r)), r)
	}
}

// empty tells that no bit is 1: nothing but fill.
func (b *Bits) empty() bool {
	for _, x := range b.Buf[:(b.N+7)/8] {
		if x != 0 {
			return false
		}
	}
	return true
}

// reset empties the string, and keeps its buffer.
func (b *Bits) reset() {
	clear(b.Buf)
	b.N = 0
}

// pel returns pel x of a row: 1 for black.
func pel(row []byte, x int) int { return int(row[x>>3]>>(7-x&7)) & 1 }

// rowChanges finds where the colour changes (the first change is to
// black). It returns their number n; ch[n] and ch[n + 1] get the width.
//
//   - row: the pels.
//   - width: the width.
//   - ch: the changes, width + 2 long at least.
func rowChanges(row []byte, width int, ch []int) int {
	n, c := 0, 0
	for x := 0; x < width; {
		// A byte all of the colour: no change in it.
		if x&7 == 0 && x+8 <= width && row[x>>3] == byte(-c) {
			x += 8
			continue
		}
		if pel(row, x) != c {
			ch[n] = x
			n++
			c ^= 1
		}
		x++
	}
	ch[n], ch[n+1] = width, width
	return n
}

// rowFromChanges makes a row from its n changes: black from ch[0] to
// ch[1], from ch[2] to ch[3] ..., to the right edge if n is odd.
func rowFromChanges(row []byte, width int, ch []int, n int) {
	clear(row[:Stride(width)])
	for k := 0; k < n; k += 2 {
		end := width
		if k+1 < n {
			end = ch[k+1]
		}
		for x := ch[k]; x < end && x < width; x++ {
			row[x>>3] |= 0x80 >> (x & 7)
		}
	}
}

// put1D adds a row in MH, without the EOL.
//
//   - ch, n: the changes of the row, as rowChanges gives them.
func (b *Bits) put1D(width int, ch []int, n int) {
	a0 := 0
	for k := 0; k <= n; k++ {
		end := width
		if k < n {
			end = ch[k]
		}
		b.PutRun(end-a0, k&1)
		a0 = end
	}
}

// put2D adds a row coded against the row above (T.4 4.2.1.3).
//
//   - width: the width.
//   - ref, nref: the changes of the row above.
//   - ch, n: the changes of the row. Both end with the width twice, as
//     rowChanges gives them.
func (b *Bits) put2D(width int, ref []int, nref int, ch []int, n int) {
	a0, colour, j, lo := -1, 0, 0, 0
	for a0 < width {
		// a1: the next change on this row right of a0; a2 the one
		// after it.
		for j < n && ch[j] <= a0 {
			j++
		}
		a1, a2 := width, width
		if j < n {
			a1 = ch[j]
		}
		if j+1 < n {
			a2 = ch[j+1]
		}
		// b1: the first change on the row above right of a0 to the
		// colour opposite a0's; b2 the one after it.
		b1, b2 := refChanges(ref, nref, a0, colour, width, &lo)
		switch {
		case b2 < a1:
			b.putCode(modes[mPass])
			a0 = b2
		case a1-b1 >= -3 && a1-b1 <= 3:
			b.putCode(modes[mV0+a1-b1])
			a0 = a1
			colour ^= 1
		default:
			b.putCode(modes[mHoriz])
			b.PutRun(a1-max(a0, 0), colour)
			b.PutRun(a2-a1, colour^1)
			a0 = a2
		}
	}
}

// refChanges returns b1, the first change on the row above right of a0
// to the colour opposite a0's (even changes are to black), and b2 the
// one after it.
//
//   - lo: the first change right of the a0 before; a0 only moves
//     right, so the search starts there. Start it at 0 on each row.
func refChanges(ref []int, nref, a0, colour, width int, lo *int) (b1, b2 int) {
	for *lo < nref && ref[*lo] <= a0 {
		*lo++
	}
	i := *lo
	if i < nref && i&1 != colour {
		i++
	}
	b1, b2 = width, width
	if i < nref {
		b1 = ref[i]
	}
	if i+1 < nref {
		b2 = ref[i+1]
	}
	return b1, b2
}

// putUnc adds a whole row in the uncompressed mode (T.4 Table 5): the
// entrance, the pels, and the exit with the last white ones (tag bit
// 0).
//
//   - twoD: the entrance of a row coded against the row above, else
//     that of a one dimensional row.
func (b *Bits) putUnc(row []byte, width int, twoD bool) {
	if twoD {
		b.putString("0000001111")
	} else {
		b.putString("000000001111")
	}
	z := 0
	for x := range width {
		if pel(row, x) == 0 {
			if z++; z == 5 {
				b.putString("000001")
				z = 0
			}
			continue
		}
		b.Put(1, z+1) // z zeros, then 1
		z = 0
	}
	b.Put(1, z+7) // 6 + z zeros, then 1
	b.Put(0, 1)   // the tag
}

// coder holds the changes of a row and of the row above for the
// encoders.
type coder struct {
	ch, ref []int
	nref    int
	a, b    Bits // the candidates of a row
}

// newCoder returns a coder for rows of width pels, with a white row
// above the first.
func newCoder(width int) *coder {
	c := &coder{ch: make([]int, width+4), ref: make([]int, width+4)}
	c.ref[0], c.ref[1] = width, width
	return c
}

// row2D adds a row coded against the row above, or uncompressed when
// unc is set and that is shorter. The row then becomes the row above.
//
//   - out: the bits.
//   - row: the pels.
//   - width: the width.
//   - unc: the uncompressed mode is allowed.
func (c *coder) row2D(out *Bits, row []byte, width int, unc bool) {
	n := rowChanges(row, width, c.ch)
	if !unc {
		out.put2D(width, c.ref, c.nref, c.ch, n)
	} else {
		c.a.reset()
		c.b.reset()
		c.a.put2D(width, c.ref, c.nref, c.ch, n)
		c.b.putUnc(row, width, true)
		if c.b.N < c.a.N {
			out.Append(&c.b)
		} else {
			out.Append(&c.a)
		}
	}
	c.nref = rowChanges(row, width, c.ref)
}

// row1D adds a row in MH, or uncompressed when unc is set and that is
// shorter. The row then becomes the row above.
func (c *coder) row1D(out *Bits, row []byte, width int, unc bool) {
	n := rowChanges(row, width, c.ch)
	if !unc {
		out.put1D(width, c.ch, n)
	} else {
		c.a.reset()
		c.b.reset()
		c.a.put1D(width, c.ch, n)
		c.b.putUnc(row, width, false)
		if c.b.N < c.a.N {
			out.Append(&c.b)
		} else {
			out.Append(&c.a)
		}
	}
	c.nref = rowChanges(row, width, c.ref)
}

// fill pads a row with zeros to the minimum line time.
//
//   - start: where the row started (its EOL).
//   - minBits: the minimum bits of a row.
func (b *Bits) fill(start, minBits int) {
	if minBits > 0 && b.N-start < minBits {
		b.PutZeros(minBits - (b.N - start))
	}
}

// EncodeMH adds the page in MH (one dimensional) coding to out: an EOL
// before each row, and the rows padded with fill.
//
//   - minBits: the minimum bits of a row, from its EOL.
//   - align: the EOLs end on a byte boundary (as TIFF's T4Options bit
//     2).
//   - rtc: RTC at the end.
func (p *Page) EncodeMH(out *Bits, minBits int, align, rtc bool) {
	c := newCoder(p.Width)
	for y := range p.Rows {
		start := out.N
		out.PutEOL(align)
		c.row1D(out, p.Row(y), p.Width, false)
		out.fill(start, minBits)
	}
	if rtc {
		for range 6 {
			out.PutEOL(align)
		}
	}
}

// EncodeMR adds the page in MR (T.4 4.2) to out: after each EOL a tag
// bit, 1 for a row in MH, 0 for a row coded against the row above. A
// row in MH comes first, then k - 1 rows in two dimensions at most.
//
//   - k: 2 at standard resolution, 4 at fine.
//   - minBits, align: as EncodeMH.
//   - rtc: RTC (six EOLs, each with a tag bit 1) at the end.
//   - unc: a row in the uncompressed mode where that is shorter (only
//     when the receiver takes it, DIS bit 26).
func (p *Page) EncodeMR(out *Bits, k, minBits int, align, rtc, unc bool) {
	if k < 1 {
		return
	}
	c := newCoder(p.Width)
	for y := range p.Rows {
		start := out.N
		oneD := y%k == 0
		out.PutEOL(align)
		if oneD {
			out.Put(1, 1)
			c.row1D(out, p.Row(y), p.Width, unc)
		} else {
			out.Put(0, 1)
			c.row2D(out, p.Row(y), p.Width, unc)
		}
		out.fill(start, minBits)
	}
	if rtc {
		for range 6 {
			out.PutEOL(align)
			out.Put(1, 1)
		}
	}
}

// EncodeMMR adds the page in MMR (T.6) to out: each row coded against
// the row above (a white row above the first), no EOLs and no fill,
// EOFB (two EOLs) at the end, then zeros to the end of the byte.
//
//   - unc: as EncodeMR.
func (p *Page) EncodeMMR(out *Bits, unc bool) {
	c := newCoder(p.Width)
	for y := range p.Rows {
		c.row2D(out, p.Row(y), p.Width, unc)
	}
	out.Put(1, eolBits)
	out.Put(1, eolBits)
	if r := out.N % 8; r != 0 {
		out.PutZeros(8 - r)
	}
}

// Fit adds the rows of src to the page at the page's width: scaled
// down when src is wider, centred when it is narrower.
//
//   - src: the page to copy.
//   - rowStep: every rowStep-th row of src (2: fine to standard).
func (p *Page) Fit(src *Page, rowStep int) {
	row := make([]byte, Stride(p.Width))
	for y := 0; y < src.Rows; y += rowStep {
		s := src.Row(y)
		clear(row)
		for x := range p.Width {
			sx := x - (p.Width-src.Width)/2
			if src.Width > p.Width {
				sx = x * src.Width / p.Width
			}
			if sx >= 0 && sx < src.Width && pel(s, sx) != 0 {
				row[x>>3] |= 0x80 >> (x & 7)
			}
		}
		p.AddRow(row)
	}
}

// Clone returns a copy of the page.
func (p *Page) Clone() *Page {
	q := *p
	q.Bits = append([]byte(nil), p.Bits...)
	q.Pix = append([]byte(nil), p.Pix...)
	q.File = append([]byte(nil), p.File...)
	return &q
}

// SetPix makes the page a colour or grey page. The samples are scaled
// or centred to the page's width as Fit does, and dithered into the
// rows.
//
//   - pix: w by h pels of comps 8-bit samples.
//   - comps: 3 for sRGB, 1 for grey.
//   - w, h: the size of pix in pels.
func (p *Page) SetPix(pix []byte, comps, w, h int) {
	p.Bits, p.Rows, p.Comps = p.Bits[:0], 0, comps
	p.Pix = make([]byte, p.Width*h*comps)
	for i := range p.Pix {
		p.Pix[i] = 255
	}
	for y := range h {
		o := p.Pix[y*p.Width*comps:]
		s := pix[y*w*comps:]
		for x := range p.Width {
			sx := x - (p.Width-w)/2
			if w > p.Width {
				sx = x * w / p.Width
			}
			if sx >= 0 && sx < w {
				copy(o[x*comps:(x+1)*comps], s[sx*comps:])
			}
		}
	}
	p.Bits = make([]byte, h*Stride(p.Width))
	p.Rows = h
	p.Dither()
}

// bayer is the 8 by 8 threshold matrix of Bayer.
var bayer = [8][8]int32{
	{0, 32, 8, 40, 2, 34, 10, 42}, {48, 16, 56, 24, 50, 18, 58, 26},
	{12, 44, 4, 36, 14, 46, 6, 38}, {60, 28, 52, 20, 62, 30, 54, 22},
	{3, 35, 11, 43, 1, 33, 9, 41}, {51, 19, 59, 27, 49, 17, 57, 25},
	{15, 47, 7, 39, 13, 45, 5, 37}, {63, 31, 55, 23, 61, 29, 53, 21},
}

// Lightness returns the 8-bit grey of a pel of 1 or 3 samples.
func Lightness(s []byte, comps int) int32 {
	if comps == 3 {
		return (299*int32(s[0]) + 587*int32(s[1]) + 114*int32(s[2])) / 1000
	}
	return int32(s[0])
}

// Dither makes the rows from the samples of a colour or grey page:
// the lightness of each pel against the matrix of Bayer.
func (p *Page) Dither() {
	c := p.Comps
	if c == 0 || len(p.Pix) < p.Width*p.Rows*c {
		return
	}
	for y := range p.Rows {
		r := p.Row(y)
		clear(r)
		s := p.Pix[y*p.Width*c:]
		for x := range p.Width {
			if Lightness(s[x*c:], c)*64 < (bayer[y&7][x&7]*2+1)*128 {
				r[x>>3] |= 0x80 >> (x & 7)
			}
		}
	}
}

// Grey returns the page as 8-bit grey, a sample a pel: the lightness of
// a colour page, the samples of a grey page, or 0 and 255 for the black
// and white pels.
func (p *Page) Grey() []byte {
	g := make([]byte, p.Width*p.Rows)
	c := p.Comps
	i := 0
	for y := range p.Rows {
		r := p.Row(y)
		for x := range p.Width {
			switch {
			case c != 0:
				g[i] = byte(Lightness(p.Pix[i*c:], c))
			case pel(r, x) != 0:
				g[i] = 0
			default:
				g[i] = 255
			}
			i++
		}
	}
	return g
}
