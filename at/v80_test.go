// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"
)

// TestV80Commands checks +ES, +ESA and +ITF: their ranges, a \N mode
// from +ES and back, and +ITF's <off> above <on>.
func TestV80Commands(t *testing.T) {
	p := newPair(t)
	for _, c := range []struct{ cmd, want string }{
		{"AT+ES?\r", "+ES: 3,0,2\r\n\r\nOK"},
		{"AT+ES=?\r", "+ES: (0-4,6),(0-4),(0-6,8)"},
		{"AT+ES=4,4,6\r", "OK"},
		{"ATS103?\r", "005"},
		{"AT\\N2\r", "OK"},
		{"AT+ES?\r", "+ES: 3,2,4"},
		{"AT+ES=5\r", "ERROR"},
		{"AT+ES=6,,8\r", "OK"},
		{"AT+ES?\r", "+ES: 6,2,8"},
		{"AT+ESA=?\r", "+ESA: (0-2),(0,1),(0,1),(0),(0-2),(0),(0-255),(0-255)"},
		{"AT+ESA=1,,,,2,,22\r", "OK"},
		{"AT+ESA?\r", "+ESA: 1,0,0,0,2,0,22,255"},
		{"AT+ESA=,,,1\r", "ERROR"},
		{"AT+ITF=100,100\r", "ERROR"},
		{"AT+ITF=200,100,5\r", "OK"},
		{"AT+ITF?\r", "+ITF: 200,100,5"},
		{"AT&V\r", "+ES=6,2,8"},
	} {
		p.outA.Reset()
		p.a.Write([]byte(c.cmd))
		p.read()
		if !strings.Contains(p.outA.String(), c.want) {
			t.Errorf("%q: got %q, want %q", c.cmd, p.outA.String(), c.want)
		}
	}
}

// TestCallV80 makes a call in the synchronous access mode of V.80: the
// transparent sub-mode with a SYN that the receiver hunts for, the
// framed sub-mode with FCS-16, the online command state (<EM><ecs>) and
// back, and the end of the carrier (<EM><eot>) on both sides.
func TestCallV80(t *testing.T) {
	p := newPair(t)
	for _, x := range []*Terminal{p.a, p.b} {
		x.Write([]byte("AT+ES=6,0,8\r"))
		x.Write([]byte("AT+ESA=1,0,0,0,1,0,22,255\r"))
	}
	p.a.Write([]byte("ATD123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT") && strings.Contains(p.outB.String(), "CONNECT")
	})
	// the underrun of the SYN
	p.run(t, time.Second, func() bool { return strings.Contains(p.outA.String(), "\x19\xb4\x16") })

	// transparent
	p.outB.Reset()
	p.a.Write([]byte("hello\x19\x5c"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outB.String(), "hello\x19\x5c\x16") })

	// framed, with FCS-16
	p.b.Write([]byte("\x19\xb1"))
	p.run(t, 300*time.Millisecond, nil)
	p.outB.Reset()
	p.a.Write([]byte("\x19\xb1frame one\x19\xb1"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outB.String(), "frame one\x19\xb1") })

	// the online command state, a command after it, and back
	p.outA.Reset()
	p.a.Write([]byte("\x19\xbbATI0\r"))
	p.run(t, 3*time.Second, func() bool {
		s := p.outA.String()
		return strings.Contains(s, "\x19\xbb") && strings.Contains(s, "OK") && strings.Count(s, "OK") >= 2
	})
	p.a.Write([]byte("ATO\r"))
	p.run(t, 300*time.Millisecond, nil)
	p.outB.Reset()
	p.a.Write([]byte("two\x19\xb1"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outB.String(), "two\x19\xb1") })

	// the end of the carrier: confirmed on A, seen on B
	p.outA.Reset()
	p.outB.Reset()
	p.a.Write([]byte("\x19\xba"))
	p.run(t, 10*time.Second, func() bool {
		a := p.outA.String()
		return strings.Contains(a, "\x19\xba") && strings.Contains(a, "NO CARRIER") && strings.Contains(p.outB.String(), "NO CARRIER")
	})
	if !strings.Contains(p.outB.String(), "\x19\xba") {
		t.Errorf("B read %q, want the end of the carrier in band", p.outB.String())
	}
}
