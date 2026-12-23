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
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerV34 runs V.34 calls between the Go modem and the C++ modem,
// in both directions: V.8, phase 2 (the probing), the training of
// phases 3 and 4, and data both ways with LAPM and V.42bis.
func TestPeerV34(t *testing.T) {
	hooks.V34 = true
	// (after the parallel subtests)
	t.Cleanup(func() { hooks.V34 = false })
	msgs := [2][]byte{payload(4000, 1), payload(3000, 2)}
	for _, tc := range []struct {
		name  string
		noise float64
		rate  string // the rate that both must show ("": any)
	}{{"clean", 0, "33600"}, {"noise", 20, ""}, {"noise60", 60, ""}, {"noise120", 120, ""}} {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := startPeer(t, role, "+MS=V34")
				cfg := dmodem.Config{Modulation: pump.V34, Automode: true}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if !strings.Contains(res.goConnect, "V34") || !strings.Contains(res.cppConnect, "V34") {
					t.Errorf("want V.34 in both CONNECT lines")
				}
				if tc.rate != "" && (!strings.Contains(res.goConnect, " "+tc.rate+" ") || !strings.Contains(res.cppConnect, " "+tc.rate)) {
					t.Errorf("want the rate %s in both CONNECT lines", tc.rate)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) {
					t.Errorf("the C++ modem received %d bytes, want %d", len(res.toCpp), len(msgs[0]))
				}
				if !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("the Go modem received %d bytes, want %d", len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV34Echo runs V.34 calls between the Go modem and the C++ modem
// on a 2-wire line with an echo at each side, in both directions: both
// echo cancellers must take the echo away.
func TestPeerV34Echo(t *testing.T) {
	hooks.V34 = true
	t.Cleanup(func() { hooks.V34 = false })
	msgs := [2][]byte{payload(4000, 3), payload(3000, 4)}
	for _, goCalls := range []bool{true, false} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPeer(t, role, "+MS=V34")
			cfg := dmodem.Config{Modulation: pump.V34, Automode: true}
			res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 5, 0.3)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "V34") || !strings.Contains(res.cppConnect, "V34") {
				t.Fatalf("want V.34 in both CONNECT lines")
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("data: the C++ modem received %d of %d bytes, the Go modem %d of %d",
					len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
		})
	}
}

// TestPeerV34Change runs V.34 calls in which one modem retrains or
// renegotiates the rate while data flows, in both directions. The Go
// modem must follow the C++ modem's change, and the C++ modem the Go
// modem's. LAPM sends again what was lost, so the data must arrive
// whole, and the Go modem must log the change.
func TestPeerV34Change(t *testing.T) {
	hooks.V34 = true
	t.Cleanup(func() { hooks.V34 = false })
	msgs := [2][]byte{payload(30000, 5), payload(30000, 6)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting ("": the Go modem's)
		reng int    // the Go modem's renegotiation to this N (0: a retrain)
		want string // what the Go modem's log must show
	}{
		{"C++ retrains", "DSP_V34_RETRAIN=1000", 0, "retrained"},
		{"C++ renegotiates", "DSP_V34_RENEG=1000:10", 0, "renegotiated"},
		{"Go retrains", "", 0, "retrained"},
		{"Go renegotiates", "", 10, "renegotiated"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				env := []string{}
				if tc.env != "" {
					env = append(env, tc.env)
				} else {
					// (the hooks are global: these cases run one by one)
					hooks.V34RetrainMs, hooks.V34RenegMs, hooks.V34RenegTo = 1000, 1000, tc.reng
					if tc.reng == 0 {
						hooks.V34RenegMs = 0
					} else {
						hooks.V34RetrainMs = 0
					}
					defer func() { hooks.V34RetrainMs, hooks.V34RenegMs, hooks.V34RenegTo = 0, 0, 0 }()
				}
				p := startPeer(t, role, "+MS=V34", env...)
				var mu sync.Mutex
				changed := false
				cfg := dmodem.Config{Modulation: pump.V34, Automode: true, Log: func(f string, a ...any) {
					if strings.Contains(fmt.Sprintf(f, a...), tc.want) {
						mu.Lock()
						changed = true
						mu.Unlock()
					}
				}}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 20)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if !changed {
					t.Errorf("the Go modem's log has no %q", tc.want)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) {
					t.Errorf("the C++ modem received %d bytes, want %d", len(res.toCpp), len(msgs[0]))
				}
				if !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("the Go modem received %d bytes, want %d", len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV34Cleardown hangs up a V.34 call between the Go modem and the
// C++ modem in data mode, in both directions, with either modem hanging
// up. Both modems must end the call with the cleardown (11.7/V.34), as
// their logs show. (The link's DISC usually reaches the other modem
// before the cleardown starts: it then starts its own, and the two meet,
// as between two C++ modems.)
func TestPeerV34Cleardown(t *testing.T) {
	hooks.V34 = true
	t.Cleanup(func() { hooks.V34 = false })
	for _, goHangs := range []bool{true, false} {
		for _, goCalls := range []bool{true, false} {
			name, role := "C++ calls Go", "dial"
			if goCalls {
				name, role = "Go calls C++", "answer"
			}
			hanger := "C++ hangs up/"
			var opts []string
			if goHangs {
				hanger = "Go hangs up/"
			} else {
				opts = []string{"-H", "1000"}
			}
			t.Run(hanger+name, func(t *testing.T) {
				t.Parallel()
				p := startPeerArgs(t, role, "+MS=V34", true, opts)
				var mu sync.Mutex
				var goLog strings.Builder
				var goEnd string
				cfg := dmodem.Config{Modulation: pump.V34, Automode: true,
					Log: func(f string, a ...any) {
						mu.Lock()
						fmt.Fprintf(&goLog, f+"\n", a...)
						mu.Unlock()
					},
					OnEvent: func(e dmodem.Event) {
						if e.Kind == dmodem.EvDisconnect {
							goEnd = e.Text
						}
					}}
				m := dmodem.New(cfg)
				if goCalls {
					m.Dial()
				} else {
					m.Answer()
				}
				in, out := make([]int16, 160), make([]int16, 160)
				online, hungAt := 0, 0
				for f := range 50 * 40 {
					m.Process(in, out)
					p.exchange(t, out, in)
					if p.connectLine() != "" && m.State() == dmodem.Online {
						online++
					}
					if goHangs && online == 50 {
						m.Hangup()
						hungAt = f
					}
					if !goHangs && hungAt == 0 && p.hungUp() {
						hungAt = f
					}
					// (HANGUP comes at the hang-up; "call over" at the end)
					if goEnd != "" && strings.Contains(p.logText(), "call over") {
						t.Logf("both ended %d ms after the hang-up", (f-hungAt)*20)
						break
					}
				}
				mu.Lock()
				gl := goLog.String()
				mu.Unlock()
				cl := p.logText()
				t.Logf("Go log:\n%s", grepLines(gl, "clear", "hangup", "pump ends", "retrain", "signal"))
				if goEnd == "" || !strings.Contains(cl, "call over") {
					t.Fatalf("the call did not end: Go %q, C++ over %v", goEnd, strings.Contains(cl, "call over"))
				}
				for _, x := range []struct{ who, log string }{{"Go", gl}, {"C++", cl}} {
					if !strings.Contains(x.log, "cleardown done") {
						t.Errorf("the %s modem's log has no cleardown done", x.who)
					}
					if strings.Contains(x.log, "retrain") {
						t.Errorf("the %s modem retrained", x.who)
					}
				}
			})
		}
	}
}

// grepLines returns the lines of s that have one of the words.
func grepLines(s string, words ...string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		for _, w := range words {
			if strings.Contains(l, w) {
				b.WriteString(l + "\n")
				break
			}
		}
	}
	return b.String()
}
