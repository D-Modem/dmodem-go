// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// c6Side is a scripted DTE on a class 6 engine. A sender sends all its
// pages after CONNECT FAX, each one with its RTC, then stays silent; a
// receiver sends a DC2 after CONNECT FAX and each second (#B1).
type c6Side struct {
	c2DTE
	c     *Class2
	pages []*t4.Page
	ticks int
}

// newC6Side makes a class 6 engine and its scripted DTE, with the
// settings that the AT commands give (V.17 at most, no ECM).
//
//   - t: the test, for the log.
//   - caller: the engine calls.
//   - id: #P.
//   - zb: #B (0 or 1).
//   - poll: #B2.
//   - pages: the pages to send (nil: the side receives).
//   - tag: the log's prefix.
func newC6Side(t *testing.T, caller bool, id string, zb int, poll bool, pages []*t4.Page, tag string) *c6Side {
	s := Class2Settings{Class: 6, Ident: id, PI: id, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, ZB: zb, ZPoll: poll}
	d := &c6Side{pages: pages}
	var log func(string, ...any)
	if testing.Verbose() {
		log = func(f string, a ...any) { t.Logf(tag+" "+f, a...) }
	}
	d.c = NewClass2(caller, 8000, &d.c2DTE, s, log)
	return d
}

// step runs the engine for a frame of n samples and the script.
func (d *c6Side) step(in, out []int16) {
	st := d.c.Process(in, out)
	if st != C1None {
		d.results = append(d.results, st)
	}
	if st == C1Connect && d.pages != nil {
		for _, p := range d.pages {
			d.in = append(d.in, pageOctets(p, 0)...)
		}
	}
	if d.pages == nil && d.c.set.ZB != 0 && len(d.results) > 0 {
		if d.ticks%50 == 0 {
			d.in = append(d.in, dc2)
		}
		d.ticks++
	}
}

// z6Pages decodes the pages in class 6 data: MH, the first bit of an
// octet its lowest, an RTC after each page.
func z6Pages(data []byte, fine bool) []*t4.Page {
	var ps []*t4.Page
	p := t4.NewPage(t4.Width, fine)
	rx := t4.NewRx(p, false)
	for _, ch := range data {
		for k := range 8 {
			if rx.Bit(int(ch>>k) & 1) {
				ps = append(ps, p)
				p = t4.NewPage(t4.Width, fine)
				rx = t4.NewRx(p, false)
			}
		}
	}
	return ps
}

// samePages checks that got has the rows of want.
func checkPages(t *testing.T, got, want []*t4.Page, text string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d pages, not %d:\n%s", len(got), len(want), printable(text))
	}
	for i, p := range got {
		if p.Rows != want[i].Rows || !bytes.Equal(p.Bits, want[i].Bits) {
			t.Errorf("page %d differs: %d rows, not %d", i, p.Rows, want[i].Rows)
		}
	}
}

// pageData returns the DTE's text after its line that starts with
// prefix, up to the DISCONNECT line.
func pageData(text, prefix string) string {
	i := strings.Index(text, prefix)
	if i < 0 {
		return ""
	}
	s := text[i:]
	s = s[strings.Index(s, "\r\n")+2:]
	if j := strings.LastIndex(s, "DISCONNECT"); j >= 0 {
		s = s[:j]
	}
	return s
}

// TestClass6 sends two pages from a class 6 caller to a class 6
// answerer, with #B0 and #B1: CONNECT FAX with the parameters and the
// other side's identity on both sides, the pages bit-exact, and
// DISCONNECT0 at the end.
func TestClass6(t *testing.T) {
	for _, zb := range []int{0, 1} {
		t.Run(fmt.Sprintf("#B%d", zb), func(t *testing.T) {
			pages := []*t4.Page{textPage(3, 300, true), textPage(4, 200, true)}
			a := newC6Side(t, true, "5551111", 0, false, pages, "snd")
			b := newC6Side(t, false, "5552222", zb, false, nil, "rcv")
			run6(a, b)
			at, bt := a.text.String(), b.text.String()
			wantA := "CONNECT FAX/S1440V1T0R0L2C7P5552222             \r\n"
			if !strings.Contains(at, wantA) || !strings.Contains(at, "DISCONNECT0P5552222") {
				t.Errorf("the sender's text:\n%s", printable(at))
			}
			params := "/S1440V1T0R0L2C7P5551111"
			prefix := "CONNECT FAX" + params
			if zb == 1 {
				prefix = params
				if !strings.Contains(bt, "CONNECT FAX\r\nZyXEL\r\n\r\n") {
					t.Errorf("no #B1 CONNECT FAX and ZyXEL:\n%s", printable(bt))
				}
			}
			if !strings.Contains(bt, "DISCONNECT0P5551111") {
				t.Errorf("the receiver's text:\n%s", printable(bt))
			}
			checkPages(t, z6Pages([]byte(pageData(bt, prefix)), true), pages, bt)
			if a.c.hangup != 0 || b.c.hangup != 0 {
				t.Errorf("hangup %d and %d", a.c.hangup, b.c.hangup)
			}
		})
	}
}

// TestClass6Poll polls a class 2.0 machine that has a document from a
// class 6 caller (#B2): its CONNECT FAX names the polled side, and its
// DTE gets the pages.
func TestClass6Poll(t *testing.T) {
	pages := []*t4.Page{textPage(5, 300, true), textPage(6, 200, true)}
	poller := newC6Side(t, true, "5551111", 0, true, nil, "poller")
	s := Class2Settings{Class: 20, Ident: "5552222", IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15, LP: 1}
	polled := newC2Side(t, false, s, pages, "polled")
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	for f := 0; f < 50*300 && !(poller.c.Ended() && polled.c.Ended()); f++ {
		poller.step(ain, aout)
		polled.step(t, bin, bout)
		copy(bin, aout)
		copy(ain, bout)
	}
	pt := poller.c2DTE.text.String()
	prefix := "CONNECT FAX/S1440V1T0R0L2C7P5552222"
	if !strings.Contains(pt, "DISCONNECT0P5552222") || !strings.Contains(polled.text.String(), "+FPI:\"5551111\"") {
		t.Errorf("the poller's text:\n%s\nthe polled side's:\n%s", printable(pt), printable(polled.text.String()))
	}
	checkPages(t, z6Pages([]byte(pageData(pt, prefix)), true), pages, pt)
}

// TestClass6NoData ends a class 6 call whose DTE sends no data after
// CONNECT FAX: DISCONNECT1 after 30 s.
func TestClass6NoData(t *testing.T) {
	a := newC6Side(t, true, "1", 0, false, []*t4.Page{}, "snd")
	a.pages = nil // (the sender sends nothing)
	b := newC6Side(t, false, "2", 0, false, nil, "rcv")
	run6(a, b)
	if at := a.text.String(); !strings.Contains(at, "CONNECT FAX/") || !strings.Contains(at, "DISCONNECT1P") {
		t.Errorf("the sender's text:\n%s", printable(at))
	}
}

// run6 runs two class 6 sides on one line until both ended, or 5
// minutes of line time.
func run6(a, b *c6Side) {
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	for f := 0; f < 50*300 && !(a.c.Ended() && b.c.Ended()); f++ {
		a.step(ain, aout)
		b.step(bin, bout)
		copy(bin, aout)
		copy(ain, bout)
	}
}
