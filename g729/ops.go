// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

// G.729 and its Annex A are bit exact. A decoder must give the same
// samples, and an encoder the same bits, as the fixed-point description
// of the Recommendation. That description uses a small set of
// saturating 16-bit and 32-bit operations (the "basic operators" of
// ITU-T and ETSI, also in the STL of G.191). This file has them, with
// the same results, the same saturation and the same overflow flag.
//
// The 32-bit additions, the multiplications and the left shifts set the
// flag when they saturate. Each 16-bit addition, subtraction and
// multiplication sets or clears it. The codec reads the flag in a small
// number of places. Each encoder and decoder has its own flag (fx), so
// that two calls can run at the same time.

const (
	max16 = 0x7fff
	min16 = -0x8000
	max32 = 0x7fffffff
	min32 = -0x80000000
)

// fx is the state of the basic operators: the overflow flag.
type fx struct {
	ovf bool
}

// sat16 returns v saturated to 16 bits, and sets the flag to tell
// whether it saturated.
func (o *fx) sat16(v int32) int16 {
	if v > max16 {
		o.ovf = true
		return max16
	}
	if v < min16 {
		o.ovf = true
		return min16
	}
	o.ovf = false
	return int16(v)
}

// add returns a + b, saturated.
func (o *fx) add(a, b int16) int16 { return o.sat16(int32(a) + int32(b)) }

// sub returns a - b, saturated.
func (o *fx) sub(a, b int16) int16 { return o.sat16(int32(a) - int32(b)) }

// absS returns |a|, with -32768 to 32767.
func absS(a int16) int16 {
	if a == min16 {
		return max16
	}
	if a < 0 {
		return -a
	}
	return a
}

// negate returns -a, with -32768 to 32767.
func negate(a int16) int16 {
	if a == min16 {
		return max16
	}
	return -a
}

// shl returns a << n, saturated. A negative n shifts right.
func (o *fx) shl(a, n int16) int16 {
	if n < 0 {
		return o.shr(a, -n)
	}
	s := n
	if s > 31 {
		s = 31
	}
	r := int32(int64(a) << uint(s))
	if (n > 15 && a != 0) || r != int32(int16(r)) {
		o.ovf = true
		if a > 0 {
			return max16
		}
		return min16
	}
	return int16(r)
}

// shr returns a >> n, arithmetic. A negative n shifts left.
func (o *fx) shr(a, n int16) int16 {
	if n < 0 {
		return o.shl(a, -n)
	}
	if n >= 15 {
		if a < 0 {
			return -1
		}
		return 0
	}
	return a >> uint(n)
}

// shrR returns a >> n, rounded.
func (o *fx) shrR(a, n int16) int16 {
	if n > 15 {
		return 0
	}
	r := o.shr(a, n)
	if n > 0 && a&(1<<uint(n-1)) != 0 {
		r++
	}
	return r
}

// mult returns a * b in Q15, truncated and saturated.
func (o *fx) mult(a, b int16) int16 { return o.sat16((int32(a) * int32(b)) >> 15) }

// multR returns a * b in Q15, rounded and saturated.
func (o *fx) multR(a, b int16) int16 {
	return o.sat16((int32(a)*int32(b) + 0x4000) >> 15)
}

// lMult returns 2 * a * b, saturated (only for -32768 * -32768).
func (o *fx) lMult(a, b int16) int32 {
	p := int32(a) * int32(b)
	if p == 0x40000000 {
		o.ovf = true
		return max32
	}
	return p * 2
}

// lAdd returns a + b, saturated.
func (o *fx) lAdd(a, b int32) int32 { return o.sat32(int64(a) + int64(b)) }

// sat32 returns v saturated to 32 bits, and sets the flag if it
// saturated.
func (o *fx) sat32(v int64) int32 {
	if v > max32 {
		o.ovf = true
		return max32
	}
	if v < min32 {
		o.ovf = true
		return min32
	}
	return int32(v)
}

// lSub returns a - b, saturated.
func (o *fx) lSub(a, b int32) int32 { return o.sat32(int64(a) - int64(b)) }

// lMac returns acc + 2 * a * b. It is lAdd(acc, lMult(a, b)) in one
// step, because it is the most frequent operation of the codec.
func (o *fx) lMac(acc int32, a, b int16) int32 {
	p := int32(a) * int32(b)
	if p == 0x40000000 {
		o.ovf = true
		return o.lAdd(acc, max32)
	}
	return o.sat32(int64(acc) + 2*int64(p))
}

// lMsu returns acc - 2 * a * b (see lMac).
func (o *fx) lMsu(acc int32, a, b int16) int32 {
	p := int32(a) * int32(b)
	if p == 0x40000000 {
		o.ovf = true
		return o.lSub(acc, max32)
	}
	return o.sat32(int64(acc) - 2*int64(p))
}

// lNegate returns -a, saturated.
func lNegate(a int32) int32 {
	if a == min32 {
		return max32
	}
	return -a
}

// lAbs returns |a|, saturated.
func lAbs(a int32) int32 {
	if a == min32 {
		return max32
	}
	if a < 0 {
		return -a
	}
	return a
}

// extractH returns the high 16 bits of a.
func extractH(a int32) int16 { return int16(a >> 16) }

// extractL returns the low 16 bits of a.
func extractL(a int32) int16 { return int16(a) }

// round returns the high 16 bits of a, rounded.
func (o *fx) round(a int32) int16 { return extractH(o.lAdd(a, 0x8000)) }

// lDepositH returns a << 16.
func lDepositH(a int16) int32 { return int32(uint32(uint16(a)) << 16) }

// lShl returns a << n, saturated. n <= 0 shifts right.
func (o *fx) lShl(a int32, n int16) int32 {
	if n <= 0 {
		return o.lShr(a, -n)
	}
	for ; n > 0; n-- {
		if a > 0x3fffffff {
			o.ovf = true
			return max32
		}
		if a < -0x40000000 {
			o.ovf = true
			return min32
		}
		a *= 2
	}
	return a
}

// lShr returns a >> n, arithmetic. A negative n shifts left.
func (o *fx) lShr(a int32, n int16) int32 {
	if n < 0 {
		return o.lShl(a, -n)
	}
	if n >= 31 {
		if a < 0 {
			return -1
		}
		return 0
	}
	return a >> uint(n)
}

// lShrR returns a >> n, rounded.
func (o *fx) lShrR(a int32, n int16) int32 {
	if n > 31 {
		return 0
	}
	r := o.lShr(a, n)
	if n > 0 && a&(int32(1)<<uint(n-1)) != 0 {
		r++
	}
	return r
}

// normS returns the left shifts that normalise a (0 for 0, 15 for -1).
func normS(a int16) int16 {
	if a == 0 {
		return 0
	}
	if a == -1 {
		return 15
	}
	if a < 0 {
		a = ^a
	}
	var n int16
	for ; a < 0x4000; n++ {
		a <<= 1
	}
	return n
}

// normL is normS for 32 bits.
func normL(a int32) int16 {
	if a == 0 {
		return 0
	}
	if a == -1 {
		return 31
	}
	if a < 0 {
		a = ^a
	}
	var n int16
	for ; a < 0x40000000; n++ {
		a <<= 1
	}
	return n
}

// divS returns a / b in Q15, for 0 <= a <= b and b > 0 (32767 when
// a == b).
func (o *fx) divS(a, b int16) int16 {
	if a <= 0 || b <= 0 || a > b {
		return 0
	}
	if a == b {
		return max16
	}
	num, den := int32(a), int32(b)
	var r int16
	for i := 0; i < 15; i++ {
		r <<= 1
		num <<= 1
		if num >= den {
			num -= den
			r = o.add(r, 1)
		}
	}
	return r
}

// lExtract splits a into two 16-bit halves: hi, and lo the next 15 bits
// (a = hi << 16 + lo << 1).
func (o *fx) lExtract(a int32) (hi, lo int16) {
	hi = extractH(a)
	lo = extractL(o.lMsu(o.lShr(a, 1), hi, 16384))
	return hi, lo
}

// lComp joins the halves of lExtract.
func (o *fx) lComp(hi, lo int16) int32 { return o.lMac(lDepositH(hi), lo, 1) }

// mpy32 returns the product of two numbers in the halves of lExtract.
func (o *fx) mpy32(hi1, lo1, hi2, lo2 int16) int32 {
	r := o.lMult(hi1, hi2)
	r = o.lMac(r, o.mult(hi1, lo2), 1)
	return o.lMac(r, o.mult(lo1, hi2), 1)
}

// mpy32x16 returns the product of a number in halves and a 16-bit one.
func (o *fx) mpy32x16(hi, lo, n int16) int32 {
	return o.lMac(o.lMult(hi, n), o.mult(lo, n), 1)
}

// div32 returns num / den in Q31, with den in halves and num < den. It
// finds 1/den by the Newton method, then multiplies num by it.
func (o *fx) div32(num int32, denHi, denLo int16) int32 {
	approx := o.divS(0x3fff, denHi)
	t := o.mpy32x16(denHi, denLo, approx)
	t = o.lSub(max32, t)
	hi, lo := o.lExtract(t)
	t = o.mpy32x16(hi, lo, approx)
	hi, lo = o.lExtract(t)
	nHi, nLo := o.lExtract(num)
	t = o.mpy32(nHi, nLo, hi, lo)
	return o.lShl(t, 2)
}

// pow2 returns 2 ^ (exponent.fraction), with the fraction in Q15. It
// interpolates tabpow.
func (o *fx) pow2(exponent, fraction int16) int32 {
	x := o.lMult(fraction, 32)
	i := extractH(x)
	x = o.lShr(x, 1)
	a := extractL(x) & 0x7fff
	x = lDepositH(tabpow[i])
	tmp := o.sub(tabpow[i], tabpow[i+1])
	x = o.lMsu(x, tmp, a)
	return o.lShrR(x, o.sub(30, exponent))
}

// log2 returns log2(x): its integer part and its fraction (Q15). It
// interpolates tablog, and gives 0 for x <= 0.
func (o *fx) log2(x int32) (exponent, fraction int16) {
	if x <= 0 {
		return 0, 0
	}
	e := normL(x)
	x = o.lShl(x, e)
	exponent = o.sub(30, e)
	x = o.lShr(x, 9)
	i := extractH(x)
	x = o.lShr(x, 1)
	a := extractL(x) & 0x7fff
	i = o.sub(i, 32)
	y := lDepositH(tablog[i])
	tmp := o.sub(tablog[i], tablog[i+1])
	y = o.lMsu(y, tmp, a)
	return exponent, extractH(y)
}

// invSqrt returns 1 / sqrt(x) in Q30. It interpolates tabsqr.
func (o *fx) invSqrt(x int32) int32 {
	if x <= 0 {
		return 0x3fffffff
	}
	e := normL(x)
	x = o.lShl(x, e)
	e = o.sub(30, e)
	if e&1 == 0 {
		x = o.lShr(x, 1)
	}
	e = o.shr(e, 1)
	e = o.add(e, 1)
	x = o.lShr(x, 9)
	i := extractH(x)
	x = o.lShr(x, 1)
	a := extractL(x) & 0x7fff
	i = o.sub(i, 16)
	y := lDepositH(tabsqr[i])
	tmp := o.sub(tabsqr[i], tabsqr[i+1])
	y = o.lMsu(y, tmp, a)
	return o.lShr(y, e)
}
