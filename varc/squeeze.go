// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"encoding/binary"

	"github.com/D-Modem/dmodem-go/link/compress"
)

// The compression of V.ARC's stream and the SQUEEZE frames that agree on
// it (6.7, 12), as varc_squeeze.cpp: LZ, V.44 or V.42bis, the best that
// both ends have, from an octet of the stream that both ends know.

// The methods of compression, a bit each.
const (
	ZV42bis byte = 1
	ZV44    byte = 2
	ZLZ     byte = 4
	ZAll         = ZV42bis | ZV44 | ZLZ
	// SqueezeBody is the octets of a SQUEEZE body.
	SqueezeBody = 19
)

// The parameters of V.ARC's V.42bis and V.44 (varcz.cpp).
const (
	zV42bisN2, zV42bisN7   = 2048, 250
	zV44N2, zV44N7, zV44N8 = 2048, 255, 3 * 2048
	squeezeVersion         = 1
	squeezeNowhere         = ^uint64(0)
	squeezeAskS            = 30   // the far end is asked for so long at most
	squeezeEveryS          = 0.25 // the time between two asks
	squeezeSoonestS        = 0.1  // the least time between two frames
)

// SqueezeName returns the name of method m.
func SqueezeName(m byte) string {
	switch m {
	case ZLZ:
		return "LZ"
	case ZV44:
		return "V.44"
	case ZV42bis:
		return "V.42bis"
	}
	return "none"
}

// ZCoder is one direction's coder: an encoder or a decoder of one
// method.
type ZCoder interface {
	// Run takes octets in and appends what comes out to out. An
	// encoder gives all that the far end needs to read them. It
	// returns false if a decoder found an error.
	Run(out, in []byte) ([]byte, bool)
}

// lzOut is LZ's encoder as a ZCoder.
type lzOut struct{ e *LZEncoder }

// Run codes the octets in (see ZCoder).
func (c lzOut) Run(out, in []byte) ([]byte, bool) { return c.e.Encode(out, in), true }

// lzIn is LZ's decoder as a ZCoder.
type lzIn struct{ d *LZDecoder }

// Run decodes the octets in (see ZCoder).
func (c lzIn) Run(out, in []byte) ([]byte, bool) { return c.d.Decode(out, in) }

// linkCoder is a coder of the link layer (V.42bis, V.44) as a ZCoder.
type linkCoder struct {
	c interface {
		compress.Coder
		HasOut() bool
	}
	encoder bool
	buf     [256]byte
}

// drain appends all the output of the coder to out.
func (l *linkCoder) drain(out []byte) []byte {
	for l.c.HasOut() {
		n := l.c.Out(l.buf[:])
		if n <= 0 {
			break
		}
		out = append(out, l.buf[:n]...)
	}
	return out
}

// Run takes the octets in one at a time; an encoder flushes at the end
// (see ZCoder).
func (l *linkCoder) Run(out, in []byte) ([]byte, bool) {
	for _, o := range in {
		if l.encoder {
			l.c.Encode(o)
		} else if l.c.Decode(o) < 0 {
			return out, false
		}
		out = l.drain(out)
	}
	if l.encoder {
		l.c.FlushEncoder()
		out = l.drain(out)
	}
	return out, true
}

// NewZCoder returns a coder of method m, an encoder or a decoder; nil
// if there is none.
//
//   - m: ZLZ, ZV44 or ZV42bis.
//   - encoder: an encoder, else a decoder.
func NewZCoder(m byte, encoder bool) ZCoder {
	switch m {
	case ZLZ:
		if encoder {
			return lzOut{NewLZEncoder()}
		}
		return lzIn{NewLZDecoder()}
	case ZV42bis:
		v := &compress.V42bis{}
		if !v.Init(zV42bisN2, zV42bisN7) {
			return nil
		}
		return &linkCoder{c: v, encoder: encoder}
	case ZV44:
		v := &compress.V44{}
		if !v.Init(zV44N2, zV44N7, zV44N8) || !v.Config(zV44N2, zV44N7, zV44N8) {
			return nil
		}
		return &linkCoder{c: v, encoder: encoder}
	}
	return nil
}

// bestZ returns the best of the methods in can.
func bestZ(can byte) byte {
	for _, m := range []byte{ZLZ, ZV44, ZV42bis} {
		if can&m != 0 {
			return m
		}
	}
	return 0
}

// Squeeze is one end's compression: the stream out, the stream in, and
// the SQUEEZE frames between the two ends. It is a Squeezer.
type Squeeze struct {
	// The octets before and after, each way, since compression began.
	PlainOut, CodedOut, PlainIn, CodedIn uint64

	can      byte
	heardCan bool
	// out: the octets given to the line, the method and its first
	// octet, the far end knows it
	put     uint64
	hasMine bool
	mine    byte
	mineAt  uint64
	agreed  bool
	held    []byte
	coder   ZCoder
	// in
	got       uint64
	hasTheirs bool
	theirs    byte
	theirsAt  uint64
	uncoder   ZCoder
	broken    bool
	// the frame
	owed, said bool
	saidAt     uint64
}

var _ Squeezer = (*Squeeze)(nil)

// Offer sets the methods of the end (Z*). With can 0 the end sends no
// SQUEEZE and ignores those that arrive. Once a method is in use the
// offer stays.
func (s *Squeeze) Offer(can byte) {
	if s.hasMine || s.hasTheirs {
		return
	}
	s.can = can & ZAll
}

// MethodOut returns the method in use out, 0 for none.
func (s *Squeeze) MethodOut() byte {
	if s.hasMine && s.agreed {
		return s.mine
	}
	return 0
}

// MethodIn returns the method in use in, 0 for none.
func (s *Squeeze) MethodIn() byte {
	if s.hasTheirs {
		return s.theirs
	}
	return 0
}

// Broken tells that the far end's stream cannot be read.
func (s *Squeeze) Broken() bool { return s.broken }

// Held returns the octets that wait for the far end (see Squeezer).
func (s *Squeeze) Held() int { return len(s.held) }

// Write returns what the line carries for the octets in: nothing while
// they wait for the far end (see Squeezer).
func (s *Squeeze) Write(in []byte) []byte {
	switch {
	case !s.hasMine:
		s.put += uint64(len(in))
		return in
	case !s.agreed:
		s.held = append(s.held, in...)
		return nil
	}
	return s.code(nil, in)
}

// code appends the octets in, through this end's coder, to out.
func (s *Squeeze) code(out, in []byte) []byte {
	before := len(out)
	if s.coder != nil && len(in) > 0 {
		out, _ = s.coder.Run(out, in)
	}
	made := uint64(len(out) - before)
	s.PlainOut += uint64(len(in))
	s.CodedOut += made
	s.put += made
	return out
}

// Read returns the stream for the octets that the line delivered, in
// order (see Squeezer).
func (s *Squeeze) Read(in []byte) []byte {
	if len(in) == 0 || s.broken {
		return nil
	}
	from := s.got
	s.got += uint64(len(in))
	if !s.hasTheirs {
		return in
	}
	// up to the far end's first coded octet the stream is as it was
	// written
	plain := 0
	if s.theirsAt > from {
		plain = int(min(s.theirsAt-from, uint64(len(in))))
	}
	out := append([]byte(nil), in[:plain]...)
	if plain == len(in) {
		return out
	}
	before := len(out)
	ok := false
	if s.uncoder != nil {
		out, ok = s.uncoder.Run(out, in[plain:])
	}
	if !ok {
		s.broken = true
		out = out[:before]
	}
	s.CodedIn += uint64(len(in) - plain)
	s.PlainIn += uint64(len(out) - before)
	return out
}

// Say returns the SQUEEZE body to send at now (samples at fs a
// second), and false when it is not time (see Squeezer).
func (s *Squeeze) Say(now uint64, fs float64) ([]byte, bool) {
	if s.can == 0 {
		return nil, false
	}
	since := 1e300
	if s.said {
		since = float64(now - s.saidAt)
	}
	unanswered := !s.heardCan && float64(now) < squeezeAskS*fs
	waiting := s.hasMine && !s.agreed
	due := (unanswered || waiting) && since > squeezeEveryS*fs
	// something new at once, but not twice in a tenth of a second
	owed := s.owed && since > squeezeSoonestS*fs
	if !due && !owed {
		return nil, false
	}
	// still waiting with nothing new: Heard all ones, which the far
	// end answers (12.1, rule 5) with its Heard, in case its answer was
	// lost; a frame that is not numbered is not sent again
	ask := !owed && waiting
	s.owed, s.said, s.saidAt = false, true, now
	b := make([]byte, 3, SqueezeBody)
	b[0], b[1] = squeezeVersion, s.can
	at, heard := squeezeNowhere, squeezeNowhere
	if s.hasMine {
		b[2], at = s.mine, s.mineAt
	}
	if s.hasTheirs && !ask {
		heard = s.theirsAt
	}
	b = binary.LittleEndian.AppendUint64(b, at)
	return binary.LittleEndian.AppendUint64(b, heard), true
}

// Hear takes a SQUEEZE body from the far end, and returns what waited
// and can now go (see Squeezer).
func (s *Squeeze) Hear(body []byte) []byte {
	if s.can == 0 || len(body) < SqueezeBody || body[0] != squeezeVersion {
		return nil
	}
	can, method := body[1]&ZAll, body[2]
	at, heard := binary.LittleEndian.Uint64(body[3:]), binary.LittleEndian.Uint64(body[11:])
	if !s.heardCan {
		s.heardCan, s.owed = true, true
		// this end's stream changes here, to the best that both have
		m := bestZ(s.can & can)
		if c := NewZCoder(m, true); c != nil {
			s.hasMine, s.mine, s.mineAt, s.coder = true, m, s.put, c
		}
	}
	single := method != 0 && method&(method-1) == 0
	if at != squeezeNowhere && !s.hasTheirs && method&s.can != 0 && single {
		// none of the far end's coded octets may have arrived yet
		if at >= s.got {
			s.uncoder = NewZCoder(method, false)
			s.hasTheirs, s.theirs, s.theirsAt = true, method, at
		} else {
			s.broken = true
		}
		s.owed = true
	}
	// the far end does not yet know that this end knows
	if at != squeezeNowhere && s.hasTheirs && s.theirsAt == at && heard == squeezeNowhere {
		s.owed = true
	}
	if s.hasMine && !s.agreed && heard == s.mineAt {
		s.agreed = true
		held := s.held
		s.held = nil
		return s.code(nil, held)
	}
	return nil
}
