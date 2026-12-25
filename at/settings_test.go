// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// runLines writes command lines to a new terminal with no echo and
// returns what it sent after ATE0's OK.
//
//   - lines: the command lines, each without its CR.
func runLines(t *testing.T, term *Terminal, lines ...string) string {
	t.Helper()
	term.out = nil
	for _, l := range lines {
		term.Write([]byte(l + "\r"))
	}
	return string(term.out)
}

// TestSregCommands checks that the commands of one S-register set it,
// that a digit out of range gives ERROR, and that ATZ sets the
// defaults again.
func TestSregCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	if got := runLines(t, term, `ATL1M2N0X3Y1&A3&C1&E1&H3&P1\A2\N2\V1%C1%E2`); got != "\r\nOK\r\n" {
		t.Fatalf("got %q", got)
	}
	want := map[int]int{sSpkVol: 1, sSpkCtl: 2, sAutomode: 0, sXCode: 3, sDefault: 1,
		sConnFmt: 3, sCD: 1, sConnSpeed: 1, sFlow: 3, sPulseRatio: 1, sMNPBlock: 2,
		sEC: 2, sConnProto: 1, sComp: 1, sLQC: 2}
	for r, v := range want {
		if term.sreg[r] != v {
			t.Errorf("S%d = %d, want %d", r, term.sreg[r], v)
		}
	}
	// &K is %C in USRobotics' numbers; P and T are S16
	runLines(t, term, "AT&K1P")
	if term.sreg[sComp] != 3 || term.sreg[sTone] != 0 {
		t.Errorf("&K1 P: S104 %d S16 %d", term.sreg[sComp], term.sreg[sTone])
	}
	for _, bad := range []string{"ATX5", "AT&C2", `AT\N6`, "AT%C4", "AT&G", "ATS3=200", "AT&Y2", "AT&W2", "ATI9", "AT&Q3"} {
		if got := runLines(t, term, bad); got != "\r\nERROR\r\n" {
			t.Errorf("%s: got %q", bad, got)
		}
	}
	runLines(t, term, "ATZ")
	if term.sreg[sXCode] != 4 || term.sreg[sEcho] != 1 || term.sreg[sTone] != 1 {
		t.Errorf("after ATZ: X%d E%d S16=%d", term.sreg[sXCode], term.sreg[sEcho], term.sreg[sTone])
	}
}

// TestIdentity checks the texts of ATI and of the +G commands.
func TestIdentity(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	cases := []struct{ cmd, want string }{
		{"ATI0", "\r\nD-Modem Go\r\n"},
		{"ATI1", "\r\nD-Modem Go, phase 4\r\nD-Modem Authors\r\n"},
		{"ATI4", "\r\ns00=000 s01=000 s02=043 s03=013 s04=010 s05=008 s06=002 s07=060 \r\n"},
		{"ATI5", "\r\nStored Profile 0:\r\n"},
		{"ATI7", "\r\nCountry: USA\r\n"},
		{"AT+GCAP", "\r\n" + gcap + "\r\n"},
		{"AT+GMI?", "\r\nD-Modem Authors\r\n"},
		{"AT+GMR", "\r\nphase 4\r\n"},
		{"AT+GMM=?", ""},
		{"AT+GOI", ""},
	}
	for _, c := range cases {
		if got := runLines(t, term, c.cmd); !strings.HasPrefix(got, c.want) || !strings.HasSuffix(got, "\r\nOK\r\n") {
			t.Errorf("%s: got %q, want %q then OK", c.cmd, got, c.want)
		}
	}
}

// TestKept checks the kept parameters: the read, the test, a write
// that keeps a value left out, and a value out of range.
func TestKept(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	cases := []struct{ cmd, want string }{
		{"AT+IFC?", "\r\n+IFC: 2,2\r\n\r\nOK\r\n"},
		{"AT+IFC=?", "\r\n+IFC: (0-3),(0-2)\r\n\r\nOK\r\n"},
		{"AT+IFC=,1;+IFC?", "\r\n+IFC: 2,1\r\n\r\nOK\r\n"},
		{"AT+IFC=4", "\r\nERROR\r\n"},
		{"AT+IPR=115200;+IPR?", "\r\n+IPR: 115200\r\n\r\nOK\r\n"},
		{"AT+IPR=1000", "\r\nERROR\r\n"},
		{"AT+FPR=8;+FPR?", "\r\n+FPR: 8\r\n\r\nOK\r\n"},
	}
	for _, c := range cases {
		if got := runLines(t, term, c.cmd); got != c.want {
			t.Errorf("%s: got %q, want %q", c.cmd, got, c.want)
		}
	}
}

// TestProfile checks AT&V0: the groups of lines, their width and the
// values that they show.
func TestProfile(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	got := runLines(t, term, "ATX2&V")
	for _, want := range []string{"\r\nACTIVE PROFILE:\r\n", "E0 L3 M1 N1 Q0 T V1 X2", "S00:000",
		"+MS=122,1,0,0", "+FCLASS=0", "+IFC=2,2", "+VARC=0,0,0"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	for _, l := range strings.Split(got, "\r\n") {
		if len(l) > profileColumns {
			t.Errorf("line of %d columns: %q", len(l), l)
		}
	}
}

// memNvram is an Nvram in memory.
type memNvram struct {
	text   string
	writes int
	fail   bool
}

// Read returns the text, or an error when there is none.
func (m *memNvram) Read() (string, error) {
	if m.text == "" {
		return "", errors.New("no profile")
	}
	return m.text, nil
}

// Write keeps the text, or fails when fail is set.
func (m *memNvram) Write(text string) error {
	if m.fail {
		return errors.New("read only")
	}
	m.text, m.writes = text, m.writes+1
	return nil
}

// TestNvram checks AT&W, the stored numbers of AT&Z, the profile that
// a new terminal and ATZ run, and a store that cannot be written.
func TestNvram(t *testing.T) {
	nv := &memNvram{}
	term := New(dmodem.Config{})
	term.SetNvram(nv)
	runLines(t, term, "ATE0")
	if got := runLines(t, term, `AT&Z3="5551212"`, "ATX2S7=45+IFC=0,0;&W", "AT&Z3?", "ATI5"); got !=
		"\r\nOK\r\n\r\nOK\r\n\r\n5551212\r\n\r\nOK\r\n\r\nStored Profile 0:\r\nATE0X2S7=45+IFC=0,0\r\n\r\nOK\r\n" {
		t.Errorf("got %q", got)
	}
	term.Close()
	if !strings.Contains(nv.text, "ATE0X2S7=45+IFC=0,0\n") || !strings.Contains(nv.text, "AT&Z3=\"5551212\"\n") {
		t.Fatalf("stored %q", nv.text)
	}

	term = New(dmodem.Config{})
	defer term.Close()
	term.SetNvram(nv)
	if term.sreg[sXCode] != 2 || term.sreg[sWait] != 45 || term.stored[3] != "5551212" || term.keptValue("+IFC") != 0 {
		t.Errorf("not restored: X%d S7=%d &Z3=%q", term.sreg[sXCode], term.sreg[sWait], term.stored[3])
	}
	runLines(t, term, "ATX4", "ATZ")
	if term.sreg[sXCode] != 2 {
		t.Errorf("ATZ: X%d", term.sreg[sXCode])
	}
	runLines(t, term, "AT&F", "ATE0")
	if term.sreg[sXCode] != 4 || term.stored[3] != "5551212" {
		t.Errorf("AT&F: X%d &Z3=%q", term.sreg[sXCode], term.stored[3])
	}
	nv.fail = true
	if got := runLines(t, term, "AT&W"); got != "\r\nERROR\r\n" {
		t.Errorf("AT&W read only: %q", got)
	}
	if got := runLines(t, term, "ATDS5"); got != "\r\nERROR\r\n" {
		t.Errorf("ATDS5 empty: %q", got)
	}
}

// TestConnectReports checks the reports of +MR, +ER, +DR and +ILRR,
// and of AT&A, before CONNECT.
func TestConnectReports(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0", "AT+MR=1;+ER=1;+DR=1;+ILRR=1;+IPR=57600", "AT&A7")
	term.out = nil
	e := dmodem.Event{Kind: dmodem.EvConnect, Modulation: pump.V34, Rate: 31200, TxRate: 28800,
		Protocol: "LAPM", Compression: "V42bis", CompDirs: 3}
	term.connectReports(pump.MSName(pump.V34), e.TxRate, e.Rate, e.Protocol, e.Compression, e.CompDirs)
	term.formatReports(pump.V34, e)
	want := "\r\n+MCR: V34\r\n\r\n+MRR: 28800,31200\r\n\r\n+ER: LAPM\r\n\r\n+DR: V42B\r\n\r\n+ILRR: 57600\r\n" +
		"\r\nModulation: V34\r\nProtocol: LAPM\r\nCompression: V42bis\r\nTxRate: 28800"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestKeyAbort checks that a character of the DTE stops a call that
// comes up, with NO CARRIER and the cause in the statistics.
func TestKeyAbort(t *testing.T) {
	p := newPair(t)
	p.b.Write([]byte("ATE0\rATA\r"))
	p.a.Write([]byte("ATE0\rATD1\r"))
	// (half a second into the handshake)
	n := 0
	p.run(t, time.Second, func() bool { n++; return n > 25 })
	if p.a.M.State() != dmodem.Connecting {
		t.Fatalf("state %v", p.a.M.State())
	}
	p.a.Write([]byte("x"))
	p.run(t, 5*time.Second, func() bool { return strings.Contains(p.outA.String(), "NO CARRIER") })
	p.a.Write([]byte("ATI11\r"))
	p.read()
	if !strings.Contains(p.outA.String(), "Local hangup") {
		t.Errorf("no cause in %q", p.outA.String())
	}
}

// TestTMOCommand checks +TMO through the terminal: an object, the
// repeat of an empty +TMO, the settings that it reports, and ERROR.
func TestTMOCommand(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	cases := []struct{ cmd, want string }{
		{"AT+TMO 0002", "\r\n0002{D-Modem Go}\r\n\r\nOK\r\n"},
		{"AT+TMO", "\r\n0002{D-Modem Go}\r\n\r\nOK\r\n"},
		{"AT&H3+TMO DTEDCE txFlowControl", "\r\ntxFlowControl{133;XON/XOFF}\r\n\r\nOK\r\n"},
		{"AT+ICF=5,1;+TMO3103", "\r\n3103{7E1}\r\n\r\nOK\r\n"},
		{"AT+TMONOSUCH", "\r\nERROR\r\n"},
	}
	if got := runLines(t, term, "AT+TMO1=?"); !strings.HasPrefix(got, "\r\n+TMO: (00,01,02,07,") {
		t.Errorf("AT+TMO1=?: got %q", got)
	}
	for _, c := range cases {
		if got := runLines(t, term, c.cmd); got != c.want {
			t.Errorf("%s: got %q, want %q", c.cmd, got, c.want)
		}
	}
}

// busyLine runs the terminal on a line that plays a busy tone (480 and
// 620 Hz, 0.5 s on and 0.5 s off) until its output ends with want, for
// at most limit seconds. It returns the output.
//
//   - term: the terminal.
//   - want: the end of the output.
//   - limit: the most seconds.
func busyLine(term *Terminal, want string, limit int) string {
	in, out := make([]int16, 160), make([]int16, 160)
	got := ""
	for n, k := 0, 0; k < limit*50; k++ {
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
		if strings.HasSuffix(got, want) {
			break
		}
	}
	return got
}

// TestCountry checks +GCI, ATI7, the busy tone of a country, the
// national rules of a second dial to a busy number (DELAYED, AT*D),
// +CEER, and the time on hook before a new call.
func TestCountry(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0")
	cases := []struct{ cmd, want string }{
		{"AT+GCI?", "\r\n+GCI:B5\r\n\r\nOK\r\n"},
		{"AT+GCI=42;+GCI?", "\r\n+GCI:42\r\n\r\nOK\r\n"},
		{"ATI7", "\r\nCountry: GERMANY\r\n\r\nOK\r\n"},
		{"AT+GCI=999", "\r\nERROR\r\n"},
		{"AT+CEER", "\r\n+CEER: 0 No cause\r\n\r\nOK\r\n"},
		{"AT+CEER=?", "\r\nOK\r\n"},
	}
	for _, c := range cases {
		if got := runLines(t, term, c.cmd); got != c.want {
			t.Errorf("%s: got %q, want %q", c.cmd, got, c.want)
		}
	}
	if got := runLines(t, term, "AT+GCI=?"); !strings.HasPrefix(got, "\r\n+GCI:(2,7,9,A,C,F,") {
		t.Errorf("+GCI=?: %q", got)
	}
	if term.sreg[sFlash] != term.cty.P.HookFlash || term.sreg[sPause] != term.cty.P.DialPause {
		t.Errorf("S8 %d S24 %d", term.sreg[sPause], term.sreg[sFlash])
	}
	term.out = nil
	term.Write([]byte("ATX4DT5551234\r"))
	if got := busyLine(term, "\r\nBUSY\r\n", 15); !strings.HasSuffix(got, "\r\nBUSY\r\n") {
		t.Fatalf("no BUSY: %q", got)
	}
	cases = []struct{ cmd, want string }{
		{"AT+CEER", "\r\n+CEER: 17 User busy\r\n\r\nOK\r\n"},
		{"ATDT555-1234", "\r\nDELAYED\r\n"},
		{"AT*D", "5551234\r\n\r\nOK\r\n"},
		{"AT*B", "\r\nOK\r\n"},
		{"ATX3DT5551234", "\r\nERROR\r\n"},
	}
	for _, c := range cases {
		if got := runLines(t, term, c.cmd); got != c.want {
			t.Errorf("%s: got %q, want %q", c.cmd, got, c.want)
		}
	}
	// another number: the dial waits for 1.5 s on hook, then runs
	term.out = nil
	term.Write([]byte("ATX4DT5550000\r"))
	if term.M.State() != dmodem.Connecting {
		t.Errorf("waiting dial: state %v", term.M.State())
	}
	if got := busyLine(term, "\r\nBUSY\r\n", 15); !strings.HasSuffix(got, "\r\nBUSY\r\n") {
		t.Errorf("no BUSY after the wait: %q", got)
	}
}

// TestAnswerMin checks the country's least time from the first ring to
// the auto answer (France: 5 s).
func TestAnswerMin(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	runLines(t, term, "ATE0", "AT+GCI=3D", "ATS0=1")
	term.Ring()
	if term.M.State() != dmodem.Idle {
		t.Fatalf("answered at once")
	}
	in, out := make([]int16, 160), make([]int16, 160)
	for range 5 * 50 {
		term.M.Process(in, out)
	}
	term.Ring()
	if term.M.State() != dmodem.Connecting {
		t.Errorf("not answered 5 s after the first ring: %v", term.M.State())
	}
}

// TestETCCommands checks AT&F5 and AT&F6 (the ETC settings of 3Com's
// cards), +EF, and /ETC in CONNECT.
func TestETCCommands(t *testing.T) {
	p := newPair(t)
	for _, c := range []struct{ cmd, want string }{
		{"AT&F5\r", "OK"},
		{"ATS116?\r", "238"},
		{"AT+MS?\r", "+MS: V32B"},
		{"AT+ES?\r", "+ES: 3,2,4"},
		{"ATS10?S7?\r", "040\r\n\r\n090"},
		{"AT&F6\r", "OK"},
		{"ATS116?\r", "176"},
		{"AT+ES?\r", "+ES: 3,0,2"},
		{"AT&F\r", "OK"},
		{"ATS116?\r", "000"},
		{"AT+EF?\r", "+EF: 5"},
		{"AT+EF=11\r", "ERROR"},
		{"AT+EF=2\r", "OK"},
		{"AT&V\r", "+EF=2"},
	} {
		p.outA.Reset()
		p.a.Write([]byte(c.cmd))
		p.read()
		if !strings.Contains(p.outA.String(), c.want) {
			t.Errorf("%q: got %q, want %q", c.cmd, p.outA.String(), c.want)
		}
	}
	// a call with ETC on (S116 bits 0 to 2) on the caller: /ETC after
	// the error correction
	p.a.Write([]byte("AT&FS116=1\\V1D123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT 2400/LAPM/ETC/") && strings.Contains(p.outB.String(), "CONNECT")
	})
}

// TestX2UPCommands checks +X2UP (the remote feature upgrade): its
// values, ranges, the ERROR for a feature both to enable and to disable,
// AT&V, and a call to a modem that is not a Courier, which ends with
// +X2UP: NO REPLY to the DTE of the host.
func TestX2UPCommands(t *testing.T) {
	p := newPair(t)
	for _, c := range []struct{ cmd, want string }{
		{"AT+X2UP?\r", "+X2UP: 0,16,0"},
		{"AT+X2UP=?\r", "+X2UP: (0-2),(0,4,8,12,16,20,24,28),(0,4,8,12,16,20,24,28)"},
		{"AT+X2UP=2,16,16\r", "ERROR"},
		{"AT+X2UP=2,6\r", "ERROR"},
		{"AT+X2UP=2,4,16\r", "OK"},
		{"AT&V\r", "+X2UP=2,4,16"},
		{"AT&F\r", "OK"},
		{"AT+X2UP?\r", "+X2UP: 0,16,0"},
	} {
		p.outA.Reset()
		p.a.Write([]byte(c.cmd))
		p.read()
		if !strings.Contains(p.outA.String(), c.want) {
			t.Errorf("%q: got %q, want %q", c.cmd, p.outA.String(), c.want)
		}
	}
	p.outA.Reset()
	p.a.Write([]byte("AT+X2UP=1;D123\r"))
	p.b.Write([]byte("ATA\r"))
	p.run(t, 40*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "\r\n+X2UP: NO REPLY,\"\"\r\n")
	})
	if !strings.Contains(p.outA.String(), "CONNECT") {
		t.Errorf("no CONNECT before the report: %q", p.outA.String())
	}
}
