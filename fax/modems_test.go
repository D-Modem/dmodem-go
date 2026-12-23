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
	for !tx.Done {
		line(tx.Sample())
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
