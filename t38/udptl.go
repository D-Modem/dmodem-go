// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t38

import "errors"

// UDPTL (Annex A's UDPTLPacket): the sequence number in two octets, the
// IFP packet with its length, then the error recovery. The error
// recovery is 0x00 and the packets before (secondary-ifp-packets),
// newest first, or 0x80 and FEC (fec-info): fec-npackets (n) as an
// unconstrained INTEGER (a length, then the octets), then the count of
// FEC messages (m) and each message with its length.
//
// FEC (Annex C): FEC message I of m (1 to m) in the packet of sequence
// number S is the exclusive OR of the IFP packets S - I, S - I - m, ...
// S - I - (n - 1) m. Each packet is padded with zeros to the longest.
// The message is as long as the longest packet, as spandsp and Asterisk
// make it. spandsp and Asterisk put the FEC messages in the opposite
// order (their first message is I = m). With one message (m = 1) the
// two orders are the same, so we send one message only. The receiver
// finds the order of the far end from the FEC messages of packets that
// it has all of.

// EC is the error recovery of UDPTL (T38FaxUdpEC) that we send.
type EC int

// The error recovery schemes.
const (
	ECNone EC = iota
	ECRedundancy
	ECFEC
)

// History is the number of IFP packets that a sender keeps to send
// again or to make FEC from.
const History = 16

// RxWindow is the number of IFP packets that a receiver keeps to repair
// with FEC (a power of 2).
const RxWindow = 32

// ErrPacket tells that octets are not a packet of the transport.
var ErrPacket = errors.New("t38: not a packet of the transport")

// ErrSize tells that a packet does not fit.
var ErrSize = errors.New("t38: the packet does not fit")

// Deliver receives an IFP packet from a receiver of a transport, with
// its sequence number. ifp is nil for a lost packet.
type Deliver func(ifp []byte, seq uint16)

// putLen appends a length below 16384: one octet below 128, else two.
func putLen(b []byte, v int) []byte {
	if v < 0x80 {
		return append(b, byte(v))
	}
	return append(b, byte(0x80|v>>8), byte(v))
}

// lenLen returns the number of octets that a length takes.
func lenLen(v int) int {
	if v < 0x80 {
		return 1
	}
	return 2
}

// getLen reads a length at b[*at] and moves *at after it. It returns an
// error when there is no length, or when it is the length of a fragment
// (16 K or more).
func getLen(b []byte, at *int) (int, error) {
	if *at >= len(b) {
		return 0, ErrPacket
	}
	if b[*at]&0x80 == 0 {
		v := int(b[*at])
		*at++
		return v, nil
	}
	if b[*at]&0x40 != 0 || *at+2 > len(b) {
		return 0, ErrPacket
	}
	v := int(b[*at]&0x3f)<<8 | int(b[*at+1])
	*at += 2
	return v, nil
}

// UDPTLTx is the sender of UDPTL: it numbers each IFP packet and adds
// the packets before it for redundancy, or the FEC of the packets
// before it (Annex C).
type UDPTLTx struct {
	// Seq is the sequence number of the next packet.
	Seq uint16

	ec      EC
	depth   int // redundancy: the packets before; FEC: the packets in each FEC message (n)
	entries int // FEC: the FEC messages in a packet (m)
	hist    [History][]byte
	nhist   int
}

// NewUDPTLTx returns a sender with sequence number 0.
//
//   - ec: the error recovery.
//   - depth: with redundancy, the packets before (at most History);
//     with FEC, the packets in each FEC message.
//   - entries: with FEC, the FEC messages in a packet (depth * entries
//     is at most History). Values below 1 are 1.
func NewUDPTLTx(ec EC, depth, entries int) *UDPTLTx {
	t := &UDPTLTx{ec: ec, depth: min(max(depth, 0), History), entries: max(entries, 1)}
	if ec == ECFEC {
		t.depth = max(t.depth, 1)
		if t.depth*t.entries > History {
			t.entries = History / t.depth
		}
	}
	return t
}

// histAt returns the packet k packets before the next one (k from 1).
func (t *UDPTLTx) histAt(k int) []byte { return t.hist[(t.nhist-k)%History] }

// fecSize returns the octets that FEC of n packets in each of m
// messages takes after the primary packet, and the length of each
// message.
func (t *UDPTLTx) fecSize(n, m int) (int, []int) {
	lens := make([]int, m)
	size := 1 + 2 + lenLen(m)
	for i := range m {
		for j := range n {
			lens[i] = max(lens[i], len(t.histAt(i+1+j*m)))
		}
		size += lenLen(lens[i]) + lens[i]
	}
	return size, lens
}

// Packet returns the UDPTL packet of the IFP packet ifp, with as many
// of the packets before (or of the FEC messages) as fit in maxLen
// octets.
//
//   - ifp: the IFP packet, 1 to IFPMax octets.
//   - maxLen: the longest UDPTL packet.
//
// It returns ErrSize when even the IFP packet does not fit.
func (t *UDPTLTx) Packet(ifp []byte, maxLen int) ([]byte, error) {
	fecMin := 2
	if t.ec == ECFEC {
		fecMin = 4
	}
	if len(ifp) == 0 || len(ifp) > IFPMax || 2+lenLen(len(ifp))+len(ifp)+fecMin > maxLen {
		return nil, ErrSize
	}
	// Room for the packet and the packets before it, as most packets
	// are short (maxLen is the size of a datagram).
	b := make([]byte, 0, min(maxLen, 16+(len(ifp)+2)*(1+t.depth*t.entries)))
	b = append(b, byte(t.Seq>>8), byte(t.Seq))
	b = putLen(b, len(ifp))
	b = append(b, ifp...)
	if t.ec == ECFEC {
		b = t.appendFEC(b, maxLen)
	} else {
		b = t.appendRedundancy(b, maxLen)
	}
	// This packet, for the next packets. The slots stay the same when
	// nhist goes back from 2 * History to History.
	t.hist[t.nhist%History] = append(t.hist[t.nhist%History][:0], ifp...)
	t.nhist++
	if t.nhist == 2*History {
		t.nhist = History
	}
	t.Seq++
	return b, nil
}

// appendFEC appends the fec-info of the packets before.
func (t *UDPTLTx) appendFEC(b []byte, maxLen int) []byte {
	// n packets in each of m messages; fewer while there are not n * m
	// packets before, and fewer messages when they do not fit.
	n, m := t.depth, t.entries
	if t.nhist < n*m {
		m = t.nhist / n
		if m == 0 {
			n = t.nhist
			m = min(t.nhist, 1)
		}
	}
	var lens []int
	for ; m > 0; m-- {
		var size int
		size, lens = t.fecSize(n, m)
		if len(b)+size <= maxLen {
			break
		}
	}
	if m == 0 {
		n = 0
	}
	b = append(b, 0x80, 0x01, byte(n)) // fec-info, fec-npackets
	b = putLen(b, m)
	// Message I = i + 1: the packets I, I + m, ... before.
	for i := range m {
		fec := make([]byte, lens[i])
		for j := range n {
			for o, v := range t.histAt(i + 1 + j*m) {
				fec[o] ^= v
			}
		}
		b = putLen(b, lens[i])
		b = append(b, fec...)
	}
	return b
}

// appendRedundancy appends the secondary-ifp-packets: as many of the
// packets before as fit, newest first.
func (t *UDPTLTx) appendRedundancy(b []byte, maxLen int) []byte {
	b = append(b, 0x00)
	n := 0
	if t.ec == ECRedundancy {
		n = min(t.depth, t.nhist)
	}
	for ; n > 0; n-- {
		room := lenLen(n)
		for k := range n {
			room += lenLen(len(t.histAt(1+k))) + len(t.histAt(1+k))
		}
		if len(b)+room <= maxLen {
			break
		}
	}
	b = putLen(b, n)
	for k := range n {
		h := t.histAt(1 + k)
		b = putLen(b, len(h))
		b = append(b, h...)
	}
	return b
}

// UDPTLRx is the receiver of UDPTL. It gives each IFP packet once, in
// the order of the sequence numbers. It makes a lost packet again from
// the redundancy or the FEC of the next packet when it can, and else
// gives it as lost.
type UDPTLRx struct {
	// FECOrder is the order of the FEC messages of a packet with more
	// than one: 0 not known yet, 1 as Annex C.2.2 and Figure C.3 give it
	// (the first message from the packet just before), 2 the opposite
	// order (of spandsp and Asterisk).
	FECOrder int
	// Recovered counts the IFP packets made again from FEC.
	Recovered int

	expected int // the next sequence number, -1: none yet
	// The IFP packets had and made again, by sequence number modulo
	// RxWindow; winSeq -1 for none.
	winSeq [RxWindow]int
	win    [RxWindow][]byte
}

// NewUDPTLRx returns a receiver that has no packet yet.
func NewUDPTLRx() *UDPTLRx {
	r := &UDPTLRx{expected: -1}
	for k := range r.winSeq {
		r.winSeq[k] = -1
	}
	return r
}

// fec is the FEC of a packet, as it came.
type fec struct {
	n    int      // fec-npackets
	data [][]byte // the messages
}

// covers returns the sequence number of packet j (0 to n - 1) of FEC
// message i (0 to m - 1) of the packet with sequence number seq, in
// order (1: Annex C, 2: the opposite).
func (f *fec) covers(seq uint16, i, j, order int) uint16 {
	m := len(f.data)
	first := i + 1
	if order == 2 {
		first = m - i
	}
	return seq - uint16(first) - uint16(j*m)
}

// slot returns the window slot of sequence number s.
func slot(s uint16) int { return int(s) & (RxWindow - 1) }

// have tells whether the receiver has the IFP packet of sequence number
// s.
func (r *UDPTLRx) have(s uint16) bool { return r.winSeq[slot(s)] == int(s) }

// keep keeps the IFP packet ifp of sequence number s. A nil ifp (or one
// that is too long) records that the receiver does not have s.
func (r *UDPTLRx) keep(s uint16, ifp []byte) {
	w := slot(s)
	if len(ifp) == 0 || len(ifp) > IFPMax {
		r.winSeq[w] = -1
		return
	}
	r.win[w] = append(r.win[w][:0], ifp...)
	r.winSeq[w] = int(s)
}

// fecMatches tells whether FEC message i of f (of the packet with
// sequence number seq) in order is the exclusive OR of the packets that
// it covers. The receiver must have all of them.
func (r *UDPTLRx) fecMatches(seq uint16, f *fec, i, order int) bool {
	msg := f.data[i]
	if len(msg) > IFPMax {
		return false
	}
	var x [IFPMax]byte
	longest := 0
	for j := range f.n {
		s := f.covers(seq, i, j, order)
		if !r.have(s) {
			return false
		}
		w := r.win[slot(s)]
		for o, v := range w {
			x[o] ^= v
		}
		longest = max(longest, len(w))
	}
	if len(msg) < longest {
		return false
	}
	for o, v := range msg {
		if x[o] != v {
			return false
		}
	}
	return true
}

// fecRepair makes again the packets that the FEC f of the packet with
// sequence number seq can make: those of the gap of gap packets before
// it that the receiver does not have. It first finds the order of the
// messages when f can show it.
func (r *UDPTLRx) fecRepair(seq uint16, f *fec, gap uint16) {
	m := len(f.data)
	if f.n <= 0 || m <= 0 || f.n*m > RxWindow {
		return
	}
	order := r.FECOrder
	if m == 1 {
		order = 1
	}
	if order == 0 {
		spec, rev := false, false
		for i := range m {
			spec = spec || r.fecMatches(seq, f, i, 1)
			rev = rev || r.fecMatches(seq, f, i, 2)
		}
		if spec == rev {
			return
		}
		order = 2
		if spec {
			order = 1
		}
		r.FECOrder = order
	}
	// One packet made again can let another message make one.
	for more := true; more; {
		more = false
		for i := range m {
			missing := 0
			var lost uint16
			for j := range f.n {
				if s := f.covers(seq, i, j, order); !r.have(s) {
					missing++
					lost = s
				}
			}
			// One missing, of the gap (not one given up before).
			if missing != 1 || seq-lost > gap || len(f.data[i]) > IFPMax {
				continue
			}
			x := append([]byte(nil), f.data[i]...)
			for j := range f.n {
				if s := f.covers(seq, i, j, order); s != lost {
					for o, v := range r.win[slot(s)] {
						x[o] ^= v
					}
				}
			}
			r.keep(lost, x)
			r.Recovered++
			more = true
		}
	}
}

// Packet takes a UDPTL packet and gives each IFP packet that it did not
// give before to fn, oldest first.
//
//   - b: the octets of the UDPTL packet.
//   - fn: receives the IFP packets, and nil for each lost packet.
//
// It returns ErrPacket when b is not a UDPTL packet.
func (r *UDPTLRx) Packet(b []byte, fn Deliver) error {
	if len(b) < 4 {
		return ErrPacket
	}
	seq := uint16(b[0])<<8 | uint16(b[1])
	at := 2
	n, err := getLen(b, &at)
	if err != nil || n == 0 || at+n > len(b) || n > IFPMax {
		return ErrPacket
	}
	prim := b[at : at+n]
	at += n
	if at >= len(b) {
		return ErrPacket
	}
	var sec [][]byte
	var f fec
	useFEC := false
	if b[at]&0x80 == 0 {
		// The packets before, newest first.
		at++
		count, err := getLen(b, &at)
		if err != nil {
			return ErrPacket
		}
		for range count {
			n, err := getLen(b, &at)
			if err != nil || at+n > len(b) {
				return ErrPacket
			}
			if len(sec) < 2*History {
				sec = append(sec, b[at:at+n])
			}
			at += n
		}
	} else {
		// fec-npackets (an INTEGER: its octets, then the value), then
		// the FEC messages.
		at++
		octets, err := getLen(b, &at)
		if err != nil || octets < 1 || octets > 2 || at+octets > len(b) {
			return ErrPacket
		}
		for range octets {
			f.n = f.n<<8 | int(b[at])
			at++
		}
		count, err := getLen(b, &at)
		if err != nil {
			return ErrPacket
		}
		useFEC = true
		for range count {
			n, err := getLen(b, &at)
			if err != nil || at+n > len(b) {
				return ErrPacket
			}
			if len(f.data) < History {
				f.data = append(f.data, b[at:at+n])
			} else {
				useFEC = false // more than we take
			}
			at += n
		}
	}
	if r.expected < 0 {
		r.keep(seq, prim)
		fn(prim, seq)
		r.expected = int(seq + 1)
		return nil
	}
	d := seq - uint16(r.expected)
	if d >= 0x8000 {
		return nil // had it, or too late
	}
	r.keep(seq, prim)
	if useFEC {
		// None of the gap is kept yet.
		for k := min(d, RxWindow-1); k >= 1; k-- {
			r.keep(seq-k, nil)
		}
		r.fecRepair(seq, &f, d)
	}
	// The lost packets from the packets before or from FEC, oldest
	// first (an empty packet before stands for none). Those that it
	// does not have go to fn as lost.
	for k := int(d); k >= 1; k-- {
		s := seq - uint16(k)
		switch {
		case useFEC && k < RxWindow && r.have(s):
			fn(r.win[slot(s)], s)
		case !useFEC && k <= len(sec) && len(sec[k-1]) > 0:
			r.keep(s, sec[k-1])
			fn(sec[k-1], s)
		case useFEC || k > len(sec):
			r.keep(s, nil)
			fn(nil, s)
		}
	}
	fn(prim, seq)
	r.expected = int(seq + 1)
	return nil
}
