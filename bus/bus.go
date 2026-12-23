// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package bus reads and writes the messages of the D-PBX media bus,
// version 1 (docs/media-bus.md of D-PBX). A Go modem worker uses it to
// serve D-PBX in its own process, and the interop tests use it to
// call the C++ worker dmodem-dpbx.
package bus

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Version is the protocol version.
const Version = 1

// MaxBody is the largest body that a reader accepts.
const MaxBody = 65536

// Type is a message type.
type Type uint8

// The message types.
const (
	THello Type = iota + 1
	TOpen
	TAudio
	TEvent
	TClose
	TPing
	TPong
)

// Roles in Hello.
const (
	RoleCore   = 1
	RoleWorker = 2
)

// Codecs in Open.
const (
	PCMU      = 1
	PCMA      = 2
	ClearMode = 3
)

// Modes in Open.
const (
	ModeVoice = 0
	ModeData  = 1
)

// Event kinds.
const (
	EvProgress   = 1
	EvConnect    = 2
	EvDisconnect = 3
	EvStats      = 4
)

// ErrBadMessage tells that a message is incorrect. The connection must
// close.
var ErrBadMessage = errors.New("bus: incorrect message")

// Message is one message. Only the fields of its type are used.
type Message struct {
	Type Type
	Call uint32

	// Hello
	Role         uint8
	Name         string
	Applications string

	// Open
	Codec      uint8
	SampleRate uint32
	PacketTime uint32 // microseconds
	Mode       uint8
	App, Args  string
	Caller     string
	CallerName string
	Dialled    string

	// Audio
	Seq       uint16
	Timestamp uint32
	Payload   []byte

	// Event
	Kind uint16
	Text string // also the reason of Close

	// Close
	Cause uint16

	// Ping and Pong
	Nonce uint64
}

// Writer writes messages. It is not safe for use by more than one
// goroutine at a time.
type Writer struct {
	w   *bufio.Writer
	buf []byte
}

// NewWriter makes a Writer on w.
func NewWriter(w io.Writer) *Writer { return &Writer{w: bufio.NewWriter(w)} }

// putString appends a string with its 2-byte length.
func putString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

// Write writes one message and flushes it.
func (w *Writer) Write(m *Message) error {
	b := w.buf[:0]
	b = append(b, Version, byte(m.Type), 0, 0)
	b = binary.BigEndian.AppendUint32(b, m.Call)
	b = append(b, 0, 0, 0, 0) // the body length, set below
	switch m.Type {
	case THello:
		b = append(b, m.Role, 0, 0, 0, 0)
		b = putString(b, m.Name)
		b = putString(b, m.Applications)
	case TOpen:
		b = append(b, m.Codec)
		b = binary.BigEndian.AppendUint32(b, m.SampleRate)
		b = binary.BigEndian.AppendUint32(b, m.PacketTime)
		b = append(b, m.Mode)
		for _, s := range []string{m.App, m.Args, m.Caller, m.CallerName, m.Dialled} {
			b = putString(b, s)
		}
	case TAudio:
		b = binary.BigEndian.AppendUint16(b, m.Seq)
		b = binary.BigEndian.AppendUint32(b, m.Timestamp)
		b = append(b, m.Payload...)
	case TEvent:
		b = binary.BigEndian.AppendUint16(b, m.Kind)
		b = putString(b, m.Text)
	case TClose:
		b = binary.BigEndian.AppendUint16(b, m.Cause)
		b = putString(b, m.Text)
	case TPing, TPong:
		b = binary.BigEndian.AppendUint64(b, m.Nonce)
	default:
		return fmt.Errorf("bus: cannot write type %d", m.Type)
	}
	if len(b)-12 > MaxBody {
		return fmt.Errorf("bus: body of %d bytes is too long", len(b)-12)
	}
	binary.BigEndian.PutUint32(b[8:12], uint32(len(b)-12))
	w.buf = b
	if _, err := w.w.Write(b); err != nil {
		return err
	}
	return w.w.Flush()
}

// Reader reads messages.
type Reader struct {
	r    *bufio.Reader
	body []byte
}

// NewReader makes a Reader on r.
func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReader(r)} }

// body is a cursor on a message body.
type body struct {
	b   []byte
	bad bool
}

// u8 reads one byte.
func (c *body) u8() uint8 {
	if len(c.b) < 1 {
		c.bad = true
		return 0
	}
	v := c.b[0]
	c.b = c.b[1:]
	return v
}

// u16 reads a 2-byte integer.
func (c *body) u16() uint16 {
	if len(c.b) < 2 {
		c.bad = true
		return 0
	}
	v := binary.BigEndian.Uint16(c.b)
	c.b = c.b[2:]
	return v
}

// u32 reads a 4-byte integer.
func (c *body) u32() uint32 {
	if len(c.b) < 4 {
		c.bad = true
		return 0
	}
	v := binary.BigEndian.Uint32(c.b)
	c.b = c.b[4:]
	return v
}

// u64 reads an 8-byte integer.
func (c *body) u64() uint64 {
	if len(c.b) < 8 {
		c.bad = true
		return 0
	}
	v := binary.BigEndian.Uint64(c.b)
	c.b = c.b[8:]
	return v
}

// str reads a string.
func (c *body) str() string {
	n := int(c.u16())
	if len(c.b) < n {
		c.bad = true
		return ""
	}
	s := string(c.b[:n])
	c.b = c.b[n:]
	return s
}

// optStr reads a string that a later version added: empty if the body
// ends before it.
func (c *body) optStr() string {
	if len(c.b) == 0 {
		return ""
	}
	return c.str()
}

// Read reads the next message into m. The Payload of an Audio message
// is valid only until the next Read.
func (r *Reader) Read(m *Message) error {
	var h [12]byte
	if _, err := io.ReadFull(r.r, h[:]); err != nil {
		return err
	}
	if h[0] != Version {
		return fmt.Errorf("%w: version %d", ErrBadMessage, h[0])
	}
	n := binary.BigEndian.Uint32(h[8:12])
	if n > MaxBody {
		return fmt.Errorf("%w: body of %d bytes", ErrBadMessage, n)
	}
	if cap(r.body) < int(n) {
		r.body = make([]byte, n)
	}
	r.body = r.body[:n]
	if _, err := io.ReadFull(r.r, r.body); err != nil {
		return err
	}
	*m = Message{Type: Type(h[1]), Call: binary.BigEndian.Uint32(h[4:8])}
	c := body{b: r.body}
	switch m.Type {
	case THello:
		m.Role = c.u8()
		c.u32()
		m.Name = c.str()
		m.Applications = c.optStr()
	case TOpen:
		m.Codec = c.u8()
		m.SampleRate = c.u32()
		m.PacketTime = c.u32()
		m.Mode = c.u8()
		m.App = c.str()
		m.Args = c.str()
		m.Caller = c.optStr()
		m.CallerName = c.optStr()
		m.Dialled = c.optStr()
	case TAudio:
		m.Seq = c.u16()
		m.Timestamp = c.u32()
		m.Payload = c.b
	case TEvent:
		m.Kind = c.u16()
		m.Text = c.str()
	case TClose:
		m.Cause = c.u16()
		m.Text = c.str()
	case TPing, TPong:
		m.Nonce = c.u64()
	}
	if c.bad {
		return fmt.Errorf("%w: type %d is too short", ErrBadMessage, m.Type)
	}
	return nil
}
