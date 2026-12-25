// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t434"
	"github.com/D-Modem/dmodem-go/fax/t44"
	"github.com/D-Modem/dmodem-go/g711"
)

// textPage makes a page that looks like text: rows of short black
// runs, with white lines between the rows of text.
//
//   - seed: the pseudo random seed.
//   - rows: the rows of the page.
//   - fine: 196 lines an inch.
func textPage(seed int64, rows int, fine bool) *t4.Page {
	rnd := rand.New(rand.NewSource(seed))
	p := t4.NewPage(t4.Width, fine)
	row := make([]byte, t4.Stride(t4.Width))
	for y := range rows {
		clear(row)
		if y%24 < 16 {
			for x := 100 + rnd.Intn(20); x < t4.Width-100; x += 4 + rnd.Intn(20) {
				for k := range 1 + rnd.Intn(4) {
					row[(x+k)>>3] |= 0x80 >> ((x + k) & 7)
				}
			}
		}
		p.AddRow(row)
	}
	return p
}

// faxCall runs a call between two machines through G.711 mu-law, with
// white noise, until both are done. It returns the status of each and
// the pages that the receiver got.
//
//   - snd, rcv: the configurations; the call sets Sending, NextPage
//     and PageReceived.
//   - pages: the pages to send.
//   - noise: the rms of the noise on each direction.
func faxCall(t *testing.T, snd, rcv Config, pages []*t4.Page, noise float64) (Status, Status, []*t4.Page) {
	t.Helper()
	return faxCallWith(t, snd, rcv, pages, noise, nil)
}

// faxCallWith is faxCall, which also calls the PageReceived of rcv, and
// sets *rm to the receiver (rm may be nil).
func faxCallWith(t *testing.T, snd, rcv Config, pages []*t4.Page, noise float64, rm **Machine) (Status, Status, []*t4.Page) {
	t.Helper()
	var got []*t4.Page
	next := 0
	snd.Sending = true
	snd.NextPage = func() *t4.Page {
		if next >= len(pages) {
			return nil
		}
		next++
		return pages[next-1]
	}
	user := rcv.PageReceived
	rcv.PageReceived = func(p *t4.Page) {
		got = append(got, p)
		if user != nil {
			user(p)
		}
	}
	if testing.Verbose() {
		snd.Log = func(f string, a ...any) { t.Logf("snd "+f, a...) }
		rcv.Log = func(f string, a ...any) { t.Logf("rcv "+f, a...) }
	}
	a, b := New(snd), New(rcv)
	if rm != nil {
		*rm = b
	}
	rnd := rand.New(rand.NewSource(9))
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	oct := make([]byte, n)
	line := func(dst, src []int16) {
		g711.Encode(g711.ULaw, oct, src)
		g711.Decode(g711.ULaw, dst, oct)
		for i, x := range dst {
			dst[i] = int16(max(-32768, min(32767, float64(x)+noise*rnd.NormFloat64())))
		}
	}
	for f := 0; f < 50*600; f++ {
		a.Process(ain, aout)
		b.Process(bin, bout)
		line(bin, aout)
		line(ain, bout)
		if a.Status().Done && b.Status().Done {
			break
		}
	}
	return a.Status(), b.Status(), got
}

// TestGoToGo sends documents between two Go fax machines: each rate
// family, with and without ECM, in MH, MR, MMR and T.85 (with ECM when
// both have it), fine and standard,
// a receiver that takes only V.27ter, and V.34 half-duplex (with a
// machine that has no V.34 at the other end too).
func TestGoToGo(t *testing.T) {
	cases := []struct {
		name     string
		snd, rcv Config
		bps      int // 0: any rate
		mmr, mr  bool
		noise    float64
	}{
		{"V.17 MR", Config{}, Config{}, 14400, false, true, 0},
		{"V.17 MH", Config{MHOnly: true}, Config{}, 14400, false, false, 0},
		{"V.29", Config{MaxBps: 9600}, Config{}, 9600, false, true, 0},
		{"V.27ter", Config{}, Config{Modems: ModemV27}, 4800, false, true, 0},
		{"ECM MMR", Config{ECM: true}, Config{ECM: true, NoT85: true}, 14400, true, false, 0},
		{"ECM MR", Config{ECM: true, NoMMR: true, NoT85: true}, Config{ECM: true, MaxBps: 9600}, 9600, false, true, 0},
		{"ECM V.29 MMR", Config{ECM: true}, Config{ECM: true, MaxBps: 9600}, 9600, true, false, 0},
		{"ECM noisy", Config{ECM: true}, Config{ECM: true}, 0, true, false, 600},
		{"ECM sender only", Config{ECM: true}, Config{}, 14400, false, true, 0},
		{"V.34", Config{ECM: true, V34: true}, Config{ECM: true, V34: true}, 0, true, false, 0},
		{"V.34 at 24000", Config{ECM: true, V34: true, V34MaxBps: 24000}, Config{ECM: true, V34: true}, 24000, true, false, 0},
		{"V.34 noisy", Config{ECM: true, V34: true}, Config{ECM: true, V34: true}, 0, true, false, 200},
		{"V.34 sender only", Config{ECM: true, V34: true}, Config{ECM: true}, 14400, true, false, 0},
		{"V.34 receiver only", Config{ECM: true}, Config{ECM: true, V34: true}, 14400, true, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{textPage(1, 1100, true), textPage(2, 500, false), textPage(3, 1000, true)}
			c.snd.Ident, c.rcv.Ident = "+1 555 0100", "+1 555 0199"
			s, r, got := faxCall(t, c.snd, c.rcv, pages, max(c.noise, 30))
			if s.Result != OK || r.Result != OK || !s.Complete || !r.Complete {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			// (T.85 in place of MMR when both have it)
			t85 := c.snd.ECM && c.rcv.ECM && !c.snd.NoT85 && !c.rcv.NoT85
			mmr := c.mmr && !t85
			if (c.bps != 0 && s.Bps != c.bps) || r.MMR != mmr || s.MMR != mmr || r.MR != c.mr || r.ECM != (c.snd.ECM && c.rcv.ECM) ||
				r.T85 != t85 || s.T85 != t85 ||
				s.V34 != (c.snd.V34 && c.rcv.V34) || r.V34 != s.V34 || (s.V34 && c.noise == 0 && s.Bps < 24000) {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			if r.RemoteIdent != "+1 555 0100" || s.RemoteIdent != "+1 555 0199" {
				t.Fatalf("idents %q %q", r.RemoteIdent, s.RemoteIdent)
			}
			if len(got) != len(pages) {
				t.Fatalf("%d pages, want %d", len(got), len(pages))
			}
			for i, p := range got {
				if p.Rows != pages[i].Rows || p.Fine != pages[i].Fine {
					t.Fatalf("page %d: %d rows fine %v, want %d %v", i, p.Rows, p.Fine, pages[i].Rows, pages[i].Fine)
				}
				if s.ECM && !bytes.Equal(p.Bits, pages[i].Bits) {
					t.Fatalf("page %d differs", i)
				}
				if p.BadRows != 0 {
					t.Logf("page %d: %d bad rows", i, p.BadRows)
				}
			}
		})
	}
}

// BenchmarkCall measures a whole call of one fine page at 14400 bit/s
// in MR, both machines and the line. It gives the time for each second
// of the call.
func BenchmarkCall(b *testing.B) {
	pages := []*t4.Page{textPage(1, 1100, true)}
	const n = 160
	var frames int
	for b.Loop() {
		next := false
		a := New(Config{Sending: true, NextPage: func() *t4.Page {
			if next {
				return nil
			}
			next = true
			return pages[0]
		}})
		r := New(Config{})
		ain, aout, bin, bout := make([]int16, n), make([]int16, n), make([]int16, n), make([]int16, n)
		frames = 0
		for !a.Status().Done || !r.Status().Done {
			a.Process(ain, aout)
			r.Process(bin, bout)
			copy(bin, aout)
			copy(ain, bout)
			frames++
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/(float64(frames)/50), "ns/call-s")
}

// colourPage makes a colour page.
//
//   - rows: the rows of the page.
//   - smooth: a smooth colour gradient (for JPEG), else bands of four
//     colours (for T.43).
func colourPage(rows int, smooth bool) *t4.Page {
	w := t4.Width
	pix := make([]byte, w*rows*3)
	bands := [][3]byte{{255, 255, 255}, {200, 30, 30}, {20, 120, 220}, {0, 0, 0}}
	for y := range rows {
		for x := range w {
			s := pix[(y*w+x)*3:]
			if smooth {
				s[0], s[1], s[2] = byte(x*255/w), byte(y*255/rows), byte(128+x%64)
			} else {
				c := bands[(x/100+y/50)%4]
				s[0], s[1], s[2] = c[0], c[1], c[2]
			}
		}
	}
	p := t4.NewPage(w, true)
	p.SetPix(pix, 3, w, rows)
	return p
}

// greyPage makes a grey page of 8 grey levels, in bands.
//
//   - rows: the rows of the page.
func greyPage(rows int) *t4.Page {
	w := t4.Width
	pix := make([]byte, w*rows)
	for i := range pix {
		pix[i] = byte(((i%w)/216)*36 + 3)
	}
	p := t4.NewPage(w, true)
	p.SetPix(pix, 1, w, rows)
	return p
}

// meanDiff returns the mean absolute difference of two pages' samples,
// or -1 when they are not of the same size.
func meanDiff(a, b *t4.Page) float64 {
	if a.Comps != b.Comps || len(a.Pix) != len(b.Pix) || len(a.Pix) == 0 {
		return -1
	}
	sum := 0
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		sum += max(d, -d)
	}
	return float64(sum) / float64(len(a.Pix))
}

// TestColourPages sends colour and grey pages between two Go fax
// machines: in JPEG (8 and 12 bits, CIELAB and sYCC), in T.43, in grey
// to a receiver without colour JPEG, and dithered to one without
// colour or ECM. A page of another coding than the last goes after EOM.
func TestColourPages(t *testing.T) {
	type want struct {
		jpeg, t43, comps int
		diff             float64 // the mean difference at most
	}
	cases := []struct {
		name     string
		snd, rcv Config
		want     []want
	}{
		{"JPEG and T.43", Config{ECM: true}, Config{ECM: true},
			[]want{{2, 0, 3, 3}, {0, 2, 3, 1}, {0, 1, 1, 1}}},
		{"JPEG 12 bits", Config{ECM: true, JPEGBits: 12}, Config{ECM: true, NoT43: true},
			[]want{{2, 0, 3, 3}, {2, 0, 3, 6}, {1, 0, 1, 3}}},
		{"JPEG sYCC", Config{ECM: true, JPEGYCC: true}, Config{ECM: true, NoT43: true},
			[]want{{2, 0, 3, 3}, {2, 0, 3, 6}, {1, 0, 1, 3}}},
		{"no colour", Config{ECM: true}, Config{ECM: true, NoColour: true},
			[]want{{}, {}, {}}},
		{"no ECM", Config{ECM: true}, Config{},
			[]want{{}, {}, {}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{colourPage(400, true), colourPage(300, false), greyPage(200)}
			s, r, got := faxCall(t, c.snd, c.rcv, pages, 30)
			if s.Result != OK || r.Result != OK || len(got) != len(pages) {
				t.Fatalf("sender %+v, receiver %+v, %d pages", s, r, len(got))
			}
			for i, p := range got {
				w := c.want[i]
				if w.comps == 0 {
					// in black and white: the dithered rows
					if p.Comps != 0 || p.Rows != pages[i].Rows || (r.ECM && !bytes.Equal(p.Bits, pages[i].Bits)) {
						t.Fatalf("page %d: comps %d, %d rows", i, p.Comps, p.Rows)
					}
					continue
				}
				src := pages[i]
				if w.comps == 1 && src.Comps == 3 {
					src = t4.NewPage(t4.Width, true)
					src.SetPix(pages[i].Grey(), 1, t4.Width, pages[i].Rows)
				}
				d := meanDiff(p, src)
				if p.Comps != w.comps || p.Rows != src.Rows || d < 0 || d > w.diff || p.BadRows != 0 {
					t.Fatalf("page %d: comps %d, %d rows, %d bad, difference %.2f", i, p.Comps, p.Rows, p.BadRows, d)
				}
				t.Logf("page %d: difference %.2f", i, d)
			}
			// The status tells the coding of the last page. (An sYCC
			// DCS tells no grey: the receiver has JPEG 2.)
			last := c.want[len(c.want)-1]
			rjpeg := last.jpeg
			if r.JPEGYCC {
				rjpeg = 2
			}
			if r.JPEG != rjpeg || r.T43 != last.t43 || s.JPEG != last.jpeg || s.T43 != last.t43 ||
				r.JPEGYCC != (c.snd.JPEGYCC && last.jpeg != 0) ||
				(c.snd.JPEGBits == 12 && !c.snd.JPEGYCC && r.JPEGBits != 12) {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
		})
	}
}

// letterPage returns a page of rows of black letters (strokes of 2 pels)
// over a light picture, with noise: a page for T.44.
//
//   - rows: the rows of the page.
//   - comps: 3 colour, 1 grey.
func letterPage(rows, comps int) *t4.Page {
	w := t4.Width
	pix := make([]byte, w*rows*comps)
	rnd := rand.New(rand.NewSource(7))
	for i := range w * rows {
		x, y := i%w, i/w
		for c := range comps {
			pix[i*comps+c] = byte(200 + (x*30/w+y*20/rows+c*7)%40 + rnd.Intn(12)) // (too many for T.43)
		}
	}
	for top := 12; top+20 < rows; top += 40 {
		for left := 30; left+14 < w-30; left += 14 {
			shape := rnd.Intn(64)
			for k := range 6 {
				if shape>>k&1 == 0 {
					continue
				}
				xa, ya, xb, yb := left, top+k*7, left+10, top+k*7+2
				if k >= 3 {
					xa, ya = left+(k-3)*4, top
					xb, yb = xa+2, top+16
				}
				for y := ya; y < yb; y++ {
					clear(pix[(y*w+xa)*comps : (y*w+xb)*comps])
				}
			}
		}
	}
	p := t4.NewPage(w, true)
	p.SetPix(pix, comps, w, rows)
	return p
}

// TestMRCPages sends pages of text over a picture in T.44: in colour
// and grey, in each mode (mode 4 with lossless and lossy JBIG2 masks),
// with the image layers in YCC, and black and white pages in MRCbw. A receiver without T.44 gets JPEG.
func TestMRCPages(t *testing.T) {
	type want struct {
		mrc, mode, jpeg int
		diff            float64 // the mean difference at most
	}
	cases := []struct {
		name     string
		snd, rcv Config
		want     []want // a colour page, a grey page, a black and white page
	}{
		{"mode 4", Config{ECM: true}, Config{ECM: true},
			[]want{{2, 4, 0, 4}, {1, 4, 0, 3}, {}}},
		{"mode 4 lossy", Config{ECM: true, MRCJBIG2: t44.JBIG2Match}, Config{ECM: true},
			[]want{{2, 4, 0, 4}, {1, 4, 0, 3}, {}}},
		{"mode 3", Config{ECM: true}, Config{ECM: true, MRCMax: 3},
			[]want{{2, 3, 0, 4}, {1, 3, 0, 3}, {}}},
		{"mode 1", Config{ECM: true}, Config{ECM: true, MRCMax: 1},
			[]want{{2, 1, 0, 4}, {1, 1, 0, 3}, {}}},
		{"YCC", Config{ECM: true, MRCYCC: true, MRCBW: true}, Config{ECM: true, MRCMax: 2},
			[]want{{2, 2, 0, 4}, {1, 2, 0, 3}, {3, 2, 0, 0}}},
		{"MRCbw", Config{ECM: true, MRCBW: true}, Config{ECM: true},
			[]want{{2, 4, 0, 4}, {1, 4, 0, 3}, {3, 4, 0, 0}}},
		{"MRCbw mode 3", Config{ECM: true, MRCBW: true, MRCMax: 3}, Config{ECM: true},
			[]want{{2, 3, 0, 4}, {1, 3, 0, 3}, {3, 3, 0, 0}}},
		{"no MRC", Config{ECM: true, MRCBW: true}, Config{ECM: true, NoMRC: true},
			[]want{{0, 0, 2, 6}, {0, 0, 1, 6}, {}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{letterPage(300, 3), letterPage(200, 1), textPage(3, 250, false)}
			var codings []want
			var rm *Machine
			rcv := c.rcv
			rcv.PageReceived = func(*t4.Page) {
				s := rm.Status()
				codings = append(codings, want{s.MRC, s.MRCMode, s.JPEG, 0})
			}
			s, r, got := faxCallWith(t, c.snd, rcv, pages, 30, &rm)
			if s.Result != OK || r.Result != OK || len(got) != len(pages) {
				t.Fatalf("sender %+v, receiver %+v, %d pages", s, r, len(got))
			}
			for i, p := range got {
				w := c.want[i]
				if codings[i].mrc != w.mrc || codings[i].mode != w.mode || codings[i].jpeg != w.jpeg {
					t.Fatalf("page %d: MRC %d mode %d JPEG %d, want %+v", i, codings[i].mrc, codings[i].mode, codings[i].jpeg, w)
				}
				if pages[i].Comps == 0 {
					// black and white: the rows (at fine in MRCbw) as they went
					src := pages[i]
					if w.mrc == 3 {
						src = t4.NewPage(t4.Width, true)
						for y := range pages[i].Rows {
							row := pages[i].Row(y)
							src.Bits = append(append(src.Bits, row...), row...)
						}
						src.Rows = pages[i].Rows * 2
					}
					if p.Comps != 0 || p.Rows != src.Rows || !bytes.Equal(p.Bits, src.Bits) {
						t.Fatalf("page %d: comps %d, %d rows, want %d", i, p.Comps, p.Rows, src.Rows)
					}
					continue
				}
				d := meanDiff(p, pages[i])
				if d < 0 || d > w.diff || p.BadRows != 0 {
					t.Fatalf("page %d: comps %d, %d rows, %d bad, difference %.2f", i, p.Comps, p.Rows, p.BadRows, d)
				}
				t.Logf("page %d: difference %.2f", i, d)
			}
		})
	}
}

// TestBinaryFiles sends a binary file (T.434) between two pages: to a
// receiver with BFT the file arrives as it went, between the pages; to
// one without BFT, or without ECM, it is left out.
func TestBinaryFiles(t *testing.T) {
	rnd := rand.New(rand.NewSource(4))
	data := make([]byte, 70000)
	rnd.Read(data)
	msg := t434.Encode(nil, &t434.File{Name: "data.bin", Size: -1, Data: data})
	cases := []struct {
		name     string
		snd, rcv Config
		files    int
	}{
		{"BFT", Config{ECM: true, BFT: true}, Config{ECM: true, BFT: true}, 1},
		{"no BFT", Config{ECM: true, BFT: true}, Config{ECM: true}, 0},
		{"no ECM", Config{ECM: true, BFT: true}, Config{BFT: true}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{textPage(1, 300, true), {File: msg}, textPage(2, 200, true)}
			s, r, got := faxCall(t, c.snd, c.rcv, pages, 30)
			if s.Result != OK || r.Result != OK || s.Pages != 2 || r.Pages != 2 ||
				s.Files != c.files || r.Files != c.files || s.FilesLeftOut != 1-c.files {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			if len(got) != 2+c.files || got[0].Rows != 300 || got[len(got)-1].Rows != 200 {
				t.Fatalf("%d pages", len(got))
			}
			if c.files == 1 && !bytes.Equal(got[1].File, msg) {
				t.Fatalf("the file differs: %d octets", len(got[1].File))
			}
		})
	}
}
