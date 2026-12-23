// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// The limits of QamTx.
const (
	QamMaxSpan  = 16 // the pulse half length in symbols
	qamPulseRes = 64 // pulse table points a symbol
)

// QamTx is a QAM transmitter: root raised cosine pulses up converted to
// a carrier. It is a port of QamTx of dsp/qam.cpp.
type QamTx struct {
	sps float32
	// T is the time into the symbol period, 0 to 1.
	T            float32
	span, taps   int
	symRe, symIm [2 * QamMaxSpan]float32 // the symbols in flight, newest first
	carrier      Osc
	scale        float32
	pulse        [(qamPulseRes + 1) * 2 * QamMaxSpan]float32
	step         float32 // symbol periods a sample
}

// Init sets up the transmitter.
//
//   - rate: the sample rate.
//   - carrier: the carrier in Hz.
//   - baud: the symbol rate.
//   - alpha: the roll-off of the pulse.
//   - span: the pulse half length in symbols.
//   - rmsSymbol: the rms of the symbols.
//   - amplitude: symbols of rms rmsSymbol give a pass band rms of
//     amplitude / sqrt(2).
func (q *QamTx) Init(rate int, carrier, baud, alpha float32, span int, rmsSymbol, amplitude float32) {
	*q = QamTx{}
	q.sps = float32(rate) / baud
	q.step = 1 / q.sps
	q.span = min(span, QamMaxSpan)
	q.taps = (2*q.span + 3) &^ 3
	for r := 0; r <= qamPulseRes; r++ {
		for k := 0; k < 2*q.span; k++ {
			q.pulse[r*2*QamMaxSpan+k] = RRCPulse(float32(r+k*qamPulseRes)/qamPulseRes-float32(q.span), alpha)
		}
	}
	q.scale = amplitude / rmsSymbol
	q.carrier.SetFreq(carrier, rate)
}

// Sps returns the samples a symbol.
func (q *QamTx) Sps() float32 { return q.sps }

// SetCarrier changes the carrier frequency. The carrier's phase goes on
// from where it is.
//
//   - carrier: the carrier in Hz.
//   - rate: the sample rate.
func (q *QamTx) SetCarrier(carrier float32, rate int) { q.carrier.SetFreq(carrier, rate) }

// Flush drops the symbols in flight.
func (q *QamTx) Flush() {
	clear(q.symRe[:])
	clear(q.symIm[:])
}

// SymbolSource gives the symbols of a QamTx.
type SymbolSource interface {
	NextSymbol() Cplx
}

// Sample returns the next line sample. At a symbol boundary it takes
// the next symbol from src.
func (q *QamTx) Sample(src SymbolSource) float32 {
	q.T += q.step
	if q.T >= 1 {
		q.T--
		z := src.NextSymbol()
		n := 2 * q.span
		copy(q.symRe[1:n], q.symRe[:n-1])
		copy(q.symIm[1:n], q.symIm[:n-1])
		q.symRe[0], q.symIm[0] = z.Re, z.Im
	}
	return q.out()
}

// out returns the symbols in flight shaped and up converted.
func (q *QamTx) out() float32 {
	p := q.T * qamPulseRes
	if p < 0 {
		p = 0
	}
	r := int(p)
	if r > qamPulseRes-1 {
		r = qamPulseRes - 1
	}
	fr := p - float32(r)
	a := q.pulse[r*2*QamMaxSpan:]
	b := a[2*QamMaxSpan:]
	re, im := LerpDotSplit(a, b, fr, q.symRe[:], q.symIm[:], q.taps)
	c := q.carrier.NextCplx()
	return q.scale * (re*c.Re - im*c.Im)
}
