// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// cppEncode encodes bm (with the colours col, if not nil) with the C++
// encoder (DMODEM_JBIG2PEER) and its options args. It returns the data
// and the count of symbol instances.
func cppEncode(t *testing.T, bm *Bitmap, col []uint32, args ...string) ([]byte, int) {
	t.Helper()
	bin := os.Getenv("DMODEM_JBIG2PEER")
	if bin == "" {
		t.Skip("DMODEM_JBIG2PEER is not set")
	}
	in := append([]byte(fmt.Sprintf("P4\n%d %d\n", bm.W, bm.H)), pack(bm)...)
	if col != nil {
		args = append(args, "-c")
		for _, c := range col {
			in = put32(in, c)
		}
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	var n int
	fmt.Sscanf(strings.TrimSpace(stderr.String()), "INST %d", &n)
	return out, n
}

// TestCppEncoder encodes pages with the Go encoder and the C++ encoder,
// with each option: the data must be the same octets.
func TestCppEncoder(t *testing.T) {
	text := textPage(300, 170, 3)
	noisy := strokePage(400, 200, 5, true)
	col := colourPage(text)
	a := Area{64, 96, 192, 96}
	ht := halftonePage(a, true)
	random := halftonePage(a, false)
	for _, c := range []struct {
		name string
		bm   *Bitmap
		o    EncOptions
		args []string
	}{
		{"arith", text, EncOptions{Text: true, File: true}, nil},
		{"huffman", text, EncOptions{Text: true, File: true, Huffman: true}, []string{"-m"}},
		{"generic", text, EncOptions{File: true}, []string{"-g"}},
		{"generic-mmr", text, EncOptions{File: true, Huffman: true}, []string{"-g", "-m"}},
		{"embedded-stripes", text, EncOptions{Text: true, Stripe: 20}, []string{"-e", "-s", "20"}},
		{"ext", noisy, EncOptions{File: true, ExtTemplate: true}, []string{"-g", "-x"}},
		{"lossy", noisy, EncOptions{Text: true, File: true, Lossy: true}, []string{"-l"}},
		{"lossy-huffman", noisy, EncOptions{Text: true, File: true, Lossy: true, Huffman: true}, []string{"-l", "-m"}},
		{"refine1", noisy, EncOptions{Text: true, File: true, Refine: 1}, []string{"-r", "1"}},
		{"refine1-huffman", noisy, EncOptions{Text: true, File: true, Refine: 1, Huffman: true}, []string{"-r", "1", "-m"}},
		{"refine2", noisy, EncOptions{Text: true, File: true, Refine: 2}, []string{"-r", "2"}},
		{"refine2-huffman", noisy, EncOptions{Text: true, File: true, Refine: 2, Huffman: true}, []string{"-r", "2", "-m"}},
		{"halftone-found", ht, EncOptions{Text: true, File: true, Halftone: true}, []string{"-h"}},
		{"halftone-area", random, EncOptions{Text: true, File: true, HalftoneAreas: []Area{a}}, []string{"-a", "64,96,192,96"}},
		{"halftone-mmr", ht, EncOptions{Text: true, File: true, Huffman: true, HalftoneAreas: []Area{a}, Cell: 6}, []string{"-m", "-a", "64,96,192,96", "-k", "6"}},
		{"colour", text, EncOptions{Text: true, File: true, Colour: col}, nil},
		{"colour-huffman-refine", text, EncOptions{Text: true, File: true, Colour: col, Huffman: true, Refine: 1}, []string{"-m", "-r", "1"}},
		{"colour-generic-ext", text, EncOptions{File: true, Colour: col, ExtTemplate: true}, []string{"-g", "-x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var cc []uint32
			if c.o.Colour != nil {
				cc = c.o.Colour
			}
			want, n := cppEncode(t, c.bm, cc, c.args...)
			got, inst := encodeOK(t, c.bm, c.o)
			if !bytes.Equal(got, want) || len(inst) != n {
				at := 0
				for at < len(got) && at < len(want) && got[at] == want[at] {
					at++
				}
				t.Fatalf("%d octets (%d instances), C++ %d (%d); first difference at %d", len(got), len(inst), len(want), n, at)
			}
		})
	}
}
