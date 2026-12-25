// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// Class 1.0 (T.31 with V.34 half-duplex, T.30 Annex F): the V.34 modem
// has the line from the start of the call. V.8 goes in place of CNG and
// CED (CM and ANSam). When the control channel is up, the engine sends
// +F34: and CONNECT to the DTE. Then the DTE's frames go on the control
// channel, or, after <DLE><pri>, on the primary channel (T.31's V.34
// data mode). <DLE><EOT> ends it. A remote without V.8 gets class 1 as
// usual. This is a port of the class 1.0 part of dsp/fax_class1.cpp.

// The codes after DLE in T.31's V.34 data mode (HylaFAX's names).
const (
	dleEOT    = 0x04 // the end of the call
	dleSUB    = 0x1a // two DLE characters
	v34Pri    = 0x6b // the primary channel
	v34Ctrl   = 0x6d // the control channel
	v34CRate  = 0x6d // + 1: the control channel at 1200 bit/s, + 2: 2400
	v34PRate  = 0x6f // + n: the primary channel at n * 2400 bit/s
	v34Blocks = 160  // the samples that the modem takes at a time
)

// c1Hdx is the class 1.0 part of the engine.
type c1Hdx struct {
	hdx    *pump.V34Hdx
	on     bool     // the control channel has been up
	eot    bool     // the DTE's <DLE><EOT>
	ccq    [][]byte // the DTE's frames for the control channel
	ccIdle bool     // flags go out on it (no frame)
	priq   [][]byte // and for the primary channel
	ptx    HdlcTx   // the primary channel's frames
	prx    HdlcRx
	dtePri bool   // the DTE's frames are for the primary channel
	priReq bool   // it asked: once our frames are out
	priEnd bool   // <DLE><ctrl>: after the frames
	frame  []byte // the DTE's frame that comes
	dle    bool
}

// c1V34Host gives the engine's bits and events to the modem, so that
// Class1 itself does not show the modem's interface.
type c1V34Host struct{ c *Class1 }

// GetBit returns the next bit to send (pump.HdxHost): the primary
// channel's frames (-1 after the last, once the DTE's <DLE><ctrl>
// came), else the control channel's (flags between them).
func (h c1V34Host) GetBit(primary bool) int {
	if primary {
		b := h.c.v34.ptx.Bit()
		if b == link.HdlcBitEnd {
			return -1
		}
		return b
	}
	return h.c.htx.Bit()
}

// PutBit takes a received bit into the HDLC receiver of its channel
// (pump.HdxHost).
func (h c1V34Host) PutBit(primary bool, bit int) {
	if primary {
		h.c.v34.prx.Bit(bit)
	} else {
		h.c.hrx.Bit(bit)
	}
}

// Event tells the DTE what the modem did (pump.HdxHost): the control
// channel is up (the first time +F34: and CONNECT), or the primary
// channel is up. Each goes to the DTE in its data.
func (h c1V34Host) Event(ev pump.HdxEvent) {
	c, v := h.c, &h.c.v34
	switch ev {
	case pump.HdxCCUp:
		if !v.on {
			v.on = true
			// (+F34: goes before the CONNECT, the codes after it)
			c.flush()
			c.dte.WriteDTE([]byte(fmt.Sprintf("\r\n+F34:%d,1\r\n", v.hdx.Rate()/2400)))
			c.setState(c1V34)
			c.report(C1Connect)
		}
		c.hrx.Reset()
		c.out = append(c.out, dle, v34Ctrl, dle, v34CRate+1)
	case pump.HdxPrimaryUp:
		v.prx.Reset()
		c.out = append(c.out, dle, v34Pri, dle, byte(v34PRate+v.hdx.Rate()/2400))
	}
}

// V34 starts class 1.0: the V.34 half-duplex modem has the line first.
// Call it after NewClass1, before the first Process. A port of FAX_v34.
//
//   - maxp, minp: the primary channel's highest and lowest rates, in
//     units of 2400 bit/s (+F34). maxp 0: no V.34.
//   - log: the modem's log (nil: none).
func (c *Class1) V34(maxp, minp int, log func(string, ...any)) error {
	if c.v34.hdx != nil || c.t38.on || maxp == 0 {
		return fmt.Errorf("fax: no class 1.0 now")
	}
	h, err := pump.NewV34Hdx(pump.Config{Caller: c.caller, Rate: c.rate, Log: log}, true, c1V34Host{c})
	if err != nil {
		return err
	}
	h.SetRates(maxp, minp)
	c.v34 = c1Hdx{hdx: h, ccIdle: true}
	c.v34.prx.Init(c1EcmMax, c.v34Frame)
	c.v34.ptx.Next = c.v34PriNext
	// (the control channel's frames, from hdlcNext)
	c.htx.Start(c1EcmMax-2, 0, 0)
	c.cng = -1
	c.setState(c1V8)
	if c.caller {
		// V.21 too, for an answerer without V.8
		c.listenV21()
	}
	return nil
}

// v34Drop removes the modem (V.8 found none at the other end, the DTE's
// <DLE><EOT>, or the line went).
func (c *Class1) v34Drop() {
	c.v34.hdx, c.v34.on = nil, false
}

// v34OutFrame gives the DTE a frame (with its FCS), DLE ETX after it.
//
//   - d: the frame.
func (c *Class1) v34OutFrame(d []byte) {
	for _, b := range d {
		c.outByte(b)
	}
	c.out = append(c.out, dle, etx)
}

// v34Frame takes what came before a flag on the primary channel: whole
// frames with a good FCS go to the DTE.
func (c *Class1) v34Frame(d []byte, whole bool) {
	if whole && len(d) >= 4 && link.FCS16(d) == link.FCS16Good {
		c.v34OutFrame(d)
	}
}

// v34CCNext gives the control channel the DTE's next frame, 0 (a flag)
// when there is none.
func (c *Class1) v34CCNext(buf []byte) int {
	v := &c.v34
	if len(v.ccq) == 0 {
		v.ccIdle = true
		return 0
	}
	n := copy(buf, v.ccq[0])
	v.ccq = v.ccq[:copy(v.ccq, v.ccq[1:])]
	v.ccIdle = false
	return n
}

// v34PriNext gives the primary channel the DTE's next frame: 0 (a flag)
// when there is none yet, -1 when the DTE said <DLE><ctrl> and they
// went.
func (c *Class1) v34PriNext(buf []byte) int {
	v := &c.v34
	if len(v.priq) == 0 {
		if v.priEnd {
			return -1
		}
		return 0
	}
	n := copy(buf, v.priq[0])
	v.priq = v.priq[:copy(v.priq, v.priq[1:])]
	return n
}

// v34ReadDTE takes the DTE's data in V.34's data mode: its frames (each
// to DLE ETX, with no FCS) for the control channel, or after <DLE><pri>
// for the primary one until <DLE><ctrl>. <DLE><EOT> ends the call.
func (c *Class1) v34ReadDTE() {
	v := &c.v34
	add := func(b ...byte) {
		if len(v.frame)+len(b) <= c1EcmMax-2 {
			v.frame = append(v.frame, b...)
		}
	}
	for {
		q, size := &v.ccq, c1Frames
		if v.dtePri {
			q, size = &v.priq, c1EcmQueue
		}
		if len(*q) >= size-1 || v.eot {
			return
		}
		b, ok := c.dte.NextByte()
		if !ok {
			return
		}
		if !v.dle {
			if b == dle {
				v.dle = true
			} else {
				add(b)
			}
			continue
		}
		v.dle = false
		switch b {
		case dle:
			add(dle)
		case dleSUB:
			add(dle, dle)
		case etx:
			if len(v.frame) > 0 {
				*q = append(*q, v.frame)
				v.frame = nil
			}
		case v34Pri:
			if !v.dtePri && v.hdx.Source() {
				v.dtePri, v.priReq, v.priEnd = true, true, false
				v.priq = v.priq[:0]
				v.ptx.Start(c1EcmMax-2, 8*8, 3*8)
			}
			v.frame = v.frame[:0]
		case v34Ctrl:
			if v.dtePri {
				v.dtePri, v.priEnd = false, true
			}
			v.frame = v.frame[:0]
		case dleEOT:
			v.eot = true
			return
		default:
			// (a rate renegotiation and the like)
		}
	}
}

// v34Process runs class 1.0 on a block of samples: the modem, and the
// DTE's data. While V.8 goes on (calling) V.21 runs too: the answerer's
// flags remove the modem, and +FRH's CONNECT and frames follow as in
// class 1.
//
//   - in, out: the samples from and to the line.
func (c *Class1) v34Process(in, out []int16) {
	v := &c.v34
	if c.state == c1V34 {
		c.v34ReadDTE()
	}
	if v.eot {
		c.v34Drop()
		v.eot = false
		c.setState(c1Idle)
		c.report(C1OK)
		clear(out)
		return
	}
	// <DLE><pri>: the primary channel once our frames went
	if v.priReq && len(v.ccq) == 0 && v.ccIdle {
		v.priReq = false
		v.hdx.Primary()
	}
	for i := 0; i < len(in); i += v34Blocks {
		k := min(len(in)-i, v34Blocks)
		if v.hdx.Process(in[i:i+k], out[i:i+k]) != pump.Error {
			continue
		}
		if v.on {
			// the line went: <DLE><EOT>
			c.out = append(c.out, dle, dleEOT)
			c.v34Drop()
			c.setState(c1Idle)
			c.report(C1NoCarrier)
			clear(out[i:])
			return
		}
		// none at the other end: class 1 (calling, +FRH's frames;
		// answering, the ANSam was the CED: +FTH's)
		c.v34Drop()
		clear(out[i:])
		if c.caller {
			c.setState(c1FRH)
			c.frhConnected = false
			c.listenV21()
		} else {
			c.beginFTH()
		}
		return
	}
	c.count += len(in)
	if !v.on && c.state == c1V8 && c.caller && c.rxOn {
		for _, x := range in {
			c.rx.Sample(float32(x))
		}
		if c.rflags >= 2 && c.rx.Carrier {
			c.v34Drop()
			c.setState(c1FRH)
			c.frhConnected = false
		}
	}
}
