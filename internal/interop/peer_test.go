// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/link/compress"
	"github.com/D-Modem/dmodem-go/pump"
)

// peer is a running dmodem-cpppeer: the C++ modem on raw samples.
type peer struct {
	cmd   *exec.Cmd
	in    io.WriteCloser // the line samples to the C++ modem
	out   io.Reader      // the line samples from the C++ modem
	dte   *os.File       // the DTE of the C++ modem
	mu    sync.Mutex
	lines []string // the CONNECT and HANGUP lines
	log   bytes.Buffer
}

// startPeer starts dmodem-cpppeer in the role role ("dial" or "answer")
// with the AT commands init. env adds variables to its environment
// (the C++ pumps' test settings).
func startPeer(t *testing.T, role, init string, env ...string) *peer {
	t.Helper()
	return startPeerLog(t, role, init, peerVerbose(), env...)
}

// peerVerbose tells whether the tests want the log of the C++ pumps:
// -v and DMODEM_CPPPEER_LOG set.
func peerVerbose() bool { return testing.Verbose() && os.Getenv("DMODEM_CPPPEER_LOG") != "" }

// startPeerLog starts dmodem-cpppeer as startPeer does; verbose gives
// the log of the C++ pumps (peer.log).
func startPeerLog(t *testing.T, role, init string, verbose bool, env ...string) *peer {
	t.Helper()
	return startPeerArgs(t, role, init, verbose, nil, env...)
}

// startPeerArgs starts dmodem-cpppeer as startPeerLog does, with the
// options opts (for example "-H", "1000").
func startPeerArgs(t *testing.T, role, init string, verbose bool, opts []string, env ...string) *peer {
	t.Helper()
	bin := os.Getenv("DMODEM_CPPPEER")
	if bin == "" {
		t.Skip("DMODEM_CPPPEER is not set")
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := os.NewFile(uintptr(fds[0]), "dte"), os.NewFile(uintptr(fds[1]), "dte-peer")
	p := &peer{dte: ours}
	// A test line has no dial tone: the caller dials blind (X1).
	if role == "dial" {
		init = "X1" + init
	}
	args := []string{role}
	if init != "" {
		args = []string{"-i", init, role}
	}
	args = append(slices.Clone(opts), args...)
	if verbose {
		args = append([]string{"-v"}, args...)
	}
	p.cmd = exec.Command(bin, args...)
	p.cmd.Env = append(os.Environ(), env...)
	p.cmd.ExtraFiles = []*os.File{theirs}
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if p.out, err = p.cmd.StdoutPipe(); err != nil {
		t.Fatal(err)
	}
	stderr, err := p.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	theirs.Close()
	// The echo of the init command line comes first: it is not data.
	ours.SetReadDeadline(time.Now().Add(10 * time.Second))
	for b := make([]byte, 1); b[0] != '\r'; {
		if _, err := ours.Read(b); err != nil {
			t.Fatalf("no echo of the init commands: %v", err)
		}
	}
	ours.SetReadDeadline(time.Time{})
	// The status lines and the log, for the test and for a failure.
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			line := s.Text()
			p.mu.Lock()
			p.log.WriteString(line + "\n")
			if strings.HasPrefix(line, "CONNECT ") || line == "HANGUP" {
				p.lines = append(p.lines, line)
			}
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		p.in.Close()
		p.cmd.Process.Kill()
		p.cmd.Wait()
		<-done
		ours.Close()
		if t.Failed() || os.Getenv("DMODEM_CPPPEER_LOG") != "" {
			t.Logf("C++ modem log:\n%s", p.log.String())
		}
	})
	return p
}

// exchange sends one block of samples to the C++ modem and reads the
// block that it sends back into in.
func (p *peer) exchange(t *testing.T, out, in []int16) {
	t.Helper()
	raw := make([]byte, 2*len(out))
	for i, s := range out {
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(s))
	}
	if _, err := p.in.Write(raw); err != nil {
		t.Fatalf("C++ modem input: %v", err)
	}
	if _, err := io.ReadFull(p.out, raw); err != nil {
		t.Fatalf("C++ modem output: %v", err)
	}
	for i := range in {
		in[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
	}
}

// logText returns the log of the C++ modem so far.
func (p *peer) logText() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.log.String()
}

// hungUp tells that the C++ modem printed HANGUP.
func (p *peer) hungUp() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.lines, "HANGUP")
}

// connectLine returns the CONNECT line of the C++ modem, "" if none yet.
func (p *peer) connectLine() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.lines {
		if strings.HasPrefix(l, "CONNECT ") {
			return l
		}
	}
	return ""
}

// peerResult is what a call between the Go modem and the C++ modem gave.
type peerResult struct {
	goConnect  string // the CONNECT text of the Go modem
	cppConnect string // the CONNECT line of the C++ modem
	toCpp      []byte // what the C++ modem received
	toGo       []byte // what the Go modem received
}

// runPeer runs one call between a Go modem and the C++ modem p, in lock
// step, 20 ms at a time. After both modems connect, each side sends its
// message. It returns when both messages arrived, or after limit of line
// time.
//
//   - cfg: the configuration of the Go modem (runPeer sets its hooks).
//   - goCalls: the Go modem dials; else it answers.
//   - noise: the rms of white noise that the line adds in both
//     directions (0: none).
func runPeer(t *testing.T, cfg dmodem.Config, goCalls bool, p *peer, goMsg, cppMsg []byte, limit time.Duration, noise float64) peerResult {
	t.Helper()
	return runPeerEcho(t, cfg, goCalls, p, goMsg, cppMsg, limit, noise, 0)
}

// peerOnline, when set, runs at each frame of runPeer once both modems
// are online, with the frames since then: a test acts on the Go modem
// there, as its DTE would (the cases that set it run one by one).
var peerOnline func(m *dmodem.Modem, frames int)

// peerSetup, when set, changes the Go modem of runPeer before its call
// starts (its Registers). The cases that set it run one by one.
var peerSetup func(m *dmodem.Modem)

// peerFarEcho, when its gain is set, adds a far echo to the line of
// runPeerEcho: each side hears its own signal delay samples late (the
// hybrid at the other end of the network). Tests that set it do not run
// in parallel.
var peerFarEcho struct {
	gain  float32
	delay int
}

// peerWait, when set, keeps runPeer going after the messages went both
// ways until it returns true (within the time limit). It gets what the
// DTE of the C++ modem received. The cases that set it run one by one.
var peerWait func(toCpp []byte) bool

// runPeerEcho is runPeer on a 2-wire line: each modem also receives its
// own signal, times echo (the Go modem's at once, the C++ modem's one
// frame late).
func runPeerEcho(t *testing.T, cfg dmodem.Config, goCalls bool, p *peer, goMsg, cppMsg []byte, limit time.Duration, noise float64, echo float32) peerResult {
	t.Helper()
	var res peerResult
	var mu sync.Mutex
	// The Go side: events and data come from Process, on this goroutine.
	onEvent := cfg.OnEvent
	cfg.OnEvent = func(e dmodem.Event) {
		if e.Kind == dmodem.EvConnect {
			res.goConnect = e.Text
		}
		if onEvent != nil {
			onEvent(e)
		}
	}
	cfg.OnData = func(b []byte) {
		mu.Lock()
		res.toGo = append(res.toGo, b...)
		mu.Unlock()
	}
	goLog := cfg.Log
	cfg.Log = func(f string, a ...any) {
		t.Logf("go: "+f, a...)
		if goLog != nil {
			goLog(f, a...)
		}
	}
	m := dmodem.New(cfg)
	if peerSetup != nil {
		peerSetup(m)
	}
	if goCalls {
		m.Dial()
	} else {
		m.Answer()
	}
	// The C++ side: its DTE, read on a goroutine.
	go func() {
		buf := make([]byte, 512)
		for {
			n, err := p.dte.Read(buf)
			if n > 0 {
				mu.Lock()
				res.toCpp = append(res.toCpp, buf[:n]...)
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	in, out := make([]int16, 160), make([]int16, 160)
	rng := rand.New(rand.NewPCG(5, 6))
	// addNoise adds the line's noise to the samples s.
	addNoise := func(s []int16) {
		if noise == 0 {
			return
		}
		for i, x := range s {
			s[i] = int16(max(-32768, min(32767, float64(x)+rng.NormFloat64()*noise)))
		}
	}
	// The far echo: a ring of the signal sent for each side (the Go
	// modem first), and the samples sent so far.
	far := peerFarEcho
	var rings [2][]int16
	if far.gain != 0 {
		rings = [2][]int16{make([]int16, far.delay+160), make([]int16, far.delay+160)}
	}
	sentAt := 0
	// addEcho adds to s the near echo of own, and its far echo from
	// ring (nil: none).
	addEcho := func(s, own, ring []int16) {
		for i, x := range own {
			y := float32(s[i]) + echo*float32(x)
			if ring != nil {
				k := sentAt + i
				y += far.gain * float32(ring[(k+len(ring)-far.delay)%len(ring)])
				ring[k%len(ring)] = x
			}
			s[i] = int16(max(-32768, min(32767, y)))
		}
	}
	cppOut := make([]int16, 160)
	sent := false
	var onlineAt int
	frames := int(limit / (20 * time.Millisecond))
	for f := range frames {
		m.Process(in, out)
		toCpp := slices.Clone(out)
		addNoise(toCpp)
		addEcho(toCpp, cppOut, rings[1])
		p.exchange(t, toCpp, in)
		copy(cppOut, in)
		addNoise(in)
		addEcho(in, out, rings[0])
		sentAt += len(out)
		res.cppConnect = p.connectLine()
		// Both online: wait 300 ms more (the answerer is online first),
		// then each side sends its message.
		if onlineAt > 0 && peerOnline != nil {
			peerOnline(m, f-onlineAt)
		}
		if !sent && res.goConnect != "" && res.cppConnect != "" {
			if onlineAt == 0 {
				onlineAt = f
			} else if f-onlineAt >= 15 {
				m.Write(goMsg)
				p.dte.Write(cppMsg)
				sent = true
			}
		}
		mu.Lock()
		done := sent && bytes.Contains(res.toCpp, goMsg) && bytes.Contains(res.toGo, cppMsg)
		if done && peerWait != nil {
			done = peerWait(res.toCpp)
		}
		mu.Unlock()
		if done {
			break
		}
	}
	m.Hangup()
	mu.Lock()
	defer mu.Unlock()
	res.toCpp = bytes.Clone(res.toCpp)
	res.toGo = bytes.Clone(res.toGo)
	return res
}

// payload returns n bytes of text with some binary parts, so that
// V.42bis changes between its modes.
//
//   - seed: makes the payloads of the two sides different.
func payload(n int, seed byte) []byte {
	var b bytes.Buffer
	x := uint32(seed) + 1
	for b.Len() < n {
		x = x*1103515245 + 12345
		if x>>28 == 0 {
			for range 32 {
				x = x*1103515245 + 12345
				b.WriteByte(byte(x >> 16))
			}
			continue
		}
		fmt.Fprintf(&b, "Line %d from side %d: the quick brown fox jumps over the lazy dog.\r\n", x>>20, seed)
	}
	return b.Bytes()[:n]
}

// TestPeer runs calls between the Go modem and the C++ modem in both
// directions, in each modulation and link setting, and sends data both
// ways.
func TestPeer(t *testing.T) {
	short := [2][]byte{
		[]byte("From the Go modem: the quick brown fox jumps over the lazy dog 0123456789."),
		[]byte("From the C++ modem: pack my box with five dozen liquor jugs 9876543210."),
	}
	long := [2][]byte{payload(3000, 1), payload(2000, 2)}
	noComp := link.DefaultConfig()
	noComp.Comp = 0
	noComp.MNP5 = false
	mnpOnly := link.Config{MNP: true, MNPFirst: true, MNP5: true}
	mnpOctets := mnpOnly
	mnpOctets.MNPMode = 2
	mnp7Octets := mnpOctets
	mnp7Octets.MNP7 = true
	mnp7Only := link.Config{MNP: true, MNPFirst: true, MNP7: true}
	mnpV42bis := link.Config{MNP: true, MNPFirst: true, MNPV42bis: true, Comp: 3}
	// V.44 as the AT commands of the Go modem offer it (+DS44=3).
	v44 := link.DefaultConfig()
	v44.Comp42, v44.Comp44 = 3, 3
	v44Small := v44
	v44Small.V44Codewords, v44Small.V44MaxString, v44Small.V44History = 256, 32, 512
	v44Only := v44
	v44Only.Comp42 = 0
	// The Hayes sets (S46 138, 136 without compression) with V.42bis
	// only: ADC against a side that offers V.44 only.
	hayes := link.DefaultConfig()
	hayes.Hayes = link.HayesS46LAPMComp
	hayesPlain := hayes
	hayesPlain.Hayes = link.HayesS46LAPM
	// zstd as the AT commands of the Go modem offer it (+DSZ=1,1), with
	// no dictionary, and with a small window.
	zstd := v44
	zstd.Zstd, zstd.ZstdDict = true, compress.ZstdDictID
	zstdNoDict := zstd
	zstdNoDict.ZstdDict = 0
	zstdSmall := zstdNoDict
	zstdSmall.ZstdWindow = 10
	cases := []struct {
		name   string
		id     pump.ID
		cpp    string       // the AT commands of the C++ modem
		goLink *link.Config // the link of the Go modem (nil: the default)
		proto  string       // the protocol that both must show
		comp   string       // the compression that both must show
		msgs   [2][]byte
		noise  float64 // the rms of the line noise
		rate   int     // the rate that both must show (0: any)
	}{
		{"V22bis", pump.V22bis, "+MS=V22B", nil, "LAPM", "V42bis", long, 0, 0},
		{"V22", pump.V22, "+MS=V22", nil, "LAPM", "V42bis", short, 0, 0},
		{"V21", pump.V21, "+MS=V21", nil, "NONE", "NONE", short, 0, 0},
		{"Bell103", pump.Bell103, "+MS=B103", nil, "NONE", "NONE", short, 0, 0},
		{"V22bis Go no compression", pump.V22bis, "+MS=V22B", &noComp, "LAPM", "NONE", long, 0, 0},
		{"V22bis C++ no compression", pump.V22bis, "+MS=V22B%C0", nil, "LAPM", "NONE", short, 0, 0},
		{"V22bis C++ no V.42", pump.V22bis, "+MS=V22B\\N0", nil, "NONE", "NONE", short, 0, 0},
		{"V22bis Go no V.42", pump.V22bis, "+MS=V22B", &link.Config{}, "NONE", "NONE", short, 0, 0},
		{"V22bis C++ MNP", pump.V22bis, "+MS=V22B\\N5", nil, "MNP", "MNP7", long, 0, 0},
		{"V22 C++ MNP", pump.V22, "+MS=V22\\N5", nil, "MNP", "MNP7", short, 0, 0},
		{"V22bis Go MNP", pump.V22bis, "+MS=V22B", &mnpOnly, "MNP", "MNP5", long, 0, 0},
		{"V22bis Go MNP octets", pump.V22bis, "+MS=V22B", &mnpOctets, "MNP", "MNP5", long, 0, 0},
		// MNP 7 (parameter 9 0x02): both sides, octet frames, a noisy
		// line, and the Go modem with MNP 7 alone.
		{"V22bis Go MNP7 octets", pump.V22bis, "+MS=V22B", &mnp7Octets, "MNP", "MNP7", long, 0, 0},
		{"V22bis Go MNP7 only", pump.V22bis, "+MS=V22B\\N5", &mnp7Only, "MNP", "MNP7", long, 0, 0},
		{"V32bis MNP7 noise 3%", pump.V32bis, "+MS=V32B\\N5", nil, "MNP", "MNP7", long, 63, 14400},
		{"V22bis MNP no compression", pump.V22bis, "+MS=V22B\\N5%C0", nil, "MNP", "NONE", short, 0, 0},
		// Only the initiator (the caller) offers V.42bis in its LR:
		// both offer it here (S114=1 for the C++ modem).
		{"V22bis MNP V42bis", pump.V22bis, "+MS=V22B\\N5S114=1", &mnpV42bis, "MNP", "V42bis", long, 0, 0},
		// V.44 (+DS44), at the largest and the smallest parameters, and
		// against one side that has only V.42bis or only V.44.
		{"V22bis V44", pump.V22bis, "+MS=V22B", &v44, "LAPM", "V44", long, 0, 0},
		{"V22bis Go V44 small", pump.V22bis, "+MS=V22B", &v44Small, "LAPM", "V44", long, 0, 0},
		{"V22bis C++ V44 small", pump.V22bis, "+MS=V22B+DS44=3,0,0,256,256,32,32,512,512", &v44, "LAPM", "V44", long, 0, 0},
		{"V22bis C++ no V44", pump.V22bis, "+MS=V22B+DS44=0", &v44, "LAPM", "V42bis", long, 0, 0},
		{"V22bis C++ V44 only", pump.V22bis, "+MS=V22B+DS=0", &v44, "LAPM", "V44", long, 0, 0},
		{"V22bis Go V44 only", pump.V22bis, "+MS=V22B+DS44=0", &v44Only, "LAPM", "NONE", short, 0, 0},
		// Hayes ADC (S46): with no common algorithm, with V.42bis,
		// and without the compression flag on one side.
		{"V22bis Hayes ADC", pump.V22bis, "+MS=V22B;S46=138+DS=0", &hayes, "LAPM", "ADC", long, 0, 0},
		{"V22bis Hayes V42bis", pump.V22bis, "+MS=V22B;S46=138", &hayes, "LAPM", "V42bis", long, 0, 0},
		{"V22bis Hayes no compression", pump.V22bis, "+MS=V22B;S46=138", &hayesPlain, "LAPM", "NONE", short, 0, 0},
		// zstd (+DSZ), with and without the dictionary of V.cvm, and
		// against one side that has no zstd.
		{"V22bis ZSTD", pump.V22bis, "+MS=V22B", &zstd, "LAPM", "ZSTD", long, 0, 0},
		{"V22bis Go ZSTD no dictionary", pump.V22bis, "+MS=V22B", &zstdNoDict, "LAPM", "ZSTD", long, 0, 0},
		{"V22bis C++ ZSTD no dictionary", pump.V22bis, "+MS=V22B+DSZ=1,0", &zstd, "LAPM", "ZSTD", long, 0, 0},
		{"V22bis Go ZSTD small window", pump.V22bis, "+MS=V22B", &zstdSmall, "LAPM", "ZSTD", long, 0, 0},
		{"V22bis C++ no ZSTD", pump.V22bis, "+MS=V22B+DSZ=0", &zstd, "LAPM", "V44", long, 0, 0},
		{"V32bis ZSTD noise 1%", pump.V32bis, "+MS=V32B", &zstd, "LAPM", "ZSTD", long, 20, 14400},
		{"V32bis V44 noise 1%", pump.V32bis, "+MS=V32B", &v44, "LAPM", "V44", long, 20, 14400},
		// V.32bis at 14400 bit/s: noise at 1% of the signal's rms
		// (40 dB), and at 3% (30 dB).
		{"V32bis noise 1%", pump.V32bis, "+MS=V32B", nil, "LAPM", "V42bis", long, 20, 14400},
		{"V32bis noise 3%", pump.V32bis, "+MS=V32B", nil, "LAPM", "V42bis", long, 63, 14400},
		{"V32bis C++ MNP", pump.V32bis, "+MS=V32B\\N5", nil, "MNP", "MNP7", long, 20, 14400},
		{"V32 9600", pump.V32, "+MS=V32", nil, "LAPM", "V42bis", long, 20, 9600},
		// V.32terbo: 19200 bit/s on a clean line, 16800 at about 26 dB
		{"V32terbo", pump.V32Terbo, "+MS=V32T", nil, "LAPM", "V42bis", long, 0, 19200},
		{"V32terbo noise 100", pump.V32Terbo, "+MS=V32T", nil, "LAPM", "V42bis", long, 100, 16800},
		// one side V.32bis alone: 14400 at most
		{"V32terbo C++ V32bis", pump.V32Terbo, "+MS=V32B", nil, "LAPM", "V42bis", long, 0, 14400},
		{"V32bis 7200", pump.V32bis, "+MS=V32B,1,4800,7200", nil, "LAPM", "V42bis", short, 20, 7200},
		// V.8 against the C++ modem's V.8, which agrees on V.34
		{"V8 V34", pump.V34, "+MS=V34", nil, "LAPM", "V42bis", long, 20, 33600},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := startPeer(t, role, tc.cpp)
				// (automode on for V.8, as the C++ modem has it)
				cfg := dmodem.Config{Modulation: tc.id, Link: tc.goLink, Automode: tc.id == pump.V34}
				res := runPeer(t, cfg, goCalls, p, tc.msgs[0], tc.msgs[1], 60*time.Second, tc.noise)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if r := fmt.Sprint(tc.rate); tc.rate > 0 && (!strings.Contains(res.goConnect, " "+r+" ") || !strings.Contains(res.cppConnect, " "+r)) {
					t.Errorf("want the rate %s in both CONNECT lines", r)
				}
				want := " " + tc.proto + " " + tc.comp
				if !strings.HasSuffix(res.goConnect, want) || !strings.Contains(res.cppConnect, want+" ") {
					t.Errorf("want %q in both CONNECT lines", want)
				}
				// With LAPM the data must be the same; plain characters
				// can have the detection patterns before them.
				check := bytes.Contains
				if tc.proto == "LAPM" {
					check = bytes.Equal
				}
				if !check(res.toCpp, tc.msgs[0]) {
					t.Errorf("the C++ modem received %d bytes, want %d: %q", len(res.toCpp), len(tc.msgs[0]), res.toCpp[:min(len(res.toCpp), 40)])
				}
				if !check(res.toGo, tc.msgs[1]) {
					t.Errorf("the Go modem received %d bytes, want %d", len(res.toGo), len(tc.msgs[1]))
				}
			})
		}
	}
}

// TestPeerV32Change runs V.32bis calls in which the C++ modem
// renegotiates the rate or retrains while data flows. LAPM sends again
// what was lost, so the data must arrive whole.
func TestPeerV32Change(t *testing.T) {
	msgs := [2][]byte{payload(6000, 3), payload(6000, 4)}
	cases := []struct {
		name string
		env  string // the C++ pump's test setting
		rate string // the rate that the C++ modem shows at the end
	}{
		{"C++ renegotiates", "DSP_V32_RENEG=1000:9600", "9600"},
		{"C++ retrains", "DSP_V32_RETRAIN=1000", "14400"},
	}
	for _, tc := range cases {
		for _, goCalls := range []bool{true, false} {
			name := tc.name + "/C++ calls Go"
			role := "dial"
			if goCalls {
				name, role = tc.name+"/Go calls C++", "answer"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := startPeer(t, role, "+MS=V32B", tc.env)
				cfg := dmodem.Config{Modulation: pump.V32bis}
				res := runPeer(t, cfg, goCalls, p, msgs[0], msgs[1], 90*time.Second, 20)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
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
