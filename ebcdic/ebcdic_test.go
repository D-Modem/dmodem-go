// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package ebcdic

import (
	"bytes"
	"testing"
)

// TestPages checks each code page: both ways for every octet, and "AT",
// "at", "A/", "+" and the digits where every page has them.
func TestPages(t *testing.T) {
	if len(IDs()) != 12 {
		t.Fatalf("%d code pages, want 12", len(IDs()))
	}
	for _, id := range IDs() {
		p := New(id)
		if p.ID() != id || !Known(id) {
			t.Fatalf("page %d: id %d", id, p.ID())
		}
		for c := range 256 {
			if p.Out(p.In(byte(c))) != byte(c) {
				t.Errorf("page %d: %#x does not come back", id, c)
			}
		}
		if got := p.OutBytes([]byte("ATat0123456789")); !bytes.Equal(got, []byte{0xC1, 0xE3, 0x81, 0xA3, 0xF0, 0xF1, 0xF2, 0xF3, 0xF4, 0xF5, 0xF6, 0xF7, 0xF8, 0xF9}) {
			t.Errorf("page %d: AT and the digits are % x", id, got)
		}
		if p.Out('\r') != 0x0D || p.Out('/') != 0x61 {
			t.Errorf("page %d: CR %#x, / %#x", id, p.Out('\r'), p.Out('/'))
		}
	}
	if New(37).Out('+') != 0x4E {
		t.Error("page 37: + is not 4Eh")
	}
	if New(12345).ID() != DefaultPage || Known(12345) {
		t.Error("an unknown page is not the default")
	}
	p := New(273)
	if p.Select(9999) || p.ID() != 273 {
		t.Error("Select of an unknown page changed the page")
	}
}

// TestDetect checks how the first two octets of a line tell EBCDIC
// from ASCII, with any parity.
func TestDetect(t *testing.T) {
	for _, c := range []struct {
		a, b byte
		want int
	}{
		{0xC1, 0xE3, 1}, {0x81, 0xA3, 1}, {0xC1, 0x61, 1},
		{'A', 'T', 0}, {'a', 't', 0}, {'A', '/', 0}, {0xC1, 0xD4, 0}, {0x41, 0xD4, 0},
		{'X', 'Y', -1}, {0xC1, 0x00, -1},
	} {
		if got := Detect(c.a, c.b); got != c.want {
			t.Errorf("Detect(%#x, %#x) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
