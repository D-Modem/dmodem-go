// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t38

import (
	"bytes"
	"testing"
)

// The tests are ports of the transport tests of dsp/test/t38_test.cpp,
// with the same octets.

// enc returns p encoded in version, or nil when it cannot be.
func enc(p IFP, version int) []byte {
	b, err := p.Encode(version)
	if err != nil {
		return nil
	}
	return b
}

// expectBytes fails t when got is not want.
func expectBytes(t *testing.T, what string, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Errorf("%s: % x, want % x", what, got, want)
	}
}

// TestIndicators checks the indicators: the 1998 ones in an octet, the
// 2002 ones in two octets (only in versions 1 and up).
func TestIndicators(t *testing.T) {
	expectBytes(t, "no signal", enc(Indication(IndNoSignal), 0), []byte{0x00})
	expectBytes(t, "CED", enc(Indication(IndCED), 0), []byte{0x04})
	expectBytes(t, "V.21", enc(Indication(IndV21Preamble), 0), []byte{0x06})
	expectBytes(t, "V.17", enc(Indication(IndV17_14400Long), 2), []byte{0x1e})
	expectBytes(t, "ANSam", enc(Indication(IndV8Ansam), 2), []byte{0x20, 0x00})
	expectBytes(t, "V.33", enc(Indication(IndV33_14400), 2), []byte{0x21, 0x80})
	if enc(Indication(IndV8Ansam), 0) != nil {
		t.Error("ANSam in version 0")
	}
	p, err := Decode([]byte{0x20, 0x00}, 2)
	if err != nil || p.Data || p.Type != int(IndV8Ansam) {
		t.Errorf("ANSam: %+v %v", p, err)
	}
	if _, err := Decode([]byte{0x20, 0x00}, 0); err == nil {
		t.Error("ANSam decoded in version 0")
	}
	if p, err := Decode([]byte{0x02}, 0); err != nil || p.Type != int(IndCNG) {
		t.Errorf("CNG: %+v %v", p, err)
	}
}

// TestHdlcData checks the start of a DIS (T.38 V.1.1: FF C8 01, the
// first bit at the top) in a V.21 data packet with its FCS-OK-sig-end:
// the field headers of each version, and the octets back as they went.
func TestHdlcData(t *testing.T) {
	line := make([]byte, 3)
	Reverse(line, []byte{0xff, 0x13, 0x80})
	expectBytes(t, "reversed", line, []byte{0xff, 0xc8, 0x01})
	p := IFP{Data: true, Type: int(DataV21), Fields: []Field{{HdlcData, line}, {HdlcFcsOKSigEnd, nil}}}
	expectBytes(t, "version 0", enc(p, 0), []byte{0xc0, 0x02, 0x80, 0x00, 0x02, 0xff, 0xc8, 0x01, 0x40})
	expectBytes(t, "version 2", enc(p, 2), []byte{0xc0, 0x02, 0x80, 0x00, 0x02, 0xff, 0xc8, 0x01, 0x20})
	for v := 0; v <= 3; v++ {
		q, err := Decode(enc(p, v), v)
		if err != nil || !q.Data || q.Type != int(DataV21) || len(q.Fields) != 2 {
			t.Fatalf("version %d: %+v %v", v, q, err)
		}
		if q.Fields[0].Type != HdlcData || !bytes.Equal(q.Fields[0].Data, line) ||
			q.Fields[1].Type != HdlcFcsOKSigEnd || q.Fields[1].Data != nil {
			t.Errorf("version %d: fields %+v", v, q.Fields)
		}
	}
	// A field without data before another: not ours to send.
	p.Fields[0].Data = nil
	if enc(p, 0) != nil {
		t.Error("a field without data before another was encoded")
	}
}

// TestVersion0HalfOctets checks that the 1998 encoding packs fields
// without data two to an octet: FCS-OK (0x2), then FCS-BAD-sig-end
// (0x5) in the low half.
func TestVersion0HalfOctets(t *testing.T) {
	p, err := Decode([]byte{0xc0, 0x02, 0x25}, 0)
	if err != nil || len(p.Fields) != 2 || p.Fields[0].Type != HdlcFcsOK || p.Fields[1].Type != HdlcFcsBadSigEnd {
		t.Errorf("half octets: %+v %v", p, err)
	}
	// A data packet without fields, and one cut short.
	p, err = Decode([]byte{0x51}, 2)
	if err != nil || !p.Data || p.Type != int(DataV17_14400) || len(p.Fields) != 0 {
		t.Errorf("no fields: %+v %v", p, err)
	}
	if _, err := Decode([]byte{0xd0, 0x01, 0x80, 0x00, 0x05, 0x01}, 2); err == nil {
		t.Error("a packet cut short was decoded")
	}
}

// got keeps the IFP packets that a receiver delivered, with their
// sequence numbers.
type got struct {
	ifp [][]byte
	seq []uint16
}

// fn is the Deliver of g.
func (g *got) fn(ifp []byte, seq uint16) {
	var c []byte
	if ifp != nil {
		c = append([]byte{}, ifp...)
	}
	g.ifp = append(g.ifp, c)
	g.seq = append(g.seq, seq)
}

// mustPacket returns the UDPTL packet of ifp from tx.
func mustPacket(t *testing.T, tx *UDPTLTx, ifp []byte) []byte {
	t.Helper()
	b, err := tx.Packet(ifp, 600)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestUDPTLRedundancy checks the packet as Asterisk makes it without
// error recovery, and that with redundancy the lost packets come back
// from the next packet, in their order, a repeated packet once only,
// across the wrap of the sequence numbers.
func TestUDPTLRedundancy(t *testing.T) {
	tx := NewUDPTLTx(ECNone, 0, 1)
	expectBytes(t, "no EC", mustPacket(t, tx, []byte{0x06}), []byte{0x00, 0x00, 0x01, 0x06, 0x00, 0x00})

	tx = NewUDPTLTx(ECRedundancy, 3, 1)
	tx.Seq = 65533
	rx := NewUDPTLRx()
	var sent [][]byte
	for k := range 8 {
		sent = append(sent, mustPacket(t, tx, []byte{byte(0x10 + k)}))
	}
	// 0 1 (2 3 lost) 4 4 (5 lost) 7 (6 late) 6
	var g got
	for _, i := range []int{0, 1, 4, 4, 7, 6} {
		if err := rx.Packet(sent[i], g.fn); err != nil {
			t.Fatal(err)
		}
	}
	if len(g.ifp) != 8 {
		t.Fatalf("%d packets, want 8", len(g.ifp))
	}
	for k := range 8 {
		expectBytes(t, "packet", g.ifp[k], []byte{byte(0x10 + k)})
		if g.seq[k] != uint16(65533+k) {
			t.Errorf("packet %d: seq %d", k, g.seq[k])
		}
	}
	if rx.Packet([]byte{0x00, 0x01, 0x05, 0x06}, g.fn) == nil {
		t.Error("junk was taken")
	}
}

// testIFP returns IFP packet k of a test: its length (3 to 12 octets)
// and its octets change from packet to packet.
func testIFP(k int) []byte {
	b := make([]byte, 3+(k*7)%10)
	for i := range b {
		b[i] = byte(k*37 + i*11 + 1)
	}
	return b
}

// expectIFP checks that g has IFP packet k of testIFP for sequence
// number seq at index at: the same octets, maybe with zeros after them
// (a packet that FEC made again is as long as the longest it came
// from).
func expectIFP(t *testing.T, g *got, at, k int, seq uint16) {
	t.Helper()
	want := testIFP(k)
	if at >= len(g.ifp) {
		t.Fatalf("no packet %d", at)
	}
	if g.seq[at] != seq {
		t.Errorf("packet %d: seq %d, want %d", k, g.seq[at], seq)
	}
	b := g.ifp[at]
	if len(b) < len(want) || !bytes.Equal(b[:len(want)], want) || bytes.Count(b[len(want):], []byte{0}) != len(b)-len(want) {
		t.Errorf("packet %d: % x, want % x", k, b, want)
	}
}

// TestUDPTLFECEncoding checks the octets of the first packets with FEC
// (Annex C), with the FEC of fewer packets while there are not n
// before, then FEC message I (of 3) of 3 packets each in the packet of
// sequence number 9: the packets 9 - I, 6 - I and 3 - I, as Figure C.3
// has them.
func TestUDPTLFECEncoding(t *testing.T) {
	tx := NewUDPTLTx(ECFEC, 3, 1)
	a, b, c := []byte{0x10}, []byte{0x20, 0x21}, []byte{0x30}
	expectBytes(t, "0", mustPacket(t, tx, a), []byte{0x00, 0x00, 0x01, 0x10, 0x80, 0x01, 0x00, 0x00})
	expectBytes(t, "1", mustPacket(t, tx, b), []byte{0x00, 0x01, 0x02, 0x20, 0x21, 0x80, 0x01, 0x01, 0x01, 0x01, 0x10})
	// 0x20 0x21 ^ 0x10
	expectBytes(t, "2", mustPacket(t, tx, c), []byte{0x00, 0x02, 0x01, 0x30, 0x80, 0x01, 0x02, 0x01, 0x02, 0x30, 0x21})
	// 0x30 ^ 0x20 0x21 ^ 0x10
	expectBytes(t, "3", mustPacket(t, tx, a), []byte{0x00, 0x03, 0x01, 0x10, 0x80, 0x01, 0x03, 0x01, 0x02, 0x00, 0x21})

	tx = NewUDPTLTx(ECFEC, 3, 3)
	var pkt []byte
	for k := 0; k <= 9; k++ {
		pkt = mustPacket(t, tx, []byte{byte(1 << (k % 8)), byte(k)})
	}
	// 9: the primary, then 3 packets in each of 3 messages.
	f := pkt[5:]
	expectBytes(t, "fec-info", f[:4], []byte{0x80, 0x01, 0x03, 0x03})
	for i := 1; i <= 3; i++ {
		var x [2]byte
		for j := range 3 {
			s := 9 - i - j*3
			x[0] ^= byte(1 << (s % 8))
			x[1] ^= byte(s)
		}
		m := f[4+(i-1)*3:]
		expectBytes(t, "message", m[:3], []byte{0x02, x[0], x[1]})
	}
	if len(pkt) != 5+4+9 {
		t.Errorf("length %d", len(pkt))
	}
}

// TestUDPTLFECRecovers checks FEC of 3 packets each, one message in a
// packet: a lost packet comes back from the next one, in order, across
// the wrap of the sequence numbers. 2 or 3 lost in a row stay lost (the
// next packet misses 2 of its 3, and the packets after it come at
// once).
func TestUDPTLFECRecovers(t *testing.T) {
	tx := NewUDPTLTx(ECFEC, 3, 1)
	tx.Seq = 65530
	rx := NewUDPTLRx()
	var sent [][]byte
	for k := range 20 {
		sent = append(sent, mustPacket(t, tx, testIFP(k)))
	}
	lost := func(k int) bool { return k == 6 || k == 7 || (k >= 11 && k <= 13) }
	var g got
	for k := range 20 {
		if k != 3 && !lost(k) {
			if err := rx.Packet(sent[k], g.fn); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(g.ifp) != 20 {
		t.Fatalf("%d packets, want 20", len(g.ifp))
	}
	for k := range 20 {
		if lost(k) {
			if g.ifp[k] != nil || g.seq[k] != uint16(65530+k) {
				t.Errorf("packet %d: % x seq %d, want lost", k, g.ifp[k], g.seq[k])
			}
			continue
		}
		expectIFP(t, &g, k, k, uint16(65530+k))
	}
	if rx.Recovered != 1 {
		t.Errorf("recovered %d, want 1", rx.Recovered)
	}
}

// TestUDPTLFECBurst checks 3 FEC messages in each packet, as Annex C
// has them, of 3 packets each: the receiver finds the order from
// packets that it has all of, then 3 lost in a row come back from the
// packet after them.
func TestUDPTLFECBurst(t *testing.T) {
	tx := NewUDPTLTx(ECFEC, 3, 3)
	rx := NewUDPTLRx()
	var g got
	for k := range 30 {
		b := mustPacket(t, tx, testIFP(k))
		if k < 20 || k > 22 {
			if err := rx.Packet(b, g.fn); err != nil {
				t.Fatal(err)
			}
		}
	}
	if rx.FECOrder != 1 {
		t.Errorf("order %d, want 1", rx.FECOrder)
	}
	if len(g.ifp) != 30 {
		t.Fatalf("%d packets, want 30", len(g.ifp))
	}
	for k := range 30 {
		expectIFP(t, &g, k, k, uint16(k))
	}
	if rx.Recovered != 3 {
		t.Errorf("recovered %d, want 3", rx.Recovered)
	}
}

// asteriskFEC returns a UDPTL packet as spandsp and Asterisk make it
// with FEC: sequence number seq of packets (each packet before at its
// own number), span packets in each of entries messages, and the first
// message from the oldest packets (the last one of Annex C).
func asteriskFEC(packets [][]byte, seq, span, entries int) []byte {
	b := []byte{byte(seq >> 8), byte(seq), byte(len(packets[seq]))}
	b = append(b, packets[seq]...)
	if seq < span*entries {
		entries = seq / span
		if seq < span {
			span = 0
		}
	}
	b = append(b, 0x80, 0x01, byte(span), byte(entries))
	for m := range entries {
		var fec []byte
		for i := seq + m - span*entries; i < seq+m; i += entries {
			for len(fec) < len(packets[i]) {
				fec = append(fec, 0)
			}
			for j, v := range packets[i] {
				fec[j] ^= v
			}
		}
		b = append(b, byte(len(fec)))
		b = append(b, fec...)
	}
	return b
}

// TestUDPTLFECOtherOrder checks FEC from spandsp or Asterisk (3
// messages of 3 packets, in the opposite order): a burst before the
// receiver knows the order is lost, not made up wrong; when it knows
// the order, a burst of 3 comes back.
func TestUDPTLFECOtherOrder(t *testing.T) {
	var packets [][]byte
	for k := range 40 {
		packets = append(packets, testIFP(k))
	}
	rx := NewUDPTLRx()
	var g got
	for k := range 40 {
		if (k >= 10 && k <= 12) || (k >= 30 && k <= 32) {
			continue
		}
		if err := rx.Packet(asteriskFEC(packets, k, 3, 3), g.fn); err != nil {
			t.Fatal(err)
		}
		if k == 9 && rx.FECOrder != 2 {
			t.Errorf("order %d at 9, want 2", rx.FECOrder)
		}
	}
	if len(g.ifp) != 40 {
		t.Fatalf("%d packets, want 40", len(g.ifp))
	}
	for k := range 40 {
		expectIFP(t, &g, k, k, uint16(k))
	}
	if rx.Recovered != 6 {
		t.Errorf("recovered %d, want 6", rx.Recovered)
	}

	// The order is not known yet: the lost packets stay lost.
	rx = NewUDPTLRx()
	var h got
	for k := range 12 {
		if k == 4 || k == 5 {
			continue
		}
		if err := rx.Packet(asteriskFEC(packets, k, 3, 3), h.fn); err != nil {
			t.Fatal(err)
		}
		if k == 6 && rx.FECOrder != 0 {
			t.Errorf("order %d at 6, want 0", rx.FECOrder)
		}
	}
	if len(h.ifp) != 12 || h.ifp[4] != nil || h.ifp[5] != nil || rx.Recovered != 0 || rx.FECOrder != 2 {
		t.Errorf("%d packets, recovered %d, order %d", len(h.ifp), rx.Recovered, rx.FECOrder)
	}
}

// fecPacket returns a UDPTL packet of sequence number seq: a primary
// IFP packet of one octet, then FEC of one packet a message and two
// messages of n octets each (a length of 128 or more in two octets,
// X.691 10.9).
func fecPacket(seq, n int) []byte {
	b := []byte{byte(seq >> 8), byte(seq), 1, byte(seq), 0x80, 0x01, 0x01, 0x02}
	for m := range 2 {
		b = putLen(b, n)
		b = append(b, bytes.Repeat([]byte{byte(0x55 + m)}, n)...)
	}
	return b
}

// TestUDPTLFECLongerThanAPacket checks that a FEC message longer than
// an IFP packet (GHSA-9v4x-q444-4332) is not compared with the packets
// that it covers, and makes no packet again.
func TestUDPTLFECLongerThanAPacket(t *testing.T) {
	rx := NewUDPTLRx()
	var g got
	for k := range 10 {
		if err := rx.Packet(fecPacket(k, 1), g.fn); err != nil {
			t.Fatal(err)
		}
	}
	if rx.FECOrder != 0 {
		t.Errorf("order %d", rx.FECOrder)
	}
	for _, b := range [][]byte{fecPacket(10, 1500), fecPacket(12, IFPMax+1)} {
		if err := rx.Packet(b, g.fn); err != nil {
			t.Fatal(err)
		}
	}
	if rx.Recovered != 0 || rx.FECOrder != 0 || len(g.ifp) != 13 || g.ifp[11] != nil {
		t.Errorf("recovered %d, order %d, %d packets", rx.Recovered, rx.FECOrder, len(g.ifp))
	}
}

// TestTPKT checks TPKT (7.1.3, RFC 1006): the header of 4 octets before
// each IFP packet, the packets back from the stream in pieces of any
// size, and the stream given up on a header of another version.
func TestTPKT(t *testing.T) {
	b, _ := TPKTEncode([]byte{0x06}, 600)
	expectBytes(t, "packet", b, []byte{0x03, 0x00, 0x00, 0x05, 0x06})
	if _, err := TPKTEncode([]byte{0x06}, 4); err == nil {
		t.Error("a packet longer than the room")
	}
	var stream []byte
	for k := range 10 {
		b, err := TPKTEncode(testIFP(k), 600)
		if err != nil || len(b) != len(testIFP(k))+4 {
			t.Fatal(err)
		}
		stream = append(stream, b...)
	}
	for _, piece := range []int{1, 3, 7, len(stream)} {
		var rx TPKTRx
		var g got
		for at := 0; at < len(stream); at += piece {
			if err := rx.Data(stream[at:min(at+piece, len(stream))], g.fn); err != nil {
				t.Fatal(err)
			}
		}
		if len(g.ifp) != 10 {
			t.Fatalf("pieces of %d: %d packets", piece, len(g.ifp))
		}
		for k := range 10 {
			expectBytes(t, "packet", g.ifp[k], testIFP(k))
			if g.seq[k] != uint16(k) {
				t.Errorf("seq %d", g.seq[k])
			}
		}
	}
	var rx TPKTRx
	var g got
	if rx.Data([]byte{0x02, 0x00, 0x00, 0x05, 0x06}, g.fn) == nil || rx.Data(stream, g.fn) == nil || len(g.ifp) != 0 {
		t.Error("a stream of another version was taken")
	}
}

// TestRTP checks RTP (9.2): the header (version 2, marker 0, the
// payload type, the sequence number, the timestamp, the SSRC), then the
// IFP packet. The receiver skips the CSRCs, an extension and the
// padding, gives a gap as lost packets, and does not use a packet again
// or a packet of another payload type.
func TestRTP(t *testing.T) {
	tx := RTPTx{PT: 96, SSRC: 0x11223344, Seq: 0xfffe, TS: 8000}
	b, _ := tx.Packet([]byte{0x06}, 600)
	expectBytes(t, "packet", b, []byte{0x80, 0x60, 0xff, 0xfe, 0x00, 0x00, 0x1f, 0x40, 0x11, 0x22, 0x33, 0x44, 0x06})
	if _, err := tx.Packet([]byte{0x06}, 12); err == nil {
		t.Error("a packet longer than the room")
	}
	sent := [][]byte{b}
	for k := 1; k < 6; k++ {
		tx.TS += 160
		b, _ := tx.Packet(testIFP(k), 600)
		sent = append(sent, b)
	}
	// Packet 2 with a CSRC, an extension of a word and 3 octets of
	// padding.
	p2 := sent[2]
	x := append([]byte{}, p2[:12]...)
	x[0] |= 0x30 | 1
	x = append(x, 1, 2, 3, 4, 0xbe, 0xde, 0x00, 0x01, 9, 9, 9, 9)
	x = append(x, p2[12:]...)
	sent[2] = append(x, 0, 0, 3)

	rx := NewRTPRx(96)
	var g got
	for _, k := range []int{0, 1, 2, 2, 5, 4} {
		if used, err := rx.Packet(sent[k], g.fn); err != nil || !used {
			t.Fatalf("packet %d: %v %v", k, used, err)
		}
	}
	if len(g.ifp) != 6 {
		t.Fatalf("%d packets", len(g.ifp))
	}
	expectBytes(t, "0", g.ifp[0], []byte{0x06})
	expectBytes(t, "1", g.ifp[1], testIFP(1))
	expectBytes(t, "2", g.ifp[2], testIFP(2))
	expectBytes(t, "5", g.ifp[5], testIFP(5))
	if g.ifp[3] != nil || g.ifp[4] != nil {
		t.Error("lost packets were delivered")
	}
	for k := range 6 {
		if g.seq[k] != uint16(0xfffe+k) {
			t.Errorf("seq %d", g.seq[k])
		}
	}
	other := append([]byte{}, sent[0]...)
	other[1] = 0 // PCMU
	if used, err := rx.Packet(other, g.fn); used || err != nil {
		t.Error("a packet of another payload type was used")
	}
	v1 := []byte{0x40, 0x60, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 6}
	if _, err := rx.Packet(v1, g.fn); err == nil {
		t.Error("RTP version 1 was taken")
	}
	if _, err := rx.Packet(v1[:12], g.fn); err == nil {
		t.Error("a packet without payload was taken")
	}
	if len(g.ifp) != 6 {
		t.Errorf("%d packets", len(g.ifp))
	}
}

// TestSDP checks T38FaxRateManagement and T38FaxUdpEC (Annex D.2.3,
// Table D.2).
func TestSDP(t *testing.T) {
	for _, c := range []struct {
		v    string
		tcp  bool
		want bool
	}{
		{"localTCF", false, true}, {"LOCALtcf", false, true},
		{"transferredTCF", false, false}, {"transferredTCF", true, false},
		{"", false, false}, {"", true, true}, {"other", true, true},
	} {
		if LocalTCF(c.v, c.tcp) != c.want {
			t.Errorf("LocalTCF(%q, %v) != %v", c.v, c.tcp, c.want)
		}
	}
	for v, want := range map[string]string{
		"t38UDPNoEC": "t38UDPNoEC", "T38UDPNOEC": "t38UDPNoEC",
		"t38UDPRedundancy": "t38UDPRedundancy", "t38UDPFEC": "t38UDPFEC",
		"T38UDPfec": "t38UDPFEC", "": "t38UDPRedundancy",
	} {
		if got := UDPECAnswer(v); got != want {
			t.Errorf("UDPECAnswer(%q) = %q", v, got)
		}
	}
	for v, want := range map[string]EC{
		"t38UDPFEC": ECFEC, "t38udpfec": ECFEC, "t38UDPRedundancy": ECRedundancy,
		"t38UDPNoEC": ECNone, "": ECNone,
	} {
		if got := UDPECTx(v); got != want {
			t.Errorf("UDPECTx(%q) = %v", v, got)
		}
	}
}

// BenchmarkUDPTL measures a packet through the sender and the receiver
// of UDPTL, with each error recovery. A fax call at 14400 bit/s sends
// about 50 packets a second.
func BenchmarkUDPTL(b *testing.B) {
	for _, c := range []struct {
		name string
		ec   EC
		m    int
	}{{"none", ECNone, 1}, {"redundancy", ECRedundancy, 1}, {"fec", ECFEC, 1}, {"fec3x3", ECFEC, 3}} {
		b.Run(c.name, func(b *testing.B) {
			tx, rx := NewUDPTLTx(c.ec, 3, c.m), NewUDPTLRx()
			ifp := bytes.Repeat([]byte{0x55}, 40)
			nop := func([]byte, uint16) {}
			k := 0
			for b.Loop() {
				pkt, _ := tx.Packet(ifp, 1500)
				// Each 10th packet is lost.
				if k++; k%10 != 0 {
					_ = rx.Packet(pkt, nop)
				}
			}
		})
	}
}
