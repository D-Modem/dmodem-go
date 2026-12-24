// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

// loop sends n random bits with a transmitter of m to a receiver of m
// through a line with a gain and white noise. It returns the bits sent
// and the bits received.
//
//   - m: the modulation.
//   - short: the V.17 short train.
//   - n: the data bits.
//   - gain: the line gain.
//   - noise: the rms of the noise.
//   - mem: the V.17 memory of an earlier long train, or nil.
func loop(m Mod, short bool, n int, gain, noise float32, mem *Memory) (sent, got []byte) {
	return loopHole(m, short, n, gain, noise, mem, 0, 0)
}

// loopHole is loop with a silence of holeLen samples in the signal,
// holeAt samples after the start of the transmitter.
func loopHole(m Mod, short bool, n int, gain, noise float32, mem *Memory, holeAt, holeLen int) (sent, got []byte) {
	rnd := rand.New(rand.NewSource(int64(m)))
	var tx Tx
	var rx Rx
	tx.Init(m, short, 8000, func() int {
		if len(sent) >= n {
			return BitEnd
		}
		b := byte(rnd.Intn(2))
		sent = append(sent, b)
		return int(b)
	})
	rx.Init(m, short, 8000, func(b int) { got = append(got, byte(b)) }, mem)
	line := func(x float32) { rx.Sample(gain*x + noise*float32(rnd.NormFloat64())) }
	for range 800 {
		line(0)
	}
	for i := 0; !tx.Done; i++ {
		x := tx.Sample()
		if i >= holeAt && i < holeAt+holeLen {
			x = 0
		}
		line(x)
	}
	for range 800 {
		line(0)
	}
	if mem != nil {
		rx.Save(mem)
	}
	return sent, got
}

// TestLoop sends data through each modulation, at half the level and
// with noise, and finds the data whole in the received bits. The V.17
// rates send a second page with the short train.
func TestLoop(t *testing.T) {
	for _, m := range []Mod{ModV27_2400, ModV27_4800, ModV29_4800, ModV29_7200, ModV29_9600,
		ModV17_7200, ModV17_9600, ModV17_12000, ModV17_14400} {
		t.Run(fmt.Sprintf("%v/%d", m, m.Bps()), func(t *testing.T) {
			t.Parallel()
			var mem Memory
			sent, got := loop(m, false, 20000, 0.5, 20, &mem)
			if !bytes.Contains(got, sent) {
				t.Fatalf("long train: data lost (%d bits in)", len(got))
			}
			if !m.isV17() {
				return
			}
			if !mem.valid {
				t.Fatal("no memory after the long train")
			}
			sent, got = loop(m, true, 20000, 0.5, 20, &mem)
			if !bytes.Contains(got, sent) {
				t.Fatalf("short train: data lost (%d bits in)", len(got))
			}
		})
	}
}

// BenchmarkRx measures the receivers on one second of signal each, from
// the search for the training (the demodulator and the detector).
func BenchmarkRx(b *testing.B) {
	for _, m := range []Mod{ModV27_4800, ModV29_9600, ModV17_14400} {
		b.Run(fmt.Sprintf("%v/%d", m, m.Bps()), func(b *testing.B) {
			var tx Tx
			tx.Init(m, false, 8000, func() int { return 1 })
			sig := make([]float32, 8000*3)
			for i := range sig {
				sig[i] = tx.Sample()
			}
			var rx Rx
			b.ResetTimer()
			for range b.N {
				rx.Init(m, false, 8000, func(int) {}, nil)
				for _, x := range sig[16000:] {
					rx.Sample(x)
				}
			}
		})
	}
}

// wrongSpan finds the start of sent in got and returns the bits from
// the first wrong one to the last (0: none), or -1 when sent is not
// found.
func wrongSpan(sent, got []byte) int {
	at := bytes.Index(got, sent[:64])
	if at < 0 {
		return -1
	}
	first, last := -1, -1
	for i, b := range sent {
		if at+i >= len(got) || got[at+i] != b {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0
	}
	return last - first + 1
}

// TestDropHold puts a short drop of the signal (20 and 40 ms of
// silence, lost packets over VoIP) in a page of each modulation. The
// bits may be wrong in the drop only: before the hold, the equalizer
// and the carrier loop adapted on the silence, and the rest of the page
// was wrong.
func TestDropHold(t *testing.T) {
	for _, m := range []Mod{ModV27_4800, ModV29_9600, ModV17_14400} {
		for _, ms := range []int{20, 40} {
			t.Run(fmt.Sprintf("%v/%d/%dms", m, m.Bps(), ms), func(t *testing.T) {
				t.Parallel()
				// (the drop 3 s into the signal, well into the data)
				sent, got := loopHole(m, false, 6*m.Bps(), 0.5, 20, nil, 3*8000, ms*8)
				span := wrongSpan(sent, got)
				t.Logf("wrong bits over %d bits (%.3f s)", span, float64(span)/float64(m.Bps()))
				// the drop and 50 ms
				if most := (ms + 50) * m.Bps() / 1000; span < 0 || span > most {
					t.Errorf("wrong bits over %d bits, want %d at most", span, most)
				}
			})
		}
	}
}
