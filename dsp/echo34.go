// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import (
	"math"
	"slices"
)

// The constants of EchoV34.
const (
	EcNearLen = 256   // taps of the near part (27 ms at 9600 Hz)
	EcFarLen  = 256   // taps of the far part, around the far echo
	ecHist    = 16384 // samples sent that the far part can reach (1.7 s)
	ecSearch  = 1024  // received samples that the far echo search uses
	ecMirror  = 512   // values after the end of a ring that repeat its start
	ecHilb    = 63    // taps of the Hilbert transformer (odd)
	ecHilbDly = ecHilb / 2
	// the far echo's phase roll: the least roll that counts (rad a
	// sample, 0.03 Hz), after ecRollDecide samples of the loop; the
	// samples that the far part trains before the loop starts; the
	// least roll after a training of 4800 samples only
	ecRollMin    = 2e-5
	ecRollDecide = 5760
	ecRollWait   = 2400
	ecRollShort  = 1e-3
)

// EchoV34 is the echo canceller of V.34: an NLMS filter on the samples
// sent, with a near part and a far part. The far part covers a window
// around the far echo, which a search finds while the canceller trains.
// The far echo can roll in phase (carrier systems with a frequency
// offset in the network): a second order loop follows that roll. It is
// a port of V34Echo of dsp/dp_v34.cpp, without its least squares
// solution (for V.90).
type EchoV34 struct {
	hist [ecHist + ecMirror]float32 // samples sent, newest first at at(pos)
	hq   [ecHist + ecMirror]float32 // their quadrature, ecHilbDly late
	Wn   [EcNearLen]float32         // the near part's taps
	Wf   [EcFarLen]float32          // the far part's taps
	hilb [(ecHilb + 1) / 2]float32  // the even taps of the Hilbert filter
	// the far echo's roll: phase and frequency (rad, rad a sample);
	// RollHold: the taps alone hold it
	rollTh, rollDth float32
	RollHold        bool
	rollN           int
	rxh             [ecSearch]float32 // received samples, for the search
	corr, win       []float32         // scratch of the search
	pos, rpos       int
	// On: the canceller runs. FarOn: it has a far part, FarDelay
	// samples late. Trained: it has trained. Judged: its training was
	// measured; Bypass: it took too little away, and is off.
	On, FarOn, Trained, Judged, Bypass bool
	FarDelay                           int
	// Waited: the caller held its training for the remote's J.
	Waited bool
	// N counts the samples of the training, Since those of our own
	// sequences, FarSince those of the far part.
	N, Since, FarSince, filled int
	// Mu is the step of the adaptation (0: none).
	Mu float32
	// PwRx and PwErr are the powers into and out of the canceller
	// while it trains; es is the short term power of the error.
	PwRx, PwErr, es float32
	// PwNear and PwFar are the powers of the echoes that the parts
	// take away, PwEst that of the whole echo taken away.
	PwNear, PwFar, PwEst float32
	dt                   int // samples frozen for the remote's signal
	// Log, when not nil, takes the canceller's messages.
	Log func(format string, args ...any)
}

// at returns the place of ring index p in hist and hq.
func ecAt(p int) int { return (-p) & (ecHist - 1) }

// ecPut sets the value of ring index p of ring to v, with its mirror.
func ecPut(ring *[ecHist + ecMirror]float32, p int, v float32) {
	k := ecAt(p)
	ring[k] = v
	if k < ecMirror {
		ring[k+ecHist] = v
	}
}

// logf sends a message to Log.
func (e *EchoV34) logf(format string, args ...any) {
	if e.Log != nil {
		e.Log(format, args...)
	}
}

// Init turns the canceller off and clears its taps and powers.
func (e *EchoV34) Init() {
	log, corr, win := e.Log, e.corr, e.win
	*e = EchoV34{Log: log, corr: corr, win: win}
	e.makeHilbert()
}

// makeHilbert makes the even taps of the Hilbert transformer: 2 / (pi k)
// at odd k, in a Blackman window.
func (e *EchoV34) makeHilbert() {
	for i := 0; i < ecHilb; i += 2 {
		k := float64(i - ecHilbDly)
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/(ecHilb-1)) +
			0.08*math.Cos(4*math.Pi*float64(i)/(ecHilb-1))
		e.hilb[i/2] = float32(2 / (math.Pi * k) * w)
	}
}

// Start turns the canceller on for a training, from nothing.
func (e *EchoV34) Start() {
	e.On = true
	e.N, e.Since, e.filled = 0, 0, 0
	e.FarOn = false
	e.Judged, e.Bypass, e.Trained, e.Waited = false, false, false, false
	e.PwRx, e.PwErr, e.es, e.PwEst = 0, 0, 0, 0
	e.dt = 0
}

// TrainStep sets the training's step after N samples of it: fast at
// first, also for a far part found late. It looks for the far echo at
// its times: after some of our signal went out and came back, and on a
// long round trip each 250 ms after the first second.
//
//   - srate: the sample rate.
func (e *EchoV34) TrainStep(srate int) {
	ms := func(m int) int { return MsToSamples(m, srate) }
	e.N++
	n := e.N
	if !e.FarOn && (n == ecSearch+ms(50) || n == ms(250) || n == ms(500) ||
		(n >= ms(1000) && n%ms(250) == 0)) {
		e.search()
	}
	e.FarSince++
	t := n
	if e.FarOn && e.FarSince < t {
		t = e.FarSince
	}
	switch {
	case t < ms(300):
		e.Mu = 0.5
	case t < ms(600):
		e.Mu = 0.2
	default:
		e.Mu = 0.05
	}
	e.Trained = true
}

// RollDecide ends the training of the roll: a roll under the least that
// counts is left to the taps (RollHold). It returns the roll in Hz.
//
//   - srate: the sample rate.
func (e *EchoV34) RollDecide(srate int) float32 {
	// A short training leaves the loop off to one side: by 0.5 Hz
	// after 4800 samples of the far part, by a tenth of that 4000
	// later. Only a roll of 3 times that counts.
	least := float32(ecRollShort * math.Exp(-float64(e.rollN-4800)/1700))
	least = max(least, ecRollMin)
	if float32(math.Abs(float64(e.rollDth))) < least {
		e.RollHold = true
		e.rollDth = 0
	}
	return e.rollDth * float32(srate) / (2 * math.Pi)
}

// HoldRoll stops the roll of the far part.
func (e *EchoV34) HoldRoll() {
	e.RollHold = true
	e.rollDth = 0
}

// search looks for the far echo: the received signal of the last
// ecSearch samples against our (scrambled, nearly white) signal at each
// delay past the near part. The far part then covers EcFarLen samples
// from a little before the strongest echo.
func (e *EchoV34) search() {
	const mask = ecHist - 1
	n := min(e.filled-ecSearch, ecHist-ecSearch)
	if n < 2*EcNearLen {
		e.FarOn = false
		return
	}
	if e.corr == nil {
		e.corr = make([]float32, ecHist)
		e.win = make([]float32, ecHist)
	}
	corr, win := e.corr, e.win
	// The correlation at each delay d: the sum over k of
	// rxh[rpos - k] * hist[pos - k - d]. The rings are copied first in
	// the order of k (rl) and of k + d (into win), so that no index
	// wraps in the inner loop; each delay adds its products in the
	// order of k, as the C++ code does.
	var rl [ecSearch]float32
	hl := win
	nh := n + ecSearch - 1
	for k := range ecSearch {
		rl[k] = e.rxh[(e.rpos-k)&(ecSearch-1)]
	}
	at := ecAt(e.pos)
	for m := range nh {
		hl[m] = e.hist[(at+m)&mask]
	}
	const blk = 512
	for d0 := 0; d0 < n; d0 += blk {
		d1 := min(d0+blk, n)
		c := corr[d0:d1]
		clear(c)
		for k := range ecSearch {
			r := rl[k]
			h := hl[k+d0 : k+d1]
			for i := range c {
				c[i] += r * h[i]
			}
		}
		for i := range c {
			c[i] *= c[i]
		}
	}
	// the echo energy in windows of 32 delays, past the near part
	var best, run float32
	bestD := -1
	for d := range n {
		run += corr[d]
		if d >= 32 {
			run -= corr[d-32]
		}
		win[d] = run
		if d >= EcNearLen && run > best {
			best = run
			bestD = d - 16
		}
	}
	// against the median window: the floor without an echo
	slices.Sort(win[:n])
	floor := win[n/2] + 1e-9
	db := 10 * math.Log10(float64(best/floor))
	if bestD < 0 || best < 16*floor {
		e.FarOn = false
		e.logf("no far echo (best at %d, %.1f dB above the floor)", bestD, db)
		return
	}
	d := bestD - EcFarLen/4
	d = max(d, EcNearLen)
	d = min(d, ecHist-EcFarLen-1)
	e.FarDelay = d
	e.FarOn = true
	e.FarSince = 0
	e.rollTh, e.rollDth = 0, 0
	e.RollHold = false
	e.rollN = 0
	e.logf("far echo at %d samples (%.1f dB above the floor)", bestD, db)
}

// dotPow returns the sum of w[i] * h[i] and the sum of h[i]^2, in four
// partial sums each, as the C++ kernel.
func dotPow(w, h []float32) (y, p float32) {
	var y4, p4 [4]float32
	h = h[:len(w)]
	for i := 0; i < len(w); i += 4 {
		for j := range 4 {
			y4[j] += w[i+j] * h[i+j]
			p4[j] += h[i+j] * h[i+j]
		}
	}
	return (y4[0] + y4[1]) + (y4[2] + y4[3]), (p4[0] + p4[1]) + (p4[2] + p4[3])
}

// Run takes one sample: tx what went out on the line, rx what came in.
// It returns rx with the echo estimate taken away, and adapts the taps
// at Mu unless the remote's signal is in the error. Off, it returns rx
// as it is (and keeps it for the far echo search).
func (e *EchoV34) Run(tx, rx float32) float32 {
	const mask = ecHist - 1
	e.pos = (e.pos + 1) & mask
	ecPut(&e.hist, e.pos, tx)
	e.filled++
	e.rpos = (e.rpos + 1) & (ecSearch - 1)
	if !e.On {
		e.rxh[e.rpos] = rx
		return rx
	}
	hn := e.hist[ecAt(e.pos):]
	est, en := dotPow(e.Wn[:], hn)
	en++
	e.PwNear += 0.001 * (est*est - e.PwNear)
	// our signal's quadrature (for the far part: ecHilbDly late), from
	// the even taps: hn[0], hn[2] ... hn[62]
	{
		var q [4]float32
		for i := 0; i < len(e.hilb); i += 4 {
			for j := range 4 {
				q[j] += e.hilb[i+j] * hn[2*(i+j)]
			}
		}
		ecPut(&e.hq, e.pos-ecHilbDly, (q[0]+q[1])+(q[2]+q[3]))
	}
	var farI, farQ, estFar float32
	rc, rs := float32(1), float32(0)
	farAt := ecAt(e.pos - e.FarDelay)
	var hf, qf []float32
	if e.FarOn {
		hf = e.hist[farAt : farAt+EcFarLen]
		qf = e.hq[farAt : farAt+EcFarLen]
		var yi, yq, p [4]float32
		for i := 0; i < EcFarLen; i += 4 {
			for j := range 4 {
				w := e.Wf[i+j]
				yi[j] += w * hf[i+j]
				yq[j] += w * qf[i+j]
				p[j] += hf[i+j] * hf[i+j]
			}
		}
		farI = (yi[0] + yi[1]) + (yi[2] + yi[3])
		farQ = (yq[0] + yq[1]) + (yq[2] + yq[3])
		en += (p[0] + p[1]) + (p[2] + p[3])
		rc, rs = Cosf(e.rollTh), Sinf(e.rollTh)
		estFar = rc*farI - rs*farQ
		// the roll goes on, with or without the loop below
		e.rollTh = float32(math.Remainder(float64(e.rollTh+e.rollDth), 2*math.Pi))
	}
	e.PwFar += 0.001 * (estFar*estFar - e.PwFar)
	est += estFar
	err := rx - est
	e.PwEst += 0.001 * (est*est - e.PwEst)
	// what the near part leaves, for the far echo search
	e.rxh[e.rpos] = err
	// The remote's signal (its S at the end of our training) in the
	// error: no adaptation on it and no part in the measured gain.
	e.es += 0.03 * (err*err - e.es)
	if e.Mu >= 0.05 && e.Mu < 0.5 && e.es > 8*e.PwErr+1000 {
		if e.dt == 0 {
			e.logf("the remote's signal (%.0f rms against %.0f), adaptation off",
				math.Sqrt(float64(e.es)), math.Sqrt(float64(e.PwErr)))
		}
		e.dt++
		return err
	}
	// normalized by the energy in the taps; not on our own silence
	if e.Mu > 0 && en > 1e4*(EcNearLen+EcFarLen) {
		g := e.Mu * err / en
		for i := range e.Wn {
			e.Wn[i] += g * hn[i]
		}
		if e.FarOn {
			for i := range e.Wf {
				e.Wf[i] += g * (rc*hf[i] - rs*qf[i])
			}
		}
	}
	// The roll's loop, while the canceller trains: the error against
	// the estimate's change with the phase, over the far echo's power.
	// After ecRollDecide samples of it, a far echo that does not roll
	// is left to the taps alone. In the data there is no loop: the
	// phase goes on at the frequency that the training found.
	if e.FarOn && e.PwFar > 1 && !e.RollHold && e.Mu > 0 {
		var pe float32
		if e.rollN++; e.rollN > ecRollWait {
			pe = err * (-rs*farI - rc*farQ) / (2*e.PwFar + 1)
		}
		e.rollTh += 2e-3 * pe
		e.rollDth += 1e-6 * pe
		// (2 Hz at most)
		e.rollDth = min(max(e.rollDth, -1.4e-3), 1.4e-3)
		if e.rollN == ecRollWait+ecRollDecide && float32(math.Abs(float64(e.rollDth))) < ecRollMin {
			e.HoldRoll()
		}
	}
	if e.Mu > 0 {
		e.PwRx += 0.001 * (rx*rx - e.PwRx)
		e.PwErr += 0.001 * (err*err - e.PwErr)
	}
	return err
}

// FarPeak returns where the far part's largest tap is (samples from
// the far part's start).
func (e *EchoV34) FarPeak() int {
	peak := 0
	for i := 1; i < EcFarLen; i++ {
		if math.Abs(float64(e.Wf[i])) > math.Abs(float64(e.Wf[peak])) {
			peak = i
		}
	}
	return peak
}
