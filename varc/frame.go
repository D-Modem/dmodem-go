// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"sync"

	"github.com/D-Modem/dmodem-go/rs"
)

// The framing layer (section 5): the payload of each block holds frames,
// the block is Reed-Solomon codewords, interleaved one column at a time,
// then scrambled.

const (
	header  = 3      // the octets of a payload's header: count, pointer (5.5)
	noFrame = 0xFFFF // the pointer when no frame starts in the block
	// overhead is the octets of a frame besides its body: kind,
	// length, FCS.
	overhead = 7
)

// Layout is how the room of a block divides into codewords (5.1).
type Layout struct {
	Room    int   // C, the octets of the block
	Check   int   // P, the check octets of a codeword
	Len     []int // the octets of each codeword
	Payload int   // the payload octets of the block
}

// NewLayout returns the layout of a block of c octets with p check
// octets a codeword, and false if it is not valid.
func NewLayout(c, p int) (Layout, bool) {
	l := Layout{Room: c, Check: p}
	if c < p+11 || p < 0 || p > rs.MaxCheck {
		return l, false
	}
	w := (c + 254) / 255
	for i := range w {
		n := c / w
		if i < c%w {
			n++
		}
		if n <= p+1 {
			l.Len, l.Payload = nil, 0
			return l, false
		}
		l.Len = append(l.Len, n)
		l.Payload += n - p
	}
	return l, true
}

// Scramble XORs the scrambler's mask (5.4) into p, from the start of a
// block.
func Scramble(p []byte) {
	r := uint16(0x4A80)
	for i := range p {
		var m byte
		for range 8 {
			b := (r>>14 ^ r>>13) & 1
			r = (r<<1 | b) & 0x7FFF
			m = m<<1 | byte(b)
		}
		p[i] ^= m
	}
}

// codes and orders hold what each layout needs, made once: the
// Reed-Solomon codes by n*256+p, the interleave by room*256+check.
var codes, orders sync.Map

// codeFor returns the code of p check octets on an n-octet codeword.
//
//   - n: the octets of the codeword.
//   - p: its check octets (1 or more).
func codeFor(n, p int) *rs.Code {
	key := n*256 + p
	if c, ok := codes.Load(key); ok {
		return c.(*rs.Code)
	}
	c, err := rs.New(n, n-p)
	if err != nil {
		panic(err) // (a valid layout always gives a valid code)
	}
	v, _ := codes.LoadOrStore(key, c)
	return v.(*rs.Code)
}

// order returns the line's place of octet i of codeword w as at[w][i]:
// the codewords go one column at a time (5.3).
//
//   - l: the layout.
func order(l *Layout) [][]int {
	key := l.Room*256 + l.Check
	if a, ok := orders.Load(key); ok {
		return a.([][]int)
	}
	at := make([][]int, len(l.Len))
	longest, k := 0, 0
	for _, n := range l.Len {
		longest = max(longest, n)
	}
	for i := range longest {
		for w, n := range l.Len {
			if i < n {
				at[w] = append(at[w], k)
				k++
			}
		}
	}
	v, _ := orders.LoadOrStore(key, at)
	return v.([][]int)
}

// Packer is the transmitter's side of the framing layer: frames into the
// payload of each block, then the code, the interleave and the
// scrambler.
type Packer struct {
	count            byte
	filler           uint32
	carried          []byte   // the rest of a started frame
	urgent, ordinary [][]byte // the frames that wait
}

// frame returns the octets of a frame: kind, length, body, FCS.
//
//   - kind: the kind of the frame.
//   - body: its body.
func frame(kind byte, body []byte) []byte {
	f := make([]byte, 0, len(body)+overhead)
	f = append(f, kind, byte(len(body)), byte(len(body)>>8))
	f = append(f, body...)
	c := CRC32(f)
	return append(f, byte(c), byte(c>>8), byte(c>>16), byte(c>>24))
}

// Push adds a frame of kind with body after the others.
func (p *Packer) Push(kind byte, body []byte) { p.ordinary = append(p.ordinary, frame(kind, body)) }

// PushUrgent adds a frame that goes ahead of the frames that wait, but
// not into a frame that has started.
func (p *Packer) PushUrgent(kind byte, body []byte) { p.urgent = append(p.urgent, frame(kind, body)) }

// Backlog returns the octets of the frames that wait, a started frame
// included.
func (p *Packer) Backlog() int {
	n := len(p.carried)
	for _, f := range p.urgent {
		n += len(f)
	}
	for _, f := range p.ordinary {
		n += len(f)
	}
	return n
}

// UrgentWaiting tells that an urgent frame waits.
func (p *Packer) UrgentWaiting() bool { return len(p.urgent) > 0 }

// Fill writes the next block for layout l into line (l.Room octets).
//
//   - l: the layout of the block.
//   - line: the block.
func (p *Packer) Fill(l *Layout, line []byte) {
	room := l.Payload
	pay := make([]byte, 0, room)
	pay = append(pay, p.count, 0xFF, 0xFF)
	p.count++
	take := min(len(p.carried), room-header)
	pay = append(pay, p.carried[:take]...)
	p.carried = p.carried[take:]
	pointer := noFrame
	for len(p.carried) == 0 && len(pay) < room {
		var f []byte
		switch {
		case len(p.urgent) > 0:
			f, p.urgent = p.urgent[0], p.urgent[1:]
		case len(p.ordinary) > 0:
			f, p.ordinary = p.ordinary[0], p.ordinary[1:]
		}
		if f == nil {
			break
		}
		if pointer == noFrame {
			pointer = len(pay) - header
		}
		k := min(len(f), room-len(pay))
		pay = append(pay, f[:k]...)
		p.carried = f[k:]
	}
	pay[1], pay[2] = byte(pointer), byte(pointer>>8)
	// the end of the frames, then the filler (5.5)
	if len(pay) < room {
		pay = append(pay, 0)
	}
	for len(pay) < room {
		p.filler = p.filler*1664525 + 1013904223
		pay = append(pay, byte(p.filler>>24))
	}
	at := order(l)
	var cw [rs.MaxN]byte
	from := 0
	for w, n := range l.Len {
		k := n - l.Check
		copy(cw[:k], pay[from:from+k])
		if l.Check > 0 {
			codeFor(n, l.Check).Encode(cw[:k], cw[:n])
		}
		for i := range n {
			line[at[w][i]] = cw[i]
		}
		from += k
	}
	Scramble(line[:l.Room])
}

// Decoded is what one block gave the receiver.
type Decoded struct {
	Words     int // codewords in the block
	Failed    int // of them, the ones that did not decode
	Corrected int // octets that the code corrected
}

// Unpacker is the receiver's side of the framing layer (5.6).
type Unpacker struct {
	partial    []byte
	haveExpect bool
	expect     byte
	badFrames  uint32
	frames     []Frame
}

// Frame is a frame of the link layer: its kind and its body.
type Frame struct {
	Kind byte
	Body []byte
}

// Lost tells that a block did not arrive: the partial frame is
// forgotten.
func (u *Unpacker) Lost() {
	u.partial = u.partial[:0]
	u.haveExpect = false
}

// Pop returns the next whole frame, and false when there is none.
func (u *Unpacker) Pop() (Frame, bool) {
	if len(u.frames) == 0 {
		return Frame{}, false
	}
	f := u.frames[0]
	u.frames = u.frames[1:]
	return f, true
}

// gather adds octets of p to the partial frame up to its end, and
// returns the octets that it used.
//
//   - p: the octets.
func (u *Unpacker) gather(p []byte) int {
	used := 0
	for used < len(p) {
		want := header
		if len(u.partial) >= 3 {
			n := int(u.partial[1]) | int(u.partial[2])<<8
			if n > MaxBody {
				u.partial = u.partial[:0]
				u.badFrames++
				return len(p)
			}
			want = n + overhead
		}
		k := min(want-len(u.partial), len(p)-used)
		u.partial = append(u.partial, p[used:used+k]...)
		used += k
		if len(u.partial) < 3 {
			continue
		}
		n := int(u.partial[1]) | int(u.partial[2])<<8
		if n > MaxBody || len(u.partial) != n+overhead {
			continue
		}
		c := CRC32(u.partial[:n+3])
		t := u.partial[n+3:]
		if c == uint32(t[0])|uint32(t[1])<<8|uint32(t[2])<<16|uint32(t[3])<<24 {
			u.frames = append(u.frames, Frame{Kind: u.partial[0], Body: append([]byte(nil), u.partial[3:3+n]...)})
		} else {
			u.badFrames++
		}
		u.partial = u.partial[:0]
		return used
	}
	return used
}

// Take takes one block: it descrambles a copy, decodes the codewords
// and gathers the frames of the payload.
//
//   - line: the l.Room octets of the block.
//   - l: its layout.
//   - erased: for each octet, not 0 if it is known to be missing; nil
//     for none.
func (u *Unpacker) Take(line []byte, l *Layout, erased []byte) Decoded {
	d := Decoded{Words: len(l.Len)}
	bad := u.badFrames
	buf := append([]byte(nil), line[:l.Room]...)
	Scramble(buf)
	at := order(l)
	pay := make([]byte, 0, l.Payload)
	good := -1
	var cw, er [rs.MaxN]byte
	for w, n := range l.Len {
		holes := false
		for i := range n {
			a := at[w][i]
			cw[i] = buf[a]
			er[i] = 0
			if erased != nil {
				er[i] = erased[a]
			}
			holes = holes || er[i] != 0
		}
		ok := !holes
		if l.Check > 0 {
			var e []byte
			if holes {
				e = er[:n]
			}
			r := codeFor(n, l.Check).Decode(cw[:n], e)
			ok = r >= 0
			if ok {
				d.Corrected += r
			}
		}
		if !ok {
			d.Failed++
			if good < 0 || len(pay) < good {
				good = len(pay)
			}
		}
		pay = append(pay, cw[:n-l.Check]...)
	}
	if good < 0 {
		good = len(pay)
	}
	if good < header {
		u.Lost()
	} else {
		u.unpack(pay, good)
	}
	// with no code, a frame that fails its FCS is a failed codeword
	if l.Check == 0 && u.badFrames > bad {
		d.Failed = max(d.Failed, 1)
	}
	return d
}

// unpack gathers the frames of a payload whose first good octets are
// good.
//
//   - pay: the payload.
//   - good: the octets before the first codeword that failed.
func (u *Unpacker) unpack(pay []byte, good int) {
	count := pay[0]
	pointer := int(pay[1]) | int(pay[2])<<8
	body := pay[header:good]
	fresh := len(body) + 1 // (no frame starts here)
	if pointer != noFrame {
		fresh = pointer
	}
	a := 0
	if u.haveExpect && u.expect == count && len(u.partial) > 0 {
		end := min(fresh, len(body))
		u.gather(body[:end])
		a = end
	} else {
		u.partial = u.partial[:0]
	}
	if fresh <= len(body) {
		if a != fresh {
			u.partial = u.partial[:0]
		}
		for a = fresh; a < len(body); {
			if len(u.partial) == 0 && body[a] == 0 {
				break
			}
			a += u.gather(body[a:])
		}
	}
	if good == len(pay) {
		u.haveExpect = true
		u.expect = count + 1
	} else {
		u.Lost()
	}
}
