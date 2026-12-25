// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The INFO frames of phase 2 (10.1.2.3/V.34): 4 fill bits (ones), the
// frame sync 01110010, the fields from bit 12, a CRC over the fields
// and 4 fill bits. A frame is one bit a byte, in time order. This is a
// port of the INFO parts of dsp/dp_v34.cpp.

// The lengths of the INFO frames up to the end of their CRC, in bits.
const (
	Info0Len  = 29 + 16 // INFO0 (Table 14/V.34)
	Info1cLen = 89 + 16 // INFO1c (Table 15/V.34)
	Info1aLen = 50 + 16 // INFO1a (Table 16/V.34)
	InfohLen  = 31 + 16 // INFOh (Table 22/V.34)
)

// infoSync is the frame sync of an INFO frame, the first bit in bit 7.
const infoSync = 0x72

// InfoStart returns b, emptied, with the fill bits and the frame sync.
func InfoStart(b []byte) []byte {
	b = putBits(b[:0], 0xF, 4)
	return putBits(b, 0x4E, 8) // (01110010 from the left)
}

// InfoEnd adds the CRC of the fields (most significant bit first) and
// the fill bits to the frame b.
func InfoEnd(b []byte) []byte {
	b = putBitsMSB(b, CRCBits(b[12:], 0xFFFF), 16)
	return putBits(b, 0xF, 4)
}

// InfoCRCOK tells whether the frame b (from its first fill bit) has a
// good CRC at bit crcPos.
func InfoCRCOK(b []byte, crcPos int) bool {
	if len(b) < crcPos+16 {
		return false
	}
	return uint32(Field(reversed(b[crcPos:crcPos+16]), 0, 16)) == CRCBits(b[12:crcPos], 0xFFFF)
}

// InfoSyncOK tells whether the bits 4 to 11 of b are the frame sync.
func InfoSyncOK(b []byte) bool {
	for k := 0; k < 8; k++ {
		if b[4+k] != (infoSync>>(7-k))&1 {
			return false
		}
	}
	return true
}

// reversed returns the bits of b in the other order.
func reversed(b []byte) []byte {
	r := make([]byte, len(b))
	for i, x := range b {
		r[len(b)-1-i] = x
	}
	return r
}

// field returns the bits first to last of b, the first the least
// significant.
func field(b []byte, first, last int) int { return Field(b, first, last-first+1) }

// Info0 is an INFO0 (Table 14/V.34). Bits 26 and 27 are V.92 and short
// phase 2 as INFO0a has them (Table 16/V.92).
type Info0 struct {
	Rates     int  // bits 12:18: the symbol rates and carriers
	Allow3429 bool // bit 19
	PowerRed  bool // bit 20
	MaxDiff   int  // bits 21:23: the most difference of symbol rates
	CME       bool // bit 24
	C1664     bool // bit 25: 1664 point constellations
	Clock     int  // bits 26:27
	Ack       bool // bit 28: the remote's INFO0 was received
	V92       bool
	Short2    bool
	// INFO0d's (Table 7/V.90), from ParseD
	P2Power    int  // phase 2 at -6 - n dBm0
	MaxPower   int  // the most power in data mode: -0.5 - n/2 dBm0
	CodecPower bool // the power at the codec
	ALaw       bool
	Up3429     bool // upstream at 3429 baud
}

// Parse reads the INFO0 frame b.
func (i *Info0) Parse(b []byte) {
	*i = Info0{
		Rates: field(b, 12, 18), Allow3429: b[19] != 0, PowerRed: b[20] != 0,
		MaxDiff: field(b, 21, 23), CME: b[24] != 0, C1664: b[25] != 0,
		Clock: field(b, 26, 27), Ack: b[28] != 0, V92: b[26] != 0, Short2: b[27] != 0,
	}
}

// ParseD reads the INFO0d frame b of the V.90 digital modem (Table
// 7/V.90): INFO0's bits and its powers, law and upstream 3429. Its bits
// 26 and 27 are short phase 2 and V.92 (Table 15/V.92).
func (i *Info0) ParseD(b []byte) {
	i.Parse(b)
	i.P2Power = field(b, 29, 32)
	i.MaxPower = field(b, 33, 37)
	i.CodecPower = b[38] != 0
	i.ALaw = b[39] != 0
	i.Up3429 = b[40] != 0
	i.Short2, i.V92 = b[26] != 0, b[27] != 0
}

// Info0dLen is the length of INFO0d (and V.90's INFO0a as the digital
// modem receives it), its sync and CRC included.
const Info0dLen = 42 + 16

// MakeInfo0a returns the INFO0a of the V.90 analogue modem in b: INFO0
// as MakeInfo0 makes it, with V.92 and the request for the short phase
// 2 in bits 26 and 27 (Table 16/V.92) when v92.
func MakeInfo0a(b []byte, rates int, ack, v92, short2 bool) []byte {
	b = InfoStart(b)
	b = putBits(b, uint32(rates), 8)
	b = putBits(b, 0, 1) // power reduction
	b = putBits(b, 0, 3) // symbol rate difference
	b = putBits(b, 0, 1) // CME
	b = putBits(b, 1, 1) // 1664 point constellations
	b = putBits(b, b2u(v92), 1)
	b = putBits(b, b2u(v92 && short2), 1)
	b = putBits(b, b2u(ack), 1)
	return InfoEnd(b)
}

// MakeInfo1aV90 returns the INFO1a of the V.90 analogue modem in b
// (Table 9/V.90): no power reduction, no MD, the 2 point train's Ucode
// uinfo, the upstream symbol rate baud, 6 (V.90) for the downstream.
func MakeInfo1aV90(b []byte, uinfo, baud int) []byte {
	b = InfoStart(b)
	b = putBits(b, 0, 6)
	b = putBits(b, 0, 7) // no MD
	b = putBits(b, uint32(uinfo), 7)
	b = putBits(b, 0, 2)
	b = putBits(b, uint32(baud), 3)
	b = putBits(b, 6, 3)
	b = putBits(b, 0, 10) // frequency offset
	return InfoEnd(b)
}

// MakeInfo1aV92 returns the INFO1a of the V.92 analogue modem that asks
// for PCM upstream in b (Table 18/V.92): the precoder's and prefilter's
// fewest coefficients, no MD, the 2 point train's Ucode uinfo, 8000
// symbols a second both ways.
func MakeInfo1aV92(b []byte, uinfo int) []byte {
	b = InfoStart(b)
	b = putBits(b, 0, 2) // p1, z2
	b = putBits(b, 0, 2) // Ltot 192
	b = putBits(b, 0, 2) // Lmax 128
	b = putBits(b, 0, 7) // no MD
	b = putBits(b, uint32(uinfo), 7)
	b = putBits(b, 0, 2)
	b = putBits(b, 6, 3)
	b = putBits(b, 6, 3)
	b = putBits(b, 0x3FF, 10)
	return InfoEnd(b)
}

// MakeInfo0 returns our INFO0 in b: all symbol rates (or those of rates,
// bits 12:19), 1664 point constellations, no power reduction, no CME,
// the internal clock. ack acknowledges the remote's INFO0.
func MakeInfo0(b []byte, rates int, ack bool) []byte {
	return MakeInfo0X(b, rates, ack, false, 0, false)
}

// MakeInfo0X returns our INFO0 in b as MakeInfo0, with bits 20 to 24 of
// x2: x2's server sets power reduction, a difference of 6 and CME; its
// client power reduction, and a difference of 6 to offer symmetric x2.
//
//   - powerRed: bit 20, power reduction.
//   - diff: bits 21:23, the most difference of symbol rates.
//   - cme: bit 24.
func MakeInfo0X(b []byte, rates int, ack, powerRed bool, diff int, cme bool) []byte {
	b = InfoStart(b)
	b = putBits(b, uint32(rates), 8)
	b = putBits(b, b2u(powerRed), 1)
	b = putBits(b, uint32(diff), 3)
	b = putBits(b, b2u(cme), 1)
	b = putBits(b, 1, 1) // 1664 point constellations
	b = putBits(b, 0, 2) // internal clock
	b = putBits(b, b2u(ack), 1)
	return InfoEnd(b)
}

// MakeX2Marker returns x2's client's marker in b, in place of L1, L2
// and INFO1c: 7 bits, the carrier (bit 0) and its symbol rate (bits 4
// to 6).
func MakeX2Marker(b []byte, m int) []byte {
	b = InfoStart(b)
	b = putBits(b, uint32(m), 7)
	return InfoEnd(b)
}

// X2MarkerLen is the length of x2's marker, its sync and CRC included.
const X2MarkerLen = 19 + 16

// The powers of the V.90 digital modem's INFO0d (Table 7/V.90).
const (
	V90P2Power  = 8  // phase 2 at -6 - n dBm0
	V90MaxPower = 23 // the most power in data mode: -0.5 - n/2 dBm0
)

// MakeInfo0d returns the INFO0d of the V.90 digital modem in b (Table
// 7/V.90, Table 15/V.92): INFO0 as MakeInfo0 makes it, then the powers
// of phase 2 and of the data mode, and the law.
//
//   - rates: our symbol rates and carriers, bits 12:19.
//   - ack: we received the remote's INFO0.
//   - alaw: the network is A-law.
//   - short2: we ask for V.92's short phase 2 (bit 26).
//   - v92: we have V.92 (bit 27).
func MakeInfo0d(b []byte, rates int, ack, alaw, short2, v92 bool) []byte {
	b = InfoStart(b)
	b = putBits(b, uint32(rates), 8)
	b = putBits(b, 0, 1)           // power reduction
	b = putBits(b, 0, 3)           // symbol rate difference
	b = putBits(b, 0, 1)           // CME
	b = putBits(b, 1, 1)           // 1664 point constellations
	b = putBits(b, b2u(short2), 1) // short phase 2
	b = putBits(b, b2u(v92), 1)
	b = putBits(b, b2u(ack), 1)
	b = putBits(b, V90P2Power, 4)
	b = putBits(b, V90MaxPower, 5)
	b = putBits(b, 0, 1) // the power at the terminals
	b = putBits(b, b2u(alaw), 1)
	b = putBits(b, 1, 1) // upstream at 3429
	b = putBits(b, 0, 1)
	return InfoEnd(b)
}

// Info1Rate is one symbol rate of an INFO1c.
type Info1Rate struct {
	High    bool // the high carrier
	Preemph int  // the pre-emphasis filter
	MaxRate int  // the most data rate, in 2400 bit/s steps
}

// Info1c is the caller's INFO1c (Table 15/V.34).
type Info1c struct {
	PowerRed, AddPowerRed, MD int
	R                         [NBauds]Info1Rate
	FreqOffset                int
}

// Parse reads the INFO1c frame b.
func (i *Info1c) Parse(b []byte) {
	i.PowerRed = field(b, 12, 14)
	i.AddPowerRed = field(b, 15, 17)
	i.MD = field(b, 18, 24)
	for k := range i.R {
		o := 25 + 9*k
		i.R[k] = Info1Rate{High: b[o] != 0, Preemph: field(b, o+1, o+4), MaxRate: field(b, o+5, o+8)}
	}
	i.FreqOffset = field(b, 79, 88)
}

// MakeInfo1c returns our INFO1c in b: at each symbol rate the most rate
// that the probing allows (rate, 0: none) and its pre-emphasis, the
// low carrier; no MD, no power reduction. With
// pcmUp, it is V.92's INFO1d (Table 17/V.92): bit 70, the carrier bit of
// 3429, offers PCM upstream. fo is the frequency offset field (K56flex's
// analogue modem marks it).
func MakeInfo1c(b []byte, rate, preemph [NBauds]int, pcmUp bool, fo int) []byte {
	b = InfoStart(b)
	b = putBits(b, 0, 3)
	b = putBits(b, 0, 3)
	b = putBits(b, 0, 7) // no MD
	for i := range NBauds {
		pe := 0
		if rate[i] != 0 {
			pe = preemph[i]
		}
		// the low carrier (3429 in INFO1d: PCM upstream)
		b = putBits(b, b2u(pcmUp && i == Baud3429), 1)
		b = putBits(b, uint32(pe), 4)
		b = putBits(b, uint32(rate[i]), 4)
	}
	b = putBits(b, uint32(fo), 10) // frequency offset
	return InfoEnd(b)
}

// Info1a is the answerer's INFO1a (Table 16/V.34).
type Info1a struct {
	PowerRed, AddPowerRed, MD int
	High                      bool // the caller's carrier
	Preemph                   int  // the caller's pre-emphasis
	MaxRate                   int  // the most the answerer receives (N)
	BaudAC                    int  // answerer to caller
	BaudCA                    int  // caller to answerer
	UInfo                     int  // V.90: bits 25:31 when BaudCA is 6
	FreqOffset                int
}

// Parse reads the INFO1a frame b.
func (i *Info1a) Parse(b []byte) {
	i.PowerRed = field(b, 12, 14)
	i.AddPowerRed = field(b, 15, 17)
	i.MD = field(b, 18, 24)
	i.BaudAC = field(b, 34, 36)
	i.BaudCA = field(b, 37, 39)
	// (V.90 and V.92: the analogue modem's carrier in bit 33)
	if i.BaudCA == 6 {
		i.High = b[33] != 0
		i.UInfo = field(b, 25, 31)
	} else {
		i.High = b[25] != 0
		i.UInfo = 0
	}
	i.Preemph = field(b, 26, 29)
	i.MaxRate = field(b, 30, 33)
	i.FreqOffset = field(b, 40, 49)
}

// MakeInfo1a returns the answerer's INFO1a in b: the symbol rates, the
// caller's carrier and pre-emphasis, and the most we receive (N); no
// MD, no power reduction. fo is the frequency offset field (K56flex's
// digital modem marks it).
func MakeInfo1a(b []byte, high bool, preemph, maxRate, baudAC, baudCA, fo int) []byte {
	b = InfoStart(b)
	b = putBits(b, 0, 3)
	b = putBits(b, 0, 3)
	b = putBits(b, 0, 7) // no MD
	b = putBits(b, b2u(high), 1)
	b = putBits(b, uint32(preemph), 4)
	b = putBits(b, uint32(maxRate), 4)
	b = putBits(b, uint32(baudAC), 3)
	b = putBits(b, uint32(baudCA), 3)
	b = putBits(b, uint32(fo), 10)
	return InfoEnd(b)
}

// Infoh is the recipient's INFOh of half-duplex (Table 22/V.34).
type Infoh struct {
	PowerRed, Trn int
	High          bool
	Preemph, Baud int
	Trn16         bool
}

// Parse reads the INFOh frame b.
func (i *Infoh) Parse(b []byte) {
	*i = Infoh{PowerRed: field(b, 12, 14), Trn: field(b, 15, 21), High: b[22] != 0,
		Preemph: field(b, 23, 26), Baud: field(b, 27, 29), Trn16: b[30] != 0}
}

// b2u returns 1 for true.
func b2u(v bool) uint32 {
	if v {
		return 1
	}
	return 0
}

// Info0Allows tells whether the INFO0 bits 12:19 (rates) allow the
// symbol rate b; for a transmitter on the high carrier (high 1) or the
// low one (0), or either (-1, as for a receiver).
func Info0Allows(rates, b, high int) bool {
	switch b {
	case Baud2743:
		return rates&0x01 != 0
	case Baud2800:
		return rates&0x02 != 0
	case Baud3429:
		return rates&0x04 != 0 && (high < 0 || rates&0x80 != 0)
	case Baud3000:
		return rates&[3]int{0x18, 0x08, 0x10}[high+1] != 0
	case Baud3200:
		return rates&[3]int{0x60, 0x20, 0x40}[high+1] != 0
	}
	return true
}

// CallerCarrier returns the carrier that the caller can send on at the
// symbol rate b (INFO0c bits 15:18): 0 low (if it can), 1 high, -1
// neither.
func CallerCarrier(rates, b int) int {
	if b != Baud3000 && b != Baud3200 {
		return 0
	}
	low := 0x20
	if b == Baud3000 {
		low = 0x08
	}
	switch {
	case rates&low != 0:
		return 0
	case rates&(low<<1) != 0:
		return 1
	}
	return -1
}

// MaxRateOfBaud is the most N (2400 bit/s steps) at each symbol rate
// (Table 10/V.34).
var MaxRateOfBaud = [NBauds]int{9, 11, 11, 12, 13, 14}

// MinRate returns the least N at the symbol rate b (Table 10/V.34): 2400
// bit/s only at 2400 baud, 4800 at the others.
func MinRate(b int) int {
	n := 1
	for n < 14 && rates[b][n-1].b == 0 {
		n++
	}
	return n
}

// RateAllowed tells whether the symbol rate b has the data rate n * 2400
// bit/s (Table 10/V.34).
func RateAllowed(b, n int) bool { return n >= 1 && n <= 14 && rates[b][n-1].b != 0 }

// MakeInfoh returns the recipient's INFOh in b (Table 22/V.34): no
// power reduction, TRN of trn (in 35 ms units), the carrier and the
// symbol rate baud of the source's transmitter, no pre-emphasis, and a
// 4 point TRN.
func MakeInfoh(b []byte, trn int, high bool, baud int) []byte {
	b = InfoStart(b)
	b = putBits(b, 0, 3)
	b = putBits(b, uint32(trn), 7)
	b = putBits(b, b2u(high), 1)
	b = putBits(b, 0, 4)
	b = putBits(b, uint32(baud), 3)
	b = putBits(b, 0, 1)
	return InfoEnd(b)
}
