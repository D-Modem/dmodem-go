// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/t38"
)

// c1Line is a class 1 engine on a line with a T.30 machine, and a DTE
// that a test drives as fax software does. The line is audio, or T.38:
// each IFP packet arrives one block of 20 ms late.
type c1Line struct {
	t38      bool
	localTCF bool
	toC, toM []t38.IFP // IFP packets on their way to the engine and the machine
	t        *testing.T
	c        *Class1
	m        *Machine
	toDTE    []byte // what the engine gave the DTE
	fromDTE  []byte // what the DTE gave and the engine did not take yet
	a, b     []int16
	ao, bo   []int16
	blocks   int
	results  []Class1Status // results that came while item waited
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

// newC1Line makes a line between a class 1 engine and a T.30 machine.
//
//   - mode: "audio", "t38" or "t38 local TCF".
//   - cfg: the configuration of the machine.
//   - caller: the engine dialed.
//   - cng: the engine sends CNG.
func newC1Line(t *testing.T, mode string, cfg Config, caller, cng bool) *c1Line {
	const n = 160
	l := &c1Line{t: t, a: make([]int16, n), b: make([]int16, n), ao: make([]int16, n), bo: make([]int16, n)}
	l.t38 = mode != "audio"
	l.localTCF = mode == "t38 local TCF"
	if l.t38 {
		cfg.T38, cfg.T38LocalTCF = true, l.localTCF
		cfg.T38Tx = func(p *t38.IFP) { l.toC = append(l.toC, *t38Copy(p)) }
	}
	if testing.Verbose() {
		cfg.Log = func(f string, a ...any) { t.Logf("machine "+f, a...) }
	}
	l.m = New(cfg)
	l.c = NewClass1(caller, 8000, l, cng)
	if l.t38 {
		l.c.T38Start(func(p *t38.IFP) { l.toM = append(l.toM, *t38Copy(p)) }, 0, l.localTCF)
	}
	return l
}

// t38Copy returns a copy of an IFP packet, its data too.
func t38Copy(p *t38.IFP) *t38.IFP {
	q := *p
	q.Fields = make([]t38.Field, len(p.Fields))
	for k, f := range p.Fields {
		q.Fields[k] = t38.Field{Type: f.Type, Data: append([]byte(nil), f.Data...)}
	}
	return &q
}

// tick runs the line for a block of 20 ms, and returns the result of
// the engine.
func (l *c1Line) tick() Class1Status {
	if !l.t38 {
		s := l.c.Process(l.a, l.ao)
		l.m.Process(l.ao, l.bo)
		copy(l.a, l.bo)
		return s
	}
	toC, toM := l.toC, l.toM
	l.toC, l.toM = nil, nil
	for k := range toC {
		l.c.T38Rx(&toC[k])
	}
	for k := range toM {
		l.m.T38Rx(&toM[k])
	}
	s := l.c.Process(l.a, l.ao)
	l.m.T38Time(len(l.a))
	return s
}

// wait runs the line until the engine gives a result, and returns it.
func (l *c1Line) wait() Class1Status {
	l.t.Helper()
	for ; l.blocks < 50*120; l.blocks++ {
		s := l.tick()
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

// c1Modes are the lines of the class 1 tests.
var c1Modes = []string{"audio", "t38", "t38 local TCF"}

// TestClass1Send sends a page with a class 1 engine to a T.30 machine:
// the DTE runs T.30 with the class 1 commands, as fax software does. On
// the audio, on T.38, and on T.38 with local TCF (the TCF of the DTE
// does not go).
func TestClass1Send(t *testing.T) {
	for _, mode := range c1Modes {
		t.Run(mode, func(t *testing.T) { class1Send(t, mode) })
	}
}

// class1Send runs TestClass1Send on a line.
func class1Send(t *testing.T, mode string) {
	page := textPage(4, 400, true)
	var got []*t4.Page
	l := newC1Line(t, mode, Config{Ident: "+1 555 0199", PageReceived: func(p *t4.Page) { got = append(got, p) }}, true, true)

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
		l.tick()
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
// engine that answered: the DTE runs T.30 with the class 1 commands. On
// the audio, on T.38, and on T.38 with local TCF (the engine makes the
// TCF for the DTE).
func TestClass1Receive(t *testing.T) {
	for _, mode := range c1Modes {
		t.Run(mode, func(t *testing.T) { class1Receive(t, mode) })
	}
}

// class1Receive runs TestClass1Receive on a line.
func class1Receive(t *testing.T, mode string) {
	page := textPage(5, 400, true)
	sent := false
	l := newC1Line(t, mode, Config{Sending: true, Ident: "+1 555 0100", NextPage: func() *t4.Page {
		if sent {
			return nil
		}
		sent = true
		return page
	}}, false, false)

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

// TestClass1SendECM sends a page in ECM with a class 1 engine on T.38:
// the DTE frames the ECM block itself (flags, FCD frames, RCP) and the
// engine takes the HDLC frames out of its bits, as fax software does.
// The machine gets the page bit for bit.
func TestClass1SendECM(t *testing.T) {
	page := textPage(6, 400, true)
	var got []*t4.Page
	l := newC1Line(t, "t38", Config{Ident: "+1 555 0199", ECM: true, PageReceived: func(p *t4.Page) { got = append(got, p) }}, true, false)
	frames := l.receiveFrames(true)
	if dis := frames[len(frames)-1][3:]; getBit(dis, 27) == 0 {
		t.Fatalf("no ECM in the DIS %x", dis)
	}
	// DCS: V.17 14400, fine, MMR, ECM with frames of 256 octets
	dcs := make([]byte, 4)
	for _, b := range []int{10, 14, 15, 27, 31} {
		setBit(dcs, b)
	}
	dcsMinMs(dcs, 0)
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames(append([]byte{fcfDCS | 1}, dcs...))
	l.command(CmdFTS, 8, C1OK)
	l.command(CmdFTM, 145, C1Connect)
	l.send(make([]byte, 14400*3/2/8))
	l.expect(C1OK)
	if resp := l.receiveFrames(false); resp[len(resp)-1][2]&0xfe != fcfCFR {
		t.Fatalf("response %x to the DCS", resp)
	}
	// The block: the page in MMR, in frames of 256 octets, then 3 RCP.
	var b t4.Bits
	page.EncodeMMR(&b, false)
	doc := make([]byte, (b.N+7)/8)
	for k := range b.N {
		doc[k/8] |= byte(b.Get(k)) << (k % 8)
	}
	var blk [][]byte
	for fn := 0; fn*256 < len(doc); fn++ {
		blk = append(blk, append([]byte{0xff, 0x03, fcfFCD | 1, byte(fn)}, doc[fn*256:min(len(doc), fn*256+256)]...))
	}
	nfcd := len(blk)
	for range 3 {
		blk = append(blk, []byte{0xff, 0x03, fcfRCP | 1})
	}
	var tx HdlcTx
	tx.Next = func(buf []byte) int {
		if len(blk) == 0 {
			return -1
		}
		n := copy(buf, blk[0])
		blk = blk[1:]
		return n
	}
	tx.Start(c1EcmMax, 200*8, 16)
	var bits []byte
	for {
		bit := tx.Bit()
		if bit == BitEnd {
			break
		}
		bits = append(bits, byte(bit))
	}
	data := make([]byte, (len(bits)+7)/8)
	for k, bit := range bits {
		data[k/8] |= bit << (k % 8)
	}
	l.command(CmdFTS, 8, C1OK)
	l.command(CmdFTM, 146, C1Connect)
	l.send(data)
	l.expect(C1OK)
	// PPS-EOP, MCF, DCN
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfPPS | 1, fcfEOP | 1, 0, 0, byte(nfcd - 1)})
	if resp := l.receiveFrames(false); resp[len(resp)-1][2]&0xfe != fcfMCF {
		t.Fatalf("response %x to PPS-EOP", resp)
	}
	l.sendFrames([]byte{fcfDCN | 1})
	for i := 0; i < 50*5 && !l.m.Status().Done; i++ {
		l.tick()
	}
	s := l.m.Status()
	if s.Result != OK || len(got) != 1 || !s.ECM || !s.MMR || s.Bps != 14400 {
		t.Fatalf("machine %+v, %d pages", s, len(got))
	}
	if got[0].Rows != page.Rows || !bytes.Equal(got[0].Bits, page.Bits) {
		t.Fatalf("page: %d rows, want %d", got[0].Rows, page.Rows)
	}
}

// TestClass1ReceiveECM receives a page in ECM with a class 1 engine on
// T.38: the engine gives the ECM frames to the DTE as HDLC bits (flags,
// the frames with their FCS and stuffed zeros), as on the audio. The
// DTE takes them out and gets the page bit for bit.
func TestClass1ReceiveECM(t *testing.T) {
	page := textPage(7, 400, true)
	sent := false
	l := newC1Line(t, "t38", Config{Sending: true, ECM: true, Ident: "+1 555 0100", NextPage: func() *t4.Page {
		if sent {
			return nil
		}
		sent = true
		return page
	}}, false, false)
	// CED, then the implied +FTH=3: DIS with V.17, fine, MR, MMR and ECM
	l.expect(C1Connect)
	dis := make([]byte, 4)
	for _, b := range []int{10, 11, 12, 14, 15, 16, 24, 27, 31} {
		setBit(dis, b)
	}
	l.send(append([]byte{0xff, 0x13, fcfDIS}, dis...))
	l.expect(C1OK)
	var dcs []byte
	for _, f := range l.receiveFrames(false) {
		if f[2]&0xfe == fcfDCS {
			dcs = f[3:]
		}
	}
	if getBit(dcs, 27) == 0 {
		t.Fatalf("no ECM in the DCS %x", dcs)
	}
	l.command(CmdFRM, 145, C1Connect)
	l.expect(C1NoCarrier)
	l.data()
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfCFR})
	// The block, as HDLC.
	l.command(CmdFRM, 146, C1Connect)
	l.expect(C1NoCarrier)
	d := l.data()
	doc := make([][]byte, 256)
	rcp := 0
	var rx HdlcRx
	rx.Init(c1EcmMax, func(f []byte, whole bool) {
		if !whole || len(f) < 5 || link.FCS16(f) != link.FCS16Good {
			return
		}
		switch f[2] & 0xfe {
		case fcfFCD:
			doc[f[3]] = append([]byte(nil), f[4:len(f)-2]...)
		case fcfRCP:
			rcp++
		}
	})
	for i := range len(d) * 8 {
		rx.Bit(int(d[i/8]>>(i%8)) & 1)
	}
	if rcp == 0 {
		t.Fatal("no RCP")
	}
	pps := l.receiveFrames(false)
	f := pps[len(pps)-1]
	if f[2]&0xfe != fcfPPS || len(f) < 7 || f[3]&0xfe != fcfEOP {
		t.Fatalf("PPS %x", f)
	}
	var all []byte
	for fn := range int(f[6]) + 1 {
		if doc[fn] == nil {
			t.Fatalf("frame %d missing", fn)
		}
		all = append(all, doc[fn]...)
	}
	l.command(CmdFTS, 8, C1OK)
	l.sendFrames([]byte{fcfMCF})
	if f := l.receiveFrames(false); f[len(f)-1][2]&0xfe != fcfDCN {
		t.Fatalf("after MCF %x", f)
	}
	got := t4.NewPage(t4.Width, true)
	got.Decode(all, t4.CompT6, 0, false, maxRows)
	if s := l.m.Status(); s.Result != OK || !s.ECM || s.Bps != 14400 {
		t.Fatalf("machine %+v", s)
	}
	if got.Rows != page.Rows || !bytes.Equal(got.Bits, page.Bits) {
		t.Fatalf("page: %d rows, want %d", got.Rows, page.Rows)
	}
}

// TestClass1T38Lost gives the engine a V.21 frame on T.38 that lost a
// packet: the DTE gets it with a bad FCS (ERROR). The next frame is
// good (OK).
func TestClass1T38Lost(t *testing.T) {
	l := newC1Line(t, "t38", Config{}, true, false)
	frame := func(lose bool) {
		l.c.T38Rx(&t38.IFP{Type: int(t38.IndV21Preamble)})
		d := []byte{0xff, 0x13, fcfDIS, 0, 0x30, 0x00}
		t38.Reverse(d, d)
		l.c.T38Rx(&t38.IFP{Data: true, Type: int(t38.DataV21), Fields: []t38.Field{{Type: t38.HdlcData, Data: d[:3]}}})
		if lose {
			l.c.T38Lost()
		}
		l.c.T38Rx(&t38.IFP{Data: true, Type: int(t38.DataV21), Fields: []t38.Field{
			{Type: t38.HdlcData, Data: d[3:]}, {Type: t38.HdlcFcsOKSigEnd}}})
		l.c.T38Rx(&t38.IFP{Type: int(t38.IndNoSignal)})
	}
	frame(true)
	l.expect(C1Connect)
	l.expect(C1FrameError)
	l.toDTE = l.toDTE[:0]
	frame(false)
	l.command(CmdFRH, 3, C1Connect)
	l.expect(C1OK)
	if f := l.frame(); f[2] != fcfDIS {
		t.Fatalf("frame %x", f)
	}
}

// FuzzClass1T38 gives a class 1 engine on T.38 any IFP packets that
// decode, in each command: it must not stop or panic.
func FuzzClass1T38(f *testing.F) {
	f.Add(byte(0), []byte{0x00, 0x01, 0x02, 0xc0, 0x01, 0x00, 0x05, 0xff, 0x03, 0x80, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, cmd byte, b []byte) {
		l := &c1Line{t: t}
		c := NewClass1(cmd&1 != 0, 8000, l, false)
		c.T38Start(func(*t38.IFP) {}, 0, cmd&2 != 0)
		c.Command(Class1Cmd(cmd>>2%7), [...]int{3, 146, 96, 8}[cmd>>5%4])
		in, out := make([]int16, 160), make([]int16, 160)
		for len(b) > 1 {
			n := min(int(b[0])%32+1, len(b)-1)
			if p, err := t38.Decode(b[1:1+n], 2); err == nil {
				c.T38Rx(&p)
			} else {
				c.T38Lost()
			}
			b = b[1+n:]
			c.Process(in, out)
		}
	})
}
