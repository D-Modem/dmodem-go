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
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/pump"
)

// pcmEnd is the end of V.90 that the Go modem takes in a test: the C++
// modem takes the other one alone (its S117).
type pcmEnd struct {
	name     string
	analogue bool   // the Go modem is the analogue modem
	init     string // the C++ modem's S117
}

// pcmEnds are the two ends of V.90 for the Go modem.
var pcmEnds = []pcmEnd{
	{"Go digital", false, "S117=2"},
	{"Go analogue", true, "S117=1"},
}

// endLog returns a log function for the Go modem that records whether
// V.8 made it the analogue modem, and whether the line want came.
func endLog(want string) (log func(string, ...any), analogue, seen func() bool) {
	var mu sync.Mutex
	var a, w bool
	log = func(f string, args ...any) {
		l := fmt.Sprintf(f, args...)
		mu.Lock()
		defer mu.Unlock()
		a = a || strings.Contains(l, "with us as the analogue modem")
		w = w || (want != "" && strings.Contains(l, want))
	}
	analogue = func() bool { mu.Lock(); defer mu.Unlock(); return a }
	seen = func() bool { mu.Lock(); defer mu.Unlock(); return w }
	return log, analogue, seen
}

// TestPeerV90 runs V.90 calls between the Go modem and the C++ modem on
// a digital line, the Go modem as the digital and as the analogue modem,
// in both directions: V.8 with PCM, phase 2 with INFO0d, Ja and the DIL,
// phase 4 with CPt, MP and CP, and data both ways with LAPM and V.42bis.
func TestPeerV90(t *testing.T) {
	msgs := [2][]byte{payload(4000, 5), payload(3000, 6)}
	for _, tc := range []struct {
		name  string
		noise float64
		alaw  bool
	}{
		{"clean", 0, false},
		{"noise", 4, false},
		{"noise20", 20, false},
		{"noise60", 60, false},
		{"A-law", 0, true},
	} {
		for _, end := range pcmEnds {
			for _, goCalls := range []bool{false, true} {
				name, role := end.name+"/"+tc.name+"/C++ calls Go", "dial"
				if goCalls {
					name, role = end.name+"/"+tc.name+"/Go calls C++", "answer"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					var opts []string
					if tc.alaw {
						opts = []string{"-a"}
					}
					p := startPeerArgs(t, role, end.init+"+MS=V90", peerVerbose(), opts)
					log, analogue, _ := endLog("")
					cfg := dmodem.Config{Modulation: pump.V90, Automode: true, Log: log}
					if tc.alaw {
						cfg.Law = g711.ALaw
					}
					res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise)
					t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
					if res.goConnect == "" || res.cppConnect == "" {
						t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
					}
					if analogue() != end.analogue {
						t.Errorf("the Go modem is the analogue modem: %v, want %v", analogue(), end.analogue)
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
}

// TestPeerV90Change runs V.90 calls in which one modem retrains or
// renegotiates the rate while data flows, with the Go modem at each end
// of V.90, in both directions. Each modem must follow the other's
// change. LAPM sends again what was lost, so the data must arrive whole,
// and the Go modem must log the change.
func TestPeerV90Change(t *testing.T) {
	msgs := [2][]byte{payload(30000, 7), payload(20000, 8)}
	cases := []struct {
		name string
		env  [2]string // the C++ pump's test setting as the analogue and as the digital modem ("": the Go modem's)
		reng bool      // the Go modem renegotiates (else it retrains)
		want string    // what the Go modem's log must show
	}{
		{"C++ retrains", [2]string{"DSP_V34_RETRAIN=1000", "DSP_V34_RETRAIN=1000"}, false, "retrained"},
		{"C++ renegotiates", [2]string{"DSP_V90A_RENEG=1000", "DSP_V34_RENEG=1000:10"}, false, "renegotiated"},
		{"Go retrains", [2]string{}, false, "retrained"},
		{"Go renegotiates", [2]string{}, true, "renegotiated"},
	}
	for _, tc := range cases {
		for _, end := range pcmEnds {
			for _, goCalls := range []bool{false, true} {
				name, role := end.name+"/"+tc.name+"/C++ calls Go", "dial"
				if goCalls {
					name, role = end.name+"/"+tc.name+"/Go calls C++", "answer"
				}
				t.Run(name, func(t *testing.T) {
					env := []string{}
					if e := tc.env[b2i(end.analogue)]; e != "" {
						env = append(env, e)
					} else {
						// (the hooks are global: these cases run one by one)
						switch {
						case !tc.reng:
							hooks.V34RetrainMs = 1000
						case end.analogue:
							hooks.V90ARenegMs = 1000
						default:
							hooks.V34RenegMs, hooks.V34RenegTo = 1000, 10
						}
						defer func() {
							hooks.V34RetrainMs, hooks.V34RenegMs, hooks.V34RenegTo = 0, 0, 0
							hooks.V90ARenegMs = 0
						}()
					}
					p := startPeer(t, role, end.init+"+MS=V90", env...)
					log, analogue, changed := endLog(tc.want)
					cfg := dmodem.Config{Modulation: pump.V90, Automode: true, Log: log}
					res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
					t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
					if !strings.Contains(res.goConnect, "V90") {
						t.Errorf("want V.90 in the Go CONNECT line")
					}
					if analogue() != end.analogue {
						t.Errorf("the Go modem is the analogue modem: %v, want %v", analogue(), end.analogue)
					}
					if !changed() {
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
}

// b2i returns 1 for true, 0 for false.
func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// TestPeerV90Echo runs V.90 calls between the Go modem and the C++ modem
// on a line with an echo at each side, the Go modem at each end of V.90,
// in both directions. As the digital modem, the Go modem's echo
// canceller takes its PCM output (at 9600 Hz) as its reference; as the
// analogue modem, it runs at 8000 Hz on the PCM receiver's input.
func TestPeerV90Echo(t *testing.T) {
	msgs := [2][]byte{payload(4000, 9), payload(3000, 10)}
	for _, end := range pcmEnds {
		for _, goCalls := range []bool{false, true} {
			name, role := end.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = end.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := startPeer(t, role, end.init+"+MS=V90")
				log, analogue, _ := endLog("")
				cfg := dmodem.Config{Modulation: pump.V90, Automode: true, Log: log}
				res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, 5, 0.3)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if !strings.Contains(res.goConnect, "V90") || !strings.Contains(res.cppConnect, "V90") {
					t.Fatalf("want V.90 in both CONNECT lines")
				}
				if analogue() != end.analogue {
					t.Errorf("the Go modem is the analogue modem: %v, want %v", analogue(), end.analogue)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92Hold runs V.92 calls in which one modem puts the other on
// hold (modem-on-hold, 9.10/V.92) during a transfer, in both directions,
// then takes it back: V.8 again, phases 2 to 4, and the data goes on.
// The Go modem is the digital modem or the analogue modem, with and
// without PCM upstream.
func TestPeerV92Hold(t *testing.T) {
	msgs := [2][]byte{payload(30000, 11), payload(20000, 12)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting ("": the Go modem asks)
		want string // what the Go modem's log must show
		up   bool   // with PCM upstream
		ana  bool   // the Go modem is the analogue modem
	}{
		{"C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", false, false},
		{"Go holds C++", "", "taking the remote back", false, false},
		{"Go holds C++ by +PMHR", "pmhr", "taking the remote back", false, false},
		{"PCM upstream/C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", true, false},
		{"PCM upstream/Go holds C++", "", "taking the remote back", true, false},
		{"Go analogue/C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", false, true},
		{"Go analogue/Go holds C++", "", "taking the remote back", false, true},
		{"Go analogue/PCM upstream/C++ holds Go", "DSP_V92_MOH_REQ=1000:3", "on hold", true, true},
		{"Go analogue/PCM upstream/Go holds C++", "", "taking the remote back", true, true},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				env := []string{}
				switch tc.env {
				case "pmhr":
					// The DTE's +PMHR, 1 s after both are online.
					peerOnline = func(m *dmodem.Modem, f int) {
						if f == 50 {
							if err := m.RequestHold(3); err != nil {
								t.Error(err)
							}
						}
					}
					defer func() { peerOnline = nil }()
				case "":
					// (the hooks are global: these cases run one by one)
					hooks.V92MohReqMs, hooks.V92MohReqHold = 1000, 3
					defer func() { hooks.V92MohReqMs, hooks.V92MohReqHold = 0, 0 }()
				default:
					env = append(env, tc.env)
				}
				// (with PCM upstream, and without: V.90's data mode)
				// (as the analogue modem: PCM upstream, or V.90's upstream)
				hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2, hooks.V92A.NoUp = !tc.up, !tc.up, !tc.up
				defer func() { hooks.V92Up.NoPcmUp, hooks.V92Up.NoShort2, hooks.V92A.NoUp = false, false, false }()
				init := "S117=2+MS=V92"
				if tc.ana {
					init = "S117=1+MS=V92"
				}
				p := startPeer(t, role, init, env...)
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
				// (the analogue modem without PCM upstream shows V90, as
				// the C++ modem does)
				if want := map[bool]string{false: "V92", true: "V90"}[tc.ana && !tc.up]; !strings.Contains(res.goConnect, want) {
					t.Errorf("want %s in the Go CONNECT line", want)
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
				p := startPeer(t, role, "S117=2+MS=V92")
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
				p := startPeer(t, role, "S117=2+MS=V92", env...)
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
			p := startPeer(t, "dial", "S117=2+MS=V92", "DSP_V92A_QC=1")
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

// TestPeerV92AUp runs V.92 calls with PCM upstream from the Go analogue
// modem to the C++ digital modem, in both directions: a clean line,
// noise at three levels, A-law, an echo, and the full phase 2 (the C++
// modem without the short one). The upstream must be faster than V.34's
// 33600 bit/s (28000 bit/s with the echo), the short phase 2 must come
// where both allow it, and the data arrives whole both ways.
func TestPeerV92AUp(t *testing.T) {
	msgs := [2][]byte{payload(4000, 21), payload(3000, 22)}
	for _, tc := range []struct {
		name  string
		noise float64
		alaw  bool
		echo  float32 // a 2-wire line's echo
		env   string  // the C++ modem's test switch
	}{
		{"clean", 0, false, 0, ""},
		{"noise4", 4, false, 0, ""},
		{"noise20", 20, false, 0, ""},
		{"noise60", 60, false, 0, ""},
		{"A-law", 0, true, 0, ""},
		{"echo", 5, false, 0.3, ""},
		{"full phase 2", 0, false, 0, "DSP_V92_SHORT2=0"},
	} {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var opts []string
				if tc.alaw {
					opts = []string{"-a"}
				}
				var env []string
				if tc.env != "" {
					env = append(env, tc.env)
				}
				p := startPeerArgs(t, role, "S117=1+MS=V92", peerVerbose(), opts, env...)
				var mu sync.Mutex
				up, short := 0, false
				cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: func(f string, a ...any) {
					s := fmt.Sprintf(f, a...)
					if strings.Contains(s, "V.92 short phase 2") {
						mu.Lock()
						short = true
						mu.Unlock()
					}
					var u, d int
					if i := strings.Index(s, "V.92 connect "); i >= 0 {
						if n, _ := fmt.Sscanf(s[i:], "V.92 connect %d/%d", &u, &d); n == 2 {
							mu.Lock()
							up = u
							mu.Unlock()
						}
					}
				}}
				if tc.alaw {
					cfg.Law = g711.ALaw
				}
				res := runPeerEcho(t, cfg, goCalls, p, msgs[0], msgs[1], 60*time.Second, tc.noise, tc.echo)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				mu.Lock()
				defer mu.Unlock()
				if want := map[bool]int{false: 33601, true: 28000}[tc.echo > 0]; up < want {
					t.Errorf("PCM upstream at %d bit/s, want %d at least", up, want)
				}
				if short != (tc.env == "") {
					t.Errorf("short phase 2 %v, want %v", short, tc.env == "")
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92AUpChange changes the PCM upstream of the Go analogue
// modem in the data mode against the C++ digital modem, in both
// directions: our rate renegotiation and our fast parameter exchange.
// The data must arrive whole, and the call must stay V.92. (The C++
// digital modem has no test switch for its own changes:
// TestGoToGoV92UpChange in pump covers them.)
func TestPeerV92AUpChange(t *testing.T) {
	msgs := [2][]byte{payload(30000, 23), payload(20000, 24)}
	for _, tc := range []struct {
		name string
		hook func() func() // sets a Go hook; returns its reset
		want string        // what the Go modem's log must show
	}{
		{"Go renegotiates", func() func() {
			hooks.V90ARenegMs = 1000
			return func() { hooks.V90ARenegMs = 0 }
		}, "V.92 renegotiated"},
		{"Go FPE", func() func() {
			hooks.V92A.FpeMs = 1000
			return func() { hooks.V92A.FpeMs = 0 }
		}, "V.92 fast parameter exchange 1 (2: test)"},
	} {
		for _, goCalls := range []bool{false, true} {
			name, role := tc.name+"/C++ calls Go", "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				// (the hooks are global: these cases run one by one)
				defer tc.hook()()
				p := startPeer(t, role, "S117=1+MS=V92")
				log, _, seen := endLog(tc.want)
				cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: log}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 0)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if !strings.Contains(res.goConnect, "V92") {
					t.Errorf("want V.92 in the Go CONNECT line")
				}
				if !seen() {
					t.Errorf("the Go modem's log has no %q", tc.want)
				}
				if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
					t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
				}
			})
		}
	}
}

// TestPeerV92AQC runs V.92 calls from the Go analogue modem with its
// quick connect to the C++ digital modem: our QC1a in place of CM, its
// QCA1d, QTS and ANSpcm, our TONEq, then phase 2. The Go modem must
// take the quick connect (or V.8, when the C++ modem does not answer
// QC1a), and the data must arrive whole.
func TestPeerV92AQC(t *testing.T) {
	msgs := [2][]byte{payload(4000, 25), payload(3000, 26)}
	for _, tc := range []struct {
		name string
		env  string // the C++ modem's test switch
		noUp bool   // V.90's upstream
		want string // what the Go modem's log must show
	}{
		{"PCM upstream", "", false, "V.92 quick connect: V.90 with us as the analogue modem"},
		{"V.90", "", true, "V.92 quick connect: V.90 with us as the analogue modem"},
		{"no quick connect", "DSP_V92_QC=0", false, "V.8: V.90 with us as the analogue modem"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// (the hooks are global: these cases run one by one)
			hooks.V92A.QC, hooks.V92A.NoUp = true, tc.noUp
			defer func() { hooks.V92A.QC, hooks.V92A.NoUp = false, false }()
			var env []string
			if tc.env != "" {
				env = append(env, tc.env)
			}
			p := startPeer(t, "answer", "S117=1+MS=V92", env...)
			log, _, seen := endLog(tc.want)
			cfg := dmodem.Config{Modulation: pump.V92, Automode: true, Log: log}
			res := runPeer(t, cfg, true, p, msgs[0], msgs[1], 60*time.Second, 0)
			t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
			if want := map[bool]string{false: "V92", true: "V90"}[tc.noUp]; !strings.Contains(res.goConnect, want) {
				t.Errorf("want %s in the Go CONNECT line", want)
			}
			if !seen() {
				t.Errorf("the Go modem's log has no %q", tc.want)
			}
			if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
				t.Errorf("data: C++ received %d of %d bytes, Go %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
			}
		})
	}
}
