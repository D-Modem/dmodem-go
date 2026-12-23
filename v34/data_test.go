// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// loop sends frames mapping frames of random bits from tx to rx through
// a channel of 1 + H(z) (with precoding) and uniform noise of amp times
// the point spacing. It returns the bits sent and the bits received.
func loop(p, pr *Params, frames int, amp float32) (sent, got []byte) {
	src := uint32(5)
	var tx DataTx
	tx.Get = func(b []byte) {
		for i := range b {
			b[i] = byte(rnd16(&src)>>7) & 1
		}
		sent = append(sent, b...)
	}
	tx.Init(p)
	var rx DataRx
	rx.Put = func(b []byte) { got = append(got, b...) }
	rx.Init(pr)
	var ts, rs uint32
	var hist [3]dsp.Cplx
	r := uint32(3)
	for i := 0; i < 8*frames; i++ {
		z := tx.Symbol(&ts, dsp.ScrGPC)
		y := z
		if p.Precode {
			for k := 0; k < 3; k++ {
				hr, hi := float32(p.H[2*k])/16384, float32(p.H[2*k+1])/16384
				y.Re += hist[k].Re*hr - hist[k].Im*hi
				y.Im += hist[k].Re*hi + hist[k].Im*hr
			}
			hist[2], hist[1], hist[0] = hist[1], hist[0], z
		}
		y.Re += noise(&r) * amp * p.G
		y.Im += noise(&r) * amp * p.G
		rx.Symbol(y, &rs, dsp.ScrGPC)
	}
	return sent, got
}

// TestLoop sends data at every rate of every symbol rate, with each
// trellis code, with and without precoding and the auxiliary channel,
// and checks that the receiver gets it (after the descrambler's 23 bits).
func TestLoop(t *testing.T) {
	h := [6]int{3000, -1200, -800, 400, 200, -100}
	for baud := 0; baud < NBauds; baud++ {
		for n := 1; n <= 14; n++ {
			for _, states := range []int{16, 32, 64} {
				for v := 0; v < 4; v++ {
					var p Params
					if p.Init(baud, n, v&1 != 0, v&2 != 0) != nil {
						continue
					}
					p.States = states
					if v == 3 {
						p.SetPrecoder(h)
					}
					sent, got := loop(&p, &p, 120, 0.3)
					name := fmt.Sprintf("baud %d n %d states %d variant %d", baud, n, states, v)
					if len(got) < len(sent)/2 {
						t.Fatalf("%s: %d bits of %d", name, len(got), len(sent))
					}
					for i := 23; i < len(got); i++ {
						if got[i] != sent[i] {
							t.Fatalf("%s: bit %d of %d wrong", name, i, len(got))
						}
					}
				}
			}
		}
	}
	for baud := 0; baud < NBauds; baud++ {
		for n := 6; n <= VFCMaxN(baud); n++ {
			for _, states := range []int{8, 32} {
				var p Params
				if p.VFCInit(baud, n, states) != nil {
					continue
				}
				sent, got := loop(&p, &p, 120, 0.2)
				for i := 23; i < len(got); i++ {
					if got[i] != sent[i] {
						t.Fatalf("V.FC baud %d n %d states %d: bit %d wrong", baud, n, states, i)
					}
				}
			}
		}
	}
}

// BenchmarkLoop measures the transmitter and the receiver at 33600
// bit/s with the 64 state code: one op is one second of data.
func BenchmarkLoop(b *testing.B) {
	var p Params
	if err := p.Init(Baud3429, 14, false, false); err != nil {
		b.Fatal(err)
	}
	p.States = 64
	for b.Loop() {
		loop(&p, &p, 3429/8, 0.2)
	}
}
