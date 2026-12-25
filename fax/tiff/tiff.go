// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package tiff reads and writes TIFF class F files for fax pages, a port
// of dsp/tiff.cpp of the C++ modem. The writer codes the pages in MH
// (one page in each IFD). The reader takes any of the fax codings, and
// 8-bit grey or RGB samples that are not compressed.
package tiff

import (
	"encoding/binary"
	"errors"
	"io"
	"os"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// MaxPages is the most pages that a Reader reads from one file.
const MaxPages = 1024

// The field types of TIFF.
const (
	tShort    = 3
	tLong     = 4
	tRational = 5
)

// The tags that the package writes and reads.
const (
	tagSubfile     = 254
	tagWidth       = 256
	tagRows        = 257
	tagBits        = 258
	tagCompression = 259
	tagPhoto       = 262
	tagFill        = 266
	tagStrips      = 273
	tagOrientation = 274
	tagSamples     = 277
	tagRowsStrip   = 278
	tagStripBytes  = 279
	tagXRes        = 282
	tagYRes        = 283
	tagPlanar      = 284
	tagT4Options   = 292
	tagResUnit     = 296
	tagPageNumber  = 297
)

// ErrFormat tells that a file is not TIFF, or that a page cannot be
// read.
var ErrFormat = errors.New("tiff: not a fax page")

// Writer appends pages to a new TIFF file. After each page the file is
// a whole TIFF file of the pages so far.
type Writer struct {
	w     io.WriteSeeker
	c     io.Closer
	pages int
	// link is where the offset of the next IFD goes.
	link int64
	// RTC adds RTC after the rows of each page, for readers that look
	// for it (efax).
	RTC bool
}

// Create makes a new TIFF file at path, with its header.
//
// Parameters:
//   - path: the file name.
//
// Returns the writer, or an error.
func Create(path string) (*Writer, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	w, err := NewWriter(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	w.c = f
	return w, nil
}

// NewWriter writes the header of a TIFF file ("II", little endian) to w.
//
// Parameters:
//   - w: the destination, at its start.
//
// Returns the writer, or an error.
func NewWriter(w io.WriteSeeker) (*Writer, error) {
	if _, err := w.Write([]byte{'I', 'I', 42, 0, 0, 0, 0, 0}); err != nil {
		return nil, err
	}
	return &Writer{w: w, link: 4}, nil
}

// Pages returns the number of pages written.
func (w *Writer) Pages() int { return w.pages }

// ifd builds the entries of an IFD.
type ifd struct {
	b []byte // the count, then the entries
	n int
}

// entry adds one entry with one value (a SHORT in the first half of its
// value field), or the offset of its values.
//
// Parameters:
//   - tag, typ: the tag and its field type.
//   - count: the number of values.
//   - v: the value, or the offset of the values.
func (d *ifd) entry(tag, typ uint16, count, v uint32) {
	d.b = binary.LittleEndian.AppendUint16(d.b, tag)
	d.b = binary.LittleEndian.AppendUint16(d.b, typ)
	d.b = binary.LittleEndian.AppendUint32(d.b, count)
	if typ == tShort && count == 1 {
		v &= 0xffff
	}
	d.b = binary.LittleEndian.AppendUint32(d.b, v)
	d.n++
}

// pageNumber adds the page number entry: the page, and 0 for the total.
//
// Parameters:
//   - page: the number of the page, from 0.
func (d *ifd) pageNumber(page int) {
	d.entry(tagPageNumber, tShort, 2, uint32(page)&0xffff)
}

// WritePage appends one page: its data in one strip, then its IFD, linked
// from the IFD before it. A black and white page goes in MH with EOLs on
// a byte boundary. A colour or grey page goes as its samples, not
// compressed, at 200 pels an inch. A binary file (t4.Page.File) is not
// written.
//
// Parameters:
//   - p: the page.
//
// Returns an error of the file.
func (w *Writer) WritePage(p *t4.Page) error {
	if p.File != nil {
		return nil
	}
	if p.Comps != 0 && len(p.Pix) >= p.Width*p.Rows*p.Comps {
		return w.writePix(p)
	}
	var b t4.Bits
	p.EncodeMH(&b, 0, true, w.RTC)
	data := b.Bytes()
	var d ifd
	return w.write(data, 18, func(dataAt, resAt uint32) {
		d.entry(tagSubfile, tLong, 1, 2) // a page
		d.entry(tagWidth, tLong, 1, uint32(p.Width))
		d.entry(tagRows, tLong, 1, uint32(p.Rows))
		d.entry(tagBits, tShort, 1, 1)
		d.entry(tagCompression, tShort, 1, t4.CompT4)
		d.entry(tagPhoto, tShort, 1, 0) // white is zero
		d.entry(tagFill, tShort, 1, 1)
		d.entry(tagStrips, tLong, 1, dataAt)
		d.entry(tagOrientation, tShort, 1, 1)
		d.entry(tagSamples, tShort, 1, 1)
		d.entry(tagRowsStrip, tLong, 1, uint32(p.Rows))
		d.entry(tagStripBytes, tLong, 1, uint32(len(data)))
		d.entry(tagXRes, tRational, 1, resAt)
		d.entry(tagYRes, tRational, 1, resAt+8)
		d.entry(tagPlanar, tShort, 1, 1)
		d.entry(tagT4Options, tLong, 1, 4) // 1D, fill bits
		d.entry(tagResUnit, tShort, 1, 2)  // inches
		d.pageNumber(w.pages)
	}, &d, 204, yres(p.Fine), nil)
}

// yres returns the rows an inch of a page.
//
// Parameters:
//   - fine: the page is at fine resolution.
func yres(fine bool) uint32 {
	if fine {
		return 196
	}
	return 98
}

// writePix appends a colour or grey page: its samples in one strip, RGB
// or black is zero, at 200 pels an inch.
//
// Parameters:
//   - p: the page.
func (w *Writer) writePix(p *t4.Page) error {
	spp := uint32(1)
	if p.Comps == 3 {
		spp = 3
	}
	data := p.Pix[:p.Width*p.Rows*p.Comps]
	var d ifd
	var tail []byte
	if spp == 3 {
		tail = []byte{8, 0, 8, 0, 8, 0}
	}
	return w.write(data, 16, func(dataAt, resAt uint32) {
		d.entry(tagSubfile, tLong, 1, 2)
		d.entry(tagWidth, tLong, 1, uint32(p.Width))
		d.entry(tagRows, tLong, 1, uint32(p.Rows))
		if spp == 3 {
			d.entry(tagBits, tShort, 3, resAt+16)
		} else {
			d.entry(tagBits, tShort, 1, 8)
		}
		d.entry(tagCompression, tShort, 1, 1) // none
		d.entry(tagPhoto, tShort, 1, spp/3+1) // 1 black is zero, 2 RGB
		d.entry(tagStrips, tLong, 1, dataAt)
		d.entry(tagOrientation, tShort, 1, 1)
		d.entry(tagSamples, tShort, 1, spp)
		d.entry(tagRowsStrip, tLong, 1, uint32(p.Rows))
		d.entry(tagStripBytes, tLong, 1, uint32(len(data)))
		d.entry(tagXRes, tRational, 1, resAt)
		d.entry(tagYRes, tRational, 1, resAt+8)
		d.entry(tagPlanar, tShort, 1, 1)
		d.entry(tagResUnit, tShort, 1, 2)
		d.pageNumber(w.pages)
	}, &d, 200, 200, tail)
}

// write appends the data of a page and its IFD at the end of the file,
// and links the IFD from the one before it.
//
// Parameters:
//   - data: the strip.
//   - entries: the number of entries that fill adds.
//   - fill: adds the entries, given the offsets of the strip and of the
//     resolutions.
//   - d: the IFD that fill builds.
//   - xres, yres: the resolutions, pels an inch.
//   - tail: values after the resolutions (the bits of each sample).
func (w *Writer) write(data []byte, entries int, fill func(dataAt, resAt uint32), d *ifd, xres, yres uint32, tail []byte) error {
	dataAt, err := w.w.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	// (IFDs on a word boundary)
	end := dataAt + int64(len(data))
	if end&1 != 0 {
		data = append(data[:len(data):len(data)], 0)
		end++
	}
	if _, err := w.w.Write(data); err != nil {
		return err
	}
	ifdAt := uint32(end)
	d.b = []byte{0, 0}
	fill(uint32(dataAt), ifdAt+2+uint32(entries)*12+4)
	binary.LittleEndian.PutUint16(d.b, uint16(d.n))
	d.b = binary.LittleEndian.AppendUint32(d.b, 0) // the last page
	for _, v := range []uint32{xres, 1, yres, 1} {
		d.b = binary.LittleEndian.AppendUint32(d.b, v)
	}
	d.b = append(d.b, tail...)
	if _, err := w.w.Write(d.b); err != nil {
		return err
	}
	// Link it in.
	if _, err := w.w.Seek(w.link, io.SeekStart); err != nil {
		return err
	}
	if _, err := w.w.Write(binary.LittleEndian.AppendUint32(nil, ifdAt)); err != nil {
		return err
	}
	w.link = int64(ifdAt) + 2 + int64(d.n)*12
	w.pages++
	return nil
}

// Close closes the file of Create. It does nothing for NewWriter.
//
// Returns an error of the file.
func (w *Writer) Close() error {
	if w.c == nil {
		return nil
	}
	c := w.c
	w.c = nil
	return c.Close()
}

// Reader gives the pages of a TIFF file one at a time.
type Reader struct {
	data  []byte
	order binary.ByteOrder
	next  uint32   // the offset of the next IFD
	ifds  []uint32 // the IFDs read, for a chain that links back
	// Wide keeps B4 and A3 pages (2048 and 2432 pels) at their width.
	// Without it, all pages are scaled to t4.Width.
	Wide bool
}

// Open reads the whole file at path and checks its header.
//
// Parameters:
//   - path: the file name.
//
// Returns the reader, or an error.
func Open(path string) (*Reader, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return NewReader(data)
}

// NewReader checks the header of a TIFF file in data.
//
// Parameters:
//   - data: the whole file.
//
// Returns the reader, or ErrFormat.
func NewReader(data []byte) (*Reader, error) {
	r := &Reader{data: data}
	switch {
	case len(data) < 8:
		return nil, ErrFormat
	case data[0] == 'M' && data[1] == 'M':
		r.order = binary.BigEndian
	case data[0] == 'I' && data[1] == 'I':
		r.order = binary.LittleEndian
	default:
		return nil, ErrFormat
	}
	if r.get16(2) != 42 {
		return nil, ErrFormat
	}
	r.next = r.get32(4)
	return r, nil
}

// get16 returns the 16-bit value at an offset, 0 past the end.
//
// Parameters:
//   - at: the offset.
func (r *Reader) get16(at uint64) uint32 {
	if at+2 > uint64(len(r.data)) {
		return 0
	}
	return uint32(r.order.Uint16(r.data[at:]))
}

// get32 returns the 32-bit value at an offset, 0 past the end.
//
// Parameters:
//   - at: the offset.
func (r *Reader) get32(at uint64) uint32 {
	if at+4 > uint64(len(r.data)) {
		return 0
	}
	return r.order.Uint32(r.data[at:])
}

// value returns the index-th value of a tag: an array of SHORTs or
// LONGs, 0 past its count.
//
// Parameters:
//   - e: the offset of the entry.
//   - index: the index of the value.
func (r *Reader) value(e, index uint64) uint32 {
	size := uint64(4)
	if r.get16(e+2) == tShort {
		size = 2
	}
	count, at := uint64(r.get32(e+4)), e+8
	if index >= count {
		return 0
	}
	if count*size > 4 {
		at = uint64(r.get32(e + 8))
	}
	at += index * size
	if size == 2 {
		return r.get16(at)
	}
	return r.get32(at)
}

// rational returns the value of a RATIONAL tag (of a SHORT or LONG one
// too).
//
// Parameters:
//   - e: the offset of the entry.
func (r *Reader) rational(e uint64) float64 {
	if r.get16(e+2) != tRational {
		return float64(r.value(e, 0))
	}
	at := uint64(r.get32(e + 8))
	if d := r.get32(at + 4); d != 0 {
		return float64(r.get32(at)) / float64(d)
	}
	return 0
}

// pageTags are the tags of one IFD that ReadPage uses.
type pageTags struct {
	width, rows, rps, bps, comp, photo, fill uint64
	t4opts, unit, spp, planar, nstrips       uint64
	strips, counts                           uint64 // the entries of the strips and their lengths
	xres, yres                               float64
}

// ReadPage reads the next page. A black and white page is scaled to
// t4.Width when it is narrower or wider (but see Wide), and superfine
// goes to fine. A page of 8-bit grey or RGB samples comes in colour at
// 200 pels an inch.
//
// Returns the page, io.EOF when there are no more, or ErrFormat.
func (r *Reader) ReadPage() (*t4.Page, error) {
	ifd := uint64(r.next)
	// None, or one read before: a chain that links back.
	if ifd == 0 || len(r.ifds) >= MaxPages || containsIFD(r.ifds, r.next) {
		return nil, io.EOF
	}
	r.ifds = append(r.ifds, r.next)
	if ifd+2 > uint64(len(r.data)) {
		return nil, ErrFormat
	}
	t := pageTags{bps: 1, comp: 1, fill: 1, unit: 2, spp: 1, planar: 1, yres: 98}
	n := uint64(r.get16(ifd))
	for i := range n {
		e := ifd + 2 + i*12
		v := func() uint64 { return uint64(r.value(e, 0)) }
		switch r.get16(e) {
		case tagWidth:
			t.width = v()
		case tagRows:
			t.rows = v()
		case tagBits:
			t.bps = v()
		case tagCompression:
			t.comp = v()
		case tagPhoto:
			t.photo = v()
		case tagFill:
			t.fill = v()
		case tagStrips:
			t.strips, t.nstrips = e, uint64(r.get32(e+4))
		case tagSamples:
			t.spp = v()
		case tagRowsStrip:
			t.rps = v()
		case tagXRes:
			t.xres = r.rational(e)
		case tagPlanar:
			t.planar = v()
		case tagStripBytes:
			t.counts = e
		case tagYRes:
			t.yres = r.rational(e)
		case tagT4Options:
			t.t4opts = v()
		case tagResUnit:
			t.unit = v()
		}
	}
	r.next = r.get32(ifd + 2 + n*12)
	if t.bps == 8 {
		return r.readPix(&t)
	}
	return r.readBits(&t)
}

// containsIFD tells whether an IFD was read before.
//
// Parameters:
//   - ifds: the IFDs read.
//   - at: the offset of the IFD.
func containsIFD(ifds []uint32, at uint32) bool {
	for _, x := range ifds {
		if x == at {
			return true
		}
	}
	return false
}

// strip returns the data of the s-th strip, cut at the end of the file.
// It returns nil past the end.
//
// Parameters:
//   - t: the tags of the page.
//   - s: the number of the strip.
func (r *Reader) strip(t *pageTags, s uint64) []byte {
	off, n := uint64(r.value(t.strips, s)), uint64(r.value(t.counts, s))
	if off >= uint64(len(r.data)) {
		return nil
	}
	return r.data[off:min(off+n, uint64(len(r.data)))]
}

// readBits reads a black and white page: not compressed, MH, T.4 (MH or
// MR) or T.6.
//
// Parameters:
//   - t: the tags of the page.
func (r *Reader) readBits(t *pageTags) (*t4.Page, error) {
	if t.width == 0 || t.width > 10000 || t.bps != 1 || t.strips == 0 || t.counts == 0 || t.comp < 1 || t.comp > 4 {
		return nil, ErrFormat
	}
	if t.rps == 0 || t.rps > t.rows {
		t.rps = t.rows
	}
	if t.unit == 3 {
		t.yres *= 2.54
	}
	fine, step := t.yres > 150, 1
	if t.yres > 300 {
		step = 2 // superfine: every other row
	}
	src := t4.NewPage(int(t.width), fine)
	stride := uint64(t4.Stride(src.Width))
	for s := range t.nstrips {
		d := r.strip(t, s)
		if d == nil {
			break
		}
		want := min(t.rows-uint64(src.Rows), t.rps)
		if t.comp == 1 {
			for k := uint64(0); k < want && (k+1)*stride <= uint64(len(d)); k++ {
				src.AddRow(d[k*stride : (k+1)*stride])
			}
			continue
		}
		src.Decode(d, int(t.comp), uint32(t.t4opts), t.fill != 2, int(want))
	}
	if t.fill == 2 && t.comp == 1 {
		// the pels of each byte the other way round
		for i, c := range src.Bits {
			src.Bits[i] = reverse(c)
		}
	}
	if t.photo == 1 {
		// black is zero
		for i := range src.Bits {
			src.Bits[i] ^= 0xff
		}
	}
	// B4 and A3 (T.4 2.2) as they are, with Wide.
	w := t4.Width
	if r.Wide && (src.Width == t4.WidthB4 || src.Width == t4.WidthA3) {
		w = src.Width
	}
	if src.Width == w && step == 1 {
		return src, nil
	}
	p := t4.NewPage(w, fine)
	p.Fit(src, step)
	return p, nil
}

// reverse returns an octet with its bits the other way round.
//
// Parameters:
//   - c: the octet.
func reverse(c byte) byte {
	var r byte
	for k := range 8 {
		r |= (c >> k & 1) << (7 - k)
	}
	return r
}

// readPix reads a page of 8-bit grey or RGB samples, not compressed, and
// scales it to t4.Width at 200 pels an inch (its rows scaled as its
// width, for the ratio of the resolutions).
//
// Parameters:
//   - t: the tags of the page.
func (r *Reader) readPix(t *pageTags) (*t4.Page, error) {
	if t.width == 0 || t.width > 10000 || t.rows == 0 || t.rows > 20000 || t.strips == 0 || t.counts == 0 ||
		t.comp != 1 || t.planar != 1 || !(t.spp == 1 && t.photo <= 1 || t.spp == 3 && t.photo == 2) {
		return nil, ErrFormat
	}
	if t.rps == 0 || t.rps > t.rows {
		t.rps = t.rows
	}
	stride := t.width * t.spp
	src := make([]byte, stride*t.rows)
	for i := range src {
		src[i] = 255
	}
	for s, y := uint64(0), uint64(0); s < t.nstrips && y < t.rows; s++ {
		d := r.strip(t, s)
		if d == nil {
			break
		}
		want := min(t.rps, t.rows-y)
		copy(src[y*stride:y*stride+min(uint64(len(d)), want*stride)], d)
		y += want
	}
	if t.photo == 0 {
		// white is zero
		for i, c := range src {
			src[i] = 255 - c
		}
	}
	ratio := 1.0
	if t.xres > 0 && t.yres > 0 {
		ratio = t.xres / t.yres
	}
	h := uint64(float64(t.rows)*float64(t4.Width)/float64(t.width)*ratio + 0.5)
	h = max(1, min(h, 8000))
	dst := make([]byte, t4.Width*h*t.spp)
	for dy := range h {
		sy := min(t.rows-1, dy*t.rows/h)
		for dx := range uint64(t4.Width) {
			sx := dx * t.width / t4.Width
			copy(dst[(dy*t4.Width+dx)*t.spp:][:t.spp], src[sy*stride+sx*t.spp:])
		}
	}
	p := t4.NewPage(t4.Width, true)
	p.SetPix(dst, int(t.spp), t4.Width, int(h))
	if p.Rows == 0 {
		return nil, ErrFormat
	}
	return p, nil
}
