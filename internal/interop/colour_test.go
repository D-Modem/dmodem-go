// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// colourCases are the settings of colour calls: each machine as a
// sender and as a receiver, in Go and in C++ (dmodem-faxpeer options).
var colourCases = []struct {
	name           string
	sndGo, rcvGo   fax.Config
	sndCpp, rcvCpp []string
	jpeg, t43      []int // the coding of each page: JPEG and T.43 (2 colour, 1 grey)
}{
	{"JPEG and T.43", fax.Config{ECM: true}, fax.Config{ECM: true},
		[]string{"-e"}, []string{"-e"}, []int{2, 0, 0}, []int{0, 2, 1}},
	{"JPEG only", fax.Config{ECM: true}, fax.Config{ECM: true, NoT43: true, NoMRC: true},
		[]string{"-e"}, []string{"-e", "-k", "-M"}, []int{2, 2, 1}, []int{0, 0, 0}},
	{"JPEG 12 bits", fax.Config{ECM: true, JPEGBits: 12}, fax.Config{ECM: true, NoT43: true, NoMRC: true},
		[]string{"-e", "-2"}, []string{"-e", "-k", "-M"}, []int{2, 2, 1}, []int{0, 0, 0}},
	{"JPEG sYCC", fax.Config{ECM: true, JPEGYCC: true}, fax.Config{ECM: true, NoT43: true, NoMRC: true},
		[]string{"-e", "-y"}, []string{"-e", "-k", "-M"}, []int{2, 2, 2}, []int{0, 0, 0}},
	{"no colour", fax.Config{ECM: true}, fax.Config{ECM: true, NoColour: true},
		[]string{"-e"}, []string{"-e", "-c"}, []int{0, 0, 0}, []int{0, 0, 0}},
}

// colourPages are the pages of each colour call: a smooth colour page
// (JPEG), a colour page of four colours (T.43) and a grey page of 8
// levels (T.43 grey).
func colourPages() []*t4.Page {
	w := t4.Width
	smooth, bands := make([]byte, w*300*3), make([]byte, w*200*3)
	grey := make([]byte, w*150)
	rnd := rand.New(rand.NewPCG(3, 3))
	cols := [][3]byte{{255, 255, 255}, {200, 30, 30}, {20, 120, 220}, {0, 0, 0}}
	for i := range w * 300 {
		x, y := i%w, i/w
		s := smooth[i*3:]
		s[0], s[1], s[2] = byte(x*255/w), byte(y*255/300), byte(100+rnd.IntN(40))
	}
	for i := range w * 200 {
		copy(bands[i*3:], cols[(i%w/100+i/w/50)%4][:])
	}
	for i := range grey {
		grey[i] = byte((i%w)/216*36 + 3)
	}
	var pages []*t4.Page
	for _, s := range []struct {
		pix   []byte
		comps int
	}{{smooth, 3}, {bands, 3}, {grey, 1}} {
		p := t4.NewPage(w, true)
		p.SetPix(s.pix, s.comps, w, len(s.pix)/s.comps/w)
		pages = append(pages, p)
	}
	return pages
}

// goToGo runs a call between two Go machines, as runFax does, and
// returns the pages that the receiver got.
//
//   - snd, rcv: the configurations of the machines.
//   - pages: the pages to send.
func goToGo(t *testing.T, snd, rcv fax.Config, pages []*t4.Page) []*t4.Page {
	t.Helper()
	var got []*t4.Page
	next := 0
	snd.Sending = true
	snd.NextPage = func() *t4.Page {
		if next == len(pages) {
			return nil
		}
		next++
		return pages[next-1]
	}
	rcv.PageReceived = func(p *t4.Page) { got = append(got, p) }
	a, b := fax.New(snd), fax.New(rcv)
	rnd := rand.New(rand.NewPCG(5, 5))
	const n = 160
	ain, aout, bin, bout := make([]int16, n), make([]int16, n), make([]int16, n), make([]int16, n)
	for f := 0; f < 50*600 && !(a.Status().Done && b.Status().Done); f++ {
		a.Process(ain, aout)
		b.Process(bin, bout)
		lineG711(bin, aout, 20, rnd)
		lineG711(ain, bout, 20, rnd)
	}
	if a.Status().Result != fax.OK || b.Status().Result != fax.OK {
		t.Fatalf("Go to Go: sender %+v, receiver %+v", a.Status(), b.Status())
	}
	return got
}

// checkColourPages checks the received pages against what a Go receiver
// gets from a Go sender: the same samples (and rows), bit for bit, which
// tells that the coders of both are the same.
//
//   - got: the pages that came.
//   - want: the pages that the Go to Go call gave.
func checkColourPages(t *testing.T, got, want []*t4.Page) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d pages, want %d", len(got), len(want))
	}
	for i, p := range got {
		w := want[i]
		if p.Comps != w.Comps || p.Rows != w.Rows || p.Width != w.Width || p.BadRows != 0 {
			t.Fatalf("page %d: %dx%d of %d components, %d bad; want %dx%d of %d",
				i+1, p.Width, p.Rows, p.Comps, p.BadRows, w.Width, w.Rows, w.Comps)
		}
		if !bytes.Equal(p.Pix, w.Pix) || !bytes.Equal(p.Bits, w.Bits) {
			diff := 0
			for k := range min(len(p.Pix), len(w.Pix)) {
				diff = max(diff, int(p.Pix[k])-int(w.Pix[k]), int(w.Pix[k])-int(p.Pix[k]))
			}
			t.Fatalf("page %d differs (samples by %d at most)", i+1, diff)
		}
	}
}

// cppPageCodings returns the JPEG and T.43 values of the PAGE lines of
// the C++ machine.
func cppPageCodings(p *faxPeer) (jpeg, t43 []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, line := range strings.Split(p.log.String(), "\n") {
		var n, rows, bad, comps, j, k int
		if c, _ := fmt.Sscanf(line, "PAGE %d %d %d %d %d %d", &n, &rows, &bad, &comps, &j, &k); c == 6 {
			jpeg, t43 = append(jpeg, j), append(t43, k)
		}
	}
	return jpeg, t43
}

// TestColourGoToCpp sends colour and grey pages from the Go fax machine
// to the C++ one. The pages that come are the ones that a Go receiver
// gets, and the C++ machine tells the coding that the Go one chose.
func TestColourGoToCpp(t *testing.T) {
	for _, c := range colourCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			p := startFaxPeer(t, append(c.rcvCpp, "receive", filepath.Join(dir, "page"))...)
			pages, next := colourPages(), 0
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
			want := goToGo(t, c.sndGo, c.rcvGo, colourPages())
			var got []*t4.Page
			for i, w := range want {
				ext := map[int]string{0: "pbm", 1: "pgm", 3: "ppm"}[w.Comps]
				got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.%s", i+1, ext))))
			}
			checkColourPages(t, got, want)
			jpeg, t43 := cppPageCodings(p)
			if fmt.Sprint(jpeg, t43) != fmt.Sprint(c.jpeg, c.t43) {
				t.Fatalf("C++ JPEG %v T.43 %v, want %v %v", jpeg, t43, c.jpeg, c.t43)
			}
		})
	}
}

// TestColourCppToGo sends colour and grey pages from the C++ fax machine
// to the Go one: they come as from a Go sender.
func TestColourCppToGo(t *testing.T) {
	for _, c := range colourCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			args := append([]string{}, c.sndCpp...)
			args = append(args, "send")
			for i, pg := range colourPages() {
				path := filepath.Join(dir, fmt.Sprintf("in%d.ppm", i+1))
				writePBM(t, path, pg)
				args = append(args, path)
			}
			p := startFaxPeer(t, args...)
			var got []*t4.Page
			var jpeg, t43 []int
			cfg := c.rcvGo
			cfg.Ident = "+1 555 0199"
			var m *fax.Machine
			cfg.PageReceived = func(pg *t4.Page) {
				got = append(got, pg)
				s := m.Status()
				jpeg, t43 = append(jpeg, s.JPEG), append(t43, s.T43)
			}
			m = fax.New(cfg)
			runFax(t, m, p, 20)
			if s := m.Status(); s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			checkColourPages(t, got, goToGo(t, c.sndGo, c.rcvGo, colourPages()))
			if fmt.Sprint(jpeg, t43) != fmt.Sprint(c.jpeg, c.t43) {
				t.Fatalf("Go JPEG %v T.43 %v, want %v %v", jpeg, t43, c.jpeg, c.t43)
			}
		})
	}
}
