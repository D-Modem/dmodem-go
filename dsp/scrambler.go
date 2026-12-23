// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dsp

// V22Scrambler is the self-synchronizing scrambler of V.22 and V.22bis
// (polynomial 1 + x^-14 + x^-17). After 64 ones in a row on the line,
// both sides invert the next bit, as the Recommendation requires.
type V22Scrambler struct {
	reg  uint32
	ones int
}

// Scramble takes one data bit (0 or 1) and returns the line bit.
func (s *V22Scrambler) Scramble(bit int) int {
	out := (bit ^ int(s.reg>>13) ^ int(s.reg>>16)) & 1
	if s.ones >= 64 {
		out ^= 1
		s.ones = 0
	}
	if out != 0 {
		s.ones++
	} else {
		s.ones = 0
	}
	s.reg = s.reg<<1 | uint32(out)
	return out
}

// Descramble takes one line bit and returns the data bit.
func (s *V22Scrambler) Descramble(bit int) int {
	out := (bit ^ int(s.reg>>13) ^ int(s.reg>>16)) & 1
	if s.ones >= 64 {
		out ^= 1
		s.ones = 0
	}
	if bit&1 != 0 {
		s.ones++
	} else {
		s.ones = 0
	}
	s.reg = s.reg<<1 | uint32(bit&1)
	return out
}

// The taps of the scrambler 1 + x^-tap + x^-23: V.32's caller uses the
// GPC, its answerer the GPA (7.2/V.34 names them).
const (
	ScrGPC = 18
	ScrGPA = 5
)

// Scramble sends one data bit through the self-synchronizing scrambler
// 1 + x^-tap + x^-23 of V.32, V.17, V.29 and V.34. It returns the line
// bit.
//
//   - reg: the register of the last line bits, newest in bit 0.
//   - tap: ScrGPC or ScrGPA.
//   - bit: the data bit; only bit 0 is used.
func Scramble(reg *uint32, tap, bit int) int {
	out := (bit ^ int(*reg>>(tap-1)) ^ int(*reg>>22)) & 1
	*reg = *reg<<1 | uint32(out)
	return out
}

// Descramble is the inverse of Scramble: one line bit in, the data bit
// out.
func Descramble(reg *uint32, tap, bit int) int {
	out := (bit ^ int(*reg>>(tap-1)) ^ int(*reg>>22)) & 1
	*reg = *reg<<1 | uint32(bit&1)
	return out
}
