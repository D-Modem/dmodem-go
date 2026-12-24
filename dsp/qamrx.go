// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

import "math"

// The limits of QamRx.
const (
	qamMFRes  = 64 // matched filter table points a sample
	QamMaxEq  = 64 // T/2 spaced equalizer taps, at most
	qamJitLen = 32 // the symbols of the phase jitter predictor
	// The predictor's share of the phase's power at which the symbols
	// are turned by it, and the share at which they are no more.
	qamJitUse  = 0.5
	qamJitDrop = 0.8
)

// twoPi is 2 pi in float32, as the C++ modem's 2 * (f32)M_PI.
const twoPi = float32(2 * math.Pi)

// QamRx is a QAM receiver: down conversion, matched filter, AGC,
// Gardner timing, a T/2 spaced equalizer and the carrier phase. The
// caller decides on each symbol (a slicer, or a known training symbol)
// and calls Adapt with the decision. It is a port of QamRx of
// dsp/qam.cpp.
type QamRx struct {
	sps  float32
	baud float32
	lo   Osc

	// The matched filter table: one row of mfStride taps for each of
	// the qamMFRes + 2 phases. mfRe and mfIm hold the input twice, so
	// that a run of mfLen samples is contiguous.
	mf                     []float32
	mfRe, mfIm             []float32
	mfLen, mfPos, mfStride int

	// Power is the input power (time constant 20 ms).
	Power      float32
	powerAlpha float32
	// AgcPwr is the AGC's power estimate, AgcAlpha its speed, AgcTarget
	// the power that it aims at and AgcGain the gain.
	AgcPwr, AgcAlpha, AgcTarget, AgcGain float32
	// AgcHold keeps the gain as it is.
	AgcHold bool

	// TNext is the time to the next T/2 instant in samples; TAdj is the
	// timing integrator (the clock offset).
	TNext, TAdj float32
	// KtP, ktI and KtGi are the proportional gain, the integrator range
	// and the integrator gain of the timing loop.
	KtP, ktI, KtGi float32
	// TimingHold stops the timing corrections but not the frequency;
	// TimingFreeze stops both.
	TimingHold, TimingFreeze bool
	// Hold stops all adaptation (the AGC, the timing corrections, the
	// carrier loop and the equalizer) through a short drop of the line
	// signal; the clock offset and the decisions go on.
	Hold bool
	// Half is set when the next T/2 instant is a symbol instant; Mid is
	// the matched filter output half a symbol before the last symbol.
	Half    bool
	Mid     Cplx
	prevSym Cplx

	// EqLen is the equalizer length and Eq its taps.
	EqLen int
	Eq    [QamMaxEq]Cplx
	eqBuf [QamMaxEq]Cplx
	// Theta is the carrier phase, DTheta its change a symbol.
	Theta, DTheta float32

	// The phase jitter predictor: a linear predictor (jitW, normalized
	// LMS) of the carrier phase from its last qamJitLen values gives
	// the phase of the next symbol (jitPsi). The symbols are turned by
	// it too (jitUse) while the predictor leaves qamJitUse of the
	// phase's power or less.
	JitOn                                             bool
	jitUse                                            bool
	jitPos                                            int
	jitW                                              [qamJitLen]float32
	jitHist                                           [2 * qamJitLen]float32
	jitPsi, jitTurned, jitPIn, jitPRes, jitHP, jitRaw float32

	// The outputs of the last symbol: Y the equalizer input, EqOut the
	// equalizer output before the rotation, Z the rotated output and
	// Rot the rotation.
	Y, EqOut, Z, Rot Cplx
	// Symbols counts the symbols.
	Symbols int
}

// Init sets up the receiver. It makes the matched filter table and its
// delay line, sets the loop gains and the AGC target, and resets.
//
//   - rate: the sample rate.
//   - carrier: the carrier in Hz.
//   - baud: the symbol rate.
//   - alpha: the roll-off of the pulse.
//   - span: the matched filter half length in symbols.
//   - EqLen: the equalizer taps (T/2 spaced).
//   - targetPower: the power of the symbols after the AGC.
func (q *QamRx) Init(rate int, carrier, baud, alpha float32, span, EqLen int, targetPower float32) {
	*q = QamRx{}
	q.baud = baud
	q.sps = float32(rate) / baud
	q.lo.SetFreq(-carrier, rate)
	q.mfLen = int(float32(2*span)*q.sps) | 1
	q.mfStride = (q.mfLen + 3) &^ 3
	q.mf = make([]float32, (qamMFRes+2)*q.mfStride)
	q.mfRe = make([]float32, 2*(q.mfLen+1)+4)
	q.mfIm = make([]float32, 2*(q.mfLen+1)+4)
	var sum float32
	for i := range q.mfLen {
		h := RRCPulse(float32(i-q.mfLen/2)/q.sps, alpha)
		sum += h * h
	}
	norm := float32(math.Sqrt(float64(sum)))
	// Point n of the pulse (qamMFRes points a sample) goes to phase
	// n % qamMFRes, tap n / qamMFRes.
	for i := range (qamMFRes + 2) * q.mfLen {
		ph, tap := i/q.mfLen, i%q.mfLen
		n := ph + tap*qamMFRes
		t := float32(n)/qamMFRes - 1 - float32(q.mfLen/2)
		q.mf[ph*q.mfStride+tap] = RRCPulse(t/q.sps, alpha) / norm
	}
	q.powerAlpha = 1 / (0.02 * float32(rate))
	q.AgcAlpha = 1 / (0.03 * 2 * baud)
	// The mean power of the matched filter output is lower than at the
	// symbol instants by the roll-off.
	q.AgcTarget = targetPower * (1 - alpha/4)
	q.KtP = 0.03 * q.sps
	q.ktI = 0.001 * q.sps
	q.KtGi = 0.03
	q.EqLen = min(EqLen, QamMaxEq)
	q.TNext = q.sps / 2
	q.Reset()
}

// Sps returns the samples a symbol.
func (q *QamRx) Sps() float32 { return q.sps }

// Reset sets the equalizer to one centre tap, the carrier phase and
// frequency and the timing integrator to 0, and the jitter predictor
// off. The AGC and the buffers stay.
func (q *QamRx) Reset() {
	q.Eq = [QamMaxEq]Cplx{}
	q.Eq[q.EqLen/2&^1].Re = 1
	q.Theta, q.DTheta = 0, 0
	q.TAdj = 0
	q.Jitter(false)
}

// mfDot returns the matched filter output for table row k, f of the
// way to row k + 1, on the samples from pos.
func (q *QamRx) mfDot(k int, f float32, pos int) Cplx {
	a := q.mf[k*q.mfStride:]
	b := q.mf[(k+1)*q.mfStride:]
	re, im := LerpDotSplit(a, b, f, q.mfRe[pos:], q.mfIm[pos:], q.mfStride)
	return Cplx{re, im}
}

// Sample takes one line sample. At each T/2 instant it runs the
// matched filter, the AGC and the equalizer delay line; at every second
// instant the Gardner timing update, the equalizer and the carrier
// rotation (Y, EqOut, Z, Rot). It returns true when a new symbol is in
// Z.
func (q *QamRx) Sample(x float32) bool {
	q.Power += q.powerAlpha * (x*x - q.Power)
	b := q.lo.NextCplx().Scale(x)
	// The newest sample at mfPos, kept twice.
	if q.mfPos--; q.mfPos < 0 {
		q.mfPos = q.mfLen
	}
	q.mfRe[q.mfPos], q.mfRe[q.mfPos+q.mfLen+1] = b.Re, b.Re
	q.mfIm[q.mfPos], q.mfIm[q.mfPos+q.mfLen+1] = b.Im, b.Im

	ret := false
	q.TNext--
	for q.TNext <= 0 {
		// The matched filter output TNext (<= 0) samples before the
		// previous sample.
		p := max((1+q.TNext)*qamMFRes, 0)
		k := int(p)
		s := q.mfDot(k, p-float32(k), q.mfPos+1)
		if !q.AgcHold && !q.Hold {
			q.AgcPwr += q.AgcAlpha * (s.Pow() - q.AgcPwr)
			q.AgcGain = 0
			if q.AgcPwr > 1e-3 {
				q.AgcGain = float32(math.Sqrt(float64(q.AgcTarget / q.AgcPwr)))
			}
		}
		s = s.Scale(q.AgcGain)
		copy(q.eqBuf[1:q.EqLen], q.eqBuf[:q.EqLen-1])
		q.eqBuf[0] = s
		q.TNext += q.sps / 2

		if q.Half {
			q.symbol(s)
			ret = true
		} else {
			q.Mid = s
		}
		q.Half = !q.Half
	}
	return ret
}

// symbol does the work of a symbol instant: the Gardner timing error
// detector, the equalizer and the carrier rotation.
//
//   - s: the matched filter output at the symbol instant.
func (q *QamRx) symbol(s Cplx) {
	if !q.TimingHold && !q.TimingFreeze && !q.Hold {
		e := (q.Mid.Re*(q.prevSym.Re-s.Re) + q.Mid.Im*(q.prevSym.Im-s.Im)) /
			(q.AgcTarget + 1e-3)
		e = max(-1, min(e, 1))
		q.TAdj += q.KtGi * q.ktI * e
		q.TAdj = max(-q.ktI, min(q.TAdj, q.ktI))
		q.TNext += q.KtP * e
	}
	if !q.TimingFreeze {
		q.TNext += q.TAdj
	}
	q.prevSym = s
	q.Y = s
	q.EqOut = CDot(q.Eq[:], q.eqBuf[:], q.EqLen)
	// The jitter's predicted phase with the loop's.
	ph := q.Theta
	q.jitTurned = 0
	if q.jitUse {
		q.jitTurned = q.jitPsi
		ph = q.Theta + q.jitPsi
	}
	q.Rot = Cplx{Cosf(ph), -Sinf(ph)}
	q.Z = q.EqOut.Mul(q.Rot)
	q.Theta += q.DTheta
	q.Theta = remainder2Pi(q.Theta)
	q.Symbols++
}

// remainder2Pi returns x less the nearest whole multiple of 2 pi, as
// remainderf(x, 2 pi) does.
func remainder2Pi(x float32) float32 {
	return float32(math.Remainder(float64(x), float64(twoPi)))
}

// Adapt updates the receiver toward the decision d. The carrier phase
// (k1) and frequency (k2, at most 0.05 radian a symbol) follow the
// phase error of Z; the equalizer takes a normalized LMS step (mu) with
// the error turned back to the equalizer output. A gain of 0 leaves its
// part as it is. Nothing changes while Hold is set.
//
//   - d: the decided (or known) point.
//   - mu: the equalizer step.
//   - k1: the phase gain.
//   - k2: the frequency gain in radians a symbol a radian of error.
func (q *QamRx) Adapt(d Cplx, mu, k1, k2 float32) {
	if q.Hold {
		return
	}
	if p := d.Pow(); p > 0 && (k1 > 0 || k2 > 0) {
		perr := (q.Z.Im*d.Re - q.Z.Re*d.Im) / p
		perr = max(-0.5, min(perr, 0.5))
		if q.JitOn {
			q.jitterStep(perr)
		}
		q.Theta += k1 * perr
		q.DTheta += k2 * perr
		q.DTheta = max(-0.05, min(q.DTheta, 0.05))
	}
	if mu > 0 {
		e := d.Sub(q.Z).MulConj(q.Rot)
		norm := 1e-3 + CPowSum(q.eqBuf[:], q.EqLen)
		CLMS(q.Eq[:], q.eqBuf[:], e, mu/norm, q.EqLen)
	}
}

// Jitter turns the phase jitter predictor on (from nothing) or off.
func (q *QamRx) Jitter(on bool) {
	q.JitOn = on
	q.jitUse = false
	q.jitPos = 0
	q.jitW = [qamJitLen]float32{}
	q.jitHist = [2 * qamJitLen]float32{}
	q.jitPsi, q.jitTurned, q.jitPIn, q.jitPRes, q.jitHP, q.jitRaw = 0, 0, 0, 0, 0, 0
}

// jitterStep takes the phase error of a symbol (after the loop and what
// the predictor turned). It finds the phase the predictor had to give,
// moves the weights toward it, measures the powers with and without
// the predictor, and predicts the phase of the next symbol.
//
//   - perr: the phase error in radians.
func (q *QamRx) jitterStep(perr float32) {
	// The phase of this symbol less what is slow (a one pole high pass
	// near 15 Hz): the carrier's own phase is the loop's.
	raw := perr + q.jitTurned
	a := 1 - twoPi*15/q.baud
	phase := a * (q.jitHP + raw - q.jitRaw)
	q.jitHP = phase
	q.jitRaw = raw
	res := phase - q.jitPsi
	h := q.jitHist[q.jitPos : q.jitPos+qamJitLen]
	norm := float32(1e-6)
	for _, v := range h {
		norm += v * v
	}
	g := 0.02 * res / norm
	for i, v := range h {
		q.jitW[i] += g * v
	}
	q.jitPIn += 0.002 * (phase*phase - q.jitPIn)
	q.jitPRes += 0.002 * (res*res - q.jitPRes)
	if q.jitPRes <= qamJitUse*q.jitPIn {
		q.jitUse = true
	} else if q.jitPRes >= qamJitDrop*q.jitPIn {
		q.jitUse = false
	}
	if q.jitPos--; q.jitPos < 0 {
		q.jitPos = qamJitLen - 1
	}
	q.jitHist[q.jitPos], q.jitHist[q.jitPos+qamJitLen] = phase, phase
	var psi float32
	for i, v := range q.jitHist[q.jitPos : q.jitPos+qamJitLen] {
		psi += q.jitW[i] * v
	}
	// A phase of half a radian or more is no jitter.
	q.jitPsi = max(-0.5, min(psi, 0.5))
}

// EqBuf returns the equalizer's delay line: the newest T/2 sample in
// element 0.
func (q *QamRx) EqBuf() *[QamMaxEq]Cplx { return &q.eqBuf }

// Recompute makes EqOut and Z again from the delay line, after the
// equalizer changed.
func (q *QamRx) Recompute() {
	q.EqOut = CDot(q.Eq[:], q.eqBuf[:], q.EqLen)
	q.Z = q.EqOut.Mul(q.Rot)
}

// AlignPhase turns the carrier phase so that the last output Z points
// the way d does.
func (q *QamRx) AlignPhase(d Cplx) {
	a := Atan2f(q.Z.Im, q.Z.Re) - Atan2f(d.Im, d.Re)
	q.Theta = remainder2Pi(q.Theta + a)
}
