// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/t38"
)

// t38Case is a fax call over T.38 between the Go and the C++ machine.
type t38Case struct {
	name     string
	version  int
	ecm      bool
	bps      int
	depth    int  // the redundancy of UDPTL (with fec: FEC of depth packets)
	fec      bool // FEC in place of the redundancy
	lose     int  // each lose'th packet is lost, both ways (0: none)
	localTCF bool
	v34      bool // both offer V.34 half-duplex over T.38 (clause 10)
}

// wantBps returns the rate of the pages: the primary channel's with
// V.34, else bps.
func (c t38Case) wantBps() int {
	if c.v34 {
		return 33600
	}
	return c.bps
}

// t38Cases are the T.38 interop calls.
var t38Cases = []t38Case{
	{name: "v0 V.17", version: 0, bps: 14400},
	{name: "v0 ECM", version: 0, ecm: true, bps: 14400},
	{name: "v2 V.29", version: 2, bps: 9600},
	{name: "v3 ECM V.27ter", version: 3, ecm: true, bps: 4800, depth: 3},
	{name: "v2 redundancy lose 5", version: 2, bps: 14400, depth: 3, lose: 5},
	{name: "v2 ECM redundancy lose 5", version: 2, ecm: true, bps: 14400, depth: 3, lose: 5},
	{name: "v2 FEC lose 5", version: 2, bps: 14400, depth: 3, fec: true, lose: 5},
	{name: "v0 ECM FEC lose 4", version: 0, ecm: true, bps: 9600, depth: 3, fec: true, lose: 4},
	{name: "v0 local TCF", version: 0, bps: 14400, localTCF: true},
	{name: "v3 ECM V.34", version: 3, ecm: true, bps: 14400, v34: true},
	{name: "v3 ECM V.34 redundancy lose 5", version: 3, ecm: true, bps: 14400, depth: 3, lose: 5, v34: true},
}

// args returns the arguments of dmodem-faxpeer for the case.
func (c t38Case) args() []string {
	a := []string{"-t", strconv.Itoa(c.version), "-b", strconv.Itoa(c.bps)}
	if c.ecm {
		a = append(a, "-e")
	}
	if c.depth > 0 {
		a = append(a, "-r", strconv.Itoa(c.depth))
	}
	if c.fec {
		a = append(a, "-f")
	}
	if c.localTCF {
		a = append(a, "-l")
	}
	if c.v34 {
		a = append(a, "-3")
	}
	return a
}

// config sets the T.38 settings of the case in cfg. The packets of the
// machine go to *out.
func (c t38Case) config(cfg *fax.Config, out *[][]byte) {
	cfg.T38 = true
	cfg.T38LocalTCF = c.localTCF
	cfg.MaxBps = c.bps
	cfg.ECM = c.ecm
	cfg.T38V34 = c.v34
	ec := t38.ECNone
	switch {
	case c.depth > 0 && c.fec:
		ec = t38.ECFEC
	case c.depth > 0:
		ec = t38.ECRedundancy
	}
	tx := t38.NewUDPTLTx(ec, c.depth, 1)
	cfg.T38Tx = func(p *t38.IFP) {
		ifp, err := p.Encode(c.version)
		if err != nil {
			panic(fmt.Sprintf("%+v: %v", p, err))
		}
		pkt, err := tx.Packet(ifp, 1500)
		if err != nil {
			panic(err)
		}
		*out = append(*out, pkt)
	}
}

// writeTick writes a tick of packets to the C++ machine, without the
// packets that the loss takes.
func writeTick(w io.Writer, pkts [][]byte, lose int, sent *int) error {
	var keep [][]byte
	for _, p := range pkts {
		if *sent++; lose > 0 && *sent%lose == 0 {
			continue
		}
		keep = append(keep, p)
	}
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(keep)))
	for _, p := range keep {
		b = binary.LittleEndian.AppendUint16(b, uint16(len(p)))
		b = append(b, p...)
	}
	_, err := w.Write(b)
	return err
}

// readTick reads a tick of packets from the C++ machine.
func readTick(r io.Reader) ([][]byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	pkts := make([][]byte, binary.LittleEndian.Uint16(h[:]))
	for k := range pkts {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		pkts[k] = make([]byte, binary.LittleEndian.Uint16(h[:]))
		if _, err := io.ReadFull(r, pkts[k]); err != nil {
			return nil, err
		}
	}
	return pkts, nil
}

// runFaxT38 runs a call over T.38 between the Go machine m and the C++
// machine p, in ticks of 20 ms, until both are done or 10 minutes pass.
//
//   - out: the packets that m sent since the last tick.
func runFaxT38(t *testing.T, c t38Case, m *fax.Machine, p *faxPeer, out *[][]byte) {
	t.Helper()
	rx := t38.NewUDPTLRx()
	deliver := func(ifp []byte, _ uint16) {
		if ifp == nil {
			m.T38Lost()
			return
		}
		q, err := t38.Decode(ifp, c.version)
		if err != nil {
			t.Fatalf("% x: %v", ifp, err)
		}
		m.T38Rx(&q)
	}
	var toCpp, toGo int
	for f := 0; f < 50*600; f++ {
		if err := writeTick(p.in, *out, c.lose, &toCpp); err != nil {
			t.Fatal(err)
		}
		*out = (*out)[:0]
		pkts, err := readTick(p.out)
		if err != nil {
			t.Fatal(err)
		}
		for _, pkt := range pkts {
			if toGo++; c.lose > 0 && toGo%c.lose == 0 {
				continue
			}
			if err := rx.Packet(pkt, deliver); err != nil {
				t.Fatal(err)
			}
		}
		m.T38Time(160)
		if m.Status().Done && p.doneLine() != "" {
			return
		}
	}
	t.Fatalf("the call did not end: Go %+v, C++ %q", m.Status(), p.doneLine())
}

// TestFaxT38GoToCpp sends three pages from the Go fax machine to the C++
// one over T.38.
func TestFaxT38GoToCpp(t *testing.T) {
	for _, c := range t38Cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			p := startFaxPeer(t, append(c.args(), "receive", filepath.Join(dir, "page"))...)
			pages, next := faxPages(), 0
			var out [][]byte
			cfg := fax.Config{Sending: true, Ident: "+1 555 0100"}
			c.config(&cfg, &out)
			cfg.NextPage = func() *t4.Page {
				if next == len(pages) {
					return nil
				}
				next++
				return pages[next-1]
			}
			if testing.Verbose() {
				cfg.Log = func(f string, a ...any) { t.Logf("go "+f, a...) }
			}
			m := fax.New(cfg)
			runFaxT38(t, c, m, p, &out)
			s := m.Status()
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			if s.RemoteIdent != "+1 555 0299" || s.ECM != c.ecm || s.Bps != c.wantBps() || s.V34 != c.v34 {
				t.Fatalf("Go %+v", s)
			}
			var got []*t4.Page
			for i := range pages {
				got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
			}
			checkPages(t, got, pages, true)
		})
	}
}

// TestFaxT38CppToGo sends three pages from the C++ fax machine to the Go
// one over T.38.
func TestFaxT38CppToGo(t *testing.T) {
	for _, c := range t38Cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pages := faxPages()
			args := append(c.args(), "send")
			for i, pg := range pages {
				path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
				writePBM(t, path, pg)
				args = append(args, path)
			}
			p := startFaxPeer(t, args...)
			var got []*t4.Page
			var out [][]byte
			cfg := fax.Config{Ident: "+1 555 0199"}
			c.config(&cfg, &out)
			cfg.PageReceived = func(pg *t4.Page) { got = append(got, pg) }
			if testing.Verbose() {
				cfg.Log = func(f string, a ...any) { t.Logf("go "+f, a...) }
			}
			m := fax.New(cfg)
			runFaxT38(t, c, m, p, &out)
			s := m.Status()
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			if s.RemoteIdent != "+1 555 0200" || s.ECM != c.ecm || s.Bps != c.wantBps() || s.V34 != c.v34 {
				t.Fatalf("Go %+v", s)
			}
			checkPages(t, got, pages, true)
		})
	}
}
