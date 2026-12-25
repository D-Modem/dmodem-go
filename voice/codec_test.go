// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package voice

import (
	"bufio"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// testSignal is the signal of testdata/vectors.txt: two tones and a
// step to the limits, 600 samples.
func testSignal(i int) int16 {
	v := 9000*math.Sin(2*math.Pi*440*float64(i)/8000) + 5000*math.Sin(2*math.Pi*1900*float64(i)/8000)
	if i > 300 && i < 340 {
		v = 30000
	}
	if i >= 340 && i < 360 {
		v = -32768
	}
	return int16(v)
}

// TestVectors checks each coding against the C++ modem: the octets of
// the encoder for testSignal, and the samples of the decoder for 300
// pseudo-random octets (the generator of C, seed 1, one sequence
// through the codings). The C++ coder
// (dsp/voice_codec.h) made testdata/vectors.txt.
func TestVectors(t *testing.T) {
	f, err := os.Open("testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	lines := 0
	rnd := uint32(1) // (one generator for all the codings)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		c, err := strconv.Atoi(fields[0][1:])
		if err != nil {
			t.Fatal(err)
		}
		want := make([]int, len(fields)-1)
		for i, s := range fields[1:] {
			want[i], _ = strconv.Atoi(s)
		}
		k := NewCodec(Coding(c))
		var got []int
		if fields[0][0] == 'E' {
			for i := range 600 {
				var b [2]byte
				for _, o := range b[:k.Encode(testSignal(i), b[:])] {
					got = append(got, int(o))
				}
			}
		} else {
			for range 300 {
				rnd = rnd*1103515245 + 12345
				var x [MaxSamples]int16
				for _, s := range x[:k.Decode(byte(rnd>>16), x[:])] {
					got = append(got, int(s))
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %d values, want %d; first difference at %d", fields[0], len(got), len(want), firstDiff(got, want))
		}
		lines++
	}
	if lines != 20 {
		t.Errorf("%d lines", lines)
	}
}

// firstDiff returns the first index where a and b differ.
func firstDiff(a, b []int) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// TestFormats checks the table: the numbers of V.253 and of Conexant,
// and the rates of each.
func TestFormats(t *testing.T) {
	for _, cml := range []int{0, 1, 4, 5, 128, 129, 130, 131, 132, 133, 134, 135, 136} {
		if FormatOf(cml) == nil {
			t.Errorf("no format %d", cml)
		}
	}
	for _, cml := range []int{2, 3, 6, 7, 8, 127, 137, 255} {
		if FormatOf(cml) != nil {
			t.Errorf("format %d", cml)
		}
	}
	for _, c := range []struct {
		cml, rate int
		want      bool
	}{{1, 8000, true}, {129, 11025, true}, {132, 7200, true}, {4, 11025, false}, {1, 9000, false}, {133, 7200, false}, {135, 9600, true}} {
		if RunsAt(c.cml, c.rate) != c.want {
			t.Errorf("RunsAt(%d, %d) != %v", c.cml, c.rate, c.want)
		}
	}
}

// snr returns the ratio of signal to error in dB of out against in,
// from sample skip on.
func snr(in, out []int16, skip int) float64 {
	var e, p float64
	for i := skip; i < min(len(in), len(out)); i++ {
		d := float64(out[i]) - float64(in[i])
		e += d * d
		p += float64(in[i]) * float64(in[i])
	}
	return 10 * math.Log10(p/e)
}

// roundTrip returns samples through an encoder and a decoder of c.
func roundTrip(c Coding, x []int16) []int16 {
	enc, dec := NewCodec(c), NewCodec(c)
	var y []int16
	for _, v := range x {
		var b [2]byte
		for _, o := range b[:enc.Encode(v, b[:])] {
			var s [MaxSamples]int16
			y = append(y, s[:dec.Decode(o, s[:])]...)
		}
	}
	return y
}

// TestRoundTrip checks the quality of each ADPCM on a 440 Hz tone once
// the step has adapted, as the tests of the C++ modem do.
func TestRoundTrip(t *testing.T) {
	for _, c := range []struct {
		c    Coding
		rate float64
		min  float64
	}{{IMAADPCM, 8000, 20}, {G726, 8000, 25}, {Zyxel2, 9600, 16}, {Zyxel3, 9600, 22}, {Zyxel4, 9600, 27}} {
		in := make([]int16, int(c.rate))
		for i := range in {
			in[i] = int16(8000 * math.Sin(2*math.Pi*440*float64(i)/c.rate))
		}
		if got := snr(in, roundTrip(c.c, in), len(in)/10); got < c.min {
			t.Errorf("coding %d: %.1f dB, want %.0f", c.c, got, c.min)
		}
	}
	x := []int16{0x1234, -1, 32767, -32768}
	if got := roundTrip(Linear16, x); !slices.Equal(got, x) {
		t.Errorf("16 bits: %v", got)
	}
}

// BenchmarkEncode measures one second of samples at 8000 Hz in each
// ADPCM.
func BenchmarkEncode(b *testing.B) {
	for _, c := range []Coding{IMAADPCM, G726, Zyxel4} {
		b.Run(strconv.Itoa(int(c)), func(b *testing.B) {
			k := NewCodec(c)
			var o [2]byte
			for b.Loop() {
				for i := range 8000 {
					k.Encode(testSignal(i%600), o[:])
				}
			}
		})
	}
}
