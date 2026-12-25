// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package rs is a Reed-Solomon code over GF(2^8): the field of x^8 +
// x^4 + x^3 + x^2 + 1 and the generator prod (x - a^i), i = 0 .. 2t - 1,
// of G.975's RS(255,239), shortened to n octets (the inner code of
// V.cvm, Annex C), as dsp/rs.cpp of the C++ modem.
//
// A codeword is its k information octets, then its n - k check octets;
// the first octet is the coefficient of the highest order. The decoder
// corrects v errors and e erasures where 2v + e <= n - k.
package rs

import "errors"

// The limits of the code.
const (
	MaxN     = 255
	MaxCheck = 254
)

// ErrParams tells that n and k do not make a code.
var ErrParams = errors.New("rs: bad n or k")

// Code is one Reed-Solomon code.
type Code struct {
	n, k, nc int // nc check octets, 2t
	gen      [MaxCheck + 1]byte
	exp      [512]byte
	log      [256]int
}

// New makes the code of n octets a codeword, k of them information.
func New(n, k int) (*Code, error) {
	if n < 2 || n > MaxN || k < 1 || k >= n || n-k > MaxCheck {
		return nil, ErrParams
	}
	c := &Code{n: n, k: k, nc: n - k}
	// the field: a the root of x^8 + x^4 + x^3 + x^2 + 1 (0x11d)
	x := 1
	for i := range 255 {
		c.exp[i], c.exp[i+255] = byte(x), byte(x)
		c.log[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	c.exp[510], c.exp[511] = c.exp[0], c.exp[0]
	c.log[0] = -1
	// g(x) = prod (x + a^i), i = 0 .. nc - 1, gen[0] the x^nc term
	c.gen[0] = 1
	for i := range c.nc {
		c.gen[i+1] = 0
		for j := i + 1; j > 0; j-- {
			c.gen[j] ^= c.mul(c.gen[j-1], c.exp[i])
		}
	}
	return c, nil
}

// N returns the octets of a codeword.
func (c *Code) N() int { return c.n }

// K returns the information octets of a codeword.
func (c *Code) K() int { return c.k }

// mul returns a times b in the field.
func (c *Code) mul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return c.exp[c.log[a]+c.log[b]]
}

// Encode writes the codeword of the k octets msg into cw (n octets; cw
// may start at msg).
func (c *Code) Encode(msg, cw []byte) {
	var p [MaxCheck]byte
	for i := range c.k {
		fb := msg[i] ^ p[0]
		for j := 0; j < c.nc-1; j++ {
			p[j] = p[j+1] ^ c.mul(fb, c.gen[j+1])
		}
		p[c.nc-1] = c.mul(fb, c.gen[c.nc])
	}
	copy(cw, msg[:c.k])
	copy(cw[c.k:], p[:c.nc])
}

// syndromes computes S_j = r(a^j) of cw; r's coefficient of x^(n-1-i)
// is cw[i]. It returns false when all are 0.
func (c *Code) syndromes(cw []byte, s *[MaxCheck]byte) bool {
	any := false
	for j := range c.nc {
		v := byte(0)
		for i := range c.n {
			v = c.mul(v, c.exp[j]) ^ cw[i]
		}
		s[j] = v
		any = any || v != 0
	}
	return any
}

// Decode corrects the codeword cw in place. It returns the octets
// corrected, or -1 if it could not be (cw is then as it came).
//
//   - cw: the n octets.
//   - erased: for each octet, not 0 if it is known to be unreliable;
//     nil for none.
func (c *Code) Decode(cw []byte, erased []byte) int {
	n, nc := c.n, c.nc
	var s [MaxCheck]byte
	if !c.syndromes(cw, &s) {
		return 0
	}
	// the locator of the erasures: prod (1 + X x), X = a^(n-1-i)
	var lam, b, t [MaxCheck + 1]byte
	lam[0] = 1
	ne := 0
	for i := 0; erased != nil && i < n; i++ {
		if erased[i] == 0 {
			continue
		}
		if ne++; ne > nc {
			return -1
		}
		x := c.exp[n-1-i]
		for j := ne; j > 0; j-- {
			lam[j] ^= c.mul(lam[j-1], x)
		}
	}
	b = lam
	l := ne
	shift := func() {
		copy(b[1:nc+1], b[:nc])
		b[0] = 0
	}
	for r := ne; r < nc; r++ {
		d := byte(0)
		for i := 0; i <= r && i <= nc; i++ {
			d ^= c.mul(lam[i], s[r-i])
		}
		if d == 0 {
			shift()
			continue
		}
		t[0] = lam[0]
		for i := 1; i <= nc; i++ {
			t[i] = lam[i] ^ c.mul(d, b[i-1])
		}
		if 2*l <= r+ne {
			l = r + 1 + ne - l
			inv := c.exp[255-c.log[d]]
			for i := 0; i <= nc; i++ {
				b[i] = c.mul(lam[i], inv)
			}
		} else {
			shift()
		}
		lam = t
	}
	deg := 0
	for i := 0; i <= nc; i++ {
		if lam[i] != 0 {
			deg = i
		}
	}
	// the roots: a^-p for the error at the coefficient of x^p
	var pos [MaxCheck]int
	nr := 0
	for p := 0; p < n && nr <= deg; p++ {
		v := byte(0)
		xi := (255 - p) % 255 // the log of a^-p
		for i := deg; i >= 0; i-- {
			w := byte(0)
			if v != 0 {
				w = c.exp[c.log[v]+xi]
			}
			v = lam[i] ^ w
		}
		if v == 0 {
			if nr == MaxCheck {
				return -1
			}
			pos[nr] = p
			nr++
		}
	}
	if nr != deg {
		return -1
	}
	// Omega = S Lambda mod x^nc; the values X Omega(1/X) / Lambda'(1/X)
	var om [MaxCheck]byte
	for i := range nc {
		v := byte(0)
		for j := 0; j <= i && j <= deg; j++ {
			v ^= c.mul(lam[j], s[i-j])
		}
		om[i] = v
	}
	var save [MaxN]byte
	copy(save[:], cw[:n])
	fixed := 0
	for k := range nr {
		p := pos[k]
		xi := (255 - p) % 255
		var o, dl byte
		for i := nc - 1; i >= 0; i-- {
			w := byte(0)
			if o != 0 {
				w = c.exp[c.log[o]+xi]
			}
			o = om[i] ^ w
		}
		// Lambda'(x) = the odd terms, lambda_i x^(i-1)
		for i := 1; i <= deg; i += 2 {
			if lam[i] != 0 {
				dl ^= c.exp[(c.log[lam[i]]+xi*(i-1))%255]
			}
		}
		if dl == 0 {
			copy(cw[:n], save[:n])
			return -1
		}
		if o != 0 {
			e := c.exp[(c.log[o]+p+255-c.log[dl])%255]
			if e != 0 {
				cw[n-1-p] ^= e
				fixed++
			}
		}
	}
	// a decoding that the syndromes do not confirm is a failure
	if c.syndromes(cw, &s) {
		copy(cw[:n], save[:n])
		return -1
	}
	return fixed
}
