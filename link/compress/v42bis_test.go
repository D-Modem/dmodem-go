// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// goldenCase is one case of testdata/v42bis.txt.
type goldenCase struct {
	name        string
	n2, n7, fl  int
	n8          int // V.44 only
	in, wantOut []byte
}

// readGolden reads the cases that tools/golden/link_golden.cpp wrote
// from a C++ encoder.
//
//   - file: the name of the file in testdata.
func readGolden(t *testing.T, file string) []goldenCase {
	t.Helper()
	f, err := os.Open("../../testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var cases []goldenCase
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		word, rest, _ := strings.Cut(s.Text(), " ")
		switch word {
		case "case":
			var c goldenCase
			n, err := fmt.Sscan(rest, &c.name, &c.n2, &c.n7, &c.fl, &c.n8)
			if n < 4 {
				t.Fatal(err)
			}
			cases = append(cases, c)
		case "in", "out":
			b, err := hex.DecodeString(rest)
			if err != nil {
				t.Fatal(err)
			}
			if word == "in" {
				cases[len(cases)-1].in = b
			} else {
				cases[len(cases)-1].wantOut = b
			}
		}
	}
	return cases
}

// newV42bis returns a V.42bis coder with N2 n2 and N7 n7.
func newV42bis(t *testing.T, n2, n7 int) Coder {
	t.Helper()
	var c V42bis
	if !c.Init(n2, n7) {
		t.Fatalf("Init(%d, %d) failed", n2, n7)
	}
	return &c
}

// newV44 returns a V.44 coder with N2 n2, N7 n7 and N8 n8.
func newV44(t *testing.T, n2, n7, n8 int) Coder {
	t.Helper()
	var c V44
	if !c.Init(n2, n7, n8) {
		t.Fatalf("Init(%d, %d, %d) failed", n2, n7, n8)
	}
	return &c
}

// newMNP5 returns an MNP 5 coder.
func newMNP5() Coder {
	var c MNP5
	c.Init()
	return &c
}

// encodeAll encodes in with e and a flush after each fl characters, as
// LAPM and MNP do at the end of each frame, and returns the octets.
func encodeAll(e Coder, fl int, in []byte) []byte {
	var out []byte
	buf := make([]byte, 1024)
	for i, c := range in {
		e.Encode(c)
		if (i+1)%fl == 0 || i+1 == len(in) {
			e.FlushEncoder()
		}
		for n := e.Out(buf); n > 0; n = e.Out(buf) {
			out = append(out, buf[:n]...)
		}
	}
	return out
}

// decodeAll decodes in with d and returns the characters, or fails the
// test on an error of the stream.
func decodeAll(t *testing.T, d Coder, in []byte) []byte {
	t.Helper()
	var out []byte
	buf := make([]byte, 1024)
	for i, c := range in {
		if d.Decode(c) < 0 {
			t.Fatalf("C-ERROR at octet %d", i)
		}
		for n := d.Out(buf); n > 0; n = d.Out(buf) {
			out = append(out, buf[:n]...)
		}
	}
	return out
}

// TestGoldenCpp encodes the inputs of the C++ vectors: the octets must
// be the same as those of the C++ encoder, and the decoder must give the
// input back.
func TestGoldenCpp(t *testing.T) {
	testGolden(t, "v42bis.txt", func(c goldenCase) Coder { return newV42bis(t, c.n2, c.n7) })
}

// TestGoldenV44 does the same as TestGoldenCpp with V.44.
func TestGoldenV44(t *testing.T) {
	testGolden(t, "v44.txt", func(c goldenCase) Coder { return newV44(t, c.n2, c.n7, c.n8) })
}

// TestGoldenMNP5 does the same as TestGoldenCpp with MNP 5.
func TestGoldenMNP5(t *testing.T) {
	testGolden(t, "mnp5.txt", func(goldenCase) Coder { return newMNP5() })
}

// testGolden runs the cases of a golden file.
//
//   - file: the name of the file in testdata.
//   - mk: makes a new coder for a case.
func testGolden(t *testing.T, file string, mk func(goldenCase) Coder) {
	cases := readGolden(t, file)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := encodeAll(mk(c), c.fl, c.in)
			if !bytes.Equal(got, c.wantOut) {
				i := 0
				for i < len(got) && i < len(c.wantOut) && got[i] == c.wantOut[i] {
					i++
				}
				t.Fatalf("encoder: %d octets, C++ %d; first difference at %d", len(got), len(c.wantOut), i)
			}
			if back := decodeAll(t, mk(c), c.wantOut); !bytes.Equal(back, c.in) {
				t.Fatalf("decoder: %d characters back, want %d", len(back), len(c.in))
			}
			t.Logf("%d -> %d octets", len(c.in), len(got))
		})
	}
}

// TestRoundTripRandom encodes and decodes random data of many shapes:
// the decoder must give each input back.
func TestRoundTripRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 200 {
		n := r.IntN(5000) + 1
		in := make([]byte, n)
		alphabet := r.IntN(256) + 1
		for j := range in {
			if r.IntN(4) == 0 && j > 10 {
				in[j] = in[j-r.IntN(10)-1]
			} else {
				in[j] = byte(r.IntN(alphabet))
			}
		}
		n2 := []int{512, 1024, 2048, 4096}[r.IntN(4)]
		n7 := []int{6, 34, 100, 250}[r.IntN(4)]
		fl := r.IntN(200) + 1
		out := encodeAll(newV42bis(t, n2, n7), fl, in)
		if back := decodeAll(t, newV42bis(t, n2, n7), out); !bytes.Equal(back, in) {
			t.Fatalf("case %d (N2 %d, N7 %d, flush %d): round trip differs", i, n2, n7, fl)
		}
		out = encodeAll(newMNP5(), fl, in)
		if back := decodeAll(t, newMNP5(), out); !bytes.Equal(back, in) {
			t.Fatalf("case %d (MNP 5, flush %d): round trip differs", i, fl)
		}
	}
}

// TestErrors checks the C-ERROR cases of the decoder.
func TestErrors(t *testing.T) {
	var d V42bis
	d.Init(512, 6)
	// Escape, then a reserved command code.
	if d.Decode(0) != 0 || d.Decode(7) != -1 {
		t.Error("a reserved command code is not C-ERROR")
	}
	d.Init(512, 6)
	// Compressed mode, then an empty codeword (C1 = N5 = 259).
	d.Decode(0)
	d.Decode(cmdECM)
	if d.Decode(byte(n5&0xff)) != 0 || d.Decode(byte(n5>>8)) != -1 {
		t.Error("an empty codeword is not C-ERROR")
	}
	var c V42bis
	if c.Config(512, 6) {
		t.Error("Config before Init")
	}
	if c.Init(100, 6) || c.Init(512, 3) {
		t.Error("Init with values out of range")
	}
}

// BenchmarkEncode measures the encoder on the text of the golden
// vectors.
func BenchmarkEncode(b *testing.B) {
	text := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems. "), 100)
	var e V42bis
	buf := make([]byte, 1024)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		e.Init(2048, 34)
		for i, c := range text {
			e.Encode(c)
			if i%128 == 127 {
				e.FlushEncoder()
			}
			for e.Out(buf) > 0 {
			}
		}
	}
}

// BenchmarkDecode measures the decoder on the same text.
func BenchmarkDecode(b *testing.B) {
	text := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems. "), 100)
	var e V42bis
	e.Init(2048, 34)
	var enc []byte
	buf := make([]byte, 1024)
	for i, c := range text {
		e.Encode(c)
		if i%128 == 127 || i == len(text)-1 {
			e.FlushEncoder()
		}
		for n := e.Out(buf); n > 0; n = e.Out(buf) {
			enc = append(enc, buf[:n]...)
		}
	}
	var d V42bis
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		d.Init(2048, 34)
		for _, c := range enc {
			d.Decode(c)
			for d.Out(buf) > 0 {
			}
		}
	}
}

// BenchmarkMNP5 measures the MNP 5 encoder and decoder on the same
// text.
func BenchmarkMNP5(b *testing.B) {
	text := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems. "), 100)
	var e, d MNP5
	buf := make([]byte, 1024)
	enc := make([]byte, 0, len(text))
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		e.Init()
		d.Init()
		enc = enc[:0]
		for i, c := range text {
			e.Encode(c)
			if i%128 == 127 {
				e.FlushEncoder()
			}
			for n := e.Out(buf); n > 0; n = e.Out(buf) {
				enc = append(enc, buf[:n]...)
			}
		}
		for _, c := range enc {
			d.Decode(c)
			for d.Out(buf) > 0 {
			}
		}
	}
}

// TestGoldenMNP7 does the same as TestGoldenCpp with MNP 7.
func TestGoldenMNP7(t *testing.T) {
	testGolden(t, "mnp7.txt", func(goldenCase) Coder { return newMNP7() })
}
