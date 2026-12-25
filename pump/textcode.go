// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import "math"

// The character codes and the signals of the text telephones (V.18):
// the 5-bit code (Annex A), the DTMF code (Annex B), and the bits of
// CI, TXP and XCI (clause 3).

// The 5-bit code (ITA2, and the figures of V.18: Table A.1/V.18): the
// character of each code in letters and in figures, 0 for none. In the
// code of V.18, 00000 is a backspace in both shifts (baudotChar).
const (
	baudotFigs  = 0x1B
	baudotLtrs  = 0x1F
	baudotSpace = 0x04
)

var baudotLtrsTab = [32]byte{
	0, 'E', '\n', 'A', ' ', 'S', 'I', 'U',
	'\r', 'D', 'R', 'J', 'N', 'F', 'C', 'K',
	'T', 'Z', 'L', 'W', 'H', 'Y', 'P', 'Q',
	'O', 'B', 'G', 0, 'M', 'X', 'V', 0,
}

var ita2Figs = [32]byte{
	0, '3', '\n', '-', ' ', '\'', '8', '7',
	'\r', 0x05, '4', 0x07, ',', '!', ':', '(',
	'5', '+', ')', '2', '#', '6', '0', '1',
	'9', '?', '&', 0, '.', '/', '=', 0,
}

var usttyFigs = [32]byte{
	0, '3', '\n', '-', ' ', 0, '8', '7',
	'\r', '$', '4', '\'', ',', '!', ':', '(',
	'5', '"', ')', '2', '=', '6', '0', '1',
	'9', '?', '+', 0, '.', '/', ';', 0,
}

// baudotStandin returns the character that the 5-bit code of V.18
// sends for c, which the code does not have (Table A.2/V.18); c itself
// for the others.
func baudotStandin(c byte) byte {
	switch c {
	case '#':
		return '$'
	case '%', '\\':
		return '/'
	case '&':
		return '+'
	case '*':
		return '.'
	case '@':
		return 'X'
	case '[', '<', '{':
		return '('
	case ']', '>', '}':
		return ')'
	case '^':
		return '\''
	case '|':
		return '!'
	case '\t', '_', '~', 0x1F:
		return ' '
	case 0x0B, 0x0C, 0x1C, 0x1D, 0x1E:
		return '\n'
	case 0x1A:
		return '?'
	}
	return c
}

// baudotCode returns the 5-bit code of c and the shift that it needs
// (0 letters, 1 figures, -1 either). It returns code -1 for a character
// that the code does not have, after its stand-in (Table A.2/V.18).
//
//   - c: the character.
//   - ita2: the figures of ITA2, else those of the US TTY.
func baudotCode(c byte, ita2 bool) (code, shift int) {
	figs := &usttyFigs
	if ita2 {
		figs = &ita2Figs
	}
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	for range 2 {
		switch {
		case c == ' ':
			return baudotSpace, -1
		case c == '\r':
			return 0x08, -1
		case c == '\n':
			return 0x02, -1
		case c == '\b' && !ita2:
			// The backspace of V.18, in the two shifts.
			return 0x00, -1
		case c == 0:
			return -1, -1
		}
		for i := range 32 {
			if baudotLtrsTab[i] == c {
				return i, 0
			}
			if figs[i] == c {
				return i, 1
			}
		}
		c = baudotStandin(c)
	}
	return -1, -1
}

// baudotChar returns the character of a 5-bit code in the shift of the
// receiver, which a shift code (and on a US TTY a space) changes; 0 for
// none.
//
//   - code: the code.
//   - shift: the shift of the receiver (0 letters, 1 figures).
//   - ita2: the figures of ITA2, else those of the US TTY.
func baudotChar(code int, shift *int, ita2 bool) byte {
	code &= 0x1F
	if code == baudotLtrs || code == baudotFigs {
		*shift = 0
		if code == baudotFigs {
			*shift = 1
		}
		return 0
	}
	if code == 0 && !ita2 {
		return '\b'
	}
	c := baudotLtrsTab[code]
	if *shift != 0 {
		c = usttyFigs[code]
		if ita2 {
			c = ita2Figs[code]
		}
	}
	// The US TTY goes back to letters on a space.
	if code == baudotSpace && !ita2 {
		*shift = 0
	}
	return c
}

// dtmfCodes is the code of the DTMF mode (Table B.1/V.18): a character
// is up to three of * and # and then a digit. The national letters (#*1
// to #*6) are not here: the characters of the DTE are ASCII.
var dtmfCodes = []struct {
	seq string
	c   byte
}{
	{"1", 'b'}, {"2", 'e'}, {"3", 'h'}, {"4", 'k'},
	{"5", 'n'}, {"6", 'q'}, {"7", 't'}, {"8", 'w'},
	{"9", 'z'}, {"0", ' '},
	{"*1", 'a'}, {"*2", 'd'}, {"*3", 'g'}, {"*4", 'j'},
	{"*5", 'm'}, {"*6", 'p'}, {"*7", 's'}, {"*8", 'v'},
	{"*9", 'y'}, {"*0", '\b'},
	{"#1", 'c'}, {"#2", 'f'}, {"#3", 'i'}, {"#4", 'l'},
	{"#5", 'o'}, {"#6", 'r'}, {"#7", 'u'}, {"#8", 'x'},
	{"#9", '.'}, {"#0", '?'},
	{"*#1", '1'}, {"*#2", '2'}, {"*#3", '3'}, {"*#4", '4'},
	{"*#5", '5'}, {"*#6", '6'}, {"*#7", '7'}, {"*#8", '8'},
	{"*#9", '9'}, {"*#0", '0'},
	{"**1", '+'}, {"**2", '-'}, {"**3", '='}, {"**4", ':'},
	{"**5", '%'}, {"**6", '('}, {"**7", ')'}, {"**8", ','},
	{"**9", '\n'},
	{"##*1", 'A'}, {"##*2", 'D'}, {"##*3", 'G'}, {"##*4", 'J'},
	{"##*5", 'M'}, {"##*6", 'P'}, {"##*7", 'S'}, {"##*8", 'V'},
	{"##*9", 'Y'},
	{"##1", 'B'}, {"##2", 'E'}, {"##3", 'H'}, {"##4", 'K'},
	{"##5", 'N'}, {"##6", 'Q'}, {"##7", 'T'}, {"##8", 'W'},
	{"##9", 'Z'}, {"##0", ' '},
	{"###1", 'C'}, {"###2", 'F'}, {"###3", 'I'}, {"###4", 'L'},
	{"###5", 'O'}, {"###6", 'R'}, {"###7", 'U'}, {"###8", 'X'},
	{"###9", ';'}, {"###0", '!'},
}

// dtmfSeq returns the DTMF digits of c (Table B.2/V.18: a character
// that the code does not have as its stand-in), "" for a character that
// it drops (CR among them: a new line is LF alone).
func dtmfSeq(c byte) string {
	switch c {
	case '\t', '_', '~', 0x1F:
		c = ' '
	case 0x0B, 0x0C, 0x1C, 0x1D, 0x1E:
		c = '\n'
	case 0x1A:
		c = '?'
	case 0x7F:
		c = '\b'
	case '@':
		c = 'X'
	case '&':
		c = '+'
	case '*':
		c = '.'
	case '<':
		c = '('
	case '>':
		c = ')'
	}
	for _, d := range dtmfCodes {
		if d.c == c {
			return d.seq
		}
	}
	return ""
}

// dtmfChar returns the character of the DTMF digits seq, 0 for none.
func dtmfChar(seq string) byte {
	for _, d := range dtmfCodes {
		if d.seq == seq {
			return d.c
		}
	}
	return 0
}

// The signals of V.18 (clause 3/V.18): CI (that of V.8, coded for a
// text telephone: ten ones, the sync 0000000001, the call function
// octet 0x41) and TXP (ten ones and "TXP" in 7 bits with even parity),
// at 300 bit/s in a V.21 channel; XCI, the 1300 Hz mark of V.23 with
// markers of two octets of ones.
const (
	v8CallfText = 0x41
	ciBits      = 30
	txpBits     = 40
	// XCI: 400 ms of mark, a marker, 800 ms of mark (three times), a
	// marker, 100 ms of mark, at 1200 bit/s.
	xciMarkerBits = 20
	xciBits       = 480 + 3*960 + 120 + 4*xciMarkerBits
)

// evenParity returns the 7 bits of c with its even parity bit.
func evenParity(c int) int {
	c &= 0x7F
	ones := 0
	for v := c; v != 0; v >>= 1 {
		ones += v & 1
	}
	return c | (ones&1)<<7
}

// ciBit returns bit i of a CI sequence.
func ciBit(i int) int {
	switch {
	case i < 10:
		return 1 // ten ones
	case i < 20:
		return b2i(i == 19) // the sync
	case i == 20:
		return 0 // the start bit of the octet
	case i == 29:
		return 1 // its stop bit
	}
	return v8CallfText >> (i - 21) & 1
}

// txpBit returns bit i of a TXP sequence.
func txpBit(i int) int {
	if i < 10 {
		return 1
	}
	i -= 10
	switch k := i % 10; k {
	case 0:
		return 0
	case 9:
		return 1
	default:
		return evenParity(int("TXP"[i/10])) >> (k - 1) & 1
	}
}

// xciBit returns bit i of XCI: the start bits of a marker are its only
// spaces.
func xciBit(i int) int {
	marks := [5]int{480, 960, 960, 960, 120}
	for k, m := range marks {
		if i < m {
			return 1
		}
		i -= m
		if k == 4 {
			break
		}
		if i < xciMarkerBits {
			return b2i(i%10 != 0)
		}
		i -= xciMarkerBits
	}
	return 1
}

// b2i returns 1 for true, 0 for false.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// bitUart is an asynchronous character receiver on the bits of a
// demodulator: a start bit, 8 bits, a stop bit. Its zero value is idle.
type bitUart struct {
	at int // 0 idle, 1 to 8 the next data bit, 9 the stop bit
	v  int
}

// put takes a bit. It returns the 8 bits of a character when its stop
// bit is good, else -1.
func (u *bitUart) put(b int) int {
	switch {
	case u.at == 0:
		if b == 0 {
			u.at, u.v = 1, 0
		}
		return -1
	case u.at <= 8:
		u.v |= (b & 1) << (u.at - 1)
		u.at++
		return -1
	}
	u.at = 0
	if b != 0 {
		return u.v
	}
	return -1
}

// rateFind finds the 5-bit rate of the remote's characters (5.1.8,
// 5.2.5/V.18): the edges of the last character after its start edge,
// against the bit lengths of the two rates.
type rateFind struct {
	len   [2]float64 // samples a bit at each rate
	err   [2]float64 // the squared distances of the edges from the bit edges, in bits
	edges int
	t, t0 int
	in    bool // in a character
	prev  int
}

// init sets the two rates.
//
//   - r0, r1: the rates in bit/s.
//   - rate: the sample rate.
func (r *rateFind) init(r0, r1 float64, rate int) {
	*r = rateFind{len: [2]float64{float64(rate) / r0, float64(rate) / r1}, prev: 1}
}

// run takes a decision dec (1: mark) while on (the carrier is there).
func (r *rateFind) run(dec int, on bool) {
	r.t++
	if !on {
		r.in, r.prev = false, 1
		return
	}
	if !r.in {
		if r.prev != 0 && dec == 0 {
			r.in, r.t0, r.err, r.edges = true, r.t, [2]float64{}, 0
		}
	} else if dec != r.prev {
		for k := range 2 {
			q := float64(r.t-r.t0) / r.len[k]
			e := q - math.Floor(q+0.5)
			r.err[k] += e * e
		}
		r.edges++
	}
	// A character is 7.5 bits, its stop bits the last 1.5.
	if r.in && float64(r.t-r.t0) > 7*max(r.len[0], r.len[1]) {
		r.in = false
	}
	r.prev = dec
}

// best returns the rate that fits best: 1 if the second (its edges
// within about 0.15 bit of the bit edges), else 0.
func (r *rateFind) best() int {
	return b2i(r.edges > 0 && r.err[1] < r.err[0] && r.err[1] < 0.025*float64(r.edges))
}
