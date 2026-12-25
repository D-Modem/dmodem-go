// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// diagKeys returns the keys of the lines of UnimodemDiag and their
// values.
//
//   - t: the test, which fails on a line in another form.
//   - lines: the lines.
func diagKeys(t *testing.T, lines []string) map[string]string {
	t.Helper()
	keys := map[string]string{}
	for _, l := range lines {
		kv, ok := strings.CutPrefix(l, "DIAG <2A4D3263 ")
		kv, ok2 := strings.CutSuffix(kv, ">")
		k, v, ok3 := strings.Cut(kv, "=")
		if !ok || !ok2 || !ok3 {
			t.Fatalf("line %q", l)
		}
		keys[k] = v
	}
	return keys
}

// TestDiagNone checks AT&V1 and AT#UD before the first call, and after
// ATZ.
func TestDiagNone(t *testing.T) {
	m := New(Config{})
	if got := m.RockwellStats(); len(got) != 1 || got[0] != "No Previous Call" {
		t.Errorf("RockwellStats %q", got)
	}
	want := map[string]string{"0": "10", "1": "0", "60": "1"}
	if got := diagKeys(t, m.UnimodemDiag(DiagEnv{})); len(got) != len(want) {
		t.Errorf("UnimodemDiag %v, want %v", got, want)
	} else {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("key %s: %q, want %q", k, got[k], v)
			}
		}
	}
}

// TestDiagV34 runs a V.34 call between two Go modems and checks AT&V1
// and AT#UD of the caller during the call, after its hang-up, and after
// ATZ in a call.
func TestDiagV34(t *testing.T) {
	p := newCallPair(pump.V34, pump.V34)
	if !p.run(2000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	p.c.Write([]byte("hello answerer\r\n"))
	if !p.run(300, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
		t.Fatalf("the answerer got %q", p.toA)
	}
	p.run(50, func() bool { return false })
	rw := p.c.RockwellStats()
	t.Logf("AT&V1:\n%s", strings.Join(rw, "\n"))
	for _, want := range []string{
		"TERMINATION REASON.......... NONE", "LAST TX rate................ 33600 BPS",
		"HIGHEST RX rate............. 33600 BPS", "PROTOCOL.................... LAPM",
		"COMPRESSION................. V42Bis", "Local Rtrn Count............ 00",
	} {
		if !strings.Contains(strings.Join(rw, "\n"), want) {
			t.Errorf("no line %q", want)
		}
	}
	ud := p.c.UnimodemDiag(DiagEnv{Flow: 1})
	t.Logf("AT#UD:\n%s", strings.Join(ud, "\n"))
	keys := diagKeys(t, ud)
	for k, v := range map[string]string{
		"0": "10", "1": "7", "2": "0", "3": "0", "20": "C", "21": "C", "22": "0D65", "26": "8340",
		"34": "8340", "40": "1", "41": "80", "44": "1", "45": "800", "50": "2", "52": "00000010", "60": "2",
	} {
		if keys[k] != v {
			t.Errorf("key %s: %q, want %q", k, keys[k], v)
		}
	}
	for _, k := range []string{"4", "5", "10", "11", "12", "13", "17", "18"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("no key %s", k)
		}
	}
	if got := diagKeys(t, p.a.UnimodemDiag(DiagEnv{}))["1"]; got != "8" {
		t.Errorf("the answerer's setup %q, want 8", got)
	}
	// ATZ in the call: the log cleared, but that ATZ ended the call
	p.c.Reset()
	p.run(500, func() bool { return p.c.State() == Idle && p.a.State() == Idle })
	keys = diagKeys(t, p.c.UnimodemDiag(DiagEnv{}))
	if keys["1"] != "0" || keys["60"] != "52" {
		t.Errorf("after ATZ: %v, want 1=0 and 60=52", keys)
	}
	if got := diagKeys(t, p.a.UnimodemDiag(DiagEnv{}))["60"]; got != "41" {
		t.Errorf("the answerer's end %q, want 41 (the remote's cleardown)", got)
	}
	if got := p.a.RockwellStats()[0]; got != "TERMINATION REASON.......... GSTN CLEARDOWN" {
		t.Errorf("the answerer's AT&V1 %q", got)
	}
}

// TestRockwellRate checks the rates of AT&V1.
func TestRockwellRate(t *testing.T) {
	for r, want := range map[int]string{2400: "2400 BPS", 33600: "33600 BPS", 50666: "50667 BPS", 53333: "53333 BPS"} {
		if got := rockwellRate(r); got != want {
			t.Errorf("rockwellRate(%d) = %q, want %q", r, got, want)
		}
	}
}
