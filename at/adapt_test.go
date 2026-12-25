// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// TestFaaCommands checks +FAA: its values, its range, and ATZ.
func TestFaaCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FAA=?\rAT+FAA=1;+FAA?\rAT+FAA=2\rATZ\rAT+FAA?\r"))
	want := "ATE0\r\r\nOK\r\n\r\n0,1\r\n\r\nOK\r\n\r\n1\r\n\r\nOK\r\n\r\nERROR\r\n\r\nOK\r\n" +
		"AT+FAA?\r\r\n0\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestAdaptiveFax answers a fax machine with +FAA=1 in data mode, and
// in V.34 (the machine's V.8 CM) too: FAX, then the CONNECT of the
// implied +FTH=3, and the DIS that the DTE sends gets to the machine
// (its DCS comes back).
func TestAdaptiveFax(t *testing.T) {
	for _, tc := range []struct {
		name, ms string
		v34      bool
	}{
		{"CNG", "", false},
		{"V.8", "AT+MS=V34\r", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := New(dmodem.Config{Log: t.Logf})
			defer term.Close()
			sent := false
			m := fax.New(fax.Config{Sending: true, Ident: "+1 555 0199", ECM: tc.v34, V34: tc.v34,
				NextPage: func() *t4.Page {
					if sent {
						return nil
					}
					sent = true
					page := t4.NewPage(t4.Width, true)
					page.AddRow(make([]byte, t4.Stride(t4.Width)))
					return page
				}})
			var out bytes.Buffer
			in, o1, o2 := make([]int16, 160), make([]int16, 160), make([]int16, 160)
			run := func(want string) string {
				t.Helper()
				for range 50 * 20 {
					term.M.Process(in, o1)
					m.Process(o1, o2)
					copy(in, o2)
					term.Tick()
					term.mu.Lock()
					out.Write(term.out)
					term.out = term.out[:0]
					term.mu.Unlock()
					if s := out.String(); strings.Contains(s, want) {
						out.Reset()
						return s
					}
				}
				t.Fatalf("no %q: read %q", want, out.String())
				return ""
			}
			term.Write([]byte("ATE0\r" + tc.ms + "AT+FAA=1\rATA\r"))
			if s := run("CONNECT\r\n"); !strings.Contains(s, "\r\nFAX\r\n\r\nCONNECT\r\n") {
				t.Fatalf("read %q, want FAX then CONNECT", s)
			}
			// DIS: V.17, fine, MR; the final frame
			term.Write([]byte{0xff, 0x13, 0x80, 0x00, 0xee, 0x70, 0x10, 0x03})
			run("OK\r\n")
			for {
				term.Write([]byte("AT+FRH=3\r"))
				s := run("\x10\x03\r\nOK\r\n")
				i := strings.Index(s, "CONNECT\r\n")
				if i < 0 || len(s) < i+12 {
					t.Fatalf("frame %q", s)
				}
				if f := s[i+9:]; f[1]&0x10 != 0 {
					if f[2]&0xfe != 0x82 {
						t.Fatalf("read %q, want a DCS", s)
					}
					break
				}
			}
			term.mu.Lock()
			fc := term.fclass
			term.mu.Unlock()
			if fc != 1 {
				t.Errorf("+FCLASS %d, want 1", fc)
			}
		})
	}
}

// TestAdaptiveData answers a data caller with +FAA=1: DATA, then
// CONNECT. From class 6 it is CONNECT alone, and class 6 stays.
func TestAdaptiveData(t *testing.T) {
	for _, tc := range []struct{ name, b, want string }{
		{"data mode", "AT+FAA=1\r", "\r\nDATA\r\n\r\nCONNECT 2400\r\n"},
		{"class 6", "AT+FCLASS=6\r", "\r\nOK\r\n\r\nCONNECT 2400\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPair(t)
			p.a.Write([]byte("ATE0\rATD\r"))
			p.b.Write([]byte("ATE0\r" + tc.b + "ATA\r"))
			p.run(t, 20*time.Second, func() bool { return strings.Contains(p.outB.String(), "CONNECT") })
			if s := p.outB.String(); !strings.HasSuffix(s, tc.want) {
				t.Fatalf("B read %q, want %q at the end", s, tc.want)
			}
			p.b.mu.Lock()
			fc, fd := p.b.fclass, p.b.faxData
			p.b.mu.Unlock()
			if fd || (tc.name == "class 6" && fc != 6) {
				t.Errorf("+FCLASS %d, fax data %v", fc, fd)
			}
		})
	}
}
