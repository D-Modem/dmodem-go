// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// ppDTE is a DTE with the packet protocol (T.32 Table 30): it answers
// each length octet and each end with <ACK>, and a body of the wrong
// length with <NAK>. It can lose an octet of one packet, and send <ENQ>
// at one packet.
type ppDTE struct {
	t                   *Terminal
	text                bytes.Buffer // the bodies and the raw octets
	n                   int          // the body's length
	inBody              bool
	body                []byte
	packets, sohs, naks int
	drop, enq           int // the packet whose octet is lost, at which <ENQ> goes (-1: none)
	dropped, enqueried  bool
}

// read takes what the terminal has for the DTE and answers it.
func (d *ppDTE) read() {
	d.t.mu.Lock()
	b := append([]byte(nil), d.t.out...)
	d.t.out = d.t.out[:0]
	d.t.mu.Unlock()
	for _, c := range b {
		d.octet(c)
	}
}

// octet takes one octet from the terminal.
func (d *ppDTE) octet(c byte) {
	if !d.inBody {
		if c == ppDC1 || c == ppDC3 || c == ppCAN {
			d.text.WriteByte(c)
			return
		}
		d.n, d.inBody, d.body = int(c), true, nil
		if d.enq >= 0 && d.packets >= d.enq && !d.enqueried {
			// <ENQ> after <ACK>: the body is cut short (9.8)
			d.enqueried = true
			d.t.Write([]byte{ppACK, ppENQ})
			return
		}
		d.t.Write([]byte{ppACK})
		return
	}
	if c != ppETB && c != ppSOH {
		if d.packets == d.drop && !d.dropped && len(d.body) == 14 {
			d.dropped = true // (lost on the line)
			return
		}
		d.body = append(d.body, c)
		return
	}
	if len(d.body) != d.n {
		d.naks++
		d.body = nil
		d.t.Write([]byte{ppNAK})
		return
	}
	d.text.Write(d.body)
	d.packets++
	d.body = nil
	if c == ppSOH {
		// the next body follows, with the same length
		d.sohs++
	} else {
		d.inBody = false
	}
	d.t.Write([]byte{ppACK})
}

// TestFax2PacketProtocol sends a page between two Go modems with
// +FPP=1 on both (a port of Core.Fax2PacketProtocol): each DTE gets the
// results and B's page in packets. B's page has its <SOH> and <ETB>
// octets as <DLE>A and <DLE>W (9.6), its full packets end with <SOH>,
// a packet that loses an octet gets a <NAK> and comes again, and so
// does a packet after <ENQ>.
func TestFax2PacketProtocol(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	page := t4.NewPage(t4.Width, true)
	row := make([]byte, t4.Stride(t4.Width))
	for range 400 {
		// (a few black runs: random codes, and a page that goes in
		// seconds)
		clear(row)
		for range 12 {
			x := rnd.Intn(t4.Width - 40)
			for k := range 1 + rnd.Intn(30) {
				row[(x+k)>>3] |= 0x80 >> ((x + k) & 7)
			}
		}
		page.AddRow(row)
	}
	for run := range 3 {
		t.Run(fmt.Sprint("run ", run), func(t *testing.T) {
			p := newPair(t)
			da := &ppDTE{t: p.a, drop: -1, enq: -1}
			db := &ppDTE{t: p.b, drop: -1, enq: -1}
			if run > 0 {
				db.drop = 15
			}
			if run == 2 {
				db.enq = 20
			}
			// (the echo and its OK before the packets)
			p.a.Write([]byte("ATE0\r"))
			p.b.Write([]byte("ATE0\r"))
			p.read()
			p.a.Write([]byte("AT+FCLASS=2.0;+FPP=1\rATD\r"))
			p.b.Write([]byte("AT+FCLASS=2.0;+FPP=1\rATA\r"))
			runPP(t, p, da, db, func() bool { return strings.Count(da.text.String(), "OK") >= 2 })
			p.a.Write([]byte("AT+FDT\r"))
			runPP(t, p, da, db, func() bool { return strings.Contains(da.text.String(), "CONNECT") })
			p.a.Write(fax2PageData(page))
			runPP(t, p, da, db, func() bool { return strings.Count(da.text.String(), "OK") >= 3 })
			p.a.Write([]byte("AT+FET=2\r"))
			p.b.Write([]byte("AT+FDR\r"))
			runPP(t, p, da, db, func() bool { return strings.Contains(db.text.String(), "CONNECT") })
			p.b.Write([]byte{0x12})
			runPP(t, p, da, db, func() bool { return strings.Contains(db.text.String(), "+FET:2") })
			bt := db.text.String()
			c := strings.Index(bt, "CONNECT")
			data := bt[c:]
			if !strings.Contains(data, "\x10A") && !strings.Contains(data, "\x10W") {
				t.Errorf("no <DLE>A or <DLE>W in the page")
			}
			if strings.ContainsAny(data, "\x01\x17") {
				t.Errorf("a raw <SOH> or <ETB> in the page")
			}
			if db.sohs <= 5 || db.packets <= 15 {
				t.Errorf("%d packets, %d with <SOH>", db.packets, db.sohs)
			}
			wantNaks := 0
			if run > 0 {
				wantNaks = run
			}
			if db.naks != wantNaks {
				t.Errorf("%d <NAK>s, not %d", db.naks, wantNaks)
			}
			// The page whole: the data after CONNECT to <DLE><ETX>,
			// <DLE>A and <DLE>W as <SOH> and <ETB>.
			raw := data[strings.Index(data, "\r\n")+2:]
			raw = raw[:strings.Index(raw, "\x10\x03")]
			var d []byte
			for k := 0; k < len(raw); k++ {
				if raw[k] == 0x10 && k+1 < len(raw) {
					k++
					switch raw[k] {
					case 'A':
						d = append(d, 0x01)
					case 'W':
						d = append(d, 0x17)
					default:
						d = append(d, raw[k])
					}
					continue
				}
				d = append(d, raw[k])
			}
			got := t4.NewPage(t4.Width, true)
			got.Decode(d, t4.CompT4, 0, false, 0)
			if got.Rows != page.Rows || !bytes.Equal(got.Bits, page.Bits) {
				t.Errorf("the page: %d rows, not %d", got.Rows, page.Rows)
			}
		})
	}
}

// idle tells that no packet of the terminal waits for an answer.
func (d *ppDTE) idle() bool {
	d.t.mu.Lock()
	defer d.t.mu.Unlock()
	return d.t.pp.state == ppIdle && len(d.t.pp.q) == 0
}

// runPP runs the pair with packet protocol DTEs until cond is true.
func runPP(t *testing.T, p *pair, da, db *ppDTE, cond func() bool) {
	t.Helper()
	oa, ob := make([]int16, 160), make([]int16, 160)
	for range 3000 {
		p.a.M.Process(p.ia, oa)
		p.b.M.Process(p.ib, ob)
		p.a.Tick()
		p.b.Tick()
		copy(p.ib, oa)
		copy(p.ia, ob)
		da.read()
		db.read()
		// (and all the packets answered: the DTE's data after them
		// is no answer)
		if cond() && da.idle() && db.idle() {
			return
		}
	}
	t.Fatalf("timeout: A %q, B %q; A pp %d fax %v q %d cur %q; da %v %d %q", printPP(da.text.String()), printPP(db.text.String()), p.a.pp.state, p.a.faxData, len(p.a.pp.q), p.a.pp.cur, da.inBody, da.n, da.body)
}

// printPP returns the DTE's text without the page data.
func printPP(s string) string {
	if i := strings.Index(s, "CONNECT\r\n"); i >= 0 {
		if j := strings.Index(s[i:], "\x10\x03"); j >= 0 {
			return s[:i+9] + "<page>" + s[i+j:]
		}
	}
	return s
}

// TestPPTimeout checks the length octet again after 3 s with no answer,
// a single <DC1> of the fax engine as it is, and +FPP=0 after
// +FCLASS (8.5.1.1).
func TestPPTimeout(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\r"))
	term.out = term.out[:0]
	term.Write([]byte("AT+FCLASS=2.0;+FPP=1\r"))
	take := func() string {
		s := string(term.out)
		term.out = term.out[:0]
		return s
	}
	if got := take(); got != "\x02" {
		t.Fatalf("the first length octet: %q", got)
	}
	term.ppTick(ppTimeout - 1)
	if got := take(); got != "" {
		t.Fatalf("sent again too soon: %q", got)
	}
	term.ppTick(ppTimeout)
	if got := take(); got != "\x02" {
		t.Fatalf("not sent again: %q", got)
	}
	// <ACK>: "\r\n" and <ETB>; <ACK>: "OK"'s length octet.
	term.Write([]byte{ppACK})
	term.Write([]byte{ppACK})
	if got := take(); got != "\r\n\x17\x02" {
		t.Fatalf("got %q", got)
	}
	term.faxData = true
	term.data([]byte{ppDC1})
	term.faxData = false
	if got := take(); got != "" {
		t.Fatalf("a <DC1> before the packet's answer: %q", got)
	}
	for range 4 {
		term.Write([]byte{ppACK})
	}
	if got := take(); got != "OK\x17\x02\r\n\x17\x11" {
		t.Fatalf("got %q", got)
	}
	term.Write([]byte("AT+FCLASS=0\r"))
	if got := take(); got != "\r\nOK\r\n" {
		t.Fatalf("+FCLASS=0 in packets: %q", got)
	}
}
