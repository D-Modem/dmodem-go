// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/link"
)

// The codes after DLE of T.31's V.34 data mode, and the FCFs that the
// class 1.0 test uses (the caller's bit set).
const (
	c1DLE, c1ETX, c1EOT = 0x10, 0x03, 0x04
	c1Pri, c1Ctrl       = 0x6b, 0x6d
	c1PRate             = 0x6f
	fcfDIS, fcfCFR      = 0x80, 0x84
	fcfTSI, fcfDCS      = 0x43, 0x83
	fcfFCD, fcfPPS      = 0x07, 0xbf
	fcfMCF, fcfDCN      = 0x8c, 0xfb
	fcfEOP              = 0x2f
)

// c1DTE is fax software on a class 1.0 engine: it sends a page in T.30
// Annex F, a step for each item that the engine gives it.
type c1DTE struct {
	t      *testing.T
	in     []byte // to the engine
	out    []byte // from the engine
	step   int
	rate   int    // the primary channel's, in 2400 bit/s
	doc    []byte // the page in MH
	frames int
	done   bool // DLE EOT sent
}

// NextByte gives the engine the DTE's next byte (fax.Class1DTE).
func (d *c1DTE) NextByte() (byte, bool) {
	if len(d.in) == 0 {
		return 0, false
	}
	b := d.in[0]
	d.in = d.in[1:]
	return b, true
}

// WriteDTE takes the engine's bytes (fax.Class1DTE).
func (d *c1DTE) WriteDTE(b []byte) { d.out = append(d.out, b...) }

// send gives the engine a frame (address, control, FCF, FIF), the DLE
// codes doubled, then DLE ETX.
func (d *c1DTE) send(final bool, fcf byte, fif ...byte) {
	ctrl := byte(0x03)
	if final {
		ctrl = 0x13
	}
	for _, b := range append([]byte{0xff, ctrl, fcf}, fif...) {
		if b == c1DLE {
			d.in = append(d.in, c1DLE)
		}
		d.in = append(d.in, b)
	}
	d.in = append(d.in, c1DLE, c1ETX)
}

// next takes the next item from the engine: a frame (code 0, the FCF
// without the caller's bit; ok false for a bad FCS) or DLE and a code.
// It tells that one came.
func (d *c1DTE) next() (code byte, fcf byte, ok, got bool) {
	var f []byte
	for i := 0; i+1 < len(d.out); i++ {
		b := d.out[i]
		if b != c1DLE {
			f = append(f, b)
			continue
		}
		i++
		switch b = d.out[i]; {
		case b == c1DLE:
			f = append(f, c1DLE)
		case b == c1ETX && len(f) >= 5:
			d.out = d.out[i+1:]
			return 0, f[2] &^ 1, link.FCS16(f) == link.FCS16Good, true
		case b != c1ETX && len(f) == 0:
			d.out = d.out[i+1:]
			return b, 0, true, true
		default:
			f = f[:0]
		}
	}
	return 0, 0, false, false
}

// run takes the engine's items and answers them, as T.30 Annex F has
// it: the DIS gets TSI and DCS, the CFR the block on the primary
// channel, DLE ctrl after it the PPS-EOP, the MCF the DCN.
func (d *c1DTE) run() {
	for {
		code, fcf, ok, got := d.next()
		if !got {
			return
		}
		if code == 0 && !ok {
			d.t.Errorf("a frame with a bad FCS")
			continue
		}
		switch {
		case d.step == 0 && code == 0 && fcf == fcfDIS:
			ident := []byte("0010 555 1+         ")
			d.send(false, fcfTSI, ident...)
			// DCS on V.34: no rate, any length, MH, ECM of 256 octets
			d.send(true, fcfDCS, 0x00, 0x02, 0xf4, 0x04)
			d.step = 1
		case d.step == 1 && code == 0 && fcf == fcfCFR&^1:
			d.in = append(d.in, c1DLE, c1Pri)
			d.step = 2
		case d.step == 2 && code == c1Pri:
			d.step = 3
		case d.step == 3 && code > c1PRate:
			d.rate = int(code - c1PRate)
			for at := 0; at < len(d.doc); at += 256 {
				fr := make([]byte, 257)
				fr[0] = byte(d.frames)
				copy(fr[1:], d.doc[at:])
				d.send(false, fcfFCD, fr...)
				d.frames++
			}
			d.in = append(d.in, c1DLE, c1Ctrl)
			d.step = 4
		case d.step == 4 && code == c1Ctrl:
			d.send(true, fcfPPS, fcfEOP, 0, 0, byte(d.frames-1))
			d.step = 5
		case d.step == 5 && code == 0 && fcf == fcfMCF:
			d.send(true, fcfDCN)
			d.step = 6
		}
	}
}

// TestClass1V34GoToCpp sends a page from fax software on the Go class
// 1.0 engine (V.34 half-duplex, T.31's V.34 data mode) to the C++ fax
// machine on V.34.
func TestClass1V34GoToCpp(t *testing.T) {
	dir := t.TempDir()
	p := startFaxPeer(t, "-e", "-3", "receive", filepath.Join(dir, "page"))
	page := faxTestPage(4, 400, false)
	var b t4.Bits
	page.EncodeMH(&b, 0, false, true)
	d := &c1DTE{t: t, doc: make([]byte, (b.N+7)/8)}
	for k := range b.N {
		d.doc[k/8] |= byte(b.Get(k)) << (k % 8)
	}
	c := fax.NewClass1(true, 8000, d, false)
	if err := c.V34(14, 1, nil); err != nil {
		t.Fatal(err)
	}
	var results []fax.Class1Status
	runFaxStep(t, func(in, out []int16) bool {
		if s := c.Process(in, out); s != fax.C1None {
			results = append(results, s)
		}
		d.run()
		// the C++ machine's DCN went: DLE EOT
		if d.step == 6 && p.doneLine() != "" && !d.done {
			d.in = append(d.in, c1DLE, c1EOT)
			d.done = true
		}
		return d.done && !c.Busy()
	}, p, 20, func() string { return "step " + strconv.Itoa(d.step) })
	if len(results) < 2 || results[0] != fax.C1Connect || results[len(results)-1] != fax.C1OK {
		t.Fatalf("results %v, want CONNECT ... OK", results)
	}
	// DONE <result> <pages> <bps> ...: OK, a page, at the V.34 rate
	f := strings.Fields(p.doneLine())
	if len(f) < 4 || f[1] != "1" || f[2] != "1" || f[3] != strconv.Itoa(d.rate*2400) || !cppV34(p) {
		t.Fatalf("C++ %q, want a page at %d bit/s on V.34", p.doneLine(), d.rate*2400)
	}
	got := readPBM(t, filepath.Join(dir, "page1.pbm"))
	if got.Rows != page.Rows || !bytes.Equal(got.Bits[:t4.Stride(got.Width)*got.Rows], page.Bits[:t4.Stride(page.Width)*page.Rows]) {
		t.Fatalf("page: %d rows, want %d, or it differs", got.Rows, page.Rows)
	}
}
