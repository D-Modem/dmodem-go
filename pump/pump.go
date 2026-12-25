// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package pump has the data pumps of the modem: one modulation for one
// call. A pump takes blocks of received line samples and gives the
// samples to send. It gets the data bits to send from a BitSource and
// gives the received data bits to a BitSink.
//
// It is the Go form of dsp/modem_dp.h and dsp/pump.h of the C++
// modem. Each pump embeds Base, which has the parts that all pumps
// share: the sample loop, the counters, the time limits and the report
// of a connection or of a change to another pump.
package pump

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
)

// Status is the result of one block of samples.
type Status int

// The statuses.
const (
	// OK: the pump goes on.
	OK Status = iota
	// Connect: the pump is in data mode now. Rates gives the rates.
	Connect
	// ChangeDP: the call goes to another pump. Runtime.Requested names
	// it. The rest of the block is silent.
	ChangeDP
	// Error: the handshake timed out or the carrier is lost.
	Error
	// Fax: the caller is a fax machine.
	Fax
	// The ends of call progress: a busy tone, no answer in time (S7),
	// no dial tone, the special information tone (the call cannot be
	// completed).
	Busy
	NoAnswer
	NoDialtone
	SIT
	// Dialed: call progress dialled to a ';' and holds the line.
	Dialed
)

// String returns the name of the status for the log.
func (s Status) String() string {
	switch s {
	case OK:
		return "ok"
	case Connect:
		return "connect"
	case ChangeDP:
		return "change"
	case Error:
		return "error"
	case Fax:
		return "fax"
	case Busy:
		return "busy"
	case NoAnswer:
		return "no answer"
	case NoDialtone:
		return "no dial tone"
	case SIT:
		return "special information tone"
	case Dialed:
		return "dialed"
	}
	return fmt.Sprintf("status(%d)", int(s))
}

// ID is a modulation. The values are not those of the C++ DP_ID enum.
type ID int

// The modulations of this package.
const (
	V21 ID = iota + 1
	V23
	Bell103
	Bell202
	V22
	V22bis
	Bell212A
	V32
	V32bis
	// V8 is the default start: V.8, then V.34 or what V.8 agrees on.
	V8
	V34
	// VFC is Rockwell's V.FC, with its own start-up.
	VFC
	// HST is USRobotics HST: a fast forward channel and a 300 bit/s
	// back channel.
	HST
	// V90 is V.8 with V.90 offered: the digital modem (the server) on
	// a digital line; else as V8.
	V90
	// V92 is V90 with V.92's modem-on-hold.
	V92
	// V91 is V.8 with V.91 offered: PCM both ways with another digital
	// modem on a digital line; else V.34.
	V91
	// K56 is V.8bis with K56flex offered before V.8 (Rockwell's PCM
	// modem before V.90): the digital modem answering, the analogue
	// modem calling; else as V90.
	K56
	// X2 is USRobotics' x2: the server (the digital modem) answering
	// with V.90 for a caller without x2, the client calling, and
	// symmetric x2 between two digital modems.
	X2
	// ContactID is Contact ID (SIA DC-05): the answerer is the receiver
	// of a central station, the caller an alarm panel.
	ContactID
	// SMS is fixed-line SMS (ETSI ES 201 912, protocol 1): the
	// answerer is the service centre (or the telephone that a message
	// is delivered to), the caller sends the messages that its DTE
	// types.
	SMS
	// V18 is the automoding of V.18: it finds the text telephone that
	// the remote uses (Runtime.TextMode names it), or the own mode of
	// V.18 with another V.18 modem.
	V18
	// Baudot is the 5-bit (Baudot) text telephone: TTY, telex, RTTY
	// (TextSettings has its tones and rate).
	Baudot
	// EDT is the European Deaf Telephone: channel 1 of V.21 at 110
	// bit/s.
	EDT
	// DTMFText is the DTMF text telephone (Annex B/V.18).
	DTMFText
	// V21Text is the V.21 text telephone (Annex F/V.18).
	V21Text
	// V23Text is the V.23 text telephone: Minitel, Prestel (Annex
	// E/V.18).
	V23Text
	// B103Text is the Bell 103 text telephone (Annex D/V.18).
	B103Text
	// V29FP is Hypercom's V.29 FastPOS: V.29 half duplex in bursts, for
	// point of sale terminals (package fax has the pump).
	V29FP
	// V26ter is V.26 ter: 2400 and 1200 bit/s duplex, the directions
	// kept apart by an echo canceller.
	V26ter
	// V26bis is V.26 bis: 2400 or 1200 bit/s from the answerer, the 75
	// bit/s backward channel from the caller.
	V26bis
	// The pumps of the 4-wire leased line (package fax has them): V.29,
	// V.33, V.27ter, V.26 (2400 bit/s, not scrambled), Bell 201 (V.26's
	// alternative B) and Bell 208 (V.27ter's 4800 bit/s signal).
	V29
	V33
	V27ter
	V26
	Bell201
	Bell208
	// PEP is Telebit's PEP (package pep): many carriers, half duplex in
	// packets (Telebit's S50=255).
	PEP
	// CallProg is call progress: the caller's dial and its wait for the
	// answer tone (Config.Dial), before the pump of the modulation.
	CallProg
	// Relay is the pump of a relayed call (V.150.1's modem relay): the
	// host carries the octets of the call (Config.Relay).
	Relay
	// Clear is the clear channel: 64 kbit/s with no modulation, or
	// V.110 on it (Runtime.V110).
	Clear
	// V8bis is the transactions of V.8 bis before V.8: the answerer's
	// MRe, or the caller's answer to the signal that call progress
	// heard (Runtime.V8bisSig). It hands over to Runtime.V8bisNext.
	V8bis
	// VCVM is V.cvm: V.8 with V.cvm offered (and V.22 and V.21 as its
	// fallback), then the V.cvm pump (package vcvm) once V.8 agrees on
	// it (Runtime.VCVMPeer).
	VCVM
	// V61 is V.61's analogue simultaneous voice plus data (ASVD), with
	// the speech through Config.Voice.
	V61
	// VARC is V.ARC set to multicarrier: V.8 with V.ARC's block, then
	// the V.ARC pump once V.8 agrees on it (Runtime.VARCOn). VARCQ and
	// VARCP are V.ARC set to QAM and to PCM.
	VARC
	VARCQ
	VARCP
	// V32Terbo is V.32terbo: V.32bis with 16800 and 19200 bit/s (AT&T's,
	// never an ITU standard). V.8 has no code for it: only +MS starts
	// it.
	V32Terbo
	// ZyX is ZyXEL's ZyX 7200 to 19200: V.32bis at 2400 x 8/7 baud
	// after AA, AC and CC, 16800 to 7200 with an 8 symbol frame. Only
	// +MS starts it; with S115 1 (Config.ZyxPeer) the peer markers
	// decide between ZyX and V.32bis.
	ZyX
	// VWB is V.wb, the wideband DMT mode of D-Modem for a bare pair at
	// 48000 Hz and up (package vwb).
	VWB
)

// IsVARC tells that id is one of the modes of V.ARC.
func (id ID) IsVARC() bool { return id == VARC || id == VARCQ || id == VARCP }

// String returns the name of the modulation.
func (id ID) String() string {
	switch id {
	case V21:
		return "V.21"
	case V23:
		return "V.23"
	case Bell103:
		return "Bell 103"
	case Bell202:
		return "Bell 202"
	case V22:
		return "V.22"
	case V22bis:
		return "V.22bis"
	case Bell212A:
		return "Bell 212A"
	case V32:
		return "V.32"
	case V32bis:
		return "V.32bis"
	case V32Terbo:
		return "V.32terbo"
	case ZyX:
		return "ZyX"
	case VWB:
		return "V.wb"
	case V8:
		return "V.8"
	case V34:
		return "V.34"
	case VFC:
		return "V.FC"
	case HST:
		return "HST"
	case V90:
		return "V.90"
	case V92:
		return "V.92"
	case V91:
		return "V.91"
	case K56:
		return "K56flex"
	case X2:
		return "x2"
	case ContactID:
		return "Contact ID"
	case SMS:
		return "SMS"
	case V18:
		return "V.18"
	case Baudot:
		return "Baudot"
	case EDT:
		return "EDT"
	case DTMFText:
		return "DTMF text"
	case V21Text:
		return "V.21 text"
	case V23Text:
		return "V.23 text"
	case B103Text:
		return "Bell 103 text"
	case V29FP:
		return "V.29 FastPOS"
	case V26ter:
		return "V.26 ter"
	case V26bis:
		return "V.26 bis"
	case V29:
		return "V.29"
	case V33:
		return "V.33"
	case V27ter:
		return "V.27 ter"
	case V26:
		return "V.26"
	case Bell201:
		return "Bell 201"
	case Bell208:
		return "Bell 208"
	case PEP:
		return "PEP"
	case CallProg:
		return "CallProg"
	case Relay:
		return "RELAY"
	case Clear:
		return "CLEAR"
	case V8bis:
		return "V8BIS"
	case VCVM:
		return "VCVM"
	case V61:
		return "V.61"
	case VARC:
		return "VARC"
	case VARCQ:
		return "VARCQ"
	case VARCP:
		return "VARCP"
	}
	return fmt.Sprintf("ID(%d)", int(id))
}

// msNames are the names of the modulations in +MS, as in the C++ modem.
var msNames = map[string]ID{
	"V21": V21, "V23C": V23, "B103": Bell103,
	"V22": V22, "V22B": V22bis, "B212": Bell212A,
	"V32": V32, "V32B": V32bis, "V32T": V32Terbo, "ZYX": ZyX, "V34": V34, "VFC": VFC, "HST": HST,
	"V90": V90, "V91": V91, "V92": V92, "K56": K56, "X2": X2,
	"CONTACTID": ContactID, "SMS": SMS,
	"V18": V18, "BAUDOT": Baudot, "EDT": EDT, "DTMF": DTMFText,
	"V21TXT": V21Text, "V23TXT": V23Text, "B103TXT": B103Text,
	"V29FP": V29FP, "V26T": V26ter, "V26B": V26bis,
	"V29": V29, "V33": V33, "V27TC": V27ter, "V26": V26, "B201": Bell201, "B208": Bell208,
	"PEP":   PEP,
	"CLEAR": Clear,
	"VCVM":  VCVM,
	"V61":   V61,
	"VARC":  VARC,
	"VARCQ": VARCQ,
	"VARCP": VARCP,
	"VWB":   VWB,
}

// msAliases are the other names of some modulations in +MS. MSName does
// not give them.
var msAliases = map[string]ID{
	"V26TER": V26ter, "V26BIS": V26bis, "V29FASTPOS": V29FP, "BELL201": Bell201, "BELL208": Bell208,
	"BELL103": Bell103, "BELL212A": Bell212A, "V_CVM": VCVM, "V32TERBO": V32Terbo,
	// (one pair of wires: the bit of V.ARC's block in V.8 is not sent
	// yet, and the handshake does not use it)
	"VARC2W": VARC, "VARCQ2W": VARCQ, "VARCP2W": VARCP,
}

// msCodes are the numbers of the modulations in +MS, as the C++ modem
// has them (V.250's, and D-Modem's own for the others): AT+MS=34 is
// V.34.
var msCodes = map[int]ID{
	21: V21, 23: V23, 103: Bell103, 202: Bell202, 22: V22, 122: V22bis, 212: Bell212A,
	32: V32, 132: V32bis, 232: V32Terbo, 234: ZyX, 34: V34, 128: VFC, 168: HST, 90: V90, 92: V92, 91: V91,
	56: K56, 57: X2, 5: ContactID, 12: SMS, 18: V18, 45: Baudot, 110: EDT,
	118: DTMFText, 121: V21Text, 123: V23Text, 203: B103Text, 229: V29FP,
	126: V26ter, 226: V26bis, 29: V29, 33: V33, 27: V27ter, 26: V26,
	201: Bell201, 208: Bell208, 255: PEP, 64: Clear, 150: VCVM, 61: V61,
	152: VARC, 153: VARCQ, 154: VARCP, 200: VWB,
}

// ByName returns the modulation of a +MS name (for example "V32B") or
// number (for example "132").
//
//   - name: the name, in upper case, or the number.
func ByName(name string) (ID, bool) {
	if id, ok := msNames[name]; ok {
		return id, true
	}
	if id, ok := msAliases[name]; ok {
		return id, true
	}
	if n, err := strconv.Atoi(name); err == nil {
		id, ok := msCodes[n]
		return id, ok
	}
	return 0, false
}

// dpNames are the names of the modulations as the C++ modem's table of
// pumps has them (AT&A's "Modulation:").
var dpNames = map[ID]string{
	V21: "V21", V22: "V22", V23: "V23", V26: "V26", V26ter: "V26ter", V26bis: "V26bis",
	V27ter: "V27ter", V29: "V29", V29FP: "V29FastPOS", V22bis: "V22bis", V32: "V32",
	V32bis: "V32bis", V32Terbo: "V32terbo", ZyX: "ZyX", VWB: "VWB", HST: "HST", VFC: "VFC", V61: "V61", V33: "V33", V34: "V34",
	Bell103: "Bell103", V18: "V18", Baudot: "Baudot", EDT: "EDT", DTMFText: "DTMF",
	V21Text: "V21text", V23Text: "V23text", B103Text: "Bell103text", ContactID: "ContactID",
	SMS: "SMS", Relay: "Relay", Bell212A: "Bell212", Bell201: "Bell201", Bell202: "Bell202",
	Bell208: "Bell208", K56: "K56Flex", X2: "x2", V8bis: "V8bis", V90: "V90", V91: "V91",
	V92: "V92", VCVM: "VCVM", VARC: "VARC", VARCQ: "VARCQ", VARCP: "VARCP", PEP: "PEP",
	Clear: "CLEAR", CallProg: "CallProg", V8: "V8",
}

// DPName returns the name of a modulation as the C++ modem's table of
// pumps has it ("V22bis"), "" for none.
func DPName(id ID) string { return dpNames[id] }

// MSCode returns the +MS number of a modulation, 0 when it has none.
func MSCode(id ID) int {
	for n, v := range msCodes {
		if v == id {
			return n
		}
	}
	return 0
}

// MSName returns the +MS name of a modulation, "" when it has none.
func MSName(id ID) string {
	for name, v := range msNames {
		if v == id {
			return name
		}
	}
	return ""
}

// VoicePath is the voice path of a call with speech (V.61's ASVD): the
// near end's microphone and the far end's speech, 16 bit samples at
// 8000 a second. The pump calls it from Process: it must not block.
type VoicePath interface {
	// VoiceState tells that the voice channel opens (on) or closes.
	VoiceState(on bool)
	// Mic fills pcm with up to len(pcm) samples of the near end's
	// speech and returns how many there were.
	Mic(pcm []int16) int
	// Ear takes samples of the far end's speech. It must copy the
	// samples that it keeps.
	Ear(pcm []int16)
}

// BitSource gives the data bits to send. Each byte of bits gets one
// bit, 0 or 1. When it has no data, it gives ones (the idle state).
type BitSource interface {
	GetBits(bits []byte)
}

// BitSink takes the received data bits, one bit in each byte.
type BitSink interface {
	PutBits(bits []byte)
}

// Answer tones that the call progress heard (Runtime.AnswerTone).
const (
	AnsToneNone = iota
	AnsTone2100 // ITU V.25 ANS or V.8 ANSam
	AnsTone2225 // the Bell answer tone
)

// Runtime is the state of a call that stays when the call goes from one
// pump to the next.
type Runtime struct {
	// Loop2 is V.54's remote loop 2 of V.22 and V.22bis (7.1), which
	// the pump signals itself (Runtime.Loop2Run).
	Loop2 Loop2
	// AnswerTone is the answer tone that the caller heard.
	AnswerTone int
	// V110 is the user rate of V.110 that the clear channel uses
	// (+CBST), 0 for none (64 kbit/s, or the caller's rate for an
	// answerer).
	V110 int
	// V110Rate is the user rate of V.110 of the call, 0 for none.
	V110Rate int
	// AnsSent tells that the answerer sent its answer tone already: an
	// automode fallback does not send it again.
	AnsSent bool
	// AfterV8 tells that V.8 agreed on the modulation.
	AfterV8 bool
	// Requested is the pump that a ChangeDP asks for.
	Requested ID
	// V8bis offers V.8 bis before V.8 (+A8E's <v8b>): the answerer
	// starts with the V8bis pump, and the call progress of the caller
	// listens for its initiating signals.
	V8bis bool
	// V8bisSig is the V.8 bis signal that call progress heard (SigMRe
	// ...), for the V8bis pump of the caller.
	V8bisSig int
	// V8bisNext is the pump after V.8 bis (the modulation of the call).
	V8bisNext ID
	// V8bisDSVD offers V.70's DSVD in V.8 bis (+DSVD). When both ends
	// choose it, V.8 follows as for data, and V8bisMode tells the
	// modem to start the multiplexer of V.76.
	V8bisDSVD bool
	// V8bisASVD offers V.61's ASVD in V.8 bis (+ASVD). When both ends
	// choose it, the V8bis pump hands over to V61 in place of V.8.
	V8bisASVD bool
	// V8bisMode is the mode that V.8 bis chose: 0 none, 1 data, 2 DSVD,
	// 3 ASVD.
	V8bisMode int
	// Adaptive tells that the answerer can also take a fax call.
	Adaptive bool
	// V32Automode tells that V.32bis may fall back to V.22bis, V.21 or
	// V.23 (the V.8/V.34 pump started it).
	V32Automode bool
	// HSTStart is the rate of HST in bit/s that V.42's XID chose after
	// V.22bis (a Courier's start-up), 0 when none: the HST pump then
	// has its own start-up.
	HSTStart int
	// HSTTurns counts the turns of HST's channels by the link.
	HSTTurns int
	// ALaw tells that the network's G.711 law is A-law (else mu-law).
	ALaw bool
	// MohT1 is the T1 code of V.92's modem-on-hold that we grant
	// (Table 33/V.92: 1 is 10 s ... 12 is 16 min, 13 no limit), 0 to
	// deny a hold.
	MohT1 int
	// MohReq asks the V.92 pump for a hold of the remote for so many
	// seconds (+PMHR); the pump sets it to 0 when it takes it.
	MohReq int
	// LinkReq asks the pump for a retrain (1) or a rate renegotiation
	// (2) in the data mode: ATO1, ATO3, MNP 10's rate shifts. The pump
	// sets it to 0 when it takes it.
	LinkReq int
	// RateCap is the highest rate in bit/s of the rate shift of MNP 10
	// (0: none). The QAM pumps take it with Config.MaxRate at each
	// training.
	RateCap int
	// RateSets counts the rates that the pump set (two at each
	// connection, retrain and renegotiation): the modem sees from it
	// that a retrain of MNP 10 is over.
	RateSets int
	// TextMode is the text telephone that the text pump uses, as the
	// statistics name it (V21, V23 and Bell103 for their text
	// telephones, V18 for the own mode of V.18), 0 when none.
	TextMode ID
	// VARCOn tells that V.8 agreed on V.ARC: the pump of a mode of
	// V.ARC is then the V.ARC pump, not V.8.
	VARCOn bool
	// VARCZ is the compression that a V.ARC call offers (varc.Z*).
	VARCZ byte
	// VARCOffer is the mode of V.ARC that V.8 bis and V.8 offer beside
	// the modulation of the call (+VARCBIS): VARC, VARCQ or VARCP, 0
	// for none. A call in a mode of V.ARC offers that mode.
	VARCOffer ID
	// VARCWires sets the bit of one pair of wires in V.ARC's block in
	// V.8 bis and V.8 (+MS=VARC2W, ..., or +VARCBIS). The agreement
	// does not use it.
	VARCWires bool
	// VARCBaud, VARCCode and VARCBits are what a V.ARC/QAM or
	// V.ARC/PCM call asks the far end to send with (+VARC): the baud
	// (the nearest speed that the mode has), the percentage of each
	// codeword that is data, and the bits a symbol. 0 leaves each to
	// the modem.
	VARCBaud           uint32
	VARCCode, VARCBits byte
	// VCVMModes is the modes of V.cvm that the DTE allows (+CVM, the
	// M* bits of package vcvm), 0 for all.
	VCVMModes int
	// VCVMPeer is the information field of V.cvm of the remote, set
	// when V.8 agrees on V.cvm (the V.cvm pump starts then), nil
	// before.
	VCVMPeer []byte
	// VCVM is what the V.cvm pump reports of the connection.
	VCVM VCVMReport
}

// VCVMReport is what the V.cvm pump reports of the connection (+CVM?,
// S44, S45).
type VCVMReport struct {
	On               bool // a connection: what follows is valid
	RawTx, RawRx     int  // bit/s
	CodedTx, CodedRx int
	SymTenths        int // the symbol of the receive direction, 0.1 ms
	TonesTx, TonesRx int // 0 in the parametric mode
	CodeRate         int // of the receive direction: 0 1/2, 1 3/4, 2 7/8
	Renegs           int
	Erasures         int // octets that the receiver marked
	// V44Preset and Zstd tell that both DCEs indicated the preset
	// dictionary of V.44 (Annex E) and zstd (Annex F).
	V44Preset, Zstd bool
}

// Config is the configuration of a new pump.
type Config struct {
	ID     ID   // the modulation
	Caller bool // the calling side
	Rate   int  // samples a second; 0 means 8000
	// Timeout is the time limit of the handshake in seconds (S7).
	// 0 means 50.
	Timeout int
	// CarrierLoss is the time without carrier that ends the call in
	// tenths of a second (S10). 0 means 14.
	CarrierLoss int
	// FastConnect is S49: bit 0 the short handshake of point of sale
	// terminals, bit 1 HDLC flags in place of scrambled ones.
	FastConnect int
	// PcmEnd is S117, the end of V.90 and V.92 that we take: 0 either
	// (V.8 chooses), 1 the digital modem only, 2 the analogue modem
	// only.
	PcmEnd int
	// ZyxPeer is S115 1: V.32bis and ZyX send ZyXEL's peer markers and
	// go to ZyX when the remote sends its markers.
	ZyxPeer bool
	// FastAnsTone is S50: the answer tone of the fast connect in units
	// of 10 ms. 0 means 400 ms.
	FastAnsTone int
	// MinRate and MaxRate limit the rates of the QAM pumps in bit/s
	// (AT+MS). 0 means no limit.
	MinRate, MaxRate int
	// V34Aux asks for the auxiliary channel of V.34 (8.3/V.34) in MP
	// (AT*S1). The channel is on only when both ends ask; its bits are
	// ones.
	V34Aux bool
	// Quirks are the quirks of the line's equipment that the pumps work
	// around (AT+QRK).
	Quirks Quirks
	// Text has the settings of the text telephones; nil means
	// DefaultTextSettings.
	Text *TextSettings
	// Dial has the settings of call progress (CallProg).
	Dial *DialSettings
	// Relay is the host's relay of a relayed call (the Relay pump).
	Relay RelayLine
	// Voice is the voice path of a call with speech (V.61's ASVD), nil
	// when there is none: the call then has data alone.
	Voice VoicePath
	// Source and Sink connect the pump to the link layer.
	Source BitSource
	Sink   BitSink
	// Runtime is the state of the call. It must not be nil.
	Runtime *Runtime
	// Log, when not nil, gets the debug lines of the pump.
	Log func(format string, args ...any)
}

// Pump is one data pump.
type Pump interface {
	// Name returns the name of the modulation for the log.
	Name() string
	// Process takes the received samples in and writes the samples to
	// send into out. The two slices have the same length.
	Process(in, out []int16) Status
	// Rates returns the transmit and receive rates in bit/s after
	// Connect.
	Rates() (tx, rx int)
	// Hangup tells the pump that the local side ends the call. It
	// returns the time in ms that the pump may still need to end it
	// (V.34's cleardown), 0 when none. The pump returns Error when it
	// is done.
	Hangup() int
}

// ErrUnknownID tells that no pump serves the modulation.
var ErrUnknownID = errors.New("pump: no pump for the modulation")

// Factory makes a pump from a configuration.
type Factory func(cfg *Config) (Pump, error)

var (
	regMu    sync.RWMutex
	registry = map[ID]Factory{}
)

// Register makes f the factory of the modulations ids. A later call for
// the same id replaces the factory.
func Register(f Factory, ids ...ID) {
	regMu.Lock()
	defer regMu.Unlock()
	for _, id := range ids {
		registry[id] = f
	}
}

// New makes the pump for cfg.ID.
//
//   - cfg: the configuration. Zero fields get their defaults.
func New(cfg Config) (Pump, error) {
	regMu.RLock()
	f := registry[cfg.ID]
	regMu.RUnlock()
	if f == nil {
		return nil, fmt.Errorf("%w: %v", ErrUnknownID, cfg.ID)
	}
	if cfg.Rate == 0 {
		cfg.Rate = 8000
	}
	if cfg.Runtime == nil {
		cfg.Runtime = new(Runtime)
	}
	return f(&cfg)
}

// Loop2 is the link between the modem's loop test and a pump that
// signals V.54's loop 2 itself (V.22 and V.22bis, 7.1 of each): the
// modem's command (v54.PumpStart, v54.PumpEnd), whether the far end may
// have the loop here, the pump's last event (v54.PumpUp ...), and
// whether the pump does it (in data).
type Loop2 struct {
	Cmd   int
	Grant bool
	Event int
	Own   bool
}

// Loop2Run gives the pump the modem's command and grant, and returns the
// pump's last event (0 for none), or -1 when the pump does not signal
// loop 2 itself.
//
//   - cmd: the command, 0 for none.
//   - grant: the far end may ask for loop 2 here.
func (r *Runtime) Loop2Run(cmd int, grant bool) int {
	l := &r.Loop2
	l.Grant = grant
	if !l.Own {
		return -1
	}
	if cmd != 0 {
		l.Cmd = cmd
	}
	ev := l.Event
	l.Event = 0
	return ev
}
