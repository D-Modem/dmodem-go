// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t44

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t42"
)

// These tests are ports of the tests of modes 1 to 3 in
// dsp/test/t44_test.cpp.

// page makes a light picture (pic: else white) with lines of letters
// (strokes 2 pels thick) in black, each third line dark red in colour.
// It returns the image and where the letters are.
func page(comps, w, h int, pic bool) (*Image, []byte) {
	img := &Image{Width: w, Height: h, Comps: comps, DPI: 200, Pix: make([]byte, w*h*comps)}
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	text := make([]byte, w*h)
	rnd := rand.New(rand.NewPCG(3, 3))
	for y := 0; pic && y < h; y++ {
		for x := range w {
			for c := range comps {
				img.Pix[(y*w+x)*comps+c] = byte(205 + 35*math.Sin((float64(x)+50*float64(c))/90)*math.Cos((float64(y)+30*float64(c))/60))
			}
		}
	}
	for line := 0; (line+1)*40 < h; line++ {
		red := comps == 3 && line%3 == 2
		for ch := 0; 30+(ch+1)*14 < w; ch++ {
			shape := rnd.Uint32()
			x0, y0 := 30+ch*14, 12+line*40
			for k := range 6 {
				if shape>>k&1 == 0 {
					continue
				}
				xa, ya, xb, yb := x0, y0+k*7, x0+10, y0+k*7+2
				if k >= 3 {
					xa, ya = x0+(k-3)*4, y0
					xb, yb = xa+2, y0+16
				}
				for y := ya; y < yb; y++ {
					for x := xa; x < xb; x++ {
						text[y*w+x] = 1
						for c := range comps {
							v := byte(0)
							if red && c == 0 {
								v = 150
							}
							img.Pix[(y*w+x)*comps+c] = v
						}
					}
				}
			}
		}
	}
	return img, text
}

// psnr returns the PSNR of two runs of samples in dB.
func psnr(a, b []byte) float64 {
	e := 0.0
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		e += d * d
	}
	if e == 0 {
		return 99
	}
	return 10 * math.Log10(255*255*float64(len(a))/e)
}

// jpegSize returns the size of the page in JPEG as T.42 codes it.
func jpegSize(img *Image) int {
	j := &t42.Image{Width: img.Width, Height: img.Height, Comps: img.Comps, Colour: t42.DefaultColour()}
	o := make([]byte, len(img.Pix))
	if img.Comps == 3 {
		t42.RGBToLab(img.Pix, o)
	} else {
		t42.GreyToL(img.Pix, o)
	}
	j.Pix = widen(o)
	return len(t42.Encode(j, t42.DefaultOptions()))
}

// slcNumbers returns the layer number of each SLC of a page, in order.
func slcNumbers(b []byte) []int {
	var n []int
	for i := 0; i+8 < len(b); i++ {
		if b[i] == 0xff && b[i+1] == 0xed && b[i+2] == 0 && b[i+3] == 30 && string(b[i+4:i+8]) == "MRC\x02" {
			n = append(n, int(b[i+8]))
		}
	}
	return n
}

// slcCoder returns the coder octet of the first SLC of a layer number, -1
// when there is none.
func slcCoder(b []byte, number int) int {
	for i := 0; i+11 < len(b); i++ {
		if b[i] == 0xff && b[i+1] == 0xed && b[i+2] == 0 && b[i+3] == 30 && string(b[i+4:i+8]) == "MRC\x02" && int(b[i+8]) == number {
			return int(b[i+10])
		}
	}
	return -1
}

// sostTypes returns the type octet of each SOSt of mode 1.
func sostTypes(b []byte) []byte {
	var t []byte
	for i := 0; i+9 < len(b); i++ {
		if string(b[i:i+4]) == "MRC\x01" {
			t = append(t, b[i+4])
		}
	}
	return t
}

// textOnWhite returns black and dark red text on white, with the text
// black (dark: the red too) when black is set.
func textOnWhite(h int, black bool) (*Image, []byte) {
	img, text := page(3, 1728, h, false)
	if black {
		for i, t := range text {
			if t != 0 {
				clear(img.Pix[i*3 : i*3+3])
			}
		}
	}
	return img, text
}

// pictureNoText returns a picture of no text (the letters filled from
// the left).
func pictureNoText(w, h int) *Image {
	pic, text := page(3, w, h, true)
	for i, t := range text {
		if t != 0 {
			copy(pic.Pix[i*3:i*3+3], pic.Pix[(i-1)*3:])
		}
	}
	return pic
}

// TestHeader checks the SOP of a page 1728 wide at 200 pels an inch,
// the mask in T.85, the images in JPEG; the TN after it, and EOP at the
// end.
func TestHeader(t *testing.T) {
	img, _ := page(3, 1728, 100, true)
	out := Encode(img, DefaultOptions())
	want := []byte{0xff, 0xd8, 0xff, 0xed, 0x00, 0x10, 'M', 'R', 'C', 0x00, 0x02, 0x01,
		0x08, 0x01, 0x00, 0xc8, 0x00, 0x00, 0x06, 0xc0, 0xff, 0xd9, 0xff, 0xed}
	if !bytes.Equal(out[:24], want) || !bytes.Equal(out[len(out)-4:], []byte{0xff, 0xd9, 0xff, 0xd9}) {
		t.Fatalf("% x", out[:24])
	}
	o := DefaultOptions()
	o.MaskCoder = MaskMH
	if out = Encode(img, o); out[12] != 0x01 {
		t.Fatalf("MH mask coder %#x", out[12])
	}
}

// TestRoundTrip codes text over a picture, in colour and grey, with each
// mask coder: the text comes back close (grey: exact), the picture too,
// the page is a fraction of its JPEG, and both masks give the same page.
func TestRoundTrip(t *testing.T) {
	for _, comps := range []int{3, 1} {
		img, text := page(comps, 1728, 700, true)
		var first []byte
		for _, coder := range []int{MaskJBIG, MaskMH} {
			o := DefaultOptions()
			o.MaskCoder = coder
			out := Encode(img, o)
			d, r := Decode(out, 10000, false, nil)
			if r != 0 || d.Width != img.Width || d.Height != img.Height || d.Comps != comps || d.DPI != 200 {
				t.Fatalf("r %d, %+v", r, d)
			}
			var tt, ot, p, op []byte
			for i, x := range text {
				for c := range comps {
					if x != 0 {
						tt, ot = append(tt, d.Pix[i*comps+c]), append(ot, img.Pix[i*comps+c])
					} else {
						p, op = append(p, d.Pix[i*comps+c]), append(op, img.Pix[i*comps+c])
					}
				}
			}
			qt, qp, js := psnr(ot, tt), psnr(op, p), jpegSize(img)
			t.Logf("%d components, mask %d: %d octets (JPEG %d), text %.1f dB, the rest %.1f dB", comps, coder, len(out), js, qt, qp)
			minT := 30.0
			if comps == 1 {
				minT = 45
			}
			f := 2
			if coder == MaskJBIG {
				f = 4
			}
			if qt < minT || qp < 40 || len(out)*f >= js {
				t.Fatal("quality or size")
			}
			if first == nil {
				first = d.Pix
			} else if !bytes.Equal(first, d.Pix) {
				t.Fatal("the masks give other pages")
			}
		}
	}
}

// TestStripes codes black text on white (its stripes the mask alone,
// exact and small), a picture without text (the background alone at full
// resolution) and a white page.
func TestStripes(t *testing.T) {
	img, text := textOnWhite(512, true)
	out := Encode(img, DefaultOptions())
	d, r := Decode(out, 10000, false, nil)
	if r != 0 || d.Comps != 1 {
		t.Fatalf("r %d comps %d", r, d.Comps)
	}
	for i, x := range text {
		if d.Pix[i] != 255*(1-x) {
			t.Fatalf("pel %d", i)
		}
	}
	if len(out) >= 20000 {
		t.Fatalf("%d octets", len(out))
	}
	for _, typ := range sostTypes(out) {
		if typ != 0x02 {
			t.Fatalf("SOSt type %#x", typ)
		}
	}
	pic := pictureNoText(1728, 300)
	if Worth(pic) {
		t.Fatal("a picture is worth MRC")
	}
	out = Encode(pic, DefaultOptions())
	if d, r = Decode(out, 10000, false, nil); r != 0 || psnr(pic.Pix, d.Pix) <= 38 {
		t.Fatalf("picture: r %d", r)
	}
	for _, typ := range sostTypes(out) {
		if typ != 0x01 {
			t.Fatalf("SOSt type %#x", typ)
		}
	}
	blank := &Image{Width: 64, Height: 10, Comps: 1, DPI: 200, Pix: bytes.Repeat([]byte{255}, 640)}
	if Worth(blank) {
		t.Fatal("a white page is worth MRC")
	}
	out = Encode(blank, DefaultOptions())
	if d, r = Decode(out, 10000, false, nil); r != 0 || !bytes.Equal(d.Pix, blank.Pix) {
		t.Fatalf("white page: r %d", r)
	}
}

// TestSOPCodersOfLayersNotCoded checks that the SOP gives 0 for the
// coder of a layer that no stripe codes (T.44 9.2.1).
func TestSOPCodersOfLayersNotCoded(t *testing.T) {
	img, _ := textOnWhite(512, true)
	out := Encode(img, DefaultOptions())
	if out[12] != MaskJBIG || out[13] != 0 {
		t.Fatalf("text: % x", out[12:14])
	}
	out = Encode(pictureNoText(1728, 300), DefaultOptions())
	if out[12] != 0 || out[13] != ImageJPEG {
		t.Fatalf("picture: % x", out[12:14])
	}
	if d, r := Decode(out, 10000, false, nil); r != 0 || d.Height != 300 {
		t.Fatalf("r %d", r)
	}
}

// TestOptionalLength writes each APP13 segment with the 4-octet
// optional length (a 2-octet length of 0, T.44 9.2): the page is the
// same. A length of 1 to 5 is reserved.
func TestOptionalLength(t *testing.T) {
	img, _ := page(3, 400, 200, true)
	out := Encode(img, DefaultOptions())
	want, _ := Decode(out, 10000, false, nil)
	b := slices.Clone(out[:2])
	pos := 2
	for pos+4 <= len(out) && out[pos] == 0xff && out[pos+1] == 0xed {
		sl := int(out[pos+2])<<8 | int(out[pos+3])
		rest := sl - 2 - 4
		seg := append([]byte{0xff, 0xed, 0, 0}, out[pos+4:pos+8]...)
		seg = put32(seg, uint32(2+4+4+rest))
		b = append(b, append(seg, out[pos+8:pos+8+rest]...)...)
		pos += 2 + sl
		next := pos
		for next+1 < len(out) && !(out[next] == 0xff && out[next+1] == 0xed && next+8 <= len(out) && string(out[next+4:next+7]) == "MRC") {
			next++
		}
		if next+1 >= len(out) {
			next = len(out)
		}
		b = append(b, out[pos:next]...)
		pos = next
	}
	if pos != len(out) || len(b) <= len(out) {
		t.Fatal("segments")
	}
	if d, r := Decode(b, 10000, false, nil); r != 0 || d.Height != want.Height || !bytes.Equal(d.Pix, want.Pix) {
		t.Fatalf("long lengths: r %d", r)
	}
	r := slices.Clone(out)
	r[5] = 5
	if _, res := Decode(r, 10000, false, nil); res != -1 {
		t.Fatal("a reserved length decodes")
	}
}

// TestMode2 checks mode 2: the SOP tells version 0 and mode 2
// (A.9.2.1), each stripe has an SLC and EOH for each layer (the main
// mask first, then the background and the foreground), and the page
// decodes to the same pels as in mode 1.
func TestMode2(t *testing.T) {
	for _, comps := range []int{3, 1} {
		img, _ := page(comps, 1728, 600, true)
		o2 := DefaultOptions()
		o2.Mode = 2
		b1, b2 := Encode(img, DefaultOptions()), Encode(img, o2)
		if b2[10] != 0 || b2[11] != 2 || b2[12] != MaskJBIG || b2[13] != ImageJPEG {
			t.Fatalf("SOP % x", b2[:14])
		}
		n := slcNumbers(b2)
		for i := 0; i < len(n); i += 3 {
			if !slices.Equal(n[i:i+3], []int{2, 1, 3}) {
				t.Fatalf("layers %v", n)
			}
		}
		d1, _ := Decode(b1, 10000, false, nil)
		d2, r := Decode(b2, 10000, false, nil)
		if r != 0 || d2.Height != d1.Height || d2.Comps != d1.Comps || !bytes.Equal(d2.Pix, d1.Pix) {
			t.Fatal("mode 2 differs from mode 1")
		}
		if len(b2) >= len(b1)+3*150 {
			t.Fatalf("mode 1 %d octets, mode 2 %d", len(b1), len(b2))
		}
	}
	// a picture without text: a virtual main mask gives the height,
	// the background has the pels
	pic := pictureNoText(400, 100)
	o2 := DefaultOptions()
	o2.Mode = 2
	b := Encode(pic, o2)
	if !slices.Equal(slcNumbers(b), []int{2, 1}) {
		t.Fatalf("layers %v", slcNumbers(b))
	}
	if d, r := Decode(b, 10000, false, nil); r != 0 || d.Height != 100 || psnr(pic.Pix, d.Pix) <= 38 {
		t.Fatalf("r %d", r)
	}
}

// TestMode3TextColours checks mode 3: black and dark red text on white
// has a mask and a colour for each colour, and no foreground JPEG. The
// text comes back exact, and the page is smaller than in mode 1.
func TestMode3TextColours(t *testing.T) {
	img, text := textOnWhite(512, false)
	o3 := DefaultOptions()
	o3.Mode = 3
	b1, b3 := Encode(img, DefaultOptions()), Encode(img, o3)
	if n := slcNumbers(b3); b3[11] != 3 || !slices.Equal(n[:5], []int{2, 1, 3, 4, 5}) {
		t.Fatalf("mode %d, layers %v", b3[11], n)
	}
	d1, _ := Decode(b1, 10000, false, nil)
	d3, r := Decode(b3, 10000, false, nil)
	if r != 0 || d3.Comps != 3 || d3.Height != 512 {
		t.Fatalf("r %d", r)
	}
	// (the red through CIELAB octets and back)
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
			if d := int(d3.Pix[i*3+c]) - want; d > 2 || d < -2 {
				bad++
			}
		}
	}
	var t1, t3, ot []byte
	for i, x := range text {
		if x != 0 {
			t1, t3, ot = append(t1, d1.Pix[i*3:i*3+3]...), append(t3, d3.Pix[i*3:i*3+3]...), append(ot, img.Pix[i*3:i*3+3]...)
		}
	}
	if bad != 0 || psnr(ot, t3) <= psnr(ot, t1)+5 || len(b3)*2 >= len(b1) {
		t.Fatalf("%d bad, mode 1 %d octets %.1f dB, mode 3 %d %.1f dB", bad, len(b1), psnr(ot, t1), len(b3), psnr(ot, t3))
	}
	// one colour only (grey text): as mode 2
	g, _ := page(1, 1728, 300, false)
	if n := slcNumbers(Encode(g, o3)); !slices.Equal(n[:3], []int{2, 1, 3}) || slices.Contains(n, 4) {
		t.Fatalf("grey layers %v", n)
	}
}

// TestMrcBw checks MRCbw (T.4 H.5.5) in modes 1 to 3: the mask alone, no
// image coders, each pel darker than the middle grey black and the
// others white, exact; and a colour page read as MRCbw.
func TestMrcBw(t *testing.T) {
	img, text := page(1, 1728, 300, true)
	for mode := 1; mode <= 3; mode++ {
		o := DefaultOptions()
		o.BW, o.Mode, o.Stripe = true, mode, 128
		out := Encode(img, o)
		if out[13] != 0 || out[12] == 0 {
			t.Fatalf("mode %d: coders % x", mode, out[12:14])
		}
		if n := slcNumbers(out); mode >= 2 && !slices.Equal(n, []int{2, 2, 2}) {
			t.Fatalf("mode %d: layers %v", mode, n)
		}
		for _, bw := range []bool{false, true} {
			d, r := Decode(out, 10000, bw, nil)
			if r != 0 || d.Comps != 1 || d.Height != img.Height {
				t.Fatalf("mode %d: r %d", mode, r)
			}
			for i, v := range img.Pix {
				if d.Pix[i] != 255*b2u(v >= 128) {
					t.Fatalf("mode %d: pel %d", mode, i)
				}
			}
		}
	}
	c, _ := page(3, 1728, 300, true)
	for _, mode := range []int{1, 2} {
		o := DefaultOptions()
		o.Mode = mode
		d, r := Decode(Encode(c, o), 10000, true, nil)
		if r != 0 || d.Comps != 1 {
			t.Fatalf("mode %d: r %d", mode, r)
		}
		black, wrong := 0, 0
		for i, v := range d.Pix {
			if v != 0 && v != 255 {
				t.Fatalf("pel %d is %d", i, v)
			}
			if v == 0 {
				black++
			}
			if (v == 0) != (text[i] != 0) {
				wrong++
			}
		}
		if black <= 1000 || wrong >= black/20 {
			t.Fatalf("mode %d: %d black, %d wrong", mode, black, wrong)
		}
	}
}

// TestYCC checks the image layers in YCC: in each mode the SOP and the
// SLCs give the YCC coders only, and the page comes back as close as in
// CIELAB. Mode 1 with no coded image layer is in CIELAB.
func TestYCC(t *testing.T) {
	for _, comps := range []int{3, 1} {
		img, _ := page(comps, 1728, 512, true)
		for mode := 1; mode <= 3; mode++ {
			lab, ycc := DefaultOptions(), DefaultOptions()
			lab.Mode, ycc.Mode, ycc.YCC = mode, mode, true
			bl, by := Encode(img, lab), Encode(img, ycc)
			if by[13]&0x07 != 0 || by[13]&ImageJPEGYCC == 0 || (mode >= 2 && slcCoder(by, 1) != 3) {
				t.Fatalf("mode %d: image coders %#x", mode, by[13])
			}
			dl, _ := Decode(bl, 10000, false, nil)
			dy, r := Decode(by, 10000, false, nil)
			if r != 0 || dy.Comps != comps || dy.Height != img.Height {
				t.Fatalf("mode %d: r %d", mode, r)
			}
			ql, qy := psnr(img.Pix, dl.Pix), psnr(img.Pix, dy.Pix)
			if qy <= 30 || qy <= ql-3 {
				t.Fatalf("mode %d: CIELAB %.1f dB, YCC %.1f dB", mode, ql, qy)
			}
		}
	}
	g, _ := page(1, 1728, 300, false)
	ycc := DefaultOptions()
	ycc.YCC = true
	if by := Encode(g, ycc); by[13] != 0 || !bytes.Equal(by, Encode(g, DefaultOptions())) {
		t.Fatal("mode 1 without image layers is not in CIELAB")
	}
}

// TestOtherGamuts codes the image layers in a CIELAB gamut and
// illuminant that are not the default: the OMSgl and OMSi segments tell
// them, and the page comes back as close as in the default CIELAB.
func TestOtherGamuts(t *testing.T) {
	img, _ := page(3, 1728, 300, true)
	o := DefaultOptions()
	o.Gamut = t42.Gamut{Offset: [3]int{0, 128, 128}, Range: [3]int{100, 220, 220}}
	o.Illuminant = t42.D65
	b := Encode(img, o)
	if !bytes.Contains(b, []byte("MRC\x0a")) || !bytes.Contains(b, []byte("MRC\x0b")) {
		t.Fatal("no OMSgl or OMSi")
	}
	dd, _ := Decode(Encode(img, DefaultOptions()), 10000, false, nil)
	d, r := Decode(b, 10000, false, nil)
	if r != 0 || psnr(img.Pix, d.Pix) <= psnr(img.Pix, dd.Pix)-3 {
		t.Fatalf("r %d: %.1f dB, default %.1f dB", r, psnr(img.Pix, d.Pix), psnr(img.Pix, dd.Pix))
	}
}

// TestDamaged decodes damaged pages of each mode: cut short (the stripes
// so far), changed at random. Never more than maxRows, and nothing
// breaks.
func TestDamaged(t *testing.T) {
	img, _ := page(3, 400, 300, true)
	rnd := rand.New(rand.NewPCG(5, 5))
	for mode := 1; mode <= 3; mode++ {
		o := DefaultOptions()
		o.Mode, o.Stripe = mode, 64
		out := Encode(img, o)
		for n := 0; n < len(out); n += 1 + len(out)/97 {
			if d, r := Decode(out[:n], 10000, false, nil); r == 0 && n < len(out)-4 {
				t.Fatalf("mode %d: %d octets whole", mode, n)
			} else if d != nil && d.Height > img.Height {
				t.Fatalf("mode %d: %d rows", mode, d.Height)
			}
		}
		for range 300 {
			b := slices.Clone(out)
			for range 1 + rnd.IntN(4) {
				b[rnd.IntN(len(b))] = byte(rnd.Uint32())
			}
			if d, _ := Decode(b, 150, false, nil); d != nil && d.Height > 150 {
				t.Fatalf("mode %d: %d rows", mode, d.Height)
			}
		}
	}
}

// FuzzDecode gives any octets to the decoder.
func FuzzDecode(f *testing.F) {
	img, _ := page(3, 64, 64, true)
	for mode := 1; mode <= 3; mode++ {
		o := DefaultOptions()
		o.Mode, o.Stripe = mode, 16
		f.Add(Encode(img, o))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if d, _ := Decode(b, 200, false, nil); d != nil && d.Height > 200 {
			t.Fatal("too many rows")
		}
	})
}

// BenchmarkEncode measures the coding of an A4 colour page of text over a
// picture in mode 1.
func BenchmarkEncode(b *testing.B) {
	img, _ := page(3, 1728, 2200, true)
	for b.Loop() {
		Encode(img, DefaultOptions())
	}
}

// BenchmarkDecode measures the decoding of that page.
func BenchmarkDecode(b *testing.B) {
	img, _ := page(3, 1728, 2200, true)
	out := Encode(img, DefaultOptions())
	for b.Loop() {
		Decode(out, 10000, false, nil)
	}
}
