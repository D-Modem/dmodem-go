// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import "testing"

// BenchmarkPageT43 measures the colour count of an A4 page of four
// colours, which T.30 makes for each page (and for the next page).
func BenchmarkPageT43(b *testing.B) {
	p := colourPage(2200, false)
	for b.Loop() {
		if pageT43Image(p, 2, false) == nil {
			b.Fatal("no T.43")
		}
	}
}

// BenchmarkColourDoc measures the coding of an A4 colour page in JPEG
// and of an A4 page of four colours in T.43.
func BenchmarkColourDoc(b *testing.B) {
	for _, c := range []struct {
		name      string
		smooth    bool
		jpeg, t43 int
	}{{"JPEG", true, 2, 0}, {"T.43", false, 0, 2}} {
		b.Run(c.name, func(b *testing.B) {
			m := &Machine{page: colourPage(2200, c.smooth), jpeg: c.jpeg, t43: c.t43, jpegBits: 8}
			for b.Loop() {
				m.colourDoc()
			}
		})
	}
}
