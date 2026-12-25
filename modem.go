// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package dmodem is a softmodem in pure Go: the Go port of D-Modem.
//
// A Modem serves one telephone line. The host gives it the received
// line samples, 20 ms at a time, and sends the samples that it gives
// back. The host connects the data side (the DTE) with Write and Read.
// In command mode the DTE side takes AT commands (package at); online,
// it carries the data of the call.
//
// For a PBX the host calls Answer or Dial itself and needs no AT
// commands.
//
// After the data pump connects, the link layer (package link) runs V.42
// error correction with V.42bis compression when the other modem has
// them, else plain characters.
package dmodem

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/D-Modem/dmodem-go/country"
	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/g711"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
	"github.com/D-Modem/dmodem-go/t38"
	"github.com/D-Modem/dmodem-go/v54"
	"github.com/D-Modem/dmodem-go/varc"
)

// State is the state of the line.
type State int

// The states.
const (
	Idle       State = iota // on hook, command mode
	Connecting              // the handshake runs
	Online                  // data mode
)

// EventKind is the kind of an Event.
type EventKind int

// The event kinds. They match the event kinds of the D-PBX media bus.
const (
	EvProgress   EventKind = 1 // a step of the handshake, for the log
	EvConnect    EventKind = 2 // the modems are connected
	EvDisconnect EventKind = 3 // the call is over
	EvStats      EventKind = 4 // statistics: key=value pairs
	EvFax        EventKind = 5 // a class 1 result: Text is OK, CONNECT, NO CARRIER, ERROR or +FCERROR
	EvTest       EventKind = 6 // a result of a loop test: Text is OK, CONNECT or ERROR
)

// Event is a change of the call for the host.
type Event struct {
	Kind EventKind
	// Text is the CONNECT line, the reason of a disconnect, or the
	// statistics.
	Text string
	// Rate is the receive rate in bit/s of a Connect.
	Rate int
	// Modulation is the modulation of a Connect.
	Modulation pump.ID
	// TextMode is the text telephone of a Connect in a text pump (as
	// pump.Runtime.TextMode), 0 when none.
	TextMode pump.ID
	// Protocol and Compression are the error correction and the
	// compression of a Connect: "LAPM" or "NONE", "V42bis" or "NONE".
	Protocol, Compression string
	// TxRate is the transmit rate in bit/s of a Connect, and CompDirs
	// the directions of its compression: bit 0 our decoder, bit 1 our
	// encoder.
	TxRate, CompDirs int
	// UpID is the modulation that came up in a Connect, when the pump
	// tells it (V.90 in the V.34 pump, for example); 0 when it is
	// Modulation.
	UpID pump.ID
	// Lines are the lines that come before the result of an EvTest
	// (the bit errors of the self-test).
	Lines []string
	// Timer tells that the S18 timer ended the test of an EvTest: the
	// DTE sees the result only in command mode.
	Timer bool
	// Data tells that the Connect ends an adaptive answer (SetAdaptive)
	// that found a data caller: DATA comes before CONNECT.
	Data bool
	// V8CM and V8JM are the octets of V.8's CM and JM of a Connect, nil
	// when V.8 did not complete (V.251's +A8M).
	V8CM, V8JM []byte
	// Caller tells that the modem called (a Connect).
	Caller bool
	// ETC tells that ETC is on in a Connect (CONNECT shows /ETC).
	ETC bool
	// Sync tells that a Connect is in the synchronous access mode of
	// V.80: the DTE sends in-band commands, not an escape sequence.
	Sync bool
	// Held tells that a Disconnect ended the carrier of the
	// synchronous access mode of V.80: the line stays off hook until
	// the DTE hangs up (8.8.4.3/V.80).
	Held bool
}

// Config is the configuration of a Modem.
type Config struct {
	// Law is the G.711 law of ProcessG711. 0 means mu-law.
	Law g711.Law
	// SampleRate is the samples a second of Process. 0 means 8000. At
	// 48000, 96000 or 192000 Hz the line is a bare pair (wideband):
	// V.wb is the only modulation, with no call progress, as on a
	// leased line. ProcessG711 is for 8000 Hz only.
	SampleRate int
	// Modulation is the fastest modulation to use. 0 means V.22bis.
	// An answerer that starts with V.22bis falls back to V.21 and
	// Bell 103 (automode).
	Modulation pump.ID
	// Automode lets V.32 and V.32bis fall back to V.22bis, V.21 and
	// V.23 when the other modem does not do V.32: the answerer after 3 s
	// without AA, the caller on V.22's unscrambled ones or an FSK mark.
	Automode bool
	// MinRate and MaxRate limit the rates of V.32bis, V.FC, HST, V.26 ter,
	// V.26 bis and the leased line in bit/s (the rates of AT+MS). 0
	// means no limit.
	MinRate, MaxRate int
	// ClearLine tells that the calls are on a clear 64 kbit/s channel
	// (a SIP call in CLEARMODE, a PBX's call with a digital bearer): a
	// data call runs the clear channel pump, whatever the modulation.
	ClearLine bool
	// Relay, when not nil, is the host's relay of the calls (V.150.1's
	// modem relay, for example over SIP): a data call runs the relay
	// pump, which moves its octets to and from the host, whatever the
	// modulation.
	Relay pump.RelayLine
	// Voice, when not nil, is the voice path of the calls with speech:
	// a V.61 call (+MS=V61, ASVD) then offers voice plus data, and a
	// DSVD call (+DSVD) has a voice channel beside its data channel.
	// It is called from Process: it must not block.
	Voice pump.VoicePath
	// VoiceWaits tells that a DSVD call with Voice opens no voice
	// channel itself: it takes the one that the other modem opens (a
	// PBX that calls an extension when the caller asks for voice).
	VoiceWaits bool
	// OnEvent, when not nil, gets each event. It is called from
	// Process: it must not block.
	OnEvent func(Event)
	// OnData, when not nil, gets the received data in place of Read.
	// It is called from Process: it must not block, and it must copy
	// the bytes that it keeps.
	OnData func(b []byte)
	// OnVoiceRead, when not nil, gives the voice engine the DTE's next
	// octet, and false when there is none now (voicemode.go). It is
	// called from Process, with the lock of the modem held.
	OnVoiceRead func() (byte, bool)
	// Link is the configuration of the link layer. Nil means
	// link.DefaultConfig: V.42 and V.42bis when the other modem has
	// them.
	Link *link.Config
	// Log, when not nil, gets the debug lines of the modem.
	Log func(format string, args ...any)
}

// hstSwitchDelay is the time in samples from the change of the link to
// HST to the start of the HST pump: the pause of a Courier after its
// DM (50 ms), and room for the delay of the line. The flags of the link
// go on until then.
const hstSwitchDelay = 400

// hstRates are the forward rates of HST in bit/s, from bit 2 of the
// offer in the XID (link.Config.HST).
var hstRates = [...]int{4800, 7200, 9600, 12000, 14400, 16800}

// hangupGrace is the longest time in samples that a hang-up waits for
// the link to release (LAPM's DISC and UA).
const hangupGrace = 8000

// ErrClosed tells that the modem is closed.
var ErrClosed = errors.New("dmodem: closed")

// Modem is one softmodem. Process runs on one goroutine; Write, Read
// and the call control can run on others.
type Modem struct {
	cfg Config

	mu    sync.Mutex
	cond  *sync.Cond // signals data for Read and the end of a call
	state State
	pump  pump.Pump
	cur   pump.ID // the modulation of pump
	clock int64   // the time of the line in 1/8000 s, for the guard times
	// clockFrac is the rest of the clock at other sample rates, in
	// units of 1/(8000 rate) s.
	clockFrac int64
	rt        pump.Runtime
	caller    bool
	link      link.Link
	lcfg      link.Config
	owner     linkOwner
	txq       txQueue // the data of the DTE to send
	rxBuf     []byte  // received data not read yet
	endAt     int64   // >0: the hang-up ends the call at this clock
	// pumpEnd is the clock up to which the pump may run to end the
	// call (V.34's cleardown).
	pumpEnd int64
	endWhy  string    // the reason of that end
	stats   callStats // the statistics of the last call (stats.go)
	// hstAt is the clock at which the HST pump replaces V.22bis, after
	// both sides offered HST in the XID (0: none).
	hstAt  int64
	closed bool
	lin    [2][]int16 // the linear buffers of ProcessG711
	fclass int        // the service class of the next call: 0 data, 1 fax class 1, 10 class 1.0, 2 or 20 class 2, 6 class 6
	f34    [2]int     // class 1.0: the primary channel's highest and lowest rates, in 2400 bit/s
	fax    faxEngine  // the fax engine of a fax call (class 1 or 2)
	c2set  fax.Class2Settings
	// c2session and c2hangup keep the last class 2 session and hangup
	// status (+FCS?, +FHS?) after the call.
	c2session [8]int
	c2set2    bool // c2session is set
	c2hangup  int
	c2ps      int               // +FPS as the class 2 engine set it, -1 none since taken
	ad        adaptState        // the adaptive answer (adapt.go)
	number    string            // the dial string of call progress (dial.go)
	held      bool              // call progress holds the line after a ';'
	dial      pump.DialSettings // the settings of call progress
	S         Registers
	loop      loopState     // V.54's loop test (loop.go)
	m10       mnp10State    // MNP 10 (mnp10.go)
	nat       nationalState // the country and its rules (national.go)
	sync      syncState     // the synchronous access mode of V.80 (sync.go)
	etc       etcState      // ETC (etc.go)
	zsec      zyxelSec      // ZyXEL's type 2 security (zsec.go)
	cid       callerID      // caller ID (callerid.go)
	v         voiceMode     // the voice mode (voicemode.go)
	// loop3: the call is loop 3 (AT&T1, AT&T8, +TAL=1), whose pump
	// hears its own signal through l3buf.
	loop3 bool
	l3buf []int16
	l3in  []int16

	// t38 is the T.38 setting of a fax call: the engine takes it when
	// it starts (T38Start can come before).
	t38 struct {
		on       bool
		tx       func(p *t38.IFP)
		maxData  int
		localTCF bool
	}
}

// Registers are the S-registers that the phase 1 modem uses.
type Registers struct {
	WaitCarrier int // S7: the time limit of the handshake in seconds
	CarrierLoss int // S10: the carrier loss that ends a call in tenths of a second
	// PcmEnd is S117: the end of V.90 and V.92 that we take, 0 either,
	// 1 the digital modem only, 2 the analogue modem only.
	PcmEnd int
	// ZyxPeer is S115 1: V.32bis and ZyX send ZyXEL's peer markers, and
	// the remote's decide between ZyX and V.32bis.
	ZyxPeer bool
	// MohT1 is the T1 code of V.92's modem-on-hold that we grant
	// (+PMHT, Table 33/V.92: 1 is 10 s ... 12 is 16 min, 13 no limit),
	// 0 to deny a hold (+PMH=1).
	MohT1 int
	// TestTimer is S18: the time limit of a loop test in seconds, 0
	// for none.
	TestTimer int
	// Text has the settings of the text telephones (+MV18S, +MV18AM,
	// +MBAUDOT). The zero value means pump.DefaultTextSettings.
	Text pump.TextSettings
	// Leased is AT&L1: the line is a leased line. Loop 3 needs it.
	Leased bool
	// Dial has the settings of call progress (dial.go).
	Dial DialSettings
	// LineAnswers tells that the line tells when the far end answers
	// (SIP: LineAnswered). A voice dial on another line takes the end
	// of the ringing tone as the answer (+VRA, +VRN).
	LineAnswers bool
	// V110 is the user rate of V.110 on a clear channel (the frame
	// rate of +CBST), 0 for none: 64 kbit/s, or the caller's rate for
	// an answerer.
	V110 int
	// V110Sync is +CBST's <name> 1: V.110 carries the link of B2 (else
	// the characters of the DTE through the link of the modem).
	V110Sync bool
	// B2 is the link layer on a clear channel (+B2): the link of the
	// modem (the zero value), X.75, PPP or V.120.
	B2 link.B2
	// V8bis is +A8E's <v8b>: V.8 bis before V.8 at the start of a data
	// call (V.34, V.90, V.91, V.92, K56flex, x2).
	V8bis bool
	// ASVD is +ASVD: V.8 bis offers and chooses V.61's ASVD (with
	// V8bis), and the call goes on in V.61.
	ASVD bool
	// DSVD is +DSVD: V.8 bis offers and chooses V.70's DSVD (with
	// V8bis), and the link is the multiplexer of V.76 after V.8.
	DSVD bool
	// Quirks is +QRK: the quirks of the line's equipment that the pumps
	// work around. It starts at DMODEM_QUIRKS.
	Quirks pump.Quirks
	// VARCZ is +VARCZ, the compression of a V.ARC call: 0 none, 1
	// V.42bis and V.44 as Config.Link allows them, 2 V.ARC's LZ as
	// well (the default).
	VARCZ int
	// VARCBis is +VARCBIS's <mode>: the mode of V.ARC that V.8 bis and
	// V.8 offer when the modulation is not V.ARC: 0 none, 1
	// multicarrier (VARC), 2 QAM (VARCQ), 3 PCM (VARCP).
	VARCBis int
	// VARCBisWires is +VARCBIS's <wires>: the bit of one pair of wires
	// in V.ARC's block when the modulation is not V.ARC.
	VARCBisWires bool
	// MSTwoWire tells that +MS named a mode of V.ARC on one pair of
	// wires (VARC2W, VARCQ2W, VARCP2W): the bit in V.ARC's block.
	MSTwoWire bool
	// VARCAsk is +VARC: the baud, the code (the percentage of each
	// codeword that is data) and the bits a symbol that a V.ARC/QAM or
	// V.ARC/PCM call asks the far end to send with; 0 leaves each to
	// the modem.
	VARCAsk [3]int
	// ETC is S116, the ETC flags of 3Com's cards (etc.go), and EF is
	// AT+EF, the set of its transmit filter (0 to 10).
	ETC, EF int
	// Security is ZyXEL's type 2 security of an answered call (AT*G3
	// to AT*G5, zsec.go), 0 for none. Passwords are the user passwords
	// (AT*H0= to AT*H9=). CR and BS are the end of a password or a
	// number (S3) and the erase of a character (S5).
	// Stored are the stored numbers (AT&Z0= to AT&Z9=): the call back
	// of AT*G4 goes to that of the slot of the password.
	Security  int
	Passwords [ZSecSlots]string
	Stored    [ZSecSlots]string
	CR, BS    byte
	// V34Aux is AT*S1: V.34 asks for its auxiliary channel
	// (pump.Config.V34Aux).
	V34Aux bool
	// DSNeed and DS44Need are the <compression_negotiation> of +DS
	// and +DS44: the call ends when the link comes up without V.42bis
	// (or V.44) in the directions that Config.Link asks for.
	DSNeed, DS44Need bool
	// ZDES is S102, the encryption of ZyXEL on X.75 and V.120
	// (link.Config.ZDES), and ZKey the key of ATCK (link.ZDESKey).
	ZDES int
	ZKey [16]byte
	// CVMModes is +CVM's <modes>: the modes of V.cvm that the DTE
	// allows (1 robust, 2 narrowband, 4 wideband, 8 8-DPSK, 16 the
	// amplitude rings, 32 parametric), 0 for all.
	CVMModes int
	// MNP10Start is *H for the call that we dial: 1 the call starts at
	// V.22, 2 at V.32bis 4800 bit/s, and MNP 10 climbs from there; 0
	// the call starts as usual.
	MNP10Start int
}

// New makes a Modem in the Idle state.
func New(cfg Config) *Modem {
	if cfg.Modulation == 0 {
		cfg.Modulation = pump.V22bis
	}
	if cfg.Law == 0 {
		cfg.Law = g711.ULaw
	}
	m := &Modem{cfg: cfg, S: Registers{WaitCarrier: 60, CarrierLoss: 7, MohT1: 5, VARCZ: 2, EF: EFDefault}}
	var bad []string
	if m.S.Quirks, bad = pump.QuirksFromEnv(); len(bad) > 0 {
		m.logf("quirks: DMODEM_QUIRKS: not a quirk: %s", strings.Join(bad, ","))
	}
	m.lcfg = link.DefaultConfig()
	if cfg.Link != nil {
		m.lcfg = *cfg.Link
	}
	m.cond = sync.NewCond(&m.mu)
	m.owner.m = m
	m.loop.t = v54.New()
	m.link.Log = cfg.Log
	m.nat.c = country.Default()
	return m
}

// varcMethods returns the compression that a V.ARC call offers
// (varc.Z*): V.42bis and V.44 at level 1 or more where the link allows
// them (%C, +DS, +DS44), and V.ARC's LZ at level 2.
//
//   - level: +VARCZ (0 to 2).
//   - lc: the configuration of the link.
func varcMethods(level int, lc *link.Config) byte {
	var z byte
	comp42 := lc.Comp42
	if lc.Comp42|lc.Comp44 == 0 {
		// (as link.Init: V.42bis in the directions of Comp)
		comp42 = lc.Comp
	}
	if level >= 1 && comp42 != 0 {
		z |= varc.ZV42bis
	}
	if level >= 1 && lc.Comp44 != 0 {
		z |= varc.ZV44
	}
	if level >= 2 {
		z |= varc.ZLZ
	}
	return z
}

// varcModes are the modes of V.ARC by +VARCBIS's <mode>.
var varcModes = [...]pump.ID{0, pump.VARC, pump.VARCQ, pump.VARCP}

// varcRuntime sets what V.8 bis, V.8 and the V.ARC pump take of V.ARC:
// the mode offered (the modulation when it is V.ARC, else +VARCBIS's),
// the bit of one pair of wires, the compression, and +VARC. Only a data
// call offers V.ARC. The lock is held.
//
//   - id: the modulation of the call.
//   - lc: the configuration of the link.
func (m *Modem) varcRuntime(id pump.ID, lc link.Config) {
	m.rt.VARCOffer, m.rt.VARCWires = 0, false
	if m.fclass != 0 || m.S.Leased || m.cfg.Relay != nil || m.clearChannel() {
		return
	}
	switch {
	case id.IsVARC():
		m.rt.VARCOffer, m.rt.VARCWires = id, m.S.MSTwoWire
	case m.S.VARCBis > 0 && m.S.VARCBis < len(varcModes):
		m.rt.VARCOffer, m.rt.VARCWires = varcModes[m.S.VARCBis], m.S.VARCBisWires
		m.rt.VARCZ = varcMethods(m.S.VARCZ, &lc)
	}
	a := m.S.VARCAsk
	m.rt.VARCBaud, m.rt.VARCCode, m.rt.VARCBits = uint32(a[0]), byte(a[1]), byte(a[2])
}

// Logf writes one debug line to Config.Log, for the layers over the
// modem (the AT commands). It does not take the lock.
//
//   - format, args: the line, as fmt.Sprintf takes them.
func (m *Modem) Logf(format string, args ...any) { m.logf(format, args...) }

// logf writes one debug line.
func (m *Modem) logf(format string, args ...any) {
	if m.cfg.Log != nil {
		m.cfg.Log(format, args...)
	}
}

// State returns the state of the line.
func (m *Modem) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// SetLink sets the configuration of the link layer of the next call.
func (m *Modem) SetLink(cfg link.Config) {
	m.mu.Lock()
	m.lcfg = cfg
	m.mu.Unlock()
}

// LinkConfig returns the configuration of the link layer of the next
// call.
func (m *Modem) LinkConfig() link.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lcfg
}

// SetModulation sets the fastest modulation of the next call, the
// automode fallback (Config.Automode) and the limits of the rate in
// bit/s (0: no limit).
func (m *Modem) SetModulation(id pump.ID, automode bool, minRate, maxRate int) {
	m.mu.Lock()
	m.cfg.Modulation = id
	m.cfg.Automode = automode
	m.cfg.MinRate, m.cfg.MaxRate = minRate, maxRate
	m.mu.Unlock()
}

// faxEngine is a fax engine in the place of the pump: class 1 or 2.
type faxEngine interface {
	Process(in, out []int16) fax.Class1Status
	T38Start(tx func(p *t38.IFP), maxData int, localTCF bool)
	T38Stop()
	T38Rx(p *t38.IFP)
	T38Lost()
}

// SetFaxClass sets the service class of the next call (AT+FCLASS): 0
// data, 1 fax class 1 (T.31), 10 class 1.0 (T.31 with V.34
// half-duplex, SetF34), 2 or 20 fax class 2 or 2.0 (T.32). In
// class 1 the DTE runs T.30 with FaxCommand; in class 2 the modem runs
// T.30 and the DTE gives Fax2Command. Its data goes through Write and
// Read.
func (m *Modem) SetFaxClass(class int) {
	m.mu.Lock()
	m.fclass = class
	m.mu.Unlock()
}

// SetF34 sets the primary channel's rates of a class 1.0 call (+F34).
//
//   - maxp, minp: the highest and lowest rates in units of 2400 bit/s
//     (maxp 0: no V.34).
func (m *Modem) SetF34(maxp, minp int) {
	m.mu.Lock()
	m.f34 = [2]int{maxp, minp}
	m.mu.Unlock()
}

// SetClass2 sets the class 2 settings of the next call.
func (m *Modem) SetClass2(s fax.Class2Settings) {
	m.mu.Lock()
	m.c2set = s
	m.mu.Unlock()
}

// FaxCommand runs a class 1 command in a fax call. It returns 1 when it
// started (an EvFax event gives its result; the bytes that the DTE
// writes go to the command until then), 0 when it is done (OK), -1 for
// ERROR (no fax call, or a bad parameter).
func (m *Modem) FaxCommand(cmd fax.Class1Cmd, param int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	c1, ok := m.fax.(*fax.Class1)
	if !ok {
		return -1
	}
	return c1.Command(cmd, param)
}

// Fax2Command runs a class 2 command in a fax call, as FaxCommand does
// for class 1: 1 when it started (an EvFax event gives its result), -1
// for ERROR.
//
//   - cmd: the command.
//   - param: +FET's value.
//   - s: the DTE's class 2 settings now.
func (m *Modem) Fax2Command(cmd fax.Class2Cmd, param int, s fax.Class2Settings) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	c2, ok := m.fax.(*fax.Class2)
	if !ok {
		return -1
	}
	return c2.Command(cmd, param, s)
}

// Fax2Info returns the last class 2 session (+FCS?; set tells that
// there is one), the hangup status (+FHS?; -1 for none), and +FPS as
// the engine set it since the last call (a PRI-Q: 5; -1 for none).
func (m *Modem) Fax2Info() (session [8]int, set bool, hangup, ps int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c2, ok := m.fax.(*fax.Class2); ok {
		m.keepFax2(c2)
	}
	ps, m.c2ps = m.c2ps, -1
	return m.c2session, m.c2set2, m.c2hangup, ps
}

// keepFax2 keeps the session and hangup status of the class 2 engine.
// The lock is held.
func (m *Modem) keepFax2(c2 *fax.Class2) {
	s, set, h, ps := c2.Info()
	if ps >= 1 {
		m.c2ps = ps
	}
	if set {
		m.c2session, m.c2set2 = s, true
	}
	if h >= 0 {
		m.c2hangup = h
	}
}

// TakeInput takes the bytes that the DTE wrote and the modem did not
// send: after a class 1 command, the commands that followed its data.
func (m *Modem) TakeInput() []byte {
	n := m.txq.Len()
	b := make([]byte, n)
	return b[:m.txq.Read(b)]
}

// Answer starts the answering handshake at the next Process.
func (m *Modem) Answer() { m.start(false) }

// Dial starts the calling handshake at the next Process. The host makes
// the call itself (for example with SIP); the modem starts as soon as
// the call is up.
func (m *Modem) Dial() { m.start(true) }

// start makes the first pump of a call.
func (m *Modem) start(caller bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startLocked(caller)
}

// rate returns the samples a second of Process.
func (m *Modem) rate() int {
	if m.cfg.SampleRate == 0 {
		return 8000
	}
	return m.cfg.SampleRate
}

// wideband tells that the line runs above the rates of the voice band:
// only V.wb runs there, with no call progress.
func (m *Modem) wideband() bool { return m.rate() > 9600 }

// tick moves the clock on by n samples of Process. The clock counts in
// units of 1/8000 s at all sample rates, so that the timers of the
// modem stay right. The lock is held.
func (m *Modem) tick(n int) {
	if m.rate() == 8000 {
		m.clock += int64(n)
		return
	}
	m.clockFrac += int64(n) * 8000
	m.clock += m.clockFrac / int64(m.rate())
	m.clockFrac %= int64(m.rate())
}

// startLocked is start with the lock held.
func (m *Modem) startLocked(caller bool) {
	if m.wideband() {
		m.startWideband(caller)
		return
	}
	if caller && !m.dialRules() {
		return
	}
	m.caller = caller
	m.loop3, m.l3buf = false, m.l3buf[:0]
	m.rt = pump.Runtime{V32Automode: m.cfg.Automode, ALaw: m.cfg.Law == g711.ALaw, MohT1: m.S.MohT1,
		VCVMModes: m.S.CVMModes}
	m.rxBuf = m.rxBuf[:0]
	m.endAt, m.pumpEnd = 0, 0
	m.hstAt = 0
	m.m10Reset()
	m.loopReset()
	m.state = Connecting
	m.statsStart()
	m.syncStart()
	m.etcStart()
	if fc := m.adaptStart(caller); fc != 0 {
		// Fax: the call is up; the engine has the line.
		m.state = Online
		m.statsFax()
		if fc == 1 || fc == 10 {
			c1 := fax.NewClass1(caller, 8000, faxDTE{m}, true)
			// class 1.0: V.8 and V.34 half-duplex first (not on T.38)
			if fc == 10 && m.f34[0] != 0 && !m.t38.on {
				if err := c1.V34(m.f34[0], m.f34[1], m.cfg.Log); err != nil {
					m.logf("dmodem: no class 1.0: %v", err)
				}
			}
			m.fax = c1
		} else {
			s := m.c2set
			s.Class = m.fclass
			m.c2hangup, m.c2ps = -1, -1
			m.fax = fax.NewClass2(caller, 8000, faxDTE{m}, s, m.cfg.Log)
		}
		if m.t38.on {
			m.fax.T38Start(m.t38.tx, m.t38.maxData, m.t38.localTCF)
		}
		return
	}
	// HST as a Courier starts it: V.22bis, then HST when both sides
	// offer it in the XID.
	lc, id := m.lcfg, m.cfg.Modulation
	if lc.HST = m.hstOffer(); lc.HST != 0 {
		id = pump.V22bis
	}
	switch {
	case m.clearChannel():
		// a clear channel: its pump at once, with no call progress
		id, lc.HST, lc.MNP10 = pump.Clear, 0, false
		m.rt.V110 = m.S.V110
		lc.B2, lc.ZDES, lc.ZKey = m.S.B2, m.S.ZDES, m.S.ZKey
	case m.cfg.Relay != nil:
		// a relayed call: the relay pump whatever the modulation (the
		// caller's after call progress)
		id, lc.HST, lc.MNP10 = pump.Relay, 0, false
	case id == pump.VCVM:
		// V.cvm: LAPM (11.1/V.cvm: both indicated it in V.8)
		lc.EC, lc.MNP = true, false
	case id.IsVARC():
		// V.ARC: its own link layer and compression; no MNP 10 rate
		// shifts
		lc.MNP10 = false
		m.rt.VARCZ = varcMethods(m.S.VARCZ, &lc)
	}
	if err := m.link.Init(&m.owner, caller, lc); err != nil {
		m.logf("dmodem: %v", err)
		m.setCause(CauseProtocolFailure)
		m.endCall("NO CARRIER")
		return
	}
	id = m.m10Start(id, lc.MNP10 && lc.MNP)
	m.rt.V8bis = m.v8bisCall(id)
	m.varcRuntime(id, lc)
	m.rt.V8bisASVD = m.rt.V8bis && m.S.ASVD
	m.rt.V8bisDSVD = m.rt.V8bis && m.S.DSVD
	if caller && !m.S.Leased && !fourWire[id] && id != pump.Clear {
		// call progress first: the dial and the answer tone (and the
		// initiating signals of V.8 bis)
		m.dialPump(id)
		return
	}
	if m.rt.V8bis && !caller {
		// the answerer's MRe first, then V.8
		m.rt.V8bisNext, id = id, pump.V8bis
	}
	m.newPump(id)
}

// startWideband starts a call on a wideband line: the V.wb pump at
// once (no call progress, no fax, no V.8 bis), its link as on a leased
// line. The lock is held.
//
//   - caller: we call.
func (m *Modem) startWideband(caller bool) {
	m.caller = caller
	m.loop3, m.l3buf = false, m.l3buf[:0]
	m.rt = pump.Runtime{}
	m.rxBuf = m.rxBuf[:0]
	m.endAt, m.pumpEnd = 0, 0
	m.hstAt = 0
	m.m10Reset()
	m.loopReset()
	m.state = Connecting
	m.statsStart()
	m.syncStart()
	m.etc = etcState{gain: 1}
	m.ad.state, m.ad.data = adaptOff, false
	lc := m.lcfg
	lc.HST, lc.MNP10 = 0, false
	if err := m.link.Init(&m.owner, caller, lc); err != nil {
		m.logf("dmodem: %v", err)
		m.setCause(CauseProtocolFailure)
		m.endCall("NO CARRIER")
		return
	}
	m.newPump(pump.VWB)
}

// v8bisPumps are the modulations that start with V.8, before which V.8
// bis can come.
var v8bisPumps = map[pump.ID]bool{
	pump.V34: true, pump.V90: true, pump.V91: true, pump.V92: true, pump.K56: true, pump.X2: true, pump.VCVM: true,
	pump.VARC: true, pump.VARCQ: true, pump.VARCP: true,
}

// v8bisCall tells that a data call in the modulation id has V.8 bis
// before V.8 (Registers.V8bis), as v8bis_call() of the C++ modem: not
// on a leased line, a relayed call or a clear channel. The lock is
// held.
//
//   - id: the modulation.
func (m *Modem) v8bisCall(id pump.ID) bool {
	return m.S.V8bis && m.fclass == 0 && !m.S.Leased && m.cfg.Relay == nil &&
		!m.clearChannel() && v8bisPumps[id]
}

// hstOffer returns the offer of HST in the XID (link.Config.HST) for a
// call in HST with V.42: the forward rates that MinRate and MaxRate
// permit. It returns 0 otherwise: the HST pump starts at once, with its
// own start-up. The lock is held.
func (m *Modem) hstOffer() int {
	if m.cfg.Modulation != pump.HST || !m.lcfg.EC {
		return 0
	}
	offer := 0
	for i, r := range hstRates {
		if r >= m.cfg.MinRate && (m.cfg.MaxRate <= 0 || r <= m.cfg.MaxRate) {
			offer |= 4 << i
		}
	}
	return offer
}

// newPump makes the pump id for the call. The lock is held.
func (m *Modem) newPump(id pump.ID) {
	p, err := pump.New(pump.Config{
		ID: id, Caller: m.caller, Rate: m.rate(), Timeout: m.S.WaitCarrier, CarrierLoss: m.S.CarrierLoss, PcmEnd: m.S.PcmEnd, ZyxPeer: m.S.ZyxPeer,
		MinRate: m.cfg.MinRate, MaxRate: m.cfg.MaxRate, V34Aux: m.S.V34Aux, Quirks: m.S.Quirks, Text: m.textSettings(), Dial: &m.dial,
		Source: bitPort{m}, Sink: bitPort{m}, Runtime: &m.rt, Log: m.cfg.Log, Relay: m.cfg.Relay,
		Voice: m.cfg.Voice,
	})
	if err != nil {
		m.logf("dmodem: %v", err)
		m.endCall("NO CARRIER")
		return
	}
	m.pump = p
	m.cur = id
	m.rt.Loop2.Own = false // (the new pump takes loop 2 when it signals it)
}

// textSettings returns the settings of the text telephones for a new
// pump, nil for the defaults. The lock is held.
func (m *Modem) textSettings() *pump.TextSettings {
	if m.S.Text == (pump.TextSettings{}) {
		return nil
	}
	s := m.S.Text
	return &s
}

// LinkReq asks the pump for a retrain (what 1) or a rate renegotiation
// (what 2) in the data mode: ATO1, ATO3. The pump starts it at its next
// block of data. It returns an error when the call is not online, or
// when its modulation has neither.
//
//   - what: 1 a retrain, 2 a rate renegotiation.
func (m *Modem) LinkReq(what int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.linkReq(what)
}

// linkReq is LinkReq with the lock held.
func (m *Modem) linkReq(what int) error {
	name := "rate renegotiation"
	if what == 1 {
		name = "retrain"
	}
	switch m.cur {
	case pump.V34, pump.V90, pump.V92, pump.K56, pump.X2, pump.V32, pump.V32bis, pump.V32Terbo, pump.ZyX, pump.V61:
	default:
		m.logf("%s asked: not with this modulation", name)
		return errors.New("modem: no retrain or renegotiation with this modulation")
	}
	if m.state != Online || m.pump == nil {
		m.logf("%s asked: not online", name)
		return errors.New("modem: the call is not online")
	}
	m.logf("%s asked by the DTE", name)
	m.rt.LinkReq = what
	return nil
}

// RequestHold asks the remote of a V.92 call to go on hold for secs
// seconds (+PMHR, 1 to 960). The pump sends MHreq at the next block of
// its data mode. It returns an error when the call is not online on
// V.92.
func (m *Modem) RequestHold(secs int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != Online || m.pump == nil || m.cur != pump.V92 {
		return errors.New("modem: modem-on-hold needs a V.92 call")
	}
	if secs < 1 || secs > 960 {
		return errors.New("modem: a hold is 1 to 960 seconds")
	}
	m.rt.MohReq = secs
	return nil
}

// Clock returns the time of the line in units of 1/8000 s: the samples
// given to Process so far, at 8000 samples a second.
func (m *Modem) Clock() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clock
}

// Hangup ends the call. With LAPM or MNP up, the link sends DISC or LD
// first, and the call ends when the remote answers it, or after one
// second.
func (m *Modem) Hangup() { m.HangupCause(CauseLocalHangup) }

// Reset is the modem's part of ATZ: a call ends (CauseDteReset), and
// the log of the last call is cleared, as Unimodem's diagnostics have
// it. For a call that ATZ ended, the log keeps that it did (AT#UD's
// 60=52).
func (m *Modem) Reset() {
	m.HangupCause(CauseDteReset)
	m.mu.Lock()
	defer m.mu.Unlock()
	inCall := m.stats.call && !m.stats.ended
	m.stats = callStats{}
	if inCall {
		m.stats.cause = CauseDteReset
	}
}

// HangupCause is Hangup with the cause that the statistics show (ATI11):
// CauseLineDropped when the host lost the line, for example.
//
//   - c: the cause.
func (m *Modem) HangupCause(c Cause) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hangup(c, "HANGUP")
}

// hangup is HangupCause with the lock held.
//
//   - c: the cause.
//   - why: the reason of the EvDisconnect: "HANGUP" for a hang-up of
//     the DTE (its result is its own), else the result to show.
func (m *Modem) hangup(c Cause, why string) {
	if m.state == Idle || m.endAt != 0 {
		return
	}
	m.setCause(c)
	if m.state == Online && m.fax == nil && m.pump != nil &&
		m.link.Protocol() != link.None && m.link.Protocol() != link.PPP {
		m.link.Disconnect()
		m.endAt, m.endWhy = m.clock+hangupGrace, why
		m.pumpHangup()
		return
	}
	m.endCall(why)
}

// pumpHangup tells the pump that the call ends, and keeps the call up
// for the time that the pump asks for (V.34's cleardown). The pump ends
// the call sooner with Error. The lock is held.
func (m *Modem) pumpHangup() {
	if ms := m.pump.Hangup(); ms > 0 {
		m.logf("dmodem: the pump ends the call (up to %d ms)", ms)
		m.pumpEnd = m.clock + int64(ms)*8000/1000
		m.endAt = max(m.endAt, m.pumpEnd)
	}
}

// compressionOK tells whether the link agreed the compression that
// <compression_negotiation> 1 of +DS and +DS44 asks for: +DS the
// V.42bis directions that it offered (V.44 in them also does), +DS44
// V.44 in its directions. It logs when not. The lock is held.
func (m *Modem) compressionOK() bool {
	var need42, need44 int
	if m.S.DSNeed {
		need42 = m.lcfg.Comp42
	}
	if m.S.DS44Need {
		need44 = m.lcfg.Comp44
	}
	c := m.link.Config()
	agreed := 0
	if m.link.Protocol() != link.None {
		agreed = c.Comp
	}
	// zstd takes the place of V.44 for +DS44.
	v44 := c.V44 || c.Zstd
	if need42&^agreed == 0 && (need44 == 0 || v44 && need44&^agreed == 0) {
		return true
	}
	alg := ""
	switch {
	case c.Zstd:
		alg = " (zstd)"
	case c.V44:
		alg = " (V.44)"
	}
	m.logf("dmodem: compression not agreed as +DS/+DS44 ask: compression %d%s, wanted %d (+DS), %d (+DS44): hanging up",
		agreed, alg, need42, need44)
	return false
}

// endCall goes to Idle and reports the end. The lock is held.
func (m *Modem) endCall(reason string) {
	m.statsEnd(reason)
	if m.pump != nil {
		m.pump.Hangup()
	}
	m.link.Stop()
	m.link.SetOnline(false)
	m.loopReset()
	m.loop3 = false
	m.endAt, m.pumpEnd = 0, 0
	m.nat.dialWait = 0
	m.m10Reset()
	m.zsec.stop()
	m.pump = nil
	m.fax = nil
	m.t38.on = false
	m.ad.state = adaptOff
	m.state = Idle
	m.event(Event{Kind: EvDisconnect, Text: reason, Held: m.sync.hold})
	m.cond.Broadcast()
}

// event gives an event to the host.
func (m *Modem) event(e Event) {
	if m.cfg.OnEvent != nil {
		m.cfg.OnEvent(e)
	}
}

// Process takes one block of received samples and writes the samples to
// send into out. The slices have the same length; 160 samples (20 ms)
// is the usual size.
func (m *Modem) Process(in, out []int16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tick(len(in))
	if m.v.e != nil {
		m.voiceProcess(in, out)
		return
	}
	if m.v.drain {
		m.voiceDrain()
	}
	if m.fax != nil {
		m.faxProcess(in, out)
		return
	}
	if m.pump == nil {
		// (the silence of a rate shift of MNP 10, or of a dial that
		// waits for the time on hook; caller ID on the idle line)
		clear(out)
		m.cidIdle(in)
		m.m10Tick()
		m.dialWaitTick()
		return
	}
	if m.adaptListen(in) {
		// (a fax caller's CNG: the fax engine has the line now)
		m.faxProcess(in, out)
		return
	}
	nBefore := len(m.rxBuf)
	if m.loop3 {
		// Loop 3: the pump hears what it sent, the line nothing.
		in = m.loop3In(len(in))
	}
	m.etcListen(in)
	st := m.pump.Process(in, out)
	m.etcSend(out)
	m.m10Samples(in, out)
	m.statsPower(in, out)
	if m.loop3 {
		m.l3buf = append(m.l3buf, out...)
		clear(out)
	}
	switch st {
	case pump.Connect:
		if m.m10.phase == shiftTraining {
			// The new pump of a rate shift of MNP 10: the link
			// goes on.
			m.m10End(true)
			break
		}
		m.adaptConnect()
		// The link layer starts; CONNECT comes when it is up. Loop 3
		// has no error correction. The caller skips V.42's detection
		// phase on a leased line and on PEP, whose two ends connect
		// too far apart for T400 (PEP's turns put the round trip past
		// it): LAPM at once, as the C++ modem does.
		// V.cvm has no detection phase (11.1/V.cvm).
		detect := m.lcfg.Detect && !(m.caller && (m.S.Leased || m.wideband() || m.cur == pump.PEP)) && m.cur != pump.VCVM
		if m.cur == pump.VCVM {
			// Both DCEs have the preset dictionary of V.44 (Annex E);
			// zstd only when both indicated it, its dictionary only
			// when both have the preset (Annex F).
			m.link.SetV44Preset(m.rt.VCVM.V44Preset)
			m.link.SetZstd(m.rt.VCVM.Zstd, m.rt.VCVM.V44Preset)
		}
		// Asynchronous V.110 on a clear channel: the characters of the
		// DTE (or V.42) through the link of the modem, whatever B2.
		if m.cur == pump.Clear && m.rt.V110Rate != 0 && !m.S.V110Sync {
			m.link.SetB2(link.B2Modem)
		}
		if m.rt.V8bisMode == pump.V8bisDSVD {
			// V.70: V.8 bis chose DSVD. The initiator of V.76 is
			// that of V.8 bis, the answerer (6.1.4/V.70).
			m.logf("V.8 bis: DSVD (V.70)")
			m.link.StartV76(!m.caller)
			break
		}
		m.link.Start(ecPossible(m.cur) && !m.loop3, detect, false)
	case pump.Busy, pump.NoAnswer, pump.NoDialtone, pump.SIT, pump.Dialed:
		m.dialEnd(st)
		return
	case pump.ChangeDP:
		next := m.rt.Requested
		m.logf("dmodem: %s hands over to %v", m.pump.Name(), next)
		m.event(Event{Kind: EvProgress, Text: "fallback to " + next.String()})
		m.newPump(next)
	case pump.Error:
		if m.m10.phase != shiftNone && m.endAt == 0 {
			// The pump of a rate shift lost the line: the link may
			// shift again.
			m.pump.Hangup()
			m.pump = nil
			m.m10End(false)
			return
		}
		why := "NO CARRIER"
		if m.endAt != 0 {
			why = m.endWhy
		} else {
			m.syncCarrierLost()
		}
		m.endCall(why)
	case pump.Fax:
		if m.ad.state == adaptOff {
			m.endCall("FAX")
			break
		}
		why := "V.8"
		if m.cur == pump.Bell103 {
			why = "silent through the automode chain"
		}
		m.faxFound(why)
		return
	}
	if m.hstAt != 0 && m.clock >= m.hstAt && m.pump != nil {
		m.hstAt = 0
		m.logf("dmodem: V.22bis hands over to HST at %d bit/s", m.rt.HSTStart)
		m.event(Event{Kind: EvProgress, Text: "change to HST"})
		m.newPump(pump.HST)
	}
	m.m10Tick()
	m.loopTimer()
	if m.pump != nil {
		m.syncReports()
		m.zsecPoll()
	}
	if m.endAt != 0 && m.clock >= m.endAt {
		m.endCall(m.endWhy)
	}
	if len(m.rxBuf) != nBefore {
		m.deliver()
	}
}

// deliver gives the received data to OnData, or wakes Read. The lock is
// held.
func (m *Modem) deliver() {
	if m.cfg.OnData != nil {
		m.cfg.OnData(m.rxBuf)
		m.rxBuf = m.rxBuf[:0]
	} else {
		m.cond.Broadcast()
	}
}

// T38Start puts the fax call on T.38, now or when the class 1 engine
// starts. It returns an error outside fax class 1.
//
//   - tx: takes each IFP packet of the engine when it is due.
//   - maxData: the most data octets in a packet (0: 300).
//   - localTCF: T.38 method 1 (localTCF), no TCF over T.38.
func (m *Modem) T38Start(tx func(p *t38.IFP), maxData int, localTCF bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fax == nil {
		// (an adaptive answer: the fax caller came over to T.38)
		m.faxFound("T.38")
	}
	if m.fclass == 0 {
		return errors.New("modem: T.38 needs a fax class")
	}
	m.t38.on, m.t38.tx, m.t38.maxData, m.t38.localTCF = true, tx, maxData, localTCF
	if m.fax != nil {
		m.fax.T38Start(tx, maxData, localTCF)
	}
	m.logf("dmodem: T.38 on, %d octets of data a packet, local TCF %v", maxData, localTCF)
	return nil
}

// T38Stop puts the fax call back on the audio.
func (m *Modem) T38Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.t38.on {
		return
	}
	m.t38.on = false
	if m.fax != nil {
		m.fax.T38Stop()
	}
	m.logf("dmodem: T.38 off")
}

// T38Rx gives the fax call an IFP packet from the far end.
func (m *Modem) T38Rx(p *t38.IFP) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.t38.on && m.fax != nil {
		m.fax.T38Rx(p)
	}
}

// T38Lost tells the fax call that an IFP packet from the far end was
// lost (the UDPTL redundancy did not fill the gap). Class 1 gives the
// frames that it was in to the DTE with a bad FCS.
func (m *Modem) T38Lost() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.t38.on && m.fax != nil {
		m.fax.T38Lost()
	}
}

// faxProcess runs the class 1 engine on a block. The data for the DTE
// goes before the result. The lock is held.
func (m *Modem) faxProcess(in, out []int16) {
	st := m.fax.Process(in, out)
	if len(m.rxBuf) > 0 {
		m.deliver()
	}
	if st != fax.C1None {
		m.event(Event{Kind: EvFax, Text: st.String()})
	}
	// Class 2: the engine ends the call after its hangup status.
	if c2, ok := m.fax.(*fax.Class2); ok {
		m.keepFax2(c2)
		if c2.Ended() && m.fax != nil {
			m.endCall(FaxEnd)
		}
	}
}

// FaxEnd is the reason of EvDisconnect when a class 2 engine ended the
// call: the DTE had its result already.
const FaxEnd = "FAX END"

// faxDTE connects the class 1 engine to the DTE side of the modem. Its
// methods run in Process, with the lock of the modem held.
type faxDTE struct{ m *Modem }

// NextByte takes one byte that the DTE wrote.
func (d faxDTE) NextByte() (byte, bool) {
	var b [1]byte
	if d.m.txq.Read(b[:]) == 0 {
		return 0, false
	}
	return b[0], true
}

// WriteDTE takes bytes for the DTE.
func (d faxDTE) WriteDTE(b []byte) { d.m.rxBuf = append(d.m.rxBuf, b...) }

// ecPossible tells whether a call in the modulation id can have error
// correction. As in the C++ modem, the FSK modulations (V.21, Bell 103,
// V.23, Bell 202) have none: their calls use plain characters.
func ecPossible(id pump.ID) bool {
	switch id {
	case pump.V21, pump.Bell103, pump.V23, pump.Bell202, pump.ContactID, pump.SMS,
		pump.V18, pump.Baudot, pump.EDT, pump.DTMFText, pump.V21Text, pump.V23Text, pump.B103Text, pump.V29FP, pump.V26bis, pump.Relay:
		return false
	}
	// V.ARC's link layer corrects the errors itself
	return !id.IsVARC()
}

// linkStatus takes a change of the link. The lock is held.
func (m *Modem) linkStatus(s link.Status) {
	switch s {
	case link.Up:
		if m.state == Online || m.endAt != 0 {
			return
		}
		if !m.compressionOK() {
			m.setCause(CauseProtocolFailure)
			m.link.Disconnect()
			m.endAt, m.endWhy = m.clock+hangupGrace, "NO CARRIER"
			m.pumpHangup()
			return
		}
		m.state = Online
		m.statsConnect()
		m.syncConnect()
		m.link.SetOnline(true)
		m.loopOnline()
		if m.loop3Up() {
			return
		}
		tx, rx := m.pump.Rates()
		text := fmt.Sprintf("CONNECT %d", rx)
		if tx != rx {
			text = fmt.Sprintf("CONNECT %d/%d", rx, tx)
		}
		proto, comp := m.link.Protocol().String(), m.link.Compression()
		ev := Event{Kind: EvConnect, Text: text + " " + m.pump.Name() + " " + proto + " " + comp,
			Rate: rx, Modulation: m.cur, TextMode: m.rt.TextMode, Protocol: proto, Compression: comp, Data: m.ad.data,
			Caller: m.caller, TxRate: tx, CompDirs: m.link.Config().Comp, Sync: m.link.Sync(),
			ETC: m.etcOn()}
		if r, ok := m.pump.(pump.StatsReporter); ok {
			s := r.Stats()
			ev.V8CM, ev.V8JM, ev.UpID = s.V8CM, s.V8JM, s.ID
		}
		m.event(ev)
		m.ad.data = false
		m.zsecStart()
	case link.Released, link.Error:
		// The end of the link ends the call; a hang-up of ours ends
		// it as a hang-up.
		why := "NO CARRIER"
		ours := m.endAt != 0
		if ours {
			why = m.endWhy
		}
		if m.state == Idle {
			return
		}
		if !ours {
			// a release after the remote did not answer our polls is
			// our protocol failure, not the remote's cleardown
			c := CauseRemoteCleardown
			if s == link.Error || m.link.Stats().Failed {
				c = CauseProtocolFailure
			}
			m.setCause(c)
		}
		m.endAt, m.endWhy = m.clock, why
		if p := m.link.Protocol(); !ours && (p == link.X75 || p == link.V120) {
			// the last response of X.75 and V.120 (the UA or DM to
			// the DISC of the remote) goes on the line first: 40 ms
			m.endAt += 8000 / 25
		}
		// The remote's link let go (V.42's DISC): the pump ends the
		// call as on our hang-up (V.34's cleardown).
		if !ours && m.pump != nil {
			m.pumpHangup()
		}
		m.endAt = max(m.endAt, m.pumpEnd)
	}
}

// ProcessG711 is Process for G.711 octets in the law of the
// configuration.
func (m *Modem) ProcessG711(in, out []byte) {
	n := len(in)
	if cap(m.lin[0]) < n {
		m.lin[0], m.lin[1] = make([]int16, n), make([]int16, n)
	}
	li, lo := m.lin[0][:n], m.lin[1][:n]
	g711.Decode(m.cfg.Law, li, in)
	m.Process(li, lo)
	g711.Encode(m.cfg.Law, out, lo)
}

// Write sends data to the remote modem. Before the connection, the
// data waits until the modems are connected.
func (m *Modem) Write(p []byte) (int, error) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return 0, ErrClosed
	}
	return m.txq.Write(p)
}

// Pending returns the number of bytes written and not sent yet. With
// LAPM, it is not 0 while frames wait for their acknowledgement.
func (m *Modem) Pending() int {
	n := m.txq.Len()
	m.mu.Lock()
	if n == 0 && m.link.TxPending() {
		n = 1
	}
	m.mu.Unlock()
	return n
}

// Read reads data from the remote modem. It blocks until data comes,
// the call ends (io.EOF) or the modem is closed. When no call runs, it
// returns io.EOF at once.
func (m *Modem) Read(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for len(m.rxBuf) == 0 {
		if m.closed {
			return 0, ErrClosed
		}
		if m.state == Idle && m.pump == nil {
			return 0, io.EOF
		}
		m.cond.Wait()
	}
	n := copy(p, m.rxBuf)
	m.rxBuf = m.rxBuf[:copy(m.rxBuf, m.rxBuf[n:])]
	return n, nil
}

// Close ends the call and makes Read and Write fail.
func (m *Modem) Close() error {
	m.Hangup()
	m.mu.Lock()
	m.closed = true
	m.cond.Broadcast()
	m.mu.Unlock()
	return nil
}

// linkOwner connects the link layer to the modem. Its methods run in
// Process, with the lock of the modem held.
type linkOwner struct{ m *Modem }

// ReadChars takes the data of the DTE to send: none in the online
// command state of V.80, where it is commands. While ZyXEL's security
// holds the data, its prompts go in place of the data of the DTE.
func (o *linkOwner) ReadChars(buf []byte) int {
	switch {
	case o.m.zsec.holds():
		return o.m.zsec.read(buf)
	case o.m.sync.command:
		return 0
	}
	return o.m.txq.Read(buf)
}

// WriteChars takes received data for the DTE; it takes all. While
// ZyXEL's security holds the data, the characters are its.
func (o *linkOwner) WriteChars(buf []byte) int {
	if o.m.zsec.holds() {
		for _, c := range buf {
			o.m.zsec.feed(c, o.m.S.CR, o.m.S.BS)
		}
		return len(buf)
	}
	o.m.rxBuf = append(o.m.rxBuf, buf...)
	return len(buf)
}

// Status takes a change of the link.
func (o *linkOwner) Status(s link.Status) { o.m.linkStatus(s) }

// TxRate returns the transmit rate of the pump.
func (o *linkOwner) TxRate() int {
	if o.m.pump == nil {
		return 0
	}
	tx, _ := o.m.pump.Rates()
	return tx
}

// TxBuffered returns the number of bytes of the DTE that wait.
func (o *linkOwner) TxBuffered() int { return o.m.txq.Len() }

// HST takes the change of the link to HST: the HST pump replaces
// V.22bis after hstSwitchDelay, at bps bit/s.
func (o *linkOwner) HST(bps int) {
	o.m.rt.HSTStart = bps
	o.m.hstAt = o.m.clock + hstSwitchDelay
}

// HSTTurn takes a turn of the channels by the link of HST: the pump
// follows (pump.Runtime.HSTTurns).
func (o *linkOwner) HSTTurn() { o.m.rt.HSTTurns++ }

// Voice tells whether a DSVD call has a voice path (Config.Voice).
func (o *linkOwner) Voice() bool { return o.m.cfg.Voice != nil }

// VoiceOpens tells whether we open the voice channel of a DSVD call
// when V.76 has us open the channels (Config.VoiceWaits).
func (o *linkOwner) VoiceOpens() bool { return !o.m.cfg.VoiceWaits }

// VoiceState tells the voice path that the voice channel opens or
// closes.
func (o *linkOwner) VoiceState(on bool) {
	o.m.cfg.Voice.VoiceState(on)
	o.m.logf("dmodem: DSVD voice channel %s", map[bool]string{true: "open", false: "closed"}[on])
}

// VoiceIn takes the speech of the near end from the voice path.
func (o *linkOwner) VoiceIn(pcm []int16) int { return o.m.cfg.Voice.Mic(pcm) }

// VoiceOut gives the speech of the far end to the voice path.
func (o *linkOwner) VoiceOut(pcm []int16) { o.m.cfg.Voice.Ear(pcm) }

// CloseVoice closes the voice channel of a DSVD call while its data
// channel goes on (the other modem hears it in V.75's
// CloseLogicalChannel). It does nothing in other calls.
func (m *Modem) CloseVoice() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.link.CloseVoice()
}

// txQueue is the data of the DTE that waits to be sent. Write runs on
// the goroutine of the DTE, Read in Process.
type txQueue struct {
	mu sync.Mutex
	q  []byte
}

// Write adds bytes to the queue. It does not block and never fails.
func (t *txQueue) Write(b []byte) (int, error) {
	t.mu.Lock()
	t.q = append(t.q, b...)
	t.mu.Unlock()
	return len(b), nil
}

// Read takes up to len(buf) bytes from the queue.
func (t *txQueue) Read(buf []byte) int {
	t.mu.Lock()
	n := copy(buf, t.q)
	t.q = t.q[:copy(t.q, t.q[n:])]
	t.mu.Unlock()
	return n
}

// Len returns the number of bytes in the queue.
func (t *txQueue) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.q)
}
