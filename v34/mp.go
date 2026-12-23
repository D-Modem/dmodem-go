// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import "errors"

// Frames kept as bits: one bit a byte, in time order. MP style frames
// (V.34's MP, V.90's Ja and CP, V.92's CPt, CPu, CPus and SUVu) begin
// with a sync of 17 ones, then their 16 bit fields, each after a start
// bit: 17 bit blocks from bit 17 on, a field at bit 18 + 17 k. Their CRC
// covers the fields and follows them, most significant bit first.

// putBits appends the nbits low bits of val to b, least significant
// first.
func putBits(b []byte, val uint32, nbits int) []byte {
	for i := 0; i < nbits; i++ {
		b = append(b, byte(val>>i)&1)
	}
	return b
}

// putBitsMSB appends the nbits low bits of val to b, most significant
// first (a CRC).
func putBitsMSB(b []byte, val uint32, nbits int) []byte {
	for i := nbits - 1; i >= 0; i-- {
		b = append(b, byte(val>>i)&1)
	}
	return b
}

// Field returns the nbits wide field of b at bit first, least
// significant bit first.
func Field(b []byte, first, nbits int) int {
	v := 0
	for i := nbits - 1; i >= 0; i-- {
		v = v<<1 | int(b[first+i]&1)
	}
	return v
}

// CRCBits runs the CRC-16 of V.34's INFO and MP sequences (x^16 + x^12
// + x^5 + 1, 10.1.2.3.2/V.34) over the bits b, from the register crc
// (0xFFFF to start). It returns the new register.
func CRCBits(b []byte, crc uint32) uint32 {
	for _, bit := range b {
		top := (crc >> 15) & 1
		crc = (crc << 1) & 0xFFFF
		if top^uint32(bit&1) != 0 {
			crc ^= 0x1021
		}
	}
	return crc
}

// frameCRC returns the CRC of an MP style frame's fields before bit end
// (where the CRC goes): the 16 bits after each start bit.
func frameCRC(b []byte, end int) uint32 {
	crc := uint32(0xFFFF)
	for i := 18; i < end-1; i += 17 {
		crc = CRCBits(b[i:i+16], crc)
	}
	return crc
}

// frameCRCOK tells whether the frame's CRC at bit at is right.
func frameCRCOK(b []byte, at int) bool {
	if len(b) < at+16 {
		return false
	}
	crc := frameCRC(b, at)
	for i := 0; i < 16; i++ {
		if uint32(b[at+i]) != (crc>>(15-i))&1 {
			return false
		}
	}
	return true
}

// ErrCRC tells that a frame has a bad CRC.
var ErrCRC = errors.New("v34: bad CRC")

// MP holds the contents of an MP sequence (10.1.3.12/V.34).
type MP struct {
	Type      int // 0, or 1 with the precoding coefficients
	RateCA    int // maximum data rate, caller to answerer, n * 2400
	RateAC    int // maximum data rate, answerer to caller
	Aux       int
	Trellis   int // 0: 16 states, 1: 32, 2: 64
	Nonlinear int
	Expanded  int // expanded shaping
	Ack       int
	RateMask  int // bit 0: 2400 .. bit 13: 33600
	Asym      int // asymmetric rates
	// VFC is bit 34 (reserved in V.34): V.FC's data mode, D-Modem's
	// own.
	VFC int
	H   [6]int // precoding coefficients (type 1)
}

// Build returns the bits of the MP frame (type 0: 88 bits, type 1:
// 188), in time order: frame sync, start bits, CRC and fill bits
// included.
func (m *MP) Build() []byte {
	n := 88
	if m.Type != 0 {
		n = 188
	}
	b := make([]byte, 0, n)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(m.Type), 1)
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(m.RateCA), 4)
	b = putBits(b, uint32(m.RateAC), 4)
	b = putBits(b, uint32(m.Aux), 1)
	b = putBits(b, uint32(m.Trellis), 2)
	b = putBits(b, uint32(m.Nonlinear), 1)
	b = putBits(b, uint32(m.Expanded), 1)
	b = putBits(b, uint32(m.Ack), 1)
	b = putBits(b, uint32(m.VFC), 1)
	b = putBits(b, uint32(m.RateMask), 15)
	b = putBits(b, uint32(m.Asym), 1)
	if m.Type != 0 {
		for _, h := range m.H {
			b = putBits(b, 0, 1)
			b = putBits(b, uint32(h), 16)
		}
	}
	b = putBits(b, 0, 1)
	b = putBits(b, 0, 16)
	b = putBits(b, 0, 1)
	b = putBitsMSB(b, frameCRC(b, len(b)), 16)
	for len(b) < n {
		b = append(b, 0)
	}
	return b
}

// Parse sets the fields from the bits b of an MP frame (88 or 188
// bits), from its frame sync on. On a bad CRC it returns ErrCRC and
// leaves the fields as they were.
func (m *MP) Parse(b []byte) error {
	at := 69
	if len(b) == 188 {
		at = 171
	}
	if !frameCRCOK(b, at) {
		return ErrCRC
	}
	m.Type = int(b[18])
	m.RateCA = Field(b, 20, 4)
	m.RateAC = Field(b, 24, 4)
	m.Aux = int(b[28])
	m.Trellis = Field(b, 29, 2)
	m.Nonlinear = int(b[31])
	m.Expanded = int(b[32])
	m.Ack = int(b[33])
	m.VFC = int(b[34])
	m.RateMask = Field(b, 35, 14)
	m.Asym = int(b[50])
	for i := range m.H {
		m.H[i] = 0
		if m.Type != 0 {
			m.H[i] = int(int16(Field(b, 52+17*i, 16)))
		}
	}
	return nil
}
