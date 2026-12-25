// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/link"
)

// Ports of dsp/test/class1_v34_test.cpp: a class 1.0 engine on V.34
// half-duplex, with a DTE that goes through T.30 Annex F as fax
// software does (+F34: and CONNECT, the frames each to DLE ETX, DLE pri
// and DLE ctrl for the channels, DLE EOT at the end), against a T.30
// machine on V.34.

// c1Item is what the engine gave its DTE: a frame (its FCS checked and
// taken off), or DLE and a code.
type c1Item struct {
	code  byte // the code after DLE; 0: a frame
	frame []byte
	fcsOK bool
}

// item runs the line until the engine gives the DTE an item, and
// returns it; false when none came in secs.
//
//   - secs: the time to wait.
func (l *c1Line) item(secs float64) (c1Item, bool) {
	for end := l.blocks + int(secs*50); ; l.blocks++ {
		var f []byte
		for i := 0; i+1 < len(l.toDTE); i++ {
			b := l.toDTE[i]
			if b != dle {
				f = append(f, b)
				continue
			}
			i++
			switch b = l.toDTE[i]; {
			case b == dle:
				f = append(f, dle)
				continue
			case b == etx && len(f) >= 2:
				l.toDTE = l.toDTE[i+1:]
				return c1Item{frame: f[:len(f)-2], fcsOK: link.FCS16(f) == link.FCS16Good}, true
			case b != etx && len(f) == 0:
				l.toDTE = l.toDTE[i+1:]
				return c1Item{code: b}, true
			}
		}
		if l.blocks >= end {
			return c1Item{}, false
		}
		if s := l.tick(); s != C1None {
			l.results = append(l.results, s)
		}
	}
}

// result runs the line until the engine gives a result, and returns
// it (C1None when none came in secs).
//
//   - secs: the time to wait.
func (l *c1Line) result(secs float64) Class1Status {
	for end := l.blocks + int(secs*50); len(l.results) == 0; l.blocks++ {
		if l.blocks >= end {
			return C1None
		}
		if s := l.tick(); s != C1None {
			l.results = append(l.results, s)
		}
	}
	s := l.results[0]
	l.results = l.results[1:]
	return s
}

// message returns the frames of a message, to the final one (codes
// skipped).
func (l *c1Line) message(secs float64) [][]byte {
	l.t.Helper()
	var m [][]byte
	for len(m) < 8 {
		it, ok := l.item(secs)
		if !ok {
			break
		}
		if it.code != 0 {
			continue
		}
		if !it.fcsOK {
			l.t.Errorf("a frame with a bad FCS: %x", it.frame)
		}
		m = append(m, it.frame)
		if len(it.frame) >= 2 && it.frame[1]&0x10 != 0 {
			break
		}
	}
	return m
}

// code waits for DLE c (others skipped), then DLE next if next is not
// 0. It tells that they came.
func (l *c1Line) code(c, next byte, secs float64) bool {
	for {
		it, ok := l.item(secs)
		if !ok {
			return false
		}
		if it.code != c {
			continue
		}
		if next == 0 {
			return true
		}
		it, ok = l.item(1)
		return ok && it.code == next
	}
}

// sendCode gives the engine DLE c.
func (l *c1Line) sendCode(c byte) { l.fromDTE = append(l.fromDTE, dle, c) }

// c1Frame returns a frame: the address, the control (final or not), the
// FCF (with the caller's X bit) and the FIF.
func c1Frame(fcf byte, final, caller bool, fif ...byte) []byte {
	ctrl := byte(0x03)
	if final {
		ctrl = 0x13
	}
	if caller {
		fcf |= 1
	}
	return append([]byte{0xff, ctrl, fcf}, fif...)
}

// c1FCF returns the FCF of a frame without the caller's bit, -1 when
// it is too short.
func c1FCF(f []byte) int {
	if len(f) < 3 {
		return -1
	}
	return int(f[2] & 0xfe)
}

// c1Ident returns a CSI or TSI: 20 characters, the last first.
func c1Ident(id string) []byte {
	s := bytes.Repeat([]byte{' '}, 20)
	for k := range min(len(id), 20) {
		s[k] = id[len(id)-1-k]
	}
	return s
}

// c1FIF returns a FIF of 4 octets with these bits.
func c1FIF(bits ...int) []byte {
	f := make([]byte, 4)
	for _, b := range bits {
		setBit(f, b)
	}
	return f
}

// c1DIS is a DIS: V.8 (bit 6), V.27ter, V.29 and V.17, any length, ECM.
func c1DIS() []byte { return c1FIF(6, 10, 11, 12, 14, 19, 21, 22, 23, 24, 27) }

// c1DCS is a DCS on V.34: no rate, any length, ECM with 256-octet
// frames.
func c1DCS() []byte { return c1FIF(10, 19, 21, 22, 23, 24, 27) }

// c1V34Start makes the line: the machine on V.34 (it sends when the
// engine receives), the engine in class 1.0 up to maxp * 2400 bit/s.
// CONNECT and +F34: come. It returns the line and the primary rate in
// units of 2400 bit/s.
func c1V34Start(t *testing.T, engineSends bool, maxp int, got *[]*t4.Page, page *t4.Page) (*c1Line, int) {
	t.Helper()
	cfg := Config{ECM: true, V34: true, Sending: !engineSends, Ident: "+1 555 0100"}
	if engineSends {
		cfg.Ident = "+1 555 0199"
		cfg.PageReceived = func(p *t4.Page) { *got = append(*got, p) }
	} else {
		sent := false
		cfg.NextPage = func() *t4.Page {
			if sent {
				return nil
			}
			sent = true
			return page
		}
	}
	l := newC1Line(t, "audio", cfg, engineSends, false)
	if err := l.c.V34(maxp, 1, nil); err != nil {
		t.Fatal(err)
	}
	if s := l.result(30); s != C1Connect {
		t.Fatalf("result %v, want CONNECT", s)
	}
	out := string(l.toDTE)
	at := strings.Index(out, "+F34:")
	e := strings.Index(out, ",1\r\n")
	if at < 0 || e < at {
		t.Fatalf("no +F34: in %q", out)
	}
	rate, _ := strconv.Atoi(out[at+5 : e])
	l.toDTE = l.toDTE[e+4:]
	if rate < 1 || rate > maxp {
		t.Fatalf("+F34:%d, want 1 to %d", rate, maxp)
	}
	// the control channel at 1200 bit/s
	if !l.code(v34Ctrl, v34CRate+1, 1) {
		t.Fatal("no DLE ctrl, DLE 1200")
	}
	return l, rate
}

// c1V34Finish runs the line until the machine's call is over.
func (l *c1Line) c1V34Finish() Status {
	for i := 0; i < 50*20 && !l.m.Status().Done; i++ {
		if s := l.tick(); s != C1None {
			l.results = append(l.results, s)
		}
	}
	return l.m.Status()
}

// TestClass1V34Sends sends a page with the engine's DTE on the primary
// channel: up to 33600 bit/s, and with +F34=6 (14400 bit/s at most).
func TestClass1V34Sends(t *testing.T) {
	for _, maxp := range []int{14, 6} {
		t.Run(strconv.Itoa(maxp), func(t *testing.T) {
			t.Parallel()
			var got []*t4.Page
			l, rate := c1V34Start(t, true, maxp, &got, nil)
			page := textPage(3, 240, false)
			var b t4.Bits
			page.EncodeMH(&b, 0, false, true)
			doc := make([]byte, (b.N+7)/8)
			for k := range b.N {
				doc[k/8] |= byte(b.Get(k)) << (k % 8)
			}
			// the DIS (after the CSI) on the control channel
			m := l.message(20)
			if len(m) == 0 || c1FCF(m[len(m)-1]) != fcfDIS {
				t.Fatalf("frames %x, want a DIS", m)
			}
			if dis := m[len(m)-1][3:]; getBit(dis, 6) == 0 || getBit(dis, 27) == 0 {
				t.Fatalf("DIS %x: no V.8 or no ECM", dis)
			}
			// TSI and DCS: no TCF, the CFR at once
			l.send(c1Frame(fcfTSI, false, true, c1Ident("+1 555 0100")...))
			l.send(c1Frame(fcfDCS, true, true, c1DCS()...))
			if m = l.message(10); len(m) != 1 || c1FCF(m[0]) != fcfCFR {
				t.Fatalf("frames %x, want a CFR", m)
			}
			// the block on the primary channel: DLE pri, the frames once
			// it is up, DLE ctrl after them
			l.sendCode(v34Pri)
			if !l.code(v34Pri, byte(v34PRate+rate), 10) {
				t.Fatal("no DLE pri, DLE rate")
			}
			n := 0
			for at := 0; at < len(doc); at, n = at+256, n+1 {
				d := make([]byte, 256)
				copy(d, doc[at:])
				l.send(c1Frame(fcfFCD, false, true, append([]byte{byte(n)}, d...)...))
			}
			l.sendCode(v34Ctrl)
			if !l.code(v34Ctrl, v34CRate+1, 60) {
				t.Fatal("no DLE ctrl after the block")
			}
			l.send(c1Frame(fcfPPS, true, true, fcfEOP|1, 0, 0, byte(n-1)))
			if m = l.message(10); len(m) != 1 || c1FCF(m[0]) != fcfMCF {
				t.Fatalf("frames %x, want an MCF", m)
			}
			l.send(c1Frame(fcfDCN, true, true))
			s := l.c1V34Finish()
			// the DTE's DLE EOT: OK
			l.sendCode(dleEOT)
			if r := l.result(2); r != C1OK {
				t.Fatalf("result %v after DLE EOT, want OK", r)
			}
			if s.Result != OK || !s.V34 || s.Bps != rate*2400 || s.Pages != 1 || s.RemoteIdent != "+1 555 0100" {
				t.Fatalf("machine %+v", s)
			}
			if len(got) != 1 || got[0].Rows != page.Rows || !bytes.Equal(got[0].Bits, page.Bits) {
				t.Fatalf("%d pages, or the page differs", len(got))
			}
			if len(l.fromDTE) != 0 {
				t.Fatalf("%d bytes of the DTE not taken", len(l.fromDTE))
			}
		})
	}
}

// TestClass1V34Receives receives a page: the machine sends, the
// engine's DTE gets the block.
func TestClass1V34Receives(t *testing.T) {
	t.Parallel()
	page := textPage(3, 240, false)
	l, rate := c1V34Start(t, false, 14, nil, page)
	l.send(c1Frame(fcfCSI, false, false, c1Ident("+1 555 0199")...))
	l.send(c1Frame(fcfDIS, true, false, c1DIS()...))
	m := l.message(20)
	if len(m) != 2 || c1FCF(m[0]) != fcfTSI || c1FCF(m[1]) != fcfDCS || getBit(m[1][3:], 27) == 0 {
		t.Fatalf("frames %x, want TSI and DCS with ECM", m)
	}
	l.send(c1Frame(fcfCFR, true, false))
	// the primary channel up, its frames, the control channel back
	if !l.code(v34Pri, byte(v34PRate+rate), 20) {
		t.Fatal("no DLE pri, DLE rate")
	}
	var block []byte
	fcds := 0
	for {
		it, ok := l.item(60)
		if !ok {
			t.Fatal("no DLE ctrl after the block")
		}
		if it.code == v34Ctrl {
			break
		}
		if it.code != 0 {
			continue
		}
		if !it.fcsOK {
			t.Fatalf("a frame with a bad FCS")
		}
		if c1FCF(it.frame) == fcfFCD {
			if len(it.frame) != 4+256 || int(it.frame[3]) != fcds {
				t.Fatalf("FCD %d: %d octets, number %d", fcds, len(it.frame), it.frame[3])
			}
			block = append(block, it.frame[4:]...)
			fcds++
		}
	}
	if it, ok := l.item(1); !ok || it.code != v34CRate+1 {
		t.Fatalf("item %+v, want DLE 1200", it)
	}
	m = l.message(10)
	if len(m) != 1 || c1FCF(m[0]) != fcfPPS || len(m[0]) < 7 || m[0][3]&0xfe != fcfEOP || int(m[0][6])+1 != fcds {
		t.Fatalf("frames %x, want PPS-EOP of %d frames", m, fcds)
	}
	got := t4.NewPage(t4.Width, false)
	rx := t4.NewRx(got, false)
	for i := 0; i < len(block)*8 && !rx.Done; i++ {
		rx.Bit(int(block[i/8]>>(i%8)) & 1)
	}
	rx.End()
	if got.Rows != page.Rows || !bytes.Equal(got.Bits, page.Bits) {
		t.Fatalf("page: %d rows, want %d", got.Rows, page.Rows)
	}
	l.send(c1Frame(fcfMCF, true, false))
	if m = l.message(10); len(m) != 1 || c1FCF(m[0]) != fcfDCN {
		t.Fatalf("frames %x, want a DCN", m)
	}
	l.sendCode(dleEOT)
	if r := l.result(2); r != C1OK {
		t.Fatalf("result %v after DLE EOT, want OK", r)
	}
	if s := l.c1V34Finish(); s.Result != OK || !s.V34 || s.Pages != 1 || s.RemoteIdent != "+1 555 0199" {
		t.Fatalf("machine %+v", s)
	}
}

// c1Without makes a line to a machine without V.34: the engine (with
// V.34) goes on as class 1.
func c1Without(t *testing.T, engineSends bool) *c1Line {
	cfg := Config{ECM: true, Sending: !engineSends, Ident: "+1 555 0199"}
	if !engineSends {
		cfg.NextPage = func() *t4.Page { return nil }
	}
	l := newC1Line(t, "audio", cfg, engineSends, false)
	if err := l.c.V34(14, 1, nil); err != nil {
		t.Fatal(err)
	}
	return l
}

// TestClass1V34CallsOneWithout calls a machine without V.8: its V.21
// flags remove the modem; +FRH's CONNECT and the CSI come as in class
// 1, with no +F34:.
func TestClass1V34CallsOneWithout(t *testing.T) {
	t.Parallel()
	l := c1Without(t, true)
	if r := l.result(20); r != C1Connect {
		t.Fatalf("result %v, want CONNECT", r)
	}
	it, ok := l.item(10)
	if !ok || it.code != 0 || !it.fcsOK || c1FCF(it.frame) != fcfCSI {
		t.Fatalf("item %+v, want the CSI", it)
	}
	if bytes.Contains(l.toDTE, []byte("+F34:")) {
		t.Fatal("+F34: without V.34")
	}
}

// TestClass1V34AnswersOneWithout answers a caller without V.8 (no CM):
// the ANSam was the CED, then +FTH's CONNECT for the DTE's DIS.
func TestClass1V34AnswersOneWithout(t *testing.T) {
	t.Parallel()
	l := c1Without(t, false)
	if r := l.result(20); r != C1Connect {
		t.Fatalf("result %v, want CONNECT", r)
	}
	if bytes.Contains(l.toDTE, []byte("+F34:")) {
		t.Fatal("+F34: without V.34")
	}
	l.send(c1Frame(fcfDIS, true, false, c1DIS()...))
	if r := l.result(10); r != C1OK {
		t.Fatalf("result %v, want OK", r)
	}
}
