// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// k56rxCase is a line between the digital modem and K56Rx.
type k56rxCase struct {
	name   string
	law    g711.Law
	down   int  // the downstream rate (1 .. 13)
	pad    int  // the pad of the network (0, 1: 3 dB, 2: 6 dB)
	robbed byte // bit k: symbol k of 6 robbed (its last bit cleared)
}

// k56rxCases are the cases of pcm_golden.cpp, in its order.
var k56rxCases = []k56rxCase{
	{"ulaw-56000", g711.ULaw, 13, 0, 0},
	{"alaw-52000", g711.ALaw, 11, 0, 0},
	{"ulaw-pad3-rbs", g711.ULaw, 3, 1, 0x01},
	{"alaw-pad6-rbs", g711.ALaw, 4, 2, 0x21},
}

// k56rxResult is what k56rxRun found.
type k56rxResult struct {
	rx    *K56Rx
	evK   [8]int // the symbol of each event (R .. data), -1: none
	errs  int    // decoder errors before the silence at the end
	got   []byte // the bits decoded
	sent  []byte // the data bits sent after B1
	hbits uint32 // the hash of got, as pcm_golden.cpp
}

// k56rxRun sends the training and data of the digital modem through a
// line to K56Rx, as k56_rx_vectors of pcm_golden.cpp: an echo of the
// codec, a little noise, and the pad and the robbed bits of the
// network (from the start of TRN1B, as the J of the caller has them).
//
//   - c: the case.
func k56rxRun(t *testing.T, c k56rxCase) *k56rxResult {
	t.Helper()
	const t1b = 512 + 288 + 16368 // where TRN1B starts
	var lin [128]int16
	for i := range lin {
		lin[i] = V90UcodeLinear(c.law, i)
	}
	h := [3]float32{1, 0.12, -0.05}
	var hist [3]float32
	seed := uint32(7)
	n := 0 // codes sent
	res := &k56rxResult{rx: new(K56Rx), hbits: 2166136261}
	for i := range res.evK {
		res.evK[i] = -1
	}
	rx := res.rx
	rx.Init(c.law, 8000)
	put := func(code byte) {
		b := 2
		if (c.robbed>>((n-t1b%6+6)%6))&1 != 0 {
			b = 1
		}
		v := K56RbsValue(&lin, c.law, code, c.pad, 2, b, code&0x80 == 0)
		if code&0x80 == 0 {
			v = -v
		}
		n++
		hist[2], hist[1], hist[0] = hist[1], hist[0], v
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
		ev := [8]bool{rx.EvR, rx.EvTrained, rx.EvJs, rx.EvR2, rx.EvTrn2A, rx.EvMP, rx.EvMPAck, rx.EvData}
		for i, e := range ev {
			if e && res.evK[i] < 0 {
				res.evK[i] = rx.k
			}
		}
	}
	var tr K56Train
	tr.Init(c.law)
	tr.SetMP(12, c.down)
	for tr.Seg != K56Data {
		if tr.Seg == K56R2 {
			tr.Pad = c.pad
		}
		put(tr.Next())
	}
	var e K56Enc
	if !e.Init(K56Line{Rate: 30000 + 2000*c.down, Pad: c.pad, Law: c.law, Robbed: c.robbed}) {
		t.Fatal("encoder init")
	}
	bseed := uint32(99)
	for f := 0; f < 6+300; f++ {
		bits := make([]byte, e.FrameBits())
		for i := range bits {
			bits[i] = 1
			if f >= 6 {
				bits[i] = byte(rnd16(&bseed)>>7) & 1
			}
		}
		if f >= 6 {
			res.sent = append(res.sent, bits...)
		}
		var code [8]byte
		e.Frame(bits, &code)
		for _, x := range code {
			put(x)
		}
	}
	res.errs = rx.Errors()
	// the delay of the receiver: silence after the data
	for range 400 {
		put(0x80)
	}
	return res
}

// TestK56Rx sends the training and data of the digital modem to the
// receiver of the analogue modem: it must find R, Js, the pad and the
// robbed bits, the MP and the data, and decode the data bits. (With a
// 6 dB pad in A-law the means of TRN1B fit no model well, in the C++
// modem too: that case is only in TestGoldenK56Rx.)
func TestK56Rx(t *testing.T) {
	for _, c := range k56rxCases[:3] {
		t.Run(c.name, func(t *testing.T) {
			r := k56rxRun(t, c)
			rx := r.rx
			for i, k := range r.evK {
				if k < 0 {
					t.Fatalf("event %d did not come: %v", i, r.evK)
				}
			}
			if rx.Js != 0x8990 {
				t.Errorf("Js %#x", rx.Js)
			}
			if rx.Pad != c.pad || rx.Robbed != c.robbed {
				t.Errorf("pad %d robbed %#x, want %d %#x", rx.Pad, rx.Robbed, c.pad, c.robbed)
			}
			if rx.MP.RateAC != c.down || rx.MP.RateCA != 12 || rx.Bad {
				t.Errorf("MP %d/%d bad %v", rx.MP.RateCA, rx.MP.RateAC, rx.Bad)
			}
			if mr := rx.MaxRate(); mr < min(c.down, 12) {
				t.Errorf("max rate %d < %d", mr, c.down)
			}
			// (the silence at the end is decoded too)
			if len(r.got) < len(r.sent) {
				t.Fatalf("got %d bits of %d", len(r.got), len(r.sent))
			}
			errs := 0
			for i := range r.sent {
				if r.got[i] != r.sent[i] {
					errs++
				}
			}
			if errs != 0 || r.errs != 0 {
				t.Errorf("%d bit errors in %d, decoder errors %d", errs, len(r.got), r.errs)
			}
		})
	}
}

// TestGoldenK56Rx compares K56Rx with the C++ receiver on the same
// lines: the symbol of each event, where R2, TRN2B and the data start,
// what it found, the bits it decoded (exactly), and the error of its
// equaliser (to 1 part in 100).
func TestGoldenK56Rx(t *testing.T) {
	n := 0
	for _, f := range pcmGolden(t) {
		if f[0] != "k56rx" {
			continue
		}
		c := k56rxCases[atoi(t, f[1])]
		t.Run(c.name, func(t *testing.T) {
			r := k56rxRun(t, c)
			rx := r.rx
			bad := 0
			if rx.Bad {
				bad = 1
			}
			var w []string
			for _, k := range r.evK {
				w = append(w, strconv.Itoa(k))
			}
			w = append(w, fmt.Sprint(rx.kR2, rx.kTrn2B, rx.kData, rx.Js, rx.Pad, rx.Robbed,
				rx.MP.RateAC, bad, rx.MaxRate(), r.errs, len(r.got), r.hbits))
			want := fmt.Sprint(f[2 : len(f)-1])
			if got := fmt.Sprint(append(w[:8:8], splitFields(w[8])...)); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
			mse, err := strconv.ParseFloat(f[len(f)-1], 64)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(float64(rx.MSE)-mse) > 0.01*mse {
				t.Errorf("mse %g, want %g", rx.MSE, mse)
			}
		})
		n++
	}
	if n != len(k56rxCases) {
		t.Fatalf("%d k56rx vectors, want %d", n, len(k56rxCases))
	}
}

// splitFields returns the fields of s, split at its spaces.
func splitFields(s string) []string {
	var out []string
	cur := ""
	for _, ch := range s {
		if ch == ' ' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(ch)
	}
	return append(out, cur)
}

// BenchmarkK56Rx times the receiver on the training and 300 data frames
// of the digital modem (about 9 s of the line).
func BenchmarkK56Rx(b *testing.B) {
	t := &testing.T{}
	for b.Loop() {
		k56rxRun(t, k56rxCases[0])
	}
}
