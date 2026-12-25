// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/t38"
)

// The tests are ports of the T38Pair tests of dsp/test/t38_test.cpp:
// two machines over T.38.

// The transports of a t38Net.
const (
	tUDPTL = iota
	tRTP
	tTPKT
)

// lightPage makes a page with little text, as the light test document
// of the C++ tests: rows of text at the top, then white rows.
//
//   - seed: the pseudo random seed.
//   - rows: the rows of the page.
//   - fine: 196 lines an inch.
func lightPage(seed int64, rows int, fine bool) *t4.Page {
	text := textPage(seed, 96, fine)
	p := t4.NewPage(t4.Width, fine)
	row := make([]byte, t4.Stride(t4.Width))
	for y := range rows {
		clear(row)
		if y < text.Rows {
			copy(row, text.Bits[y*len(row):])
		}
		p.AddRow(row)
	}
	return p
}

// t38Net is the network between two machines over T.38.
type t38Net struct {
	version int
	ecm     bool
	bps     int
	lose    int // each lose'th packet is lost (0: none), both ways
	depth   int // the redundancy of UDPTL
	// burst: each burst'th packet of the fast data starts depth + 1
	// lost in a row, which the redundancy cannot make up (0: none).
	burst int
	// relay: the burst is lost before a relay that numbers the packets
	// again (Asterisk's UDPTL on each side): no gap in the sequence
	// numbers.
	relay     bool
	fec       bool // FEC of depth packets each in place of the redundancy
	transport int
	localTCF  bool
}

// String gives the name of the test.
func (n t38Net) String() string {
	s := fmt.Sprintf("v%d", n.version)
	if n.ecm {
		s += "_ecm"
	}
	s += fmt.Sprintf("_%d", n.bps)
	if n.lose > 0 {
		s += fmt.Sprintf("_lose%d", n.lose)
	}
	if n.burst > 0 {
		s += fmt.Sprintf("_burst%d", n.burst)
	}
	if n.relay {
		s += "_relay"
	}
	if n.fec {
		s += "_fec"
	}
	s += [...]string{"", "_rtp", "_tpkt"}[n.transport]
	if n.localTCF {
		s += "_localtcf"
	}
	return s
}

// t38Side is one side of a call: its machine and its transport each
// way.
type t38Side struct {
	t      *testing.T
	net    t38Net
	m      *Machine
	tx     *t38.UDPTLTx
	rx     *t38.UDPTLRx
	rtpTx  t38.RTPTx
	rtpRx  *t38.RTPRx
	tpktRx t38.TPKTRx
	sent   int
	fast   int
	losing int
	inds   []t38.Indicator // the indicators that it sent
	line   [][]byte        // to the other side
}

// send puts an IFP packet of the machine on the line, unless it is one
// of the lost packets.
func (s *t38Side) send(p *t38.IFP) {
	ifp, err := p.Encode(s.net.version)
	if err != nil {
		s.t.Fatalf("%+v: %v", p, err)
	}
	if !p.Data {
		s.inds = append(s.inds, t38.Indicator(p.Type))
	}
	if s.net.burst > 0 && p.Data && p.Type != int(t38.DataV21) {
		if s.fast++; s.fast%s.net.burst == 0 {
			s.losing = s.net.depth + 1
		}
	}
	lost := s.losing > 0
	if lost {
		s.losing--
		if s.net.relay {
			return
		}
	}
	var pkt []byte
	switch s.net.transport {
	case tTPKT:
		// TCP loses nothing; its octets come in pieces of 5.
		pkt, err = t38.TPKTEncode(ifp, 1500)
		if err != nil {
			s.t.Fatal(err)
		}
		for k := 0; k < len(pkt); k += 5 {
			s.line = append(s.line, pkt[k:min(len(pkt), k+5)])
		}
		return
	case tRTP:
		pkt, err = s.rtpTx.Packet(ifp, 1500)
	default:
		pkt, err = s.tx.Packet(ifp, 1500)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	if s.net.lose > 0 {
		if s.sent++; s.sent%s.net.lose == 0 {
			lost = true
		}
	}
	if !lost {
		s.line = append(s.line, pkt)
	}
}

// deliver gives an IFP packet off the line to the machine.
func (s *t38Side) deliver(ifp []byte, _ uint16) {
	if ifp == nil {
		s.m.T38Lost()
		return
	}
	p, err := t38.Decode(ifp, s.net.version)
	if err != nil {
		s.t.Fatalf("% x: %v", ifp, err)
	}
	s.m.T38Rx(&p)
}

// in takes a packet (or, on TPKT, octets of the stream) off the line.
func (s *t38Side) in(b []byte) {
	var err error
	switch s.net.transport {
	case tTPKT:
		err = s.tpktRx.Data(b, s.deliver)
	case tRTP:
		_, err = s.rtpRx.Packet(b, s.deliver)
	default:
		err = s.rx.Packet(b, s.deliver)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

// t38Call runs a call between two machines over T.38 for 10 minutes
// at most, each packet one tick of 20 ms late. It returns the status of
// each side, the pages that the receiver got and the sides.
func t38Call(t *testing.T, net t38Net, snd, rcv Config, pages []*t4.Page) (Status, Status, []*t4.Page, [2]*t38Side) {
	t.Helper()
	var sides [2]*t38Side
	ec := t38.ECNone
	switch {
	case net.depth > 0 && net.fec:
		ec = t38.ECFEC
	case net.depth > 0:
		ec = t38.ECRedundancy
	}
	for k := range sides {
		sides[k] = &t38Side{t: t, net: net, tx: t38.NewUDPTLTx(ec, net.depth, 1), rx: t38.NewUDPTLRx(),
			rtpTx: t38.RTPTx{PT: 96, SSRC: uint32(0x1234 + k), Seq: 1000}, rtpRx: t38.NewRTPRx(96)}
	}
	var got []*t4.Page
	next := 0
	for k, c := range []*Config{&snd, &rcv} {
		c.T38 = true
		c.T38Tx = sides[k].send
		c.T38LocalTCF = net.localTCF
		if testing.Verbose() {
			who := [...]string{"snd ", "rcv "}[k]
			c.Log = func(f string, a ...any) { t.Logf(who+f, a...) }
		}
	}
	snd.Sending = true
	snd.NextPage = func() *t4.Page {
		if next >= len(pages) {
			return nil
		}
		next++
		return pages[next-1]
	}
	rcv.PageReceived = func(p *t4.Page) { got = append(got, p) }
	a, b := New(snd), New(rcv)
	sides[0].m, sides[1].m = a, b
	for n := 0; n < 8000*600; n += 160 {
		// What went out at the last tick arrives now.
		toB, toA := sides[0].line, sides[1].line
		sides[0].line, sides[1].line = nil, nil
		for _, p := range toB {
			sides[1].in(p)
		}
		for _, p := range toA {
			sides[0].in(p)
		}
		for _, s := range sides {
			s.rtpTx.TS += 160
		}
		a.T38Time(160)
		b.T38Time(160)
		if a.Status().Done && b.Status().Done {
			break
		}
	}
	return a.Status(), b.Status(), got, sides
}

// TestT38Pair sends a document from a sender to a receiver over T.38.
// Lost packets that the redundancy or FEC makes up do not matter, and
// ECM frames that lost some of their data are asked for again (after
// four PPRs for a block, at a lower rate).
func TestT38Pair(t *testing.T) {
	nets := []t38Net{
		{version: 0, bps: 14400}, {version: 0, ecm: true, bps: 14400},
		{version: 2, bps: 9600}, {version: 3, ecm: true, bps: 4800, depth: 3},
		{version: 0, bps: 14400, lose: 5, depth: 3}, {version: 2, ecm: true, bps: 14400, lose: 5, depth: 3},
		// ECM: bursts that the redundancy cannot make up in the data
		// of the frames.
		{version: 2, ecm: true, bps: 14400, depth: 3, burst: 40},
		{version: 0, ecm: true, bps: 9600, depth: 3, burst: 25},
		// A gap in the last frame of a page can still go by: it can be
		// short.
		{version: 2, ecm: true, bps: 14400, depth: 3, burst: 40, relay: true},
		{version: 3, ecm: true, bps: 14400, depth: 3, burst: 33, relay: true},
		// FEC: each lost packet comes back.
		{version: 2, bps: 14400, lose: 5, depth: 3, fec: true},
		{version: 0, ecm: true, bps: 9600, lose: 4, depth: 3, fec: true},
		{version: 2, ecm: true, bps: 14400, depth: 3, burst: 40, fec: true},
		// RTP, and TPKT on TCP.
		{version: 2, bps: 14400, transport: tRTP}, {version: 3, ecm: true, bps: 14400, transport: tRTP},
		{version: 1, bps: 9600, transport: tTPKT}, {version: 3, ecm: true, bps: 14400, transport: tTPKT},
	}
	for _, net := range nets {
		t.Run(net.String(), func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{lightPage(1, 1100, true), lightPage(2, 500, false)}
			// With a relay, a frame that lost some of its data can come
			// with a good FCS. MMR is decoded at the end of the page
			// and does not find it: MR rows do, as in the C++ test
			// document.
			snd := Config{Ident: "+1 555 0100", MaxBps: net.bps, ECM: net.ecm, NoMMR: net.relay}
			rcv := Config{Ident: "+1 555 0199", MaxBps: net.bps, ECM: net.ecm}
			s, r, got, _ := t38Call(t, net, snd, rcv, pages)
			if s.Result != OK || r.Result != OK || !s.Done || !r.Done || s.Pages != 2 || r.Pages != 2 {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			if net.ecm && net.burst > 0 {
				if s.Bps > net.bps || r.Bps != s.Bps {
					t.Errorf("rates %d %d", s.Bps, r.Bps)
				}
			} else if s.Bps != net.bps || r.Bps != net.bps {
				t.Errorf("rates %d %d, want %d", s.Bps, r.Bps, net.bps)
			}
			if s.ECM != net.ecm || s.RemoteIdent != "+1 555 0199" || r.RemoteIdent != "+1 555 0100" {
				t.Errorf("sender %+v, receiver %+v", s, r)
			}
			if len(got) != len(pages) {
				t.Fatalf("%d pages, want %d", len(got), len(pages))
			}
			for i, p := range got {
				if p.Rows != pages[i].Rows || p.BadRows != 0 || (s.ECM && !bytes.Equal(p.Bits, pages[i].Bits)) {
					t.Errorf("page %d: %d rows (%d bad), want %d", i, p.Rows, p.BadRows, pages[i].Rows)
				}
			}
		})
	}
}

// TestT38RateManagement checks T38FaxRateManagement (clause 8) with a
// page at 14400 bit/s without ECM. With transferredTCF (method 2) the
// TCF of the sender goes over T.38 (V.17 with the long training, the
// page with the short one). With localTCF (method 1), on UDPTL and on
// TPKT, no TCF goes and the receiver sends its CFR without one. The
// page comes at 14400 bit/s (no FTT).
func TestT38RateManagement(t *testing.T) {
	for _, net := range []t38Net{
		{version: 0, bps: 14400}, {version: 0, bps: 14400, localTCF: true},
		{version: 2, bps: 14400, localTCF: true, transport: tTPKT},
	} {
		t.Run(net.String(), func(t *testing.T) {
			s, r, got, sides := t38Call(t, net, Config{}, Config{}, []*t4.Page{textPage(4, 400, false)})
			if s.Result != OK || r.Result != OK || len(got) != 1 || s.Bps != 14400 || r.Bps != 14400 {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			count := func(ind t38.Indicator) int {
				n := 0
				for _, i := range sides[0].inds {
					if i == ind {
						n++
					}
				}
				return n
			}
			long := 1
			if net.localTCF {
				long = 0
			}
			if count(t38.IndV17_14400Long) != long || count(t38.IndV17_14400Short) != 1 {
				t.Errorf("long trainings %d, short %d", count(t38.IndV17_14400Long), count(t38.IndV17_14400Short))
			}
		})
	}
}

// TestT38V34 sends a document over V.34 half-duplex on T.38 (clause 10)
// between two machines: both with it (the pages at 33600 bit/s, also
// with lost packets that the redundancy makes up), and with only one
// side that offers it (V.21 and V.17, as on the audio).
func TestT38V34(t *testing.T) {
	cases := []struct {
		name     string
		net      t38Net
		snd, rcv bool // the side offers V.34 over T.38
	}{
		{"both", t38Net{version: 3, ecm: true, bps: 14400}, true, true},
		{"both, lost packets", t38Net{version: 3, ecm: true, bps: 14400, lose: 5, depth: 3}, true, true},
		{"sender only", t38Net{version: 3, ecm: true, bps: 14400}, true, false},
		{"receiver only", t38Net{version: 3, ecm: true, bps: 14400}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{lightPage(1, 1100, true), lightPage(2, 500, false)}
			snd := Config{Ident: "+1 555 0100", MaxBps: 14400, ECM: true, T38V34: c.snd}
			rcv := Config{Ident: "+1 555 0199", MaxBps: 14400, ECM: true, T38V34: c.rcv}
			s, r, got, _ := t38Call(t, c.net, snd, rcv, pages)
			if s.Result != OK || r.Result != OK || s.Pages != 2 || r.Pages != 2 {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			v34 := c.snd && c.rcv
			want := 14400
			if v34 {
				want = 33600
			}
			if s.V34 != v34 || r.V34 != v34 || s.Bps != want || r.Bps != want {
				t.Errorf("V.34 %v %v at %d %d, want %v at %d", s.V34, r.V34, s.Bps, r.Bps, v34, want)
			}
			if len(got) != len(pages) {
				t.Fatalf("%d pages, want %d", len(got), len(pages))
			}
			for i, p := range got {
				if p.Rows != pages[i].Rows || p.BadRows != 0 || !bytes.Equal(p.Bits, pages[i].Bits) {
					t.Errorf("page %d: %d rows (%d bad), want %d", i, p.Rows, p.BadRows, pages[i].Rows)
				}
			}
		})
	}
}
