// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// c1Line is a class 1 engine on a line with a T.30 machine, and a DTE
// that a test drives as fax software does.
type c1Line struct {
	t       *testing.T
	c       *Class1
	m       *Machine
	toDTE   []byte // what the engine gave the DTE
	fromDTE []byte // what the DTE gave and the engine did not take yet
	a, b    []int16
	ao, bo  []int16
	blocks  int
}

// NextByte gives the engine the DTE's next byte.
func (l *c1Line) NextByte() (byte, bool) {
	if len(l.fromDTE) == 0 {
		return 0, false
	}
	b := l.fromDTE[0]
	l.fromDTE = l.fromDTE[1:]
	return b, true
}

// WriteDTE takes the engine's bytes for the DTE.
func (l *c1Line) WriteDTE(b []byte) { l.toDTE = append(l.toDTE, b...) }

// wait runs the line until the engine gives a result, and returns it.
func (l *c1Line) wait() Class1Status {
	l.t.Helper()
	for ; l.blocks < 50*120; l.blocks++ {
		s := l.c.Process(l.a, l.ao)
		l.m.Process(l.ao, l.bo)
		copy(l.a, l.bo)
		if s != C1None {
			return s
		}
	}
	l.t.Fatalf("no result from the engine; machine %+v", l.m.Status())
	return C1None
}

// expect waits for the result want.
func (l *c1Line) expect(want Class1Status) {
	l.t.Helper()
	if s := l.wait(); s != want {
		l.t.Fatalf("result %v, want %v", s, want)
	}
}

// command starts a command, and waits for want.
func (l *c1Line) command(cmd Class1Cmd, param int, want Class1Status) {
	l.t.Helper()
	if r := l.c.Command(cmd, param); r != 1 {
		l.t.Fatalf("command %d=%d: %d", cmd, param, r)
	}
	l.expect(want)
}

// send gives the engine data from the DTE, with the DLE codes and DLE
// ETX.
func (l *c1Line) send(d []byte) {
	for _, b := range d {
		if b == dle {
			l.fromDTE = append(l.fromDTE, dle)
		}
		l.fromDTE = append(l.fromDTE, b)
	}
	l.fromDTE = append(l.fromDTE, dle, etx)
}

// frame returns the frame that the engine gave the DTE (without the
// DLE codes and the FCS), and empties toDTE.
func (l *c1Line) frame() []byte {
	l.t.Helper()
	var d []byte
	for i := 0; i < len(l.toDTE); i++ {
		if l.toDTE[i] == dle {
			i++
			if l.toDTE[i] == etx {
				break
			}
		}
		d = append(d, l.toDTE[i])
	}
	l.toDTE = l.toDTE[:0]
	if len(d) < 5 {
		l.t.Fatalf("frame %x", d)
	}
	return d[:len(d)-2]
}

// receiveFrames runs +FRH=3 until the final frame, and returns the
// frames. The first +FRH is the caller's implied one.
func (l *c1Line) receiveFrames(implied bool) [][]byte {
	l.t.Helper()
	var frames [][]byte
	for {
		if !implied {
			l.c.Command(CmdFRH, 3)
		}
		implied = false
		l.expect(C1Connect)
		l.expect(C1OK)
		f := l.frame()
		frames = append(frames, f)
		if f[1]&0x10 != 0 {
			return frames
		}
	}
}

// sendFrames runs +FTH=3 and sends the frames, the last one final.
func (l *c1Line) sendFrames(frames ...[]byte) {
	l.t.Helper()
	l.command(CmdFTH, 3, C1Connect)
	for i, f := range frames {
		ctrl := byte(0x03)
		if i == len(frames)-1 {
			ctrl = 0x13
		}
		l.send(append([]byte{0xff, ctrl}, f...))
		if i < len(frames)-1 {
			l.expect(C1Connect)
		}
	}
	l.expect(C1OK)
}

// TestClass1Send sends a page with a class 1 engine to a T.30 machine:
// the DTE runs T.30 with the class 1 commands, as fax software does.
func TestClass1Send(t *testing.T) {
	const n = 160
	page := textPage(4, 400, true)
	var got []*t4.Page
	l := &c1Line{t: t, a: make([]int16, n), b: make([]int16, n), ao: make([]int16, n), bo: make([]int16, n)}
	l.m = New(Config{Ident: "+1 555 0199", PageReceived: func(p *t4.Page) { got = append(got, p) }})
	l.c = NewClass1(true, 8000, l, true)

	// phase B: the DIS, with CSI
	frames := l.receiveFrames(true)
	var dis []byte
	for _, f := range frames {
		if f[2]&0xfe == fcfDIS {
			dis = f[3:]
		}
	}
	if dis == nil || getBit(dis, 10) == 0 {
		t.Fatalf("no DIS in %x", frames)
	}
	// DCS: V.17 14400, fine, MR, no minimum scan time
	dcs := make([]byte, 3)
	setBit(dcs, 10)
	for b := range 4 {
		if rates[0].bits>>b&1 != 0 {
			setBit(dcs, 11+b)
		}
	}
	setBit(dcs, 15)
	setBit(dcs, 16)
	dcsMinMs(dcs, 0)
	for {
		l.command(CmdFTS, 8, C1OK)
		l.sendFrames(append([]byte{fcfTSI | 1}, putIdent("+1 555 0100")...), append([]byte{fcfDCS | 1}, dcs...))
		// TCF: 1.5 s of zeros, V.17 long training
		l.command(CmdFTS, 8, C1OK)
		l.command(CmdFTM, 145, C1Connect)
		l.send(make([]byte, 14400*3/2/8))
		l.expect(C1OK)
		resp := l.receiveFrames(false)
		if fcf := resp[len(resp)-1][2] & 0xfe; fcf == fcfCFR {
			break
		} else if fcf != fcfFTT {
			t.Fatalf("response %x to the DCS", resp)
		}
	}
	// the page, in MR, V.17 short training
	var b t4.Bits
	page.EncodeMR(&b, 4, 0, false, true, false)
	d := make([]byte, (b.N+7)/8)
	for k := range b.N {
		d[k/8] |= byte(b.Get(k)) << (k % 8)
	}
	l.command(CmdFTS, 8, C1OK)
	l.command(CmdFTM, 146, C1Connect)
	l.send(d)
	l.expect(C1OK)
	// EOP, MCF, DCN
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfEOP | 1})
	if resp := l.receiveFrames(false); resp[len(resp)-1][2]&0xfe != fcfMCF {
		t.Fatalf("response %x to EOP", resp)
	}
	l.sendFrames([]byte{fcfDCN | 1})
	for i := 0; i < 50*5 && !l.m.Status().Done; i++ {
		l.c.Process(l.a, l.ao)
		l.m.Process(l.ao, l.bo)
		copy(l.a, l.bo)
	}
	s := l.m.Status()
	if s.Result != OK || len(got) != 1 || s.RemoteIdent != "+1 555 0100" || s.Bps != 14400 || !s.MR {
		t.Fatalf("machine %+v, %d pages", s, len(got))
	}
	if got[0].Rows != page.Rows || got[0].BadRows != 0 || !bytes.Equal(got[0].Bits, page.Bits) {
		t.Fatalf("page: %d rows, %d bad", got[0].Rows, got[0].BadRows)
	}
}

// data returns the data that the engine gave the DTE, without the DLE
// codes, to DLE ETX; and empties toDTE.
func (l *c1Line) data() []byte {
	var d []byte
	for i := 0; i < len(l.toDTE); i++ {
		if l.toDTE[i] == dle {
			i++
			if i == len(l.toDTE) || l.toDTE[i] == etx {
				break
			}
		}
		d = append(d, l.toDTE[i])
	}
	l.toDTE = l.toDTE[:0]
	return d
}

// TestClass1Receive receives a page from a T.30 machine with a class 1
// engine that answered: the DTE runs T.30 with the class 1 commands.
func TestClass1Receive(t *testing.T) {
	const n = 160
	page := textPage(5, 400, true)
	sent := false
	l := &c1Line{t: t, a: make([]int16, n), b: make([]int16, n), ao: make([]int16, n), bo: make([]int16, n)}
	l.m = New(Config{Sending: true, Ident: "+1 555 0100", NextPage: func() *t4.Page {
		if sent {
			return nil
		}
		sent = true
		return page
	}})
	l.c = NewClass1(false, 8000, l, false)

	// CED, then the implied +FTH=3: CSI and DIS (V.17, fine, MR)
	l.expect(C1Connect)
	dis := make([]byte, 3)
	for _, b := range []int{10, 11, 12, 14, 15, 16, 21, 22, 23} {
		setBit(dis, b)
	}
	l.send(append([]byte{0xff, 0x03, fcfCSI}, putIdent("+1 555 0199")...))
	l.expect(C1Connect)
	l.send(append([]byte{0xff, 0x13, fcfDIS}, dis...))
	l.expect(C1OK)

	var dcs []byte
	for {
		// the DCS, then the TCF
		for _, f := range l.receiveFrames(false) {
			if f[2]&0xfe == fcfDCS {
				dcs = f[3:]
			}
		}
		if dcs == nil {
			t.Fatal("no DCS")
		}
		l.command(CmdFRM, 145, C1Connect)
		l.expect(C1NoCarrier)
		tcf := l.data()
		zeros := bytes.Count(tcf, []byte{0})
		if zeros > len(tcf)*9/10 && len(tcf) > 14400/8 {
			break
		}
		t.Logf("TCF: %d zeros of %d", zeros, len(tcf))
		l.command(CmdFTS, 8, C1OK)
		l.sendFrames([]byte{fcfFTT})
	}
	if getBit(dcs, 16) == 0 || getBit(dcs, 15) == 0 {
		t.Fatalf("DCS %x", dcs)
	}
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfCFR})
	// the page
	l.command(CmdFRM, 146, C1Connect)
	l.expect(C1NoCarrier)
	d := l.data()
	got := t4.NewPage(t4.Width, true)
	rx := t4.NewRx(got, true)
	for i := 0; i < len(d)*8 && !rx.Done; i++ {
		rx.Bit(int(d[i/8]>>(i%8)) & 1)
	}
	rx.End()
	// EOP, MCF, DCN
	if f := l.receiveFrames(false); f[len(f)-1][2]&0xfe != fcfEOP {
		t.Fatalf("post-page %x", f)
	}
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfMCF})
	if f := l.receiveFrames(false); f[len(f)-1][2]&0xfe != fcfDCN {
		t.Fatalf("after MCF %x", f)
	}
	s := l.m.Status()
	if s.Result != OK || s.RemoteIdent != "+1 555 0199" || s.Bps != 14400 {
		t.Fatalf("machine %+v", s)
	}
	if got.Rows != page.Rows || got.BadRows != 0 || !bytes.Equal(got.Bits, page.Bits) {
		t.Fatalf("page: %d rows, %d bad", got.Rows, got.BadRows)
	}
}
