// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t38

import "testing"

// FuzzReceivers gives any octets to the decoder and to each receiver.
// They must not panic. A decoded packet must encode again, in
// version 2 (the 1998 decoder takes the 2002 values in 4 bits, as the
// C++ decoder does).
func FuzzReceivers(f *testing.F) {
	f.Add([]byte{0xc0, 0x02, 0x80, 0x00, 0x02, 0xff, 0xc8, 0x01, 0x40})
	f.Add(fecPacket(3, 200))
	f.Add([]byte{0x80, 0x60, 0xff, 0xfe, 0x00, 0x00, 0x1f, 0x40, 0x11, 0x22, 0x33, 0x44, 0x06})
	f.Fuzz(func(t *testing.T, b []byte) {
		for v := range 3 {
			if p, err := Decode(b, v); err == nil && len(p.Fields) == 0 {
				if _, err := p.Encode(2); err != nil {
					t.Errorf("version %d: % x decodes but does not encode", v, b)
				}
			}
		}
		nop := func([]byte, uint16) {}
		rx := NewUDPTLRx()
		_ = rx.Packet(b, nop)
		_ = rx.Packet(b, nop)
		var tp TPKTRx
		_ = tp.Data(b, nop)
		_, _ = NewRTPRx(-1).Packet(b, nop)
	})
}
