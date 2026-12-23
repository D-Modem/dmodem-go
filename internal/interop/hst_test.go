// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerHST runs HST calls between the Go modem and the C++ modem, in
// both directions: the forward channel from the answerer, the back
// channel from the caller. Without error correction, HST has its own
// start-up. With V.42 ("Courier" cases), the call starts with V.22bis,
// both sides offer HST in the XID, then the HST pump and the link of
// HST start, and the channels turn around for the data of the caller.
// Each side sends text and the other side must receive it.
func TestPeerHST(t *testing.T) {
	msgs := [2][]byte{
		[]byte("From the Go modem: the quick brown fox jumps over the lazy dog 0123456789."),
		[]byte("From the C++ modem: pack my box with five dozen liquor jugs 9876543210."),
	}
	for _, tc := range []struct {
		name  string
		cpp   string // the AT commands of the C++ modem
		goMax int    // the Go modem's rate limit (0: none)
		noise float64
		fwd   string // the forward rate that both must show ("": any)
		ec    bool   // the Go modem has V.42 (a Courier's start-up)
	}{
		{"clean", "+MS=HST\\N0", 0, 0, "16800", false},
		{"noise", "+MS=HST\\N0", 0, 20, "", false},
		{"noise60", "+MS=HST\\N0", 0, 60, "", false},
		{"C++ 9600", "+MS=HST,1,4800,9600\\N0", 0, 0, "9600", false},
		{"C++ 9600 noise", "+MS=HST,1,4800,9600\\N0", 0, 5, "9600", false},
		{"C++ 9600 noise2", "+MS=HST,1,4800,9600\\N0", 0, 7, "9600", false},
		{"C++ 7200", "+MS=HST,1,4800,7200\\N0", 0, 0, "7200", false},
		{"C++ 12000", "+MS=HST,1,4800,12000\\N0", 0, 0, "12000", false},
		{"C++ 14400", "+MS=HST,1,4800,14400\\N0", 0, 0, "14400", false},
		{"Go 7200", "+MS=HST\\N0", 7200, 0, "7200", false},
		{"Go 4800", "+MS=HST\\N0", 4800, 0, "4800", false},
		{"Courier", "+MS=HST", 0, 0, "9600", true},
		{"Courier noise", "+MS=HST", 0, 20, "9600", true},
		{"Courier C++ 7200", "+MS=HST,1,4800,7200", 0, 0, "7200", true},
		{"Courier C++ 16800", "+MS=HST,1,12000,16800", 0, 0, "12000", true},
		{"Courier Go 4800", "+MS=HST", 4800, 0, "4800", true},
	} {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := startPeer(t, role, tc.cpp)
				cfg := dmodem.Config{Modulation: pump.HST, Link: &link.Config{}, MaxRate: tc.goMax}
				if tc.ec {
					cfg.Link = nil
				}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if !strings.Contains(res.goConnect, "HST") || !strings.Contains(res.cppConnect, "HST") {
					t.Errorf("want HST in both CONNECT lines")
				}
				if tc.ec && !strings.Contains(res.goConnect, "HST HST") {
					t.Errorf("want the link of HST in the CONNECT line of the Go modem")
				}
				if tc.fwd != "" && (!strings.Contains(res.goConnect, tc.fwd) || !strings.Contains(res.cppConnect, tc.fwd)) {
					t.Errorf("want the forward rate %s in both CONNECT lines", tc.fwd)
				}
				if !bytes.Contains(res.toCpp, msgs[0]) {
					t.Errorf("the C++ modem received %q", res.toCpp)
				}
				if !bytes.Contains(res.toGo, msgs[1]) {
					t.Errorf("the Go modem received %q", res.toGo)
				}
			})
		}
	}
}
