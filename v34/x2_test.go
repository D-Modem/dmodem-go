// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// TestGoldenX2Rec compares the records of x2 with the C++ modem's.
func TestGoldenX2Rec(t *testing.T) {
	w := []uint16{0xf33c, 0x7fff, 0x0000, 0x0500}
	n := 0
	for _, l := range pcmGolden(t) {
		if l[0] != "x2rec" {
			continue
		}
		nw := atoi(t, l[1])
		var b [128]byte
		ln := X2Record(w[:nw], b[:])
		back := make([]uint16, nw)
		ok := X2RecordParse(b[:], back)
		b[20] ^= 1
		bad := X2RecordParse(b[:], back)
		b[20] ^= 1
		if ln != atoi(t, l[2]) || ok != (l[3] == "0") || bad != (l[4] == "0") {
			t.Errorf("%d words: len %d ok %v bad %v, want %s %s %s", nw, ln, ok, bad, l[2], l[3], l[4])
		}
		for i := 0; i < ln; i++ {
			if int(b[i]) != atoi(t, l[5+i]) {
				t.Errorf("%d words: bit %d differs", nw, i)
				break
			}
		}
		n++
	}
	if n != 4 {
		t.Fatalf("%d cases", n)
	}
}

// TestGoldenX2Train compares the server's training and data mapper of
// x2 with the C++ modem's.
func TestGoldenX2Train(t *testing.T) {
	cases := [][2]int{{0, 0}, {8, 0}, {14, 0}, {5, 1}, {12, 2}}
	var want []string
	for _, l := range pcmGolden(t) {
		if l[0] == "x2train" {
			want = append(want, fmt.Sprint(l[1:]))
		}
	}
	var got []string
	for c, k := range cases {
		var tr X2Train
		tr.Init()
		if k[0] != 0 {
			tr.DataRate = X2RateFor(k[0], k[1])
		}
		seed := uint32(31 + c)
		for tr.Seg != X2Data {
			seg := tr.Seg
			h := uint32(2166136261)
			n := 0
			var first []string
			for tr.Seg == seg {
				switch {
				case seg == X2Sil && n == 100,
					seg == X2Sync && n == X2SyncMin-3,
					seg == X2Rec && tr.RecN == 3:
					tr.Go = true
				}
				code := tr.Next(nil)
				h = fnv(h, int(code))
				if n < 48 {
					first = append(first, strconv.Itoa(int(code)))
				}
				n++
			}
			f := append([]string{strconv.Itoa(c), strconv.Itoa(seg), strconv.Itoa(n),
				strconv.FormatUint(uint64(h), 10)}, first...)
			got = append(got, fmt.Sprint(f))
		}
		h := uint32(2166136261)
		raw := [X2Frame]byte{0xff, 0x7f, 0xc1, 0x41, 0x90, 0x10}
		for f := 0; f < 200; f++ {
			bits := make([]byte, tr.Map.FrameBits())
			for i := range bits {
				bits[i] = byte(rnd16(&seed)>>7) & 1
			}
			if f == 50 {
				tr.Raw = &raw
			}
			for range X2Frame {
				h = fnv(h, int(tr.Next(bits)))
			}
		}
		got = append(got, fmt.Sprint([]string{strconv.Itoa(c), "data",
			strconv.Itoa(tr.Map.FrameBits()), strconv.FormatUint(uint64(h), 10), strconv.Itoa(tr.Map.rds)}))
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}

// x2rxResult is what x2rxRun found.
type x2rxResult struct {
	rx        *X2Rx
	evK       [7]int
	pad       int
	nbits     int
	hbits     uint32
	sent, got []byte
	frameBits int
}

// x2pads holds the factors of the digital pads of the line.
var x2pads = [3]float64{1, 0.7079457843841379, 0.5011872336272722}

// x2rxRun sends the server's training and 300 frames of random data
// through a line (the pad of the network, an echo of the codec, a
// little noise) to an X2Rx, as pcm_golden.cpp.
//
//   - down: the rate index of the data.
//   - mode: the pad.
func x2rxRun(down, mode int) *x2rxResult {
	res := &x2rxResult{rx: new(X2Rx), hbits: 2166136261, pad: -2}
	for i := range res.evK {
		res.evK[i] = -1
	}
	rx := res.rx
	dr := X2RateFor(down, mode)
	if mode != 0 {
		rx.Init(8000, nil)
	} else {
		rx.Init(8000, dr)
	}
	h := [3]float32{1, 0.12, -0.05}
	var hist [3]float32
	seed := uint32(11)
	put := func(code byte) {
		g := K56G711(code, g711.ULaw)
		v := float64(g711.DecodeOctet(g711.ULaw, g))
		if mode != 0 {
			o := g711.EncodeOctet(g711.ULaw, int16(math.RoundToEven(v*x2pads[mode])))
			v = float64(g711.DecodeOctet(g711.ULaw, o))
		}
		hist[2], hist[1], hist[0] = hist[1], hist[0], float32(v)
		y := float32(0)
		for i := range h {
			y += h[i] * hist[i]
		}
		y += float32(int(rnd16(&seed))-0x8000) / 4096
		rx.Line(y)
		var bb [256]byte
		m := rx.Take(bb[:])
		for _, x := range bb[:m] {
			res.hbits = fnv(res.hbits, int(x))
		}
		res.got = append(res.got, bb[:m]...)
		res.nbits += m
		ev := [7]bool{rx.EvPre, rx.EvTrained, rx.EvJs != 0, rx.EvSync, rx.EvRec, rx.EvStart, rx.EvData}
		for i, e := range ev {
			if e && res.evK[i] < 0 {
				res.evK[i] = rx.k
			}
		}
	}
	var tr X2Train
	tr.Init()
	tr.DataRate = dr
	n := 0
	for tr.Seg != X2Data {
		switch {
		case tr.Seg == X2Sil && n == 200,
			tr.Seg == X2Sync && n >= 30000,
			tr.Seg == X2Rec && tr.RecN == 4:
			tr.Go = true
		}
		seg := tr.Seg
		put(tr.Next(nil))
		n++
		if seg == X2Sync && tr.Seg != seg {
			res.pad = rx.MeasurePad()
			rx.ESent = true
		}
	}
	bseed := uint32(99)
	res.frameBits = tr.Map.FrameBits()
	for f := 0; f < 300; f++ {
		bits := make([]byte, tr.Map.FrameBits())
		for i := range bits {
			bits[i] = byte(rnd16(&bseed)>>7) & 1
		}
		res.sent = append(res.sent, bits...)
		for range X2Frame {
			put(tr.Next(bits))
		}
	}
	for range 400 {
		put(0x80)
	}
	return res
}

// x2rxCases are the cases of pcm_golden.cpp: the rate index and the
// pad.
var x2rxCases = [][2]int{{1, 0}, {8, 0}, {1, 1}}

// TestX2Rx checks that the receiver gets through the training and
// decodes the data that was sent.
func TestX2Rx(t *testing.T) {
	for _, c := range x2rxCases {
		t.Run(fmt.Sprintf("down%d_pad%d", c[0], c[1]), func(t *testing.T) {
			res := x2rxRun(c[0], c[1])
			rx := res.rx
			if rx.EvJs != 1 || !rx.EvData || rx.RecW != [3]uint16{0xf33c, 0x7fff, 0} || res.pad != c[1] {
				t.Fatalf("js %d data %v rec %04x pad %d", rx.EvJs, rx.EvData, rx.RecW, res.pad)
			}
			if len(res.got) < len(res.sent) || !bytes.Equal(res.got[:len(res.sent)], res.sent) {
				t.Fatalf("got %d bits, the %d sent differ", len(res.got), len(res.sent))
			}
		})
	}
}

// TestGoldenX2Rx compares the receiver with the C++ modem's: exactly,
// but for its mse (1 %).
func TestGoldenX2Rx(t *testing.T) {
	n := 0
	for _, l := range pcmGolden(t) {
		if l[0] != "x2rx" {
			continue
		}
		c := atoi(t, l[1])
		res := x2rxRun(x2rxCases[c][0], x2rxCases[c][1])
		rx := res.rx
		got := []string{l[0], l[1]}
		for _, k := range res.evK {
			got = append(got, strconv.Itoa(k))
		}
		got = append(got, fmt.Sprintf("%d %d %d %04x %04x %04x %d %d %d %d %d %d",
			rx.EvJs, rx.jwGood, res.pad, rx.RecW[0], rx.RecW[1], rx.RecW[2], rx.RecN,
			rx.BestRate(), rx.errFrames, rx.frames, res.nbits, res.hbits))
		g := fmt.Sprint(got)
		w := fmt.Sprint(l[:len(l)-1])
		if g != w {
			t.Errorf("case %d:\n got %s\nwant %s", c, g, w)
		}
		mse, _ := strconv.ParseFloat(l[len(l)-1], 64)
		if math.Abs(float64(rx.MSE)-mse) > 0.01*mse {
			t.Errorf("case %d: mse %g, want %g", c, rx.MSE, mse)
		}
		n++
	}
	if n != len(x2rxCases) {
		t.Fatalf("%d cases", n)
	}
}

// BenchmarkX2Rx runs the receiver over the training and data of one
// case (about 8 s of line).
func BenchmarkX2Rx(b *testing.B) {
	for range b.N {
		x2rxRun(8, 0)
	}
}
