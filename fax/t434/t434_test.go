// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t434

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// These tests are ports of dsp/test/t434_test.cpp.

// file returns a file of a name and data, nothing else.
func file(name, data string) *File { return &File{Name: name, Data: []byte(data), Size: -1} }

// TestEncodes checks the octets of "a.txt" of "hi": [APPLICATION 23] {
// SEQUENCE { [28] { BIT STRING version-3 }, [0] { UTF8String }, [13] 2,
// [30] { OCTET STRING } } }.
func TestEncodes(t *testing.T) {
	out := Encode(nil, file("a.txt", "hi"))
	want := []byte{0x77, 0x1a, 0x30, 0x18,
		0xbc, 0x04, 0x03, 0x02, 0x05, 0x20,
		0xa0, 0x07, 0x0c, 0x05, 'a', '.', 't', 'x', 't',
		0x8d, 0x01, 0x02,
		0xbe, 0x04, 0x04, 0x02, 'h', 'i'}
	if !bytes.Equal(out, want) || Length(out) != len(out) {
		t.Fatalf("% x", out)
	}
}

// TestRoundTrip sends all attributes of two files: one of 70000 octets
// (lengths and a filesize of three octets), and one empty of size 0x80
// (a 0 octet first).
func TestRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 1))
	a := &File{Name: "report.pdf", Prefix: "docs/2026/", Mime: "application/pdf",
		Modified: "20261103093000Z", Size: -1, Data: make([]byte, 70000)}
	for i := range a.Data {
		a.Data[i] = byte(rnd.Uint32())
	}
	b := &File{Name: "empty", Size: 0x80}
	out := Encode(nil, a, b)
	if out[0] != 0x77 || out[1] != 0x83 {
		t.Fatalf("% x", out[:2])
	}
	fs, ok := Decode(out)
	if !ok || len(fs) != 2 {
		t.Fatalf("%v %d files", ok, len(fs))
	}
	f := fs[0]
	if f.Name != a.Name || f.Prefix != a.Prefix || f.Mime != a.Mime || f.Modified != a.Modified ||
		f.Size != 70000 || !bytes.Equal(f.Data, a.Data) {
		t.Fatalf("first file %+v", f)
	}
	if g := fs[1]; g.Name != "empty" || g.Size != 0x80 || len(g.Data) != 0 || g.Mime != "" {
		t.Fatalf("second file %+v", g)
	}
}

// TestTakesOtherCoders decodes a message as another coder may write it:
// indefinite lengths, no protocol version, attributes that we do not
// use, the name and the content in pieces, mime-media-type without its
// SEQUENCE, and a second file with its content as EXTERNAL.
func TestTakesOtherCoders(t *testing.T) {
	m := []byte{
		0x77, 0x80,
		0x30, 0x80,
		0x88, 0x03, 'B', 'o', 'b',
		0xa0, 0x80, 0x2c, 0x80, 0x0c, 0x02, 'x', '.', 0x0c, 0x01, 'z', 0x00, 0x00, 0x00, 0x00,
		0x95, 0x03, 0x2b, 0x06, 0x01,
		0xb1, 0x05, 0xa0, 0x03, 0xdf, 0x7f, 0x00,
		0x8d, 0x02, 0x00, 0x05,
		0xbf, 0x20, 0x0c, 0x16, 0x0a, 't', 'e', 'x', 't', '/', 'p', 'l', 'a', 'i', 'n',
		0xbe, 0x80, 0x24, 0x80, 0x04, 0x02, 'a', 'b', 0x04, 0x03, 'c', 'd', 'e', 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00,
		0x30, 0x0d,
		0xbe, 0x0b, 0x28, 0x09, 0x06, 0x02, 0x51, 0x01, 0x81, 0x03, '1', '2', '3',
		0x00, 0x00,
	}
	fs, ok := Decode(m)
	if !ok || len(fs) != 2 {
		t.Fatalf("%v %d files", ok, len(fs))
	}
	if f := fs[0]; f.Name != "x.z" || f.Mime != "text/plain" || f.Size != 5 || string(f.Data) != "abcde" {
		t.Fatalf("first file %+v", f)
	}
	if f := fs[1]; f.Name != "" || string(f.Data) != "123" {
		t.Fatalf("second file %+v", f)
	}
	if Length(m) != len(m) {
		t.Fatalf("length %d", Length(m))
	}
}

// TestMimeTaggedTwice decodes mime-media-type as Annex A tags it: [32]
// of a type that is itself [32] EXPLICIT SEQUENCE.
func TestMimeTaggedTwice(t *testing.T) {
	m := []byte{
		0x77, 0x1c,
		0x30, 0x1a,
		0xbf, 0x20, 0x11,
		0xbf, 0x20, 0x0e,
		0x30, 0x0c, 0x16, 0x0a, 't', 'e', 'x', 't', '/', 'p', 'l', 'a', 'i', 'n',
		0xbe, 0x04, 0x04, 0x02, 'a', 'b',
	}
	fs, ok := Decode(m)
	if !ok || len(fs) != 1 || fs[0].Mime != "text/plain" || string(fs[0].Data) != "ab" {
		t.Fatalf("%v %+v", ok, fs)
	}
}

// TestLength checks the length while the message comes (0 until it is
// whole), the first of two messages, and -1 for what is no message.
func TestLength(t *testing.T) {
	one, two := Encode(nil, file("a", "0123456789")), Encode(nil, file("b", "x"))
	for n := range len(one) {
		if Length(one[:n]) != 0 {
			t.Fatalf("%d octets: %d", n, Length(one[:n]))
		}
	}
	both := append(append([]byte{}, one...), two...)
	if Length(both) != len(one) || Length(both[len(one):]) != len(two) {
		t.Fatal("two messages")
	}
	if Length([]byte{0xff, 0xd8, 0xff, 0xe0}) != -1 || Length([]byte{0x30, 0x00}) != -1 {
		t.Fatal("not a message")
	}
}

// TestDamaged decodes damaged messages: cut short, octets changed at
// random, lengths far too long and too deep. None is taken as more than
// it is, and nothing breaks.
func TestDamaged(t *testing.T) {
	f := file("name.bin", "some data in the file")
	f.Mime = "a/b"
	m := Encode(nil, f)
	for n := range len(m) {
		if _, ok := Decode(m[:n]); ok {
			t.Fatalf("%d octets decode", n)
		}
	}
	rnd := rand.New(rand.NewPCG(9, 9))
	for k := range 20000 {
		d := append([]byte{}, m...)
		for range 1 + k%4 {
			d[rnd.IntN(len(d))] = byte(rnd.Uint32())
		}
		fs, ok := Decode(d)
		if Length(d) > len(d) {
			t.Fatal("length past the end")
		}
		for _, g := range fs {
			if ok && len(g.Data) > len(d) {
				t.Fatal("data too long")
			}
		}
	}
	deep := []byte{0x77, 0x84, 0x7f, 0xff, 0xff, 0xff, 0x30}
	if _, ok := Decode(deep); ok || Length(deep) != -1 {
		t.Fatal("2 GB")
	}
	nest := make([]byte, 2000)
	for i := 0; i < len(nest); i += 2 {
		nest[i], nest[i+1] = 0x30, 0x80
	}
	nest[0] = 0x77
	if _, ok := Decode(nest); ok || Length(nest) != -1 {
		t.Fatal("too deep")
	}
}

// FuzzDecode gives any octets to the decoder.
func FuzzDecode(f *testing.F) {
	f.Add(Encode(nil, file("a.txt", "hi")))
	f.Fuzz(func(t *testing.T, d []byte) {
		if l := Length(d); l > len(d) {
			t.Fatal("length past the end")
		}
		Decode(d)
	})
}
