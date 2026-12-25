// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"fmt"
	"math"
	"sort"

	"github.com/D-Modem/dmodem-go/link"
)

// This file has the capabilities of V.cvm (Annex A), its INFO and MP
// messages (Annex B) and the message mode that they go in (9.2.3): P20,
// or V.21's FSK, an HDLC frame sent twice. It is a port of
// dsp/vcvm_msg.cpp.

// FieldOctets is the number of octets of the information field (Table
// A.1). A later DCE's field may have more, which this one passes over.
const FieldOctets = 2

// The non-standard facilities: the identifier octet before the field,
// and the T.35 country and provider codes that the field follows
// (placeholders until an implementer's own, Annex A.1 a).
const (
	NSFID        = 0x43
	T35Country   = 0xB5
	T35Provider0 = 0x00
	T35Provider1 = 0x00
)

// Caps is the information field (Table A.1).
type Caps struct {
	Version int
	Fs16    bool // the signal interface at 16000 Hz
	Fax     bool // Annex C
	Rings   bool // the amplitude loading, 10.11
	Wide    bool // wideband, the 200 (and 300) Hz combs
	Wide400 bool // wideband, the 400 Hz comb
	DPSK8   bool
	Sym22   bool // the 22.5 ms symbol
	Quick   bool // quick start, 10.10
	Param   bool // the parametric mode, 10.6
}

// DefaultCaps returns the field of a DCE with no setting.
func DefaultCaps() Caps {
	return Caps{Version: 1, Rings: true, DPSK8: true, Sym22: true, Param: true}
}

// Modes returns octet 2 of the field: the bits of the modes, its two
// top bits set.
func (c *Caps) Modes() uint8 {
	m := uint8(0xC0)
	for _, f := range []struct {
		on  bool
		bit uint8
	}{{c.Wide, 0x20}, {c.Wide400, 0x10}, {c.DPSK8, 0x08}, {c.Sym22, 0x04}, {c.Quick, 0x02}, {c.Param, 0x01}} {
		if f.on {
			m |= f.bit
		}
	}
	return m
}

// Encode writes the octets of the field to o: the version, 16000 Hz,
// fax and rings (bits 2 and 1 are 0), then the modes. Octet 1 bit 1 is
// always 0: with it set, the field in a V.8 bis non-standard block
// would read as K56flex's to a K56flex client (Annex A.2).
func (c *Caps) Encode(o []byte) {
	o[0] = byte((c.Version&7)<<5) | b2u8(c.Fs16, 0x10) | b2u8(c.Fax, 0x08) | b2u8(c.Rings, 0x04)
	o[1] = c.Modes()
}

// b2u8 returns bit if on, else 0.
func b2u8(on bool, bit uint8) uint8 {
	if on {
		return bit
	}
	return 0
}

// DecodeCaps returns the field of the octets o (2 or more; of another
// version: version 1 and the bits that it knows).
func DecodeCaps(o []byte) Caps {
	return Caps{Version: 1, Fs16: o[0]&0x10 != 0, Fax: o[0]&0x08 != 0, Rings: o[0]&0x04 != 0,
		Wide: o[1]&0x20 != 0, Wide400: o[1]&0x10 != 0, DPSK8: o[1]&0x08 != 0,
		Sym22: o[1]&0x04 != 0, Quick: o[1]&0x02 != 0, Param: o[1]&0x01 != 0}
}

// Fs returns the rate of the signal interface.
func (c *Caps) Fs() int {
	if c.Fs16 {
		return 16000
	}
	return 8000
}

// NSFBuild returns the octets of the non-standard facilities: the
// country, the provider, 'C' and the field.
func NSFBuild(c *Caps) []byte {
	o := []byte{T35Country, T35Provider0, T35Provider1, NSFID, 0, 0}
	c.Encode(o[4:])
	return o
}

// nsfAt tells that the identifier and a field that reads as one are at
// i: a version, the reserved bit (octet 1 bit 1) clear, the robust and
// narrowband modes there.
func nsfAt(p []byte, i int) bool {
	return i+2 < len(p) && p[i] == NSFID && p[i+1]>>5 != 0 && p[i+1]&1 == 0 && p[i+2]&0xC0 == 0xC0
}

// NSFFind returns the field in the octets of non-standard facilities:
// after a country code and a two octet provider code, or anywhere after
// the country's.
func NSFFind(p []byte) (Caps, bool) {
	at := -1
	if nsfAt(p, 3) {
		at = 3
	}
	for i := 1; at < 0 && i+2 < len(p); i++ {
		if nsfAt(p, i) {
			at = i
		}
	}
	if at < 0 {
		return Caps{}, false
	}
	return DecodeCaps(p[at+1:]), true
}

// V8NS returns V.8's non-standard facilities category for CM and JM
// (6.6/V.8): the category octet (0x0F), then the NS field (its length,
// the T.35 country code, the length of the provider code, the provider
// code, then the identifier and the information field) in extension
// octets of five bits each (b0-b2 and b6-b7), the bits of the field
// least significant first: 14 octets.
func V8NS(c *Caps) []byte {
	// the NS field: K + L + M + 1, the country (K = 1), L = 2, the
	// provider, the identifier and the field (M = 1 + its octets)
	const nf = 1 + 4 + 1 + FieldOctets
	nsf := NSFBuild(c)
	f := make([]byte, nf)
	f[0] = nf - 1
	f[1] = nsf[0]
	f[2] = 2
	copy(f[3:], nsf[1:])
	out := []byte{0x0F}
	for b := 0; b < nf*8; b += 5 {
		v := 0
		for i := 0; i < 5 && b+i < nf*8; i++ {
			v |= int(f[(b+i)/8]>>((b+i)%8)&1) << i
		}
		out = append(out, byte(0x10|v&7|(v>>3&3)<<6))
	}
	return out
}

// V8Find returns the information field among the octets of a CM or a
// JM.
func V8Find(msg []byte) (Caps, bool) {
	for i := range msg {
		if msg[i]&0x1F != 0x0F {
			continue
		}
		// the five bits of each extension octet, into octets
		var f [64]byte
		nb := 0
		for j := i + 1; j < len(msg) && msg[j]&0x38 == 0x10 && nb+5 <= 8*len(f); j++ {
			v := int(msg[j]&7) | int(msg[j]>>6&3)<<3
			for k := range 5 {
				f[nb/8] |= byte(v>>k&1) << (nb % 8)
				nb++
			}
		}
		// the NS blocks: length, country (two octets after 0xFF), the
		// length of the provider code, the provider code, information
		nf := nb / 8
		for p := 0; p < nf && f[p] != 0; p += int(f[p]) + 1 {
			e := p + 1 + int(f[p])
			if e > nf {
				break
			}
			q := p + 2
			if f[p+1] == 0xFF {
				q = p + 3
			}
			if q >= e {
				continue
			}
			q += 1 + int(f[q])
			if q+3 <= e && f[q] == NSFID {
				inf := f[q:e]
				// the checks of nsfAt, on the field alone
				if inf[1]>>5 != 0 && inf[1]&1 == 0 && inf[2]&0xC0 == 0xC0 {
					return DecodeCaps(inf[1:]), true
				}
			}
		}
	}
	return Caps{}, false
}

// The mode set of +CVM (Table 12-1), and two bits of ours.
const (
	MRobust  = 1
	MNarrow  = 2
	MWide    = 4
	M8DPSK   = 8
	MRings   = 16
	MParam   = 32
	MAll     = 63
	MSym22   = 64  // not +CVM's: both have the 22.5 ms symbol
	MWide400 = 128 // nor this: both have the W400 comb
)

// CapsFor returns the information field of this DCE for the mode set
// of +CVM (M*) at the rate fs of the signal interface.
func CapsFor(modes, fs int) Caps {
	c := DefaultCaps()
	c.Fs16 = fs == 16000
	c.Wide = c.Fs16 && modes&MWide != 0
	c.Wide400 = c.Wide
	c.DPSK8 = modes&M8DPSK != 0
	c.Rings = modes&MRings != 0
	c.Param = modes&MParam != 0
	return c
}

// Allowed returns what both DCEs have and the mode set allows, as M*
// bits.
func Allowed(own, peer *Caps, modes int) int {
	a := modes & (MRobust | MNarrow)
	w := modes&MWide != 0 && own.Fs16 && peer.Fs16
	if w && own.Wide && peer.Wide {
		a |= MWide
	}
	if w && own.Wide400 && peer.Wide400 {
		a |= MWide400
	}
	if own.DPSK8 && peer.DPSK8 {
		a |= modes & M8DPSK
	}
	if own.Rings && peer.Rings {
		a |= modes & MRings
	}
	if own.Param && peer.Param {
		a |= modes & MParam
	}
	if own.Sym22 && peer.Sym22 {
		a |= MSym22
	}
	return a
}

// Info0 is INFO0 (Table B.1).
type Info0 struct {
	Modes       uint8  // octet 2 of the information field
	Combs       uint16 // bit c: the comb of code c is probed
	QuickOffer  bool
	QuickAccept bool
	Rings       bool // octet 3 bit 5: the amplitude rings allowed (where both have them)
	V44Dict     bool // octet 3 bit 4: V.44's preset dictionary of Annex E (11.1)
	Zstd        bool // octet 3 bit 3: zstd (Annex F)
	Level       int  // the transmit level, 0.5 dB below -9 dBFS
}

// DefaultInfo0 returns INFO0 with no setting.
func DefaultInfo0() Info0 { return Info0{Rings: true, Level: 6} }

// Encode returns the 4 octets of INFO0: the modes, the combs probed,
// the quick start and rings bits, the level.
func (i *Info0) Encode() []byte {
	o := make([]byte, 4)
	o[0] = i.Modes
	for c := range 8 {
		if i.Combs&(1<<c) != 0 {
			o[1] |= 0x80 >> c
		}
	}
	o[2] = b2u8(i.Combs&0x100 != 0, 0x80) | b2u8(i.QuickOffer, 0x40) | b2u8(i.QuickAccept, 0x20) |
		b2u8(i.Rings, 0x10) | b2u8(i.V44Dict, 0x08) | b2u8(i.Zstd, 0x04)
	o[3] = byte(min(max(i.Level, 0), 255))
	return o
}

// Decode takes INFO0 from the octets o. It returns false if they are
// too short or not one.
func (i *Info0) Decode(o []byte) bool {
	if len(o) < 4 || o[0]&0xC0 != 0xC0 {
		return false
	}
	*i = Info0{Modes: o[0]}
	for c := range 8 {
		if o[1]&(0x80>>c) != 0 {
			i.Combs |= 1 << c
		}
	}
	if o[2]&0x80 != 0 {
		i.Combs |= 0x100
	}
	i.QuickOffer = o[2]&0x40 != 0
	i.QuickAccept = o[2]&0x20 != 0
	i.Rings = o[2]&0x10 != 0
	i.V44Dict = o[2]&0x08 != 0
	i.Zstd = o[2]&0x04 != 0
	i.Level = int(o[3])
	return true
}

// L2 tells that L2 is probed.
func (i *Info0) L2() bool { return i.Modes&0x04 != 0 }

// L3 tells that L3 is probed.
func (i *Info0) L3() bool { return i.Modes&0x01 != 0 }

// The kinds of a loading.
const (
	KindNone  = iota // no data mode
	KindComb         // a comb
	KindParam        // the parametric mode
)

// Loading is what INFO1 and MP ask for.
type Loading struct {
	Kind  int
	Code  int  // the comb
	Sym22 bool // its 22.5 ms symbol
	P10   bool // the 10 ms symbol of the parametric mode
	Rate  int  // the code rate: 0 1/2, 1 3/4, 2 7/8
	Tones int  // the tones of the comb (N)
	Load  Load
}

// SymMs returns the symbol period in ms.
func (l *Loading) SymMs() float64 {
	switch {
	case l.Kind == KindParam && l.P10:
		return 10
	case l.Kind == KindParam:
		return 20
	case l.Sym22:
		return 22.5
	}
	return 20
}

// Bits returns the bits that a symbol carries (4 parametric, 0 none).
func (l *Loading) Bits() int {
	switch l.Kind {
	case KindComb:
		return l.Load.Bits(l.Tones)
	case KindParam:
		return 4
	}
	return 0
}

// RawBps returns the line rate before the code, bit/s.
func (l *Loading) RawBps() int { return lrint(float64(l.Bits()) * 1000 / l.SymMs()) }

// CodedBps returns the raw rate times k / 32, bit/s.
func (l *Loading) CodedBps() int { return l.RawBps() * l.K() / 32 }

// K returns the information octets of a codeword of 32.
func (l *Loading) K() int {
	switch l.Rate {
	case 2:
		return 28
	case 1:
		return 24
	}
	return 16
}

// Loaded returns the tones loaded (0 parametric).
func (l *Loading) Loaded() int {
	if l.Kind == KindComb {
		return l.Load.Loaded(l.Tones)
	}
	return 0
}

// String returns the loading as the logs show it: the comb or the
// symbol, the tones, the rate before the code and the code rate.
func (l *Loading) String() string {
	names := [9]string{"N200", "N300", "N400", "W200", "W300", "W400", "S200", "S300", "S400"}
	rates := [3]string{"1/2", "3/4", "7/8"}
	switch l.Kind {
	case KindNone:
		return "no data mode"
	case KindParam:
		p := "P20"
		if l.P10 {
			p = "P10"
		}
		return fmt.Sprintf("%s, %d bit/s, rate %s", p, l.RawBps(), rates[l.Rate])
	}
	d8, r := 0, 0
	for k := range l.Tones {
		if l.Load.Phase[k] == 3 {
			d8++
		}
		if l.Load.Ring[k] != 0 {
			r++
		}
	}
	s22 := ""
	if l.Sym22 {
		s22 = " 22.5 ms"
	}
	return fmt.Sprintf("%s%s, %d of %d tones (%d 8-DPSK, %d with rings), %d bit/s, rate %s",
		names[l.Code%9], s22, l.Loaded(), l.Tones, d8, r, l.RawBps(), rates[l.Rate])
}

// putFields puts the 2 bit fields of the tones v from octet o on, from
// bit 8.
func putFields(o []byte, v []uint8) {
	for i := range v {
		o[i/4] |= (v[i] & 3) << (6 - 2*(i%4))
	}
}

// getField returns the 2 bit field of tone i from octet o on.
func getField(o []byte, i int) int { return int(o[i/4]>>(6-2*(i%4))) & 3 }

// Mp is INFO1 and MP (Table B.2).
type Mp struct {
	Ack     bool // MP only
	Retrain bool // MP only, octet 2 bit 8: the DCE asks for a retrain
	RTT     int  // the round trip delay, 10 ms; 255 unknown
	L       Loading
}

// Encode returns the octets of INFO1 or MP: 5, and one or two octets of
// 2 bit fields for each 4 tones.
func (m *Mp) Encode() []byte {
	l := &m.L
	per := 0
	switch {
	case l.Kind == KindParam && l.P10:
		per = 2
	case l.Kind != KindParam && l.Sym22:
		per = 1
	}
	n := 0
	if l.Kind == KindComb {
		n = l.Tones
	}
	rg := false
	ph, rs := make([]uint8, n), make([]uint8, n)
	for k := range n {
		switch l.Load.Phase[k] {
		case 2:
			ph[k] = 1
		case 3:
			ph[k] = 2
		}
		if ph[k] != 0 {
			rs[k] = l.Load.Ring[k]
		}
		rg = rg || rs[k] != 0
	}
	nb := (n + 3) / 4
	o := make([]byte, 5+2*nb)
	o[0] = b2u8(m.Ack, 0x80) | byte(per<<5) | byte((l.Rate&3)<<3)
	o[1] = b2u8(m.Retrain, 0x80)
	o[2] = byte(min(max(m.RTT, 0), 255))
	if l.Kind == KindComb {
		o[3] = byte((l.Code & 15) << 4)
	}
	o[3] |= b2u8(l.Kind == KindParam, 0x08) | b2u8(rg, 0x04)
	o[4] = byte(n)
	putFields(o[5:], ph)
	if rg {
		putFields(o[5+nb:], rs)
		return o
	}
	return o[:5+nb]
}

// Decode takes INFO1 or MP from the octets o. It returns false if they
// are malformed or the comb and its tones do not agree.
func (m *Mp) Decode(o []byte) bool {
	if len(o) < 5 {
		return false
	}
	*m = Mp{Ack: o[0]&0x80 != 0, Retrain: o[1]&0x80 != 0, RTT: int(o[2])}
	per, rate := int(o[0]>>5&3), int(o[0]>>3&3)
	if rate == 3 || per == 3 {
		return false
	}
	l := &m.L
	l.Rate = rate
	n := int(o[4])
	if o[3]&0x08 != 0 {
		if per == 1 {
			return false
		}
		l.Kind, l.P10 = KindParam, per == 2
		return true
	}
	if n == 0 {
		return true // no data mode
	}
	if per == 2 {
		return false
	}
	l.Kind, l.Code, l.Sym22 = KindComb, int(o[3]>>4), per == 1
	bandFs := [3]int{8000, 16000, 32000}
	var c Comb
	if l.Code > 8 || c.Init(l.Code, bandFs[l.Code/3], l.Sym22) != nil || c.Tones != n {
		return false
	}
	l.Tones = n
	nb := (n + 3) / 4
	rg := o[3]&0x04 != 0
	need := 5 + nb
	if rg {
		need += nb
	}
	if len(o) < need {
		return false
	}
	for k := range n {
		f := getField(o[5:], k)
		if f == 3 {
			return false
		}
		if f != 0 {
			l.Load.Phase[k] = uint8(f + 1)
		}
		if rg {
			r := getField(o[5+nb:], k)
			if r == 3 {
				return false
			}
			if f != 0 {
				l.Load.Ring[k] = uint8(r)
			}
		}
	}
	return true
}

// Msg is one received transmission of the message mode.
type Msg struct {
	Octets     []byte // the first copy whose FCS checked
	OK         bool   // there was one
	Start, End int    // of the signal, samples received
}

// v21Ch are V.21's channels: mark and space, Hz.
var v21Ch = [2][2]float64{{980, 1180}, {1650, 1850}}

// msgBits returns the bits of a message: lead octets of flags, its
// frame twice with a flag between, the closing flags.
func msgBits(m []byte, lead int) []uint8 {
	sent := 0
	tx := link.HdlcTx{Next: func(buf []byte) int {
		if sent == 2 {
			return -1
		}
		sent++
		return copy(buf, m)
	}}
	tx.Start(64, 8*lead, 16)
	var out []uint8
	for b := tx.Bit(); b != link.HdlcBitEnd; b = tx.Bit() {
		out = append(out, uint8(b))
	}
	return out
}

// MsgTx is the transmitter of the message mode.
type MsgTx struct {
	fs      int
	param   bool
	calling bool
	ptx     ParamTx
	ph      float64 // the phase of the FSK
	clk     float64 // its bit clock
}

// Init sets the transmitter.
//
//   - fs: 8000 or 16000 Hz.
//   - param: P20, else V.21's FSK.
//   - calling: the channel of V.21 of the calling DCE, else of the
//     answering one.
func (x *MsgTx) Init(fs int, param, calling bool) error {
	if fs != 8000 && fs != 16000 {
		return ErrComb
	}
	*x = MsgTx{fs: fs, param: param, calling: calling}
	if param {
		return x.ptx.Init(fs, false, -15)
	}
	return nil
}

// Send appends a message (its octets) to out: P20's preamble, or flags,
// then its frame twice and flags. P20 sends whole symbols; V.21 sends
// at -12 dBFS, phase continuous.
func (x *MsgTx) Send(m []byte, out []float32) []float32 {
	lead := 4
	if x.param {
		lead = 2
	}
	b := msgBits(m, lead)
	if x.param {
		// to whole symbols with the bits of a flag
		for i := 0; len(b)%4 != 0; i++ {
			b = append(b, uint8(0x7e>>(i%8)&1))
		}
		t := x.ptx.Sps()
		at := len(out)
		out = append(out, make([]float32, 8*t+len(b)/4*t)...)
		x.ptx.Preamble(out[at:])
		at += 8 * t
		for i := 0; i < len(b); i += 4 {
			x.ptx.Data(b[i:], out[at:])
			at += t
		}
		return out
	}
	ch := v21Ch[1]
	if x.calling {
		ch = v21Ch[0]
	}
	a := 32767 * math.Pow(10, -12/20.0) * math.Sqrt2
	inc := 300 / float64(x.fs)
	for _, bit := range b {
		f := ch[1]
		if bit != 0 {
			f = ch[0]
		}
		w := 2 * math.Pi * f / float64(x.fs)
		for x.clk < 1 {
			x.ph = math.Mod(x.ph+w, 2*math.Pi)
			out = append(out, float32(a*math.Cos(x.ph)))
			x.clk += inc
		}
		x.clk--
	}
	return out
}

// FskRx is V.21's FSK as the message mode receives it: two filters
// matched over 80 per cent of the bit (the detector of Appendix I), the
// bit clock from the zero crossings of the difference of their
// magnitudes.
type FskRx struct {
	fs     int
	w      int
	wm, ws float64   // rad a sample
	pm, ps float64   // the phases of the mixers
	buf    []float64 // the products, 4 a sample
	pos    int
	sum    [4]float64
	phase  float64 // the bit clock: a bit at 1
	inc    float64
	last   float64
	n      uint32
	acq    int // crossings since the resync
}

// Init sets the two filters and the bit clock at 0.
//
//   - mark, space: the frequencies in Hz.
//   - fs: the rate.
func (r *FskRx) Init(mark, space float64, fs int) {
	w := lrint(0.8 * float64(fs) / 300)
	*r = FskRx{fs: fs, w: w, wm: 2 * math.Pi * mark / float64(fs), ws: 2 * math.Pi * space / float64(fs),
		buf: make([]float64, w*4), inc: 300 / float64(fs)}
}

// Resync acquires the bit clock anew: a signal begins.
func (r *FskRx) Resync() { r.acq = 0 }

// Run takes a sample and returns the bit decided at its centre (1 if
// the magnitude of the mark is the greater), or -1.
func (r *FskRx) Run(x float32) int {
	xf := float64(x)
	v := [4]float64{xf * math.Cos(r.pm), -xf * math.Sin(r.pm), xf * math.Cos(r.ps), -xf * math.Sin(r.ps)}
	r.pm = math.Mod(r.pm+r.wm, 2*math.Pi)
	r.ps = math.Mod(r.ps+r.ws, 2*math.Pi)
	for i := range 4 {
		r.sum[i] += v[i] - r.buf[r.pos*4+i]
		r.buf[r.pos*4+i] = v[i]
	}
	r.pos = (r.pos + 1) % r.w
	if r.n++; r.n&1023 == 0 { // the rounding that the sums gather
		for i := range 4 {
			r.sum[i] = 0
			for k := range r.w {
				r.sum[i] += r.buf[k*4+i]
			}
		}
	}
	d := math.Hypot(r.sum[0], r.sum[1]) - math.Hypot(r.sum[2], r.sum[3])
	// the window straddles a bit boundary equally at a crossing: the
	// window that ends half a bit later is the next bit's
	if (d > 0) != (r.last > 0) {
		// the first crossings pull the clock in; after them a
		// crossing far from a boundary is the codec's noise
		e := 1 - r.phase
		if r.phase < 0.5 {
			e = -r.phase
		}
		if r.acq < 12 {
			r.phase += 0.5 * e
			r.acq++
		} else if math.Abs(e) < 0.3 {
			r.phase += 0.1 * e
		}
	}
	r.last = d
	p := r.phase
	r.phase += r.inc
	bit := -1
	if p < 0.5 && r.phase >= 0.5 {
		bit = 0
		if d > 0 {
			bit = 1
		}
	}
	if r.phase >= 1 {
		r.phase--
	}
	return bit
}

// msgSym is a received P20 symbol of a transmission, for the chase.
type msgSym struct {
	idx, second int
	margin      float32
}

// MsgRx is the receiver of the message mode.
type MsgRx struct {
	fs     int
	param  bool
	prx    ParamRx
	fsk    FskRx
	hdlc   link.HdlcRx
	n      int  // samples received
	active bool // a signal is coming in
	start  int
	win    []float64 // the last 10 ms, squared
	wsum   float64
	wpos   int
	quiet  int // samples quiet in a row
	loud   int // and loud
	got    bool
	first  []byte   // the first copy of this transmission
	syms   []msgSym // P20's, of this transmission
	out    []Msg
}

// Init sets the receiver.
//
//   - fs: 8000 or 16000 Hz.
//   - param: P20, else V.21's FSK.
//   - peerCalling: the peer is the calling DCE (the channel it sends
//     on).
func (r *MsgRx) Init(fs int, param, peerCalling bool) error {
	if fs != 8000 && fs != 16000 {
		return ErrComb
	}
	r.fs, r.param = fs, param
	if param {
		if err := r.prx.Init(fs, false); err != nil {
			return err
		}
	}
	ch := v21Ch[1]
	if peerCalling {
		ch = v21Ch[0]
	}
	r.fsk.Init(ch[0], ch[1], fs)
	r.hdlc.Init(64, r.frame)
	r.win = make([]float64, fs/100)
	r.Restart(0)
	return nil
}

// Restart drops what came (and what was kept): the next sample pushed
// is sample at.
func (r *MsgRx) Restart(at int) {
	r.out = r.out[:0]
	r.n = at
	r.active, r.got = false, false
	r.quiet, r.loud = 0, 0
	clear(r.win)
	r.wsum, r.wpos = 0, 0
	if r.param {
		r.prx.Restart(at)
	}
	r.hdlc.Reset()
}

// Received returns the index of the next sample pushed.
func (r *MsgRx) Received() int { return r.n }

// Busy tells that a transmission is coming in.
func (r *MsgRx) Busy() bool { return r.active }

// frame keeps the first frame whose FCS checks, without its FCS, while
// a transmission is coming in.
func (r *MsgRx) frame(d []byte, whole bool) {
	if !whole || r.got || !r.active || len(d) < 3 || link.FCS16(d) != link.FCS16Good {
		return
	}
	r.first = append(r.first[:0], d[:len(d)-2]...)
	r.got = true
}

// chase tries the second best lag on the least sure symbols (each of
// the five, then each pair of them), until the FCS of a frame checks.
func (r *MsgRx) chase() bool {
	const nLow = 5
	low := make([]int, len(r.syms))
	for i := range low {
		low[i] = i
	}
	sort.SliceStable(low, func(a, b int) bool { return r.syms[low[a]].margin < r.syms[low[b]].margin })
	k := min(nLow, len(low))
	trial := func(x, y int) bool {
		r.hdlc.Reset()
		for i := 0; i < len(r.syms) && !r.got; i++ {
			idx := r.syms[i].idx
			if i == x || i == y {
				idx = r.syms[i].second
			}
			var b [4]uint8
			ParamBits(idx, b[:])
			for _, v := range b {
				r.hdlc.Bit(int(v))
			}
		}
		return r.got
	}
	for i := range k {
		if trial(low[i], -1) {
			return true
		}
	}
	for i := range k {
		for j := i + 1; j < k; j++ {
			if trial(low[i], low[j]) {
				return true
			}
		}
	}
	return false
}

// ended queues the transmission whose signal ended at the sample at:
// P20's chased if no copy checked.
func (r *MsgRx) ended(at int) {
	if r.param && !r.got && len(r.syms) > 0 {
		r.chase()
	}
	r.syms = r.syms[:0]
	m := Msg{OK: r.got, Start: r.start, End: at}
	if r.got {
		m.Octets = append([]byte(nil), r.first...)
	}
	r.out = append(r.out, m)
	r.active, r.got = false, false
	r.hdlc.Reset()
}

// Push takes samples from the line: P20's symbols or the bits of the
// FSK go to the deframer; the start and the end of a transmission come
// from its level (quiet: 10 ms under -40 dBFS for 30 ms), or P20's
// preamble.
func (r *MsgRx) Push(x []float32) {
	thr := math.Pow(32767*0.01, 2) * float64(len(r.win))
	hold, longest := r.fs*30/1000, 6*r.fs
	if r.param {
		r.prx.Push(x)
		if !r.prx.Locked() && r.prx.Search() {
			r.active, r.got = true, false
			r.hdlc.Reset()
			r.syms = r.syms[:0]
			var p Param
			p.Init(r.fs, false)
			r.start = r.prx.NextStart() - 8*p.Sps
		}
		var s ParamSym
		for r.prx.Next(&s) {
			if r.active && len(r.syms) < 4096 {
				r.syms = append(r.syms, msgSym{s.Idx, s.Second, s.Margin})
			}
			var b [4]uint8
			ParamBits(s.Idx, b[:])
			for _, v := range b {
				r.hdlc.Bit(int(v))
			}
		}
	}
	for _, v := range x {
		e := float64(v) * float64(v)
		r.wsum += e - r.win[r.wpos]
		r.win[r.wpos] = e
		r.wpos = (r.wpos + 1) % len(r.win)
		quiet := r.wsum < thr
		if quiet {
			r.quiet++
			r.loud = 0
		} else {
			r.quiet = 0
			r.loud++
		}
		if !r.param {
			b := r.fsk.Run(v)
			if !quiet && r.loud == 1 {
				r.fsk.Resync()
			}
			if !r.active && r.loud > hold {
				r.active, r.got = true, false
				r.hdlc.Reset()
				r.start = r.n - hold
			}
			if r.active && b >= 0 {
				r.hdlc.Bit(b)
			}
		}
		if r.active && (r.quiet >= hold || r.n-r.start > longest) {
			r.ended(r.n - r.quiet + 1)
		}
		r.n++
	}
	if r.param && !r.active && r.prx.Locked() {
		r.prx.Restart(r.n)
	}
}

// Get returns the oldest transmission received, once its signal has
// ended.
func (r *MsgRx) Get() (Msg, bool) {
	if len(r.out) == 0 {
		return Msg{}, false
	}
	m := r.out[0]
	r.out = r.out[1:]
	return m, true
}
