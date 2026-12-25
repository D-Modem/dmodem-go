// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"testing"
)

// SyncCommand keeps the in-band commands of V.80 for the test.
func (o *testOwner) SyncCommand(c SyncCommand, tx, rx byte) {
	o.syncCmds = append(o.syncCmds, c)
}

// syncConfig returns a link configuration with the synchronous access
// mode of V.80.
func syncConfig(cfg SyncConfig) Config { return Config{Sync: true, SyncCfg: cfg} }

// TestV80Codes checks the rate codes and the shielding codes of V.80
// (Tables 9 and 10).
func TestV80Codes(t *testing.T) {
	for _, c := range []struct {
		rate int
		code byte
	}{{1200, 0x20}, {2400, 0x21}, {4800, 0x22}, {9600, 0x24}, {28800, 0x2c}, {33600, 0x2e}, {56000, 0x2e}} {
		if got := V80RateCode(c.rate); got != c.code {
			t.Errorf("V80RateCode(%d) = %#x, want %#x", c.rate, got, c.code)
		}
		if c.rate <= 33600 && V80CodeRate(c.code) != c.rate {
			t.Errorf("V80CodeRate(%#x) = %d, want %d", c.code, V80CodeRate(c.code), c.rate)
		}
	}
	for _, c := range []struct {
		code byte
		want []byte
	}{
		{0x5c, []byte{0x19}}, {0xa1, []byte{0x13}}, {0x77, []byte{0x99, 0x99}},
		{0xa4, []byte{0x19, 0x99}}, {0xa7, []byte{0x99, 0x19}}, {0xaf, []byte{0x13, 0x11}},
	} {
		got, ok := v80Unshield(c.code)
		if !ok || !bytes.Equal(got, c.want) {
			t.Errorf("v80Unshield(%#x) = % x, want % x", c.code, got, c.want)
		}
	}
	if _, ok := v80Unshield(0xb0); ok {
		t.Error("v80Unshield(0xb0) is a shielding code")
	}
}

// TestV80Transparent sends octets in the transparent sub-mode: the
// receiver hunts for the SYN, then gives the octets with EM shielded,
// and the sender reports its underrun.
func TestV80Transparent(t *testing.T) {
	cfg := SyncConfig{TransIdle: 1, Syn1: 0x16, Syn2: 0xff}
	p := newPair(t, syncConfig(cfg), syncConfig(cfg), 3)
	if !p.a.Sync() || p.a.SyncMode() != 1 || !p.oa.has(Up) {
		t.Fatalf("not in the transparent sub-mode: %v %d %v", p.a.Sync(), p.a.SyncMode(), p.oa.status)
	}
	// (the SYN first, so that B finds it)
	p.run(240)
	if !bytes.HasPrefix(p.oa.rx, []byte{V80EM, V80Under, 0x16}) {
		t.Errorf("A's DTE got % x, want the underrun, then the SYN", p.oa.rx)
	}
	p.ob.rx = nil
	p.oa.tx = []byte("hello\x19\x5cworld\x19\xbb")
	p.run(2400)
	want := []byte("hello\x19\x5cworld\x16")
	if !bytes.Contains(p.ob.rx, want) {
		t.Errorf("B's DTE got %q, want %q", p.ob.rx, want)
	}
	if n := bytes.Count(p.oa.rx, []byte{V80EM, V80Under}); n != 2 {
		t.Errorf("A's DTE got %d underruns, want 2", n)
	}
	if len(p.oa.syncCmds) != 1 || p.oa.syncCmds[0] != SyncEcs {
		t.Errorf("A's commands %v, want online command state", p.oa.syncCmds)
	}
}

// TestV80Framed sends HDLC frames in the framed sub-mode, with each
// FCS: the receiver reports the flag after its hunt, then each frame
// with <EM><flag>; seven 1s are <EM><mark>.
func TestV80Framed(t *testing.T) {
	for crc := range 3 {
		cfg := SyncConfig{CRC: crc, Syn1: 0xff, Syn2: 0xff}
		p := newPair(t, syncConfig(cfg), syncConfig(cfg), 5)
		// (the DTE begins with a flag: the framed sub-mode)
		p.oa.tx = []byte("\x19\xb1frame\x7e\x11one\x19\xb1second\x19\xa4\x19\xb1")
		p.ob.tx = []byte("\x19\xb1")
		p.run(2400)
		want := []byte("\x19\xb2frame\x7e\x11one\x19\xb1second\x19\x5c\x19\x76\x19\xb1")
		if !bytes.HasPrefix(p.ob.rx, want) {
			t.Errorf("crc %d: B's DTE got % x, want % x", crc, p.ob.rx, want)
		}
		if p.b.SyncMode() != 2 || p.b.Stats().RxFrames != 2 {
			t.Errorf("crc %d: B's mode %d, frames %d", crc, p.b.SyncMode(), p.b.Stats().RxFrames)
		}
		// An abort: <EM><mark> and the hunt, then the next flag. (The
		// octets that can be the FCS are held back, and lost.)
		p.ob.rx = nil
		p.oa.tx = []byte("cut!\x19\xb2")
		p.run(480)
		if !bytes.Contains(p.ob.rx, []byte("cut!"[:4-[3]int{0, 2, 4}[crc]]+"\x19\xb0\x19\xb2")) {
			t.Errorf("crc %d: after an abort B's DTE got % x", crc, p.ob.rx)
		}
	}
}

// TestV80Underrun checks an underrun in a frame (+ESA <framed_un_ov>
// 1): a flag, the octets dropped until <EM><resume>, then <EM><unum>
// with their number.
func TestV80Underrun(t *testing.T) {
	cfg := SyncConfig{FramedUnOv: 1, CRC: 1, Syn1: 0xff, Syn2: 0xff}
	p := newPair(t, syncConfig(cfg), syncConfig(cfg), 0)
	p.oa.tx = []byte("\x19\xb1abc")
	p.run(240)
	p.oa.rx = nil
	p.oa.tx = []byte("xyz\x19\xb7")
	p.run(240)
	want := []byte{V80EM, V80UNum, 3 << 1, 0}
	if !bytes.Contains(p.oa.rx, want) {
		t.Errorf("A's DTE got % x, want % x", p.oa.rx, want)
	}
}

// TestV80Report checks <EM><bnum> every report period (+ITF).
func TestV80Report(t *testing.T) {
	cfg := SyncConfig{ReportPeriod: 10, Syn1: 0xff, Syn2: 0xff}
	p := newPair(t, syncConfig(cfg), syncConfig(cfg), 0)
	p.run(2400) // one second at 2400 bit/s: ten reports
	if n := bytes.Count(p.oa.rx, []byte{V80EM, V80BNum}); n < 9 || n > 11 {
		t.Errorf("%d reports in a second, want 10: % x", n, p.oa.rx)
	}
}
