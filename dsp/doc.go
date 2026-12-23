// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package dsp has the signal building blocks of the data pumps:
// complex numbers, oscillators, biquad filters, Goertzel detectors,
// power meters, carrier detectors, pulse shapes and scramblers, and the
// QAM blocks: transmitter, receiver, trellis encoder, Viterbi decoder,
// echo canceller and tone tracker.
//
// The blocks are ports of dsp/dsp_util.cpp, dsp/dsp.h and dsp/qam.cpp
// of the C++ modem. Each block is a plain struct. Its zero value is not ready:
// call its Init (or design) method first.
//
// The arithmetic is float32, as in the C++ modem, so that the receivers
// adapt in the same way. The sine, cosine and arctangent come from
// tables and short series, not from the math package, so that the
// result is the same on each platform.
package dsp

// SampleRate is the line sample rate of the modem, in samples a second.
const SampleRate = 8000

// TxAmplitude is the nominal peak amplitude of a transmitted signal in
// 16-bit linear samples (about -12 dBFS).
const TxAmplitude float32 = 8000

// MsToSamples returns the number of samples in ms milliseconds.
//
//   - ms: the time in milliseconds.
//   - rate: the sample rate in samples a second.
func MsToSamples(ms, rate int) int {
	return int(int64(ms) * int64(rate) / 1000)
}

// Clip16 returns x as a 16-bit sample, clipped to the range of int16.
// The fraction is cut off, as a C cast does.
func Clip16(x float32) int16 {
	if x > 32767 {
		return 32767
	}
	if x < -32768 {
		return -32768
	}
	return int16(x)
}

// TonePower returns the mean power of a sine of amplitude a.
func TonePower(a float32) float32 { return a * a / 2 }
