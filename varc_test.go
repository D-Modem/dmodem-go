// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"fmt"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestVARC runs V.ARC between two Go modems: V.ARC/G.711 on a clean
// path, and on a path that changes the codewords (6 dB down), V.ARC/DMT
// after 4 s with no sync word (7.5); V.ARC/PCM locked on a clean path,
// and the PCM waveform after it on a path
// that filters (10.6); and V.ARC/QAM.
// Text goes both ways.
func TestVARC(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   pump.ID
		gain int32 // the path: samples times gain / 2
		mean bool  // and the mean of each two samples
		mode string
	}{
		{"G.711", pump.VARC, 2, false, "V.ARC/G.711 loaded"},
		{"DMT after G.711", pump.VARC, 1, false, "V.ARC/DMT loaded"},
		{"PCM locked", pump.VARCP, 2, false, "V.ARC/PCM locked loaded"},
		{"PCM waveform after locked", pump.VARCP, 2, true, "V.ARC/PCM loaded"},
		{"QAM", pump.VARCQ, 2, false, "V.ARC/QAM loaded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log strings.Builder
			lg := func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }
			p := newCallPairCfg(Config{Modulation: tc.id, Log: lg}, Config{Modulation: tc.id, Log: lg})
			var last [2]int32
			path := func(dst, src []int16, way int) {
				for i, x := range src {
					y := int32(x) * tc.gain / 2
					if tc.mean {
						y, last[way] = (y+last[way])/2, y
					}
					dst[i] = int16(y)
				}
			}
			step := func() {
				p.a.Process(p.ai, p.ao)
				p.c.Process(p.ci, p.co)
				path(p.ai, p.co, 0)
				path(p.ci, p.ao, 1)
			}
			online := func() bool { return p.c.State() == Online && p.a.State() == Online }
			for n := 0; n < 3000 && !online(); n++ {
				step()
			}
			if !online() || !strings.Contains(log.String(), tc.mode) {
				t.Fatalf("no connection in %s: caller %v, answerer %v\n%s", tc.mode, p.c.State(), p.a.State(), log.String())
			}
			p.c.Write([]byte("hello answerer\r\n"))
			p.a.Write([]byte("hello caller\r\n"))
			for n := 0; n < 500 && !(strings.Contains(string(p.toA), "hello answerer") && strings.Contains(string(p.toC), "hello caller")); n++ {
				step()
			}
			if !strings.Contains(string(p.toA), "hello answerer") || !strings.Contains(string(p.toC), "hello caller") {
				t.Fatalf("the answerer got %q, the caller %q", p.toA, p.toC)
			}
		})
	}
}

// TestVARCOffers runs V.ARC between two Go modems when it is offered
// in other ways: beside V.34 (+VARCBIS), after V.8 bis (+A8E), on one
// pair of wires (+MS=VARC2W), and with a baud asked for (+VARC). Text
// goes both ways.
func TestVARCOffers(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   pump.ID
		set  func(*Registers)
		logs []string // lines that the log must have
	}{
		{"VARCBIS", pump.V34, func(s *Registers) { s.VARCBis = 1 }, []string{"V.8 agreed on VARC", "V.ARC/G.711 loaded"}},
		{"V.8 bis", pump.VARC, func(s *Registers) { s.V8bis = true },
			[]string{"CL: V.ARC at both ends, V.8 next", "MS: V.ARC, V.8 next", "V.ARC/G.711 loaded"}},
		{"two wires", pump.VARC, func(s *Registers) { s.MSTwoWire = true },
			[]string{"V.8 agreed on VARC (the far end set to one pair of wires)"}},
		{"baud", pump.VARCQ, func(s *Registers) { s.VARCAsk = [3]int{2667, 0, 0} },
			[]string{"bauds asked for: 2667 out, 2667 in", "V.ARC/QAM loaded"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log strings.Builder
			lg := func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }
			p := newCallPairRegs(Config{Modulation: tc.id, Log: lg}, Config{Modulation: tc.id, Log: lg}, tc.set)
			online := func() bool { return p.c.State() == Online && p.a.State() == Online }
			if !p.run(3000, online) {
				t.Fatalf("no connection: caller %v, answerer %v\n%s", p.c.State(), p.a.State(), log.String())
			}
			for _, l := range tc.logs {
				if !strings.Contains(log.String(), l) {
					t.Fatalf("no %q in the log\n%s", l, log.String())
				}
			}
			p.c.Write([]byte("hello answerer\r\n"))
			p.a.Write([]byte("hello caller\r\n"))
			got := func() bool {
				return strings.Contains(string(p.toA), "hello answerer") && strings.Contains(string(p.toC), "hello caller")
			}
			if !p.run(500, got) {
				t.Fatalf("the answerer got %q, the caller %q", p.toA, p.toC)
			}
		})
	}
}
