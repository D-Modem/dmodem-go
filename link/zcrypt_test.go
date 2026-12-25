// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// pack returns a standard DES key (with its parity bits) in the packed
// form of the firmware.
func pack(k uint64) []byte {
	var p uint64
	for i := range 8 {
		p = p<<7 | k>>(57-8*i)&0x7f
	}
	out := make([]byte, 8)
	for i := range 7 {
		out[i] = byte(p >> (48 - 8*i))
	}
	return out
}

// TestZDESDes checks the packed key with the worked example of FIPS 46:
// key 133457799BBCDFF1, 0123456789ABCDEF to 85E813540F0AB405.
func TestZDESDes(t *testing.T) {
	var key [zdesKey]byte
	copy(key[:], pack(0x133457799bbcdff1))
	var z zcfb
	z.init(&key, false, [8]byte{})
	out := make([]byte, 8)
	z.block.Encrypt(out, []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef})
	if h := hex.EncodeToString(out); h != "85e813540f0ab405" {
		t.Errorf("got %s", h)
	}
}

// TestZDESKey checks the key of ATCK and the key at power-on (the
// values of the C++ tests).
func TestZDESKey(t *testing.T) {
	for text, want := range map[string]string{
		"ZyXEL":              "5b9c9dacd5abcdef0123456789abcdef",
		"0123456789abcdefXY": "60a8e2632f10d07b39a359c9ecf0cd55",
	} {
		if k := ZDESKey(text); hex.EncodeToString(k[:]) != want {
			t.Errorf("%q: got %x, want %s", text, k, want)
		}
	}
	if k := ZDESDefaultKey(); hex.EncodeToString(k[:8]) != "abcd0123ef456789" {
		t.Errorf("default key %x", k)
	}
}

// TestZDESPKDS checks PKDS: g^x as Python has it, the same value at both
// ends, and 1^x is 1.
func TestZDESPKDS(t *testing.T) {
	xa, xb := make([]byte, 16), make([]byte, 16)
	for i := range 16 {
		xa[i], xb[i] = byte(i*37+5), byte(0xff-i*11)
	}
	ya, yb := zdesPublic(xa), zdesPublic(xb)
	if h := hex.EncodeToString(ya[:]); h != "83666e003c35399e78c8fa336de7e415" {
		t.Errorf("y %s", h)
	}
	if ka, kb := zdesShared(yb[:], xa), zdesShared(ya[:], xb); ka != kb {
		t.Errorf("shared %x and %x", ka, kb)
	}
	one := make([]byte, 16)
	one[15] = 1
	if r := zdesShared(one, xa); !bytes.Equal(r[:], one) {
		t.Errorf("1^x = %x", r)
	}
}

// TestZDESKeyCheck checks the key check: byte 7 of each key is 0; with
// two keys the last word of B went up by 1 first; a weak key changes.
func TestZDESKeyCheck(t *testing.T) {
	var k [zdesKey]byte
	for i := range k {
		k[i] = byte(0x10 + i)
	}
	one := k
	zdesKeyCheck(&one, false)
	if h := hex.EncodeToString(one[:]); h != "101112131415160018191a1b1c1d1e1f" {
		t.Errorf("one key %s", h)
	}
	zdesKeyCheck(&k, true)
	if h := hex.EncodeToString(k[:]); h != "101112131415160018191a1b1c1d1e00" {
		t.Errorf("two keys %s", h)
	}
	var w [zdesKey]byte
	zdesKeyCheck(&w, false)
	if bytes.Equal(w[:8], make([]byte, 8)) || w[7] != 0 {
		t.Errorf("weak key %x", w)
	}
}

// TestZDESIV checks the IV: A - B and A + B in 32-bit words.
func TestZDESIV(t *testing.T) {
	k := [zdesKey]byte{0, 0, 0, 1, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 2, 0, 0, 0, 2}
	if iv := zdesIV(&k); hex.EncodeToString(iv[:]) != "ffffffff00000001" {
		t.Errorf("iv %x", iv)
	}
}

// TestZDESCFB checks that frames of all lengths come back as they were,
// with one key and with triple DES, and that the cipher of a frame
// depends on the frames before it.
func TestZDESCFB(t *testing.T) {
	key := ZDESKey("secret")
	zdesKeyCheck(&key, true)
	iv := zdesIV(&key)
	for _, triple := range []bool{false, true} {
		var tx, rx zcfb
		tx.init(&key, triple, iv)
		rx.init(&key, triple, iv)
		for n := range 40 {
			p := make([]byte, n)
			for i := range p {
				p[i] = byte(i*3 + n)
			}
			c := bytes.Clone(p)
			tx.run(c, false)
			if n >= 8 && bytes.Equal(c, p) {
				t.Errorf("%d: not encrypted", n)
			}
			rx.run(c, true)
			if !bytes.Equal(c, p) {
				t.Errorf("%d triple %v: got %x, want %x", n, triple, c, p)
			}
		}
	}
	var a, b zcfb
	a.init(&key, false, iv)
	b.init(&key, false, iv)
	x, y := make([]byte, 8), make([]byte, 8)
	b.run(make([]byte, 3), false)
	a.run(x, false)
	b.run(y, false)
	if bytes.Equal(x, y) {
		t.Error("the register did not go on")
	}
}

// BenchmarkZDESCFB measures the cipher on frames of 256 octets.
func BenchmarkZDESCFB(b *testing.B) {
	key := ZDESKey("secret")
	for _, triple := range []bool{false, true} {
		name := "DES"
		if triple {
			name = "3DES"
		}
		b.Run(name, func(b *testing.B) {
			var z zcfb
			z.init(&key, triple, zdesIV(&key))
			p := make([]byte, 256)
			b.SetBytes(256)
			for b.Loop() {
				z.run(p, false)
			}
		})
	}
}
