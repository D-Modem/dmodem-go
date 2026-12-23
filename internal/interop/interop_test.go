// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package interop tests the Go modem against the C++ modem of D-Modem.
//
// TestCallCpp starts the C++ worker dmodem-dpbx-diag (or dmodem-dpbx),
// acts as the D-PBX core on the media bus, and calls it with a Go pump.
// The worker's profile runs "cat", so that the worker sends back each
// byte that it receives. Set DMODEM_DPBX to the path of the worker.
//
// TestPeer starts dmodem-cpppeer (tools/cpppeer), the C++ modem on raw
// samples, and runs calls between it and the whole Go modem in both
// directions. Set DMODEM_CPPPEER to its path.
//
// A test whose program has no path is skipped.
package interop

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go/async"
	"github.com/D-Modem/dmodem-go/bus"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// worker is a running C++ worker and its bus connection.
type worker struct {
	cmd  *exec.Cmd
	conn net.Conn
	r    *bus.Reader
	w    *bus.Writer
	log  bytes.Buffer
}

// startWorker starts the worker and waits for its Hello.
func startWorker(t *testing.T) *worker {
	t.Helper()
	bin := os.Getenv("DMODEM_DPBX")
	if bin == "" {
		t.Skip("DMODEM_DPBX is not set")
	}
	dir := t.TempDir()
	conf := filepath.Join(dir, "dmodem.conf")
	if err := os.WriteFile(conf, []byte("[loop]\nmode = exec\ncommand = cat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "bus.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	w := &worker{cmd: exec.Command(bin, "-c", conf, "-s", sock, "-v", "-v")}
	w.cmd.Stderr = &w.log
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		w.cmd.Process.Kill()
		w.cmd.Wait()
		if t.Failed() {
			t.Logf("worker log:\n%s", w.log.String())
		}
	})
	ln.(*net.UnixListener).SetDeadline(time.Now().Add(10 * time.Second))
	if w.conn, err = ln.Accept(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.conn.Close() })
	w.r, w.w = bus.NewReader(w.conn), bus.NewWriter(w.conn)
	if err := w.w.Write(&bus.Message{Type: bus.THello, Role: bus.RoleCore, Name: "dmodem-go-test"}); err != nil {
		t.Fatal(err)
	}
	var m bus.Message
	if err := w.r.Read(&m); err != nil || m.Type != bus.THello || m.Role != bus.RoleWorker {
		t.Fatalf("no worker Hello: %v %+v", err, m)
	}
	return w
}

// callResult is what a call gave.
type callResult struct {
	connect string // the worker's CONNECT line
	rates   [2]int // the Go pump's rates
	echoed  []byte // the bytes that came back
}

// call calls the worker with a Go pump and sends msg after both sides
// connect. It returns when msg came back, or after limit.
//
//   - id: the modulation of the Go pump.
//   - args: the arguments of the Open message (the profile and the
//     AT commands of the diagnostic build).
func (w *worker) call(t *testing.T, id pump.ID, args string, msg []byte, limit time.Duration) callResult {
	t.Helper()
	const callID = 1
	open := bus.Message{Type: bus.TOpen, Call: callID, Codec: bus.PCMU, SampleRate: 8000,
		PacketTime: 20000, Mode: bus.ModeData, App: "diag", Args: args}
	if err := w.w.Write(&open); err != nil {
		t.Fatal(err)
	}
	var res callResult
	var tx async.Tx
	rx := async.Rx{Deliver: func(b byte) { res.echoed = append(res.echoed, b) }}
	p, err := pump.New(pump.Config{ID: id, Caller: true, Source: &tx, Sink: &rx,
		Log: func(f string, a ...any) { t.Logf(f, a...) }})
	if err != nil {
		t.Fatal(err)
	}
	in, out := make([]int16, 160), make([]int16, 160)
	oct := make([]byte, 160)
	connected := false
	frames := int(limit / (20 * time.Millisecond))
	for f := range frames {
		st := p.Process(in, out)
		switch st {
		case pump.Error, pump.ChangeDP:
			t.Fatalf("Go pump: %v at frame %d", st, f)
		case pump.Connect:
			connected = true
			res.rates[0], res.rates[1] = p.Rates()
		}
		if connected && res.connect != "" && tx.Pending() == 0 && len(res.echoed) == 0 && f%50 == 0 {
			tx.Write(msg)
		}
		g711.Encode(g711.ULaw, oct, out)
		if err := w.w.Write(&bus.Message{Type: bus.TAudio, Call: callID, Seq: uint16(f),
			Timestamp: uint32(f * 160), Payload: oct}); err != nil {
			t.Fatal(err)
		}
		// One frame comes back for each frame; events can come first.
		for {
			var m bus.Message
			if err := w.r.Read(&m); err != nil {
				if errors.Is(err, io.EOF) {
					t.Fatal("the worker closed the bus")
				}
				t.Fatal(err)
			}
			if m.Type == bus.TEvent {
				t.Logf("worker event %d: %s", m.Kind, m.Text)
				if m.Kind == bus.EvConnect {
					res.connect = m.Text
				}
				continue
			}
			if m.Type == bus.TClose {
				t.Fatalf("worker closed the call: %d %s", m.Cause, m.Text)
			}
			if m.Type == bus.TAudio {
				g711.Decode(g711.ULaw, in, m.Payload)
				break
			}
		}
		if bytes.Contains(res.echoed, msg) {
			break
		}
	}
	w.w.Write(&bus.Message{Type: bus.TClose, Call: callID, Cause: 16, Text: "test over"})
	return res
}

// TestCallCpp calls the C++ modem from the Go modem in each modulation
// of phase 1.
func TestCallCpp(t *testing.T) {
	msg := []byte("D-Modem Go port, interop test: the quick brown fox jumps over the lazy dog 0123456789.")
	cases := []struct {
		name string
		id   pump.ID
		args string
		rate int
		want string // a word of the worker's CONNECT line
	}{
		{"V22bis forced", pump.V22bis, "loop +MS=V22B", 2400, "2400"},
		{"V22 forced", pump.V22, "loop +MS=V22", 1200, "1200"},
		{"V21 forced", pump.V21, "loop +MS=V21", 300, "300"},
		{"Bell103 forced", pump.Bell103, "loop +MS=B103", 300, "300"},
		{"V22bis automode", pump.V22bis, "loop", 2400, "2400"},
		{"V34", pump.V34, "loop +MS=V34", 33600, "33600"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := startWorker(t)
			res := w.call(t, tc.id, tc.args, msg, 40*time.Second)
			if res.rates[0] != tc.rate {
				t.Errorf("Go rate %v, want %d", res.rates, tc.rate)
			}
			if !strings.Contains(res.connect, tc.want) {
				t.Errorf("worker CONNECT %q, want %q in it", res.connect, tc.want)
			}
			if !bytes.Contains(res.echoed, msg) {
				t.Errorf("echo: got %q", res.echoed)
			}
		})
	}
}
