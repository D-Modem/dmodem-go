// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t4

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// lcg is the pseudo random generator of golden.cpp.
type lcg uint32

// rnd16 returns the next 16 bits.
func (r *lcg) rnd16() int {
	*r = *r*1103515245 + 12345
	return int(*r>>8) & 0xffff
}

// testPage makes the test page of golden.cpp: runs of pseudo random
// lengths, some rows the same as the row above, some with fine detail.
func testPage(width, rows int) *Page {
	r := lcg(3)
	p := NewPage(width, true)
	row := make([]byte, Stride(width))
	for y := range rows {
		kind := r.rnd16() % 8
		if y > 0 && kind == 0 {
			p.AddRow(nil)
			continue
		}
		clear(row)
		for x, black := 0, 0; x < width; black ^= 1 {
			var run int
			switch kind {
			case 1:
				run = 1 + r.rnd16()%3
			case 2:
				run = 1 + r.rnd16()%3000
			default:
				run = 1 + r.rnd16()%90
			}
			for k := 0; k < run && x < width; k, x = k+1, x+1 {
				if black != 0 {
					row[x>>3] |= 0x80 >> (x & 7)
				}
			}
		}
		p.AddRow(row)
	}
	return p
}

// golden reads the T.4 lines of testdata/golden.txt: the number of bits
// and the bytes of each.
func golden(t *testing.T) map[string]Bits {
	t.Helper()
	f, err := os.Open("../../testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string]Bits{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<22)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) != 3 || !strings.HasPrefix(fl[0], "t4_") {
			continue
		}
		n, err := strconv.Atoi(fl[1])
		if err != nil {
			t.Fatal(err)
		}
		b, err := hex.DecodeString(fl[2])
		if err != nil {
			t.Fatal(err)
		}
		m[fl[0]] = Bits{Buf: b, N: n}
	}
	return m
}

// coding is one coding of the tests: its name in golden.txt, the
// encoder, and how to decode it.
type coding struct {
	name   string
	encode func(p *Page, b *Bits)
	comp   int
	opts   uint32
}

var codings = []coding{
	{"mh", func(p *Page, b *Bits) { p.EncodeMH(b, 0, false, true) }, CompT4, 0},
	{"mhfill", func(p *Page, b *Bits) { p.EncodeMH(b, 400, true, true) }, CompT4, 0},
	{"mr", func(p *Page, b *Bits) { p.EncodeMR(b, 4, 0, false, true, false) }, CompT4, T4Opt2D},
	{"mrunc", func(p *Page, b *Bits) { p.EncodeMR(b, 2, 300, false, true, true) }, CompT4, T4Opt2D},
	{"mmr", func(p *Page, b *Bits) { p.EncodeMMR(b, false) }, CompT6, 0},
	{"mmrunc", func(p *Page, b *Bits) { p.EncodeMMR(b, true) }, CompT6, 0},
}

// TestGoldenT4 encodes the test page as the C++ coders did, bit for
// bit, and decodes each coding back to the same page.
func TestGoldenT4(t *testing.T) {
	g := golden(t)
	for _, w := range []int{Width, WidthA3} {
		p := testPage(w, 80)
		sfx := ""
		if w != Width {
			sfx = "_a3"
		}
		for _, c := range codings {
			t.Run(c.name+sfx, func(t *testing.T) {
				var b Bits
				c.encode(p, &b)
				want, ok := g["t4_"+c.name+sfx]
				if !ok {
					t.Fatal("no golden vector")
				}
				if b.N != want.N || !bytes.Equal(b.Bytes(), want.Buf) {
					t.Fatalf("%d bits, want %d; the bytes differ", b.N, want.N)
				}
				q := NewPage(w, true)
				q.Decode(b.Bytes(), c.comp, c.opts, true, 0)
				if q.Rows != p.Rows || q.BadRows != 0 || !bytes.Equal(q.Bits, p.Bits) {
					t.Fatalf("decoded %d rows (%d bad), want %d", q.Rows, q.BadRows, p.Rows)
				}
			})
		}
	}
}

// TestRxErrors sends an MR page with bit errors to Rx: the bad rows are
// counted and replaced, and the page ends at the RTC. An error can make
// an EOL or lose one, so the rows can be a few more or less.
func TestRxErrors(t *testing.T) {
	p := testPage(Width, 200)
	var b Bits
	p.EncodeMR(&b, 2, 0, false, true, false)
	q := NewPage(Width, true)
	rx := NewRx(q, true)
	for i := range b.N {
		bit := b.Get(i)
		if i%5000 == 2500 {
			bit ^= 1
		}
		if rx.Bit(bit) {
			break
		}
	}
	if !rx.Done {
		t.Fatal("no RTC")
	}
	if q.Rows < p.Rows-5 || q.Rows > p.Rows+5 || q.BadRows == 0 {
		t.Fatalf("%d rows (%d bad), want %d with errors", q.Rows, q.BadRows, p.Rows)
	}
}

// TestMMRRows checks MMREncode and MMRDecode on the test page.
func TestMMRRows(t *testing.T) {
	p := testPage(Width, 80)
	data := MMREncode(p.Bits, p.Width, p.Rows, true)
	bits, n, used := MMRDecode(data, p.Width, p.Rows)
	if n != p.Rows || used != len(data) || !bytes.Equal(bits, p.Bits) {
		t.Fatalf("%d rows, %d of %d bytes", n, used, len(data))
	}
}

// BenchmarkCoding measures the coders and decoders on the test page.
func BenchmarkCoding(b *testing.B) {
	p := testPage(Width, 1100)
	for _, c := range codings[:5:5] {
		var bits Bits
		c.encode(p, &bits)
		b.Run(fmt.Sprintf("encode/%s", c.name), func(b *testing.B) {
			for range b.N {
				var o Bits
				c.encode(p, &o)
			}
		})
		b.Run(fmt.Sprintf("decode/%s", c.name), func(b *testing.B) {
			for range b.N {
				NewPage(Width, true).Decode(bits.Bytes(), c.comp, c.opts, true, 0)
			}
		})
	}
}
