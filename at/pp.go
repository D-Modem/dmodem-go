// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

// The DCE-DTE packet protocol of class 2 and 2.0 (T.32 clause 9,
// +FPP=1), a port of the pp_ functions of core/modem.cpp. All that the
// modem sends to the DTE goes in packets: a length octet, the DTE's
// <ACK>, the body and <ETB> (or <SOH> when the next packet has the same
// full length), the DTE's <ACK> again. <NAK> asks for the body again,
// and <ENQ> cuts short a body that has not gone yet.

// The octets and limits of the packet protocol (9.2, 9.7, Table 29).
const (
	ppSOH = 0x01
	ppENQ = 0x05
	ppACK = 0x06
	ppDC1 = 0x11
	ppDC3 = 0x13
	ppNAK = 0x15
	ppETB = 0x17
	ppCAN = 0x18
	// ppMax is the most octets in a body.
	ppMax = 254
	// ppTimeout is the time in samples to wait for the DTE's answer
	// before the modem sends again (3 s).
	ppTimeout = 3 * 8000
)

// The states of a packet.
const (
	ppIdle    = iota // no packet waits for an answer
	ppLength         // the length octet went: <ACK> sends the body
	ppEnd            // the body and <ETB> went
	ppEndSame        // the body and <SOH> went: the next body follows
)

// ppItem is a packet to send, or (raw) a <DC1>, <DC3> or <CAN> that
// goes as it is (9.1.3).
type ppItem struct {
	raw bool
	b   []byte
}

// ppState is the packet protocol of the terminal.
type ppState struct {
	q     []ppItem
	cur   []byte // the body of the packet that waits for an answer
	state int
	since int64 // the clock when the modem sent last
	now   int64 // the modem's clock, as Tick and Write saw it
}

// ppOn tells that the modem sends in packets: class 2 or 2.0 with
// +FPP=1. The lock is held.
func (t *Terminal) ppOn() bool {
	return (t.fclass == 2 || t.fclass == 20) && t.fax2Values("FPP")[0] == 1
}

// ppOff sets +FPP=0, as a change of +FCLASS does (8.5.1.1). The lock is
// held.
func (t *Terminal) ppOff() { delete(t.f2.other, "FPP") }

// ppSend puts octets for the DTE into packets and sends what it can.
// The lock is held.
//
//   - b: the octets.
//   - data: the fax engine's data, of which a single <DC1>, <DC3> or
//     <CAN> goes as it is.
func (t *Terminal) ppSend(b []byte, data bool) {
	if data && len(b) == 1 && (b[0] == ppDC1 || b[0] == ppDC3 || b[0] == ppCAN) {
		t.pp.q = append(t.pp.q, ppItem{raw: true, b: []byte{b[0]}})
	} else {
		t.ppPack(b)
	}
	t.ppPump()
}

// ppPack divides octets into packets of ppMax octets at most. No
// packet has the length of <DC1>, <DC3> or <CAN> (9.5). The lock is
// held.
func (t *Terminal) ppPack(b []byte) {
	for len(b) > 0 {
		n := min(len(b), ppMax)
		if n == ppDC1 || n == ppDC3 || n == ppCAN {
			n--
		}
		t.pp.q = append(t.pp.q, ppItem{b: append([]byte(nil), b[:n]...)})
		b = b[n:]
	}
}

// ppPump sends the next packet's length octet when no packet waits for
// an answer, and the raw octets before it. The lock is held.
func (t *Terminal) ppPump() {
	for t.pp.state == ppIdle && len(t.pp.q) > 0 {
		it := t.pp.q[0]
		t.pp.q = t.pp.q[1:]
		if it.raw {
			t.wire(it.b)
			continue
		}
		t.pp.cur = it.b
		t.wire([]byte{byte(len(it.b))})
		t.pp.state = ppLength
		t.pp.since = t.pp.now
	}
}

// ppTick sends the length octet or the end again when the DTE has not
// answered for ppTimeout, and it has read all. The lock is held.
//
//   - now: the modem's clock.
func (t *Terminal) ppTick(now int64) {
	t.pp.now = now
	if t.pp.state == ppIdle || now-t.pp.since < ppTimeout || len(t.out) > 0 {
		return
	}
	switch t.pp.state {
	case ppLength:
		t.wire([]byte{byte(len(t.pp.cur))})
	case ppEndSame:
		t.wire([]byte{ppSOH})
	default:
		t.wire([]byte{ppETB})
	}
	t.pp.since = now
}

// ppBody sends the current packet's body and its end: <SOH> when it
// has ppMax octets and the next packet waits with the same length
// (that packet then goes without its length octet), else <ETB>. The
// lock is held.
func (t *Terminal) ppBody() {
	q := t.pp.q
	same := len(t.pp.cur) == ppMax && len(q) > 0 && !q[0].raw && len(q[0].b) == ppMax
	t.pp.state = ppEnd
	if same {
		t.pp.state = ppEndSame
	}
	t.ppBodyAgain()
}

// ppBodyAgain sends the current body and its end (again after <NAK>).
// The lock is held.
func (t *Terminal) ppBodyAgain() {
	end := byte(ppETB)
	if t.pp.state == ppEndSame {
		end = ppSOH
	}
	t.wire(append(append([]byte(nil), t.pp.cur...), end))
}

// ppFilter takes the DTE's <ACK>, <NAK> and <ENQ> out of p while a
// packet waits for an answer, and returns the other octets. The lock is
// held.
func (t *Terminal) ppFilter(p []byte) []byte {
	if t.pp.state == ppIdle {
		return p
	}
	var rest []byte
	for _, c := range p {
		if t.pp.state == ppIdle || (c != ppACK && c != ppNAK && c != ppENQ) {
			rest = append(rest, c)
			continue
		}
		switch {
		case c == ppACK && t.pp.state == ppLength:
			t.ppBody()
		case c == ppACK && t.pp.state == ppEnd:
			t.pp.cur, t.pp.state = nil, ppIdle
			t.ppPump()
		case c == ppACK && t.pp.state == ppEndSame:
			t.pp.cur, t.pp.q = t.pp.q[0].b, t.pp.q[1:]
			t.ppBody()
		case c == ppNAK && t.pp.state >= ppEnd:
			t.ppBodyAgain()
		case c == ppENQ && t.pp.state >= ppEnd:
			// (9.8) the octets of the body still here are not sent:
			// the end at once; the DTE then sends <NAK>
			left := min(len(t.out), len(t.pp.cur)+1)
			if left > 1 {
				end := t.out[len(t.out)-1]
				t.out = append(t.out[:len(t.out)-left], end)
			}
		}
		t.pp.since = t.pp.now
	}
	return rest
}

// wire queues octets for the DTE as they are. The lock is held.
func (t *Terminal) wire(b []byte) {
	t.out = append(t.out, b...)
	t.cond.Broadcast()
}
