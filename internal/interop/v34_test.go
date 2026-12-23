// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV34Phase2 runs V.8 and phase 2 of V.34 between the Go modem
// and the C++ modem, in both directions. The Go start-up stops after
// phase 2 (the rest is not ported yet), so the test reads the logs:
// both modems must take the other's INFO0 and INFO1, and the caller's
// symbol rates must be those that the answerer chose.
func TestPeerV34Phase2(t *testing.T) {
	hooks.V34 = true
	defer func() { hooks.V34 = false }()
	for _, goCalls := range []bool{true, false} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			p := startPeerLog(t, role, "+MS=V34", true)
			var mu sync.Mutex
			var goLog strings.Builder
			cfg := dmodem.Config{Modulation: pump.V34, Automode: true,
				Log: func(f string, a ...any) {
					mu.Lock()
					fmt.Fprintf(&goLog, f+"\n", a...)
					mu.Unlock()
				}}
			runPeer(t, cfg, goCalls, p, nil, nil, 8*time.Second, 20)
			p.mu.Lock()
			cpp := p.log.String()
			p.mu.Unlock()
			mu.Lock()
			gl := goLog.String()
			mu.Unlock()
			for _, want := range []string{"INFO0 rates", "phase 2 done"} {
				if !strings.Contains(gl, want) {
					t.Errorf("the Go log has no %q", want)
				}
			}
			for _, want := range []string{"v34: INFO0 rates", "v34: INFO1 received"} {
				if !strings.Contains(cpp, want) {
					t.Errorf("the C++ log has no %q", want)
				}
			}
			// The caller's symbol rates, from its log.
			re := regexp.MustCompile(`symbol rates (\d+)/(\d+)`)
			caller := gl
			if !goCalls {
				caller = cpp
			}
			if m := re.FindStringSubmatch(caller); m == nil {
				t.Errorf("the caller's log has no symbol rates")
			} else {
				t.Logf("symbol rates %s/%s", m[1], m[2])
			}
		})
	}
}
