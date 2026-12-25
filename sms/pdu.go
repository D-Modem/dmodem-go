// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package sms is the transfer layer of short messages (3GPP TS 23.040):
// SMS-SUBMIT and SMS-DELIVER to and from the lines that the fixed-line
// SMS pump has with its DTE.
//
// The text is UTF-8 at the DTE. In the message it is the GSM 7-bit
// default alphabet (with its escapes) when each character has a place
// there, else UCS2. A number is digits (and *, #), with '+' first for
// an international number. In the originator of an SMS-DELIVER, letters
// make the number alphanumeric.
//
// The fields of a TPDU, in sequence:
//
//	SMS-SUBMIT   first octet (TP-MTI 01, TP-VPF, TP-UDHI), TP-MR,
//	             TP-DA, TP-PID, TP-DCS, TP-VP (0, 1 or 7 octets, by
//	             TP-VPF), TP-UDL, TP-UD
//	SMS-DELIVER  first octet (TP-MTI 00, TP-MMS, TP-UDHI), TP-OA,
//	             TP-PID, TP-DCS, TP-SCTS (7 octets), TP-UDL, TP-UD
package sms

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// gsm7 is the GSM 7-bit default alphabet (TS 23.038 6.2.1): the code
// point of each septet. Septet 0x1B is the escape to gsm7Ext.
var gsm7 = [128]rune{
	0x0040, 0x00A3, 0x0024, 0x00A5, 0x00E8, 0x00E9, 0x00F9, 0x00EC,
	0x00F2, 0x00C7, 0x000A, 0x00D8, 0x00F8, 0x000D, 0x00C5, 0x00E5,
	0x0394, 0x005F, 0x03A6, 0x0393, 0x039B, 0x03A9, 0x03A0, 0x03A8,
	0x03A3, 0x0398, 0x039E, 0x001B, 0x00C6, 0x00E6, 0x00DF, 0x00C9,
	0x0020, 0x0021, 0x0022, 0x0023, 0x00A4, 0x0025, 0x0026, 0x0027,
	0x0028, 0x0029, 0x002A, 0x002B, 0x002C, 0x002D, 0x002E, 0x002F,
	0x0030, 0x0031, 0x0032, 0x0033, 0x0034, 0x0035, 0x0036, 0x0037,
	0x0038, 0x0039, 0x003A, 0x003B, 0x003C, 0x003D, 0x003E, 0x003F,
	0x00A1, 0x0041, 0x0042, 0x0043, 0x0044, 0x0045, 0x0046, 0x0047,
	0x0048, 0x0049, 0x004A, 0x004B, 0x004C, 0x004D, 0x004E, 0x004F,
	0x0050, 0x0051, 0x0052, 0x0053, 0x0054, 0x0055, 0x0056, 0x0057,
	0x0058, 0x0059, 0x005A, 0x00C4, 0x00D6, 0x00D1, 0x00DC, 0x00A7,
	0x00BF, 0x0061, 0x0062, 0x0063, 0x0064, 0x0065, 0x0066, 0x0067,
	0x0068, 0x0069, 0x006A, 0x006B, 0x006C, 0x006D, 0x006E, 0x006F,
	0x0070, 0x0071, 0x0072, 0x0073, 0x0074, 0x0075, 0x0076, 0x0077,
	0x0078, 0x0079, 0x007A, 0x00E4, 0x00F6, 0x00F1, 0x00FC, 0x00E0,
}

// gsm7Ext is the escape table (6.2.1.1): the septet after 0x1B and its
// code point.
var gsm7Ext = map[byte]rune{
	0x0A: 0x000C, 0x14: 0x005E, 0x28: 0x007B, 0x29: 0x007D, 0x2F: 0x005C,
	0x3C: 0x005B, 0x3D: 0x007E, 0x3E: 0x005D, 0x40: 0x007C, 0x65: 0x20AC,
}

// gsm7Of and gsm7ExtOf are the reverse tables of gsm7 and gsm7Ext.
var gsm7Of, gsm7ExtOf = func() (map[rune]byte, map[rune]byte) {
	a, e := map[rune]byte{}, map[rune]byte{}
	for i := len(gsm7) - 1; i >= 0; i-- {
		if i != 0x1B {
			a[gsm7[i]] = byte(i)
		}
	}
	for s, cp := range gsm7Ext {
		e[cp] = s
	}
	return a, e
}()

// The longest user data: 160 septets, 140 octets.
const (
	maxSeptets = 160
	maxOctets  = 140
)

// Scts is the time stamp of the service centre.
type Scts struct {
	// Year is the years since 2000.
	Year, Month, Day, Hour, Minute, Second int
	// Zone is the quarter hours east of UTC.
	Zone int
}

// Now returns the time now (UTC) as a time stamp.
func Now() Scts {
	t := time.Now().UTC()
	return Scts{t.Year() % 100, int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), 0}
}

// utf8Decode returns the code points of text s (U+FFFD for a bad
// sequence).
func utf8Decode(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, r)
	}
	return out
}

// gsm7Encode returns code points cps as septets (with escapes for the
// second table). It returns false if a code point has no place in
// either table.
func gsm7Encode(cps []rune) ([]byte, bool) {
	out := make([]byte, 0, len(cps))
	for _, cp := range cps {
		if s, ok := gsm7Of[cp]; ok {
			out = append(out, s)
			continue
		}
		s, ok := gsm7ExtOf[cp]
		if !ok {
			return nil, false
		}
		out = append(out, 0x1B, s)
	}
	return out, true
}

// gsm7Pack packs septets into octets (the first in the low bits) and
// appends them to out.
func gsm7Pack(out, sep []byte) []byte {
	base := len(out)
	out = append(out, make([]byte, (len(sep)*7+7)/8)...)
	for i, s := range sep {
		pos := i * 7
		o := base + pos/8
		v := uint(s&0x7F) << (pos % 8)
		out[o] |= byte(v)
		if v>>8 != 0 {
			out[o+1] |= byte(v >> 8)
		}
	}
	return out
}

// gsm7Septet returns septet i of the packed octets p, -1 past their end.
func gsm7Septet(p []byte, i int) int {
	pos := i * 7
	o, sh := pos/8, pos%8
	if o >= len(p) {
		return -1
	}
	v := uint(p[o]) >> sh
	if sh > 1 {
		if o+1 >= len(p) {
			return -1
		}
		v |= uint(p[o+1]) << (8 - sh)
	}
	return int(v & 0x7F)
}

// gsm7Text appends septets first to count of the packed octets p as
// UTF-8 text to out. It returns false if they run past the octets.
func gsm7Text(out *strings.Builder, p []byte, first, count int) bool {
	for i := first; i < count; i++ {
		c := gsm7Septet(p, i)
		if c < 0 {
			return false
		}
		if c != 0x1B {
			out.WriteRune(gsm7[c])
			continue
		}
		// An escape: the next septet is in the second table, else it
		// is its own character (23.038 6.2.1.1).
		i++
		if i >= count {
			break
		}
		c = gsm7Septet(p, i)
		if c < 0 {
			return false
		}
		cp, ok := gsm7Ext[byte(c)]
		if !ok {
			cp = gsm7[c]
		}
		out.WriteRune(cp)
	}
	return true
}

// FromHex returns the bytes of hex text h. It returns false if h is
// empty or is not an even number of hex digits.
func FromHex(h string) ([]byte, bool) {
	b, err := hex.DecodeString(h)
	return b, err == nil && len(b) > 0
}

// bcdValue returns the semi-octet of digit c, -1 for none.
func bcdValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c == '*':
		return 10
	case c == '#':
		return 11
	}
	return -1
}

// addressPut appends number as an address to out. Letters make it
// alphanumeric when alnum is true. It returns false if the number does
// not go.
func addressPut(out []byte, number string, alnum bool) ([]byte, bool) {
	intl := strings.HasPrefix(number, "+")
	digits := strings.TrimPrefix(number, "+")
	if digits == "" {
		return out, false
	}
	letters := false
	for i := range len(digits) {
		if bcdValue(digits[i]) < 0 {
			letters = true
		}
	}
	if letters {
		if !alnum || intl {
			return out, false
		}
		sep, ok := gsm7Encode(utf8Decode(digits))
		if !ok || len(sep) > 11 {
			return out, false
		}
		out = append(out, byte((len(sep)*7+3)/4), 0xD0)
		return gsm7Pack(out, sep), true
	}
	if len(digits) > 20 {
		return out, false
	}
	toa := byte(0x81)
	if intl {
		toa = 0x91
	}
	out = append(out, byte(len(digits)), toa)
	for i := 0; i < len(digits); i += 2 {
		lo, hi := byte(bcdValue(digits[i])), byte(0xF)
		if i+1 < len(digits) {
			hi = byte(bcdValue(digits[i+1]))
		}
		out = append(out, hi<<4|lo)
	}
	return out, true
}

// addressGet reads the address at p[i]. It returns the number, the
// index past the address, and false if the address runs past p.
func addressGet(p []byte, i int) (string, int, bool) {
	if i+2 > len(p) {
		return "", i, false
	}
	n, toa := int(p[i]), p[i+1]
	octets := (n + 1) / 2
	if i+2+octets > len(p) {
		return "", i, false
	}
	d := p[i+2 : i+2+octets]
	var b strings.Builder
	switch toa & 0x70 {
	case 0x50:
		ok := gsm7Text(&b, d, 0, n*4/7)
		return b.String(), i + 2 + octets, ok
	case 0x10:
		b.WriteByte('+')
	}
	const digits = "0123456789*#abc?"
	for k := range n {
		v := d[k/2]
		if k&1 != 0 {
			v >>= 4
		}
		b.WriteByte(digits[v&15])
	}
	return b.String(), i + 2 + octets, true
}

// userDataPut appends text as user data (its TP-DCS, TP-UDL and the
// data) to out. It returns false if the text is empty or too long.
func userDataPut(out []byte, text string) ([]byte, bool) {
	cps := utf8Decode(text)
	if len(cps) == 0 {
		return out, false
	}
	if sep, ok := gsm7Encode(cps); ok {
		if len(sep) > maxSeptets {
			return out, false
		}
		out = append(out, 0x00, byte(len(sep))) // TP-DCS: 7-bit
		return gsm7Pack(out, sep), true
	}
	ucs2 := make([]byte, 0, 2*len(cps))
	for _, cp := range cps {
		if cp >= 0x10000 {
			cp -= 0x10000
			hi, lo := 0xD800|cp>>10, 0xDC00|cp&0x3FF
			ucs2 = append(ucs2, byte(hi>>8), byte(hi), byte(lo>>8), byte(lo))
		} else {
			ucs2 = append(ucs2, byte(cp>>8), byte(cp))
		}
	}
	if len(ucs2) > maxOctets {
		return out, false
	}
	out = append(out, 0x08, byte(len(ucs2))) // TP-DCS: UCS2
	return append(out, ucs2...), true
}

// Submit returns an SMS-SUBMIT of text to number, with message
// reference mr. It returns false if the number or the text does not go
// (empty or too long).
func Submit(number, text string, mr byte) ([]byte, bool) {
	pdu := []byte{0x01, mr} // TP-MTI SMS-SUBMIT, no TP-VP
	pdu, ok := addressPut(pdu, number, false)
	if !ok {
		return nil, false
	}
	pdu = append(pdu, 0x00) // TP-PID
	pdu, ok = userDataPut(pdu, text)
	return pdu, ok
}

// bcd2 returns v (0 to 99) in swapped BCD.
func bcd2(v int) byte { return byte(v%10<<4 | v/10%10) }

// sctsPut appends t as the 7 semi-octet pairs of TP-SCTS to pdu.
func sctsPut(pdu []byte, t Scts) []byte {
	z, neg := t.Zone, byte(0)
	if z < 0 {
		z, neg = -z, 0x08
	}
	return append(pdu, bcd2(t.Year), bcd2(t.Month), bcd2(t.Day), bcd2(t.Hour),
		bcd2(t.Minute), bcd2(t.Second), bcd2(z)|neg)
}

// Deliver returns an SMS-DELIVER of text from number, stamped t. It
// returns false if the number or the text does not go.
func Deliver(number, text string, t Scts) ([]byte, bool) {
	pdu := []byte{0x04} // TP-MTI SMS-DELIVER, TP-MMS: no more messages
	pdu, ok := addressPut(pdu, number, true)
	if !ok {
		return nil, false
	}
	pdu = append(pdu, 0x00) // TP-PID
	ud, ok := userDataPut(nil, text)
	if !ok {
		return nil, false
	}
	pdu = append(pdu, ud[0]) // TP-DCS
	pdu = sctsPut(pdu, t)
	return append(pdu, ud[1:]...), true
}

// Report returns the positive report for a received TPDU (3GPP TS
// 23.040 9.2.2.1a, 9.2.2.2a): an SMS-SUBMIT-REPORT stamped t for an
// SMS-SUBMIT (the answer of the service centre), else an
// SMS-DELIVER-REPORT (the answer of the telephone).
func Report(received []byte, t Scts) []byte {
	if len(received) >= 1 && received[0]&0x03 == 0x01 {
		// SMS-SUBMIT-REPORT: TP-MTI 01, TP-PI none, TP-SCTS.
		return sctsPut([]byte{0x01, 0x00}, t)
	}
	// SMS-DELIVER-REPORT: TP-MTI 00, TP-PI none.
	return []byte{0x00, 0x00}
}

// Alphabets of TP-DCS (23.038 4).
const (
	alpha7 = iota
	alpha8
	alphaUCS2
)

// alphabet returns the alphabet of TP-DCS dcs (compressed text as 8-bit
// data).
func alphabet(dcs byte) int {
	switch {
	case dcs&0x80 == 0:
		if dcs&0x20 != 0 {
			return alpha8
		}
		a := int(dcs>>2) & 3
		if a == 3 {
			return alpha7
		}
		return a
	case dcs&0xF0 == 0xF0:
		if dcs&0x04 != 0 {
			return alpha8
		}
		return alpha7
	case dcs&0xF0 == 0xE0:
		return alphaUCS2
	case dcs&0xE0 == 0xC0:
		return alpha7
	}
	return alpha8
}

// userDataGet appends the user data at p[i] (TP-UDL first) as text to
// out. With udhi its header is skipped. It returns false if the data
// runs past p.
func userDataGet(out *strings.Builder, p []byte, i int, dcs byte, udhi bool) bool {
	if i >= len(p) {
		return false
	}
	udl := int(p[i])
	ud := p[i+1:]
	skip := 0
	if udhi {
		if len(ud) < 1 {
			return false
		}
		skip = int(ud[0]) + 1
	}
	a := alphabet(dcs)
	if a == alpha7 {
		if (udl*7+7)/8 > len(ud) {
			return false
		}
		return gsm7Text(out, ud, (skip*8+6)/7, udl)
	}
	if udl > len(ud) || skip > udl {
		return false
	}
	if a == alpha8 {
		out.WriteString(strings.ToUpper(hex.EncodeToString(ud[skip:udl])))
		return true
	}
	for k := skip; k+1 < udl; k += 2 {
		c := rune(ud[k])<<8 | rune(ud[k+1])
		if c >= 0xD800 && c < 0xDC00 && k+3 < udl {
			lo := rune(ud[k+2])<<8 | rune(ud[k+3])
			if lo >= 0xDC00 && lo < 0xE000 {
				c = 0x10000 + (c-0xD800)<<10 + (lo - 0xDC00)
				k += 2
			}
		}
		if !utf8.ValidRune(c) {
			c = utf8.RuneError
		}
		out.WriteRune(c)
	}
	return true
}

// bcdGet returns the value of swapped BCD v (a bad digit as 0).
func bcdGet(v byte) int {
	lo, hi := int(v&15), int(v>>4)
	if lo > 9 {
		lo = 0
	}
	if hi > 9 {
		hi = 0
	}
	return lo*10 + hi
}

// decode returns the lines of an SMS-DELIVER or SMS-SUBMIT p, "" if it
// is neither or runs short.
func decode(p []byte) string {
	if len(p) < 1 {
		return ""
	}
	fo := p[0]
	udhi := fo&0x40 != 0
	var text strings.Builder
	var head string
	switch fo & 3 {
	case 0: // SMS-DELIVER
		number, i, ok := addressGet(p, 1)
		if !ok || i+9 > len(p) {
			return ""
		}
		dcs, t := p[i+1], p[i+2:i+9]
		sign := byte('+')
		if t[6]&0x08 != 0 {
			sign = '-'
		}
		when := fmt.Sprintf("%02d/%02d/%02d,%02d:%02d:%02d%c%02d",
			bcdGet(t[0]), bcdGet(t[1]), bcdGet(t[2]), bcdGet(t[3]),
			bcdGet(t[4]), bcdGet(t[5]), sign, bcdGet(t[6]&0xF7))
		if !userDataGet(&text, p, i+9, dcs, udhi) {
			return ""
		}
		head = "+CMT: \"" + number + "\",,\"" + when + "\""
	case 1: // SMS-SUBMIT
		vpLen := [4]int{0, 7, 1, 7}
		if len(p) < 2 {
			return ""
		}
		number, i, ok := addressGet(p, 2) // past TP-MR
		if !ok {
			return ""
		}
		vp := vpLen[fo>>3&3]
		if i+2+vp > len(p) {
			return ""
		}
		if !userDataGet(&text, p, i+2+vp, p[i+1], udhi) {
			return ""
		}
		head = "+SUBMIT: \"" + number + "\""
	default:
		return ""
	}
	return head + "\r\n" + text.String() + "\r\n"
}

// ToDTE returns the lines for the DTE of a received TPDU: +CMT:
// "<oa>",,"<scts>" and the text for an SMS-DELIVER, +SUBMIT: "<da>" and
// the text for an SMS-SUBMIT (8-bit data in hex), +PDU: <hex> for
// anything else. Each line ends in CR LF.
func ToDTE(pdu []byte) string {
	if s := decode(pdu); s != "" {
		return s
	}
	return "+PDU: " + strings.ToUpper(hex.EncodeToString(pdu)) + "\r\n"
}
