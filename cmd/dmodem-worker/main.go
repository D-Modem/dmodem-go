// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Command dmodem-worker is the Go modem as a worker of D-PBX. It
// connects to the media bus socket of D-PBX's app.worker and answers
// each call that D-PBX opens on it. When the modems connect, it sends
// the data of the call to a TCP server or to a program.
//
//	dmodem-worker -s /run/dpbx/bus.sock -tcp 127.0.0.1:2323
//	dmodem-worker -s /run/dpbx/bus.sock -exec 'cat'
//
// It serves the application "modem". The argument of the route after "modem",
// if any, is the fastest modulation (+MS name: V34, V32B, V32, V22B,
// V22, V21, B103, B212). Without one, the worker answers with V.8 and
// V.34, and falls back to the slower modulations (automode).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/bus"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// options are the command line options.
type options struct {
	socket  string
	tcp     string
	command string
	verbose bool
}

// main reads the options and serves D-PBX until a signal stops it.
func main() {
	var o options
	flag.StringVar(&o.socket, "s", "dpbx-bus.sock", "the media bus socket of D-PBX")
	flag.StringVar(&o.tcp, "tcp", "", "send the data of each call to this TCP address")
	flag.StringVar(&o.command, "exec", "", "send the data of each call to this command (sh -c)")
	flag.BoolVar(&o.verbose, "v", false, "log the steps of each call")
	flag.Parse()
	if (o.tcp == "") == (o.command == "") {
		fmt.Fprintln(os.Stderr, "dmodem-worker: give one of -tcp and -exec")
		os.Exit(2)
	}
	level := slog.LevelInfo
	if o.verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for ctx.Err() == nil {
		if err := serve(ctx, &o, log); err != nil && ctx.Err() == nil {
			log.Warn("bus connection ended", "err", err)
		}
		// Connect again each second, as dmodem-dpbx does.
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// worker is one bus connection and its calls.
type worker struct {
	o   *options
	log *slog.Logger
	wmu sync.Mutex // one message at a time on w
	w   *bus.Writer

	mu    sync.Mutex
	calls map[uint32]chan []byte // the audio of each call
}

// send writes one message.
func (w *worker) send(m *bus.Message) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.w.Write(m)
}

// serve connects to the bus and runs until the connection ends.
func serve(ctx context.Context, o *options, log *slog.Logger) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", o.socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() { <-ctx.Done(); conn.Close() }()
	w := &worker{o: o, log: log, w: bus.NewWriter(conn), calls: map[uint32]chan []byte{}}
	if err := w.send(&bus.Message{Type: bus.THello, Role: bus.RoleWorker, Name: "dmodem-worker", Applications: "modem"}); err != nil {
		return err
	}
	log.Info("connected to D-PBX", "socket", o.socket)
	r := bus.NewReader(conn)
	defer w.closeAll()
	for {
		var m bus.Message
		if err := r.Read(&m); err != nil {
			return err
		}
		switch m.Type {
		case bus.TOpen:
			w.open(&m)
		case bus.TAudio:
			w.mu.Lock()
			ch := w.calls[m.Call]
			w.mu.Unlock()
			if ch != nil {
				// (The payload is valid until the next Read: copy it.)
				select {
				case ch <- append([]byte(nil), m.Payload...):
				default:
					log.Warn("call is slower than real time: frame dropped", "call", m.Call)
				}
			}
		case bus.TClose:
			w.end(m.Call)
		case bus.TPing:
			w.send(&bus.Message{Type: bus.TPong, Nonce: m.Nonce})
		}
	}
}

// open starts a call for an Open message.
func (w *worker) open(m *bus.Message) {
	if m.App != "modem" {
		w.send(&bus.Message{Type: bus.TClose, Call: m.Call, Cause: 79, Text: "unknown application " + m.App})
		return
	}
	law := g711.ULaw
	switch m.Codec {
	case bus.PCMA:
		law = g711.ALaw
	case bus.PCMU:
	default:
		w.send(&bus.Message{Type: bus.TClose, Call: m.Call, Cause: 65, Text: "codec not supported"})
		return
	}
	mod := pump.V34
	if name := strings.ToUpper(strings.TrimSpace(m.Args)); name != "" {
		ids := map[string]pump.ID{"V34": pump.V34, "V32B": pump.V32bis, "V32": pump.V32,
			"V22B": pump.V22bis, "V22": pump.V22, "V21": pump.V21, "B103": pump.Bell103, "B212": pump.Bell212A}
		if id, ok := ids[strings.Fields(name)[0]]; ok {
			mod = id
		}
	}
	ch := make(chan []byte, 50)
	w.mu.Lock()
	w.calls[m.Call] = ch
	w.mu.Unlock()
	go w.run(m.Call, law, mod, ch)
}

// end ends a call that D-PBX closed.
func (w *worker) end(id uint32) {
	w.mu.Lock()
	if ch := w.calls[id]; ch != nil {
		close(ch)
		delete(w.calls, id)
	}
	w.mu.Unlock()
}

// closeAll ends all calls when the connection ends.
func (w *worker) closeAll() {
	w.mu.Lock()
	for id, ch := range w.calls {
		close(ch)
		delete(w.calls, id)
	}
	w.mu.Unlock()
}

// run answers one call: a frame out for each frame in, the events to
// D-PBX, and the data to the server or program once connected.
func (w *worker) run(id uint32, law g711.Law, mod pump.ID, frames <-chan []byte) {
	log := w.log.With("call", id)
	var once sync.Once
	var peerMu sync.Mutex
	var peer io.ReadWriteCloser
	connected := make(chan struct{})
	m := dmodem.New(dmodem.Config{Law: law, Modulation: mod, Automode: true,
		OnEvent: func(e dmodem.Event) {
			w.send(&bus.Message{Type: bus.TEvent, Call: id, Kind: uint16(e.Kind), Text: e.Text})
			log.Debug("event", "kind", e.Kind, "text", e.Text)
			if e.Kind == dmodem.EvConnect {
				once.Do(func() { close(connected) })
			}
		},
		Log: func(f string, a ...any) { log.Debug(fmt.Sprintf(f, a...)) },
	})
	defer m.Close()
	m.Answer()

	// The data side starts when the modems connect.
	go func() {
		<-connected
		p, err := w.dial()
		if err != nil {
			log.Warn("data side", "err", err)
			m.Hangup()
			return
		}
		peerMu.Lock()
		peer = p
		peerMu.Unlock()
		go io.Copy(p, m)
		io.Copy(m, p)
		m.Hangup()
	}()

	out := make([]byte, 160)
	var seq uint16
	var ts uint32
	cause, reason := uint16(16), "ok"
	for in := range frames {
		if len(out) < len(in) {
			out = make([]byte, len(in))
		}
		m.ProcessG711(in, out[:len(in)])
		if err := w.send(&bus.Message{Type: bus.TAudio, Call: id, Seq: seq, Timestamp: ts, Payload: out[:len(in)]}); err != nil {
			break
		}
		seq++
		ts += uint32(len(in))
		if m.State() == dmodem.Idle {
			reason = "NO CARRIER"
			w.send(&bus.Message{Type: bus.TClose, Call: id, Cause: cause, Text: reason})
			w.end(id)
			break
		}
	}
	peerMu.Lock()
	if peer != nil {
		peer.Close()
	}
	peerMu.Unlock()
	log.Info("call ended", "reason", reason)
}

// dial opens the data side of a call: a TCP connection or a program.
func (w *worker) dial() (io.ReadWriteCloser, error) {
	if w.o.tcp != "" {
		return net.DialTimeout("tcp", w.o.tcp, 10*time.Second)
	}
	cmd := exec.Command("/bin/sh", "-c", w.o.command)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &program{cmd: cmd, in: stdin, out: stdout}, nil
}

// program is a running command as a ReadWriteCloser.
type program struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

// Read reads the output of the program.
func (p *program) Read(b []byte) (int, error) { return p.out.Read(b) }

// Write writes to the input of the program.
func (p *program) Write(b []byte) (int, error) { return p.in.Write(b) }

// Close closes the input of the program and stops it.
func (p *program) Close() error {
	p.in.Close()
	p.cmd.Process.Kill()
	err := p.cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return nil
	}
	return err
}
