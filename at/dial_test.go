// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"math"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
)

// TestDialBusy dials into a busy tone: BUSY with X4 (7 with ATV0), and
// NO ANSWER after S7 with X0.
func TestDialBusy(t *testing.T) {
	for _, tc := range []struct{ cmd, want string }{
		{"ATX4\r", "\r\nBUSY\r\n"},
		{"ATX4V0\r", "7\r"},
		{"ATX0S7=8\r", "\r\nNO ANSWER\r\n"},
	} {
		term := New(dmodem.Config{})
		in, out := make([]int16, 160), make([]int16, 160)
		term.Write([]byte("ATE0\r" + tc.cmd + "ATDT5551234\r"))
		n := 0
		got := ""
		for range 15 * 50 {
			for i := range in {
				x := 0.0
				if n%8000 < 4000 {
					x = 1500 * (math.Sin(2*math.Pi*480*float64(n)/8000) + math.Sin(2*math.Pi*620*float64(n)/8000))
				}
				in[i] = int16(x)
				n++
			}
			term.M.Process(in, out)
			term.Tick()
			term.mu.Lock()
			got = string(term.out)
			term.mu.Unlock()
			if strings.HasSuffix(got, tc.want) {
				break
			}
		}
		term.Close()
		if !strings.HasSuffix(got, tc.want) {
			t.Errorf("%q: read %q, want %q at the end", tc.cmd, got, tc.want)
		}
	}
}

// TestDialHold dials to a ';' (OK, the line held), then dials more
// with ATD: the call goes on to CONNECT when the other modem answers.
func TestDialHold(t *testing.T) {
	p := newPair(t)
	p.a.Write([]byte("ATE0\rATD5551;\r"))
	p.run(t, 2*time.Second, func() bool { return strings.HasSuffix(p.outA.String(), "OK\r\n\r\nOK\r\n") })
	p.b.Write([]byte("ATE0\rATA\r"))
	p.a.Write([]byte("ATD2\r"))
	p.run(t, 20*time.Second, func() bool {
		return strings.Contains(p.outA.String(), "CONNECT") && strings.Contains(p.outB.String(), "CONNECT")
	})
}
