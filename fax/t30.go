// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"cmp"
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t44"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/t38"
)

// Result tells how a fax call ended.
type Result int

// The results of a call.
const (
	Running         Result = iota
	OK                     // the whole document went through
	ErrNoFax               // no fax machine answered or called
	ErrIncompatible        // nothing in common to do it with
	ErrTraining            // not even the lowest rate trained
	ErrNoResponse          // the remote stopped answering
	ErrPage                // a page failed every time it was sent
	ErrHangup              // the remote hung up (DCN) too soon
	ErrDocument            // nothing to send
	ErrHost                // the host (Config.Host) did not go on in time
)

// String returns the result as text.
func (r Result) String() string {
	return [...]string{"running", "OK", "no fax machine", "incompatible",
		"training failed", "no response", "page failed", "remote hung up",
		"no document", "the host did not go on"}[r]
}

// The frame control fields as they come off the line (T.30 5.3.6). The
// lowest bit (the X bit) is set in the frames of the machine that
// received the DIS.
const (
	fcfDIS = 0x80
	fcfCSI = 0x40
	fcfNSF = 0x20
	fcfDTC = 0x81
	fcfCIG = 0x41
	fcfNSC = 0x21
	fcfSUB = 0xc2 // with the DCS
	fcfSID = 0xa2
	fcfPWD = 0xc1 // with the DTC (no X bit)
	fcfSEP = 0xa1
	fcfNSS = 0x22
	fcfDCS = 0x82
	fcfTSI = 0x42
	fcfCFR = 0x84
	fcfFTT = 0x44
	fcfEOM = 0x8e
	fcfMPS = 0x4e
	fcfEOP = 0x2e
	fcfMCF = 0x8c
	fcfRTP = 0xcc
	fcfRTN = 0x4c
	fcfPIP = 0xac
	fcfPIN = 0x2c
	fcfDCN = 0xfa
	// the procedure interrupts (T.30 5.3.6.1.6, .7)
	fcfPRIEOM = 0x9e
	fcfPRIMPS = 0x5e
	fcfPRIEOP = 0x3e
	fcfCRP    = 0x1a
	// error correction mode
	fcfPPS  = 0xbe
	fcfPPR  = 0xbc
	fcfRR   = 0x6e
	fcfRNR  = 0xec
	fcfCTC  = 0x12
	fcfCTR  = 0xc4
	fcfEOR  = 0xce
	fcfERR  = 0x1c
	fcfNULL = 0x00
	// on the fast modulation (T.4 Annex A)
	fcfFCD = 0x06
	fcfRCP = 0x86
)

const (
	hdlcAddr  = 0xff
	hdlcCtrl  = 0x03
	hdlcFinal = 0x10

	maxFrames  = 6  // in a message we send
	frameMax   = 96 // octets in our frames
	rxFrameMax = 260

	// the timers (T.30 5.4.3)
	t1Ms = 35000 // to find the other machine
	t2Ms = 6000  // for a command
	t4Ms = 3000  // for a response
	t3Ms = 8000  // to alert the operator (T.30 5.4.3.3)
	// msgMaxMs is the preamble (1 s) and 3 s + 15% of frames after it
	// (T.30 5.3.1): a message that the timer finds still coming gets
	// that time.
	msgMaxMs      = 1000 + 3450
	msgStepMs     = 100
	responseGapMs = 75 // between a message and the answer
	tries         = 3

	// error correction mode
	ecmFrames = 256 // in a block at most
	ecmSize   = 256 // octets in our frames
	ecmRxMax  = ecmSize + 8
	ecmPPRs   = 4     // PPRs for a block before CTC
	t5Ms      = 60000 // RNR: the receiver busy for so long at most
	maxRows   = 32768 // in an MMR page at most

	// cedRms is the level of the tones.
	cedRms = 4525
	// The answerer's start (4.3/V.25): silence, CED, silence.
	ansSilenceMs = 200
	cedMs        = 3000
	ansGapMs     = 75
)

// rate is a fast modulation with its DCS rate bits (11 to 14 as bits 0
// to 3).
type rate struct {
	mod    Mod
	bps    int
	bits   uint16
	family int // 2: V.17, 1: V.29, 0: V.27ter
	// longTrainMs is the time of the long training.
	longTrainMs int
	// For T.38: the data type, the indicator of the training (V.17: the
	// short training; the long one is the next indicator) and the time
	// of the short training.
	t38Data t38.DataType
	t38Ind  t38.Indicator
	trainMs int
}

// rates are the fast modulations, best first.
var rates = []rate{
	{ModV17_14400, 14400, 0x8, 2, 1393, t38.DataV17_14400, t38.IndV17_14400Short, 142},
	{ModV17_12000, 12000, 0xa, 2, 1393, t38.DataV17_12000, t38.IndV17_12000Short, 142},
	{ModV17_9600, 9600, 0x9, 2, 1393, t38.DataV17_9600, t38.IndV17_9600Short, 142},
	{ModV17_7200, 7200, 0xb, 2, 1393, t38.DataV17_7200, t38.IndV17_7200Short, 142},
	{ModV29_9600, 9600, 0x1, 1, 234, t38.DataV29_9600, t38.IndV29_9600, 234},
	{ModV29_7200, 7200, 0x3, 1, 234, t38.DataV29_7200, t38.IndV29_7200, 234},
	{ModV27_4800, 4800, 0x2, 0, 708, t38.DataV27_4800, t38.IndV27_4800, 708},
	{ModV27_2400, 2400, 0x0, 0, 943, t38.DataV27_2400, t38.IndV27_2400, 943},
}

// The modems of Config.Modems.
const (
	ModemV27 = 1
	ModemV29 = 2
	ModemV17 = 4
)

// familyModem returns the modem bit of a rate's family.
func familyModem(family int) int {
	return [...]int{ModemV27, ModemV29, ModemV17}[family]
}

// state is a state of the machine.
type state int

// The states: idle; the answering (receiving) side's; the calling
// (sending) side's; those of both.
const (
	sIdle state = iota
	sCED
	sWaitDCS // after our DIS
	sRxTCF
	sRxPage // after CFR or MCF
	sWaitPost
	sWaitDCN
	sRxECM // a block of ECM frames
	sWaitPPS
	sCNG // waiting for the DIS
	sTCF
	sWaitCFR
	sPage
	sWaitMCF
	sECMTx
	sWaitPPSResp // MCF, PPR or RNR to our PPS
	sWaitCTR
	sGap // silence before the next one
	sTxFrames
	sHost // waiting for the host (Resume)
	sPRI  // the procedure interrupt: our answer goes, then the host
	sDone
)

var stateNames = [...]string{"idle", "CED", "wait DCS", "receive TCF",
	"receive page", "wait post-page command", "wait DCN",
	"receive ECM block", "wait PPS", "CNG", "send TCF", "wait CFR",
	"send page", "wait MCF", "send ECM block", "wait PPS response",
	"wait CTR", "gap", "send frames", "wait for the host", "interrupt", "done"}

// String returns the name of a state.
func (s state) String() string { return stateNames[s] }

// Config is the configuration of a fax machine for one call.
type Config struct {
	// Sending calls and sends; else the machine answers and receives.
	Sending bool
	// Ident is our identity (TSI or CSI): up to 20 of 0-9, + and space.
	Ident string
	// MaxBps is the fastest rate: 14400 (V.17), 9600 (V.29), 4800
	// (V.27ter); 0 is 14400.
	MaxBps int
	// MinBps is the slowest rate for a page (0: none).
	MinBps int
	// Modems are the modems that may carry pages: of ModemV27, ModemV29
	// and ModemV17 (0: all three).
	Modems int
	// ECM offers and takes error correction mode.
	ECM bool
	// Rate is the sample rate (0: 8000).
	Rate int
	// NextPage gives the next page to send, nil at the end.
	NextPage func() *t4.Page
	// PageReceived takes a page that came.
	PageReceived func(p *t4.Page)
	// MHOnly sends the pages in MH, not in MR or MMR.
	MHOnly bool
	// NoMMR sends the pages in MR (or MH), not in MMR, in ECM too.
	NoMMR bool
	// NoT85 offers and sends no pages in T.85 (JBIG) with ECM, only in
	// MMR, MR and MH.
	NoT85 bool
	// NoColour offers and sends no colour or grey pages (JPEG and
	// T.43): pages with samples go in black and white, dithered.
	NoColour bool
	// NoT43 offers and sends no pages in T.43, only in JPEG.
	NoT43 bool
	// JPEGBits is 12 to send JPEG pages in 12 bits a component when
	// the remote takes them (else 8).
	JPEGBits int
	// JPEGYCC sends JPEG pages in sYCC when the remote takes it (else
	// CIELAB).
	JPEGYCC bool
	// NoMRC offers and sends no pages in T.44 (mixed raster content:
	// the text sharp in a mask over a JPEG).
	NoMRC bool
	// MRCBW sends black and white pages in T.44 too (MRCbw, T.4
	// H.5.5: the mask alone) when the remote takes them (DIS bit 115).
	MRCBW bool
	// MRCMax is the highest T.44 mode to offer and send in: 1 to 4 (0:
	// 4). Mode 4 has JBIG2 masks and colour tags.
	MRCMax int
	// MRCJBIG2 is the lossy and other JBIG2 coding of the masks of T.44
	// mode 4: t44.JBIG2Match, t44.JBIG2Refine, t44.JBIG2Halftone (0:
	// lossless symbol coding only).
	MRCJBIG2 int
	// MRCYCC sends the T.44 pages with their image layers in ITU-YCC
	// when the remote takes it (DIS bit 119), else in CIELAB.
	MRCYCC bool
	// BFT offers and sends binary files with ECM (T.434: a t4.Page
	// with File, which PageReceived then takes too). A file that the
	// remote cannot take is left out.
	BFT bool
	// NoUnc sends no rows in the uncompressed mode.
	NoUnc bool
	// Wide offers B4 and A3 (1), or B4 only (2), and sends pages of
	// those widths if the remote takes them.
	Wide int
	// V34 offers V.34 half-duplex (T.30 Annex F) in V.8. It needs ECM.
	V34 bool
	// V34MaxBps is the fastest rate of the V.34 primary channel (0:
	// 33600).
	V34MaxBps int
	// V34Poll tells, calling, that V.8 says we poll (Poll after the
	// DIS), not that we send.
	V34Poll bool
	// T38 runs the machine as a T.38 terminal: IFP packets in place of
	// the modulations. The packets go to T38Tx, paced as the line would
	// send them by T38Time, and the packets that come go to T38Rx.
	// V34 is not used over T.38 (see T38V34).
	T38 bool
	// T38V34 offers V.34 half-duplex over T.38 (T.38 clause 10), as V34
	// does on the audio: V.8, the control channel and the primary
	// channel go as IFP packets. It needs ECM, T38Tx, and a T38FaxVersion
	// of 3 or more at both ends.
	T38V34 bool
	// T38Tx takes the IFP packets that the machine sends.
	T38Tx func(p *t38.IFP)
	// T38MaxData is the most data octets in a packet (0: 300).
	T38MaxData int
	// T38LocalTCF is T.38's method 1 (localTCF): no TCF goes over T.38.
	// The far gateway makes the TCF on its own line.
	T38LocalTCF bool
	// Host has the machine paced by its host (a class 2 modem), which
	// has the pages one at a time as its DTE gives them. Sending, the
	// machine waits after the DIS to send the DCS (Session first), for
	// each page (HostPage) and for the command after it (PostPage),
	// until Resume. There is no first page at the start. Event tells
	// the host how the call goes.
	Host bool
	// Fine (Host, sending): the pages in fine resolution, when the
	// remote's DIS takes it.
	Fine bool
	// HostPage (Host, sending) gives the next page; wait tells that it
	// has none yet (the machine waits for Resume). No page and no wait
	// ends the call.
	HostPage func() (p *t4.Page, wait bool)
	// PostPage (Host, sending) gives the command after the page:
	// PostMPS, PostEOM, PostEOP, or -1 for not yet (it may be asked
	// again for the same page).
	PostPage func() int
	// Event (Host) tells the host of an event (EvDIS ...) and its
	// argument.
	Event func(ev, arg int)
	// Polled (Host, answering): we have a document to be polled (DIS
	// bit 9). A DTC then makes us the sender.
	Polled bool
	// PollIdent is our CIG when we poll ("": Ident).
	PollIdent string
	// Sub, Sep and Pwd go to the remote when its DIS takes them:
	// sending, SUB with the DCS (bit 49) and SID (Pwd, bit 50);
	// polling, SEP with the DTC (bit 47) and PWD (bit 50).
	Sub, Sep, Pwd string
	// TakeSub, TakeSep and TakePwd offer to take the remote's SUB, SEP
	// and PWD (or SID) in our DIS or DTC (bits 49, 47 and 50).
	TakeSub, TakeSep, TakePwd bool
	// RecLength is the recording length that our DIS offers (bits 19
	// and 20): 0 unlimited, 1 A4, 2 A4 and B4.
	RecLength int
	// Duplex offers double-sided pages (DIS bits 113 and 114): 1 the
	// alternate mode, 2 the continuous one too; and sends in that mode
	// when the remote's DIS has it.
	Duplex int
	// Interrupts (Host) takes the remote's procedure interrupts: a
	// PRI-Q waits for the host (EvPost 3 to 5, WaitResponse), and a PIP
	// or PIN agreed stops the machine for it (EvInterrupt,
	// WaitResume). Without it they are MPS, EOM, EOP, MCF and RTN.
	Interrupts bool
	// HoldPost (Host, receiving) waits for the host before the
	// response to a good page's post-page command (WaitResponse, T3 at
	// most), so that the host can ask for a procedure interrupt for
	// that page.
	HoldPost bool
	// NSF is the FIF of our NSF, NSC or NSS (the T.35 country code
	// first; nil: none). It goes with our DIS, DTC or DCS.
	NSF []byte
	// Log, when set, gets the machine's steps.
	Log func(format string, args ...any)
}

// Status tells how a call goes, or went.
type Status struct {
	Result Result
	// Done tells that the call is over (the DCN out, or in).
	Done bool
	// Sending tells that the machine sends now (a poller receives, the
	// polled machine sends).
	Sending bool
	// Complete tells that the document went through.
	Complete bool
	Pages    int
	// Bps is the rate of the pages.
	Bps int
	// V34 tells that the pages go on V.34 half-duplex.
	V34  bool
	Fine bool
	ECM  bool
	MR   bool
	MMR  bool
	// T85 tells that the pages are in T.85 (JBIG).
	T85 bool
	// JPEG is 2 for pages in colour JPEG (T.42), 1 in grey JPEG, else 0.
	JPEG int
	// JPEGBits is the bits a component of the JPEG pages (8 or 12).
	JPEGBits int
	// JPEGYCC tells that the JPEG pages are in sYCC, not CIELAB.
	JPEGYCC bool
	// T43 is 2 for pages in colour T.43, 1 in grey T.43, else 0.
	T43 int
	// MRC is 2 for pages in colour T.44, 1 in grey T.44, 3 in black
	// and white T.44 (MRCbw), else 0.
	MRC int
	// MRCMode is the T.44 mode of the pages (1 to 3).
	MRCMode int
	// MRCYCC tells that the image layers of the T.44 pages are in YCC.
	MRCYCC bool
	// BFT tells that the page is a binary file (T.434).
	BFT bool
	// Files counts the binary files sent or received (not in Pages).
	Files int
	// FilesLeftOut counts the files that the remote could not take
	// (no BFT, or no ECM).
	FilesLeftOut int
	Width        int
	// RemoteIdent is the remote's TSI or CSI.
	RemoteIdent string
	// Phase is what the machine does, for the log.
	Phase string
	// Waiting is what a machine paced by its host waits for (WaitDCS
	// ...), WaitNone when it does not wait.
	Waiting int
	// RemoteBps is the fastest rate of the remote's DIS (sending; 0:
	// no DIS yet). RemoteFine and RemoteECM tell what else it offers,
	// RemotePoll that it has a document to be polled, RemoteWidth the
	// widest page that it takes.
	RemoteBps   int
	RemoteFine  bool
	RemoteECM   bool
	RemotePoll  bool
	RemoteWidth int
	// RemoteSub, RemoteSep and RemotePwd are the remote's SUB, SEP and
	// PWD or SID, when we take them.
	RemoteSub, RemoteSep, RemotePwd string
	// RemoteNSF, RemoteNSC and RemoteNSS are the FIFs of the remote's
	// non-standard frames (nil: none came).
	RemoteNSF, RemoteNSC, RemoteNSS []byte
	// Interrupt tells that a procedure interrupt was agreed: 1 after
	// PIP, 2 after PIN, 3 after our PIP or PIN and then a DCN; 0 none.
	Interrupt int
	// Length is the pages' recording length (DCS bits 19 and 20): 0
	// A4, 1 B4, 2 unlimited. RemoteLength is the longest that the
	// remote's DIS takes, as Length (2 with no DIS).
	Length, RemoteLength int
	// Duplex tells the double-sided mode of the pages (DCS bits 113 and
	// 114): 0 none, 1 alternate, 2 continuous.
	Duplex int
}

// frame is a frame of a message we send, without the FCS.
type frame []byte

// Machine is a group 3 fax machine for one call: the T.30 procedure,
// with or without error correction mode, on the fax modulations. Control
// messages go as HDLC frames on V.21 channel 2, pages and the training
// check on V.27ter, V.29 or V.17, or all on V.34 half-duplex; or all
// in T.38 packets. It is a port of dsp/t30.cpp: the audio machine and
// the T.38 terminal, with polling and a host, without procedure
// interrupts, colour pages and files.
type Machine struct {
	cfg      Config
	rate     int
	state    state
	afterTx  state // where to go when the frames went
	result   Result
	count    int // samples in this state
	timer    int // samples left, 0: none
	t1       int // samples to T1, 0: off
	tries    int
	clock    int64
	afterGap func()
	gap      int

	// the transmitter: frames, a modem or a tone
	txOn     bool
	tx       Tx
	frames   []frame
	curFrame int
	v21Tx    HdlcTx
	ecmTx    HdlcTx
	tcfBits  int

	// V.34 half-duplex
	hdx      hdxModem
	v34On    bool // its control channel has been up
	ccTx     bool // our frames on the control channel
	ccFlag   int  // the idle flag's next bit
	priEnd   bool // the ECM block's primary channel bits are out
	pageBits t4.Bits
	pagePos  int

	// the receivers: V.21 for frames, a fast one for TCF and pages
	v21     Rx
	v21Rx   HdlcRx
	fast    Rx
	fastOn  bool
	mem     Memory
	msg     [][]byte
	msgDone bool

	// the session
	dis        []byte // the remote's DIS FIF
	rateIdx    int
	fine, mr   bool
	minMs      int
	width      int
	length     int // the pages' (DCS bits 19 and 20): 0 A4, 1 B4, 2 unlimited
	duplex     int // double-sided (DCS bits 113 and 114): 0, 1 alternate, 2 continuous
	unc        bool
	remoteID   string
	remoteSub  string
	remoteSep  string
	remotePwd  string
	remoteNSF  []byte
	remoteNSC  []byte
	remoteNSS  []byte
	xBit       byte
	cng        bool
	page, next *t4.Page
	pageTries  int
	lastPost   int
	// Procedure interrupts: the host asked for one (priReq; priPin
	// for PIN); our post-page command was a PRI-Q, or (receiving) our
	// response PIP or PIN (priSent); agreed (interrupt). Receiving:
	// the PRI-Q that waits for the host (priFCF), and with ECM the
	// state after our answer (priNext).
	priReq, priSent, priPin bool
	interrupt               int
	priFCF                  int
	priNext                 state
	srcWidth                int

	// receiving
	rxPage     *t4.Page
	t4rx       *t4.Rx
	pageOK     bool
	eopAcked   bool
	pageHeard  bool
	zeroRun    int
	maxZeroRun int
	tcfTrained bool
	pages      int
	// the last post-page response, to the command postFCF, and the
	// state it took us to (a repeated command gets it again)
	postFCF, postResp int
	postState         state

	// error correction mode
	ecmOn        bool
	ecmSize      int
	ecmPage      int
	ecmBlock     int
	ecmLongTrain bool
	mmr          bool
	t85          bool // the pages in T.85 (JBIG), with ECM
	jpeg         int  // ... in JPEG (T.42): 1 grey, 2 colour
	jpegBits     int  // ... of 8 or 12 bits a component
	jpegYCC      bool // ... in sYCC (T.42 Annex K), not CIELAB
	t43          int  // ... in T.43: 1 grey, 2 colour
	mrc          int  // ... in T.44: 1 grey, 2 colour, 3 black and white (MRCbw)
	mrcMode      int  // ... its T.44 mode
	mrcYCC       bool // ... its image layers in YCC
	mrcShared    *t44.Shared
	worth        worthCache
	bft          bool // the page is a binary file (T.434)
	files        int  // binary files sent or received
	filesLeftOut int  // files that the remote could not take
	bftRx        []byte
	// sending
	ecmDoc    []byte
	ecmDocPos int
	ecmFrames int
	ecmLast   bool
	ecmSend   [32]byte // the frames to (re)send
	pprCount  int
	rnrCount  int
	ecmEOR    bool
	ecmLost   bool
	t5Start   int64
	etxFrame  int
	etxRCP    int
	// receiving
	ecmRx       []byte
	docRx       []byte
	ecmRxLen    [ecmFrames]int // -1: not (yet) received
	ecmRxFrames int
	ecmRxRedo   int
	ecmRCP      int
	ecmRxHdlc   HdlcRx
	lastResp    int
	lastRespFIF []byte
	lastRespNxt state

	// T.38
	t38 t38Term

	// the host (Config.Host): what it waits for, what follows, and the
	// session's width
	waiting   int
	afterHost func()
	hostWidth int
	remoteBps int
}

// New returns a fax machine for one call. A sender with no first page
// ends at once (ErrDocument).
func New(cfg Config) *Machine {
	m := &Machine{cfg: cfg, width: t4.Width, length: 2, result: Running, hostWidth: t4.Width}
	m.t38.lastInd = -1
	if m.cfg.Rate == 0 {
		m.cfg.Rate = 8000
	}
	if m.cfg.MaxBps == 0 {
		m.cfg.MaxBps = 14400
	}
	if cfg.Sending {
		m.xBit = 1
	}
	m.v21Tx.Next = m.nextV21Frame
	m.ecmTx.Next = m.nextECMFrame
	m.v21Rx.Init(rxFrameMax, m.v21Frame)
	m.ecmRxHdlc.Init(ecmRxMax, m.ecmHdlcFrame)
	if !cfg.Sending && cfg.ECM {
		m.ecmRx = make([]byte, ecmFrames*ecmSize)
	}
	m.restartV21()
	m.hdxStart()
	if cfg.Sending {
		m.setState(sCNG)
		m.cng = true
		m.t1 = m.ms(t1Ms)
		// The first page now: no document, no call (the host's come
		// later).
		if cfg.Host {
		} else if !m.loadNext() {
			m.finish(ErrDocument)
		} else {
			m.nextPageOrEnd()
		}
	} else {
		m.setState(sCED)
	}
	return m
}

// log writes a step of the machine, when Config.Log is set.
func (m *Machine) log(format string, args ...any) {
	if m.cfg.Log != nil {
		m.cfg.Log(format, args...)
	}
}

// ms returns ms milliseconds in samples.
func (m *Machine) ms(ms int) int { return ms * m.cfg.Rate / 1000 }

// modemOK tells that one of the modems in mask is permitted.
func (m *Machine) modemOK(mask int) bool { return m.cfg.Modems == 0 || m.cfg.Modems&mask != 0 }

// setState goes to state s: its samples counted from 0, the timer off.
func (m *Machine) setState(s state) {
	m.log("t30: %v -> %v", m.state, s)
	m.state = s
	m.count = 0
	m.timer = 0
}

// startTimer starts the timer of the state.
func (m *Machine) startTimer(ms int) { m.timer = m.ms(ms) }

/*
 * bits of the facsimile information field
 */

// setBit sets a bit of a FIF, numbered from 1 as in T.30 Table 2.
func setBit(fif []byte, bit int) { fif[(bit-1)/8] |= 1 << ((bit - 1) % 8) }

// fifExtend returns fif with octets octets at least, the extension bit
// of each one before the last set (bits 24, 32 and so on).
func fifExtend(fif []byte, octets int) []byte {
	for len(fif) < octets {
		fif = append(fif, 0)
	}
	for o := 3; o < octets; o++ {
		setBit(fif, 8*o)
	}
	return fif
}

// dcsCoding takes the ECM and the coding of the pages from a DCS: a
// binary file (bit 53), JPEG
// (bit 68; bit 127 sYCC), T.43 (bit 36; not with NoT43), T.85 (bit 78,
// or bit 79 alone as spandsp sends it), MMR (bit 31), else MH or MR.
//
//   - fif: the DCS's FIF.
func (m *Machine) dcsCoding(fif []byte) {
	m.ecmOn = m.cfg.ECM && getBit(fif, 27) != 0
	m.bft = m.ecmOn && m.cfg.BFT && getBit(fif, 53) != 0
	// T.44 (bit 68 0: MRCbw, T.4 H.5.5)
	m.mrc, m.mrcMode = 0, getBit(fif, 92)|getBit(fif, 93)<<1|getBit(fif, 94)<<2
	switch {
	case !m.ecmOn || m.bft || m.mrcMode == 0:
		m.mrcMode = 0
	case getBit(fif, 68) != 0:
		m.mrc = 1 + getBit(fif, 69)
	default:
		m.mrc = 3
	}
	m.mrcYCC = m.mrc != 0 && m.mrc != 3 && getBit(fif, 119) != 0
	other := m.ecmOn && !m.bft && m.mrc == 0 // (another coding may be on)
	m.jpegYCC = other && getBit(fif, 127) != 0
	m.jpeg = 0
	switch {
	case m.jpegYCC:
		m.jpeg = 2
	case other && getBit(fif, 68) != 0:
		m.jpeg = 1 + getBit(fif, 69)
	}
	m.jpegBits = 8
	if m.jpeg != 0 && !m.jpegYCC && getBit(fif, 71) != 0 {
		m.jpegBits = 12
	}
	m.t43 = 0
	if other && m.jpeg == 0 && !m.cfg.NoT43 && getBit(fif, 36) != 0 {
		m.t43 = 1 + getBit(fif, 69)
	}
	m.t85 = other && (getBit(fif, 78) != 0 || getBit(fif, 79) != 0)
	m.mmr = other && !m.colourCoded() && !m.t85 && getBit(fif, 31) != 0
	m.ecmSize = ecmSize
	if getBit(fif, 28) != 0 {
		m.ecmSize = 64
	}
	m.ecmLongTrain = false
}

// codingName returns the coding of the pages, for the log.
func (m *Machine) codingName() string {
	switch {
	case m.bft:
		return "binary file"
	case m.mrc == 3:
		return "T.44 black and white"
	case m.mrc == 2:
		return "T.44 colour"
	case m.mrc != 0:
		return "T.44 grey"
	case m.jpegYCC:
		return "JPEG sYCC"
	case m.jpeg == 2:
		return "JPEG colour"
	case m.jpeg != 0:
		return "JPEG grey"
	case m.t43 == 2:
		return "T.43 colour"
	case m.t43 != 0:
		return "T.43 grey"
	case m.t85:
		return "T.85"
	case m.mmr:
		return "MMR"
	case m.mr:
		return "MR"
	}
	return "MH"
}

// dcsLength returns the recording length of a DCS (bits 19 and 20: 0 0
// A4, 1 0 B4, 0 1 unlimited; 1 1 is invalid: A4): 0 A4, 1 B4, 2
// unlimited.
func dcsLength(fif []byte) int {
	b19, b20 := getBit(fif, 19), getBit(fif, 20)
	switch {
	case b20 != 0 && b19 == 0:
		return 2
	case b19 != 0 && b20 == 0:
		return 1
	}
	return 0
}

// dcsDuplex returns the double-sided mode of a DCS (bits 113 and 114):
// 0 none, 1 alternate, 2 continuous.
func dcsDuplex(fif []byte) int {
	switch {
	case getBit(fif, 114) != 0:
		return 2
	case getBit(fif, 113) != 0:
		return 1
	}
	return 0
}

// getBit returns a bit of a FIF; 0 beyond its end.
func getBit(fif []byte, bit int) int {
	if (bit-1)/8 >= len(fif) {
		return 0
	}
	return int(fif[(bit-1)/8]>>((bit-1)%8)) & 1
}

// rateBits returns the rate bits 11 to 14 of a DIS or DCS.
func rateBits(fif []byte) uint16 {
	return uint16(getBit(fif, 11) | getBit(fif, 12)<<1 | getBit(fif, 13)<<2 | getBit(fif, 14)<<3)
}

// dcsWidth returns the page width that a DCS gives (bits 17 and 18).
func dcsWidth(fif []byte) int {
	b17, b18 := getBit(fif, 17), getBit(fif, 18)
	switch {
	case b17 == 1 && b18 == 0:
		return t4.WidthB4
	case b17 == 0 && b18 == 1:
		return t4.WidthA3
	}
	return t4.Width
}

// disMinMs returns the minimum scan line time that a DIS asks for
// (bits 21 to 23) in ms.
func disMinMs(fif []byte) int {
	ms := [8]int{20, 40, 10, 10, 5, 40, 20, 0}
	return ms[getBit(fif, 21)<<2|getBit(fif, 22)<<1|getBit(fif, 23)]
}

// dcsMinMs sets the code of a minimum scan line time in a DCS.
func dcsMinMs(fif []byte, ms int) {
	switch ms {
	case 40:
		setBit(fif, 23)
	case 10:
		setBit(fif, 22)
	case 5:
		setBit(fif, 21)
	case 0:
		setBit(fif, 21)
		setBit(fif, 22)
		setBit(fif, 23)
	}
}

// disRateOK tells that a DIS offers a rate.
func disRateOK(fif []byte, r *rate) bool {
	v := rateBits(fif)
	switch r.family {
	case 2:
		return v == 0xb || v == 0xf || v&0x8 != 0
	case 1:
		return v&0x1 != 0
	}
	return r.bps == 2400 || v&0x2 != 0
}

// putIdent returns a CSI or TSI: 20 characters, the last first.
func putIdent(id string) []byte {
	if len(id) > 20 {
		id = id[:20]
	}
	d := make([]byte, 20)
	for k := range d {
		d[k] = ' '
		if k < len(id) {
			d[k] = id[len(id)-1-k]
		}
	}
	return d
}

// getIdent returns a received CSI or TSI in reading order, without
// the spaces around it, and spaces for what is not printable.
func getIdent(d []byte) string {
	d = d[:min(len(d), 20)]
	id := make([]byte, 0, len(d))
	for k := len(d) - 1; k >= 0; k-- {
		c := d[k]
		if c < 32 || c >= 127 {
			c = ' '
		}
		id = append(id, c)
	}
	s := string(id)
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	for len(s) > 0 && s[0] == ' ' {
		s = s[1:]
	}
	return s
}

/*
 * the transmitter
 */

// stopFast turns the fast receiver off; its V.17 equalizer stays in
// mem.
func (m *Machine) stopFast() {
	if m.fastOn && !m.cfg.T38 {
		m.fast.Save(&m.mem)
	}
	m.fastOn = false
}

// startFast turns the fast receiver on at the call's rate.
//
//   - shortTrain: the V.17 short training, from what mem keeps.
func (m *Machine) startFast(shortTrain bool) {
	m.stopFast()
	m.t38.rxStart()
	if m.v34On {
		return // the primary channel's bits instead
	}
	if m.cfg.T38 {
		m.fastOn = true // the data comes in packets
		return
	}
	m.fast.Init(rates[m.rateIdx].mod, shortTrain, m.cfg.Rate, m.pageBit, &m.mem)
	m.fastOn = true
}

// newFrames starts an empty message.
func (m *Machine) newFrames() { m.frames = m.frames[:0] }

// addFrame adds a frame to the message: address, control, fcf with our
// X bit and the FIF.
func (m *Machine) addFrame(fcf int, fif []byte) {
	if len(m.frames) == maxFrames {
		return
	}
	fif = fif[:min(len(fif), frameMax-3)]
	f := append(frame{hdlcAddr, hdlcCtrl, byte(fcf) | m.xBit}, fif...)
	m.frames = append(m.frames, f)
}

// nextV21Frame gives the HDLC transmitter its next V.21 frame; -1 after
// the last.
func (m *Machine) nextV21Frame(buf []byte) int {
	if m.curFrame >= len(m.frames) {
		return -1
	}
	f := m.frames[m.curFrame]
	m.curFrame++
	return copy(buf, f)
}

// sendFrames sends the message; then on to state next.
func (m *Machine) sendFrames(next state) {
	if n := len(m.frames); n > 0 {
		m.frames[n-1][1] |= hdlcFinal
	}
	m.curFrame = 0
	m.afterTx = next
	if m.v34On {
		// On the control channel (the modem's bits): a few flags
		// first, three after the last frame.
		m.v21Tx.Start(frameMax, 4*8, 3*8)
		m.ccTx = true
		m.setState(sTxFrames)
		m.log("t30: send %d frames, fcf %02x (control channel)", len(m.frames), m.frames[len(m.frames)-1][2])
		return
	}
	if m.cfg.T38 {
		m.t38Start(t38TxV21)
	} else {
		// A second of flags first (T.30 5.3.1), three after the last
		// frame.
		m.v21Tx.Start(frameMax, 300/8*8, 3*8)
		m.tx.Init(ModV21, false, m.cfg.Rate, m.v21Tx.Bit)
	}
	m.txOn = true
	m.setState(sTxFrames)
	m.log("t30: send %d frames, fcf %02x", len(m.frames), m.frames[len(m.frames)-1][2])
}

// gapThen waits ms in silence, then calls f.
func (m *Machine) gapThen(ms int, f func()) {
	m.setState(sGap)
	m.gap = m.ms(ms)
	m.afterGap = f
}

// finish ends the call with r, unless a result was set before.
func (m *Machine) finish(r Result) {
	if m.result == Running {
		m.result = r
		m.log("t30: finished: %v", r)
	}
	m.stopFast()
	m.setState(sDone)
}

// sendDCN sends a DCN, then ends the call.
func (m *Machine) sendDCN(r Result) {
	if m.result == Running {
		m.result = r
	}
	m.newFrames()
	m.addFrame(fcfDCN, nil)
	m.sendFrames(sDone)
}

/*
 * receiving: the answering machine
 */

// sendDIS sends CSI and DIS: we receive on V.27ter, V.29 and V.17 as
// far as MaxBps goes, fine, MR, any length, 0 ms scan time, and ECM
// with MMR if configured. Bit 9 tells that we have a document to be
// polled (Polled).
func (m *Machine) sendDIS() { m.sendDISDTC(false) }

// sendDISDTC sends the DIS, or (dtc, polling) the CIG and the DTC: what
// we receive, as sendDIS tells.
func (m *Machine) sendDISDTC(dtc bool) {
	fif := make([]byte, 4)
	if !dtc && m.cfg.Polled {
		setBit(fif, 9) // a document to be polled
	}
	if m.v34On {
		setBit(fif, 6) // V.8 capabilities
	}
	setBit(fif, 10) // receives
	// T.30 has no code for V.17 without V.29 and V.27ter, or for V.29
	// alone at 7200 bit/s and less: a DCS on a modem not permitted gets
	// FTT (tcfDone).
	switch {
	case m.modemOK(ModemV17) && m.cfg.MaxBps > 9600:
		setBit(fif, 11)
		setBit(fif, 12)
		setBit(fif, 14)
	case m.modemOK(ModemV29) && m.cfg.MaxBps >= 7200:
		setBit(fif, 11)
		if m.modemOK(ModemV27) {
			setBit(fif, 12)
		}
	default:
		setBit(fif, 12)
	}
	setBit(fif, 15) // fine
	setBit(fif, 16) // MR
	switch m.cfg.Wide {
	case 2:
		setBit(fif, 17) // A4 and B4
	case 1:
		setBit(fif, 18) // A4, B4 and A3
	}
	// The length (bits 19 and 20): unlimited (0 1), or as RecLength
	// says: A4 (0 0), A4 and B4 (1 0).
	switch m.cfg.RecLength {
	case 2:
		setBit(fif, 19)
	case 0:
		setBit(fif, 20)
	}
	setBit(fif, 21) // 0 ms
	setBit(fif, 22)
	setBit(fif, 23)
	setBit(fif, 24) // a fourth octet
	setBit(fif, 26) // the uncompressed mode
	if m.cfg.ECM {
		setBit(fif, 27) // error correction mode
		setBit(fif, 31) // T.6 (MMR), with ECM
		if !m.cfg.NoT85 || !m.cfg.NoColour || !m.cfg.NoMRC || m.cfg.BFT {
			fif = fifExtend(fif, 10)
		}
		if m.cfg.BFT {
			setBit(fif, 53) // binary files (T.434)
		}
		if !m.cfg.NoColour {
			setBit(fif, 68) // JPEG (T.42)
			setBit(fif, 69) // in full colour
			setBit(fif, 71) // 12 bits a component
			setBit(fif, 73) // without subsampling
			setBit(fif, 74) // other illuminants
			setBit(fif, 75) // other gamuts
			if !m.cfg.NoT43 {
				setBit(fif, 36) // T.43
				setBit(fif, 37) // plane interleave too
			}
		}
		if !m.cfg.NoMRC {
			// T.44 up to mrcMax (bits 92 to 94, bit 92 the LSB),
			// stripes as long as the page (bit 95), MRCbw (bit
			// 115: black and white pages, also without colour);
			// for mode 4, T.45 (bit 116, with colour), the
			// SharedDataMemory level 1 (bits 117 and 118: 0, 1: 1
			// Mbyte, which keeps the dictionaries of the senders
			// small), and T.89 profiles 2 and 3 of JBIG2 (bits 124
			// to 126: 1, 0, 0)
			mode := m.mrcMax()
			fif = fifExtend(fif, 15)
			setBit(fif, 80)
			setBit(fif, 88)
			for k := range 3 {
				if mode>>k&1 != 0 {
					setBit(fif, 92+k)
				}
			}
			setBit(fif, 95)
			setBit(fif, 96)
			setBit(fif, 104)
			setBit(fif, 112)
			setBit(fif, 115)
			if mode >= 4 {
				fif = fifExtend(fif, 16)
				if !m.cfg.NoColour {
					setBit(fif, 116)
				}
				setBit(fif, 118)
				setBit(fif, 120)
				setBit(fif, 124)
			}
		}
		if !m.cfg.NoT85 {
			setBit(fif, 78) // T.85
			setBit(fif, 79) // any L0
		}
		if !m.cfg.NoColour {
			fif = fifExtend(fif, 16)
			setBit(fif, 127) // sYCC JPEG (Annex K)
			if !m.cfg.NoMRC {
				setBit(fif, 119) // T.44 image layers in YCC too
			}
		}
	}
	// Double-sided pages (bits 113 and 114, in the fifteenth octet).
	if m.cfg.Duplex != 0 && (!m.cfg.Sending || dtc) {
		fif = fifExtend(fif, 15)
		setBit(fif, 113)
		if m.cfg.Duplex == 2 {
			setBit(fif, 114)
		}
	}
	// The subaddress, selective polling and password frames that we
	// take (bits 49, 47 and 50, in the seventh octet).
	if m.cfg.TakeSub || m.cfg.TakeSep || m.cfg.TakePwd {
		fif = fifExtend(fif, 7)
		if m.cfg.TakeSep {
			setBit(fif, 47)
		}
		if m.cfg.TakeSub {
			setBit(fif, 49)
		}
		if m.cfg.TakePwd {
			setBit(fif, 50)
		}
	}
	m.newFrames()
	if dtc {
		m.addNSF(fcfNSC)
		m.addFrame(fcfCIG, putIdent(cmp.Or(m.cfg.PollIdent, m.cfg.Ident)))
		// Selective polling and its password, if the polled one takes
		// them.
		if m.cfg.Sep != "" && getBit(m.dis, 47) != 0 {
			m.addFrame(fcfSEP, putIdent(m.cfg.Sep))
		}
		if m.cfg.Pwd != "" && getBit(m.dis, 50) != 0 {
			m.addFrame(fcfPWD, putIdent(m.cfg.Pwd))
		}
		m.addFrame(fcfDTC, fif)
	} else {
		m.addNSF(fcfNSF)
		m.addFrame(fcfCSI, putIdent(m.cfg.Ident))
		m.addFrame(fcfDIS, fif)
	}
	m.sendFrames(sWaitDCS)
}

// startPageRx gets ready for a new page, after our CFR or MCF (ECM: its
// first block).
func (m *Machine) startPageRx() {
	m.rxPage = t4.NewPage(m.width, m.fine)
	m.t4rx = t4.NewRx(m.rxPage, m.mr)
	m.docRx = m.docRx[:0]
	if m.ecmOn {
		if m.ecmRx == nil {
			m.ecmRx = make([]byte, ecmFrames*ecmSize)
		}
		m.ecmBlock = 0
		m.ecmRxFrames = -1
		m.ecmRxRedo = 0
		for k := range m.ecmRxLen {
			m.ecmRxLen[k] = -1
		}
		m.startECMRx()
		return
	}
	m.startFast(rates[m.rateIdx].family == 2)
	m.pageHeard = false
	m.setState(sRxPage)
	m.startTimer(t2Ms * 2)
}

// pageBit takes a bit of the fast receiver: of the TCF (the longest run
// of zeros), of a page, or of an ECM block.
func (m *Machine) pageBit(bit int) {
	switch {
	case m.state == sRxTCF:
		if bit != 0 {
			m.zeroRun = 0
		} else if m.zeroRun++; m.zeroRun > m.maxZeroRun {
			m.maxZeroRun = m.zeroRun
		}
		m.tcfTrained = true
	case m.state == sRxPage && m.rxPage != nil:
		m.t4rx.Bit(bit)
	case m.state == sRxECM:
		m.ecmRxHdlc.Bit(bit)
	}
}

// pageDone answers the page: MCF if it came, RTN if not.
func (m *Machine) pageDone() {
	p := m.rxPage
	m.t4rx.End()
	m.pageOK = p.Rows > 100 && p.BadRows*20 < p.Rows
	m.log("t30: page of %d rows, %d bad", p.Rows, p.BadRows)
	if m.pageOK {
		m.pages++
		if m.cfg.PageReceived != nil {
			m.cfg.PageReceived(p)
		}
	}
	m.rxPage = nil
	m.stopFast()
	m.setState(sWaitPost)
	m.startTimer(t2Ms)
}

// tcfDone answers the TCF: CFR if half of it (750 ms) came as zeros in
// a row, else FTT. FTT also when the DCS chose a modem that the
// configuration does not permit.
func (m *Machine) tcfDone() {
	r := &rates[m.rateIdx]
	local := m.cfg.T38 && m.cfg.T38LocalTCF
	ok := (local || m.maxZeroRun >= r.bps*3/4) && m.modemOK(familyModem(r.family))
	if local {
		m.log("t30: TCF: local, none over T.38: ok %v", ok)
	} else {
		m.log("t30: TCF: %d zeros in a row of %d", m.maxZeroRun, r.bps*3/2)
	}
	m.stopFast()
	m.newFrames()
	if ok {
		m.addFrame(fcfCFR, nil)
		m.tries = 0
		m.hostEvent(EvTrained, 0)
		m.sendFrames(sRxPage) // startPageRx after
	} else {
		m.addFrame(fcfFTT, nil)
		m.sendFrames(sWaitDCS)
	}
}

// gotDCS takes a DCS: the rate and page settings that the sender
// chose. The TCF follows. A DCS with a rate we don't know is ignored.
func (m *Machine) gotDCS(fif []byte) {
	if m.v34On {
		m.gotDCSV34(fif)
		return
	}
	v := rateBits(fif)
	k := 0
	for k < len(rates) && rates[k].bits != v {
		k++
	}
	if k == len(rates) {
		m.log("t30: DCS with unknown rate %x", v)
		return
	}
	if rates[k].bps < m.cfg.MinBps {
		m.sendDCN(ErrTraining)
		return
	}
	m.rateIdx = k
	m.fine = getBit(fif, 15) != 0
	m.mr = getBit(fif, 16) != 0
	m.width = dcsWidth(fif)
	m.length = dcsLength(fif)
	m.duplex = dcsDuplex(fif)
	m.dcsCoding(fif)
	m.log("t30: DCS: %d bit/s, fine %v, %s, ECM %v", rates[k].bps, m.fine, m.codingName(), m.ecmOn)
	// T.38 with local TCF (method 1, T.38 clause 8): none comes, the
	// far gateway checked it on its own line: CFR now.
	if m.cfg.T38 && m.cfg.T38LocalTCF {
		m.tcfDone()
		return
	}
	// The training check follows on the fast modulation.
	m.zeroRun, m.maxZeroRun, m.tcfTrained = 0, 0, false
	m.mem = Memory{}
	m.startFast(false)
	m.setState(sRxTCF)
	m.startTimer(t4Ms + 1500)
}

// rxMessage handles a message (its frames up to the final one): the
// remote's identity, DCN, the DIS for the sender, and the answering
// machine's handling of the sender's commands.
func (m *Machine) rxMessage() {
	m.takeIdents()
	last := m.msg[len(m.msg)-1]
	fcf := int(last[2] & 0xfe)
	if last[2] == fcfDTC {
		fcf = fcfDTC
	}
	fif := last[3:]
	m.log("t30: received fcf %02x (%d frames) in %v", fcf, len(m.msg), m.state)
	if m.state == sHost && fcf != fcfDCN && (m.waiting == WaitResponse || m.waiting == WaitResume) {
		return // (its PRI-Q again; the interrupt)
	}
	if fcf == fcfDCN {
		m.stopFast()
		if m.priSent && !m.cfg.Sending {
			m.interrupt = 3 // it did not take our PIP or PIN
		}
		if m.cfg.Sending || m.pages == 0 {
			m.finish(ErrHangup)
		} else {
			m.finish(OK)
		}
		return
	}
	if m.cfg.Sending {
		if fcf == fcfDIS {
			m.dis = append(m.dis[:0], fif[:min(len(fif), 16)]...)
		}
		return // the rest in the sender's own handler
	}
	switch fcf {
	case fcfDTC:
		// Polled: we send the document, the DTC our DIS.
		if !m.cfg.Polled || (m.state != sWaitDCS && m.state != sCED) {
			break
		}
		m.dis = append(m.dis[:0], fif[:min(len(fif), 16)]...)
		m.log("t30: DTC: polled, we send")
		m.cfg.Sending = true
		m.gotDIS()
	case fcfDCS:
		m.gotDCS(fif)
	case fcfPPS:
		if m.state == sRxECM {
			m.ecmBlockEnd()
		}
		m.gotPPS(fif)
	case fcfCTC:
		// Continue to correct, maybe at another rate: the frames again
		// after a long training.
		if len(fif) >= 2 {
			v := uint16(fif[1]>>2) & 0xf
			for k := range rates {
				if rates[k].bits == v {
					m.rateIdx = k
					break
				}
			}
		}
		if m.state == sRxECM {
			m.ecmBlockEnd()
		}
		m.ecmLongTrain = true
		m.ecmRespond(fcfCTR, nil, sRxECM)
	case fcfEOR:
		// The sender gives up on the block: what came of it is lost;
		// the page ends if it says so.
		if m.state == sRxECM {
			m.ecmBlockEnd()
		}
		for k := range m.ecmRxLen {
			m.ecmRxLen[k] = -1
		}
		m.ecmRxFrames = -1
		m.ecmRxRedo = 0
		m.ecmBlock++
		if len(fif) >= 1 && fif[0]&0xfe != fcfNULL && m.priReq {
			// the host's interrupt: PIN (Figure 5-2q)
			f2 := int(fif[0] & 0xfe)
			next := m.ecmPageEnd(f2, false)
			m.priReq = false
			if isPRI(f2) {
				m.interrupt = 2
				m.ecmRespond(fcfPIN, nil, sPRI)
			} else {
				m.priSent = true
				if next == sCED {
					next = sWaitDCS
				}
				m.ecmRespond(fcfPIN, nil, next)
			}
			break
		}
		next := sRxECM
		if len(fif) >= 1 && fif[0]&0xfe != fcfNULL {
			next = m.ecmPageEnd(int(fif[0]&0xfe), false)
		}
		m.ecmRespond(fcfERR, nil, next)
	case fcfRR:
		// The sender missed our answer.
		if m.lastResp != 0 {
			m.ecmRespond(m.lastResp, m.lastRespFIF, m.lastRespNxt)
		}
	case fcfMPS, fcfEOP, fcfEOM, fcfPRIMPS, fcfPRIEOP, fcfPRIEOM:
		// The same command again with nothing since our MCF: the
		// sender missed our MCF, and gets it again.
		if (m.postResp == fcfMCF || m.postResp == fcfPIP) && fcf == m.postFCF && m.state == m.postState &&
			(m.state != sRxPage || !m.pageHeard) {
			m.newFrames()
			m.addFrame(m.postResp, nil)
			next := m.postState
			if next == sWaitDCS {
				next = sCED
			}
			m.sendFrames(next)
			break
		}
		if m.priSent && isPRI(fcf) {
			// our PIP or PIN, and its PRI-Q: it takes the interrupt
			m.priSent = false
			m.interrupt = 1
			if m.postResp == fcfPIN {
				m.interrupt = 2
			}
			m.stopFast()
			m.suspend()
			break
		}
		if m.state == sRxPage && m.rxPage != nil {
			// The page ended without our seeing the carrier go.
			m.pageDone()
		}
		pri := isPRI(fcf) && m.cfg.Interrupts && !m.ecmOn
		if m.pageOK {
			arg := postArg(fcf)
			if pri {
				arg += 3
			}
			m.hostEvent(EvPost, arg)
		}
		if pri || (m.cfg.HoldPost && m.pageOK && !m.ecmOn) {
			// the host (the operator) says, T3 at most (Figure 5-2d)
			m.priFCF = fcf
			m.hostWait(WaitResponse, m.priResponse)
			m.startTimer(t3Ms)
			break
		}
		m.postRespond(fcf, m.priReq && !m.ecmOn)
	}
}

// postRespond answers the post-page command fcf: with pri PIP or PIN
// (after a PRI-Q, then the interrupt; else the remote's PRI-Q may
// follow); else MCF, or RTN for a bad page.
func (m *Machine) postRespond(fcf int, pri bool) {
	m.priReq, m.priSent = false, false
	m.newFrames()
	m.postFCF = fcf
	if pri {
		m.postResp = fcfPIN
		if m.pageOK && !m.priPin {
			m.postResp = fcfPIP
		}
		m.addFrame(m.postResp, nil)
		if isPRI(fcf) {
			m.interrupt = 1
			if m.postResp == fcfPIN {
				m.interrupt = 2
			}
			m.sendFrames(sPRI)
			m.pageOK = false
			return
		}
		// (then as for MCF or RTN, if the remote does not take it)
		m.priSent = true
	} else {
		m.postResp = fcfRTN
		if m.pageOK {
			m.postResp = fcfMCF
		}
		m.addFrame(m.postResp, nil)
	}
	switch {
	case !m.pageOK:
		m.postState = sWaitDCS
		m.sendFrames(sWaitDCS) // it retrains
	case fcf == fcfMPS || fcf == fcfPRIMPS:
		m.postState = sRxPage
		m.sendFrames(sRxPage)
	case fcf == fcfEOP || fcf == fcfPRIEOP:
		m.eopAcked = true
		m.postState = sWaitDCN
		m.sendFrames(sWaitDCN)
	case m.priSent:
		// EOM after our PIP: its PRI-EOM, or our DIS after T4
		m.postState = sWaitDCS
		m.sendFrames(sWaitDCS)
	default:
		m.postState = sWaitDCS // after the DIS
		m.sendFrames(sCED)     // EOM: phase B again
	}
	m.pageOK = false
}

/*
 * sending: the calling machine
 */

// encodePage codes the page for the line, in MR if the remote takes it
// (else MH): rows filled to the minimum scan line time at the call's
// rate, RTC at the end.
func (m *Machine) encodePage() {
	bps := rates[m.rateIdx].bps
	m.pageBits = t4.Bits{}
	k := 2
	if m.fine {
		k = 4
	}
	if m.mr {
		m.page.EncodeMR(&m.pageBits, k, m.minMs*bps/1000, false, true, m.unc)
	} else {
		m.page.EncodeMH(&m.pageBits, m.minMs*bps/1000, false, true)
	}
	m.pagePos = 0
}

// pageGetBit gives the fast transmitter the bits of the page.
func (m *Machine) pageGetBit() int {
	if m.pagePos >= m.pageBits.N {
		return BitEnd
	}
	m.pagePos++
	return m.pageBits.Get(m.pagePos - 1)
}

// tcfGetBit gives the fast transmitter the zeros of the TCF.
func (m *Machine) tcfGetBit() int {
	if m.tcfBits <= 0 {
		return BitEnd
	}
	m.tcfBits--
	return 0
}

// sendTCF sends the training check: 1.5 s of zeros at the chosen rate.
func (m *Machine) sendTCF() {
	m.tcfBits = rates[m.rateIdx].bps * 3 / 2
	if m.cfg.T38 {
		m.t38Start(t38TxTCF)
	} else {
		m.tx.Init(rates[m.rateIdx].mod, false, m.cfg.Rate, m.tcfGetBit)
	}
	m.txOn = true
	m.setState(sTCF)
}

// sendDCS sends TSI and DCS: the rate, resolution, width, length, scan
// time and ECM that we chose. The TCF follows.
func (m *Machine) sendDCS() {
	fif := make([]byte, 3, 4)
	v := rates[m.rateIdx].bits
	if m.v34On {
		v = 0 // the modem's rate
	}
	setBit(fif, 10)
	for b := range 4 {
		if v>>b&1 != 0 {
			setBit(fif, 11+b)
		}
	}
	if m.fine {
		setBit(fif, 15)
	}
	switch m.width {
	case t4.WidthB4:
		setBit(fif, 17)
	case t4.WidthA3:
		setBit(fif, 18)
	}
	// The recording length: unlimited when the DIS offers it, else B4
	// when it offers A4 and B4, else A4.
	if getBit(m.dis, 20) != 0 {
		setBit(fif, 20)
	} else if getBit(m.dis, 19) != 0 {
		setBit(fif, 19)
	}
	m.length = dcsLength(fif)
	// With ECM the rows need no fill.
	if m.ecmOn {
		dcsMinMs(fif, 0)
		fif = fif[:4]
		setBit(fif, 24)
		setBit(fif, 27) // bit 28 0: 256 octets
	} else {
		dcsMinMs(fif, m.minMs)
	}
	switch {
	case m.ecmOn && m.bft:
		fif = fifExtend(fif, 10)
		setBit(fif, 53) // a binary file (T.434)
	case m.ecmOn && m.mrc != 0:
		m.mrcDCS(&fif)
	case m.ecmOn && m.jpegYCC:
		// sYCC JPEG (Annex K, Note 82: bits 68 to 77 and the
		// colour resolutions 0)
		fif = fifExtend(fif, 16)
		setBit(fif, 127)
	case m.ecmOn && m.jpeg != 0:
		fif = fifExtend(fif, 10)
		setBit(fif, 68) // JPEG
		if m.jpeg == 2 {
			setBit(fif, 69) // colour (4:1:1)
		}
		if m.jpegBits == 12 {
			setBit(fif, 71) // 12 bits (SOF1, its own tables)
		} else {
			setBit(fif, 70) // the tables of T.81 K.3 to K.6
		}
	case m.ecmOn && m.t43 != 0:
		fif = fifExtend(fif, 10)
		setBit(fif, 36) // T.43 (bit 68 0; bit 37 0: stripes interleaved)
		if m.t43 == 2 {
			setBit(fif, 69) // colour
		}
	case m.ecmOn && m.t85:
		fif = fifExtend(fif, 10)
		setBit(fif, 78) // L0 128 (bit 79 0)
	case m.ecmOn && m.mmr:
		setBit(fif, 31)
	case m.mr:
		setBit(fif, 16)
	}
	if m.unc && !m.t85 && !m.colourCoded() && !(m.ecmOn && m.bft) && ((m.ecmOn && m.mmr) || m.mr) {
		fif = fif[:4]
		setBit(fif, 24)
		setBit(fif, 26) // the uncompressed mode
	}
	// Double-sided pages, in the mode that both have.
	m.duplex = 0
	switch {
	case m.cfg.Duplex == 2 && getBit(m.dis, 114) != 0:
		m.duplex = 2
	case m.cfg.Duplex == 1 && getBit(m.dis, 113) != 0:
		m.duplex = 1
	}
	if m.duplex != 0 {
		fif = fifExtend(fif, 15)
		setBit(fif, 112+m.duplex)
	}
	m.log("t30: DCS: %d bit/s, fine %v, min scan %d ms, ECM %v", rates[m.rateIdx].bps, m.fine, m.minMs, m.ecmOn)
	m.newFrames()
	m.addNSF(fcfNSS)
	m.addFrame(fcfTSI, putIdent(m.cfg.Ident))
	// The subaddress and the sender's password, if the receiver takes
	// them.
	if m.cfg.Sub != "" && getBit(m.dis, 49) != 0 {
		m.addFrame(fcfSUB, putIdent(m.cfg.Sub))
	}
	if m.cfg.Pwd != "" && getBit(m.dis, 50) != 0 {
		m.addFrame(fcfSID, putIdent(m.cfg.Pwd))
	}
	m.addFrame(fcfDCS, fif)
	// No TCF on V.34: the CFR comes at once. Nor on T.38 with local
	// TCF (method 1, T.38 clause 8): the far gateway makes it on its own
	// line.
	if m.v34On || (m.cfg.T38 && m.cfg.T38LocalTCF) {
		m.sendFrames(sWaitCFR)
		return
	}
	m.sendFrames(sTCF)
}

// sendPage sends the page on the fast modulation (V.17 with the short
// training).
func (m *Machine) sendPage() {
	if m.cfg.Host && m.page == nil && !m.hostPage(m.sendPage) {
		return
	}
	m.encodePage()
	m.log("t30: page %d: %d rows, %d bits", m.pages+1, m.page.Rows, m.pageBits.N)
	if m.cfg.T38 {
		m.t38Start(t38TxPage)
	} else {
		m.tx.Init(rates[m.rateIdx].mod, rates[m.rateIdx].family == 2, m.cfg.Rate, m.pageGetBit)
	}
	m.txOn = true
	m.setState(sPage)
}

// loadNext gets the next page of the document into next. It tells that
// there is one.
func (m *Machine) loadNext() bool {
	for m.next == nil && m.cfg.NextPage != nil {
		if m.next = m.cfg.NextPage(); m.next == nil {
			break
		}
		if m.leftOut(m.next) {
			m.next = nil
		}
	}
	return m.next != nil
}

// pageBFT tells that a page is a binary file that goes: with ECM and the
// BFT of the remote.
func (m *Machine) pageBFT(p *t4.Page) bool {
	return len(p.File) > 0 && m.ecmOn && m.cfg.BFT && !m.cfg.Host && getBit(m.dis, 53) != 0
}

// leftOut tells that a page is a binary file that the remote cannot
// take (when its DIS came), and counts it.
func (m *Machine) leftOut(p *t4.Page) bool {
	if len(p.File) == 0 || len(m.dis) == 0 || m.pageBFT(p) {
		return false
	}
	why := "takes none"
	if !m.ecmOn {
		why = "has no ECM"
	}
	m.log("t30: a binary file of %d octets left out: the remote %s", len(p.File), why)
	m.filesLeftOut++
	return true
}

// postCommand returns what follows the page: EOP, MPS, or EOM (another
// resolution or width needs another DCS: phase B again).
func (m *Machine) postCommand() int {
	if m.cfg.Host {
		p := 2
		if m.cfg.PostPage != nil {
			p = m.cfg.PostPage()
		}
		switch {
		case p < 0:
			return -1
		case p == PostMPS:
			return fcfMPS
		case p == PostEOM:
			return fcfEOM
		}
		return fcfEOP
	}
	switch {
	case !m.loadNext():
		return fcfEOP
	case m.pageBFT(m.next) != m.bft:
		return fcfEOM
	case m.bft:
	case m.next.Fine != m.page.Fine && getBit(m.dis, 15) != 0,
		m.next.Width != m.srcWidth,
		m.pageJPEG(m.next) != m.jpeg, m.pageT43(m.next) != m.t43, m.pageMRC(m.next) != m.mrc:
		return fcfEOM
	}
	return fcfMPS
}

// sendPostPage sends the command after a page (EOP, MPS or EOM).
func (m *Machine) sendPostPage() {
	c := m.postCommand()
	if c < 0 {
		m.hostWait(WaitPost, m.sendPostPage)
		return
	}
	m.lastPost = c
	if m.priReq && !m.ecmOn {
		m.priSent, m.priReq = true, false
	}
	m.newFrames()
	if m.priSent {
		c = priOf(c)
	}
	m.addFrame(c, nil)
	m.sendFrames(sWaitMCF)
}

// choose finds what the call can do after the DIS. It returns false
// when there is nothing in common.
func (m *Machine) choose() bool {
	k := 0
	for ; k < len(rates); k++ {
		r := &rates[k]
		if r.bps <= m.cfg.MaxBps && r.bps >= m.cfg.MinBps &&
			m.modemOK(familyModem(r.family)) && disRateOK(m.dis, r) {
			break
		}
	}
	if k == len(rates) {
		return false
	}
	m.rateIdx = k
	m.minMs = disMinMs(m.dis)
	m.ecmOn = m.cfg.ECM && getBit(m.dis, 27) != 0
	// MH, or the two dimensional codings the remote has (T.6 with ECM
	// only).
	m.mr = !m.cfg.MHOnly && getBit(m.dis, 16) != 0
	m.t85 = m.ecmOn && !m.cfg.NoT85 && getBit(m.dis, 78) != 0
	m.mmr = m.ecmOn && !m.t85 && !m.cfg.MHOnly && !m.cfg.NoMMR && getBit(m.dis, 31) != 0
	m.unc = (m.mr || m.mmr) && !m.t85 && !m.cfg.NoUnc && getBit(m.dis, 26) != 0
	m.ecmSize = ecmSize
	// T.30 Annex F: ECM only on V.34.
	return !m.v34On || m.ecmOn
}

// fallbackRate returns the rate after this one that the remote has
// (not below MinBps, on a permitted modem), or -1: after FTT, and with
// the CTC of ECM.
func (m *Machine) fallbackRate() int {
	for k := m.rateIdx + 1; k < len(rates); k++ {
		r := &rates[k]
		if r.bps >= m.cfg.MinBps && m.modemOK(familyModem(r.family)) && disRateOK(m.dis, r) {
			return k
		}
	}
	return -1
}

// nextPageOrEnd makes the next page (if any) the one to send.
func (m *Machine) nextPageOrEnd() {
	m.page, m.next = m.next, nil
}

// remoteWidth returns the widest page that the remote's DIS takes.
func (m *Machine) remoteWidth() int {
	b17, b18 := getBit(m.dis, 17), getBit(m.dis, 18)
	switch {
	case b17 == 0 && b18 == 1:
		return t4.WidthA3
	case b17 == 1 && b18 == 0:
		return t4.WidthB4
	}
	return t4.Width
}

// fitWidth returns the widest of A3, B4 and A4 up to w that the remote
// takes and Config.Wide lets us send; t4.Width for any other w.
func (m *Machine) fitWidth(w int) int {
	r := m.remoteWidth()
	switch m.cfg.Wide {
	case 0:
		r = t4.Width
	case 2:
		r = min(r, t4.WidthB4)
	}
	switch {
	case w == t4.WidthA3 && r >= t4.WidthA3:
		return t4.WidthA3
	case (w == t4.WidthA3 || w == t4.WidthB4) && r >= t4.WidthB4:
		return t4.WidthB4
	}
	return t4.Width
}

// pageSettings makes the page what the DCS tells: standard resolution
// when the remote has no fine, and a width it takes.
func (m *Machine) pageSettings() {
	if m.cfg.Host {
		return // (hostDCS)
	}
	m.srcWidth = m.page.Width
	m.width = t4.Width
	if m.bft = m.pageBFT(m.page); m.bft {
		m.jpeg, m.t43, m.mrc, m.mrcMode, m.mrcYCC = 0, 0, 0, 0, false
		return
	}
	if m.colourSettings() {
		return
	}
	m.fine = m.page.Fine && getBit(m.dis, 15) != 0
	if m.page.Fine && !m.fine {
		// the remote takes only standard: every other row
		p := t4.NewPage(m.page.Width, false)
		p.Fit(m.page, 2)
		m.page = p
	}
	// (T.85 pages go A4 wide)
	w := m.fitWidth(m.page.Width)
	if m.t85 {
		w = t4.Width
	}
	if w != m.page.Width {
		p := t4.NewPage(w, m.page.Fine)
		p.Fit(m.page, 1)
		m.page = p
	}
	m.width = w
}

// senderMessage handles a message in the calling machine: what follows
// from it in each state.
func (m *Machine) senderMessage() {
	last := m.msg[len(m.msg)-1]
	fcf := int(last[2] & 0xfe)
	switch m.state {
	case sCNG:
		// A poller's DIS after EOM has its X bit: it is the DTC's
		// octet. When polled, take it as the DIS.
		if fcf == fcfDIS && (last[2] != fcfDTC || m.cfg.Polled) {
			m.dis = append(m.dis[:0], last[3:][:min(len(last)-3, 16)]...)
			m.gotDIS()
		}
	case sWaitCFR:
		switch fcf {
		case fcfCFR:
			m.tries, m.pageTries = 0, 0
			m.ecmLongTrain = false
			m.hostEvent(EvTrained, 0)
			if m.ecmOn {
				m.gapThen(responseGapMs, m.startECMPage)
			} else {
				m.gapThen(responseGapMs, m.sendPage)
			}
		case fcfFTT:
			// a lower rate that the remote has
			k := m.fallbackRate()
			if k < 0 {
				m.sendDCN(ErrTraining)
				break
			}
			m.rateIdx = k
			m.tries = 0
			m.gapThen(responseGapMs, m.sendDCS)
		case fcfDIS:
			// it didn't get our DCS
			m.gapThen(responseGapMs, m.sendDCS)
		}
	case sWaitMCF:
		if (fcf == fcfPIP || fcf == fcfPIN) && (m.cfg.Interrupts || m.priSent) {
			// A procedure interrupt: ours that it took, or its own
			// (then our PRI-Q says we take it, Figure 5-2c).
			m.interrupt = 1
			if fcf == fcfPIN {
				m.interrupt = 2
			} else {
				// (the page went; EvInterrupt says so)
				m.pages++
				m.nextPageOrEnd()
			}
			if m.priSent {
				m.priSent = false
				m.suspend()
			} else {
				m.newFrames()
				m.addFrame(priOf(m.lastPost), nil)
				m.sendFrames(sPRI)
			}
			break
		}
		m.priSent = false
		switch fcf {
		case fcfMCF, fcfRTP, fcfPIP:
			m.pages++
			m.tries, m.pageTries = 0, 0
			m.nextPageOrEnd()
			m.hostEvent(EvPageSent, postArg(m.lastPost))
			switch {
			case m.lastPost == fcfEOP:
				m.sendDCN(OK)
			case m.lastPost == fcfEOM:
				// the receiver sends a DIS again
				m.cng = false
				m.setState(sCNG)
				m.startTimer(t1Ms)
			case fcf == fcfMCF:
				m.pageSettings()
				m.gapThen(responseGapMs, m.sendPage)
			default:
				m.pageSettings()
				m.gapThen(responseGapMs, m.sendDCS)
			}
		case fcfRTN, fcfPIN:
			// send it again, after training again
			if m.pageTries++; m.pageTries >= tries {
				m.sendDCN(ErrPage)
				break
			}
			m.tries = 0
			m.gapThen(responseGapMs, m.sendDCS)
		case fcfCRP:
			m.gapThen(responseGapMs, m.sendPostPage)
		}
	case sWaitPPSResp:
		m.ppsResponse(fcf, last[3:])
	case sWaitCTR:
		if fcf == fcfCTR {
			m.tries, m.pprCount = 0, 0
			m.ecmLongTrain = true
			m.gapThen(responseGapMs, m.sendECMBurst)
		}
	}
}

// gotDIS takes the DIS: the DCS and the pages after it.
func (m *Machine) gotDIS() {
	m.t1 = 0
	if m.cfg.Host {
		m.hostDIS()
		return
	}
	if !m.choose() {
		m.sendDCN(ErrIncompatible)
		return
	}
	// (the first page came before the DIS: a file that it may not
	// take)
	if m.page != nil && m.leftOut(m.page) {
		m.page = nil
	}
	if m.page == nil && !m.loadNext() {
		if m.filesLeftOut > 0 {
			m.sendDCN(ErrIncompatible)
		} else {
			m.sendDCN(ErrDocument)
		}
		return
	}
	if m.page == nil {
		m.nextPageOrEnd()
	}
	m.pageSettings()
	m.tries = 0
	m.gapThen(responseGapMs, m.sendDCS)
}

/*
 * the machine
 */

// onTimeout handles the end of the timer: a command again, or the end
// of the call.
func (m *Machine) onTimeout() {
	// A V.21 message still coming in (its carrier on, msgMaxMs at
	// most): no time-out yet (T.30 Figure 5-2, flags detected).
	switch m.state {
	case sCNG, sWaitDCS, sWaitCFR, sWaitMCF, sWaitPPSResp, sWaitCTR, sWaitPost, sWaitPPS, sWaitDCN:
		if !m.txOn && m.v21.Carrier && m.v21.CarrierRun < m.ms(msgMaxMs) {
			m.startTimer(msgStepMs)
			return
		}
	}
	retry := func(f func()) {
		if m.tries++; m.tries >= tries {
			m.sendDCN(ErrNoResponse)
		} else {
			m.gapThen(0, f)
		}
	}
	switch m.state {
	case sWaitDCS:
		// no answer to the DIS (the caller's DTC): again, for T1
		if m.tries++; m.tries >= t1Ms/(t4Ms+2000) {
			m.sendDCN(ErrNoResponse)
		} else {
			m.sendDISDTC(m.xBit != 0)
		}
	case sRxTCF:
		m.tcfDone()
	case sRxPage, sWaitPost, sWaitPPS:
		m.sendDCN(ErrNoResponse)
	case sRxECM:
		// No block, or the end of one went by: the command may still
		// come.
		m.ecmBlockEnd()
	case sWaitDCN:
		m.finish(OK)
	case sCNG:
		m.sendDCN(ErrNoResponse)
	case sWaitCFR:
		retry(m.sendDCS)
	case sWaitMCF:
		retry(m.sendPostPage)
	case sWaitPPSResp:
		switch {
		case m.rnrCount > 0:
			retry(m.sendRR)
		case m.ecmEOR:
			retry(m.sendEOR)
		default:
			retry(m.sendPPS)
		}
	case sWaitCTR:
		retry(m.sendCTC)
	case sHost:
		if m.waiting == WaitResponse {
			// T3: no operator, MCF or RTN
			m.priReq = false
			m.Resume()
			break
		}
		m.sendDCN(ErrHost)
	}
}

// txDone handles the end of a transmission.
func (m *Machine) txDone() {
	m.txOn = false
	m.restartV21()
	switch m.state {
	case sTxFrames:
		switch m.afterTx {
		case sDone:
			r := m.result
			if r == Running {
				r = OK
			}
			m.finish(r)
		case sTCF:
			m.gapThen(responseGapMs, m.sendTCF)
		case sRxPage:
			m.startPageRx()
		case sRxECM:
			m.startECMRx()
		case sCED:
			m.gapThen(responseGapMs, m.sendDIS)
		case sPRI:
			m.suspend()
		default:
			m.setState(m.afterTx)
			switch m.afterTx {
			case sWaitDCN:
				m.startTimer(t2Ms)
			default:
				m.startTimer(t4Ms)
			}
		}
	case sTCF:
		m.setState(sWaitCFR)
		m.startTimer(t4Ms)
	case sPage:
		m.gapThen(responseGapMs, m.sendPostPage)
	case sECMTx:
		m.gapThen(responseGapMs, m.sendPPS)
	}
}

// tone returns a sample of a tone at the CED level, by the state's
// count.
func (m *Machine) tone(freq float32) float32 {
	return cedRms * 1.41421 * float32(math.Sin(2*math.Pi*float64(freq)*float64(m.count)/float64(m.cfg.Rate)))
}

// txSample returns the next output sample: the transmitter, else CNG,
// CED or silence. The end of a gap starts what follows it.
func (m *Machine) txSample() float32 {
	if m.txOn {
		y := m.tx.Sample()
		if m.tx.Done {
			m.txDone()
		}
		return y
	}
	if m.hdx != nil {
		// The modem has the line: only the gaps go by.
		if m.state == sGap {
			if m.gap--; m.gap <= 0 {
				m.afterGap()
			}
		}
		return 0
	}
	c := m.count
	switch m.state {
	case sCNG:
		// 1100 Hz, 0.5 s on, 3 s off
		if m.cng && c%m.ms(3500) < m.ms(500) {
			return m.tone(1100) * 0.5
		}
	case sCED:
		if c >= m.ms(ansSilenceMs+cedMs+ansGapMs) {
			m.sendDIS()
		} else if c >= m.ms(ansSilenceMs) && c < m.ms(ansSilenceMs+cedMs) {
			return m.tone(2100)
		}
	case sGap:
		if m.gap--; m.gap <= 0 {
			m.afterGap()
		}
	}
	return 0
}

// rxSample takes an input sample to the receivers (none while we
// transmit): the ends of the TCF, a page or an ECM block, and the
// messages that came.
func (m *Machine) rxSample(x float32) {
	if m.txOn || m.state == sDone || m.v34On {
		return
	}
	// In V.8 the answerer has the modem only; the caller listens for a
	// DIS on V.21 too.
	if m.hdx != nil && !m.cfg.Sending {
		return
	}
	m.v21.Sample(x)
	if m.fastOn {
		m.fast.Sample(x)
		if m.state == sRxPage && m.fast.stage != rxSearch {
			m.pageHeard = true
		}
		gone := m.fast.Trained && m.fast.CarrierRun < -m.ms(100)
		switch {
		case m.state == sRxTCF && m.tcfTrained && !m.fast.Carrier:
			m.tcfDone()
		case m.state == sRxPage && gone:
			m.pageDone()
		case m.state == sRxPage && m.fast.Trained && m.rxPage != nil && m.t4rx.Done:
			// RTC: the rest is no page
			m.pageDone()
		case m.state == sRxPage && m.rxPage != nil && m.t4rx.LineTooLong(rates[m.rateIdx].bps):
			// a scan line of more than 13 s: disconnect
			m.rxPage = nil
			m.stopFast()
			m.sendDCN(ErrPage)
		case m.state == sRxPage && m.fast.Trained:
			// The page may take minutes: the timer only for its start.
			m.startTimer(t2Ms)
		case m.state == sRxECM && (m.ecmRCP > 0 || gone):
			// RCP: the block is over, before the receiver can take the
			// V.21 command after it for its signal.
			m.ecmBlockEnd()
		case m.state == sRxECM && m.fast.Trained:
			m.startTimer(t2Ms)
		}
	}
	// a whole message, or what came before the carrier went
	if m.msgDone || (len(m.msg) > 0 && !m.v21.Carrier && m.v21Rx.Idle()) {
		// a DIS in V.8: the answerer has no V.8
		if m.hdx != nil {
			m.hdxDrop()
		}
		m.takeMessage()
	}
}

// takeMessage hands a message that came to the answering machine's
// handling, or the calling one's.
func (m *Machine) takeMessage() {
	if len(m.msg) > 0 {
		m.rxMessage()
		if m.cfg.Sending && m.state != sDone {
			m.senderMessage()
		}
	}
	m.msg = m.msg[:0]
	m.msgDone = false
}

// v21Frame takes a frame of the V.21 HDLC receiver: into the message if
// whole octets (address, control, FCF and FCS at least) with a good
// FCS. The final bit makes the message ready.
func (m *Machine) v21Frame(d []byte, whole bool) {
	if !whole || len(d) < 5 || len(m.msg) >= maxFrames*2 {
		return
	}
	if link.FCS16(d) != link.FCS16Good || d[0] != hdlcAddr {
		m.log("t30: frame of %d bytes with a bad FCS", len(d))
		return
	}
	m.msg = append(m.msg, append([]byte(nil), d[:len(d)-2]...))
	if d[1]&hdlcFinal != 0 {
		m.msgDone = true
	}
}

// restartV21 starts a fresh V.21 receiver, with no message pending.
func (m *Machine) restartV21() {
	if !m.cfg.T38 {
		m.v21.Init(ModV21, false, m.cfg.Rate, m.v21Rx.Bit, nil)
	}
	m.v21Rx.Reset()
	m.t38.hdlc, m.t38.hdlcLost = m.t38.hdlc[:0], false
	m.msg = m.msg[:0]
	m.msgDone = false
}

// Process takes n samples of 16 bit audio in and gives n out. The
// timers go by them.
//
//   - in: the samples from the line (nil: silence).
//   - out: the samples to the line (nil: none wanted).
func (m *Machine) Process(in, out []int16) {
	n := max(len(in), len(out))
	// V.34: the modem's line first (its bits and events move the
	// machine), then the machine's timers.
	modem := m.hdx != nil && m.state != sDone && m.hdxProcess(in, out, n)
	for i := range n {
		var x, y float32
		if in != nil {
			x = float32(in[i])
		}
		if modem {
			if m.state != sDone {
				m.txSample()
				m.rxSample(x)
				m.step()
			}
			// dropped: the line is ours again
			modem = m.hdx != nil
			continue
		}
		if m.state != sDone {
			y = m.txSample()
			m.rxSample(x)
			m.step()
		}
		if out != nil {
			out[i] = dsp.Clip16(y)
		}
	}
}

// step counts a sample: the state's time, the clock and the timers.
func (m *Machine) step() {
	m.count++
	m.clock++
	if m.timer > 0 {
		if m.timer--; m.timer == 0 {
			m.onTimeout()
		}
	}
	if m.t1 > 0 {
		if m.t1--; m.t1 == 0 && m.state == sCNG {
			m.finish(ErrNoFax)
		}
	}
}

// Status returns how the call goes, or went.
func (m *Machine) Status() Status {
	s := Status{
		Result:       m.result,
		Done:         m.state == sDone,
		Sending:      m.cfg.Sending,
		Pages:        m.pages,
		Bps:          rates[m.rateIdx].bps,
		V34:          m.v34On,
		Fine:         m.fine,
		ECM:          m.ecmOn,
		MR:           m.mr && !m.mmr && !m.t85 && !m.colourCoded() && !m.bft,
		MMR:          m.mmr && !m.t85 && !m.colourCoded() && !m.bft,
		T85:          m.t85 && m.mrc == 0,
		JPEG:         m.jpeg,
		JPEGYCC:      m.jpegYCC,
		T43:          m.t43,
		MRC:          m.mrc,
		MRCMode:      m.mrcMode,
		MRCYCC:       m.mrcYCC,
		BFT:          m.bft,
		Files:        m.files,
		FilesLeftOut: m.filesLeftOut,
		Width:        m.width,
		RemoteIdent:  m.remoteID,
		Phase:        m.state.String(),
		RemoteBps:    m.remoteBps,
		RemoteSub:    m.remoteSub,
		RemoteSep:    m.remoteSep,
		RemotePwd:    m.remotePwd,
		RemoteNSF:    m.remoteNSF,
		RemoteNSC:    m.remoteNSC,
		RemoteNSS:    m.remoteNSS,
		Interrupt:    m.interrupt,
		Length:       m.length,
		Duplex:       m.duplex,
		RemoteLength: 2,
	}
	if m.jpeg != 0 {
		s.JPEGBits = m.jpegBits
	}
	if m.state == sHost {
		s.Waiting = m.waiting
	}
	if len(m.dis) > 0 {
		s.RemoteFine = getBit(m.dis, 15) != 0
		s.RemoteECM = getBit(m.dis, 27) != 0
		s.RemotePoll = getBit(m.dis, 9) != 0
		s.RemoteWidth = m.remoteWidth()
		s.RemoteLength = dcsLength(m.dis)
	}
	if m.v34On && m.hdx != nil {
		s.Bps = m.hdx.Rate()
	}
	if m.cfg.Sending {
		s.Complete = m.result == OK
	} else {
		s.Complete = m.eopAcked && (m.result == Running || m.result == OK)
	}
	return s
}

// Hangup tells that the far end hung up: the end of the call. The
// sender may hang up as soon as its DCN is out: the document is
// complete once its EOP had our MCF.
func (m *Machine) Hangup() {
	if m.state != sDone {
		if !m.cfg.Sending && m.eopAcked {
			m.finish(OK)
		} else {
			m.finish(ErrHangup)
		}
	}
}
