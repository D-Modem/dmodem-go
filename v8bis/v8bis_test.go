// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v8bis

import (
	"bytes"
	"reflect"
	"testing"
)

// TestMSEncoding checks an MS: the type and revision, the I field, the
// S field with the NPar(2) of the data mode in two octets (bits 7 and 8
// in the last), and back (the values of the C++ tests).
func TestMSEncoding(t *testing.T) {
	c := Caps{ID: IDV8 | IDACK1, Modes: ModeData, Data: DataV34 | DataV42}
	m := MsgOf(MS, c)
	e := m.Encode()
	if want := []byte{0x21, 0x89, 0x80, 0x80, 0x81, 0x02, 0xd0}; !bytes.Equal(e, want) {
		t.Fatalf("got % x, want % x", e, want)
	}
	back, ok := Decode(e)
	if !ok || back.Type != MS || back.Rev != Revision || CapsOf(&back) != c {
		t.Errorf("back %+v %v, caps %+v", back, ok, CapsOf(&back))
	}
}

// TestAckNak checks the messages of one octet, and a type that is not
// in Table 3.
func TestAckNak(t *testing.T) {
	a, n := MsgOf(ACK1, Caps{}), MsgOf(NAK3, Caps{})
	if !bytes.Equal(a.Encode(), []byte{0x24}) || !bytes.Equal(n.Encode(), []byte{0x2a}) {
		t.Errorf("ACK(1) % x, NAK(3) % x", a.Encode(), n.Encode())
	}
	if m, ok := Decode([]byte{0x18}); !ok || m.Type != NAK1 || m.Rev != 1 {
		t.Errorf("NAK(1): %+v %v", m, ok)
	}
	if _, ok := Decode([]byte{0x2f}); ok {
		t.Error("type 15 decoded")
	}
}

// TestTreeWithLevel3 checks a CL with an H.324 mode after the modes
// that we read (its SPar(2) and NPar(3)), SVD and data: the trees are
// read past what is not ours. A message cut short is not a message.
func TestTreeWithLevel3(t *testing.T) {
	m := Msg{Type: CL, Rev: Revision}
	m.ID = Tree{NPar1: []byte{IDV8}, SPar1: []byte{0x01}, Par2: []Par2{{NPar2: []byte{0x02}}}}
	m.S = Tree{NPar1: []byte{0}, SPar1: []byte{ModeData | ModeSVD | ModeH324}, Par2: []Par2{
		{NPar2: []byte{0x06, 0x30, 0x0f}},
		{NPar2: []byte{0x19, 0x02}},
		{NPar2: []byte{0x03}, SPar2: []byte{0x01}, NPar3: [][]byte{{0x05, 0x01}}},
	}}
	e := m.Encode()
	back, ok := Decode(e)
	if !ok || len(back.S.Par2) != 3 {
		t.Fatalf("back %+v %v", back, ok)
	}
	if !reflect.DeepEqual(back.S.Par2[2], m.S.Par2[2]) || !bytes.Equal(back.ID.Par2[0].NPar2, []byte{0x02}) {
		t.Errorf("level 3: %+v", back.S.Par2[2])
	}
	c := CapsOf(&back)
	if c.Data != DataV42|DataV42bis|DataV34|DataV32bis|DataV32|DataV22bis|DataV22|DataV21 ||
		c.SVD != SVDV70|SVDV34|SVDV32bis|SVDV42 {
		t.Errorf("caps %+v", c)
	}
	for n := 1; n < len(e); n++ {
		if _, ok := Decode(e[:n]); ok {
			t.Errorf("cut at %d: decoded", n)
		}
	}
}

// TestVARCBlock checks the V.ARC block with the test vectors of
// BinModem: a CL and the MS that selects V.ARC.
func TestVARCBlock(t *testing.T) {
	bmCL := []byte{0x22, 0xc9, 0x80, 0x80, 0x81, 0x23, 0xd0, 9, 0xff, 0xff, 4, 'B', 'i', 'n', 'M', 1, 0x05}
	m := MsgOf(CL, Caps{ID: IDV8 | IDACK1, Modes: ModeData, Data: DataTransparent | DataV42 | DataV34})
	m.AddVARC(0x05)
	if e := m.Encode(); !bytes.Equal(e, bmCL) {
		t.Errorf("CL % x", e)
	}
	back, ok := Decode(bmCL)
	if !ok || back.VARC() != 5 || CapsOf(&back).Data&DataNS == 0 {
		t.Errorf("back %v %d", ok, back.VARC())
	}
	if back, _ := Decode(bmCL[:len(bmCL)-1]); back.VARC() != -1 {
		t.Error("a short block found")
	}
	noNS := bytes.Clone(bmCL)
	noNS[1] = 0x89
	if back, _ := Decode(noNS); back.VARC() != -1 {
		t.Error("a block found without IDNS")
	}
	ms := MsgOf(MS, Caps{ID: IDACK1, Modes: ModeData, Data: DataTransparent})
	ms.AddVARC(0)
	if want := []byte{0x21, 0xc8, 0x80, 0x80, 0x81, 0xe1, 9, 0xff, 0xff, 4, 'B', 'i', 'n', 'M', 1, 0}; !bytes.Equal(ms.Encode(), want) {
		t.Errorf("MS % x", ms.Encode())
	}
}
