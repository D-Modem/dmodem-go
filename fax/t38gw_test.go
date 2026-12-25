// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/t38"
)

// The tests are ports of dsp/test/t38_gateway_test.cpp: a fax machine on
// the audio, the gateway, and a fax machine on T.38.

// gwNet is the call through a gateway.
type gwNet struct {
	name      string
	audioSnds bool // the machine on the audio sends the document
	ecm       bool
	bps       int
	gw        GatewayConfig
	version   int
	depth     int // the redundancy of UDPTL
	lose      int // each lose'th packet is lost (0: none), both ways
}

// gwCall runs a call through a gateway for 10 minutes at most: the
// audio goes through a G.711 codec each way, each IFP packet goes on
// UDPTL and is one tick of 20 ms late. It returns the status of the
// sender, of the receiver and of the gateway, the pages that the
// receiver got and the indicators that the gateway sent.
func gwCall(t *testing.T, net gwNet, snd, rcv Config, pages []*t4.Page) (Status, Status, GatewayStatus, []*t4.Page, []t38.Indicator) {
	t.Helper()
	var got []*t4.Page
	next := 0
	snd.Sending = true
	snd.NextPage = func() *t4.Page {
		if next >= len(pages) {
			return nil
		}
		next++
		return pages[next-1]
	}
	rcv.PageReceived = func(p *t4.Page) { got = append(got, p) }
	audio, term := &snd, &rcv
	if !net.audioSnds {
		audio, term = term, audio
	}
	ec := t38.ECNone
	if net.depth > 0 {
		ec = t38.ECRedundancy
	}
	// One UDPTL each way: toTerm from the gateway, toGw from the T.38
	// machine.
	type way struct {
		tx   *t38.UDPTLTx
		rx   *t38.UDPTLRx
		line [][]byte
		sent int
	}
	toTerm := &way{tx: t38.NewUDPTLTx(ec, net.depth, 1), rx: t38.NewUDPTLRx()}
	toGw := &way{tx: t38.NewUDPTLTx(ec, net.depth, 1), rx: t38.NewUDPTLRx()}
	send := func(w *way) func(p *t38.IFP) {
		return func(p *t38.IFP) {
			ifp, err := p.Encode(net.version)
			if err != nil {
				t.Fatalf("%+v: %v", p, err)
			}
			pkt, err := w.tx.Packet(ifp, 1500)
			if err != nil {
				t.Fatal(err)
			}
			if w.sent++; net.lose == 0 || w.sent%net.lose != 0 {
				w.line = append(w.line, pkt)
			}
		}
	}
	term.T38 = true
	term.T38Tx = send(toGw)
	gc := net.gw
	var inds []t38.Indicator
	gwSend := send(toTerm)
	gc.T38Tx = func(p *t38.IFP) {
		if !p.Data {
			inds = append(inds, t38.Indicator(p.Type))
		}
		gwSend(p)
	}
	if testing.Verbose() {
		snd.Log = func(f string, a ...any) { t.Logf("snd "+f, a...) }
		rcv.Log = func(f string, a ...any) { t.Logf("rcv "+f, a...) }
		gc.Log = func(f string, a ...any) { t.Logf("gw  "+f, a...) }
	}
	a, b := New(*audio), New(*term)
	g := NewGateway(gc)
	// deliver gives the packets that came on a way to rx.
	deliver := func(w *way, lost func(), rx func(p *t38.IFP)) {
		pkts := w.line
		w.line = nil
		for _, pkt := range pkts {
			err := w.rx.Packet(pkt, func(ifp []byte, _ uint16) {
				if ifp == nil {
					lost()
					return
				}
				p, err := t38.Decode(ifp, net.version)
				if err != nil {
					t.Fatalf("% x: %v", ifp, err)
				}
				rx(&p)
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	gin, gout := make([]int16, n), make([]int16, n)
	oct := make([]byte, n)
	line := func(dst, src []int16) {
		g711.Encode(g711.ALaw, oct, src)
		g711.Decode(g711.ALaw, dst, oct)
	}
	for f := 0; f < 50*600; f++ {
		deliver(toTerm, b.T38Lost, b.T38Rx)
		deliver(toGw, g.T38Lost, g.T38Rx)
		a.Process(ain, aout)
		line(gin, aout)
		g.Audio(gin, gout)
		line(ain, gout)
		b.T38Time(n)
		if a.Status().Done && b.Status().Done {
			break
		}
	}
	s, r := a.Status(), b.Status()
	if !net.audioSnds {
		s, r = r, s
	}
	return s, r, g.Status(), got, inds
}

// TestGateway sends documents through a gateway, each way: with and
// without ECM, on V.17, V.29 and V.27ter, with CNG or CED first, with packets lost (UDPTL
// redundancy makes them up), and with a gateway that removes ECM or
// the faster modems.
func TestGateway(t *testing.T) {
	nets := []gwNet{
		{name: "audio_to_t38", audioSnds: true, bps: 14400},
		{name: "t38_to_audio", bps: 14400},
		{name: "audio_to_t38_ecm", audioSnds: true, ecm: true, bps: 14400},
		{name: "t38_to_audio_ecm", ecm: true, bps: 14400},
		{name: "audio_to_t38_v29", audioSnds: true, bps: 9600, gw: GatewayConfig{MaxBps: 9600}},
		{name: "t38_to_audio_v27", bps: 4800, gw: GatewayConfig{MaxBps: 4800}},
		{name: "audio_to_t38_noecm", audioSnds: true, bps: 14400, gw: GatewayConfig{NoECM: true}},
		{name: "t38_to_audio_v2_lose", ecm: true, bps: 14400, version: 2, depth: 3, lose: 7},
		{name: "audio_to_t38_v3_lose", audioSnds: true, bps: 14400, version: 3, depth: 3, lose: 7},
	}
	for _, net := range nets {
		t.Run(net.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{lightPage(1, 1100, true), lightPage(2, 500, false)}
			// Both machines want ECM; the gateway can remove it.
			snd := Config{Ident: "+1 555 0100", ECM: true}
			rcv := Config{Ident: "+1 555 0199", ECM: net.ecm || net.gw.NoECM}
			s, r, gs, got, inds := gwCall(t, net, snd, rcv, pages)
			if s.Result != OK || r.Result != OK || s.Pages != 2 || r.Pages != 2 {
				t.Fatalf("sender %+v, receiver %+v, gateway %+v", s, r, gs)
			}
			if s.Bps != net.bps || r.Bps != net.bps || s.ECM != net.ecm || r.ECM != net.ecm {
				t.Errorf("sender %d ECM %v, receiver %d ECM %v, want %d ECM %v", s.Bps, s.ECM, r.Bps, r.ECM, net.bps, net.ecm)
			}
			if !gs.Fax || !gs.Done || gs.Pages != 2 || gs.Bps != net.bps || gs.ECM != net.ecm || gs.AudioSends != net.audioSnds {
				t.Errorf("gateway %+v", gs)
			}
			// The tone of the machine on the audio goes first: CNG of a
			// sender, CED of a receiver.
			tone := t38.IndCED
			if net.audioSnds {
				tone = t38.IndCNG
			}
			if len(inds) == 0 || inds[0] != tone {
				t.Errorf("indicators %v, want %v first", inds[:min(len(inds), 4)], tone)
			}
			audioID, termID := "+1 555 0100", "+1 555 0199"
			if !net.audioSnds {
				audioID, termID = termID, audioID
			}
			if gs.AudioIdent != audioID || gs.T38Ident != termID {
				t.Errorf("gateway idents %q %q", gs.AudioIdent, gs.T38Ident)
			}
			if len(got) != len(pages) {
				t.Fatalf("%d pages, want %d", len(got), len(pages))
			}
			for i, p := range got {
				if p.Rows != pages[i].Rows || p.BadRows != 0 || (net.ecm && !bytes.Equal(p.Bits, pages[i].Bits)) {
					t.Errorf("page %d: %d rows (%d bad), want %d", i, p.Rows, p.BadRows, pages[i].Rows)
				}
			}
		})
	}
}

// BenchmarkGateway measures the gateway on a page from the audio at
// 14400 bit/s: the V.21 receiver, the V.17 receiver and the T.4 data to
// T.38 for each second of audio.
func BenchmarkGateway(b *testing.B) {
	var tx Tx
	tx.Init(ModV17_14400, false, 8000, func() int { return 1 })
	sig := make([]int16, 8000)
	for i := range sig {
		sig[i] = int16(tx.Sample())
	}
	g := NewGateway(GatewayConfig{T38Tx: func(*t38.IFP) {}})
	g.audioSends, g.dcsRate = true, 0
	g.startFastRx()
	b.ResetTimer()
	for b.Loop() {
		g.Audio(sig, nil)
	}
}

// FuzzGateway gives the gateway any IFP packets that decode, with audio
// between them: it must not stop or panic.
func FuzzGateway(f *testing.F) {
	f.Add([]byte{0x00, 0x01, 0x02, 0xc0, 0x01, 0x00, 0x05, 0xff, 0x03, 0x80, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		g := NewGateway(GatewayConfig{T38Tx: func(*t38.IFP) {}})
		out := make([]int16, 160)
		for len(b) > 1 {
			n := min(int(b[0])%32+1, len(b)-1)
			if p, err := t38.Decode(b[1:1+n], 2); err == nil {
				g.T38Rx(&p)
			} else {
				g.T38Lost()
			}
			b = b[1+n:]
			g.Audio(nil, out)
		}
		for range 50 {
			g.Audio(nil, out)
		}
	})
}
