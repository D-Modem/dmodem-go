// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package h245 has the few H.245 messages that V.75 (the control of
// DSVD) carries in the frames of V.76, in the aligned PER encoding of
// H.245. It is a port of link/h245.cpp of the C++ modem.
//
// V.75 opens and closes a V.76 channel with OpenLogicalChannel and
// CloseLogicalChannel of H.245 in the user data of the SABME and the
// DISC that set it up and take it down (8.1 and 8.2/V.75). The answers
// go in the UA or the DM. The capabilities of a terminal go in an XID
// (8.3). The user data is an FI octet of 133, then the message, a
// MultimediaSystemControlMessage (the ASN.1 module of H.245, in the
// aligned PER of X.691). Only what V.75 lists is read and written: the
// number of the channel, its port, its data type (G.729 Annex A audio,
// or data with a DataProtocolCapability), and its V.76 parameters in
// both directions. The rest of a message is passed over.
package h245

// FIV75 is the FI field of V.75: the first octet of the user data.
const FIV75 = 133

// V76Params are the V.76 parameters of a direction
// (V76LogicalChannelParameters).
type V76Params struct {
	ERM         bool   // error recovery mode (REJ recovery), else UNERM
	Window      uint8  // the window of ERM
	N401        uint16 // the largest information field
	CRC         uint8  // the length of the FCS in bits
	AudioHeader bool   // the audio frames have the audio header of V.75
}

// DefaultV76 returns the default parameters: ERM, window 15, N401 128,
// FCS 16.
func DefaultV76() V76Params { return V76Params{ERM: true, Window: 15, N401: 128, CRC: 16} }

// Kind is what a channel carries (DataType).
type Kind uint8

// The kinds.
const (
	Data    Kind = iota // data: a DataApplicationCapability
	Audio               // audioData: G.729 Annex A
	Control             // data: dsvdControl, the out-of-band channel
	Other               // anything else
)

// Proto is the DataProtocolCapability of a data channel (its index in
// H.245).
type Proto uint8

// The protocols.
const (
	NonStandard Proto = 0
	V14Buffered Proto = 1
	V42Lapm     Proto = 2
	HDLC        Proto = 3
	Transparent Proto = 6
	OtherProto  Proto = 0xff
)

// Channel is a channel as OpenLogicalChannel describes it, in both
// directions.
type Channel struct {
	LCN     uint16 // forwardLogicalChannelNumber
	Port    int32  // portNumber, -1 when absent
	Kind    Kind
	Proto   Proto
	MaxRate uint32    // data: maxBitRate, in 100 bit/s
	Frames  uint16    // audio: the G.729 Annex A frames in a packet
	Fwd     V76Params // from the opener to the remote
	Rev     V76Params // from the remote to the opener
	HasRev  bool      // reverseLogicalChannelParameters
}

// NewChannel returns a channel with the default values.
func NewChannel() Channel {
	return Channel{LCN: 1, Port: -1, Kind: Data, Proto: V14Buffered,
		Frames: 1, Fwd: DefaultV76(), Rev: DefaultV76(), HasRev: true}
}

// Type is the type of a message.
type Type uint8

// The message types.
const (
	None      Type = iota
	Olc            // request openLogicalChannel
	OlcAck         // response openLogicalChannelAck
	OlcReject      // response openLogicalChannelReject
	Clc            // request closeLogicalChannel
	ClcAck         // response closeLogicalChannelAck
	Tcs            // request terminalCapabilitySet (its number)
	TcsAck         // response terminalCapabilitySetAck
	TcsReject      // response terminalCapabilitySetReject
	OtherMsg       // a message that is not read here
)

// String returns the name of the type, for the log.
func (t Type) String() string {
	switch t {
	case None:
		return "none"
	case Olc:
		return "OpenLogicalChannel"
	case OlcAck:
		return "OpenLogicalChannelAck"
	case OlcReject:
		return "OpenLogicalChannelReject"
	case Clc:
		return "CloseLogicalChannel"
	case ClcAck:
		return "CloseLogicalChannelAck"
	case Tcs:
		return "TerminalCapabilitySet"
	case TcsAck:
		return "TerminalCapabilitySetAck"
	case TcsReject:
		return "TerminalCapabilitySetReject"
	}
	return "another message"
}

// The causes of OpenLogicalChannelReject (the root alternatives).
const (
	Unspecified       = 0
	UnsuitableReverse = 1
	TypeNotSupported  = 2
	TypeNotAvailable  = 3
	UnknownType       = 4
	ALNotSupported    = 5
)

// Msg is a message: its type, the channel of an Olc, the channel number
// of the others, the cause of a reject, the sequence number of the
// capability messages, and the source of CloseLogicalChannel (lcse, not
// user).
type Msg struct {
	Type  Type
	Ch    Channel
	LCN   uint16
	Cause uint8
	Seq   uint8
	LCSE  bool
}

// NewMsg returns a message of type t with the default values.
func NewMsg(t Type) Msg { return Msg{Type: t, Ch: NewChannel(), LCN: 1} }

// The indices of the alternatives (MultimediaSystemControlMessage,
// RequestMessage, ResponseMessage and the rest) and the counts of their
// root alternatives.
const (
	msgRequest, msgResponse, msgRoots                = 0, 1, 4
	reqTCS, reqOLC, reqCLC, reqRoots                 = 2, 3, 4, 11
	rspTCSAck, rspTCSReject, rspOLCAck, rspOLCReject = 3, 4, 5, 6
	rspCLCAck, rspRoots                              = 7, 19
	dtAudio, dtData, dtRoots                         = 3, 4, 6
	audioG729A, audioRoots                           = 11, 14
	appNonStandard, appUserData, appT84, appNLPID    = 0, 3, 4, 7
	appDSVD, appRoots                                = 8, 10
	protoRoots                                       = 7
	muxV76Fwd, muxFwdRoots, muxV76Rev, muxRevRoots   = 2, 3, 1, 2
	crcRoots, srRoots, modeRoots, recRoots           = 3, 3, 2, 3
	causeRoots, tcsCauseRoots                        = 6, 4
)

// putV76 writes the V76LogicalChannelParameters of a direction.
func putV76(w *writer, v *V76Params) {
	w.bit(false) // V76LogicalChannelParameters
	w.bit(false) // V76HDLCParameters
	crc := uint32(1)
	switch v.CRC {
	case 8:
		crc = 0
	case 32:
		crc = 2
	}
	w.choice(crc, crcRoots)
	w.cint(uint32(v.N401), 1, 4095)
	w.bit(false)         // loopbackTestProcedure
	w.choice(0, srRoots) // noSuspendResume
	w.bit(false)         // uIH
	if v.ERM {
		w.choice(0, modeRoots)
		w.bit(false)
		w.cint(uint32(v.Window), 1, 127)
		w.choice(0, recRoots) // rej
	} else {
		w.choice(1, modeRoots)
	}
	w.bit(false) // V75Parameters
	w.bit(v.AudioHeader)
}

// getV76 reads the parameters of putV76. What is not ours (SREJ,
// suspend and resume, UIH, the loop-back) is read and kept out of v.
func getV76(r *reader, v *V76Params) {
	ext := r.bit()
	hext := r.bit()
	switch r.choice(crcRoots) {
	case 0:
		v.CRC = 8
	case 2:
		v.CRC = 32
	default:
		v.CRC = 16
	}
	v.N401 = uint16(r.cint(1, 4095))
	r.bit()
	if hext {
		r.skipExt()
	}
	r.choice(srRoots)
	r.bit()
	mode := r.choice(modeRoots)
	v.ERM = mode == 0
	if mode == 0 {
		eext := r.bit()
		v.Window = uint8(r.cint(1, 127))
		r.choice(recRoots)
		if eext {
			r.skipExt()
		}
	} else if mode < 0 {
		r.ok = false
	}
	vext := r.bit()
	v.AudioHeader = r.bit()
	if vext {
		r.skipExt()
	}
	if ext {
		r.skipExt()
	}
}

// putType writes a DataType: G.729 Annex A audio, or data.
func putType(w *writer, c *Channel) {
	if c.Kind == Audio {
		w.choice(dtAudio, dtRoots)
		w.choice(audioG729A, audioRoots)
		w.cint(uint32(c.Frames), 1, 256)
		return
	}
	w.choice(dtData, dtRoots)
	w.bit(false) // DataApplicationCapability
	if c.Kind == Control {
		w.choice(appDSVD, appRoots)
	} else {
		w.choice(appUserData, appRoots)
		w.choice(uint32(c.Proto), protoRoots)
	}
	w.cint(c.MaxRate, 0, 0xffffffff)
}

// getType reads a DataType into c. An application or a protocol that
// it cannot read past (nonStandard, T.84, NLPID) fails r.
func getType(r *reader, c *Channel) {
	t := r.choice(dtRoots)
	if t == dtAudio {
		a := r.choice(audioRoots)
		if a != audioG729A {
			// The INTEGER (1..256) of most of them.
			c.Kind = Other
			if a < 1 || a == 7 || a > 10 {
				r.ok = false
			} else {
				r.cint(1, 256)
			}
			return
		}
		c.Kind = Audio
		c.Frames = uint16(r.cint(1, 256))
		return
	}
	if t != dtData {
		c.Kind = Other
		if t != 1 { // only nullData is empty
			r.ok = false
		}
		return
	}
	ext := r.bit()
	app := r.choice(appRoots)
	switch {
	case app < 0 || app == appNonStandard || app == appT84 || app == appNLPID:
		c.Kind = Other
		if app >= 0 {
			r.ok = false
		}
	case app == appDSVD:
		c.Kind = Control
	default:
		p := r.choice(protoRoots)
		if p == 0 {
			r.ok = false
		}
		c.Kind = Other
		if app == appUserData {
			c.Kind = Data
		}
		c.Proto = OtherProto
		if p >= 0 {
			c.Proto = Proto(p)
		}
	}
	c.MaxRate = r.cint(0, 0xffffffff)
	if ext {
		r.skipExt()
	}
}

// putOlc writes OpenLogicalChannel.
func putOlc(w *writer, c *Channel) {
	w.bit(false)
	w.bit(c.HasRev)
	w.cint(uint32(c.LCN), 1, 65535)
	// forwardLogicalChannelParameters
	w.bit(false)
	w.bit(c.Port >= 0)
	if c.Port >= 0 {
		w.cint(uint32(c.Port), 0, 65535)
	}
	putType(w, c)
	w.choice(muxV76Fwd, muxFwdRoots)
	putV76(w, &c.Fwd)
	if !c.HasRev {
		return
	}
	// reverseLogicalChannelParameters
	w.bit(false)
	w.bit(true)
	putType(w, c)
	w.choice(muxV76Rev, muxRevRoots)
	putV76(w, &c.Rev)
}

// getOlc reads OpenLogicalChannel. The multiplex parameters must be
// those of V.76.
func getOlc(r *reader, m *Msg) {
	c := &m.Ch
	ext := r.bit()
	c.HasRev = r.bit()
	c.LCN = uint16(r.cint(1, 65535))
	m.LCN = c.LCN
	fext := r.bit()
	c.Port = -1
	if r.bit() {
		c.Port = int32(r.cint(0, 65535))
	}
	getType(r, c)
	if !r.ok {
		return
	}
	if r.choice(muxFwdRoots) != muxV76Fwd {
		r.ok = false
		return
	}
	getV76(r, &c.Fwd)
	if fext {
		r.skipExt()
	}
	if c.HasRev {
		rext := r.bit()
		mux := r.bit()
		rc := NewChannel()
		getType(r, &rc)
		if !r.ok {
			return
		}
		if mux {
			if r.choice(muxRevRoots) != muxV76Rev {
				r.ok = false
				return
			}
			getV76(r, &c.Rev)
		}
		if rext {
			r.skipExt()
		}
	}
	if ext {
		r.skipExt()
	}
}

// Encode returns m in aligned PER (nil for None, Tcs and OtherMsg).
func Encode(m *Msg) []byte {
	var w writer
	// response starts a response of alternative i.
	response := func(i uint32) {
		w.choice(msgResponse, msgRoots)
		w.choice(i, rspRoots)
		w.bit(false)
	}
	switch m.Type {
	case Olc:
		w.choice(msgRequest, msgRoots)
		w.choice(reqOLC, reqRoots)
		putOlc(&w, &m.Ch)
	case Clc:
		w.choice(msgRequest, msgRoots)
		w.choice(reqCLC, reqRoots)
		w.bit(false)
		w.cint(uint32(m.LCN), 1, 65535)
		w.bit(m.LCSE) // source: user or lcse
	case OlcAck:
		response(rspOLCAck)
		w.bit(false) // no reverse parameters
		w.cint(uint32(m.LCN), 1, 65535)
	case OlcReject:
		response(rspOLCReject)
		w.cint(uint32(m.LCN), 1, 65535)
		w.choice(uint32(m.Cause), causeRoots)
	case ClcAck:
		response(rspCLCAck)
		w.cint(uint32(m.LCN), 1, 65535)
	case TcsAck:
		response(rspTCSAck)
		w.cint(uint32(m.Seq), 0, 255)
	case TcsReject:
		response(rspTCSReject)
		w.cint(uint32(m.Seq), 0, 255)
		cause := uint32(m.Cause)
		if cause >= tcsCauseRoots {
			cause = 0
		}
		w.choice(cause, tcsCauseRoots)
	default:
		return nil
	}
	return w.done()
}

// Decode reads p as a message. It returns false if p is not one (too
// short, or a choice out of range).
func Decode(p []byte, m *Msg) bool {
	r := newReader(p)
	*m = NewMsg(OtherMsg)
	switch r.choice(msgRoots) {
	case msgRequest:
		switch r.choice(reqRoots) {
		case reqOLC:
			m.Type = Olc
			getOlc(r, m)
		case reqCLC:
			m.Type = Clc
			r.bit()
			m.LCN = uint16(r.cint(1, 65535))
			m.LCSE = r.bit()
		case reqTCS:
			m.Type = Tcs
			r.bit()
			r.bits(3)
			m.Seq = uint8(r.cint(0, 255))
		}
	case msgResponse:
		// cause reads a cause of n root alternatives.
		cause := func(n uint32) uint8 {
			if c := r.choice(n); c >= 0 {
				return uint8(c)
			}
			return Unspecified
		}
		switch r.choice(rspRoots) {
		case rspOLCAck:
			m.Type = OlcAck
			r.bit()
			r.bit()
			m.LCN = uint16(r.cint(1, 65535))
		case rspOLCReject:
			m.Type = OlcReject
			r.bit()
			m.LCN = uint16(r.cint(1, 65535))
			m.Cause = cause(causeRoots)
		case rspCLCAck:
			m.Type = ClcAck
			r.bit()
			m.LCN = uint16(r.cint(1, 65535))
		case rspTCSAck:
			m.Type = TcsAck
			r.bit()
			m.Seq = uint8(r.cint(0, 255))
		case rspTCSReject:
			m.Type = TcsReject
			r.bit()
			m.Seq = uint8(r.cint(0, 255))
			m.Cause = cause(tcsCauseRoots)
		}
	}
	return r.ok
}

// UserData returns the user data of V.75: FI 133, then m.
func UserData(m *Msg) []byte { return append([]byte{FIV75}, Encode(m)...) }

// FromUserData reads the user data p. It returns false without FI 133
// or a message after it.
func FromUserData(p []byte, m *Msg) bool {
	*m = NewMsg(None)
	if len(p) < 2 || p[0] != FIV75 {
		return false
	}
	return Decode(p[1:], m)
}
