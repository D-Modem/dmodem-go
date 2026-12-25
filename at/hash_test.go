// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import "testing"

// TestHashDialect is TEST(Core, VoiceHashDialect) of the C++ modem: the
// # settings in data mode, #CLS, #VLS, the sample format of #VBS, #VSR
// and #VSM, VCON for the line taken (90 with ATV0), #VTS in 100 ms, and
// the OK of +VLS=1 in the voice mode of +FCLASS=8.
func TestHashDialect(t *testing.T) {
	p := newPair(t)
	const ok = "\r\nOK\r\n"
	const er = "\r\nERROR\r\n"
	cases := []struct {
		cmd  string
		ms   int
		want string
	}{
		{"ATE0#CLS=?\r", 0, "ATE0#CLS=?\r\r\n0,1,2,8\r\n" + ok},
		// the settings in data mode too, as the Rockwell driver of
		// vgetty sends them before #CLS=8
		{"AT#VSP=55#VSD=0#VTD=3F,3F,3F#VSS=1\r", 0, ok},
		{"AT#VTD?\r", 0, "\r\n3F,3F,3F\r\n" + ok},
		{"AT#VSP?;#VSS=?\r", 0, "\r\n55\r\n(0-3)\r\n" + ok},
		{"AT#VSS=4\r", 0, er},
		{"AT#TL=8000\r", 0, ok},
		{"AT#TL=123456\r", 0, er},
		{"AT#VTX\r", 0, er}, // not in voice mode
		{"AT#CLS=8\r", 0, ok},
		{"AT#CLS?;+FCLASS?\r", 0, "\r\n8\r\n8\r\n" + ok},
		{"AT#VLS=?\r", 0, "\r\n0,4\r\n" + ok},
		{"AT#VLS=2\r", 0, er},
		{"AT#VGT=?\r", 0, "\r\n+VGT=0-128\r\n" + ok},
		{"AT#VGT?\r", 0, "\r\n+VGT=128\r\n" + ok},
		{"AT#VTD=?\r", 0, "\r\n(0-FF),(0-FF),(0-FF)\r\n" + ok},
		{"AT#VEM?\r", 0, er},

		// the sample format
		{"AT#VBS?;#VSR?\r", 0, "\r\n8\r\n8000\r\n" + ok},
		{"AT#VBS=2\r", 0, er},
		{"AT#VBS=4\r", 0, er},
		{"AT#VBS=16#VSR=7200\r", 0, ok},
		{"AT+VSM?\r", 0, "\r\n129,7200,0,0\r\n" + ok},
		{"AT#VSM=128,8000\r", 0, er},
		{"AT#VSM=129,8000#VBS=4\r", 0, ok},
		{"AT#VBS=?;#VSM?\r", 0, "\r\n4,8,16\r\n129,8000\r\n" + ok},
		{"AT+VSM?\r", 0, "\r\n133,8000,0,0\r\n" + ok},
		{"AT#VSR=7200\r", 0, er},
		{"AT#VBS=8\r", 0, ok},
		{"AT+VSM?\r", 0, "\r\n1,8000,0,0\r\n" + ok},

		// the line taken: VCON, a number with ATV0
		{"AT#VLS=0A\r", 100, "\r\nVCON\r\n"},
		{"AT#VTX\r", 100, "\r\nCONNECT\r\n"},
		{"\x10\x03", 100, ok},
		// [f1,f2,d]: d in 100 ms, so 0.3 s
		{"AT#VTS=[440,0,3]\r", 200, ""},
		{"", 200, ok},
		{"AT#VTS?\r", 0, "\r\n+VTS=440,0,30\r\n" + ok},
		{"ATH0\r", 0, ok},
		{"AT#CLS?\r", 0, "\r\n0\r\n" + ok},
		{"ATV0#CLS=8\r", 0, "0\r"},
		{"ATA\r", 100, "90\r"},
		{"ATV1H0\r", 0, ok},

		// +FCLASS=8: the OK of V.253 for the line taken
		{"AT+FCLASS=8;+VLS=1\r", 100, ok},
		{"ATH0\r", 0, ok},
		// #VIP gives the start values again
		{"AT#VSP?\r", 0, "\r\n55\r\n" + ok},
		{"AT#CLS=8#VIP\r", 0, ok},
		{"AT#VSP?\r", 0, "\r\n50\r\n" + ok},
	}
	for _, c := range cases {
		if got := p.exact(t, c.cmd, c.ms); got != c.want {
			t.Errorf("%q: got %q, want %q", c.cmd, got, c.want)
		}
	}
}
