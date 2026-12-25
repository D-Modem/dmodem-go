// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerClear runs the clear channel between the Go modem and the
// C++ modem on an A-law line, each as the caller and as the answerer:
// 64 kbit/s, and V.110 at rates of each intermediate rate (the
// answerer's rate found by its hunt) and at 56000 bit/s (set on both).
// The caller's text arrives at the answerer, then the answerer's at the
// caller.
func TestPeerClear(t *testing.T) {
	cbst := map[int]int{2400: 68, 9600: 71, 19200: 79, 38400: 81, 56000: 83}
	for _, rate := range []int{0, 2400, 9600, 19200, 38400, 56000} {
		for _, goCalls := range []bool{true, false} {
			name := fmt.Sprintf("%d/C++ calls", rate)
			if goCalls {
				name = fmt.Sprintf("%d/Go calls", rate)
			}
			t.Run(name, func(t *testing.T) {
				// (the link of the modem: TestPeerB2 runs the others)
				init := ";+B2=7"
				// (the caller's rate; the answerer hunts, but for 56000)
				cppRate := rate != 0 && (!goCalls || rate == 56000)
				if cppRate {
					init += fmt.Sprintf(";+CBST=%d", cbst[rate])
				}
				c := newPeerCallLaw(t, pump.Clear, pump.Clear, goCalls, init, 0, true)
				if goCalls || rate == 56000 {
					c.m.S.V110 = rate
					if goCalls {
						c.m.Dial()
					} else {
						c.m.Answer()
					}
				}
				c.until(10, func() bool { return c.online && c.p.connectLine() != "" })
				t.Logf("C++: %s", c.p.connectLine())
				want := rate
				if want == 0 {
					want = 64000
				}
				if !strings.Contains(c.p.connectLine(), fmt.Sprint(want)) {
					t.Errorf("the C++ modem's CONNECT has no %d", want)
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
			})
		}
	}
}

// TestPeerB2 runs the link layers of B2 on a 64 kbit/s clear channel
// between the Go modem and the C++ modem, each as the caller and as the
// answerer: X.75 and V.120 (text both ways), and PPP (a frame both
// ways).
func TestPeerB2(t *testing.T) {
	frame := pppAsync([]byte{0xff, 0x03, 0xc0, 0x21, 0x01, 0x07, 0x00, 0x04, 0x7e, 0x7d})
	for _, b2 := range []link.B2{link.B2X75, link.B2V120, link.B2PPP} {
		for _, goCalls := range []bool{true, false} {
			name := fmt.Sprintf("B2 %d/C++ calls", b2.CAPIB2())
			if goCalls {
				name = fmt.Sprintf("B2 %d/Go calls", b2.CAPIB2())
			}
			t.Run(name, func(t *testing.T) {
				init := fmt.Sprintf(";+B2=%d", b2.CAPIB2())
				c := newPeerCallLaw(t, pump.Clear, pump.Clear, goCalls, init, 0, true)
				c.m.S.B2 = b2
				if goCalls {
					c.m.Dial()
				} else {
					c.m.Answer()
				}
				c.until(10, func() bool { return c.online && c.p.connectLine() != "" })
				t.Logf("C++: %s", c.p.connectLine())
				callWrite := func(s []byte) { c.m.Write(s) }
				ansWrite := func(s []byte) { c.p.dte.Write(s) }
				callGot := func() string { return string(c.toGo) }
				ansGot := func() string { return string(c.toCpp) }
				if !goCalls {
					callWrite, ansWrite = ansWrite, callWrite
					callGot, ansGot = ansGot, callGot
				}
				if b2 == link.B2PPP {
					callWrite(frame)
					c.until(10, func() bool { return strings.Contains(ansGot(), string(frame)) })
					ansWrite(frame)
					c.until(10, func() bool { return strings.Contains(callGot(), string(frame)) })
					return
				}
				callWrite([]byte("hello answerer\r\n"))
				c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
				ansWrite([]byte("hello caller\r\n"))
				c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
			})
		}
	}
}

// TestPeerZDES runs the encryption of ZyXEL (S102) on X.75 and V.120
// between the Go modem and the C++ modem, each side calling: DES and
// triple DES with the PKDS key, and DES with the key of ATCK. The text
// arrives both ways only when both ends have the same key.
func TestPeerZDES(t *testing.T) {
	for _, tc := range []struct {
		name string
		b2   link.B2
		s102 int
		want string
	}{
		{"X.75 DES PKDS", link.B2X75, 1, "DES with the PKDS key"},
		{"X.75 3DES PKDS", link.B2X75, 3, "triple DES with the PKDS key"},
		{"V.120 DES ATCK", link.B2V120, 5, "DES with the ATCK key"},
	} {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls"
			if goCalls {
				name = tc.name + "/Go calls"
			}
			t.Run(name, func(t *testing.T) {
				init := fmt.Sprintf("S102=%d;CK<secret>;+B2=%d", tc.s102, tc.b2.CAPIB2())
				c := newPeerCallLaw(t, pump.Clear, pump.Clear, goCalls, init, 0, true)
				c.m.S.B2, c.m.S.ZDES, c.m.S.ZKey = tc.b2, tc.s102, link.ZDESKey("secret")
				if goCalls {
					c.m.Dial()
				} else {
					c.m.Answer()
				}
				c.until(10, func() bool { return c.online && c.p.connectLine() != "" })
				c.m.Write([]byte("hello C++\r\n"))
				c.until(10, func() bool { return strings.Contains(string(c.toCpp), "hello C++") })
				c.p.dte.Write([]byte("hello Go\r\n"))
				c.until(10, func() bool { return strings.Contains(string(c.toGo), "hello Go") })
				if !strings.Contains(c.goLog.String(), tc.want) {
					t.Errorf("the Go log has no %q", tc.want)
				}
			})
		}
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
