// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g711

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestRoundTrip checks that each octet comes back unchanged through a
// linear sample, in both laws.
func TestRoundTrip(t *testing.T) {
	for _, law := range []Law{ULaw, ALaw} {
		for i := 0; i < 256; i++ {
			var s [1]int16
			var o [1]byte
			Decode(law, s[:], []byte{byte(i)})
			Encode(law, o[:], s[:])
			if o[0] != byte(i) {
				t.Errorf("law %d: octet %#02x -> %d -> %#02x", law, i, s[0], o[0])
			}
		}
	}
}

// TestKnownValues checks values from G.711 Table 1 and Table 2.
func TestKnownValues(t *testing.T) {
	cases := []struct {
		law Law
		in  int16
		out byte
	}{
		{ULaw, 0, 0xFF}, {ULaw, 32767, 0x80}, {ULaw, -32768, 0x00},
		{ALaw, 0, 0xD5}, {ALaw, 32767, 0xAA}, {ALaw, -32768, 0x2A},
	}
	for _, c := range cases {
		var o [1]byte
		Encode(c.law, o[:], []int16{c.in})
		if o[0] != c.out {
			t.Errorf("law %d: %d -> %#02x, want %#02x", c.law, c.in, o[0], c.out)
		}
	}
}

// BenchmarkDecodeEncode measures one 20 ms frame through both
// directions.
func BenchmarkDecodeEncode(b *testing.B) {
	src := make([]byte, 160)
	s := make([]int16, 160)
	for i := range src {
		src[i] = byte(i)
	}
	for b.Loop() {
		Decode(ULaw, s, src)
		Encode(ULaw, src, s)
	}
}

// TestGoldenCpp checks the octets against the C++ modem's g711.h, from
// testdata/golden.txt (scripts/golden.sh).
func TestGoldenCpp(t *testing.T) {
	data, err := os.ReadFile("../testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || (f[0] != "ulaw" && f[0] != "alaw") {
			continue
		}
		law := ULaw
		if f[0] == "alaw" {
			law = ALaw
		}
		for i, h := range f[1:] {
			x := int16(-32768 + 7*i)
			var o [1]byte
			Encode(law, o[:], []int16{x})
			if fmt.Sprintf("%02x", o[0]) != h {
				t.Fatalf("%s: %d -> %02x, want %s", f[0], x, o[0], h)
			}
		}
	}
}
