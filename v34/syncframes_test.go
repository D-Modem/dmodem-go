// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import "testing"

// TestSyncFrames finds a Ja and a CP frame in a stream of bits: ones
// before them, the frames back to back, then a frame with a bad CRC.
func TestSyncFrames(t *testing.T) {
	dil := v90TestDil()
	// (Build fills to whole symbols past the CRC)
	ja := dil.Build()
	ja = ja[:V90DilLength(ja)]
	cp := v90TestCp(2, 1)
	cp.CP = 1
	cpBits := cp.Build()
	cpBits = cpBits[:V90CpLength(cpBits)]
	for _, tc := range []struct {
		name  string
		kind  int
		frame []byte
	}{{"Ja", SyncDil90, ja}, {"CP", SyncCP90, cpBits}} {
		var f SyncFrames
		f.Init(tc.kind, SyncFrameMax)
		stream := make([]byte, 0, 40+3*len(tc.frame))
		for range 40 {
			stream = append(stream, 1)
		}
		stream = append(stream, tc.frame...)
		stream = append(stream, tc.frame...)
		bad := append([]byte(nil), tc.frame...)
		bad[len(bad)-1] ^= 1
		stream = append(stream, bad...)
		var got []int
		for _, b := range stream {
			if r := f.Bit(int(b)); r != SyncNone {
				got = append(got, r)
				if r == SyncGood && f.Len != len(tc.frame) {
					t.Errorf("%s: length %d, want %d", tc.name, f.Len, len(tc.frame))
				}
			}
		}
		want := []int{SyncGood, SyncGood, SyncBadCRC}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
			t.Errorf("%s: results %v, want %v", tc.name, got, want)
		}
	}
}

// TestMakeInfo0d checks the fields of INFO0d (Table 7/V.90) past those
// of INFO0, and its CRC.
func TestMakeInfo0d(t *testing.T) {
	b := MakeInfo0d(nil, 0x7F, true, true, false, false)
	if len(b) != 4+12+46 {
		t.Fatalf("length %d", len(b))
	}
	if !InfoCRCOK(b, len(b)-4-16) {
		t.Errorf("bad CRC")
	}
	var i Info0
	i.Parse(b)
	if i.Rates != 0x7F || !i.C1664 || !i.Ack || i.V92 {
		t.Errorf("INFO0 fields %+v", i)
	}
	if p := field(b, 29, 32); p != V90P2Power {
		t.Errorf("phase 2 power %d", p)
	}
	if p := field(b, 33, 37); p != V90MaxPower {
		t.Errorf("most power %d", p)
	}
	if b[39] != 1 || b[40] != 1 {
		t.Errorf("law %d, 3429 upstream %d", b[39], b[40])
	}
}
