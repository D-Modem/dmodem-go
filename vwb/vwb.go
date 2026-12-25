// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package vwb is V.wb, the wideband mode of D-Modem for a bare copper
// pair: discrete multitone (DMT) in frequency-division duplex, sample
// by sample at 48000, 96000 or 192000 Hz. It is a port of dsp/vwb.cpp
// of the C++ modem, and works with it.
//
// The tones are 187.5 Hz apart (an FFT of 512 points at 96000 Hz, 256
// at 48000 and 1024 at 192000), with a cyclic prefix of 40/512 of the
// FFT: about 174 symbols a second. The band of the pair is from tone
// 21 (3.9 kHz) to tone 192 (36 kHz), less at 48000 Hz. The caller sends
// on the lower part of the band and the answerer on the upper part,
// with a guard of a few tones between them. The modems select the split
// at training, so that the two directions get about the same rate.
//
// The start-up: the probe tone of the caller; the sync symbols of the
// answerer on the whole band, then those of the caller (each side
// measures the SNR of the other on each tone; the answerer also
// measures the delay of its own echo); then both sides at the same time
// on the default split: the SNR table of the answerer to the caller, the
// plan of the caller (the split, the bits and gain of each tone, the
// pilots) to the answerer, the GO of each side, its sync symbols on the
// band of the plan, and data. The answerer is loop timed: it uses the
// sample clock of the caller for its transmitter too, and aligns its
// symbols with those of the caller at its own receiver. Thus its echo
// stays orthogonal to what it receives.
//
// Data: the octets go through the scrambler of V.34, RS(255,239), a
// block interleaver of up to 8 codewords, and onto the tones by their
// loading (0 to 12 bits, QAM, Gray coded on each axis). Pilot tones
// keep the timing of the receiver and track the clock offset. A loss
// of sync (the pilots, or failed codewords) starts the start-up again.
package vwb
