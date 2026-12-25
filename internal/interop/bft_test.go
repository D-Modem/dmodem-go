// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t434"
)

// bftCases are the settings of the binary file calls: with BFT on both
// sides the file goes, else the sender leaves it out.
var bftCases = []struct {
	name   string
	goCfg  fax.Config
	cppArg []string
	files  int
}{
	{"BFT", fax.Config{ECM: true, BFT: true}, []string{"-e", "-B"}, 1},
	{"Go only", fax.Config{ECM: true, BFT: true}, []string{"-e"}, 0},
	{"C++ only", fax.Config{ECM: true}, []string{"-e", "-B"}, 0},
}

// bftMessage returns a BINARY-DATA message of a file of 50000 random
// octets.
func bftMessage() []byte {
	rnd := rand.New(rand.NewPCG(8, 8))
	data := make([]byte, 50000)
	for i := range data {
		data[i] = byte(rnd.Uint32())
	}
	return t434.Encode(nil, &t434.File{Name: "data.bin", Mime: "application/octet-stream", Size: -1, Data: data})
}

// cppFiles returns the files sent or received, and left out, of the
// FILES line of the C++ machine (0 0 without one).
func cppFiles(p *faxPeer) (files, leftOut int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, line := range strings.Split(p.log.String(), "\n") {
		fmt.Sscanf(line, "FILES %d %d", &files, &leftOut)
	}
	return files, leftOut
}

// TestBFTGoToCpp sends a page, a binary file and a page from the Go fax
// machine to the C++ one.
func TestBFTGoToCpp(t *testing.T) {
	for _, c := range bftCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			p := startFaxPeer(t, append(c.cppArg, "receive", filepath.Join(dir, "page"))...)
			msg := bftMessage()
			pages, next := []*t4.Page{faxTestPage(1, 300, true), {File: msg}, faxTestPage(2, 200, true)}, 0
			cfg := c.goCfg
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
			s := m.Status()
			files, _ := cppFiles(p)
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") ||
				s.Files != c.files || s.FilesLeftOut != 1-c.files || files != c.files {
				t.Fatalf("Go %+v, C++ %q, %d files", s, p.doneLine(), files)
			}
			if c.files == 1 {
				got, err := os.ReadFile(filepath.Join(dir, "page2.t434"))
				if err != nil || !bytes.Equal(got, msg) {
					t.Fatalf("the file differs: %d octets, %v", len(got), err)
				}
			}
		})
	}
}

// TestBFTCppToGo sends a page, a binary file and a page from the C++ fax
// machine to the Go one.
func TestBFTCppToGo(t *testing.T) {
	for _, c := range bftCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			msg := bftMessage()
			args := append([]string{}, c.cppArg...)
			args = append(args, "send")
			for i, pg := range []*t4.Page{faxTestPage(1, 300, true), nil, faxTestPage(2, 200, true)} {
				path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
				if pg == nil {
					path = filepath.Join(dir, "in.t434")
					if err := os.WriteFile(path, msg, 0o644); err != nil {
						t.Fatal(err)
					}
				} else {
					writePBM(t, path, pg)
				}
				args = append(args, path)
			}
			p := startFaxPeer(t, args...)
			var got []*t4.Page
			cfg := c.goCfg
			cfg.Ident = "+1 555 0199"
			cfg.PageReceived = func(pg *t4.Page) { got = append(got, pg) }
			m := fax.New(cfg)
			runFax(t, m, p, 20)
			s := m.Status()
			files, leftOut := cppFiles(p)
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") ||
				s.Files != c.files || files != c.files || leftOut != 1-c.files || len(got) != 2+c.files {
				t.Fatalf("Go %+v, C++ %q, %d files, %d left out, %d pages", s, p.doneLine(), files, leftOut, len(got))
			}
			if c.files == 1 && !bytes.Equal(got[1].File, msg) {
				t.Fatalf("the file differs: %d octets", len(got[1].File))
			}
		})
	}
}
