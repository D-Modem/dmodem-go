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
//
// It also serves the applications "fax" and "faxsend", as dmodem-dpbx
// does. "fax" answers as a fax machine and receives into a new TIFF
// file in the -faxdir folder. "faxsend" sends the TIFF file that its
// argument names (several with & between them) on a call that D-PBX
// made. Each phase of the fax goes to D-PBX as a Progress event, and
// the result as a Statistics event.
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
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/bus"
	"github.com/D-Modem/dmodem-go/country"
	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// options are the command line options.
type options struct {
	socket  string
	tcp     string
	command string
	verbose bool
	// The fax settings: the folder of the received faxes, our number,
	// the text of the header line, the fastest rate, and no ECM.
	faxDir, ident, header string
	maxBps                int
	noECM                 bool
	// country is the country of the modems (call progress and the
	// national rules).
	country country.Country
}

// apps returns the applications that the worker serves: "modem" needs
// a data side (-tcp or -exec).
func (o *options) apps() string {
	if o.tcp == "" && o.command == "" {
		return "fax faxsend"
	}
	return "modem fax faxsend"
}

// main reads the options and serves D-PBX until a signal stops it.
func main() {
	var o options
	flag.StringVar(&o.socket, "s", "dpbx-bus.sock", "the media bus socket of D-PBX")
	flag.StringVar(&o.tcp, "tcp", "", "send the data of each call to this TCP address")
	flag.StringVar(&o.command, "exec", "", "send the data of each call to this command (sh -c)")
	flag.BoolVar(&o.verbose, "v", false, "log the steps of each call")
	flag.StringVar(&o.faxDir, "faxdir", "fax", "the folder of the received faxes")
	flag.StringVar(&o.ident, "ident", "", "our fax number (TSI or CSI), 20 characters")
	flag.StringVar(&o.header, "header", "", "the text of the header line of the sent pages (none: no header line)")
	flag.IntVar(&o.maxBps, "maxbps", 14400, "the fastest fax rate")
	flag.BoolVar(&o.noECM, "noecm", false, "fax without error correction mode")
	cname := flag.String("c", "USA", "the country of the modems (a name of +GCI=? or of the ITU's tones)")
	flag.Parse()
	c, ok := country.ByName(*cname)
	if !ok {
		fmt.Fprintf(os.Stderr, "dmodem-worker: no country %q\n", *cname)
		os.Exit(2)
	}
	o.country = c
	if o.tcp != "" && o.command != "" {
		fmt.Fprintln(os.Stderr, "dmodem-worker: give at most one of -tcp and -exec")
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
	if err := w.send(&bus.Message{Type: bus.THello, Role: bus.RoleWorker, Name: "dmodem-worker", Applications: o.apps()}); err != nil {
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
	if !slices.Contains(strings.Fields(w.o.apps()), m.App) {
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
	ch := make(chan []byte, 50)
	w.mu.Lock()
	w.calls[m.Call] = ch
	w.mu.Unlock()
	switch m.App {
	case "fax", "faxsend":
		go w.runFax(m, law, ch)
	default:
		mod := pump.V34
		if name := strings.ToUpper(strings.TrimSpace(m.Args)); name != "" {
			if id, ok := pump.ByName(strings.Fields(name)[0]); ok {
				mod = id
			}
		}
		go w.run(m.Call, law, mod, ch)
	}
}

// audio runs a call on its frames: a frame out for each frame in, until
// step tells that the call is over, D-PBX closes it, or the bus fails.
//
// Parameters:
//   - id: the call.
//   - frames: the frames from D-PBX.
//   - step: makes the frame out of the frame in, and tells whether the
//     call is over.
//
// Returns true when step ended the call.
func (w *worker) audio(id uint32, frames <-chan []byte, step func(in, out []byte) bool) bool {
	out := make([]byte, 160)
	var seq uint16
	var ts uint32
	for in := range frames {
		if len(out) < len(in) {
			out = make([]byte, len(in))
		}
		done := step(in, out[:len(in)])
		if err := w.send(&bus.Message{Type: bus.TAudio, Call: id, Seq: seq, Timestamp: ts, Payload: out[:len(in)]}); err != nil {
			return false
		}
		seq++
		ts += uint32(len(in))
		if done {
			return true
		}
	}
	return false
}

// endCall tells D-PBX that a call is over: the Disconnect event, then
// Close.
//
// Parameters:
//   - id: the call.
//   - status: the reason.
func (w *worker) endCall(id uint32, status string) {
	w.send(&bus.Message{Type: bus.TEvent, Call: id, Kind: bus.EvDisconnect, Text: status})
	w.send(&bus.Message{Type: bus.TClose, Call: id, Cause: 16, Text: status})
	w.end(id)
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
	m.SetCountry(w.o.country)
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

	reason := "ok"
	if w.audio(id, frames, func(in, out []byte) bool {
		m.ProcessG711(in, out)
		return m.State() == dmodem.Idle
	}) {
		reason = "NO CARRIER"
		w.send(&bus.Message{Type: bus.TClose, Call: id, Cause: 16, Text: reason})
		w.end(id)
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

// faxFileName returns where a received fax goes:
// <dir>/<date>-<time>-<caller>-call<id>.tif, as the PBX modules name it
// ("unknown" when there is no caller ID).
//
// Parameters:
//   - dir: the folder of the received faxes.
//   - caller: the caller ID.
//   - id: the call.
//   - now: the time of the call.
func faxFileName(dir, caller string, id uint32, now time.Time) string {
	var b strings.Builder
	for _, c := range caller {
		if b.Len() < 31 && (c == '+' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			b.WriteRune(c)
		}
	}
	who := b.String()
	if who == "" {
		who = "unknown"
	}
	return filepath.Join(dir, now.Format("20060102-150405")+"-"+who+"-call"+strconv.FormatUint(uint64(id), 10)+".tif")
}

// statsValue returns a value of a Statistics event: no space and no
// control character (each becomes '_'), and "-" for an empty value.
//
// Parameters:
//   - v: the value.
func statsValue(v string) string {
	if v == "" {
		return "-"
	}
	return strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7f {
			return '_'
		}
		return r
	}, v)
}

// runFax runs a fax machine on a call: "fax" receives into a new file of
// the fax folder, and "faxsend" sends the files of its argument (the
// names with & between them). Each phase goes to D-PBX as a Progress
// event, and the result as a Statistics event:
// fax=1 [send=1] result=<code> pages= rate= resolution= ecm= remote= file=.
//
// Parameters:
//   - m: the Open message of the call.
//   - law: the law of the audio.
//   - frames: the audio from D-PBX.
func (w *worker) runFax(m *bus.Message, law g711.Law, frames <-chan []byte) {
	id, log := m.Call, w.log.With("call", m.Call)
	cfg := fax.FileConfig{Ident: w.o.ident, MaxBps: w.o.maxBps, NoECM: w.o.noECM, Law: law,
		Log: func(f string, a ...any) { log.Debug(fmt.Sprintf(f, a...)) }}
	what, file := "fax=1", ""
	if m.App == "faxsend" {
		what, cfg.Sending, cfg.Header = "fax=1 send=1", true, w.o.header
		if f := strings.Fields(m.Args); len(f) > 0 {
			file = f[0]
			cfg.Files = strings.FieldsFunc(file, func(r rune) bool { return r == '&' })
		}
		if len(cfg.Files) == 0 {
			w.send(&bus.Message{Type: bus.TClose, Call: id, Cause: 47, Text: "no file to send"})
			w.end(id)
			return
		}
	} else {
		os.MkdirAll(w.o.faxDir, 0o755)
		file = faxFileName(w.o.faxDir, m.Caller, id, time.Now())
		cfg.File = file
	}
	f, err := fax.NewFileFax(cfg)
	if err != nil {
		log.Warn("cannot use the fax file", "file", file, "err", err)
		w.send(&bus.Message{Type: bus.TEvent, Call: id, Kind: bus.EvStats, Text: what + " result=FILE file=" + statsValue(file)})
		w.endCall(id, "FAX FILE")
		return
	}
	log.Info("fax", "app", m.App, "file", file)
	phase := ""
	ended := w.audio(id, frames, func(in, out []byte) bool {
		f.ProcessG711(in, out)
		st := f.Status()
		// the phases for the log of D-PBX
		if st.Phase != "" && st.Phase != phase {
			phase = st.Phase
			w.send(&bus.Message{Type: bus.TEvent, Call: id, Kind: bus.EvProgress, Text: "FAX " + phase})
		}
		return st.Done
	})
	if !ended {
		f.Hangup()
	}
	// (the received file is closed with it)
	if err := f.Close(); err != nil {
		log.Warn("fax file", "err", err)
	}
	st := f.Status()
	res := "standard"
	if st.Fine {
		res = "fine"
	}
	ecm := "no"
	if st.ECM {
		ecm = "yes"
	}
	w.send(&bus.Message{Type: bus.TEvent, Call: id, Kind: bus.EvStats, Text: fmt.Sprintf("%s result=%s pages=%d rate=%d resolution=%s ecm=%s remote=%s file=%s",
		what, st.Error, st.Pages, st.Bps, res, ecm, statsValue(st.RemoteIdent), statsValue(file))})
	log.Info("fax ended", "result", st.Error, "pages", st.Pages, "rate", st.Bps, "remote", st.RemoteIdent)
	status := "FAX"
	if st.Error != "NO_ERROR" {
		status = "FAX " + st.Error
	}
	w.endCall(id, status)
}
