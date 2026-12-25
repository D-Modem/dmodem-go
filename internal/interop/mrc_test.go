// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t44"
)

// mrcCases are the settings of T.44 calls, as colourCases has them.
var mrcCases = []struct {
	name           string
	sndGo, rcvGo   fax.Config
	sndCpp, rcvCpp []string
	mrc, mode      []int // the T.44 coding and mode of each page
}{
	{"mode 4", fax.Config{ECM: true, MRCBW: true}, fax.Config{ECM: true},
		[]string{"-e", "-w"}, []string{"-e"}, []int{2, 1, 3}, []int{4, 4, 4}},
	{"mode 4 lossy", fax.Config{ECM: true, MRCBW: true, MRCJBIG2: t44.JBIG2Match | t44.JBIG2Refine}, fax.Config{ECM: true},
		[]string{"-e", "-w", "-J", "3"}, []string{"-e"}, []int{2, 1, 3}, []int{4, 4, 4}},
	{"mode 3", fax.Config{ECM: true, MRCBW: true}, fax.Config{ECM: true, MRCMax: 3},
		[]string{"-e", "-w"}, []string{"-e", "-x", "3"}, []int{2, 1, 3}, []int{3, 3, 3}},
	{"mode 1", fax.Config{ECM: true, MRCBW: true}, fax.Config{ECM: true, MRCMax: 1},
		[]string{"-e", "-w"}, []string{"-e", "-x", "1"}, []int{2, 1, 3}, []int{1, 1, 1}},
	{"mode 2 YCC", fax.Config{ECM: true, MRCYCC: true}, fax.Config{ECM: true, MRCMax: 2},
		[]string{"-e", "-Y"}, []string{"-e", "-x", "2"}, []int{2, 1, 0}, []int{2, 2, 0}},
	{"no MRC", fax.Config{ECM: true, MRCBW: true}, fax.Config{ECM: true, NoMRC: true},
		[]string{"-e", "-w"}, []string{"-e", "-M"}, []int{0, 0, 0}, []int{0, 0, 0}},
}

// mrcPages are the pages of each T.44 call: rows of black letters over a
// light picture with noise, in colour and in grey, and the grey page in
// black and white at standard resolution.
func mrcPages() []*t4.Page {
	w := t4.Width
	letters := func(rows, comps int) []byte {
		pix := make([]byte, w*rows*comps)
		rnd := rand.New(rand.NewPCG(7, 7))
		for i := range w * rows {
			x, y := i%w, i/w
			for c := range comps {
				pix[i*comps+c] = byte(200 + (x*30/w+y*20/rows+c*7)%40 + rnd.IntN(12))
			}
		}
		for top := 12; top+20 < rows; top += 40 {
			for left := 30; left+14 < w-30; left += 14 {
				shape := rnd.IntN(64)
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
		return pix
	}
	colour, grey := t4.NewPage(w, true), t4.NewPage(w, true)
	colour.SetPix(letters(300, 3), 3, w, 300)
	grey.SetPix(letters(200, 1), 1, w, 200)
	bw := t4.NewPage(w, false)
	bw.SetPix(letters(250, 1), 1, w, 250)
	bw.Comps, bw.Pix = 0, nil
	return []*t4.Page{colour, grey, bw}
}

// cppMRC returns the T.44 coding and mode of the PAGE lines of the C++
// machine.
func cppMRC(p *faxPeer) (mrc, mode []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, line := range strings.Split(p.log.String(), "\n") {
		var n, rows, bad, comps, j, k, c, m int
		if got, _ := fmt.Sscanf(line, "PAGE %d %d %d %d %d %d %d %d", &n, &rows, &bad, &comps, &j, &k, &c, &m); got == 8 {
			mrc, mode = append(mrc, c), append(mode, m)
		}
	}
	return mrc, mode
}

// TestMRCGoToCpp sends T.44 pages from the Go fax machine to the C++ one.
// The pages that come are the ones that a Go receiver gets, bit for bit,
// and the C++ machine tells the coding and the mode that the Go one
// chose.
func TestMRCGoToCpp(t *testing.T) {
	for _, c := range mrcCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			p := startFaxPeer(t, append(c.rcvCpp, "receive", filepath.Join(dir, "page"))...)
			pages, next := mrcPages(), 0
			cfg := c.sndGo
			cfg.Sending, cfg.Ident = true, "+1 555 0100"
			cfg.NextPage = func() *t4.Page {
				if next == len(pages) {
					return nil
				}
				next++
				return pages[next-1]
			}
			m := fax.New(cfg)
			runFax(t, m, p, 20)
			if s := m.Status(); s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			want := goToGo(t, c.sndGo, c.rcvGo, mrcPages())
			var got []*t4.Page
			for i, w := range want {
				ext := map[int]string{0: "pbm", 1: "pgm", 3: "ppm"}[w.Comps]
				got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.%s", i+1, ext))))
			}
			checkColourPages(t, got, want)
			mrc, mode := cppMRC(p)
			if fmt.Sprint(mrc, mode) != fmt.Sprint(c.mrc, c.mode) {
				t.Fatalf("C++ MRC %v mode %v, want %v %v", mrc, mode, c.mrc, c.mode)
			}
		})
	}
}

// TestMRCCppToGo sends T.44 pages from the C++ fax machine to the Go one:
// they come as from a Go sender, bit for bit.
func TestMRCCppToGo(t *testing.T) {
	for _, c := range mrcCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			args := append([]string{}, c.sndCpp...)
			args = append(args, "send")
			for i, pg := range mrcPages() {
				path := filepath.Join(dir, fmt.Sprintf("in%d.pnm", i+1))
				writePBM(t, path, pg)
				args = append(args, path)
			}
			p := startFaxPeer(t, args...)
			var got []*t4.Page
			var mrc, mode []int
			cfg := c.rcvGo
			cfg.Ident = "+1 555 0199"
			var m *fax.Machine
			cfg.PageReceived = func(pg *t4.Page) {
				got = append(got, pg)
				s := m.Status()
				mrc, mode = append(mrc, s.MRC), append(mode, s.MRCMode)
			}
			m = fax.New(cfg)
			runFax(t, m, p, 20)
			if s := m.Status(); s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			checkColourPages(t, got, goToGo(t, c.sndGo, c.rcvGo, mrcPages()))
			if fmt.Sprint(mrc, mode) != fmt.Sprint(c.mrc, c.mode) {
				t.Fatalf("Go MRC %v mode %v, want %v %v", mrc, mode, c.mrc, c.mode)
			}
		})
	}
}
