// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"sort"
)

// The link layer (section 6): the kinds of its frames, the tables, the
// selective repeat of the stream and the REPORT.

// The kinds of the frames of the link layer (6.1).
const (
	KTable    = 2
	KData     = 3
	KAck      = 4
	KReset    = 5
	KReport   = 6
	KLevel    = 7
	KTableFor = 8
	KSqueeze  = 9
)

// The limits of the frames and of the stream.
const (
	MaxBody = 8192 // the largest body of a frame (5.5)
	Chunk   = 1024 // the most stream in one DATA frame (6.5)
	Window  = 512  // DATA frames that can be unacknowledged (6.5)
)

// Table is a table (6.2): the check octets and the entries.
type Table struct {
	Check   byte
	Entries []byte
}

// Encode returns the octets of the table: the check octets, the count
// of entries, then runs of equal entries.
func (t *Table) Encode() []byte {
	n := len(t.Entries)
	o := []byte{t.Check, byte(n), byte(n >> 8)}
	for i := 0; i < n; {
		j := i
		for j < n && j-i < 255 && t.Entries[j] == t.Entries[i] {
			j++
		}
		o = append(o, byte(j-i), t.Entries[i])
		i = j
	}
	return o
}

// DecodeTable returns the table of the octets p, and false if they are
// not one.
func DecodeTable(p []byte) (Table, bool) {
	if len(p) < 3 {
		return Table{}, false
	}
	t := Table{Check: p[0]}
	count := int(p[1]) | int(p[2])<<8
	for i := 3; i+1 < len(p) && len(t.Entries) < count; i += 2 {
		if p[i] == 0 {
			return Table{}, false
		}
		for range p[i] {
			t.Entries = append(t.Entries, p[i+1])
		}
	}
	return t, len(t.Entries) == count
}

// Code is a code and its margin (6.9): the rate of the code (0 for the
// table's own check octets) and the margin under the Shannon bound, dB.
type Code struct {
	Rate  float64
	GapDB float64
}

// Codes are the codes that a receiver of a modulated mode tries (6.9).
var Codes = [7]Code{{1.0, 11.5}, {0.99, 10.0}, {0, 8.0}, {0.75, 5.0}, {0.5, 3.0}, {0.33, 2.0}, {0.25, 1.5}}

// ChecksFor returns the check octets of a codeword for a code of rate
// on a block of capacity octets (6.9).
func ChecksFor(rate float64, capacity int) byte {
	if rate > 0.995 {
		return 0
	}
	if rate > 0.97 {
		return 2
	}
	words := max(1, (capacity+254)/255)
	n := capacity / words
	c := int(math.Round((1 - rate) * float64(n)))
	c = max(16, min(c, max(n-8, 16)))
	return byte(min(c, 246))
}

// Squeezer is the compression of the stream and its SQUEEZE frames
// (6.7). Arq uses a Squeezer that offers nothing when it has none: the
// stream then goes as it is, and the SQUEEZE frames of the far end are
// ignored, which the far end takes as no compression.
type Squeezer interface {
	// Write gives what the line carries for the octets in.
	Write(in []byte) []byte
	// Read gives the stream of the octets that the line delivered.
	Read(in []byte) []byte
	// Say returns the SQUEEZE body to send at now (samples at fs a
	// second), and false when it is not time.
	Say(now uint64, fs float64) ([]byte, bool)
	// Hear takes a SQUEEZE body of the far end and returns what waited
	// and can now go.
	Hear(body []byte) []byte
	// Held returns the octets that wait for the far end.
	Held() int
}

// noSqueeze is the Squeezer of an end with no compression.
type noSqueeze struct{}

func (noSqueeze) Write(in []byte) []byte             { return in }
func (noSqueeze) Read(in []byte) []byte              { return in }
func (noSqueeze) Say(uint64, float64) ([]byte, bool) { return nil, false }
func (noSqueeze) Hear([]byte) []byte                 { return nil }
func (noSqueeze) Held() int                          { return 0 }

// sent is a DATA frame that waits for its acknowledgement.
type sent struct {
	seq             uint32
	body            []byte
	first, last     uint64
	sends           uint32
	acked, overtake bool
}

// Arq is the selective repeat of the stream (6.5): DATA and ACK frames.
type Arq struct {
	// Squeeze is the compression of the stream; nil for none.
	Squeeze Squeezer
	// Resent counts the DATA frames sent again.
	Resent uint64

	fs, srtt  float64
	outbox    []byte
	unacked   []sent
	nextSeq   uint32
	expected  uint32
	held      map[uint32][]byte
	inbox     []byte
	ackDue    bool
	sequences []uint32 // (scratch: the keys of held in order)
}

// SetRate sets the samples a second, for the timers.
func (a *Arq) SetRate(fs float64) { a.fs, a.srtt = fs, fs }

// sq returns the compression, none when there is none.
func (a *Arq) sq() Squeezer {
	if a.Squeeze == nil {
		return noSqueeze{}
	}
	return a.Squeeze
}

// Write adds octets of the stream to send.
func (a *Arq) Write(p []byte) { a.outbox = append(a.outbox, a.sq().Write(p)...) }

// Read returns the octets that arrived in order since the last Read.
func (a *Arq) Read() []byte {
	out := a.sq().Read(a.inbox)
	a.inbox = nil
	return out
}

// Pending returns the octets that wait to be sent the first time, or
// for the far end to agree on compression.
func (a *Arq) Pending() int { return len(a.outbox) + a.sq().Held() }

// Unacked returns the DATA frames sent and not acknowledged.
func (a *Arq) Unacked() int { return len(a.unacked) }

// SRTT returns the smoothed round trip, in samples.
func (a *Arq) SRTT() float64 { return a.srtt }

// OnSqueeze takes the body of a SQUEEZE frame.
func (a *Arq) OnSqueeze(body []byte) { a.outbox = append(a.outbox, a.sq().Hear(body)...) }

// put32 appends v as 4 octets, low octet first.
func put32(o []byte, v uint32) []byte {
	return append(o, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// le32 returns the little-endian uint32 at p.
func le32(p []byte) uint32 {
	return uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16 | uint32(p[3])<<24
}

// NextFrame returns the next frame to send at now (samples), DATA frames
// of chunk octets at most, and false when there is none.
//
//   - now: the samples since the start.
//   - chunk: the most stream in a DATA frame.
func (a *Arq) NextFrame(now uint64, chunk int) (Frame, bool) {
	if a.ackDue {
		a.ackDue = false
		body := put32(nil, a.expected)
		if len(a.held) > 0 {
			a.sequences = a.sequences[:0]
			for s := range a.held {
				a.sequences = append(a.sequences, s-a.expected)
			}
			sort.Slice(a.sequences, func(i, j int) bool { return a.sequences[i] < a.sequences[j] })
			span := a.sequences[len(a.sequences)-1]
			m := make([]byte, min((span+7)/8, Window/8))
			for _, d := range a.sequences {
				if i := d - 1; int(i/8) < len(m) {
					m[i/8] |= 1 << (i % 8)
				}
			}
			body = append(body, m...)
		}
		return Frame{KAck, body}, true
	}
	if body, ok := a.sq().Say(now, a.fs); ok {
		return Frame{KSqueeze, body}, true
	}
	patience := uint64(2*a.srtt + 0.05*a.fs)
	quick := uint64(a.srtt)
	for i := range a.unacked {
		s := &a.unacked[i]
		var waited uint64
		if now > s.last {
			waited = now - s.last
		}
		if !s.acked && (waited > patience || (s.overtake && waited > quick)) {
			s.last = now
			s.sends++
			s.overtake = false
			a.Resent++
			return Frame{KData, append([]byte(nil), s.body...)}, true
		}
	}
	if len(a.outbox) == 0 || len(a.unacked) >= Window {
		return Frame{}, false
	}
	take := min(len(a.outbox), chunk, Chunk)
	body := put32(make([]byte, 0, 4+take), a.nextSeq)
	body = append(body, a.outbox[:take]...)
	a.outbox = a.outbox[take:]
	a.unacked = append(a.unacked, sent{seq: a.nextSeq, body: body, first: now, last: now, sends: 1})
	a.nextSeq++
	return Frame{KData, append([]byte(nil), body...)}, true
}

// OnData takes the body of a DATA frame.
func (a *Arq) OnData(body []byte) {
	if len(body) < 4 {
		return
	}
	a.ackDue = true
	seq := le32(body)
	if seq-a.expected >= Window {
		return
	}
	if a.held == nil {
		a.held = map[uint32][]byte{}
	}
	if _, ok := a.held[seq]; !ok {
		a.held[seq] = append([]byte(nil), body[4:]...)
	}
	for {
		b, ok := a.held[a.expected]
		if !ok {
			break
		}
		a.inbox = append(a.inbox, b...)
		delete(a.held, a.expected)
		a.expected++
	}
}

// OnAck takes the body of an ACK frame at now (samples).
func (a *Arq) OnAck(now uint64, body []byte) {
	if len(body) < 4 {
		return
	}
	exp := le32(body)
	m := body[4:]
	anyHas := false
	var highest uint32
	for i := range a.unacked {
		s := &a.unacked[i]
		var has bool
		if behind := exp - s.seq; behind != 0 && behind < 0x80000000 {
			has = true
		} else {
			k := s.seq - exp
			has = k >= 1 && int((k-1)/8) < len(m) && m[(k-1)/8]>>((k-1)%8)&1 != 0
		}
		if has && !s.acked {
			s.acked = true
			if s.sends == 1 {
				a.srtt += (float64(now-s.first) - a.srtt) / 8
			}
		}
		if has {
			anyHas = true
			highest = s.seq
		}
	}
	if anyHas {
		for i := range a.unacked {
			if s := &a.unacked[i]; !s.acked && highest-s.seq < 0x80000000 {
				s.overtake = true
			}
		}
	}
	for len(a.unacked) > 0 && a.unacked[0].acked {
		a.unacked = a.unacked[1:]
	}
}

// Report is what a REPORT says (6.6).
type Report struct {
	Level, Peak byte   // -2 times dBFS
	Clipped     uint16 // samples at full scale in the second
	SNR         uint16 // 0.1 dB
	Trim        byte   // 0.5 dB
}

// Encode returns the 8 octets of the REPORT.
func (r *Report) Encode() []byte {
	return []byte{1, r.Level, r.Peak, byte(r.Clipped), byte(r.Clipped >> 8), byte(r.SNR), byte(r.SNR >> 8), r.Trim}
}

// DecodeReport returns the REPORT of the octets p, and false if they
// are not one.
func DecodeReport(p []byte) (Report, bool) {
	if len(p) < 8 || p[0] != 1 {
		return Report{}, false
	}
	return Report{Level: p[1], Peak: p[2], Clipped: uint16(p[3]) | uint16(p[4])<<8, SNR: uint16(p[5]) | uint16(p[6])<<8, Trim: p[7]}, true
}
