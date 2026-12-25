// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package link is the data link layer of the modem: what goes on
// between the characters of the DTE and the bits of the data pump.
//
// After the data pump connects, Link runs the V.42 detection phase
// (ODP and ADP, or the HDLC flags of a modem that skips it). Then it
// runs V.42 LAPM error correction over HDLC frames, with V.42bis
// compression when both modems agree on it, or plain start-stop
// characters when the other modem has no V.42.
//
// It is the Go form of link/link.cpp, hdlc.cpp and lapm.cpp of the C++
// modem, and it behaves the same on the line. MNP, V.44 and the other
// protocols of the C++ link layer come in later phases.
package link

import (
	"fmt"

	"github.com/D-Modem/dmodem-go/link/compress"
)

// Config is what the link negotiates and what it is asked for.
type Config struct {
	// EC asks for V.42 LAPM.
	EC bool
	// Detect asks for the V.42 detection phase. Without it, LAPM
	// starts at once.
	Detect bool
	// Required makes the link fail when no error correction is agreed,
	// in place of plain characters.
	Required bool
	// TxWin and RxWin are the windows k (frames); TxInfo and RxInfo
	// the information fields N401 (octets). 0 means the largest.
	TxWin, RxWin, TxInfo, RxInfo int
	// T401s is the base of T401 in seconds. 0 means 2.
	T401s int
	// UsrFeature is the remote feature upgrade of a USRobotics Courier
	// (+X2UP) once LAPM is up: UsrQuery reads the serial number and the
	// records, UsrChange also enables UsrEnable and disables UsrDisable
	// (values of record 2 in UsrSwitched). The end goes to a UsrOwner.
	UsrFeature            UsrMode
	UsrEnable, UsrDisable byte
	// FCS32 offers the 32-bit FCS (the originator) or agrees to it
	// (the answerer). After XID it tells what the link has.
	FCS32 bool
	// Comp is the V.42bis compression: bit 0 the decoder (what we
	// receive), bit 1 the encoder. After XID it tells what was agreed.
	Comp int
	// DictSize and MaxString are the V.42bis N2 and N7. 0 means the
	// largest.
	DictSize, MaxString int
	// Comp42 and Comp44 are the directions (as the bits of Comp) that
	// V.42bis and V.44 may each have (+DS and +DS44). When both are 0,
	// V.42bis has the directions of Comp and V.44 is not offered.
	// Otherwise Init sets Comp to the two together. In the XID of the
	// remote, the P0 of its V.42bis and V.44 sets.
	Comp42, Comp44 int
	// V44 tells, after XID, that V.44 (not V.42bis) is the compression
	// of the call. Init sets it when Comp44 offers V.44 with LAPM.
	V44 bool
	// V44Codewords, V44MaxString and V44History are the V.44 P1, P2
	// and P3 (Table 10/V.44) that we offer, 0 for the largest. In the
	// XID of the remote, those of its encoder (P1T, P2T, P3T). After
	// XID, those of our encoder.
	V44Codewords, V44MaxString, V44History int
	// V44CodewordsR, V44MaxStringR and V44HistoryR are 0 (the same as
	// the transmit values) in what we offer. In the XID of the remote,
	// those of its decoder (P1R, P2R, P3R). After XID, those of our
	// decoder.
	V44CodewordsR, V44MaxStringR, V44HistoryR int
	// V44Preset tells that both DCEs have the preset dictionary of
	// V.cvm (Annex E): V.44, when XID agrees on it, starts from it.
	V44Preset bool
	// Zstd offers zstd (Annex F of V.cvm) with compression and LAPM, in
	// the private set "ZST" of the XID, with the dictionary ZstdDict
	// (0: none; compress.ZstdDictID: the one of V.cvm) and a window of
	// 2^ZstdWindow (0: compress.ZstdWindowLog). After XID: zstd (not
	// V.44 or V.42bis) is the compression of the call, with the
	// dictionary and the window agreed.
	Zstd       bool
	ZstdDict   uint32
	ZstdWindow int

	// Hayes is the protocol selection of a Hayes modem (S46) that the
	// private sets of the XID offer (HayesS46LAPM, HayesS46LAPMComp; 0
	// offers no sets). AftCaps and AftOpts are the AFT capabilities and
	// escape options of the AFT set. After XID, AftCaps is the AND of
	// the two sides and AftOpts the OR. In the XID of the remote,
	// HayesRx has the sets that it sent. After XID, Adc tells that
	// Hayes ADC (not V.42bis) is the compression of the call, in the
	// two directions.
	Hayes            byte
	AftCaps, AftOpts byte
	HayesRx          HayesSets
	Adc              bool

	// MNP asks for MNP 2 to 4: the originator starts it when the
	// answerer has no V.42 (or at once with MNPFirst, or without EC);
	// the answerer takes an LR in the detection phase.
	MNP, MNPFirst bool
	// MNP5 offers MNP 5 compression in the LR. After the LRs it tells
	// whether the call has it.
	MNP5 bool
	// MNP7 offers MNP 7 compression in the LR (parameter 9 0x02). The
	// call takes MNP 7 in place of MNP 5 when both sides have it. After
	// the LRs it tells whether the call has it.
	MNP7 bool
	// MNP10 offers MNP 10 in the LR (with HDLC framing): rate shifts,
	// LMI probes and the size of the LTs. MNP10Cellular offers MNP
	// 10EC. MNP10Lowest is the lowest speed of a fallback (-Q: 0
	// neither 2400 nor 1200, 1 not 1200, 2 any). MNP10Level is the
	// start of the cellular transmit level (@M). MNP10NoT19 stops the
	// 120 s limit at 1200 bit/s (:T19). MNP10NoExt stops the extension
	// of D-Modem (parameter 0xC0: the modulations of both sides).
	// MNP10Long sends all the parameters of MNP 10 and 0x11, with no
	// limit to the LR of the initiator (some modems refuse a long LR).
	// MNP10Top is the top speed of the rate masks (0 means 33600).
	MNP10, MNP10Cellular   bool
	MNP10Lowest            int
	MNP10Level             int
	MNP10NoT19, MNP10NoExt bool
	MNP10Long              bool
	MNP10Top               int
	// MNP10Upgrade (-K1) offers MNP 10 in the XID of V.42, as a
	// Microcom modem does: when both ends offer it, the call runs MNP
	// 10 in HDLC frames from the XIDs on, in place of LAPM.
	MNP10Upgrade bool
	// MNPV42bis makes the originator offer V.42bis in its LR. The
	// answerer takes V.42bis in an LR when Comp has it.
	MNPV42bis bool
	// MNPMode is the framing of the data phase: 2 octets, 3 HDLC
	// frames (0 means 3). MNPK is k (0 means 8), MNPInfo is N401 (0
	// means 256).
	MNPMode, MNPK, MNPInfo int

	// HST offers USRobotics HST in the XID, as a Courier does: the
	// forward rates, bit 2 for 4800 bit/s up to bit 7 for 16800 bit/s.
	// 0 offers none. When both sides offer it, the link changes the
	// call to HST (Owner.HST) in place of the LAPM establishment.
	HST int

	// B2 is the link layer of a call on an ISDN B-channel: B2Modem (the
	// link of the modem, as above), B2X75, B2PPP or B2V120. Only the
	// owner of a clear channel sets it.
	B2 B2
	// Sync asks for the synchronous access mode of V.80 (+ES=6, or 8
	// for the answerer) in place of error correction, with SyncCfg.
	Sync    bool
	SyncCfg SyncConfig
	// ZDES is S102, the encryption of ZyXEL on X.75 and V.120: a sum of
	// ZDESOn, ZDESTriple, ZDESNoPKDS and ZDESRequired, 0 for none.
	// ZKey is the key of ATCK (ZDESKey), used without PKDS.
	ZDES int
	ZKey [16]byte
}

// B2 is the link layer of a call on an ISDN B-channel. The zero value
// is the link of the modem. CAPIB2 gives the B2 protocol number of CAPI
// (and +B2).
type B2 int

// The link layers of a B-channel.
const (
	B2Modem B2 = iota // the link of the modem: V.42, MNP or plain characters
	B2X75             // X.75 SLP (LAPB)
	B2PPP             // PPP in synchronous HDLC, asynchronous to the DTE
	B2V120            // V.120
)

// capiB2 holds the B2 protocol numbers of CAPI for each B2.
var capiB2 = [...]int{B2Modem: 7, B2X75: 0, B2PPP: 5, B2V120: 9}

// CAPIB2 returns the B2 protocol number of CAPI: 0 X.75, 5 PPP, 7 the
// link of the modem, 9 V.120.
func (b B2) CAPIB2() int { return capiB2[b] }

// B2FromCAPI returns the B2 for a B2 protocol number of CAPI. Numbers
// other than 0, 5 and 9 give B2Modem.
//
//   - n: the number (+B2).
func B2FromCAPI(n int) B2 {
	switch n {
	case 0:
		return B2X75
	case 5:
		return B2PPP
	case 9:
		return B2V120
	}
	return B2Modem
}

// DefaultConfig is the configuration of a modem with no AT commands:
// V.42 with detection and V.42bis both ways, else MNP with MNP 5, else
// the plain characters.
func DefaultConfig() Config {
	return Config{EC: true, Detect: true, FCS32: true, Comp: 3, MNP: true, MNP5: true, MNP7: true, MNP10Lowest: 2}
}

// Protocol is the error correction of a call.
type Protocol int

// The protocols.
const (
	None Protocol = iota // plain characters
	LAPM                 // V.42 LAPM
	MNP                  // MNP 2 to 4 (Annex A/V.42)
	HST                  // the link of USRobotics HST
	X75                  // X.75 SLP on a B-channel
	PPP                  // PPP in synchronous HDLC on a B-channel
	V120                 // V.120 on a B-channel
	V76                  // the multiplexer of V.76 (DSVD), LAPM on its data channel
)

// String returns the name of the protocol, as CONNECT shows it.
func (p Protocol) String() string {
	switch p {
	case LAPM:
		return "LAPM"
	case MNP:
		return "MNP"
	case HST:
		return "HST"
	case X75:
		return "X.75"
	case PPP:
		return "PPP"
	case V120:
		return "V.120"
	case V76:
		return "V.76"
	}
	return "NONE"
}

// Status is a change of the link for the owner.
type Status int

// The changes.
const (
	Detected Status = iota // the detection phase is over (Protocol tells the result)
	Up                     // data can flow: LAPM, MNP or X.75 is connected, or plain characters
	Released               // LAPM, MNP or X.75 is disconnected
	Error                  // the decoder failed
)

// String returns the name of the change.
func (s Status) String() string {
	return [...]string{"Detected", "Up", "Released", "Error"}[s]
}

// Stats are the counts of a call.
type Stats struct {
	TxChars, RxChars   uint32 // the characters of the DTE in each direction
	TxFrames, TxAgain  uint32 // the frames sent, and the I frames sent again
	RxFrames, RxErrors uint32 // the frames received good, and with a bad FCS
	Timeouts, Naks     uint32 // T401 ran out; the remote asked for frames again
	RxLost             uint32 // received plain characters that the DTE did not take
	// Failed tells that the link released the call itself: the remote
	// did not answer our polls (N400).
	Failed bool
}

// Owner is the modem core: it gives and takes the characters of the
// DTE and hears the changes of the link.
type Owner interface {
	// ReadChars fills buf with the characters of the DTE to send and
	// returns their number, 0 if none.
	ReadChars(buf []byte) int
	// WriteChars gives received characters to the DTE and returns the
	// number that it took.
	WriteChars(buf []byte) int
	// Status tells a change of the link.
	Status(s Status)
	// TxRate returns the transmit rate of the pump in bit/s, 0 if not
	// known. The bit timers use it.
	TxRate() int
	// TxBuffered returns the number of characters of the DTE that wait
	// to be sent.
	TxBuffered() int
	// HST tells that both sides offered HST in the XID and the
	// negotiation is done: the call changes to the HST pump, which
	// starts its forward channel at bps bit/s. Its connection starts
	// the link of HST.
	HST(bps int)
	// HSTTurn tells that the link of HST turns the channels around:
	// the pump follows.
	HSTTurn()
}

// mode is what the link does now.
type mode int

const (
	modeIdle mode = iota
	modeDetect
	modeLapm
	modeAsync
	modeMnp
	modeHst
	modeX75 // X.75 or V.120
	modePpp
	modeSync // the synchronous access mode of V.80
)

// timerFn is what the bit timer does when it runs out.
type timerFn int

const (
	timerNone        timerFn = iota
	timerDetectBegin         // the ODPs of the originator
	timerDetectEnd           // the end of the detection phase
	timerT401                // T401 of LAPM
	timerNegotiate           // the XID of the originator
	timerHst                 // the timer of the HST link
	timerT1                  // T1 of X.75 and V.120
	timerMux                 // the flags of the initiator of V.76
)

// Link is the data link layer of one modem. The data pump calls
// GetBits and PutBits; the modem core is the Owner.
type Link struct {
	owner     Owner
	caller    bool
	online    bool
	stats     Stats
	cfg       Config // what was asked for, then what XID agreed
	asked     Config // what was asked for
	mode      mode
	proto     Protocol
	phaseV42  bool
	mnpTried  bool
	detectFar bool
	hstBps    int  // the rate of HST that XID chose, 0 for none
	hstResume bool // the next Start starts the link of HST
	timer     int  // the bits before the bit timer runs out, 0 if it does not run
	timerWhat timerFn

	// pushPending tells that LAPM or MNP keeps characters that the
	// DTE did not take.
	pushPending bool

	det   detector
	hdlc  Hdlc
	async asyncFramer
	lapm  lapm
	mux   mux
	mnp   mnp
	mnpA  mnpAsync
	hst   hstLink
	lapb  lapb
	ppp   pppSync
	sync  syncAccess
	usr   usrFeature
	// uiTap, when not nil, takes the UI frames of the data phase in
	// place of the remote feature upgrade (the tests use it for the
	// side of the Courier).
	uiTap func(info []byte)
	enc   compress.V42bis
	dec   compress.V42bis
	enc44 compress.V44
	dec44 compress.V44
	encz  compress.Zstd
	decz  compress.Zstd
	enc5  compress.MNP5
	dec5  compress.MNP5
	enc7  compress.MNP7
	dec7  compress.MNP7
	encA  compress.HayesAdc
	decA  compress.HayesAdc

	// decOut holds decoded characters that the DTE has not taken yet.
	decOut           [256]byte
	decHead, decLeft int
	one              [1]byte

	// Log, when not nil, gets the debug lines of the link.
	Log func(format string, args ...any)
}

// Init prepares a call: the configuration, the V.42bis coders at the
// largest sizes that XID can agree on, the LAPM frames.
//
//   - owner: the modem core.
//   - caller: we are the originator.
//   - cfg: what the link is asked for.
func (l *Link) Init(owner Owner, caller bool, cfg Config) error {
	if cfg.DictSize == 0 {
		cfg.DictSize = compress.V42bisMaxCodewords
	}
	if cfg.MaxString == 0 {
		cfg.MaxString = compress.V42bisMaxString
	}
	if cfg.T401s == 0 {
		cfg.T401s = 2
	}
	cfg.V44Codewords = orDefault(cfg.V44Codewords, compress.V44MaxCodewords)
	cfg.V44MaxString = orDefault(cfg.V44MaxString, compress.V44MaxString)
	cfg.V44History = orDefault(cfg.V44History, compress.V44MaxHistory)
	cfg.V44CodewordsR, cfg.V44MaxStringR, cfg.V44HistoryR = 0, 0, 0
	cfg.ZstdWindow = orDefault(cfg.ZstdWindow, compress.ZstdWindowLog)
	if cfg.Comp42|cfg.Comp44 == 0 {
		cfg.Comp42 = cfg.Comp
	}
	cfg.Comp = cfg.Comp42 | cfg.Comp44
	// V.44 and zstd only with LAPM: an MNP link has V.42bis alone.
	cfg.V44 = cfg.EC && cfg.Comp44 != 0
	cfg.Zstd = cfg.Zstd && cfg.EC && cfg.Comp != 0
	l.owner = owner
	l.caller = caller
	l.cfg, l.asked = cfg, cfg
	l.stats = Stats{}
	l.online = false
	l.mode = modeIdle
	l.proto = None
	l.mnpTried = false
	l.hstBps, l.hstResume = 0, false
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.decHead, l.decLeft = 0, 0
	l.usr.init(l, cfg.UsrFeature, cfg.UsrEnable, cfg.UsrDisable)
	l.enc.Exit()
	l.dec.Exit()
	l.enc44.Exit()
	l.dec44.Exit()
	l.encz.Exit()
	l.decz.Exit()
	if (cfg.EC || cfg.MNP) && cfg.Comp != 0 {
		if !l.enc.Init(cfg.DictSize, cfg.MaxString) || !l.dec.Init(cfg.DictSize, cfg.MaxString) {
			l.enc.Exit()
			return fmt.Errorf("link: V.42bis %d/%d out of range", cfg.DictSize, cfg.MaxString)
		}
		n2, n7, n8 := cfg.V44Codewords, cfg.V44MaxString, cfg.V44History
		if cfg.V44 && (!l.enc44.Init(n2, n7, n8) || !l.dec44.Init(n2, n7, n8)) {
			l.enc.Exit()
			l.dec.Exit()
			l.enc44.Exit()
			return fmt.Errorf("link: V.44 %d/%d/%d out of range", n2, n7, n8)
		}
	} else {
		l.cfg.V44, l.asked.V44 = false, false
		l.cfg.Zstd, l.asked.Zstd = false, false
	}
	if cfg.EC {
		l.lapm.init(l, cfg.TxWin, cfg.RxWin, cfg.TxInfo, cfg.RxInfo)
	}
	if cfg.MNP {
		l.mnp.init(l, cfg)
	}
	if cfg.B2 == B2X75 || cfg.B2 == B2V120 {
		l.lapb.init(l, cfg.B2 == B2V120)
	}
	return nil
}

// logf writes one debug line.
func (l *Link) logf(format string, args ...any) {
	if l.Log != nil {
		l.Log(format, args...)
	}
}

// status gives a change of the link to the owner. When LAPM comes up,
// the remote feature upgrade begins, if asked for.
func (l *Link) status(s Status) {
	l.owner.Status(s)
	if s == Up && l.mode == modeLapm && l.proto != V76 {
		l.usr.start()
	}
}

// uiRx takes the information field of a UI frame in the data phase
// that is not a break.
func (l *Link) uiRx(info []byte) {
	if l.uiTap != nil {
		l.uiTap(info)
		return
	}
	l.usr.rx(info)
}

// UsrStart begins the remote feature upgrade now, in a call with LAPM
// up. It tells whether the exchange began: not in UsrOff, without
// LAPM, or while an exchange goes on.
//
//   - mode: what the host does.
//   - enable, disable: the features to enable and to disable
//     (UsrSwitched).
func (l *Link) UsrStart(mode UsrMode, enable, disable byte) bool {
	if mode == UsrOff || l.mode != modeLapm || l.proto == V76 || l.lapm.state != lapmData || l.usr.running() {
		return false
	}
	l.usr.init(l, mode, enable, disable)
	l.usr.start()
	return l.usr.running()
}

// Start is the connection of the data pump.
//
//   - on: error correction is possible.
//   - detect: run the detection phase (else LAPM starts at once). An
//     answerer without V.42 also runs it, as the LR of MNP comes in it.
//   - far: the two directions of the pump can start far apart (after
//     V.8); the originator waits three times T400 for ADPs.
func (l *Link) Start(on, detect, far bool) {
	l.mnpTried = false
	l.detectFar = far
	l.phaseV42 = false
	l.proto = None
	switch {
	case l.asked.B2 != B2Modem:
		l.startB2()
	case l.asked.Sync:
		l.startSync()
	case !on || (!l.asked.EC && !l.asked.MNP):
		l.noEC()
	case l.hstResume && l.asked.EC:
		l.hstResume = false
		l.startHST()
	case l.caller && l.asked.MNP && (l.asked.MNPFirst || !l.asked.EC):
		l.startMNP(true, nil)
	case detect || !l.asked.EC:
		l.cfg.EC = l.asked.EC
		l.mode = modeDetect
		l.det.start(l)
	default:
		l.detected(true, true)
	}
}

// detected ends the detection phase (or replaces it): Detected, then
// LAPM when ec and asked for; else the MNP of the originator (when
// asked for, mnp is set and it was not tried yet: the fallback of LAPM
// comes here too); else plain characters.
//
//   - ec: V.42 at the other end.
//   - mnp: the answerer did not refuse error correction.
func (l *Link) detected(ec, mnp bool) {
	if ec && l.asked.EC {
		l.phaseV42 = l.mode == modeDetect
		l.cfg.EC = true
		l.proto = LAPM
		l.status(Detected)
		l.mode = modeLapm
		l.hdlc.start(l)
		l.lapm.start()
		return
	}
	l.cfg.EC = false
	if l.caller && l.asked.MNP && mnp && !l.mnpTried {
		l.startMNP(true, nil)
		return
	}
	l.noEC()
}

// startMNP starts MNP as initiator or responder: Detected, the octet
// framing, and HDLC frames for a data phase in framing mode 3.
//
//   - initiator: we send the first LR.
//   - rx: the bits after the SYN DLE STX that the detection phase saw
//     (nil for none).
func (l *Link) startMNP(initiator bool, rx *bitQueue) {
	l.toMNP()
	l.status(Detected)
	if initiator {
		l.logf("mnp: initiator.")
	} else {
		l.logf("mnp: responder.")
	}
	l.hdlc.start(l)
	l.hdlc.setFramer(&l.mnp, true)
	l.mnpA.start(l, &l.mnp)
	l.mnp.start(initiator)
	if rx != nil {
		l.mnpA.startInFrame(*rx)
	}
}

// toMNP makes MNP the protocol of the link: no LAPM, no compression
// until the LRs agree on it, no timer.
func (l *Link) toMNP() {
	l.mnpTried = true
	l.cfg.EC = false
	l.cfg.MNP5, l.cfg.MNP7 = false, false
	l.cfg.Comp = 0
	l.cfg.V44, l.cfg.Zstd = false, false
	l.enc5.Init()
	l.dec5.Init()
	l.enc7.Init()
	l.dec7.Init()
	l.proto = MNP
	l.mode = modeMnp
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
}

// mnpUpgrade changes the link to MNP 10 after the XIDs of V.42 agreed
// on it (-K1): MNP in HDLC frames from now on, with the FCS-16, and the
// XIDs in the place of the LRs (mnp.upgradeStart).
//
//   - initiator: this end sent the XID command.
func (l *Link) mnpUpgrade(initiator bool) {
	l.toMNP()
	side := "responder"
	if initiator {
		side = "initiator"
	}
	l.logf("mnp: upgraded from V.42 (%s).", side)
	l.hdlc.setTxFCS32(false)
	l.hdlc.setRxFCS(rxFCS16)
	l.hdlc.setFramer(&l.mnp, true)
	l.mnpA.start(l, &l.mnp)
	l.mnp.upgradeStart(initiator)
}

// MNP10ShiftDone tells that the change of the pumps for a rate shift
// of MNP 10 is over. The framers start again: a frame that the change
// cut is lost, and the LTs go again as after any loss.
//
//   - ok: the pumps are connected again.
func (l *Link) MNP10ShiftDone(ok bool) {
	if l.mode != modeMnp {
		return
	}
	l.hdlc.start(l)
	l.hdlc.setFramer(&l.mnp, true)
	l.mnpA.start(l, &l.mnp)
	l.mnp.shiftDone(ok)
}

// MNP10 tells whether the call runs MNP 10.
func (l *Link) MNP10() bool { return l.mode == modeMnp && l.mnp.m10 }

// MNP10Shifting tells whether a rate shift of MNP 10 waits for the
// pumps.
func (l *Link) MNP10Shifting() bool { return l.mode == modeMnp && l.mnp.m10Pumping() }

// startHST starts the link of HST, after the change from V.22bis to the
// HST pump: Detected, then its frames. HST has no compression (a
// Courier offers none in its XID).
func (l *Link) startHST() {
	l.cfg.EC = true
	l.cfg.Comp = 0
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.proto = HST
	l.status(Detected)
	l.mode = modeHst
	l.hst.init(l)
	l.hdlc.start(l)
	l.hst.start()
}

// startB2 starts the own link layer of a B-channel (Config.B2) in
// place of that of the modem: Detected, then the link set-up of X.75
// or V.120 (Up when it is done), or the frames of PPP (Up at once).
func (l *Link) startB2() {
	l.cfg.EC = false
	l.cfg.Comp = 0
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	switch l.asked.B2 {
	case B2X75:
		l.proto = X75
	case B2V120:
		l.proto = V120
	default:
		l.proto = PPP
	}
	l.status(Detected)
	l.hdlc.start(l)
	end := "called end"
	if l.caller {
		end = "calling end"
	}
	if l.proto != PPP {
		l.mode = modeX75
		l.logf("%s: %s.", l.lapb.tag, end)
		l.lapb.start()
		return
	}
	l.mode = modePpp
	l.logf("ppp: synchronous HDLC.")
	l.ppp.start(l)
	l.status(Up)
}

// hstSwitch is the end of the LAPM negotiation when both sides offered
// HST: the owner changes to the HST pump, and the flags of the link go
// on until then. The next Start starts the link of HST.
func (l *Link) hstSwitch() {
	l.timer, l.timerWhat = 0, timerNone
	l.hstResume = true
	l.owner.HST(l.hstBps)
}

// mnpAgreed sets the compression that the LRs agreed: MNP 5, MNP 7, or
// V.42bis with the N2 and N7 of the LRs (no compression if the coders
// cannot take them).
//
//   - mnp5: MNP 5 agreed.
//   - mnp7: MNP 7 agreed.
//   - comp: the V.42bis directions (Config.Comp), 0 for none.
//   - n2, n7: the V.42bis parameters.
func (l *Link) mnpAgreed(mnp5, mnp7 bool, comp, n2, n7 int) {
	l.cfg.MNP5, l.cfg.MNP7 = mnp5, mnp7
	l.cfg.Comp = 0
	if comp == 0 {
		return
	}
	if !l.enc.Config(n2, n7) || !l.dec.Config(n2, n7) {
		l.logf("err: v42bis: setup failed (%d/%d).", n2, n7)
		return
	}
	l.cfg.Comp, l.cfg.DictSize, l.cfg.MaxString = comp, n2, n7
}

// startSync starts the synchronous access mode of V.80 in place of
// error correction: Detected, then the mode, and Up at once.
func (l *Link) startSync() {
	l.cfg.EC = false
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.status(Detected)
	l.mode = modeSync
	l.sync.start(l, l.asked.SyncCfg)
	l.status(Up)
}

// Sync tells that the call is in the synchronous access mode of V.80.
func (l *Link) Sync() bool { return l.mode == modeSync }

// SyncMode returns the sub-mode of the synchronous access mode: 0 when
// the call is not in it, 1 transparent, 2 framed.
func (l *Link) SyncMode() int {
	switch {
	case !l.Sync():
		return 0
	case l.sync.framed:
		return 2
	}
	return 1
}

// SyncIndicate sends the indication <EM><code> and its parameter
// octets to the DTE in the synchronous access mode, and nothing in the
// other modes.
//
//   - code: the code (V80EOT, for example).
//   - par: up to two parameter octets.
func (l *Link) SyncIndicate(code byte, par ...byte) {
	if l.mode != modeSync {
		return
	}
	l.sync.indicate(code, par...)
	l.sync.flush()
}

// noEC starts a call with no error correction: Detected, then plain
// characters and Up, or (Required) the link fails.
func (l *Link) noEC() {
	l.cfg.EC = false
	l.proto = None
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.status(Detected)
	if l.asked.Required {
		l.logf("no error correction: the link fails.")
		l.mode = modeIdle
		l.status(Released)
		return
	}
	l.mode = modeAsync
	l.async.start(l)
	l.status(Up)
}

// endDetect stops a detection phase that has no result, so that its
// timer cannot report the link up after the hang-up.
func (l *Link) endDetect() {
	if l.mode != modeDetect {
		return
	}
	l.timer, l.timerWhat = 0, timerNone
	l.mode = modeIdle
}

// Stop tells that the data pump is gone: marks out, bits in dropped.
func (l *Link) Stop() {
	l.endDetect()
	if l.mode == modeMnp {
		l.mnp.exit()
	}
	if l.proto == V76 {
		l.mux.end()
	}
	l.mode = modeIdle
}

// StartV76 starts the multiplexer of V.76 when the data pump connected
// after V.8 bis chose DSVD: Detected, then the multiplexer on HDLC.
// The data channel is LAPM without compression, whatever Config asked
// for, and Up tells that it is open.
//
//   - initiator: we are the initiator of V.76 (the station that V.8
//     bis chose).
func (l *Link) StartV76(initiator bool) {
	l.mnpTried = false
	l.phaseV42 = false
	l.cfg.EC = true
	l.cfg.Comp = 0
	l.timer, l.timerWhat = 0, timerNone
	l.pushPending = false
	l.proto = V76
	l.status(Detected)
	l.mode = modeLapm
	l.lapm.init(l, l.asked.TxWin, l.asked.RxWin, l.asked.TxInfo, l.asked.RxInfo)
	l.mux.init(l, &l.lapm)
	l.hdlc.start(l)
	l.mux.start(initiator)
}

// CloseVoice closes the voice channel of DSVD while the data channel
// goes on: its DISC with CloseLogicalChannel, and the owner hears. It
// does nothing when no voice channel is open or opening.
func (l *Link) CloseVoice() {
	if l.mode == modeLapm && l.proto == V76 {
		l.mux.closeVoice()
	}
}

// Disconnect is our hang-up: LAPM, X.75 and V.120 send DISC, MNP sends
// LD. In the other modes it does nothing.
func (l *Link) Disconnect() {
	l.endDetect()
	switch l.mode {
	case modeLapm:
		l.timer = 0
		l.pushPending = false
		if l.proto == V76 {
			l.mux.disconnect()
		} else {
			l.lapm.disconnect()
		}
	case modeMnp:
		l.pushPending = false
		l.mnp.disconnect()
	case modeHst:
		l.pushPending = false
		l.hst.disconnect()
	case modeX75:
		l.pushPending = false
		l.lapb.disconnect()
	}
}

// SetB2 changes the link layer of a B-channel (Config.B2) before Start:
// asynchronous V.110 uses the link of the modem whatever B2 asks for.
//
//   - b: the link layer.
func (l *Link) SetB2(b B2) {
	l.asked.B2, l.cfg.B2 = b, b
	if b == B2X75 || b == B2V120 {
		l.lapb.init(l, b == B2V120)
	}
}

// SetOnline sets whether characters flow: only while the DTE is in data
// mode.
func (l *Link) SetOnline(on bool) { l.online = on }

// Online tells whether characters flow.
func (l *Link) Online() bool { return l.online }

// Config returns what was asked for, then what XID agreed.
func (l *Link) Config() Config { return l.cfg }

// InfoSizes returns the information fields that the configuration asks
// for: LAPM's N401 that we send and MNP's N401, the largest for 0.
func (c Config) InfoSizes() (lapm, mnp int) {
	return clampDefault(c.TxInfo, lapmMaxInfo), clampDefault(c.MNPInfo, mnpMaxInfo)
}

// Protocol returns the error correction of the call.
func (l *Link) Protocol() Protocol { return l.proto }

// Compression returns the name of the compression, as CONNECT shows it.
func (l *Link) Compression() string {
	switch {
	case l.proto == None:
	case l.cfg.Comp != 0 && l.cfg.Adc:
		return "ADC"
	case l.cfg.Comp != 0 && l.cfg.Zstd:
		return "ZSTD"
	case l.cfg.Comp != 0 && l.cfg.V44:
		return "V44"
	case l.cfg.Comp != 0:
		return "V42bis"
	case l.proto == MNP && l.cfg.MNP7:
		return "MNP7"
	case l.proto == MNP && l.cfg.MNP5:
		return "MNP5"
	}
	return "NONE"
}

// Stats returns the counts of the call so far.
func (l *Link) Stats() Stats { return l.stats }

// TxPending tells that LAPM or MNP has frames not sent yet or not
// acknowledged.
func (l *Link) TxPending() bool {
	switch l.mode {
	case modeLapm:
		return l.lapm.txPending()
	case modeMnp:
		return l.mnp.txPending()
	case modeHst:
		return l.hst.txPending()
	case modeX75:
		return l.lapb.txPending()
	}
	return false
}

// setTimer sets the bit timer: what runs when bits more bits went out
// (0: none).
func (l *Link) setTimer(bits int, what timerFn) { l.timer, l.timerWhat = bits, what }

// GetBits fills buf with the bits to send, one bit in each byte: from
// the framer of the mode, marks when idle. The bit timer counts them.
func (l *Link) GetBits(buf []byte) {
	n := len(buf)
	var done int
	switch l.mode {
	case modeDetect:
		done = getBits(&l.det, &l.det.bitFramer, buf)
	case modeLapm, modeHst, modeX75, modePpp:
		done = getBits(&l.hdlc, &l.hdlc.bitFramer, buf)
		if l.proto == V76 {
			l.mux.clock(n)
		}
	case modeAsync:
		done = getBits(&l.async, &l.async.bitFramer, buf)
	case modeSync:
		done = getBits(&l.sync, &l.sync.bitFramer, buf)
		l.sync.clock(n)
		l.sync.flush()
	case modeMnp:
		if l.mnp.bitTx {
			done = getBits(&l.hdlc, &l.hdlc.bitFramer, buf)
		} else {
			done = getBits(&l.mnpA, &l.mnpA.bitFramer, buf)
		}
	}
	for i := done; i < n; i++ {
		buf[i] = 1
	}
	if l.mode == modeMnp {
		l.mnp.clock(n)
	}
	// (the timers of the remote feature upgrade too)
	if l.mode == modeLapm && l.usr.running() {
		l.usr.clock(n)
	}
	if l.timer != 0 {
		if l.timer -= n; l.timer <= 0 {
			l.timer = 0
			l.runTimer()
		}
	}
	// The decoder's output that the DTE did not take when the last
	// frame came: to it again, as no frame may come after it.
	if l.decLeft != 0 && l.online {
		l.compFlushOutput()
	}
	if l.pushPending {
		switch l.mode {
		case modeLapm:
			l.lapm.pushRest()
		case modeMnp:
			l.mnp.pushRest()
		case modeHst:
			l.hst.pushRest()
		case modeX75:
			l.lapb.pushRest()
		case modePpp:
			l.ppp.pushRest()
		}
	}
}

// runTimer runs what the bit timer was set for.
func (l *Link) runTimer() {
	switch l.timerWhat {
	case timerDetectBegin:
		l.det.begin()
	case timerDetectEnd:
		l.det.finish()
	case timerT401:
		l.lapm.t401Timeout()
	case timerNegotiate:
		l.lapm.negotiate()
	case timerHst:
		l.hst.timeout()
	case timerT1:
		l.lapb.t1Timeout()
	case timerMux:
		l.mux.opening()
	}
}

// PutBits takes the received bits, one bit in each byte, to the framer
// of the mode (dropped when idle). The detection phase takes one bit at
// a time, so that the rest goes to the next mode when it ends.
func (l *Link) PutBits(buf []byte) {
	switch l.mode {
	case modeDetect:
		for i := range buf {
			putBits(&l.det, &l.det.bitFramer, buf[i:i+1])
			if l.mode != modeDetect {
				l.PutBits(buf[i+1:])
				return
			}
		}
	case modeLapm, modeHst, modeX75, modePpp:
		putBits(&l.hdlc, &l.hdlc.bitFramer, buf)
	case modeAsync:
		putBits(&l.async, &l.async.bitFramer, buf)
	case modeSync:
		putBits(&l.sync, &l.sync.bitFramer, buf)
		l.sync.flush()
	case modeMnp:
		// The octets, and the HDLC frames too once the LRs agreed on
		// them.
		putBits(&l.mnpA, &l.mnpA.bitFramer, buf)
		if l.mode == modeMnp && l.mnp.bitRx() {
			putBits(&l.hdlc, &l.hdlc.bitFramer, buf)
		}
	}
}

// updateConfig takes what the XID of the remote asks for (its V.42bis
// part, already from our side) and decides the compression. With a
// Hayes modem (both sent the HMP set), no compression without its
// compression flag, and Hayes ADC when no other compression is agreed.
// It returns false on a procedural error (a parameter less than its
// minimum): the connection stops.
func (l *Link) updateConfig(remote Config) bool {
	l.hstChoose(remote.HST)
	l.cfg.Adc = false
	var hayes HayesAgreed
	if l.asked.Hayes != 0 {
		hayes = HayesAgree(hayesOffer(&l.asked), remote.HayesRx)
	}
	if hayes.Hayes {
		l.cfg.AftCaps, l.cfg.AftOpts = hayes.AftCaps, hayes.AftOpts
		none := ""
		if !hayes.Comp {
			none = ", no compression"
		}
		l.logf("hayes: HMP %02x, AFT %02x/%02x%s", hayes.HMP, hayes.AftCaps, hayes.AftOpts, none)
		if !hayes.Comp {
			l.cfg.Comp, l.cfg.V44, l.cfg.Zstd = 0, false, false
			return true
		}
	}
	if !l.compAgree(remote) {
		return false
	}
	// A Hayes modem: ADC when V.42bis is not agreed (FA 6.8.1), a new
	// model each way.
	if hayes.Hayes && HayesSelect(hayes, l.cfg.Comp != 0) == HayesAdc {
		l.encA.Init()
		l.decA.Init()
		l.cfg.Comp, l.cfg.Adc = 3, true
		l.logf("hayes: ADC both ways")
	}
	return true
}

// compAgree decides the compression from the XID of the remote: the
// directions that both want, the smaller N2 and N7 of the two modems
// (5.1/V.42bis). It returns false on a procedural error.
//
// Parameters:
//   - remote: what the XID of the remote asks for.
func (l *Link) compAgree(remote Config) bool {
	// zstd first, then V.44, then V.42bis.
	if dir := remote.Comp & l.cfg.Comp; dir != 0 && l.cfg.Zstd && remote.Zstd && l.startZstd(dir, remote) {
		return true
	}
	l.cfg.Zstd = false
	// V.44, then V.42bis, each in the directions that both
	// sides offer for it (the P0 of its own set).
	dir44 := remote.Comp44 & l.cfg.Comp & l.cfg.Comp44
	dir42 := remote.Comp42 & l.cfg.Comp & l.cfg.Comp42
	l.cfg.Comp = 0
	if dir44 != 0 && l.cfg.V44 && l.enc44.Ready() {
		ok, agreed := l.v44Agree(dir44, remote)
		if !ok || agreed {
			return ok
		}
	}
	l.cfg.V44 = false
	if dir42 == 0 {
		return true
	}
	if remote.DictSize < compress.V42bisMinCodewords || remote.MaxString < compress.V42bisMinString {
		l.logf("err: v42bis: P1 %d, P2 %d: out of range", remote.DictSize, remote.MaxString)
		return false
	}
	n2 := min(l.cfg.DictSize, remote.DictSize)
	n7 := min(l.cfg.MaxString, remote.MaxString)
	if l.enc.Config(n2, n7) && l.dec.Config(n2, n7) {
		l.cfg.Comp = dir42
		l.cfg.DictSize = n2
		l.cfg.MaxString = n7
		l.logf("v42bis: directions %d, N2 %d, N7 %d", dir42, n2, n7)
	} else {
		l.logf("err: v42bis: setup failed (%d/%d).", n2, n7)
	}
	return true
}

// v44Agree sets the V.44 coders from the XID of the remote (7.4/V.44).
// Our encoder takes the smaller of our transmit values and the receive
// values of the remote; our decoder the smaller of our receive values
// and the transmit values of the remote. It returns ok false when a
// value of the remote is out of range (an XID error), and agreed true
// when the call has V.44.
//
//   - dir: the directions that both sides offer for V.44.
//   - remote: the XID of the remote.
func (l *Link) v44Agree(dir int, remote Config) (ok, agreed bool) {
	if remote.V44Codewords < compress.V44MinCodewords || remote.V44CodewordsR < compress.V44MinCodewords ||
		remote.V44MaxString < compress.V44MinString || remote.V44MaxStringR < compress.V44MinString ||
		remote.V44History < compress.V44MinHistory || remote.V44HistoryR < compress.V44MinHistory {
		l.logf("err: v44: P1 %d/%d, P2 %d/%d, P3 %d/%d: out of range",
			remote.V44Codewords, remote.V44CodewordsR, remote.V44MaxString,
			remote.V44MaxStringR, remote.V44History, remote.V44HistoryR)
		return false, false
	}
	c := &l.cfg
	n2 := min(c.V44Codewords, remote.V44CodewordsR)
	n7 := min(c.V44MaxString, remote.V44MaxStringR)
	n8 := min(c.V44History, remote.V44HistoryR)
	r2 := min(orDefault(c.V44CodewordsR, c.V44Codewords), remote.V44Codewords)
	r7 := min(orDefault(c.V44MaxStringR, c.V44MaxString), remote.V44MaxString)
	r8 := min(orDefault(c.V44HistoryR, c.V44History), remote.V44History)
	if !l.enc44.Config(n2, n7, n8) || !l.dec44.Config(r2, r7, r8) {
		l.logf("err: v44: setup failed (%d/%d/%d, %d/%d/%d).", n2, n7, n8, r2, r7, r8)
		return true, false
	}
	c.Comp = dir
	c.V44Codewords, c.V44MaxString, c.V44History = n2, n7, n8
	c.V44CodewordsR, c.V44MaxStringR, c.V44HistoryR = r2, r7, r8
	l.logf("v44: %d codewords, strings of %d, history %d (encoder); %d, %d, %d (decoder)",
		n2, n7, n8, r2, r7, r8)
	// The preset dictionary of V.cvm, the same both ways.
	if c.V44Preset {
		p := compress.V44Preset()
		if a, b := l.enc44.Prime(p), l.dec44.Prime(p); a == b && a > 0 {
			l.logf("v44: preset dictionary %d, %d of its %d characters", compress.V44PresetVersion, a, len(p))
		} else {
			// (Both ends alike: then neither.)
			l.enc44.Config(n2, n7, n8)
			l.dec44.Config(r2, r7, r8)
			l.logf("err: v44: preset dictionary not taken (%d/%d)", a, b)
		}
	}
	return true, true
}

// startZstd sets the zstd coders from the XID of the remote: the
// smaller window, and the dictionary of V.cvm when both name it. It
// returns false when the coders cannot start.
//
//   - dir: the directions that both sides offer.
//   - remote: the XID of the remote.
func (l *Link) startZstd(dir int, remote Config) bool {
	wl := min(l.cfg.ZstdWindow, remote.ZstdWindow)
	var id uint32
	var d []byte
	if remote.ZstdDict == l.cfg.ZstdDict && l.cfg.ZstdDict == compress.ZstdDictID {
		id, d = compress.ZstdDictID, compress.ZstdDict()
	}
	if !l.encz.Init(wl, d, compress.ZstdBlock) || !l.decz.Init(wl, d, compress.ZstdBlock) {
		l.encz.Exit()
		l.decz.Exit()
		l.logf("err: zstd: setup failed (window %d).", wl)
		return false
	}
	l.cfg.Comp, l.cfg.V44 = dir, false
	l.cfg.ZstdWindow, l.cfg.ZstdDict = wl, id
	if d != nil {
		l.logf("zstd: window %d, dictionary %08x (%d octets)", 1<<wl, id, len(d))
	} else {
		l.logf("zstd: window %d, no dictionary", 1<<wl)
	}
	return true
}

// SetV44Preset tells, before XID (V.cvm), that both DCEs have the
// preset dictionary of V.44.
func (l *Link) SetV44Preset(on bool) {
	l.cfg.V44Preset, l.asked.V44Preset = on, on
}

// SetZstd keeps the offer of zstd, before XID (V.cvm), only when both
// DCEs indicated it, and its dictionary only when both have the
// preset.
//
//   - on: both DCEs indicated zstd.
//   - dict: both DCEs have the preset dictionary.
func (l *Link) SetZstd(on, dict bool) {
	l.cfg.Zstd = l.asked.Zstd && on
	l.asked.Zstd = l.cfg.Zstd
	if !dict {
		l.cfg.ZstdDict, l.asked.ZstdDict = 0, 0
	}
}

// orDefault returns v, or def when v is 0 (not given).
func orDefault(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// hstOrder is the order in which a Courier chooses the start rate of
// HST from those that both sides offer: 9600, 7200, 4800, 12000, 14400
// and 16800 bit/s (the bits of Config.HST).
var hstOrder = [...]struct{ bit, bps int }{
	{4, 9600}, {3, 7200}, {2, 4800}, {5, 12000}, {6, 14400}, {7, 16800},
}

// hstChoose sets the start rate of HST from the offer of the remote and
// ours (0 when there is no rate in both).
//
//   - remote: the HST rates in the XID of the remote (Config.HST).
func (l *Link) hstChoose(remote int) {
	both := remote & l.asked.HST
	l.hstBps = 0
	for _, o := range hstOrder {
		if both&(1<<o.bit) != 0 {
			l.hstBps = o.bps
			break
		}
	}
	if l.hstBps != 0 {
		l.logf("hst: offered both ways, %d bit/s to start", l.hstBps)
	}
}

// compRestart is C-INIT in the call (LAPM up again, a destructive
// break): the compression starts again, its output not taken yet
// discarded.
func (l *Link) compRestart() {
	// zstd goes on: its frame does not end. ADC has no C-INIT.
	if l.cfg.Comp == 0 || l.cfg.Zstd || l.cfg.Adc {
		return
	}
	if l.cfg.V44 {
		l.enc44.CInit()
		l.dec44.CInit()
	} else {
		l.enc.CInit()
		l.dec.CInit()
	}
	l.decHead, l.decLeft = 0, 0
	l.logf("ec: the compression starts again (C-INIT).")
}

// txCoder returns the encoder of the call, nil when we do not compress.
func (l *Link) txCoder() compress.Coder {
	switch {
	case l.proto == MNP && l.cfg.MNP7:
		return &l.enc7
	case l.proto == MNP && l.cfg.MNP5:
		return &l.enc5
	case l.proto == None || l.cfg.Comp&2 == 0:
	case l.cfg.Adc:
		return &l.encA
	case l.cfg.Zstd:
		if l.encz.Ready() {
			return &l.encz
		}
	case l.cfg.V44 && l.enc44.Ready():
		return &l.enc44
	case !l.cfg.V44 && l.enc.Ready():
		return &l.enc
	}
	return nil
}

// rxCoder returns the decoder of the call, nil when the remote does not
// compress.
func (l *Link) rxCoder() compress.Coder {
	switch {
	case l.proto == MNP && l.cfg.MNP7:
		return &l.dec7
	case l.proto == MNP && l.cfg.MNP5:
		return &l.dec5
	case l.proto == None || l.cfg.Comp&1 == 0:
	case l.cfg.Adc:
		return &l.decA
	case l.cfg.Zstd:
		if l.decz.Ready() {
			return &l.decz
		}
	case l.cfg.V44 && l.dec44.Ready():
		return &l.dec44
	case !l.cfg.V44 && l.dec.Ready():
		return &l.dec
	}
	return nil
}

// readChars fills buf with characters for an I frame, an LT frame or
// the async framer: those of the DTE, through the encoder when we
// compress. It returns 0 while not online.
func (l *Link) readChars(buf []byte) int {
	if !l.online {
		return 0
	}
	if e := l.txCoder(); e != nil {
		return l.compRead(e, buf)
	}
	return l.dteRead(buf)
}

// writeChars gives received characters to the DTE, through the decoder
// when the remote compresses. It returns the number taken (0 while not
// online).
func (l *Link) writeChars(buf []byte) int {
	if !l.online {
		return 0
	}
	if d := l.rxCoder(); d != nil {
		return l.compWrite(d, buf)
	}
	return l.dteWrite(buf)
}

// dteRead reads characters of the DTE and counts them.
func (l *Link) dteRead(buf []byte) int {
	r := l.owner.ReadChars(buf)
	if r > 0 {
		l.stats.TxChars += uint32(r)
	}
	return r
}

// dteWrite writes characters to the DTE and counts those that it took.
func (l *Link) dteWrite(buf []byte) int {
	w := l.owner.WriteChars(buf)
	if w > 0 {
		l.stats.RxChars += uint32(w)
	}
	return w
}

// compRead fills buf through the encoder e: as many characters as
// fit, then a flush when the DTE has no more.
func (l *Link) compRead(e compress.Coder, buf []byte) int {
	if e == &l.encA {
		return l.compReadAdc(buf)
	}
	n := 0
	for n < len(buf) {
		n += e.Out(buf[n:])
		if n == len(buf) {
			break
		}
		if l.dteRead(l.one[:]) != 1 {
			break
		}
		e.Encode(l.one[0])
	}
	if n < len(buf) {
		e.FlushEncoder()
		n += e.Out(buf[n:])
	}
	return n
}

// compReadAdc fills an I frame through the ADC encoder, as the Hayes
// firmware sends it: characters while the most that one character and
// the flush can add still fit, then the end of the frame. The encoder
// does not split FAh from the octet after it.
func (l *Link) compReadAdc(buf []byte) int {
	for l.encA.Pending()+compress.AdcMaxPerChar+compress.AdcMaxFlush <= len(buf) &&
		l.dteRead(l.one[:]) == 1 {
		l.encA.Encode(l.one[0])
	}
	l.encA.FlushEncoder()
	return l.encA.Out(buf)
}

// compFlushOutput gives the output of the decoder to the DTE. It
// returns false while the DTE has not taken it all.
func (l *Link) compFlushOutput() bool {
	d := l.rxCoder()
	for {
		if l.decLeft == 0 {
			l.decHead = 0
			if d == nil {
				return true
			}
			if l.decLeft = d.Out(l.decOut[:]); l.decLeft == 0 {
				return true
			}
		}
		w := l.dteWrite(l.decOut[l.decHead : l.decHead+l.decLeft])
		if w <= 0 {
			return false
		}
		l.decHead += w
		l.decLeft -= w
	}
}

// compWrite decodes the received characters in buf with the decoder d.
// It returns the number that it took; LAPM or MNP keeps the rest until
// the DTE takes the output.
func (l *Link) compWrite(d compress.Coder, buf []byte) int {
	if !l.compFlushOutput() {
		return 0
	}
	i := 0
	for i < len(buf) {
		c := buf[i]
		i++
		if d.Decode(c) < 0 {
			l.logf("decoder error. %d(%d)", i, len(buf))
			l.status(Error)
			break
		}
		if !l.compFlushOutput() {
			break
		}
	}
	if i == len(buf) {
		d.FlushDecoder()
		l.compFlushOutput()
	}
	return i
}

// Frames returns the frames of the error correction: LAPM's
// information fields and windows in each direction, and MNP's
// information field and window. A value of 0 gives the default.
func (c Config) Frames() (txInfo, rxInfo, txWin, rxWin, mnpInfo, mnpK int) {
	return clampDefault(c.TxInfo, lapmMaxInfo), clampDefault(c.RxInfo, lapmMaxInfo),
		clampDefault(c.TxWin, lapmMaxWin), clampDefault(c.RxWin, lapmMaxWin),
		clampDefault(c.MNPInfo, mnpMaxInfo), clampDefault(c.MNPK, mnpMaxK)
}
