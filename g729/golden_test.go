// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// signal makes the input of testdata/g729.txt with integer arithmetic
// only, as tools/golden/g729_golden.cpp does: bursts of a triangle wave
// with a changing pitch and a changing level, with noise under them.
type signal struct {
	seed, phase uint32
	n           int32
}

// next returns the next sample of frame f.
func (s *signal) next(f int) int16 {
	s.seed = s.seed*1103515245 + 12345
	noise := (int32(s.seed>>16&0x7fff) - 16384) >> 5
	s.phase += 0x00800000 + uint32(s.n%4000)*0x200
	tri := int32(s.phase>>16) - 32768
	if tri < 0 {
		tri = -tri
	}
	tri -= 16384
	e := s.n % 800
	if e >= 400 {
		e = 800 - e
	}
	s.n++
	var v int32
	if f/50%3 != 2 {
		v = tri * e / 400 / 3
	}
	v += noise
	if v > max16 {
		v = max16
	}
	if v < min16 {
		v = min16
	}
	return int16(v)
}

// fnv returns the FNV-1a hash of the samples as little-endian octets.
func fnv(pcm []int16) uint32 {
	h := uint32(2166136261)
	for _, v := range pcm {
		for b := 0; b < 2; b++ {
			h ^= uint32(uint8(uint16(v) >> (8 * b)))
			h *= 16777619
		}
	}
	return h
}

// TestGolden checks the coder against the C++ codec of D-Modem
// (testdata/g729.txt): the same parameters from the encoder, with and
// without DTX, and the same samples from the decoder, with lost frames.
func TestGolden(t *testing.T) {
	f, err := os.Open("../testdata/g729.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type runState struct {
		enc  *Encoder
		dec  *Decoder
		sig  signal
		lost int
	}
	runs := [2]*runState{
		{enc: NewEncoder(), dec: NewDecoder(), sig: signal{seed: 1}, lost: 23},
		{enc: NewEncoder(), dec: NewDecoder(), sig: signal{seed: 1}, lost: 37},
	}
	runs[1].enc.SetDTX(true)
	lines := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 6 || fl[0] != "frame" {
			t.Fatalf("bad line %q", sc.Text())
		}
		id, _ := strconv.Atoi(fl[1])
		n, _ := strconv.Atoi(fl[2])
		r := runs[id]
		var pcm, out [Frame]int16
		for i := range pcm {
			pcm[i] = r.sig.next(n)
		}
		var prm [Prms]int16
		typ := r.enc.Encode(pcm[:], &prm)
		r.dec.DecodeType(typ, prm[:], n%r.lost == r.lost-1, out[:])
		got := fmt.Sprintf("%d", typ)
		np := map[Type]int{Speech: Prms, SID: SidPrms}[typ]
		for _, v := range prm[:np] {
			got += fmt.Sprintf(" %d", v)
		}
		got += fmt.Sprintf(" pcm %08x", fnv(out[:]))
		if want := strings.Join(fl[3:], " "); got != want {
			t.Fatalf("run %d frame %d: %s, want %s", id, n, got, want)
		}
		lines++
	}
	if lines != 750 {
		t.Errorf("%d frames, want 750", lines)
	}
}

// benchSpeech returns a second of the input of TestGolden.
func benchSpeech() []int16 {
	s := signal{seed: 1}
	in := make([]int16, 8000)
	for i := range in {
		in[i] = s.next(i / Frame)
	}
	return in
}

// BenchmarkEncode codes a second of speech (100 frames) without DTX.
func BenchmarkEncode(b *testing.B) {
	in := benchSpeech()
	enc := NewEncoder()
	var prm [Prms]int16
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for f := 0; f+Frame <= len(in); f += Frame {
			enc.Encode(in[f:], &prm)
		}
	}
}

// BenchmarkDecode decodes a second of speech (100 frames).
func BenchmarkDecode(b *testing.B) {
	in := benchSpeech()
	enc := NewEncoder()
	frames := make([][Prms]int16, 0, len(in)/Frame)
	for f := 0; f+Frame <= len(in); f += Frame {
		var prm [Prms]int16
		enc.Encode(in[f:], &prm)
		frames = append(frames, prm)
	}
	dec := NewDecoder()
	var pcm [Frame]int16
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for f := range frames {
			dec.Decode(&frames[f], false, pcm[:])
		}
	}
}
