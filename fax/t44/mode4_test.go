// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t44

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/jbig2"
	"github.com/D-Modem/dmodem-go/fax/t42"
	"github.com/D-Modem/dmodem-go/fax/t45"
)

// These tests are ports of the tests of mode 4 in
// dsp/test/t44_test.cpp.

// mrcCount returns the number of MRC segments of identifier id in a page.
func mrcCount(b []byte, id byte) int {
	n := 0
	for i := 0; i+8 < len(b); i++ {
		if b[i] == 0xff && b[i+1] == 0xed && string(b[i+4:i+7]) == "MRC" && b[i+7] == id {
			n++
		}
	}
	return n
}

// mrcParam returns the first parameter octet of the first MRC segment of
// identifier id in a page, -1 when there is none.
func mrcParam(b []byte, id byte) int {
	for i := 0; i+8 < len(b); i++ {
		if b[i] == 0xff && b[i+1] == 0xed && string(b[i+4:i+7]) == "MRC" && b[i+7] == id {
			return int(b[i+8])
		}
	}
	return -1
}

// mode4 returns the default options in mode 4.
func mode4() Options {
	o := DefaultOptions()
	o.Mode = 4
	return o
}

// TestMode4ColourTags codes text in black and dark red (flat colours) as
// JBIG2 masks with a dictionary that the stripes share, and colour tags
// for the foreground: the text as sharp as in mode 3, in grey too.
func TestMode4ColourTags(t *testing.T) {
	img, text := page(3, 1728, 512, false)
	o3, o4 := DefaultOptions(), mode4()
	o3.Mode = 3
	b3, b4 := Encode(img, o3), Encode(img, o4)
	if b4[11] != 4 || b4[12] != MaskJBIG2 || b4[13] != ImageT45 {
		t.Fatalf("SOP % x", b4[11:14])
	}
	// the SDMc; the SDMds (use in 2 stripes, forget); a JB2e a mask; a
	// CLIe a foreground
	for id, want := range map[byte]int{idSDMc: 1, idSDMd: 3, idJB2e: 2, idCLIe: 2} {
		if n := mrcCount(b4, id); n != want {
			t.Errorf("%d segments %d, want %d", n, id, want)
		}
	}
	if slcCoder(b4, 2) != bitJBIG2 || slcCoder(b4, 3) != bitT45Lab {
		t.Errorf("coders %d %d", slcCoder(b4, 2), slcCoder(b4, 3))
	}
	if n := slcNumbers(b4); !slices.Equal(n, []int{2, 1, 3, 2, 1, 3}) {
		t.Errorf("layers %v", n)
	}
	d4, r := Decode(b4, 10000, false, nil)
	if r != 0 || d4.Comps != 3 || d4.Height != 512 {
		t.Fatalf("decode %d", r)
	}
	lab, red2 := make([]byte, 3), make([]byte, 3)
	t42.RGBToLab([]byte{150, 0, 0}, lab)
	t42.LabToRGB(lab, red2)
	bad := 0
	for i := range text {
		for c := range 3 {
			want := int(img.Pix[i*3+c])
			if want == 150 || (img.Pix[i*3] == 150 && c > 0) {
				want = int(red2[c])
			}
			bad += int(b2u(abs(int(d4.Pix[i*3+c])-want) > 2))
		}
	}
	if bad != 0 || len(b4) >= len(b3) {
		t.Errorf("%d samples bad; mode 3 %d octets, mode 4 %d", bad, len(b3), len(b4))
	}
	// grey: one component a tag
	g, text := page(1, 1728, 300, false)
	dg, r := Decode(Encode(g, o4), 10000, false, nil)
	if r != 0 || dg.Comps != 1 {
		t.Fatalf("grey: %d", r)
	}
	bad = 0
	for i := range text {
		bad += int(b2u(abs(int(dg.Pix[i])-int(g.Pix[i])) > 2))
	}
	if bad != 0 {
		t.Errorf("grey: %d bad", bad)
	}
	// one stripe: no shared dictionary
	one := o4
	one.Stripe = 512
	b1 := Encode(img, one)
	if mrcCount(b1, idSDMc) != 0 || mrcCount(b1, idSDMd) != 0 {
		t.Error("shared data with one stripe")
	}
	if _, r := Decode(b1, 10000, false, nil); r != 0 {
		t.Errorf("one stripe: %d", r)
	}
}

// TestMode4Foregrounds codes mode 4 over a picture: the background JPEG
// stays; text of a colour that changes along it has a JPEG foreground,
// not colour tags.
func TestMode4Foregrounds(t *testing.T) {
	pic, text := page(3, 1728, 300, true)
	b := Encode(pic, mode4())
	if b[13] != ImageJPEG|ImageT45 || slcCoder(b, 3) != bitT45Lab {
		t.Fatalf("image coders %#x, foreground %d", b[13], slcCoder(b, 3))
	}
	d, r := Decode(b, 10000, false, nil)
	if r != 0 {
		t.Fatalf("decode %d", r)
	}
	var p, op []byte
	for i, x := range text {
		if x == 0 {
			p, op = append(p, d.Pix[i*3:i*3+3]...), append(op, pic.Pix[i*3:i*3+3]...)
		}
	}
	if q := psnr(op, p); q <= 40 {
		t.Errorf("picture %.1f dB", q)
	}
	// the red of the text 0, 40, 80 or 120 by the column: not one
	// colour in a symbol
	ramp, text := page(3, 1728, 300, false)
	for i, x := range text {
		if x != 0 {
			ramp.Pix[i*3] = byte(i % 4 * 40)
		}
	}
	o2 := DefaultOptions()
	o2.Mode = 2
	b2 := Encode(ramp, o2)
	b = Encode(ramp, mode4())
	if b[13] != ImageJPEG || slcCoder(b, 3) != bitJPEGLab || mrcCount(b, idCLIe) != 0 {
		t.Fatalf("ramp: image coders %#x", b[13])
	}
	d, _ = Decode(b, 10000, false, nil)
	d2, _ := Decode(b2, 10000, false, nil)
	// the foreground as in mode 2
	var t4, t2, ot []byte
	for i, x := range text {
		if x != 0 {
			t4, t2, ot = append(t4, d.Pix[i*3:i*3+3]...), append(t2, d2.Pix[i*3:i*3+3]...), append(ot, ramp.Pix[i*3:i*3+3]...)
		}
	}
	if psnr(ot, t4) <= psnr(ot, t2)-0.5 {
		t.Errorf("foreground %.1f dB, mode 2 %.1f", psnr(ot, t4), psnr(ot, t2))
	}
}

// TestMode4Damaged decodes damaged mode 4 pages: cut short (the stripes
// so far), changed at random; never more than maxRows.
func TestMode4Damaged(t *testing.T) {
	img, _ := page(3, 400, 400, true)
	o := mode4()
	o.Stripe = 100
	out := Encode(img, o)
	if _, r := Decode(out, 10000, false, nil); r != 0 {
		t.Fatalf("decode %d", r)
	}
	if d, r := Decode(out, 150, false, nil); r != 1 || d.Height != 150 {
		t.Errorf("150 rows: %d", r)
	}
	if d, r := Decode(out[:len(out)/2], 10000, false, nil); r != 1 || d.Height == 0 || d.Height >= 400 {
		t.Errorf("half: %d", r)
	}
	rnd := rand.New(rand.NewPCG(11, 11))
	for k := range 300 {
		b := slices.Clone(out)
		for range 1 + k%5 {
			b[rnd.IntN(len(b))] = byte(rnd.Uint32())
		}
		if d, r := Decode(b, 1000, false, nil); r >= 0 && (d.Height > 1000 || len(d.Pix) != d.Width*d.Height*d.Comps) {
			t.Fatalf("%d rows, %d samples", d.Height, len(d.Pix))
		}
	}
}

// The base colours white and black, in CIELAB octets.
var (
	labWhiteOct = []byte{0xff, 0x80, 0x60}
	labBlackOct = []byte{0x00, 0x80, 0x60}
)

// sopHand returns a SOP by hand: mode, the coders, resolution and width.
func sopHand(mode, mask, image byte, res, w uint32) []byte {
	o := []byte{0xff, 0xd8, 0xff, 0xed, 0x00, 0x10, 'M', 'R', 'C', 0, 2, mode, mask, image}
	return append(put32(put16(o, res), w), 0xff, 0xd9)
}

// sostA appends a SOSt of modes 2 and up: the layers there.
func sostA(o []byte, typ byte) []byte {
	return append(o, 0xff, 0xed, 0x00, 0x07, 'M', 'R', 'C', 1, typ)
}

// slcHand appends an SLC (bit: the coder of Table 1 or 2), extra
// segments, the EOH and the coded data.
func slcHand(o []byte, number byte, coded, image bool, bit byte, res, w, h uint32, base []byte, data, extra []byte) []byte {
	o = append(o, 0xff, 0xed, 0x00, 30, 'M', 'R', 'C', 2, number, b2u(coded)|b2u(image)<<1, bit)
	o = put32(put32(put16(o, res), w), h)
	o = append(o, base...)
	o = put32(put32(o, 0), 0)
	o = append(o, extra...)
	o = put32(append(o, 0xff, 0xed, 0x00, 10, 'M', 'R', 'C', 0xff), uint32(len(data)))
	return append(o, data...)
}

// mrcHand returns an MRC segment by hand: "MRC" id and its parameters.
func mrcHand(id byte, params ...byte) []byte {
	o := put16([]byte{0xff, 0xed}, uint32(2+4+len(params)))
	return append(append(o, 'M', 'R', 'C', id), params...)
}

// TestSharedDataScope puts a JBIG2 dictionary of three squares in an
// SDMc of each scope, used by the masks of two stripes. Global and page:
// both stripes decode. Stripe: only the first, as the next SOSt ends it.
// Layer, in the header of the first mask: only the first. Global data
// stays in a Shared for the next page of the document; page data does
// not.
func TestSharedDataScope(t *testing.T) {
	const w, sh = 64, 16
	bm := jbig2.NewBitmap(w, sh, 0)
	for k := range 3 {
		for y := 4; y < 12; y++ {
			for x := 4 + 20*k; x < 12+20*k; x++ {
				bm.Px[y*w+x] = 1
			}
		}
	}
	dict, sd, ok := jbig2.EncodeDict([]*jbig2.Bitmap{bm, bm}, true)
	if !ok {
		t.Fatal("dictionary")
	}
	jm, _, ok := jbig2.Encode(bm, &jbig2.EncOptions{Huffman: true, Text: true, Stripe: sh, Dict: dict})
	if !ok {
		t.Fatal("mask")
	}
	sdmc := func(scope byte) []byte { return mrcHand(idSDMc, append([]byte{0, 0, 0, 7, scope}, sd...)...) }
	use := mrcHand(idSDMd, 1, 0, 1, 0, 0, 0, 7)
	// page4 returns a page: before (after the TN), the stripes, the
	// extra segments of the first one
	page4 := func(before []byte, stripes int, first []byte) []byte {
		o := append(sopHand(4, MaskJBIG2, 0, 200, w), before...)
		for k := range stripes {
			var e []byte
			if k == 0 {
				e = append(e, first...)
			}
			o = sostA(o, 0x03)
			o = slcHand(o, 2, true, false, bitJBIG2, 200, w, sh, labBlackOct, jm, append(e, use...))
			o = slcHand(o, 1, false, true, 0, 200, w, sh, labWhiteOct, nil, nil)
		}
		return append(o, 0xff, 0xd9, 0xff, 0xd9)
	}
	// squares returns the count of stripes that have the squares
	squares := func(d *Image) int {
		n := 0
		for k := 0; d != nil && k*sh < d.Height; k++ {
			n += int(b2u(d.Pix[(k*sh+8)*w+8] == 0))
		}
		return n
	}
	for i, c := range []struct {
		before, first []byte
		r, n          int
	}{
		{sdmc(0), nil, 0, 2},
		{sdmc(1), nil, 0, 2},
		{sdmc(2), nil, 1, 1},
		{nil, sdmc(3), 1, 1},
		{sdmc(9), nil, 0, 2}, // a scope that Table B.2 does not give: the page's
	} {
		if d, r := Decode(page4(c.before, 2, c.first), 1000, false, nil); r != c.r || squares(d) != c.n {
			t.Errorf("case %d: %d, %d stripes with squares", i, r, squares(d))
		}
	}
	// the document: page 1 creates the data, page 2 only uses it
	p2 := page4(nil, 1, nil)
	doc := &Shared{Items: map[uint32]*SharedItem{}}
	if _, r := Decode(page4(sdmc(0), 1, nil), 1000, false, doc); r != 0 || len(doc.Items) != 1 {
		t.Fatalf("page 1: %d, %d items", r, len(doc.Items))
	}
	if d, r := Decode(p2, 1000, false, doc); r != 0 || squares(d) != 1 {
		t.Errorf("page 2: %d", r)
	}
	// ... without the store of the document, or after its end
	if _, r := Decode(p2, 1000, false, nil); r != 1 {
		t.Errorf("no store: %d", r)
	}
	doc.Clear()
	if _, r := Decode(p2, 1000, false, doc); r != 1 {
		t.Errorf("cleared: %d", r)
	}
	// page data does not stay
	if _, r := Decode(page4(sdmc(1), 1, nil), 1000, false, doc); r != 0 || len(doc.Items) != 0 {
		t.Errorf("page data: %d, %d items", r, len(doc.Items))
	}
	// global data, then forgotten on its page
	g := append(sdmc(0), mrcHand(idSDMd, 2, 0, 1, 0, 0, 0, 7)...)
	if _, r := Decode(page4(g, 0, nil), 1000, false, doc); r != 0 || len(doc.Items) != 0 {
		t.Errorf("forgotten: %d, %d items", r, len(doc.Items))
	}
}

// TestMode4HandWritten decodes a mode 4 page as another coder may write
// it: three squares of 8 pels in a JBIG2 mask, their colour tags in
// CIELAB.
func TestMode4HandWritten(t *testing.T) {
	const w, sh = 64, 16
	bm := jbig2.NewBitmap(w, sh, 0)
	sx := [3]int{4, 24, 44}
	for _, x0 := range sx {
		for y := 4; y < 12; y++ {
			for x := x0; x < x0+8; x++ {
				bm.Px[y*w+x] = 1
			}
		}
	}
	jb, ins, ok := jbig2.Encode(bm, &jbig2.EncOptions{Huffman: true, Text: true, Stripe: sh})
	if !ok || len(ins) != 3 {
		t.Fatalf("%d instances", len(ins))
	}
	l := [3][3]byte{{0x40, 0xc0, 0x80}, {0x80, 0x50, 0x90}, {0x30, 0x80, 0x20}}
	var vals []uint32
	for _, s := range ins {
		k := 0
		if s.X >= 20 {
			k = 1
		}
		if s.X >= 40 {
			k = 2
		}
		for c := range 3 {
			vals = append(vals, uint32(l[k][c]))
		}
	}
	o := sostA(sopHand(4, MaskJBIG2, ImageT45, 200, w), 0x07)
	o = slcHand(o, 2, true, false, bitJBIG2, 200, w, sh, labBlackOct, jb, mrcHand(idJB2e, 0x43))
	o = slcHand(o, 1, false, true, 0, 200, w, sh, labWhiteOct, nil, nil)
	o = slcHand(o, 3, true, true, bitT45Lab, 0, 0, 0, labBlackOct, t45.Encode(&t45.Values{NComp: 3, CompLen: 1, Vals: vals}, nil), nil)
	o = append(o, 0xff, 0xd9, 0xff, 0xd9)
	d, r := Decode(o, 10000, false, nil)
	if r != 0 || d.Comps != 3 || d.Height != sh {
		t.Fatalf("decode %d", r)
	}
	for y := range sh {
		for x := range w {
			want := []byte{255, 255, 255}
			for k, x0 := range sx {
				if x >= x0 && x < x0+8 && y >= 4 && y < 12 {
					want = make([]byte, 3)
					t42.LabToRGB(l[k][:], want)
				}
			}
			for c := range 3 {
				if abs(int(d.Pix[(y*w+x)*3+c])-int(want[c])) > 1 {
					t.Fatalf("pel %d,%d: % x, want % x", x, y, d.Pix[(y*w+x)*3:(y*w+x)*3+3], want)
				}
			}
		}
	}
}

// TestMode4LossyJBIG2 checks the lossy and other JBIG2 coding of the
// masks of mode 4. Symbol matching: glyphs with noise at their edges
// become fewer symbols, the page is smaller, and nearly all the mask pels
// stay. Refinement: the page is exact, with colour tags, and the JB2e
// gives profile 2 only. Halftone: an MRCbw page with a dithered picture
// is smaller, and its black pels in each cell stay.
func TestMode4LossyJBIG2(t *testing.T) {
	img, text := page(3, 1728, 512, false)
	// noise: one pel of the edge of each glyph, at random
	rnd := rand.New(rand.NewPCG(5, 5))
	noisy := &Image{Width: img.Width, Height: img.Height, Comps: 3, DPI: img.DPI, Pix: slices.Clone(img.Pix)}
	for i := 0; i+1 < len(text); i++ {
		if text[i] != 0 && text[i+1] == 0 && rnd.IntN(3) == 0 {
			copy(noisy.Pix[(i+1)*3:(i+1)*3+3], noisy.Pix[i*3:i*3+3])
		}
	}
	ntext := make([]byte, len(text))
	for i := range text {
		ntext[i] = b2u(noisy.Pix[i*3+1] == 0)
	}
	ll, lossy, refine := mode4(), mode4(), mode4()
	lossy.JBIG2, refine.JBIG2 = JBIG2Match, JBIG2Refine
	bl, bm, br := Encode(noisy, ll), Encode(noisy, lossy), Encode(noisy, refine)
	t.Logf("noisy glyphs: lossless %d octets, symbol matching %d, refinement %d", len(bl), len(bm), len(br))
	if len(bm) >= len(bl)*9/10 || mrcParam(bm, idJB2e) != 0x43 || mrcParam(br, idJB2e) != 0x42 || mrcCount(br, idCLIe) != 2 {
		t.Errorf("JB2e %#x %#x, %d CLIe", mrcParam(bm, idJB2e), mrcParam(br, idJB2e), mrcCount(br, idCLIe))
	}
	dl, r1 := Decode(bl, 10000, false, nil)
	dm, r2 := Decode(bm, 10000, false, nil)
	dr, r3 := Decode(br, 10000, false, nil)
	if r1 != 0 || r2 != 0 || r3 != 0 {
		t.Fatalf("decode %d %d %d", r1, r2, r3)
	}
	letters, wrong := 0, 0
	for i, x := range ntext {
		letters += int(x)
		wrong += int(b2u((dm.Pix[i*3+1] < 128) != (x != 0)))
	}
	t.Logf("symbol matching: %d of %d text pels changed", wrong, letters)
	if wrong == 0 || wrong*50 >= letters || !slices.Equal(dl.Pix, dr.Pix) {
		t.Errorf("%d of %d text pels changed; refinement exact %v", wrong, letters, slices.Equal(dl.Pix, dr.Pix))
	}
	// halftone: MRCbw, a page of a Bayer dither of a gradient
	ht := &Image{Width: 512, Height: 256, Comps: 1, DPI: 200, Pix: make([]byte, 512*256)}
	bayer := [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}
	for i := range ht.Pix {
		ht.Pix[i] = 255
	}
	for y := 32; y < 224; y++ {
		for x := 32; x < 480; x++ {
			if bayer[y%4][x%4] < (x-32)*16/448 {
				ht.Pix[y*ht.Width+x] = 0
			}
		}
	}
	hb, hh := mode4(), mode4()
	hb.BW, hh.BW = true, true
	hh.JBIG2 = JBIG2Halftone
	b0, b1 := Encode(ht, hb), Encode(ht, hh)
	t.Logf("dithered picture: %d octets, halftone regions %d", len(b0), len(b1))
	if len(b1) >= len(b0) || mrcParam(b1, idJB2e) != 0x02 {
		t.Errorf("halftone %d octets, JB2e %#x", len(b1), mrcParam(b1, idJB2e))
	}
	d0, _ := Decode(b0, 10000, false, nil)
	d1, _ := Decode(b1, 10000, false, nil)
	if d1 == nil || d1.Height != ht.Height {
		t.Fatal("halftone decode")
	}
	off := 0
	for cy := range ht.Height / 4 {
		for cx := range ht.Width / 4 {
			n0, n1 := 0, 0
			for y := cy * 4; y < cy*4+4; y++ {
				for x := cx * 4; x < cx*4+4; x++ {
					n0 += int(b2u(d0.Pix[y*ht.Width+x] == 0))
					n1 += int(b2u(d1.Pix[y*ht.Width+x] == 0))
				}
			}
			off += int(b2u(n0 != n1))
		}
	}
	if off != 0 {
		t.Errorf("%d cells changed", off)
	}
}
