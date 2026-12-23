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

// TestPeerV90 runs V.90 calls between the Go modem, the digital modem,
// and the C++ modem, the analogue modem, on a digital line in both
// directions: V.8 with PCM, phase 2 with INFO0d, Ja and the DIL, phase 4
// with CPt, MP and CP, and data both ways with LAPM and V.42bis.
func TestPeerV90(t *testing.T) {
	msgs := [2][]byte{payload(4000, 5), payload(3000, 6)}
	for _, tc := range []struct {
		name  string
		noise float64
		env   []string
	}{
		{"clean", 0, nil},
		{"noise", 4, nil},
		{"noise20", 20, nil},
		{"noise60", 60, nil},
	} {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				// (S117=2: the C++ modem is the analogue modem only)
				p := startPeer(t, role, "+MS=V90S117=2", tc.env...)
				cfg := dmodem.Config{Modulation: pump.V90, Automode: true}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if !strings.Contains(res.goConnect, "V90") || !strings.Contains(res.cppConnect, "V90") {
					t.Errorf("want V.90 in both CONNECT lines")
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

// TestPeerV90Change runs V.90 calls in which one modem retrains or
// renegotiates the rate while data flows, in both directions. The Go
// modem, the digital modem, must follow the C++ analogue modem's change,
// and the C++ modem the Go modem's. LAPM sends again what was lost, so
// the data must arrive whole, and the Go modem must log the change.
func TestPeerV90Change(t *testing.T) {
	msgs := [2][]byte{payload(30000, 7), payload(20000, 8)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting ("": the Go modem's)
		reng int    // the Go modem's renegotiation to this N (0: a retrain)
		want string // what the Go modem's log must show
	}{
		{"C++ retrains", "DSP_V34_RETRAIN=1000", 0, "retrained"},
		{"C++ renegotiates", "DSP_V90A_RENEG=1000", 0, "renegotiated"},
		{"Go retrains", "", 0, "retrained"},
		{"Go renegotiates", "", 10, "renegotiated"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{false, true} {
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
				p := startPeer(t, role, "+MS=V90S117=2", env...)
				var mu sync.Mutex
				changed := false
				cfg := dmodem.Config{Modulation: pump.V90, Automode: true, Log: func(f string, a ...any) {
					if strings.Contains(fmt.Sprintf(f, a...), tc.want) {
						mu.Lock()
						changed = true
						mu.Unlock()
					}
				}}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if !strings.Contains(res.goConnect, "V90") {
					t.Errorf("want V.90 in the Go CONNECT line")
				}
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

// TestPeerV90Echo runs V.90 calls between the Go modem and the C++ modem
// on a line with an echo at each side, in both directions: the Go
// modem's echo canceller takes its PCM output (at 9600 Hz) as its
// reference.
func TestPeerV90Echo(t *testing.T) {
	msgs := [2][]byte{payload(4000, 9), payload(3000, 10)}
	for _, goCalls := range []bool{false, true} {
		name, role := "C++ calls Go", "dial"
		if goCalls {
			name, role = "Go calls C++", "answer"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPeer(t, role, "+MS=V90S117=2")
			cfg := dmodem.Config{Modulation: pump.V90, Automode: true}
			res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 5, 0.3)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if !strings.Contains(res.goConnect, "V90") || !strings.Contains(res.cppConnect, "V90") {
				t.Fatalf("want V.90 in both CONNECT lines")
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
		})
	}
}

// TestPeerV92Hold runs V.92 calls in which one modem puts the other on
// hold (modem-on-hold, 9.10/V.92) during a transfer, in both directions,
// then takes it back: V.8 again, phases 2 to 4, and the data goes on.
// The Go modem is the digital modem, the C++ modem the analogue modem.
func TestPeerV92Hold(t *testing.T) {
	msgs := [2][]byte{payload(30000, 11), payload(20000, 12)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting ("": the Go modem asks)
		want string // what the Go modem's log must show
		up   bool   // with PCM upstream
	}{
		{"C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", false},
		{"Go holds C++", "", "taking the remote back", false},
		{"PCM upstream/C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", true},
		{"PCM upstream/Go holds C++", "", "taking the remote back", true},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{false, true} {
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
					hooks.V92MohReqMs, hooks.V92MohReqHold = 1000, 3
					defer func() { hooks.V92MohReqMs, hooks.V92MohReqHold = 0, 0 }()
				}
				// (with PCM upstream, and without: V.90's data mode)
				hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2 = !tc.up, !tc.up
				defer func() { hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2 = false, false }()
				p := startPeer(t, role, "+MS=V92S117=2", env...)
				var mu sync.Mutex
				held, back := false, false
				cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: func(f string, a ...any) {
					s := fmt.Sprintf(f, a...)
					mu.Lock()
					defer mu.Unlock()
					if strings.Contains(s, tc.want) {
						held = true
					}
					if held && strings.Contains(s, "retrained") {
						back = true
					}
				}}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 120*time.Second, 0)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if !strings.Contains(res.goConnect, "V92") {
					t.Errorf("want V.92 in the Go CONNECT line")
				}
				if !held || !back {
					t.Errorf("the Go modem's log: hold %v, back in data mode %v", held, back)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92Up runs V.92 calls with PCM upstream (V.92 clauses 8 and
// 9) between the Go modem, the digital modem, and the C++ modem, the
// analogue modem, in both directions: the short phase 2, Ru and the
// two TRN1u, Ja with its rate mask, CPt, TRN2u, our CPd with the
// precoder (and the prefilter), and data both ways. The upstream must
// be faster than V.34's 33600 bit/s; with a strong echo of our signal
// (which the design takes as noise before the network's codec) at
// least 28000 bit/s.
func TestPeerV92Up(t *testing.T) {
	msgs := [2][]byte{payload(4000, 13), payload(3000, 14)}
	for _, tc := range []struct {
		name   string
		noise  float64
		plain  bool    // no prefilter
		short2 bool    // short phase 2 off: the full one, with INFO1d's offer
		echo   float32 // a 2-wire line's echo
	}{
		{"clean", 0, false, false, 0},
		{"plain", 0, true, false, 0},
		{"full phase 2", 0, false, true, 0},
		{"noise4", 4, false, false, 0},
		{"noise20", 20, false, false, 0},
		{"noise60", 60, false, false, 0},
		{"echo", 5, false, false, 0.3},
	} {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				// (the hooks are global: these cases run one by one)
				hooks.V92Up.NoPrefilter, hooks.V92Up.NoShort2 = tc.plain, tc.short2
				defer func() { hooks.V92Up.NoPrefilter, hooks.V92Up.NoShort2 = false, false }()
				p := startPeer(t, role, "+MS=V92S117=2")
				var mu sync.Mutex
				up := 0
				cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: func(f string, a ...any) {
					s := fmt.Sprintf(f, a...)
					var d, u int
					i := strings.Index(s, "v92: connect ")
					if i < 0 {
						return
					}
					if n, _ := fmt.Sscanf(s[i:], "v92: connect %d/%d", &d, &u); n == 2 {
						mu.Lock()
						up = u
						mu.Unlock()
					}
				}}
				res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise, tc.echo)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if !strings.Contains(res.goConnect, "V92") {
					t.Errorf("want V.92 in the Go CONNECT line")
				}
				if want := map[bool]int{false: 33601, true: 28000}[tc.echo > 0]; up < want {
					t.Errorf("PCM upstream at %d bit/s, want %d at least", up, want)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92UpChange runs V.92 calls with PCM upstream in which one
// modem changes the rates while data flows, in both directions: a rate
// renegotiation (Ru or Rd, 9.8/V.92), a fast parameter exchange (RM or
// Rf, 9.9/V.92), and the analogue modem's retrain. The data must arrive
// whole, and the Go modem must log the change.
func TestPeerV92UpChange(t *testing.T) {
	msgs := [2][]byte{payload(30000, 15), payload(20000, 16)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting ("": the Go modem's)
		reng bool   // the Go modem renegotiates (else a fast parameter exchange)
		want string // what the Go modem's log must show
	}{
		{"C++ renegotiates", "DSP_V90A_RENEG=1000", false, "V.92 renegotiated"},
		{"C++ fast parameter exchange", "DSP_V92A_FPE=1000", false, "fast parameter exchange 1 done"},
		{"C++ retrains", "DSP_V34_RETRAIN=1000", false, "V.92 retrained"},
		{"Go renegotiates", "", true, "V.92 renegotiated"},
		{"Go fast parameter exchange", "", false, "fast parameter exchange 1 done"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				env := []string{}
				switch {
				case tc.env != "":
					env = append(env, tc.env)
				case tc.reng:
					// (the hooks are global: these cases run one by one)
					hooks.V92Up.RenegMs = 1000
				default:
					hooks.V92Up.FpeMs = 1000
				}
				defer func() { hooks.V92Up.RenegMs, hooks.V92Up.FpeMs = 0, 0 }()
				p := startPeer(t, role, "+MS=V92S117=2", env...)
				var mu sync.Mutex
				changed := false
				cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: func(f string, a ...any) {
					if strings.Contains(fmt.Sprintf(f, a...), tc.want) {
						mu.Lock()
						changed = true
						mu.Unlock()
					}
				}}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if !strings.Contains(res.goConnect, "V92") {
					t.Errorf("want V.92 in the Go CONNECT line")
				}
				if !changed {
					t.Errorf("the Go modem's log has no %q", tc.want)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92QC runs V.92 calls from the C++ analogue modem with its
// quick connect (9.2.4/V.92): QC1a in place of CM, our QCA1d, QTS and
// ANSpcm, its TONEq, then phase 2. The Go modem must take the quick
// connect (or V.8, when it does not answer QC1a), and the data must
// arrive whole.
func TestPeerV92QC(t *testing.T) {
	msgs := [2][]byte{payload(4000, 17), payload(3000, 18)}
	for _, tc := range []struct {
		name    string
		noQC    bool   // the Go modem answers QC1a with V.8
		noPcmUp bool   // V.90's data mode
		want    string // what the Go modem's log must show
	}{
		{"PCM upstream", false, false, "TONEq heard"},
		{"V.90", false, true, "TONEq heard"},
		{"no quick connect", true, false, "V.8: V.90 with us as the digital modem"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// (the hooks are global: these cases run one by one)
			hooks.V92NoQC, hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2 = tc.noQC, tc.noPcmUp, tc.noPcmUp
			defer func() { hooks.V92NoQC, hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2 = false, false, false }()
			p := startPeer(t, "dial", "+MS=V92S117=2", "DSP_V92A_QC=1")
			var mu sync.Mutex
			seen, qc := false, false
			cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: func(f string, a ...any) {
				s := fmt.Sprintf(f, a...)
				mu.Lock()
				defer mu.Unlock()
				seen = seen || strings.Contains(s, tc.want)
				qc = qc || strings.Contains(s, "V.92 quick connect")
			}}
			res := runPeer(t, cfg, false, p, msgs[0], msgs[1], 60*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(res.goConnect, "V92") {
				t.Errorf("want V.92 in the Go CONNECT line")
			}
			if !seen {
				t.Errorf("the Go modem's log has no %q", tc.want)
			}
			if qc == tc.noQC {
				t.Errorf("quick connect %v, want %v", qc, !tc.noQC)
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
		})
	}
}
