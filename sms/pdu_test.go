// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package sms

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// hexOf returns bytes v in upper case hex.
func hexOf(v []byte) string { return fmt.Sprintf("%X", v) }

// dte returns the lines for the DTE of the TPDU in hex h.
func dte(t *testing.T, h string) string {
	t.Helper()
	v, ok := FromHex(h)
	if !ok {
		t.Fatalf("FromHex(%q) failed", h)
	}
	return ToDTE(v)
}

// check fails the test when got is not want.
func check(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

// TestSubmit encodes and decodes SMS-SUBMITs against known encodings:
// the 7-bit alphabet, its escape table and UCS2 (with a surrogate
// pair).
func TestSubmit(t *testing.T) {
	for _, c := range []struct{ num, text, hex string }{
		{"+12345", "hellohello", "010005912143F500000AE8329BFD4697D9EC37"},
		{"12", "€", "01070281210000029B32"},
		{"12", "Ж😀", "01000281210008060416D83DDE00"},
	} {
		mr := byte(0)
		if c.text == "€" {
			mr = 7
		}
		v, ok := Submit(c.num, c.text, mr)
		if !ok {
			t.Fatalf("Submit(%q, %q) failed", c.num, c.text)
		}
		check(t, "hex", hexOf(v), c.hex)
		check(t, "dte", ToDTE(v), "+SUBMIT: \""+c.num+"\"\r\n"+c.text+"\r\n")
	}
}

// TestLimits checks the longest texts (160 septets, 70 UCS2
// characters) and texts or numbers that do not go.
func TestLimits(t *testing.T) {
	zhe := strings.Repeat("Ж", 70)
	for _, c := range []struct {
		num, text string
		ok        bool
	}{
		{"1", strings.Repeat("a", 160), true},
		{"1", strings.Repeat("a", 161), false},
		{"1", zhe, true},
		{"1", zhe + "Ж", false},
		{"", "x", false},
		{"1", "", false},
		{"ABC", "x", false},
	} {
		if _, ok := Submit(c.num, c.text, 0); ok != c.ok {
			t.Errorf("Submit(%q, %d bytes) = %v, want %v", c.num, len(c.text), ok, c.ok)
		}
	}
}

// TestDeliver decodes a known delivery, and makes deliveries and reads
// them back: a zone west of UTC, a name for the number.
func TestDeliver(t *testing.T) {
	check(t, "known", dte(t, "040B911346610089F60000208062917314800CC8F71D14969741F977FD07"),
		"+CMT: \"+31641600986\",,\"02/08/26,19:37:41+08\"\r\nHow are you?\r\n")
	ts := Scts{26, 10, 31, 9, 5, 7, -20}
	v, ok := Deliver("D-Modem", "Hi {all}", ts)
	if !ok {
		t.Fatal("Deliver failed")
	}
	check(t, "round trip", ToDTE(v), "+CMT: \"D-Modem\",,\"26/10/31,09:05:07-20\"\r\nHi {all}\r\n")
	v, _ = Deliver("+4420", "x", ts)
	check(t, "intl", hexOf(v)[:10], "0404914402")
}

// TestOthers checks a skipped user data header (septets with a fill
// bit, and octets), 8-bit data in hex, a skipped validity period, and
// TPDUs that are neither or run short.
func TestOthers(t *testing.T) {
	for _, c := range []struct{ hex, want string }{
		{"41000281210000090500030102019069", "+SUBMIT: \"12\"\r\nHi\r\n"},
		{"41000281210008080500030102010416", "+SUBMIT: \"12\"\r\nЖ\r\n"},
		{"010002812100040301FF80", "+SUBMIT: \"12\"\r\n01FF80\r\n"},
		{"11000281210000A70461F1980C", "+SUBMIT: \"12\"\r\nabcd\r\n"},
		{"0200", "+PDU: 0200\r\n"},
		{"0100028121000005E8", "+PDU: 0100028121000005E8\r\n"},
	} {
		check(t, c.hex, dte(t, c.hex), c.want)
	}
	for _, h := range []string{"123", "XY", ""} {
		if _, ok := FromHex(h); ok {
			t.Errorf("FromHex(%q) ok", h)
		}
	}
}

// TestReports checks the reports (23.040 9.2.2.1a, 9.2.2.2a): an
// SMS-SUBMIT gets an SMS-SUBMIT-REPORT with the time stamp, anything
// else an SMS-DELIVER-REPORT.
func TestReports(t *testing.T) {
	sub, _ := Submit("+4412345", "hi", 7)
	ts := Scts{26, 12, 6, 1, 30, 5, -4}
	want := []byte{0x01, 0x00, 0x62, 0x21, 0x60, 0x10, 0x03, 0x50, 0x48}
	if got := Report(sub, ts); !bytes.Equal(got, want) {
		t.Errorf("submit report %X, want %X", got, want)
	}
	dlv, _ := Deliver("Centre", "x", ts)
	if got := Report(dlv, ts); !bytes.Equal(got, []byte{0, 0}) {
		t.Errorf("deliver report %X", got)
	}
}

// BenchmarkToDTE decodes a full 7-bit message.
func BenchmarkToDTE(b *testing.B) {
	v, _ := Submit("+12345", strings.Repeat("hello ", 26), 1)
	for b.Loop() {
		ToDTE(v)
	}
}
