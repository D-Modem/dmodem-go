// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package at is the AT command interpreter of the Go modem: the DTE
// side of a Modem as a serial port. It is a small part of core/at.cpp
// of the C++ modem: the basic Hayes commands, the S-registers of the
// phase 1 modem, +MS, the error correction and compression commands
// (\N, \V, %C, +ES, +DS), the +++ escape, fax class 1 (+FCLASS,
// +FTH, +FRH, +FTM, +FRM, +FTS, +FRS, +FAR), and V.92 (+PMH, +PMHT,
// +PMHR, +PIG, +PCW), and the DCE tests (&T, S18 and the +T commands
// of V.250 6.7).
package at

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/country"
	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/link/compress"
	"github.com/D-Modem/dmodem-go/pump"
)

// Result codes (V.250 6.2.5), with their numeric forms.
const (
	ResOK         = "OK"
	ResConnect    = "CONNECT"
	ResRing       = "RING"
	ResNoCarrier  = "NO CARRIER"
	ResError      = "ERROR"
	ResNoDialtone = "NO DIALTONE"
	ResFCError    = "+FCERROR"
	ResBusy       = "BUSY"
	ResNoAnswer   = "NO ANSWER"
	ResFax        = "FAX"  // an adaptive answer found a fax caller
	ResData       = "DATA" // an adaptive answer found a data caller
)

// numeric returns the numeric form of a result code (ATV0).
func numeric(res string) string {
	switch {
	case res == ResOK:
		return "0"
	case res == ResRing:
		return "2"
	case res == ResNoCarrier:
		return "3"
	case res == ResError:
		return "4"
	case res == ResNoDialtone:
		return "6"
	case res == ResBusy:
		return "7"
	case res == ResNoAnswer:
		return "8"
	case res == ResFCError:
		return "+F4"
	case res == ResVcon:
		return "90"
	case res == ResFax:
		return "88"
	case res == ResData:
		return "89"
	case res == dmodem.ResDelayed:
		return "24"
	case res == dmodem.ResBlacklisted:
		return "32"
	case strings.HasPrefix(res, ResConnect):
		return "1"
	}
	return res
}

// connectCodes are the numbers of CONNECT with ATV0 for each rate, as
// the C++ modem has them (connect_codes of core/modem.cpp).
var connectCodes = map[int]int{
	300: 9, 600: 10, 1200: 5, 2400: 11, 4800: 12, 7200: 13, 9600: 27, 12000: 14, 14400: 15,
	16800: 16, 19200: 17, 21600: 18, 24000: 19, 26400: 20, 28800: 21, 31200: 22, 33600: 23,
	34800: 24, 40000: 25, 42000: 26, 44000: 28, 46000: 29, 48000: 30, 50000: 31, 52000: 32,
	54000: 33, 56000: 34, 57600: 35, 115200: 36, 230400: 37, 460800: 38, 921600: 39, 32000: 40,
	34000: 41, 36000: 42, 38000: 43, 58000: 44, 60000: 45, 28000: 46, 29333: 47, 30666: 48,
	33333: 49, 34666: 50, 37333: 51, 38666: 52, 41333: 53, 42666: 54, 45333: 55, 46666: 56,
	49333: 57, 50666: 58, 53333: 59, 54666: 60, 75: 80, 25333: 81, 26666: 82, 57333: 83,
	58666: 84, 61333: 85, 62666: 86, 64000: 87,
}

// connectCode returns the number of CONNECT with ATV0 at rate, 1 for a
// rate without one.
func connectCode(rate int) int {
	if c, ok := connectCodes[rate]; ok {
		return c
	}
	return 1
}

// ecModes are the +ES values of \N0 to \N5, as in the C++ modem.
var ecModes = [6][3]int{{1, 0, 1}, {0, 0, 0}, {3, 2, 4}, {3, 0, 2}, {3, 3, 5}, {4, 4, 6}}

// ecAuto is \N3, the default: V.42 or MNP, else plain characters.
const ecAuto = 3

// Terminal is a Modem with its AT command interpreter. The DTE writes
// commands and data with Write and reads the results and the data with
// Read.
type Terminal struct {
	M *dmodem.Modem

	mu     sync.Mutex
	cond   *sync.Cond
	out    []byte // to the DTE
	line   []byte // the command line so far
	online bool   // data mode: DTE bytes go to the remote modem
	modul  pump.ID
	// minRate and maxRate are the rate limits of +MS (0: none). Its
	// automode is S31 (ATN).
	minRate, maxRate int
	ds               [4]int // +DS: <direction>, <need>, <P1>, <P2>
	ds44             [9]int // +DS44: <direction>, <need>, <C0>, <P1T>, <P1R>, <P2T>, <P2R>, <P3T>, <P3R>
	dsz              [2]int // +DSZ: <on>, <dict>
	sreg             [256]int
	plusN            int   // '+' characters of an escape so far
	lastDTE          int64 // the clock of the last DTE byte
	escapeAt         int64 // the clock of the third '+'
	closed           bool
	cid, cidSent     int                 // #CID and +VCID; the value the modem has
	cidPacket        bool                // the modem has the reports as packets of the voice mode
	vs               voiceSettings       // the voice mode (voice.go)
	hashVoice        bool                // #CLS=8 set the voice mode: the # dialect (hash.go)
	textHead         bool                // the header of information text is due (info)
	voiceAnswer      bool                // +FAA in voice mode: answer the held call (Tick)
	voiceFax         bool                // and answer it as a fax call
	vcon             bool                // the next result of the voice engine is VCON for its OK
	fclass           int                 // +FCLASS: 0 data, 1 fax class 1, 10 class 1.0, 2 and 20 class 2, 6 ZyXEL
	f34              [5]int              // +F34 (class 1.0): the primary rates, the control rate, two kept
	faa              int                 // +FAA: 1 adaptive answer
	cbst             [3]int              // +CBST: the V.110 speed, the name and ce
	a8e              [4]int              // +A8E: <v8o>, <v8a>, <v8cf>, <v8b>
	asvd             int                 // +ASVD: V.61's ASVD offered in V.8 bis
	dsvd             int                 // +DSVD: V.70's DSVD offered in V.8 bis
	varcz            int                 // +VARCZ: the compression of a V.ARC call
	varcbis          [2]int              // +VARCBIS: <mode>, <wires>
	varcAsk          [3]int              // +VARC: <baud>, <code>, <bits>
	msTwoWire        bool                // +MS named a mode of V.ARC on one pair of wires
	cvm              [3]int              // +CVM: <modes>, <rate>, <report>
	b2               int                 // +B2: the link layer on a clear channel (CAPI's B2 number)
	zkey             [16]byte            // ATCK: the key of the ZyXEL encryption
	kept             map[string][]int    // the kept parameters of keptParams, by name
	nvram            Nvram               // the store of the profile, nil for none
	nvLines          []string            // the setting lines of the stored profile
	nvBusy           bool                // a line of the stored profile runs
	stored           [storedSlots]string // AT&Z: the stored numbers
	zsec             zsecState           // ZyXEL's security (zsec.go)
	leased           leasedState         // AT&L1's permanent connection (leased.go)
	fit              fitState            // the timer of +FIT (fit.go)
	lastTMO          string              // the arguments of the last +TMO
	ebc              ebcState            // EBCDIC at the DTE (ebcdic.go)
	lineEbc          int                 // the command line that runs is in EBCDIC (1) or not (0); -1 none
	cty              country.Country     // the modem's country (Modem.Country)
	dialStr          string              // the dial string of ATD
	held             bool                // call progress holds the line after a ';'
	sync             bool                // the call is in the synchronous access mode of V.80
	far              int                 // +FAR: adaptive reception
	mohOff           int                 // +PMH: 0 we grant a hold, 1 we do not
	mohTimer         int                 // +PMHT: the T1 code that we grant
	pig, pcw         int                 // +PIG, +PCW: kept, with no effect (as in the C++ modem)
	faxData          bool                // a class 1 command runs: the DTE's bytes are its data
	faxCmd           *faxCommand
	f2               fax2State // the class 2 settings (fax2.go)
	f2cmd            *fax2Cmd
	z                zfaxState // the class 6 settings (zfax.go)
	ring             ringState // the pulses of the ring signal and #B3 (ring.go)
	pp               ppState   // the packet protocol of class 2 (pp.go)
	caller           bool      // the last call was ours (ATD)
	tres             int       // +TRES: the result of +TSELF, 0 none, 1 pass, 2 fail
	text             textState // the text telephones (+MV18S, +MV18AM, +MBAUDOT)
	pending          []byte    // DTE bytes for the command interpreter, from Tick
}

// faxCommand is a class 1 command that a command line started.
type faxCommand struct {
	cmd   fax.Class1Cmd
	param int
}

// faxCommands are the class 1 commands that take a parameter, and the
// values of their "=?".
var faxCommands = map[string]struct {
	cmd    fax.Class1Cmd
	values string
}{
	"FTH": {fax.CmdFTH, "3"},
	"FRH": {fax.CmdFRH, "3"},
	"FTM": {fax.CmdFTM, faxMods},
	"FRM": {fax.CmdFRM, faxMods},
	"FTS": {fax.CmdFTS, "0-255"},
	"FRS": {fax.CmdFRS, "0-255"},
}

// faxMods are the T.31 modulation codes of +FTM and +FRM.
const faxMods = "24,48,72,73,74,96,97,98,121,122,145,146"

// The S-registers (V.250 6.2 and the Hayes set).
const (
	sRingCount  = 1   // S1: rings so far
	sEscape     = 2   // S2: the escape character
	sCR         = 3   // S3: the end of a command line
	sLF         = 4   // S4: the line feed of a result
	sBS         = 5   // S5: the back space
	sDialTone   = 6   // S6: the wait for a dial tone, seconds
	sWait       = 7   // S7: the handshake's time limit, seconds
	sPause      = 8   // S8: the pause of a ',' in the dial string, seconds
	sLoss       = 10  // S10: the carrier loss, tenths of a second
	sGuard      = 12  // S12: the escape guard time, fiftieths of a second
	sDTMF       = 11  // S11: each DTMF digit and its gap, ms
	sZDES       = 102 // S102: the encryption of ZyXEL on X.75 and V.120
	sZyxPeer    = 115 // S115: 1 sends ZyXEL's peer markers in V.32bis and ZyX
	sPcmEnd     = 117 // S117: the end of V.90 and V.92, 0 either, 1 digital, 2 analogue
	sCVMTones   = 44  // S44: the tones that V.cvm receives on (read only)
	sCVMRenegs  = 45  // S45: the renegotiations of V.cvm in this call (read only)
	sHayes      = 46  // S46: the Hayes private sets of the XID, 136 LAP-M, 138 with compression, 0 none
	sM10Upgrade = 107 // S107 (-K): MNP 10 offered in the XID of V.42
	sM10Lowest  = 108 // S108 (-Q): the lowest speed of MNP 10, 0 not 2400 or 1200, 1 not 1200, 2 any
	sM10Cell    = 109 // S109 ()M): the cellular mode of MNP 10 (MNP 10EC)
	sM10Level   = 110 // S110 (@M): the start of its transmit level
	sM10Start   = 111 // S111 (*H): the start of the call, 1 V.22, 2 V.32bis at 4800
	sM10T19     = 112 // S112 (:T19): the 120 s limit at 1200 bit/s
	sMNP10      = 113 // S113: bit 0 MNP 10 offered, bit 1 the extension of D-Modem, bit 2 the long LR
	defaultLoss = 7   // S10 at the start, as the C++ modem has it
)

// New makes a Terminal and its Modem.
//
//   - cfg: the configuration of the modem. New sets its OnEvent and
//     OnData; the caller's OnEvent, if any, also gets each event.
func New(cfg dmodem.Config) *Terminal {
	t := &Terminal{}
	t.cond = sync.NewCond(&t.mu)
	userEv := cfg.OnEvent
	cfg.OnEvent = func(e dmodem.Event) {
		t.event(e)
		if userEv != nil {
			userEv(e)
		}
	}
	cfg.OnData = t.data
	cfg.OnVoiceRead = t.voiceRead
	t.M = dmodem.New(cfg)
	t.cty = t.M.Country()
	t.lineEbc = -1
	t.reset()
	t.leased.auto = true
	// (the key at power-on: ATZ keeps the key of ATCK)
	t.zkey = link.ZDESDefaultKey()
	return t
}

// reset sets the factory settings (ATZ, AT&F).
func (t *Terminal) reset() {
	t.modul = defaultModulation
	t.fclass, t.far, t.faa = 0, 0, 0
	t.hashVoice, t.vcon = false, false
	t.f34 = f34Default
	t.cbst = [3]int{}
	t.b2 = 0
	t.a8e = [4]int{1, 1, 0, 0}
	t.asvd = 0
	t.dsvd = 0
	t.varcz = 2
	t.varcbis, t.varcAsk, t.msTwoWire = [2]int{}, [3]int{}, false
	t.cvm = [3]int{63, 8000, 0}
	t.zsec.sec = 0
	t.cid = 0
	t.voiceInit()
	t.fax2Reset()
	t.zfaxReset()
	t.tres = 0 // (and the far end's loop 2 refused again: run)
	t.textReset()
	t.mohOff, t.mohTimer, t.pig, t.pcw = 0, 5, 1, 2
	t.ds = dsDefault
	t.ds44 = ds44Default
	t.dsz = [2]int{1, 1}
	t.sregsInit()
	t.countryRegs()
	t.sreg[sDP] = pump.MSCode(t.modul)
	t.keptReset()
}

// fclassText returns +FCLASS as +FCLASS? shows it ("1.0" for 10).
func (t *Terminal) fclassText() string {
	switch t.fclass {
	case 10:
		return "1.0"
	case 20:
		return "2.0"
	}
	return strconv.Itoa(t.fclass)
}

// send queues the text of the modem for the DTE, in EBCDIC while the
// text of the DTE is (+DEBC). The lock is held.
func (t *Terminal) send(b []byte) {
	if t.textEBCDIC() {
		b = t.ebcPage().OutBytes(b)
	}
	t.sendRaw(b)
}

// sendRaw queues bytes for the DTE as they are. The lock is held.
func (t *Terminal) sendRaw(b []byte) {
	if t.ppOn() {
		t.ppSend(b, false)
		return
	}
	t.wire(b)
}

// result queues a result code in the form of V0 or V1. The lock is
// held.
func (t *Terminal) result(res string) {
	// (the result has its own header)
	t.textHead = false
	if t.quiet() {
		return
	}
	cr, lf := byte(t.sreg[sCR]), byte(t.sreg[sLF])
	if t.verbose() {
		t.send([]byte{cr, lf})
		t.send([]byte(res))
		t.send([]byte{cr, lf})
		return
	}
	t.send([]byte(numeric(res)))
	t.send([]byte{cr})
}

// v8Reports sends V.251's reports of a V.8 session that the DCE
// controls (+A8E <v8o> 6 calling, <v8a> 5 answering) before CONNECT:
// the caller +A8A:1 (ANSam), +A8M:<JM> and +A8J:1 (CJ sent), the
// answerer +A8M:<CM> and +A8J:1 (CJ received). The octets are in
// hexadecimal, the call function's first (4.1/V.251). Nothing when V.8
// did not complete. The lock is held.
//
//   - e: the Connect event.
func (t *Terminal) v8Reports(e dmodem.Event) {
	on := t.a8e[1] == 5
	if e.Caller {
		on = t.a8e[0] == 6
	}
	if !on || len(e.V8CM) == 0 || len(e.V8JM) == 0 {
		return
	}
	// each an intermediate result code (5.7.2/V.250)
	line := func(s string) {
		cr, lf := byte(t.sreg[sCR]), byte(t.sreg[sLF])
		if t.verbose() {
			t.send([]byte{cr, lf})
			t.send([]byte(s))
			t.send([]byte{cr, lf})
			return
		}
		t.send(append([]byte(s), cr))
	}
	msg := e.V8CM
	if e.Caller {
		line("+A8A:1")
		msg = e.V8JM
	}
	line(fmt.Sprintf("+A8M:%X", msg))
	line("+A8J:1")
}

// connectResult sends the CONNECT of a data call, as the C++ modem
// does: with ATX0 CONNECT alone; with ATV0 the number of its rate;
// else CONNECT and the rate (FAST for PEP, as Telebit's, and the coded
// rate and /CVM for V.cvm, 12.2 c)/V.cvm), and the protocol and the
// compression with \V1. The lock is held.
//
//   - e: the Connect event.
func (t *Terminal) connectResult(e dmodem.Event) {
	m := e.Modulation
	if e.UpID != 0 {
		m = e.UpID
	}
	t.connectReports(pump.MSName(m), e.TxRate, e.Rate, e.Protocol, e.Compression, e.CompDirs)
	t.formatReports(m, e)
	if t.sreg[sXCode] == 0 {
		t.result(ResConnect)
		return
	}
	if !t.verbose() {
		if !t.quiet() {
			t.send([]byte(strconv.Itoa(connectCode(e.Rate))))
			t.send([]byte{byte(t.sreg[sCR])})
		}
		return
	}
	rate := strconv.Itoa(e.Rate)
	switch e.Modulation {
	case pump.PEP:
		rate = "FAST"
	case pump.VCVM:
		rate += "/CVM"
	}
	res := ResConnect + " " + rate
	if t.sreg[sConnProto] != 0 {
		res += "/" + e.Protocol
		if e.ETC {
			// (as 3Com's cards show it after the error correction)
			res += "/ETC"
		}
		if e.Compression != "NONE" {
			res += "/" + e.Compression
		}
	}
	t.result(res)
}

// event takes an event of the modem.
func (t *Terminal) event(e dmodem.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch e.Kind {
	case dmodem.EvConnect:
		t.online = true
		t.sync = e.Sync
		t.plusN = 0
		// The automoding of V.18: the mode found, before CONNECT.
		if r := mv18Report(e.TextMode); r != "" && t.text.mv18r != 0 && t.modul == pump.V18 {
			t.send([]byte("\r\n" + r + "\r\n"))
		}
		if e.Data {
			// (an adaptive answer: a data caller)
			t.result(ResData)
		}
		t.v8Reports(e)
		t.faxData = false
		t.connectResult(e)
	case dmodem.EvDisconnect:
		t.online = false
		t.faxData = false
		t.held = false
		t.leased.ended = true
		switch e.Text {
		case "HANGUP", dmodem.FaxEnd:
			// (a class 2 engine that ended the call gave its result)
		case ResBusy, ResNoAnswer, ResNoDialtone, dmodem.ResDelayed, dmodem.ResBlacklisted, ResError:
			// (call progress, and the national rules)
			t.result(e.Text)
		default:
			t.result(ResNoCarrier)
		}
	case dmodem.EvSyncCommand:
		// V.80's <EM><ecs>: the online command state, and what the DTE
		// wrote after it is commands.
		t.online = false
		t.pending = append(t.pending, t.M.TakeInput()...)
		t.result(ResOK)
	case dmodem.EvX2UP:
		// the end of the remote feature upgrade, in the data
		t.send([]byte("\r\n" + e.Text + "\r\n"))
	case dmodem.EvVoice:
		t.voiceEvent(e.Text)
	case dmodem.EvVoiceData:
		t.sendRaw([]byte(e.Text))
	case dmodem.EvVoiceCall:
		t.voiceCall(e.Text)
	case dmodem.EvCallerID:
		// caller ID on the idle line
		t.send([]byte(e.Text))
	case dmodem.EvCallBack:
		// ZyXEL's security: the call back, 2 s after the hang-up
		t.zsec.callBack, t.zsec.callBackAt = e.Text, 0
	case dmodem.EvDialed:
		// call progress dialled to a ';': command mode, the line held
		t.held = true
		t.result(ResOK)
	case dmodem.EvTest:
		t.testEvent(e)
	case dmodem.EvFaxFound:
		// An adaptive answer found a fax caller: class 1 (FAX, then the
		// CONNECT of the implied +FTH=3), or class 6's engine.
		if e.Text != "" {
			t.result(e.Text)
			t.fclass = 1
		}
		t.faxData = true
	case dmodem.EvFax:
		// (class 6: the engine's CONNECT FAX/... went already)
		if t.fclass != 6 || e.Text != ResConnect {
			t.result(e.Text)
		}
		if e.Text != ResConnect {
			// The command is over: what the DTE wrote after its data is
			// commands again.
			t.faxData = false
			t.fitRestart()
			t.pending = append(t.pending, t.M.TakeInput()...)
		}
	}
}

// data takes data received from the remote modem.
func (t *Terminal) data(b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.faxData && t.ppOn():
		t.ppSend(b, true)
	case t.faxData:
		t.sendRaw(b)
	case t.online:
		if t.ebcdicData() {
			b = t.ebcPage().OutBytes(b)
		}
		t.sendRaw(b)
	}
}

// Ring tells the DTE that a call comes in (RING). With S0 set, the
// modem answers after that many rings. While #B3 runs, it does nothing:
// the cadence meter measures the pulses of RingPulse only.
func (t *Terminal) Ring() {
	now := t.nowMs()
	t.mu.Lock()
	rang := !t.ring.cadence
	answer := rang && t.ringCounted(now)
	t.mu.Unlock()
	if rang {
		t.cidRing()
	}
	if answer {
		t.startCall(false)
	}
}

// Read reads the results and the received data. It blocks until there
// is something to read or the terminal is closed.
func (t *Terminal) Read(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.out) == 0 {
		if t.closed {
			return 0, dmodem.ErrClosed
		}
		t.cond.Wait()
	}
	n := copy(p, t.out)
	t.out = t.out[:copy(t.out, t.out[n:])]
	return n, nil
}

// Close closes the terminal and its modem.
func (t *Terminal) Close() error {
	t.mu.Lock()
	t.closed = true
	t.cond.Broadcast()
	t.mu.Unlock()
	return t.M.Close()
}

// Tick checks the guard time after an escape sequence. The host calls
// it after each Process, so that the escape works when the DTE stays
// silent.
func (t *Terminal) Tick() {
	now, idle := t.M.Clock(), t.M.State() == dmodem.Idle
	t.mu.Lock()
	if t.ringPoll(now / 8) {
		t.mu.Unlock()
		t.startCall(false)
		t.mu.Lock()
	}
	if t.callBackTick(now, idle) {
		t.mu.Unlock()
		t.startCall(true)
		t.mu.Lock()
	}
	if t.fitTick(now, idle) {
		t.mu.Unlock()
		t.M.Hangup()
		t.mu.Lock()
		t.result(ResNoCarrier)
	}
	if t.voiceAnswer {
		// +FAA in voice mode: the held call answered
		t.voiceAnswer = false
		t.mu.Unlock()
		t.startCall(false)
		t.mu.Lock()
	}
	// AT&L1: the call of a leased line again (the cause of the end of
	// a call comes from the modem without our lock)
	var cause dmodem.Cause
	if t.leased.ended {
		t.mu.Unlock()
		cause = t.M.EndCause()
		idle = t.M.State() == dmodem.Idle
		t.mu.Lock()
	}
	if c := t.leasedTick(now, idle, cause); c != 0 {
		t.mu.Unlock()
		t.startCall(c > 0)
		t.mu.Lock()
	}
	if p := t.pending; len(p) > 0 && !t.faxData {
		t.pending = nil
		t.mu.Unlock()
		t.Write(p)
		t.mu.Lock()
	}
	defer t.mu.Unlock()
	t.ppTick(now)
	if t.online && t.plusN == 3 && now-t.escapeAt >= t.guard() {
		t.online = false
		t.plusN = 0
		t.result(ResOK)
	}
}

// guard returns the escape guard time in samples (S12 is in units of
// 20 ms).
func (t *Terminal) guard() int64 { return int64(t.sreg[sGuard]) * 160 }

// Write takes bytes from the DTE: data when online, else commands.
func (t *Terminal) Write(p []byte) (int, error) {
	now := t.M.Clock()
	// (the modem's lock before ours, as Process takes them)
	connecting := t.M.State() == dmodem.Connecting
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return 0, dmodem.ErrClosed
	}
	if len(p) > 0 {
		t.fitRestart()
	}
	// (the packet protocol's answers first)
	t.pp.now = now
	p0 := len(p)
	p = t.ppFilter(p)
	// (#B3: a character ends it, with OK)
	if t.ring.cadence && len(p) > 0 {
		t.cadenceStop()
		p = p[1:]
	}
	var data []byte
	for _, c := range p {
		switch {
		case t.vs.busy:
			// the voice engine's, until it reports
			t.vs.in = append(t.vs.in, c)
		case t.faxData:
			// class 1: the data of the command, no escape
			data = append(data, c)
		case t.online:
			data = t.onlineByte(c, now, data)
		case connecting && !t.held:
			// A character of the DTE stops a call that comes up,
			// with NO CARRIER.
			t.mu.Unlock()
			t.M.HangupCause(dmodem.CauseAnyKey)
			t.mu.Lock()
			t.result(ResNoCarrier)
			t.mu.Unlock()
			return p0, nil
		default:
			line, ok := t.commandByte(c)
			if !ok {
				continue
			}
			// The line runs before the bytes after it: a class 1
			// command makes them its data.
			t.mu.Unlock()
			t.M.Write(data)
			data = nil
			t.execute(line)
			t.mu.Lock()
			if t.closed {
				t.mu.Unlock()
				return p0, dmodem.ErrClosed
			}
		}
	}
	t.mu.Unlock()
	if len(data) > 0 {
		t.M.Write(data)
	}
	return p0, nil
}

// onlineByte takes one data byte and follows the escape sequence:
// a guard time, three escape characters and a guard time. It returns
// data with the byte added when the byte goes to the remote modem.
func (t *Terminal) onlineByte(c byte, now int64, data []byte) []byte {
	esc := byte(t.sreg[sEscape])
	if t.ebcdicOn() {
		// (an EBCDIC DTE sends S2 in EBCDIC: '+' is 4Eh)
		esc = t.ebcPage().Out(esc)
	}
	switch {
	case t.sync:
		// (V.80's synchronous access mode has <EM><ecs> in place of
		// the escape)
		data = append(data, t.dataIn(c))
	case c == esc && t.plusN == 0 && now-t.lastDTE >= t.guard():
		t.plusN = 1
	case c == esc && t.plusN > 0 && t.plusN < 3:
		t.plusN++
		if t.plusN == 3 {
			t.escapeAt = now
		}
	default:
		// Not an escape: the '+' characters held back are data.
		for range t.plusN {
			data = append(data, t.dataIn(esc))
		}
		t.plusN = 0
		data = append(data, t.dataIn(c))
	}
	t.lastDTE = now
	return data
}

// commandByte takes one byte in command mode: the echo, the back space
// and the end of the line. It returns the line at its end.
func (t *Terminal) commandByte(c byte) (string, bool) {
	c = t.ebcdicIn(c)
	// (no echo with the packet protocol)
	if t.sreg[sEcho] != 0 && !t.ppOn() {
		t.send([]byte{c})
	}
	switch c {
	case byte(t.sreg[sCR]):
		line := string(t.line)
		t.line = t.line[:0]
		return line, true
	case byte(t.sreg[sBS]):
		if len(t.line) > 0 {
			t.line = t.line[:len(t.line)-1]
		}
	case byte(t.sreg[sLF]):
	default:
		if len(t.line) < 255 {
			t.line = append(t.line, c)
		}
	}
	return "", false
}

// startCall starts a call on the modem with the settings of the
// registers.
func (t *Terminal) startCall(caller bool) {
	t.mu.Lock()
	if t.held {
		// a line held after a ';': ATD dials more, ATA answers on it
		t.held = false
		more := t.dialStr
		t.mu.Unlock()
		if caller {
			t.M.DialMore(more)
		} else {
			t.M.AnswerHeld()
		}
		return
	}
	t.leasedCall(caller)
	t.M.S.V110 = cbstFrameRate(t.cbst)
	t.M.S.V110Sync = t.cbst[1] == 1
	t.M.S.B2 = link.B2FromCAPI(t.b2)
	t.M.S.V8bis = t.a8e[3] == 1
	t.M.S.ASVD = t.asvd == 1
	t.M.S.DSVD = t.dsvd == 1
	t.M.S.VARCZ = t.varcz
	t.M.S.Quirks = pump.Quirks(t.keptValue("+QRK"))
	t.M.S.VARCBis, t.M.S.VARCBisWires = t.varcbis[0], t.varcbis[1] == 1
	t.M.S.MSTwoWire, t.M.S.VARCAsk = t.msTwoWire, t.varcAsk
	t.M.S.DSNeed, t.M.S.DS44Need = t.ds[1] == 1, t.ds44[1] == 1
	t.M.S.CVMModes = t.cvm[0]
	t.M.S.ZDES, t.M.S.ZKey = t.sreg[sZDES], t.zkey
	t.M.S.ETC, t.M.S.EF = t.sreg[sETC], t.keptValue("+EF")
	t.zsecRegisters()
	t.M.S.Dial = dmodem.DialSettings{
		Number: t.dialStr, Analog: t.M.S.Dial.Analog, XCode: t.sreg[sXCode],
		DialToneWait: t.sreg[sDialTone], DTMFMs: max(t.sreg[sDTMF], t.cty.Rules.DTMFMinMs), PauseS: t.sreg[sPause],
	}
	t.M.S.WaitCarrier = t.sreg[sWait]
	if w := t.cty.Rules.WaitMaxS; w != 0 && t.M.S.WaitCarrier > w {
		// (the country's most time to wait for the answer)
		t.M.S.WaitCarrier = w
	}
	t.M.S.CarrierLoss = t.sreg[sLoss]
	t.M.S.PcmEnd = t.sreg[sPcmEnd]
	t.M.S.ZyxPeer = t.sreg[sZyxPeer] == 1
	t.M.S.MohT1 = t.mohTimer
	t.M.S.Text = t.text.set
	t.M.S.Leased = t.sreg[sLeased] != 0
	dm := mnp10DialMods(t.dialStr)
	t.M.S.MNP10Start = t.sreg[sM10Start]
	if caller && dm.start >= 0 {
		t.M.S.MNP10Start = dm.start
	}
	if t.mohOff != 0 {
		t.M.S.MohT1 = 0
	}
	t.sreg[sRingCount] = 0
	t.caller = caller
	lc := t.linkConfig(caller)
	fclass := t.fclass
	// Class 1: the engine has the DTE's bytes from the start (the
	// caller's implied +FRH=3, the answerer's +FTH=3). Not in an
	// adaptive answer, which starts as a data call.
	// (the fax call of +FAA in voice mode answers in class 1 at once)
	faa := t.faa != 0 && !t.voiceFax
	t.voiceFax = false
	adaptive := !caller && t.sreg[sLeased] == 0 && (fclass == 6 || (faa && (fclass <= 1 || fclass == 10)))
	t.faxData = fclass != 0 && !adaptive
	c2 := t.fax2Settings()
	if fclass == 6 {
		// #B2: this call polls, if it calls (once)
		c2.ZPoll = caller && t.z.poll
		t.z.poll = false
	}
	t.mu.Unlock()
	t.M.SetFaxClass(fclass)
	t.M.SetF34(t.f34[0], t.f34[1])
	t.M.SetAdaptive(faa)
	t.M.SetClass2(c2)
	t.M.SetModulation(t.modul, t.sreg[sAutomode] != 0, t.minRate, t.maxRate)
	t.M.SetLink(lc)
	if caller {
		t.M.Dial()
	} else {
		t.M.Answer()
	}
}

// linkConfig returns the link configuration of \N and the compression
// commands, as the C++ modem makes it from the +ES values. The lock is
// held.
//
//   - caller: the configuration of the originator (else the answerer).
func (t *Terminal) linkConfig(caller bool) link.Config {
	es := t.esValues()
	dm := mnp10DialMods(t.dialStr)
	if caller && dm.reliable {
		// (the O dial modifier: Microcom's \N2, our \N5)
		es = ecModes[5]
	}
	// +ES=6 (8 answering): the synchronous access mode of V.80 in place
	// of error correction.
	if caller && es[0] == 6 || !caller && es[2] == 8 {
		return link.Config{Sync: true, SyncCfg: t.syncConfig()}
	}
	lc := link.DefaultConfig()
	if caller {
		// <orig_rqst>: 2 V.42 without detection, 3 V.42 with
		// detection, 4 MNP first. <orig_fbk>: 3 LAPM only, 4 MNP
		// first; 2 and above: no plain characters.
		rqst, fbk := es[0], es[1]
		lc.EC = rqst == 2 || rqst == 3
		lc.Detect = rqst != 2
		lc.MNP = lc.EC && fbk != 3 || rqst == 4
		lc.MNPFirst = rqst == 4
		if lc.EC && fbk == 4 {
			lc.EC, lc.MNP, lc.MNPFirst = false, true, true
		}
		lc.Required = (lc.EC || lc.MNP) && fbk >= 2
	} else {
		// <ans_fbk>: 2 V.42 or MNP, 4 either required, 5 LAPM only,
		// 6 MNP only.
		fbk := es[2]
		lc.EC = fbk >= 2 && fbk != 6
		lc.MNP = fbk >= 2 && fbk != 5
		lc.Required = fbk >= 4 && fbk <= 6
	}
	// +DS (V.42bis) and +DS44 (V.44): their <direction> from the side
	// of the DTE, within those of %C; their largest parameters, within
	// ours (for V.44 the smaller of each pair: both directions alike).
	comp := t.compDirs()
	lc.Comp42 = comp & dteDirs(t.ds[0])
	lc.Comp44 = comp & dteDirs(t.ds44[0])
	lc.Comp = lc.Comp42 | lc.Comp44
	lc.DictSize = min(compress.V42bisMaxCodewords, t.ds[2])
	lc.MaxString = min(compress.V42bisMaxString, t.ds[3])
	lc.V44Codewords = min(compress.V44MaxCodewords, t.ds44[3], t.ds44[4])
	lc.V44MaxString = min(compress.V44MaxString, t.ds44[5], t.ds44[6])
	lc.V44History = min(compress.V44MaxHistory, t.ds44[7], t.ds44[8])
	// +DSZ: zstd offered, with the dictionary of V.cvm.
	lc.Zstd = lc.EC && lc.Comp != 0 && t.dsz[0] == 1
	if t.dsz[1] == 1 {
		lc.ZstdDict = compress.ZstdDictID
	}
	// S46: the Hayes private sets, with LAPM only.
	if v := t.sreg[sHayes]; lc.EC && v >= 0 && v <= 255 {
		lc.Hayes = byte(v)
	}
	lc.MNP5 = lc.MNP && t.sreg[sComp]&1 != 0
	// MNP 7 offered with MNP 5 (parameter 9 0x03), as the default "ALL"
	// of the QX/12K and the C++ modem.
	lc.MNP7 = lc.MNP5
	if t.sreg[sETC] != 0 {
		// ETC: V.42's N401 64 octets and T401 3 s, as the firmware of
		// 3Com's cards presets them
		lc.TxInfo, lc.RxInfo, lc.T401s = 64, 64, 3
	}
	// +X2UP: the remote feature upgrade, with LAPM
	x := t.kept["+X2UP"]
	lc.UsrFeature = link.UsrMode(x[0])
	if en, dis := x[1], x[2]; en >= 0 && en <= link.UsrSwitched && dis >= 0 && dis <= link.UsrSwitched {
		lc.UsrEnable, lc.UsrDisable = byte(en), byte(dis)
	}
	t.mnp10Config(&lc, caller, dm)
	if !lc.EC && !lc.MNP {
		return link.Config{}
	}
	return lc
}

// execute runs one command line.
func (t *Terminal) execute(line string) {
	s := strings.TrimSpace(line)
	if len(s) < 2 || !strings.EqualFold(s[:2], "AT") {
		return
	}
	// (the results of the line in its own character set, though it
	// changes +DEBC)
	t.mu.Lock()
	// (a leased line may answer by itself again: S0 with AT&L1)
	t.leased.auto = true
	t.lineEbc = map[bool]int{true: 1, false: 0}[t.ebcdicOn()]
	t.textHead = true
	t.mu.Unlock()
	res, call := t.run(s[2:])
	t.mu.Lock()
	fc := t.faxCmd
	t.faxCmd = nil
	if f2 := t.f2cmd; f2 != nil {
		t.f2cmd = nil
		t.faxData = true
		if f2.cmd == fax.CmdFDR {
			t.fax2TakePS()
		}
		set := t.fax2Settings()
		t.mu.Unlock()
		r := t.M.Fax2Command(f2.cmd, f2.param, set)
		t.mu.Lock()
		if r < 0 {
			t.faxData = false
			res = ResError
		} else {
			res = "" // the engine gives the result
		}
	}
	if fc != nil {
		// (The engine's result can come before FaxCommand returns.)
		t.faxData = true
		t.mu.Unlock()
		if fc.cmd == fax.CmdFRM || fc.cmd == fax.CmdFRH {
			t.M.FaxCommand(fax.CmdFAR, t.far)
		}
		r := t.M.FaxCommand(fc.cmd, fc.param)
		t.mu.Lock()
		switch r {
		case 0:
			t.faxData = false
			res = ResOK
		case -1:
			t.faxData = false
			res = ResError
		default:
			res = "" // the engine gives the result
		}
	}
	if res != "" {
		t.result(res)
	}
	t.lineEbc = -1
	t.mu.Unlock()
	t.cidSync()
	if call != 0 {
		t.startCall(call > 0)
	}
}

// run runs the commands of a line without the AT. It returns the result
// code ("" when a call starts: CONNECT or NO CARRIER comes later), and
// 1 to dial or -1 to answer.
func (t *Terminal) run(s string) (string, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(s) > 0 {
		// the commands that set one S-register (E, Q, V, X, &C ...)
		if ok, res, rest := t.sregCommand(s); ok {
			if res != ResOK {
				return res, 0
			}
			s = rest
			continue
		}
		c := upper(s[0])
		s = s[1:]
		switch c {
		case ' ':
		case 'A', 'D':
			// Class 2.0 after +FVO: phase B again, our DIS (ATA) or the
			// remote's (ATD; T.32 8.3.1.2, 8.3.2.4).
			if t.fax2Resume(c == 'A') {
				return "", 0
			}
			if c == 'A' && t.fclass == 8 && t.hashVoice {
				// #CLS=8: the line taken for voice, VCON
				return t.takeLine(), 0
			}
			if c == 'A' {
				return "", -1
			}
			// DS=n, DSn: the stored number n (AT&Zn=)
			if n, ok := t.storedDial(s); ok {
				if n == "" {
					return ResError, 0
				}
				s = n
			} else if i := strings.Index(strings.ToUpper(s), "S="); i >= 0 && i+2 < len(s) && s[i+2] >= '0' && s[i+2] <= '9' {
				return ResError, 0
			}
			if t.fclass == 8 {
				// a voice dial (V.253 9.1.1)
				return t.voiceDial(s), 0
			}
			// The rest of the line is the dial string: call progress
			// dials it on an analogue line, else the host makes the
			// call up to a ';'.
			t.dialStr = s
			return "", 1
		case 'P', 'T':
			// pulse or tone dialling for the next dial strings
			t.sreg[sTone] = map[byte]int{'P': 0, 'T': 1}[c]
		case 'B':
			// B0 V.22 at 1200 bit/s, B1 Bell 212A (as the C++ modem:
			// both a V.22 call with no automode)
			n, rest := number(s)
			s = rest
			if n > 1 {
				return ResError, 0
			}
			t.modul, t.minRate, t.maxRate = pump.V22, 1200, 1200
			t.sreg[sAutomode], t.sreg[sDP] = 0, pump.MSCode(pump.V22)
		case 'H', 'Z', 'O', 'I':
			n, rest := number(s)
			s = rest
			switch c {
			case 'H':
				if n != 0 {
					return ResError, 0
				}
				if t.fclass == 8 {
					// in voice mode, ATH is +VLS=0 and back to data
					// mode (V.253 9.1.2)
					t.setClass(0)
					continue
				}
				t.held = false
				t.callBackCancel()
				t.leasedStop()
				t.mu.Unlock()
				t.M.Hangup()
				t.mu.Lock()
				t.online = false
				t.faxData = false
			case 'Z':
				// the factory settings, then the stored profile (not
				// in a line of the profile)
				if t.nvBusy {
					return ResError, 0
				}
				t.reset()
				t.callBackCancel()
				t.leasedStop()
				t.vs.busy, t.vs.stream, t.vs.in = false, false, nil
				t.unlocked(func() {
					t.M.VoiceStop()
					t.M.SetLoopGrant(false)
					t.M.Reset()
					t.nvRestore()
				})
			case 'O':
				// O, O0; O1 with a retrain (V.250), O3 with a rate
				// renegotiation (Rockwell's). (The modem's lock is
				// taken after ours is let go: Process takes them in
				// the other order.)
				if n != 0 && n != 1 && n != 3 {
					return ResError, 0
				}
				t.mu.Unlock()
				st := t.M.State()
				if st == dmodem.Online && n != 0 {
					what := 2
					if n == 1 {
						what = 1
					}
					// (The call goes on without it.)
					_ = t.M.LinkReq(what)
				}
				t.mu.Lock()
				if st != dmodem.Online {
					return ResNoCarrier, 0
				}
				if t.sync {
					t.unlocked(t.M.SyncOnline)
				}
				t.online = true
				return "", 0
			case 'I':
				// ATI6 and ATI11: the statistics of the last call
				// (ATI6 as USRobotics' link diagnostics); ATI12: its
				// PEP carriers. (The modem's lock is taken after ours
				// is let go.)
				var lines []string
				switch n {
				case 6, 11:
					t.unlocked(func() { lines = t.M.CallStats() })
				case 12:
					t.unlocked(func() { lines = t.M.PEPStats() })
				default:
					if lines = t.identity(n); lines == nil {
						return ResError, 0
					}
				}
				t.sendLines(lines)
			}
		case 'C':
			// CK<key>: the key of the ZyXEL encryption, from the
			// characters up to '>' or the end of the line
			if len(s) < 2 || upper(s[0]) != 'K' || s[1] != '<' {
				return ResError, 0
			}
			k := s[2:]
			end := strings.IndexByte(k, '>')
			if end < 0 {
				end = len(k)
				s = ""
			} else {
				s = k[end+1:]
			}
			t.zkey = link.ZDESKey(k[:end])
		case '%', '*':
			if c == '*' && zyxelStar(s) {
				var res string
				if res, s = t.starCommand(s); res != ResOK {
					return res, 0
				}
				continue
			}
			// %B and *B: the blacklisted numbers; *D: the delayed ones
			if len(s) > 0 && (upper(s[0]) == 'B' || (c == '*' && upper(s[0]) == 'D')) {
				v := map[byte]country.Verdict{'B': country.Blacklisted, 'D': country.Delayed}[upper(s[0])]
				s = s[1:]
				var lines []string
				t.unlocked(func() { lines = t.M.Attempts(v) })
				for _, l := range lines {
					t.send([]byte(l + "\r\n"))
				}
				continue
			}
			if c == '%' {
				return ResError, 0
			}
			var res string
			if res, s = t.mnp10Command(c, s); res != "" {
				return res, 0
			}
		case '-', ')', '@', ':':
			if c == '-' && len(s) >= 3 && strings.EqualFold(s[:3], "SEC") {
				cmd, rest := cutCommand(s)
				if _, res := t.keptCommand("-" + strings.ToUpper(cmd)); res != ResOK {
					return res, 0
				}
				s = rest
				continue
			}
			var res string
			if res, s = t.mnp10Command(c, s); res != "" {
				return res, 0
			}
		case 'S':
			var res string
			if res, s = t.sCommand(s); res != "" {
				return res, 0
			}
		case '&':
			if len(s) == 0 {
				return ResError, 0
			}
			c := upper(s[0])
			if c == 'Z' {
				var res string
				if res, s = t.ampZ(s[1:]); res != ResOK {
					return res, 0
				}
				continue
			}
			n, rest := number(s[1:])
			s = rest
			switch c {
			case 'F':
				// &F, &F0: the factory settings; &F5, &F6: the ETC
				// settings; the others change nothing.
				switch n {
				case 0:
					t.reset()
					t.unlocked(func() { t.M.SetLoopGrant(false) })
				case 5, 6:
					t.etcProfile(n)
				}
			case 'W':
				if res := t.ampW(n); res != ResOK {
					return res, 0
				}
			case 'Y':
				// the profile that ATZ runs: there is one
				if n > 1 {
					return ResError, 0
				}
			case 'D', 'R', 'S':
				// DTR, RTS and DSR: no wires to them
				if n > 3 {
					return ResError, 0
				}
			case 'Q':
				// USRobotics' &Q: 0 and 6 no error correction, 5, 8
				// and 9 error correction
				switch n {
				case 0, 6:
					t.setEC(0)
				case 5, 8, 9:
					t.setEC(ecAuto)
				default:
					return ResError, 0
				}
			case 'T':
				if res := t.ampT(n); res != ResOK {
					return res, 0
				}
			case 'V':
				// &V0: the settings; &V1: the last call's statistics
				// (Rockwell's)
				var lines []string
				switch n {
				case 0:
					lines = t.profile()
				case 1:
					t.unlocked(func() { lines = t.M.RockwellStats() })
				default:
					return ResError, 0
				}
				t.sendLines(lines)
			default:
				return ResError, 0
			}
		case '#':
			if len(s) >= 3 && strings.EqualFold(s[:3], "CID") {
				// #CID: caller ID
				var res string
				if res, s = t.cidCommand(s[3:], true); res != "" {
					return res, 0
				}
				continue
			}
			if len(s) >= 2 && strings.EqualFold(s[:2], "UD") {
				// #UD: Unimodem's diagnostics
				s = s[2:]
				var lines []string
				t.unlocked(func() { lines = t.M.UnimodemDiag(t.diagEnv()) })
				t.sendLines(lines)
				continue
			}
			var res string
			if r, rest, ok := t.hashCommand(s); ok {
				if r == resLater {
					return "", 0
				} else if r != "" {
					return r, 0
				}
				s = rest
				continue
			}
			if res, s = t.zfaxCommand(s); res == resLater {
				return "", 0
			} else if res != "" {
				return res, 0
			}
		case '+':
			// An extended command ends at a ';' or at the end of the
			// line.
			cmd, rest := cutCommand(s)
			if strings.HasPrefix(strings.ToUpper(s), "FCLASS=6#") {
				// (class 6's '#' commands may follow, as on ZyXEL's)
				cmd, rest = s[:8], s[8:]
			}
			if res := t.plusCommand(cmd); res != ResOK {
				return res, 0
			}
			s = rest
		default:
			return ResError, 0
		}
	}
	return ResOK, 0
}

// info sends a line of information text (V.250 6.2.6): the header (S3
// S4, with ATV1 only) once on a command line, then the text and S3 S4.
// The lock is held.
//
//   - text: the line.
func (t *Terminal) info(text string) {
	cr, lf := byte(t.sreg[sCR]), byte(t.sreg[sLF])
	if t.textHead {
		t.textHead = false
		if t.verbose() {
			t.send([]byte{cr, lf})
		}
	}
	t.send([]byte(text))
	t.send([]byte{cr, lf})
}

// sendLines sends the lines of information text of a command (info).
// The lock is held.
//
//   - lines: the lines.
func (t *Terminal) sendLines(lines []string) {
	for _, l := range lines {
		t.info(l)
	}
}

// sCommand runs Sn=v, Sn? or Sn. It returns a result code ("" to go on)
// and the rest of the line.
func (t *Terminal) sCommand(s string) (string, string) {
	n, rest := number(s)
	if n < 0 || n >= len(t.sreg) {
		return ResError, ""
	}
	cvm := n == sCVMTones || n == sCVMRenegs
	switch {
	case strings.HasPrefix(rest, "="):
		// (S44 and S45 of V.cvm are read only)
		v, r := number(rest[1:])
		// (S3, S4 and S5 are characters of 7 bits)
		if v < 0 || v > 255 || cvm || (n >= sCR && n <= sBS && v > 127) {
			return ResError, ""
		}
		t.sreg[n] = v
		if n == sEC && v < len(ecModes) {
			t.setEC(v)
		}
		return "", r
	case strings.HasPrefix(rest, "?"):
		if cvm {
			t.cvmRefresh()
		}
		t.info(fmt.Sprintf("%03d", t.sreg[n]))
		return "", rest[1:]
	}
	return "", rest
}

// cvmRefresh sets S44 and S45 from the report of the V.cvm pump, when
// it has a connection. The lock is held.
func (t *Terminal) cvmRefresh() {
	var r pump.VCVMReport
	t.unlocked(func() { r = t.M.VCVMReport() })
	if r.On {
		t.sreg[sCVMTones], t.sreg[sCVMRenegs] = min(r.TonesRx, 255), min(r.Renegs, 255)
	}
}

// plusCommand runs an extended command: +MS, +ES or +DS, each with
// "=" or "?".
//
//   - s: the command after the '+', to the end of the line.
func (t *Terminal) plusCommand(s string) string {
	u := strings.ToUpper(s)
	if ok, res := t.keptCommand("+" + u); ok {
		return res
	}
	if ok, res := t.countryCommand(u); ok {
		return res
	}
	if arg, ok := strings.CutPrefix(u, "VCID"); ok {
		if res, rest := t.cidCommand(arg, false); res != "" || rest != "" {
			return ResError
		}
		return ResOK
	}
	if arg, ok := strings.CutPrefix(u, "VRID"); ok {
		return t.vridCommand(arg)
	}
	if len(u) >= 3 && u[0] == 'V' && strings.Contains(voiceNames, ","+u[1:3]+",") {
		return t.voiceCommand(u, s, false)
	}
	if arg, ok := strings.CutPrefix(u, "TMO"); ok && !strings.HasPrefix(u, "TMODE") {
		return t.tmo(arg)
	}
	if lines, ok := t.gIdentity(u); ok {
		t.sendLines(lines)
		return ResOK
	}
	switch {
	case strings.HasPrefix(u, "DS44"):
		// +DS44=<direction>,<need>,<C0>,<P1T>,<P1R>,<P2T>,<P2R>,<P3T>,<P3R>
		// (6.6.2/V.250): V.44
		return t.values(u[4:], "+DS44", t.ds44[:], ds44Ranges)
	case strings.HasPrefix(u, "DSZ"):
		// +DSZ=<on>,<dict> (the C++ modem's own): zstd offered in
		// XID, with the dictionary of V.cvm (Annex F/V.cvm)
		return t.values(u[3:], "+DSZ", t.dsz[:], dszRanges)
	case u == "DS" || strings.HasPrefix(u, "DS=") || u == "DS?":
		// +DS=<direction>,<need>,<P1>,<P2> (6.6.1/V.250): V.42bis
		return t.values(u[2:], "+DS", t.ds[:], dsRanges)
	case u == "FCLASS?":
		t.info(t.fclassText())
		return ResOK
	case u == "FCLASS=?":
		t.info("0,1,1.0,2,2.0,6,8")
		return ResOK
	case strings.HasPrefix(u, "FCLASS="):
		var n int
		switch u[7:] {
		case "0", "1", "2", "6", "8":
			n = int(u[7] - '0')
		case "1.0":
			// class 1.0: class 1 with V.34 half-duplex (+F34)
			n = 10
		case "2.0":
			n = 20
		default:
			return ResError
		}
		// (+FPP=0 with a new class, 8.5.1.1 of T.32)
		t.ppOff()
		t.setClass(n)
		return ResOK
	case u == "F34" || strings.HasPrefix(u, "F34=") || u == "F34?":
		// +F34=<maxp>,<minp>,<prefc>[,<maxp2>,<minp2>] (T.31 class 1.0):
		// the primary channel's rates in 2400 bit/s (maxp 0: no V.34),
		// the control channel's (0 any, 1 1200, 2 2400 bit/s)
		return t.values(u[3:], "", t.f34[:], f34Ranges)
	case strings.HasPrefix(u, "F") && !strings.HasPrefix(u, "FCLASS") && !strings.HasPrefix(u, "FAR") &&
		!strings.HasPrefix(u, "FAA") &&
		t.isFax2(s):
		r, _ := t.fax2Command(s)
		return r
	case u == "CBST?":
		t.info(fmt.Sprintf("+CBST: %d,%d,%d", t.cbst[0], t.cbst[1], t.cbst[2]))
		return ResOK
	case u == "CBST=?":
		t.info("+CBST: (0,65,66,68,70,71,75,79,80,81,83),(0,1),(0,1)")
		return ResOK
	case strings.HasPrefix(u, "CBST="):
		// +CBST=<speed>[,<name>[,<ce>]] (27.007 6.7): a V.110 rate on a
		// clear channel, 0 none
		v, ok := numbers(u[5:], 3)
		if !ok || cbstRate(v[0]) < 0 || v[1] > 1 || v[2] > 1 {
			return ResError
		}
		t.cbst = [3]int{v[0], v[1], v[2]}
		return ResOK
	case u == "A8E?":
		t.info(fmt.Sprintf("+A8E: %d,%d,%d,%d", t.a8e[0], t.a8e[1], t.a8e[2], t.a8e[3]))
		return ResOK
	case u == "A8E=?":
		t.info("+A8E: (1,6),(1,5),(0),(0,1)")
		return ResOK
	case strings.HasPrefix(u, "A8E="):
		// +A8E=<v8o>,<v8a>,<v8cf>,<v8b> (V.251): <v8b> 1 is V.8 bis at
		// the start of a data call. (The V.8 reports of <v8o> 6 and
		// <v8a> 5 are not ported: the modem runs V.8 itself.)
		v, ok := numbersKeep(u[4:], t.a8e[:])
		if !ok || (v[0] != 1 && v[0] != 6) || (v[1] != 1 && v[1] != 5) || v[2] != 0 || v[3] > 1 {
			return ResError
		}
		copy(t.a8e[:], v)
		return ResOK
	case strings.HasPrefix(u, "ASVD"):
		// +ASVD=<n> (the C++ modem's own): 1 offers V.61's ASVD in V.8
		// bis (with +A8E's <v8b> 1)
		return t.settingIn(u[4:], "+ASVD", &t.asvd, 1, "(0,1)")
	case strings.HasPrefix(u, "VARCZ"):
		// +VARCZ=<n> (the C++ modem's own): the compression of a V.ARC
		// call: 0 none, 1 V.42bis and V.44 as %C, +DS and +DS44 allow
		// them, 2 V.ARC's LZ as well
		return t.settingIn(u[5:], "+VARCZ", &t.varcz, 2, "(0-2)")
	case strings.HasPrefix(u, "VARCBIS"):
		// +VARCBIS=<mode>,<wires> (the C++ modem's own, as BinModem's):
		// V.ARC offered in V.8 bis and V.8 when +MS names another
		// modulation: <mode> 0 not, 1 multicarrier, 2 QAM, 3 PCM;
		// <wires> 1 one pair of wires (the bit of the block)
		return t.values(u[7:], "+VARCBIS", t.varcbis[:], varcbisRanges)
	case strings.HasPrefix(u, "VARC"):
		return t.varcCommand(u[4:])
	case strings.HasPrefix(u, "DSVD"):
		// +DSVD=<n> (the C++ modem's own): 1 offers V.70's DSVD in V.8
		// bis (with +A8E's <v8b> 1)
		return t.settingIn(u[4:], "+DSVD", &t.dsvd, 1, "(0,1)")
	case u == "CVM?":
		t.info(fmt.Sprintf("+CVM: %d,%d,%d", t.cvm[0], t.cvm[1], t.cvm[2]))
		// while connected: the figures of the connection
		var r pump.VCVMReport
		t.unlocked(func() { r = t.M.VCVMReport() })
		if r.On {
			t.info(fmt.Sprintf("+CVM: %d,%d,%d,%d,%d.%d,%d,%d,%s,%d,%d", r.RawTx, r.RawRx,
				r.CodedTx, r.CodedRx, r.SymTenths/10, r.SymTenths%10, r.TonesTx, r.TonesRx,
				[3]string{"1/2", "3/4", "7/8"}[r.CodeRate%3], r.Renegs, r.Erasures))
		}
		return ResOK
	case u == "CVM=?":
		t.info("+CVM: (0-63),(8000,16000),(0,1)")
		return ResOK
	case strings.HasPrefix(u, "CVM="):
		// +CVM=<modes>,<rate>,<report> (Table 12-1/V.cvm)
		v, ok := numbersKeep(u[4:], t.cvm[:])
		if !ok || v[0] > 63 || (v[1] != 8000 && v[1] != 16000) || v[2] > 1 {
			return ResError
		}
		copy(t.cvm[:], v)
		return ResOK
	case u == "B2?":
		t.info(fmt.Sprintf("+B2: %d", t.b2))
		return ResOK
	case u == "B2=?":
		t.info("+B2: (0,5,7,9)")
		return ResOK
	case strings.HasPrefix(u, "B2="):
		// +B2=<b2>: the link layer on a clear channel, as CAPI numbers
		// its B2 protocols: 0 X.75, 5 PPP, 7 the link of the modem, 9
		// V.120
		v, ok := numbers(u[3:], 1)
		if !ok || (v[0] != 0 && v[0] != 5 && v[0] != 7 && v[0] != 9) {
			return ResError
		}
		t.b2 = v[0]
		return ResOK
	case u == "FAA?":
		t.info(fmt.Sprintf("%d", t.faa))
		return ResOK
	case u == "FAA=?":
		t.info("0,1")
		return ResOK
	case strings.HasPrefix(u, "FAA="):
		v, ok := numbers(u[4:], 1)
		if !ok || v[0] > 1 {
			return ResError
		}
		t.faa = v[0]
		return ResOK
	case u == "FAR?":
		t.info(fmt.Sprintf("%d", t.far))
		return ResOK
	case u == "FAR=?":
		t.info("0,1")
		return ResOK
	case strings.HasPrefix(u, "FAR="):
		v, ok := numbers(u[4:], 1)
		if !ok || v[0] > 1 {
			return ResError
		}
		t.far = v[0]
		return ResOK
	case len(u) >= 4 && faxCommands[u[:3]].values != "":
		fc := faxCommands[u[:3]]
		if u[3:] == "=?" {
			t.info(fc.values)
			return ResOK
		}
		v, ok := numbers(strings.TrimPrefix(u[3:], "="), 1)
		if !ok || u[3] != '=' || (t.fclass != 1 && t.fclass != 10) {
			return ResError
		}
		// It runs at the end of the line (execute).
		t.faxCmd = &faxCommand{fc.cmd, v[0]}
		return ResOK
	case strings.HasPrefix(u, "MV18"), strings.HasPrefix(u, "MBAUDOT"):
		return t.textCommand(s)
	case strings.HasPrefix(u, "T"):
		return t.tCommand(u)
	case strings.HasPrefix(u, "PMHR"):
		return t.pmhr(u[4:])
	case strings.HasPrefix(u, "PMHT"):
		return t.setting(u[4:], "+PMHT", &t.mohTimer, 13)
	case strings.HasPrefix(u, "PMH"):
		return t.setting(u[3:], "+PMH", &t.mohOff, 1)
	case strings.HasPrefix(u, "PIG"):
		return t.setting(u[3:], "+PIG", &t.pig, 1)
	case strings.HasPrefix(u, "PCW"):
		return t.setting(u[3:], "+PCW", &t.pcw, 2)
	case u == "MS?":
		if name := pump.MSName(t.modul); name != "" {
			t.info("+MS: " + name)
		}
		return ResOK
	case strings.HasPrefix(u, "MS="):
		// +MS=<modulation>[,<automode>[,<min rate>[,<max rate>]]]
		name, rest, _ := strings.Cut(u[3:], ",")
		id, ok := pump.ByName(name)
		if !ok {
			return ResError
		}
		auto, rest, _ := strings.Cut(rest, ",")
		v, _ := numbers(rest, 2)
		t.modul = id
		t.sreg[sDP] = pump.MSCode(id)
		// a 2W name: the bit of one pair of wires in V.ARC's block
		t.msTwoWire = id.IsVARC() && strings.HasSuffix(name, "2W")
		t.sreg[sAutomode] = map[bool]int{true: 1, false: 0}[auto != "0"]
		t.minRate, t.maxRate = v[0], v[1]
		return ResOK
	}
	return ResError
}

// setting runs "=?", "?" or "=<n>" of an extended command that keeps
// one number from 0 to max.
//
//   - s: what follows the name of the command.
//   - name: the name, with its '+', for the answers.
//   - v: the value.
//   - max: the highest value.
func (t *Terminal) setting(s, name string, v *int, max int) string {
	return t.settingIn(s, name, v, max, fmt.Sprintf("(0-%d)", max))
}

// valueRange is the lowest and the highest value of one field of an
// extended command.
type valueRange struct{ lo, hi int }

// The ranges of +VARCBIS and +VARC (the baud of +VARC is 0 or 250 to
// 128000: varcCommand).
var (
	varcbisRanges = []valueRange{{0, 3}, {0, 1}}
	varcRanges    = []valueRange{{0, 128000}, {0, 99}, {0, 24}}
)

// varcCommand runs +VARC (the C++ modem's own, as BinModem's): what a
// V.ARC/QAM or V.ARC/PCM call asks the far end to send with, <baud>
// (the nearest speed that the mode has), <code> the percentage of each
// codeword that is data, <bits> a symbol; 0 leaves each to the modem.
//
//   - s: what follows the name of the command.
func (t *Terminal) varcCommand(s string) string {
	if s == "=?" {
		t.info("+VARC: (0,250-128000),(0-99),(0-24)")
		return ResOK
	}
	keep := t.varcAsk
	r := t.values(s, "+VARC", t.varcAsk[:], varcRanges)
	if b := t.varcAsk[0]; b != 0 && b < 250 {
		t.varcAsk = keep
		return ResError
	}
	return r
}

// The defaults and the ranges of +DS and +DS44, as the C++ modem has
// them: both directions, no need, and our largest parameters.
var (
	dsDefault = [4]int{3, 0, compress.V42bisMaxCodewords, compress.V42bisMaxString}
	dsRanges  = []valueRange{{0, 3}, {0, 1}, {512, 65535}, {6, 250}}
	f34Ranges = []valueRange{{0, 14}, {0, 14}, {0, 2}, {0, 14}, {0, 14}}
	// f34Default is +F34 at the start: V.34 to 33600 bit/s.
	f34Default  = [5]int{14, 1, 0, 14, 1}
	ds44Default = [9]int{3, 0, 0, compress.V44MaxCodewords, compress.V44MaxCodewords,
		compress.V44MaxString, compress.V44MaxString, compress.V44MaxHistory, compress.V44MaxHistory}
	dszRanges  = []valueRange{{0, 1}, {0, 1}}
	ds44Ranges = []valueRange{{0, 3}, {0, 1}, {0, 1}, {256, 65535}, {256, 65535}, {32, 255}, {32, 255},
		{512, 65535}, {512, 65535}}
)

// dteDirs returns the <direction> of +DS or +DS44 (bit 0: what the DTE
// sends) as the directions of the link (link.Config.Comp: bit 0 what we
// receive).
func dteDirs(direction int) int { return direction&1<<1 | direction>>1&1 }

// values runs "=?", "?" or "=<n>,..." of an extended command that keeps
// one number for each field. An empty field keeps its value.
//
//   - s: what follows the name of the command.
//   - name: the name, with its '+', for the answers ("": the values
//     alone, as +F34? gives them).
//   - v: the values.
//   - ranges: the range of each value.
func (t *Terminal) values(s, name string, v []int, ranges []valueRange) string {
	var b strings.Builder
	switch {
	case s == "=?":
		for i, r := range ranges {
			sep := "-"
			if r.hi == r.lo+1 {
				sep = ","
			}
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "(%d%s%d)", r.lo, sep, r.hi)
		}
	case s == "?":
		for i, n := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(n))
		}
	case strings.HasPrefix(s, "="):
		n, ok := numbersKeep(s[1:], v)
		if !ok {
			return ResError
		}
		for i, r := range ranges {
			if n[i] < r.lo || n[i] > r.hi {
				return ResError
			}
		}
		copy(v, n)
		return ResOK
	default:
		return ResError
	}
	if name != "" {
		name += ": "
	}
	t.info(name + b.String())
	return ResOK
}

// settingIn is setting with the range that "=?" shows.
//
//   - rng: the range, as "(0,1)".
func (t *Terminal) settingIn(s, name string, v *int, max int, rng string) string {
	switch {
	case s == "=?":
		t.info(fmt.Sprintf("%s: %s", name, rng))
	case s == "?":
		t.info(fmt.Sprintf("%s: %d", name, *v))
	case strings.HasPrefix(s, "="):
		n, ok := numbers(s[1:], 1)
		if !ok || n[0] > max {
			return ResError
		}
		*v = n[0]
	default:
		return ResError
	}
	return ResOK
}

// pmhr runs +PMHR[=<s>]: in the online command state of a V.92 call,
// it asks the remote to go on hold for s seconds (10 when not given).
// The lock is held.
//
//   - s: what follows "+PMHR".
func (t *Terminal) pmhr(s string) string {
	secs := 10
	if strings.HasPrefix(s, "=") {
		n, ok := numbers(s[1:], 1)
		if !ok {
			return ResError
		}
		secs = n[0]
	} else if s != "" {
		return ResError
	}
	if t.online {
		return ResError
	}
	// (The modem's lock is taken after ours is let go: Process takes
	// them in the other order.)
	t.mu.Unlock()
	err := t.M.RequestHold(secs)
	t.mu.Lock()
	if err != nil {
		return ResError
	}
	return ResOK
}

// upper returns the upper case of an ASCII letter.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// number reads a decimal number at the start of s (0 if there is
// none) and returns it and the rest of s.
func number(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, s
	}
	n, _ := strconv.Atoi(s[:i])
	return n, s[i:]
}

// numbers reads n decimal numbers separated by commas at the start of
// s, and ignores the rest. A number that is not there is 0. It returns
// false when s does not start with a number.
//
//   - s: the values of an extended command, after the "=".
//   - n: the count of numbers to read (at most 3).
func numbers(s string, n int) ([3]int, bool) {
	var v [3]int
	ok := s != "" && s[0] >= '0' && s[0] <= '9'

	for i := range n {
		if i > 0 {
			if !strings.HasPrefix(s, ",") {
				break
			}
			s = s[1:]
		}
		v[i], s = number(s)
	}
	return v, ok
}

// numbersKeep reads numbers separated by commas, one for each value of
// old: an empty field keeps the old value. It returns false for a
// field that is not a number, or for too many fields.
//
//   - s: the text after the '='.
//   - old: the values now.
func numbersKeep(s string, old []int) ([]int, bool) {
	v := append([]int(nil), old...)
	fields := strings.Split(s, ",")
	if len(fields) > len(v) {
		return nil, false
	}
	for i, f := range fields {
		if f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return nil, false
		}
		v[i] = n
	}
	return v, true
}

// cbstRate returns the user rate of a +CBST speed: 0 for none, -1 for
// a speed that is not in the list.
func cbstRate(speed int) int {
	r, ok := map[int]int{0: 0, 65: 300, 66: 1200, 68: 2400, 70: 4800, 71: 9600, 75: 14400,
		79: 19200, 80: 28800, 81: 38400, 83: 56000}[speed]
	if !ok {
		return -1
	}
	return r
}

// cbstFrameRate returns the V.110 rate of the frames for +CBST: the
// asynchronous 14400 and 28800 bit/s go on 19200's and 38400's (RA0,
// Table 8/V.110), else the user rate.
//
//   - c: the values of +CBST.
func cbstFrameRate(c [3]int) int {
	r := cbstRate(c[0])
	if c[1] == 0 {
		switch r {
		case 14400:
			return 19200
		case 28800:
			return 38400
		}
	}
	return max(r, 0)
}
