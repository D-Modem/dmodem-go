// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package h245

import (
	"bytes"
	"testing"
)

// The encodings of an ASN.1 compiler (asn1tools of Python, aligned PER,
// the module of H.245), from link/test/link_test.cpp.
var (
	olcData = []byte{0x03, 0x40, 0x00, 0x00, 0x40, 0x00, 0x00, 0x40, 0xc5,
		0x01, 0x50, 0x41, 0x00, 0x7f, 0x00, 0x1c, 0x05, 0x03, 0x14, 0x01, 0x50,
		0x42, 0x00, 0x7f, 0x00, 0x1c, 0x00}
	olcAudio = []byte{0x03, 0x40, 0x00, 0x01, 0x40, 0x00, 0x01, 0x35, 0x80,
		0x00, 0x41, 0x00, 0x09, 0x02, 0x26, 0xb0, 0x00, 0x42, 0x00, 0x09, 0x02,
		0x00}
	// A data channel on 7 with no port, forwardLogicalChannelDependency
	// (an extension addition), N401 256, k 7, a 32-bit FCS.
	olcExt = []byte{0x03, 0x40, 0x00, 0x06, 0x90, 0x31, 0x40, 0x01, 0x50,
		0x42, 0x00, 0xff, 0x00, 0x0c, 0x00, 0x30, 0x02, 0x00, 0x02, 0x50, 0x31,
		0x40, 0x01, 0x50, 0x44, 0x00, 0xff, 0x00, 0x0c, 0x00}
	tcs = []byte{0x02, 0x00, 0x05, 0x06, 0x00, 0x08, 0x81, 0x75, 0x00, 0x01}
)

// msgOf returns a message of type t on channel lcn.
func msgOf(t Type, lcn uint16) Msg {
	m := NewMsg(t)
	m.LCN = lcn
	return m
}

// TestMessages checks the messages against the encodings of the
// compiler, and back.
func TestMessages(t *testing.T) {
	m := msgOf(Olc, 1)
	m.Ch.Port = 0
	m.Ch.MaxRate = 336
	if got := Encode(&m); !bytes.Equal(got, olcData) {
		t.Errorf("OpenLogicalChannel (data): % x", got)
	}
	var back Msg
	if !Decode(olcData, &back) || back.Type != Olc || back.LCN != 1 ||
		back.Ch.Port != 0 || back.Ch.Kind != Data ||
		back.Ch.Proto != V14Buffered || back.Ch.MaxRate != 336 ||
		back.Ch.Fwd != DefaultV76() || !back.Ch.HasRev || !back.Ch.Rev.ERM {
		t.Errorf("OpenLogicalChannel (data) read: %+v", back)
	}

	m.Ch.LCN = 2
	m.Ch.Port = 1
	m.Ch.Kind = Audio
	m.Ch.Fwd.ERM, m.Ch.Rev.ERM = false, false
	m.Ch.Fwd.N401, m.Ch.Rev.N401 = 10, 10
	if got := Encode(&m); !bytes.Equal(got, olcAudio) {
		t.Errorf("OpenLogicalChannel (audio): % x", got)
	}
	if !Decode(olcAudio, &back) || back.Ch.Kind != Audio || back.Ch.Frames != 1 ||
		back.Ch.Fwd.ERM || back.Ch.Fwd.N401 != 10 || back.Ch.Rev.ERM {
		t.Errorf("OpenLogicalChannel (audio) read: %+v", back)
	}

	cases := []struct {
		m    Msg
		want []byte
	}{
		{msgOf(OlcAck, 1), []byte{0x22, 0x80, 0x00, 0x00}},
		{msgOf(OlcReject, 2), []byte{0x23, 0x00, 0x00, 0x01, 0x20}},
		{msgOf(Clc, 1), []byte{0x04, 0x00, 0x00, 0x00, 0x80}},
		{msgOf(ClcAck, 1), []byte{0x23, 0x80, 0x00, 0x00}},
		{msgOf(TcsAck, 1), []byte{0x21, 0x80, 0x00}},
		{msgOf(TcsReject, 1), []byte{0x22, 0x00, 0x05, 0x00}},
	}
	cases[1].m.Cause = TypeNotSupported
	cases[2].m.LCSE = true
	cases[5].m.Seq = 5
	for _, c := range cases {
		if got := Encode(&c.m); !bytes.Equal(got, c.want) {
			t.Errorf("%v: % x, want % x", c.m.Type, got, c.want)
		}
		if !Decode(c.want, &back) || back.Type != c.m.Type || back.LCN != c.m.LCN ||
			back.Cause != c.m.Cause || back.Seq != c.m.Seq || back.LCSE != c.m.LCSE {
			t.Errorf("%v read: %+v", c.m.Type, back)
		}
	}
	if !Decode(tcs, &back) || back.Type != Tcs || back.Seq != 5 {
		t.Errorf("TerminalCapabilitySet: %+v", back)
	}

	// The user data of V.75: FI 133 first.
	u := UserData(&cases[0].m)
	if len(u) != 5 || u[0] != FIV75 {
		t.Errorf("user data % x", u)
	}
	if !FromUserData(u, &back) || back.Type != OlcAck {
		t.Errorf("user data read: %+v", back)
	}
	u[0] = 130
	if FromUserData(u, &back) {
		t.Error("user data without FI 133 read")
	}
}

// TestExtensions checks that the extension additions of a later encoder
// are passed over, and that a message cut short anywhere is not one.
func TestExtensions(t *testing.T) {
	var m Msg
	if !Decode(olcExt, &m) || m.Type != Olc || m.Ch.LCN != 7 || m.Ch.Port != -1 ||
		m.Ch.Kind != Data || m.Ch.Fwd.N401 != 256 || m.Ch.Fwd.Window != 7 ||
		m.Ch.Fwd.CRC != 32 || m.Ch.Rev.CRC != 32 {
		t.Errorf("OpenLogicalChannel with an extension addition: %+v", m)
	}
	for _, p := range [][]byte{olcData, olcExt} {
		for n := 0; n < len(p); n++ {
			if Decode(p[:n], &m) {
				t.Errorf("% x cut to %d octets read", p, n)
			}
		}
	}
}
