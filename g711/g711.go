// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package g711 converts between 16-bit linear samples and the G.711
// mu-law and A-law octets of the telephone network. It is a port of
// dsp/g711.h of the C++ modem, and it gives the same octets.
package g711

// Law is a G.711 law.
type Law int

// The laws.
const (
	ULaw Law = iota + 1 // mu-law (PCMU), North America and Japan
	ALaw                // A-law (PCMA), most other countries
)

// The tables are filled once at start. A table look-up is faster than
// the segment search in the media path.
var (
	ulawToLin, alawToLin [256]int16
	linToULaw, linToALaw [65536]byte
)

// init fills the four tables.
func init() {
	for i := 0; i < 256; i++ {
		ulawToLin[i] = ulaw2lin(byte(i))
		alawToLin[i] = alaw2lin(byte(i))
	}
	for i := 0; i < 65536; i++ {
		linToULaw[i] = lin2ulaw(int32(int16(uint16(i))))
		linToALaw[i] = lin2alaw(int32(int16(uint16(i))))
	}
}

// segSearch returns the index of the first of the 8 segment ends that v
// does not pass, or 8 if v passes all of them.
func segSearch(v int32, t *[8]int32) int32 {
	for i := int32(0); i < 8; i++ {
		if v <= t[i] {
			return i
		}
	}
	return 8
}

var uSegEnd = [8]int32{0x3F, 0x7F, 0xFF, 0x1FF, 0x3FF, 0x7FF, 0xFFF, 0x1FFF}
var aSegEnd = [8]int32{0x1F, 0x3F, 0x7F, 0xFF, 0x1FF, 0x3FF, 0x7FF, 0xFFF}

// lin2ulaw converts a linear sample to mu-law. -1 becomes -0 (0x7F), so
// that all 256 octets come back through ulaw2lin.
func lin2ulaw(x int32) byte {
	if x == -1 {
		return 0x7F
	}
	mask := int32(0xFF)
	x >>= 2
	if x < 0 {
		x = -x
		mask = 0x7F
	}
	if x > 8159 {
		x = 8159
	}
	x += 0x84 >> 2
	seg := segSearch(x, &uSegEnd)
	if seg >= 8 {
		return byte(0x7F ^ mask)
	}
	return byte((seg<<4 | (x>>(seg+1))&15) ^ mask)
}

// ulaw2lin converts a mu-law octet to linear. -0 (0x7F) becomes -1.
func ulaw2lin(u byte) int16 {
	if u == 0x7F {
		return -1
	}
	u = ^u
	t := (int32(u&15) << 3) + 0x84
	t <<= (u & 0x70) >> 4
	if u&0x80 != 0 {
		return int16(0x84 - t)
	}
	return int16(t - 0x84)
}

// lin2alaw converts a linear sample to A-law.
func lin2alaw(x int32) byte {
	mask := int32(0xD5)
	x >>= 3
	if x < 0 {
		mask = 0x55
		x = -x - 1
	}
	seg := segSearch(x, &aSegEnd)
	if seg >= 8 {
		return byte(0x7F ^ mask)
	}
	aval := seg << 4
	if seg < 2 {
		aval |= (x >> 1) & 15
	} else {
		aval |= (x >> seg) & 15
	}
	return byte(aval ^ mask)
}

// alaw2lin converts an A-law octet to linear.
func alaw2lin(a byte) int16 {
	a ^= 0x55
	t := int32(a&15) << 4
	seg := int32(a&0x70) >> 4
	switch seg {
	case 0:
		t += 8
	case 1:
		t += 0x108
	default:
		t = (t + 0x108) << (seg - 1)
	}
	if a&0x80 != 0 {
		return int16(t)
	}
	return int16(-t)
}

// Decode converts octets to linear samples.
//
//   - law: the law of the octets.
//   - dst: the samples; it must be at least as long as src.
//   - src: the octets.
func Decode(law Law, dst []int16, src []byte) {
	t := &ulawToLin
	if law == ALaw {
		t = &alawToLin
	}
	dst = dst[:len(src)]
	for i, b := range src {
		dst[i] = t[b]
	}
}

// Encode converts linear samples to octets.
//
//   - law: the law of the octets.
//   - dst: the octets; it must be at least as long as src.
//   - src: the samples.
func Encode(law Law, dst []byte, src []int16) {
	t := &linToULaw
	if law == ALaw {
		t = &linToALaw
	}
	dst = dst[:len(src)]
	for i, s := range src {
		dst[i] = t[uint16(s)]
	}
}

// DecodeOctet returns the linear value of one octet.
//
//   - law: the law of the octet.
//   - c: the octet.
func DecodeOctet(law Law, c byte) int16 {
	if law == ALaw {
		return alawToLin[c]
	}
	return ulawToLin[c]
}

// EncodeSM returns the octet of the magnitude of x, with the sign bit
// (the most significant bit) cleared for a negative x. A codec that is
// symmetric about 0 gives this octet, and the ANSpcm tables of V.92
// (Tables 7 to 10/V.92) use it.
//
//   - law: the law of the octet.
//   - x: the linear value.
func EncodeSM(law Law, x int32) byte {
	enc := lin2ulaw
	if law == ALaw {
		enc = lin2alaw
	}
	if x < 0 {
		return enc(-x) ^ 0x80
	}
	return enc(x)
}

// EncodeOctet returns the octet of one linear sample.
//
//   - law: the law of the octet.
//   - x: the sample.
func EncodeOctet(law Law, x int16) byte {
	if law == ALaw {
		return linToALaw[uint16(x)]
	}
	return linToULaw[uint16(x)]
}
