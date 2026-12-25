// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t38

import "strings"

// TPKTHeader is the length of the TPKT header in octets.
const TPKTHeader = 4

// RTPHeader is the length of the RTP header (without CSRCs) in octets.
const RTPHeader = 12

// TPKTEncode returns the IFP packet ifp after a TPKT header (7.1.3,
// RFC 1006): 3, 0, then the length with the header in two octets. TPKT
// is not for version 0.
//
//   - ifp: the IFP packet.
//   - maxLen: the longest result.
//
// It returns ErrSize when the result does not fit.
func TPKTEncode(ifp []byte, maxLen int) ([]byte, error) {
	n := TPKTHeader + len(ifp)
	if len(ifp) == 0 || n > maxLen || n > 0xffff {
		return nil, ErrSize
	}
	return append([]byte{3, 0, byte(n >> 8), byte(n)}, ifp...), nil
}

// TPKTRx is the receiver of TPKT: it makes IFP packets from the octets
// of the TCP stream, as they come.
type TPKTRx struct {
	buf  [TPKTHeader + IFPMax]byte
	have int    // the octets of the packet that it has
	bad  bool   // the stream is not TPKT
	seq  uint16 // counts the packets from 0
}

// Data takes octets of the stream and gives each complete IFP packet to
// fn, with a sequence number that counts the packets from 0.
//
//   - in: the next octets of the stream.
//   - fn: receives the IFP packets.
//
// It returns ErrPacket when the stream is not TPKT (a header of another
// version, or a packet longer than IFPMax). After that, it returns
// ErrPacket for all data.
func (t *TPKTRx) Data(in []byte, fn Deliver) error {
	if t.bad {
		return ErrPacket
	}
	for len(in) > 0 {
		want := TPKTHeader
		if t.have >= TPKTHeader {
			want = t.total()
		}
		n := copy(t.buf[t.have:want], in)
		t.have += n
		in = in[n:]
		if t.have == TPKTHeader {
			if total := t.total(); t.buf[0] != 3 || total <= TPKTHeader || total > TPKTHeader+IFPMax {
				t.bad = true
				return ErrPacket
			}
		}
		if t.have > TPKTHeader && t.have == t.total() {
			fn(t.buf[TPKTHeader:t.have], t.seq)
			t.seq++
			t.have = 0
		}
	}
	return nil
}

// total returns the length in the header that the receiver has.
func (t *TPKTRx) total() int { return int(t.buf[2])<<8 | int(t.buf[3]) }

// RTPTx is the sender of T.38 over RTP (9.2, RFC 3550, RFC 4612): an IFP
// packet as the payload, with a dynamic payload type (t38/8000) and the
// marker bit 0.
type RTPTx struct {
	PT   int    // the payload type
	Seq  uint16 // the sequence number of the next packet
	SSRC uint32 // the synchronisation source
	TS   uint32 // the timestamp at 8000 Hz
}

// Packet returns the RTP packet of the IFP packet ifp, at the timestamp
// TS.
//
//   - ifp: the IFP packet.
//   - maxLen: the longest result.
//
// It returns ErrSize when the result does not fit.
func (t *RTPTx) Packet(ifp []byte, maxLen int) ([]byte, error) {
	if len(ifp) == 0 || RTPHeader+len(ifp) > maxLen {
		return nil, ErrSize
	}
	b := make([]byte, RTPHeader, RTPHeader+len(ifp))
	b[0] = 0x80 // version 2
	b[1] = byte(t.PT & 0x7f)
	b[2], b[3] = byte(t.Seq>>8), byte(t.Seq)
	for k := range 4 {
		b[4+k] = byte(t.TS >> (24 - 8*k))
		b[8+k] = byte(t.SSRC >> (24 - 8*k))
	}
	t.Seq++
	return append(b, ifp...), nil
}

// RTPRx is the receiver of T.38 over RTP. It gives each IFP packet
// once, in order, and a gap in the sequence numbers as lost packets.
type RTPRx struct {
	pt       int // the payload type; -1: any
	expected int // the next sequence number; -1: none yet
}

// NewRTPRx returns a receiver of payload type pt (-1: any) that has no
// packet yet.
func NewRTPRx(pt int) *RTPRx { return &RTPRx{pt: pt, expected: -1} }

// Packet takes an RTP packet and gives its IFP packet to fn, after the
// lost packets before it. It skips the CSRCs, an extension and the
// padding.
//
//   - b: the octets of the RTP packet.
//   - fn: receives the IFP packets, and nil for each lost packet.
//
// It returns used false (and no error) for a packet of another payload
// type, and ErrPacket when b is not an RTP packet.
func (r *RTPRx) Packet(b []byte, fn Deliver) (used bool, err error) {
	if len(b) < RTPHeader || b[0]>>6 != 2 {
		return false, ErrPacket
	}
	at, end := RTPHeader+4*int(b[0]&0x0f), len(b)
	if b[0]&0x10 != 0 { // an extension
		if at+4 > len(b) {
			return false, ErrPacket
		}
		at += 4 + 4*(int(b[at+2])<<8|int(b[at+3]))
	}
	if b[0]&0x20 != 0 { // padding
		pad := int(b[len(b)-1])
		if pad == 0 || pad > len(b) {
			return false, ErrPacket
		}
		end -= pad
	}
	if at >= end || end-at > IFPMax {
		return false, ErrPacket
	}
	if r.pt >= 0 && int(b[1]&0x7f) != r.pt {
		return false, nil
	}
	seq := uint16(b[2])<<8 | uint16(b[3])
	if r.expected >= 0 {
		d := seq - uint16(r.expected)
		if d >= 0x8000 {
			return true, nil // had it, or too late
		}
		for k := d; k >= 1; k-- {
			fn(nil, seq-k)
		}
	}
	fn(b[at:end], seq)
	r.expected = int(seq + 1)
	return true, nil
}

// LocalTCF tells whether T38FaxRateManagement in SDP (Annex D) is
// method 1 (localTCF), not method 2 (transferredTCF). With no value, or
// a value that is not known, it is method 1 on TCP (T.38 clause 8) and
// else method 2.
//
//   - value: the SDP value, in any case; "" for none.
//   - tcp: the transport is TCP.
func LocalTCF(value string, tcp bool) bool {
	switch {
	case strings.EqualFold(value, "localTCF"):
		return true
	case strings.EqualFold(value, "transferredTCF"):
		return false
	}
	return tcp
}

// UDPECAnswer returns the T38FaxUdpEC value of an SDP answer for the
// value offered (Annex D.2.3, Table D.2): the same value for
// t38UDPNoEC, t38UDPRedundancy and t38UDPFEC, else t38UDPRedundancy.
//
//   - offered: the offered value, in any case; "" for none.
func UDPECAnswer(offered string) string {
	switch {
	case strings.EqualFold(offered, "t38UDPNoEC"):
		return "t38UDPNoEC"
	case strings.EqualFold(offered, "t38UDPFEC"):
		return "t38UDPFEC"
	}
	return "t38UDPRedundancy"
}

// UDPECTx returns the error recovery that we send for the T38FaxUdpEC
// of the far end: FEC for t38UDPFEC, redundancy for t38UDPRedundancy,
// and none for t38UDPNoEC or no value.
//
//   - value: the SDP value of the far end, in any case; "" for none.
func UDPECTx(value string) EC {
	switch {
	case strings.EqualFold(value, "t38UDPFEC"):
		return ECFEC
	case strings.EqualFold(value, "t38UDPRedundancy"):
		return ECRedundancy
	}
	return ECNone
}
