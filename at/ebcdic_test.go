// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go/ebcdic"
)

// TestDEBC checks +DEBC: its range, an EBCDIC command line found from
// its "AT" (the echo and OK in EBCDIC), ASCII again, and <mode> 0 and 2.
func TestDEBC(t *testing.T) {
	p := newPair(t)
	cp := ebcdic.New(ebcdic.DefaultPage)
	e := func(s string) string { return string(cp.OutBytes([]byte(s))) }
	for _, c := range []struct{ cmd, want string }{
		{"AT+DEBC?\r", "+DEBC: 1,0,37"},
		{"AT+DEBC=?\r", "+DEBC: (0-2),(0,1),(37,273,275,277,278,280,284,285,297,500,871,1047)"},
		{"AT+DEBC=,,38\r", "ERROR"},
		{e("ATI0\r"), e("ATI0\r\r\nD-Modem Go\r\n\r\nOK\r\n")},
		{e("AT+DEBC?\r"), e("+DEBC: 1,0,37")},
		{"ATI0\r", "ATI0\r\r\nD-Modem Go\r\n\r\nOK\r\n"},
		{"AT+DEBC=2\r", "OK"},
		{e("AT\r"), e("AT\r\r\nOK\r\n")},
		{e("AT+DEBC=0\r"), e("OK")},
		{"AT\r", "AT\r\r\nOK\r\n"},
		{e("AT\r"), ""},
		{"AT&V\r", "+DEBC=0,0,37"},
	} {
		p.outA.Reset()
		p.a.Write([]byte(c.cmd))
		p.read()
		if !strings.Contains(p.outA.String(), c.want) || c.want == "" && p.outA.Len() > len(c.cmd) {
			t.Errorf("%q: got %q, want %q", c.cmd, p.outA.String(), c.want)
		}
	}
}

// TestCallDEBC makes a call with an EBCDIC DTE whose data changes too
// (+DEBC=1,1): CONNECT in EBCDIC, its data as ISO 8859-1 to the remote
// and back, and the escape in EBCDIC.
func TestCallDEBC(t *testing.T) {
	p := newPair(t)
	cp := ebcdic.New(500)
	e := func(s string) string { return string(cp.OutBytes([]byte(s))) }
	p.a.Write([]byte("AT+DEBC=1,1,500\r"))
	p.a.Write([]byte(e("ATD123\r")))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), e("CONNECT")) && strings.Contains(p.outB.String(), "CONNECT")
	})
	p.run(t, 300*time.Millisecond, nil)
	p.outA.Reset()
	p.outB.Reset()
	p.a.Write([]byte(e("hello from A")))
	p.b.Write([]byte("hello from B"))
	p.run(t, 5*time.Second, func() bool {
		return p.outB.String() == "hello from A" && p.outA.String() == e("hello from B")
	})
	// the escape: S2 in EBCDIC
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte(e("+++")))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), e("OK")) })
}
