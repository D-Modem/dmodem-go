// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package jbig2 is T.88 (JBIG2) bi-level image coding, a port of
// dsp/jbig2.cpp.
//
// The decoder follows the decoding procedures of T.88 clauses 6 to 8 and
// Annexes A to E: generic regions (MMR and arithmetic, with TPGD and the
// skip mask), generic refinement (with TPGR), text and symbol dictionary
// (Huffman and arithmetic, with refinement and aggregation), pattern
// dictionary and halftone regions, custom Huffman tables, page
// composition, striped pages of unknown height, and the three
// organisations of Annex D.
//
// The encoder makes the segments of the T.89 fax profiles: one symbol
// dictionary of the connected parts of the page and a text region a
// stripe (or a generic region a stripe), Huffman (profiles 1 and 2) or
// arithmetic (profile 3) coded, with two stripes or more a page. As
// options: lossy symbol coding, refinement, and halftone regions for
// the dithered areas of the page.
//
// Both also have the amendments of the 2018 edition: the extended
// generic template (Amendment 2) and the colour extension (Amendment 3).
//
// The conformance streams of Annex K come from a sample encoder that
// does not follow the Recommendation. A segment that does not decode as
// the Recommendation tells is decoded again as the sample decoder
// decodes it.
package jbig2

// segment types (T.88 7.3)
const (
	segSymbolDict           = 0
	segTextIntermediate     = 4
	segText                 = 6
	segTextLossless         = 7
	segPatternDict          = 16
	segHalftoneIntermediate = 20
	segHalftone             = 22
	segHalftoneLossless     = 23
	segGenericIntermediate  = 36
	segGeneric              = 38
	segGenericLossless      = 39
	segRefineIntermediate   = 40
	segRefine               = 42
	segRefineLossless       = 43
	segPageInfo             = 48
	segEndOfPage            = 49
	segEndOfStripe          = 50
	segEndOfFile            = 51
	segProfiles             = 52
	segTables               = 53
	segColourPalette        = 54
	segExtension            = 62
)

// combination operators (7.4.1.5)
const (
	opOr = iota
	opAnd
	opXor
	opXnor
	opReplace
)

// fileID is the file header ID string (D.4.1).
var fileID = []byte{0x97, 0x4a, 0x42, 0x32, 0x0d, 0x0a, 0x1a, 0x0a}

// the largest counts that the decoder takes (against data that is not
// valid)
const (
	MaxPels       = 64 * 1024 * 1024 // the largest bitmap that the decoder makes
	maxSymbols    = 1 << 20
	maxInstances  = 1 << 22
	maxSymCodeLen = 24
)

// NoColour is the colour of a pel that no coloured region drew (T.88
// Amendment 3: the background of a coloured region is transparent).
const NoColour = 0xffffffff

// Bitmap is a bi-level image: one octet a pel, 0 (white) or 1 (black),
// a row after another.
type Bitmap struct {
	W, H int
	Px   []byte
}

// NewBitmap returns a bitmap of w by h pels, all of value v, or nil when
// it is too large or the size is not valid.
func NewBitmap(w, h int, v byte) *Bitmap {
	if w < 0 || h < 0 || int64(w)*int64(h) > MaxPels {
		return nil
	}
	b := &Bitmap{W: w, H: h, Px: make([]byte, w*h)}
	if v != 0 {
		for i := range b.Px {
			b.Px[i] = 1
		}
	}
	return b
}

// At returns the pel at (x, y): 0 outside the bitmap.
func (b *Bitmap) At(x, y int) byte {
	if x < 0 || y < 0 || x >= b.W || y >= b.H {
		return 0
	}
	return b.Px[y*b.W+x]
}

// combine returns a pel combined with another by operator op.
func combine(dst, src byte, op int) byte {
	switch op {
	case opOr:
		return dst | src
	case opAnd:
		return dst & src
	case opXor:
		return dst ^ src
	case opXnor:
		return 1 ^ (dst ^ src)
	}
	return src
}

// compose draws src into dst with its top left pel at (x, y), each pel
// combined by operator op; the parts outside dst are not drawn. It
// returns the number of pels drawn.
func compose(dst, src *Bitmap, x, y int, op int) int64 {
	x0, y0 := max(0, x), max(0, y)
	x1, y1 := min(dst.W, x+src.W), min(dst.H, y+src.H)
	if x0 >= x1 || y0 >= y1 {
		return 0
	}
	for j := y0; j < y1; j++ {
		d := dst.Px[j*dst.W+x0 : j*dst.W+x1]
		s := src.Px[(j-y)*src.W+x0-x:]
		if op == opOr {
			for i := range d {
				d[i] |= s[i]
			}
		} else {
			for i := range d {
				d[i] = combine(d[i], s[i], op)
			}
		}
	}
	return int64(x1-x0) * int64(y1-y0)
}

// crop returns the part of src that is w by h pels from (x, y); pels
// outside src are 0. It returns nil when the size is not valid.
func crop(src *Bitmap, x, y, w, h int) *Bitmap {
	out := NewBitmap(w, h, 0)
	if out == nil {
		return nil
	}
	for j := range h {
		for i := range w {
			out.Px[j*w+i] = src.At(x+i, y+j)
		}
	}
	return out
}

// stride returns the octets of a packed row of w pels.
func stride(w int) int { return (w + 7) / 8 }

// unpack sets the pels of bm from packed rows (MSB first).
func unpack(bits []byte, bm *Bitmap) {
	s := stride(bm.W)
	for y := range bm.H {
		for x := range bm.W {
			bm.Px[y*bm.W+x] = bits[s*y+x>>3] >> (7 - x&7) & 1
		}
	}
}

// pack returns the pels of bm as packed rows (MSB first).
func pack(bm *Bitmap) []byte {
	s := stride(bm.W)
	bits := make([]byte, s*bm.H)
	for y := range bm.H {
		for x := range bm.W {
			if bm.Px[y*bm.W+x] != 0 {
				bits[s*y+x>>3] |= 0x80 >> (x & 7)
			}
		}
	}
	return bits
}

// be32 returns the 32-bit number (MSB first) at p.
func be32(p []byte) uint32 {
	return uint32(p[0])<<24 | uint32(p[1])<<16 | uint32(p[2])<<8 | uint32(p[3])
}

// be16 returns the 16-bit number (MSB first) at p.
func be16(p []byte) uint32 { return uint32(p[0])<<8 | uint32(p[1]) }

// put32 appends a 32-bit number, MSB first.
func put32(o []byte, v uint32) []byte {
	return append(o, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// put16 appends a 16-bit number, MSB first.
func put16(o []byte, v uint32) []byte { return append(o, byte(v>>8), byte(v)) }

// log2up returns the smallest n with 1<<n >= v (T.88 "ceiling of log2").
func log2up(v uint64) uint32 {
	n := uint32(0)
	for uint64(1)<<n < v {
		n++
	}
	return n
}

// b2u returns 1 for true, else 0.
func b2u(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Instance is a symbol that a text region drew: the page position of the
// top left pel of its bitmap, the bitmap, and its colour (0xRRGGBB) if
// its text region is coloured (COLEXTFLAG 1), else NoColour.
type Instance struct {
	X, Y   int
	Bm     *Bitmap
	Colour uint32
}

// Page is a decoded page.
type Page struct {
	Number     uint32
	XRes, YRes uint32 // pels a metre, 0 if not known
	Done       bool   // its end of page segment came
	TextOnly   bool   // only text regions drew on it
	Bitmap     Bitmap
	// Instances are the symbol instances of its immediate text regions,
	// in the order that they were decoded (T.44 B.5.2 colour tags).
	Instances []Instance
	// Coloured is the page flag "page might contain coloured segment"
	// (7.4.8.5, bit 7).
	Coloured bool
	// Colour is the colour (0xRRGGBB) of each pel that a coloured region
	// (text or generic, COLEXTFLAG 1) drew, a row after another;
	// NoColour for the other pels. It is empty if no coloured region
	// drew on the page.
	Colour []uint32
}
