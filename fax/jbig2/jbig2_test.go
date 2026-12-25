// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"bytes"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// rowsOf returns bm as rows of '.' and '#'.
func rowsOf(bm *Bitmap) []string {
	var v []string
	for y := range bm.H {
		var r strings.Builder
		for x := range bm.W {
			r.WriteByte(".#"[bm.At(x, y)])
		}
		v = append(v, r.String())
	}
	return v
}

// decodeOne decodes data with a new decoder and checks that it gives one
// page.
func decodeOne(t *testing.T, data []byte) *Page {
	t.Helper()
	d := NewDecoder()
	if !d.Decode(data) || len(d.Pages) != 1 {
		t.Fatalf("decode: %d pages", len(d.Pages))
	}
	return d.Pages[0]
}

// encodeOK encodes bm with o, and stops the test if it cannot.
func encodeOK(t *testing.T, bm *Bitmap, o EncOptions) ([]byte, []Instance) {
	t.Helper()
	out, inst, ok := Encode(bm, &o)
	if !ok {
		t.Fatalf("encode %+v", o)
	}
	return out, inst
}

// sameInstances checks that the decoded instances are those that the
// encoder gave.
func sameInstances(t *testing.T, got, want []Instance) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d instances, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].X != want[i].X || got[i].Y != want[i].Y || !bytes.Equal(got[i].Bm.Px, want[i].Bm.Px) {
			t.Fatalf("instance %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestMT19937 checks the generator with the values of C++.
func TestMT19937(t *testing.T) {
	m := newMT(5)
	for _, want := range []uint32{953453411, 236996814, 3739766767} {
		if v := m.next(); v != want {
			t.Fatalf("%d, want %d", v, want)
		}
	}
}

// TestAnnexH decodes the three pages of the Annex H.1 data stream.
func TestAnnexH(t *testing.T) {
	d := NewDecoder()
	if !d.Decode(annexH) || len(d.Pages) != 3 {
		t.Fatalf("decode: %d pages", len(d.Pages))
	}
	for i, pg := range d.Pages {
		if pg.Number != uint32(i+1) || !pg.Done {
			t.Errorf("page %d: number %d, done %v", i, pg.Number, pg.Done)
		}
	}
	for i, want := range [][]string{page12, page12, page3} {
		if got := rowsOf(&d.Pages[i].Bitmap); !slices.Equal(got, want) {
			t.Errorf("page %d:\n%s", i+1, strings.Join(got, "\n"))
		}
	}
	// pages 1 and 2 have generic and halftone regions; page 3 has text
	// only
	if d.Pages[0].TextOnly || !d.Pages[2].TextOnly || len(d.Pages[2].Instances) == 0 {
		t.Error("text only flags or instances")
	}
}

// TestMQAnnexH2 codes the MQ coder test sequence of T.88 H.2: 256
// decisions in one context.
func TestMQAnnexH2(t *testing.T) {
	in := []byte{0x00, 0x02, 0x00, 0x51, 0x00, 0x00, 0x00, 0xc0, 0x03, 0x52, 0x87,
		0x2a, 0xaa, 0xaa, 0xaa, 0xaa, 0x82, 0xc0, 0x20, 0x00, 0xfc, 0xd7,
		0x9e, 0xf6, 0xbf, 0x7f, 0xed, 0x90, 0x4f, 0x46, 0xa3, 0xbf}
	coded := []byte{0x84, 0xc7, 0x3b, 0xfc, 0xe1, 0xa1, 0x43, 0x04, 0x02, 0x20, 0x00,
		0x00, 0x41, 0x0d, 0xbb, 0x86, 0xf4, 0x31, 0x7f, 0xff, 0x88, 0xff,
		0x37, 0x47, 0x1a, 0xdb, 0x6a, 0xdf, 0xff, 0xac}
	var bits []byte
	for _, c := range in {
		for k := 7; k >= 0; k-- {
			bits = append(bits, c>>k&1)
		}
	}
	cx := make([]uint32, len(bits))
	if out := MQEncode(bits, cx, 1); !bytes.Equal(out, coded) {
		t.Errorf("encode: % x", out)
	}
	if back := MQDecode(coded, cx, 1); !bytes.Equal(back, bits) {
		t.Error("decode")
	}
}

// TestMQRoundTrip codes random decisions in a few contexts, of each
// length to 120: the decoder gives each decision back, the last ones too
// (the decoder adds no 1 bits to C at the marker at the end).
func TestMQRoundTrip(t *testing.T) {
	rng := newMT(1)
	for it := range 20000 {
		n, ncx, p := 1+rng.Intn(120), 1+rng.Intn(8), rng.Intn(100)
		d := make([]byte, n)
		cx := make([]uint32, n)
		for i := range d {
			d[i] = byte(b2u(rng.Intn(100) < p))
			cx[i] = uint32(rng.Intn(ncx))
		}
		if back := MQDecode(MQEncode(d, cx, uint32(ncx)), cx, uint32(ncx)); !bytes.Equal(back, d) {
			t.Fatalf("sequence %d", it)
		}
	}
}

// TestHuffmanTables checks codes of the standard tables, as Annex B
// lists them, and a round trip of each value that a table codes.
func TestHuffmanTables(t *testing.T) {
	for _, c := range []struct {
		table int
		value int32
		oob   bool
		code  string
	}{
		{1, 15, false, "01111"},
		{1, 65808, false, "11100000000000000000000000000000000"},
		{2, 2, false, "110"},
		{2, 0, true, "111111"},
		{3, -256, false, "1111111000000000"},
		{3, -257, false, "1111111100000000000000000000000000000000"},
		{3, 0, true, "111110"},
		{6, -1024, false, "1000000000000"},
		{6, 0, false, "000000000"},
		{6, -2049, false, "11111000000000000000000000000000000000"},
		{8, 2, false, "11010"},
		{8, 0, true, "01"},
		{8, -3, false, "111111101"},
		{9, 0, true, "00"},
		{10, 5, false, "11111101"},
		{10, 0, true, "10"},
		{11, 4, false, "1100"},
		{12, 10, false, "1111010"},
		{13, 7, false, "101000"},
		{14, 2, false, "111"},
		{15, -2, false, "1100"},
		{15, 25, false, "1111111" + "00000000000000000000000000000000"},
	} {
		if got := StdCode(c.table, c.value, c.oob); got != c.code {
			t.Errorf("B.%d %d: %s, want %s", c.table, c.value, got, c.code)
		}
		v, r := StdDecode(c.table, c.code)
		if want := map[bool]int{false: 0, true: 1}[c.oob]; r != want || (!c.oob && v != c.value) {
			t.Errorf("B.%d decode %s: %d %d", c.table, c.code, v, r)
		}
	}
	for table := 1; table <= 15; table++ {
		for v := int32(-3000); v <= 3000; v++ {
			code := StdCode(table, v, false)
			if code == "" {
				continue
			}
			if back, r := StdDecode(table, code); r != 0 || back != v {
				t.Fatalf("B.%d %d: %d %d", table, v, back, r)
			}
		}
	}
	// B.14 codes only -2 to 2; B.4 does not code 0
	if StdCode(14, 3, false) != "" || StdCode(4, 0, false) != "" {
		t.Error("values out of range")
	}
}

// TestSymbolIDTable decodes and encodes the symbol ID Huffman table of
// the examples in 7.4.3.1.7.
func TestSymbolIDTable(t *testing.T) {
	coded := []byte{0x50, 0x03, 0x35, 0x32, 0x53, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x35, 0x0f,
		0x8b, 0x30, 0x9e, 0xb8, 0x5f, 0x1d, 0xd2, 0x83, 0x00}
	lens := []byte{0, 0, 0, 9, 6, 6, 6, 6, 3, 4, 4, 4, 4, 4, 4, 0,
		7, 9, 8, 7, 5, 5, 5, 5, 5, 5, 3, 6, 7, 4, 7, 7}
	if back, n := SymCodesDecode(coded, 32); n != len(coded) || !bytes.Equal(back, lens) {
		t.Errorf("decode: %d %v", n, back)
	}
	// the encoder makes the runs of Example 2 (Table 30); its Huffman
	// code for the run codes can be another one of the same size
	enc := SymCodesEncode(lens)
	if back, n := SymCodesDecode(enc, 32); len(enc) != len(coded) || n != len(enc) || !bytes.Equal(back, lens) {
		t.Errorf("encode: %d octets", len(enc))
	}
	// long runs of 0 and of one length
	l2 := make([]byte, 300)
	for i := 150; i < 300; i++ {
		l2[i] = byte(9 + b2u(i > 290))
	}
	l2[10], l2[11], l2[12] = 2, 3, 3
	if back, n := SymCodesDecode(SymCodesEncode(l2), 300); n <= 0 || !bytes.Equal(back, l2) {
		t.Error("long runs")
	}
}

// mt19937 is the Mersenne Twister of C++ std::mt19937, so that the test
// pages are the pages of the C++ tests.
type mt19937 struct {
	s [624]uint32
	i int
}

// newMT returns the generator with seed.
func newMT(seed uint32) *mt19937 {
	m := &mt19937{i: 624}
	m.s[0] = seed
	for i := 1; i < 624; i++ {
		m.s[i] = 1812433253*(m.s[i-1]^m.s[i-1]>>30) + uint32(i)
	}
	return m
}

// next returns the next value.
func (m *mt19937) next() uint32 {
	if m.i >= 624 {
		for k := range 624 {
			y := m.s[k]&0x80000000 | m.s[(k+1)%624]&0x7fffffff
			v := m.s[(k+397)%624] ^ y>>1
			if y&1 != 0 {
				v ^= 0x9908b0df
			}
			m.s[k] = v
		}
		m.i = 0
	}
	y := m.s[m.i]
	m.i++
	y ^= y >> 11
	y ^= y << 7 & 0x9d2c5680
	y ^= y << 15 & 0xefc60000
	return y ^ y>>18
}

// Intn returns next() % n, as the C++ tests use the generator.
func (m *mt19937) Intn(n int) int { return int(m.next() % uint32(n)) }

// textPage returns a page of text-like marks: a few glyph shapes, used
// again and again, and a frame.
func textPage(w, h int, seed uint32) *Bitmap {
	rng := newMT(seed)
	bm := NewBitmap(w, h, 0)
	var glyphs []*Bitmap
	for range 12 {
		gl := NewBitmap(3+rng.Intn(9), 5+rng.Intn(9), 0)
		for i := range gl.Px {
			gl.Px[i] = byte(b2u(rng.Intn(3) == 0))
		}
		gl.Px[0] = 1
		glyphs = append(glyphs, gl)
	}
	for y := 4; y+16 < h; y += 17 {
		for x := 3; x+14 < w; {
			g := glyphs[rng.Intn(len(glyphs))]
			base := y + 13 + rng.Intn(3) - 1
			compose(bm, g, x, base-g.H+1, opOr)
			x += g.W + 1 + rng.Intn(3)
		}
	}
	for x := range w {
		bm.Px[(h-1)*w+x] = 1
	}
	for y := range h {
		bm.Px[y*w] = 1
	}
	return bm
}

// strokePage returns a page of glyphs made of strokes (2 or 3 pels
// wide), as text is. With noise, each instance has some of its edge
// pels changed, so the instances of a glyph are almost the same but not
// the same.
func strokePage(w, h int, seed uint32, noise bool) *Bitmap {
	rng := newMT(seed)
	bm := NewBitmap(w, h, 0)
	var glyphs []*Bitmap
	for range 10 {
		gw, gh := 8+rng.Intn(5), 11+rng.Intn(4)
		gl := NewBitmap(gw, gh, 0)
		// a vertical stroke, and two horizontal strokes
		sw := 2 + rng.Intn(2)
		vx := rng.Intn(gw - sw)
		for j := range gh {
			for i := vx; i < vx+sw; i++ {
				gl.Px[j*gw+i] = 1
			}
		}
		for range 2 {
			hy := rng.Intn(gh - sw)
			for j := hy; j < hy+sw; j++ {
				for i := range gw {
					gl.Px[j*gw+i] = 1
				}
			}
		}
		glyphs = append(glyphs, gl)
	}
	for y := 4; y+18 < h; y += 19 {
		for x := 3; x+16 < w; {
			g := glyphs[rng.Intn(len(glyphs))]
			if noise {
				// change edge pels (pels with a 4-neighbour of the
				// other colour)
				e := cloneBitmap(g)
				for j := range g.H {
					for i := range g.W {
						v := g.At(i, j)
						if (g.At(i-1, j) != v || g.At(i+1, j) != v || g.At(i, j-1) != v || g.At(i, j+1) != v) &&
							rng.Intn(100) < 4 {
							e.Px[j*g.W+i] = 1 - v
						}
					}
				}
				g = e
			}
			compose(bm, g, x, y, opOr)
			x += g.W + 3
		}
	}
	return bm
}

// pelsChanged returns the count of pels that are different in a and b.
func pelsChanged(a, b *Bitmap) int {
	n := 0
	for i := 0; i < len(a.Px) && i < len(b.Px); i++ {
		n += int(a.Px[i] ^ b.Px[i])
	}
	return n
}

// TestEncoderRoundTrip checks that the pages that the encoder makes
// decode to the same bitmap, with the same symbol instances, in all its
// variants.
func TestEncoderRoundTrip(t *testing.T) {
	bm := textPage(300, 170, 3)
	for c := range 8 {
		o := EncOptions{Huffman: c&1 != 0, Text: c&2 != 0, File: c&4 != 0, XRes: 7874, YRes: 7874}
		out, inst := encodeOK(t, bm, o)
		p := decodeOne(t, out)
		if !p.Done || p.XRes != 7874 || p.Bitmap.W != bm.W || p.Bitmap.H != bm.H ||
			!bytes.Equal(p.Bitmap.Px, bm.Px) || p.TextOnly != o.Text {
			t.Fatalf("%+v: page not the same", o)
		}
		sameInstances(t, p.Instances, inst)
		if o.Text {
			if len(inst) <= 100 {
				t.Errorf("%d instances", len(inst))
			}
			// symbol coding is the smaller
			g := o
			g.Text = false
			if gen, _ := encodeOK(t, bm, g); len(out) >= len(gen) {
				t.Errorf("%+v: %d octets, generic %d", o, len(out), len(gen))
			}
		}
	}
}

// TestEncoderEdges encodes pages of one pel, of white only, of black
// only, and stripes of 1 row.
func TestEncoderEdges(t *testing.T) {
	for _, sz := range [][2]int{{1, 1}, {1, 9}, {37, 1}, {64, 64}} {
		for v := byte(0); v <= 1; v++ {
			for _, huff := range []bool{false, true} {
				bm := NewBitmap(sz[0], sz[1], v)
				o := DefaultEncOptions()
				o.Huffman = huff
				if sz[1] > 4 {
					o.Stripe = 3
				}
				out, _ := encodeOK(t, bm, o)
				if p := decodeOne(t, out); !bytes.Equal(p.Bitmap.Px, bm.Px) {
					t.Errorf("%v %d %v", sz, v, huff)
				}
			}
		}
	}
	o := DefaultEncOptions()
	if _, _, ok := Encode(&Bitmap{}, &o); ok {
		t.Error("an empty page encodes")
	}
}

// segment is a segment of a sequential stream: its header and its data.
type testSeg struct{ h, d []byte }

// segmentsOf returns the segments of a sequential stream (no file
// header).
func segmentsOf(s []byte) []testSeg {
	var v []testSeg
	for p := 0; p < len(s); {
		h := p + 5
		number := be32(s[p:])
		nref := int(s[h] >> 5)
		size := 4
		if number <= 256 {
			size = 1
		} else if number <= 65536 {
			size = 2
		}
		h += 1 + nref*size
		if s[p+4]&0x40 != 0 {
			h += 4
		} else {
			h++
		}
		n := int(be32(s[h:]))
		h += 4
		v = append(v, testSeg{slices.Clone(s[p:h]), slices.Clone(s[h : h+n])})
		p = h + n
	}
	return v
}

// putLen replaces the data length at the end of a segment header with
// that of data, and returns the segment.
func (sg testSeg) bytes() []byte {
	h := sg.h[:len(sg.h)-4]
	h = put32(slices.Clone(h), uint32(len(sg.d)))
	return append(h, sg.d...)
}

// TestOrganisations decodes the random-access organisation (D.2), a page
// whose height is only known from its end of stripe segments, and
// segments given one call each.
func TestOrganisations(t *testing.T) {
	bm := textPage(120, 90, 5)
	o := DefaultEncOptions()
	o.Stripe = 20
	seq, _ := encodeOK(t, bm, o)
	seq = seq[13:] // the segments without the file header
	segs := segmentsOf(seq)
	if len(segs) <= 4 {
		t.Fatalf("%d segments", len(segs))
	}
	// D.2: the file header with bit 0 clear, all headers, all data
	ra := append(slices.Clone(fileID), 0, 0, 0, 0, 1)
	for _, s := range segs {
		ra = append(ra, s.h...)
	}
	for _, s := range segs {
		ra = append(ra, s.d...)
	}
	if p := decodeOne(t, ra); !bytes.Equal(p.Bitmap.Px, bm.Px) {
		t.Error("random access")
	}
	// the page height not known (0xFFFFFFFF)
	unk := slices.Clone(seq)
	at := len(segs[0].h) + 4
	copy(unk[at:], []byte{0xff, 0xff, 0xff, 0xff})
	if p := decodeOne(t, unk); p.Bitmap.H != bm.H || !bytes.Equal(p.Bitmap.Px, bm.Px) {
		t.Error("height not known")
	}
	// the segments given one call each
	d := NewDecoder()
	for _, s := range segs {
		if !d.Decode(append(slices.Clone(s.h), s.d...)) {
			t.Fatal("one segment")
		}
	}
	if len(d.Pages) != 1 || !bytes.Equal(d.Pages[0].Bitmap.Px, bm.Px) {
		t.Error("one segment a call")
	}
}

// notValidStreams returns streams to damage: Annex H and encoder output.
func notValidStreams() [][]byte {
	streams := [][]byte{annexH}
	bm := textPage(80, 60, 9)
	for c := range 4 {
		o := DefaultEncOptions()
		o.Huffman, o.Text = c&1 != 0, c&2 != 0
		out, _, _ := Encode(bm, &o)
		streams = append(streams, out)
	}
	return streams
}

// TestNotValid decodes data that is cut short, or with octets changed.
// The decoder must not fail in a bad way.
func TestNotValid(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for _, s := range notValidStreams() {
		for n := 0; n < len(s); n += 1 + len(s)/97 {
			NewDecoder().Decode(s[:n])
		}
		for range 150 {
			b := slices.Clone(s)
			for range 1 + rng.Intn(4) {
				b[rng.Intn(len(b))] = byte(rng.Intn(256))
			}
			NewDecoder().Decode(b)
			Recode(b)
		}
	}
	if !NewDecoder().Decode(nil) {
		t.Error("no data")
	}
	if NewDecoder().Decode(append(slices.Clone(fileID), 1)) {
		t.Error("a file header only")
	}
}

// FuzzDecode decodes and recodes any data.
func FuzzDecode(f *testing.F) {
	for _, s := range notValidStreams() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		NewDecoder().Decode(b)
		Recode(b)
	})
}

// TestSharedDictionary encodes a dictionary that two pages share: given
// to the decoder first, it makes the pages smaller, and they decode the
// same.
func TestSharedDictionary(t *testing.T) {
	a, b := textPage(200, 80, 21), textPage(200, 80, 21)
	// b: the same glyphs, other lines
	copy(b.Px, a.Px[40*200:])
	copy(b.Px[40*200:], a.Px[:40*200])
	for _, huff := range []bool{false, true} {
		dict, shared, ok := EncodeDict([]*Bitmap{a, b}, huff)
		if !ok || len(dict.Syms) == 0 {
			t.Fatal("dictionary")
		}
		o := EncOptions{Text: true, Huffman: huff}
		alone, _ := encodeOK(t, a, o)
		o.Dict = dict
		pa, ia := encodeOK(t, a, o)
		pb, _ := encodeOK(t, b, o)
		if len(pa) >= len(alone) {
			t.Errorf("%d octets, alone %d", len(pa), len(alone))
		}
		for k, pg := range [][]byte{pa, pb} {
			d := NewDecoder()
			if !d.Decode(shared) || !d.Decode(pg) || len(d.Pages) != 1 {
				t.Fatal("decode")
			}
			if want := []*Bitmap{a, b}[k]; !bytes.Equal(d.Pages[0].Bitmap.Px, want.Px) {
				t.Errorf("page %d", k)
			}
			if k == 0 && len(d.Pages[0].Instances) != len(ia) {
				t.Error("instances")
			}
		}
		// without the dictionary the page does not decode
		if NewDecoder().Decode(pa) {
			t.Error("decodes without the dictionary")
		}
	}
}

// drawInstances returns a w by h page with the instances drawn.
func drawInstances(w, h int, inst []Instance) *Bitmap {
	bm := NewBitmap(w, h, 0)
	for _, i := range inst {
		compose(bm, i.Bm, i.X, i.Y, opOr)
	}
	return bm
}

// TestLossySymbols checks lossy symbol coding: fewer symbols, a smaller
// page, and a decoded page that is the same as the symbols the encoder
// put on it and almost the same as the original. With refinement the
// page is exact.
func TestLossySymbols(t *testing.T) {
	bm := strokePage(400, 200, 5, true)
	black := 0
	for _, v := range bm.Px {
		black += int(v)
	}
	for _, huff := range []bool{false, true} {
		o := DefaultEncOptions()
		o.Huffman = huff
		lossless, _ := encodeOK(t, bm, o)
		o.Lossy = true
		lossy, inst := encodeOK(t, bm, o)
		if len(lossy)*2 >= len(lossless) {
			t.Errorf("lossy %d, lossless %d", len(lossy), len(lossless))
		}
		p := decodeOne(t, lossy)
		if ch := pelsChanged(&p.Bitmap, bm); ch == 0 || ch*10 >= black {
			t.Errorf("%d pels changed of %d", ch, black)
		}
		// the decoded page is the instances that the encoder gave
		if !bytes.Equal(drawInstances(bm.W, bm.H, inst).Px, p.Bitmap.Px) || len(p.Instances) != len(inst) {
			t.Error("instances not the page")
		}
		// a page without noise: lossy coding changes nothing
		clean := strokePage(400, 200, 5, false)
		out, _ := encodeOK(t, clean, o)
		if !bytes.Equal(decodeOne(t, out).Bitmap.Px, clean.Px) {
			t.Error("clean page")
		}
		// a very small match gives a larger page than the default
		o.Match = 1
		strict, _ := encodeOK(t, bm, o)
		o.Match = 0
		if len(strict) <= len(lossy) {
			t.Errorf("match 1: %d octets, default %d", len(strict), len(lossy))
		}
		// refinement: in the text regions, or a refinement region a
		// stripe; both exact
		for refine := 1; refine <= 2; refine++ {
			r := o
			r.Lossy, r.Refine = false, refine
			ref, ri := encodeOK(t, bm, r)
			p := decodeOne(t, ref)
			if !bytes.Equal(p.Bitmap.Px, bm.Px) {
				t.Errorf("refine %d %v: not exact", refine, huff)
			}
			if len(ref) >= len(lossless)*3/2 {
				t.Errorf("refine %d: %d octets", refine, len(ref))
			}
			if refine == 1 {
				sameInstances(t, p.Instances, ri)
			} else if len(ri) != 0 {
				t.Error("refine 2 gives instances")
			}
		}
	}
	// options that are not valid
	for _, bad := range []EncOptions{{Refine: 3}, {Cell: 1}, {Cell: 17}} {
		bad.Text, bad.File = true, true
		if _, _, ok := Encode(bm, &bad); ok {
			t.Errorf("%+v encodes", bad)
		}
	}
}

// bayer4 is the Bayer ordered dither of 4 by 4.
var bayer4 = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

// halftonePage returns a stroke page with a dithered gray ramp in the
// area a: ordered (Bayer 4 by 4, from the page origin), else random.
func halftonePage(a Area, ordered bool) *Bitmap {
	rng := newMT(9)
	bm := strokePage(400, 240, 7, false)
	for y := a.Y; y < a.Y+a.H; y++ {
		for x := a.X; x < a.X+a.W; x++ {
			// the gray level: 0 to 16 from left to right
			g := (x - a.X) * 17 / a.W
			var lvl int
			if ordered {
				lvl = bayer4[y&3][x&3]
			} else {
				lvl = rng.Intn(16)
			}
			bm.Px[y*bm.W+x] = byte(b2u(lvl < g))
		}
	}
	return bm
}

// TestHalftone checks halftone regions: an ordered dither is lossless, a
// random dither keeps the black pels of each cell. The encoder finds the
// area.
func TestHalftone(t *testing.T) {
	a := Area{64, 96, 192, 96}
	ordered, random := halftonePage(a, true), halftonePage(a, false)
	// the area that the encoder finds: the ramp, with its white and
	// black ends not in it, and none of the text
	found := FindHalftone(ordered, 4)
	if len(found) != 1 {
		t.Fatalf("%d areas", len(found))
	}
	if f := found[0]; f.X < a.X || f.Y < a.Y || f.X+f.W > a.X+a.W || f.Y+f.H > a.Y+a.H || f.W < a.W/2 || f.H != a.H {
		t.Errorf("area %+v", f)
	}
	for _, noise := range []bool{false, true} {
		if f := FindHalftone(strokePage(400, 240, 7, noise), 4); len(f) != 0 {
			t.Errorf("areas in text: %v", f)
		}
	}
	for _, huff := range []bool{false, true} {
		o := DefaultEncOptions()
		o.Huffman = huff
		plain, _ := encodeOK(t, ordered, o)
		// the area given, and the area found
		for _, find := range []bool{false, true} {
			h := o
			if find {
				h.Halftone = true
			} else {
				h.HalftoneAreas = []Area{a}
			}
			half, _ := encodeOK(t, ordered, h)
			p := decodeOne(t, half)
			if !bytes.Equal(p.Bitmap.Px, ordered.Px) || p.TextOnly || len(half) >= len(plain) {
				t.Errorf("%v %v: %d octets, plain %d", huff, find, len(half), len(plain))
			}
		}
		// the text regions also as generic regions
		g := o
		g.Text, g.HalftoneAreas = false, []Area{a}
		half, _ := encodeOK(t, ordered, g)
		if !bytes.Equal(decodeOne(t, half).Bitmap.Px, ordered.Px) {
			t.Error("generic and halftone")
		}
		// a random dither: the same black pels in each cell, the same
		// page outside the area
		r := o
		r.HalftoneAreas = []Area{a}
		half, _ = encodeOK(t, random, r)
		out := &decodeOne(t, half).Bitmap
		if pelsChanged(out, random) == 0 {
			t.Error("random dither not changed")
		}
		for y := range random.H {
			for x := range random.W {
				if (x < a.X || y < a.Y || x >= a.X+a.W || y >= a.Y+a.H) && out.At(x, y) != random.At(x, y) {
					t.Fatalf("pel %d %d", x, y)
				}
			}
		}
		for y := a.Y; y < a.Y+a.H; y += 4 {
			for x := a.X; x < a.X+a.W; x += 4 {
				n0, n1 := 0, 0
				for j := range 4 {
					for i := range 4 {
						n0 += int(random.At(x+i, y+j))
						n1 += int(out.At(x+i, y+j))
					}
				}
				if n0 != n1 {
					t.Fatalf("cell %d %d: %d black, want %d", x, y, n1, n0)
				}
			}
		}
		// an area that goes past the page, and an area of 3 pels
		e := o
		e.HalftoneAreas, e.Cell = []Area{{300, 200, 500, 500}, {0, 0, 3, 1}}, 6
		half, _ = encodeOK(t, ordered, e)
		if !bytes.Equal(decodeOne(t, half).Bitmap.Px, ordered.Px) {
			t.Error("areas past the page")
		}
	}
}

// addSegment appends a segment header (7.2) of page 1 with no
// referred-to segments, then data.
func addSegment(o []byte, number uint32, typ byte, data []byte) []byte {
	o = put32(o, number)
	o = append(o, typ, 0, 1)
	o = put32(o, uint32(len(data)))
	return append(o, data...)
}

// pageInfo returns the data of a page information segment of a w by h
// page with the flags.
func pageInfo(w, h uint32, flags byte) []byte {
	d := put32(put32(nil, w), h)
	return append(d, 0, 0, 0, 0, 0, 0, 0, 0, flags, 0, 0)
}

// TestRefinementTPGRContext checks TPGR (6.3.5.6): the SLTP decisions
// use the context of Figures 14 and 15, in which only the reference pel
// at the current pel is 1. A 4 by 3 refinement region of a white page:
// row 0 is typical (its pels are implicit), rows 1 and 2 are not.
func TestRefinementTPGRContext(t *testing.T) {
	for tmpl := uint32(0); tmpl <= 1; tmpl++ {
		// SLTP 1, SLTP 1, row 1, SLTP 0, row 2
		d := []byte{1, 1, 1, 0, 0, 0, 0, 0, 1, 0, 0}
		sltp := uint32(0x0100)
		if tmpl == 1 {
			sltp = 0x0080
		}
		cx := []uint32{sltp, sltp, 0, 1, 0, 0, sltp, 4, 8, 1, 0}
		ref := append(put32(put32(nil, 4), 3), 0, 0, 0, 0, 0, 0, 0, 0, 0, byte(tmpl|2))
		if tmpl == 0 {
			ref = append(ref, 0xff, 0xff, 0xff, 0xff) // nominal AT
		}
		ref = append(ref, MQEncode(d, cx, 8192)...)
		s := addSegment(nil, 0, segPageInfo, pageInfo(4, 3, 1))
		s = addSegment(s, 1, segRefine, ref)
		s = addSegment(s, 2, segEndOfPage, nil)
		p := decodeOne(t, s)
		if want := []byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0}; !bytes.Equal(p.Bitmap.Px, want) {
			t.Errorf("template %d: %v", tmpl, p.Bitmap.Px)
		}
	}
}

// genericT0 returns a generic region segment of page 1 for bm,
// arithmetic, template 0, coded with the template 0 pels at their
// nominal places. ext: with the flag EXTTEMPLATE and the 12 AT pels at
// their nominal places (Figure 3(b)), which are the same pels.
func genericT0(bm *Bitmap, ext bool) []byte {
	// the template 0 pels, the most significant context bit first
	t0 := [16][2]int{{-2, -2}, {-1, -2}, {0, -2}, {1, -2}, {2, -2}, {-3, -1}, {-2, -1},
		{-1, -1}, {0, -1}, {1, -1}, {2, -1}, {3, -1}, {-4, 0}, {-3, 0}, {-2, 0}, {-1, 0}}
	// Table 5 and Figure 3(b): A1 to A12
	at12 := []int8{-2, 0, 0, -2, -2, -1, -1, -2, 1, -2, 2, -1, -3, 0, -4, 0, 2, -2, 3, -1, -2, -2, -3, -1}
	at4 := []int8{3, -1, -3, -1, 2, -2, -2, -2}
	var cx []uint32
	for y := range bm.H {
		for x := range bm.W {
			c := uint32(0)
			for _, p := range t0 {
				c = c<<1 | uint32(bm.At(x+p[0], y+p[1]))
			}
			cx = append(cx, c)
		}
	}
	d := append(put32(put32(nil, uint32(bm.W)), uint32(bm.H)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	at := at4
	d = append(d, 0)
	if ext {
		d[len(d)-1], at = 0x10, at12
	}
	for _, v := range at {
		d = append(d, byte(v))
	}
	return append(d, MQEncode(bm.Px, cx, 65536)...)
}

// TestExtendedTemplate checks the extended generic template
// (EXTTEMPLATE): with its AT pels at their nominal places it is the
// same as template 0, and its AT flags field has 24 octets.
func TestExtendedTemplate(t *testing.T) {
	bm := strokePage(60, 40, 3, true)
	for _, ext := range []bool{false, true} {
		s := addSegment(nil, 0, segPageInfo, pageInfo(60, 40, 1))
		s = addSegment(s, 1, segGeneric, genericT0(bm, ext))
		s = addSegment(s, 2, segEndOfPage, nil)
		if !bytes.Equal(decodeOne(t, s).Bitmap.Px, bm.Px) {
			t.Errorf("ext %v", ext)
		}
	}
}

// TestGenericPastEnd decodes a generic region that is larger than its
// coded data: the decoder stops when it reads far past the end of the
// data.
func TestGenericPastEnd(t *testing.T) {
	bm := strokePage(60, 40, 3, true)
	region := genericT0(bm, false)
	copy(region, put32(put32(nil, 200), 60000))
	s := addSegment(nil, 0, segPageInfo, pageInfo(200, 60000, 1))
	s = addSegment(s, 1, segGeneric, region)
	s = addSegment(s, 2, segEndOfPage, nil)
	if NewDecoder().Decode(s) {
		t.Error("decodes")
	}
}

// octetsOf returns the octets of a string of '0' and '1', padded with 0
// bits.
func octetsOf(bits string) []byte {
	var o []byte
	for len(bits)%8 != 0 {
		bits += "0"
	}
	for i := 0; i < len(bits); i += 8 {
		v, _ := strconv.ParseUint(bits[i:i+8], 2, 8)
		o = append(o, byte(v))
	}
	return o
}

// recodeSame checks that Recode codes s again to the same octets.
func recodeSame(t *testing.T, s []byte) {
	t.Helper()
	if again, _, ok := Recode(s); !ok || !bytes.Equal(again, s) {
		t.Errorf("recode: ok %v, %d octets of %d", ok, len(again), len(s))
	}
}

// TestSampleSoftwareFaults decodes streams of encoders that do not
// follow T.88 (the sample software of Annex K): export flags that do
// not add up to the symbols, and a text region that does not refer to
// its symbol dictionary. The decoder exports all the symbols and uses
// the dictionaries before the region.
func TestSampleSoftwareFaults(t *testing.T) {
	bm := textPage(120, 60, 8)
	for _, huff := range []bool{false, true} {
		o := EncOptions{Text: true, Huffman: huff, Stripe: 60}
		seq, _ := encodeOK(t, bm, o)
		segs := segmentsOf(seq)
		if segs[1].h[4] != segSymbolDict || segs[2].h[4] != segText {
			t.Fatal("segment order")
		}
		var bad []byte
		for _, sg := range segs {
			if sg.h[4] == segSymbolDict && huff {
				// the export runs (B.1) at the end: 0, 0
				n := be32(sg.d[6:])
				bits := StdCode(1, 0, false) + StdCode(1, int32(n), false)
				zero := StdCode(1, 0, false) + StdCode(1, 0, false)
				sg.d = append(sg.d[:len(sg.d)-(len(bits)+7)/8], octetsOf(zero)...)
			}
			if sg.h[4] == segText {
				// no referred-to segments: the number, the type, a
				// count of 0, the page
				page := sg.h[len(sg.h)-5]
				sg.h = append(slices.Clone(sg.h[:5]), 0, page, 0, 0, 0, 0)
			}
			bad = append(bad, sg.bytes()...)
		}
		if p := decodeOne(t, bad); !bytes.Equal(p.Bitmap.Px, bm.Px) {
			t.Errorf("huffman %v", huff)
		}
		recodeSame(t, bad)
	}
}

// TestEncoderExtendedTemplate checks that each generic region has
// EXTTEMPLATE and the 12 nominal AT pels, and that the page decodes.
func TestEncoderExtendedTemplate(t *testing.T) {
	bm := strokePage(90, 50, 4, true)
	out, _ := encodeOK(t, bm, EncOptions{ExtTemplate: true})
	n := 0
	for _, sg := range segmentsOf(out) {
		if sg.h[4] == segGeneric {
			if len(sg.d) < 42 || sg.d[17] != 0x10 || int8(sg.d[18]) != -2 || int8(sg.d[41]) != -1 {
				t.Errorf("region data % x", sg.d[:min(42, len(sg.d))])
			}
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d generic regions", n)
	}
	if !bytes.Equal(decodeOne(t, out).Bitmap.Px, bm.Px) {
		t.Error("page")
	}
}

// colourPage returns a colour for each pel of a text page: a colour for
// each band of 30 columns (default colours and colours that are not),
// and for each mark of the frame (column 0) a colour of its own row, so
// that the frame is one part of more than one colour.
func colourPage(bm *Bitmap) []uint32 {
	band := [5]uint32{0x000000, 0xff0000, 0x123456, 0x00cc00, 0xabcdef}
	c := make([]uint32, len(bm.Px))
	for y := range bm.H {
		for x := range bm.W {
			switch {
			case x > 0:
				c[y*bm.W+x] = band[x/30%5]
			case y&1 != 0:
				c[y*bm.W+x] = 0x0000ff
			default:
				c[y*bm.W+x] = 0x777777
			}
		}
	}
	return c
}

// TestColourRoundTrip checks the colour extension (Amendment 3): each pel
// of value 1 has its colour on the decoded page, the symbol instances
// have the colour of their part, and the pels of value 0 have no colour.
func TestColourRoundTrip(t *testing.T) {
	bm := textPage(200, 90, 5)
	col := colourPage(bm)
	for c := range 8 {
		o := EncOptions{File: true, Text: c&1 != 0, Huffman: c&2 != 0, Colour: col}
		o.Refine = c >> 2
		o.ExtTemplate = !o.Huffman
		out, ins := encodeOK(t, bm, o)
		if out[8] != 0x09 { // D.4.2 bit 3
			t.Errorf("file flags %#x", out[8])
		}
		pg := decodeOne(t, out)
		if !pg.Coloured || !bytes.Equal(pg.Bitmap.Px, bm.Px) || len(pg.Colour) != len(bm.Px) {
			t.Fatalf("%+v: page", o)
		}
		bad := 0
		for i, v := range bm.Px {
			want := col[i]
			if v == 0 {
				want = NoColour
			}
			bad += b2u(pg.Colour[i] != want)
		}
		if bad != 0 {
			t.Errorf("%d pels of %d: %d colours not the same", c, len(bm.Px), bad)
		}
		if len(pg.Instances) != len(ins) {
			t.Fatalf("%d instances, want %d", len(pg.Instances), len(ins))
		}
		for i, in := range ins {
			x := in.X + 1 - int(in.Bm.Px[0])
			if pg.Instances[i].Colour != in.Colour || in.Colour != col[in.Y*bm.W+x] {
				t.Errorf("instance %d colour %#x", i, pg.Instances[i].Colour)
			}
		}
		rgb := pg.RGB()
		if len(rgb) != 3*len(bm.Px) || rgb[0] != 0x77 || rgb[3] != 0xff {
			t.Error("RGB")
		}
	}
	// not with refine 2 or halftone regions
	for _, o := range []EncOptions{{Refine: 2}, {Halftone: true}} {
		o.Text, o.File, o.Colour = true, true, col
		if _, _, ok := Encode(bm, &o); ok {
			t.Errorf("%+v encodes", o)
		}
	}
}

// TestColourPalette checks a coloured generic region: GBFGCOLID at the
// end, an index of the default colours or of the colour palette
// segments that the region refers to (in their order).
func TestColourPalette(t *testing.T) {
	bm := strokePage(40, 20, 6, false)
	// two palette segments: 2 colours of 16 bits, 1 gray of 8 bits
	pal1 := []byte{0x02, 3, 2, 0, 0, 0, 2, 0x11, 0x99, 0x22, 0x99, 0x33, 0x99, 0x44, 0, 0x55, 0, 0x66, 0}
	pal2 := []byte{0x00, 1, 1, 0, 0, 0, 1, 0x80}
	for _, id := range []uint32{4, 32, 33, 34, 35} {
		g := genericT0(bm, false)
		g[16] = 8 | 4 // COLEXTFLAG, REPLACE
		g = put32(g, id)
		s := addSegment(nil, 0, segPageInfo, pageInfo(40, 20, 0x80))
		s = addSegment(s, 1, segColourPalette, pal1)
		s = addSegment(s, 2, segColourPalette, pal2)
		// the region refers to segments 2 and 1 (in that order)
		s = append(s, 0, 0, 0, 3, segGeneric, 2<<5, 2, 1, 1)
		s = append(put32(s, uint32(len(g))), g...)
		s = addSegment(s, 4, segEndOfPage, nil)
		d := NewDecoder()
		if id == 35 { // not in GBCOLS
			if d.Decode(s) {
				t.Error("id 35 decodes")
			}
			continue
		}
		pg := decodeOne(t, s)
		want := map[uint32]uint32{4: 0xff0000, 32: 0x808080, 33: 0x112233, 34: 0x445566}[id]
		if !pg.Coloured || !bytes.Equal(pg.Bitmap.Px, bm.Px) || len(pg.Colour) != len(bm.Px) {
			t.Fatalf("id %d: page", id)
		}
		for i, v := range bm.Px {
			if w := map[byte]uint32{0: NoColour, 1: want}[v]; pg.Colour[i] != w {
				t.Fatalf("id %d pel %d: %#x", id, i, pg.Colour[i])
			}
		}
	}
	if DefaultColour(16) != 0xffa500 || DefaultColour(32) != NoColour {
		t.Error("default colours")
	}
}

// TestSampleSoftwareColour checks the colour section of the T.88 sample
// software: T.45 data with the RGB value of each instance (NCOMP 3) in
// the place of palette IDs. The decoder uses the RGB values.
func TestSampleSoftwareColour(t *testing.T) {
	bm := textPage(120, 40, 9)
	col := make([]uint32, len(bm.Px))
	for i := range col {
		col[i] = 0x0000ff
	}
	seq, ins := encodeOK(t, bm, EncOptions{Text: true, Stripe: 40, Colour: col})
	if len(ins) == 0 {
		t.Fatal("no instances")
	}
	var bad []byte
	for _, sg := range segmentsOf(seq) {
		if sg.h[4] == segText {
			// a new colour section: instance i is 0xRRGGBB = i
			csz := be32(sg.d[len(sg.d)-4:])
			sg.d = sg.d[:len(sg.d)-int(csz)]
			cs := put32([]byte{3, 1}, uint32(len(ins)))
			for i := range ins {
				cs = append(cs, 1, 0, byte(i>>8), byte(i))
			}
			sg.d = put32(append(sg.d, cs...), uint32(len(cs)+4))
		}
		bad = append(bad, sg.bytes()...)
	}
	pg := decodeOne(t, bad)
	if len(pg.Instances) != len(ins) || !bytes.Equal(pg.Bitmap.Px, bm.Px) {
		t.Fatal("page")
	}
	for i := range ins {
		if pg.Instances[i].Colour != uint32(i) {
			t.Fatalf("instance %d colour %#x", i, pg.Instances[i].Colour)
		}
	}
	recodeSame(t, bad)
}

// TestSampleSoftwareHuffman checks the Huffman coding of the T.88 sample
// software: a symbol dictionary with MMR data for each symbol, and a
// text region with the symbol ID codes of that software and T = CURT +
// SBSTRIPS.
func TestSampleSoftwareHuffman(t *testing.T) {
	sym := [2][2]string{{"11", "10"}, {"101", "111"}}
	var mmr []byte
	for _, sy := range sym {
		bm := NewBitmap(len(sy[0]), 2, 0)
		for y, r := range sy {
			for x, c := range r {
				bm.Px[y*bm.W+x] = byte(b2u(c == '1'))
			}
		}
		mmr = append(mmr, t4.MMREncode(pack(bm), bm.W, 2, true)...)
	}
	// the dictionary: SDHUFF, B.4, B.2, B.1; 2 symbols of height 2
	dict := []byte{0x00, 0x01, 0, 0, 0, 2, 0, 0, 0, 2}
	dict = append(dict, octetsOf(StdCode(4, 2, false)+StdCode(2, 2, false)+StdCode(2, 1, false)+
		StdCode(2, 0, true)+StdCode(1, int32(len(mmr)), false))...)
	dict = append(dict, mmr...)
	dict = append(dict, octetsOf(StdCode(1, 0, false)+StdCode(1, 2, false))...)
	// the text region: 12 by 3 at (0, 0), SBHUFF, 1 strip, BOTTOMLEFT,
	// B.6, B.8, B.11; 2 instances
	text := []byte{0, 0, 0, 12, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x00, 0x01, 0x00, 0x00, 0, 0, 0, 2}
	// run code 1 has length 1 (code 0), the other run codes length 0;
	// each symbol has code length 1: codes 00 and 01
	text = append(text, octetsOf("0000"+"0001"+strings.Repeat("0", 33*4)+"0"+"0")...)
	// STRIPT -1, DT 1; S 1 (symbol 0), DS 2 (symbol 1), OOB
	text = append(text, octetsOf(StdCode(11, 1, false)+StdCode(11, 1, false)+StdCode(6, 1, false)+"00"+
		StdCode(8, 2, false)+"01"+StdCode(8, 0, true))...)
	s := addSegment(nil, 0, segPageInfo, pageInfo(12, 3, 1))
	s = addSegment(s, 1, segSymbolDict, dict)
	s = addSegment(s, 2, segText, text)
	s = addSegment(s, 3, segEndOfPage, nil)
	// T = CURT + SBSTRIPS = 1: the bottom rows of the symbols are row 1.
	// Symbol 0 at S 1, symbol 1 at S 1 + 1 + 2 = 4.
	if got := rowsOf(&decodeOne(t, s).Bitmap); !slices.Equal(got, []string{".##.#.#.....", ".#..###.....", "............"}) {
		t.Errorf("page:\n%s", strings.Join(got, "\n"))
	}
	recodeSame(t, s)
}

// TestRecodeAnnexH decodes the data stream of H.1 and codes it again:
// the encoder makes the same octets for each of its 14 segments with
// coded data.
func TestRecodeAnnexH(t *testing.T) {
	again, n, ok := Recode(annexH)
	if !ok || n != 14 || !bytes.Equal(again, annexH) {
		t.Errorf("ok %v, %d segments", ok, n)
	}
	// data that is cut short (in the text region of page 3) does not
	// recode
	if _, _, ok := Recode(annexH[:len(annexH)-30]); ok {
		t.Error("short data recodes")
	}
}

// TestRecodeEncoderOutput decodes the output of the encoder, with each
// of its options, and codes it again: the same octets.
func TestRecodeEncoderOutput(t *testing.T) {
	bm := textPage(200, 120, 11)
	col := colourPage(bm)
	a := Area{16, 48, 64, 48}
	ht := halftonePage(a, true)
	for c := range 2 * 2 * 9 {
		o := EncOptions{Text: true, Huffman: c&1 != 0, File: c>>1&1 != 0}
		page := bm
		switch c / 4 {
		case 1:
			o.Text = false
		case 2:
			o.Lossy = true
		case 3:
			o.Refine = 1
		case 4:
			o.Refine = 2
		case 5:
			o.ExtTemplate, o.Text = true, false
		case 6:
			o.Colour = col
		case 7:
			o.HalftoneAreas, page = []Area{a}, ht
		case 8:
			o.Colour, o.Refine = col, 1
		}
		out, _ := encodeOK(t, page, o)
		if again, _, ok := Recode(out); !ok || !bytes.Equal(again, out) {
			t.Errorf("case %d: ok %v, %d octets of %d", c, ok, len(again), len(out))
		}
	}
}

// benchPage is the page of the benchmarks: text of a letter page at
// 200 by 200 pels an inch.
func benchPage() *Bitmap { return strokePage(1728, 1100, 1, true) }

// BenchmarkEncode encodes a page with each coder.
func BenchmarkEncode(b *testing.B) {
	bm := benchPage()
	for _, o := range []struct {
		name string
		o    EncOptions
	}{
		{"arith", EncOptions{Text: true}},
		{"huffman", EncOptions{Text: true, Huffman: true}},
		{"generic", EncOptions{}},
		{"refine", EncOptions{Text: true, Refine: 1}},
	} {
		b.Run(o.name, func(b *testing.B) {
			for b.Loop() {
				Encode(bm, &o.o)
			}
		})
	}
}

// BenchmarkDecode decodes a page of each coder.
func BenchmarkDecode(b *testing.B) {
	bm := benchPage()
	for _, o := range []struct {
		name string
		o    EncOptions
	}{
		{"arith", EncOptions{Text: true}},
		{"huffman", EncOptions{Text: true, Huffman: true}},
		{"generic", EncOptions{}},
	} {
		out, _, _ := Encode(bm, &o.o)
		b.Run(o.name, func(b *testing.B) {
			b.SetBytes(int64(len(out)))
			for b.Loop() {
				NewDecoder().Decode(out)
			}
		})
	}
}
