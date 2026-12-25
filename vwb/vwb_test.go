// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// prbs is a PRBS of x^23 + x^18 + 1, an octet at a time (the first bit
// the least significant).
type prbs struct{ r uint32 }

// octet returns the next octet.
func (p *prbs) octet() byte {
	var o byte
	for i := range 8 {
		b := (p.r>>22 ^ p.r>>17) & 1
		p.r = p.r<<1 | b
		o |= byte(b) << i
	}
	return o
}

// prbsCheck checks a prbs at the receiver: self-synchronizing, each bit
// against the one that its last 23 predict. It counts the errors after
// the first 23 bits, and when the last one came.
type prbsCheck struct {
	r            uint32
	seen, errors int64
	lastErrorAt  int64
}

// octets takes octets received at the line time t.
func (c *prbsCheck) octets(p []byte, t int64) {
	for _, o := range p {
		for k := range 8 {
			b := uint32(o>>k) & 1
			want := (c.r>>22 ^ c.r>>17) & 1
			if c.seen >= 23 && b != want {
				c.errors++
				c.lastErrorAt = t
			}
			c.r = c.r<<1 | b
			c.seen++
		}
	}
}

// sideResult is what one side of a test call did.
type sideResult struct {
	connected        bool
	connectS         float64
	txRate, rxRate   int
	bits, errors     int64
	lastErrorS       float64
	retrains         int
	cw, fixed, fails int64
	ppm              float64
	cpu              float64 // the time of its Process against the line's
	txLoading        string
}

// runPair runs a caller and an answerer on the line for secs of line
// time, and returns their results: the caller first.
func runPair(t *testing.T, lc lineConfig, secs float64) [2]sideResult {
	t.Helper()
	l := newLine(lc)
	var m [2]*Modem
	src := [2]prbs{{0x5a5a5}, {0x5a5a5}}
	var chk [2]prbsCheck
	debug := os.Getenv("VWB_DEBUG") != ""
	for i := range m {
		var err error
		m[i], err = New(Config{Fs: lc.fs, Calling: i == 0},
			func() byte { return src[i].octet() },
			func(p []byte) { chk[i].octets(p, l.t) })
		if err != nil {
			t.Fatal(err)
		}
	}
	block := 480 * lc.fs / 96000
	var cIn, aIn []int16
	cOut, aOut := make([]int16, 0, 2*block), make([]int16, 0, 2*block)
	var cpu [2]time.Duration
	var res [2]sideResult
	end := int64(secs * float64(lc.fs))
	for l.t < end {
		cIn, aIn = l.inputs(block, cIn, aIn)
		cOut, aOut = cOut[:len(cIn)], aOut[:len(aIn)]
		t0 := time.Now()
		m[0].Process(cIn, cOut)
		t1 := time.Now()
		m[1].Process(aIn, aOut)
		cpu[0] += t1.Sub(t0)
		cpu[1] += time.Since(t1)
		l.outputs(cOut, aOut)
		for i := range m {
			if debug {
				if s := m[i].TakeLog(); s != "" {
					t.Log([]string{"C ", "A "}[i] + s)
				}
			}
			if r := &res[i]; m[i].Connected() && !r.connected {
				r.connected = true
				r.connectS = float64(l.t) / float64(lc.fs)
			}
		}
		if m[0].State() == Failed || m[1].State() == Failed {
			break
		}
	}
	for i := range m {
		r := &res[i]
		r.txRate, r.rxRate = m[i].TxRate(), m[i].RxRate()
		r.bits, r.errors = chk[i].seen, chk[i].errors
		r.lastErrorS = -1
		if chk[i].errors > 0 {
			r.lastErrorS = float64(chk[i].lastErrorAt) / float64(lc.fs)
		}
		r.retrains = m[i].Retrains()
		r.cw, r.fixed, r.fails = m[i].Codewords()
		r.ppm = m[i].ClockPPM()
		r.txLoading = m[i].TxLoading().String()
		r.cpu = cpu[i].Seconds() / (float64(l.t) / float64(lc.fs))
	}
	return res
}

// logPair logs the results of a pair.
func logPair(t *testing.T, name string, r [2]sideResult) {
	t.Helper()
	for i, s := range r {
		t.Logf("%-14s %s: up %v at %.2f s, sends %6d bit/s, received %d bits, %d errors, codewords %d (%d corrected, %d failed), retrains %d, clock %+.1f ppm, CPU %.1f%%\n%16s%s",
			name, []string{"caller  ", "answerer"}[i], s.connected, s.connectS, s.txRate, s.bits, s.errors,
			s.cw, s.fixed, s.fails, s.retrains, s.ppm, 100*s.cpu, "", s.txLoading)
	}
}

// expectClean checks that both sides are up and pass data (at least
// half of what the rate carries since the later connection, less a
// second) with no errors and no retrains.
func expectClean(t *testing.T, r [2]sideResult, secs float64) {
	t.Helper()
	up := max(r[0].connectS, r[1].connectS)
	for i, s := range r {
		side := []string{"caller", "answerer"}[i]
		if !s.connected {
			t.Fatalf("%s: not connected", side)
		}
		if s.errors != 0 || s.retrains != 0 {
			t.Errorf("%s: %d errors, %d retrains", side, s.errors, s.retrains)
		}
		if float64(s.bits) <= 0.5*float64(s.rxRate)*(secs-up-1) {
			t.Errorf("%s: %d bits at %d bit/s", side, s.bits, s.rxRate)
		}
	}
}

// TestQam checks each QAM: unit power, each pattern sliced back, and
// the SNR that it needs rising 1.5 to 5 dB a bit.
func TestQam(t *testing.T) {
	var last float64
	for b := 1; b <= MaxBits; b++ {
		p := 0.0
		for v := uint32(0); v < 1<<b; v++ {
			z := QamMap(b, v)
			p += float64(norm(z))
			if got := QamSlice(b, z*1.01); got != v {
				t.Errorf("b %d: %d sliced as %d", b, v, got)
			}
		}
		if p/float64(int(1)<<b) < 0.999 || p/float64(int(1)<<b) > 1.001 {
			t.Errorf("b %d: power %.4f", b, p/float64(int(1)<<b))
		}
		db := 10 * math.Log10(float64(snrNeeded(b)))
		if b > 1 && (db-last <= 1.5 || db-last >= 5) {
			t.Errorf("b %d: %.2f dB over %d bits", b, db-last, b-1)
		}
		last = db
	}
}

// TestRefusesNarrowRates checks that the modem refuses the rates of
// the voice band.
func TestRefusesNarrowRates(t *testing.T) {
	for _, fs := range []int{8000, 9600, 16000, 44100} {
		if _, err := New(Config{Fs: fs}, nil, nil); err != ErrRate {
			t.Errorf("%d Hz: %v", fs, err)
		}
	}
}

// quick tells that the long runs must be shorter: with -short, and with
// the race detector. The modem runs on one goroutine, so the race
// detector needs only the runs that start modems at the same time.
func quick() bool { return testing.Short() || raceOn }

// TestShortPair runs a short pair (0.5 km): up, without errors, more
// than 100000 bit/s in each direction.
func TestShortPair(t *testing.T) {
	t.Parallel()
	r := runPair(t, defaultLine(), 15)
	logPair(t, "0.5 km", r)
	expectClean(t, r, 15)
	if r[0].txRate <= 100000 || r[1].txRate <= 100000 {
		t.Errorf("rates %d and %d", r[0].txRate, r[1].txRate)
	}
}

// TestRateFallsWithLength runs 0.5, 1, 3 and 5 km: each up and without
// errors, the rate falling with the length, both directions about the
// same.
func TestRateFallsWithLength(t *testing.T) {
	if quick() {
		t.Skip("long")
	}
	t.Parallel()
	last := math.MaxInt
	for _, km := range []float64{0.5, 1, 3, 5} {
		lc := defaultLine()
		lc.km, lc.snrDB = km, 50
		r := runPair(t, lc, 14)
		logPair(t, fmt.Sprintf("%.1f km 50 dB", km), r)
		expectClean(t, r, 14)
		both := r[0].txRate + r[1].txRate
		if both >= last {
			t.Errorf("%.1f km: %d bit/s, not less than %d", km, both, last)
		}
		last = both
		if ratio := float64(r[0].txRate) / float64(max(r[1].txRate, 1)); ratio <= 0.8 || ratio >= 1.25 {
			t.Errorf("%.1f km: the rates %d and %d", km, r[0].txRate, r[1].txRate)
		}
	}
}

// TestInterferers runs a pair with two interferers in the band.
func TestInterferers(t *testing.T) {
	t.Parallel()
	lc := defaultLine()
	lc.km = 1
	lc.tones = []lineTone{{9310, -40}, {27150, -35}}
	r := runPair(t, lc, 14)
	logPair(t, "1 km tones", r)
	expectClean(t, r, 14)
}

// TestClockOffset runs the clocks 100 ppm apart, each way (one way for
// 20 s when quick): no retrain, no error, the receiver of the answerer
// on the clock of the caller.
func TestClockOffset(t *testing.T) {
	t.Parallel()
	secs, ppms := 120.0, []float64{100, -100}
	if quick() {
		secs, ppms = 20, ppms[:1]
	}
	for _, ppm := range ppms {
		lc := defaultLine()
		lc.km, lc.ppm = 1, ppm
		r := runPair(t, lc, secs)
		logPair(t, fmt.Sprintf("1 km %+.0f ppm", ppm), r)
		expectClean(t, r, secs)
		// The samples of the answerer are fast by ppm: the period of
		// the caller is that much longer in them.
		if math.Abs(r[1].ppm-ppm) > 2 || math.Abs(r[0].ppm) > 2 {
			t.Errorf("clocks: caller %+.1f, answerer %+.1f ppm", r[0].ppm, r[1].ppm)
		}
	}
}

// TestRetrainAfterDropout cuts the pair for half a second: both sides
// retrain and pass data again, with errors only until then.
func TestRetrainAfterDropout(t *testing.T) {
	t.Parallel()
	lc := defaultLine()
	lc.km, lc.dropAt, lc.dropS = 1, 10, 0.5
	r := runPair(t, lc, 30)
	logPair(t, "1 km dropout", r)
	for i, s := range r {
		side := []string{"caller", "answerer"}[i]
		if !s.connected || s.retrains < 1 {
			t.Fatalf("%s: up %v, retrains %d", side, s.connected, s.retrains)
		}
		if s.lastErrorS >= 20 {
			t.Errorf("%s: errors after the retrain (%.1f s)", side, s.lastErrorS)
		}
		if float64(s.bits) <= 0.5*float64(s.rxRate)*15 {
			t.Errorf("%s: %d bits", side, s.bits)
		}
	}
}

// TestOtherRates runs 48000 and 192000 Hz (only 48000 Hz when quick).
func TestOtherRates(t *testing.T) {
	t.Parallel()
	rates := []int{48000, 192000}
	if quick() {
		rates = rates[:1]
	}
	for _, fs := range rates {
		lc := defaultLine()
		lc.fs, lc.km = fs, 1
		r := runPair(t, lc, 14)
		logPair(t, fmt.Sprintf("1 km %d Hz", fs), r)
		expectClean(t, r, 14)
	}
}

// BenchmarkModem measures one modem in data at 96000 Hz, a second of
// the line for each iteration.
func BenchmarkModem(b *testing.B) {
	l := newLine(defaultLine())
	// (Not all zeros: the scrambler starts from zero and would send
	// the same point on each tone.)
	src := [2]prbs{{0x5a5a5}, {0x5a5a5}}
	var m [2]*Modem
	for i := range m {
		m[i], _ = New(Config{Fs: 96000, Calling: i == 0}, src[i].octet, nil)
	}
	var cIn, aIn []int16
	cOut, aOut := make([]int16, 0, 960), make([]int16, 0, 960)
	step := func() {
		cIn, aIn = l.inputs(480, cIn, aIn)
		cOut, aOut = cOut[:len(cIn)], aOut[:len(aIn)]
		m[0].Process(cIn, cOut)
		m[1].Process(aIn, aOut)
		l.outputs(cOut, aOut)
	}
	for !m[0].Connected() && l.t < 20*96000 {
		step()
	}
	if !m[0].Connected() {
		b.Fatalf("not connected at %d: %s", l.t, m[0].TakeLog()+m[1].TakeLog())
	}
	b.ResetTimer()
	for b.Loop() {
		for range 200 {
			step()
		}
	}
}
