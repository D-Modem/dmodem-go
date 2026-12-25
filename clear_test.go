// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestClear runs calls on a clear channel between two Go modems: 64
// kbit/s in A-law and in mu-law (with LAPM), and V.110 at user rates of
// each intermediate rate, with the answerer's rate set or found by its
// hunt. The data arrives both ways, and a V.110 hang-up ends the call
// on both sides.
func TestClear(t *testing.T) {
	for _, tc := range []struct {
		law      g711.Law
		ans, cal int // the V.110 rates
	}{
		{g711.ALaw, 0, 0}, {g711.ULaw, 0, 0},
		{g711.ALaw, 0, 2400}, {g711.ALaw, 0, 9600}, {g711.ALaw, 0, 14400}, {g711.ALaw, 0, 38400},
		{g711.ALaw, 1200, 1200}, {g711.ALaw, 56000, 56000},
	} {
		t.Run(fmt.Sprintf("law%d/%d-%d", tc.law, tc.ans, tc.cal), func(t *testing.T) {
			p := newCallPairCfg(Config{Law: tc.law, Modulation: pump.Clear}, Config{Law: tc.law, ClearLine: true})
			// (the calls started already with no V.110: again with it)
			p.a.mu.Lock()
			p.a.S.V110 = tc.ans
			p.a.startLocked(false)
			p.a.mu.Unlock()
			p.c.mu.Lock()
			p.c.S.V110 = tc.cal
			p.c.startLocked(true)
			p.c.mu.Unlock()
			if !p.run(500, func() bool { return p.a.State() == Online && p.c.State() == Online }) {
				t.Fatalf("no connection: answerer %v, caller %v", p.a.State(), p.c.State())
			}
			want := 64000
			if tc.cal != 0 {
				want = tc.cal
			}
			if tx, rx := p.a.pump.Rates(); tx != want || rx != want {
				t.Errorf("answerer at %d/%d, want %d", tx, rx, want)
			}
			da, dc := bytes.Repeat([]byte("from the answerer "), 10), bytes.Repeat([]byte("from the caller "), 10)
			p.a.Write(da)
			p.c.Write(dc)
			p.run(1000, func() bool { return len(p.toA) >= len(dc) && len(p.toC) >= len(da) })
			if !bytes.Equal(p.toA, dc) || !bytes.Equal(p.toC, da) {
				t.Fatalf("answerer got %q, caller got %q", p.toA, p.toC)
			}
			if tc.cal == 0 || tc.cal == 56000 {
				return
			}
			p.c.Hangup()
			if !p.run(250, func() bool { return p.a.State() == Idle && p.c.State() == Idle }) {
				t.Errorf("after the hang-up: answerer %v, caller %v", p.a.State(), p.c.State())
			}
		})
	}
}

// TestClearB2 runs calls on a clear channel between two Go modems with
// the link layers of B2: X.75 and V.120 (the data both ways, then a
// hang-up whose DISC ends the call on both sides), PPP (a frame both
// ways),
// and V.110 with X.75: asynchronous V.110 uses the link of the modem,
// synchronous V.110 uses X.75.
func TestClearB2(t *testing.T) {
	frame := pppAsync([]byte{0xff, 0x03, 0xc0, 0x21, 0x01, 0x07, 0x00, 0x04, 0x7e, 0x7d})
	for _, tc := range []struct {
		name  string
		b2    link.B2
		v110  int
		sync  bool
		proto link.Protocol
	}{
		{"X.75", link.B2X75, 0, false, link.X75},
		{"V.120", link.B2V120, 0, false, link.V120},
		{"PPP", link.B2PPP, 0, false, link.PPP},
		{"V.110 async", link.B2X75, 9600, false, link.LAPM},
		{"V.110 sync", link.B2X75, 9600, true, link.X75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newCallPairCfg(Config{Law: g711.ALaw, Modulation: pump.Clear}, Config{Law: g711.ALaw, ClearLine: true})
			for _, m := range []*Modem{p.a, p.c} {
				m.mu.Lock()
				m.S.B2, m.S.V110, m.S.V110Sync = tc.b2, tc.v110, tc.sync
				m.startLocked(m == p.c)
				m.mu.Unlock()
			}
			if !p.run(500, func() bool { return p.a.State() == Online && p.c.State() == Online }) {
				t.Fatalf("no connection: answerer %v, caller %v", p.a.State(), p.c.State())
			}
			if pa, pc := p.a.link.Protocol(), p.c.link.Protocol(); pa != tc.proto || pc != tc.proto {
				t.Fatalf("protocol %v/%v, want %v", pa, pc, tc.proto)
			}
			da, dc := bytes.Repeat([]byte("from the answerer "), 40), bytes.Repeat([]byte("from the caller "), 40)
			if tc.proto == link.PPP {
				da, dc = frame, frame
			}
			p.a.Write(da)
			p.c.Write(dc)
			p.run(1000, func() bool { return len(p.toA) >= len(dc) && len(p.toC) >= len(da) })
			if !bytes.Equal(p.toA, dc) || !bytes.Equal(p.toC, da) {
				t.Fatalf("answerer got %q, caller got %q", p.toA, p.toC)
			}
			if tc.proto == link.PPP {
				// (nothing on 64 kbit/s tells the answerer: the line does)
				return
			}
			p.c.Hangup()
			if !p.run(250, func() bool { return p.a.State() == Idle && p.c.State() == Idle }) {
				t.Errorf("after the hang-up: answerer %v, caller %v", p.a.State(), p.c.State())
			}
		})
	}
}

// pppAsync returns a PPP frame in the asynchronous framing of RFC 1662:
// flag, the octets and their FCS-16 with escapes, flag.
func pppAsync(d []byte) []byte {
	out := []byte{0x7e}
	put := func(c byte) {
		if c == 0x7e || c == 0x7d || c < 0x20 {
			out = append(out, 0x7d, c^0x20)
			return
		}
		out = append(out, c)
	}
	for _, c := range d {
		put(c)
	}
	fcs := ^link.FCS16(d)
	put(byte(fcs))
	put(byte(fcs >> 8))
	return append(out, 0x7e)
}
