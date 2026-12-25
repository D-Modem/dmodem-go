// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package rs

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// trial counts the outcomes of a set of codewords.
type trial struct{ ok, failed, wrong int }

// trials decodes count random codewords of RS(n,k) with v errors and e
// erasures.
func trials(t *testing.T, n, k, v, e, count int, seed uint64) trial {
	c, err := New(n, k)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(seed, 1))
	var tr trial
	for range count {
		msg, cw := make([]byte, k), make([]byte, n)
		for i := range msg {
			msg[i] = byte(rng.Uint32())
		}
		c.Encode(msg, cw)
		rx := bytes.Clone(cw)
		er := make([]byte, n)
		pos := rng.Perm(n)
		for i := range v + e {
			rx[pos[i]] ^= byte(1 + rng.IntN(255))
			if i >= v {
				er[pos[i]] = 1
			}
		}
		var erased []byte
		if e > 0 {
			erased = er
		}
		switch r := c.Decode(rx, erased); {
		case r < 0:
			tr.failed++
		case bytes.Equal(rx, cw):
			tr.ok++
		default:
			tr.wrong++
		}
	}
	return tr
}

// TestRoots checks the codewords of RS(32,k): systematic, decoded as
// they are; a bad n or k refused. (The C++ test also checks the roots
// of the generator; Decode's syndromes check them here.)
func TestRoots(t *testing.T) {
	for _, k := range []int{28, 24, 16} {
		c, err := New(32, k)
		if err != nil {
			t.Fatal(err)
		}
		msg, cw := make([]byte, 32), make([]byte, 32)
		for i := range k {
			msg[i] = byte(i*29 + 7)
		}
		c.Encode(msg, cw)
		if !bytes.Equal(msg[:k], cw[:k]) {
			t.Errorf("RS(32,%d) is not systematic", k)
		}
		var s [MaxCheck]byte
		if c.syndromes(cw, &s) {
			t.Errorf("RS(32,%d): a root of the generator is not a root of the codeword", k)
		}
		if r := c.Decode(cw, nil); r != 0 {
			t.Errorf("RS(32,%d): decode %d", k, r)
		}
	}
	if _, err := New(256, 200); err == nil {
		t.Error("n 256 taken")
	}
	if _, err := New(32, 32); err == nil {
		t.Error("k = n taken")
	}
}

// TestCorrects checks that v errors and e erasures with 2v + e <= n - k
// are all corrected.
func TestCorrects(t *testing.T) {
	cases := []struct{ k, v, e int }{
		{28, 2, 0}, {28, 0, 4}, {28, 1, 2},
		{24, 4, 0}, {24, 0, 8}, {24, 2, 4}, {24, 3, 2},
		{16, 8, 0}, {16, 0, 16}, {16, 5, 6}, {16, 1, 14},
	}
	for _, c := range cases {
		if tr := trials(t, 32, c.k, c.v, c.e, 300, uint64(c.k*100+c.v*10+c.e)); tr.ok != 300 {
			t.Errorf("RS(32,%d) v %d e %d: %+v", c.k, c.v, c.e, tr)
		}
	}
	if tr := trials(t, 255, 239, 8, 0, 50, 1); tr.ok != 50 {
		t.Errorf("RS(255,239) 8 errors: %+v", tr)
	}
	if tr := trials(t, 255, 239, 3, 10, 50, 2); tr.ok != 50 {
		t.Errorf("RS(255,239) 3 errors 10 erasures: %+v", tr)
	}
}

// TestBeyond checks one error beyond what the code corrects: seldom
// right, seldom wrong; and more erasures than check octets refused.
func TestBeyond(t *testing.T) {
	cases := []struct{ k, v, e int }{{28, 3, 0}, {24, 5, 0}, {16, 9, 0}, {24, 3, 3}}
	for _, c := range cases {
		tr := trials(t, 32, c.k, c.v, c.e, 500, uint64(c.k+c.v))
		if tr.ok >= 10 || tr.wrong >= 25 {
			t.Errorf("RS(32,%d) v %d e %d: %+v", c.k, c.v, c.e, tr)
		}
	}
	c, _ := New(32, 28)
	cw, er := make([]byte, 32), make([]byte, 32)
	for i := range 5 {
		er[i] = 1
	}
	cw[0] = 1
	if r := c.Decode(cw, er); r != -1 {
		t.Errorf("5 erasures in RS(32,28): %d", r)
	}
}

// BenchmarkDecode decodes RS(32,24) codewords with 2 errors and 4
// erasures.
func BenchmarkDecode(b *testing.B) {
	c, _ := New(32, 24)
	msg, cw := make([]byte, 24), make([]byte, 32)
	for i := range msg {
		msg[i] = byte(i * 7)
	}
	c.Encode(msg, cw)
	er := make([]byte, 32)
	for i := range 4 {
		er[i*5] = 1
	}
	rx := make([]byte, 32)
	for b.Loop() {
		copy(rx, cw)
		rx[1] ^= 0x55
		rx[3] ^= 0x21
		for i := range 4 {
			rx[i*5] ^= 0x0f
		}
		c.Decode(rx, er)
	}
}
