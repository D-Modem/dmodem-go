// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t44 is T.44 mixed raster content (MRC) for T.4 Annex H: a
// colour or grey page in stripes of layers. A bi-level mask (the shapes
// of the text, sharp) selects between a background and a foreground
// image (each JPEG or T.43 at its own resolution, or one colour). Mode
// 3 adds more pairs of a mask and an image over them.
//
// A page is ff d8 and the start of page (SOP: ff ed, its length, "MRC"
// 0, the version, the mode, the coders of the mask and of the image
// layers, the resolution of the mask, the width), ff d9, optional
// segments (ff ed "MRC" n), then its stripes from the top. ff d9 ff d9
// ends it.
//
// Mode 1: each stripe is a start of stripe (SOSt: ff ed, "MRC" 1, the
// layers there, the colours of the background and the foreground,
// their offsets, the height, the length of the mask) and its layers:
// the mask, the background and the foreground (each a JPEG or a T.43
// BCIE, which ends itself). Where the mask is 1 the foreground shows,
// else the background. A layer that is not there is its colour; a mask
// that is not there is all 0 (or 1 with only a foreground).
//
// Modes 2 and 3 (Annex A): the SOSt has only the layers there. Each
// layer is a start of layer (SLC: ff ed, "MRC" 2, the layer number, the
// coder, the resolution, the width and height, the base colour, the
// offset), encoder segments, the end of header (EOH: ff ed, "MRC" 255,
// the length of the coded data) and the coded data. The first SLC is
// the one of the main mask (layer 2); its height is the height of the
// stripe. Then come the background (1), the foreground (3) and, in mode
// 3, more pairs of a mask (4, 6, ...) and an image (5, 7, ...). The
// image layers are drawn from 1 up: each through the mask below it, or
// over its area when it has no mask.
//
// Mode 4 (Annex B) is mode 2 with more segments: shared data (SDMc,
// SDMd), JBIG2 options (JB2e) and the colour interpreter of a T.45
// image (CLIe). A JBIG2 mask is a T.88 page (embedded organisation,
// the shared data first). A T.45 image over a JBIG2 mask of text only,
// with as many values as the mask has symbol instances, is colour tags
// (B.5.2): each symbol in its colour.
//
// Colours are the CIELAB octets of T.42, or ITU-YCC octets (sYCC) for
// an image layer whose coder is from Table 2 bits 3 to 5. A JPEG layer
// can give its own CIELAB gamut and illuminant (G3FAX1, G3FAX2); the
// base colours use those of the optional segments (9.2.2: OMSgl, OMSi;
// OMSgy for YCC). The decoder converts each to the default CIELAB of
// T.42.
//
// The stripes of the encoder: the mask has the dark pels at an edge
// (text and lines), the foreground their colour (one colour, or a JPEG
// at ImageDPI), the background the rest (one colour, or a JPEG at
// ImageDPI; a stripe without text has the background alone, at the
// resolution of the mask). In mode 3, text of a few flat colours has a
// mask and a colour for each colour, and no foreground JPEG. In mode 4
// the masks are JBIG2 (T.89 profiles 1 and 2), the symbols of two or
// more stripes in a dictionary that the page shares, and text of flat
// colours has colour tags (one T.45 value for each symbol) and no
// foreground JPEG; as options, the JBIG2 masks with symbol matching
// (lossy), refinement or halftone regions.
//
// This is a port of dsp/t44.cpp.
package t44

import (
	"math"

	"github.com/D-Modem/dmodem-go/fax/t42"
)

// The coders of the mask (T.44 Table 1).
const (
	MaskMH    = 0x01
	MaskMR    = 0x02
	MaskMMR   = 0x04
	MaskJBIG  = 0x08 // T.85
	MaskJBIG2 = 0x10 // T.88 (mode 4)
)

// The coders of the image layers (Table 2: bits 0 to 2 CIELAB, 3 to 5
// YCC).
const (
	ImageJPEG    = 0x01 // T.42
	ImageT43     = 0x02
	ImageT45     = 0x04 // T.45 run-length colour (mode 4)
	ImageJPEGYCC = 0x08 // T.42 in ITU-YCC (sYCC)
	ImageT43YCC  = 0x10
	ImageT45YCC  = 0x20
)

const (
	app13          = 0xed
	app3           = 0xe3 // G3FAX3 of T.43 (a 4-octet length)
	mSOI           = 0xd8
	mEOI           = 0xd9
	t43Magic       = 0xa8
	mrcVersion     = 2 // of mode 1 (T.44 9.2.1)
	mrcVersionA    = 0 // of modes 2 and 3 (A.9.2.1)
	idSOP          = 0
	idSOSt         = 1
	idSLC          = 2
	idSDMc         = 3 // mode 4: create shared data (B.6.4.1)
	idSDMd         = 4 // ... its disposition (B.6.4.2)
	idJB2e         = 12
	idCLIe         = 13
	idOMSgy        = 9  // the YCC gamut of the base colours (9.2.2.3)
	idOMSgl        = 10 // ... the CIELAB gamut (9.2.2.1)
	idOMSi         = 11 // ... the illuminant (9.2.2.2)
	idEOH          = 255
	maxWidth       = 4864 // A3 at 400 pels an inch
	maxLayer       = 28   // the layers that a type of stripe of 4 octets can tell
	sopMaskCoder   = 12   // the octet of the mask coder in the SOP; the image coder after it
	scopeGlobal    = 0    // SDMc scopes (Table B.2)
	scopePage      = 1
	scopeStripe    = 2
	scopeLayer     = 3
	slcLen         = 30 // the length of an SLC (with a coder of 2 octets)
	eohLen         = 10
	sharedMax      = 16 << 20 // the most octets of shared data that the decoder keeps
	maskDark       = 128      // a mask pel: its lightness below this
	maskEdge       = 80       // ... and lighter by this near it
	maskReach      = 3        // ... "near": pels each way
	bgFlat         = 12       // a background of one colour: no sample further from the mean
	fgFlat         = 10       // a foreground: on average, in each component
	maxTextColours = 6        // mode 3: the most text colours in a stripe, a mask each
	colourNear     = 48       // ... a pel of a colour: the sum of the differences
	colourSame     = 6        // mode 4: a tag as the one before it: each component within this
	t88Tags        = 0x40     // JB2e: colour tags follow (Table B.1)
)

// The bit numbers of Table 1 (the coder of an SLC) and Table 2.
const (
	bitMH      = 0
	bitMR      = 1
	bitMMR     = 2
	bitJBIG    = 3
	bitJBIG2   = 4
	bitJPEGLab = 0
	bitT43Lab  = 1
	bitT45Lab  = 2
	bitJPEGYCC = 3
	bitT43YCC  = 4
	bitT45YCC  = 5
	imageLab   = ImageJPEG | ImageT43 | ImageT45
	imageYCC   = ImageJPEGYCC | ImageT43YCC | ImageT45YCC
)

// The colour interpreters of a CLIe (Table B.4).
const (
	cliLab8   = 0
	cliLab12  = 1
	cliYCC8   = 2
	cliYCC12  = 3
	cliRGB1   = 16
	cliCMY1   = 17
	cliCMYK1  = 18
	cliPalLab = 32
	cliPalYCC = 33
)

// The CIELAB octets of white and black (T.44 9.3), and of YCC.
var (
	labWhite = [3]byte{0xff, 0x80, 0x60}
	labBlack = [3]byte{0x00, 0x80, 0x60}
	yccWhite = [3]byte{0xff, 0x80, 0x80}
	yccBlack = [3]byte{0x00, 0x80, 0x80}
)

// Image is an image: Comps (3 sRGB, 1 grey) 8-bit samples a pel, a row
// after another.
type Image struct {
	Width, Height int
	Comps         int
	DPI           int // the resolution of the mask
	Pix           []byte
}

// Options tells how a page is coded.
type Options struct {
	MaskCoder int // MaskJBIG or MaskMH
	Stripe    int // lines in a stripe (the most of T.4 H.5.3 without DIS bit 95)
	// ImageDPI is the resolution of the background and foreground images
	// with text over them (that of the mask, or a half of it).
	ImageDPI int
	Quality  int // of their JPEG
	// Mode is 1; 2 (each layer with its SLC, Annex A); 3 (2, and text
	// of a few flat colours as a mask and a colour each); or 4 (2, the
	// masks in JBIG2 with a symbol dictionary that the stripes share,
	// and text of flat colours as a T.45 colour for each symbol, Annex
	// B). MaskCoder is then always MaskJBIG2.
	Mode int
	// BW is MRCbw (T.4 H.5.5): the mask alone (a pel darker than the
	// middle grey), black on white, and no image layers.
	BW bool
	// SharedID is the ID of the shared dictionary of mode 4 (B.6.4.1).
	SharedID uint32
	// YCC codes the image layers and their base colours in ITU-YCC
	// (Table 2 bits 3 and 5, T.30 DIS bit 119), else in CIELAB.
	YCC bool
	// Gamut and Illuminant are the CIELAB of the JPEG image layers
	// (G3FAX1, G3FAX2) and of the base colours (OMSgl, OMSi).
	Gamut      t42.Gamut
	Illuminant uint32
	// JBIG2 is the lossy and other JBIG2 coding of the masks of mode 4:
	// JBIG2Match, JBIG2Refine, JBIG2Halftone (0: lossless symbol coding
	// only).
	JBIG2 int
	// JBIG2Limit is the limit of a symbol match, in pels a 1000 pels
	// (0: 60).
	JBIG2Limit int
}

// The lossy and other JBIG2 coding of the masks of mode 4
// (Options.JBIG2).
const (
	// JBIG2Match is symbol matching (pattern matching and
	// substitution): lossy.
	JBIG2Match = 0x01
	// JBIG2Refine is symbol matching, and each symbol instance refined
	// to its exact bitmap: lossless (not in T.89 profiles 1 to 3).
	JBIG2Refine = 0x02
	// JBIG2Halftone codes the dithered areas of a stripe as halftone
	// regions.
	JBIG2Halftone = 0x04
)

// DefaultOptions returns the options of a fax page: the mask in T.85,
// stripes of 256 lines, images at 100 pels an inch in JPEG of quality
// 75, mode 1, CIELAB of the default gamut and D50.
func DefaultOptions() Options {
	return Options{MaskCoder: MaskJBIG, Stripe: 256, ImageDPI: 100, Quality: 75, Mode: 1,
		SharedID: 1, Gamut: t42.DefaultGamut(), Illuminant: t42.D50}
}

// SharedItem is shared data of mode 4 and its scope (Table B.2: 0
// global, 1 page, 2 stripe, 3 layer).
type SharedItem struct {
	Data  []byte
	Scope byte
}

// Shared is the shared data of mode 4 (T.44 B.4), each set by its ID. A
// decoder that is given one keeps the global data in it from one page to
// the next.
type Shared struct {
	Items map[uint32]*SharedItem
}

// Clear forgets all the shared data (the end of the document).
func (s *Shared) Clear() { clear(s.Items) }

// bitYCC tells that a Table 2 coder bit is one in YCC (bits 3 to 5).
func bitYCC(bit int) bool { return bit >= bitJPEGYCC && bit <= bitT45YCC }

// yccColour returns the ITU-YCC of T.42 in 8 bits (6.2.2).
func yccColour() t42.Colour {
	c := t42.DefaultColour()
	c.Space, c.Illuminant = t42.YCC, t42.D65
	return c
}

// put16 appends a big-endian 16-bit number.
func put16(out []byte, v uint32) []byte { return append(out, byte(v>>8), byte(v)) }

// put32 appends a big-endian 32-bit number.
func put32(out []byte, v uint32) []byte { return put16(put16(out, v>>16), v) }

// get16 returns a big-endian 16-bit number.
func get16(p []byte) uint32 { return uint32(p[0])<<8 | uint32(p[1]) }

// get32 returns a big-endian 32-bit number.
func get32(p []byte) uint32 { return get16(p)<<16 | get16(p[2:]) }

// segment appends the start of a segment: APP13, its length (with
// itself) and "MRC" n.
func segment(out []byte, n int, id byte) []byte {
	out = put16(append(out, 0xff, app13), uint32(n))
	return append(out, 'M', 'R', 'C', id)
}

// segHead reads the header of the APP13 segment at data[pos] (its ff
// ed). It returns its length after the APP13 and where its parameters
// start. A length of 0 tells that the 4-octet optional length follows
// the identifier (T.44 9.2). ok is false when the segment is not whole
// or its length is not valid.
func segHead(data []byte, pos int) (segLen, params int, ok bool) {
	n := len(data)
	if pos+4 > n || data[pos] != 0xff || data[pos+1] != app13 {
		return 0, 0, false
	}
	sl, hl := int(get16(data[pos+2:])), 2+4
	if sl == 0 {
		if pos+12 > n {
			return 0, 0, false
		}
		sl, hl = int(get32(data[pos+8:])), 2+4+4
	}
	if sl < hl || sl > n-pos-2 {
		return 0, 0, false
	}
	return sl, pos + 2 + hl, true
}

// isMRC tells that data[pos] starts an APP13 segment "MRC" (8 octets
// at least).
func isMRC(data []byte, pos int) bool {
	return pos+8 <= len(data) && data[pos+1] == app13 && string(data[pos+4:pos+7]) == "MRC"
}

// putCoders appends coder (or layer) bits as the octets of T.44: 7 bits
// in each, the lowest first, bit 7 set when another octet follows.
func putCoders(out []byte, bits uint32) []byte {
	for {
		c := byte(bits & 0x7f)
		if bits >>= 7; bits != 0 {
			c |= 0x80
		}
		out = append(out, c)
		if bits == 0 {
			return out
		}
	}
}

// coders reads coder octets (bit 7: another follows) at data[*pos] and
// returns their bits; false when they are not whole.
func coders(data []byte, pos *int) (uint32, bool) {
	bits := uint32(0)
	for k := 0; ; k++ {
		if *pos >= len(data) {
			return 0, false
		}
		c := data[*pos]
		*pos++
		if k < 4 {
			bits |= uint32(c&0x7f) << (7 * k)
		}
		if c&0x80 == 0 {
			return bits, true
		}
	}
}

// lightness returns the lightness of each pel.
func lightness(img *Image) []byte {
	n := img.Width * img.Height
	y := make([]byte, n)
	for i := range n {
		s := img.Pix[i*img.Comps:]
		if img.Comps == 3 {
			y[i] = byte((299*int(s[0]) + 587*int(s[1]) + 114*int(s[2])) / 1000)
		} else {
			y[i] = s[0]
		}
	}
	return y
}

// findMask returns the mask: the dark pels with a light pel within
// maskReach (the lightest around by a max filter, of a row then of a
// column).
func findMask(img *Image) []byte {
	w, h := img.Width, img.Height
	y := lightness(img)
	hm := make([]byte, len(y))
	for r := range h {
		s, o := y[r*w:(r+1)*w], hm[r*w:(r+1)*w]
		for x := range w {
			a, b := max(x-maskReach, 0), min(w-1, x+maskReach)
			m := s[a]
			for _, v := range s[a+1 : b+1] {
				m = max(m, v)
			}
			o[x] = m
		}
	}
	mask := make([]byte, len(y))
	for r := range h {
		a, b := max(r-maskReach, 0), min(h-1, r+maskReach)
		for x := range w {
			i := r*w + x
			if y[i] >= maskDark {
				continue
			}
			mx := byte(0)
			for k := a; k <= b; k++ {
				mx = max(mx, hm[k*w+x])
			}
			if int(mx)-int(y[i]) >= maskEdge {
				mask[i] = 1
			}
		}
	}
	return mask
}

// bwMask returns the mask of MRCbw: each pel darker than the middle
// grey.
func bwMask(img *Image) []byte {
	y := lightness(img)
	for i, v := range y {
		y[i] = 0
		if v < 128 {
			y[i] = 1
		}
	}
	return y
}

// toLab converts n pels of sRGB or grey samples to CIELAB octets (grey:
// L*, a* and b* 0).
func toLab(s []byte, comps int, lab []byte, n int) {
	if comps == 3 {
		t42.RGBToLab(s[:n*3], lab[:n*3])
		return
	}
	l := make([]byte, n)
	t42.GreyToL(s[:n], l)
	for i, v := range l {
		lab[i*3], lab[i*3+1], lab[i*3+2] = v, 0x80, 0x60
	}
}

// yccToLab converts n pels of T.42/YCC octets to CIELAB octets: through
// sRGB with the matrix of T.42.
func yccToLab(ycc, lab []byte, n int) {
	s := make([]uint16, n*3)
	for i := range s {
		s[i] = uint16(ycc[i])
	}
	rgb := make([]byte, n*3)
	c := yccColour()
	t42.ToRGB(&c, s, rgb)
	t42.RGBToLab(rgb, lab[:n*3])
}

// toYCC converts n pels of sRGB or grey samples to YCC octets (grey: Y,
// Cb and Cr 128).
func toYCC(s []byte, comps int, ycc []byte, n int) {
	if comps == 3 {
		v := make([]uint16, n*3)
		c := yccColour()
		t42.FromRGB(&c, s[:n*3], v)
		for i, x := range v {
			ycc[i] = byte(x)
		}
		return
	}
	for i := range n {
		ycc[i*3], ycc[i*3+1], ycc[i*3+2] = s[i], 0x80, 0x80
	}
}

// labColour returns the CIELAB of the image layers and base colours of
// opt: its gamut and illuminant, 8 bits a sample.
func labColour(opt *Options) t42.Colour {
	c := t42.DefaultColour()
	c.Gamut, c.Illuminant = opt.Gamut, opt.Illuminant
	return c
}

// customLab tells that the CIELAB of opt is not the default of T.42
// (D50, the default gamut) and is one that we convert.
func customLab(opt *Options) bool {
	if opt.YCC || (opt.Gamut == t42.DefaultGamut() && opt.Illuminant == t42.D50) {
		return false
	}
	c := labColour(opt)
	v := make([]uint16, 3)
	return t42.FromDefaultLab(&c, labWhite[:], 3, v, 1)
}

// labToCustom converts n pels of the default CIELAB octets of T.42 (3 a
// pel) to octets of the gamut and illuminant of opt (comps a pel).
func labToCustom(opt *Options, lab []byte, comps int, out []byte, n int) {
	nc := 1
	if comps == 3 {
		nc = 3
	}
	v := make([]uint16, n*nc)
	c := labColour(opt)
	t42.FromDefaultLab(&c, lab, comps, v, n)
	for i, x := range v {
		out[i] = byte(x)
	}
}

// labOf returns the CIELAB (or, with ycc, YCC) octets of an sRGB or grey
// mean; with opt (a CIELAB that is not the default), in its gamut and
// illuminant.
func labOf(mean []byte, nc int, ycc bool, opt *Options) [3]byte {
	var lab [3]byte
	if ycc {
		toYCC(mean, nc, lab[:], 1)
		return lab
	}
	toLab(mean, nc, lab[:], 1)
	if opt != nil && customLab(opt) {
		d := lab
		labToCustom(opt, d[:], 3, lab[:], 1)
	}
	return lab
}

// roundEven rounds to the nearest integer, a half to the even one (as
// lrint).
func roundEven(v float64) int { return int(math.RoundToEven(v)) }
