// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"
	"math/bits"
	"strings"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/t38"
)

// Class 2 is T.32's service class 2.0, and the class 2 of the older
// EIA/TIA-592 draft as fax programs have it. Class2 is a port of
// dsp/fax_class2.cpp. The modem runs T.30 itself (Machine, paced by
// this engine as its host), and the DTE has the pages in T.4 MH with
// EOLs.
//
// Sending (ATD): +FCO, +FCI:"<CSI>", +FIS:<DIS> and OK once the DIS
// came. +FDT: the DCS with +FIS's resolution, rate and ECM, the
// training; +FCS:<DCS> and CONNECT once the CFR came (class 2: and an
// XON); the page, <DLE> shielded, ends with <DLE><ETX>: OK. +FET=0
// (another page: MPS), 1 (EOM) or 2 (the last: EOP): +FPS:1,... once
// the MCF came, +FHS:00 after the last, OK.
//
// Receiving (ATA): +FCO, +FTI:"<TSI>", +FCS:<DCS> and OK once the CFR
// went out. +FDR: CONNECT, the page once the DTE sent DC2 (or a second
// went by), <DLE><ETX>, +FPS:1,<lines>,0,0,0, +FET:<0, 1 or 2>, OK;
// after the last page +FHS:00 and OK. The pages are taken whole and
// confirmed (MCF) as they come; the DTE has them in its time.
//
// Class 2.0 also ends a page with <DLE><ppm> (',' MPS, ';' EOM, '.'
// EOP: OK, or +FHS:00 and OK, once the remote answered, no +FPS), and
// gives +FIS, +FCS and the identities as +FNR says. Class 2 says +FCON,
// +FCSI, +FDIS, +FDCS, +FTSI, +FPTS and +FHNG instead, and its hangup
// codes in decimal.

// The characters of class 2's DTE data, besides DLE and ETX.
const (
	sub = 0x1a
	dc2 = 0x12
	xon = 0x11
)

// The engine's times.
const (
	// c2TriggerMs: +FDR waits so long at most for the DTE's DC2.
	c2TriggerMs = 1000
	// c2IdleEndMs: the call over and no command for so long, the
	// engine ends it.
	c2IdleEndMs = 10000
)

// Class2Cmd is a class 2 command for the engine.
type Class2Cmd int

// The commands.
const (
	CmdFDT Class2Cmd = iota // send a page
	CmdFDR                  // receive a page
	CmdFET                  // the command after the page (param: 0 to 2)
	CmdFKS                  // end the session
	// CmdResume is ATA (param 1) or ATD (param 0) after +FVO: phase B
	// again (T.32 8.3.1.2, 8.3.2.4).
	CmdResume
)

// Class2Settings are the class 2 settings of the DTE.
type Class2Settings struct {
	// Class is 2 (the draft), 20 (2.0) or 6 (ZyXEL's, class6.go).
	Class int
	// Ident is +FLI: the identity, 20 characters at most.
	Ident string
	// IS are +FIS's values: vr, br, wd, ln, df, ec, bf, st.
	IS [8]int
	// BO is +FBO: bit 0 tells that the page data's first bit is the top
	// one of an octet.
	BO int
	// NR is +FNR's bits (class 2.0): 1 tpr (+FCS), 2 rpr (+FIS, +FTC),
	// 4 idr (the identities), 8 nsr.
	NR int
	// FFC is +FFC: vrc, dfc, lnc, wdc (0 ignored, 1 checked, 2 and 3
	// converted).
	FFC [4]int
	// SP is +FSP: calling, we may poll; with V.34, V.8 says that we
	// poll.
	SP int
	// LP is +FLP: answering, we have a document to be polled (the DIS
	// says so, and a DTC has it sent).
	LP int
	// PI is +FPI: our CIG when we poll ("": Ident).
	PI string
	// SA, PA and PW are +FSA, +FPA and +FPW: our SUB with the DCS, SEP
	// with the DTC, and the password (PWD with the DTC, SID with the
	// DCS); "": none.
	SA, PA, PW string
	// AP is +FAP: SUB, SEP and PWD taken (DIS and DTC bits 49, 47 and
	// 50) and reported (+FSA:, +FPA:, +FPW:).
	AP [3]int
	// NS is +FNS: the FIF of our NSF, NSC or NSS (90 octets at most;
	// nil: none).
	NS []byte
	// IE is +FIE: the remote's procedure interrupts taken (class 2.0,
	// T.32 8.5.2.1).
	IE int
	// PS is +FPS: the post-page response that +FDR sends (4 PIN, 5
	// PIP: an interrupt; class 2.0).
	PS int
	// PP tells that the DTE has the packet protocol (+FPP=1, T.32
	// clause 9): the page's <SOH> and <ETB> octets go as <DLE>A and
	// <DLE>W.
	PP int
	// ZB is class 6's #B: 1 gives each page after a DC2 from the DTE
	// (#B1), with the parameters first.
	ZB int
	// ZPoll is class 6's #B2: the call polls (calling).
	ZPoll bool
}

// The state of the command that the DTE waits for.
type c2Cmd int

const (
	c2None       c2Cmd = iota
	c2Call             // ATD, ATA
	c2FDT              // the session first
	c2FDTData          // the page from the DTE
	c2FET              // the page's confirmation
	c2FDR              // a page to come
	c2FDRTrigger       // CONNECT out: DC2
	c2FKS              // the end of the call
)

// c2Out is text or a result for the DTE, in its turn.
type c2Out struct {
	text   string
	status Class1Status // C1None: the text
}

// c2RxItem is a session (the CFR went out) or a page that came.
type c2RxItem struct {
	session bool
	params  [8]int
	ident   string
	sub     string // the SUB with the DCS
	pwd     string // the SID with the DCS
	nss     []byte // the NSS with it
	page    *t4.Page
	post    int // the command after the page, -1 not yet
}

// Class2 is the class 2 fax engine of one call.
type Class2 struct {
	dte    Class1DTE
	t30    *Machine
	set    Class2Settings
	caller bool
	rate   int
	t38    bool
	t38tx  func(p *t38.IFP)

	identTold  bool // receiving: +FTI said
	out        []c2Out
	cmd        c2Cmd
	cmdSamples int // since the state of cmd began
	idle       int // the call over, no command
	ending     bool
	ended      bool
	aborted    bool // +FKS
	hangup     int
	session    [8]int
	sessionSet bool
	vo         int // a procedure interrupt agreed: 1 after PIP, 2 after PIN
	psSet      int // +FPS as the engine set it, -1 none

	// sending
	trained   bool // a CFR since the DIS
	fcsDue    bool // +FCS not yet told for it
	fet       int  // +FET's for the page, -1: none
	ppm       bool // class 2.0: the page ended with <DLE><ppm>
	pageSent  bool // its MCF came
	pagePost  int
	data      []byte // the page from the DTE
	dle       bool
	fmt       [4]int // the page's <DLE> format codes: vr, ln, wd, df; -1 none
	abortCode int    // +FHS for a page that +FFC refused
	ready     *t4.Page
	// parts: the rest of a page longer than the session's (+FFC lnc 2
	// and 3), in partial pages after ready, each one after MPS.
	parts []*t4.Page

	// receiving
	rx []c2RxItem

	zyxel // class 6 (class6.go)
}

// NewClass2 returns the engine for a call.
//
//   - caller: the calling side (it sends; else it receives).
//   - rate: the sample rate (0: 8000).
//   - dte: the DTE side.
//   - s: the class 2 settings at the start of the call.
//   - log: the log of the T.30 machine (nil: none).
func NewClass2(caller bool, rate int, dte Class1DTE, s Class2Settings, log func(string, ...any)) *Class2 {
	if rate == 0 {
		rate = 8000
	}
	c := &Class2{dte: dte, set: s, caller: caller, rate: rate, cmd: c2Call,
		fet: -1, hangup: -1, psSet: -1, fmt: [4]int{-1, -1, -1, -1}}
	cfg := Config{
		Sending:  caller,
		Ident:    s.Ident,
		MaxBps:   brBps(s.IS[1]),
		ECM:      s.IS[5] != 0,
		Rate:     rate,
		Host:     true,
		Fine:     s.IS[0] != 0,
		HostPage: c.nextPage,
		PostPage: c.postPage,
		PageReceived: func(p *t4.Page) {
			c.rx = append(c.rx, c2RxItem{page: p.Clone(), post: -1})
		},
		Event:     c.event,
		Polled:    s.LP != 0,
		V34Poll:   s.SP != 0,
		PollIdent: s.PI,
		// +FSA, +FPA, +FPW and +FAP (T.32 8.5.1.12, 8.5.1.13)
		Sub:     s.SA,
		Sep:     s.PA,
		Pwd:     s.PW,
		TakeSub: s.AP[0] != 0,
		TakeSep: s.AP[1] != 0,
		TakePwd: s.AP[2] != 0,
		NSF:     s.NS,
		// Class 2.0 with +FIE=1: the remote's interrupts, and the
		// post-page response after the DTE's +FDR (T3 at most), so
		// that its +FPS can ask for an interrupt for that page
		// (8.3.4.8).
		Interrupts: s.IE != 0 && s.Class == 20,
		HoldPost:   s.IE != 0 && s.Class == 20,
		T38Tx: func(p *t38.IFP) {
			if c.t38 && c.t38tx != nil {
				c.t38tx(p)
			}
		},
		Log: log,
	}
	// +FIS's wd: the widths offered (DIS bits 17 and 18).
	switch {
	case s.IS[2] >= 2:
		cfg.Wide = 1
	case s.IS[2] == 1:
		cfg.Wide = 2
	}
	// ... its ln: the lengths (bits 19 and 20).
	switch s.IS[3] {
	case 0:
		cfg.RecLength = 1
	case 1:
		cfg.RecLength = 2
	}
	// +FIS's br above 5 (and ECM): V.34 half-duplex offered.
	if s.IS[1] > 5 && s.IS[5] != 0 {
		cfg.V34 = true
		cfg.V34MaxBps = 14400 + 2400*(min(s.IS[1], 13)-5)
	}
	c.t30 = New(cfg)
	return c
}

// name returns the name that 2.0 has (c20), or class 2 (c2).
func (c *Class2) name(c20, c2 string) string {
	if c.set.Class == 2 {
		return c2
	}
	return c20
}

// text queues a line of text for the DTE.
func (c *Class2) text(s string) { c.out = append(c.out, c2Out{text: s + "\r\n"}) }

// raw queues characters for the DTE as they are.
func (c *Class2) raw(s string) { c.out = append(c.out, c2Out{text: s}) }

// result queues a result after what is due before it.
func (c *Class2) result(st Class1Status) { c.out = append(c.out, c2Out{status: st}) }

// start starts the command's state cmd, its time from now.
func (c *Class2) start(cmd c2Cmd) {
	c.cmd = cmd
	c.cmdSamples = 0
}

// brCode returns the T.32 parameter code of a rate: 0 2400 to 5 14400,
// then V.34's 6 16800 to 13 33600.
func brCode(bps int) int {
	switch {
	case bps > 14400:
		if bps >= 33600 {
			return 13
		}
		return 5 + (bps-14400)/2400
	case bps >= 14400:
		return 5
	case bps >= 12000:
		return 4
	case bps >= 9600:
		return 3
	case bps >= 7200:
		return 2
	case bps >= 4800:
		return 1
	}
	return 0
}

// brBps returns +FIS's br as bit/s on the fax modulations (V.34's
// rates: their 14400).
func brBps(br int) int {
	bps := [6]int{2400, 4800, 7200, 9600, 12000, 14400}
	return bps[min(max(br, 0), 5)]
}

// widthWD returns T.32's wd (Table 21) of a width in pels: 0 A4 (also
// for none), 1 B4, 2 A3.
func widthWD(w int) int {
	switch w {
	case t4.WidthA3:
		return 2
	case t4.WidthB4:
		return 1
	}
	return 0
}

// wdWidth returns the width in pels of T.32's wd (Tables 9 and 21: 3
// 1216 and 4 864 too).
func wdWidth(wd int) int {
	w := [5]int{t4.Width, t4.WidthB4, t4.WidthA3, 1216, 864}
	if wd >= 0 && wd < 5 {
		return w[wd]
	}
	return t4.Width
}

// params returns vr,br,wd,ln,df,ec,bf,st as a list.
func params(v [8]int) string {
	s := make([]string, 8)
	for i, x := range v {
		s[i] = fmt.Sprint(x)
	}
	return strings.Join(s, ",")
}

// info queues +FIS:<v> or the like (class 2.0: as +FNR says).
func (c *Class2) info(c20, c2 string, v [8]int) {
	bit := 1
	if c20 == "FCS" {
		bit = 2
	}
	if c.set.Class == 20 && c.set.NR&bit == 0 {
		return
	}
	c.text("+" + c.name(c20, c2) + ":" + params(v))
}

// ident queues +FCI:"<id>" or the like (none for no identity; class
// 2.0: as +FNR's idr says).
func (c *Class2) ident(c20, c2, id string) {
	if c.set.Class == 20 && c.set.NR&4 == 0 {
		return
	}
	if id != "" {
		c.text("+" + c.name(c20, c2) + ":\"" + id + "\"")
	}
}

// addr queues +FSA:"<SUB>", +FPA:"<SEP>" or +FPW:"<PWD>" (T.32
// 8.4.2.5; class 2.0 only, none for none).
func (c *Class2) addr(c20, s string) {
	if c.set.Class == 20 && s != "" {
		c.text("+" + c20 + ":\"" + s + "\"")
	}
}

// nsf queues +FNF:, +FNS: or +FNC: and the frame's FIF in hex, the
// octets apart (T.32 8.4.2.4; class 2.0, as +FNR's nsr says; none for
// none).
func (c *Class2) nsf(c20 string, d []byte) {
	if c.set.Class != 20 || c.set.NR&8 == 0 || len(d) == 0 {
		return
	}
	h := make([]string, len(d))
	for k, b := range d {
		h[k] = fmt.Sprintf("%02X", b)
	}
	c.text("+" + c20 + ":" + strings.Join(h, " "))
}

// snapshot returns the session as +FCS has it (MH, the rows' fill
// ours).
func snapshot(st *Status) [8]int {
	var v [8]int
	if st.Fine {
		v[0] = 1
	}
	v[1] = brCode(st.Bps)
	v[2] = widthWD(st.Width)
	v[3] = st.Length
	if st.ECM {
		v[5] = 2
	}
	return v
}

// hangupCode returns T.32's hangup status for how the call ended.
func (c *Class2) hangupCode(st *Status) int {
	tx := st.Sending
	pick := func(send, recv int) int {
		if tx {
			return send
		}
		return recv
	}
	switch {
	case c.abortCode != 0:
		return c.abortCode
	case st.Interrupt == 3:
		return 103 // A3: our PIP or PIN, then DCN
	case c.aborted:
		return 2
	}
	switch st.Result {
	case OK:
		return 0
	case ErrNoFax:
		return 11
	case ErrIncompatible:
		return pick(21, 70)
	case ErrTraining:
		return pick(27, 70)
	case ErrNoResponse:
		if st.Pages > 0 {
			return pick(52, 73)
		}
		return pick(25, 73)
	case ErrPage:
		return pick(50, 90)
	case ErrHangup:
		return pick(20, 70)
	case ErrDocument:
		return 40
	}
	return pick(40, 90)
}

// hangupLine queues +FHS:<code> (2.0: the decimal digits as hexadecimal
// ones, 100 A0) or +FHNG:<code>.
func (c *Class2) hangupLine(st *Status) {
	c.hangup = c.hangupCode(st)
	if c.set.Class == 2 {
		c.text(fmt.Sprintf("+FHNG:%d", c.hangup))
	} else {
		c.text(fmt.Sprintf("+FHS:%02X", (c.hangup/10)<<4|c.hangup%10))
	}
}

// endCommand ends the command under way with the call: its hangup
// status and result, then the end of the call.
func (c *Class2) endCommand(st *Status) {
	c.hangupLine(st)
	if c.cmd == c2Call && st.Result != OK {
		c.result(C1NoCarrier)
	} else {
		c.result(C1OK)
	}
	c.start(c2None)
	c.ending = true
}

// dtePage takes the DTE's characters of +FDT, the <DLE> codes taken
// out. At <DLE><ETX> the page is decoded for the machine, and OK comes.
// Class 2.0 (T.32 8.3.3.7, Table 9): <DLE><ppm> ends the page with its
// post-page message, ',' MPS, ';' EOM, '.' EOP, as +FET=0, 1 or 2 after
// <DLE><ETX>, without its +FPS.
func (c *Class2) dtePage() {
	// A character at a time: what follows <DLE><ETX> is commands.
	for {
		ch, ok := c.dte.NextByte()
		if !ok {
			return
		}
		if !c.dle {
			if ch == dle {
				c.dle = true
			} else {
				c.data = append(c.data, ch)
			}
			continue
		}
		c.dle = false
		post := -1
		if c.set.Class == 20 {
			post = strings.IndexByte(",;.", ch)
		}
		switch {
		case ch == dle:
			c.data = append(c.data, dle)
		case ch == sub:
			c.data = append(c.data, dle, dle)
		case ch == '!' && c.set.Class == 20:
			// <DLE><pri> (8.3.3.8): PRI-Q after the page
			c.t30.Interrupt(false)
		case ch >= 'a' && ch <= 'n':
			// A format code: vr a b, ln c to e, wd f to j, df k to n.
			k := int(ch - 'a')
			switch {
			case k < 2:
				c.fmt[0] = k
			case k < 5:
				c.fmt[1] = k - 2
			case k < 10:
				c.fmt[2] = k - 5
			default:
				c.fmt[3] = k - 10
			}
		case ch == etx || post >= 0:
			c.pageEnd(post)
			return
		}
	}
}

// pageEnd takes the DTE's page at its end.
//
//   - post: the post-page message of <DLE><ppm> (0 to 2), -1 none.
func (c *Class2) pageEnd(post int) {
	st := c.t30.Status()
	code := c.dteDecode(&st)
	c.data = c.data[:0]
	c.fmt = [4]int{-1, -1, -1, -1}
	c.start(c2None)
	if code != 0 {
		// +FFC's checking: the session ends.
		c.ready = nil
		c.abortCode = code
		c.t30.Abort()
		c.start(c2FKS)
		return
	}
	if c.ready == nil || c.ready.Rows <= 0 {
		c.ready = nil
		c.result(C1FrameError)
		return
	}
	if post >= 0 {
		// (the OK, ERROR or +FHS once the remote answered)
		c.fet = post
		c.ppm = true
		c.start(c2FET)
		return
	}
	c.result(C1OK)
}

// dteDecode decodes the DTE's page (data) into ready at the session's
// width and resolution. Its <DLE> format codes go as +FFC says (T.32
// 8.5.3.6): 0 ignored, 1 checked (a mismatch gives the hangup status to
// end with: 41 resolution, 45 width, 47 coding), 2 or 3 converted (fine
// rows dropped or standard ones doubled, the width scaled or centred,
// MR and MMR decoded). It returns 0, or the hangup status.
func (c *Class2) dteDecode(st *Status) int {
	sw := st.Width
	if sw == 0 {
		sw = t4.Width
	}
	pw, fine := sw, st.Fine
	pfine, comp := fine, t4.CompT4
	var opts uint32
	ffc := c.set.FFC
	if c.fmt[0] >= 0 && (c.fmt[0] != 0) != fine {
		switch {
		case ffc[0] == 1:
			return 41
		case ffc[0] >= 2:
			pfine = c.fmt[0] != 0
		}
	}
	if c.fmt[2] >= 0 && wdWidth(c.fmt[2]) != sw {
		switch {
		case ffc[3] == 1:
			return 45
		case ffc[3] >= 2:
			pw = wdWidth(c.fmt[2])
		}
	}
	if c.fmt[1] >= 0 && c.fmt[1] > st.Length && ffc[2] == 1 {
		return 46
	}
	if c.fmt[3] > 0 {
		switch {
		case ffc[1] == 1:
			return 47
		case ffc[1] >= 2 && c.fmt[3] == 3:
			comp = t4.CompT6
		case ffc[1] >= 2:
			opts = t4.T4Opt2D
		}
	}
	p := t4.NewPage(pw, pfine)
	p.Decode(c.data, comp, opts, c.set.BO&1 != 0, 0)
	c.ready = t4.NewPage(sw, fine)
	switch {
	case pfine && !fine:
		c.ready.Fit(p, 2)
	case pfine || !fine:
		c.ready.Fit(p, 1)
	default:
		// Standard rows for a fine session: each one twice.
		q := t4.NewPage(sw, false)
		q.Fit(p, 1)
		for y := range q.Rows {
			c.ready.AddRow(q.Row(y))
			c.ready.AddRow(nil)
		}
	}
	c.parts = c.parts[:0]
	if ffc[2] >= 2 && st.Length < 2 {
		// +FFC's lnc 2 and 3: a page longer than the session's into
		// partial pages, each one after MPS (T.4 2.2: 297 or 364 mm,
		// 3.85 or 7.7 rows a mm).
		mm := 297
		if st.Length == 1 {
			mm = 364
		}
		most := mm * 385 / 100
		if fine {
			most = mm * 77 / 10
		}
		if all := c.ready; all.Rows > most {
			for y0 := 0; y0 < all.Rows; y0 += most {
				q := t4.NewPage(sw, fine)
				for y := y0; y < all.Rows && y < y0+most; y++ {
					q.AddRow(all.Row(y))
				}
				c.parts = append(c.parts, q)
			}
			c.ready, c.parts = c.parts[0], c.parts[1:]
		}
	}
	return 0
}

// The forms of pageOctets' octets.
const (
	octMSB = 1 << iota // the first bit of an octet is its top one (else its lowest)
	octDLE             // a <DLE> doubled (class 6 has no <DLE> codes)
	octPP              // the packet protocol (T.32 9.6): <SOH> as <DLE>A, <ETB> as <DLE>W
)

// pageOctets returns the page as octets for the DTE: MH with an RTC.
//
//   - form: octMSB, octDLE and octPP.
func pageOctets(p *t4.Page, form int) []byte {
	var b t4.Bits
	p.EncodeMH(&b, 0, false, true)
	src := b.Bytes()
	d := make([]byte, 0, len(src)+16)
	for _, ch := range src {
		if form&octMSB == 0 {
			ch = bits.Reverse8(ch)
		}
		switch {
		case form&octDLE != 0 && ch == dle:
			d = append(d, dle, ch)
		case form&octPP != 0 && ch == 0x01:
			d = append(d, dle, 'A')
		case form&octPP != 0 && ch == 0x17:
			d = append(d, dle, 'W')
		default:
			d = append(d, ch)
		}
	}
	return d
}

// deliver gives +FDR's page to the DTE: MH, the octets in +FBO's order,
// <DLE> shielded; +FPS, +FET, OK.
func (c *Class2) deliver(it *c2RxItem) {
	form := octDLE
	if c.set.BO&1 != 0 {
		form |= octMSB
	}
	if c.set.PP != 0 {
		form |= octPP
	}
	d := pageOctets(it.page, form)
	d = append(d, dle, etx)
	c.raw(string(d))
	c.text(fmt.Sprintf("+%s:1,%d,0,0,0", c.name("FPS", "FPTS"), it.page.Rows))
	post := it.post
	if post < 0 {
		post = 2
	}
	c.text(fmt.Sprintf("+FET:%d", post))
	c.result(C1OK)
}

// step runs the command under way, as far as the call lets it go.
func (c *Class2) step(st *Status) {
	if c.set.Class == 6 {
		c.zstep(st)
		return
	}
	switch c.cmd {
	case c2Call:
		c.stepCall(st)
	case c2FDT:
		switch {
		case st.Done:
			c.endCommand(st)
		case st.Waiting == WaitDCS:
			c.t30.Session(c.set.IS[0] != 0, brBps(c.set.IS[1]), c.set.IS[5] != 0,
				wdWidth(min(c.set.IS[2], 2)))
			c.t30.Resume()
		case c.trained:
			if c.fcsDue {
				c.session = snapshot(st)
				c.sessionSet = true
				c.info("FCS", "FDCS", c.session)
				c.fcsDue = false
			}
			c.result(C1Connect)
			if c.set.Class == 2 {
				c.raw(string([]byte{xon}))
			}
			c.data = c.data[:0]
			c.dle = false
			c.start(c2FDTData)
		}
	case c2FDTData:
		c.dtePage()
	case c2FET:
		switch {
		case c.vo != 0 && st.Waiting == WaitResume:
			// The procedure interrupt (8.3.3.7): +FVO, and OK after
			// PIP, ERROR after PIN.
			c.text("+FVO")
			if c.vo == 1 {
				c.result(C1OK)
			} else {
				c.result(C1FrameError)
			}
			c.ppm = false
			c.start(c2None)
		case c.pageSent:
			if !c.ppm {
				c.text("+" + c.name("FPS", "FPTS") + ":1,0,0,0,0")
			}
			c.ppm = false
			c.pageSent = false
			if c.pagePost == PostEOP {
				// the DCN, then +FHS
				c.start(c2FKS)
				break
			}
			c.result(C1OK)
			c.start(c2None)
		case st.Done:
			c.endCommand(st)
		case st.Waiting == WaitPost:
			c.t30.Resume()
		}
	case c2FDR:
		if c.vo != 0 && st.Waiting == WaitResume {
			// our PIP or PIN went (8.3.4.8): +FVO
			c.text("+FVO")
			c.result(C1OK)
			c.start(c2None)
			break
		}
		if st.Sending && st.Waiting == WaitDCS {
			// Polling: the DTC, then we receive.
			if !c.t30.Poll() {
				c.result(C1FrameError)
				c.start(c2None)
			}
			break
		}
		for len(c.rx) > 0 && c.rx[0].session {
			// (a poller hears the sender's TSI here first)
			if !c.identTold {
				c.nsf("FNS", c.rx[0].nss)
				c.ident("FTI", "FTSI", c.rx[0].ident)
				c.identTold = true
			}
			c.info("FCS", "FDCS", c.rx[0].params)
			c.rx = c.rx[1:]
		}
		switch {
		case len(c.rx) > 0 && (c.rx[0].post >= 0 || st.Done):
			c.result(C1Connect)
			c.start(c2FDRTrigger)
		case len(c.rx) == 0 && st.Done:
			c.endCommand(st)
		}
	case c2FDRTrigger:
		g := c.cmdSamples >= c2TriggerMs*c.rate/1000
		for {
			ch, ok := c.dte.NextByte()
			if !ok {
				break
			}
			if ch == dc2 {
				g = true
			}
		}
		if g {
			c.deliver(&c.rx[0])
			c.rx = c.rx[1:]
			c.start(c2None)
		}
	case c2FKS:
		if st.Done {
			c.endCommand(st)
		}
	}
}

// stepCall runs ATD or ATA: the DIS (sending), or the first session
// (receiving).
func (c *Class2) stepCall(st *Status) {
	switch {
	case st.Done:
		c.endCommand(st)
	case st.Sending && st.Waiting == WaitDCS:
		// The DIS, or (polled) the DTC.
		v := [8]int{0, brCode(st.RemoteBps), widthWD(st.RemoteWidth), st.RemoteLength}
		if st.RemoteFine {
			v[0] = 1
		}
		if st.RemoteECM {
			v[5] = 2
		}
		c.text("+" + c.name("FCO", "FCON"))
		if c.caller {
			// T.32 Table 13: NSF, CSI, DIS.
			c.nsf("FNF", st.RemoteNSF)
			c.ident("FCI", "FCSI", st.RemoteIdent)
			c.info("FIS", "FDIS", v)
			if st.RemotePoll {
				c.text("+" + c.name("FPO", "FPOLL"))
			}
		} else {
			// T.32 Table 12: NSC, PWD, SEP, CIG, DTC.
			c.nsf("FNC", st.RemoteNSC)
			c.addr("FPW", st.RemotePwd)
			c.addr("FPA", st.RemoteSep)
			c.ident("FPI", "FCIG", st.RemoteIdent)
			c.info("FTC", "FDTC", v)
		}
		c.result(C1OK)
		c.start(c2None)
	case !c.caller && len(c.rx) > 0 && c.rx[0].session:
		it := c.rx[0]
		c.text("+" + c.name("FCO", "FCON"))
		// T.32 Table 12: NSS, PWD, SUB, TSI, DCS.
		c.nsf("FNS", it.nss)
		c.addr("FPW", it.pwd)
		c.addr("FSA", it.sub)
		c.ident("FTI", "FTSI", it.ident)
		c.info("FCS", "FDCS", it.params)
		c.identTold = true
		c.rx = c.rx[1:]
		c.result(C1OK)
		c.start(c2None)
	}
}

// nextPage gives the machine the page that the DTE gave, or not yet.
func (c *Class2) nextPage() (*t4.Page, bool) {
	if c.ready == nil {
		return nil, true
	}
	p := c.ready
	c.ready = nil
	c.zgiven++
	return p, false
}

// postPage gives the machine the command after the page: MPS after a
// partial page that more follow, else +FET's, or not yet.
func (c *Class2) postPage() int {
	if len(c.parts) > 0 {
		return PostMPS
	}
	return c.fet
}

// event takes the machine's events.
func (c *Class2) event(ev, arg int) {
	st := c.t30.Status()
	switch ev {
	case EvDIS:
		c.trained = false
	case EvTrained:
		if st.Sending {
			c.trained = true
			c.fcsDue = true
			break
		}
		it := c2RxItem{session: true, params: snapshot(&st), ident: st.RemoteIdent, sub: st.RemoteSub,
			pwd: st.RemotePwd, nss: st.RemoteNSS, post: -1}
		c.rx = append(c.rx, it)
		c.session = it.params
		c.sessionSet = true
	case EvPost:
		// A PRI-Q (with +FIE): +FPS says PIP (8.4.4.1); the DTE's +FDR
		// sends it, or what it set.
		c.psSet = 1
		if arg >= 3 {
			c.psSet = 5
		}
		// the page that came last
		for i := len(c.rx) - 1; i >= 0; i-- {
			if !c.rx[i].session {
				if c.rx[i].post < 0 {
					c.rx[i].post = arg
				}
				break
			}
		}
	case EvInterrupt:
		c.vo = arg
	case EvPageSent:
		if len(c.parts) > 0 && arg == PostMPS {
			// a partial page: the next one, the DTE told nothing
			c.ready, c.parts = c.parts[0], c.parts[1:]
			break
		}
		c.pageSent = true
		c.pagePost = arg
		c.fet = -1
		if arg == PostEOM {
			c.trained = false // EOM: a DIS again
		}
	}
}

// Process runs the machine on a block of samples and the command under
// way, and returns the next result for the DTE (C1None: none). The text
// for the DTE goes out before the result.
func (c *Class2) Process(in, out []int16) Class1Status {
	if c.t38 {
		// The samples are T.38's time; the audio is silent.
		c.t30.T38Time(len(in))
		clear(out)
	} else {
		c.t30.Process(in, out)
	}
	c.cmdSamples += len(in)
	st := c.t30.Status()
	// The page that the machine waits for is there.
	if st.Waiting == WaitPage && c.ready != nil {
		c.t30.Resume()
		st = c.t30.Status()
	}
	c.step(&st)
	st = c.t30.Status()
	if st.Done && c.cmd == c2None && len(c.out) == 0 {
		// Over, and nothing asked: the end of the call by itself in a
		// while (the DTE has its +FDR or ATH first).
		c.idle += len(in)
		if c.ending || c.idle >= c2IdleEndMs*c.rate/1000 {
			c.ended = true
		}
	} else {
		c.idle = 0
	}
	// To the DTE, in turn: the text, then a result.
	for len(c.out) > 0 {
		o := c.out[0]
		c.out = c.out[1:]
		if o.status != C1None {
			return o.status
		}
		c.dte.WriteDTE([]byte(o.text))
	}
	return C1None
}

// Ended tells that the call is over: the modem ends it.
func (c *Class2) Ended() bool { return c.ended }

// Command runs a class 2 command. It returns 1 when it started (a
// result comes from Process; the DTE's characters are the engine's
// until then), -1 when the engine refuses it (ERROR).
//
//   - cmd: the command.
//   - param: +FET's value.
//   - s: the DTE's settings now.
func (c *Class2) Command(cmd Class2Cmd, param int, s Class2Settings) int {
	// (class 6 has none)
	if c.cmd != c2None || c.set.Class == 6 {
		return -1
	}
	st := c.t30.Status()
	ident := c.set.Ident
	c.set = s
	c.set.Ident = ident
	c.t30.SetNSF(s.NS)
	switch cmd {
	case CmdFDT:
		if !st.Sending || c.ready != nil {
			return -1
		}
		c.start(c2FDT)
	case CmdResume:
		if st.Waiting != WaitResume {
			return -1
		}
		c.vo = 0
		c.caller = param == 0
		c.trained = false
		c.identTold = false
		c.t30.Restart(param != 0)
		c.start(c2Call)
	case CmdFDR:
		// The response to the post-page command, which waits for this
		// +FDR (HoldPost): PIP or PIN as +FPS says (8.3.4.8, also to a
		// PRI-Q), else MCF or RTN.
		if (s.PS == 4 || s.PS == 5) && c.set.Class == 20 {
			c.t30.Interrupt(s.PS == 4)
			c.psSet = 1 // (asked once)
		}
		if st.Waiting == WaitResponse {
			c.t30.Resume()
			st = c.t30.Status()
		}
		// (a caller polls, if the remote has a document)
		if st.Sending && !(c.caller && st.Waiting == WaitDCS && st.RemotePoll) {
			return -1
		}
		c.start(c2FDR)
	case CmdFET:
		if !st.Sending || param < 0 || param > 2 {
			return -1
		}
		c.fet = param
		c.start(c2FET)
	case CmdFKS:
		if !st.Done {
			c.aborted = true
			c.t30.Abort()
		}
		c.start(c2FKS)
	default:
		return -1
	}
	return 1
}

// Info returns the last session (+FCS?; set tells that there is one),
// the hangup status (+FHS?; -1 none yet) and +FPS as the engine set it
// (-1 none since the last call).
func (c *Class2) Info() (session [8]int, set bool, hangup, ps int) {
	ps, c.psSet = c.psSet, -1
	return c.session, c.sessionSet, c.hangup, ps
}

// T38Start puts the call on T.38: what goes out starts over on it.
//
//   - tx: takes the IFP packets to send.
//   - maxData: the most data octets in a packet (0: 300).
//   - localTCF: T.38's data rate management method 1.
func (c *Class2) T38Start(tx func(p *t38.IFP), maxData int, localTCF bool) {
	c.t38tx = tx
	c.t38 = true
	c.t30.SetT38(true, maxData, localTCF)
}

// T38Stop puts the call back on the audio.
func (c *Class2) T38Stop() {
	if !c.t38 {
		return
	}
	c.t38 = false
	c.t30.SetT38(false, 0, false)
}

// T38Rx takes an IFP packet that came.
func (c *Class2) T38Rx(p *t38.IFP) {
	if c.t38 {
		c.t30.T38Rx(p)
	}
}

// T38Lost tells that an IFP packet was lost.
func (c *Class2) T38Lost() {
	if c.t38 {
		c.t30.T38Lost()
	}
}
