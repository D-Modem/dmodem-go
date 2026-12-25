// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// m10Owner is a test owner with the MNP 10 part: one modulation that
// runs, a set it can change to, and the shifts that the link asked.
type m10Owner struct {
	testOwner
	mods   uint32
	mod    Mod
	dbm    int
	eqm    int
	level  int
	shifts []Shift
	// refuse makes MNP10Shift return false.
	refuse bool
}

func (o *m10Owner) MNP10Mods() uint32         { return o.mods }
func (o *m10Owner) MNP10Mod() Mod             { return o.mod }
func (o *m10Owner) MNP10Line() (dbm, eqm int) { return o.dbm, o.eqm }
func (o *m10Owner) MNP10TxLevel(db int)       { o.level = db }

// MNP10Shift records the shift. The pumps change at once to the
// modulation and rate asked; the test then calls MNP10ShiftDone.
func (o *m10Owner) MNP10Shift(s Shift) bool {
	o.shifts = append(o.shifts, s)
	if o.refuse {
		return false
	}
	o.mod, o.rate = s.Mod, s.Rate
	return true
}

// m10Pair is two links with MNP 10 owners back to back.
type m10Pair struct {
	pair
	ma, mb m10Owner
	logA   []string
	logB   []string
}

// newM10Pair makes two MNP links that offer MNP 10, both on V.32bis at
// rate. The logs of both are kept.
func newM10Pair(t *testing.T, ca, cb Config, rate int) *m10Pair {
	t.Helper()
	p := &m10Pair{}
	p.r = rand.New(rand.NewPCG(7, 9))
	for _, o := range []*m10Owner{&p.ma, &p.mb} {
		o.rate = rate
		o.mod = ModV32B
		o.mods = ModV32B.Bit() | ModV22B.Bit() | ModV22.Bit()
		o.dbm, o.eqm = -20, 10
	}
	p.a.Log = func(f string, args ...any) {
		p.logA = append(p.logA, fmt.Sprintf(f, args...))
		if testing.Verbose() {
			t.Logf("A: "+f, args...)
		}
	}
	p.b.Log = func(f string, args ...any) {
		p.logB = append(p.logB, fmt.Sprintf(f, args...))
		if testing.Verbose() {
			t.Logf("B: "+f, args...)
		}
	}
	if err := p.a.Init(&p.ma, true, ca); err != nil {
		t.Fatal(err)
	}
	if err := p.b.Init(&p.mb, false, cb); err != nil {
		t.Fatal(err)
	}
	p.a.SetOnline(true)
	p.b.SetOnline(true)
	p.a.Start(true, ca.Detect, false)
	p.b.Start(true, cb.Detect, false)
	p.ab = bytes.Repeat([]byte{1}, 30)
	p.ba = bytes.Repeat([]byte{1}, 30)
	return p
}

// up runs the pair until both links are up.
func (p *m10Pair) up(t *testing.T) {
	t.Helper()
	for range 40 {
		if p.ma.has(Up) && p.mb.has(Up) {
			return
		}
		p.run(2400)
	}
	t.Fatalf("not up: A %v, B %v", p.ma.status, p.mb.status)
}

// logHas tells whether a line of log starts with s.
func logHas(log []string, s string) bool {
	for _, l := range log {
		if strings.HasPrefix(l, s) {
			return true
		}
	}
	return false
}

// mnp10Cfg returns the configuration of MNP 10 without V.42.
func mnp10Cfg() Config {
	c := DefaultConfig()
	c.EC, c.Comp = false, 0
	c.MNPFirst = true
	c.MNP10 = true
	return c
}

// TestMNP10Agree checks the LRs of MNP 10: both sides agree on it
// with the extension of D-Modem, and each makes the ladder of
// V.32bis. Without the offer of one side, the call has no MNP 10.
func TestMNP10Agree(t *testing.T) {
	cases := []struct {
		name     string
		b        func(*Config)
		want     bool
		wantLine string
	}{
		{"both", func(*Config) {}, true, "mnp10: agreed: 4f 3d 00 00, fallback, fall forward, D-Modem's modulations."},
		{"no extension", func(c *Config) { c.MNP10NoExt = true }, true, "mnp10: agreed: 4f 3d 00 00, fallback, fall forward."},
		{"cellular", func(c *Config) { c.MNP10Cellular = true }, true, "mnp10: agreed: cf 3d 00 00, cellular, fallback, fall forward, D-Modem's modulations."},
		{"answerer without", func(c *Config) { c.MNP10 = false }, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ca, cb := mnp10Cfg(), mnp10Cfg()
			tc.b(&cb)
			p := newM10Pair(t, ca, cb, 14400)
			p.up(t)
			if p.a.MNP10() != tc.want || p.b.MNP10() != tc.want {
				t.Fatalf("MNP10 %v/%v, want %v", p.a.MNP10(), p.b.MNP10(), tc.want)
			}
			if tc.want && (!logHas(p.logA, tc.wantLine) || !logHas(p.logB, tc.wantLine)) {
				t.Errorf("no %q in the logs:\nA %q\nB %q", tc.wantLine, p.logA, p.logB)
			}
			data := testData(3000)
			p.ma.tx = append(p.ma.tx, data...)
			p.mb.tx = append(p.mb.tx, data...)
			for range 20 {
				p.run(2400)
			}
			if !bytes.Equal(p.ma.rx, data) || !bytes.Equal(p.mb.rx, data) {
				t.Errorf("data: A got %d, B got %d of %d", len(p.ma.rx), len(p.mb.rx), len(data))
			}
		})
	}
}

// TestMNP10LRLimit checks the length of the LR of the initiator: with
// V.42bis offered too, the extension and the line quality do not go,
// and MNP 10 still is agreed.
func TestMNP10LRLimit(t *testing.T) {
	ca := mnp10Cfg()
	ca.Comp, ca.Comp42, ca.MNPV42bis = 3, 3, true
	p := newM10Pair(t, ca, ca, 14400)
	p.up(t)
	if !p.a.MNP10() || p.a.Compression() != "V42bis" {
		t.Errorf("MNP10 %v, compression %s, want MNP 10 with V.42bis", p.a.MNP10(), p.a.Compression())
	}
	// The LR of the initiator again, as it went.
	if f := p.a.mnp.buildLR(); f.size > m10LRMax {
		t.Errorf("the LR has %d octets, at most %d", f.size, m10LRMax)
	}
	if p.a.mnp.m10Cut {
		t.Errorf("MNP 10 cut: %q", p.logA)
	}
}

// TestMNP10Shift checks a fallback and a fall forward of V.32bis: the
// two links ask the pumps for a rate renegotiation, take the new rate
// and send the data that was outstanding again.
func TestMNP10Shift(t *testing.T) {
	p := newM10Pair(t, mnp10Cfg(), mnp10Cfg(), 14400)
	p.up(t)
	data := testData(20000)
	p.ma.tx = append(p.ma.tx, data...)
	p.mb.tx = append(p.mb.tx, data...)
	p.run(2400)
	// A asks for the fallback, as on a line with errors.
	p.a.mnp.fbStart()
	for i := 0; i < 40 && (len(p.ma.shifts) == 0 || len(p.mb.shifts) == 0); i++ {
		p.run(240)
	}
	if len(p.ma.shifts) != 1 || len(p.mb.shifts) != 1 {
		t.Fatalf("shifts: A %v, B %v", p.ma.shifts, p.mb.shifts)
	}
	want := Shift{Kind: ShiftReneg, Mod: ModV32B, Rate: 12000, Lead: true}
	if p.ma.shifts[0] != want {
		t.Errorf("A shift %+v, want %+v", p.ma.shifts[0], want)
	}
	want.Lead = false
	if p.mb.shifts[0] != want {
		t.Errorf("B shift %+v, want %+v", p.mb.shifts[0], want)
	}
	if !p.a.MNP10Shifting() || !p.b.MNP10Shifting() {
		t.Fatal("not waiting for the pumps")
	}
	// The pumps are up again: the line starts with marks.
	p.ab = bytes.Repeat([]byte{1}, 30)
	p.ba = bytes.Repeat([]byte{1}, 30)
	p.a.MNP10ShiftDone(true)
	p.b.MNP10ShiftDone(true)
	for range 200 {
		if len(p.ma.rx) == len(data) && len(p.mb.rx) == len(data) {
			break
		}
		p.run(2400)
	}
	if !bytes.Equal(p.ma.rx, data) || !bytes.Equal(p.mb.rx, data) {
		t.Fatalf("data: A got %d, B got %d of %d", len(p.ma.rx), len(p.mb.rx), len(data))
	}
	if !logHas(p.logA, "mnp10: shifted to V.32bis 12000") || !logHas(p.logB, "mnp10: shifted to V.32bis 12000") {
		t.Errorf("no shift in the logs:\nA %q\nB %q", p.logA, p.logB)
	}
	// With a good line, P grows to full in about 30 s, and one side
	// asks to go up again.
	for i := 0; i < 400 && (len(p.ma.shifts) < 2 || len(p.mb.shifts) < 2); i++ {
		p.run(2400)
	}
	if len(p.ma.shifts) != 2 || len(p.mb.shifts) != 2 {
		t.Fatalf("shifts: A %v, B %v", p.ma.shifts, p.mb.shifts)
	}
	if a, b := p.ma.shifts[1], p.mb.shifts[1]; a.Rate != 14400 || !a.Up || b.Rate != 14400 || !b.Up || a.Lead == b.Lead {
		t.Errorf("shifts %+v and %+v, want up to 14400", a, b)
	}
}

// TestMNP10ShiftFailed checks a change that the pumps refuse: the link
// goes to the next modulation down, and at the end disconnects.
func TestMNP10ShiftFailed(t *testing.T) {
	p := newM10Pair(t, mnp10Cfg(), mnp10Cfg(), 14400)
	p.up(t)
	p.ma.refuse = true
	p.a.mnp.fbStart()
	for range 40 {
		if p.ma.has(Released) {
			break
		}
		p.run(2400)
	}
	if len(p.ma.shifts) < 2 {
		t.Fatalf("A shifts %v, want more than one", p.ma.shifts)
	}
	if s := p.ma.shifts[1]; s.Kind != ShiftRestart || s.Mod != ModV22B {
		t.Errorf("second shift %+v, want a start-up of V.22bis", s)
	}
}

// TestMNP10Upgrade checks MNP 10 from the XIDs of V.42 (-K1): with the
// offer at both ends, the call runs MNP 10 in HDLC frames and carries
// data each way; with it at one end only, the call stays on LAPM.
func TestMNP10Upgrade(t *testing.T) {
	for _, both := range []bool{true, false} {
		t.Run(fmt.Sprint("both ", both), func(t *testing.T) {
			ca, cb := DefaultConfig(), DefaultConfig()
			ca.MNP10, cb.MNP10 = true, true
			ca.MNP10Upgrade, cb.MNP10Upgrade = true, both
			p := newM10Pair(t, ca, cb, 14400)
			p.up(t)
			want := MNP
			if !both {
				want = LAPM
			}
			if p.a.Protocol() != want || p.b.Protocol() != want || p.a.MNP10() != both || p.b.MNP10() != both {
				t.Fatalf("protocols %v/%v, MNP 10 %v/%v\nA %q\nB %q", p.a.Protocol(), p.b.Protocol(), p.a.MNP10(), p.b.MNP10(), p.logA, p.logB)
			}
			if both && (!logHas(p.logA, "mnp: upgraded from V.42 (initiator).") || !logHas(p.logB, "mnp: upgraded from V.42 (responder).") ||
				!logHas(p.logA, "mnp: data phase, HDLC frames.")) {
				t.Fatalf("no upgrade in the logs:\nA %q\nB %q", p.logA, p.logB)
			}
			data := testData(3000)
			p.ma.tx = append(p.ma.tx, data...)
			p.mb.tx = append(p.mb.tx, data...)
			for range 20 {
				p.run(2400)
			}
			if !bytes.Equal(p.ma.rx, data) || !bytes.Equal(p.mb.rx, data) {
				t.Errorf("data: A got %d, B got %d of %d", len(p.ma.rx), len(p.mb.rx), len(data))
			}
		})
	}
}
