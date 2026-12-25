// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package g729 is ITU-T G.729 Annex A, the 8 kbit/s speech coder of the
// voice channel of DSVD (V.70), with the silence compression of Annex B.
// It is a port of link/g729a*.cpp and link/g729b.cpp of the C++ modem,
// and it gives the same bits and the same samples.
//
// A frame is 10 ms: 80 samples of 16-bit linear speech at 8000 samples
// a second, coded into 80 bits. G.729 is defined bit exact by its
// fixed-point description. This package follows the arithmetic of that
// description step by step (ops.go).
//
// With DTX on, the voice activity detector of the encoder finds the
// frames with no speech. For those frames it sends a 15-bit SID frame
// (in 2 octets, as RFC 3551 has it, the last bit 0) when the background
// noise changes, and nothing at other times. The decoder makes comfort
// noise from the SID frames.
package g729

// The sizes.
const (
	Frame       = 80 // the samples in a frame (10 ms)
	FrameOctets = 10 // its 80 bits
	Prms        = 11 // its parameters
	SidPrms     = 4  // the parameters of a SID frame (Annex B)
	SidOctets   = 2  // its 15 bits and a 0
)

// Type is the type of a frame (Annex B).
type Type int

// The frame types.
const (
	None   Type = iota // nothing sent: the silence continues
	Speech             // a speech frame
	SID                // silence: the description of the noise
)
