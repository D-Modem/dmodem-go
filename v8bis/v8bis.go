// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package v8bis has the messages of ITU-T V.8 bis (11/2000): the
// identification and selection of a common mode of operation before
// V.8. It is a port of the message part of dsp/v8bis.cpp. The signals
// and the line coding of the messages are in package pump.
//
// A message (clause 8) has a type and a revision, then for MS, CL and
// CLR the identification field (I) and the standard information field
// (S), each a tree of parameters (8.2) with its delimiting bits, and the
// non-standard field.
package v8bis

// The message types (Table 3).
const (
	MS   = 1
	CL   = 2
	CLR  = 3
	ACK1 = 4
	ACK2 = 5
	NAK1 = 8
	NAK2 = 9
	NAK3 = 10
	NAK4 = 11
)

// Revision is our revision (Table 4).
const Revision = 2

// MaxInfo is the largest information field (9.10).
const MaxInfo = 64

// The NPar(1) bits of the I field (Table 5-1).
const (
	IDV8      = 0x01
	IDShortV8 = 0x02
	IDMore    = 0x04
	IDACK1    = 0x08
	IDNS      = 0x40
)

// The SPar(1) bits of the S field, octet 1 (Table 6-2a).
const (
	ModeData = 0x01
	ModeSVD  = 0x02
	ModeH324 = 0x04
	ModeV18  = 0x08
	ModeT30  = 0x10
	ModeTel  = 0x20
	ModeT101 = 0x40
)

// The NPar(2) bits of the data mode (Tables 6-3a to 6-3d), six bits an
// octet, the lowest in the first octet.
const (
	DataTransparent = 1 << 0
	DataV42         = 1 << 1
	DataV42bis      = 1 << 2
	DataV14         = 1 << 3
	DataT120        = 1 << 4
	DataNS          = 1 << 5
	DataT84         = 1 << 6
	DataT434        = 1 << 7
	DataV80         = 1 << 8
	DataV34         = 1 << 10
	DataV32bis      = 1 << 11
	DataV32         = 1 << 12
	DataV22bis      = 1 << 13
	DataV22         = 1 << 14
	DataV21         = 1 << 15
	DataV90A        = 1 << 16
	DataV90D        = 1 << 17
	DataV91         = 1 << 18
	DataV92A        = 1 << 19
	DataV92D        = 1 << 20
	// DataMods are the modulations of the data mode.
	DataMods = DataV34 | DataV32bis | DataV32 | DataV22bis | DataV22 | DataV21 |
		DataV90A | DataV90D | DataV91 | DataV92A | DataV92D
)

// The NPar(2) bits of simultaneous voice and data (Tables 6-4a to
// 6-4c), as for the data mode.
const (
	SVDV70         = 1 << 0
	SVDV61         = 1 << 1
	SVDV34         = 1 << 3
	SVDV32bis      = 1 << 4
	SVDNS          = 1 << 5
	SVDTransparent = 1 << 6
	SVDV42         = 1 << 7
	SVDV42bis      = 1 << 8
	SVDV14         = 1 << 9
	SVDT120        = 1 << 10
	SVDHDLC        = 1 << 11
	SVDT84         = 1 << 12
	SVDT434        = 1 << 13
	SVDV76         = 1 << 14
)

// Par2 is a level 2 block of a tree: its NPar(2) and SPar(2) octets (6
// bits each), and one NPar(3) block for each bit of SPar(2).
type Par2 struct {
	NPar2, SPar2 []byte
	NPar3        [][]byte
}

// Tree is a tree of parameters (8.2, Figure 7): the octets of the
// level 1 blocks (7 bits each, without the delimiter), and one level 2
// block for each bit of SPar(1), in the order of the bits.
type Tree struct {
	NPar1, SPar1 []byte
	Par2         []Par2
}

// putBlock appends a block: the octets with bits data bits each, the
// delimiting bit delim and the bit extra in the last. An empty block is
// one octet with no parameters.
func putBlock(out, b []byte, bits uint, delim, extra byte) []byte {
	mask := byte(1<<bits - 1)
	n := max(len(b), 1)
	for i := range n {
		var o byte
		if len(b) > 0 {
			o = b[i] & mask
		}
		if i == n-1 {
			o |= delim | extra
		}
		out = append(out, o)
	}
	return out
}

// Encode appends the tree to out and returns it.
//
//   - out: the octets so far.
func (t *Tree) Encode(out []byte) []byte {
	out = putBlock(out, t.NPar1, 7, 0x80, 0)
	out = putBlock(out, t.SPar1, 7, 0x80, 0)
	for _, p := range t.Par2 {
		spars := len(p.SPar2) > 0
		// NPar(2) alone: bits 7 and 8 in its last octet
		extra := byte(0x80)
		if spars {
			extra = 0
		}
		out = putBlock(out, p.NPar2, 6, 0x40, extra)
		if !spars {
			continue
		}
		extra = 0x80
		if len(p.NPar3) > 0 {
			extra = 0
		}
		out = putBlock(out, p.SPar2, 6, 0x40, extra)
		for k, b := range p.NPar3 {
			extra = 0
			if k == len(p.NPar3)-1 {
				extra = 0x80
			}
			out = putBlock(out, b, 6, 0x40, extra)
		}
	}
	return out
}

// getBlock reads a block that ends with the bit delim. It returns the
// octets (bits data bits each), the last octet, the position after the
// block, and false when p ends first.
func getBlock(p []byte, pos int, bits uint, delim byte) (b []byte, last byte, next int, ok bool) {
	mask := byte(1<<bits - 1)
	for pos < len(p) {
		o := p[pos]
		pos++
		b = append(b, o&mask)
		if o&delim != 0 {
			return b, o, pos, true
		}
	}
	return b, 0, pos, false
}

// setBits returns the number of bits set in the octets of b.
func setBits(b []byte) int {
	k := 0
	for _, o := range b {
		for ; o != 0; o &= o - 1 {
			k++
		}
	}
	return k
}

// DecodeTree reads a tree at pos in p. It returns the position after
// it, and false when p ends before the tree does.
//
//   - p: the octets.
//   - pos: where the tree starts.
func DecodeTree(p []byte, pos int) (t Tree, next int, ok bool) {
	var last byte
	if t.NPar1, _, pos, ok = getBlock(p, pos, 7, 0x80); !ok {
		return t, pos, false
	}
	if t.SPar1, _, pos, ok = getBlock(p, pos, 7, 0x80); !ok {
		return t, pos, false
	}
	for range setBits(t.SPar1) {
		var q Par2
		if q.NPar2, last, pos, ok = getBlock(p, pos, 6, 0x40); !ok {
			return t, pos, false
		}
		if last&0x80 == 0 {
			if q.SPar2, last, pos, ok = getBlock(p, pos, 6, 0x40); !ok {
				return t, pos, false
			}
			m := 0
			if last&0x80 == 0 {
				m = setBits(q.SPar2)
			}
			for range m {
				var b []byte
				if b, last, pos, ok = getBlock(p, pos, 6, 0x40); !ok {
					return t, pos, false
				}
				q.NPar3 = append(q.NPar3, b)
				if last&0x80 != 0 {
					break
				}
			}
		}
		t.Par2 = append(t.Par2, q)
	}
	return t, pos, true
}

// Msg is a message: its type and revision, the trees of the I and S
// fields (empty for an ACK and a NAK), and the non-standard field as it
// is on the line (8.5: blocks, each with its length octet first; empty
// when the NPar(1) of the I field has no IDNS).
type Msg struct {
	Type, Rev byte
	ID, S     Tree
	NS        []byte
}

// hasFields tells that a message type has the I and S fields: an ACK
// and a NAK have the type and revision octet alone (8.3.3, 8.4.1).
func hasFields(t byte) bool { return t == MS || t == CL || t == CLR }

// Encode returns the message as an information field (no FCS).
func (m *Msg) Encode() []byte {
	out := []byte{m.Type&0x0f | m.Rev&0x0f<<4}
	if hasFields(m.Type) {
		out = m.ID.Encode(out)
		out = m.S.Encode(out)
		out = append(out, m.NS...)
	}
	return out
}

// Decode reads an information field. It returns false when the field is
// short or its type is not in Table 3.
//
//   - p: the information field.
func Decode(p []byte) (m Msg, ok bool) {
	if len(p) == 0 {
		return m, false
	}
	m.Type, m.Rev = p[0]&0x0f, p[0]>>4
	if TypeName(m.Type) == "?" {
		return m, false
	}
	if !hasFields(m.Type) {
		return m, true
	}
	pos := 1
	if m.ID, pos, ok = DecodeTree(p, pos); !ok {
		return m, false
	}
	if m.S, pos, ok = DecodeTree(p, pos); !ok {
		return m, false
	}
	if len(m.ID.NPar1) > 0 && m.ID.NPar1[0]&IDNS != 0 {
		m.NS = append([]byte(nil), p[pos:]...)
	}
	return m, true
}

// TypeName returns the name of a message type for the log, "?" for a
// type that is not in Table 3.
//
//   - t: the type.
func TypeName(t byte) string {
	switch t {
	case MS:
		return "MS"
	case CL:
		return "CL"
	case CLR:
		return "CLR"
	case ACK1:
		return "ACK(1)"
	case ACK2:
		return "ACK(2)"
	case NAK1:
		return "NAK(1)"
	case NAK2:
		return "NAK(2)"
	case NAK3:
		return "NAK(3)"
	case NAK4:
		return "NAK(4)"
	}
	return "?"
}

// sixBits returns the bits of v in octets of six bits, as few as hold
// the highest bit set (one at least).
func sixBits(v uint32) []byte {
	var b []byte
	for {
		b = append(b, byte(v&0x3f))
		if v >>= 6; v == 0 {
			return b
		}
	}
}

// ofSixBits is the reverse of sixBits.
func ofSixBits(b []byte) uint32 {
	var v uint32
	for i := 0; i < len(b) && i < 5; i++ {
		v |= uint32(b[i]&0x3f) << (6 * i)
	}
	return v
}

// Caps are what a CL or CLR says that a station has, or what an MS
// selects: the NPar(1) of the I field (IDV8 ...), the first SPar(1)
// octet of the S field (ModeData ...), and the NPar(2) of the data mode
// and of SVD.
type Caps struct {
	ID, Modes byte
	Data, SVD uint32
}

// MsgOf returns a message of a type with the caps c.
//
//   - t: the type.
//   - c: the caps.
func MsgOf(t byte, c Caps) Msg {
	m := Msg{Type: t, Rev: Revision}
	if !hasFields(t) {
		return m
	}
	m.ID.NPar1 = []byte{c.ID & 0x7f}
	m.ID.SPar1 = []byte{0} // the analogue PSTN
	m.S.NPar1 = []byte{0}
	m.S.SPar1 = []byte{c.Modes & 0x7f}
	// a level 2 block for each mode, in the order of their bits
	for bit := byte(1); bit < 0x80; bit <<= 1 {
		if c.Modes&bit == 0 {
			continue
		}
		var p Par2
		switch bit {
		case ModeData:
			p.NPar2 = sixBits(c.Data)
		case ModeSVD:
			p.NPar2 = sixBits(c.SVD)
		default:
			p.NPar2 = []byte{0}
		}
		m.S.Par2 = append(m.S.Par2, p)
	}
	return m
}

// CapsOf returns the caps of a message (what it has of them).
//
//   - m: the message.
func CapsOf(m *Msg) Caps {
	var c Caps
	if len(m.ID.NPar1) > 0 {
		c.ID = m.ID.NPar1[0]
	}
	if len(m.S.SPar1) == 0 {
		return c
	}
	c.Modes = m.S.SPar1[0]
	k := 0
	for bit := byte(1); bit < 0x80; bit <<= 1 {
		if c.Modes&bit == 0 {
			continue
		}
		if k >= len(m.S.Par2) {
			break
		}
		p := m.S.Par2[k]
		k++
		switch bit {
		case ModeData:
			c.Data = ofSixBits(p.NPar2)
		case ModeSVD:
			c.SVD = ofSixBits(p.NPar2)
		}
	}
	return c
}

// VARCBlock is the size of the V.ARC block in the non-standard field
// (that of BinModem): the length 9, the country 0xff 0xff, the length 4
// of the provider code, "BinM", the edition 1 and the flags (bits 0 and
// 1 the modulation: 0 multicarrier, 1 QAM, 2 PCM; bit 2 two wires).
const VARCBlock = 10

// varcHead is the V.ARC block up to its flags.
var varcHead = [VARCBlock - 1]byte{9, 0xff, 0xff, 4, 'B', 'i', 'n', 'M', 1}

// AddVARC adds the V.ARC block with flags to m: the block at the end of
// the NS field, IDNS in the I field and DataNS in the data mode (if m
// has it).
//
//   - flags: the flags of the block.
func (m *Msg) AddVARC(flags byte) {
	m.NS = append(append(m.NS, varcHead[:]...), flags)
	if len(m.ID.NPar1) == 0 {
		m.ID.NPar1 = []byte{0}
	}
	m.ID.NPar1[0] |= IDNS
	// the data mode is the first level 2 block when it is there
	if len(m.S.SPar1) > 0 && m.S.SPar1[0]&ModeData != 0 && len(m.S.Par2) > 0 {
		d := &m.S.Par2[0].NPar2
		if len(*d) == 0 {
			*d = []byte{0}
		}
		(*d)[0] |= DataNS
	}
}

// VARC returns the flags of the first V.ARC block of edition 1 in the
// NS field of m, or -1 when it has none.
func (m *Msg) VARC() int {
	for at := 0; at < len(m.NS); {
		n := int(m.NS[at])
		if at+1+n > len(m.NS) {
			return -1
		}
		// (edition 1 has the flags after its head; a later edition can
		// have more)
		if n >= VARCBlock-1 && string(m.NS[at+1:at+VARCBlock-1]) == string(varcHead[1:]) {
			return int(m.NS[at+VARCBlock-1])
		}
		at += 1 + n
	}
	return -1
}
