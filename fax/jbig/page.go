// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig

import "github.com/D-Modem/dmodem-go/fax/t4"

// EncodePage returns a fax page as a T.85 BIE of one plane.
//
//   - p: the page.
//   - opt: how to code it (its Order is not used).
func EncodePage(p *t4.Page, opt Options) []byte {
	img := &Image{Width: p.Width, Height: p.Rows, Planes: 1,
		Bits: [][]byte{p.Bits[:p.Rows*t4.Stride(p.Width)]}}
	opt.Order = 0
	return EncodeImage(img, &opt)
}

// DecodePage decodes a T.85 BIE into a page of its own width. It
// returns the page, and 0 when the BIE is whole, 1 when the data ended
// (or ABORT came) early, with the lines decoded so far, or -1 when it is
// no T.85 BIE (T.85 sets D, TPDON and DPON to 0).
//
//   - data: the BIE.
//   - maxRows: the most lines to keep.
//   - fine: the resolution of the page.
func DecodePage(data []byte, maxRows int, fine bool) (*t4.Page, int) {
	if len(data) >= bihLen && (data[1] != 0 || data[19]&DPON != 0) {
		return nil, -1 // (not in T.85)
	}
	img, _, r := DecodeImage(data, max(maxRows, 0), 1)
	if r < 0 {
		return nil, r
	}
	p := t4.NewPage(img.Width, fine)
	p.Bits, p.Rows = img.Bits[0], img.Height
	return p, r
}
