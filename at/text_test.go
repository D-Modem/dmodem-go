// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestTextCommandsOffline runs the commands of the text telephones
// without a call: their queries, ranges, settings and bad values.
func TestTextCommandsOffline(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+MV18S?;+MBAUDOT?;+MV18AM?;+MV18R?;+MV18P?\r" +
		"AT+MV18S=?;+MBAUDOT=?\r" +
		"AT+MV18S=5,,,1,0;+MV18S?;+MS?\r" +
		"AT+MBAUDOT=50,1300,2100,1;+MBAUDOT?\r" +
		"AT+MV18AM=\"Hi; GA\";+MV18AM?\r" +
		"AT+MBAUDOT=60\rAT+MV18S=8\rAT+MV18R=2\rAT+MV18S=0;+MS?\r"))
	want := "ATE0\r\r\nOK\r\n" +
		"\r\n+MV18S: 0,0,0,0,1\r\n\r\n+MBAUDOT: 45,1400,1800,0\r\n\r\n+MV18AM: \"\"\r\n\r\n+MV18R: 0\r\n\r\n+MV18P: 2\r\n\r\nOK\r\n" +
		"\r\n+MV18S: (0-7),(0-7),(0,1),(0,1),(0-2)\r\n\r\n+MBAUDOT: (45,50,75,100),(300-3400),(300-3400),(0,1)\r\n\r\nOK\r\n" +
		"\r\n+MV18S: 5,0,0,1,0\r\n\r\n+MS: V21TXT\r\n\r\nOK\r\n" +
		"\r\n+MBAUDOT: 50,1300,2100,1\r\n\r\nOK\r\n" +
		"\r\n+MV18AM: \"Hi; GA\"\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n\r\nERROR\r\n\r\nERROR\r\n\r\n+MS: V92\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if s := term.text.set; s.Baud100 != 5000 || !s.ITA2 || !s.AnswerMsg || s.Probe || s.Msg != "Hi; GA" {
		t.Errorf("settings %+v", s)
	}
}

// TestV18Call runs the automoding of V.18 (A, with +MV18R=1) against a
// V.21 text telephone (B): A reports the mode found before CONNECT,
// and the text goes both ways.
func TestV18Call(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT+MV18S=1;+MV18R=1;D123\r"))
	p.b.Write([]byte("AT+MS=V21TXT;+MV18S?;A\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 300\r") && strings.Contains(p.outB.String(), "CONNECT 300\r")
	})
	if !strings.Contains(p.outA.String(), "\r\n+MV18R: 5\r\n\r\nCONNECT 300\r") {
		t.Errorf("A got %q, want +MV18R: 5 before CONNECT", p.outA.String())
	}
	if p.a.modul != pump.V18 {
		t.Errorf("A's modulation %v", p.a.modul)
	}
	p.a.Write([]byte("hello\r"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outB.String(), "hello") })
	p.b.Write([]byte("ga sk\r"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outA.String(), "ga sk") })
}
