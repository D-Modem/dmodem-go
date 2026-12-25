// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV32FarEcho runs V.32bis calls with the C++ modem on a line
// with a near echo and a far echo of -15 dB, 200 ms late, in both
// directions. The far echo canceller of the Go modem must find the far
// echo and take it away, and both modems must connect at 14400 bit/s.
// The cases run one by one: they set peerFarEcho.
func TestPeerV32FarEcho(t *testing.T) {
	peerFarEcho.gain, peerFarEcho.delay = 0.18, 1600
	defer func() { peerFarEcho.gain, peerFarEcho.delay = 0, 0 }()
	msgs := [2][]byte{payload(4000, 7), payload(3000, 8)}
	for _, goCalls := range []bool{true, false} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			p := startPeer(t, role, "+MS=V32B")
			var mu sync.Mutex
			var took bool
			cfg := dmodem.Config{Modulation: pump.V32bis, Log: func(f string, a ...any) {
				if line := fmt.Sprintf(f, a...); strings.Contains(line, "far echo canceller took") && !strings.Contains(line, ": off") {
					mu.Lock()
					took = true
					mu.Unlock()
				}
			}}
			res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 5, 0.3)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "14400") || !strings.Contains(res.cppConnect, "14400") {
				t.Errorf("want 14400 bit/s in both CONNECT lines")
			}
			mu.Lock()
			if !took {
				t.Errorf("the far echo canceller of the Go modem did not take the far echo away")
			}
			mu.Unlock()
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("data: the C++ modem received %d of %d bytes, the Go modem %d of %d",
					len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
		})
	}
}
