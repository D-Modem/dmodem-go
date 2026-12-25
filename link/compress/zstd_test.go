// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// newZstd returns a zstd coder.
//
//   - log: the log of the window.
//   - block: the largest block of the encoder.
//   - dict: true for the dictionary of V.cvm.
func newZstd(t testing.TB, log, block int, dict bool) *Zstd {
	t.Helper()
	var d []byte
	if dict {
		d = ZstdDict()
	}
	var z Zstd
	if !z.Init(log, d, block) {
		t.Fatalf("Init(%d, %d, %v) failed", log, block, dict)
	}
	return &z
}

// TestGoldenZstd does the same as TestGoldenCpp with zstd: the octets
// of the encoder are those of the C++ encoder, and the decoder gives
// the input back.
func TestGoldenZstd(t *testing.T) {
	testGolden(t, "zstd.txt", func(c goldenCase) Coder { return newZstd(t, c.n2, c.n7, c.n8 == 1) })
}

// TestZstdDict checks that ZstdMakeDict makes the dictionary of V.cvm
// again from the preset text, as the C++ modem made it once.
func TestZstdDict(t *testing.T) {
	got := ZstdMakeDict(V44Preset(), ZstdDictID)
	if !bytes.Equal(got, ZstdDict()) {
		t.Fatalf("the dictionary made again differs: %d octets, want %d", len(got), len(ZstdDict()))
	}
	if n := len(V44Preset()); n < 1000 || n > 1<<ZstdWindowLog {
		t.Fatalf("the preset has %d characters", n)
	}
}

// TestZstdRoundTrip encodes and decodes random data of many shapes,
// with and without the dictionary, with windows that slide: the decoder
// must give each input back.
func TestZstdRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 150 {
		n := r.IntN(20000) + 1
		in := make([]byte, n)
		alphabet := r.IntN(256) + 1
		for j := range in {
			if r.IntN(3) == 0 && j > 300 {
				in[j] = in[j-r.IntN(300)-1]
			} else {
				in[j] = byte(r.IntN(alphabet))
			}
		}
		log := []int{10, 12, 15}[r.IntN(3)]
		block := []int{64, 512, 1024, 4096}[r.IntN(4)]
		dict := r.IntN(2) == 0 && log == 15
		fl := r.IntN(3000) + 1
		enc := newZstd(t, log, block, dict)
		out := encodeAll(enc, fl, in)
		back := decodeAll(t, newZstd(t, log, block, dict), out)
		if !bytes.Equal(back, in) {
			t.Fatalf("case %d (%d characters, window %d, block %d, dictionary %v, flush %d): %d back",
				i, n, log, block, dict, fl, len(back))
		}
	}
}

// TestZstdFrame checks a whole frame (Finish), a second frame after it
// and a skippable frame, and that a frame with a window larger than
// that of Init is refused.
func TestZstdFrame(t *testing.T) {
	text := bytes.Repeat([]byte("the frame of zstd ends with its last block. "), 40)
	e := newZstd(t, 15, 1024, false)
	for _, c := range text {
		e.Encode(c)
	}
	e.Finish()
	frame := make([]byte, 0, 4096)
	buf := make([]byte, 256)
	for n := e.Out(buf); n > 0; n = e.Out(buf) {
		frame = append(frame, buf[:n]...)
	}
	skip := []byte{0x50, 0x2A, 0x4D, 0x18, 3, 0, 0, 0, 1, 2, 3}
	d := newZstd(t, 15, 1024, false)
	var got []byte
	for _, part := range [][]byte{frame, skip, frame} {
		for _, c := range part {
			if d.Decode(c) < 0 {
				t.Fatal("decoder error")
			}
			for n := d.Out(buf); n > 0; n = d.Out(buf) {
				got = append(got, buf[:n]...)
			}
		}
		if !d.FrameDone() {
			t.Fatal("frame not done")
		}
	}
	if want := append(append([]byte(nil), text...), text...); !bytes.Equal(got, want) {
		t.Fatalf("got %d characters, want %d", len(got), len(want))
	}
	small := newZstd(t, 12, 1024, false)
	bad := false
	for _, c := range frame {
		if small.Decode(c) < 0 {
			bad = true
			break
		}
	}
	if !bad {
		t.Fatal("a window of 32 kB was taken by a decoder of 4 kB")
	}
}

// TestZstdErrors checks that the decoder refuses bad input without a
// panic: random octets after a good header, and Init out of range.
func TestZstdErrors(t *testing.T) {
	var z Zstd
	if z.Init(9, nil, 1024) || z.Init(24, nil, 1024) || z.Init(15, nil, 32) {
		t.Fatal("Init took a value out of range")
	}
	r := rand.New(rand.NewPCG(5, 6))
	for range 2000 {
		d := newZstd(t, 15, 1024, r.IntN(2) == 0)
		in := []byte{0x28, 0xB5, 0x2F, 0xFD, 0, 5 << 3}
		for range r.IntN(300) {
			in = append(in, byte(r.Uint32()))
		}
		for _, c := range in {
			if d.Decode(c) < 0 {
				break
			}
		}
	}
}

// benchText is English text for the benchmarks.
var benchText = bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems through a telephone call.\r\n"), 100)

// BenchmarkZstdEncode measures the encoder on English text, with a
// flush every 128 characters as LAPM makes it.
func BenchmarkZstdEncode(b *testing.B) {
	b.SetBytes(int64(len(benchText)))
	buf := make([]byte, 4096)
	for range b.N {
		e := newZstd(b, ZstdWindowLog, ZstdBlock, false)
		for i, c := range benchText {
			e.Encode(c)
			if i%128 == 127 {
				e.FlushEncoder()
				e.Out(buf)
			}
		}
	}
}

// BenchmarkZstdDecode measures the decoder on the same text.
func BenchmarkZstdDecode(b *testing.B) {
	out := encodeAll(newZstd(b, ZstdWindowLog, ZstdBlock, false), 128, benchText)
	b.SetBytes(int64(len(benchText)))
	buf := make([]byte, 4096)
	for range b.N {
		d := newZstd(b, ZstdWindowLog, ZstdBlock, false)
		for _, c := range out {
			d.Decode(c)
			d.Out(buf)
		}
	}
}
