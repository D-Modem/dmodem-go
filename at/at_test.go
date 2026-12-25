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
	"github.com/D-Modem/dmodem-go/link"
)

// pair is two terminals on one line, run frame by frame.
type pair struct {
	a, b       *Terminal
	outA, outB bytes.Buffer // what each DTE read
	ia, ib     []int16
}

// newPair makes two terminals and starts the goroutines that read their
// DTE sides.
func newPair(t *testing.T) *pair {
	p := &pair{a: New(dmodem.Config{}), b: New(dmodem.Config{}), ia: make([]int16, 160), ib: make([]int16, 160)}
	t.Cleanup(func() { p.a.Close(); p.b.Close() })
	return p
}

// read moves all that each terminal has for its DTE into the buffers.
func (p *pair) read() {
	for _, x := range []struct {
		t *Terminal
		b *bytes.Buffer
	}{{p.a, &p.outA}, {p.b, &p.outB}} {
		x.t.mu.Lock()
		x.b.Write(x.t.out)
		x.t.out = x.t.out[:0]
		x.t.mu.Unlock()
	}
}

// run runs frames until cond is true or the limit passes.
func (p *pair) run(t *testing.T, limit time.Duration, cond func() bool) {
	t.Helper()
	oa, ob := make([]int16, 160), make([]int16, 160)
	for range int(limit / (20 * time.Millisecond)) {
		p.a.M.Process(p.ia, oa)
		p.b.M.Process(p.ib, ob)
		p.a.Tick()
		p.b.Tick()
		copy(p.ib, oa)
		copy(p.ia, ob)
		p.read()
		if cond != nil && cond() {
			return
		}
	}
	if cond == nil {
		return
	}
	t.Fatalf("timeout: A read %q, B read %q", p.outA.String(), p.outB.String())
}

// TestCommands checks a few commands and their results.
func TestCommands(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\r"))
	p.a.Write([]byte("ATE0V0\r"))
	p.a.Write([]byte("ATS7=30S7?\r"))
	p.a.Write([]byte("AT+MS=V22\r"))
	p.a.Write([]byte("AT+MS?\r"))
	p.a.Write([]byte("ATX\x08Q0\r"))
	p.a.Write([]byte("ATK\r"))
	p.read()
	want := "AT\r\r\nOK\r\nATE0V0\r0\r" + "\r\n030\r\n0\r" + "0\r" + "\r\n+MS: V22\r\n0\r" + "0\r" + "4\r"
	if got := p.outA.String(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// TestLinkCommands checks the error correction and compression
// commands and the link configuration that they make for the caller
// and the answerer.
func TestLinkCommands(t *testing.T) {
	type side struct{ ec, mnp, first, req bool }
	cases := []struct {
		cmd, res    string
		caller, ans side
		comp        int // Comp42 (V.42bis)
		mnp5        bool
	}{
		{"AT", "OK", side{true, true, false, false}, side{true, true, false, false}, 3, true},
		{"AT\\N0", "OK", side{}, side{}, 0, false},
		{"AT\\N1", "OK", side{}, side{}, 0, false},
		{"AT\\N2", "OK", side{true, true, false, true}, side{true, true, false, true}, 3, true},
		{"AT\\N4%C0", "OK", side{true, false, false, true}, side{true, false, false, true}, 0, false},
		{"AT\\N5", "OK", side{false, true, true, true}, side{false, true, false, true}, 3, true},
		{"AT%C1", "OK", side{true, true, false, false}, side{true, true, false, false}, 0, true},
		{"AT%C2", "OK", side{true, true, false, false}, side{true, true, false, false}, 3, false},
		{"AT%C9", "ERROR", side{true, true, false, false}, side{true, true, false, false}, 3, true},
		{"AT+ES=3,0,2", "OK", side{true, true, false, false}, side{true, true, false, false}, 3, true},
		{"AT+ES=3,3,5", "OK", side{true, false, false, true}, side{true, false, false, true}, 3, false},
		{"AT+ES=4,4,6", "OK", side{false, true, true, true}, side{false, true, false, true}, 3, true},
		{"AT+ES=4,4,7", "ERROR", side{true, true, false, false}, side{true, true, false, false}, 3, true},
		{"AT+DS=1", "OK", side{true, true, false, false}, side{true, true, false, false}, 2, true},
		{"AT+DS=2", "OK", side{true, true, false, false}, side{true, true, false, false}, 1, true},
		{"AT+DS=0", "OK", side{true, true, false, false}, side{true, true, false, false}, 0, true},
		{"AT+DS=4", "ERROR", side{true, true, false, false}, side{true, true, false, false}, 3, true},
	}
	for _, tc := range cases {
		term := New(dmodem.Config{})
		term.Write([]byte("ATE0\r" + tc.cmd + "\r"))
		term.mu.Lock()
		out, lcc, lca := string(term.out), term.linkConfig(true), term.linkConfig(false)
		term.mu.Unlock()
		term.Close()
		if !strings.HasSuffix(out, "\r\n"+tc.res+"\r\n") {
			t.Errorf("%s: got %q, want %s", tc.cmd, out, tc.res)
		}
		for _, x := range []struct {
			who  string
			lc   link.Config
			want side
		}{{"caller", lcc, tc.caller}, {"answerer", lca, tc.ans}} {
			got := side{x.lc.EC, x.lc.MNP, x.lc.MNPFirst, x.lc.Required}
			if got != x.want {
				t.Errorf("%s %s: got %+v, want %+v", tc.cmd, x.who, got, x.want)
			}
			if x.lc.EC || x.lc.MNP {
				if x.lc.Comp42 != tc.comp || x.lc.MNP5 != (tc.mnp5 && x.lc.MNP) {
					t.Errorf("%s %s: got Comp42 %d, MNP5 %v", tc.cmd, x.who, x.lc.Comp42, x.lc.MNP5)
				}
			}
		}
	}
	// The queries show the settings.
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\r"))
	term.Write([]byte("AT\\N4+DS=1\rAT+ES?\rAT+DS?\r"))
	term.Write([]byte("AT+DS44=2,,,1024\rAT+DS44?\rAT+DS44=?\rAT+DS44=0,0,0,100\r"))
	term.Write([]byte("AT+DSZ?\rAT+DSZ=1,0\rAT+DSZ?\rAT+DSZ=?\rAT+DSZ=2\r"))
	term.Write([]byte("AT+VARCZ?\rAT+VARCZ=1\rAT+VARCZ?\rAT+VARCZ=?\rAT+VARCZ=3\r"))
	// ATO2 is not a form of ATO; ATO3 offline: no carrier.
	term.Write([]byte("ATO2\rATO3\r"))
	want := "ATE0\r\r\nOK\r\n\r\nOK\r\n\r\n+ES: 3,3,5\r\n\r\nOK\r\n\r\n+DS: 1,0,2048,34\r\n\r\nOK\r\n" +
		"\r\nOK\r\n\r\n+DS44: 2,0,0,1024,4096,255,255,12288,12288\r\n\r\nOK\r\n" +
		"\r\n+DS44: (0-3),(0,1),(0,1),(256-65535),(256-65535),(32-255),(32-255),(512-65535),(512-65535)\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n" +
		"\r\n+DSZ: 1,1\r\n\r\nOK\r\n\r\nOK\r\n\r\n+DSZ: 1,0\r\n\r\nOK\r\n" +
		"\r\n+DSZ: (0,1),(0,1)\r\n\r\nOK\r\n\r\nERROR\r\n" +
		"\r\n+VARCZ: 2\r\n\r\nOK\r\n\r\nOK\r\n\r\n+VARCZ: 1\r\n\r\nOK\r\n" +
		"\r\n+VARCZ: (0-2)\r\n\r\nOK\r\n\r\nERROR\r\n" +
		"\r\nERROR\r\n\r\nNO CARRIER\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestCall dials from A to B, moves data both ways, escapes to command
// mode, goes back online and hangs up.
func TestCall(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\\V1D123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 2400/LAPM/ZSTD\r") && strings.Contains(p.outB.String(), "CONNECT 2400\r")
	})
	p.run(t, 300*time.Millisecond, nil)
	p.outA.Reset()
	p.outB.Reset()
	p.a.Write([]byte("hello from A"))
	p.b.Write([]byte("hello from B"))
	p.run(t, 5*time.Second, func() bool {
		return p.outB.String() == "hello from A" && p.outA.String() == "hello from B"
	})

	// The escape: a guard time, +++ and a guard time.
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("ATO\r"))
	p.a.Write([]byte("more"))
	p.outB.Reset()
	p.run(t, 3*time.Second, func() bool { return p.outB.String() == "more" })

	// The hang up: B loses the carrier.
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.a.Write([]byte("ATH\r"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outB.String(), "NO CARRIER") })
}

// TestCallRequired checks that \N4 ends a call to a modem without
// V.42, that \N3 (auto) connects to it without error correction, and
// that \N5 connects with MNP.
func TestCallRequired(t *testing.T) {
	for _, tc := range []struct {
		mode, answer, want string
	}{
		{"\\N3", "\\N0", "CONNECT 2400/NONE\r"},
		{"\\N4", "\\N0", "NO CARRIER"},
		{"\\N5", "", "CONNECT 2400/MNP/MNP7\r"},
		{"%C2", "\\N5", "CONNECT 2400/MNP\r"},
	} {
		t.Run(tc.mode+tc.answer, func(t *testing.T) {
			p := newPair(t)
			p.a.Write([]byte("AT\\V1" + tc.mode + "D123\r"))
			p.b.Write([]byte("AT" + tc.answer + "A\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outA.String(), tc.want) })
		})
	}
}

// TestCallCompression checks +DS, +DS44 and +DSZ: zstd when both offer
// it, V.44 when one side has no zstd, V.42bis when one side has no V.44
// and no zstd, no compression when the two have nothing in common, and
// the end of the call when <need> 1 is not met. zstd meets the <need>
// of +DS44, as in the C++ modem.
func TestCallCompression(t *testing.T) {
	for _, tc := range []struct {
		a, b, want string
	}{
		{"", "", "CONNECT 2400/LAPM/ZSTD\r"},
		{"+DSZ=1,0;", "", "CONNECT 2400/LAPM/ZSTD\r"},
		{"+DSZ=0;", "", "CONNECT 2400/LAPM/V44\r"},
		{"", "+DSZ=0;", "CONNECT 2400/LAPM/V44\r"},
		{"+DS44=0;", "", "CONNECT 2400/LAPM/ZSTD\r"},
		{"+DSZ=0;+DS44=0;", "", "CONNECT 2400/LAPM/V42bis\r"},
		{"+DSZ=0;", "+DS44=0;", "CONNECT 2400/LAPM/V42bis\r"},
		{"+DSZ=0;+DS=0;", "+DS44=0;", "CONNECT 2400/LAPM\r"},
		{"+DSZ=0;+DS44=3,1;", "+DS44=0;", "NO CARRIER"},
		{"+DS44=3,1;", "+DS44=0;", "CONNECT 2400/LAPM/ZSTD\r"},
		{"+DSZ=0;+DS=3,1;", "+DS=0;", "CONNECT 2400/LAPM/V44\r"},
		{"+DS=3,1;", "%C0", "NO CARRIER"},
	} {
		t.Run(tc.a+"/"+tc.b, func(t *testing.T) {
			p := newPair(t)
			p.a.Write([]byte("AT\\V1" + tc.a + "D123\r"))
			p.b.Write([]byte("AT" + tc.b + "A\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outA.String(), tc.want) })
			if strings.Contains(p.outA.String(), "CONNECT") && tc.want == "NO CARRIER" {
				t.Errorf("A connected: %q", p.outA.String())
			}
		})
	}
}

// TestCallV32 checks +MS with V.32bis and its rate limits: the call
// connects at the fastest rate that both sides allow.
func TestCallV32(t *testing.T) {
	for _, tc := range []struct {
		a, b, want string
	}{
		{"+MS=V32B", "+MS=V32B", "CONNECT 14400/LAPM/ZSTD\r"},
		{"+MS=V32B,1,4800,9600", "+MS=V32B", "CONNECT 9600/LAPM/ZSTD\r"},
		{"+MS=V32", "+MS=V32B", "CONNECT 9600/LAPM/ZSTD\r"},
	} {
		t.Run(tc.a, func(t *testing.T) {
			p := newPair(t)
			p.a.Write([]byte("AT\\V1" + tc.a + ";D123\r"))
			p.b.Write([]byte("AT" + tc.b + ";A\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outA.String(), tc.want) })
		})
	}
}

// TestFaxCommands checks the class 1 commands without a call.
func TestFaxCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FTM=146\rAT+FCLASS=?\rAT+FCLASS=1\rAT+FCLASS?\rAT+FTM=?\rAT+FAR=1;+FAR?\rAT+FRH=3\r"))
	want := "ATE0\r\r\nOK\r\n\r\nERROR\r\n\r\n0,1,1.0,2,2.0,6,8\r\n\r\nOK\r\n\r\nOK\r\n\r\n1\r\n\r\nOK\r\n" +
		"\r\n24,48,72,73,74,96,97,98,121,122,145,146\r\n\r\nOK\r\n\r\n1\r\n\r\nOK\r\n\r\nERROR\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestClass10Commands checks +FCLASS=1.0 and +F34 (T.31 class 1.0), as
// the at script of the C++ modem does.
func TestClass10Commands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FCLASS=1.0;+FCLASS?;+F34?;+F34=?\rAT+F34=12,2,1;+F34?;+F34=15\rAT+F34=,,,1,1;+F34?\rAT+FTH=?\rATZ+F34?\r"))
	want := "ATE0\r\r\nOK\r\n" +
		"\r\n1.0\r\n\r\n14,1,0,14,1\r\n\r\n(0-14),(0-14),(0-2),(0-14),(0-14)\r\n\r\nOK\r\n" +
		"\r\n12,2,1,14,1\r\n\r\nERROR\r\n" +
		"\r\n12,2,1,1,1\r\n\r\nOK\r\n" +
		"\r\n3\r\n\r\nOK\r\n" +
		"\r\n14,1,0,14,1\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestFaxCall dials a fax machine in class 1 and runs phase B as fax
// software does: the DIS comes to the DTE, the DTE sends DCS and TCF,
// and the CFR comes.
func TestFaxCall(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	m := fax.New(fax.Config{Ident: "+1 555 0199"})
	var out bytes.Buffer
	in, o1, o2 := make([]int16, 160), make([]int16, 160), make([]int16, 160)
	// run runs the line until the DTE has read want, and returns what
	// it read.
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
	// frames reads frames with +FRH=3 to the final one, and returns
	// the control field of each.
	frames := func(implied bool) []byte {
		t.Helper()
		var fcf []byte
		for {
			if !implied {
				term.Write([]byte("AT+FRH=3\r"))
			}
			implied = false
			s := run("\x10\x03\r\nOK\r\n")
			i := strings.Index(s, "CONNECT\r\n")
			if i < 0 || len(s) < i+12 {
				t.Fatalf("frame %q", s)
			}
			f := s[i+9:]
			fcf = append(fcf, f[2]&0xfe)
			if f[1]&0x10 != 0 {
				return fcf
			}
		}
	}
	term.Write([]byte("ATE0\rAT+FCLASS=1\rATD\r"))
	if fcf := frames(true); fcf[len(fcf)-1] != 0x80 {
		t.Fatalf("frames %x, want a DIS last", fcf)
	}
	// DCS: V.17 14400, fine, MR, 0 ms; then 1.5 s of zeros
	term.Write([]byte("AT+FTS=8\r"))
	run("OK\r\n")
	term.Write([]byte("AT+FTH=3\r"))
	run("CONNECT\r\n")
	term.Write([]byte{0xff, 0x13, 0x83, 0x00, 0xe2, 0x70, 0x10, 0x03})
	run("OK\r\n")
	term.Write([]byte("AT+FTS=8\r"))
	run("OK\r\n")
	term.Write([]byte("AT+FTM=145\r"))
	run("CONNECT\r\n")
	term.Write(append(make([]byte, 2700), 0x10, 0x03))
	run("OK\r\n")
	if fcf := frames(false); fcf[len(fcf)-1] != 0x84 {
		t.Fatalf("frames %x, want a CFR", fcf)
	}
	term.Write([]byte("ATH\r"))
	run("OK\r\n")
}

// TestV92Commands checks the V.92 commands: +PMH, +PMHT, +PIG and +PCW
// keep their values (the hold that we grant goes to the modem at the
// call), and +PMHR gives ERROR without a V.92 call.
func TestV92Commands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+PMH?;+PMHT?\rAT+PMHT=?\rAT+PMHT=14\rAT+PMH=1;+PMHT=9;+PMH?;+PMHT?\rAT+PIG?;+PCW?;+PCW=0;+PCW?\rAT+PMHR\rAT+PMHR=5\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+PMH: 0\r\n\r\n+PMHT: 5\r\n\r\nOK\r\n\r\n+PMHT: (0-13)\r\n\r\nOK\r\n\r\nERROR\r\n" +
		"\r\n+PMH: 1\r\n\r\n+PMHT: 9\r\n\r\nOK\r\n\r\n+PIG: 1\r\n\r\n+PCW: 2\r\n\r\n+PCW: 0\r\n\r\nOK\r\n\r\nERROR\r\n\r\nERROR\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	term.startCall(true)
	if term.M.S.MohT1 != 0 {
		t.Errorf("+PMH=1: the modem grants T1 code %d", term.M.S.MohT1)
	}
}

// TestCallVCVM calls with V.cvm (+MS=VCVM): CONNECT at the coded rate
// with /CVM, +CVM? with the figures of the connection, S44 and S45 read
// only.
func TestCallVCVM(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("AT\\V1+MS=VCVM;+CVM?;D123\r"))
	p.b.Write([]byte("AT+MS=VCVM;A\r"))
	p.run(t, 60*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 3500/CVM/LAPM/ZSTD\r") &&
			strings.Contains(p.outB.String(), "CONNECT 3500/CVM\r")
	})
	if !strings.Contains(p.outA.String(), "+CVM: 63,8000,0\r\n") {
		t.Errorf("+CVM? before the call: %q", p.outA.String())
	}
	p.run(t, 300*time.Millisecond, nil)
	p.outA.Reset()
	p.run(t, 1500*time.Millisecond, nil)
	p.a.Write([]byte("+++"))
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "OK") })
	p.outA.Reset()
	p.a.Write([]byte("ATE0\rAT+CVM?\rATS44?S45?\rATS44=3\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+CVM: 63,8000,0\r\n\r\n+CVM: 4000,4000,3500,3500,20.0,16,16,7/8,0,0\r\n\r\nOK\r\n" +
		"\r\n016\r\n\r\n000\r\n\r\nOK\r\n\r\nERROR\r\n"
	p.run(t, 3*time.Second, func() bool { return strings.Contains(p.outA.String(), "ERROR") })
	if got := p.outA.String(); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestCVM checks +CVM without a call: its range, its value, and the
// values that are not in its range.
func TestCVM(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+CVM=?\rAT+CVM=31,16000;+CVM?\rAT+CVM=64\rAT+CVM=,9600\r"))
	want := "ATE0\r\r\nOK\r\n\r\n+CVM: (0-63),(8000,16000),(0,1)\r\n\r\nOK\r\n\r\n+CVM: 31,16000,0\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n\r\nERROR\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestMNP10Commands checks the commands of MNP 10 and S113, the link
// configuration that they make, and the dial modifiers K, J and O.
func TestMNP10Commands(t *testing.T) {
	cases := []struct {
		cmd, dial, res string
		caller         bool
		want           link.Config // (the MNP 10 fields alone)
		start          int         // *H of the call
	}{
		{"AT", "", "OK", true, link.Config{MNP10: true, MNP10Lowest: 2}, 0},
		{"ATS113=1", "", "OK", true, link.Config{MNP10: true, MNP10NoExt: true, MNP10Lowest: 2}, 0},
		{"ATS113=0", "", "OK", true, link.Config{MNP10NoExt: true, MNP10Lowest: 2}, 0},
		{"AT\\N4", "", "OK", true, link.Config{MNP10Lowest: 2}, 0},
		{"AT-Q1)M1@M12:T190*H2", "", "OK", true,
			link.Config{MNP10: true, MNP10Lowest: 1, MNP10Cellular: true, MNP10Level: 12, MNP10NoT19: true}, 2},
		{"AT-Q3", "", "ERROR", true, link.Config{MNP10: true, MNP10Lowest: 2}, 0},
		{"AT@M37", "", "ERROR", true, link.Config{MNP10: true, MNP10Lowest: 2}, 0},
		{"AT+MS=V32B,1,0,9600", "", "OK", true, link.Config{MNP10: true, MNP10Lowest: 2, MNP10Top: 9600}, 0},
		{"AT", "K5551212", "OK", true, link.Config{MNP10: true, MNP10Lowest: 2, MNP10Cellular: true}, 0},
		{"AT", "5551212J", "OK", true, link.Config{MNP10: true, MNP10Lowest: 2}, 1},
		{"AT", "O5551212", "OK", true, link.Config{MNP10: true, MNP10Lowest: 2, MNP10Cellular: true, MNP10Level: 18}, 1},
		// (the answerer has no dial modifiers)
		{"AT", "O5551212", "OK", false, link.Config{MNP10: true, MNP10Lowest: 2}, 0},
	}
	for _, tc := range cases {
		term := New(dmodem.Config{})
		term.Write([]byte("ATE0\r" + tc.cmd + "\r"))
		term.mu.Lock()
		term.dialStr = tc.dial
		out, lc := string(term.out), term.linkConfig(tc.caller)
		dm := mnp10DialMods(tc.dial)
		term.mu.Unlock()
		term.Close()
		if !strings.HasSuffix(out, "\r\n"+tc.res+"\r\n") {
			t.Errorf("%s: got %q, want %s", tc.cmd, out, tc.res)
		}
		got := link.Config{MNP10: lc.MNP10, MNP10Cellular: lc.MNP10Cellular, MNP10Lowest: lc.MNP10Lowest,
			MNP10Level: lc.MNP10Level, MNP10NoT19: lc.MNP10NoT19, MNP10NoExt: lc.MNP10NoExt,
			MNP10Long: lc.MNP10Long, MNP10Top: lc.MNP10Top}
		if got != tc.want {
			t.Errorf("%s %q: got %+v\nwant %+v", tc.cmd, tc.dial, got, tc.want)
		}
		start := term.sreg[sM10Start]
		if tc.caller && dm.start >= 0 {
			start = dm.start
		}
		if start != tc.start {
			t.Errorf("%s %q: *H %d, want %d", tc.cmd, tc.dial, start, tc.start)
		}
		if dm.reliable && tc.caller && !lc.MNPFirst {
			t.Errorf("%s %q: O without MNP first", tc.cmd, tc.dial)
		}
	}
}

// TestVARCCommands checks +VARCBIS, +VARC and the 2W names of +MS: the
// answers, the ranges, and the settings kept for a call.
func TestVARCCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\r"))
	term.Write([]byte("AT+VARCBIS?\rAT+VARCBIS=2,1\rAT+VARCBIS?\rAT+VARCBIS=?\rAT+VARCBIS=4\r"))
	term.Write([]byte("AT+VARC=?\rAT+VARC=3700,90,8\rAT+VARC?\rAT+VARC=100\rAT+VARC=,,25\rAT+VARC?\r"))
	term.Write([]byte("AT+MS=VARCQ2W\rAT+MS?\r"))
	want := "ATE0\r\r\nOK\r\n" +
		"\r\n+VARCBIS: 0,0\r\n\r\nOK\r\n\r\nOK\r\n\r\n+VARCBIS: 2,1\r\n\r\nOK\r\n" +
		"\r\n+VARCBIS: (0-3),(0,1)\r\n\r\nOK\r\n\r\nERROR\r\n" +
		"\r\n+VARC: (0,250-128000),(0-99),(0-24)\r\n\r\nOK\r\n\r\nOK\r\n\r\n+VARC: 3700,90,8\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n\r\nERROR\r\n\r\n+VARC: 3700,90,8\r\n\r\nOK\r\n" +
		"\r\nOK\r\n\r\n+MS: VARCQ\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if term.varcbis != [2]int{2, 1} || !term.msTwoWire || term.varcAsk != [3]int{3700, 90, 8} {
		t.Errorf("settings: %v %v %v", term.varcbis, term.msTwoWire, term.varcAsk)
	}
}

// TestHayesRegister checks S46: the Hayes private sets of the XID, with
// LAPM only.
func TestHayesRegister(t *testing.T) {
	cases := []struct {
		cmd  string
		want byte
	}{
		{"AT", 0},
		{"ATS46=138", link.HayesS46LAPMComp},
		{"ATS46=136", link.HayesS46LAPM},
		{"ATS46=138\\N1", 0},
	}
	for _, tc := range cases {
		term := New(dmodem.Config{})
		term.Write([]byte("ATE0\r" + tc.cmd + "\r"))
		term.mu.Lock()
		lc := term.linkConfig(true)
		term.mu.Unlock()
		term.Close()
		if lc.Hayes != tc.want {
			t.Errorf("%s: Hayes %d, want %d", tc.cmd, lc.Hayes, tc.want)
		}
	}
}

// TestDiagCommands checks AT&V1 and AT#UD before a call: their lines and
// OK.
func TestDiagCommands(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATE0\rAT&V1\rAT#ud\r"))
	p.read()
	want := "ATE0\r\r\nOK\r\n" + "\r\nNo Previous Call\r\n\r\nOK\r\n" +
		"\r\nDIAG <2A4D3263 0=10>\r\nDIAG <2A4D3263 1=0>\r\nDIAG <2A4D3263 60=1>\r\n\r\nOK\r\n"
	if got := p.outA.String(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
