// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// benchEncode measures an encoder on benchText, with a flush each 128
// characters.
//
//   - mk: makes a new encoder, ready for a stream.
func benchEncode(b *testing.B, mk func() Coder) {
	buf := make([]byte, 1024)
	b.SetBytes(int64(len(benchText)))
	for b.Loop() {
		e := mk()
		for i, c := range benchText {
			e.Encode(c)
			if i%128 == 127 {
				e.FlushEncoder()
			}
			for e.Out(buf) > 0 {
			}
		}
	}
}

// benchDecode measures a decoder on benchText, encoded with a flush
// each 128 characters.
//
//   - mk: makes a new coder, ready for a stream.
func benchDecode(b *testing.B, mk func() Coder) {
	in := encodeAll(mk(), 128, benchText)
	buf := make([]byte, 1024)
	b.SetBytes(int64(len(benchText)))
	for b.Loop() {
		d := mk()
		for _, c := range in {
			d.Decode(c)
			for d.Out(buf) > 0 {
			}
		}
	}
}

// newMNP7 returns an MNP 7 coder, ready for a stream.
func newMNP7() Coder {
	m := new(MNP7)
	m.Init()
	return m
}

// TestMNP7RoundTrip sends random data with runs, in frames of random
// sizes, through an encoder and a decoder.
func TestMNP7RoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	var in []byte
	for len(in) < 20000 {
		switch r.IntN(3) {
		case 0:
			in = append(in, bytes.Repeat([]byte{byte(r.IntN(256))}, r.IntN(60))...)
		case 1:
			in = append(in, benchText[:r.IntN(200)]...)
		default:
			for range r.IntN(100) {
				in = append(in, byte(r.IntN(256)))
			}
		}
	}
	for _, fl := range []int{1, 13, 256, len(in)} {
		if back := decodeAll(t, newMNP7(), encodeAll(newMNP7(), fl, in)); !bytes.Equal(back, in) {
			t.Fatalf("flush %d: %d characters back, want %d", fl, len(back), len(in))
		}
	}
}

func BenchmarkMNP7Encode(b *testing.B) { benchEncode(b, newMNP7) }
func BenchmarkMNP7Decode(b *testing.B) { benchDecode(b, newMNP7) }
