// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t43

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/jbig"
)

// picture returns an image of a type: smooth areas, edges and some
// noise, each sample below 2^bits.
func picture(typ, b0, b1, b2, w, h int, seed uint64) *Image {
	rng := rand.New(rand.NewPCG(seed, 4))
	img := NewImage()
	img.Type, img.Bits, img.Width, img.Height = typ, [4]int{b0, b1, b2}, w, h
	comps := img.Comps()
	img.Pix = make([]uint16, w*h*comps)
	for y := range h {
		for x := range w {
			for c := range comps {
				bits := b0
				switch {
				case typ == Colour:
					bits = img.Bits[c]
				case typ < Palette:
					bits = 1
				}
				top := 1<<bits - 1
				v := (x/7 + y/11 + c*3) % (top + 1)
				if (x/30+y/30)%4 == 0 {
					v = top
				}
				if rng.IntN(50) == 0 {
					v = rng.IntN(top + 1)
				}
				img.Pix[(y*w+x)*comps+c] = uint16(v)
			}
		}
	}
	if img.isPalette() {
		n := 1 << b0
		if n-1 > 2 {
			n--
		}
		top := 256
		if typ == Palette12 {
			top = 4096
		}
		for range n * 3 {
			img.Palette = append(img.Palette, uint16(rng.IntN(top)))
		}
		for i := range img.Pix {
			img.Pix[i] %= uint16(n)
		}
	}
	return img
}

// roundTrip checks that an image comes back the same.
func roundTrip(t *testing.T, img *Image, opt Options) {
	t.Helper()
	out, _, r := Decode(Encode(img, opt), 10000)
	if r != 0 || out.Type != img.Type || out.Width != img.Width || out.Height != img.Height ||
		out.Bits != img.Bits || !slices.Equal(out.Pix, img.Pix) || !slices.Equal(out.Palette, img.Palette) ||
		out.DPI != img.DPI {
		t.Errorf("type %d bits %v: %d", img.Type, img.Bits, r)
	}
}

// TestHeader checks T.43 7.2.2: the magic number, G3FAX0 (1997, 200
// dpi, JBIG, grey, 8 planes) and ECIH; the header of the BIE (P 8,
// stripes interleaved, L0 128); the ending marker; and G3FAX3 for a
// palette of 236 entries (Table 4).
func TestHeader(t *testing.T) {
	d := Encode(picture(Grey, 8, 0, 0, 1728, 20, 1), Options{})
	head := []byte{
		0xff, 0xa8, 0xff, 0xe1, 0x00, 0x12, 'G', '3', 'F', 'A', 'X', 0x00, 0x07, 0xcd,
		0x00, 0xc8, 0x00, 0x20, 0x08, 0x00, 0x00, 0x00,
		0xff, 0xe1, 0x00, 0x08, 'G', '3', 'F', 'A', 'X', 0xff,
		0x00, 0x00, 0x08, 0x00, 0x00, 0x00, 0x06, 0xc0, 0x00, 0x00, 0x00, 0x14,
		0x00, 0x00, 0x00, 0x80, 0x00, 0x00, 0x03, 0x08,
	}
	if !bytes.HasPrefix(d, head) || !bytes.HasSuffix(d, []byte{0xff, 0xa9}) {
		t.Errorf("% x", d[:len(head)])
	}
	img := picture(Palette, 8, 0, 0, 64, 8, 2)
	img.Palette = make([]uint16, 236*3)
	img.Palette[0], img.Palette[1], img.Palette[2] = 255, 128, 96
	d = Encode(img, Options{})
	pal := []byte{0xff, 0xe3, 0x00, 0x00, 0x02, 0xd4, 'G', '3', 'F', 'A', 'X', 0x03,
		0x00, 0x00, 0x00, 0x00, 0x00, 0xec, 0xff, 0x80, 0x60}
	if !bytes.HasPrefix(d[22:], pal) || d[22+18+236*3+1] != 0xe1 {
		t.Errorf("palette % x", d[22:22+len(pal)])
	}
}

// TestGrayCode checks T.43 Table 6: the planes of 4 bit grey 0 to 15 are
// its Gray code.
func TestGrayCode(t *testing.T) {
	gray := []string{
		"0000", "0001", "0011", "0010", "0110", "0111", "0101", "0100",
		"1100", "1101", "1111", "1110", "1010", "1011", "1001", "1000",
	}
	img := NewImage()
	img.Bits[0], img.Width, img.Height = 4, 16, 1
	for v := range 16 {
		img.Pix = append(img.Pix, uint16(v))
	}
	d := Encode(img, Options{})
	j, _, r := jbig.DecodeImage(d[32:], 100, 4) // (after G3FAX0 and ECIH)
	if r != 0 || j.Planes != 4 {
		t.Fatal(r)
	}
	for x := range 16 {
		for p := range 4 {
			if int(j.Bits[p][x/8]>>(7-x%8)&1) != int(gray[x][p]-'0') {
				t.Errorf("%d plane %d", x, p)
			}
		}
	}
}

// TestRoundTrip checks that every image type and number of bits comes
// back the same, in stripes of either kind and in planes.
func TestRoundTrip(t *testing.T) {
	opt := Options{}
	roundTrip(t, picture(Grey, 8, 0, 0, 1728, 300, 3), opt)
	roundTrip(t, picture(Grey, 5, 0, 0, 101, 77, 4), opt)
	roundTrip(t, picture(Grey, 12, 0, 0, 64, 40, 5), opt)
	roundTrip(t, picture(Colour, 8, 8, 8, 333, 140, 6), opt)
	roundTrip(t, picture(Colour, 7, 4, 4, 99, 50, 7), opt)
	roundTrip(t, picture(Palette, 8, 0, 0, 200, 60, 8), opt)
	roundTrip(t, picture(Palette, 1, 0, 0, 33, 9, 9), opt)
	roundTrip(t, picture(Palette12, 7, 0, 0, 200, 60, 10), opt)
	roundTrip(t, picture(RGB, 3, 0, 0, 150, 70, 11), opt)
	roundTrip(t, picture(CMY, 3, 0, 0, 150, 70, 12), opt)
	roundTrip(t, picture(CMYK, 4, 0, 0, 150, 70, 13), opt)
	opt.PlaneInterleave = true
	roundTrip(t, picture(Colour, 8, 8, 8, 333, 140, 14), opt)
	opt.L0 = 7
	roundTrip(t, picture(CMYK, 4, 0, 0, 50, 30, 15), opt)
	opt.PlaneInterleave = false
	roundTrip(t, picture(Grey, 6, 0, 0, 50, 30, 16), opt)
}

// TestColours checks the colours: primaries for one bit a colour, CIELAB
// for the rest (white L* 255, a* 128, b* 96).
func TestColours(t *testing.T) {
	img := NewImage()
	img.Width, img.Height, img.Type, img.Bits[0] = 8, 1, RGB, 3
	for v := range 8 {
		for c := range 3 {
			img.Pix = append(img.Pix, uint16(v>>(2-c)&1))
		}
	}
	for _, typ := range []int{RGB, CMY} {
		img.Type = typ
		rgb, comps := ToSRGB(img)
		for v := range 8 {
			for c := range 3 {
				on := v>>(2-c)&1 != 0
				want := byte(0)
				if on == (typ == RGB) {
					want = 255
				}
				if comps != 3 || rgb[v*3+c] != want {
					t.Errorf("type %d colour %d: %v", typ, v, rgb[v*3:v*3+3])
				}
			}
		}
	}
	// CMYK: black over anything
	img.Type, img.Bits[0], img.Width = CMYK, 4, 2
	img.Pix = []uint16{0, 0, 0, 0, 1, 0, 0, 1}
	if rgb, _ := ToSRGB(img); !bytes.Equal(rgb, []byte{255, 255, 255, 0, 0, 0}) {
		t.Errorf("CMYK %v", rgb)
	}
	img.Type, img.Bits[0] = Palette12, 1
	img.Palette = []uint16{4095, 2048, 1536, 0, 2048, 1536}
	img.Pix = []uint16{0, 1}
	rgb, _ := ToSRGB(img)
	for c := range 3 {
		if rgb[c] < 253 || rgb[3+c] > 2 {
			t.Errorf("palette %v", rgb)
		}
	}
	img.Type, img.Bits[0] = Grey, 4
	img.Pix = []uint16{15, 0}
	if rgb, comps := ToSRGB(img); comps != 1 || rgb[0] < 253 || rgb[1] > 2 {
		t.Errorf("grey %v", rgb)
	}
	img.Type, img.Bits, img.Width = Colour, [4]int{8, 8, 8}, 1
	img.Pix = []uint16{255, 128, 96}
	if rgb, _ := ToSRGB(img); !bytes.Equal(rgb, []byte{255, 255, 255}) {
		t.Errorf("white %v", rgb)
	}
}

// TestDamaged checks a BCIE cut short (the lines so far), a cap, no
// T.43, bad types and garbage.
func TestDamaged(t *testing.T) {
	d := Encode(picture(Colour, 8, 8, 8, 400, 300, 17), Options{})
	if out, _, r := Decode(d[:len(d)/2], 10000); r != 1 || out.Height == 0 || out.Height >= 300 {
		t.Errorf("cut: %d", r)
	}
	if out, _, r := Decode(d, 100); r != 0 || out.Height != 100 {
		t.Errorf("cap: %d", r)
	}
	for _, c := range []struct{ at, v int }{{17, 7}, {18, 13}, {34, 23}} {
		k := slices.Clone(d)
		k[c.at] = byte(c.v)
		if _, _, r := Decode(k, 10000); r != -1 {
			t.Errorf("octet %d = %d taken", c.at, c.v)
		}
	}
	if _, _, r := Decode([]byte{0xff, 0xd8, 0xff, 0xe1, 0, 8, 'G', '3', 'F', 'A', 'X', 0}, 10000); r != -1 {
		t.Error("JPEG taken")
	}
	rng := rand.New(rand.NewPCG(18, 18))
	for range 40 {
		k := slices.Clone(d)
		for range 20 {
			k[rng.IntN(len(k))] = byte(rng.Uint32())
		}
		if _, _, r := Decode(k, 1000); r < -1 || r > 1 {
			t.Fatal(r)
		}
		k = slices.Clone(d[:60])
		for range 3000 {
			k = append(k, byte(rng.Uint32()))
		}
		if _, _, r := Decode(k, 1000); r < -1 || r > 1 {
			t.Fatal(r)
		}
	}
}

// TestJBIGPlanes checks JBIG with planes: the orders of T.82 Table 11
// (the two that are not allowed refused), one plane only for T.85.
func TestJBIGPlanes(t *testing.T) {
	img := &jbig.Image{Width: 77, Height: 300, Planes: 3}
	rng := rand.New(rand.NewPCG(19, 19))
	for p := range 3 {
		b := make([]byte, img.Stride()*img.Height)
		for i := range b {
			if (i/40)%(p+2) == 0 {
				b[i] = byte(rng.Uint32())
			}
		}
		for y := range img.Height {
			b[y*img.Stride()+img.Stride()-1] &= 0xf8 // (the bits right of the last pixel 0)
		}
		img.Bits = append(img.Bits, b)
	}
	for _, order := range []byte{0, jbig.ILEAVE, jbig.ILEAVE | jbig.SMID, jbig.SEQ, jbig.SEQ | jbig.SMID, jbig.SEQ | jbig.ILEAVE} {
		bie := jbig.EncodeImage(img, &jbig.Options{Order: order, L0: 64})
		out, used, r := jbig.DecodeImage(bie, 1000, 3)
		if bie[18] != order || r != 0 || used != len(bie) || out.Height != img.Height {
			t.Fatalf("order %d: %d", order, r)
		}
		for p := range 3 {
			if !bytes.Equal(out.Bits[p], img.Bits[p]) {
				t.Errorf("order %d plane %d", order, p)
			}
		}
		if _, r := jbig.DecodePage(bie, 1000, true); r != -1 {
			t.Error("planes taken as T.85")
		}
		bie[18] = order | jbig.SMID
		if order == 0 || order == jbig.SEQ|jbig.ILEAVE {
			if _, _, r := jbig.DecodeImage(bie, 1000, 3); r != -1 {
				t.Errorf("order %d taken", bie[18])
			}
		}
	}
}
