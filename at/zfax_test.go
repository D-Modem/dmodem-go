// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"bytes"
	"math/bits"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// TestZfaxCommands checks ZyXEL's class 6 commands: +FCLASS=6, #F, #B,
// #V, #T, #R, #L, #C and #P, and the values that they refuse.
func TestZfaxCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FCLASS=6\rAT+FCLASS?\rAT#F#B1#V0#T1#R2#L1#C7#P\"555 1111\"\r" +
		"AT#B4\rAT#V2\rAT#C10\rAT#P12345678901234567890123456\rAT#B2\r"))
	want := "ATE0\r\r\nOK\r\n\r\nOK\r\n\r\n6\r\n\r\nOK\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n\r\nERROR\r\n\r\nERROR\r\n\r\nERROR\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if z := term.z; z.b != 1 || z.v != 0 || z.t != 1 || z.r != 2 || z.l != 1 || z.c != 7 || z.p != "555 1111" || !z.poll {
		t.Errorf("settings %+v", z)
	}
}

// TestZfaxCall sends a page in class 6 from one Go modem to another:
// CONNECT FAX/... with the other side's identity on both sides (and no
// CONNECT result), the page's data after the answerer's CONNECT FAX,
// and DISCONNECT0 at the end.
func TestZfaxCall(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATE0\rAT+FCLASS=6#P5551111\rATD\r"))
	p.b.Write([]byte("ATE0\rAT+FCLASS=6#B0#P5552222\rATA\r"))
	p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outA.String(), "CONNECT FAX/") })
	page := t4.NewPage(t4.Width, true)
	row := make([]byte, t4.Stride(t4.Width))
	for y := range 200 {
		clear(row)
		for x := 100 + y%7; x < 1600; x += 13 {
			row[x>>3] |= 0x80 >> (x & 7)
		}
		page.AddRow(row)
	}
	var b t4.Bits
	page.EncodeMH(&b, 0, false, true)
	data := append([]byte(nil), b.Bytes()...)
	for i, c := range data {
		data[i] = bits.Reverse8(c)
	}
	p.a.Write(data)
	p.run(t, 60*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "DISCONNECT") && strings.Contains(p.outB.String(), "DISCONNECT")
	})
	a, bb := p.outA.String(), p.outB.String()
	if !strings.Contains(a, "\r\nCONNECT FAX/S1440V1T0R0L2C7P5552222             \r\n") ||
		!strings.Contains(a, "DISCONNECT0P5552222") || strings.Contains(a, "\r\nCONNECT\r\n") {
		t.Errorf("the caller's text: %q", a)
	}
	if !strings.Contains(bb, "CONNECT FAX/S1440V1T0R0L2C7P5551111") || !strings.Contains(bb, "DISCONNECT0P5551111") {
		t.Errorf("the answerer's text: %q", bb)
	}
	if !bytes.Contains(p.outB.Bytes(), data[:64]) {
		t.Errorf("the answerer got no page")
	}
}
