// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestAnswerDial connects two modems through G.711 octets, as a PBX
// gives them, and reads the data with Read from another goroutine. The
// link has V.42 and V.42bis, and the hang-up of the caller releases it.
func TestAnswerDial(t *testing.T) {
	var events []Event
	a := New(Config{Law: g711.ALaw, OnEvent: func(e Event) { events = append(events, e) }})
	c := New(Config{Law: g711.ALaw})
	a.Answer()
	c.Dial()
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		var s []byte
		for len(s) < 5 {
			n, err := a.Read(buf)
			if err != nil {
				got <- "error: " + err.Error()
				return
			}
			s = append(s, buf[:n]...)
		}
		got <- string(s)
	}()
	ai, ao := make([]byte, 160), make([]byte, 160)
	ci, co := make([]byte, 160), make([]byte, 160)
	for i := range ai {
		ai[i], ci[i] = 0xD5, 0xD5 // A-law silence
	}
	sent := false
	for f := 0; f < 1000; f++ {
		a.ProcessG711(ai, ao)
		c.ProcessG711(ci, co)
		copy(ai, co)
		copy(ci, ao)
		if !sent && a.State() == Online && c.State() == Online {
			sent = true
			c.Write([]byte("HELLO"))
		}
		select {
		case s := <-got:
			if s != "HELLO" {
				t.Fatalf("got %q", s)
			}
			if len(events) == 0 || events[0].Kind != EvConnect || events[0].Text != "CONNECT 2400 V22bis LAPM V42bis" {
				t.Fatalf("events %+v", events)
			}
			c.Hangup()
			for range 100 {
				a.ProcessG711(ai, ao)
				c.ProcessG711(ci, co)
				copy(ai, co)
				copy(ci, ao)
			}
			if a.State() != Idle {
				t.Fatalf("answerer state %v after the caller hung up", a.State())
			}
			// Data that came before the end can be read; then io.EOF.
			var err error
			for range 1000 {
				if _, err = a.Read(make([]byte, 64)); err != nil {
					break
				}
			}
			if err != io.EOF {
				t.Fatalf("Read after the call: %v", err)
			}
			return
		default:
		}
	}
	t.Fatal("no data")
}

// TestAutomode checks the V.32bis fallback: an answerer and a caller
// with V.32bis and Automode connect at V.22bis to a V.22bis modem, and
// two V.32bis modems with Automode connect at 14400 bit/s.
func TestAutomode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		a, c   pump.ID
		expect string
	}{
		{"answerer falls back", pump.V32bis, pump.V22bis, "CONNECT 2400 V22bis"},
		{"caller falls back", pump.V22bis, pump.V32bis, "CONNECT 2400 V22bis"},
		{"both V.32bis", pump.V32bis, pump.V32bis, "CONNECT 14400 V32bis"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var text string
			a := New(Config{Modulation: tc.a, Automode: true, OnEvent: func(e Event) {
				if e.Kind == EvConnect {
					text = e.Text
				}
			}})
			c := New(Config{Modulation: tc.c, Automode: true})
			a.Answer()
			c.Dial()
			ai, ao := make([]int16, 160), make([]int16, 160)
			ci, co := make([]int16, 160), make([]int16, 160)
			for f := 0; f < 50*40 && text == ""; f++ {
				a.Process(ai, ao)
				c.Process(ci, co)
				copy(ai, co)
				copy(ci, ao)
			}
			if !strings.HasPrefix(text, tc.expect) {
				t.Fatalf("answerer: %q, want %q", text, tc.expect)
			}
		})
	}
}

// TestHSTCourier connects two modems with HST and V.42 as two Couriers
// do: V.22bis, HST offered in the XID, then the HST pump at 9600 bit/s
// and the link of HST. Data goes both ways, thus the channels turn
// around.
func TestHSTCourier(t *testing.T) {
	type end struct {
		m       *Modem
		connect string
		rx      []byte
		in, out []byte
	}
	mk := func() *end {
		e := &end{in: make([]byte, 160), out: make([]byte, 160)}
		for i := range e.in {
			e.in[i] = 0xff // mu-law silence
		}
		cfg := Config{Modulation: pump.HST}
		cfg.OnEvent = func(ev Event) {
			if ev.Kind == EvConnect {
				e.connect = ev.Text
			}
		}
		cfg.OnData = func(b []byte) { e.rx = append(e.rx, b...) }
		if testing.Verbose() {
			cfg.Log = func(f string, args ...any) { t.Logf(f, args...) }
		}
		e.m = New(cfg)
		return e
	}
	a, c := mk(), mk()
	a.m.Answer()
	c.m.Dial()
	da, dc := []byte(strings.Repeat("from the answerer. ", 100)), []byte(strings.Repeat("from the caller. ", 100))
	sent := false
	for f := 0; f < 50*120; f++ {
		a.m.ProcessG711(a.in, a.out)
		c.m.ProcessG711(c.in, c.out)
		copy(a.in, c.out)
		copy(c.in, a.out)
		if !sent && a.m.State() == Online && c.m.State() == Online {
			sent = true
			a.m.Write(da)
			c.m.Write(dc)
		}
		if sent && len(a.rx) >= len(dc) && len(c.rx) >= len(da) {
			break
		}
	}
	if !strings.Contains(a.connect, "HST HST NONE") || !strings.Contains(c.connect, "HST HST NONE") {
		t.Fatalf("connect %q and %q", a.connect, c.connect)
	}
	if string(c.rx) != string(da) || string(a.rx) != string(dc) {
		t.Fatalf("received %d of %d and %d of %d", len(c.rx), len(da), len(a.rx), len(dc))
	}
	if a.m.rt.HSTTurns == 0 || a.m.rt.HSTTurns != c.m.rt.HSTTurns {
		t.Errorf("turns %d and %d", a.m.rt.HSTTurns, c.m.rt.HSTTurns)
	}
	t.Logf("%s / %s; %d turns", a.connect, c.connect, a.m.rt.HSTTurns)
}

// TestContactID runs Contact ID between two Go modems: the panel's
// messages get ACK and arrive at the receiver's DTE.
func TestContactID(t *testing.T) {
	var toPanel, toRx []byte
	rx := New(Config{Modulation: pump.ContactID, OnData: func(b []byte) { toRx = append(toRx, b...) }})
	panel := New(Config{Modulation: pump.ContactID, OnData: func(b []byte) { toPanel = append(toPanel, b...) }})
	rx.Answer()
	panel.Dial()
	panel.Write([]byte("1234 18 1 131 01 015\r9999 18 1 602 00 000\r"))
	ri, ro := make([]int16, 160), make([]int16, 160)
	pi, po := make([]int16, 160), make([]int16, 160)
	for range 1000 {
		rx.Process(ri, ro)
		panel.Process(pi, po)
		copy(ri, po)
		copy(pi, ro)
		if strings.Count(string(toPanel), "ACK") == 2 {
			break
		}
	}
	if got := string(toRx); got != "1234181131010158\r\n9999181602000006\r\n" {
		t.Fatalf("the receiver got %q (the panel %q)", got, toPanel)
	}
}

// TestSMS runs fixed-line SMS between two Go modems: a submission and
// a delivery get OK at the caller, their lines arrive at the answerer's
// DTE, and the caller ends the call with SMS_REL.
func TestSMS(t *testing.T) {
	var toCaller, toAns []byte
	ans := New(Config{Modulation: pump.SMS, OnData: func(b []byte) { toAns = append(toAns, b...) }})
	caller := New(Config{Modulation: pump.SMS, OnData: func(b []byte) { toCaller = append(toCaller, b...) }})
	ans.Answer()
	caller.Dial()
	caller.Write([]byte("+4412345,hello world\r<D-Modem,Hi {all}\r12X,bad\r"))
	ai, ao := make([]int16, 160), make([]int16, 160)
	ci, co := make([]int16, 160), make([]int16, 160)
	for range 1000 {
		ans.Process(ai, ao)
		caller.Process(ci, co)
		copy(ai, co)
		copy(ci, ao)
		if strings.Count(string(toCaller), "OK") == 2 {
			break
		}
	}
	if got := string(toCaller); got != "ERROR\r\nOK\r\nOK\r\n" {
		t.Fatalf("the caller got %q (the answerer %q)", got, toAns)
	}
	got := string(toAns)
	if !strings.HasPrefix(got, "+SUBMIT: \"+4412345\"\r\nhello world\r\n+CMT: \"D-Modem\",,\"") ||
		!strings.HasSuffix(got, "\"\r\nHi {all}\r\n") {
		t.Fatalf("the answerer got %q", got)
	}
	// The DTE has no more lines: SMS_REL after 3 s ends the call.
	for range 300 {
		ans.Process(ai, ao)
		caller.Process(ci, co)
		copy(ai, co)
		copy(ci, ao)
	}
	if caller.State() == Online || ans.State() == Online {
		t.Errorf("the call is up: caller %v, answerer %v", caller.State(), ans.State())
	}
}

// callPair is two Go modems in a call, with what each
// DTE got.
type callPair struct {
	a, c     *Modem // the answerer and the caller
	toA, toC []byte
	ai, ao   []int16
	ci, co   []int16
}

// newCallPair starts a call between two Go modems: ans answers in its
// pump, call calls in its pump.
func newCallPair(ans, call pump.ID) *callPair {
	return newCallPairCfg(Config{Modulation: ans}, Config{Modulation: call})
}

// newCallPairCfg starts a call between two modems of the configurations
// ac (the answerer) and cc (the caller). Their OnData are the pair's.
func newCallPairCfg(ac, cc Config) *callPair { return newCallPairRegs(ac, cc, nil) }

// newCallPairRegs is newCallPairCfg with set called on the registers of
// each modem (the answerer first) before the call starts; nil sets
// nothing.
func newCallPairRegs(ac, cc Config, set func(*Registers)) *callPair {
	p := &callPair{ai: make([]int16, 160), ao: make([]int16, 160), ci: make([]int16, 160), co: make([]int16, 160)}
	ac.OnData = func(b []byte) { p.toA = append(p.toA, b...) }
	cc.OnData = func(b []byte) { p.toC = append(p.toC, b...) }
	p.a = New(ac)
	p.c = New(cc)
	if set != nil {
		set(&p.a.S)
		set(&p.c.S)
	}
	p.a.Answer()
	p.c.Dial()
	return p
}

// run runs the call for at most n blocks of 20 ms, until done.
func (p *callPair) run(n int, done func() bool) bool {
	for range n {
		p.a.Process(p.ai, p.ao)
		p.c.Process(p.ci, p.co)
		copy(p.ai, p.co)
		copy(p.ci, p.ao)
		if done() {
			return true
		}
	}
	return false
}

// TestTextModes runs each text telephone between two Go modems, and the
// automoding of V.18 against each of them and against itself: the
// caller's text arrives at the answerer, then the answerer's at the
// caller.
func TestTextModes(t *testing.T) {
	modes := []pump.ID{pump.Baudot, pump.EDT, pump.DTMFText, pump.V21Text, pump.V23Text, pump.B103Text}
	type pair struct{ ans, call pump.ID }
	var cases []pair
	for _, m := range modes {
		cases = append(cases, pair{m, m})
	}
	for _, m := range modes {
		cases = append(cases, pair{m, pump.V18})
	}
	cases = append(cases, pair{pump.V18, pump.V18})
	for _, c := range cases {
		t.Run(c.call.String()+" to "+c.ans.String(), func(t *testing.T) {
			p := newCallPair(c.ans, c.call)
			up, down := "HELLO 123\r\n", "GA SK\r\n"
			// A carrierless answerer sends nothing until its user
			// types: the calling V.18 finds it by its text.
			quiet := c.call == pump.V18 && (c.ans == pump.Baudot || c.ans == pump.EDT || c.ans == pump.DTMFText)
			if quiet {
				p.run(10, func() bool { return false })
				p.a.Write([]byte(down))
			}
			if !p.run(1500, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
				t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
			}
			if quiet && !p.run(500, func() bool { return strings.Contains(string(p.toC), "GA SK") }) {
				t.Fatalf("the caller got %q", p.toC)
			}
			// (Half duplex: the answerer is deaf just after it sends.)
			p.run(50, func() bool { return false })
			p.c.Write([]byte(up))
			if !p.run(1500, func() bool { return strings.Contains(string(p.toA), "HELLO 123") }) {
				t.Fatalf("the answerer got %q", p.toA)
			}
			p.run(50, func() bool { return false })
			p.a.Write([]byte(down))
			if !p.run(1500, func() bool { return strings.Contains(string(p.toC), "GA SK") }) {
				t.Fatalf("the caller got %q", p.toC)
			}
		})
	}
}

// TestV29FP runs V.29 FastPOS between two Go modems: a request and its
// reply, each in its own burst.
// TestV26 runs V.26 ter and V.26 bis between two Go modems at both
// rates: the caller's text arrives at the answerer, then the answerer's
// at the caller (V.26 bis: the backward channel, then the forward
// channel).
func TestV26(t *testing.T) {
	cases := []struct {
		id      pump.ID
		maxRate int
		rate    int // the caller's receive rate
	}{
		{pump.V26ter, 0, 2400},
		{pump.V26ter, 1200, 1200},
		{pump.V26bis, 0, 2400},
		{pump.V26bis, 1200, 1200},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%v/%d", tc.id, tc.rate), func(t *testing.T) {
			// The answerer's limit: V.26 ter's rate pattern, V.26 bis's
			// forward channel.
			rate := 0
			p := newCallPairCfg(Config{Modulation: tc.id, MaxRate: tc.maxRate},
				Config{Modulation: tc.id, OnEvent: func(e Event) {
					if e.Kind == EvConnect {
						rate = e.Rate
					}
				}})
			if !p.run(600, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
				t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
			}
			if rate != tc.rate {
				t.Errorf("the caller's rate %d, want %d", rate, tc.rate)
			}
			// V.26 bis's caller sends its mark for 1.5 s after CONNECT.
			p.run(100, func() bool { return false })
			p.c.Write([]byte("hello answerer\r\n"))
			if !p.run(300, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
				t.Fatalf("the answerer got %q", p.toA)
			}
			p.a.Write([]byte("hello caller\r\n"))
			if !p.run(200, func() bool { return strings.Contains(string(p.toC), "hello caller") }) {
				t.Fatalf("the caller got %q", p.toC)
			}
		})
	}
}

// TestPEP runs PEP between two Go modems: the connection, V.42 over
// its packets, and text both ways.
func TestPEP(t *testing.T) {
	rate := 0
	p := newCallPairCfg(Config{Modulation: pump.PEP},
		Config{Modulation: pump.PEP, OnEvent: func(e Event) {
			if e.Kind == EvConnect {
				rate = e.Rate
			}
		}})
	if !p.run(1500, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	if rate < 4800 {
		t.Errorf("the caller's rate %d, want 4800 at least", rate)
	}
	p.c.Write([]byte("hello answerer\r\n"))
	if !p.run(300, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
		t.Fatalf("the answerer got %q", p.toA)
	}
	p.a.Write([]byte("hello caller\r\n"))
	if !p.run(300, func() bool { return strings.Contains(string(p.toC), "hello caller") }) {
		t.Fatalf("the caller got %q", p.toC)
	}
}

// TestLeased runs each pump of the 4-wire leased line between two Go
// modems: the rate that the answerer's +MS limit gives, and text both
// ways.
func TestLeased(t *testing.T) {
	cases := []struct {
		id      pump.ID
		maxRate int
		rate    int // the caller's receive rate
	}{
		{pump.V29, 0, 9600}, {pump.V29, 7200, 7200}, {pump.V29, 4800, 4800},
		{pump.V33, 0, 14400}, {pump.V33, 12000, 12000},
		{pump.V27ter, 0, 4800}, {pump.V27ter, 2400, 2400},
		{pump.V26, 0, 2400}, {pump.Bell201, 0, 2400}, {pump.Bell208, 0, 4800},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%v/%d", tc.id, tc.rate), func(t *testing.T) {
			rate := 0
			p := newCallPairCfg(Config{Modulation: tc.id, MaxRate: tc.maxRate},
				Config{Modulation: tc.id, OnEvent: func(e Event) {
					if e.Kind == EvConnect {
						rate = e.Rate
					}
				}})
			if !p.run(250, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
				t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
			}
			if rate != tc.rate {
				t.Errorf("the caller's rate %d, want %d", rate, tc.rate)
			}
			p.c.Write([]byte("hello answerer\r\n"))
			if !p.run(200, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
				t.Fatalf("the answerer got %q", p.toA)
			}
			p.a.Write([]byte("hello caller\r\n"))
			if !p.run(200, func() bool { return strings.Contains(string(p.toC), "hello caller") }) {
				t.Fatalf("the caller got %q", p.toC)
			}
		})
	}
}

func TestV29FP(t *testing.T) {
	p := newCallPair(pump.V29FP, pump.V29FP)
	if !p.run(100, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	p.c.Write([]byte("AUTH 0042.00\r\n"))
	if !p.run(200, func() bool { return strings.Contains(string(p.toA), "AUTH 0042.00") }) {
		t.Fatalf("the host got %q", p.toA)
	}
	p.a.Write([]byte("APPROVED\r\n"))
	if !p.run(200, func() bool { return strings.Contains(string(p.toC), "APPROVED") }) {
		t.Fatalf("the terminal got %q", p.toC)
	}
}

// TestVCVM runs V.cvm between two Go modems: V.8 agrees on it, the
// start-up, CONNECT at the coded rate, V.42 over phase 4, and text both
// ways.
func TestVCVM(t *testing.T) {
	var ev Event
	var log strings.Builder
	lg := func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }
	p := newCallPairCfg(Config{Modulation: pump.VCVM, Log: lg},
		Config{Modulation: pump.VCVM, Log: lg, OnEvent: func(e Event) {
			if e.Kind == EvConnect {
				ev = e
			}
		}})
	if !p.run(3000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v\n%s", p.c.State(), p.a.State(), log.String())
	}
	if ev.Modulation != pump.VCVM || ev.Rate != 3500 || ev.Protocol != "LAPM" {
		t.Errorf("connect %+v", ev)
	}
	if r := p.c.VCVMReport(); !r.On || r.RawRx != 4000 || r.CodedRx != 3500 || r.TonesRx != 16 || r.CodeRate != 2 {
		t.Errorf("report %+v", r)
	}
	p.c.Write([]byte("hello answerer\r\n"))
	if !p.run(500, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
		t.Fatalf("the answerer got %q", p.toA)
	}
	p.a.Write([]byte("hello caller\r\n"))
	if !p.run(500, func() bool { return strings.Contains(string(p.toC), "hello caller") }) {
		t.Fatalf("the caller got %q", p.toC)
	}
	if testing.Verbose() {
		t.Log(log.String())
	}
}

// micTone is a voice path for the tests: a tone on the microphone, and
// the samples of the far speech counted.
type micTone struct {
	hz, ph float64
	open   bool
	heard  int
}

// VoiceState records the state of the voice channel.
func (v *micTone) VoiceState(on bool) { v.open = on }

// Mic gives the tone.
func (v *micTone) Mic(pcm []int16) int {
	for i := range pcm {
		pcm[i] = int16(8000 * math.Sin(v.ph))
		v.ph += 2 * math.Pi * v.hz / 8000
	}
	return len(pcm)
}

// Ear counts the far speech.
func (v *micTone) Ear(pcm []int16) { v.heard += len(pcm) }

// TestV61 runs V.8 bis with ASVD offered (+ASVD, +A8E's <v8b>) between
// two Go modems with voice paths: V.8 bis chooses ASVD, V.61 connects at
// 4800 bit/s with the voice channel open, each side hears the other,
// and the text goes both ways.
func TestV61(t *testing.T) {
	var ev Event
	var log strings.Builder
	lg := func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }
	va, vc := &micTone{hz: 700}, &micTone{hz: 440}
	p := &callPair{ai: make([]int16, 160), ao: make([]int16, 160), ci: make([]int16, 160), co: make([]int16, 160)}
	p.a = New(Config{Modulation: pump.V34, Log: lg, Voice: va, OnData: func(b []byte) { p.toA = append(p.toA, b...) }})
	p.c = New(Config{Modulation: pump.V34, Log: lg, Voice: vc, OnData: func(b []byte) { p.toC = append(p.toC, b...) },
		OnEvent: func(e Event) {
			if e.Kind == EvConnect {
				ev = e
			}
		}})
	for _, m := range []*Modem{p.a, p.c} {
		m.S.V8bis, m.S.ASVD = true, true
	}
	p.a.Answer()
	p.c.Dial()
	if !p.run(3000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v\n%s", p.c.State(), p.a.State(), log.String())
	}
	if ev.Modulation != pump.V61 || ev.Rate != 4800 {
		t.Errorf("connect %+v", ev)
	}
	if !strings.Contains(log.String(), "V8BIS: ASVD chosen") {
		t.Errorf("V.8 bis chose no ASVD")
	}
	p.c.Write([]byte("hello answerer\r\n"))
	if !p.run(500, func() bool { return strings.Contains(string(p.toA), "hello answerer") }) {
		t.Fatalf("the answerer got %q", p.toA)
	}
	p.a.Write([]byte("hello caller\r\n"))
	if !p.run(500, func() bool { return strings.Contains(string(p.toC), "hello caller") }) {
		t.Fatalf("the caller got %q", p.toC)
	}
	p.run(50, func() bool { return false })
	if !va.open || !vc.open || va.heard < 8000 || vc.heard < 8000 {
		t.Errorf("voice: answerer open %v heard %d, caller open %v heard %d", va.open, va.heard, vc.open, vc.heard)
	}
}

// TestDSVD runs V.8 bis with DSVD offered (+DSVD, +A8E's <v8b>) between
// two Go modems with voice paths: V.8 bis chooses DSVD, V.34 connects,
// the link is the multiplexer of V.76 with the data channel and the
// voice channel of the answerer (the initiator), each side hears the
// other, and the text goes both ways. The voice channel closes while
// the data goes on, and the hang-up of the answerer ends the call.
func TestDSVD(t *testing.T) {
	var ev Event
	var log strings.Builder
	lg := func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }
	va, vc := &micTone{hz: 700}, &micTone{hz: 440}
	p := &callPair{ai: make([]int16, 160), ao: make([]int16, 160), ci: make([]int16, 160), co: make([]int16, 160)}
	p.a = New(Config{Modulation: pump.V34, Log: lg, Voice: va, OnData: func(b []byte) { p.toA = append(p.toA, b...) }})
	p.c = New(Config{Modulation: pump.V34, Log: lg, Voice: vc, OnData: func(b []byte) { p.toC = append(p.toC, b...) },
		OnEvent: func(e Event) {
			if e.Kind == EvConnect {
				ev = e
			}
		}})
	for _, m := range []*Modem{p.a, p.c} {
		m.S.V8bis, m.S.DSVD = true, true
	}
	p.a.Answer()
	p.c.Dial()
	if !p.run(3000, func() bool { return p.c.State() == Online && p.a.State() == Online }) {
		t.Fatalf("no connection: caller %v, answerer %v\n%s", p.c.State(), p.a.State(), log.String())
	}
	if ev.Modulation != pump.V34 || ev.Protocol != "V.76" {
		t.Errorf("connect %+v", ev)
	}
	for _, want := range []string{"V8BIS: DSVD chosen", "V.8 bis: DSVD (V.70)", "v76: initiator", "v76: responder",
		"v76: DLCI 0 in: OpenLogicalChannel, channel 1, data, ERM", "v76: DLCI 0 in: OpenLogicalChannelAck",
		"v76: DLCI 1 in: OpenLogicalChannel, channel 2, audio, UNERM"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("not in the log: %q", want)
		}
	}
	p.c.Write([]byte("hello answerer\r\n"))
	p.a.Write([]byte("hello caller\r\n"))
	if !p.run(500, func() bool {
		return strings.Contains(string(p.toA), "hello answerer") && strings.Contains(string(p.toC), "hello caller")
	}) {
		t.Fatalf("the answerer got %q, the caller %q", p.toA, p.toC)
	}
	p.run(100, func() bool { return false })
	if !va.open || !vc.open || va.heard < 8000 || vc.heard < 8000 {
		t.Errorf("voice: answerer open %v heard %d, caller open %v heard %d", va.open, va.heard, vc.open, vc.heard)
	}
	p.c.CloseVoice()
	p.run(100, func() bool { return false })
	if va.open || vc.open {
		t.Errorf("voice open after CloseVoice: %v %v", va.open, vc.open)
	}
	p.toA = nil
	p.c.Write([]byte("still here\r\n"))
	if !p.run(500, func() bool { return strings.Contains(string(p.toA), "still here") }) {
		t.Fatalf("no data after the voice channel closed: %q", p.toA)
	}
	p.a.Hangup()
	if !p.run(1000, func() bool { return p.c.State() == Idle && p.a.State() == Idle }) {
		t.Errorf("not ended: caller %v, answerer %v", p.c.State(), p.a.State())
	}
	if !strings.Contains(log.String(), "v76: DLCI 0 in: CloseLogicalChannel,") {
		t.Error("no CloseLogicalChannel")
	}
	if testing.Verbose() {
		t.Log(log.String())
	}
}
