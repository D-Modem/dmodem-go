// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"testing"
)

// The XID command of a recorded Courier call. Its user data subfield
// has "HST", its capability (options 07, rates fc) and f1 06.
var courierXIDCmd = []byte{0x03, 0xaf, 0x82, 0x80,
	0x00, 0x13, 0x03, 0x03, 0x8e, 0x89, 0x00, 0x05, 0x02, 0x07,
	0xa0, 0x06, 0x02, 0x07, 0xa0, 0x07, 0x01, 0x0f, 0x08, 0x01,
	0x0f, 0xf0, 0x00, 0x0f, 0x00, 0x03, 0x56, 0x34, 0x32, 0x01,
	0x01, 0x03, 0x02, 0x02, 0x08, 0x00, 0x03, 0x01, 0x20, 0xff,
	0xff, 0x03, 0x48, 0x53, 0x54, 0xc0, 0x02, 0x07, 0xfc, 0xf1,
	0x01, 0x06}

// courierXIDRsp returns the XID response of the Courier: the command
// with an N401 of 1024 bits.
func courierXIDRsp() []byte {
	r := bytes.Clone(courierXIDCmd)
	r[13], r[17] = 0x04, 0x04
	r[14], r[18] = 0x00, 0x00
	return r
}

// The HST part of our XID with the rates 4800, 7200 and 9600 (0x1c).
var hstXID = []byte{0xff, 0xff, 0x03, 0x48, 0x53, 0x54, 0xc0, 0x02, 0x01, 0x1c, 0xf1, 0x01, 0x06}

// The frames of a Courier: its DM before HST, and the first RR of HST.
var (
	courierDM = []byte{0x01, 0x0f}
	hstRR0    = []byte{0x05, 0x00, 0x08}
)

// rawFramer is the remote end of a frame exchange: frames to send, and
// the frames received.
type rawFramer struct {
	tx  [][]byte
	got [][]byte
	f   Frame
}

func (r *rawFramer) nextTxFrame() *Frame {
	if len(r.tx) == 0 {
		return nil
	}
	r.f = Frame{buf: r.tx[0], size: len(r.tx[0])}
	r.tx = r.tx[1:]
	return &r.f
}

func (r *rawFramer) txComplete(*Frame) {}

func (r *rawFramer) rxComplete(f *Frame) {
	r.got = append(r.got, bytes.Clone(f.buf[:f.count]))
}

// exchange sends the frames in to the link l with FCS-16, then runs
// the line for the time of secs seconds at 2400 bit/s. It returns the
// frames that l sent.
//
//   - l: the link under test.
//   - in: the frames of the remote.
//   - secs: the time to run in seconds.
func exchange(l *Link, in [][]byte, secs int) [][]byte {
	return exchangeBits(l, in, secs*2400)
}

// exchangeBits is exchange for n bits (in blocks of 24 bits) in place
// of seconds.
func exchangeBits(l *Link, in [][]byte, n int) [][]byte {
	var dl Link
	dl.owner = &testOwner{}
	var h Hdlc
	h.start(&dl)
	r := &rawFramer{tx: in}
	h.setFramer(r, true)
	buf := make([]byte, 24)
	for range (n + len(buf) - 1) / len(buf) {
		done := getBits(&h, &h.bitFramer, buf)
		for i := done; i < len(buf); i++ {
			buf[i] = 1
		}
		l.PutBits(buf)
		l.GetBits(buf)
		putBits(&h, &h.bitFramer, buf)
	}
	return r.got
}

// hasFrame tells whether one of frames is f.
func hasFrame(frames [][]byte, f []byte) bool {
	for _, x := range frames {
		if bytes.Equal(x, f) {
			return true
		}
	}
	return false
}

// isSABME tells whether f is an SABME.
func isSABME(f []byte) bool { return len(f) == 2 && f[1]&0xef == uSABME }

// TestHSTCourierXID checks HST in the XID of a Courier. An answerer
// that offers HST answers with its own offer, and changes to HST on the
// DM of the caller. A caller that gets a response with HST sends that
// DM with an FCS-16, and no SABME. When HST is up, its link starts
// with an RR of nothing. Without HST, the same XID is the XID of LAPM.
func TestHSTCourierXID(t *testing.T) {
	for _, on := range []bool{false, true} {
		cfg := Config{EC: true, Comp: 3}
		if on {
			cfg.HST = 0x1c
		}
		want := 0
		if on {
			want = 9600
		}

		var oa testOwner
		var a Link
		if err := a.Init(&oa, false, cfg); err != nil {
			t.Fatal(err)
		}
		a.Start(true, false, false)
		out := exchange(&a, [][]byte{courierXIDCmd}, 4)
		if len(out) != 1 || bytes.Contains(out[0], hstXID) != on {
			t.Fatalf("HST %v: the response of the answerer: %x", on, out)
		}
		if a.hstBps != want {
			t.Errorf("HST %v: the answerer chose %d bit/s", on, a.hstBps)
		}
		out = exchange(&a, [][]byte{courierDM}, 4)
		if oa.hstBps != want {
			t.Errorf("HST %v: the answerer changed to HST at %d bit/s", on, oa.hstBps)
		}
		sabme := false
		for _, f := range out {
			sabme = sabme || isSABME(f)
		}
		if sabme == on {
			t.Errorf("HST %v: an SABME after the DM: %v", on, sabme)
		}

		var oc testOwner
		var c Link
		if err := c.Init(&oc, true, cfg); err != nil {
			t.Fatal(err)
		}
		c.Start(true, false, false)
		out = exchange(&c, nil, 4)
		if len(out) != 1 || bytes.Contains(out[0], hstXID) != on {
			t.Fatalf("HST %v: the XID of the caller: %x", on, out)
		}
		out = exchange(&c, [][]byte{courierXIDRsp()}, 4)
		if len(out) == 0 || (on && !bytes.Equal(out[0], courierDM)) || (!on && !isSABME(out[0])) {
			t.Fatalf("HST %v: after the response: %x", on, out)
		}
		if c.hdlc.txFCS32 {
			t.Errorf("HST %v: FCS-32 out", on)
		}
		if oc.hstBps != want {
			t.Errorf("HST %v: the caller changed to HST at %d bit/s", on, oc.hstBps)
		}
		if !on {
			continue
		}
		c.Start(true, true, false)
		out = exchange(&c, nil, 4)
		if len(out) == 0 || !bytes.Equal(out[0], hstRR0) {
			t.Errorf("the first frame of HST: %x", out)
		}
		if c.Protocol() != HST {
			t.Errorf("protocol %v, want HST", c.Protocol())
		}
	}
}

// TestHSTChoice checks the start rate of HST with two links: 9600 bit/s
// when both offer it, else the lowest rate that both have. LAPM comes up
// only without HST.
func TestHSTChoice(t *testing.T) {
	for _, tc := range []struct{ a, b, want int }{
		{0xfc, 0xfc, 9600}, {0x0c, 0xfc, 7200}, {0xe0, 0xfc, 12000}, {0xfc, 0, 0},
	} {
		ca, cb := DefaultConfig(), DefaultConfig()
		ca.HST, cb.HST = tc.a, tc.b
		p := newPair(t, ca, cb, 30)
		p.run(2400 * 3)
		if p.oa.hstBps != tc.want || p.ob.hstBps != tc.want {
			t.Errorf("HST %02x/%02x: %d and %d, want %d", tc.a, tc.b, p.oa.hstBps, p.ob.hstBps, tc.want)
		}
		if up := p.oa.has(Up) && p.ob.has(Up); up != (tc.want == 0) {
			t.Errorf("HST %02x/%02x: LAPM up %v", tc.a, tc.b, up)
		}
	}
}

// TestHSTCourierFrames checks the link of HST with the first frames of
// a Courier to a caller: an RR of nothing, a short frame of one octet,
// data, the same data again, data with an acknowledgement, and short
// data with N(S) 4. They arrive in order and get RRs.
func TestHSTCourierFrames(t *testing.T) {
	var o testOwner
	var l Link
	if err := l.Init(&o, true, Config{EC: true, HST: 0x1c}); err != nil {
		t.Fatal(err)
	}
	l.hstSwitch()
	l.Start(true, true, false)
	l.SetOnline(true)
	out := exchange(&l, [][]byte{
		{0x05, 0x00, 0x08},
		{0x19, 'a'},
		{0x04, 0x02, 'b', 'c'},
		{0x04, 0x02, 'b', 'c'},
		{0x08, 0x03, 0x00, 0x08, 'd'},
		{0x4a, 'e', 'f'},
	}, 6)
	if !o.has(Up) {
		t.Errorf("not up: %v", o.status)
	}
	if string(o.rx) != "abcdef" {
		t.Errorf("received %q", o.rx)
	}
	if !hasFrame(out, []byte{0x05, 0x04, 0x08}) {
		t.Errorf("no RR of 4: %x", out)
	}
}

// TestHSTGrant checks that an answerer grants the ask of the caller to
// turn the channels around, and turns them back when nothing comes
// after its grant.
func TestHSTGrant(t *testing.T) {
	var o testOwner
	var l Link
	if err := l.Init(&o, false, Config{EC: true, HST: 0x1c}); err != nil {
		t.Fatal(err)
	}
	l.hstSwitch()
	l.Start(true, true, false)
	l.SetOnline(true)
	out := exchange(&l, [][]byte{{0x05, 0x00, 0x08}, {0x06, 0x01, 0x04}}, 4)
	if !hasFrame(out, []byte{0x07, 0x01}) {
		t.Errorf("the ask is not granted: %x", out)
	}
	if o.hstTurns < 1 {
		t.Errorf("turns %d", o.hstTurns)
	}
	exchange(&l, nil, 8)
	if o.hstTurns != 2 {
		t.Errorf("not turned back: %d turns", o.hstTurns)
	}
}

// TestHSTLink runs two links that agree on HST in their XID, then
// change to the link of HST, on a clean line and with bit errors. Data
// goes both ways: the caller, on the back channel, asks to turn the
// channels around and the answerer grants it.
func TestHSTLink(t *testing.T) {
	for _, ber := range []float64{0, 1e-4} {
		cfg := Config{EC: true, Detect: true, HST: 0x1c}
		p := newPair(t, cfg, cfg, 30)
		p.run(2400 * 3)
		if p.oa.hstBps != 9600 || p.ob.hstBps != 9600 {
			t.Fatalf("HST not agreed: %d and %d", p.oa.hstBps, p.ob.hstBps)
		}
		p.ber = ber
		p.a.Start(true, true, false)
		p.b.Start(true, true, false)
		p.run(2400)
		if !p.oa.has(Up) || !p.ob.has(Up) {
			t.Fatalf("ber %g: not up: %v %v", ber, p.oa.status, p.ob.status)
		}
		if p.a.Protocol() != HST || p.b.Protocol() != HST {
			t.Fatalf("protocol %v/%v", p.a.Protocol(), p.b.Protocol())
		}
		da, db := testData(6000), testData(20000)
		p.oa.tx, p.ob.tx = bytes.Clone(da), bytes.Clone(db)
		for range 200 {
			p.run(2400)
			if bytes.Equal(p.ob.rx, da) && bytes.Equal(p.oa.rx, db) {
				break
			}
		}
		if !bytes.Equal(p.ob.rx, da) || !bytes.Equal(p.oa.rx, db) {
			t.Errorf("ber %g: received %d of %d and %d of %d", ber, len(p.ob.rx), len(da), len(p.oa.rx), len(db))
		}
		if p.oa.hstTurns == 0 || p.oa.hstTurns != p.ob.hstTurns {
			t.Errorf("ber %g: turns %d and %d", ber, p.oa.hstTurns, p.ob.hstTurns)
		}
		t.Logf("ber %g: %d turns; A %+v", ber, p.oa.hstTurns, p.a.Stats())
	}
}
