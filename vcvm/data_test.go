// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The tests of the data mode: octets through the code, the
// interleaver, the scrambler and the tones or lags of a loading, the
// control sequence, the loss of the signal. A port of
// dsp/test/vcvm_data_test.cpp without the cases of the AMR codecs.

// combLoading returns a loading of comb code at fs: each of its tones pb
// bits of phase and rb of ring, at rate (and sym22).
func combLoading(code, fs, pb, rb, rate int, sym22 bool) Loading {
	var c Comb
	c.Init(code, fs, sym22)
	l := Loading{Kind: KindComb, Code: code, Sym22: sym22, Tones: c.Tones, Rate: rate}
	l.Load.All(c.Tones, pb)
	for k := range c.Tones {
		l.Load.Ring[k] = uint8(rb)
	}
	return l
}

// paramLoading returns a parametric loading, P10 or P20, at rate.
func paramLoading(p10 bool, rate int) Loading {
	return Loading{Kind: KindParam, P10: p10, Rate: rate}
}

// dataResult is what came of a call of the data mode.
type dataResult struct {
	sent, got                []byte
	st                       DataStats
	confirmed, control, lost bool
	wrong                    int // octets of got not as sent
}

// dataCall sends secs of random octets from a transmitter through the
// line to a receiver; then (ctl) the control sequence, and quiet s of
// silence.
func dataCall(t *testing.T, l Loading, fs int, secs, ppm float64, ctl bool, quiet float64) dataResult {
	t.Helper()
	var r dataResult
	rng := rand.New(rand.NewPCG(11, 0))
	var tx DataTx
	var rx DataRx
	if err := tx.Init(&l, fs, dsp.ScrGPA, func() int {
		v := byte(rng.Uint32())
		r.sent = append(r.sent, v)
		return int(v)
	}); err != nil {
		t.Fatal(err)
	}
	if err := rx.Init(&l, fs, dsp.ScrGPA, func(d []byte) { r.got = append(r.got, d...) }); err != nil {
		t.Fatal(err)
	}
	x := tx.Start(make([]float32, fs/5))
	for range int(secs * 1000 / l.SymMs()) {
		x = tx.Symbol(x)
	}
	if ctl {
		x = tx.Control(x)
	}
	x = append(x, make([]float32, int(quiet*float64(fs)))...)
	p := newPath(41, 0.6, ppm)
	rx.Start(0)
	y := make([]float32, 160)
	for i := 0; i < len(x); i += 160 {
		k := min(160, len(x)-i)
		p.push(x[i : i+k])
		p.pull(y[:k])
		rx.Push(y[:k])
	}
	r.st, r.confirmed, r.control, r.lost = *rx.Stats(), rx.Confirmed(), rx.Control(), rx.Lost()
	for i := 0; i < len(r.got) && i < len(r.sent); i++ {
		if r.got[i] != r.sent[i] {
			r.wrong++
		}
	}
	return r
}

// TestDataCombClean sends combs on a clean line at 8000 and 16000 Hz:
// each octet comes, none is corrected, the phase errors are small.
func TestDataCombClean(t *testing.T) {
	r := dataCall(t, combLoading(0, 8000, 3, 2, 2, false), 8000, 5, 150, false, 0)
	if !r.confirmed || len(r.got) <= 2000 || r.wrong != 0 || r.st.Failed != 0 || r.st.Corrected != 0 || r.control {
		t.Errorf("N200: confirmed %v, %d octets, %d wrong, %+v", r.confirmed, len(r.got), r.wrong, r.st)
	}
	for k := range 16 {
		if r.st.Sigma[k] >= 3 {
			t.Errorf("tone %d: %v degrees", k, r.st.Sigma[k])
		}
	}
	r = dataCall(t, combLoading(4, 16000, 3, 0, 1, false), 16000, 3, -150, false, 0)
	if !r.confirmed || r.wrong != 0 || r.st.Failed != 0 {
		t.Errorf("W300: confirmed %v, %d wrong, %+v", r.confirmed, r.wrong, r.st)
	}
}

// TestDataParamClean sends P20 and P10 on a clean line: each octet
// comes.
func TestDataParamClean(t *testing.T) {
	for _, p10 := range []bool{false, true} {
		r := dataCall(t, paramLoading(p10, 2), 8000, 8, 100, false, 0)
		if !r.confirmed || len(r.got) < 28*2 || r.wrong != 0 || r.st.Failed != 0 {
			t.Errorf("P10 %v: confirmed %v, %d octets, %d wrong, %+v", p10, r.confirmed, len(r.got), r.wrong, r.st)
		}
	}
}

// TestDataControl sends the control sequence after data: it is seen,
// none of it is taken for data, and none is seen in data alone.
func TestDataControl(t *testing.T) {
	for _, l := range []Loading{combLoading(0, 8000, 2, 0, 1, false), combLoading(2, 8000, 3, 1, 2, false),
		paramLoading(false, 2), paramLoading(true, 2)} {
		if r := dataCall(t, l, 8000, 3, 0, true, 0.2); !r.control || r.wrong != 0 {
			t.Errorf("%s: control %v, %d wrong", l.String(), r.control, r.wrong)
		}
		if r := dataCall(t, l, 8000, 10, 0, false, 0); r.control {
			t.Errorf("%s: a control sequence in the data", l.String())
		}
	}
}

// TestDataLost sends silence after the data: the signal is lost after
// about 2 s (2.5 blocks, 3.2 s, of P20), not at once.
func TestDataLost(t *testing.T) {
	n200 := combLoading(0, 8000, 2, 0, 1, false)
	if r := dataCall(t, n200, 8000, 2, 0, false, 1); r.lost {
		t.Error("lost after 1 s")
	}
	if r := dataCall(t, n200, 8000, 2, 0, false, 3); !r.lost {
		t.Error("not lost after 3 s")
	}
	if r := dataCall(t, paramLoading(false, 2), 8000, 4, 0, false, 4.5); !r.lost {
		t.Error("P20 not lost after 4.5 s")
	}
}

// BenchmarkDataRx measures the receiver of N200 with 8-DPSK and rings:
// a symbol of 20 ms an op.
func BenchmarkDataRx(b *testing.B) {
	l := combLoading(0, 8000, 3, 2, 2, false)
	var tx DataTx
	var rx DataRx
	rng := rand.New(rand.NewPCG(1, 0))
	tx.Init(&l, 8000, dsp.ScrGPA, func() int { return int(rng.Uint32() & 255) })
	rx.Init(&l, 8000, dsp.ScrGPA, nil)
	x := tx.Start(make([]float32, 800))
	for range 500 {
		x = tx.Symbol(x)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%500 == 0 {
			rx.Start(0)
			rx.Push(x[:800+3*160])
		}
		at := 800 + 3*160 + i%500*160
		rx.Push(x[at : at+160])
	}
}
