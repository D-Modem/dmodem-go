// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// statsRow returns the value of the row label of CallStats, and false
// when it has no such row.
//
//   - lines: the lines of CallStats.
//   - label: the label of the row.
func statsRow(lines []string, label string) (string, bool) {
	for _, l := range lines {
		if len(l) >= 36 && strings.TrimRight(l[:36], " ") == label {
			return l[36:], true
		}
	}
	return "", false
}

// TestCallStatsNone checks the statistics before the first call.
func TestCallStatsNone(t *testing.T) {
	m := New(Config{})
	if got := m.CallStats(); len(got) != 1 || got[0] != "No Previous Call" {
		t.Errorf("CallStats %q", got)
	}
	if got := m.PEPStats(); len(got) != 1 || got[0] != "No PEP Call" {
		t.Errorf("PEPStats %q", got)
	}
}

// TestCallStatsV34 runs a V.34 call between two Go modems and checks the
// statistics of each: during the call the line, the coding and the
// characters; after the caller's hang-up the causes of the two ends.
func TestCallStatsV34(t *testing.T) {
	p := newCallPair(pump.V34, pump.V34)
	if !p.run(2000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	p.c.Write([]byte("hello answerer\r\n"))
	if !p.run(300, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
		t.Fatalf("the answerer got %q", p.toA)
	}
	p.run(50, func() bool { return false })
	lines := p.c.CallStats()
	t.Logf("caller:\n%s", strings.Join(lines, "\n"))
	want := map[string]string{
		"Last Connection":             "V.34",
		"Protocol Negotiation Result": "LAPM",
		"Characters Sent":             "16",
		"Trellis Code (Tx/Rx)":        "64S-4D/64S-4D",
	}
	for label, v := range want {
		if got, ok := statsRow(lines, label); !ok || got != v {
			t.Errorf("%s: %q, want %q", label, got, v)
		}
	}
	for _, label := range []string{"Symbol Rate (Tx/Rx)", "Carrier Frequency (Hz, Tx/Rx)", "Estimated SNR (dB)",
		"Receive Signal Power Level (dBm0)", "Round Trip Delay (ms)", "Carrier Frequency Offset (Hz)",
		"Timing Offset (ppm)", "Call Duration"} {
		if _, ok := statsRow(lines, label); !ok {
			t.Errorf("no row %q", label)
		}
	}
	if _, ok := statsRow(lines, "Call Termination Cause"); ok {
		t.Error("a termination cause during the call")
	}
	if got, _ := statsRow(p.a.CallStats(), "Characters Received"); got != "16" {
		t.Errorf("the answerer's characters received %q, want 16", got)
	}
	p.c.Hangup()
	if !p.run(500, func() bool { return p.c.State() == Idle && p.a.State() == Idle }) {
		t.Fatalf("no end: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	for _, tc := range []struct {
		m    *Modem
		want string
	}{{p.c, "Local hangup"}, {p.a, "Remote cleardown"}} {
		lines := tc.m.CallStats()
		if got, _ := statsRow(lines, "Call Termination Cause"); got != tc.want {
			t.Errorf("cause %q, want %q:\n%s", got, tc.want, strings.Join(lines, "\n"))
		}
		if got, _ := statsRow(lines, "Last Connection"); got != "V.34" {
			t.Errorf("last connection after the call %q", got)
		}
	}
}

// TestCallStatsPEP runs a PEP call between two Go modems and checks the
// rows of PEP in ATI11 and the carriers of ATI12.
func TestCallStatsPEP(t *testing.T) {
	p := newCallPair(pump.PEP, pump.PEP)
	if !p.run(1500, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	lines := p.c.CallStats()
	for _, label := range []string{"PEP Line Rate (Tx/Rx)", "PEP Packets Accepted", "Timing Offset (ppm)"} {
		if _, ok := statsRow(lines, label); !ok {
			t.Errorf("no row %q:\n%s", label, strings.Join(lines, "\n"))
		}
	}
	bins := p.c.PEPStats()
	if len(bins) < 10 || !strings.HasPrefix(bins[0], "Bin") {
		t.Fatalf("PEPStats %q", bins)
	}
	t.Logf("%d carriers, first %q", len(bins)-1, bins[1])
}

// TestRobbedFrames checks the robbed bit frames of ATI11.
func TestRobbedFrames(t *testing.T) {
	for bits, want := range map[int]string{0: "None", 1: "1", 0x05: "1,3", 0x3f: "1,2,3,4,5,6"} {
		if got := robbedFrames(bits); got != want {
			t.Errorf("robbedFrames(%#x) = %q, want %q", bits, got, want)
		}
	}
}
