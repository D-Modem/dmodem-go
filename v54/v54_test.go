// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v54

import "testing"

// TestSelfCheck runs +TSELF's checks.
func TestSelfCheck(t *testing.T) {
	if !SelfCheck() {
		t.Fatal("the self-check fails")
	}
}

// TestPrbs9 checks the period of V.52's pattern and its first bits (the
// 9 ONEs).
func TestPrbs9(t *testing.T) {
	p := NewPrbs9()
	first := make([]uint8, 511)
	for i := range first {
		first[i] = p.Bit()
	}
	for i := range 9 {
		if first[i] != 1 {
			t.Fatalf("bit %d is %d, want the 9 ONEs first", i, first[i])
		}
	}
	for i := range 511 {
		if b := p.Bit(); b != first[i] {
			t.Fatalf("bit %d of the second period is %d, want %d", i, b, first[i])
		}
	}
}

// pair runs two loop tests, A and B, against each other over a channel
// of the given delay in bits, for n bits. The DTE of each sends ones.
// It calls each(i) after bit i.
func pair(a, b *LoopTest, delay, n int, each func(i int)) {
	ab := make([]uint8, delay)
	ba := make([]uint8, delay)
	for i := range ab {
		ab[i], ba[i] = 1, 1
	}
	for i := range n {
		ta, tb := a.Tx(1), b.Tx(1)
		ab, ba = append(ab, ta), append(ba, tb)
		a.Rx(ba[0])
		b.Rx(ab[0])
		ab, ba = ab[1:], ba[1:]
		if each != nil {
			each(i)
		}
	}
}

// TestLoop2 runs loop 2 with the self-test between two modems: A asks
// for it, B grants it, the pattern goes round with no errors, then A
// ends it and B stops the loop.
func TestLoop2(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grant bool
	}{{"granted", true}, {"refused", false}} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := New(), New()
			for _, x := range []*LoopTest{a, b} {
				x.SetPlain(true)
				x.SetRate(2400)
			}
			b.SetGrant(tc.grant)
			a.Remote(true)
			var evA, evB []Event
			pair(a, b, 37, 40000, func(i int) {
				if e := a.TakeEvent(); e != EvNone {
					evA = append(evA, e)
				}
				if e := b.TakeEvent(); e != EvNone {
					evB = append(evB, e)
				}
				if i == 30000 && a.Phase() == Test {
					a.End()
				}
			})
			if !tc.grant {
				if len(evA) != 1 || evA[0] != EvNoAck || len(evB) != 0 {
					t.Fatalf("events A %v, B %v; want A no ACK, B none", evA, evB)
				}
				return
			}
			want := []Event{EvStarted, EvEnded}
			if len(evA) != 2 || evA[0] != want[0] || evA[1] != want[1] {
				t.Fatalf("events of A %v, want %v", evA, want)
			}
			if len(evB) != 2 || evB[0] != EvLooping || evB[1] != EvUnlooped {
				t.Fatalf("events of B %v, want looping and unlooped", evB)
			}
			c := a.Checker()
			if !c.Locked() || c.Errors() != 0 || c.Bits() < 15000 {
				t.Fatalf("self-test: locked %v, %d errors in %d bits", c.Locked(), c.Errors(), c.Bits())
			}
			if a.Active() || b.Active() {
				t.Fatalf("a test still runs: A %d, B %d", a.Phase(), b.Phase())
			}
		})
	}
}

// TestBer runs the error rate test on A's loop 2 with errors put in on
// the way back: each error is counted once, in its block.
func TestBer(t *testing.T) {
	a, b := New(), New()
	for _, x := range []*LoopTest{a, b} {
		x.SetPlain(true)
		x.SetRate(9600)
	}
	b.SetGrant(true)
	a.Remote(false)
	started := false
	var put int
	ab := []uint8{}
	for i := 0; i < 60000; i++ {
		ta, tb := a.Tx(1), b.Tx(1)
		ab = append(ab, ta)
		if started && a.Ber().On && a.Checker().Locked() && i%1000 == 500 {
			tb ^= 1
			put++
		}
		a.Rx(tb)
		b.Rx(ab[0])
		ab = ab[1:]
		if a.TakeEvent() == EvStarted {
			if !a.BerStart(3, 1000, 40) {
				t.Fatal("BerStart refused in the test phase")
			}
			started = true
		}
	}
	r := a.Ber()
	if !started || r.On || r.Left != 0 {
		t.Fatalf("the test did not run to its end: started %v, %+v", started, r)
	}
	if r.BitErrors == 0 || r.BitErrors != r.BlockErrors || int(r.BitErrors) > put {
		t.Fatalf("%d bit errors, %d block errors, %d put in", r.BitErrors, r.BlockErrors, put)
	}
}

// BenchmarkLoopIdle is the cost of the loop test in the data path when
// no test runs: one bit each way.
func BenchmarkLoopIdle(b *testing.B) {
	l := New()
	for b.Loop() {
		l.Rx(l.Tx(1))
	}
}
