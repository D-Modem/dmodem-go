// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The parts that the analogue PCM receivers share (a port of pcm_eq.h,
// lsq.h and V90Interp in dsp/v90a.cpp): the detector of the digital
// modem's first signal and its reversal, the interpolator to two
// samples a PCM symbol, the T/2 equaliser (least squares on the known
// training, then NLMS) with the timing loop on its error, and the hold
// over a gap of silence.

// reversalSums detects the digital modem's first signal at 8000 Hz, of
// period 2 lag samples (V.90's Sd, + + + - - -: lag 6), and its
// reversal. It keeps running sums over the last win samples of x(n)^2,
// x(n) x(n - lag) and x(n) x(n - lag/2), and over the last lag samples
// of the first two (where the reversal is, the lag correlation over lag
// samples goes to -1).
type reversalSums struct {
	lag, win   int
	eWin, aWin float64
	hWin       float64
	eLag, aLag float64
}

// add takes sample i, v. at returns sample j. It tells whether the sums
// are over win samples yet.
func (r *reversalSums) add(v float32, i int, at func(int) float32) bool {
	vv := float64(v)
	r.eWin += vv * vv
	r.eLag += vv * vv
	if i >= r.lag {
		a := vv * float64(at(i-r.lag))
		r.aWin += a
		r.aLag += a
	}
	if i >= r.lag/2 {
		r.hWin += vv * float64(at(i-r.lag/2))
	}
	if i >= r.win+r.lag {
		o := float64(at(i - r.win))
		r.eWin -= o * o
		r.aWin -= o * float64(at(i-r.win-r.lag))
		r.hWin -= o * float64(at(i-r.win-r.lag/2))
	}
	if i >= 2*r.lag {
		o := float64(at(i - r.lag))
		r.eLag -= o * o
		r.aLag -= o * float64(at(i-2*r.lag))
	}
	return i >= r.win+r.lag
}

// there tells that the signal is there at minRMS or more: correlated
// at lag, anticorrelated at lag/2.
func (r *reversalSums) there(minRMS float64) bool {
	return r.eWin > float64(r.win)*minRMS*minRMS && r.aWin > 0.7*r.eWin && r.hWin < -0.5*r.eWin
}

// rLag returns the lag correlation over lag samples (the reversal's
// dip).
func (r *reversalSums) rLag() float64 {
	if r.eLag > 0 {
		return r.aLag / r.eLag
	}
	return 0
}

// qWin returns the lag correlation over win samples.
func (r *reversalSums) qWin() float64 {
	if r.eWin > 0 {
		return r.aWin / r.eWin
	}
	return 1
}

// The interpolator from the line (9600 or 8000 Hz) to 16000 Hz, two
// samples a PCM symbol, for the T/2 equaliser: a Blackman windowed sinc
// cut at the line's Nyquist. The timing loop moves its output's time.
const (
	interpT = 64  // taps each side, at the line's rate
	interpP = 256 // phases tabulated, interpolated between
)

// pcmInterp is the interpolator.
type pcmInterp struct {
	g    [interpP + 1][2 * interpT]float32
	hist [4 * interpT]float32
	nin  int     // samples in
	t    float64 // the next output's time, in input samples
	step float64 // input samples an output: 0.6, or 0.5
}

// init sets the interpolator up for a line at rate (9600 or 8000).
func (ip *pcmInterp) init(rate int) {
	*ip = pcmInterp{step: 0.6}
	if rate == 8000 {
		ip.step = 0.5
	}
	for p := 0; p <= interpP; p++ {
		for j := 0; j < 2*interpT; j++ {
			// the output's time less input j's
			u := float64(p)/interpP + interpT - 1 - float64(j)
			x := math.Pi * u / interpT
			h := 1.0
			if math.Abs(u) >= 1e-12 {
				h = math.Sin(math.Pi*u) / (math.Pi * u)
			}
			if math.Abs(u) < interpT {
				ip.g[p][j] = float32(h * (0.42 + 0.5*math.Cos(x) + 0.08*math.Cos(2*x)))
			}
		}
	}
	// (the inputs it needs before the first output)
	ip.t = interpT
}

// run takes one sample of the line and puts 0 to 3 outputs at 16000 Hz
// in out. It returns how many.
func (ip *pcmInterp) run(x float32, out *[3]float32) int {
	const L = 2 * interpT
	ip.hist[ip.nin%L], ip.hist[ip.nin%L+L] = x, x
	ip.nin++
	m := 0
	for ip.t+interpT <= float64(ip.nin-1) && m < 3 {
		n0 := int(math.Floor(ip.t))
		fp := (ip.t - float64(n0)) * interpP
		p := int(fp)
		w := float32(fp - float64(p))
		s := (n0 - interpT + 1) % L
		bp := ip.hist[s : s+L]
		g0, g1 := &ip.g[p], &ip.g[p+1]
		var y0, y1, y2, y3 float32
		for j := 0; j < L; j += 4 {
			y0 += (g0[j] + w*(g1[j]-g0[j])) * bp[j]
			y1 += (g0[j+1] + w*(g1[j+1]-g0[j+1])) * bp[j+1]
			y2 += (g0[j+2] + w*(g1[j+2]-g0[j+2])) * bp[j+2]
			y3 += (g0[j+3] + w*(g1[j+3]-g0[j+3])) * bp[j+3]
		}
		out[m] = y0 + y1 + y2 + y3
		m++
		ip.t += ip.step
	}
	return m
}

// shift moves the outputs from now on dt input samples later.
func (ip *pcmInterp) shift(dt float64) { ip.t += dt }

// pcmGap holds the receiver over a gap in the data mode: a lost packet
// of a SIP call, played as silence. run symbols in a row 30 dB under
// the signal's power start it; the receiver then holds its equaliser,
// timing, levels and error while the gap lasts and for hold symbols
// after it.
type pcmGap struct {
	runN, holdN int
	run, hold   int
}

// step takes the symbol y against the signal's power pw. It tells
// whether the receiver is to hold.
func (g *pcmGap) step(y, pw float32) bool {
	if y*y < 1e-3*pw {
		g.run++
	} else {
		g.run = 0
	}
	switch {
	case g.run >= g.runN:
		g.hold = g.holdN
	case g.hold > 0:
		g.hold--
	}
	return g.hold > 0
}

// pcmLine is the line of a PCM receiver at 16000 Hz (two samples a
// symbol): the interpolator, the history at 16000 Hz (each sample twice,
// so that a row of taps is one slice) and at 8000 Hz (for the detector
// of the first signal), and the grid of the symbols.
type pcmLine struct {
	ip pcmInterp
	x  [2 * v90rxHist]float32
	n  int
	x8 [v90rxHist8]float32
	n8 int
	b  int // symbol k is around sample b + 2 k
}

// push puts the sample v at 16000 Hz into the history. With at8, it
// also goes into the 8000 Hz history when it is an odd one, and push
// tells so.
//
//   - v: the sample.
//   - at8: the 8000 Hz history is in use (the detector runs).
func (l *pcmLine) push(v float32, at8 bool) bool {
	l.x[l.n&(v90rxHist-1)], l.x[l.n&(v90rxHist-1)+v90rxHist] = v, v
	l.n++
	if !at8 || l.n&1 == 0 {
		return false
	}
	l.x8[l.n8&(v90rxHist8-1)] = v
	l.n8++
	return true
}

// xrow returns the equaliser's input for symbol kk, d samples later
// (pcmEqHost).
func (l *pcmLine) xrow(kk, d int) []float32 {
	i := (l.b+2*kk+v90rxEqD+d)&(v90rxHist-1) + v90rxHist
	return l.x[i-v90rxTaps+1 : i+1]
}

// interp returns the interpolator (pcmEqHost).
func (l *pcmLine) interp() *pcmInterp { return &l.ip }

// at returns sample i of the 16 kHz history.
func (l *pcmLine) at(i int) float32 { return l.x[i&(v90rxHist-1)] }

// at8 returns sample i of the 8 kHz history.
func (l *pcmLine) at8(i int) float32 { return l.x8[i&(v90rxHist8-1)] }

// pcmEqHost is the receiver that a pcmEq is part of.
type pcmEqHost interface {
	// xrow returns the equaliser's input for symbol kk, d samples
	// (16 kHz) later: the taps' samples, oldest first.
	xrow(kk, d int) []float32
	// interp returns the interpolator that the timing loop moves.
	interp() *pcmInterp
	// trainLevel returns the training's level.
	trainLevel() float32
	// timingLocked logs that the clock's offset is fitted (ppm is
	// it); loopPPM is the loop's own before.
	timingLocked(loopPPM float64)
}

// The equaliser's and the timing loop's constants. The timing loop's
// gains (on the error normalised to the signal's power) are for the
// phase and the frequency: to lock, then timLock symbols after the
// equaliser is solved, with the clock's offset fitted, a fifth of the
// phase gain (the loop's jitter costs the dense constellations their
// margin).
const (
	eqMu    = 0.005
	timKP   = 0.02
	timKI   = 2e-5
	timLock = 6000
	timKP2  = 0.004
	timKI2  = 2e-7
)

// pcmEq is the T/2 equaliser and the timing loop of a PCM receiver. Its
// coefficients go with the taps' samples oldest first (the C++ code
// keeps them newest first).
type pcmEq struct {
	host pcmEqHost
	taps int
	c    []float32
	// least squares: the normal equations and R's Cholesky factor
	R, p, L []float64
	// the timing loop, from the equaliser's error times its slope:
	// the frequency term (16 kHz samples a symbol), the targets'
	// power, the phase it has moved and the line fitted to it
	tOn                  bool
	tN                   int
	tFreq, tPow, tPhase  float64
	tSx, tSy, tSxx, tSxy float64
	tSn                  int
}

// eqInit sets the equaliser up with taps taps for host.
func (e *pcmEq) eqInit(host pcmEqHost, taps int) {
	*e = pcmEq{host: host, taps: taps}
	e.c = make([]float32, taps)
	e.R = make([]float64, taps*taps)
	e.p = make([]float64, taps)
	e.L = make([]float64, taps*taps)
}

// ppm returns the codec's clock against the network's, in parts per
// million.
func (e *pcmEq) ppm() float64 { return e.tFreq / 2 * 1e6 }

// equalize returns the equaliser's output for symbol kk, on its input d
// samples later.
func (e *pcmEq) equalize(kk, d int) float32 {
	return dsp.Dot(e.c, e.host.xrow(kk, d), e.taps)
}

// adapt runs NLMS on symbol kk's error err.
func (e *pcmEq) adapt(kk int, err float32) {
	x := e.host.xrow(kk, 0)
	pw := dsp.Dot(x, x, e.taps)
	if pw > 0 {
		g := eqMu * err / pw
		for i, v := range x[:e.taps] {
			e.c[i] += g * v
		}
	}
}

// train does adapt(kk, a - y), then timing(kk, y, a), in one pass over
// the taps.
func (e *pcmEq) train(kk int, y, a float32) {
	if !e.tOn {
		e.adapt(kk, a-y)
		return
	}
	x := e.host.xrow(kk, 0)
	xp, xm := e.host.xrow(kk, 1), e.host.xrow(kk, -1)
	n := e.taps
	pw := dsp.Dot(x, x, n)
	var yp, ym float32
	if pw > 0 {
		g := eqMu * (a - y) / pw
		for i := 0; i < n; i++ {
			c := e.c[i] + g*x[i]
			e.c[i] = c
			yp += c * xp[i]
			ym += c * xm[i]
		}
	} else {
		yp, ym = dsp.Dot(e.c, xp, n), dsp.Dot(e.c, xm, n)
	}
	e.timingSlope(y, a, yp-ym)
}

// lsAdd puts symbol kk's input and its target a into the normal
// equations (their upper triangle).
func (e *pcmEq) lsAdd(kk int, a float32) {
	x := e.host.xrow(kk, 0)
	n := e.taps
	for i := 0; i < n; i++ {
		xi := float64(x[i])
		e.p[i] += float64(a) * xi
		row := e.R[i*n : (i+1)*n]
		for j := i; j < n; j++ {
			row[j] += xi * float64(x[j])
		}
	}
}

// lsClear empties the normal equations.
func (e *pcmEq) lsClear() {
	clear(e.R)
	clear(e.p)
}

// solve finds the equaliser from R c = p.
func (e *pcmEq) solve() {
	w := make([]float64, e.taps)
	dsp.LsqSolve(e.R, e.p, e.taps, 1e-4, 1e-9, e.L, w)
	for i, v := range w {
		e.c[i] = float32(v)
	}
}

// timing runs the timing loop on symbol kk's output y against a.
func (e *pcmEq) timing(kk int, y, a float32) {
	if e.tOn {
		e.timingSlope(y, a, e.equalize(kk, 1)-e.equalize(kk, -1))
	}
}

// timingSlope runs the timing loop on the output y against a: the
// error's gradient in the time of the input, (a - y) slope, over the
// signal's power of late, moves the interpolator by a phase term and a
// frequency term. From timLock/3 to timLock symbols the phase it has
// moved is fitted to a line, whose slope is the clock's offset; then
// the loop runs on that, with the smaller gains.
//
//   - slope: the output a sample later less the output a sample
//     earlier.
func (e *pcmEq) timingSlope(y, a, slope float32) {
	e.tPow += 0.05 * (float64(a)*float64(a) - e.tPow)
	lv := float64(e.host.trainLevel())
	err := float64(a-y) * float64(slope) / (e.tPow + 1e-3*lv*lv)
	err = min(max(err, -0.05), 0.05)
	var dt float64
	if e.tN < timLock {
		e.tFreq += timKI * err
		dt = timKP*err + e.tFreq
	} else {
		e.tFreq += timKI2 * err
		dt = timKP2*err + e.tFreq
	}
	e.timingStep(dt)
}

// timingFree runs a symbol on the timing's frequency alone (no error to
// go by).
func (e *pcmEq) timingFree() {
	if e.tOn {
		e.timingStep(e.tFreq)
	}
}

// timingStep moves the interpolator dt samples (16 kHz) on, and fits
// the line to the phase.
func (e *pcmEq) timingStep(dt float64) {
	ip := e.host.interp()
	ip.shift(ip.step * dt)
	e.tPhase += dt
	e.tN++
	if e.tN > timLock/3 && e.tN <= timLock {
		x := float64(e.tN)
		e.tSx += x
		e.tSy += e.tPhase
		e.tSxx += x * x
		e.tSxy += x * e.tPhase
		e.tSn++
	}
	if e.tN == timLock && e.tSn > 1 {
		d := float64(e.tSn)*e.tSxx - e.tSx*e.tSx
		old := e.ppm()
		if d > 0 {
			e.tFreq = (float64(e.tSn)*e.tSxy - e.tSx*e.tSy) / d
		}
		e.host.timingLocked(old)
	}
}
