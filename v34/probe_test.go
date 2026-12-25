// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"math/rand/v2"
	"testing"
)

// probeLine sends 460 ms of L2 at gain through a line with white noise
// of the rms noise, a hum of 50 Hz at the amplitude hum and a frequency
// offset of offset Hz, and returns the analysis. As in the pump, the
// high pass runs 180 ms before the analysis takes the samples.
func probeLine(gain, noise, hum, offset float64) (*Probe, int) {
	var p Probe
	p.Init()
	sig := ProbeSignal()
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range Srate * 460 / 1000 {
		x := gain * float64(sig[i%ProbePeriod])
		if offset != 0 {
			// (a shift of the whole spectrum by offset Hz: the
			// signal's analytic part turned)
			x = 0
			for _, t := range probeTones {
				s := 1.0
				if t.inv {
					s = -1
				}
				x += s * math.Cos(2*math.Pi*(float64(t.f)+offset)*float64(i)/Srate)
			}
			x *= gain * Level / math.Sqrt(float64(len(probeTones))/2)
		}
		x += rng.NormFloat64()*noise + hum*math.Sin(2*math.Pi*50*float64(i)/Srate)
		xh := p.HighPass(float32(x))
		if i >= Srate*180/1000 {
			p.Collect(xh)
		}
	}
	n := p.Analyse(Srate)
	return &p, n
}

// TestProbe checks the analysis of L2 on clean and noisy lines.
func TestProbe(t *testing.T) {
	cases := []struct {
		name                     string
		gain, noise, hum, offset float64
		wantN                    int     // the best rate, N
		snrLo, snrHi             float32 // the SNR of the whole line
	}{
		{"clean", 1, 1, 0, 0, 14, 55, 80},
		{"40 dB", 1, 30, 0, 0, 14, 38, 42},
		{"30 dB", 1, 95, 0, 0, 11, 28, 32},
		{"20 dB", 1, 300, 0, 0, 7, 18, 22},
		// A strong hum under the band is not noise at the rates.
		{"hum", 1, 30, 3000, 0, 14, 0, 100},
		{"offset", 1, 30, 0, 2, 14, 30, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, n := probeLine(tc.gain, tc.noise, tc.hum, tc.offset)
			t.Logf("SNR %.1f dB, offset %.2f Hz, rates %v, pre-emphasis %v", p.SNR, p.OffsetHz, p.RateOfBaud, p.PreemphOfBaud)
			if n != tc.wantN {
				t.Errorf("best N %d, want %d", n, tc.wantN)
			}
			if p.SNR < tc.snrLo || p.SNR > tc.snrHi {
				t.Errorf("SNR %.1f dB, want %v to %v", p.SNR, tc.snrLo, tc.snrHi)
			}
		})
	}
}

// TestProbeSignal checks the level of L1 and L2.
func TestProbeSignal(t *testing.T) {
	sig := ProbeSignal()
	e := 0.0
	for _, x := range sig {
		e += float64(x) * float64(x)
	}
	if rms := math.Sqrt(e / ProbePeriod); math.Abs(rms-Level) > 0.01 {
		t.Errorf("rms %.2f, want %.2f", rms, Level)
	}
}

// TestInfo makes and reads each INFO frame.
func TestInfo(t *testing.T) {
	b := MakeInfo0(nil, 0xFF, true)
	if len(b) != Info0Len+4 || !InfoSyncOK(b) || !InfoCRCOK(b, Info0Len-16) {
		t.Fatalf("INFO0: %d bits, sync %v", len(b), InfoSyncOK(b))
	}
	var i0 Info0
	i0.Parse(b)
	if i0.Rates != 0x7F || !i0.Allow3429 || !i0.C1664 || !i0.Ack || i0.CME {
		t.Errorf("INFO0 %+v", i0)
	}
	b[20] ^= 1
	if InfoCRCOK(b, Info0Len-16) {
		t.Error("INFO0 with a bad bit: the CRC is good")
	}
	rate := [NBauds]int{9, 0, 11, 12, 13, 14}
	pe := [NBauds]int{1, 2, 3, 4, 5, 6}
	b = MakeInfo1c(nil, rate, pe, false, 0)
	if len(b) != Info1cLen+4 || !InfoCRCOK(b, Info1cLen-16) {
		t.Fatalf("INFO1c: %d bits", len(b))
	}
	var i1c Info1c
	i1c.Parse(b)
	for k := range NBauds {
		want := Info1Rate{MaxRate: rate[k]}
		if rate[k] != 0 {
			want.Preemph = pe[k]
		}
		if i1c.R[k] != want {
			t.Errorf("INFO1c %d: %+v, want %+v", k, i1c.R[k], want)
		}
	}
	b = MakeInfo1a(nil, true, 7, 13, Baud3200, Baud3000, 0)
	if len(b) != Info1aLen+4 || !InfoCRCOK(b, Info1aLen-16) {
		t.Fatalf("INFO1a: %d bits", len(b))
	}
	var i1a Info1a
	i1a.Parse(b)
	if !i1a.High || i1a.Preemph != 7 || i1a.MaxRate != 13 || i1a.BaudAC != Baud3200 || i1a.BaudCA != Baud3000 {
		t.Errorf("INFO1a %+v", i1a)
	}
	b = MakeInfoh(nil, 43, true, Baud3200)
	if len(b) != InfohLen+4 || !InfoCRCOK(b, InfohLen-16) {
		t.Fatalf("INFOh: %d bits", len(b))
	}
	var ih Infoh
	ih.Parse(b)
	if ih != (Infoh{Trn: 43, High: true, Baud: Baud3200}) {
		t.Errorf("INFOh %+v", ih)
	}
}
