// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go/async"
	"github.com/D-Modem/dmodem-go/bus"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestWorkerCall acts as the D-PBX core: the worker connects, answers a
// call from a Go pump, and its program (cat) sends back the data. The
// worker's default (V.8 and V.34, with automode) must connect with a
// V.34 caller and with a V.22bis caller.
func TestWorkerCall(t *testing.T) {
	for _, tc := range []struct {
		id      pump.ID
		connect string
	}{
		{pump.V34, "CONNECT 33600 V34 NONE NONE"},
		{pump.V22bis, "CONNECT 2400 V22bis NONE NONE"},
	} {
		t.Run(tc.id.String(), func(t *testing.T) { workerCall(t, tc.id, tc.connect) })
	}
}

// workerCall runs one call through the worker.
//
// Parameters: t is the test; id is the modulation of the Go caller;
// want is the CONNECT event that the worker must send.
func workerCall(t *testing.T, id pump.ID, want string) {
	sock := filepath.Join(t.TempDir(), "bus.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serve(ctx, &options{socket: sock, command: "cat"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r, w := bus.NewReader(conn), bus.NewWriter(conn)
	var m bus.Message
	if err := r.Read(&m); err != nil || m.Type != bus.THello || m.Applications != "modem fax faxsend" {
		t.Fatalf("Hello: %v %+v", err, m)
	}
	w.Write(&bus.Message{Type: bus.THello, Role: bus.RoleCore, Name: "test"})
	w.Write(&bus.Message{Type: bus.TOpen, Call: 9, Codec: bus.PCMA, SampleRate: 8000, PacketTime: 20000, Mode: bus.ModeData, App: "modem"})

	var tx async.Tx
	var got []byte
	rx := async.Rx{Deliver: func(b byte) { got = append(got, b) }}
	p, err := pump.New(pump.Config{ID: id, Caller: true, Source: &tx, Sink: &rx})
	if err != nil {
		t.Fatal(err)
	}
	in, out, oct := make([]int16, 160), make([]int16, 160), make([]byte, 160)
	msg := []byte("through the Go worker and back")
	connect, connectAt := "", 0
	for f := 0; f < 1500 && !bytes.Contains(got, msg); f++ {
		p.Process(in, out)
		// The Go pump has no V.42: the worker's link tries it for
		// 750 ms, then goes on with plain characters and CONNECT.
		if connect != "" && connectAt == 0 {
			connectAt = f
		} else if connectAt != 0 && f == connectAt+15 {
			tx.Write(msg)
		}
		g711.Encode(g711.ALaw, oct, out)
		w.Write(&bus.Message{Type: bus.TAudio, Call: 9, Seq: uint16(f), Payload: oct})
		for {
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			if err := r.Read(&m); err != nil {
				t.Fatal(err)
			}
			if m.Type == bus.TEvent && m.Kind == bus.EvConnect {
				connect = m.Text
			}
			if m.Type == bus.TClose {
				t.Fatalf("close: %s", m.Text)
			}
			if m.Type == bus.TAudio {
				g711.Decode(g711.ALaw, in, m.Payload)
				break
			}
		}
	}
	if connect != want {
		t.Errorf("CONNECT event %q", connect)
	}
	if !bytes.Contains(got, msg) {
		t.Errorf("echo %q", got)
	}
}

// TestWorkerFax acts as the D-PBX core with two calls on the worker: a
// "faxsend" call that sends a TIFF file, and a "fax" call that receives,
// with the audio of each to the other. Both send a Statistics event with
// result=NO_ERROR and Close with "FAX", and the received file has the
// page.
func TestWorkerFax(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "bus.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := &options{socket: sock, faxDir: filepath.Join(dir, "rx"), ident: "+1 555 0100", header: "ACME"}
	go serve(ctx, o, slog.New(slog.NewTextHandler(io.Discard, nil)))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r, w := bus.NewReader(conn), bus.NewWriter(conn)
	var m bus.Message
	if err := r.Read(&m); err != nil || m.Type != bus.THello || m.Applications != "fax faxsend" {
		t.Fatalf("Hello: %v %+v", err, m)
	}
	send, _ := filepath.Abs("../../fax/tiff/testdata/page-g4.tif")
	w.Write(&bus.Message{Type: bus.THello, Role: bus.RoleCore, Name: "test"})
	w.Write(&bus.Message{Type: bus.TOpen, Call: 1, Codec: bus.PCMU, App: "faxsend", Args: send})
	w.Write(&bus.Message{Type: bus.TOpen, Call: 2, Codec: bus.PCMU, App: "fax", Caller: "+1 555 0100"})
	silence := bytes.Repeat([]byte{0xff}, 160)
	w.Write(&bus.Message{Type: bus.TAudio, Call: 1, Payload: silence})
	w.Write(&bus.Message{Type: bus.TAudio, Call: 2, Payload: silence})
	stats, closed := map[uint32]string{}, map[uint32]string{}
	for len(closed) < 2 {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if err := r.Read(&m); err != nil {
			t.Fatal(err)
		}
		switch {
		case m.Type == bus.TAudio && closed[3-m.Call] == "":
			// each call's audio to the other
			w.Write(&bus.Message{Type: bus.TAudio, Call: 3 - m.Call, Payload: append([]byte(nil), m.Payload...)})
		case m.Type == bus.TAudio:
			// (the other call is over: silence)
			w.Write(&bus.Message{Type: bus.TAudio, Call: m.Call, Payload: silence})
		case m.Type == bus.TEvent && m.Kind == bus.EvStats:
			stats[m.Call] = m.Text
		case m.Type == bus.TClose:
			closed[m.Call] = m.Text
			// (the frame that the other call waits for may have gone to
			// this one: one of silence)
			w.Write(&bus.Message{Type: bus.TAudio, Call: 3 - m.Call, Payload: silence})
		}
	}
	for id, want := range map[uint32]string{1: "fax=1 send=1 result=NO_ERROR pages=1 ", 2: "fax=1 result=NO_ERROR pages=1 "} {
		if !strings.HasPrefix(stats[id], want) || closed[id] != "FAX" {
			t.Errorf("call %d: stats %q, close %q", id, stats[id], closed[id])
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "rx", "*-+15550100-call2.tif"))
	if len(files) != 1 || !strings.Contains(stats[2], "file="+files[0]) {
		t.Errorf("received files %q, stats %q", files, stats[2])
	}
}

// TestFaxFileName checks the name of a received fax and the values of a
// Statistics event.
func TestFaxFileName(t *testing.T) {
	when := time.Date(2026, 12, 25, 14, 30, 5, 0, time.Local)
	if got := faxFileName("rx", "+1 (555) 0100", 7, when); got != "rx/20261225-143005-+15550100-call7.tif" {
		t.Errorf("name %q", got)
	}
	if got := faxFileName("rx", "", 7, when); got != "rx/20261225-143005-unknown-call7.tif" {
		t.Errorf("name %q", got)
	}
	if statsValue("") != "-" || statsValue("a b\tc") != "a_b_c" {
		t.Error("stats values")
	}
}
