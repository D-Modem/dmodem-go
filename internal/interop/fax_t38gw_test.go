// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/t38"
)

// TestFaxGatewayCpp sends three pages through the Go T.38 gateway
// between two C++ fax machines: one on the audio (through G.711 with a
// little noise), one on T.38 (UDPTL). Each direction, with and without
// ECM, on V.17 and V.29, and with lost packets that the redundancy
// makes up.
func TestFaxGatewayCpp(t *testing.T) {
	cases := []struct {
		name      string
		audioSnds bool
		ecm       bool
		bps       int
		version   int
		depth     int
		lose      int
	}{
		{"audio to T.38 V.17", true, false, 14400, 0, 0, 0},
		{"T.38 to audio V.17", false, false, 14400, 0, 0, 0},
		{"audio to T.38 ECM", true, true, 14400, 2, 0, 0},
		{"T.38 to audio ECM", false, true, 14400, 2, 0, 0},
		{"audio to T.38 V.29", true, false, 9600, 3, 0, 0},
		{"T.38 to audio ECM V.29 lose 6", false, true, 9600, 2, 3, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pages := faxPages()
			var send []string
			for i, pg := range pages {
				path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
				writePBM(t, path, pg)
				send = append(send, path)
			}
			common := []string{"-b", strconv.Itoa(c.bps)}
			if c.ecm {
				common = append(common, "-e")
			}
			t38Args := append([]string{"-t", strconv.Itoa(c.version)}, common...)
			if c.depth > 0 {
				t38Args = append(t38Args, "-r", strconv.Itoa(c.depth))
			}
			sndArgs, rcvArgs := common, t38Args
			if !c.audioSnds {
				sndArgs, rcvArgs = t38Args, common
			}
			snd := startFaxPeer(t, append(append([]string{}, sndArgs...), append([]string{"send"}, send...)...)...)
			rcv := startFaxPeer(t, append(append([]string{}, rcvArgs...), "receive", filepath.Join(dir, "page"))...)
			audio, term := snd, rcv
			if !c.audioSnds {
				audio, term = rcv, snd
			}
			gs := runGateway(t, audio, term, c.version, c.depth, c.lose)
			for _, p := range []*faxPeer{snd, rcv} {
				if !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
					t.Fatalf("sender %q, receiver %q, gateway %+v", snd.doneLine(), rcv.doneLine(), gs)
				}
			}
			if !gs.Done || gs.Pages != 3 || gs.Bps != c.bps || gs.ECM != c.ecm || gs.AudioSends != c.audioSnds {
				t.Fatalf("gateway %+v", gs)
			}
			var got []*t4.Page
			for i := range pages {
				got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
			}
			checkPages(t, got, pages, c.ecm)
		})
	}
}

// runGateway runs a call through a Go gateway between the C++ machine
// audio on the audio and the C++ machine term on T.38, in ticks of
// 20 ms, until both are done or 10 minutes pass. It returns the status
// of the gateway.
//
//   - version: the T.38 version.
//   - depth: the redundancy of UDPTL.
//   - lose: each lose'th packet is lost, both ways (0: none).
func runGateway(t *testing.T, audio, term *faxPeer, version, depth, lose int) fax.GatewayStatus {
	t.Helper()
	ec := t38.ECNone
	if depth > 0 {
		ec = t38.ECRedundancy
	}
	tx, rx := t38.NewUDPTLTx(ec, depth, 1), t38.NewUDPTLRx()
	var out [][]byte
	cfg := fax.GatewayConfig{T38Tx: func(p *t38.IFP) {
		ifp, err := p.Encode(version)
		if err != nil {
			panic(fmt.Sprintf("%+v: %v", p, err))
		}
		pkt, err := tx.Packet(ifp, 1500)
		if err != nil {
			panic(err)
		}
		out = append(out, pkt)
	}}
	if testing.Verbose() {
		cfg.Log = func(f string, a ...any) { t.Logf("gw "+f, a...) }
	}
	g := fax.NewGateway(cfg)
	deliver := func(ifp []byte, _ uint16) {
		if ifp == nil {
			g.T38Lost()
			return
		}
		p, err := t38.Decode(ifp, version)
		if err != nil {
			t.Fatalf("% x: %v", ifp, err)
		}
		g.T38Rx(&p)
	}
	const n = 160
	rnd := rand.New(rand.NewPCG(7, 7))
	gin, gout := make([]int16, n), make([]int16, n)
	buf := make([]byte, 2*n)
	var toCpp, toGw int
	for f := 0; f < 50*600; f++ {
		// The T.38 leg: what the gateway sent at the last tick.
		if err := writeTick(term.in, out, lose, &toCpp); err != nil {
			t.Fatal(err)
		}
		out = out[:0]
		pkts, err := readTick(term.out)
		if err != nil {
			t.Fatal(err)
		}
		for _, pkt := range pkts {
			if toGw++; lose > 0 && toGw%lose == 0 {
				continue
			}
			if err := rx.Packet(pkt, deliver); err != nil {
				t.Fatal(err)
			}
		}
		// The audio leg.
		lineG711(gout, gout, 20, rnd)
		for i, x := range gout {
			binary.LittleEndian.PutUint16(buf[2*i:], uint16(x))
		}
		if _, err := audio.in.Write(buf); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(audio.out, buf); err != nil {
			t.Fatal(err)
		}
		for i := range gin {
			gin[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
		}
		lineG711(gin, gin, 20, rnd)
		g.Audio(gin, gout)
		if audio.doneLine() != "" && term.doneLine() != "" {
			return g.Status()
		}
	}
	t.Fatalf("the call did not end: audio %q, T.38 %q, gateway %+v", audio.doneLine(), term.doneLine(), g.Status())
	return fax.GatewayStatus{}
}
