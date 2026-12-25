// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package ebcdic has EBCDIC for the DTE, a port of core/ebcdic.h of
// the C++ modem: a code page each way, and how the "AT" of a command
// line tells EBCDIC from ASCII.
//
// An EBCDIC DTE sends "AT" as C1h E3h ("at": 81h A3h) and "A/" as C1h
// 61h, in each code page here. No ASCII DTE sends these pairs, with or
// without a parity bit: ASCII "AT" with parity is 41h or C1h, then 54h
// or D4h. Thus the first two characters of a command line tell the
// character set. The modem keeps ISO 8859-1 inside (ASCII for each
// command and result code); the code page changes the characters on the
// side of the DTE only.
package ebcdic

// DefaultPage is the code page when +DEBC names none: IBM 037 (USA and
// Canada).
const DefaultPage = 37

// table is a code page: its IBM number, and the ISO 8859-1 octet of
// each EBCDIC octet.
type table struct {
	id       int
	toLatin1 [256]byte
}

// CodePage is a code page in both directions. Its zero value is not
// ready: use New.
type CodePage struct {
	id      int
	in, out [256]byte
}

// New returns the code page id, or DefaultPage if there is no table for
// id.
//
//   - id: the IBM number of the code page.
func New(id int) *CodePage {
	p := &CodePage{}
	if !p.Select(id) {
		p.Select(DefaultPage)
	}
	return p
}

// Select changes to the code page id. It returns false (and the page
// stays) when there is no table for id.
//
//   - id: the IBM number of the code page.
func (p *CodePage) Select(id int) bool {
	for i := range tables {
		t := &tables[i]
		if t.id != id {
			continue
		}
		for c, l := range t.toLatin1 {
			p.in[c] = l
			p.out[l] = byte(c)
		}
		p.id = id
		return true
	}
	return false
}

// ID returns the IBM number of the code page.
func (p *CodePage) ID() int { return p.id }

// In returns an EBCDIC octet as ISO 8859-1.
func (p *CodePage) In(c byte) byte { return p.in[c] }

// Out returns an ISO 8859-1 octet as EBCDIC.
func (p *CodePage) Out(c byte) byte { return p.out[c] }

// InBytes returns b from EBCDIC to ISO 8859-1, in a new slice.
func (p *CodePage) InBytes(b []byte) []byte { return mapBytes(&p.in, b) }

// OutBytes returns b from ISO 8859-1 to EBCDIC, in a new slice.
func (p *CodePage) OutBytes(b []byte) []byte { return mapBytes(&p.out, b) }

// mapBytes returns each octet of b through the table m, in a new slice.
func mapBytes(m *[256]byte, b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = m[c]
	}
	return out
}

// Known tells that there is a table for the code page id.
func Known(id int) bool {
	for _, t := range tables {
		if t.id == id {
			return true
		}
	}
	return false
}

// IDs returns the IBM numbers of the code pages, in the order of the
// tables.
func IDs() []int {
	ids := make([]int, len(tables))
	for i, t := range tables {
		ids[i] = t.id
	}
	return ids
}

// Detect looks at the first two octets of a command line. It returns 1
// if an EBCDIC DTE sent them ("AT", "at", "A/" in EBCDIC), 0 if an
// ASCII DTE did (with any parity), and -1 if they are not the start of
// a command line.
func Detect(first, second byte) int {
	if (first == 0xC1 || first == 0x81) && (second == 0xE3 || second == 0xA3 || second == 0x61) {
		return 1
	}
	a, b := first&0x7F, second&0x7F
	if (a == 'A' || a == 'a') && (b == 'T' || b == 't' || b == '/') {
		return 0
	}
	return -1
}
