// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package country has the countries that the modem can be set up for:
// their T.35 codes (+GCI), their names, the parameters of their
// dialling and call progress, the tones of their networks, and the
// national rules that the modem applies by itself (the repeated call
// attempts, the times on hook, the limits of S7 and S11). It is a port
// of modem_homolog.h, homolog_data.cpp, national.cpp and tones.cpp of
// the C++ modem.
package country

import "strings"

// Params are the parameters of a country. The times are in 10 ms
// steps unless the name tells otherwise. Call progress uses
// CallingTone, the busy cadence and its cycles, and the pulse times;
// the AT terminal uses DialPause (S8) and HookFlash (S24). The others
// are kept as the C++ modem has them.
type Params struct {
	DialPause, HookFlash                            int // S8 in seconds, S24 in 10 ms
	PulseMake, PulseBreak, PulsePattern, PulseGap   int // pulse dialling, ms
	DTMFHighLevel, DTMFLevelDiff                    int
	DialModifiers, ABCDPermitted, CommaLimit        int
	CallingTone                                     int // > 0: the V.25 calling tone
	TransmitLevel                                   int
	DialToneTime, DialToneFilter, DialToneThreshold int
	// BusyOnMin to BusyOffMax are the bounds of the busy cadence;
	// BusyCycles is the cycles it takes.
	BusyOnMin, BusyOnMax, BusyOffMin, BusyOffMax int
	BusyCycles, BusyFilter                       int
	RingbackOnMin, RingbackOnMax, RingbackCycles int
	BufferLength, NoiseFilter                    int
}

// Set is a country of the table of parameters.
type Set struct {
	// Code is the T.35 code, or above 0xff a code of our own.
	Code int
	// Name is in upper case, words joined by '_'.
	Name string
	P    *Params
}

// Tone is a tone of a network and its cadence.
type Tone struct {
	F1, F2 int     // Hz; F2 0: one tone
	Mod    float32 // F1 modulated at this frequency (Hz), or 0
	// Cadence is the seconds on and off in turn from on, round and
	// round; none: continuous.
	Cadence []float32
}

// Tones are the tones of a country's network.
type Tones struct {
	Name    string
	Ringing Tone // the ringing tone that the caller hears
	RingHz  int  // the frequency of the ring signal
	Dial    Tone
	Busy    Tone // the called line is busy
	// Congestion is the tone of the network's lines or switches busy.
	Congestion Tone
}

// Country is the country that the modem is set up for: a set of
// parameters, and the tones of its network.
type Country struct {
	Set
	// Tones are the country's tones, nil when the list of the ITU has
	// none.
	Tones *Tones
	// TonesOnly tells that the name was of a country of the tones that
	// has no set of parameters: the parameters are those of the USA.
	TonesOnly bool
	// Rules are the national rules.
	Rules Rules
}

// DefaultCode is the code of the country at the start: the USA.
const DefaultCode = 0xb5

// normal returns a name in upper case, with spaces, '-' and '.' as '_'.
func normal(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '.':
			return '_'
		}
		return r
	}, strings.ToUpper(name))
}

// FindTones returns the tones of a country by its name or another name
// of it (the case, spaces, '-' and '.' do not matter), nil for none.
//
//   - name: the name.
func FindTones(name string) *Tones {
	n := normal(name)
	if a, ok := toneAliases[n]; ok {
		n = a
	}
	for i := range toneTable {
		if toneTable[i].Name == n {
			return &toneTable[i]
		}
	}
	return nil
}

// of returns the Country of a set of parameters.
func of(s Set) Country {
	return Country{Set: s, Tones: FindTones(s.Name), Rules: RulesFor(s.Name)}
}

// ByCode returns the country of a T.35 code; false when there is none.
//
//   - code: the code.
func ByCode(code int) (Country, bool) {
	for _, s := range Sets {
		if s.Code == code {
			return of(s), true
		}
	}
	return Country{}, false
}

// Default returns the country at the start (DefaultCode).
func Default() Country {
	c, _ := ByCode(DefaultCode)
	return c
}

// ByName returns a country by its name: a set of parameters, or else a
// country of the tones with the parameters of the USA (TonesOnly). It
// returns false for a name of neither.
//
//   - name: the name (the case, spaces, '-' and '.' do not matter).
func ByName(name string) (Country, bool) {
	n := normal(name)
	t := FindTones(n)
	for _, s := range Sets {
		if s.Name == n || (t != nil && FindTones(s.Name) == t) {
			return of(s), true
		}
	}
	if t == nil {
		return Country{}, false
	}
	c := Default()
	c.Tones, c.TonesOnly = t, true
	return c, true
}

// DisplayName returns the name of the country as ATI7 gives it: for a
// country of the tones only, the tones' name, then that of the
// parameters ("ALBANIA (USA line)").
func (c Country) DisplayName() string {
	if c.TonesOnly && c.Tones != nil {
		return c.Tones.Name + " (" + c.Name + " line)"
	}
	return c.Name
}
