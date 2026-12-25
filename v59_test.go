// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// tmoMap runs +TMO and returns its lines as a map from the tag or name
// to the value.
//
//   - m: the modem.
//   - arg: the arguments of +TMO.
//   - env: the settings of the AT terminal.
func tmoMap(t *testing.T, m *Modem, arg string, env DiagEnv) map[string]string {
	t.Helper()
	lines, ok := m.TMO(arg, env)
	if !ok {
		t.Fatalf("+TMO%s: ERROR", arg)
	}
	out := map[string]string{}
	for _, l := range lines {
		k, v, ok := strings.Cut(strings.TrimSuffix(l, "}"), "{")
		if !ok {
			t.Fatalf("+TMO%s: line %q", arg, l)
		}
		out[k] = v
	}
	return out
}

// TestTMONone checks +TMO before the first call: the identity, the
// modes, the lists of objects, the forms that give ERROR, and the
// objects of a call that are NULL.
func TestTMONone(t *testing.T) {
	m := New(Config{})
	env := DiagEnv{EC: 3, Comp: 3, DS: true, DS44: true, DP: pump.V34, Automode: true, PCW: 2, ICF: [2]int{3, 3}}
	got := tmoMap(t, m, "00", env)
	for k, v := range map[string]string{"0001": Author, "0002": Product, "0004": "1", "0005": "33B"} {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	got = tmoMap(t, m, "MODEMCAPABILITY", env)
	for k, v := range map[string]string{"modeV34": "1", "modeV90": "2", "modeV42": "1", "modeV44": "1", "modeV17": "2"} {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	got = tmoMap(t, m, "CALLPROGRESSALL", env)
	if got["callProgressResult"] != "0" || got["callTerminate"] != v59Null {
		t.Errorf("CallProgress %v", got)
	}
	for arg, want := range map[string]string{"TXPOWER": v59Null, "3103": "8N1", "DTEDCETXFLOWCONTROL": "None",
		"V92CWDENABLE": "FALSE", "0C4C": v59Null} {
		got := tmoMap(t, m, arg, env)
		for _, v := range got {
			if v != want {
				t.Errorf("+TMO%s: %v, want %q", arg, got, want)
			}
		}
	}
	if l, _ := m.TMO("4=?", env); len(l) != 1 || l[0] != "+TMO: (0,1)" {
		t.Errorf("4=?: %q", l)
	}
	if l, _ := m.TMO("1N=?", env); len(l) != 1 || !strings.HasPrefix(l[0], "+TMO: (ModemIdentity,ModemCapability,") {
		t.Errorf("1N=?: %q", l)
	}
	if l, _ := m.TMO("3=?", env); len(l) != 1 || !strings.HasPrefix(l[0], "+TMO: (0945,0947,0A45,") {
		t.Errorf("3=?: %q", l)
	}
	for _, bad := range []string{"", "5=?", "4N=?", "12", "0999", "NOSUCH", "V90NOSUCH", "XYZ1"} {
		if _, ok := m.TMO(bad, env); ok {
			t.Errorf("+TMO%s: not ERROR", bad)
		}
	}
	// each object once in the list of all
	l, _ := m.TMO("2=?", env)
	seen := map[string]bool{}
	for _, tag := range strings.Split(strings.Trim(strings.TrimPrefix(l[0], "+TMO: "), "()"), ",") {
		if seen[tag] {
			t.Errorf("tag %s twice", tag)
		}
		seen[tag] = true
	}
}

// TestTMOV34 runs a V.34 call between two Go modems and checks the
// objects of V.59 of the caller in the call and after ATZ.
func TestTMOV34(t *testing.T) {
	p := newCallPair(pump.V34, pump.V34)
	if !p.run(2000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	p.c.Write([]byte("hello answerer\r\n"))
	p.run(100, func() bool { return false })
	env := DiagEnv{EC: 3, Comp: 3, DS: true, DS44: true, ES: [3]int{3, 0, 2}, DP: pump.V34}
	got := tmoMap(t, p.c, "V34", env)
	t.Logf("+TMOV34: %v", got)
	if got["txDataHistory"] != "33600" || got["rxSymbolRate"] != "1" || !strings.HasSuffix(got["txPower"], "dBm0") ||
		!strings.HasSuffix(got["initialTxPower"], "dBm0") || !strings.HasSuffix(got["roundTripDelay"], "ms") {
		t.Errorf("V34Diag %v", got)
	}
	// a common object by name alone is the last call's modulation's
	if got := tmoMap(t, p.c, "RXDATAHISTORY", env); got["rxDataHistory"] != "33600" {
		t.Errorf("rxDataHistory %v", got)
	}
	if got := tmoMap(t, p.c, "0E4C", env); got["0E4C"] != v59Null {
		t.Errorf("V.22's history in a V.34 call %v", got)
	}
	for arg, want := range map[string]string{"0201": "V.34", "2C01": "V34", "2C0A": "TRUE",
		"2E01": "40", "2E02": v59Null, "2F01": "1", "3001": "2", "3002": "3", "2F03": "128", "0704": "0"} {
		if got := tmoMap(t, p.c, arg, env)[arg]; got != want {
			t.Errorf("%s: %q, want %q", arg, got, want)
		}
	}
	// the normal procedure, TEST, the 32-bit FCS, the detection phase,
	// and V.14's buffered mode as the fallback of +ES=3,0,2
	if got := tmoMap(t, p.c, "2F02", env)["2F02"]; got != "26C" {
		t.Errorf("v42featureNegotiation %q, want 26C", got)
	}
	p.c.Reset()
	p.run(500, func() bool { return p.c.State() == Idle && p.a.State() == Idle })
	if got := tmoMap(t, p.c, "2E02", env)["2E02"]; got != "90" {
		t.Errorf("callTerminate after ATZ %q, want 90", got)
	}
	if got := tmoMap(t, p.a, "2E02", env)["2E02"]; got != "65" {
		t.Errorf("the answerer's callTerminate %q, want 65", got)
	}
}
