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
	d := pageOctets(p, false)
	return append(d, dle, etx)
}

// runClass2 runs a class 2 sender against a class 2 receiver: the sender's
// DTE sends pages, the receiver's takes them. It returns the receiver
// DTE's text and the pages decoded from it.
func runClass2(t *testing.T, class int, pages []*t4.Page, ecm bool) (string, string) {
	t.Helper()
	s := Class2Settings{Class: class, IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15}
	if ecm {
		s.IS[5] = 2
	}
	var sd, rd c2DTE
	sn := s
	sn.Ident = "111"
	rn := s
	rn.Ident = "222"
	var logS, logR func(string, ...any)
	if testing.Verbose() {
		logS = func(f string, a ...any) { t.Logf("snd "+f, a...) }
		logR = func(f string, a ...any) { t.Logf("rcv "+f, a...) }
	}
	snd := NewClass2(true, 8000, &sd, sn, logS)
	rcv := NewClass2(false, 8000, &rd, rn, logR)
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	// The sender's script: after the call's OK, +FDT and its page, then
	// +FET; the receiver's: after the call's OK, +FDR until the last.
	sStep, page := 0, 0
	rDone := false
	for f := 0; f < 50*300 && !(snd.Ended() && rcv.Ended()); f++ {
		if st := snd.Process(ain, aout); st != C1None {
			sd.results = append(sd.results, st)
			switch {
			case st == C1OK && sStep == 0, st == C1OK && sStep == 3:
				// the DIS, or a page confirmed: the next page
				if page < len(pages) {
					if r := snd.Command(CmdFDT, 0, sn); r != 1 {
						t.Fatalf("+FDT: %d", r)
					}
					sStep = 1
				}
			case st == C1Connect && sStep == 1:
				sd.in = append(sd.in, mhPage(pages[page])...)
				sStep = 2
			case st == C1OK && sStep == 2:
				page++
				post := 0
				if page == len(pages) {
					post = 2
				}
				snd.Command(CmdFET, post, sn)
				sStep = 3
			}
		}
		if st := rcv.Process(bin, bout); st != C1None {
			rd.results = append(rd.results, st)
			if st == C1Connect {
				rd.in = append(rd.in, dc2)
			}
			if st == C1OK && !rDone {
				if strings.Contains(rd.text.String(), "+FET:2") || strings.Contains(rd.text.String(), "+FHS") ||
					strings.Contains(rd.text.String(), "+FHNG") {
					rDone = true
				}
				if r := rcv.Command(CmdFDR, 0, rn); r != 1 {
					t.Fatalf("+FDR: %d", r)
				}
			}
		}
		copy(bin, aout)
		copy(ain, bout)
	}
	return sd.text.String(), rd.text.String()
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
