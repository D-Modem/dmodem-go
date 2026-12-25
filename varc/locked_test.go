// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// TestLockedPlan checks the sync words, the sizes of the starting
// table, the rates and the tables of V.ARC/PCM locked (10.1 to 10.3),
// as varc_test.cpp.
func TestLockedPlan(t *testing.T) {
	if w := LockedSyncWord(0); w != 0x305F050C368D {
		t.Fatalf("sync word 0: %012x", w)
	}
	for m := byte(1); m < 4; m++ {
		if LockedSyncWord(m) == LockedSyncWord(0) {
			t.Fatalf("sync word %d is that of 0", m)
		}
	}
	if LockedSize(0) != 0 || LockedSize(1) != 53 || LockedSize(3) != 31 || LockedSize(128) != LockedSize(1) {
		t.Fatalf("sizes %d %d %d %d", LockedSize(0), LockedSize(1), LockedSize(3), LockedSize(128))
	}
	var got [128]bool
	for p := range 128 {
		got[LockedSize(p)] = true
	}
	if slices.Contains(got[:], false) {
		t.Fatal("a size is missing in 128 places")
	}
	if LockedBps(7, 0) != 53312 || LockedBps(1, 48) != 4544 {
		t.Fatalf("rates %d %d", LockedBps(7, 0), LockedBps(1, 48))
	}
	var set []byte
	for c := 0; c < 256; c += 2 {
		set = append(set, byte(c))
	}
	tb := LockedTable(16, set)
	if len(tb.Entries) != 32 || tb.Entries[0] != 0x55 || !slices.Equal(LockedSet(tb), set) {
		t.Fatalf("table %x", tb.Entries)
	}
	if LockedSet(LockedTable(16, set[:len(set)-1])) != nil {
		t.Fatal("a set of 127 codewords")
	}
}

// lockedPair runs two V.ARC/PCM locked ends back to back: alaw is the
// law of each end, path changes the codeword c of direction dir at
// sample n, and each end must ask for b bits a sample and send at bps
// at least. The two streams must arrive whole in 5 s after loading.
func lockedPair(t *testing.T, alaw [2]bool, path func(dir int, n uint64, c byte) byte, b, bps int) {
	t.Helper()
	var s [2]*Station
	var rx [2]*LockedRx
	var x [2]byte
	for k := range s {
		rx[k] = NewLockedRx(alaw[k])
		s[k] = &Station{}
		line, quiet := LineKindMu, byte(0xFF)
		if alaw[k] {
			line, quiet = LineKindALaw, 0xD5
		}
		s[k].Init(NewLockedTx(), rx[k], 8000, line)
		x[k] = quiet
	}
	d0, d1 := stream(1, 120000), stream(2, 90000)
	var r0, r1 []byte
	var loadedAt uint64
	for n := uint64(0); n < 8000*40; n++ {
		if n == 8000*2 {
			s[0].Arq.Write(d0)
			s[1].Arq.Write(d1)
		}
		y0, y1 := s[0].G711Step(x[0]), s[1].G711Step(x[1])
		x[1], x[0] = path(0, n, y0), path(1, n, y1)
		r1 = append(r1, s[0].Arq.Read()...)
		r0 = append(r0, s[1].Arq.Read()...)
		if loadedAt == 0 && s[0].Loaded() && s[1].Loaded() {
			loadedAt = n
		}
		if len(r0) == len(d0) && len(r1) == len(d1) {
			break
		}
	}
	t.Logf("loaded at %.1f s; %d and %d bits a sample, %d and %d bit/s, %d failed",
		float64(loadedAt)/8000, rx[1].AskedBits(), rx[0].AskedBits(), s[0].TxBps(), s[1].TxBps(), s[0].Failed+s[1].Failed)
	if loadedAt == 0 || loadedAt >= 8000*5 {
		t.Fatalf("loaded at %d", loadedAt)
	}
	if rx[0].AskedBits() < b || rx[1].AskedBits() < b || s[0].TxBps() < bps || s[1].TxBps() < bps {
		t.Fatalf("%d and %d bits a sample, %d and %d bit/s", rx[0].AskedBits(), rx[1].AskedBits(), s[0].TxBps(), s[1].TxBps())
	}
	if !bytes.Equal(r0, d0) || !bytes.Equal(r1, d1) {
		t.Fatalf("streams %d of %d and %d of %d", len(r0), len(d0), len(r1), len(d1))
	}
}

// TestLockedClean checks a clean path: seven bits a sample and the
// light code, in each law.
func TestLockedClean(t *testing.T) {
	for _, a := range []bool{false, true} {
		lockedPair(t, [2]bool{a, a}, func(_ int, _ uint64, c byte) byte { return c }, 7, 53312)
	}
}

// TestLockedTwoLaws checks one end in mu-law and the other in A-law:
// the network changes the law each way.
func TestLockedTwoLaws(t *testing.T) {
	lockedPair(t, [2]bool{false, true}, func(dir int, _ uint64, c byte) byte {
		from, to := g711.ULaw, g711.ALaw
		if dir == 1 {
			from, to = to, from
		}
		return g711.EncodeOctet(to, g711.DecodeOctet(from, c))
	}, 7, 40000)
}

// TestLockedRobbedBit checks a robbed bit in every sixth codeword, and
// lost packets now and then: a smaller set.
func TestLockedRobbedBit(t *testing.T) {
	g := rand.New(rand.NewPCG(7, 7))
	var drop [2]int
	lockedPair(t, [2]bool{false, false}, func(dir int, n uint64, c byte) byte {
		if n > 8000*8 && n%160 == 0 && g.IntN(300) == 0 {
			drop[dir] = 160
		}
		if drop[dir] > 0 {
			drop[dir]--
			return 0xFF
		}
		if n%6 == 5 {
			return c | 1
		}
		return c
	}, 6, 30000)
}

// BenchmarkLockedStations measures two V.ARC/PCM locked ends back to
// back, loaded, with a stream each way: the time of one codeword each
// way.
func BenchmarkLockedStations(b *testing.B) {
	var s [2]*Station
	for k := range s {
		s[k] = &Station{}
		s[k].Init(NewLockedTx(), NewLockedRx(false), 8000, LineKindMu)
	}
	x := [2]byte{0xFF, 0xFF}
	d := stream(3, 1<<20)
	step := func() {
		if s[0].Arq.Pending() < 4096 {
			s[0].Arq.Write(d[:4096])
			s[1].Arq.Write(d[:4096])
		}
		x[1], x[0] = s[0].G711Step(x[0]), s[1].G711Step(x[1])
		s[0].Arq.Read()
		s[1].Arq.Read()
	}
	for n := 0; n < 8000*3 && !(s[0].Loaded() && s[1].Loaded()); n++ {
		step()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		step()
	}
}
