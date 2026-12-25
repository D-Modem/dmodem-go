// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t43 is ITU-T T.43: colour and grey-scale images coded without
// loss in JBIG, for fax. A BCIE has a header (BCIH) of G3FAX entries,
// the BIE of the bit-planes, and an ending marker. Grey and CIELAB
// samples go Gray coded, each component from its most significant
// plane.
package t43

import (
	"bytes"

	"github.com/D-Modem/dmodem-go/fax/jbig"
	"github.com/D-Modem/dmodem-go/fax/t42"
)

// The image types of the G3FAX0 entry (T.43 7.2.2.2).
const (
	RGB       = 0  // 1 bit a colour: red, green, blue
	CMY       = 1  // ... cyan, magenta, yellow
	CMYK      = 2  // ... and black
	Palette   = 16 // indices into a CIELAB table, 8 bits a component
	Palette12 = 17 // ... 12 bits a component
	Grey      = 32 // L*
	Colour    = 48 // L*, a*, b*
)

const (
	magic   = 0xa8 // after ff: the BCIH
	endMark = 0xa9 // ... the end of the BCIE
	app1    = 0xe1 // an entry, 2 octets of length
	app3    = 0xe3 // ... 4
	version = 1997
)

// Image is an image: its samples (Comps of them a pel, a row after
// another), each of Bits bits; and for a palette its CIELAB table.
type Image struct {
	Type int
	// Bits holds the planes of each component (the "number of bits" of
	// T.43). RGB, CMY, CMYK, palette and grey: all in the first.
	Bits          [4]int
	Width, Height int
	DPI           int
	Pix           []uint16
	// Palette holds L*, a*, b* of each entry.
	Palette []uint16
}

// NewImage returns an empty image of 8-bit grey at 200 dpi.
func NewImage() *Image { return &Image{Type: Grey, Bits: [4]int{8}, DPI: 200} }

// Comps returns the samples of a pel.
func (m *Image) Comps() int {
	switch m.Type {
	case RGB, CMY, Colour:
		return 3
	case CMYK:
		return 4
	}
	return 1
}

// compBits returns the planes of component c.
func (m *Image) compBits(c int) int {
	switch m.Type {
	case RGB, CMY, CMYK:
		return 1
	case Colour:
		return m.Bits[c]
	}
	return m.Bits[0]
}

// isPalette tells that the samples are indices into the palette.
func (m *Image) isPalette() bool { return m.Type == Palette || m.Type == Palette12 }

// typeOK tells whether the type and its bits are allowed (T.43 Table 7,
// T.4 Table G.1).
func (m *Image) typeOK() bool {
	b := m.Bits[0]
	switch m.Type {
	case RGB, CMY:
		return b == 3
	case CMYK:
		return b == 4
	case Palette, Palette12:
		return b >= 1 && b <= 16
	case Grey:
		return b >= 1 && b <= 12
	case Colour:
		for _, b := range m.Bits[:3] {
			if b < 1 || b > 12 {
				return false
			}
		}
		return true
	}
	return false
}

// grayCoded tells that the samples are Gray coded (T.43 7.3.1).
func (m *Image) grayCoded() bool { return m.Type == Grey || m.Type == Colour }

// Options tells how an image is coded.
type Options struct {
	L0 int // lines in a stripe (0: 128, the basic value of T.43)
	// PlaneInterleave sends a plane after another (DIS bit 37), not a
	// stripe of each.
	PlaneInterleave bool
}

// put16 appends a big-endian 16 bit number.
func put16(out []byte, v int) []byte { return append(out, byte(v>>8), byte(v)) }

// get16 returns a big-endian 16 bit number.
func get16(p []byte) int { return int(p[0])<<8 | int(p[1]) }

// get32 returns a big-endian 32 bit number.
func get32(p []byte) int { return get16(p)<<16 | get16(p[2:]) }

// entry appends the start of an entry: its marker, length (with itself)
// and identifier.
//
//   - four: a length of 4 octets (APP3).
//   - n: the number of the G3FAX entry.
func entry(out []byte, four bool, n int, id byte) []byte {
	if four {
		out = append(out, 0xff, app3)
		out = put16(put16(out, n>>16), n)
	} else {
		out = put16(append(out, 0xff, app1), n)
	}
	return append(out, 'G', '3', 'F', 'A', 'X', id)
}

// Encode returns the BCIE of an image: the BCIH (G3FAX0, G3FAX3 for a
// palette, ECIH), the BIE of the bit-planes (Gray coded for grey and
// colour), and the ending marker.
//
//   - img: the image.
//   - opt: how to code it.
func Encode(img *Image, opt Options) []byte {
	out := entry([]byte{0xff, magic}, false, 18, 0)
	out = put16(out, version)
	out = put16(out, img.DPI)
	out = append(out, 0, byte(img.Type)) // JBIG
	for _, b := range img.Bits {
		out = append(out, byte(b))
	}
	if img.isPalette() {
		mb := 1
		if img.Type == Palette12 {
			mb = 2
		}
		n := len(img.Palette) / 3
		out = entry(out, true, 16+3*n*mb, 3)
		out = put16(out, 4*(mb-1)) // the table ID
		out = put16(put16(out, n>>16), n)
		for _, v := range img.Palette {
			if mb == 2 {
				out = put16(out, int(v))
			} else {
				out = append(out, byte(v))
			}
		}
	}
	out = entry(out, false, 8, 0xff) // ECIH

	// The bit-planes, each component from its most significant.
	j := &jbig.Image{Width: img.Width, Height: img.Height}
	comps, stride := img.Comps(), j.Stride()
	for c := range comps {
		for b := img.compBits(c) - 1; b >= 0; b-- {
			plane := make([]byte, stride*img.Height)
			for i := range img.Width * img.Height {
				v := img.Pix[i*comps+c]
				if img.grayCoded() {
					v ^= v >> 1
				}
				if v>>b&1 != 0 {
					y, x := i/img.Width, i%img.Width
					plane[y*stride+x/8] |= 0x80 >> (x % 8)
				}
			}
			j.Bits = append(j.Bits, plane)
		}
	}
	j.Planes = len(j.Bits)
	o := jbig.Options{L0: opt.L0, Options: jbig.TPBON, Order: jbig.ILEAVE | jbig.SMID}
	if opt.PlaneInterleave {
		o.Order = jbig.ILEAVE
	}
	out = append(out, jbig.EncodeImage(j, &o)...)
	return append(out, 0xff, endMark)
}

// Decode decodes a BCIE into an image of at most maxRows lines: the
// entries of the BCIH, then the BIE. It returns the image, the octets of
// the BCIE (up to its ending marker), and 0 when it is whole, 1 when it
// ended early (the lines so far), or -1 when it is none.
//
//   - data: the BCIE.
//   - maxRows: the most lines to keep.
func Decode(data []byte, maxRows int) (*Image, int, int) {
	img := NewImage()
	if len(data) < 2 || data[0] != 0xff || data[1] != magic {
		return img, 0, -1
	}
	pos, have0 := 2, false
	for {
		if pos+4 > len(data) || data[pos] != 0xff || (data[pos+1] != app1 && data[pos+1] != app3) {
			return img, 0, -1
		}
		hl := 2
		if data[pos+1] == app3 {
			hl = 4
		}
		if pos+2+hl > len(data) {
			return img, 0, -1
		}
		el := get16(data[pos+2:])
		if hl == 4 {
			el = get32(data[pos+2:])
		}
		if el < hl+6 || el > len(data)-pos-2 {
			return img, 0, -1
		}
		id := data[pos+2+hl : pos+2+hl+6]
		d := data[pos+2+hl+6 : pos+2+el]
		pos += 2 + el
		if id[0] != 'G' || (id[1] != '3' && id[1] != '4') || !bytes.Equal(id[2:5], []byte("FAX")) {
			continue // (not ours)
		}
		if id[5] == 0xff {
			break // ECIH
		}
		switch id[5] {
		case 0:
			if len(d) < 10 || get16(d) != version || d[4] != 0 {
				return img, 0, -1
			}
			img.DPI = get16(d[2:])
			img.Type = int(d[5])
			for c := range 4 {
				img.Bits[c] = int(d[6+c])
			}
			if !img.typeOK() {
				return img, 0, -1
			}
			have0 = true
		case 3:
			if len(d) < 6 {
				return img, 0, -1
			}
			mb := 1
			if get16(d) == 4 {
				mb = 2
			}
			n := get32(d[2:])
			if n == 0 || n > 65536 || n*3*mb > len(d)-6 {
				return img, 0, -1
			}
			img.Palette = make([]uint16, n*3)
			for i := range img.Palette {
				if mb == 2 {
					img.Palette[i] = uint16(get16(d[6+2*i:]))
				} else {
					img.Palette[i] = uint16(d[6+i])
				}
			}
		}
		// (1, the gamut, and 2, the illuminant: the defaults assumed)
	}
	if !have0 || (img.isPalette() && len(img.Palette) == 0) {
		return img, 0, -1
	}

	comps, planes := img.Comps(), 0
	for c := range comps {
		planes += img.compBits(c)
	}
	j, bie, r := jbig.DecodeImage(data[pos:], maxRows, planes)
	if r < 0 || j.Planes != planes {
		return img, 0, -1
	}
	// the BIE, then (as it should be) ff a9
	used := pos + bie
	if used+2 <= len(data) && data[used] == 0xff && data[used+1] == endMark {
		used += 2
	}
	used = min(used, len(data))
	img.Width, img.Height = j.Width, j.Height
	stride := j.Stride()
	img.Pix = make([]uint16, j.Width*j.Height*comps)
	k := 0
	for c := range comps {
		for b := img.compBits(c) - 1; b >= 0; b-- {
			p := j.Bits[k]
			for y, i := 0, 0; y < j.Height; y++ {
				for x := range j.Width {
					if p[y*stride+x/8]>>(7-x%8)&1 != 0 {
						img.Pix[i*comps+c] |= 1 << b
					}
					i++
				}
			}
			j.Bits[k] = nil
			k++
		}
	}
	if img.grayCoded() {
		for i, v := range img.Pix {
			for s := v >> 1; s != 0; s >>= 1 {
				v ^= s
			}
			img.Pix[i] = v
		}
	}
	return img, used, r
}

// to8 returns an n bit sample as 8 bits: the top 8 of 12 (rounded, as
// the 12 bit CIELAB of T.42 is its 8 bit one times 16), fewer
// stretched.
func to8(v uint16, n int) byte {
	switch {
	case n == 8:
		return byte(v)
	case n > 8:
		return byte(min((int(v)+1<<(n-9))>>(n-8), 255))
	}
	top := 1<<n - 1
	return byte((int(v)*255 + top/2) / top)
}

// ToSRGB returns an image in sRGB (3 octets a pel) or, for grey, 1, and
// the octets a pel: through the CIELAB of T.42 for grey, colour and a
// palette; the primaries as they are for one bit a colour.
func ToSRGB(img *Image) ([]byte, int) {
	n, ic := img.Width*img.Height, img.Comps()
	switch img.Type {
	case Grey:
		l := make([]byte, n)
		for i := range l {
			l[i] = to8(img.Pix[i], img.Bits[0])
		}
		out := make([]byte, n)
		t42.LToGrey(l, out)
		return out, 1
	case Colour:
		lab := make([]byte, n*3)
		for i := range lab {
			lab[i] = to8(img.Pix[i], img.Bits[i%3])
		}
		out := make([]byte, n*3)
		t42.LabToRGB(lab, out)
		return out, 3
	case Palette, Palette12:
		bits := 8
		if img.Type == Palette12 {
			bits = 12
		}
		entries := len(img.Palette) / 3
		lab, rgb := make([]byte, entries*3), make([]byte, entries*3)
		for i := range lab {
			lab[i] = to8(img.Palette[i], bits)
		}
		t42.LabToRGB(lab, rgb)
		out := make([]byte, n*3)
		for i := range n {
			e := int(img.Pix[i])
			if e >= entries {
				e = 0
			}
			copy(out[i*3:i*3+3], rgb[e*3:])
		}
		return out, 3
	}
	out := make([]byte, n*3)
	for i := range n {
		s := img.Pix[i*ic:]
		k := img.Type == CMYK && s[3] != 0
		for c := range 3 {
			on := s[c] != 0
			if img.Type == RGB {
				if on {
					out[i*3+c] = 255
				}
			} else if !k && !on {
				out[i*3+c] = 255
			}
		}
	}
	return out, 3
}
