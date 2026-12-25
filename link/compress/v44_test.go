// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestV44RoundTrip encodes and decodes random data of many shapes with
// V.44, with REINITs and changes of mode: the decoder must give each
// input back.
func TestV44RoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 200 {
		n := r.IntN(8000) + 1
		in := make([]byte, n)
		alphabet := r.IntN(256) + 1
		for j := range in {
			if r.IntN(3) == 0 && j > 20 {
				in[j] = in[j-r.IntN(20)-1]
			} else {
				in[j] = byte(r.IntN(alphabet))
			}
		}
		n2 := []int{256, 1024, 4096}[r.IntN(3)]
		n7 := []int{32, 64, 140, 255}[r.IntN(4)]
		n8 := max(n2*[]int{1, 2, 3}[r.IntN(3)], 512)
		fl := r.IntN(300) + 1
		out := encodeAll(newV44(t, n2, n7, n8), fl, in)
		if back := decodeAll(t, newV44(t, n2, n7, n8), out); !bytes.Equal(back, in) {
			t.Fatalf("case %d (N2 %d, N7 %d, N8 %d, flush %d): round trip differs", i, n2, n7, n8, fl)
		}
	}
}

// TestV44Prime checks a preset dictionary: an encoder and a decoder
// primed with the same text compress better than without it, the
// decoder gives the data back across REINITs, and C-INIT keeps the
// preset.
func TestV44Prime(t *testing.T) {
	preset := bytes.Repeat([]byte("ATDT CONNECT NO CARRIER OK RING BUSY "), 20)
	data := bytes.Repeat([]byte("RING RING CONNECT 33600 OK NO CARRIER "), 300)
	mk := func(prime bool) (*V44, *V44) {
		e, d := newV44(t, 1024, 64, 2048).(*V44), newV44(t, 1024, 64, 2048).(*V44)
		if prime {
			ke, kd := e.Prime(preset), d.Prime(preset)
			if ke == 0 || ke != kd || !e.Primed() || !d.Primed() {
				t.Fatalf("Prime took %d and %d characters", ke, kd)
			}
		}
		return e, d
	}
	e, d := mk(false)
	plain := encodeAll(e, 64, data[:200])
	e, d = mk(true)
	primed := encodeAll(e, 64, data[:200])
	if len(primed) >= len(plain) {
		t.Errorf("primed %d octets, plain %d", len(primed), len(plain))
	}
	if back := decodeAll(t, d, primed); !bytes.Equal(back, data[:200]) {
		t.Fatal("primed round trip differs")
	}
	// Past the history: REINIT goes back to the preset.
	more := encodeAll(e, 64, data[200:])
	if back := decodeAll(t, d, more); !bytes.Equal(back, data[200:]) {
		t.Fatal("round trip past REINIT differs")
	}
	e.CInit()
	d.CInit()
	again := encodeAll(e, 64, data[:200])
	if !bytes.Equal(again, primed) {
		t.Error("C-INIT does not go back to the preset")
	}
	if back := decodeAll(t, d, again); !bytes.Equal(back, data[:200]) {
		t.Fatal("round trip after C-INIT differs")
	}
}

// TestV44Errors checks the limits and the C-ERROR cases of the decoder.
func TestV44Errors(t *testing.T) {
	var c V44
	if c.Init(100, 32, 512) || c.Init(256, 20, 512) || c.Init(256, 32, 100) || c.Config(256, 32, 512) {
		t.Error("values out of range taken")
	}
	c.Init(256, 32, 512)
	if c.Config(512, 32, 512) || !c.Config(256, 32, 512) {
		t.Error("Config above Init, or at it")
	}
	// A codeword not defined yet (C1 is 4: 1 then 6 bits of 9).
	var d V44
	d.Init(256, 32, 512)
	if d.Decode(0x13) != -1 {
		t.Error("an undefined codeword is not C-ERROR")
	}
	// ETM, then the escape character and a reserved command.
	d.Init(256, 32, 512)
	if d.Decode(0x01) != 0 || d.Decode(0) != 0 || d.Decode(5) != -1 {
		t.Error("a reserved command in transparent mode is not C-ERROR")
	}
}

// BenchmarkV44Encode measures the encoder on text, with a flush after
// each 128 characters as LAPM does.
func BenchmarkV44Encode(b *testing.B) {
	text := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems. "), 100)
	var e V44
	buf := make([]byte, 1024)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		e.Init(V44MaxCodewords, V44MaxString, V44MaxHistory)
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

// BenchmarkV44Decode measures the decoder on the output of the encoder.
func BenchmarkV44Decode(b *testing.B) {
	text := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. D-Modem connects to dial-up modems. "), 100)
	var e V44
	e.Init(V44MaxCodewords, V44MaxString, V44MaxHistory)
	in := encodeAll(&e, 128, text)
	var d V44
	buf := make([]byte, 1024)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		d.Init(V44MaxCodewords, V44MaxString, V44MaxHistory)
		for _, c := range in {
			d.Decode(c)
			for d.Out(buf) > 0 {
			}
		}
	}
}
