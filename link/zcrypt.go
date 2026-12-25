// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"crypto/cipher"
	"crypto/des"
	"encoding/binary"
	"math/big"
)

// The data encryption of ZyXEL (the S102 and ATCK of the Elite 2864I):
// the key from the text of ATCK, PKDS (a 128-bit Diffie-Hellman
// exchange), the key check of the DSP, the IV, and DES or two-key
// triple DES in 64-bit CFB. A key here is the 8 bytes of the firmware:
// 56 key bits packed in bytes 0 to 6 (byte 7 is not used), each 7 bits
// one byte of a standard DES key without its parity bit.

// The bits of S102, and the sizes of the keys and PKDS values.
const (
	ZDESOn       = 0x01 // encryption offered
	ZDESTriple   = 0x02 // triple DES
	ZDESNoPKDS   = 0x04 // the key of ATCK, no key exchange
	ZDESRequired = 0x08 // no agreement: disconnect
	zdesKey      = 16   // the two registers of ATCK, A and B
	zdesPKDS     = 16   // a PKDS value: 128 bits, big-endian
)

// atckStart is the start of A and B for ATCK; bootKey is A (and B) at
// power-on.
var (
	atckStart = [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	bootKey   = [8]byte{0xab, 0xcd, 0x01, 0x23, 0xef, 0x45, 0x67, 0x89}
)

// ZDESKey returns the key of ATCK from its text (the characters between
// '<' and '>'): A and B start at 01 23 .. EF, and each character is
// added to the next byte (A, then B). After the 8th, the bytes of A
// whose bit is 1 in it are made negative. After the 16th, the bytes of
// B whose bit is 1 in it are inverted, then B is added to A byte by
// byte, and A starts again.
//
//   - text: the characters.
func ZDESKey(text string) (key [zdesKey]byte) {
	copy(key[:8], atckStart[:])
	copy(key[8:], atckStart[:])
	a, b := key[:8], key[8:]
	at := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		key[at] += c
		at++
		switch at {
		case 8:
			for k := range 8 {
				if c>>k&1 != 0 {
					a[k] = -a[k]
				}
			}
		case 16:
			for k := range 8 {
				if c>>k&1 != 0 {
					b[k] = ^b[k]
				}
				a[k] += b[k]
			}
			at = 0
		}
	}
	return key
}

// ZDESDefaultKey returns the key that a modem has at power-on (A, and B
// the same).
func ZDESDefaultKey() (key [zdesKey]byte) {
	copy(key[:8], bootKey[:])
	copy(key[8:], bootKey[:])
	return key
}

// The prime p and the generator g of PKDS (DSP 0x194E and 0x1956).
var (
	pkdsP, _ = new(big.Int).SetString("a07d403989fe7a691e99f8221ad64bd5", 16)
	pkdsG, _ = new(big.Int).SetString("9e348b1a11df8d3f9d426536df4f535b", 16)
)

// pkdsExp returns the secret x as an exponent: below p, and 1 for 0.
func pkdsExp(x []byte) *big.Int {
	e := new(big.Int).SetBytes(x)
	e.Mod(e, pkdsP)
	if e.Sign() == 0 {
		e.SetInt64(1)
	}
	return e
}

// pkdsPow returns base^x mod p as 16 big-endian bytes.
func pkdsPow(base *big.Int, x []byte) (out [zdesPKDS]byte) {
	b := new(big.Int).Mod(base, pkdsP)
	new(big.Int).Exp(b, pkdsExp(x), pkdsP).FillBytes(out[:])
	return out
}

// zdesPublic returns our public PKDS value y = g^x mod p.
//
//   - x: the secret (any 16 bytes).
func zdesPublic(x []byte) [zdesPKDS]byte { return pkdsPow(pkdsG, x) }

// zdesShared returns the shared PKDS value y^x mod p.
//
//   - y: the public value of the remote.
//   - x: our secret.
func zdesShared(y, x []byte) [zdesPKDS]byte { return pkdsPow(new(big.Int).SetBytes(y), x) }

// zdesWeak is the table of the DSP (0x195E): 64 weak, semi-weak and
// possibly weak keys, packed (byte 7 is 0). Three are not those of DES
// (entries 2, 3 and 42): the table is copied as the firmware has it.
var zdesWeak = [64][4]uint16{
	{0x0000, 0x0000, 0x0000, 0x0000}, {0xffff, 0xffff, 0xffff, 0xff00},
	{0x1e3c, 0x78f1, 0xe3c7, 0x8f00}, {0xe1c3, 0x870e, 0x1c38, 0x7000},
	{0x01fc, 0x07f0, 0x1fc0, 0x7f00}, {0x1fc0, 0x7f00, 0xfe03, 0xf800},
	{0x01c0, 0x0700, 0x1e00, 0x7800}, {0x1ffc, 0x7ff0, 0xffc3, 0xff00},
	{0x003c, 0x00f0, 0x01c0, 0x0700}, {0xe1ff, 0x87ff, 0x1ffc, 0x7f00},
	{0xfe03, 0xf80f, 0xe03f, 0x8000}, {0xe03f, 0x80ff, 0x01fc, 0x0700},
	{0xe003, 0x800f, 0x003c, 0x0000}, {0xfe3f, 0xf8ff, 0xe1ff, 0x8700},
	{0x1e00, 0x7800, 0xe003, 0x8000}, {0xffc3, 0xff0f, 0xfe3f, 0xf800},
	{0x1e3c, 0x0000, 0xe1c0, 0x0000}, {0x003c, 0x7800, 0x01c3, 0x8000},
	{0x1e00, 0x00f0, 0xe000, 0x0700}, {0x0000, 0x78f0, 0x0003, 0x8700},
	{0xe1c0, 0x000f, 0x1e00, 0x0000}, {0xfffc, 0x000f, 0xffc0, 0x0000},
	{0xffc0, 0x780f, 0xfe03, 0x8000}, {0xe1fc, 0x780f, 0x1fc3, 0x8000},
	{0xffc0, 0x00ff, 0xfe00, 0x0700}, {0xe1fc, 0x00ff, 0x1fc0, 0x0700},
	{0xe1c0, 0x78ff, 0x1e03, 0x8700}, {0xfffc, 0x78ff, 0xffc3, 0x8700},
	{0xfe3f, 0x800f, 0xe1fc, 0x0000}, {0xe03f, 0xf80f, 0x01ff, 0x8000},
	{0xfe03, 0x80ff, 0xe03c, 0x0700}, {0xe003, 0xf8ff, 0x003f, 0x8700},
	{0x01c3, 0x8000, 0x1e3c, 0x0000}, {0x1fff, 0x8000, 0xfffc, 0x0000},
	{0x1fc3, 0xf800, 0xfe3f, 0x8000}, {0x01ff, 0xf800, 0x1fff, 0x8000},
	{0x1fc3, 0x80f0, 0xfe3c, 0x0700}, {0x01ff, 0x80f0, 0x1ffc, 0x0700},
	{0x01c3, 0xf8f0, 0x1e3f, 0x8700}, {0x1fff, 0xf8f0, 0xffff, 0x8700},
	{0xe000, 0x070f, 0x0000, 0x7800}, {0xfe3c, 0x070f, 0xe1c0, 0x7800},
	{0xff00, 0x7f0f, 0xe003, 0xf800}, {0xe03c, 0x7f0f, 0x01c3, 0xf800},
	{0xfe00, 0x07ff, 0xe000, 0x7f00}, {0xe03c, 0x07ff, 0x01c0, 0x7f00},
	{0xe000, 0x7fff, 0x0003, 0xff00}, {0xfe3c, 0x7fff, 0xe1c3, 0xff00},
	{0x1ffc, 0x0700, 0xffc0, 0x7800}, {0x01fc, 0x7f00, 0x1fc3, 0xf800},
	{0x1fc0, 0x07f0, 0xfe00, 0x7f00}, {0x01c0, 0x7ff0, 0x1e03, 0xff00},
	{0x0003, 0x8700, 0x003c, 0x7800}, {0x1e3f, 0x8700, 0xe1fc, 0x7800},
	{0x1e03, 0xff00, 0xe03f, 0xf800}, {0x003f, 0xff00, 0x01ff, 0xf800},
	{0x1e03, 0x87f0, 0xe03c, 0x7f00}, {0x003f, 0x87f0, 0x01fc, 0x7f00},
	{0x0003, 0xfff0, 0x003f, 0xff00}, {0x1e3f, 0xfff0, 0xe1ff, 0xff00},
	{0xffff, 0x870f, 0xfffc, 0x7800}, {0xe1ff, 0xff0f, 0x1fff, 0xf800},
	{0xffc3, 0x87ff, 0xfe3c, 0x7f00}, {0xe1c3, 0xffff, 0x1e3f, 0xff00},
}

// weakKey tells that the 4 words at w (the last byte not compared) are
// in the table. First the word after points to goes up by 1, as the DSP
// does it (DSP 0x191C).
//
//   - w: the words of the key.
//   - after: the word that goes up, nil for none.
func weakKey(w []uint16, after *uint16) bool {
	if after != nil {
		*after++
	}
	for _, e := range zdesWeak {
		if w[0] == e[0] && w[1] == e[1] && w[2] == e[2] && w[3]&0xff00 == e[3] {
			return true
		}
	}
	return false
}

// zdesLFSR is 128 steps of the 128-bit LFSR of the DSP (0x1740): a
// rotation to the right by one; when the bit that went round is 1,
// 0x4000 goes into the first word and 0x21 into the last. Then the
// first word less 0xA07D when it is not below it.
//
//   - w: the 8 words.
func zdesLFSR(w *[8]uint16) {
	for range 128 {
		c := w[7] & 1
		for i := range 8 {
			out := w[i] & 1
			w[i] = w[i]>>1 | c<<15
			c = out
		}
		if w[0]&0x8000 != 0 {
			w[0] ^= 0x4000
			w[7] ^= 0x21
		}
	}
	if w[0] >= 0xa07d {
		w[0] -= 0xa07d
	}
}

// zdesKeyCheck is the key check of the DSP (0x16D1 to 0x1736): the LFSR
// changes the keys until no key is in the weak table, then byte 7 of
// each key is 0.
//
//   - key: A and B, changed in place.
//   - two: check both keys (triple DES, or a PKDS key); else A alone (B
//     as it was).
func zdesKeyCheck(key *[zdesKey]byte, two bool) {
	// With one key the words of the DSP after it are 0, 0, 0, 1
	// (0x1730), not B.
	w := [8]uint16{7: 1}
	n := 4
	if two {
		n = 8
	}
	for i := range n {
		w[i] = binary.BigEndian.Uint16(key[2*i:])
	}
	check := func() bool {
		bad := weakKey(w[:4], &w[7])
		if two && weakKey(w[4:], nil) {
			bad = true
		}
		return bad
	}
	for check() {
		zdesLFSR(&w)
	}
	w[3] &= 0xff00
	if two {
		w[7] &= 0xff00
	}
	for i := range n {
		binary.BigEndian.PutUint16(key[2*i:], w[i])
	}
}

// zdesIV returns the IV: the first 32 bits of A less those of B, and
// the last 32 bits of A plus those of B (big-endian, modulo 2^32).
//
//   - key: A and B.
func zdesIV(key *[zdesKey]byte) (iv [8]byte) {
	be := binary.BigEndian
	be.PutUint32(iv[:], be.Uint32(key[0:])-be.Uint32(key[8:]))
	be.PutUint32(iv[4:], be.Uint32(key[4:])+be.Uint32(key[12:]))
	return iv
}

// desKey returns the standard DES key of a packed key: the 7 bits from
// bytes 0 to 6 in the top 7 bits of each byte (the parity bit 0, which
// DES does not use).
//
//   - k: the packed key (8 bytes).
func desKey(k []byte) []byte {
	var packed uint64
	for i := range 7 {
		packed = packed<<8 | uint64(k[i])
	}
	out := make([]byte, 8)
	for i := range 8 {
		out[i] = byte(packed>>(49-7*i)&0x7f) << 1
	}
	return out
}

// zcfb is one direction of the cipher: 64-bit CFB over DES (one key) or
// triple DES (E-D-E with A, B, A). Its register goes on from frame to
// frame. The last n < 8 octets of a frame take the first n of the
// keystream, and the register moves n octets to the left with the n
// cipher octets after it.
type zcfb struct {
	block cipher.Block
	reg   [8]byte
}

// init sets the keys and the register.
//
//   - key: A and B.
//   - triple: triple DES.
//   - iv: the start of the register.
func (z *zcfb) init(key *[zdesKey]byte, triple bool, iv [8]byte) {
	a, b := desKey(key[:8]), desKey(key[8:])
	if triple {
		z.block, _ = des.NewTripleDESCipher(append(append(append([]byte{}, a...), b...), a...))
	} else {
		z.block, _ = des.NewCipher(a)
	}
	z.reg = iv
}

// run sends p through the cipher in place, 8 octets at a time. The
// register takes the cipher octets.
//
//   - p: the octets.
//   - dec: decrypt (else encrypt).
func (z *zcfb) run(p []byte, dec bool) {
	var ks, c [8]byte
	for len(p) > 0 {
		z.block.Encrypt(ks[:], z.reg[:])
		m := min(len(p), 8)
		for i := range m {
			in := p[i]
			p[i] = in ^ ks[i]
			c[i] = p[i]
			if dec {
				c[i] = in
			}
		}
		copy(z.reg[:], z.reg[m:])
		copy(z.reg[8-m:], c[:m])
		p = p[m:]
	}
}
