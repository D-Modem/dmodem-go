// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t4

import (
	"math/bits"
	"testing"
)

// blackPels returns the black pels of rows [from, to) of a page.
func blackPels(p *Page, from, to int) int {
	n := 0
	for _, b := range p.Bits[from*Stride(p.Width) : to*Stride(p.Width)] {
		n += bits.OnesCount8(b)
	}
	return n
}

// TestHeaderRows checks that the header rows come above the rows of the
// page, which stay as they were; that they hold text; and that a fine
// page has two times the rows.
func TestHeaderRows(t *testing.T) {
	p := NewPage(Width, false)
	row := make([]byte, Stride(Width))
	for i := range row {
		row[i] = 0xf0
	}
	for range 100 {
		p.AddRow(row)
	}
	p.AddHeader("26-NOV-2026 12:00  ACME  +1 555 0100  P.1")
	h := HeaderRows(false)
	if p.Rows != 100+h || blackPels(p, 0, h) == 0 || blackPels(p, h, p.Rows) != 100*864 {
		t.Errorf("rows %d, header pels %d, page pels %d", p.Rows, blackPels(p, 0, h), blackPels(p, h, p.Rows))
	}
	// The first and the last rows of the header are blank.
	if blackPels(p, 0, 2) != 0 || blackPels(p, h-2, h) != 0 {
		t.Error("the edges of the header are not blank")
	}
	q := NewPage(Width, true)
	q.AddHeader("a")
	a := NewPage(Width, false)
	a.AddHeader("A")
	if q.Rows != HeaderRows(true) || HeaderRows(true) != 2*h || blackPels(q, 0, q.Rows) != 2*blackPels(a, 0, a.Rows) {
		t.Errorf("fine %d rows, %d pels; standard %d pels", q.Rows, blackPels(q, 0, q.Rows), blackPels(a, 0, a.Rows))
	}
	// A colour page stays as it is.
	c := NewPage(Width, false)
	c.AddRow(row)
	c.Comps = 3
	if c.AddHeader("X"); c.Rows != 1 {
		t.Errorf("colour page %d rows", c.Rows)
	}
}
