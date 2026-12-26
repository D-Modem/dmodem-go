// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"github.com/D-Modem/dmodem-go/pump"
	"math"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
)

// TestDialBusy dials into a busy tone: BUSY with X4 (7 with ATV0), and
// NO ANSWER after S7 with X0.
func TestDialBusy(t *testing.T) {
	for _, tc := range []struct{ cmd, want string }{
		{"ATX4\r", "\r\nBUSY\r\n"},
		{"ATX4V0\r", "7\r"},
		{"ATX0S7=8\r", "\r\nNO ANSWER\r\n"},
	} {
		term := New(dmodem.Config{})
		in, out := make([]int16, 160), make([]int16, 160)
		term.Write([]byte("ATE0\r" + tc.cmd + "ATDT5551234\r"))
		n := 0
		got := ""
		for range 15 * 50 {
			for i := range in {
				x := 0.0
				if n%8000 < 4000 {
					x = 1500 * (math.Sin(2*math.Pi*480*float64(n)/8000) + math.Sin(2*math.Pi*620*float64(n)/8000))
				}
				in[i] = int16(x)
				n++
			}
			term.M.Process(in, out)
			term.Tick()
			term.mu.Lock()
			got = string(term.out)
			term.mu.Unlock()
			if strings.HasSuffix(got, tc.want) {
				break
			}
		}
		term.Close()
		if !strings.HasSuffix(got, tc.want) {
			t.Errorf("%q: read %q, want %q at the end", tc.cmd, got, tc.want)
		}
	}
}

// TestDialHold dials to a ';' (OK, the line held), then dials more
// with ATD: the call goes on to CONNECT when the other modem answers.
func TestDialHold(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATE0\rATD5551;\r"))
	p.run(t, 2*time.Second, func() bool { return strings.HasSuffix(p.outA.String(), "OK\r\n\r\nOK\r\n") })
	p.b.Write([]byte("ATE0\rATA\r"))
	p.a.Write([]byte("ATD2\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT") && strings.Contains(p.outB.String(), "CONNECT")
	})
}

// TestCBST checks +CBST: its values, its range, and the frame rate of
// the asynchronous 14400 bit/s.
func TestCBST(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+CBST=?\rAT+CBST=75,0,1;+CBST?\rAT+CBST=72\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+CBST: (0,65,66,68,70,71,75,79,80,81,83),(0,1),(0,1)\r\n\r\nOK\r\n" +
		"\r\n+CBST: 75,0,1\r\n\r\nOK\r\n\r\nERROR\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if r := cbstFrameRate(term.cbst); r != 19200 {
		t.Errorf("frame rate %d, want 19200", r)
	}
}

// TestB2 checks +B2: its range, its value (0, X.75, after a reset) and
// the values that are not in its range (ATZ also sets echo on).
func TestB2(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+B2=?\rAT+B2?\rAT+B2=9;+B2?\rAT+B2=3\rATZ\rAT+B2?\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+B2: (0,5,7,9)\r\n\r\nOK\r\n\r\n+B2: 0\r\n\r\nOK\r\n" +
		"\r\n+B2: 9\r\n\r\nOK\r\n\r\nERROR\r\n\r\nOK\r\nAT+B2?\r\r\n+B2: 0\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestATCK checks ATCK: the key from the characters up to '>', the
// commands after it, ERROR without '<', and the key at power-on.
func TestATCK(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	if term.zkey != link.ZDESDefaultKey() {
		t.Errorf("key at power-on %x", term.zkey)
	}
	term.Write([]byte("ATE0\rATCK<ZyXEL>S102=3\rATCK\r"))
	if got, want := string(term.out), "ATE0\r\r\nOK\r\n\r\nOK\r\n\r\nERROR\r\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if term.zkey != link.ZDESKey("ZyXEL") || term.sreg[sZDES] != 3 {
		t.Errorf("key %x, S102 %d", term.zkey, term.sreg[sZDES])
	}
}

// TestA8E checks +A8E: its range, its value, the values kept for empty
// fields, and the values that are not in its range.
func TestA8E(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+A8E=?\rAT+A8E?\rAT+A8E=,,,1;+A8E?\rAT+A8E=2\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+A8E: (1,6),(1,5),(0),(0,1)\r\n\r\nOK\r\n\r\n+A8E: 1,1,0,0\r\n\r\nOK\r\n" +
		"\r\n+A8E: 1,1,0,1\r\n\r\nOK\r\n\r\nERROR\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestV8Reports calls at V.34 with +A8E=6 (the caller) and +A8E=,5
// (the answerer): V.251's reports of the V.8 session come before
// CONNECT, as the call_v8_reports script of the C++ modem has them.
func TestV8Reports(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATE0X3+MS=34+A8E=6,1\r"))
	p.b.Write([]byte("ATE0+MS=34+A8E=1,5\r"))
	p.run(t, time.Second, func() bool { return strings.Contains(p.outB.String(), "OK") })
	p.outA.Reset()
	p.outB.Reset()
	p.b.Write([]byte("ATA\r"))
	p.a.Write([]byte("ATD\r"))
	p.run(t, 30*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT") && strings.Contains(p.outB.String(), "CONNECT")
	})
	const msg = "C14513942A0D"
	wantA := "\r\n+A8A:1\r\n\r\n+A8M:" + msg + "\r\n\r\n+A8J:1\r\n\r\nCONNECT 33600"
	wantB := "\r\n+A8M:" + msg + "\r\n\r\n+A8J:1\r\n\r\nCONNECT 33600"
	if !strings.HasPrefix(p.outA.String(), wantA) || !strings.HasPrefix(p.outB.String(), wantB) {
		t.Fatalf("A read %q, B read %q", p.outA.String(), p.outB.String())
	}
}

// TestConnectResults checks CONNECT as the C++ modem gives it: the
// numbers of ATV0 by rate, CONNECT alone with ATX0, FAST for PEP, and
// /CVM for V.cvm.
func TestConnectResults(t *testing.T) {
	cases := []struct {
		setup string
		ev    dmodem.Event
		want  string
	}{
		{"ATV0", dmodem.Event{Rate: 2400}, "11\r"},
		{"ATV0", dmodem.Event{Rate: 33600}, "23\r"},
		{"ATV0", dmodem.Event{Rate: 1234}, "1\r"},
		{"ATX0", dmodem.Event{Rate: 33600}, "\r\nCONNECT\r\n"},
		{"AT", dmodem.Event{Rate: 14400, Modulation: pump.PEP}, "\r\nCONNECT FAST\r\n"},
		{"AT\\V1", dmodem.Event{Rate: 14400, Modulation: pump.PEP, Protocol: "LAPM", Compression: "NONE"}, "\r\nCONNECT FAST/LAPM\r\n"},
		{"AT", dmodem.Event{Rate: 4800, Modulation: pump.VCVM}, "\r\nCONNECT 4800/CVM\r\n"},
	}
	for _, c := range cases {
		term := New(dmodem.Config{})
		term.Write([]byte("ATE0" + c.setup[2:] + "\r"))
		term.out = term.out[:0]
		c.ev.Kind = dmodem.EvConnect
		term.event(c.ev)
		if got := string(term.out); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.setup, c.ev, got, c.want)
		}
		term.Close()
	}
}

// TestSVD checks +ASVD and +DSVD: their range, their value and a value
// out of their range.
func TestSVD(t *testing.T) {
	for _, name := range []string{"ASVD", "DSVD"} {
		term := New(dmodem.Config{})
		r := strings.NewReplacer("X", name)
		term.Write([]byte(r.Replace("ATE0\rAT+X=?\rAT+X?\rAT+X=1;+X?\rAT+X=2\r")))
		want := r.Replace("ATE0\r\r\nOK\r\n\r\n+X: (0,1)\r\n\r\nOK\r\n\r\n+X: 0\r\n\r\nOK\r\n" +
			"\r\n+X: 1\r\n\r\nOK\r\n\r\nERROR\r\n")
		if got := string(term.out); got != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
		term.Close()
	}
}

// TestATI checks ATI: the name of the modem, and the statistics of
// ATI6, ATI11 and ATI12 before the first call.
func TestATI(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rATI\rATI11\rATI6\rATI12\r"))
	want := "ATE0\r\r\nOK\r\n\r\nD-Modem Go\r\n\r\nOK\r\n" +
		"\r\nNo Previous Call\r\n\r\nOK\r\n\r\nNo Previous Call\r\n\r\nOK\r\n\r\nNo PEP Call\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestDialNetwork checks a terminal whose host makes the calls: ATD
// asks for the call with EvDial, and a busy network gives BUSY.
func TestDialNetwork(t *testing.T) {
	var number string
	var term *Terminal
	term = New(dmodem.Config{OnEvent: func(e dmodem.Event) {
		if e.Kind == dmodem.EvDial {
			number = e.Text
		}
	}})
	defer term.Close()
	term.Write([]byte("ATE0\rATDT5551234\r"))
	term.M.Process(make([]int16, 160), make([]int16, 160))
	if number != "5551234" {
		t.Fatalf("EvDial %q", number)
	}
	term.M.DialFailed(pump.Busy)
	term.mu.Lock()
	got := string(term.out)
	term.mu.Unlock()
	if !strings.HasSuffix(got, "\r\nBUSY\r\n") {
		t.Errorf("read %q, want BUSY at the end", got)
	}
}
