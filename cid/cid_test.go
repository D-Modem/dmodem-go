// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package cid

import (
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// dtmfSignal returns the keys of s as DTMF at 8000 Hz, 70 ms each with
// 70 ms between, then 100 ms of silence.
func dtmfSignal(s string) []int16 {
	var x []int16
	for i := range len(s) {
		var g dsp.DtmfGen
		g.Set(s[i], 8000, false)
		for range 560 {
			x = append(x, int16(g.Next()))
		}
		x = append(x, make([]int16, 560)...)
	}
	return append(x, make([]int16, 800)...)
}

// run gives x to a new receiver 160 samples at a time, and returns its
// report.
func run(format int, x []int16) string {
	r := NewReceiver(8000, format, false)
	for k := 0; k < len(x); k += 160 {
		if s, ok := r.Process(x[k:min(k+160, len(x))]); ok {
			return s
		}
	}
	return ""
}

// TestReceiver is TEST(Core, CallerIdBeforeRing) of the C++ modem: V.23
// and Bell 202 FSK, DTMF (a number, a withheld one, one ended by a
// pause, the segments of EN 300 659-1 Annex B), a bad checksum, the
// message waiting indicators, and SMS in hex.
func TestReceiver(t *testing.T) {
	msg := Build(TypeMDMF, Param{ParamDate, "10301043"},
		Param{ParamNumber, "01632960123"}, Param{ParamName, "J SMITH"})
	const want = "\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = 01632960123\r\nNAME = J SMITH\r\n"
	bad := append([]byte(nil), msg...)
	bad[len(bad)-1] ^= 1
	mwiOn := Build(TypeMWI, Param{ParamDate, "10301043"}, Param{ParamMsgWaiting, "\xff"})
	three := Build(TypeMWI, Param{ParamMsgWaiting, "\x03"})
	off := []byte{TypeSDMFMWI, 3, 0x6F, 0x6F, 0x6F, 0}
	off[5] = -sum(off)
	sms := []byte{TypeSMS, 2, 0x11, 0x00, 0}
	sms[4] = -sum(sms)
	paused := append(dtmfSignal("A123"), make([]int16, 4800)...)

	cases := []struct {
		name string
		x    []int16
		want string
	}{
		{"v23", Signal(msg, 1300, 2100), want},
		{"bell202", Signal(msg, 1200, 2200), want},
		{"dtmf", dtmfSignal("A4512345678C"), "\r\nNMBR = 4512345678\r\n"},
		{"dtmf private", dtmfSignal("B10C"), "\r\nNMBR = P\r\n"},
		{"dtmf unknown", dtmfSignal("D00#"), "\r\nNMBR = O\r\n"},
		{"dtmf D number", dtmfSignal("D0123456789C"), "\r\nNMBR = 0123456789\r\n"},
		{"dtmf B01", dtmfSignal("B01C"), "\r\nNMBR = P\r\n"},
		{"dtmf segments", dtmfSignal("A123D456B00C"), "\r\nNMBR = 123\r\n"},
		{"dtmf pause", paused, "\r\nNMBR = 123\r\n"},
		{"bad checksum", Signal(bad, 1300, 2100), ""},
		{"mwi on", Signal(mwiOn, 1300, 2100), "\r\nDATE = 1030\r\nTIME = 1043\r\nMWI = ON\r\n"},
		{"mwi count", Signal(three, 1300, 2100), "\r\nMWI = ON\r\nMSGS = 3\r\n"},
		{"sdmf mwi off", Signal(off, 1200, 2200), "\r\nMWI = OFF\r\n"},
		{"sms", Signal(sms, 1300, 2100), "\r\nMESG = 8902110064\r\n"},
	}
	for _, c := range cases {
		if got := run(1, c.x); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestFromLine is the report part of TEST(Core, CallerIdFromLine): the
// fields of a SIP caller, withheld and unknown fields, the hex format
// and the packet of the voice mode.
func TestFromLine(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		date         string
		number, name *string
		format       int
		packet       bool
		want         string
	}{
		{"10301043", s("+15551234"), s("Alice Smith"), 1, false,
			"\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = +15551234\r\nNAME = Alice Smith\r\n"},
		{"10301043", nil, nil, 1, false,
			"\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = P\r\nNAME = P\r\n"},
		{"", s("5551000"), s(""), 1, false, "\r\nNMBR = 5551000\r\nNAME = O\r\n"},
		{"", s("5551000"), s(""), 2, false, "\r\nMESG = 800C02073535353130303008014FB3\r\n"},
		{"", s("5551000"), s("Bob"), 1, true, "\x10XNMBR = 5551000\r\nNAME = Bob\r\n\x10."},
	}
	for i, c := range cases {
		m := FromLine(c.date, c.number, c.name)
		if !Valid(m) || sum(m) != 0 {
			t.Errorf("%d: bad message % X", i, m)
		}
		if got := Report(c.format, c.packet, m); got != c.want {
			t.Errorf("%d: got %q, want %q", i, got, c.want)
		}
	}
}

// BenchmarkReceiver runs one second of FSK caller ID through the
// receiver.
func BenchmarkReceiver(b *testing.B) {
	x := Signal(Build(TypeMDMF, Param{ParamNumber, "5551000"}), 1200, 2200)
	x = append(x, make([]int16, 8000-len(x)%8000)...)
	b.ResetTimer()
	for range b.N {
		r := NewReceiver(8000, 1, false)
		r.Process(x[:8000])
	}
}
