// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v110

import (
	"math/rand"
	"testing"
)

// TestRoundTrip puts random user bits of each framed rate in frames,
// sends their bits after some noise, and takes them back after frame
// sync: the bits, E1-E3 and S and X arrive as sent, and Found gives the
// rate back (300 bit/s gives 600).
func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := range rates {
		r := &rates[i]
		if r.Fill == Octet56 {
			continue
		}
		var a, b Adapt
		a.Init(r)
		b.Init(r)
		var s Sync
		s.Init()
		for range 37 {
			s.Put(byte(rng.Intn(2)))
		}
		var sent [][]byte
		got := 0
		for n := range 20 {
			u := make([]byte, r.UserBits)
			for k := range u {
				u[k] = byte(rng.Intn(2))
			}
			sent = append(sent, u)
			var f Frame
			a.ToFrame(&f, u)
			f.S, f.X = 0, byte(n&1)
			var bits [80]byte
			f.Bits(&bits)
			for _, x := range bits {
				if !s.Put(x) {
					continue
				}
				rf := s.Frame()
				back := make([]byte, r.UserBits)
				b.FromFrame(back, rf)
				if string(back) != string(sent[n]) || rf.X != byte(n&1) || rf.S != 0 {
					t.Fatalf("%d bit/s frame %d: got %v, want %v", r.User, n, back, sent[n])
				}
				want := r
				if r.User == 300 {
					want = ByUser(600)
				}
				if fr := Found(r.IR, rf.E[0]|rf.E[1]<<1|rf.E[2]<<2); fr != want {
					t.Fatalf("%d bit/s: found %v", r.User, fr)
				}
				got++
			}
		}
		// (in sync after the third alignment pattern)
		if got < 17 {
			t.Errorf("%d bit/s: %d frames", r.User, got)
		}
	}
}

// TestMasks checks the user bits of the fills of Tables 6d and 6f.
func TestMasks(t *testing.T) {
	for f, want := range []int{48, 36, 30} {
		n := 0
		for _, b := range masks[f] {
			n += int(b)
		}
		if n != want {
			t.Errorf("fill %d: %d user bits, want %d", f, n, want)
		}
	}
}
