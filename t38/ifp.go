// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t38 has the packets of ITU-T T.38 (fax over IP) and their
// transports. It is a port of dsp/t38.cpp and dsp/t38.h of D-Modem.
//
// The IFP packets use the basic aligned PER of Annex A, in the encoding
// of the 1998 version (T38FaxVersion 0) and of the 2002 version (1 to
// 3). The transports are UDPTL (with redundancy or the parity FEC of
// Annex C), TPKT on TCP (7.1.3) and RTP (9.2).
//
// The octets of HDLC and T.4 data are the line bits with the first bit
// in the most significant bit (T.38 7.1.2). T.30 frames have the first
// bit in the least significant bit. Reverse changes one into the other.
package t38

import "errors"

// Indicator is a t30-indicator (T.38 Table 3). The values from
// IndV8Ansam are only in the 2002 version.
type Indicator int

// The indicators.
const (
	IndNoSignal Indicator = iota
	IndCNG
	IndCED
	IndV21Preamble
	IndV27_2400
	IndV27_4800
	IndV29_7200
	IndV29_9600
	IndV17_7200Short
	IndV17_7200Long
	IndV17_9600Short
	IndV17_9600Long
	IndV17_12000Short
	IndV17_12000Long
	IndV17_14400Short
	IndV17_14400Long
	IndV8Ansam
	IndV8Signal
	IndV34Cntl1200
	IndV34Pri
	IndV34CCRetrain
	IndV33_12000
	IndV33_14400
)

// DataType is the modulation of t30-data (T.38 Table 4). The values
// from DataV8 are only in the 2002 version.
type DataType int

// The data types.
const (
	DataV21 DataType = iota
	DataV27_2400
	DataV27_4800
	DataV29_7200
	DataV29_9600
	DataV17_7200
	DataV17_9600
	DataV17_12000
	DataV17_14400
	DataV8
	DataV34PriRate
	DataV34CC1200
	DataV34PriCh
	DataV33_12000
	DataV33_14400
)

// FieldType is a field-type (T.38 Table 5). The values from CMMessage
// are only in the 2002 version.
type FieldType int

// The field types.
const (
	HdlcData FieldType = iota
	HdlcSigEnd
	HdlcFcsOK
	HdlcFcsBad
	HdlcFcsOKSigEnd
	HdlcFcsBadSigEnd
	T4Data
	T4SigEnd
	CMMessage
	JMMessage
	CIMessage
	V34Rate
)

// MaxFields is the most fields that a packet can have.
const MaxFields = 8

// IFPMax is the longest IFP packet in octets.
const IFPMax = 512

// Field is a field of a data packet. Data is nil for a field without
// data.
type Field struct {
	Type FieldType
	Data []byte
}

// IFP is an IFP packet: an indicator, or the data of a modulation in
// fields.
type IFP struct {
	Data   bool // t30-data, else t30-indicator
	Type   int  // the Indicator, or the DataType of the data
	Fields []Field
}

// Indication returns the IFP packet of indicator ind.
func Indication(ind Indicator) IFP { return IFP{Type: int(ind)} }

// ErrEncode tells that a packet cannot be encoded in the version.
var ErrEncode = errors.New("t38: the packet cannot be encoded")

// ErrDecode tells that octets are not an IFP packet of the version.
var ErrDecode = errors.New("t38: not an IFP packet")

// The first values of the 2002 extensions.
const (
	indExt   = int(IndV8Ansam)
	dataExt  = int(DataV8)
	fieldExt = int(CMMessage)
)

// putExt puts the extension value v in 6 bits over the end of an octet:
// the low bits of the first octet (after flags), and the top 2 bits of
// the second.
func putExt(b []byte, flags byte, v int) []byte {
	return append(b, flags|byte(v>>2), byte((v&3)<<6))
}

// getExt returns the extension value of the 6 bits at b[0] and b[1].
func getExt(b []byte) int { return int(b[0])<<2&0x3c | int(b[1])>>6 }

// Encode returns p in the encoding of version (0: 1998, else 2002).
//
//   - version: the T38FaxVersion.
//
// It returns ErrEncode when the version does not have a value of p,
// when p has more than MaxFields fields, when a field without data is
// not the last one, or when the packet is longer than IFPMax.
func (p *IFP) Encode(version int) ([]byte, error) {
	b := make([]byte, 0, 16)
	if !p.Data {
		switch {
		case p.Type >= 0 && p.Type < indExt:
			return append(b, byte(p.Type<<1)), nil
		case version != 0 && p.Type <= int(IndV33_14400):
			return putExt(b, 0x20, p.Type-indExt), nil
		}
		return nil, ErrEncode
	}
	var present byte
	if len(p.Fields) > 0 {
		present = 0x80
	}
	switch {
	case p.Type >= 0 && p.Type < dataExt:
		b = append(b, present|0x40|byte(p.Type<<1))
	case version != 0 && p.Type <= int(DataV33_14400):
		b = putExt(b, present|0x60, p.Type-dataExt)
	default:
		return nil, ErrEncode
	}
	if present == 0 {
		return b, nil
	}
	if len(p.Fields) > MaxFields {
		return nil, ErrEncode
	}
	b = append(b, byte(len(p.Fields)))
	for k, f := range p.Fields {
		var fp byte
		if len(f.Data) > 0 {
			fp = 0x80
		}
		// So that the 1998 encoding never shares an octet.
		if fp == 0 && k != len(p.Fields)-1 {
			return nil, ErrEncode
		}
		switch {
		case f.Type < 0:
			return nil, ErrEncode
		case int(f.Type) < fieldExt:
			shift := 4
			if version != 0 {
				shift = 3
			}
			b = append(b, fp|byte(f.Type)<<shift)
		case version != 0 && f.Type <= V34Rate:
			b = putExt(b, fp|0x40, int(f.Type)-fieldExt)
		default:
			return nil, ErrEncode
		}
		if fp != 0 {
			n := len(f.Data) - 1
			b = append(b, byte(n>>8), byte(n))
			b = append(b, f.Data...)
		}
	}
	if len(b) > IFPMax {
		return nil, ErrEncode
	}
	return b, nil
}

// Decode returns the IFP packet in b, in the encoding of version. The
// data of its fields are slices of b.
//
//   - b: the octets of the packet.
//   - version: the T38FaxVersion.
//
// It returns ErrDecode when b is not an IFP packet of the version, or
// has more than MaxFields fields.
func Decode(b []byte, version int) (IFP, error) {
	var p IFP
	if len(b) < 1 {
		return p, ErrDecode
	}
	present := b[0]&0x80 != 0
	p.Data = b[0]&0x40 != 0
	at := 1
	if b[0]&0x20 != 0 {
		// An extension: 6 bits over the end of the octet.
		if version == 0 || len(b) < 2 {
			return p, ErrDecode
		}
		base := indExt
		if p.Data {
			base = dataExt
		}
		p.Type = base + getExt(b)
		at = 2
	} else {
		p.Type = int(b[0]>>1) & 0xf
	}
	if !p.Data {
		if present || p.Type > int(IndV33_14400) {
			return p, ErrDecode
		}
		return p, nil
	}
	if p.Type > int(DataV33_14400) {
		return p, ErrDecode
	}
	if !present {
		return p, nil
	}
	count, err := getLen(b, &at)
	if err != nil || count > MaxFields {
		return p, ErrDecode
	}
	p.Fields = make([]Field, count)
	half := false
	for k := range p.Fields {
		f := &p.Fields[k]
		if at >= len(b) {
			return p, ErrDecode
		}
		var fp bool
		switch {
		case version == 0 && half:
			// The low half of the octet that the field before left.
			fp = b[at]&0x08 != 0
			f.Type = FieldType(b[at] & 7)
			at++
			half = false
		case version == 0:
			fp = b[at]&0x80 != 0
			f.Type = FieldType(b[at]>>4) & 7
			if fp {
				at++
			} else {
				half = true
			}
		case b[at]&0x40 != 0:
			fp = b[at]&0x80 != 0
			if at+2 > len(b) {
				return p, ErrDecode
			}
			f.Type = FieldType(fieldExt + getExt(b[at:]))
			at += 2
		default:
			fp = b[at]&0x80 != 0
			f.Type = FieldType(b[at]>>3) & 7
			at++
		}
		if fp {
			if at+2 > len(b) {
				return p, ErrDecode
			}
			n := (int(b[at])<<8 | int(b[at+1])) + 1
			at += 2
			if at+n > len(b) {
				return p, ErrDecode
			}
			f.Data = b[at : at+n]
			at += n
		}
	}
	return p, nil
}

// Reverse puts the octets of in into out, with the bits of each octet
// in the opposite order. out and in can be the same slice.
//
//   - out: the destination, at least len(in) octets.
//   - in: the source octets.
func Reverse(out, in []byte) {
	for k, v := range in {
		v = v>>4 | v<<4
		v = (v&0xcc)>>2 | (v&0x33)<<2
		v = (v&0xaa)>>1 | (v&0x55)<<1
		out[k] = v
	}
}
