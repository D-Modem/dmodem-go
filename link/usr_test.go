// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"slices"
	"testing"
)

// courier is the side of a USRobotics Courier of the remote feature
// upgrade, as its firmware has it: the UI commands of type 0x0a are
// answered (1 the records, 3 the serial number), and a set or a clear is
// kept only when allowed (S30 bit 0 in the builds after 7.1.4).
type courier struct {
	link     *Link
	recs     [UsrRecords]byte // record 1 first
	locked   bool             // the sets and clears are not kept
	mute     bool             // nothing is answered
	heard    [][]byte         // the information fields from the host
	serialNo string
}

// newCourier returns a Courier with x2 off (record 2 is 15).
func newCourier() *courier {
	return &courier{recs: [UsrRecords]byte{0, 15}, serialNo: "7309550013402381"}
}

// rx takes a UI frame of the host and answers it.
func (c *courier) rx(info []byte) {
	if len(info) < 2 || info[0] != UsrUIType {
		return
	}
	c.heard = append(c.heard, bytes.Clone(info))
	switch m := usrMsg(info[1]); {
	case c.mute:
	case m == usrMsgAskRecords:
		a := []byte{UsrUIType, byte(usrMsgRecords)}
		for i := UsrRecords - 1; i >= 0; i-- {
			a = append(a, c.recs[i])
		}
		c.link.lapm.txUI(a)
	case m == usrMsgAskSerial:
		a := append([]byte{UsrUIType, byte(usrMsgSerial), byte(len(c.serialNo))}, c.serialNo...)
		c.link.lapm.txUI(a)
	case (m == usrMsgSetBit || m == usrMsgClearBit) && len(info) >= 3 && !c.locked:
		rec, bit := int(info[2]>>4), int(info[2]&15)
		if rec >= 1 && rec <= UsrRecords && bit >= 1 && bit <= 8 {
			mask := byte(1) << (bit - 1)
			if m == usrMsgSetBit {
				c.recs[rec-1] |= mask
			} else {
				c.recs[rec-1] &^= mask
			}
		}
	}
}

// heardMsg tells whether the Courier heard the information field want.
func (c *courier) heardMsg(want ...byte) bool {
	return slices.ContainsFunc(c.heard, func(b []byte) bool { return bytes.Equal(b, want) })
}

// x2upCall makes a call from the Courier c to the host (the answerer)
// in mode, and returns the report of the host. With then not UsrOff, the
// host asks again (UsrStart) after the first report, and the second
// report is returned.
//
//   - mode: the mode of the host at the start of the call.
//   - enable, disable: the features to switch.
//   - then: the mode of the second ask, or UsrOff for none.
func x2upCall(t *testing.T, c *courier, mode UsrMode, enable, disable byte, then UsrMode) UsrReport {
	t.Helper()
	host := DefaultConfig()
	host.UsrFeature, host.UsrEnable, host.UsrDisable = mode, enable, disable
	p := newPair(t, DefaultConfig(), host, 0)
	c.link = &p.a
	p.a.uiTap = c.rx
	want := 1
	if then != UsrOff {
		want = 2
	}
	asked := false
	for k := 0; k < 60*100 && len(p.ob.usr) < want; k++ {
		p.run(24)
		if want == 2 && p.b.usr.running() && p.b.UsrStart(then, enable, disable) {
			t.Fatal("a second exchange began while one goes on")
		}
		if want == 2 && len(p.ob.usr) == 1 && !asked {
			asked = p.b.UsrStart(then, enable, disable)
		}
	}
	if len(p.ob.usr) != want {
		t.Fatalf("%d reports, want %d", len(p.ob.usr), want)
	}
	return p.ob.usr[want-1]
}

// TestUsrFeature checks the host (+X2UP=2) against a Courier that keeps
// the set, the same again (x2 already on), one that does not keep it,
// and a remote that never answers; then +X2UP=1, which only reads.
func TestUsrFeature(t *testing.T) {
	x2 := byte(1 << (UsrBitX2 - 1))
	c := newCourier()
	r := x2upCall(t, c, UsrChange, x2, 0, UsrOff)
	if r.Result != UsrEnabled || r.Serial != c.serialNo || !r.HasRecords || r.Before[1] != 15 || r.After[1] != 31 || c.recs[1] != 31 {
		t.Fatalf("enable: %+v, Courier record 2 %d", r, c.recs[1])
	}
	if got := r.Line(); got != `+X2UP: ENABLED,"7309550013402381",015,031` {
		t.Errorf("line %q", got)
	}
	// the set: 0a 02 25 (record 2, bit 5)
	if !c.heardMsg(0x0a, 0x02, 0x25) {
		t.Errorf("no set 0a 02 25 in %x", c.heard)
	}
	if r = x2upCall(t, c, UsrChange, x2, 0, UsrOff); r.Result != UsrAlready {
		t.Errorf("again: %v", r.Result)
	}

	locked := newCourier()
	locked.locked = true
	if r = x2upCall(t, locked, UsrChange, x2, 0, UsrOff); r.Result != UsrRefused || r.After[1] != 15 {
		t.Errorf("locked: %v, after %d", r.Result, r.After[1])
	}

	mute := newCourier()
	mute.mute = true
	r = x2upCall(t, mute, UsrChange, x2, 0, UsrOff)
	if r.Result != UsrNoReply || r.HasRecords || len(mute.heard) != 6 {
		t.Errorf("mute: %v, %d asks", r.Result, len(mute.heard))
	}
	if got := r.Line(); got != `+X2UP: NO REPLY,""` {
		t.Errorf("line %q", got)
	}

	ro := newCourier()
	if r = x2upCall(t, ro, UsrQuery, x2, 0, UsrOff); r.Result != UsrQueried || ro.recs[1] != 15 {
		t.Errorf("query: %v, record 2 %d", r.Result, ro.recs[1])
	}
}

// TestUsrFeatureSwitches checks the switches (+X2UP=2,<enable>,<disable>):
// Terbo and V.FC off (two clears), then Terbo on and x2 off together, a
// disable already done, and a second ask (UsrStart) after the first
// report.
func TestUsrFeatureSwitches(t *testing.T) {
	c := newCourier()
	c.recs[1] = 31
	r := x2upCall(t, c, UsrChange, 0, 4|8, UsrOff)
	if r.Result != UsrDisabled || r.Before[1] != 31 || r.After[1] != 19 || c.recs[1] != 19 {
		t.Fatalf("disable: %+v", r)
	}
	if !c.heardMsg(0x0a, 0x05, 0x23) || !c.heardMsg(0x0a, 0x05, 0x24) {
		t.Errorf("no clears 0a 05 23 and 0a 05 24 in %x", c.heard)
	}
	if r = x2upCall(t, c, UsrChange, 4, 16, UsrOff); r.Result != UsrChanged || r.After[1] != 7 || c.recs[1] != 7 {
		t.Errorf("change: %v, after %d", r.Result, r.After[1])
	}
	if r = x2upCall(t, c, UsrChange, 0, 16, UsrOff); r.Result != UsrAlready {
		t.Errorf("already off: %v", r.Result)
	}
	// first a query at the start of the call, then the ask of the
	// program
	if r = x2upCall(t, c, UsrQuery, 16, 0, UsrChange); r.Result != UsrEnabled || c.recs[1] != 23 {
		t.Errorf("second ask: %v, record 2 %d", r.Result, c.recs[1])
	}
}
