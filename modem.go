// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package dmodem is a softmodem in pure Go: the Go port of D-Modem.
//
// A Modem serves one telephone line. The host gives it the received
// line samples, 20 ms at a time, and sends the samples that it gives
// back. The host connects the data side (the DTE) with Write and Read.
// In command mode the DTE side takes AT commands (package at); online,
// it carries the data of the call.
//
// For a PBX the host calls Answer or Dial itself and needs no AT
// commands.
package dmodem

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/D-Modem/dmodem-go/async"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/pump"
)

// State is the state of the line.
type State int

// The states.
const (
	Idle       State = iota // on hook, command mode
	Connecting              // the handshake runs
	Online                  // data mode
)

// EventKind is the kind of an Event.
type EventKind int

// The event kinds. They match the event kinds of the D-PBX media bus.
const (
	EvProgress   EventKind = 1 // a step of the handshake, for the log
	EvConnect    EventKind = 2 // the modems are connected
	EvDisconnect EventKind = 3 // the call is over
	EvStats      EventKind = 4 // statistics: key=value pairs
)

// Event is a change of the call for the host.
type Event struct {
	Kind EventKind
	// Text is the CONNECT line, the reason of a disconnect, or the
	// statistics.
	Text string
	// Rate is the receive rate in bit/s of a Connect.
	Rate int
	// Modulation is the modulation of a Connect.
	Modulation pump.ID
}

// Config is the configuration of a Modem.
type Config struct {
	// Law is the G.711 law of ProcessG711. 0 means mu-law.
	Law g711.Law
	// Modulation is the fastest modulation to use. 0 means V.22bis.
	// An answerer that starts with V.22bis falls back to V.21 and
	// Bell 103 (automode).
	Modulation pump.ID
	// OnEvent, when not nil, gets each event. It is called from
	// Process: it must not block.
	OnEvent func(Event)
	// OnData, when not nil, gets the received data in place of Read.
	// It is called from Process: it must not block, and it must copy
	// the bytes that it keeps.
	OnData func(b []byte)
	// Log, when not nil, gets the debug lines of the modem.
	Log func(format string, args ...any)
}

// ErrClosed tells that the modem is closed.
var ErrClosed = errors.New("dmodem: closed")

// Modem is one softmodem. Process runs on one goroutine; Write, Read
// and the call control can run on others.
type Modem struct {
	cfg Config

	mu      sync.Mutex
	cond    *sync.Cond // signals data for Read and the end of a call
	state   State
	pump    pump.Pump
	cur     pump.ID // the modulation of pump
	clock   int64   // samples given to Process, for the guard times
	rt      pump.Runtime
	caller  bool
	pending func() // a call control step for the next Process
	tx      async.Tx
	rx      async.Rx
	rxBuf   []byte // received data not read yet
	closed  bool
	lin     [2][]int16 // the linear buffers of ProcessG711
	S       Registers
}

// Registers are the S-registers that the phase 1 modem uses.
type Registers struct {
	WaitCarrier int // S7: the time limit of the handshake in seconds
	CarrierLoss int // S10: the carrier loss that ends a call in tenths of a second
}

// New makes a Modem in the Idle state.
func New(cfg Config) *Modem {
	if cfg.Modulation == 0 {
		cfg.Modulation = pump.V22bis
	}
	if cfg.Law == 0 {
		cfg.Law = g711.ULaw
	}
	m := &Modem{cfg: cfg, S: Registers{WaitCarrier: 50, CarrierLoss: 14}}
	m.cond = sync.NewCond(&m.mu)
	m.rx.Deliver = func(b byte) { m.rxBuf = append(m.rxBuf, b) }
	return m
}

// logf writes one debug line.
func (m *Modem) logf(format string, args ...any) {
	if m.cfg.Log != nil {
		m.cfg.Log(format, args...)
	}
}

// State returns the state of the line.
func (m *Modem) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// SetModulation sets the fastest modulation of the next call.
func (m *Modem) SetModulation(id pump.ID) {
	m.mu.Lock()
	m.cfg.Modulation = id
	m.mu.Unlock()
}

// Answer starts the answering handshake at the next Process.
func (m *Modem) Answer() { m.start(false) }

// Dial starts the calling handshake at the next Process. The host makes
// the call itself (for example with SIP); the modem starts as soon as
// the call is up.
func (m *Modem) Dial() { m.start(true) }

// start makes the first pump of a call.
func (m *Modem) start(caller bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.caller = caller
	m.rt = pump.Runtime{}
	m.rxBuf = m.rxBuf[:0]
	m.rx = async.Rx{Deliver: m.rx.Deliver}
	m.state = Connecting
	m.newPump(m.cfg.Modulation)
}

// newPump makes the pump id for the call. The lock is held.
func (m *Modem) newPump(id pump.ID) {
	p, err := pump.New(pump.Config{
		ID: id, Caller: m.caller, Timeout: m.S.WaitCarrier, CarrierLoss: m.S.CarrierLoss,
		Source: &m.tx, Sink: &m.rx, Runtime: &m.rt, Log: m.cfg.Log,
	})
	if err != nil {
		m.logf("dmodem: %v", err)
		m.endCall("NO CARRIER")
		return
	}
	m.pump = p
	m.cur = id
}

// Clock returns the number of samples given to Process so far. At 8000
// samples a second it is the time of the line.
func (m *Modem) Clock() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clock
}

// Hangup ends the call.
func (m *Modem) Hangup() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pump != nil {
		m.pump.Hangup()
	}
	if m.state != Idle {
		m.endCall("HANGUP")
	}
}

// endCall goes to Idle and reports the end. The lock is held.
func (m *Modem) endCall(reason string) {
	m.pump = nil
	m.state = Idle
	m.event(Event{Kind: EvDisconnect, Text: reason})
	m.cond.Broadcast()
}

// event gives an event to the host.
func (m *Modem) event(e Event) {
	if m.cfg.OnEvent != nil {
		m.cfg.OnEvent(e)
	}
}

// Process takes one block of received samples and writes the samples to
// send into out. The slices have the same length; 160 samples (20 ms)
// is the usual size.
func (m *Modem) Process(in, out []int16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clock += int64(len(in))
	if m.pump == nil {
		clear(out)
		return
	}
	nBefore := len(m.rxBuf)
	switch st := m.pump.Process(in, out); st {
	case pump.Connect:
		m.state = Online
		tx, rx := m.pump.Rates()
		text := fmt.Sprintf("CONNECT %d", rx)
		if tx != rx {
			text = fmt.Sprintf("CONNECT %d/%d", rx, tx)
		}
		m.event(Event{Kind: EvConnect, Text: text + " " + m.pump.Name(), Rate: rx, Modulation: m.cur})
	case pump.ChangeDP:
		next := m.rt.Requested
		m.logf("dmodem: %s hands over to %v", m.pump.Name(), next)
		m.event(Event{Kind: EvProgress, Text: "fallback to " + next.String()})
		m.newPump(next)
	case pump.Error:
		m.endCall("NO CARRIER")
	case pump.Fax:
		m.endCall("FAX")
	}
	if len(m.rxBuf) != nBefore {
		if m.cfg.OnData != nil {
			m.cfg.OnData(m.rxBuf)
			m.rxBuf = m.rxBuf[:0]
		} else {
			m.cond.Broadcast()
		}
	}
}

// ProcessG711 is Process for G.711 octets in the law of the
// configuration.
func (m *Modem) ProcessG711(in, out []byte) {
	n := len(in)
	if cap(m.lin[0]) < n {
		m.lin[0], m.lin[1] = make([]int16, n), make([]int16, n)
	}
	li, lo := m.lin[0][:n], m.lin[1][:n]
	g711.Decode(m.cfg.Law, li, in)
	m.Process(li, lo)
	g711.Encode(m.cfg.Law, out, lo)
}

// Write sends data to the remote modem. Before the connection, the
// data waits until the modems are connected.
func (m *Modem) Write(p []byte) (int, error) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return 0, ErrClosed
	}
	return m.tx.Write(p)
}

// Read reads data from the remote modem. It blocks until data comes,
// the call ends (io.EOF) or the modem is closed. When no call runs, it
// returns io.EOF at once.
func (m *Modem) Read(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for len(m.rxBuf) == 0 {
		if m.closed {
			return 0, ErrClosed
		}
		if m.state == Idle && m.pump == nil {
			return 0, io.EOF
		}
		m.cond.Wait()
	}
	n := copy(p, m.rxBuf)
	m.rxBuf = m.rxBuf[:copy(m.rxBuf, m.rxBuf[n:])]
	return n, nil
}

// Close ends the call and makes Read and Write fail.
func (m *Modem) Close() error {
	m.Hangup()
	m.mu.Lock()
	m.closed = true
	m.cond.Broadcast()
	m.mu.Unlock()
	return nil
}
