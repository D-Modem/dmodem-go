// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"testing"
)

// hayesXIDTemplate returns the whole XID information field of a Hayes
// modem (the template at 765Fh), from the format identifier on.
//
// Parameters:
//   - k: the window (S69), limited to 1 to 7.
//   - p0: the V.42bis P0.
//   - s46: the protocol selection.
//   - aftCaps, aftOpts: the AFT values.
func hayesXIDTemplate(k, p0, s46, aftCaps, aftOpts byte) []byte {
	head := []byte{
		0x82,             // FI
		0x80, 0x00, 0x13, // GI 80h, GL 19
		0x03, 0x03, 0x8a, 0x89, 0x00, // HDLC options
		0x05, 0x02, 0x04, 0x00, // N401 transmit
		0x06, 0x02, 0x04, 0x00, // N401 receive
		0x07, 0x01, 0x00, // k transmit
		0x08, 0x01, 0x00, // k receive
		0xf0, 0x00, 0x0f, // GI F0h, GL 15
		0x00, 0x03, 0x56, 0x34, 0x32, // "V42"
		0x01, 0x01, 0x00, // V.42bis P0
		0x02, 0x02, 0x04, 0x00, // P1 1024
		0x03, 0x01, 0x20, // P2 32
		0xff, // the private part
	}
	head[19] = min(max(k, 1), 7)
	head[22] = head[19]
	head[33] = p0
	return putHayesSets(head, HayesLocal(s46, aftCaps, aftOpts))
}

// TestHayesXidTemplate checks the Hayes XID with compression on (S69 7,
// so k 7; P0 03h; S46 138, so HMP P1 8Ah and P2 01h) against the
// template of the firmware, octet for octet.
func TestHayesXidTemplate(t *testing.T) {
	want := []byte{
		0x82,
		0x80, 0x00, 0x13,
		0x03, 0x03, 0x8a, 0x89, 0x00,
		0x05, 0x02, 0x04, 0x00,
		0x06, 0x02, 0x04, 0x00,
		0x07, 0x01, 0x07,
		0x08, 0x01, 0x07,
		0xf0, 0x00, 0x0f,
		0x00, 0x03, 0x56, 0x34, 0x32,
		0x01, 0x01, 0x03,
		0x02, 0x02, 0x04, 0x00,
		0x03, 0x01, 0x20,
		0xff,
		0xff, 0x03, 0x41, 0x46, 0x54, 0x01, 0x01, 0x5a, 0x02, 0x01, 0x06,
		0xff, 0x03, 0x48, 0x4d, 0x50, 0x01, 0x01, 0x8a, 0x02, 0x01, 0x01,
	}
	if got := hayesXIDTemplate(7, 0x03, HayesS46LAPMComp, 0x5a, 0x06); !bytes.Equal(got, want) {
		t.Errorf("template %x", got)
	}
	// k is limited to 1 to 7; without compression HMP P2 is 0.
	b := hayesXIDTemplate(15, 0x00, HayesS46LAPM, 0, 0)
	if b[19] != 7 || b[22] != 7 || b[33] != 0 || b[len(b)-4] != HayesS46LAPM || b[len(b)-1] != 0 {
		t.Errorf("template %x", b)
	}
}

// parseUser gives each (PI, PV) of a user data subfield (after its GI)
// to the parser of the Hayes sets, and returns the sets.
func parseUser(u []byte) HayesSets {
	var p hayesSetParser
	forEachParam(u, p.param)
	return p.sets
}

// TestHayesXidParser parses the private part with the two sets, with an
// unknown set between them and a V.44 set after them, and without the
// sets.
func TestHayesXidParser(t *testing.T) {
	u := hayesXIDTemplate(7, 0x03, HayesS46LAPMComp, 0x5a, 0x06)[42:]
	want := HayesSets{AFT: true, HMP: true, AftP1: 0x5a, AftP2: 0x06, HmpP1: 0x8a, HmpP2: 0x01}
	if s := parseUser(u); s != want {
		t.Errorf("sets %+v", s)
	}
	// An unknown set "XYZ" (its P1 and P2 ignored) between them, and the
	// set of V.44 (PI 40h) with its own P1 and P2 after HMP.
	xyz := []byte{0xff, 0x03, 'X', 'Y', 'Z', 0x01, 0x01, 0xee, 0x02, 0x01, 0xee}
	v44 := []byte{0x40, 0x03, 'V', '4', '4', 0x01, 0x01, 0x77, 0x02, 0x01, 0x77}
	v := append(append(append(append([]byte{}, u[:11]...), xyz...), u[11:]...), v44...)
	if s := parseUser(v); s != want {
		t.Errorf("sets with others %+v", s)
	}
	// Only an unknown set, or nothing: not a Hayes modem.
	if s := parseUser(xyz); s.AFT || s.HMP {
		t.Errorf("unknown set %+v", s)
	}
	if s := parseUser(nil); s.AFT || s.HMP {
		t.Errorf("no sets %+v", s)
	}
}

// TestHayesXidSelection checks the results and the three rules of the
// selection of the compression.
func TestHayesXidSelection(t *testing.T) {
	comp := HayesLocal(HayesS46LAPMComp, 0x0f, 0x02)
	plain := HayesLocal(HayesS46LAPM, 0x03, 0x04)
	a := HayesAgree(comp, plain)
	if !a.Hayes || a.AftCaps != 0x03 || a.AftOpts != 0x06 || !a.AFT || a.Comp {
		t.Errorf("agreed %+v", a)
	}
	// AFT only when the AND of AFT P1 is not 0.
	if HayesAgree(HayesLocal(HayesS46LAPM, 0x01, 0), HayesLocal(HayesS46LAPM, 0x02, 0)).AFT {
		t.Error("AFT with no common capability")
	}
	// 1: no compression flag, none (also with V.42bis agreed).
	if HayesSelect(a, true) != HayesNone || HayesCompResult(HayesSelect(a, false)) != 69 {
		t.Error("compression without the flag")
	}
	// 2 and 3: the flag, V.42bis if agreed, else ADC.
	a = HayesAgree(comp, comp)
	if !a.Comp || HayesSelect(a, true) != HayesV42bis || HayesSelect(a, false) != HayesAdc {
		t.Errorf("selection with the flag %+v", a)
	}
	if HayesCompResult(HayesV42bis) != 67 || HayesCompResult(HayesAdc) != 68 {
		t.Error("result codes")
	}
	// A remote without the HMP set is not a Hayes modem.
	if a = HayesAgree(comp, HayesSets{}); a.Hayes || HayesSelect(a, false) != HayesNone {
		t.Errorf("no HMP set %+v", a)
	}
}

// hayesConfig returns LAPM with the Hayes sets (S46 s46) and no V.44.
func hayesConfig(s46 byte) Config {
	return Config{EC: true, Detect: true, Comp: 3, Hayes: s46}
}

// TestLapmHayesAdc runs two links with the Hayes sets (S46 138 or 136)
// back to back: ADC both ways when V.42bis is not offered, V.42bis when
// it is, and no compression without the flag (also with V.42bis).
// Without S46 at either side, the usual rules of V.42.
func TestLapmHayesAdc(t *testing.T) {
	cases := []struct {
		c46, a46 byte
		v42bis   bool
		comp     string
	}{
		{138, 138, false, "ADC"},
		{138, 138, true, "V42bis"},
		{138, 136, true, "NONE"},
		{136, 136, false, "NONE"},
		{0, 138, true, "V42bis"},
		{0, 0, false, "NONE"},
	}
	for _, tc := range cases {
		p := newPair(t, hayesConfig(tc.c46), hayesConfig(tc.a46), 30)
		p.oa.rate, p.ob.rate = 9600, 9600
		if !tc.v42bis {
			// (Comp 3 with no algorithm offered in the XID)
			p.a.cfg.Comp42, p.b.cfg.Comp42 = 0, 0
		}
		p.run(9600 * 3)
		if !p.oa.has(Up) || !p.ob.has(Up) {
			t.Fatalf("S46 %d/%d: not up", tc.c46, tc.a46)
		}
		if ca, cb := p.a.Compression(), p.b.Compression(); ca != tc.comp || cb != tc.comp {
			t.Errorf("S46 %d/%d: compression %s/%s, want %s", tc.c46, tc.a46, ca, cb, tc.comp)
		}
		v76Transfer(t, "clean", p, 30000, 20000, 9600*60)
		if tc.comp == "ADC" {
			p.ber = 1e-4
			v76Transfer(t, "ADC with noise", p, 5000, 5000, 9600*20)
		}
	}
}

// TestLapmHayesPeer sends the XID command of a Hayes modem (P0 0: no
// V.42bis) to an answerer with S46 138: its response has the Hayes sets,
// and the call has ADC. An answerer without S46 sends no Hayes sets and
// has no ADC. A caller with S46 sends the sets in its command.
func TestLapmHayesPeer(t *testing.T) {
	cmd := append([]byte{0x03, 0xaf}, hayesXIDTemplate(7, 0x00, HayesS46LAPMComp, 0, 0)...)
	sets := []byte{0xff, 0x03, 0x48, 0x4d, 0x50, 0x01, 0x01, 0x8a, 0x02, 0x01, 0x01}
	for _, s46 := range []byte{0, HayesS46LAPMComp} {
		var l Link
		if err := l.Init(&testOwner{}, false, hayesConfig(s46)); err != nil {
			t.Fatal(err)
		}
		l.Start(true, false, false)
		out := exchange(&l, [][]byte{cmd}, 4)
		if len(out) != 1 || bytes.Contains(out[0], sets) != (s46 != 0) {
			t.Errorf("S46 %d: the XID response of the answerer %x", s46, out)
		}
		if l.Config().Adc != (s46 != 0) {
			t.Errorf("S46 %d: ADC %v", s46, l.Config().Adc)
		}
	}
	var l Link
	if err := l.Init(&testOwner{}, true, hayesConfig(HayesS46LAPMComp)); err != nil {
		t.Fatal(err)
	}
	l.Start(true, false, false)
	if out := exchange(&l, nil, 4); len(out) != 1 || !bytes.Contains(out[0], sets) {
		t.Errorf("the XID of the caller %x", out)
	}
}
