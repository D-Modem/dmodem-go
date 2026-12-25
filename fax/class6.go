// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"
	"strings"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// Class 6 is ZyXEL's own fax mode (+FCLASS=6, docs/proprietary/
// zyxel-fax.md of the C++ modem). It is a port of the class 6 part of
// dsp/fax_class2.cpp. The engine is the class 2 one, with no +F
// commands: the modem runs T.30 alone, and the DTE sends and gets the
// pages as T.4 MH with EOLs, the first bit of an octet its lowest, with
// no <DLE> codes.
//
// Sending (ATD): the DCS at once after the DIS (V.17 at most, no ECM,
// #V's resolution); CONNECT FAX/S<rate>V<res>T0R0L2C7P<CSI> once the CFR
// came. Each RTC in the DTE's data ends a page (MPS when more data
// follows); 2 s with no data end the document (EOP). DISCONNECT0P<id>
// (the document went through) or DISCONNECT1P<id> at the end.
//
// Receiving (ATA, or calling with #B2: polling): CONNECT FAX/... once
// the CFR went out, then each page as it is whole. With #B1, CONNECT
// FAX and ZyXEL, then the parameters and each page after a DC2 from the
// DTE.

// The times of class 6.
const (
	// z6EndMs: sending, the DTE silent for so long ends the document
	// (the page under way too).
	z6EndMs = 2000
	// z6StartMs: sending, no data at all for so long ends the call.
	z6StartMs = 30000
	// z6DC2Ms: receiving with #B1, the call over, the DTE's DC2 waited
	// for so long at most for the pages still held.
	z6DC2Ms = 60000
	// z6ParamsMax: #B1's parameter line has so many characters at most
	// (the size of ZyXEL's buffer).
	z6ParamsMax = 35
)

// The class 6 states of the command that the DTE waits for.
const (
	c6Send c2Cmd = iota + 100 // the DTE's pages, to the end
	c6Recv                    // the pages to the DTE
)

// zyxel is the class 6 state of the engine.
type zyxel struct {
	zid        string // the remote's identity, 20 characters
	zparams    string // the session's parameters for CONNECT FAX
	zpage      *t4.Page
	zrx        *t4.Rx // builds zpage from the DTE's data
	zfine      bool
	zpages     []*t4.Page // pages from the DTE, whole
	zlast      int        // cmdSamples at the DTE's last data
	zgiven     int        // pages that T.30 took
	zdone      int        // pages that T.30 sent
	zdc2       bool       // a DC2 came (#B1)
	zparamsDue bool       // #B1: the parameters not yet sent
}

// zsession sets the remote's identity and the parameters for CONNECT
// FAX: the first 4 digits of the rate, V the resolution, the DTE's data
// in MH (T0), 1728 pels (R0), any length (L2), no fill (C7).
//
//   - id: the remote's CSI or TSI.
//   - bps: the rate of the pages.
//   - fine: fine resolution.
func (c *Class2) zsession(id string, bps int, fine bool) {
	c.zid = fmt.Sprintf("%-20.20s", id)
	rate := fmt.Sprint(bps)
	if len(rate) > 4 {
		rate = rate[:4]
	}
	v := "0"
	if fine {
		v = "1"
	}
	c.zparams = "/S" + rate + "V" + v + "T0R0L2C7P" + c.zid
}

// zend ends the call: DISCONNECT0 (the document went through) or
// DISCONNECT1, with the remote's identity.
func (c *Class2) zend(st *Status) {
	c.hangup = c.hangupCode(st)
	if c.zid == "" {
		c.zid = strings.Repeat(" ", 20)
	}
	n := "1"
	if st.Complete || st.Result == OK {
		n = "0"
	}
	c.text("DISCONNECT" + n + "P" + c.zid)
	c.start(c2None)
	c.ending = true
}

// zcall runs ATD or ATA: the DCS at once (#B2: the DTC, and we
// receive); CONNECT FAX/... once the CFR came (sending) or went out
// (receiving); NO CARRIER when the call ends before.
func (c *Class2) zcall(st *Status) {
	switch {
	case st.Done:
		c.hangup = c.hangupCode(st)
		c.result(C1NoCarrier)
		c.start(c2None)
		c.ending = true
	case st.Sending && st.Waiting == WaitDCS:
		switch {
		case !c.caller:
			// The remote polls us: there is nothing to send.
			c.t30.Abort()
		case c.set.ZPoll:
			if !c.t30.Poll() {
				c.t30.Abort()
			}
		default:
			c.t30.Session(c.set.IS[0] != 0, 14400, false, 0)
			c.t30.Resume()
		}
	case c.caller && c.trained:
		c.zsession(st.RemoteIdent, st.Bps, st.Fine)
		c.text("CONNECT FAX" + c.zparams)
		c.result(C1Connect)
		c.zfine = st.Fine
		c.znewPage()
		c.zlast = 0
		c.start(c6Send)
	case (!c.caller || c.set.ZPoll) && len(c.rx) > 0 && c.rx[0].session:
		it := c.rx[0]
		c.rx = c.rx[1:]
		c.zsession(it.ident, brBps(it.params[1]), it.params[0] != 0)
		if c.set.ZB != 0 {
			c.text("CONNECT FAX")
			c.text("ZyXEL")
			c.zparamsDue = true
		} else {
			c.text("CONNECT FAX" + c.zparams)
		}
		c.result(C1Connect)
		c.zdc2 = false
		c.start(c6Recv)
	}
}

// znewPage starts a new page for the DTE's data.
func (c *Class2) znewPage() {
	c.zpage = t4.NewPage(t4.Width, c.zfine)
	c.zrx = t4.NewRx(c.zpage, false)
}

// zpageEnd takes the page that the DTE's data built (its RTC, or the
// data ended): to the pages to send, if it has rows; then a new page.
func (c *Class2) zpageEnd() {
	if c.zpage.Rows > 0 {
		c.zpages = append(c.zpages, c.zpage)
	}
	c.znewPage()
}

// zread takes the DTE's data bit by bit, the first bit of an octet its
// lowest, into the page that it builds.
func (c *Class2) zread() {
	for {
		ch, ok := c.dte.NextByte()
		if !ok {
			return
		}
		c.zlast = c.cmdSamples
		for k := range 8 {
			if c.zrx.Bit(int(ch>>k) & 1) {
				c.zpageEnd()
			}
		}
	}
}

// zsend gives T.30 the DTE's pages one at a time: after each, MPS if
// the DTE's data goes on, EOP once it was silent for z6EndMs;
// DISCONNECTn at the end.
func (c *Class2) zsend(st *Status) {
	if st.Done {
		c.zend(st)
		return
	}
	c.zread()
	quiet := c.cmdSamples-c.zlast >= z6EndMs*c.rate/1000
	if quiet && c.zrx.Started() {
		// The data stopped in a page (no RTC): the page ends there.
		c.zrx.End()
		c.zpageEnd()
	}
	if c.ready == nil && len(c.zpages) > 0 {
		c.ready, c.zpages = c.zpages[0], c.zpages[1:]
	}
	if c.pageSent {
		c.pageSent = false
		c.zdone++
	}
	// The command after the page that T.30 has (not yet confirmed).
	if c.fet < 0 && c.zgiven > c.zdone {
		switch {
		case c.ready != nil || len(c.zpages) > 0 || c.zrx.Started():
			c.fet = PostMPS
		case quiet:
			c.fet = PostEOP
		}
	}
	if c.fet >= 0 && st.Waiting == WaitPost {
		c.t30.Resume()
	}
	// Nothing from the DTE at all.
	if c.zgiven == 0 && c.ready == nil && !c.zrx.Started() &&
		c.cmdSamples-c.zlast >= z6StartMs*c.rate/1000 {
		c.aborted = true
		c.t30.Abort()
	}
}

// zrecv gives each page to the DTE as it is, once T.30 has the command
// after it (#B1: once the DTE sent a DC2, the parameters first);
// DISCONNECTn once they all went.
func (c *Class2) zrecv(st *Status) {
	for {
		ch, ok := c.dte.NextByte()
		if !ok {
			break
		}
		if ch == dc2 {
			c.zdc2 = true
		}
	}
	// (a session again, after an EOM)
	for len(c.rx) > 0 && c.rx[0].session {
		c.rx = c.rx[1:]
	}
	zb := c.set.ZB != 0
	if zb && c.zparamsDue && c.zdc2 {
		p := c.zparams
		if len(p) > z6ParamsMax {
			p = p[:z6ParamsMax]
		}
		c.raw("\r\n" + p + "\r\n")
		c.zparamsDue = false
	}
	for len(c.rx) > 0 && (c.rx[0].post >= 0 || st.Done) && (!zb || (c.zdc2 && !c.zparamsDue)) {
		c.raw(string(pageOctets(c.rx[0].page, 0)))
		c.rx = c.rx[1:]
		c.zdc2 = false
		c.cmdSamples = 0
	}
	if len(c.rx) > 0 && st.Done && c.cmdSamples >= z6DC2Ms*c.rate/1000 {
		c.rx = c.rx[:0]
	}
	if len(c.rx) == 0 && st.Done {
		c.zend(st)
	}
}

// zstep runs the class 6 call as far as it goes.
func (c *Class2) zstep(st *Status) {
	switch c.cmd {
	case c2Call:
		c.zcall(st)
	case c6Send:
		c.zsend(st)
	case c6Recv:
		c.zrecv(st)
	}
}
