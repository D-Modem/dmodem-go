// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t45

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

// These tests are ports of dsp/test/t45_test.cpp.

// TestAppendixI decodes the stream of T.45 Appendix I (10 values in 4
// runs, the third with a 3-octet RUNLEN), and encodes it again with a
// 1-octet RUNLEN.
func TestAppendixI(t *testing.T) {
	in := []byte{0x03, 0x01, 0x00, 0x00, 0x00, 0x0a,
		0x03, 0xff, 0xff, 0xff,
		0x02, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x01, 0xff, 0xff, 0xff,
		0x04, 0x80, 0x80, 0x00}
	v, used := Decode(in, 0)
	if v == nil || used != len(in) || v.NComp != 3 || v.CompLen != 1 || v.Count() != 10 {
		t.Fatalf("%+v %d", v, used)
	}
	want := []uint32{255, 255, 255, 255, 255, 255, 255, 255, 255, 0, 0, 0,
		0, 0, 0, 255, 255, 255, 128, 128, 0, 128, 128, 0, 128, 128, 0, 128, 128, 0}
	if !slices.Equal(v.Vals, want) {
		t.Fatalf("%v", v.Vals)
	}
	short := []byte{0x03, 0x01, 0x00, 0x00, 0x00, 0x0a,
		0x03, 0xff, 0xff, 0xff,
		0x02, 0x00, 0x00, 0x00,
		0x01, 0xff, 0xff, 0xff,
		0x04, 0x80, 0x80, 0x00}
	if out := Encode(v, nil); !bytes.Equal(out, short) {
		t.Fatalf("% x", out)
	}
}

// TestLongRuns checks a run longer than 255 (the 3-octet RUNLEN), one
// longer than 65535 (two runs), a run of 0 (valid, it adds nothing) and
// no values.
func TestLongRuns(t *testing.T) {
	v := &Values{NComp: 1, Vals: slices.Repeat([]uint32{7}, 300)}
	if out := Encode(v, nil); !bytes.Equal(out, []byte{0x01, 0x01, 0x00, 0x00, 0x01, 0x2c, 0x00, 0x01, 0x2c, 0x07}) {
		t.Fatalf("% x", out)
	}
	v.Vals = slices.Repeat([]uint32{9}, 70000)
	out := Encode(v, nil)
	if !bytes.Equal(out, []byte{0x01, 0x01, 0x00, 0x01, 0x11, 0x70, 0x00, 0xff, 0xff, 0x09, 0x00, 0x11, 0x71, 0x09}) {
		t.Fatalf("% x", out)
	}
	if d, _ := Decode(out, 0); d == nil || !slices.Equal(d.Vals, v.Vals) {
		t.Fatal("70000 values")
	}
	zero := []byte{0x01, 0x01, 0x00, 0x00, 0x00, 0x02, 0x00, 0x00, 0x00, 0x05, 0x02, 0x06}
	if d, _ := Decode(zero, 0); d == nil || !slices.Equal(d.Vals, []uint32{6, 6}) {
		t.Fatalf("a run of 0: %+v", d)
	}
	v.Vals = nil
	out = Encode(v, nil)
	if d, _ := Decode(out, 0); !bytes.Equal(out, []byte{1, 1, 0, 0, 0, 0}) || d == nil || d.Count() != 0 {
		t.Fatalf("no values: % x", out)
	}
}

// TestRoundTrip codes random lists of components of 1, 2 and 4 octets.
func TestRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 7))
	for _, cl := range []int{1, 2, 4} {
		for _, nc := range []int{1, 3, 4} {
			v := &Values{NComp: nc, CompLen: cl}
			mask := uint32(0xffffffff)
			if cl != 4 {
				mask = 1<<(8*cl) - 1
			}
			for i := 0; i < 2000; {
				n := 3
				if rnd.IntN(4) == 0 {
					n = 600
				}
				run := 1 + rnd.IntN(n)
				c := make([]uint32, nc)
				for k := range c {
					c[k] = rnd.Uint32() & mask
					if rnd.IntN(2) == 0 {
						c[k] &= 0xff
					}
				}
				for range run {
					v.Vals = append(v.Vals, c...)
					i++
				}
			}
			out := append(Encode(v, nil), 0x55) // (data after it is not read)
			d, used := Decode(out, 0)
			if out[0] != byte(nc) || out[1] != byte(cl) || d == nil || used != len(out)-1 ||
				d.NComp != nc || d.CompLen != cl || !slices.Equal(d.Vals, v.Vals) {
				t.Fatalf("%d components of %d octets", nc, cl)
			}
		}
	}
}

// TestNotValid decodes data that is not valid: NCOMP 0, COMPLEN 3, a
// run past NVALS, data cut short, NVALS over the limit.
func TestNotValid(t *testing.T) {
	ok := []byte{0x01, 0x01, 0x00, 0x00, 0x00, 0x03, 0x03, 0x05}
	if d, _ := Decode(ok, 0); d == nil {
		t.Fatal("valid data")
	}
	for _, c := range []struct{ i, v int }{{0, 0}, {1, 3}, {6, 4}} {
		b := slices.Clone(ok)
		b[c.i] = byte(c.v)
		if d, _ := Decode(b, 0); d != nil {
			t.Fatalf("octet %d of %d", c.i, c.v)
		}
	}
	for n := range len(ok) {
		if d, _ := Decode(ok[:n], 0); d != nil {
			t.Fatalf("%d octets", n)
		}
	}
	if d, _ := Decode(ok, 2); d != nil {
		t.Fatal("over the limit")
	}
	if d, _ := Decode([]byte{0xff, 0x04, 0xff, 0xff, 0xff, 0xff, 0x00, 0xff, 0xff}, 0); d != nil {
		t.Fatal("too many")
	}
}
