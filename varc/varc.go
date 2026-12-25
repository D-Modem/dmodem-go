// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package varc is V.ARC, the wideband mode of BinModem: its block in
// V.8, the capabilities and the agreement of its handshake, the framing
// layer, the link layer, and the direct modes V.ARC/G.711 and
// V.ARC/L16, in which the numbers of a SIP call are the data. It is a
// port of dsp/varc.cpp of the C++ modem, which D-Modem wrote from its
// own specification (docs/varc-spec-details.md). It has no BinModem
// code.
package varc

import (
	"bytes"
	"hash/crc32"

	"github.com/D-Modem/dmodem-go/link"
)

// CRC16 returns the 16-bit FCS of V.42 and X.25 of p (CRC-16/CCITT,
// reflected, start 0xFFFF, the ones complement), to send low octet
// first.
func CRC16(p []byte) uint16 {
	fcs := uint16(0xFFFF)
	for _, c := range p {
		fcs = link.FCS16Add(fcs, c)
	}
	return ^fcs
}

// CRC32 returns the 32-bit FCS of V.42 of p (reflected 0xEDB88320,
// start 0xFFFFFFFF, the ones complement), to send low octet first. It
// is the CRC of IEEE 802.3.
func CRC32(p []byte) uint32 { return crc32.ChecksumIEEE(p) }

// The V.ARC block in V.8 (section 3).

// V8Octets is the number of octets of the block in a V.8 menu: the
// category octet and 16 extension octets (3.2).
const V8Octets = 17

// V8TwoWire is the bit of the flags of the block that tells that the
// modem was set to one pair of wires (VARC2W, ...). The handshake does
// not use it.
const V8TwoWire = 0x04

// blockHead is the start of the 10 octets of the block (3.1): the
// length, the country code, the provider code "BinM" and the edition.
var blockHead = [9]byte{0x09, 0xFF, 0xFF, 0x04, 'B', 'i', 'n', 'M', 0x01}

// V8Block returns the block with flags as the category octet 0x0F and
// the 16 extension octets of a V.8 menu (3.2).
//
//   - flags: bits 0 and 1 the modulation (Mod), bit 2 V8TwoWire.
func V8Block(flags byte) []byte {
	var f [10]byte
	copy(f[:], blockHead[:])
	f[9] = flags
	out := make([]byte, 0, V8Octets)
	out = append(out, 0x0F)
	for b := 0; b < 80; b += 5 {
		var v uint16
		for i := range 5 {
			v |= uint16(f[(b+i)/8]>>((b+i)%8)&1) << i
		}
		out = append(out, byte(0x10|v&7|(v>>3&3)<<6))
	}
	return out
}

// V8Find finds a V.ARC block of edition 1 in the octets of a CM or JM
// (the category octets and their extension octets). It returns its
// flags and true when there is one.
//
//   - msg: the octets of the menu.
func V8Find(msg []byte) (flags byte, ok bool) {
	for i, c := range msg {
		if c&0x1F != 0x0F {
			continue
		}
		// the five bits of each extension octet, into octets
		var f [64]byte
		nb := 0
		for j := i + 1; j < len(msg) && msg[j]&0x38 == 0x10 && nb+5 <= 8*len(f); j++ {
			v := msg[j]&7 | msg[j]>>6&3<<3
			for k := range 5 {
				f[nb/8] |= (v >> k & 1) << (nb % 8)
				nb++
			}
		}
		// the blocks: length, country, provider, the rest
		nf := nb / 8
		for p := 0; p < nf && f[p] != 0; p += int(f[p]) + 1 {
			if p+1+int(f[p]) > nf {
				break
			}
			if f[p] == 9 && bytes.Equal(f[p:p+9], blockHead[:]) {
				return f[p+9], true
			}
		}
	}
	return 0, false
}

// The messages of the handshake and the agreement (4.3 to 4.5).

// The message types in bits 0 to 3 of the first octet of a message.
const (
	MsgMS     = 0x1
	MsgCL     = 0x2
	MsgACK    = 0x4
	MsgNAK    = 0x8
	MsgAGAIN  = 0xD
	MsgSLOWED = 0xE
)

// Line is the line in bits 2 and 3 of octet 0 of the capabilities.
type Line uint8

// The lines.
const (
	LineWave Line = iota // a sound card, or another line with a waveform
	LineL16              // a SIP call with 16-bit linear samples
	LineALaw             // a SIP call in G.711 A-law
	LineULaw             // a SIP call in G.711 mu-law
)

// Mod is the modulation in octet 1 of the capabilities and in the
// selected mode.
type Mod uint8

// The modulations.
const (
	ModDMT Mod = iota // multicarrier (VARC)
	ModQAM            // VARCQ
	ModPCM            // VARCP
)

// The bits of the selected mode, and NoMode for no agreement.
const (
	SelTwoWire = 0x04
	SelDirect  = 0x08
	SelLocked  = 0x10
	NoMode     = 0xFF
)

// CapsOctets is the number of octets of the capabilities.
const CapsOctets = 12

// Caps are the capabilities of one modem (4.4).
type Caps struct {
	TwoWire  bool
	Line     Line
	Fit      uint8
	Mod      Mod
	Channels uint8
	RxRate   uint32 // the rate at which it hears, Hz
	TxRate   uint32 // the rate at which it sends, Hz
	Baud     uint32 // the baud that it asks for, 0 for any
}

// DefaultCaps returns the capabilities of a modem on a waveform line
// at 8000 Hz: multicarrier, one channel, any baud.
func DefaultCaps() Caps { return Caps{Channels: 1, RxRate: 8000, TxRate: 8000} }

// Encode returns the CapsOctets octets of the capabilities.
func (c *Caps) Encode() []byte {
	out := make([]byte, CapsOctets)
	if c.TwoWire {
		out[0] = 1
	}
	out[0] |= byte(c.Line&3)<<2 | (c.Fit&15)<<4
	out[1] = byte(c.Mod)
	out[2] = c.Channels
	for i := range 3 {
		out[3+i] = byte(c.RxRate >> (8 * i))
		out[6+i] = byte(c.TxRate >> (8 * i))
		out[9+i] = byte(c.Baud >> (8 * i))
	}
	return out
}

// DecodeCaps returns the capabilities of the CapsOctets octets at p. It
// returns false when a receiver must reject them: bit 1 of octet 0 set,
// or an unknown modulation.
func DecodeCaps(p []byte) (Caps, bool) {
	if len(p) < CapsOctets || p[0]&2 != 0 || p[1] > byte(ModPCM) {
		return Caps{}, false
	}
	three := func(at int) uint32 { return uint32(p[at]) | uint32(p[at+1])<<8 | uint32(p[at+2])<<16 }
	return Caps{
		TwoWire: p[0]&1 != 0, Line: Line(p[0] >> 2 & 3), Fit: p[0] >> 4, Mod: Mod(p[1]),
		Channels: p[2], RxRate: three(3), TxRate: three(6), Baud: three(9),
	}, true
}

// PairRates returns the rate of a direction between an end at a
// samples/s and an end at b (4.5, rules 1 and 2): the lower, and a over
// the lower. It returns false when the higher is not a whole number of
// times the lower, or more than 16 times.
func PairRates(a, b uint32) (low, times uint32, ok bool) {
	lo, hi := min(a, b), max(a, b)
	if lo == 0 || hi%lo != 0 || hi/lo > 16 {
		return 0, 0, false
	}
	return lo, a / lo, true
}

// Agree returns the selected mode octet that the two sets of
// capabilities give (4.5), the same at the two ends; NoMode when there
// is no agreement.
//
//   - own: the capabilities of this end.
//   - far: those of the far end.
func Agree(own, far Caps) byte {
	sendHz, sendTimes, ok1 := PairRates(own.TxRate, far.RxRate)
	hearHz, hearTimes, ok2 := PairRates(own.RxRate, far.TxRate)
	if !ok1 || !ok2 {
		return NoMode
	}
	mod := ModDMT
	if own.Mod == far.Mod {
		mod = own.Mod
	}
	able := own.RxRate == own.TxRate && far.RxRate == far.TxRate
	packets := own.Line != LineWave && far.Line != LineWave
	direct := own.Line != LineWave && own.Line == far.Line && sendTimes == 1 && hearTimes == 1 && sendHz == hearHz
	g711 := func(l Line) bool { return l == LineALaw || l == LineULaw }
	locked := mod == ModPCM && g711(own.Line) && g711(far.Line) && sendTimes == 1 && hearTimes == 1 &&
		sendHz == 8000 && hearHz == 8000 && own.Baud == 0 && far.Baud == 0
	sel := byte(mod)
	if able && !packets {
		sel |= SelTwoWire
	}
	if direct {
		sel |= SelDirect
	}
	if locked {
		sel |= SelLocked
	}
	return sel
}

// Message returns the octets of a message of the handshake before its
// FCS: the first octet (the type and revision 1), the capabilities (CL,
// MS), then the selected mode (MS).
//
//   - typ: the message type.
//   - caps: the capabilities of CL and MS (nil for the others).
//   - sel: the selected mode of MS.
func Message(typ byte, caps *Caps, sel byte) []byte {
	m := []byte{typ | 0x10}
	if caps != nil && (typ == MsgCL || typ == MsgMS) {
		m = append(m, caps.Encode()...)
		if typ == MsgMS {
			m = append(m, sel)
		}
	}
	return m
}
