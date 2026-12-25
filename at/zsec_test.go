// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"
)

// cmdCase is a command line and a text that its answer must have.
type cmdCase struct{ cmd, want string }

// runCmds writes each command line to A and checks its answer.
func (p *pair) runCmds(t *testing.T, cases []cmdCase) {
	t.Helper()
	for _, c := range cases {
		p.outA.Reset()
		p.a.Write([]byte(c.cmd))
		p.read()
		if !strings.Contains(p.outA.String(), c.want) {
			t.Errorf("%q: got %q, want %q", c.cmd, p.outA.String(), c.want)
		}
	}
}

// has returns a condition: the buffer of side a (or b) has s.
func (p *pair) has(a bool, s string) func() bool {
	return func() bool {
		if a {
			return strings.Contains(p.outA.String(), s)
		}
		return strings.Contains(p.outB.String(), s)
	}
}

// TestZsecCommands checks the commands of ZyXEL's security, as the
// security script of the C++ modem has them: the table of *V, the
// errors of *G1 and of a password of 9 characters, *H1 of MNP 10, the
// supervisory password, *S, and -SEC.
func TestZsecCommands(t *testing.T) {
	p := newPair(t)
	p.runCmds(t, []cmdCase{
		{`AT*G3*H0="abc"*H1="Secret"&Z1="5551234"` + "\r", "OK"},
		{"AT*V\r", "\r\n*G3\r\n0: abc \r\n1: Secret 5551234\r\n\r\nOK\r\n"},
		{"AT*G1\r", "ERROR"},
		{"AT*G6\r", "ERROR"},
		{"AT*H0=123456789\r", "ERROR"},
		{"AT*H1\r", "OK"},
		{"AT*HS=boss\r", "OK"},
		{"AT*V\r", "ERROR"},
		{"AT*V=boss\r", "*G3"},
		{"AT*H2=pw\r", "ERROR"},
		{"AT*H2=boss,pw\r", "OK"},
		{"AT*V=boss\r", "2: pw \r\n"},
		{"AT*HS\r", "ERROR"},
		{"AT*S1\r", "OK"},
		{"AT*S2\r", "ERROR"},
		{"AT-SEC?\r", "\r\n0\r\n"},
		{"AT-SEC=1,5\r", "OK"},
		{"AT-SEC?\r", "\r\n1,5\r\n"},
		{"AT-SEC=?\r", "-SEC: (0,1),(0-30)"},
		{"AT-SEC=2\r", "ERROR"},
		{"AT&V\r", "-SEC=1,5"},
		{"AT+SEC?\r", "ERROR"},
	})
}

// secCall makes a call from A to B (which answers with security) and
// waits for the prompt of B on A.
func (p *pair) secCall(t *testing.T) {
	t.Helper()
	p.outA.Reset()
	p.outB.Reset()
	p.b.Write([]byte("ATA\r"))
	p.a.Write([]byte("ATD\r"))
	p.run(t, 30*time.Second, p.has(true, "PassWord:"))
	if strings.Contains(p.outB.String(), "PassWord") {
		t.Errorf("the DTE of B sees the prompt: %q", p.outB.String())
	}
}

// hangupA ends the call from A and waits for NO CARRIER on B.
func (p *pair) hangupA(t *testing.T) {
	t.Helper()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("ATH\r"))
	p.run(t, 10*time.Second, p.has(false, "NO CARRIER"))
	p.run(t, 500*time.Millisecond, nil)
}

// TestZsecCall checks ZyXEL's security in calls: *G3 with a wrong
// password and then the right one, after which the data passes; three
// wrong passwords; the call back of *G4 to the stored number of the
// slot, and of *G5 to the number that the remote gives (S5 erases).
func TestZsecCall(t *testing.T) {
	p := newPair(t)
	p.b.Write([]byte(`ATE0*G3*H0="abc"*H1="Secret"&Z1="5551234"` + "\r"))
	p.a.Write([]byte("ATE0\r"))
	p.run(t, time.Second, nil)

	// *G3
	p.secCall(t)
	p.a.Write([]byte("xyz\r"))
	p.run(t, 3*time.Second, p.has(true, "Error..., try again\r\nPassWord:"))
	p.a.Write([]byte("Secret\r"))
	p.run(t, 3*time.Second, p.has(true, "PassWord:******\r\nCorrect\r\n"))
	p.a.Write([]byte("to B"))
	p.b.Write([]byte("to A"))
	p.run(t, 3*time.Second, func() bool { return p.has(true, "to A")() && p.has(false, "to B")() })
	if strings.Contains(p.outB.String(), "Secret") || strings.Contains(p.outB.String(), "xyz") {
		t.Errorf("the DTE of B sees the password: %q", p.outB.String())
	}
	p.hangupA(t)

	// three wrong passwords: B hangs up
	p.secCall(t)
	for _, pw := range []string{"one", "two"} {
		p.outA.Reset()
		p.a.Write([]byte(pw + "\r"))
		p.run(t, 3*time.Second, p.has(true, "PassWord:"))
	}
	p.a.Write([]byte("three\r"))
	p.run(t, 10*time.Second, func() bool { return p.has(true, "NO CARRIER")() && p.has(false, "NO CARRIER")() })
	p.b.Write([]byte("ATI11\r"))
	p.run(t, 500*time.Millisecond, p.has(false, "Security"))

	// *G4: the call back to the stored number of slot 1
	p.b.Write([]byte("AT*G4\r"))
	p.run(t, 200*time.Millisecond, nil)
	p.secCall(t)
	p.a.Write([]byte("Secret\r"))
	p.run(t, 10*time.Second, func() bool { return p.has(true, "NO CARRIER")() && p.has(false, "NO CARRIER")() })
	p.outA.Reset()
	p.a.Write([]byte("ATA\r"))
	p.run(t, 30*time.Second, func() bool { return p.has(true, "CONNECT")() && strings.Count(p.outB.String(), "CONNECT") == 2 })
	if got := p.b.dialStr; got != "5551234" {
		t.Errorf("B called back %q", got)
	}
	p.outB.Reset()
	p.b.Write([]byte("+++"))
	p.run(t, 1500*time.Millisecond, nil)
	p.b.Write([]byte("ATH\r"))
	p.run(t, 10*time.Second, p.has(true, "NO CARRIER"))
	p.run(t, 500*time.Millisecond, nil)

	// *G5: A gives the number, with a back space
	p.b.Write([]byte("AT*G5\r"))
	p.run(t, 200*time.Millisecond, nil)
	p.secCall(t)
	p.a.Write([]byte("abc\r"))
	p.run(t, 3*time.Second, p.has(true, "Call back phone number:"))
	p.a.Write([]byte("5559\x0888\r"))
	p.run(t, 10*time.Second, func() bool { return p.has(true, "NO CARRIER")() && p.has(false, "NO CARRIER")() })
	if !p.has(true, "number:5559\x0888")() {
		t.Errorf("the echo of the number: %q", p.outA.String())
	}
	p.a.Write([]byte("ATA\r"))
	p.run(t, 30*time.Second, func() bool { return strings.Count(p.outB.String(), "CONNECT") == 2 })
	if got := p.b.dialStr; got != "55588" {
		t.Errorf("B called back %q", got)
	}
}

// TestFIT checks +FIT: class 1, the answerer's +FTH=3 after CED with no
// frame from the DTE ends with ERROR; then +FIT=3,0 hangs up 3 s after
// that result, and +FCLASS is 0 again.
func TestFIT(t *testing.T) {
	p := newPair(t)
	p.runCmds(t, []cmdCase{
		{"AT+FIT=30,1\r", "OK"},
		{"AT+FIT?\r", "+FIT: 30,1"},
		{"AT+FIT=256,0\r", "ERROR"},
	})
	p.a.Write([]byte("AT+FCLASS=1\r"))
	p.b.Write([]byte("AT+FCLASS=1;+FIT=3,0\r"))
	p.run(t, 100*time.Millisecond, nil)
	p.outA.Reset()
	p.outB.Reset()
	p.b.Write([]byte("ATA\r"))
	p.a.Write([]byte("ATD\r"))
	p.run(t, 10*time.Second, p.has(false, "CONNECT"))
	p.outB.Reset()
	p.run(t, 10*time.Second, p.has(false, "ERROR"))
	p.outB.Reset()
	start := p.b.M.Clock()
	p.run(t, 10*time.Second, p.has(false, "NO CARRIER"))
	if ms := (p.b.M.Clock() - start) / 8; ms < 2800 || ms > 3400 {
		t.Errorf("NO CARRIER after %d ms", ms)
	}
	p.run(t, 3*time.Second, nil)
	p.outB.Reset()
	p.b.Write([]byte("AT+FCLASS?\r"))
	p.read()
	if !strings.Contains(p.outB.String(), "\r\n0\r\n") {
		t.Errorf("+FCLASS? %q", p.outB.String())
	}
}
