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

// c6Host is a scripted DTE on a Go class 6 engine (ZyXEL's fax mode).
// As the sender it sends all its pages after CONNECT FAX, each with its
// RTC, then stays silent; as the receiver it only reads.
type c6Host struct {
	c    *fax.Class2
	in   []byte
	text bytes.Buffer
	data []byte // the pages to send, as the DTE sends them
}

// NextByte gives the engine the DTE's next byte.
func (h *c6Host) NextByte() (byte, bool) {
	if len(h.in) == 0 {
		return 0, false
	}
	b := h.in[0]
	h.in = h.in[1:]
	return b, true
}

// WriteDTE takes the engine's text.
func (h *c6Host) WriteDTE(b []byte) { h.text.Write(b) }

// newC6Host makes a class 6 engine with the settings of the AT
// commands (#P, #V1, #B0) and its DTE.
//
//   - caller: the engine calls.
//   - poll: #B2, the call polls.
//   - pages: the pages to send (nil: the DTE receives).
func newC6Host(t *testing.T, caller, poll bool, pages []*t4.Page) *c6Host {
	s := fax.Class2Settings{Class: 6, Ident: "5551111", PI: "5551111", IS: [8]int{1, 5, 0, 2, 0, 0, 0, 0}, ZPoll: poll}
	h := &c6Host{}
	for _, p := range pages {
		var b t4.Bits
		p.EncodeMH(&b, 0, false, true)
		for _, c := range b.Bytes() {
			h.data = append(h.data, reverseBits(c))
		}
	}
	var log func(string, ...any)
	if testing.Verbose() {
		log = func(f string, a ...any) { t.Logf("go "+f, a...) }
	}
	h.c = fax.NewClass2(caller, 8000, h, s, log)
	return h
}

// step runs the engine for a frame and tells if the call ended.
func (h *c6Host) step(in, out []int16) bool {
	if st := h.c.Process(in, out); st == fax.C1Connect {
		h.in = append(h.in, h.data...)
	}
	return h.c.Ended()
}

// c6Pages returns the pages in the class 6 receiver's text: the data
// after CONNECT FAX/..., up to DISCONNECT, each page with its RTC.
func c6Pages(text string) []*t4.Page {
	i := strings.Index(text, "CONNECT FAX/")
	if i < 0 {
		return nil
	}
	s := text[i:]
	s = s[strings.Index(s, "\r\n")+2:]
	if j := strings.LastIndex(s, "DISCONNECT"); j >= 0 {
		s = s[:j]
	}
	var ps []*t4.Page
	p := t4.NewPage(t4.Width, true)
	rx := t4.NewRx(p, false)
	for k := 0; k < len(s); k++ {
		for b := range 8 {
			if rx.Bit(int(s[k]>>b) & 1) {
				ps = append(ps, p)
				p = t4.NewPage(t4.Width, true)
				rx = t4.NewRx(p, false)
			}
		}
	}
	return ps
}

// TestFax6Cpp runs the Go class 6 engine against the C++ fax machine:
// Go sends, Go receives, and Go polls (#B2).
func TestFax6Cpp(t *testing.T) {
	for _, mode := range []string{"Go sends", "Go receives", "Go polls"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pages := []*t4.Page{faxTestPage(3, 600, true), faxTestPage(4, 300, true)}
			pbms := func(args []string) []string {
				for i, pg := range pages {
					path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
					writePBM(t, path, pg)
					args = append(args, path)
				}
				return args
			}
			var args []string
			var h *c6Host
			switch mode {
			case "Go sends":
				args = []string{"-h", "receive", filepath.Join(dir, "page")}
				h = newC6Host(t, true, false, pages)
			case "Go receives":
				args = pbms([]string{"-h", "send"})
				h = newC6Host(t, false, false, nil)
			default:
				args = pbms([]string{"-h", "polled"})
				h = newC6Host(t, true, true, nil)
			}
			p := startFaxPeer(t, args...)
			runFaxStep(t, h.step, p, 20, func() string { return printableText(h.text.String()) })
			text := h.text.String()
			if !strings.Contains(text, "CONNECT FAX/S") || !strings.Contains(text, "DISCONNECT0P") ||
				!strings.HasPrefix(p.doneLine(), "DONE 1 2 ") {
				t.Fatalf("Go %q, C++ %q", printableText(text), p.doneLine())
			}
			var got []*t4.Page
			if mode == "Go sends" {
				for i := range pages {
					got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
				}
			} else {
				got = c6Pages(text)
			}
			checkPages(t, got, pages, true)
		})
	}
}
