// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// The packing of a frame into octets. The 11 parameters of a frame
// (Table 8/G.729) go into its 10 octets as RFC 3551 4.5.6 and H.245
// have them: L0 L1 L2 L3 P1 P0 C1 S1 GA1 GB1 P2 C2 S2 GA2 GB2, each
// most significant bit first, the first bit in the most significant bit
// of the first octet.

// The bits of each parameter (Table 8/G.729).
var prmBits = [Prms]uint{8, 10, 8, 1, 13, 4, 7, 5, 13, 4, 7}

// The bits of each SID parameter (Table B.2/G.729).
var sidBits = [SidPrms]uint{1, 5, 4, 5}

// Pack puts the parameters of a frame into its octets.
func Pack(prm *[Prms]int16, out []byte) {
	for i := 0; i < FrameOctets; i++ {
		out[i] = 0
	}
	pos := 0
	for i, n := range prmBits {
		for b := int(n) - 1; b >= 0; b, pos = b-1, pos+1 {
			if prm[i]>>uint(b)&1 != 0 {
				out[pos>>3] |= 0x80 >> uint(pos&7)
			}
		}
	}
}

// Unpack gets the parameters of a frame from its octets.
func Unpack(in []byte, prm *[Prms]int16) {
	pos := 0
	for i, n := range prmBits {
		v := 0
		for b := uint(0); b < n; b, pos = b+1, pos+1 {
			v = v<<1 | int(in[pos>>3]>>uint(7-pos&7)&1)
		}
		prm[i] = int16(v)
	}
}

// PackSID puts the parameters of a SID frame (the LSF predictor 1 bit,
// the stages 5 and 4 bits, the gain 5 bits) into its 2 octets. The last
// bit is 0.
func PackSID(prm *[SidPrms]int16, out []byte) {
	var v uint
	for i, n := range sidBits {
		v = v<<n | uint(uint16(prm[i]))&(1<<n-1)
	}
	v <<= 1
	out[0] = byte(v >> 8)
	out[1] = byte(v)
}

// UnpackSID gets the parameters of a SID frame from its octets.
func UnpackSID(in []byte, prm *[SidPrms]int16) {
	v := (uint(in[0])<<8 | uint(in[1])) >> 1
	for i := SidPrms - 1; i >= 0; i-- {
		prm[i] = int16(v & (1<<sidBits[i] - 1))
		v >>= sidBits[i]
	}
}
