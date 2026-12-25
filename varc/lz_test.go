// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math/rand/v2"
	"strconv"
	"testing"
)

// text returns n octets of text: lines that repeat, with numbers that
// do not.
func text(n int, seed uint64) []byte {
	words := []string{"the ", "line ", "carries ", "what ", "the terminal ", "wrote, ", "and ", "most ", "of that ", "is text. "}
	g := rand.New(rand.NewPCG(seed, seed))
	var t []byte
	for len(t) < n {
		w := words[g.IntN(10)]
		if g.IntN(7) == 0 {
			w = strconv.Itoa(g.IntN(100000)) + " "
		}
		t = append(t, w...)
	}
	return t[:n]
}

// TestLZExample checks the example of the specification (12.2): two
// writes, of 10 octets (stored) and of the rest (coded). The decoder
// takes one octet at a time, and the encoder makes the same choices.
func TestLZExample(t *testing.T) {
	plain := []byte("the line carries what the terminal wrote, and most of that is text. the line carries what the terminal wrote. abcabcabcabcabcabc")
	coded := []byte{
		0x14, 0x74, 0x68, 0x65, 0x20, 0x6c, 0x69, 0x6e, 0x65, 0x20,
		0x63, 0xed, 0x01, 0x42, 0x00, 0x30, 0x9e, 0x3f, 0xab, 0xce,
		0xd5, 0xb3, 0x59, 0xd4, 0x6d, 0x9d, 0x6e, 0x13, 0xcb, 0xc9,
		0xa7, 0x32, 0x1d, 0x4b, 0x73, 0x79, 0x86, 0x41, 0x61, 0xcb,
		0x5d, 0xb3, 0x01, 0x5f, 0x93, 0xaf, 0xac, 0x66, 0x42, 0x89,
		0x50, 0x5e, 0x1a, 0x2f, 0xb6, 0x8c, 0x4a, 0x82, 0x39, 0x73,
		0xc3, 0x8f, 0xc0, 0x61, 0x3b, 0x0a, 0x54, 0xc8, 0x0a, 0x54,
		0x54, 0x1a, 0xc0, 0xcf, 0x42, 0x58, 0x02, 0x54, 0x54, 0x00}
	d := NewLZDecoder()
	var out []byte
	for _, o := range coded {
		var ok bool
		if out, ok = d.Decode(out, []byte{o}); !ok {
			t.Fatalf("decoder broke at %d octets out", len(out))
		}
	}
	if !bytes.Equal(out, plain) {
		t.Fatalf("decoded %q", out)
	}
	e := NewLZEncoder()
	c := e.Encode(nil, plain[:10])
	c = e.Encode(c, plain[10:])
	if !bytes.Equal(c, coded) {
		t.Fatalf("encoded % x", c)
	}
}

// TestLZStream checks writes of all sizes, cut anywhere on the way: the
// stream comes out whole, text is less than half its size, noise does
// not grow much, and a stream of another format breaks the decoder.
func TestLZStream(t *testing.T) {
	g := rand.New(rand.NewPCG(5, 5))
	all := text(400000, 1)
	noise := stream(9, 70000)
	all = append(all[:100000:100000], append(noise, all[100000:]...)...)
	e, d := NewLZEncoder(), NewLZDecoder()
	var line, got []byte
	for at := 0; at < len(all); {
		var n int
		switch g.IntN(3) {
		case 0:
			n = g.IntN(30)
		case 1:
			n = g.IntN(3000)
		default:
			n = g.IntN(100000)
		}
		n = min(n, len(all)-at)
		line = e.Encode(line, all[at:at+n])
		at += n
	}
	for i := 0; i < len(line); {
		n := min(len(line)-i, g.IntN(500)+1)
		var ok bool
		if got, ok = d.Decode(got, line[i:i+n]); !ok {
			t.Fatalf("decoder broke at %d", i)
		}
		i += n
	}
	if !bytes.Equal(got, all) {
		t.Fatalf("got %d octets of %d", len(got), len(all))
	}
	if len(line) >= len(all)/2 {
		t.Fatalf("%d octets coded as %d", len(all), len(line))
	}
	if c := NewLZEncoder().Encode(nil, noise); len(c) >= len(noise)+len(noise)/50 {
		t.Fatalf("noise of %d coded as %d", len(noise), len(c))
	}
	bad := NewLZDecoder()
	if _, ok := bad.Decode(nil, []byte{0}); ok {
		t.Fatal("a zero octet is a stream")
	}
	if _, ok := bad.Decode(nil, []byte{0}); ok {
		t.Fatal("a broken decoder goes on")
	}
}

// BenchmarkLZ measures the encoder and the decoder on text, per octet.
func BenchmarkLZ(b *testing.B) {
	in := text(1<<20, 3)
	b.SetBytes(int64(len(in)))
	var c, out []byte
	for range b.N {
		c = NewLZEncoder().Encode(c[:0], in)
		out, _ = NewLZDecoder().Decode(out[:0], c)
	}
}
