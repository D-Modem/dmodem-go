// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t434 is T.434 binary file transfer (BFT): a file and its
// attributes as a BINARY-DATA message in the basic encoding rules of
// ASN.1 (X.690). A fax machine sends the message as ECM pages (T.30
// Appendix V, DIS bit 53).
//
// BINARY-DATA-Message ::= [APPLICATION 23] IMPLICIT SEQUENCE OF
// SEQUENCE { the attributes of a file }. The tags are EXPLICIT unless
// the attribute says IMPLICIT (T.434 Annex A). The encoder writes the
// protocol-version [28] (version 3), filename [0], the
// date-and-time-of-last-modification [5], filesize [13],
// mime-media-type [32] and the data-file-content [30] as an OCTET
// STRING. The decoder takes those (and skips the others) in any order,
// with definite or indefinite lengths, and strings in pieces
// (constructed).
//
// This is a port of dsp/t434.cpp.
package t434

// The classes of an identifier.
const (
	clsUniversal   = 0
	clsApplication = 1
	clsContext     = 2
)

// The universal tags.
const (
	tagBitString = 3
	tagOctets    = 4
	tagExternal  = 8
	tagUTF8      = 12
	tagSequence  = 16
	tagIA5       = 22
)

// The application tag and the attributes that we use.
const (
	bftApplication = 23 // BINARY-DATA-Message
	aFilename      = 0
	aModified      = 5
	aFilesize      = 13
	aVersion       = 28
	aContent       = 30
	aMime          = 32
)

// maxDepth is the most elements in elements.
const maxDepth = 32

// File is a file: what T.434 tells of it that we use, and its octets.
// What comes from the remote is its data: a name is not a safe path.
type File struct {
	Name     string // the first component of filename
	Prefix   string // ... the others, joined (a path)
	Mime     string // mime-media-type, "type/subtype"
	Modified string // date-and-time-of-last-modification, GeneralizedTime ("YYYYMMDDhhmmssZ")
	Size     int64  // filesize (-1: not given)
	Data     []byte
}

// tlv is the identifier and length of an element.
type tlv struct {
	cls  int
	cons bool
	tag  uint32
	hdr  int // the octets before the contents
	len  int // the octets of the contents (without the end of an indefinite length)
}

// element reads the element at the start of p. It returns its size, 0
// when it goes on past the end of p, -1 when it is not an element.
//
//   - t: takes the identifier and length.
//   - depth: the elements that hold it.
func element(p []byte, t *tlv, depth int) int {
	if depth > maxDepth {
		return -1
	}
	n := len(p)
	if n < 1 {
		return 0
	}
	i := 1
	t.cls, t.cons, t.tag = int(p[0]>>6), p[0]&0x20 != 0, uint32(p[0]&0x1f)
	if t.tag == 0x1f {
		// the high tag number form: base 128, the top bit of the last
		// octet 0
		t.tag = 0
		for {
			if i >= n {
				return 0
			}
			if t.tag>>24 != 0 {
				return -1
			}
			t.tag = t.tag<<7 | uint32(p[i]&0x7f)
			i++
			if p[i-1]&0x80 == 0 {
				break
			}
		}
	}
	if i >= n {
		return 0
	}
	l := p[i]
	i++
	if l == 0x80 {
		// indefinite: the elements in it, then 00 00
		if !t.cons {
			return -1
		}
		pos := i
		for {
			if pos+2 > n {
				return 0
			}
			if p[pos] == 0 && p[pos+1] == 0 {
				break
			}
			var c tlv
			s := element(p[pos:], &c, depth+1)
			if s <= 0 {
				return s
			}
			pos += s
		}
		t.hdr, t.len = i, pos-i
		return pos + 2
	}
	size := int(l)
	if l&0x80 != 0 {
		k := int(l & 0x7f)
		if k > 4 {
			return -1
		}
		if i+k > n {
			return 0
		}
		size = 0
		for ; k > 0; k-- {
			size = size<<8 | int(p[i])
			i++
		}
	}
	if size > 0x7fffffff-i {
		return -1
	}
	if i+size > n {
		return 0
	}
	t.hdr, t.len = i, size
	return i + size
}

// each calls f with each element of p and its contents. It returns
// false when an element is broken or f returns false.
//
//   - depth: the elements that hold p.
func each(p []byte, depth int, f func(t *tlv, c []byte) bool) bool {
	for pos := 0; pos < len(p); {
		var t tlv
		s := element(p[pos:], &t, depth)
		if s <= 0 || !f(&t, p[pos+t.hdr:pos+t.hdr+t.len]) {
			return false
		}
		pos += s
	}
	return true
}

// stringOf appends the octets of a string to out (of a constructed
// string, its pieces in turn).
//
//   - t, c: the element and its contents.
//   - depth: the elements that hold it.
func stringOf(t *tlv, c []byte, depth int, out *[]byte) bool {
	if !t.cons {
		*out = append(*out, c...)
		return true
	}
	return each(c, depth+1, func(s *tlv, sc []byte) bool { return stringOf(s, sc, depth+1, out) })
}

// textOf sets out to a string, as stringOf reads it.
func textOf(t *tlv, c []byte, depth int, out *string) bool {
	var v []byte
	if !stringOf(t, c, depth, &v) {
		return false
	}
	*out = string(v)
	return true
}

// externalData appends the data of an EXTERNAL: its octet-aligned [1],
// or arbitrary [2] (a BIT STRING of whole octets).
//
//   - c: the contents of the EXTERNAL.
//   - depth: the elements that hold it.
func externalData(c []byte, depth int, out *[]byte) bool {
	return each(c, depth+1, func(t *tlv, tc []byte) bool {
		switch {
		case t.cls != clsContext:
		case t.tag == 1:
			return stringOf(t, tc, depth+1, out)
		case t.tag == 2 && !t.cons && t.len >= 1:
			*out = append(*out, tc[1:]...)
		}
		return true
	})
}

// mimeOf sets mime to the media type in the contents of a
// mime-media-type [32]: a SEQUENCE of the type and its parameters (T.434
// 5.19), the type alone, or the SEQUENCE in one more [32] (Annex A
// tags the type itself [32] EXPLICIT).
func mimeOf(c []byte, depth int, mime *string) bool {
	return each(c, depth, func(s *tlv, sc []byte) bool {
		switch {
		case s.cls == clsContext && s.tag == aMime && s.cons:
			return mimeOf(sc, depth+1, mime)
		case s.cls == clsUniversal && s.tag == tagSequence && s.cons:
			first := true
			return each(sc, depth+1, func(m *tlv, mc []byte) bool {
				if first && m.cls == clsUniversal && m.tag == tagIA5 {
					first = false
					return textOf(m, mc, depth+1, mime)
				}
				first = false
				return true
			})
		case s.cls == clsUniversal && s.tag == tagIA5 && *mime == "":
			return textOf(s, sc, depth, mime)
		}
		return true
	})
}

// fileOf reads the attributes of a file into f.
//
//   - c: the contents of its SEQUENCE.
func fileOf(c []byte, f *File) bool {
	const d = 3
	return each(c, d, func(t *tlv, tc []byte) bool {
		if t.cls != clsContext {
			return true
		}
		switch t.tag {
		case aFilename:
			// the name, then its prefix in pieces
			k := 0
			return t.cons && each(tc, d+1, func(s *tlv, sc []byte) bool {
				var part string
				if !textOf(s, sc, d+1, &part) {
					return false
				}
				if k == 0 {
					f.Name = part
				} else {
					f.Prefix += part
				}
				k++
				return true
			})
		case aModified:
			return textOf(t, tc, d, &f.Modified)
		case aFilesize:
			if t.cons || t.len == 0 || t.len > 8 {
				return false
			}
			v := int64(0)
			if tc[0]&0x80 != 0 {
				v = -1
			}
			for _, b := range tc {
				v = int64(uint64(v)<<8 | uint64(b))
			}
			f.Size = v
			return true
		case aContent:
			if !t.cons { // (tagged as though IMPLICIT)
				return stringOf(t, tc, d, &f.Data)
			}
			return each(tc, d+1, func(s *tlv, sc []byte) bool {
				if s.cls == clsUniversal && s.tag == tagExternal {
					return s.cons && externalData(sc, d+1, &f.Data)
				}
				return stringOf(s, sc, d+1, &f.Data)
			})
		case aMime:
			return t.cons && mimeOf(tc, d+1, &f.Mime)
		}
		return true // (the attributes that we do not use)
	})
}

// putID appends an identifier.
func putID(out []byte, cls int, cons bool, tag uint32) []byte {
	b := byte(cls << 6)
	if cons {
		b |= 0x20
	}
	if tag < 31 {
		return append(out, b|byte(tag))
	}
	out = append(out, b|0x1f)
	var v [5]byte
	n := 0
	for {
		v[n] = byte(tag & 0x7f)
		n++
		if tag >>= 7; tag == 0 {
			break
		}
	}
	for n--; n >= 0; n-- {
		x := v[n]
		if n > 0 {
			x |= 0x80
		}
		out = append(out, x)
	}
	return out
}

// putLen appends a definite length.
func putLen(out []byte, n int) []byte {
	if n < 0x80 {
		return append(out, byte(n))
	}
	k := 0
	for l := n; l != 0; l >>= 8 {
		k++
	}
	out = append(out, byte(0x80|k))
	for k--; k >= 0; k-- {
		out = append(out, byte(n>>(8*k)))
	}
	return out
}

// put appends an element of the contents c.
func put(out []byte, cls int, cons bool, tag uint32, c []byte) []byte {
	return append(putLen(putID(out, cls, cons, tag), len(c)), c...)
}

// putFile appends the SEQUENCE of the attributes of a file.
func putFile(out []byte, f *File) []byte {
	// protocol-version [28]: BIT STRING { version-3 (2) }
	a := put(nil, clsContext, true, aVersion, put(nil, clsUniversal, false, tagBitString, []byte{5, 0x20}))
	if f.Name != "" {
		e := put(nil, clsUniversal, false, tagUTF8, []byte(f.Name))
		if f.Prefix != "" {
			e = put(e, clsUniversal, false, tagUTF8, []byte(f.Prefix))
		}
		a = put(a, clsContext, true, aFilename, e)
	}
	if f.Modified != "" {
		a = put(a, clsContext, false, aModified, []byte(f.Modified))
	}
	// filesize [13] IMPLICIT INTEGER: the fewest octets
	size := uint64(len(f.Data))
	if f.Size >= 0 {
		size = uint64(f.Size)
	}
	var be []byte
	for {
		be = append([]byte{byte(size)}, be...)
		if size >>= 8; size == 0 {
			break
		}
	}
	if be[0]&0x80 != 0 {
		be = append([]byte{0}, be...)
	}
	a = put(a, clsContext, false, aFilesize, be)
	if f.Mime != "" {
		s := put(nil, clsUniversal, false, tagIA5, []byte(f.Mime))
		a = put(a, clsContext, true, aMime, put(nil, clsUniversal, true, tagSequence, s))
	}
	// data-file-content [30]: the OCTET STRING of the CHOICE
	a = put(a, clsContext, true, aContent, put(nil, clsUniversal, false, tagOctets, f.Data))
	return put(out, clsUniversal, true, tagSequence, a)
}

// Encode appends a BINARY-DATA message of the files to out and returns
// it: [APPLICATION 23] of a SEQUENCE for each file.
func Encode(out []byte, files ...*File) []byte {
	var seq []byte
	for _, f := range files {
		seq = putFile(seq, f)
	}
	return put(out, clsApplication, true, bftApplication, seq)
}

// Length returns the length of the BINARY-DATA message at the start of
// data: 0 if its end has not come yet, -1 if it is not one.
func Length(data []byte) int {
	var t tlv
	s := element(data, &t, 0)
	if s > 0 && (t.cls != clsApplication || !t.cons || t.tag != bftApplication) {
		return -1
	}
	if s == 0 && len(data) >= 1 && data[0] != 0x60|bftApplication {
		return -1
	}
	return s
}

// Decode returns the files of a BINARY-DATA message, or nil and false
// when it is not one.
func Decode(data []byte) ([]*File, bool) {
	var t tlv
	if s := element(data, &t, 0); s <= 0 || t.cls != clsApplication || !t.cons || t.tag != bftApplication {
		return nil, false
	}
	var files []*File
	ok := each(data[t.hdr:t.hdr+t.len], 1, func(s *tlv, c []byte) bool {
		if s.cls != clsUniversal || s.tag != tagSequence || !s.cons {
			return false
		}
		f := &File{Size: -1}
		if !fileOf(c, f) {
			return false
		}
		files = append(files, f)
		return true
	})
	if !ok {
		return nil, false
	}
	return files, true
}
