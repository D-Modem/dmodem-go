// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t42

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// picture returns a test picture of 8-bit samples: smooth gradients, a
// few sharp edges, some noise.
func picture(w, h, comps int, seed uint64) *Image {
	rng := rand.New(rand.NewPCG(seed, 3))
	img := &Image{Width: w, Height: h, Comps: comps, Colour: DefaultColour(), Pix: make([]uint16, w*h*comps)}
	for y := range h {
		for x := range w {
			for c := range comps {
				v := 128 + 80*math.Sin(float64(x+3*c)/23)*math.Cos(float64(y)/31+float64(c))
				if (x/40+y/40)%5 == 0 {
					v = 220
					if c == 1 {
						v = 40
					}
				}
				v += float64(rng.IntN(5) - 2)
				img.Pix[(y*w+x)*comps+c] = uint16(clamp(int(v), 0, 255))
			}
		}
	}
	return img
}

// picture12 returns the picture of 12-bit samples: the samples times 16,
// with a pattern in the 4 low bits that 8-bit samples cannot hold.
func picture12(w, h, comps int, seed uint64) *Image {
	img := picture(w, h, comps, seed)
	img.Colour.Bits = 12
	for i := range img.Pix {
		img.Pix[i] = img.Pix[i]*16 + uint16((i/3/7)%16)
	}
	return img
}

// psnr returns the peak signal to noise ratio between two images of one
// size, in dB.
func psnr(a, b *Image) float64 {
	e := 0.0
	for i := range a.Pix {
		d := float64(a.Pix[i]) - float64(b.Pix[i])
		e += d * d
	}
	e /= float64(len(a.Pix))
	if e == 0 {
		return 99
	}
	top := float64(int(1)<<a.Colour.Bits - 1)
	return 10 * math.Log10(top*top/e)
}

// g3fax returns the offset of the first APP1 segment that starts
// "G3FAX" and the octet id, or 0.
func g3fax(j []byte, id byte) int {
	p := 2
	for p+11 < len(j) && j[p] == 0xff && j[p+1] != 0xda {
		if j[p+1] == 0xe1 && bytes.Equal(j[p+4:p+9], []byte("G3FAX")) && j[p+9] == id {
			return p
		}
		p += 2 + (int(j[p+2])<<8 | int(j[p+3]))
	}
	return 0
}

// markers returns the markers of a stream in order, up to the scan.
func markers(j []byte) []int {
	m := []int{int(j[1])}
	p := 2
	for p+3 < len(j) && j[p] == 0xff {
		m = append(m, int(j[p+1]))
		if j[p+1] == 0xda {
			break
		}
		p += 2 + (int(j[p+2])<<8 | int(j[p+3]))
	}
	return m
}

// segment returns the offset of the first segment with marker m.
func segment(j []byte, m byte) int {
	p := 2
	for j[p+1] != m {
		p += 2 + (int(j[p+2])<<8 | int(j[p+3]))
	}
	return p
}

// roundTrip codes and decodes an image and checks that it is whole, of
// its size, and close.
//
//   - minPSNR: the least PSNR in dB.
func roundTrip(t *testing.T, img *Image, opt Options, minPSNR float64) *Image {
	t.Helper()
	j := Encode(img, opt)
	d, _, r := Decode(j, 10000)
	if r != 0 || d.Width != img.Width || d.Height != img.Height || d.Comps != img.Comps || d.DPI != opt.DPI {
		t.Fatalf("%dx%d: result %d, %dx%dx%d dpi %d", img.Width, img.Height, r, d.Width, d.Height, d.Comps, d.DPI)
	}
	if p := psnr(img, d); p <= minPSNR {
		t.Errorf("%dx%d q%d: PSNR %.1f", img.Width, img.Height, opt.Quality, p)
	}
	return d
}

// TestDataStructure checks T.4 E.6.2: SOI, the G3FAX APP1 (1994, 200
// dpi), DQT, DHT, SOF0, SOS; each Huffman table a whole code of the
// symbols of T.81.
func TestDataStructure(t *testing.T) {
	j := Encode(picture(64, 32, 3, 1), DefaultOptions())
	if m := markers(j); !slices.Equal(m, []int{0xd8, 0xe1, 0xdb, 0xc4, 0xc0, 0xda}) {
		t.Errorf("markers % x", m)
	}
	app1 := []byte{0xff, 0xd8, 0xff, 0xe1, 0x00, 0x0c, 'G', '3', 'F', 'A', 'X', 0x00, 0x07, 0xca, 0x00, 0xc8}
	if !bytes.HasPrefix(j, app1) || !bytes.HasSuffix(j, []byte{0xff, 0xd9}) {
		t.Error("no APP1 or no EOI")
	}
	p := segment(j, 0xc4)
	end := p + 2 + (int(j[p+2])<<8 | int(j[p+3]))
	p += 4
	tables := 0
	for p < end {
		tc, n, kraft := j[p]>>4, 0, 0.0
		for i := range 16 {
			n += int(j[p+1+i])
			kraft += float64(j[p+1+i]) / math.Pow(2, float64(i+1))
		}
		vals := map[byte]bool{}
		for _, v := range j[p+17 : p+17+n] {
			vals[v] = true
		}
		if kraft >= 1 || len(vals) != n {
			t.Errorf("table %d: Kraft %f, %d values of %d", tables, kraft, len(vals), n)
		}
		if tc != 0 {
			ok := n == 162 && vals[0] && vals[0xf0]
			for r := range 16 {
				for s := 1; s <= 10; s++ {
					ok = ok && vals[byte(r<<4|s)]
				}
			}
			if !ok {
				t.Errorf("AC table %d", tables)
			}
		} else if n != 12 {
			t.Errorf("DC table of %d", n)
		}
		p += 17 + n
		tables++
	}
	if tables != 4 {
		t.Errorf("%d tables", tables)
	}
}

// TestRoundTrip checks that grey and colour pictures, of sizes not a
// whole number of MCUs, come back with little loss; more with higher
// quality.
func TestRoundTrip(t *testing.T) {
	opt := DefaultOptions()
	roundTrip(t, picture(1728, 40, 1, 2), opt, 32)
	roundTrip(t, picture(101, 37, 1, 3), opt, 32)
	roundTrip(t, picture(203, 77, 3, 4), opt, 28)
	opt.Subsample = false
	roundTrip(t, picture(203, 77, 3, 5), opt, 30)
	opt.Quality = 98
	roundTrip(t, picture(203, 77, 3, 6), opt, 40)
	opt.DPI = 0
	roundTrip(t, picture(9, 9, 1, 7), opt, 40)
}

// TestRestartsAndDNL checks DRI with RSTn, and DNL for the line count:
// the same pels as without.
func TestRestartsAndDNL(t *testing.T) {
	img := picture(333, 70, 3, 8)
	opt := DefaultOptions()
	plain := roundTrip(t, img, opt, 28)
	opt.Restart, opt.DNL = 3, true
	if other := roundTrip(t, img, opt, 28); !slices.Equal(plain.Pix, other.Pix) {
		t.Error("restarts and DNL change the pels")
	}
	opt.Restart = 0
	img = picture(100, 50, 1, 9)
	roundTrip(t, img, opt, 30)
	j := Encode(img, opt)
	if j[len(j)-8] != 0xff || j[len(j)-7] != 0xdc {
		t.Error("no DNL before EOI")
	}
}

// TestDamaged checks a JPEG cut short (the lines so far), capped,
// broken, and no JPEG at all.
func TestDamaged(t *testing.T) {
	j := Encode(picture(400, 300, 3, 10), DefaultOptions())
	if d, _, r := Decode(j[:len(j)/2], 10000); r != 1 || d.Height == 0 || d.Height >= 300 {
		t.Errorf("cut: %d, %d lines", r, d.Height)
	}
	if d, _, r := Decode(j, 100); r != 0 || d.Height != 100 {
		t.Errorf("cap: %d, %d lines", r, d.Height)
	}
	if _, _, r := Decode([]byte{1, 2, 3, 4, 5, 6}, 10000); r != -1 {
		t.Error("no JPEG taken")
	}
	rng := rand.New(rand.NewPCG(11, 11))
	for range 40 {
		k := slices.Clone(j)
		for range 20 {
			k[600+rng.IntN(len(k)-600)] = byte(rng.Uint32())
		}
		if _, _, r := Decode(k, 10000); r < -1 || r > 1 {
			t.Fatal(r)
		}
		k = slices.Clone(j[:400])
		for range 3000 {
			k = append(k, byte(rng.Uint32()))
		}
		if _, _, r := Decode(k, 10000); r < -1 || r > 1 {
			t.Fatal(r)
		}
	}
}

// absDiff returns |a - b|.
func absDiff[T byte | uint16](a, b T) int { return max(int(a)-int(b), int(b)-int(a)) }

// near fails the test when v is further than tol from want.
func near(t *testing.T, what string, v, want, tol float64) {
	t.Helper()
	if math.Abs(v-want) > tol {
		t.Errorf("%s: %g, want %g", what, v, want)
	}
}

// TestCielab checks T.4 E.6.4: white is L 255, a 128, b 96; black L 0;
// colours come back within a few levels; grey levels likewise.
func TestCielab(t *testing.T) {
	lab := make([]byte, 6)
	RGBToLab([]byte{255, 255, 255, 0, 0, 0}, lab)
	if !bytes.Equal(lab, []byte{255, 128, 96, 0, 128, 96}) {
		t.Errorf("white and black % x", lab)
	}
	// pure red: L* about 54, a* 81, b* 70 (D50)
	RGBToLab([]byte{255, 0, 0}, lab)
	near(t, "L*", float64(lab[0]), 54.3*255/100, 2)
	near(t, "a*", float64(lab[1]), 80.8*255/170+128, 2)
	near(t, "b*", float64(lab[2]), 69.9*255/200+96, 2)

	rng := rand.New(rand.NewPCG(12, 12))
	worst := 0
	rgb, back := make([]byte, 3), make([]byte, 3)
	for range 2000 {
		// (within the default gamut: b* from -75 clips saturated
		// blues)
		base := 70 + rng.IntN(120)
		for k := range 3 {
			rgb[k] = byte(base - 30 + rng.IntN(61))
		}
		RGBToLab(rgb, lab)
		LabToRGB(lab, back)
		for k := range 3 {
			worst = max(worst, absDiff(rgb[k], back[k]))
		}
	}
	if worst > 4 {
		t.Errorf("worst %d", worst)
	}
	for g := range 256 {
		l, b := make([]byte, 1), make([]byte, 1)
		GreyToL([]byte{byte(g)}, l)
		LToGrey(l, b)
		tol := 2
		if g < 16 {
			tol = 3
		}
		if absDiff(byte(g), b[0]) > tol {
			t.Errorf("grey %d: %d", g, b[0])
		}
	}
}

// TestTwelveBit checks T.4 E.5 and T.30 bit 71: 12-bit samples in an
// extended (SOF1, P 12) frame, its Huffman tables made for the image;
// they come back with the low bits that 8 bits lose.
func TestTwelveBit(t *testing.T) {
	for _, comps := range []int{1, 3} {
		img := picture12(203, 77, comps, 20)
		opt := Options{Quality: 100, DPI: 200}
		j := Encode(img, opt)
		m := markers(j)
		if m[len(m)-1] != 0xda || m[len(m)-2] != 0xc1 || j[segment(j, 0xc1)+4] != 12 {
			t.Fatalf("markers % x", m)
		}
		d, _, r := Decode(j, 10000)
		if r != 0 || d.Colour.Bits != 12 || len(d.Pix) != len(img.Pix) {
			t.Fatalf("%d comps: %d", comps, r)
		}
		worst := 0
		for i := range d.Pix {
			worst = max(worst, absDiff(d.Pix[i], img.Pix[i]))
		}
		if worst >= 16 || psnr(img, d) <= 60 {
			t.Errorf("%d comps: worst %d, PSNR %.1f", comps, worst, psnr(img, d))
		}
		// the default quality, 4:1:1, restarts and DNL
		opt = Options{Quality: 75, Subsample: true, DPI: 200, Restart: 2, DNL: true}
		d, _, r = Decode(Encode(img, opt), 10000)
		if r != 0 || d.Height != img.Height || psnr(img, d) <= 30 {
			t.Errorf("%d comps: %d, PSNR %.1f", comps, r, psnr(img, d))
		}
	}

	// a flat and a black 12-bit picture: the tables of few symbols
	for _, v := range []uint16{4095, 0} {
		flat := &Image{Width: 16, Height: 16, Comps: 1, Colour: Colour{Bits: 12}, Pix: make([]uint16, 256)}
		for i := range flat.Pix {
			flat.Pix[i] = v
		}
		if d, _, r := Decode(Encode(flat, DefaultOptions()), 10000); r != 0 || !slices.Equal(d.Pix, flat.Pix) {
			t.Errorf("flat %d: %d", v, r)
		}
	}

	// no 12 bits in a baseline frame; no 10 bits; too few samples
	img := picture12(32, 16, 1, 21)
	j := Encode(img, DefaultOptions())
	j[segment(j, 0xc1)+1] = 0xc0
	if _, _, r := Decode(j, 10000); r != -1 {
		t.Error("12 bits in SOF0 taken")
	}
	img.Colour.Bits = 10
	if Encode(img, DefaultOptions()) != nil {
		t.Error("10 bits coded")
	}
	img.Colour.Bits = 12
	img.Pix = img.Pix[:10]
	if Encode(img, DefaultOptions()) != nil {
		t.Error("too few samples coded")
	}
}

// TestG3FAXSegments checks T.4 E.6.6 and E.6.7: G3FAX1 and G3FAX2 as
// the examples give them, for the defaults only when asked; read back
// by the decoder.
func TestG3FAXSegments(t *testing.T) {
	img := picture(32, 16, 3, 22)
	j := Encode(img, DefaultOptions())
	if g3fax(j, 1) != 0 || g3fax(j, 2) != 0 {
		t.Error("G3FAX1 or G3FAX2 for the defaults")
	}
	opt := DefaultOptions()
	opt.ColourInfo = true
	j = Encode(img, opt)
	gamut := []byte{0xff, 0xe1, 0x00, 0x14, 'G', '3', 'F', 'A', 'X', 0x01, 0x00, 0x00,
		0x00, 0x64, 0x00, 0x80, 0x00, 0xaa, 0x00, 0x60, 0x00, 0xc8}
	d50 := []byte{0xff, 0xe1, 0x00, 0x0c, 'G', '3', 'F', 'A', 'X', 0x02, 0x00, 0x44, 0x35, 0x30}
	if p := g3fax(j, 1); p == 0 || !bytes.HasPrefix(j[p:], gamut) {
		t.Error("G3FAX1")
	}
	if p := g3fax(j, 2); p == 0 || !bytes.HasPrefix(j[p:], d50) {
		t.Error("G3FAX2")
	}
	if g3fax(j, 0) != 2 {
		t.Error("G3FAX not directly after SOI")
	}

	// the optional gamut of T.42 6.2.1.3 and a 7500 K illuminant
	img.Colour.Gamut.Offset[2] = 128
	img.Colour.Gamut.Range[1], img.Colour.Gamut.Range[2] = 255, 255
	img.Colour.Illuminant = CT(7500)
	j = Encode(img, DefaultOptions())
	ct := []byte{0xff, 0xe1, 0x00, 0x0c, 'G', '3', 'F', 'A', 'X', 0x02, 0x43, 0x54, 0x1d, 0x4c}
	if p := g3fax(j, 2); p == 0 || !bytes.HasPrefix(j[p:], ct) {
		t.Error("G3FAX2 7500 K")
	}
	d, _, r := Decode(j, 10000)
	if r != 0 || d.Colour.Gamut != img.Colour.Gamut || d.Colour.Illuminant != CT(7500) || d.DPI != 200 {
		t.Errorf("decoded %+v", d.Colour)
	}

	// no segments: the defaults
	d, _, r = Decode(Encode(picture(16, 16, 1, 23), DefaultOptions()), 10000)
	if r != 0 || d.Colour != DefaultColour() {
		t.Errorf("defaults %+v", d.Colour)
	}

	// YCC: no G3FAX1 or G3FAX2 (T.4 Annex I has none)
	img.Colour.Space = YCC
	j = Encode(img, opt)
	if g3fax(j, 1) != 0 || g3fax(j, 2) != 0 {
		t.Error("G3FAX1 or G3FAX2 for YCC")
	}
}

// TestCielab12 checks T.42 6.2.1.3 and T.4 E.6.4: 12-bit white 4095,
// 2048, 1536; black 0; red as in 8 bits, 16 times finer; the 8-bit
// default the same as RGBToLab.
func TestCielab12(t *testing.T) {
	c := DefaultColour()
	c.Bits = 12
	lab := make([]uint16, 9)
	if !FromRGB(&c, []byte{255, 255, 255, 0, 0, 0, 255, 0, 0}, lab) {
		t.Fatal("FromRGB")
	}
	if !slices.Equal(lab[:6], []uint16{4095, 2048, 1536, 0, 2048, 1536}) {
		t.Errorf("white and black %v", lab[:6])
	}
	near(t, "L*", float64(lab[6]), 54.29*4095/100, 4)
	near(t, "a*", float64(lab[7]), 80.80*4095/170+2048, 6)
	near(t, "b*", float64(lab[8]), 69.89*4095/200+1536, 6)

	rng := rand.New(rand.NewPCG(24, 24))
	c8 := DefaultColour()
	px, o8, back := make([]byte, 3), make([]byte, 3), make([]byte, 3)
	o16 := make([]uint16, 3)
	for range 500 {
		for k := range px {
			px[k] = byte(rng.Uint32())
		}
		RGBToLab(px, o8)
		FromRGB(&c8, px, o16)
		for k := range 3 {
			if absDiff(uint16(o8[k]), o16[k]) > 1 {
				t.Fatalf("%v: %v and %v", px, o8, o16)
			}
		}
	}
	// 12 bits come back closer than 8 bits
	worst8, worst12 := 0, 0
	for range 2000 {
		base := 70 + rng.IntN(120)
		for k := range 3 {
			px[k] = byte(base - 30 + rng.IntN(61))
		}
		FromRGB(&c, px, o16)
		ToRGB(&c, o16, back)
		for k := range 3 {
			worst12 = max(worst12, absDiff(px[k], back[k]))
		}
		FromRGB(&c8, px, o16)
		ToRGB(&c8, o16, back)
		for k := range 3 {
			worst8 = max(worst8, absDiff(px[k], back[k]))
		}
	}
	if worst12 > 1 || worst12 >= worst8 {
		t.Errorf("worst %d at 12 bits, %d at 8", worst12, worst8)
	}
	for g := range 256 {
		l, b := make([]uint16, 1), make([]byte, 1)
		FromGrey(&c, []byte{byte(g)}, l)
		ToGrey(&c, l, b)
		if absDiff(byte(g), b[0]) > 1 {
			t.Errorf("grey %d: %d", g, b[0])
		}
	}
}

// TestOptionalGamut checks the optional gamut of T.42 6.2.1.3 (a* and
// b* -128 to 127, offsets 128): the a* and b* of red in it; saturated
// blue, which the default clips, comes back.
func TestOptionalGamut(t *testing.T) {
	c := DefaultColour()
	c.Gamut.Offset[2] = 128
	c.Gamut.Range[1], c.Gamut.Range[2] = 255, 255
	s := make([]uint16, 3)
	FromRGB(&c, []byte{255, 0, 0}, s)
	near(t, "a*", float64(s[1]), 80.80+128, 1.5)
	near(t, "b*", float64(s[2]), 69.89+128, 1.5)
	blue := []byte{0, 0, 255}
	back, backDef := make([]byte, 3), make([]byte, 3)
	FromRGB(&c, blue, s)
	ToRGB(&c, s, back)
	def := DefaultColour()
	FromRGB(&def, blue, s)
	if s[2] != 0 {
		t.Error("the default does not clip b* -107")
	}
	ToRGB(&def, s, backDef)
	e, eDef := 0, 0
	for k := range 3 {
		e, eDef = max(e, absDiff(back[k], blue[k])), max(eDef, absDiff(backDef[k], blue[k]))
	}
	if e > 3 || eDef <= 20 {
		t.Errorf("blue: %d, %d with the default", e, eDef)
	}
	c.Gamut.Range[0] = 0
	if FromRGB(&c, []byte{255, 0, 0}, s) {
		t.Error("a range of 0 taken")
	}
}

// TestIlluminants checks T.4 E.6.7: the white points of the
// illuminants; sRGB red in CIELAB D65 (L* 53.24, a* 80.09, b* 67.20);
// white neutral under each illuminant.
func TestIlluminants(t *testing.T) {
	w, ok := White(D65)
	if !ok || w[0] != 0.95045 || w[2] != 1.08892 {
		t.Errorf("D65 %v", w)
	}
	w, _ = White(SA)
	near(t, "A", w[0], 1.0985, 1e-4)
	// 6504 K on the daylight locus is D65
	w, _ = White(CT(6504))
	near(t, "6504 K X", w[0], 0.9505, 2e-3)
	near(t, "6504 K Z", w[2], 1.0889, 4e-3)
	// 2856 K (Planckian) is illuminant A
	w, _ = White(CT(2856))
	near(t, "2856 K X", w[0], 1.0985, 4e-3)
	near(t, "2856 K Z", w[2], 0.3558, 4e-3)
	if _, ok := White(CT(1000)); ok {
		t.Error("1000 K taken")
	}
	if _, ok := White(0x12345678); ok {
		t.Error("unknown code taken")
	}

	c := DefaultColour()
	c.Bits, c.Illuminant = 12, D65
	s := make([]uint16, 3)
	FromRGB(&c, []byte{255, 0, 0}, s)
	near(t, "L*", float64(s[0]), 53.24*4095/100, 4)
	near(t, "a*", float64(s[1]), 80.09*4095/170+2048, 6)
	near(t, "b*", float64(s[2]), 67.20*4095/200+1536, 6)
	for _, il := range []uint32{D50, D65, D75, SA, SC, F2, F7, F11, CT(5000)} {
		c.Illuminant = il
		if !FromRGB(&c, []byte{255, 255, 255}, s) {
			t.Fatalf("%x", il)
		}
		near(t, "white L*", float64(s[0]), 4095, 2)
		near(t, "white a*", float64(s[1]), 2048, 2)
		near(t, "white b*", float64(s[2]), 1536, 2)
		px, back := []byte{200, 120, 60}, make([]byte, 3)
		FromRGB(&c, px, s)
		ToRGB(&c, s, back)
		for k := range 3 {
			if absDiff(back[k], px[k]) > 1 {
				t.Errorf("%x: %v", il, back)
			}
		}
	}
	c.Illuminant = 0x12345678
	if FromRGB(&c, []byte{255, 0, 0}, s) {
		t.Error("unknown illuminant taken")
	}
}

// TestYCC checks T.42 6.2.2: ITU-YCC, 8-bit white 255, 128, 128; Y, Cb
// and Cr of red from III-7; 12 bits; back; grey as Y.
func TestYCC(t *testing.T) {
	c := Colour{Space: YCC, Bits: 8}
	s := make([]uint16, 9)
	FromRGB(&c, []byte{255, 255, 255, 0, 0, 0, 255, 0, 0}, s)
	if !slices.Equal(s, []uint16{255, 128, 128, 0, 128, 128, 76, 85, 255}) {
		t.Errorf("8 bits %v", s)
	}
	c.Bits = 12
	FromRGB(&c, []byte{255, 255, 255}, s)
	if !slices.Equal(s[:3], []uint16{4095, 2048, 2048}) {
		t.Errorf("12 bits %v", s[:3])
	}
	rng := rand.New(rand.NewPCG(25, 25))
	worst := 0
	px, back := make([]byte, 3), make([]byte, 3)
	for range 2000 {
		for k := range px {
			px[k] = byte(rng.Uint32())
		}
		FromRGB(&c, px, s)
		ToRGB(&c, s, back)
		for k := range 3 {
			worst = max(worst, absDiff(px[k], back[k]))
		}
	}
	if worst > 1 {
		t.Errorf("worst %d", worst)
	}
	c.Bits = 8
	for g := range 256 {
		y, b := make([]uint16, 1), make([]byte, 1)
		FromGrey(&c, []byte{byte(g)}, y)
		ToGrey(&c, y, b)
		if y[0] != uint16(g) || b[0] != byte(g) {
			t.Errorf("grey %d: Y %d, back %d", g, y[0], b[0])
		}
	}
}

// TestImageRoundTrip sends sRGB through ImageFromRGB, JPEG and
// ImageToRGB: 12-bit CIELAB in another gamut and illuminant, and 8-bit
// YCC.
func TestImageRoundTrip(t *testing.T) {
	rgb := picture(120, 64, 3, 26)
	pix := make([]byte, len(rgb.Pix))
	for i, v := range rgb.Pix {
		pix[i] = byte(v)
	}
	lab := DefaultColour()
	lab.Bits = 12
	lab.Gamut.Offset[2] = 128
	lab.Gamut.Range[1], lab.Gamut.Range[2] = 255, 255
	lab.Illuminant = D65
	for _, c := range []Colour{lab, {Space: YCC, Bits: 8, Gamut: DefaultGamut()}} {
		img := &Image{Width: 120, Height: 64, Comps: 3, Colour: c}
		if !ImageFromRGB(img, pix) {
			t.Fatal("ImageFromRGB")
		}
		d, _, r := Decode(Encode(img, Options{Quality: 95, DPI: 200}), 10000)
		if r != 0 || d.Colour.Bits != c.Bits || (c.Space != YCC && d.Colour.Gamut != c.Gamut) {
			t.Fatalf("decoded %d %+v", r, d.Colour)
		}
		d.Colour.Space = c.Space // (T.30 gives YCC, not the JPEG)
		out, ok := ImageToRGB(d)
		if !ok {
			t.Fatal("ImageToRGB")
		}
		back := &Image{Colour: DefaultColour(), Pix: make([]uint16, len(out))}
		for i, v := range out {
			back.Pix[i] = uint16(v)
		}
		if p := psnr(rgb, back); p <= 34 {
			t.Errorf("space %d: PSNR %.1f", c.Space, p)
		}
	}
}

// TestDefaultLab checks ToDefaultLab and FromDefaultLab: a gamut and an
// illuminant that are not the default, there and back, within one step;
// the colour that the sRGB conversions give (sRGB colours); a colour
// outside sRGB stays outside it; grey keeps its L*.
func TestDefaultLab(t *testing.T) {
	c := DefaultColour()
	c.Gamut.Offset[1], c.Gamut.Offset[2] = 128, 128
	c.Gamut.Range[1], c.Gamut.Range[2] = 220, 220
	c.Illuminant, c.Bits = F11, 12
	for _, p := range [][]byte{{200, 30, 30}, {30, 160, 30}, {40, 90, 200}, {128, 128, 128}} {
		lab, back, want := make([]byte, 3), make([]byte, 3), make([]byte, 3)
		v, v2 := make([]uint16, 3), make([]uint16, 3)
		RGBToLab(p, want)
		FromRGB(&c, p, v)
		if !ToDefaultLab(&c, v, 3, lab, 1) {
			t.Fatal("ToDefaultLab")
		}
		for k := range 3 {
			near(t, "lab", float64(lab[k]), float64(want[k]), 2)
		}
		FromDefaultLab(&c, lab, 3, v2, 1)
		ToDefaultLab(&c, v2, 3, back, 1)
		for k := range 3 {
			near(t, "back", float64(back[k]), float64(lab[k]), 1)
		}
	}
	// a saturated green that sRGB has not: a* far below that of sRGB
	d := DefaultColour()
	g := []uint16{150, 0, 150}
	lab, rgbo, lab2 := make([]byte, 3), make([]byte, 3), make([]byte, 3)
	ToDefaultLab(&d, g, 3, lab, 1)
	if lab[0] != 150 || lab[1] != 0 {
		t.Errorf("green % x", lab)
	}
	LabToRGB(lab, rgbo)
	RGBToLab(rgbo, lab2)
	if lab2[1] <= 10 {
		t.Errorf("green through sRGB % x", lab2)
	}
	// grey: one component, L* as it is
	ToDefaultLab(&c, []uint16{2000}, 1, lab, 1)
	if lab[0] != byte(math.RoundToEven(2000*100.0/4095*255/100)) || lab[1] != 0x80 || lab[2] != 0x60 {
		t.Errorf("grey % x", lab)
	}
	// YCC, and an illuminant that is not known
	y := Colour{Space: YCC, Bits: 8}
	u := DefaultColour()
	u.Illuminant = 0x12345678
	if ToDefaultLab(&y, g, 3, lab, 1) || ToDefaultLab(&u, g, 3, lab, 1) {
		t.Error("YCC or an unknown illuminant taken")
	}
}

// BenchmarkDecode times the decoding of an A4 colour page at 200 dpi.
func BenchmarkDecode(b *testing.B) {
	j := Encode(picture(1728, 2200, 3, 1), DefaultOptions())
	b.ReportAllocs()
	for b.Loop() {
		Decode(j, 10000)
	}
}

// BenchmarkEncode times the coding of an A4 colour page at 200 dpi.
func BenchmarkEncode(b *testing.B) {
	img := picture(1728, 2200, 3, 1)
	b.ReportAllocs()
	for b.Loop() {
		Encode(img, DefaultOptions())
	}
}
