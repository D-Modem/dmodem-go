// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go/cid"
)

// TestCallerIDCommands checks #CID, +VCID and +VRID with no caller.
func TestCallerIDCommands(t *testing.T) {
	p := newPair(t)
	p.runCmds(t, []cmdCase{
		{"AT+VCID=?\r", "(0-2)"},
		{"AT#CID=?\r", "0,1,2"},
		{"AT+VCID=2\r", "OK"},
		{"AT+VCID?\r", "\r\n2\r\n"},
		{"AT#CID=1\r", "OK"},
		{"AT+VCID?\r", "\r\n1\r\n"},
		{"AT&V\r", "#CID=1"},
		{"AT+VCID=3\r", "ERROR"},
		{"AT+VRID=?\r", "(0,1)"},
		{"AT+VRID=2\r", "ERROR"},
		{"AT&F\r", "OK"},
		{"AT+VCID?\r", "\r\n0\r\n"},
	})
}

// TestCallerIDIdle is TEST(Core, CallerIdBeforeRing) of the C++ modem
// at the level of the terminal: an FSK message on the idle line is
// reported with +VCID=1, and +VRID gives it again; none with +VCID=0.
func TestCallerIDIdle(t *testing.T) {
	p := newPair(t)
	msg := cid.Build(cid.TypeMDMF, cid.Param{Type: cid.ParamDate, Value: "10301043"},
		cid.Param{Type: cid.ParamNumber, Value: "01632960123"}, cid.Param{Type: cid.ParamName, Value: "J SMITH"})
	const want = "\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = 01632960123\r\nNAME = J SMITH\r\n"
	x := cid.Signal(msg, cid.V23Mark, cid.V23Space)
	// idle gives x to terminal a's modem and returns what a read.
	idle := func() string {
		p.read()
		p.outA.Reset()
		out := make([]int16, 160)
		for k := 0; k+160 <= len(x)+160; k += 160 {
			in := make([]int16, 160)
			copy(in, x[min(k, len(x)):])
			p.a.M.Process(in, out)
		}
		p.read()
		return p.outA.String()
	}
	p.runCmds(t, []cmdCase{{"AT+VCID=1\r", "OK"}})
	if got := idle(); got != want {
		t.Fatalf("+VCID=1: got %q, want %q", got, want)
	}
	p.runCmds(t, []cmdCase{
		{"AT+VRID\r", want[2:]},
		{"AT+VRID=1\r", "MESG = 80"},
		{"AT+VCID=0\r", "OK"},
	})
	if got := idle(); got != "" {
		t.Fatalf("+VCID=0: got %q", got)
	}
}

// TestCallerIDFromLine is TEST(Core, CallerIdFromLine) of the C++
// modem: a SIP caller after the first RING only, in the formats of
// +VCID, then +VRID.
func TestCallerIDFromLine(t *testing.T) {
	p := newPair(t)
	s := func(v string) *string { return &v }
	ring := func(date string, number, name *string) string {
		p.read()
		p.outA.Reset()
		p.a.M.CallerID(date, number, name)
		p.a.Ring()
		p.read()
		first := p.outA.String()
		p.outA.Reset()
		p.a.Ring()
		p.read()
		if got := p.outA.String(); got != "\r\nRING\r\n" {
			t.Errorf("second ring: %q", got)
		}
		p.a.M.CallerIDEnd()
		return first
	}
	p.runCmds(t, []cmdCase{{"ATE0+VCID=1\r", "OK"}})
	cases := []struct {
		vcid         string
		date         string
		number, name *string
		want         string
	}{
		{"", "10301043", s("+15551234"), s("Alice Smith"),
			"\r\nRING\r\n\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = +15551234\r\nNAME = Alice Smith\r\n"},
		{"", "10301043", nil, nil,
			"\r\nRING\r\n\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = P\r\nNAME = P\r\n"},
		{"", "", s("5551000"), s(""), "\r\nRING\r\n\r\nNMBR = 5551000\r\nNAME = O\r\n"},
		{"2", "", s("5551000"), s(""), "\r\nRING\r\n\r\nMESG = 800C02073535353130303008014FB3\r\n"},
		{"0", "10301043", s("5551000"), s("Bob"), "\r\nRING\r\n"},
	}
	for i, c := range cases {
		if c.vcid != "" {
			p.runCmds(t, []cmdCase{{"AT+VCID=" + c.vcid + "\r", "OK"}})
		}
		if got := ring(c.date, c.number, c.name); got != c.want {
			t.Errorf("%d: got %q, want %q", i, got, c.want)
		}
	}
	// +VRID: the last caller, with +VCID=0 too
	p.runCmds(t, []cmdCase{
		{"AT+VRID\r", "\r\nDATE = 1030\r\nTIME = 1043\r\nNMBR = 5551000\r\nNAME = Bob\r\n\r\nOK\r\n"},
		{"AT+VRID=0\r", "NAME = Bob"},
		{"AT+VRID=1\r", "\r\nMESG = 801801"},
	})
	// voice mode: the packet
	p.runCmds(t, []cmdCase{{"AT+FCLASS=8;+VCID=1\r", "OK"}})
	if got := ring("", s("5551000"), s("Bob")); !strings.Contains(got, "\x10XNMBR = 5551000\r\nNAME = Bob\r\n\x10.") {
		t.Errorf("voice mode: %q", got)
	}
	p.run(t, 40*time.Millisecond, nil)
	if strings.Contains(p.outA.String(), "ERROR") {
		t.Fatal(p.outA.String())
	}
}
