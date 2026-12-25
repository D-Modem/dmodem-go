// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// corpusDir returns the JBIG2 test corpus of the C++ modem
// (DMODEM_JBIG2_CORPUS, or dsp/test/jbig2_corpus in DMODEM_SOURCE), or
// skips the test.
func corpusDir(t *testing.T) string {
	if dir := os.Getenv("DMODEM_JBIG2_CORPUS"); dir != "" {
		return dir
	}
	src := os.Getenv("DMODEM_SOURCE")
	if src == "" {
		t.Skip("DMODEM_SOURCE is not set")
	}
	return filepath.Join(src, "dsp", "test", "jbig2_corpus")
}

// pnmPixels returns the samples of a P4 or P6 file after its header.
func pnmPixels(t *testing.T, b []byte) (magic string, w, h int, pix []byte) {
	f := bytes.SplitN(b, []byte("\n"), 4)
	magic = string(f[0])
	fmt.Sscan(string(f[1]), &w, &h)
	if magic == "P6" {
		return magic, w, h, f[3]
	}
	return magic, w, h, bytes.Join(f[2:], []byte("\n"))
}

// TestCorpus decodes each stream of the C++ corpus to the pages that it
// must decode to, and codes it again with Recode to the same octets.
func TestCorpus(t *testing.T) {
	dir := corpusDir(t)
	tsv, err := os.ReadFile(filepath.Join(dir, "corpus.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(tsv)), "\n") {
		f := strings.Split(line, "\t")
		name := f[0]
		var npages int
		fmt.Sscan(f[1], &npages)
		t.Run(name, func(t *testing.T) {
			in, err := os.ReadFile(filepath.Join(dir, name+".jb2"))
			if err != nil {
				t.Fatal(err)
			}
			d := NewDecoder()
			if !d.Decode(in) || len(d.Pages) != npages {
				t.Fatalf("decode: %d pages", len(d.Pages))
			}
			for i, pg := range d.Pages {
				file := filepath.Join(dir, fmt.Sprintf("%s.%d.pbm", name, i+1))
				want, err := os.ReadFile(file)
				if err != nil {
					file = strings.TrimSuffix(file, "pbm") + "ppm"
					if want, err = os.ReadFile(file); err != nil {
						t.Fatal(err)
					}
				}
				magic, w, h, pix := pnmPixels(t, want)
				got := pack(&pg.Bitmap)
				if magic == "P6" {
					got = pg.RGB()
				}
				if w != pg.Bitmap.W || h != pg.Bitmap.H || !bytes.Equal(got, pix) {
					t.Fatalf("page %d: %dx%d, want %dx%d (same pels %v)", i+1, pg.Bitmap.W, pg.Bitmap.H, w, h, bytes.Equal(got, pix))
				}
			}
			again, n, ok := Recode(in)
			if !ok || !bytes.Equal(again, in) {
				t.Fatalf("recode: ok %v, %d segments, %d octets of %d, same %v", ok, n, len(again), len(in), bytes.Equal(again, in))
			}
		})
	}
}
