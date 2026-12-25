// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"testing"
)

// upPair makes a pair with the configuration cfg on both sides and
// runs it until both links are up.
func upPair(t *testing.T, cfg Config) *pair {
	t.Helper()
	p := newPair(t, cfg, cfg, 30)
	for range 20 {
		if p.oa.has(Up) && p.ob.has(Up) {
			return p
		}
		p.run(2400)
	}
	t.Fatalf("not up: A %v, B %v", p.oa.status, p.ob.status)
	return nil
}

// TestLapbSlowDTE checks that X.75 and V.120 give all the data to a DTE
// that takes few characters at a time: the link holds the rest and
// sends RNR.
func TestLapbSlowDTE(t *testing.T) {
	for _, b2 := range []B2{B2X75, B2V120} {
		p := upPair(t, Config{B2: b2})
		p.ob.slow = 3
		da := testData(4000)
		p.oa.tx = bytes.Clone(da)
		for range 200 {
			p.run(2400)
			if len(p.ob.rx) == len(da) {
				break
			}
		}
		if !bytes.Equal(p.ob.rx, da) {
			t.Fatalf("B2 %d: B received %d of %d bytes", b2.CAPIB2(), len(p.ob.rx), len(da))
		}
	}
}

// TestLapbCalledEndStarts checks that a called end sends its own SABM
// when no SABM comes (4 T1). Here both ends are called ends: their
// SABMEs cross, and each one connects on the UA of the other. (In
// V.120 the addresses do not depend on the end.)
func TestLapbCalledEndStarts(t *testing.T) {
	cfg := Config{B2: B2V120}
	p := newPair(t, cfg, cfg, 30)
	p.oa.status = nil
	if err := p.a.Init(&p.oa, false, cfg); err != nil {
		t.Fatal(err)
	}
	p.a.SetOnline(true)
	p.a.Start(true, false, false)
	p.run(2400 * 100)
	if !p.oa.has(Up) || !p.ob.has(Up) {
		t.Fatalf("not up: A %v, B %v", p.oa.status, p.ob.status)
	}
}

// TestLapbRemoteDisc checks a release by the remote: DISC, UA, both
// ends Released.
func TestLapbRemoteDisc(t *testing.T) {
	p := upPair(t, Config{B2: B2X75})
	p.b.Disconnect()
	p.run(2400)
	if !p.oa.has(Released) || !p.ob.has(Released) {
		t.Fatalf("not released: A %v, B %v", p.oa.status, p.ob.status)
	}
}

// pppFrame returns a frame in the asynchronous framing of RFC 1662:
// flag, the octets and their FCS-16 with escapes, flag.
func pppFrame(d []byte) []byte {
	out := []byte{flag}
	put := func(c byte) {
		if c == flag || c == pppEsc || c < 0x20 {
			out = append(out, pppEsc, c^0x20)
			return
		}
		out = append(out, c)
	}
	for _, c := range d {
		put(c)
	}
	fcs := ^FCS16(d)
	put(byte(fcs))
	put(byte(fcs >> 8))
	return append(out, flag)
}

// TestPPPSync sends PPP frames both ways: the frames of the DTE go on
// the line without their asynchronous framing, and come to the other
// DTE with it again. A frame with a bad FCS is dropped.
func TestPPPSync(t *testing.T) {
	p := upPair(t, Config{B2: B2PPP})
	if p.a.Protocol() != PPP {
		t.Fatalf("protocol %v", p.a.Protocol())
	}
	frames := [][]byte{
		{0xff, 0x03, 0xc0, 0x21, 0x01, 0x01, 0x00, 0x04},
		append([]byte{0xff, 0x03, 0x00, 0x21}, testData(1500)...),
		{0xff, 0x03, 0x7e, 0x7d, 0x11, 0x13},
	}
	var want, sent []byte
	for _, f := range frames {
		sent = append(sent, pppFrame(f)...)
		want = append(want, pppFrame(f)...)
	}
	bad := pppFrame([]byte{0xff, 0x03, 0x01})
	bad[3] ^= 1
	sent = append(bad, sent...)
	p.oa.tx = sent
	p.ob.tx = bytes.Clone(sent)
	for range 20 {
		p.run(2400)
	}
	if !bytes.Equal(p.ob.rx, want) {
		t.Errorf("B received %d bytes, want %d", len(p.ob.rx), len(want))
	}
	if !bytes.Equal(p.oa.rx, want) {
		t.Errorf("A received %d bytes, want %d", len(p.oa.rx), len(want))
	}
}

// TestB2FromCAPI checks the B2 protocol numbers of CAPI.
func TestB2FromCAPI(t *testing.T) {
	for n, want := range map[int]B2{0: B2X75, 5: B2PPP, 7: B2Modem, 9: B2V120, 3: B2Modem} {
		if got := B2FromCAPI(n); got != want {
			t.Errorf("B2FromCAPI(%d) = %d, want %d", n, got, want)
		}
		if want != B2Modem && want.CAPIB2() != n {
			t.Errorf("CAPIB2 of %d = %d", want, want.CAPIB2())
		}
	}
}

// TestLapbZDES checks the encryption of ZyXEL: DES and triple DES with
// the PKDS key and with the key of ATCK, on X.75 and V.120 (the data
// both ways on a noisy line); no encryption when the remote has none;
// and a release with S102 bit 3 then.
func TestLapbZDES(t *testing.T) {
	key := ZDESKey("secret")
	for _, tc := range []struct {
		name   string
		b2     B2
		za, zb int
		up     bool
	}{
		{"X.75 DES PKDS", B2X75, ZDESOn, ZDESOn, true},
		{"X.75 3DES PKDS", B2X75, ZDESOn | ZDESTriple, ZDESOn | ZDESTriple, true},
		{"V.120 DES ATCK", B2V120, ZDESOn | ZDESNoPKDS, ZDESOn, true},
		{"X.75 3DES ATCK", B2X75, ZDESOn | ZDESTriple | ZDESNoPKDS, ZDESOn | ZDESTriple | ZDESNoPKDS, true},
		{"remote without", B2X75, ZDESOn, 0, true},
		{"required", B2X75, ZDESOn | ZDESRequired, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ca := Config{B2: tc.b2, ZDES: tc.za, ZKey: key}
			cb := Config{B2: tc.b2, ZDES: tc.zb, ZKey: key}
			p := newPair(t, ca, cb, 30)
			p.ber = 3e-5
			p.run(2400 * 30)
			if !tc.up {
				if !p.oa.has(Released) {
					t.Fatalf("A not released: %v", p.oa.status)
				}
				return
			}
			on := tc.za&ZDESOn != 0 && tc.zb&ZDESOn != 0
			if p.a.lapb.z.on != on || p.b.lapb.z.on != on {
				t.Fatalf("encryption %v/%v, want %v", p.a.lapb.z.on, p.b.lapb.z.on, on)
			}
			da, db := testData(3000), testData(2000)
			p.oa.tx, p.ob.tx = bytes.Clone(da), bytes.Clone(db)
			for range 100 {
				p.run(2400)
				if bytes.Equal(p.ob.rx, da) && bytes.Equal(p.oa.rx, db) {
					break
				}
			}
			if !bytes.Equal(p.ob.rx, da) || !bytes.Equal(p.oa.rx, db) {
				t.Fatalf("B got %d of %d, A got %d of %d", len(p.ob.rx), len(da), len(p.oa.rx), len(db))
			}
		})
	}
}
