// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import "github.com/D-Modem/dmodem-go/voice"

// The voice mode (+FCLASS=8, V.253), a port of the voice part of
// core/modem.cpp. The AT terminal parses the +V commands. The modem
// runs the engine of package voice on the samples of the line, plays
// the strings of +VTS, dials in voice mode, and ends the commands when
// the line ends the call.
//
// The results come as EvVoice events. The octets for the DTE (the
// samples and the events of the line) come as EvVoiceData events, in
// order with the results. The engine reads the DTE's octets through
// Config.OnVoiceRead.

// The events of the voice mode.
const (
	// EvVoice is a result of the voice mode: Text is OK, CONNECT,
	// ERROR, BUSY or NO ANSWER.
	EvVoice EventKind = 13
	// EvVoiceData has octets for the DTE in Text: samples, events of
	// the line, <DLE><ETX>.
	EvVoiceData EventKind = 14
	// EvVoiceCall tells that +FAA=1 made the voice call a fax call
	// (Text FAX: a fax machine's CNG) or a data call (Text DATA: a data
	// modem's calling tone). The engine stopped and the call is held:
	// the terminal answers it in class 1, or in data mode with an
	// adaptive answer.
	EvVoiceCall EventKind = 15
)

// The devices of +VLS (V.253 10.2.4.1).
const (
	VoiceDeviceNone = 0 // on hook
	VoiceDeviceLine = 1 // the telephone line
)

// VoiceTone is one element of a +VTS string: a DTMF digit, a hook
// flash, or a tone of F1 and F2 Hz (0: none), for D times 10 ms.
type VoiceTone struct {
	DTMF   byte
	F1, F2 int
	D      int
	Flash  bool
}

// voiceMode is the state of the voice mode.
type voiceMode struct {
	e      *voice.Engine
	set    voice.Settings
	device int
	cmd    voice.Cmd // the command that runs, -1 for none
	tones  []VoiceTone
	next   int
	// A voice dial: it runs; it plays the digits; when the digits
	// ended (the time of the line in ms).
	dialing, digits bool
	since           int64
	waitS           int // S7 of the dial
	// The DTE's samples of a stream whose line went, discarded up to
	// their end code.
	drain, drainDLE, drainDuplex bool
	// The calling tones (CNG, CT) that the handover of +FAA saw.
	cngSeen, ctSeen int
}

// voiceNone is the command of voiceMode when none runs.
const voiceNone voice.Cmd = -1

// Next gives the engine the next octet from the DTE.
func (m *Modem) voiceRead() (byte, bool) {
	if m.cfg.OnVoiceRead == nil {
		return 0, false
	}
	return m.cfg.OnVoiceRead()
}

// voiceDTE is the DTE's side of the engine.
type voiceDTE struct{ m *Modem }

// Next gives the next octet from the DTE.
func (d voiceDTE) Next() (byte, bool) { return d.m.voiceRead() }

// VoiceSet gives the modem the settings of the voice mode. The engine
// reads them when it needs them.
func (m *Modem) VoiceSet(s voice.Settings) {
	m.mu.Lock()
	m.v.set = s
	m.mu.Unlock()
}

// VoiceDevice returns the device of +VLS that the engine is on
// (VoiceDeviceNone when it does not run).
func (m *Modem) VoiceDevice() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.v.e == nil {
		return VoiceDeviceNone
	}
	return m.v.device
}

// VoiceSetDevice runs +VLS. It returns 1 when the engine starts on the
// line (its OK comes as EvVoice), 0 when nothing more comes (the engine
// was there, or it stops), and -1 for a device that the modem does not
// have (a Go line has no handset).
//
//   - device: VoiceDeviceNone or VoiceDeviceLine.
func (m *Modem) VoiceSetDevice(device int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case device == VoiceDeviceNone:
		if m.v.e != nil {
			m.voiceStop()
		}
		return 0
	case device != VoiceDeviceLine:
		return -1
	case m.v.e != nil:
		return 0
	}
	m.caller = false
	if !m.voiceStart() {
		return -1
	}
	return 1
}

// voiceStart starts the engine on the line. It returns false when a
// call runs. The lock is held.
func (m *Modem) voiceStart() bool {
	if m.v.e != nil {
		return true
	}
	if m.state != Idle || m.pump != nil || m.fax != nil {
		return false
	}
	m.cid.rx = nil
	m.v.e = voice.NewEngine(8000, &m.v.set)
	m.v.device = VoiceDeviceLine
	m.v.cmd = voiceNone
	m.logf("voice: the engine starts\n")
	return true
}

// VoiceStop stops the engine: the line goes on hook.
func (m *Modem) VoiceStop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.v.e != nil {
		m.voiceStop()
	}
}

// voiceStop stops the engine. The lock is held.
func (m *Modem) voiceStop() {
	m.v = voiceMode{set: m.v.set, cmd: voiceNone}
	m.logf("voice: the engine stops\n")
}

// VoiceCommand runs +VTX, +VRX or +VTR. The DTE's octets go to the
// engine until it reports (EvVoice). It returns false without an
// engine, or for another command.
//
//   - cmd: voice.CmdTx, voice.CmdRx or voice.CmdDuplex.
func (m *Modem) VoiceCommand(cmd voice.Cmd) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch cmd {
	case voice.CmdTx, voice.CmdRx, voice.CmdDuplex:
		return m.voiceCommand(cmd)
	}
	return false
}

// voiceCommand gives a command to the engine. The lock is held.
func (m *Modem) voiceCommand(cmd voice.Cmd) bool {
	if m.v.e == nil {
		return false
	}
	m.v.cmd = cmd
	return m.v.e.Command(cmd)
}

// VoiceTones plays a +VTS string, element by element. OK comes after
// the last. It returns false without an engine.
//
//   - tones: the elements. They must not be empty.
func (m *Modem) VoiceTones(tones []VoiceTone) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.v.e == nil || len(tones) == 0 {
		return false
	}
	m.v.tones, m.v.next = tones, 0
	return m.voiceToneNext()
}

// voiceToneNext gives the next element of the +VTS string to the
// engine. The lock is held.
func (m *Modem) voiceToneNext() bool {
	t := m.v.tones[m.v.next]
	m.v.next++
	m.v.set.ToneTime = t.D
	switch {
	case t.Flash:
		// (a Go line has no hook to flash: silence)
		m.v.set.Tone1, m.v.set.Tone2 = 0, 0
		return m.voiceCommand(voice.CmdBeep)
	case t.DTMF != 0:
		m.v.set.DTMF = t.DTMF
		return m.voiceCommand(voice.CmdDTMF)
	}
	m.v.set.Tone1, m.v.set.Tone2 = t.F1, t.F2
	return m.voiceCommand(voice.CmdBeep)
}

// DTMFTones returns the DTMF digits of number as +VTS elements: each
// for ms, with ms of silence between them.
//
//   - number: the dial string.
//   - ms: S11, the time of a digit in ms.
func DTMFTones(number string, ms int) []VoiceTone {
	var tones []VoiceTone
	d := ms / 10
	for i := range len(number) {
		c := upper(number[i])
		if !dtmfDigit(c) {
			continue
		}
		if len(tones) > 0 {
			tones = append(tones, VoiceTone{D: d})
		}
		tones = append(tones, VoiceTone{DTMF: c, D: d})
	}
	return tones
}

// upper returns c in upper case.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// dtmfDigit tells whether c is a DTMF digit: 0-9, *, #, A-D.
func dtmfDigit(c byte) bool {
	return c >= '0' && c <= '9' || c == '*' || c == '#' || c >= 'A' && c <= 'D'
}

// VoiceDial runs ATD in voice mode (V.253 9.1.1). The line is taken as
// the caller (an implied +VLS=1). On an analogue line, the modem dials
// the number in DTMF after 2 s for the dial tone. The result comes as
// EvVoice: OK when the call is answered, BUSY, NO ANSWER (S7) or
// ERROR. With the line taken already, the modem dials the digits as
// DTMF on it, and OK follows them. It returns 1 when the result comes
// later, 0 for OK now (no digits), and -1 when it cannot start.
//
//   - number: the dial string.
//   - dtmfMs: S11, the time of a DTMF digit and of the gap after it.
//   - waitS: S7, the time for the answer in seconds.
func (m *Modem) VoiceDial(number string, dtmfMs, waitS int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.v.waitS = waitS
	tones := DTMFTones(number, dtmfMs)
	if m.v.e != nil {
		if len(tones) == 0 {
			return 0
		}
		m.v.tones, m.v.next = tones, 0
		if !m.voiceToneNext() {
			return -1
		}
		return 1
	}
	m.caller = true
	m.logf("voice dial: %s\n", number)
	if !m.voiceStart() {
		m.caller = false
		return -1
	}
	m.v.dialing, m.v.since = true, m.nowMs()
	if m.S.Dial.Analog {
		// A telephone line: 2 s for the dial tone, then the number in
		// DTMF. The engine's first OK (the line taken) starts them.
		m.v.tones = append([]VoiceTone{{D: 200}}, tones...)
		m.v.digits = true
	}
	return 1
}

// voiceDialCheck checks a voice dial's timers and tones. On any line
// (V.253 9.1.1): BUSY on a busy cadence, answered on an answer tone
// (the far end is a modem or a fax machine). On a line that does not
// tell of the answer (Registers.LineAnswers), also answered when +VRN has gone with
// no ring of a ringing tone (10.2.6), or when +VRA has gone since the
// last ring ended (10.2.5). NO ANSWER after S7. The lock is held.
func (m *Modem) voiceDialCheck() {
	gone := m.nowMs() - m.v.since
	t := m.v.e.Tones()
	s7 := int64(m.v.waitS) * 1000
	switch {
	case t.Busy > 0:
		m.logf("voice dial: busy tone\n")
		m.voiceDialEnd("BUSY")
		return
	case t.Ans2100 > 0 || t.Ans2225 > 0:
		m.logf("voice dial: answer tone\n")
		m.voiceAnswered()
		return
	}
	if !m.S.LineAnswers {
		never, after := int64(m.v.set.RingNever)*1000, m.v.set.RingAfter*100
		switch {
		case t.Rings == 0 && gone >= never && never <= s7:
			m.logf("voice dial: no ringing tone in +VRN\n")
			m.voiceAnswered()
			return
		case t.Rings > 0 && !t.Ringing && t.QuietMs >= after:
			m.logf("voice dial: ringing tone gone (%d rings)\n", t.Rings)
			m.voiceAnswered()
			return
		}
	}
	if gone >= s7 {
		m.logf("voice dial: no answer in S7\n")
		m.voiceDialEnd("NO ANSWER")
	}
}

// voiceAnswered ends a voice dial: the call is answered, OK. The lock
// is held.
func (m *Modem) voiceAnswered() {
	m.v.dialing = false
	m.event(Event{Kind: EvVoice, Text: "OK"})
}

// voiceDialEnd ends a voice dial that failed: on hook, the result r.
// NO CARRIER, which V.253 does not have in voice mode (Table 3), is
// ERROR. The lock is held.
//
//   - r: the result.
func (m *Modem) voiceDialEnd(r string) {
	if r == "NO CARRIER" {
		r = "ERROR"
	}
	m.voiceStop()
	m.event(Event{Kind: EvVoice, Text: r})
}

// LineAnswered tells that the line (SIP) has the far end's answer: a
// voice dial ends with OK.
func (m *Modem) LineAnswered() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.v.dialing {
		m.logf("voice dial: answered\n")
		m.voiceAnswered()
	}
}

// LineDropped tells that the line ended the call (the far end hung
// up). A voice dial ends with ERROR. A voice call reports <DLE>l (V.253's
// loop current interruption) and ends its command: the samples of +VRX
// end with <DLE><ETX> and OK; +VTX and +VTR end when the DTE ends them;
// the tones of +VTS give ERROR. Another call hangs up.
func (m *Modem) LineDropped() {
	m.mu.Lock()
	switch {
	case m.v.dialing:
		m.voiceDialEnd("ERROR")
	case m.v.e != nil:
		m.voiceLineGone()
	default:
		m.mu.Unlock()
		if m.State() != Idle {
			m.HangupCause(CauseLineDropped)
		}
		return
	}
	m.mu.Unlock()
}

// voiceLineGone ends a voice call that the line ended. The lock is
// held.
func (m *Modem) voiceLineGone() {
	cmd := m.v.cmd
	m.logf("voice: the line ended the call\n")
	m.voiceStop()
	out := "\x10l"
	switch cmd {
	case voice.CmdRx:
		m.event(Event{Kind: EvVoiceData, Text: out + "\x10\x03"})
		m.event(Event{Kind: EvVoice, Text: "OK"})
		return
	case voice.CmdTx, voice.CmdDuplex:
		m.v.drain, m.v.drainDLE, m.v.drainDuplex = true, false, cmd == voice.CmdDuplex
		m.event(Event{Kind: EvVoiceData, Text: out})
		m.voiceDrain()
		return
	}
	m.event(Event{Kind: EvVoiceData, Text: out})
	if cmd == voice.CmdBeep || cmd == voice.CmdDTMF {
		m.event(Event{Kind: EvVoice, Text: "ERROR"})
	}
}

// voiceDrain discards the DTE's samples of a +VTX or +VTR whose line
// went, up to their end (+VTX's <DLE><ETX>, <DLE>! or <DLE><CAN>, +VTR's
// <DLE>^ only): then +VTR's <DLE><ETX>, and OK. The lock is held.
func (m *Modem) voiceDrain() {
	for m.v.drain {
		c, ok := m.voiceRead()
		if !ok {
			return
		}
		if !m.v.drainDLE {
			m.v.drainDLE = c == voice.DLE
			continue
		}
		m.v.drainDLE = false
		if m.v.drainDuplex && c != '^' || !m.v.drainDuplex && c != voice.ETX && c != '!' && c != voice.CAN {
			continue
		}
		m.v.drain = false
		if m.v.drainDuplex {
			m.event(Event{Kind: EvVoiceData, Text: "\x10\x03"})
		}
		m.event(Event{Kind: EvVoice, Text: "OK"})
	}
}

// voiceProcess runs the engine on the samples, and gives its results to
// the DTE. A +VTS string's OK comes after its last element. The lock
// is held.
//
//   - in, out: the samples of the line.
func (m *Modem) voiceProcess(in, out []int16) {
	b, st := m.v.e.Process(in, out, voiceDTE{m})
	if len(b) > 0 {
		m.event(Event{Kind: EvVoiceData, Text: string(b)})
	}
	if m.v.dialing {
		// The engine's OKs (the line taken, a digit played) are not
		// the dial's, which comes with the answer. While it dials,
		// each OK plays the next digit, and the timers start from the
		// last.
		if st == voice.StatusOK && m.v.digits {
			if m.v.next < len(m.v.tones) {
				m.voiceToneNext()
				return
			}
			m.v.digits = false
			m.v.cmd, m.v.tones, m.v.next = voiceNone, nil, 0
			m.v.since = m.nowMs()
			m.logf("voice dial: dialled\n")
		}
		if st == voice.StatusOK {
			st = voice.StatusNone
		}
		if !m.v.digits {
			m.voiceDialCheck()
		}
		if m.v.e == nil {
			return
		}
	}
	if st == voice.StatusOK && m.v.next < len(m.v.tones) {
		m.voiceToneNext()
		return
	}
	switch st {
	case voice.StatusOK, voice.StatusError:
		m.v.cmd, m.v.tones, m.v.next = voiceNone, nil, 0
		m.event(Event{Kind: EvVoice, Text: map[voice.Status]string{voice.StatusOK: "OK", voice.StatusError: "ERROR"}[st]})
	case voice.StatusConnect:
		m.event(Event{Kind: EvVoice, Text: "CONNECT"})
	}
	m.voiceCallingTones()
}

// voiceCallingTones makes the voice call a fax or data call when +FAA=1
// and a calling tone comes in the voice command state (no command, tone
// string or dial runs): CNG makes a fax call, the calling tone of a data
// modem (V.25) a data call. The engine stops, and EvVoiceCall tells the
// terminal, which answers the held call. The lock is held.
func (m *Modem) voiceCallingTones() {
	if m.v.e == nil {
		return
	}
	t := m.v.e.Tones()
	fax, data := t.CNG != m.v.cngSeen, t.CT != m.v.ctSeen
	if !fax && !data || !m.ad.next || m.v.dialing || m.v.cmd != voiceNone || m.v.drain || len(m.v.tones) > 0 {
		return
	}
	kind := map[bool]string{true: "FAX", false: "DATA"}[fax]
	m.logf("voice: a calling tone, +FAA=1: a %s call\n", kind)
	m.voiceStop()
	m.event(Event{Kind: EvVoiceCall, Text: kind})
}
