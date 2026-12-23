// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// testDil returns the DIL that the analogue modem asks for: every
// Ucode from the loudest, 36 symbols each, the signs of a 12 symbol
// pattern, no reference symbols.
func testDil(uinfo int) V90DilDesc {
	sp := [12]byte{1, 0, 1, 1, 0, 0, 0, 1, 0, 0, 1, 1}
	d := V90DilDesc{N: 128, LSP: 12, LTP: 1}
	for i := 0; i < 128; i++ {
		d.Ucode[i] = byte(127 - i)
	}
	for i := range 8 {
		d.H[i] = 5
		d.Ref[i] = uinfo
	}
	copy(d.SP[:], sp[:])
	d.TP[0] = 1
	return d
}

// testLine is the analogue part of a line from the network's codec to
// ours: a gain, a short low pass response, noise, and our codec's 16
// bit samples. The network's codec gives the linear values of the
// digital modem's codewords.
type testLine struct {
	h     []float64
	hist  []float64
	noise float64
	rng   *rand.Rand
}

// newTestLine returns a line with the response h and noise of rms
// noise.
func newTestLine(h []float64, noise float64) *testLine {
	return &testLine{h: h, hist: make([]float64, len(h)), noise: noise, rng: rand.New(rand.NewPCG(1, 2))}
}

// run takes the network's linear value x and returns our sample.
func (l *testLine) run(x int16) float32 {
	copy(l.hist[1:], l.hist)
	l.hist[0] = float64(x)
	y := 0.0
	for i, h := range l.h {
		y += h * l.hist[i]
	}
	y += l.noise * l.rng.NormFloat64()
	return float32(min(max(math.Round(y), -32768), 32767))
}

// TestV90RxPhase3 runs the PCM transmitter of the digital modem through
// a line into the PCM receiver of the analogue modem, at 8000 Hz: Sd
// and its reversal, the training, Jd and Jd', and the DIL with its
// analysis.
func TestV90RxPhase3(t *testing.T) {
	for _, law := range []g711.Law{g711.ULaw, g711.ALaw} {
		const uinfo = 100
		var tx V90Tx
		tx.Init(law, uinfo)
		tx.Dil = testDil(uinfo)
		tx.Trn1dLen = 4800
		tx.Segment(V90Sd)
		var rx V90Rx
		rx.Logf = t.Logf
		rx.Init(law, uinfo, 8000)
		rx.DilSet(&tx.Dil)
		line := newTestLine([]float64{0.04, 0.75, 0.1, -0.03}, 2)
		for n := 0; n < 8000*8 && rx.EvDil < V90rxDilRound; n++ {
			// (silence before Sd)
			x := int16(0)
			if n >= 400 {
				x = tx.Sample()
			}
			rx.Line(line.run(x))
			if rx.EvJd >= 2 && rx.EvReady {
				tx.EndJd()
			}
		}
		if !rx.EvSdBar || !rx.EvTrained || !rx.EvReady || rx.EvJd == 0 || rx.EvJdp == 0 {
			t.Fatalf("Sd-bar %v, trained %v, ready %v, Jd %d, Jd' %d", rx.EvSdBar, rx.EvTrained, rx.EvReady, rx.EvJd, rx.EvJdp)
		}
		if rx.Jd.RateMask != 0x3FFFFF {
			t.Errorf("Jd's rates %06x", rx.Jd.RateMask)
		}
		if rx.EvDil < V90rxDilRound {
			t.Fatalf("DIL rounds %d", rx.EvDil)
		}
		rx.DilAnalyse()
		if rx.DilRobbed != 0 || rx.DilPadDB != 0 {
			t.Errorf("robbed %02x, pad %.1f dB", rx.DilRobbed, rx.DilPadDB)
		}
		if nz := rx.Noise(); nz > 20 {
			t.Errorf("noise %.1f", nz)
		}
		// the levels rise with the Ucode, in each interval
		var lv [6][128]float32
		rx.Levels(&lv)
		for j := range 6 {
			for u := 20; u < 127; u++ {
				if lv[j][u] > 0 && lv[j][u+1] > 0 && lv[j][u+1] <= lv[j][u] {
					t.Errorf("interval %d: level of %d %.1f, of %d %.1f", j, u, lv[j][u], u+1, lv[j][u+1])
				}
			}
		}
		// the constellations from what it found
		var cpt, cp V90Cp
		if !V90ADesignCPT(&cpt, law, &rx.Lin, &lv, V90Limit(10), t.Logf) {
			t.Fatal("no CPt")
		}
		var c V90Con
		if !c.Init(&cpt, cpt.Drn+8, &lv) {
			t.Fatal("CPt's constellations")
		}
		if !V90ADesignCP(&cp, law, &rx.Lin, &lv, float64(rx.Noise()), V90Limit(10), c.Power(&rx.Lin), rx.Jd.RateMask, t.Logf) {
			t.Fatal("no CP")
		}
		if cp.Drn+20 < 40 {
			t.Errorf("CP of %d bit/s", (cp.Drn+20)*8000/6)
		}
	}
}
