// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import "github.com/D-Modem/dmodem-go/ebcdic"

// This file has EBCDIC at the DTE (+DEBC, the C++ modem's own command):
// <mode> 0 ASCII only, 1 the "AT" of each command line tells EBCDIC
// from ASCII, 2 EBCDIC only; <data> 1 changes the data of a call too
// (0: as the DTE and the remote send it); <cp> the IBM code page. The
// modem keeps ISO 8859-1 inside.

// ebcState is what the terminal keeps of EBCDIC.
type ebcState struct {
	on   bool             // the "AT" of the last command line was EBCDIC
	page *ebcdic.CodePage // the code page of <cp>
	raw0 byte             // the first octet of the line, as the DTE sent it
}

// ebcdicOn tells that the DTE talks EBCDIC: +DEBC=2, or +DEBC=1 and the
// "AT" of the last command line in EBCDIC. The lock is held.
func (t *Terminal) ebcdicOn() bool {
	mode := t.kept["+DEBC"][0]
	return mode == 2 || mode == 1 && t.ebc.on
}

// ebcdicData tells that the data of a call changes too (<data> 1). The
// lock is held.
func (t *Terminal) ebcdicData() bool { return t.kept["+DEBC"][1] == 1 && t.ebcdicOn() }

// textEBCDIC tells that the text of the modem goes in EBCDIC: as the
// command line that runs was, else as the DTE is now. The lock is held.
func (t *Terminal) textEBCDIC() bool {
	if t.lineEbc >= 0 {
		return t.lineEbc == 1
	}
	return t.ebcdicOn()
}

// ebcPage returns the code page of <cp>, changed when <cp> changed.
// The lock is held.
func (t *Terminal) ebcPage() *ebcdic.CodePage {
	id := t.kept["+DEBC"][2]
	if t.ebc.page == nil {
		t.ebc.page = ebcdic.New(id)
	} else if t.ebc.page.ID() != id {
		t.ebc.page.Select(id)
	}
	return t.ebc.page
}

// dataIn returns an octet of data of the DTE as the remote gets it:
// ISO 8859-1 with <data> 1. The lock is held.
//
//   - c: the octet as the DTE sent it.
func (t *Terminal) dataIn(c byte) byte {
	if t.ebcdicData() {
		return t.ebcPage().In(c)
	}
	return c
}

// ebcdicIn returns an octet of a command line as ISO 8859-1. With
// +DEBC=1, the first two octets of the line tell the character set,
// and its first octet changes again in the set that they tell. The lock
// is held.
//
//   - raw: the octet as the DTE sent it.
func (t *Terminal) ebcdicIn(raw byte) byte {
	c := raw
	if t.ebcdicOn() {
		c = t.ebcPage().In(raw)
	}
	switch len(t.line) {
	case 0:
		t.ebc.raw0 = raw
	case 1:
		if t.kept["+DEBC"][0] != 1 {
			break
		}
		if e := ebcdic.Detect(t.ebc.raw0, raw); e >= 0 && (e == 1) != t.ebc.on {
			t.ebc.on = e == 1
			t.line[0], c = t.ebc.raw0, raw
			if t.ebc.on {
				t.line[0], c = t.ebcPage().In(t.ebc.raw0), t.ebcPage().In(raw)
			}
		}
	}
	return c
}
