// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package tiff

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// readPBM reads a binary PBM file (P4) into a page: 1 is black.
func readPBM(t *testing.T, path string) *t4.Page {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// "P4\n<w> <h>\n", then the rows
	f := strings.Fields(string(data[:min(len(data), 32)]))
	var w, h int
	if len(f) < 3 || f[0] != "P4" {
		t.Fatalf("%s: not P4", path)
	}
	for _, c := range f[1] {
		w = w*10 + int(c-'0')
	}
	for _, c := range f[2] {
		h = h*10 + int(c-'0')
	}
	stride := t4.Stride(w)
	rows := data[len(data)-h*stride:]
	p := t4.NewPage(w, true)
	for y := range h {
		p.AddRow(rows[y*stride : (y+1)*stride])
	}
	return p
}

// readAll returns all the pages of a TIFF file.
func readAll(t *testing.T, r *Reader) []*t4.Page {
	t.Helper()
	var pages []*t4.Page
	for {
		p, err := r.ReadPage()
		if errors.Is(err, io.EOF) {
			return pages
		}
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, p)
	}
}

// TestReadCodings reads the test page in the codings of libtiff (not
// compressed, MH, T.4 and T.6): the same rows as the PBM file.
func TestReadCodings(t *testing.T) {
	want := readPBM(t, "testdata/page.pbm")
	for _, name := range []string{"raw", "mh", "g3", "g4"} {
		r, err := Open("testdata/page-" + name + ".tif")
		if err != nil {
			t.Fatal(err)
		}
		pages := readAll(t, r)
		if len(pages) != 1 {
			t.Fatalf("%s: %d pages", name, len(pages))
		}
		p := pages[0]
		if p.Width != want.Width || p.Rows != want.Rows || !p.Fine || !bytes.Equal(p.Bits, want.Bits) {
			t.Errorf("%s: %dx%d fine %v, rows the same %v", name, p.Width, p.Rows, p.Fine, bytes.Equal(p.Bits, want.Bits))
		}
	}
}

// TestReadPix reads pages of 8-bit grey and RGB samples: colour pages at
// t4.Width, scaled, with the ramp above and white below.
func TestReadPix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		comps int
	}{{"grey", 1}, {"rgb", 3}} {
		r, err := Open("testdata/" + tc.name + ".tif")
		if err != nil {
			t.Fatal(err)
		}
		pages := readAll(t, r)
		if len(pages) != 1 {
			t.Fatalf("%s: %d pages", tc.name, len(pages))
		}
		p := pages[0]
		// 96 by 48 pels to 1728 wide: 18 times, 864 rows
		if p.Comps != tc.comps || p.Width != t4.Width || p.Rows != 864 {
			t.Fatalf("%s: comps %d, %dx%d", tc.name, p.Comps, p.Width, p.Rows)
		}
		// The ramp in the top half (black on the left), white below.
		at := func(y, x int) byte { return p.Pix[(y*p.Width+x)*p.Comps] }
		if at(400, 0) != 0 || at(400, p.Width-1) != 255 || at(800, 0) != 255 {
			t.Errorf("%s: pels %d, %d, %d", tc.name, at(400, 0), at(400, p.Width-1), at(800, 0))
		}
	}
}

// TestRoundTrip writes black and white pages (standard, fine, B4 with
// Wide) and a colour page, and reads them again: the same pages.
func TestRoundTrip(t *testing.T) {
	src := readPBM(t, "testdata/page.pbm")
	std := src.Clone()
	std.Fine = false
	b4 := t4.NewPage(t4.WidthB4, false)
	b4.Fit(src, 1)
	colour := t4.NewPage(t4.Width, true)
	pix := make([]byte, 64*32*3)
	for i := range pix {
		pix[i] = byte(i * 7)
	}
	colour.SetPix(pix, 3, 64, 32)
	in := []*t4.Page{src, std, b4, colour}

	path := filepath.Join(t.TempDir(), "doc.tif")
	w, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range in {
		if err := w.WritePage(p); err != nil {
			t.Fatal(err)
		}
	}
	// (a binary file is no page)
	if err := w.WritePage(&t4.Page{File: []byte("x")}); err != nil || w.Pages() != len(in) {
		t.Fatalf("binary file: %v, %d pages", err, w.Pages())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r.Wide = true
	out := readAll(t, r)
	if len(out) != len(in) {
		t.Fatalf("%d pages, want %d", len(out), len(in))
	}
	for i, p := range out {
		q := in[i]
		same := bytes.Equal(p.Bits, q.Bits) && bytes.Equal(p.Pix, q.Pix)
		if p.Width != q.Width || p.Rows != q.Rows || p.Fine != q.Fine || p.Comps != q.Comps || !same {
			t.Errorf("page %d: %dx%d fine %v comps %d, the same %v", i, p.Width, p.Rows, p.Fine, p.Comps, same)
		}
	}
	// Without Wide, the B4 page is scaled to A4.
	r, _ = Open(path)
	if out = readAll(t, r); out[2].Width != t4.Width {
		t.Errorf("B4 page %d pels without Wide", out[2].Width)
	}
}

// TestIFDCycle reads a file whose first IFD links back to itself: one
// page, not the same page again and again.
func TestIFDCycle(t *testing.T) {
	data, err := os.ReadFile("testdata/page-g4.tif")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Clone(data)
	r, _ := NewReader(data)
	ifd := uint64(r.next)
	n := uint64(r.get16(ifd))
	copy(data[ifd+2+n*12:], data[4:8])
	r, _ = NewReader(data)
	if pages := readAll(t, r); len(pages) != 1 {
		t.Errorf("%d pages", len(pages))
	}
}

// TestNotTIFF checks that the reader refuses other files.
func TestNotTIFF(t *testing.T) {
	for _, d := range [][]byte{nil, []byte("P4\n1 1\n\x00"), []byte("II\x2b\x00\x08\x00\x00\x00")} {
		if _, err := NewReader(d); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", d, err)
		}
	}
}
