// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"math"

	"github.com/D-Modem/dmodem-go/pump"
)

// This file has ETC (Enhanced Throughput Cellular, of AT&T Paradyne) as
// the 3Com Megahertz PC Cards have it, a port of core/etc.h and of its
// parts in core/modem.cpp. Registers.ETC is S116, the ETC flags of the
// cards:
//
//   - bits 0 to 2: ETC is on (/ETC in CONNECT, 82h in AT#UD).
//   - bit 4: the landline side. The transmit level is 6.6 dB lower, and
//     an answerer with ETC not on listens for the 1500 Hz tone of an ETC
//     caller in the first 10 s of the call: the tone turns ETC on.
//   - bit 5: the transmit filter of AT+EF (Registers.EF) on each sample
//     sent, but not on the tones of call progress.
//
// With any flag set, V.42 has an information field of 64 octets and a
// T401 of 3 s, as the firmware presets them (the AT terminal sets
// them).

// The filters of AT+EF: 6 taps in Q14 (4000h a gain of 1), as the
// firmware loads them. Sets 1 to 6 are symmetric low-pass filters about
// the third sample: they remove the high frequencies that the
// pre-emphasis of a cellular voice channel adds.
var etcTaps = [11][6]int16{
	{0, 0, 0, 0, 0, 0x4000},
	{0, -0x0076, 0x0443, 0x3FFE, 0x0443, -0x0076},
	{0, -0x0091, 0x08A9, 0x4367, 0x08A9, -0x0091},
	{0, -0x0056, 0x0D19, 0x44F0, 0x0D19, -0x0056},
	{0, 0x0032, 0x1179, 0x4659, 0x1179, 0x0032},
	{0, 0x00FB, 0x15B6, 0x47A2, 0x15B6, 0x00FB},
	{0, -0x0155, 0x0830, 0x31E5, 0x0830, -0x0155},
	{0, 0x0001, 0x0031, 0x021E, 0x0BDE, 0x20C4},
	{0x000B, 0x0083, 0x02F2, 0x0AB0, 0x15C3, 0x18B4},
	{0, 0x0002, 0x0042, 0x0323, 0x12A0, 0x328F},
	{0x0010, 0x0106, 0x0615, 0x15E3, 0x2C9C, 0x328F},
}

// The flags of S116.
const (
	etcOn       = 0x07 // ETC is on
	etcLandline = 0x10 // the landline side
	etcFilterOn = 0x20 // the transmit filter
)

// EFDefault is the filter of AT+EF at the start: set 5.
const EFDefault = 5

// etcRate is the sample rate of the line.
const etcRate = 8000

// etcLandGain is the transmit gain of the landline side: 6.6 dB less
// (the gains of the firmware for the attenuation 20 of ETC_LAND and
// for its default 13).
const etcLandGain = 3277.0 / 6965

// etcGain returns the gain (a ratio) of a filter set at f Hz.
//
//   - set: the set of AT+EF.
//   - f: the frequency in Hz.
func etcGain(set int, f float64) float64 {
	var re, im float64
	for k, tap := range etcTaps[set] {
		w := 2 * math.Pi * f / etcRate * float64(k)
		re += float64(tap) / 16384 * math.Cos(w)
		im -= float64(tap) / 16384 * math.Sin(w)
	}
	return math.Hypot(re, im)
}

// etcFilter is the transmit filter.
type etcFilter struct {
	c, x [6]float32
}

// start loads a set, scaled to a gain of 1 at 1800 Hz (the carrier of
// V.32bis), so that the level of the carrier stays. The firmware
// scales by its transmit gain in place of that.
//
//   - set: the set of AT+EF; one out of range is set 5.
func (f *etcFilter) start(set int) {
	if set < 0 || set >= len(etcTaps) {
		set = EFDefault
	}
	g := etcGain(set, 1800)
	if g <= 0 {
		g = 1
	}
	for k, tap := range etcTaps[set] {
		f.c[k] = float32(float64(tap) / 16384 / g)
		f.x[k] = 0
	}
}

// process filters the samples s in place, clipped to 16 bits.
func (f *etcFilter) process(s []int16) {
	last := len(f.x) - 1
	for i, v := range s {
		copy(f.x[:last], f.x[1:])
		f.x[last] = float32(v)
		var y float32
		for k, c := range f.c {
			y += c * f.x[last-k]
		}
		s[i] = clip16(float64(y))
	}
}

// clip16 returns v rounded and clipped to 16 bits.
func clip16(v float64) int16 {
	return int16(min(max(math.Round(v), math.MinInt16), math.MaxInt16))
}

// etcDetector finds the 1500 Hz tone of an ETC caller, as the tone bank
// of the firmware does: a band-pass about 50 Hz wide, whose energy must
// be above a floor and above half of all the energy. It measures in
// blocks of 50 ms and needs two in a row: an ETC caller sends 1500 Hz
// for 0.7 s every 2.2 s.
type etcDetector struct {
	a1, a2, g      float32
	x1, x2, y1, y2 float32
	eTone, eAll    float32
	block, n, hits int
	found          bool
}

// etcFloor is the least mean square of the tone (-43 dBm0).
const etcFloor = 12500

// start sets the detector up with nothing found.
func (d *etcDetector) start() {
	r := math.Exp(-math.Pi * 50 / etcRate)
	w := 2 * math.Pi * 1500 / etcRate
	*d = etcDetector{a1: float32(2 * r * math.Cos(w)), a2: float32(-r * r), g: float32(1 - r), block: etcRate / 20}
}

// process takes received samples. It returns true once the tone is
// found.
func (d *etcDetector) process(s []int16) bool {
	for _, v := range s {
		if d.found {
			break
		}
		x := float32(v)
		// (b0 1, b2 -1: the band-pass of the firmware, a gain of 1 at
		// 1500 Hz)
		y := d.g*(x-d.x2) + d.a1*d.y1 + d.a2*d.y2
		d.x2, d.x1 = d.x1, x
		d.y2, d.y1 = d.y1, y
		d.eTone += y * y
		d.eAll += x * x
		if d.n++; d.n < d.block {
			continue
		}
		if d.eTone > 0.5*d.eAll && d.eAll/float32(d.n) > etcFloor {
			d.hits++
		} else {
			d.hits = 0
		}
		d.found = d.hits >= 2
		d.eTone, d.eAll, d.n = 0, 0, 0
	}
	return d.found
}

// etcState is ETC on one call.
type etcState struct {
	tx     bool // the transmit filter runs
	filter etcFilter
	listen int // the samples left to listen for the tone of a caller
	det    etcDetector
	peer   bool    // the landline side found an ETC caller
	gain   float32 // the transmit gain
}

// etcStart sets ETC up for a new call from S116 and AT+EF. The lock is
// held.
func (m *Modem) etcStart() {
	f := m.S.ETC
	m.etc = etcState{tx: f&etcFilterOn != 0, gain: 1}
	if m.etc.tx {
		m.etc.filter.start(m.S.EF)
	}
	if !m.caller && f&etcLandline != 0 && f&etcOn == 0 {
		m.etc.listen = 10 * etcRate
		m.etc.det.start()
	}
	if f&etcLandline != 0 {
		m.etc.gain = etcLandGain
	}
}

// etcOn tells that ETC is on: S116 bits 0 to 2, or the landline side
// found an ETC caller. The lock is held.
func (m *Modem) etcOn() bool { return m.S.ETC&etcOn != 0 || m.etc.peer }

// ETCOn tells that ETC is on in this call or the last one: S116 bits
// 0 to 2, or the landline side found an ETC caller.
func (m *Modem) ETCOn() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.etcOn()
}

// etcListen gives the received samples to the detector of an ETC
// caller while it listens. The lock is held.
func (m *Modem) etcListen(in []int16) {
	if m.etc.listen <= 0 {
		return
	}
	m.etc.listen -= len(in)
	if m.etc.det.process(in) {
		m.etc.listen = 0
		m.etc.peer = true
		m.logf("ETC: the caller's 1500 Hz tone, ETC on")
	}
}

// etcSend filters the samples to send and sets their gain: the filter
// not on the tones of call progress, and no gain on a clear channel or
// V.91, whose codes must stay as they are. The lock is held.
func (m *Modem) etcSend(out []int16) {
	if m.etc.tx && m.cur != pump.CallProg {
		m.etc.filter.process(out)
	}
	if m.etc.gain != 1 && m.cur != pump.Clear && m.cur != pump.V91 {
		for i, v := range out {
			out[i] = clip16(float64(float32(v) * m.etc.gain))
		}
	}
}
