// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t42

import "math"

// The colour spaces of T.42.
const (
	CIELAB = 0 // 6.2.1, for hard copy
	YCC    = 1 // 6.2.2, ITU-YCC (sYCC), for soft copy
)

// The illuminant codes of T.4 E.6.7 (G3FAX2), their four octets as a
// number.
const (
	D50 = 0x00443530
	D65 = 0x00443635
	D75 = 0x00443735
	SA  = 0x00005341
	SC  = 0x00005343
	F2  = 0x00004632
	F7  = 0x00004637
	F11 = 0x00463131
)

// CT returns the illuminant code of a colour temperature ("CT").
func CT(kelvin int) uint32 { return 0x43540000 | uint32(kelvin)&0xffff }

// Gamut is a CIELAB gamut as T.4 E.6.6 (G3FAX1) gives it: for L*, a*
// and b* the offset of the zero point (in the 8 most significant bits
// of a sample) and the span of the range.
type Gamut struct {
	Offset, Range [3]int
}

// DefaultGamut returns the gamut of T.42 6.2.1.3.
func DefaultGamut() Gamut { return Gamut{[3]int{0, 128, 96}, [3]int{100, 170, 200}} }

// Colour tells what the samples of an image mean: the colour space, the
// bits of a sample, and (CIELAB only) the gamut and the illuminant.
type Colour struct {
	Space      int
	Bits       int // 8 or 12 in JPEG; 1 to 16 in the conversions
	Gamut      Gamut
	Illuminant uint32
}

// DefaultColour returns 8-bit CIELAB of the default gamut, D50.
func DefaultColour() Colour { return Colour{CIELAB, 8, DefaultGamut(), D50} }

// mat3 is a 3x3 matrix.
type mat3 [3][3]float64

// invert returns the inverse of a (by its cofactors).
func (a *mat3) invert() (r mat3) {
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) -
		a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) +
		a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	for i := range 3 {
		for j := range 3 {
			i1, i2 := (j+1)%3, (j+2)%3
			j1, j2 := (i+1)%3, (i+2)%3
			r[i][j] = (a[i1][j1]*a[i2][j2] - a[i1][j2]*a[i2][j1]) / det
		}
	}
	return
}

// mul returns the product a b.
func (a *mat3) mul(b *mat3) (r mat3) {
	for i := range 3 {
		for j := range 3 {
			r[i][j] = a[i][0]*b[0][j] + a[i][1]*b[1][j] + a[i][2]*b[2][j]
		}
	}
	return
}

// apply returns m v.
func (m *mat3) apply(v [3]float64) (r [3]float64) {
	for i := range 3 {
		r[i] = m[i][0]*v[0] + m[i][1]*v[1] + m[i][2]*v[2]
	}
	return
}

// The colour tables: the transfer function of sRGB, and the matrices
// between linear sRGB and XYZ for D50 (Bradford adapted).
var (
	lin      [256]float32
	d50M     = mat3{{0.4360747, 0.3850649, 0.1430804}, {0.2225045, 0.7168786, 0.0606169}, {0.0139322, 0.0971045, 0.7141733}}
	d50Mi    = d50M.invert()
	bradM    = mat3{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	srgbM    = mat3{{0.4124564, 0.3575761, 0.1804375}, {0.2126729, 0.7151522, 0.0721750}, {0.0193339, 0.1191920, 0.9503041}}
	yccM     = mat3{{0.2990, 0.5870, 0.1140}, {-0.1687, -0.3313, 0.5000}, {0.5000, -0.4187, -0.0813}}
	d50White = [3]float64{0.96422, 1.0, 0.82521} // T.4 E.6.4
	d65White = [3]float64{0.9504700, 1.0, 1.0888300}
)

func init() {
	for i := range lin {
		c := float64(i) / 255
		if c <= 0.04045 {
			lin[i] = float32(c / 12.92)
		} else {
			lin[i] = float32(math.Pow((c+0.055)/1.055, 2.4))
		}
	}
}

// labF is f() of CIELAB.
func labF(t float64) float64 {
	const e = 6.0 / 29
	if t > e*e*e {
		return math.Cbrt(t)
	}
	return t/(3*e*e) + 4.0/29
}

// labFInv is f() of CIELAB inverted.
func labFInv(t float64) float64 {
	const e = 6.0 / 29
	if t > e {
		return t * t * t
	}
	return 3 * e * e * (t - 4.0/29)
}

// srgb returns a linear value as an sRGB octet.
func srgb(v float64) byte {
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return octet(v * 255)
}

// octet returns a value rounded and limited to an octet.
func octet(v float64) byte { return byte(clamp(roundInt(v), 0, 255)) }

// fromLab returns XYZ for CIELAB.
//
//   - v: L*, a*, b*.
//   - w: the white point.
func fromLab(v, w [3]float64) [3]float64 {
	fy := (v[0] + 16) / 116
	fx, fz := fy+v[1]/500, fy-v[2]/200
	return [3]float64{w[0] * labFInv(fx), w[1] * labFInv(fy), w[2] * labFInv(fz)}
}

// toLab returns CIELAB for XYZ.
//
//   - r: X, Y, Z.
//   - w: the white point.
func toLab(r, w [3]float64) [3]float64 {
	fx, fy, fz := labF(r[0]/w[0]), labF(r[1]/w[1]), labF(r[2]/w[2])
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

// temperatureXY returns the x, y chromaticity of a colour temperature:
// the CIE daylight locus (CIE 15) from 4000 K to 25000 K, Kim's cubic
// fit of the Planckian locus from 1667 K. It returns false outside
// these.
func temperatureXY(t float64) (x, y float64, ok bool) {
	t2 := t * t
	t3 := t2 * t
	switch {
	case t >= 4000 && t <= 25000:
		if t <= 7000 {
			x = -4.6070e9/t3 + 2.9678e6/t2 + 0.09911e3/t + 0.244063
		} else {
			x = -2.0064e9/t3 + 1.9018e6/t2 + 0.24748e3/t + 0.237040
		}
		return x, -3.000*x*x + 2.870*x - 0.275, true
	case t >= 1667 && t < 4000:
		x = -0.2661239e9/t3 - 0.2343589e6/t2 + 0.8776956e3/t + 0.179910
		x2, x3 := x*x, x*x*x
		if t <= 2222 {
			y = -1.1063814*x3 - 1.34811020*x2 + 2.18555832*x - 0.20219683
		} else {
			y = -0.9549476*x3 - 1.37418593*x2 + 2.09137015*x - 0.16748867
		}
		return x, y, true
	}
	return 0, 0, false
}

// White returns the CIE XYZ white point (Y 1) of an illuminant code of
// T.4 E.6.7: D50 and D65 as T.42 gives them, the others from CIE 15; a
// colour temperature on the CIE daylight locus from 4000 K, on the
// Planckian locus from 1667 K to 4000 K. It returns false when the code
// is not one of these.
func White(illuminant uint32) ([3]float64, bool) {
	named := []struct {
		code uint32
		x, z float64
	}{
		{D50, 0.96422, 0.82521}, // T.42 6.2.1.2
		{D65, 0.95045, 1.08892}, // T.42 6.2.2.2
		{D75, 0.94972, 1.22638},
		{SA, 1.09850, 0.35585},
		{SC, 0.98074, 1.18232},
		{F2, 0.99187, 0.67395},
		{F7, 0.95044, 1.08755},
		{F11, 1.00966, 0.64370},
	}
	for _, n := range named {
		if n.code == illuminant {
			return [3]float64{n.x, 1, n.z}, true
		}
	}
	if illuminant>>16 != 0x4354 {
		return [3]float64{}, false
	}
	x, y, ok := temperatureXY(float64(illuminant & 0xffff))
	if !ok {
		return [3]float64{}, false
	}
	return [3]float64{x / y, 1, (1 - x - y) / y}, true
}

// bradford returns the Bradford matrix that adapts XYZ with the white
// point from to XYZ with the white point to.
func bradford(from, to [3]float64) mat3 {
	bi := bradM.invert()
	s, d := bradM.apply(from), bradM.apply(to)
	k := mat3{{d[0] / s[0], 0, 0}, {0, d[1] / s[1], 0}, {0, 0, d[2] / s[2]}}
	t := k.mul(&bradM)
	return bi.mul(&t)
}

// conv is a conversion between sRGB and the samples of a Colour, made
// ready: the matrices, and the scale and offset of each component.
type conv struct {
	ycc        bool
	top        float64 // 2^bits - 1
	scale, off [3]float64
	w          [3]float64 // CIELAB: the white point
	m, mi      mat3       // linear sRGB to XYZ (or sR'G'B' to YCC), and back
}

// newConv returns the conversion for c, or false when c is not one that
// we convert (bits not 1 to 16, a range not above 0, an illuminant that
// White does not know).
func newConv(c *Colour) (*conv, bool) {
	if c.Bits < 1 || c.Bits > 16 {
		return nil, false
	}
	cv := &conv{top: float64(int(1)<<c.Bits - 1)}
	if c.Space == YCC {
		// 6.2.2.3: Y 0 to 1, Cb and Cr -0.5 to 0.5; the matrix of
		// T.42 Appendix III (III-7)
		cv.ycc = true
		cv.m, cv.mi = yccM, yccM.invert()
		for i := range 3 {
			cv.scale[i] = cv.top
			if i > 0 {
				cv.off[i] = float64(int(1) << (c.Bits - 1))
			}
		}
		return cv, true
	}
	w, ok := White(c.Illuminant)
	if c.Space != CIELAB || !ok {
		return nil, false
	}
	cv.w = w
	for i := range 3 {
		if c.Gamut.Range[i] <= 0 {
			return nil, false
		}
		// E.6.6: the offset in the 8 most significant bits
		cv.scale[i] = cv.top / float64(c.Gamut.Range[i])
		cv.off[i] = float64(c.Gamut.Offset[i]) * math.Pow(2, float64(c.Bits-8))
	}
	if c.Illuminant == D50 {
		cv.m, cv.mi = d50M, d50Mi
		return cv, true
	}
	// the D65 white of sRGB adapted to w with the Bradford matrix
	b := bradford(d65White, w)
	cv.m = b.mul(&srgbM)
	cv.mi = cv.m.invert()
	return cv, true
}

// sample returns the sample of a real value of component i.
func (cv *conv) sample(i int, v float64) uint16 {
	return uint16(clamp(roundInt(cv.scale[i]*v+cv.off[i]), 0, int(cv.top)))
}

// value returns the real value of a sample of component i.
func (cv *conv) value(i int, n uint16) float64 { return (float64(n) - cv.off[i]) / cv.scale[i] }

// FromRGB converts n pels of sRGB (3 octets each) to the samples of c:
// to XYZ (adapted to the white), to CIELAB; or to sR'G'B', to YCC. It
// returns false (and converts nothing) when c is not one that we
// convert.
//
//   - c: the colour of the samples.
//   - rgb: the pels.
//   - out: 3 samples a pel.
func FromRGB(c *Colour, rgb []byte, out []uint16) bool {
	cv, ok := newConv(c)
	if !ok {
		return false
	}
	for i := 0; i+3 <= len(rgb) && i+3 <= len(out); i += 3 {
		var v [3]float64
		for k := range 3 {
			if cv.ycc {
				v[k] = float64(rgb[i+k]) / 255
			} else {
				v[k] = float64(lin[rgb[i+k]])
			}
		}
		r := cv.m.apply(v)
		if !cv.ycc {
			r = toLab(r, cv.w)
		}
		for k := range 3 {
			out[i+k] = cv.sample(k, r[k])
		}
	}
	return true
}

// ToRGB converts samples of c to sRGB: each sample to its value, CIELAB
// to XYZ to sRGB; or YCC to sR'G'B'. It returns false as FromRGB.
//
//   - c: the colour of the samples.
//   - in: 3 samples a pel.
//   - rgb: the pels.
func ToRGB(c *Colour, in []uint16, rgb []byte) bool {
	cv, ok := newConv(c)
	if !ok {
		return false
	}
	for i := 0; i+3 <= len(in) && i+3 <= len(rgb); i += 3 {
		var v [3]float64
		for k := range 3 {
			v[k] = cv.value(k, in[i+k])
		}
		if cv.ycc {
			r := cv.mi.apply(v)
			for k := range 3 {
				rgb[i+k] = octet(r[k] * 255)
			}
			continue
		}
		r := cv.mi.apply(fromLab(v, cv.w))
		for k := range 3 {
			rgb[i+k] = srgb(r[k])
		}
	}
	return true
}

// FromGrey converts sRGB grey levels to L* (their luminance; the same
// for any white) or Y. It returns false as FromRGB.
func FromGrey(c *Colour, grey []byte, out []uint16) bool {
	cv, ok := newConv(c)
	if !ok {
		return false
	}
	for i := range min(len(grey), len(out)) {
		v := 116*labF(float64(lin[grey[i]])) - 16
		if cv.ycc {
			v = float64(grey[i]) / 255
		}
		out[i] = cv.sample(0, v)
	}
	return true
}

// ToGrey converts L* or Y to sRGB grey levels. It returns false as
// FromRGB.
func ToGrey(c *Colour, in []uint16, grey []byte) bool {
	cv, ok := newConv(c)
	if !ok {
		return false
	}
	for i := range min(len(in), len(grey)) {
		v := cv.value(0, in[i])
		if cv.ycc {
			grey[i] = octet(v * 255)
		} else {
			grey[i] = srgb(labFInv((v + 16) / 116))
		}
	}
	return true
}

// defaultOctets returns CIELAB as the octets of the default gamut.
func defaultOctets(v [3]float64) [3]byte {
	return [3]byte{octet(v[0] * 255 / 100), octet(v[1]*255/170 + 128), octet(v[2]*255/200 + 96)}
}

// ToDefaultLab converts n pels of CIELAB samples of c (comps 3, or 1
// for L* only) to the default CIELAB octets of T.42 (D50, the default
// gamut, 3 octets a pel; a grey pel has a* and b* 0), with the Bradford
// adaptation from the illuminant of c to D50. It does not go through
// sRGB, so colours outside sRGB stay. A grey pel keeps its L*, because
// the adaptation does not change a neutral colour. It returns false
// when c is not CIELAB or not one that we convert.
//
//   - c: the colour of the samples.
//   - in: the samples.
//   - comps: the samples a pel.
//   - lab: 3 octets a pel.
//   - n: the pels.
func ToDefaultLab(c *Colour, in []uint16, comps int, lab []byte, n int) bool {
	cv, ok := newConv(c)
	if c.Space != CIELAB || !ok {
		return false
	}
	adapt := c.Illuminant != D50
	var m mat3
	if adapt {
		m = bradford(cv.w, d50White)
	}
	for i := range n {
		v := [3]float64{cv.value(0, in[i*comps]), 0, 0}
		if comps == 3 {
			v[1], v[2] = cv.value(1, in[i*3+1]), cv.value(2, in[i*3+2])
			if adapt {
				v = toLab(m.apply(fromLab(v, cv.w)), d50White)
			}
		}
		o := defaultOctets(v)
		copy(lab[i*3:], o[:])
	}
	return true
}

// FromDefaultLab converts the default CIELAB octets of T.42 (3 a pel)
// to the samples of CIELAB colour c (comps of them a pel): the reverse
// of ToDefaultLab.
func FromDefaultLab(c *Colour, lab []byte, comps int, out []uint16, n int) bool {
	cv, ok := newConv(c)
	if c.Space != CIELAB || !ok {
		return false
	}
	adapt := c.Illuminant != D50
	var m mat3
	if adapt {
		m = bradford(d50White, cv.w)
	}
	nc := 1
	if comps == 3 {
		nc = 3
	}
	for i := range n {
		l := lab[i*3:]
		v := [3]float64{float64(l[0]) * 100 / 255, float64(int(l[1])-128) * 170 / 255, float64(int(l[2])-96) * 200 / 255}
		if adapt && comps == 3 {
			v = toLab(m.apply(fromLab(v, d50White)), cv.w)
		}
		for k := range nc {
			out[i*nc+k] = cv.sample(k, v[k])
		}
	}
	return true
}

// RGBToLab converts sRGB to the default CIELAB of T.42 (D50, L* 0 to
// 100, a* -85 to 85, b* -75 to 125 in 8 bits, T.4 E.6.4), 3 octets a
// pel.
func RGBToLab(rgb, lab []byte) {
	convertCached(rgb, lab, func(c []byte) [3]byte {
		v := [3]float64{float64(lin[c[0]]), float64(lin[c[1]]), float64(lin[c[2]])}
		return defaultOctets(toLab(d50M.apply(v), d50White))
	})
}

// LabToRGB converts the default CIELAB of T.42 to sRGB, 3 octets a pel.
func LabToRGB(lab, rgb []byte) {
	convertCached(lab, rgb, func(c []byte) [3]byte {
		v := [3]float64{float64(c[0]) * 100 / 255, float64(int(c[1])-128) * 170 / 255,
			float64(int(c[2])-96) * 200 / 255}
		r := d50Mi.apply(fromLab(v, d50White))
		return [3]byte{srgb(r[0]), srgb(r[1]), srgb(r[2])}
	})
}

// convertCached converts pels of 3 octets with f, through a cache of the
// colours done (by a hash of the colour): pages repeat their colours,
// and the powers and cube roots of the conversions cost most.
//
//   - in, out: 3 octets a pel.
//   - f: the conversion of one pel.
func convertCached(in, out []byte, f func(c []byte) [3]byte) {
	type entry struct {
		key uint32 // the colour + 1 (0: empty)
		v   [3]byte
	}
	var cache [4096]entry
	for i := 0; i+3 <= len(in) && i+3 <= len(out); i += 3 {
		key := uint32(in[i])<<16 | uint32(in[i+1])<<8 | uint32(in[i+2]) + 1
		e := &cache[(key*2654435761)>>20]
		if e.key != key {
			*e = entry{key, f(in[i : i+3])}
		}
		copy(out[i:], e.v[:])
	}
}

// GreyToL converts sRGB grey levels to L* octets.
func GreyToL(grey, l []byte) {
	for i := range min(len(grey), len(l)) {
		l[i] = octet((116*labF(float64(lin[grey[i]])) - 16) * 255 / 100)
	}
}

// LToGrey converts L* octets to sRGB grey levels.
func LToGrey(l, grey []byte) {
	for i := range min(len(l), len(grey)) {
		grey[i] = srgb(labFInv((float64(l[i])*100/255 + 16) / 116))
	}
}

// ImageFromRGB sets the samples of img (for its width, height, comps and
// colour) from sRGB (comps 3) or grey levels (comps 1). It returns false
// as FromRGB.
func ImageFromRGB(img *Image, pix []byte) bool {
	n, nc := img.Width*img.Height, 1
	if img.Comps == 3 {
		nc = 3
	}
	s := make([]uint16, n*nc)
	ok := FromGrey(&img.Colour, pix[:n], s)
	if nc == 3 {
		ok = FromRGB(&img.Colour, pix[:3*n], s)
	}
	if ok {
		img.Pix = s
	}
	return ok
}

// ImageToRGB returns the samples of img as sRGB or grey levels, Comps
// octets a pel. It returns false as FromRGB, or when the samples are
// too few.
func ImageToRGB(img *Image) ([]byte, bool) {
	n, nc := img.Width*img.Height, 1
	if img.Comps == 3 {
		nc = 3
	}
	if len(img.Pix) < n*nc {
		return nil, false
	}
	pix := make([]byte, n*nc)
	if nc == 3 {
		return pix, ToRGB(&img.Colour, img.Pix[:n*nc], pix)
	}
	return pix, ToGrey(&img.Colour, img.Pix[:n], pix)
}
