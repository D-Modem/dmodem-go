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
