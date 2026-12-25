// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// TestFax2Commands checks the class 2 settings without a call.
func TestFax2Commands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FCLASS=2.0\rAT+FCLASS?\rAT+FLI=\"123 456\";+FLI?\rAT+FIS=0,3;+FIS?\r" +
		"AT+FNR=1,1,1,1;+FNR?\rAT+FCT=FF;+FCT?\rAT+FCLASS=2\rAT+FLID?;+FDCC=?\rAT+FXX=5;+FXX?\rAT+FHNG?\r"))
	want := "ATE0\r\r\nOK\r\n\r\nOK\r\n\r\n2.0\r\n\r\nOK\r\n" +
		"\r\n\"123 456\"\r\n\r\nOK\r\n" +
		"\r\n0,3,0,2,0,0,0,0\r\n\r\nOK\r\n" +
		"\r\n1,1,1,1\r\n\r\nOK\r\n" +
		"\r\nFF\r\n\r\nOK\r\n" +
		"\r\nOK\r\n" +
		"\r\n\"123 456\"\r\n\r\n(0,1),(0-13),(0-2),(0-2),(0),(0-2),(0),(0-7)\r\n\r\nOK\r\n" +
		"\r\n5\r\n\r\nOK\r\n" +
		"\r\n0\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestFax2Call sends a page in class 2.0 from one Go modem to another:
// ATD and +FDT with the page, +FET=2; ATA and +FDR.
func TestFax2Call(t *testing.T) {
	for _, class := range []string{"2.0", "2"} {
		t.Run(class, func(t *testing.T) {
			p := newPair(t)
			setup := "ATE0\rAT+FCLASS=" + class + ";+FNR=1,1,1,1\r"
			p.a.Write([]byte(setup + "AT+FLI=\"111\"\rATD\r"))
			p.b.Write([]byte(setup + "AT+FLI=\"222\"\rATA\r"))
			fcs, fhs := "+FCS:", "+FHS:00"
			if class == "2" {
				fcs, fhs = "+FDCS:", "+FHNG:0"
			}
			// The DIS at the caller (the DCS at the answerer after +FDT).
			p.run(t, 20*time.Second, func() bool {
				return strings.Count(p.outA.String(), "OK") >= 4
			})
			if !strings.Contains(p.outA.String(), "\"222\"") {
				t.Fatalf("the caller has no CSI: %q", p.outA.String())
			}
			p.a.Write([]byte("AT+FDT\r"))
			p.run(t, 20*time.Second, func() bool { return strings.Contains(p.outA.String(), "CONNECT") })
			page := t4.NewPage(t4.Width, true)
			row := make([]byte, t4.Stride(t4.Width))
			for y := range 200 {
				clear(row)
				for x := 100 + y%7; x < 1600; x += 13 {
					row[x>>3] |= 0x80 >> (x & 7)
				}
				page.AddRow(row)
			}
			p.a.Write(fax2PageData(page))
			p.run(t, 30*time.Second, func() bool {
				return strings.Count(p.outA.String(), "OK") >= 5
			})
			p.a.Write([]byte("AT+FET=2\r"))
			p.b.Write([]byte("AT+FDR\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outB.String(), "CONNECT") })
			p.b.Write([]byte{0x12})
			p.run(t, 30*time.Second, func() bool {
				return strings.Contains(p.outA.String(), fhs) && strings.Contains(p.outB.String(), "+FET:2")
			})
			p.b.Write([]byte("AT+FDR\r"))
			p.run(t, 30*time.Second, func() bool { return strings.Contains(p.outB.String(), fhs) })
			for _, out := range []string{p.outA.String(), p.outB.String()} {
				if !strings.Contains(out, fcs) {
					t.Errorf("no %q in %q", fcs, out)
				}
			}
			if !bytes.Contains(p.outB.Bytes(), []byte{0x10, 0x03}) {
				t.Errorf("the answerer got no page")
			}
		})
	}
}

// fax2PageData returns a page as the DTE sends it after +FDT: MH with
// EOLs, the first bit of an octet its lowest (+FBO=0), <DLE> doubled,
// then <DLE><ETX>.
func fax2PageData(p *t4.Page) []byte {
	var b t4.Bits
	p.EncodeMH(&b, 0, false, true)
	var d []byte
	for _, c := range b.Bytes() {
		var r byte
		for j := range 8 {
			if c&(1<<j) != 0 {
				r |= 0x80 >> j
			}
		}
		if r == 0x10 {
			d = append(d, 0x10)
		}
		d = append(d, r)
	}
	return append(d, 0x10, 0x03)
}

// TestFax2PollCommands checks the settings of polling, the addresses
// and the NSF: +FLP, +FSP, +FPI, +FSA, +FPA, +FPW, +FAP and +FNS (which
// appends, and "" empties it).
func TestFax2PollCommands(t *testing.T) {
	term := New(dmodem.Config{})
	defer term.Close()
	term.Write([]byte("ATE0\rAT+FCLASS=2.0\rAT+FLP=1;+FLP?;+FSP=?\rAT+FPI=\"9 9\";+FPI?\r" +
		"AT+FSA=\"12\";+FPA=\"34\";+FPW=\"pw\";+FSA?;+FPA?;+FPW?\rAT+FAP=1,,1;+FAP?\r" +
		"AT+FNS=\"B5 00\";+FNS=\"01\";+FNS?\rAT+FNS=\"\";+FNS?\rAT+FNS=\"B\"\rAT+FCLASS=2\rAT+FCIG?;+FSPL?\r"))
	want := "ATE0\r\r\nOK\r\n\r\nOK\r\n" +
		"\r\n1\r\n\r\n(0-1)\r\n\r\nOK\r\n" +
		"\r\n\"9 9\"\r\n\r\nOK\r\n" +
		"\r\n\"12\"\r\n\r\n\"34\"\r\n\r\n\"pw\"\r\n\r\nOK\r\n" +
		"\r\n1,0,1\r\n\r\nOK\r\n" +
		"\r\n\"B5 00 01\"\r\n\r\nOK\r\n" +
		"\r\n\"\"\r\n\r\nOK\r\n" +
		"\r\nERROR\r\n" +
		"\r\nOK\r\n" +
		"\r\n\"9 9\"\r\n\r\n1\r\n\r\nOK\r\n"
	if got := string(term.out); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
