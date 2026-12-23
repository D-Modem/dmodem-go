// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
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
// with the AT commands init.
func startPeer(t *testing.T, role, init string) *peer {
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
	if testing.Verbose() && os.Getenv("DMODEM_CPPPEER_LOG") != "" {
		args = append([]string{"-v"}, args...)
	}
	p.cmd = exec.Command(bin, args...)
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
		if t.Failed() {
			t.Logf("C++ modem log:\n%s", p.log.String())
		}
	})
	return p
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
func runPeer(t *testing.T, cfg dmodem.Config, goCalls bool, p *peer, goMsg, cppMsg []byte, limit time.Duration) peerResult {
	t.Helper()
	var res peerResult
	var mu sync.Mutex
	// The Go side: events and data come from Process, on this goroutine.
	cfg.OnEvent = func(e dmodem.Event) {
		if e.Kind == dmodem.EvConnect {
			res.goConnect = e.Text
		}
	}
	cfg.OnData = func(b []byte) {
		mu.Lock()
		res.toGo = append(res.toGo, b...)
		mu.Unlock()
	}
	cfg.Log = func(f string, a ...any) { t.Logf("go: "+f, a...) }
	m := dmodem.New(cfg)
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
	raw := make([]byte, 320)
	sent := false
	var onlineAt int
	frames := int(limit / (20 * time.Millisecond))
	for f := range frames {
		m.Process(in, out)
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
		res.cppConnect = p.connectLine()
		// Both online: wait 300 ms more (the answerer is online first),
		// then each side sends its message.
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

// TestPeer calls between the Go modem and the C++ modem in both
// directions, in each modulation, and sends data both ways.
func TestPeer(t *testing.T) {
	goMsg := []byte("From the Go modem: the quick brown fox jumps over the lazy dog 0123456789.")
	cppMsg := []byte("From the C++ modem: pack my box with five dozen liquor jugs 9876543210.")
	cases := []struct {
		name string
		id   pump.ID
		ms   string // the +MS of the C++ modem
		rate int
	}{
		{"V22bis", pump.V22bis, "+MS=V22B", 2400},
		{"V22", pump.V22, "+MS=V22", 1200},
		{"V21", pump.V21, "+MS=V21", 300},
		{"Bell103", pump.Bell103, "+MS=B103", 300},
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
				p := startPeer(t, role, tc.ms)
				res := runPeer(t, dmodem.Config{Modulation: tc.id}, goCalls, p, goMsg, cppMsg, 40*time.Second)
				t.Logf("Go: %s; C++: %s", res.goConnect, res.cppConnect)
				if res.goConnect == "" || res.cppConnect == "" {
					t.Fatalf("no connection: Go %q, C++ %q", res.goConnect, res.cppConnect)
				}
				if !bytes.Contains(res.toCpp, goMsg) {
					t.Errorf("the C++ modem received %q", res.toCpp)
				}
				if !bytes.Contains(res.toGo, cppMsg) {
					t.Errorf("the Go modem received %q", res.toGo)
				}
			})
		}
	}
}
