// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"strings"
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/link/compress"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerVCVM runs V.cvm between the Go modem and the C++ modem, each as
// the caller and as the answerer: V.8 agrees on V.cvm, the start-up,
// CONNECT at the coded rate, V.42 over phase 4, then the
// caller's text at the answerer and the answerer's at the caller. With
// V.44 on both sides, V.44 starts from the preset dictionary; with zstd
// on both sides, the link uses zstd.
func TestPeerVCVM(t *testing.T) {
	// The Go link with V.44, with and without zstd: V.cvm indicates the
	// preset dictionary of V.44 and zstd (Annexes E and F).
	v44 := link.DefaultConfig()
	v44.Comp42, v44.Comp44 = 3, 3
	zstd := v44
	zstd.Zstd, zstd.ZstdDict = true, compress.ZstdDictID
	cases := []struct {
		name   string
		goLink *link.Config // nil: the default of the test call
		cpp    string       // the AT commands of the C++ modem
		want   string       // in the CONNECT line of the C++ modem
	}{
		{"", nil, `\N3`, "VCVM LAPM"},
		{"ZSTD ", &zstd, `\N3`, "VCVM LAPM ZSTD"},
		{"V44 preset ", &v44, `\N3+DSZ=0`, "VCVM LAPM V44"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "C++ calls"
			if goCalls {
				name = tc.name + "Go calls"
			}
			t.Run(name, func(t *testing.T) {
				vcvmCall(t, goCalls, tc.goLink, tc.cpp, tc.want)
			})
		}
	}
}

// vcvmCall runs one V.cvm call between the Go modem and the C++ modem,
// and sends text both ways.
//
//   - goCalls: the Go modem calls.
//   - goLink: the link of the Go modem (nil: the default of the call).
//   - cpp: the AT commands of the C++ modem.
//   - want: the text that the CONNECT line of the C++ modem must have.
func vcvmCall(t *testing.T, goCalls bool, goLink *link.Config, cpp, want string) {
	c := newPeerCallWith(t, pump.VCVM, pump.VCVM, goCalls, cpp, nil, func(cfg *dmodem.Config) {
		if goLink != nil {
			cfg.Link = goLink
		}
	})
	c.until(60, func() bool { return c.online && c.p.connectLine() != "" })
	t.Logf("C++: %s", c.p.connectLine())
	if !strings.Contains(c.p.connectLine(), want) {
		t.Errorf("C++ connect %q, want %q", c.p.connectLine(), want)
	}
	// Both modems indicate the preset dictionary and zstd.
	if r := c.m.VCVMReport(); !r.On || r.CodedRx < 1000 || !r.V44Preset || !r.Zstd {
		t.Errorf("Go report %+v", r)
	}
	callWrite := func(s string) { c.m.Write([]byte(s)) }
	ansWrite := func(s string) { c.p.dte.Write([]byte(s)) }
	callGot := func() string { return string(c.toGo) }
	ansGot := func() string { return string(c.toCpp) }
	if !goCalls {
		callWrite, ansWrite = ansWrite, callWrite
		callGot, ansGot = ansGot, callGot
	}
	callWrite("hello answerer\r\n")
	c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
	ansWrite("hello caller\r\n")
	c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
	// With V.44, the Go link starts from the preset dictionary.
	c.mu.Lock()
	log := c.goLog.String()
	c.mu.Unlock()
	if strings.HasSuffix(want, "V44") && !strings.Contains(log, "\nv44: preset dictionary 1, ") {
		t.Error("the Go link did not take the preset dictionary")
	}
}
