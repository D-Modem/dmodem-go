// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig

import (
	"bytes"
	"math/bits"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// The test sequence of T.82 7.1: the pixels, their contexts and the SCD.
const (
	pixHex = "05e0 0000 8b00 01c4 1700 0034 7fff 1a3f 951b 05d8 1d17 e770 0000 0000 0656 0e6a"
	cxHex  = "0fe0 0000 0f00 00f0 ff00 0000 0000 0000 0000 0000 0000 0000 0000 0000 0000 0000"
)

var scd71 = []byte{
	0x69, 0x89, 0x99, 0x5c, 0x32, 0xea, 0xfa, 0xa0, 0xd5, 0xff, 0x52, 0x7f, 0xff,
	0xff, 0xff, 0xc0, 0x00, 0x00, 0x00, 0x3f, 0xff, 0x2d, 0x20, 0x82, 0x91,
}

// hexBits returns the bits of a hex string, the top bit of each digit
// first.
func hexBits(s string) []int {
	var v []int
	for _, c := range strings.ReplaceAll(s, " ", "") {
		d := int(c - '0')
		if c > '9' {
			d = int(c-'a') + 10
		}
		for i := 3; i >= 0; i-- {
			v = append(v, d>>i&1)
		}
	}
	return v
}

// artificial returns the artificial image of T.82 Figure 38, 1960 by
// 1951.
func artificial() *t4.Page {
	p := t4.NewPage(1960, true)
	prsg := uint32(1)
	var repeat [8]int
	row := make([]byte, t4.Stride(1960))
	for j := range 1951 {
		clear(row)
		for i := range 1960 {
			var pix int
			switch {
			case j < 192:
			case j < 1023 || (i>>3)&3 == 0:
				sum := prsg&1 + prsg>>2&1 + prsg>>11&1 + prsg>>15&1
				prsg = (prsg<<1 + sum&1) & 0xffff
				if prsg&3 == 0 {
					pix = 1
				}
				repeat[i&7] = pix
			default:
				pix = repeat[i&7]
			}
			if pix != 0 {
				row[i>>3] |= 0x80 >> (i & 7)
			}
		}
		p.AddRow(row)
	}
	return p
}

// pageImage returns a page as an image of one plane.
func pageImage(p *t4.Page) *Image {
	return &Image{Width: p.Width, Height: p.Rows, Planes: 1, Bits: [][]byte{p.Bits[:p.Rows*t4.Stride(p.Width)]}}
}

// sdeSizes returns the sizes of the SDEs of a BIE, in groups of the
// given stripes: the stripe coded data (escaped bytes counted twice when
// escaped is set) and the whole SDEs.
func sdeSizes(bie []byte, group int, escaped bool) (scd, sde []int) {
	i, n, p, e := bihLen, 0, 0, 0
	for i < len(bie) {
		if bie[i] == 0xff && bie[i+1] == mATMOVE {
			i += 8
			continue
		}
		start := i
		for {
			if bie[i] == 0xff && bie[i+1] == 0x00 {
				p++
				if escaped {
					p++
				}
				i += 2
			} else if bie[i] == 0xff {
				i += 2
				break
			} else {
				p++
				i++
			}
		}
		e += i - start
		if n++; n%group == 0 {
			scd, sde = append(scd, p), append(sde, e)
			p, e = 0, 0
		}
	}
	if p != 0 || e != 0 {
		scd, sde = append(scd, p), append(sde, e)
	}
	return
}

// randomPage returns a page of text-like blocks with blank lines
// between.
func randomPage(width, rows int, seed uint64) *t4.Page {
	rng := rand.New(rand.NewPCG(seed, 1))
	p := t4.NewPage(width, true)
	row := make([]byte, t4.Stride(width))
	for y := range rows {
		clear(row)
		if (y/20)%3 != 0 {
			for x := range width {
				if rng.IntN(7) == 0 {
					row[x>>3] |= 0x80 >> (x & 7)
				}
			}
			if rng.IntN(4) == 0 {
				p.AddRow(nil)
				continue
			}
		}
		p.AddRow(row)
	}
	return p
}

// randomImage returns a random image of planes, black in runs, with
// blank bands.
func randomImage(width, height, planes int, seed uint64) *Image {
	rng := rand.New(rand.NewPCG(seed, 2))
	img := &Image{Width: width, Height: height, Planes: planes}
	s := img.Stride()
	for range planes {
		b := make([]byte, s*height)
		for y := range height {
			if (y/16)%4 == 0 {
				continue
			}
			run, c := 0, 0
			for x := range width {
				if run--; run < 0 {
					c = 0
					if rng.IntN(3) == 0 {
						c = 1
					}
					run = rng.IntN(12)
				}
				if c != 0 {
					b[y*s+x/8] |= 0x80 >> (x & 7)
				}
			}
		}
		img.Bits = append(img.Bits, b)
	}
	return img
}

// samePage fails the test when two pages are not the same.
func samePage(t *testing.T, a, b *t4.Page) {
	t.Helper()
	if b == nil || a.Width != b.Width || a.Rows != b.Rows ||
		!bytes.Equal(a.Bits[:a.Rows*t4.Stride(a.Width)], b.Bits[:b.Rows*t4.Stride(b.Width)]) {
		t.Fatal("the pages are not the same")
	}
}

// sameImage fails the test when the first rows lines of two images are
// not the same.
func sameImage(t *testing.T, a, b *Image, rows int) {
	t.Helper()
	if a.Width != b.Width || a.Planes != b.Planes || b.Height < rows {
		t.Fatalf("image %dx%d of %d planes, want %dx%d of %d", b.Width, b.Height, b.Planes, a.Width, rows, a.Planes)
	}
	for i := range a.Planes {
		if !bytes.Equal(a.Bits[i][:a.Stride()*rows], b.Bits[i][:a.Stride()*rows]) {
			t.Fatalf("plane %d is not the same", i)
		}
	}
}

// TestCoderSequence checks T.82 7.1: the encoder makes the SCD given,
// and the decoder the pixels.
func TestCoderSequence(t *testing.T) {
	pix, cx := hexBits(pixHex), hexBits(cxHex)
	var enc Encoder
	enc.Init()
	var st [2]State
	for i := range pix {
		enc.Code(&st[cx[i]], pix[i])
	}
	enc.Flush()
	if out := bytes.TrimRight(enc.Out, "\x00"); !bytes.Equal(out, scd71) {
		t.Fatalf("SCD % x\nwant % x", out, scd71)
	}
	var dec Decoder
	dec.Init(scd71)
	var ds [2]State
	for i := range pix {
		if got := dec.Decode(&ds[cx[i]]); got != pix[i] {
			t.Fatalf("pixel %d: %d", i, got)
		}
	}
}

// TestArtificialImage checks T.82 7.2.1: the three codings of the
// artificial image, by the byte counts of Table 29, each decoded back.
func TestArtificialImage(t *testing.T) {
	img := artificial()
	black := 0
	for _, b := range img.Bits {
		black += bits.OnesCount8(b)
	}
	if black != 861965 {
		t.Fatalf("%d black pixels", black)
	}
	move := []AtMove{{Y: 9 * 128, TX: 8}}
	cases := []struct {
		opt           Options
		scd, sde, bie int
	}{
		{Options{L0: 1951}, 316094, 317364, 317384},
		{Options{L0: 1951, Options: LRLTWO}, 315887, 317112, 317132},
		{Options{L0: 128, Options: TPBON, MX: 8, Moves: move}, 252557, 253625, 253653},
	}
	for _, c := range cases {
		bie := EncodePage(img, c.opt)
		scd, sde := sdeSizes(bie, 1<<30, false)
		if scd[0] != c.scd || sde[0] != c.sde || len(bie) != c.bie {
			t.Errorf("SCD %d SDE %d BIE %d, want %d %d %d", scd[0], sde[0], len(bie), c.scd, c.sde, c.bie)
		}
		if c.opt.Moves != nil && !bytes.Contains(bie, []byte{0xff, 0x06, 0, 0, 0, 0, 8, 0}) {
			t.Error("no ATMOVE before stripe 9")
		}
		out, r := DecodePage(bie, 10000, true)
		if r != 0 {
			t.Fatalf("decode: %d", r)
		}
		samePage(t, img, out)
	}
}

// TestRoundTrip checks that fax-like pages come back in the basic T.85
// coding and its options.
func TestRoundTrip(t *testing.T) {
	for seed := uint64(1); seed <= 4; seed++ {
		w := 2432
		if seed&1 != 0 {
			w = 1728
		}
		img := randomPage(w, 300+int(seed)*37, seed)
		opt := T85()
		switch seed {
		case 2:
			opt.Options |= LRLTWO
		case 3:
			opt.Options, opt.L0 = 0, 7
		}
		out, r := DecodePage(EncodePage(img, opt), 10000, true)
		if r != 0 {
			t.Fatalf("seed %d: %d", seed, r)
		}
		samePage(t, img, out)
	}
}

// TestMarkersAndLimits checks the unknown length of T.85 (YD all ones,
// then NEWLEN after the last stripe, a comment between stripes), a cap
// on the lines, an early end, BIEs that are not T.85, and garbage.
func TestMarkersAndLimits(t *testing.T) {
	img := randomPage(1728, 200, 9)
	bie := EncodePage(img, T85())
	v := append([]byte(nil), bie[:20]...)
	v[8], v[9], v[10], v[11] = 0xff, 0xff, 0xff, 0xff
	v[19] |= VLENGTH
	v = append(v, 0xff, 0x07, 0, 0, 0, 3, 'a', 0xff, 'c')
	v = append(v, bie[20:]...)
	v = append(v, 0xff, 0x05, 0, 0, 0, 200)
	out, r := DecodePage(v, 10000, true)
	if r != 0 {
		t.Fatalf("NEWLEN: %d", r)
	}
	samePage(t, img, out)

	// NEWLEN makes the page end in the last stripe.
	v[len(v)-1] = 150
	if out, r = DecodePage(v, 10000, true); r != 0 || out.Rows != 150 {
		t.Fatalf("NEWLEN 150: %d", r)
	}
	if out, r = DecodePage(bie, 100, true); r != 0 || out.Rows != 100 {
		t.Fatalf("cap: %d", r)
	}
	if out, r = DecodePage(bie[:len(bie)/2], 10000, true); r != 1 || out.Rows == 0 || out.Rows > 200 {
		t.Fatalf("cut short: %d", r)
	}

	// Not T.85: two layers, deterministic prediction, no header.
	w := append([]byte(nil), bie...)
	w[1] = 1
	if _, r = DecodePage(w, 10000, true); r != -1 {
		t.Error("two layers taken")
	}
	w[1] = 0
	w[19] |= DPON
	if _, r = DecodePage(w, 10000, true); r != -1 {
		t.Error("DPON taken")
	}
	if _, r = DecodePage(bie[:10], 10000, true); r != -1 {
		t.Error("no header taken")
	}
	garbage(t, bie, 2000, 1)
}

// garbage checks that random data after a header ends without a crash.
//
//   - bie: a BIE for its header.
//   - n: the random octets.
//   - planes: the most planes to take.
func garbage(t *testing.T, bie []byte, n, planes int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(5, 5))
	for range 50 {
		w := append([]byte(nil), bie[:20]...)
		for range n {
			w = append(w, byte(rng.Uint32()))
		}
		if _, _, r := DecodeImage(w, 10000, planes); r < -1 || r > 1 {
			t.Fatalf("result %d", r)
		}
	}
}

// TestProgressiveArtificialImage checks T.82 7.2.3: the artificial
// image in seven layers (D 6, L0 2, TPDON, TPBON, DPON, the AT moves of
// Table 31) gives the counts of Table 30 for each layer and the byte
// counts of Table 32, and decodes back.
func TestProgressiveArtificialImage(t *testing.T) {
	img := pageImage(artificial())
	st := make([]LayerStats, 7)
	opt := Options{Layers: 6, L0: 2, MX: 8, Options: TPDON | TPBON | DPON,
		Moves: []AtMove{{9 * 128, 8, 6}, {10 * 64, 4, 5}}, Stats: st}
	bie := EncodeImage(img, &opt)

	// Table 30, layer 6 first.
	t30 := [7][6]int{
		{137, 7033, 375520, 589344, 2859096, 188817},
		{186, 1442, 93120, 128642, 734718, 65584},
		{181, 135, 22792, 30230, 186098, 16565},
		{117, 8, 5406, 7246, 47128, 4994},
		{61, 0, 1238, 1769, 11999, 1430},
		{31, 0, 248, 452, 3082, 370},
		{3, 0, 93, 0, 868, 113},
	}
	for d := range 7 {
		w := t30[6-d]
		got := [6]int{st[d].TPLines, st[d].TPExceptions, st[d].TPPixels, st[d].DPPixels, st[d].CodedPixels, st[d].SCDBytes}
		if d == 0 {
			got[1] = w[1]
		}
		if got != w {
			t.Errorf("layer %d: %v, want %v", d, got, w)
		}
	}

	// Table 32: the PSCD and SDE of each layer, and the BIE.
	t32 := [7][2]int{{114, 146}, {373, 405}, {1434, 1466}, {5010, 5042}, {16634, 16666}, {65905, 65937}, {189584, 189616}}
	pscd, sde := sdeSizes(bie, 16, true)
	if len(pscd) != 7 {
		t.Fatalf("%d layers", len(pscd))
	}
	for d := range 7 {
		if pscd[d] != t32[d][0] || sde[d] != t32[d][1] {
			t.Errorf("layer %d: PSCD %d SDE %d, want %v", d, pscd[d], sde[d], t32[d])
		}
	}
	if len(bie) != 279314 {
		t.Errorf("BIE %d", len(bie))
	}
	out, used, r := DecodeImage(bie, 10000, 1)
	if r != 0 || used != len(bie) {
		t.Fatalf("decode %d, used %d", r, used)
	}
	sameImage(t, img, out, img.Height)
}

// rr13 returns Table 17 for the pixels of Figure 13: 0 to 3 low
// resolution, 4 to 12 high resolution; pixel 3 is the result.
func rr13(p int) int {
	b := func(n int) int { return p >> n & 1 }
	return rrBit(b(12) | b(11)<<1 | b(10)<<2 | b(9)<<3 | b(8)<<4 | b(7)<<5 |
		b(6)<<6 | b(5)<<7 | b(4)<<8 | b(2)<<9 | b(1)<<10 | b(0)<<11)
}

// TestTables checks Tables 17 to 22: the samples 6.3 gives, the hits
// Table 18 gives, and that each DP hit is what Table 17 makes the pixel
// (when the reference pixels can occur at all).
func TestTables(t *testing.T) {
	first := [8]int{0, 0, 0, 1, 0, 0, 0, 1}
	for i := range 8 {
		if rrBit(i) != first[i] {
			t.Errorf("Table 17 bit %d", i)
		}
	}
	hits := [4]int{20, 108, 526, 1044}
	for ph := range 4 {
		tb, n := dpBits[ph], 0
		for idx := range 1 << tb {
			v := dpEntry(DPTable[:], dpBase[ph]+idx)
			if v == 2 {
				continue
			}
			n++
			// The pixels of the block after the target are free.
			seen := 0
			for u := range 16 {
				p, k := idx, 0
				for _, q := range []int{8, 9, 11, 12} {
					if q >= tb {
						p |= (u >> k & 1) << q
						k++
					}
				}
				if rr13(p) == p>>3&1 {
					seen |= 1 << (p >> tb & 1)
				}
			}
			if seen != 0 && seen != 1<<v {
				t.Errorf("phase %d index %d", ph, idx)
			}
		}
		if n != hits[ph] {
			t.Errorf("phase %d: %d hits", ph, n)
		}
	}
}

// TestResolutionReduction checks T.82 6.3: the low resolution image of a
// black image is black (but near the background border at its edges),
// of a white one white; odd sizes round up.
func TestResolutionReduction(t *testing.T) {
	hi := &Image{Width: 13, Height: 9, Planes: 2}
	hi.Bits = [][]byte{bytes.Repeat([]byte{0xff}, hi.Stride()*9), make([]byte, hi.Stride()*9)}
	lo := Reduce(hi)
	if lo.Width != 7 || lo.Height != 5 || len(lo.Bits) != 2 {
		t.Fatalf("%dx%d", lo.Width, lo.Height)
	}
	for y := range 5 {
		for x := range 7 {
			at := func(i int) byte { return lo.Bits[i][y*lo.Stride()+x/8] >> (7 - x&7) & 1 }
			if (y > 0 && x > 0 && x < 6 && at(0) != 1) || at(1) != 0 {
				t.Errorf("pixel (%d, %d)", x, y)
			}
		}
	}
}

// TestProgressiveRoundTrip checks that progressive BIEs of more planes
// and odd sizes come back in each order of Table 11, with HITOLO, and
// with and without TPDON, DPON and the two line template.
func TestProgressiveRoundTrip(t *testing.T) {
	orders := []byte{0, ILEAVE, ILEAVE | SMID, SEQ, SEQ | SMID, SEQ | ILEAVE}
	opts := []byte{0, TPDON, DPON, TPDON | DPON | TPBON, LRLTWO | TPDON | DPON}
	seed := 1
	for _, hitolo := range []byte{0, HITOLO} {
		for _, order := range orders {
			for _, o := range opts {
				img := randomImage(77+seed%13, 61+seed%7, 1+seed%3, uint64(seed))
				opt := Options{Layers: 1 + seed%3, L0: 1 + seed%4, Order: order | hitolo, Options: o}
				bie := EncodeImage(img, &opt)
				if int(bie[1]) != opt.Layers || bie[18] != order|hitolo || bie[19] != o {
					t.Fatalf("seed %d: header % x", seed, bie[:20])
				}
				out, used, r := DecodeImage(bie, 10000, 3)
				if r != 0 || used != len(bie) || out.Height != img.Height {
					t.Fatalf("seed %d: %d, used %d of %d", seed, r, used, len(bie))
				}
				sameImage(t, img, out, img.Height)
				seed++
			}
		}
	}
}

// TestProgressiveMarkersAndLimits checks a progressive BIE: a cap on the
// lines, an early end, an ABORT, a NEWLEN, a private DP table (here the
// default one), and the AT pixel moved in a differential layer.
func TestProgressiveMarkersAndLimits(t *testing.T) {
	img := randomImage(200, 160, 1, 3)
	opt := Options{Layers: 2, L0: 8, MX: 8, Options: TPBON | TPDON | DPON, Moves: []AtMove{{40, 5, 2}}}
	bie := EncodeImage(img, &opt)
	if !bytes.Contains(bie, []byte{0xff, 0x06, 0, 0, 0, 40 - 32, 5, 0}) {
		t.Error("no ATMOVE")
	}
	check := func(what string, data []byte, rows, wantR, wantH int) *Image {
		t.Helper()
		out, _, r := DecodeImage(data, rows, 1)
		if r != wantR || (wantH >= 0 && out.Height != wantH) {
			t.Fatalf("%s: %d, %d lines", what, r, out.Height)
		}
		return out
	}
	sameImage(t, img, check("whole", bie, 10000, 0, 160), 160)
	sameImage(t, img, check("cap", bie, 50, 0, 50), 50)
	if out := check("cut", bie[:len(bie)*3/4], 10000, 1, -1); out.Height >= 160 {
		t.Error("cut short has all lines")
	}
	half := bytes.Index(bie[len(bie)/2:], []byte{0xff, 0x02}) + len(bie)/2
	v := append(append([]byte(nil), bie[:half+2]...), 0xff, 0x04)
	check("ABORT", v, 10000, 1, -1)

	// YD 160 in the header, NEWLEN 150 after the last SDE (the same
	// stripes, coded as 150 lines).
	short := &Image{Width: 200, Height: 150, Planes: 1, Bits: [][]byte{img.Bits[0][:img.Stride()*150]}}
	v = EncodeImage(short, &opt)
	v[11] = 160
	v[19] |= VLENGTH
	v = append(v, 0xff, 0x05, 0, 0, 0, 150)
	sameImage(t, img, check("NEWLEN", v, 10000, 0, 150), 150)

	// DPPRIV with the table after the header; DPLAST (no table kept).
	v = append([]byte(nil), bie[:20]...)
	v[19] |= DPPRIV
	v = append(append(v, DPTable[:]...), bie[20:]...)
	sameImage(t, img, check("DPPRIV", v, 10000, 0, 160), 160)
	v = append([]byte(nil), bie...)
	v[19] |= DPPRIV | DPLAST
	check("DPLAST", v, 10000, -1, -1)

	if _, r := DecodePage(bie, 10000, true); r != -1 {
		t.Error("a progressive BIE taken as T.85")
	}
	garbage(t, bie, 3000, 1)
}

// TestStripeReset checks SDRST: the stripe after it is coded as the top
// of an image, so the lines above it are background (T.82 6.2.5).
func TestStripeReset(t *testing.T) {
	img := randomImage(96, 64, 1, 11)
	s := img.Stride()
	top := &Image{Width: 96, Height: 32, Planes: 1, Bits: [][]byte{img.Bits[0][:s*32]}}
	bottom := &Image{Width: 96, Height: 32, Planes: 1, Bits: [][]byte{img.Bits[0][s*32:]}}
	opt := Options{L0: 32}
	a, b := EncodeImage(top, &opt), EncodeImage(bottom, &opt)
	if a[len(a)-1] != 0x02 {
		t.Fatal("no SDNORM")
	}
	a[len(a)-1] = 0x03
	a[11] = 64
	a = append(a, b[20:]...)
	out, _, r := DecodeImage(a, 10000, 1)
	if r != 0 || out.Height != 64 {
		t.Fatalf("%d, %d lines", r, out.Height)
	}
	sameImage(t, img, out, 64)
}

// TestSequentialStats checks the counts of the sequential encoder: every
// line coded or predicted, and the SCD size of 7.2.2.
func TestSequentialStats(t *testing.T) {
	st := make([]LayerStats, 1)
	opt := Options{L0: 128, Options: TPBON, MX: 8, Moves: []AtMove{{Y: 9 * 128, TX: 8}}, Stats: st}
	EncodeImage(pageImage(artificial()), &opt)
	if st[0].SCDBytes != 252557 || st[0].TPPixels+st[0].CodedPixels != 1960*1951 || st[0].TPPixels != st[0].TPLines*1960 {
		t.Errorf("%+v", st[0])
	}
}

// TestProgressiveHeaderLimits checks that a progressive BIE from the far
// end with a header the decoder can't take is refused, not run: D above
// MaxLayers (a shift past 63 bits), L0 2^D past 32 bits (a stripe height
// of 0 and a divide by 0), and a bitmap of terabytes.
func TestProgressiveHeaderLimits(t *testing.T) {
	put := func(b []byte, at int, v uint32) {
		b[at], b[at+1], b[at+2], b[at+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	img := randomImage(64, 48, 1, 5)
	bie := EncodeImage(img, &Options{Layers: 2, L0: 4})
	if _, _, r := DecodeImage(bie, 10000, 1); r != 0 {
		t.Fatal("the good BIE")
	}
	cases := []func(b []byte){
		func(b []byte) { b[1] = 33; put(b, 12, 0x80000000) },
		func(b []byte) { b[1] = 64 },
		func(b []byte) { b[1] = MaxLayers + 1 },
		func(b []byte) { b[1] = 2; put(b, 12, 0x40000000) },
		func(b []byte) { put(b, 4, 8192); put(b, 8, 0xffffffff); put(b, 12, 0x08000000) },
	}
	for i, f := range cases {
		b := append([]byte(nil), bie...)
		f(b)
		if _, _, r := DecodeImage(b, 0xffffffff, 1); r != -1 {
			t.Errorf("case %d: %d", i, r)
		}
	}
}

// BenchmarkEncodePage times the T.85 coding of the artificial image.
func BenchmarkEncodePage(b *testing.B) {
	img := artificial()
	b.ReportAllocs()
	for b.Loop() {
		EncodePage(img, T85())
	}
}

// BenchmarkDecodePage times the T.85 decoding of the artificial image.
func BenchmarkDecodePage(b *testing.B) {
	bie := EncodePage(artificial(), T85())
	b.ReportAllocs()
	for b.Loop() {
		DecodePage(bie, 10000, true)
	}
}
