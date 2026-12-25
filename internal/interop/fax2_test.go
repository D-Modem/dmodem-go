// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// c2Host is a scripted class 2 DTE on a Go class 2 engine. As the
// sender it sends +FDT and a page for each page, then +FET; as the
// receiver it sends +FDR until the call ends.
type c2Host struct {
	c       *fax.Class2
	s       fax.Class2Settings
	in      []byte       // the DTE's bytes that the engine did not read
	text    bytes.Buffer // the engine's text
	pages   [][]byte     // the pages to send, as the DTE sends them
	sent    int          // the pages sent
	waitOK  bool         // a page went: its OK then +FET
	fetSent bool         // +FET went: its OK then the next page
}

// NextByte gives the engine the DTE's next byte.
func (h *c2Host) NextByte() (byte, bool) {
	if len(h.in) == 0 {
		return 0, false
	}
	b := h.in[0]
	h.in = h.in[1:]
	return b, true
}

// WriteDTE takes the engine's text.
func (h *c2Host) WriteDTE(b []byte) { h.text.Write(b) }

// newC2Host makes a class 2.0 engine and its DTE.
//
//   - caller: the DTE sends.
//   - ecm: let the engine use ECM.
//   - pages: the pages to send (nil: the DTE receives; a caller then
//     polls).
//   - lp: +FLP=1, a document to be polled.
func newC2Host(t *testing.T, caller, ecm bool, pages []*t4.Page, lp bool) *c2Host {
	h := &c2Host{s: fax.Class2Settings{Class: 20, Ident: "+1 555 0188", IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, NR: 15}}
	if ecm {
		h.s.IS[5] = 2
	}
	if lp {
		h.s.LP = 1
	}
	for _, p := range pages {
		h.pages = append(h.pages, c2PageData(p))
	}
	var log func(string, ...any)
	if testing.Verbose() {
		log = func(f string, a ...any) { t.Logf("go "+f, a...) }
	}
	h.c = fax.NewClass2(caller, 8000, h, h.s, log)
	return h
}

// step runs the engine for a frame, gives the DTE its results and
// tells if the call ended.
func (h *c2Host) step(in, out []int16) bool {
	st := h.c.Process(in, out)
	// The results go in the text as the AT layer writes them.
	switch st {
	case fax.C1OK:
		h.text.WriteString("\r\nOK\r\n")
	case fax.C1Connect:
		h.text.WriteString("\r\nCONNECT\r\n")
	case fax.C1None:
	default:
		h.text.WriteString("\r\nERROR\r\n")
	}
	switch {
	case st == fax.C1Connect && len(h.pages) == 0:
		h.in = append(h.in, 0x12) // DC2: the receiver is ready
	case st == fax.C1Connect:
		h.in = append(h.in, h.pages[h.sent]...)
		h.waitOK = true
	case st != fax.C1OK:
	case len(h.pages) == 0:
		if !strings.Contains(h.text.String(), "+FHS:") {
			h.c.Command(fax.CmdFDR, 0, h.s)
		}
	case h.waitOK:
		h.waitOK, h.fetSent = false, true
		h.sent++
		post := 0
		if h.sent == len(h.pages) {
			post = 2
		}
		h.c.Command(fax.CmdFET, post, h.s)
	case h.sent < len(h.pages):
		// the DIS, or the page confirmed: the next page
		h.c.Command(fax.CmdFDT, 0, h.s)
	}
	return h.c.Ended()
}

// c2PageData returns a page as the DTE sends it after +FDT: MH with
// EOLs, the first bit of an octet its lowest, <DLE> doubled, then
// <DLE><ETX>.
func c2PageData(p *t4.Page) []byte {
	var b t4.Bits
	p.EncodeMH(&b, 0, false, true)
	var d []byte
	for _, c := range b.Bytes() {
		r := reverseBits(c)
		if r == 0x10 {
			d = append(d, r)
		}
		d = append(d, r)
	}
	return append(d, 0x10, 0x03)
}

// reverseBits returns c with its bits in the opposite order.
func reverseBits(c byte) byte {
	var r byte
	for j := range 8 {
		if c&(1<<j) != 0 {
			r |= 0x80 >> j
		}
	}
	return r
}

// c2Pages returns the pages in the receiver DTE's text, each from the
// data after CONNECT to <DLE><ETX>. The octets stay in line order (the
// first bit of an octet its lowest), as Decode takes them.
func c2Pages(text string) []*t4.Page {
	var ps []*t4.Page
	for {
		i := strings.Index(text, "\x10\x03")
		if i < 0 {
			return ps
		}
		raw := text[:i]
		if j := strings.LastIndex(raw, "CONNECT\r\n"); j >= 0 {
			raw = raw[j+9:]
		}
		var d []byte
		for k := 0; k < len(raw); k++ {
			if raw[k] == 0x10 && k+1 < len(raw) && raw[k+1] == 0x10 {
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

// TestFax2Cpp sends pages between the Go class 2.0 engine and the C++
// fax machine, both ways, with and without ECM.
func TestFax2Cpp(t *testing.T) {
	for _, send := range []bool{true, false} {
		for _, ecm := range []bool{false, true} {
			t.Run(fmt.Sprintf("Go sends %v ECM %v", send, ecm), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				pages := []*t4.Page{faxTestPage(1, 600, true), faxTestPage(2, 300, true)}
				var args []string
				if ecm {
					args = append(args, "-e")
				}
				var h *c2Host
				if send {
					args = append(args, "-h", "receive", filepath.Join(dir, "page"))
					h = newC2Host(t, true, ecm, pages, false)
				} else {
					args = append(args, "-h", "send")
					for i, pg := range pages {
						path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
						writePBM(t, path, pg)
						args = append(args, path)
					}
					h = newC2Host(t, false, ecm, nil, false)
				}
				p := startFaxPeer(t, args...)
				runFaxStep(t, h.step, p, 20, func() string { return printableText(h.text.String()) })
				text := h.text.String()
				if !strings.Contains(text, "+FHS:00") || !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") {
					t.Fatalf("Go %s, C++ %q", printableText(text), p.doneLine())
				}
				var got []*t4.Page
				if send {
					for i := range pages {
						got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
					}
				} else {
					got = c2Pages(text)
				}
				checkPages(t, got, pages, true)
			})
		}
	}
}

// TestFax2CppPoll polls between the Go class 2.0 engine and the C++
// fax machine, both ways, with and without ECM: the Go caller's +FDR
// after +FPO, or the Go answerer's +FDT after the DTC (+FLP=1).
func TestFax2CppPoll(t *testing.T) {
	for _, goPolls := range []bool{true, false} {
		for _, ecm := range []bool{false, true} {
			t.Run(fmt.Sprintf("Go polls %v ECM %v", goPolls, ecm), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				pages := []*t4.Page{faxTestPage(6, 500, true), faxTestPage(7, 300, true)}
				var args []string
				if ecm {
					args = append(args, "-e")
				}
				var h *c2Host
				if goPolls {
					args = append(args, "-h", "polled")
					for i, pg := range pages {
						path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
						writePBM(t, path, pg)
						args = append(args, path)
					}
					h = newC2Host(t, true, ecm, nil, false)
				} else {
					args = append(args, "-h", "poll", filepath.Join(dir, "page"))
					h = newC2Host(t, false, ecm, pages, true)
				}
				p := startFaxPeer(t, args...)
				runFaxStep(t, h.step, p, 20, func() string { return printableText(h.text.String()) })
				text := h.text.String()
				want := []string{"+FPO", "+FCI:\"+1 555 0210\"", "+FHS:00"}
				if !goPolls {
					want = []string{"+FPI:\"+1 555 0290\"", "+FTC:", "+FHS:00"}
				}
				for _, w := range want {
					if !strings.Contains(text, w) {
						t.Errorf("no %q", w)
					}
				}
				if !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") {
					t.Fatalf("Go %s, C++ %q", printableText(text), p.doneLine())
				}
				var got []*t4.Page
				if goPolls {
					got = c2Pages(text)
				} else {
					for i := range pages {
						got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
					}
				}
				checkPages(t, got, pages, true)
			})
		}
	}
}

// printableText returns the engine's text with the page data cut out.
func printableText(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		i := strings.Index(s, "CONNECT\r\n")
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i+9])
		s = s[i+9:]
		j := strings.Index(s, "\x10\x03")
		if j < 0 {
			break
		}
		fmt.Fprintf(&b, "<%d octets>", j)
		s = s[j+2:]
	}
	return b.String()
}

// TestFax2CppPollV34 polls on V.34 half-duplex between the Go class 2.0
// engine and the C++ fax machine, both ways: the poller's V.8 says that
// it polls (Go: +FSP=1), so the polled side sends the primary channel.
func TestFax2CppPollV34(t *testing.T) {
	for _, goPolls := range []bool{true, false} {
		t.Run(fmt.Sprintf("Go polls %v", goPolls), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pages := []*t4.Page{faxTestPage(8, 500, true), faxTestPage(9, 300, true)}
			args := []string{"-e", "-3"}
			var h *c2Host
			if goPolls {
				args = append(args, "-h", "polled")
				for i, pg := range pages {
					path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
					writePBM(t, path, pg)
					args = append(args, path)
				}
				h = newC2Host(t, true, true, nil, false)
				h.s.SP = 1
			} else {
				args = append(args, "-h", "poll", filepath.Join(dir, "page"))
				h = newC2Host(t, false, true, pages, true)
			}
			// (V.34 offered: +FIS's br above 5, with ECM)
			h.s.IS[1] = 13
			h.c = fax.NewClass2(goPolls, 8000, h, h.s, nil)
			p := startFaxPeer(t, args...)
			runFaxStep(t, h.step, p, 20, func() string { return printableText(h.text.String()) })
			text := h.text.String()
			if !strings.Contains(text, "+FHS:00") || !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") {
				t.Fatalf("Go %s, C++ %q", printableText(text), p.doneLine())
			}
			// (the session on V.34)
			if i := strings.Index(text, "+FCS:"); i < 0 || !strings.HasPrefix(text[i+5:], "1,1") || text[i+7] == ',' {
				t.Errorf("no V.34 session: %s", printableText(text))
			}
			var got []*t4.Page
			if goPolls {
				got = c2Pages(text)
			} else {
				for i := range pages {
					got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
				}
			}
			checkPages(t, got, pages, true)
		})
	}
}
