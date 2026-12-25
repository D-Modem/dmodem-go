// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package voice

// g726 is the state of one direction of G.726 at 32 kbit/s (G.721 of
// 1988): the adaptive quantizer and the predictor of two poles and six
// zeros (G.726 4.2), in the fixed point of the Recommendation. The
// samples are 16-bit linear, the 14 bits of the coder shifted up.
type g726 struct {
	yl       int32    // the slow scale factor (YL)
	yu       int16    // the fast scale factor (YU)
	dms, dml int16    // the short and long term means of F[I]
	ap       int16    // the speed control (AP)
	a        [2]int16 // the pole coefficients
	b        [6]int16 // the zero coefficients
	pk       [2]int16 // the signs of the last two DQ + SEZ
	// the last six quantized differences and two reconstructed
	// signals, in the floating format of G.726 (sign, 4 exponent bits,
	// 6 mantissa bits)
	dq [6]int16
	sr [2]int16
	td bool // a tone was found
}

// newG726 returns the state at the start.
func newG726() g726 {
	return g726{yl: 34816, yu: 544, dq: [6]int16{32, 32, 32, 32, 32, 32}, sr: [2]int16{32, 32}}
}

// The tables of G.726 at 32 kbit/s.
var (
	g726Power2 = [15]int{1, 2, 4, 8, 0x10, 0x20, 0x40, 0x80, 0x100, 0x200, 0x400, 0x800, 0x1000, 0x2000, 0x4000}
	g726Dqln   = [16]int{-2048, 4, 135, 213, 273, 323, 373, 425, 425, 373, 323, 273, 213, 135, 4, -2048}
	g726Wi     = [16]int{-12, 18, 41, 64, 112, 198, 355, 1122, 1122, 355, 198, 112, 64, 41, 18, -12}
	g726Fi     = [16]int{0, 0, 0, 0x200, 0x200, 0x200, 0x600, 0xE00, 0xE00, 0x600, 0x200, 0x200, 0x200, 0, 0, 0}
	g726Qtab   = [7]int{-124, 80, 178, 246, 300, 349, 400}
)

// quan returns the i of table[i-1] <= v < table[i].
func quan(v int, table []int) int {
	for i, t := range table {
		if v < t {
			return i
		}
	}
	return len(table)
}

// fmult returns the coefficient an times srn, a value of the floating
// format (FMULT).
func fmult(an, srn int) int {
	anmag := an
	if an <= 0 {
		anmag = -an & 0x1FFF
	}
	anexp := quan(anmag, g726Power2[:]) - 6
	anmant := 32
	switch {
	case anmag == 0:
	case anexp >= 0:
		anmant = anmag >> anexp
	default:
		anmant = anmag << -anexp
	}
	wanexp := anexp + (srn>>6)&0xF - 13
	wanmant := (anmant*(srn&0o77) + 0x30) >> 4
	var r int
	if wanexp >= 0 {
		r = (wanmant << wanexp) & 0x7FFF
	} else {
		r = wanmant >> -wanexp
	}
	if an^srn < 0 {
		return -r
	}
	return r
}

// toFloat returns the magnitude mag with the sign of neg in the
// floating format.
func toFloat(mag int, neg bool) int16 {
	e := quan(mag, g726Power2[:])
	f := e<<6 + (mag<<6)>>e
	if neg {
		f -= 0x400
	}
	return int16(f)
}

// signalFloat returns the signal v in the floating format.
func signalFloat(v int) int16 {
	switch {
	case v == 0:
		return 0x20
	case v <= -32768:
		return -0x3E0 // (0xFC20)
	}
	return toFloat(max(v, -v), v < 0)
}

// predict returns the part of the six zeros of the prediction (SEZI)
// and the whole prediction (SEI).
func (g *g726) predict() (sezi, sei int) {
	for i := range 6 {
		sezi += fmult(int(g.b[i]>>2), int(g.dq[i]))
	}
	return sezi, sezi + fmult(int(g.a[1]>>2), int(g.sr[1])) + fmult(int(g.a[0]>>2), int(g.sr[0]))
}

// step returns the scale factor of the quantizer (Y).
func (g *g726) step() int {
	if g.ap >= 256 {
		return int(g.yu)
	}
	y, al := int(g.yl>>6), int(g.ap>>2)
	switch dif := int(g.yu) - y; {
	case dif > 0:
		y += (dif * al) >> 6
	case dif < 0:
		y += (dif*al + 0x3F) >> 6
	}
	return y
}

// reconstruct returns the difference of code i (DQ, sign and magnitude:
// 0x8000 subtracted below zero).
func reconstruct(i, y int) int {
	sign := i & 8
	dql := g726Dqln[i] + y>>2
	if dql < 0 {
		if sign != 0 {
			return -0x8000
		}
		return 0
	}
	dex, dqt := (dql>>7)&15, 128+dql&127
	dq := (dqt << 7) >> (14 - dex)
	if sign != 0 {
		return dq - 0x8000
	}
	return dq
}

// update moves the state on after code i.
//
//   - y: its scale factor.
//   - dq: its difference.
//   - sr: the reconstructed signal.
//   - dqsez: DQ + SEZ.
func (g *g726) update(i, y, dq, sr, dqsez int) {
	pk0 := int16(0)
	if dqsez < 0 {
		pk0 = 1
	}
	mag := dq & 0x7FFF
	// a transition from a tone (TR)
	ylint, ylfrac := int(g.yl>>15), int(g.yl>>10)&0x1F
	thr1 := (32 + ylfrac) << ylint
	thr2 := thr1
	if ylint > 9 {
		thr2 = 31 << 10
	}
	tr := g.td && mag > (thr2+thr2>>1)>>1
	// the scale factors
	g.yu = int16(max(544, min(5120, y+((g726Wi[i]<<5)-y)>>5)))
	g.yl += int32(g.yu) + (-g.yl)>>6
	// the coefficients of the predictor
	a2p := 0
	if tr {
		g.a, g.b = [2]int16{}, [6]int16{}
	} else {
		pks1 := pk0 ^ g.pk[0]
		a2p = int(g.a[1]) - int(g.a[1]>>7)
		if dqsez != 0 {
			fa1 := -int(g.a[0])
			if pks1 != 0 {
				fa1 = int(g.a[0])
			}
			switch {
			case fa1 < -8191:
				a2p -= 0x100
			case fa1 > 8191:
				a2p += 0xFF
			default:
				a2p += fa1 >> 5
			}
			if pk0^g.pk[1] != 0 {
				switch {
				case a2p <= -12160:
					a2p = -12288
				case a2p >= 12416:
					a2p = 12288
				default:
					a2p -= 0x80
				}
			} else {
				switch {
				case a2p <= -12416:
					a2p = -12288
				case a2p >= 12160:
					a2p = 12288
				default:
					a2p += 0x80
				}
			}
		}
		g.a[1] = int16(a2p)
		a1 := int(g.a[0]) - int(g.a[0]>>8)
		if dqsez != 0 {
			if pks1 != 0 {
				a1 -= 192
			} else {
				a1 += 192
			}
		}
		a1ul := 15360 - a2p
		g.a[0] = int16(max(-a1ul, min(a1ul, a1)))
		for k := range g.b {
			c := int(g.b[k]) - int(g.b[k]>>8)
			if mag != 0 {
				if dq^int(g.dq[k]) >= 0 {
					c += 128
				} else {
					c -= 128
				}
			}
			g.b[k] = int16(c)
		}
	}
	// the delay lines
	copy(g.dq[1:], g.dq[:5])
	if mag == 0 {
		g.dq[0] = 0x20
		if dq < 0 {
			g.dq[0] = -0x3E0
		}
	} else {
		g.dq[0] = toFloat(mag, dq < 0)
	}
	g.sr[1], g.sr[0] = g.sr[0], signalFloat(sr)
	g.pk[1], g.pk[0] = g.pk[0], pk0
	// tones (TD), then the speed control
	g.td = !tr && a2p < -11776
	g.dms += int16((g726Fi[i] - int(g.dms)) >> 5)
	g.dml += int16(((g726Fi[i] << 2) - int(g.dml)) >> 7)
	d := int(g.dms)<<2 - int(g.dml)
	switch {
	case tr:
		g.ap = 256
	case y < 1536 || g.td || max(d, -d) >= int(g.dml>>3):
		g.ap += (0x200 - g.ap) >> 4
	default:
		g.ap += (-g.ap) >> 4
	}
}

// signal returns the reconstructed signal of the difference d and the
// prediction se.
func signal(d, se int) int {
	if d < 0 {
		return se - d&0x3FFF
	}
	return se + d
}

// decode returns the sample of code i and moves the state on.
func (g *g726) decode(i byte) int16 {
	i &= 0x0f
	sezi, sei := g.predict()
	sez, se := sezi>>1, sei>>1
	y := g.step()
	d := reconstruct(int(i), y)
	s := signal(d, se)
	g.update(int(i), y, d, s, s-se+sez)
	return sat16(int32(s << 2))
}

// encode returns the code of x and moves the state on as the decoder
// will.
func (g *g726) encode(x int16) byte {
	sl := int(x) >> 2
	sezi, sei := g.predict()
	sez, se := sezi>>1, sei>>1
	dif := sl - se
	y := g.step()
	// the quantizer (G.726 4.2.3): the log of |dif| against the table
	dqm := max(dif, -dif)
	e := quan(dqm>>1, g726Power2[:])
	mant := ((dqm << 7) >> e) & 0x7F
	k := quan(e<<7+mant-y>>2, g726Qtab[:])
	i := k
	switch {
	case dif < 0:
		i = 15 - k
	case k == 0:
		i = 15
	}
	d := reconstruct(i, y)
	s := signal(d, se)
	g.update(i, y, d, s, s+sez-se)
	return byte(i)
}
