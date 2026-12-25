// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package compress has the data compressions of the link layer: V.42bis,
// V.44, zstd, MNP 5 and MNP 7.
//
// It is the Go form of the codecs in link/ of the C++ modem. The two
// give the same octets for the same input.
package compress

// Coder is one direction of a compression, an encoder or a decoder.
// V42bis, V44, Zstd, MNP5 and MNP7 are Coders.
type Coder interface {
	// Encode takes one character to send.
	Encode(c byte) int
	// FlushEncoder ends the codes, at the end of a frame.
	FlushEncoder() int
	// Decode takes one received octet. It returns a negative value on
	// an error of the stream.
	Decode(c byte) int
	// FlushDecoder ends the decoding, at the end of a frame.
	FlushDecoder() int
	// Out moves output into buf and returns its length.
	Out(buf []byte) int
}

var (
	_ Coder = (*V42bis)(nil)
	_ Coder = (*MNP5)(nil)
	_ Coder = (*MNP7)(nil)
)
