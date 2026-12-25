// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"fmt"
	"github.com/D-Modem/dmodem-go/dsp"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/v34"
)

// TestV34Phase2 runs V.8 and phase 2 of V.34 between two Go pumps
// through G.711, with and without noise: both must end phase 2 with the
// same symbol rates, and the rates must fit the line.
func TestV34Phase2(t *testing.T) {
	for _, tc := range []struct {
		name  string
		noise float64
		minN  int // the least rate N that the answerer may receive
	}{{"clean", 0, 12}, {"noise", 60, 8}} {
		t.Run(tc.name, func(t *testing.T) {
			c, a := newEnd(t, V34, true), newEnd(t, V34, false)
			if testing.Verbose() {
				c.cfg.Log, a.cfg.Log = t.Logf, t.Logf
				c.p, _ = New(c.cfg)
				a.p, _ = New(a.cfg)
			}
			l := &line{rng: rand.New(rand.NewPCG(5, 6)), noise: tc.noise, oct: make([]byte, 160)}
			cOut, aOut := make([]int16, 160), make([]int16, 160)
			cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
			for f := 0; f < 50*15 && (cp.state < p3aSilence || ap.state < p3aSilence); f++ {
				if s := c.p.Process(c.in, cOut); s == Error || s == ChangeDP {
					t.Fatalf("caller: %v at frame %d (%s)", s, f, cp.fail)
				}
				if s := a.p.Process(a.in, aOut); s == Error || s == ChangeDP {
					t.Fatalf("answerer: %v at frame %d (%s)", s, f, ap.fail)
				}
				l.pass(a.in, cOut)
				l.pass(c.in, aOut)
			}
			if cp.state < p3aSilence || ap.state < p3aSilence {
				t.Fatalf("phase 2 did not end: caller in %d, answerer in %d", cp.state, ap.state)
			}
			t.Logf("round trip %d/%d ms; caller probe SNR %.1f dB %v, answerer %.1f dB %v",
				cp.rtd*1000/v34Srate, ap.rtd*1000/v34Srate, cp.probe.SNR, cp.probe.RateOfBaud, ap.probe.SNR, ap.probe.RateOfBaud)
			if cp.baudTx != ap.baudRx || cp.baudRx != ap.baudTx || cp.highTx != ap.highRx {
				t.Errorf("symbol rates: caller %d/%d, answerer %d/%d", cp.baudTx, cp.baudRx, ap.baudTx, ap.baudRx)
			}
			if ap.baudRx != v34.Baud3429 && tc.noise == 0 {
				t.Errorf("symbol rate %d on a clean line, want 3429", v34.Bauds[ap.baudRx].Nominal)
			}
			if ap.maxRateRx < tc.minN || cp.maxRateRx < tc.minN {
				t.Errorf("most rates: caller %d, answerer %d, want %d or more", cp.maxRateRx, ap.maxRateRx, tc.minN)
			}
		})
	}
}

// TestV34 connects two Go pumps in V.34 through G.711, with and without
// noise, and sends data both ways.
func TestV34(t *testing.T) {
	for _, tc := range []struct {
		noise float64
		rate  int
	}{{0, 33600}, {30, 0}} {
		t.Run(fmt.Sprintf("noise%v", tc.noise), func(t *testing.T) {
			runCall(t, V34, tc.noise, tc.rate)
		})
	}
}

// echoLine is a 2-wire line: G.711, noise, and at each side the near
// echo of its own signal and a far echo, farDelay samples late.
type echoLine struct {
	line
	near, far float32
	farDelay  int
	cHist     []int16 // the caller's samples sent, for its far echo
	aHist     []int16
}

// exchange takes the frames sent and fills the frames received.
func (l *echoLine) exchange(cIn, aIn, cOut, aOut []int16) {
	l.cHist = append(l.cHist, cOut...)
	l.aHist = append(l.aHist, aOut...)
	l.pass(aIn, cOut)
	l.pass(cIn, aOut)
	l.addEcho(cIn, l.cHist)
	l.addEcho(aIn, l.aHist)
}

// addEcho adds to the frame in the echoes of the side's own samples in
// hist (its last frame at the end).
func (l *echoLine) addEcho(in, hist []int16) {
	n := len(hist) - len(in)
	for i := range in {
		x := float32(in[i]) + l.near*float32(hist[n+i])
		if k := n + i - l.farDelay; k >= 0 {
			x += l.far * float32(hist[k])
		}
		in[i] = int16(max(-32768, min(32767, x)))
	}
}

// TestV34Echo connects two Go pumps in V.34 on a line with a near echo,
// and with a weak far echo 300 ms late. The cancellers must take the
// near echo away; the far part goes to the period of our PP (as in the
// C++ modem, see DETAILS.md), and the far echo only lowers the rate.
func TestV34Echo(t *testing.T) {
	for _, tc := range []struct {
		name      string
		near, far float32
		farDelay  int
		rate      int
	}{{"near", 0.3, 0, 0, 33600}, {"far", 0.2, 0.05, 2400, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			l := &echoLine{line: line{rng: rand.New(rand.NewPCG(7, 8)), noise: 5, oct: make([]byte, 160)},
				near: tc.near, far: tc.far, farDelay: tc.farDelay}
			var ends [2]*end
			runCallSetup(t, V34, l, tc.rate, func(c, a *end) { ends = [2]*end{c, a} })
			// the statistics of the echoes that the cancellers took
			// away: the far part where the canceller put it
			for _, e := range ends {
				p := e.p.(*v34Pump)
				s := p.Stats()
				t.Logf("near echo %.1f dBm0, far echo %.1f dBm0 at %d ms, offsets %.2f Hz, %.0f ppm (have %#x)",
					s.NearEcho, s.FarEcho, s.FarEchoDelay, s.FreqOffset, s.TimingOffset, s.Have)
				if s.Have&HaveNearEcho == 0 || s.NearEcho >= 0 {
					t.Errorf("near echo %.1f dBm0 (have %#x)", s.NearEcho, s.Have)
				}
				if s.Have&HaveFreqOffset == 0 || s.Have&HaveInfo == 0 {
					t.Errorf("no carrier offset or INFO bits (have %#x)", s.Have)
				}
				if !p.ec.FarOn {
					continue
				}
				lo := p.ec.FarDelay * 1000 / v34Srate
				hi := (p.ec.FarDelay + dsp.EcFarLen) * 1000 / v34Srate
				if s.Have&HaveFarDelay == 0 || s.FarEchoDelay < lo || s.FarEchoDelay > hi || s.FarEcho >= 0 {
					t.Errorf("far echo %.1f dBm0 at %d ms (have %#x), want %d to %d ms",
						s.FarEcho, s.FarEchoDelay, s.Have, lo, hi)
				}
			}
		})
	}
}

// TestV34Retrain runs V.34 calls between two Go pumps in which one side
// retrains or renegotiates its rate during the data mode. The data sent
// after it must arrive, and no second Connect comes.
func TestV34Retrain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		caller  bool // the caller starts it
		retrain bool // a retrain, else a renegotiation to 26400 bit/s
	}{
		{"caller retrains", true, true}, {"answerer retrains", false, true},
		{"caller renegotiates", true, false}, {"answerer renegotiates", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, a := newEnd(t, V34, true), newEnd(t, V34, false)
			who := a.p.(*v34Pump)
			if tc.caller {
				who = c.p.(*v34Pump)
			}
			if tc.retrain {
				who.retrainAt = who.ms(1500)
			} else {
				who.renegAt, who.renegTo = who.ms(1500), 11
			}
			l := &line{rng: rand.New(rand.NewPCG(9, 10)), noise: 5, oct: make([]byte, 160)}
			cOut, aOut := make([]int16, 160), make([]int16, 160)
			msg := []byte("after the change: The quick brown fox jumps over the lazy dog.")
			connects, sent := 0, false
			for frame := range 50 * 30 {
				for _, x := range []struct {
					e   *end
					out []int16
				}{{c, cOut}, {a, aOut}} {
					switch s := x.e.p.Process(x.e.in, x.out); s {
					case Error, ChangeDP:
						t.Fatalf("%v at frame %d (%s)", s, frame, x.e.p.(*v34Pump).fail)
					case Connect:
						connects++
					}
				}
				l.exchange(c.in, a.in, cOut, aOut)
				cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
				changed := cp.retrains+ap.retrains+cp.renegs+ap.renegs > 0
				back := cp.state == v34Data && ap.state == v34Data && !cp.retraining && !ap.retraining &&
					!cp.renegotiating && !ap.renegotiating
				if changed && back && !sent {
					c.got, a.got = nil, nil
					c.tx.Write(msg)
					a.tx.Write(msg)
					sent = true
				}
				if sent && bytes.Contains(a.got, msg) && bytes.Contains(c.got, msg) {
					break
				}
			}
			cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
			t.Logf("retrains %d/%d, renegotiations %d/%d, rates %d/%d", cp.retrains, ap.retrains,
				cp.renegs, ap.renegs, cp.rateTx, cp.rateRx)
			if connects != 2 {
				t.Errorf("%d Connects, want 2", connects)
			}
			if !sent {
				t.Fatalf("not back in data mode")
			}
			if !bytes.Contains(a.got, msg) || !bytes.Contains(c.got, msg) {
				t.Errorf("after the change: answerer got %q, caller got %q", a.got, c.got)
			}
			if !tc.retrain {
				rx := cp.rateRx
				if !tc.caller {
					rx = ap.rateRx
				}
				if rx != 26400 {
					t.Errorf("the renegotiating side receives at %d, want 26400", rx)
				}
			}
		})
	}
}

// TestV34Cleardown hangs up a V.34 call between two Go pumps in data
// mode, from each side: both pumps must end the call with the cleardown
// (11.7/V.34), not with the loss of the signal.
func TestV34Cleardown(t *testing.T) {
	for _, callerEnds := range []bool{true, false} {
		t.Run(side(callerEnds)+" hangs up", func(t *testing.T) {
			c, a := newEnd(t, V34, true), newEnd(t, V34, false)
			cp, ap := c.p.(*v34Pump), a.p.(*v34Pump)
			l := &line{rng: rand.New(rand.NewPCG(11, 12)), noise: 5, oct: make([]byte, 160)}
			cOut, aOut := make([]int16, 160), make([]int16, 160)
			ends := map[*end]Status{}
			hungAt, wait := -1, 0
			for frame := range 50 * 20 {
				for _, x := range []struct {
					e   *end
					out []int16
				}{{c, cOut}, {a, aOut}} {
					if _, done := ends[x.e]; done {
						clear(x.out)
						continue
					}
					if s := x.e.p.Process(x.e.in, x.out); s == Error || s == ChangeDP {
						ends[x.e] = s
					}
				}
				l.exchange(c.in, a.in, cOut, aOut)
				if hungAt < 0 && cp.state == v34Data && ap.state == v34Data && cp.count > cp.ms(500) {
					hungAt = frame
					if callerEnds {
						wait = cp.Hangup()
					} else {
						wait = ap.Hangup()
					}
				}
				if len(ends) == 2 {
					t.Logf("both ended %d ms after the hang-up (it may take %d ms)", (frame-hungAt)*20, wait)
					break
				}
			}
			if hungAt < 0 || wait == 0 {
				t.Fatalf("no data mode, or no cleardown (wait %d)", wait)
			}
			if cp.fail != "cleardown" || ap.fail != "cleardown" {
				t.Errorf("ends: caller %q, answerer %q, want both cleardown", cp.fail, ap.fail)
			}
		})
	}
}

// TestV34Aux checks the auxiliary channel of V.34 (AT*S1): when both
// MPs ask for it, each data mode has it (its frames carry the 200 bit/s
// beside the primary channel) and data passes both ways; when one side
// does not ask, neither has it.
func TestV34Aux(t *testing.T) {
	for _, tc := range []struct {
		name        string
		caller, ans bool
		want        bool
	}{{"both", true, true, true}, {"caller only", true, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var cp, ap *v34Pump
			runCallSetup(t, V34, &line{rng: rand.New(rand.NewPCG(1, 2)), oct: make([]byte, 160)}, 0, func(c, a *end) {
				for _, e := range []struct {
					e   *end
					aux bool
				}{{c, tc.caller}, {a, tc.ans}} {
					e.e.cfg.V34Aux = e.aux
					p, err := New(e.e.cfg)
					if err != nil {
						t.Fatal(err)
					}
					e.e.p = p
				}
				cp, ap = c.p.(*v34Pump), a.p.(*v34Pump)
			})
			if cp.auxOn != tc.want || ap.auxOn != tc.want {
				t.Errorf("aux channel: caller %v, answerer %v, want %v", cp.auxOn, ap.auxOn, tc.want)
			}
			if p := cp.ptx.Data.P; p.Aux != tc.want {
				t.Errorf("caller transmitter aux %v", p.Aux)
			}
		})
	}
}

// runPhase2 runs V.8 and phase 2 between two Go pumps on a line with
// the delay given (in ms) each way, the answerer with the earlyL1 test
// given (in ms). It returns the two pumps at the end of phase 2.
func runPhase2(t *testing.T, delayMs, earlyL1Ms int) (cp, ap *v34Pump) {
	t.Helper()
	c, a := newEnd(t, V34, true), newEnd(t, V34, false)
	if testing.Verbose() {
		c.cfg.Log, a.cfg.Log = t.Logf, t.Logf
		c.p, _ = New(c.cfg)
		a.p, _ = New(a.cfg)
	}
	cp, ap = c.p.(*v34Pump), a.p.(*v34Pump)
	ap.earlyL1 = ap.ms(earlyL1Ms)
	l := newDelayLine(&line{oct: make([]byte, 160)}, delayMs*8)
	cOut, aOut := make([]int16, 160), make([]int16, 160)
	for f := 0; f < 50*15 && (cp.state < p3aSilence || ap.state < p3aSilence); f++ {
		if s := c.p.Process(c.in, cOut); s == Error || s == ChangeDP {
			t.Fatalf("caller: %v at frame %d (%s)", s, f, cp.fail)
		}
		if s := a.p.Process(a.in, aOut); s == Error || s == ChangeDP {
			t.Fatalf("answerer: %v at frame %d (%s)", s, f, ap.fail)
		}
		l.exchange(c.in, a.in, cOut, aOut)
	}
	if cp.state < p3aSilence || ap.state < p3aSilence {
		t.Fatalf("phase 2 did not end: caller in %d, answerer in %d", cp.state, ap.state)
	}
	return cp, ap
}

// TestV34EarlyL1 has the answerer send L1 after 290 ms of tone A, with
// no A-bar and no wait for the caller's B-bar (as a USR 5637 does after
// phase 2's INFO0 recovery). The caller must take that L1, with no
// retrain, and measure the round trip near the one of a normal phase 2.
func TestV34EarlyL1(t *testing.T) {
	for _, delay := range []int{0, 125} {
		t.Run(fmt.Sprintf("delay%dms", delay), func(t *testing.T) {
			base, _ := runPhase2(t, delay, 0)
			cp, ap := runPhase2(t, delay, 290)
			if !cp.l1Early {
				t.Errorf("the caller did not take the early L1")
			}
			if cp.retrains != 0 || ap.retrains != 0 {
				t.Errorf("retrains: caller %d, answerer %d", cp.retrains, ap.retrains)
			}
			got, want := cp.rtd*1000/v34Srate, base.rtd*1000/v34Srate
			t.Logf("round trip %d ms, %d ms without the early L1; probe SNR %.1f dB", got, want, cp.probe.SNR)
			if d := got - want; d < -12 || d > 12 {
				t.Errorf("round trip %d ms, want %d ms", got, want)
			}
			if cp.maxRateRx < 12 || ap.maxRateRx < 12 {
				t.Errorf("most rates: caller %d, answerer %d", cp.maxRateRx, ap.maxRateRx)
			}
		})
	}
}
