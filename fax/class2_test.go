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

// c2DTE is a scripted DTE for a class 2 engine: its bytes to the engine,
// and what the engine wrote and reported.
type c2DTE struct {
	in      []byte
	text    bytes.Buffer
	results []Class1Status
}

// NextByte gives the engine the DTE's next byte.
func (d *c2DTE) NextByte() (byte, bool) {
	if len(d.in) == 0 {
		return 0, false
	}
	b := d.in[0]
	d.in = d.in[1:]
	return b, true
}

// WriteDTE takes the engine's text.
func (d *c2DTE) WriteDTE(b []byte) { d.text.Write(b) }

// mhPage returns p as the DTE sends it: MH with EOLs, the first bit of
// an octet its lowest, <DLE> doubled, then <DLE><ETX>.
func mhPage(p *t4.Page) []byte {
	d := pageOctets(p, octDLE)
	return append(d, dle, etx)
}

// c2Side is a scripted DTE on a class 2 engine. A sender sends +FDT and
// a page for each page, then +FET (2 after the last); a receiver sends
// +FDR until the hangup status came. A caller with no pages polls
// (+FDR after the DIS).
type c2Side struct {
	c2DTE
	c     *Class2
	s     Class2Settings
	pages []*t4.Page
	sent  int
	sStep int // sender: 1 +FDT, 2 the page went, 3 +FET
	// pageData, when set, is the first page's data as the DTE sends
	// it (else mhPage's)
	pageData []byte
	send     bool
	recvOK   bool // receiver: the hangup status came
}

// newC2Side makes an engine and its scripted DTE.
//
//   - t: the test, for the log.
//   - caller: the engine calls.
//   - s: the settings.
//   - pages: the pages to send (nil: the side receives).
//   - tag: the log's prefix.
func newC2Side(t *testing.T, caller bool, s Class2Settings, pages []*t4.Page, tag string) *c2Side {
	d := &c2Side{s: s, pages: pages, send: pages != nil}
	var log func(string, ...any)
	if testing.Verbose() {
		log = func(f string, a ...any) { t.Logf(tag+" "+f, a...) }
	}
	d.c = NewClass2(caller, 8000, &d.c2DTE, s, log)
	return d
}

// step runs the engine for a frame and the script on its result.
func (d *c2Side) step(t *testing.T, in, out []int16) {
	st := d.c.Process(in, out)
	if st == C1None {
		return
	}
	d.results = append(d.results, st)
	text := d.text.String()
	if !d.send {
		switch {
		case st == C1Connect:
			d.in = append(d.in, dc2)
		case st == C1OK && !d.recvOK:
			d.recvOK = strings.Contains(text, "+FET:2") || strings.Contains(text, "+FHS") ||
				strings.Contains(text, "+FHNG")
			if r := d.c.Command(CmdFDR, 0, d.s); r != 1 {
				t.Fatalf("+FDR: %d", r)
			}
		}
		return
	}
	switch {
	case st == C1OK && (d.sStep == 0 || d.sStep == 3):
		// the DIS (or DTC), or a page confirmed: the next page
		if d.sent < len(d.pages) {
			if r := d.c.Command(CmdFDT, 0, d.s); r != 1 {
				t.Fatalf("+FDT: %d", r)
			}
			d.sStep = 1
		}
	case st == C1Connect && d.sStep == 1:
		if d.sent == 0 && d.pageData != nil {
			d.in = append(d.in, d.pageData...)
		} else {
			d.in = append(d.in, mhPage(d.pages[d.sent])...)
		}
		d.sStep = 2
	case st == C1OK && d.sStep == 2:
		d.sent++
		post := 0
		if d.sent == len(d.pages) {
			post = 2
		}
		d.c.Command(CmdFET, post, d.s)
		d.sStep = 3
	}
}

// runSides runs two scripted sides on one line until both engines
// ended, or 5 minutes of line time.
func runSides(t *testing.T, a, b *c2Side) {
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	for f := 0; f < 50*300 && !(a.c.Ended() && b.c.Ended()); f++ {
		a.step(t, ain, aout)
		b.step(t, bin, bout)
		copy(bin, aout)
		copy(ain, bout)
	}
}

// runClass2 runs a class 2 sender against a class 2 receiver: the
// sender's DTE sends pages, the receiver's takes them. It returns the
// text of the sender's DTE and the receiver's.
func runClass2(t *testing.T, class int, pages []*t4.Page, ecm bool) (string, string) {
	t.Helper()
	s := Class2Settings{Class: class, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15}
	if ecm {
		s.IS[5] = 2
	}
	sn, rn := s, s
	sn.Ident, rn.Ident = "111", "222"
	snd := newC2Side(t, true, sn, pages, "snd")
	rcv := newC2Side(t, false, rn, nil, "rcv")
	runSides(t, snd, rcv)
	return snd.text.String(), rcv.text.String()
}

// pagesOf returns the pages in the receiver DTE's text: each from the
// CONNECT data to <DLE><ETX>.
func pagesOf(text string) []*t4.Page {
	var ps []*t4.Page
	for {
		i := strings.Index(text, string([]byte{dle, etx}))
		if i < 0 {
			return ps
		}
		raw := []byte(text[:i])
		// the data starts after the last line before it
		if j := strings.LastIndex(text[:i], "OK\r\n"); j >= 0 {
			raw = raw[j+4:]
		}
		var d []byte
		for k := 0; k < len(raw); k++ {
			if raw[k] == dle && k+1 < len(raw) && raw[k+1] == dle {
				k++
			}
			d = append(d, raw[k])
		}
		p := t4.NewPage(t4.Width, true)
		p.Decode(d, t4.CompT4, 0, false, 0)
		ps = append(ps, p)
		text = text[i+2:]
	}
}

// TestClass2 sends pages from a class 2 engine to another, in classes 2
// and 2.0, with and without ECM.
func TestClass2(t *testing.T) {
	for _, class := range []int{20, 2} {
		for _, ecm := range []bool{false, true} {
			t.Run(fmt.Sprintf("class %d ECM %v", class, ecm), func(t *testing.T) {
				pages := []*t4.Page{textPage(1, 300, true), textPage(2, 200, true)}
				st, rt := runClass2(t, class, pages, ecm)
				t.Logf("sender:\n%s", printable(st))
				fcs := "+FCS:"
				hs := "+FHS:00"
				if class == 2 {
					fcs, hs = "+FDCS:", "+FHNG:0"
				}
				for _, want := range []string{fcs, hs} {
					if !strings.Contains(st, want) {
						t.Errorf("the sender's text has no %q", want)
					}
					if !strings.Contains(rt, want) {
						t.Errorf("the receiver's text has no %q:\n%s", want, printable(rt))
					}
				}
				got := pagesOf(rt)
				if len(got) != len(pages) {
					t.Fatalf("%d pages, want %d:\n%s", len(got), len(pages), printable(rt))
				}
				for i, p := range got {
					if p.Rows != pages[i].Rows || !bytes.Equal(p.Bits, pages[i].Bits) {
						t.Errorf("page %d: %d rows, want %d (equal %v)", i, p.Rows, pages[i].Rows,
							bytes.Equal(p.Bits, pages[i].Bits))
					}
				}
			})
		}
	}
}

// printable returns the text with the control characters as <xx>,
// and the page data cut out.
func printable(s string) string {
	var b strings.Builder
	n := 0
	for _, c := range []byte(s) {
		switch {
		case c == '\r':
		case c == '\n' || (c >= 32 && c < 127):
			b.WriteByte(c)
			n = 0
		default:
			if n++; n < 4 {
				fmt.Fprintf(&b, "<%02x>", c)
			}
		}
	}
	return b.String()
}

// TestClass2Poll has a class 2.0 caller poll a class 2.0 answerer with
// +FLP=1 (and a class 2 pair): the DIS gives +FPO, the caller's +FDR
// sends the CIG, SEP, PWD and the DTC, the answerer's DTE gets +FPI,
// +FPA, +FPW, +FNC and +FTC and sends the pages with +FDT.
func TestClass2Poll(t *testing.T) {
	for _, class := range []int{20, 2} {
		for _, ecm := range []bool{false, true} {
			t.Run(fmt.Sprintf("class %d ECM %v", class, ecm), func(t *testing.T) {
				s := Class2Settings{Class: class, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15}
				if ecm {
					s.IS[5] = 2
				}
				pages := []*t4.Page{textPage(3, 300, true), textPage(4, 200, true)}
				pn, an := s, s
				pn.Ident, pn.PI, pn.PA, pn.PW, pn.NS = "111", "333", "77", "secret", []byte{0xb5, 0, 1}
				an.Ident, an.LP, an.AP, an.NS = "222", 1, [3]int{1, 1, 1}, []byte{0xb5, 0, 2}
				poller := newC2Side(t, true, pn, nil, "poller")
				polled := newC2Side(t, false, an, pages, "polled")
				runSides(t, poller, polled)
				pt, at := poller.text.String(), polled.text.String()
				want := map[string][]string{
					"poller": {"+FPO", "+FNF:B5 00 02", "+FCI:\"222\"", "+FTI:\"222\"", "+FCS:", "+FHS:00"},
					"polled": {"+FNC:B5 00 01", "+FPW:\"secret\"", "+FPA:\"77\"", "+FPI:\"333\"", "+FTC:", "+FHS:00"},
				}
				if class == 2 {
					want = map[string][]string{
						"poller": {"+FPOLL", "+FCSI:\"222\"", "+FTSI:\"222\"", "+FDCS:", "+FHNG:0"},
						"polled": {"+FCIG:\"333\"", "+FDTC:", "+FHNG:0"},
					}
				}
				for who, text := range map[string]string{"poller": pt, "polled": at} {
					for _, w := range want[who] {
						if !strings.Contains(text, w) {
							t.Errorf("the %s's text has no %q:\n%s", who, w, printable(text))
						}
					}
				}
				got := pagesOf(pt)
				if len(got) != len(pages) {
					t.Fatalf("%d pages:\n%s", len(got), printable(pt))
				}
				for i, p := range got {
					if !bytes.Equal(p.Bits, pages[i].Bits) {
						t.Errorf("page %d differs", i)
					}
				}
			})
		}
	}
}

// TestClass2Interrupt runs a procedure interrupt between two class 2.0
// engines with +FIE=1 (T.32 8.3.3.8, 8.3.4.8): the sender's page ends
// with <DLE><pri>, so its +FET=0 sends PRI-MPS; the receiver's DTE gets
// +FET:3, and its +FDR with +FPS=5 answers PIP. Both get +FVO, then ATA
// on the receiver and ATD on the sender start phase B again, and the
// second page goes.
func TestClass2Interrupt(t *testing.T) {
	for _, ecm := range []bool{false, true} {
		t.Run(fmt.Sprintf("ECM %v", ecm), func(t *testing.T) {
			s := Class2Settings{Class: 20, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15, IE: 1, PS: 1}
			if ecm {
				s.IS[5] = 2
			}
			pages := []*t4.Page{textPage(5, 300, true), textPage(6, 200, true)}
			sn, rn := s, s
			sn.Ident, rn.Ident = "111", "222"
			a := newC2Side(t, true, sn, pages, "snd")
			b := newC2Side(t, false, rn, nil, "rcv")
			cmd := func(d *c2Side, c Class2Cmd, param int, set Class2Settings) {
				t.Helper()
				if r := d.c.Command(c, param, set); r != 1 {
					t.Fatalf("command %d: %d; status %+v\n%s", c, r, d.c.t30.Status(), printable(d.text.String()))
				}
			}
			// The sender's steps: 0 the call, 1 +FDT, 2 the page, 3
			// +FET, 4 ATD after +FVO, then as at 0.
			aStep, aResumed, bResumed, bAsked := 0, false, false, false
			const n = 160
			ain, aout := make([]int16, n), make([]int16, n)
			bin, bout := make([]int16, n), make([]int16, n)
			for f := 0; f < 50*300 && !(a.c.Ended() && b.c.Ended()); f++ {
				switch st := a.c.Process(ain, aout); {
				case st == C1OK && (aStep == 0 || aStep == 4):
					cmd(a, CmdFDT, 0, sn)
					aStep = 1
				case st == C1Connect && aStep == 1:
					d := mhPage(pages[a.sent])
					if a.sent == 0 {
						// <DLE><pri> before <DLE><ETX>
						d = append(d[:len(d)-2], dle, '!', dle, etx)
					}
					a.in = append(a.in, d...)
					aStep = 2
				case st == C1OK && aStep == 2:
					a.sent++
					post := 0
					if a.sent == len(pages) {
						post = 2
					}
					cmd(a, CmdFET, post, sn)
					aStep = 3
				case st == C1OK && aStep == 3 && !aResumed && strings.Contains(a.text.String(), "+FVO"):
					aResumed = true
					if !bResumed {
						// (the receiver answers first)
						aStep = 5
						break
					}
					cmd(a, CmdResume, 0, sn)
					aStep = 4
				case st == C1OK && aStep == 3:
					// the page confirmed: the next one
					if a.sent < len(pages) {
						cmd(a, CmdFDT, 0, sn)
						aStep = 1
					}
				}
				if aStep == 5 && bResumed {
					cmd(a, CmdResume, 0, sn)
					aStep = 4
				}
				switch st := b.c.Process(bin, bout); {
				case st == C1Connect:
					b.in = append(b.in, dc2)
				case st == C1OK && strings.Contains(b.text.String(), "+FVO") && !bResumed:
					cmd(b, CmdResume, 1, rn)
					bResumed = true
				case st == C1OK && !strings.Contains(b.text.String(), "+FHS"):
					set := rn
					if strings.Contains(b.text.String(), "+FET:3") && !bAsked {
						// +FPS=5: PIP
						set.PS = 5
						bAsked = true
					}
					cmd(b, CmdFDR, 0, set)
				}
				copy(bin, aout)
				copy(ain, bout)
			}
			at, bt := a.text.String(), b.text.String()
			for who, text := range map[string]string{"sender": at, "receiver": bt} {
				for _, w := range []string{"+FVO", "+FHS:00"} {
					if !strings.Contains(text, w) {
						t.Errorf("the %s's text has no %q:\n%s", who, w, printable(text))
					}
				}
			}
			if !strings.Contains(bt, "+FET:3") {
				t.Errorf("no +FET:3:\n%s", printable(bt))
			}
			got := pagesOf(bt)
			if len(got) != len(pages) {
				t.Fatalf("%d pages:\n%s", len(got), printable(bt))
			}
			for i, p := range got {
				if !bytes.Equal(p.Bits, pages[i].Bits) {
					t.Errorf("page %d differs", i)
				}
			}
		})
	}
}

// TestClass2PartialPages: +FFC's lnc 2 (T.32 8.5.3.6) divides a page
// longer than the session's length into partial pages, each one after
// MPS. The receiver's +FIS ln 0 (A4) makes the session A4: a fine page
// of 2500 rows goes as 2286 rows (297 mm at 7.7 rows a mm) and 214.
// With lnc 1 the page is refused: hangup status 46.
func TestClass2PartialPages(t *testing.T) {
	for _, lnc := range []int{2, 1} {
		t.Run(fmt.Sprintf("lnc %d", lnc), func(t *testing.T) {
			s := Class2Settings{Class: 20, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15}
			sn, rn := s, s
			sn.Ident, sn.FFC = "111", [4]int{0, 0, lnc, 0}
			rn.Ident, rn.IS[3] = "222", 0
			page := textPage(7, 2500, true)
			d := mhPage(page)
			if lnc == 1 {
				// the page says it is longer than A4: <DLE>e (ln 2)
				d = append([]byte{dle, 'e'}, d...)
			}
			snd := newC2Side(t, true, sn, []*t4.Page{page}, "snd")
			snd.pageData = d
			rcv := newC2Side(t, false, rn, nil, "rcv")
			runSides(t, snd, rcv)
			st, rt := snd.text.String(), rcv.text.String()
			if lnc == 1 {
				if !strings.Contains(st, "+FHS:46") {
					t.Fatalf("no +FHS:46:\n%s", printable(st))
				}
				return
			}
			got := pagesOf(rt)
			if len(got) != 2 || got[0].Rows != 2286 || got[1].Rows != 214 {
				t.Fatalf("%d pages:\n%s", len(got), printable(rt))
			}
			if !strings.Contains(rt, "+FET:0") || !strings.Contains(rt, "+FET:2") || !strings.Contains(st, "+FHS:00") {
				t.Errorf("sender:\n%s\nreceiver:\n%s", printable(st), printable(rt))
			}
			stride := t4.Stride(page.Width)
			if !bytes.Equal(got[0].Bits[:2286*stride], page.Bits[:2286*stride]) ||
				!bytes.Equal(got[1].Bits[:214*stride], page.Bits[2286*stride:2500*stride]) {
				t.Errorf("the parts differ from the page")
			}
		})
	}
}

// TestClass2PollV34 polls between two class 2.0 engines on V.34
// half-duplex: the poller's +FSP=1 makes its V.8 say that it polls, so
// the polled side sends the primary channel, and the poller's +FDR
// sends the DTC on the control channel.
func TestClass2PollV34(t *testing.T) {
	s := Class2Settings{Class: 20, IS: [8]int{1, 13, 0, 2, 0, 2, 0, 0}, NR: 15}
	pages := []*t4.Page{textPage(7, 300, true), textPage(8, 200, true)}
	pn, an := s, s
	pn.Ident, pn.SP = "111", 1
	an.Ident, an.LP = "222", 1
	poller := newC2Side(t, true, pn, nil, "poller")
	polled := newC2Side(t, false, an, pages, "polled")
	runSides(t, poller, polled)
	pt, at := poller.text.String(), polled.text.String()
	for who, w := range map[string][]string{"poller": {"+FPO", "+FHS:00"}, "polled": {"+FTC:", "+FHS:00"}} {
		text := pt
		if who == "polled" {
			text = at
		}
		for _, x := range w {
			if !strings.Contains(text, x) {
				t.Errorf("the %s's text has no %q:\n%s", who, x, printable(text))
			}
		}
	}
	// (the session on V.34: +FCS's br above 5)
	if !strings.Contains(pt, "+FCS:1,13,") {
		t.Errorf("no V.34 session:\n%s", printable(pt))
	}
	got := pagesOf(pt)
	if len(got) != len(pages) {
		t.Fatalf("%d pages:\n%s", len(got), printable(pt))
	}
	for i, p := range got {
		if !bytes.Equal(p.Bits, pages[i].Bits) {
			t.Errorf("page %d differs", i)
		}
	}
}
