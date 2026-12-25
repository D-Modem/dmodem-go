// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package country

// The national rules that the modem applies by itself. The sources are
// ETS 300 001 (5.6.7, 6.3.1), TBR 21 and ES 203 021 (4.8.3, 4.9),
// AS/CA S002 (5.3.5.5, 5.5.1.9), PTC 200 and the rules of Japan.

// Rules are the limits of a country; 0 is "no limit".
type Rules struct {
	// AnswerMinMs is the least time from the start of the ring signal
	// to the auto answer.
	AnswerMinMs int
	// DTMFMinMs is the least DTMF tone and pause (S11 sets the two).
	DTMFMinMs int
	// WaitMaxS is the most time to wait for the answer after the
	// dialling (S7).
	WaitMaxS int
	// OnhookMinMs and OnhookAfterInMs are the least times on hook
	// before a new call: after a call that we made, and after one
	// that we answered.
	OnhookMinMs, OnhookAfterInMs int
	// RetryFirstS is the least time before attempts 2 to RetryShort+1
	// to one number after calls that were not successful (t10), and
	// RetryNextS that before each attempt after them (t11).
	RetryFirstS, RetryNextS int
	RetryShort              int
	// RetryMax is the highest number of attempts that are not
	// successful in a series (0: no limit). A new series starts after
	// SeriesMin minutes.
	RetryMax, SeriesMin int
	// TxLevel is the default transmit level, dB below 0 dBm0 (0: 9),
	// TxLevelMin the least (0: 9), and TxLevelFixed tells that the
	// user cannot change it.
	TxLevel, TxLevelMin int
	TxLevelFixed        bool
}

// tbr21 returns the rules of TBR 21 and ES 203 021, which the countries
// of the European Economic Area, Switzerland and the United Kingdom use:
// 1.5 s on hook before a new call (4.9), the times between two attempts
// (5 s at least) and 15 attempts at most (4.8.3). A series that has no
// national time ends after 120 minutes, as in Germany.
//
//   - first, next: the times before the attempts, s.
func tbr21(first, next int) Rules {
	return Rules{OnhookMinMs: 1500, OnhookAfterInMs: 1500, RetryFirstS: first, RetryNextS: next,
		RetryShort: 1, RetryMax: 15, SeriesMin: 120}
}

// with returns r changed by f.
func with(r Rules, f func(*Rules)) Rules {
	f(&r)
	return r
}

// The rules of ETS 300 001 table 5.6.7.1 (t10, t11) and its national
// notes, table 6.3.1 (t1), and of the countries outside Europe.
var (
	r5x60  = tbr21(5, 60)
	answer = func(r Rules, ms int) Rules { return with(r, func(r *Rules) { r.AnswerMinMs = ms }) }
	// ETS 300 001 4.4.2.2: -10 dBm, which the user cannot change
	fixed10 = func(r Rules) Rules { return with(r, func(r *Rules) { r.TxLevel, r.TxLevelFixed = 10, true }) }

	nationalRules = map[string]Rules{
		// AS/CA S002: 5 s between attempts, 15 at most (5.3.5.5);
		// 50 ms of DTMF and 70 ms of pause at least (5.5.1.9); the
		// data level 1 dB under the pumps' (5.4.2.3)
		"AUSTRALIA": {DTMFMinMs: 70, TxLevel: 10, TxLevelMin: 10, RetryFirstS: 5, RetryNextS: 5,
			RetryShort: 1, RetryMax: 15, SeriesMin: 120},
		"AUSTRIA": tbr21(5, 30),
		"BELGIUM": answer(r5x60, 4000),
		// 5 s before attempts 2 and 3, 60 s after them, 12 at most
		"BULGARIA":       with(tbr21(5, 60), func(r *Rules) { r.RetryShort, r.RetryMax = 2, 12 }),
		"CTR21EUROPE":    tbr21(5, 5),
		"CYPRUS":         answer(r5x60, 6000),
		"CZECH_REPUBLIC": fixed10(tbr21(30, 30)),
		"DENMARK":        tbr21(5, 5),
		"ESTONIA":        tbr21(5, 5),
		"FINLAND":        r5x60,
		// 2 s on hook after our call, 6 s after an answered one; 1
		// minute before a new attempt; 5 s from the ring to the answer;
		// a factory level of -10 dBm that the user can change
		"FRANCE": with(tbr21(60, 60), func(r *Rules) {
			r.OnhookMinMs, r.OnhookAfterInMs, r.AnswerMinMs, r.TxLevel = 2000, 6000, 5000, 10
		}),
		"GERMANY":     tbr21(30, 30),
		"GREECE":      r5x60,
		"HUNGARY":     r5x60,
		"ICELAND":     r5x60,
		"IRELAND":     r5x60,
		"ITALY":       answer(r5x60, 6000),
		"JAPAN":       {WaitMaxS: 120, RetryShort: 1}, // on hook 2 minutes after the dialling
		"LATVIA":      tbr21(5, 5),
		"LITHUANIA":   tbr21(5, 5),
		"LUXEMBOURG":  answer(r5x60, 5000),
		"MALTA":       tbr21(5, 5),
		"NETHERLANDS": r5x60,
		// PTC 200: 3 s from the ring to the answer; 10 attempts in 30
		// minutes, 30 s between them
		"NEW_ZEALAND": {AnswerMinMs: 3000, RetryFirstS: 30, RetryNextS: 30, RetryShort: 1, RetryMax: 10, SeriesMin: 30},
		"NORWAY":      r5x60,
		"POLAND":      tbr21(5, 120),
		"PORTUGAL":    tbr21(60, 60),
		"ROMANIA":     tbr21(5, 5),
		"SLOVAKIA":    tbr21(5, 5),
		"SLOVENIA":    tbr21(5, 5),
		"SPAIN":       fixed10(tbr21(5, 5)),
		"SWEDEN":      tbr21(5, 60),
		"SWITZERLAND": r5x60,
		"UK":          tbr21(5, 5),
	}
)

// RulesFor returns the rules of a country by its name in the table of
// parameters; no limits for a country with none.
//
//   - name: the name.
func RulesFor(name string) Rules {
	if r, ok := nationalRules[name]; ok {
		return r
	}
	return Rules{RetryShort: 1}
}

// Verdict is what a new call to a number can do.
type Verdict int

// The verdicts.
const (
	Ok          Verdict = iota
	Delayed             // too soon after the last attempt
	Blacklisted         // too many attempts in the series
)

// maxNumbers is the most numbers that CallAttempts keeps: the oldest
// goes for a new one.
const maxNumbers = 20

// attempt is the record of a number whose last calls were not
// successful.
type attempt struct {
	number          string
	failures        int   // in this series
	firstMs, lastMs int64 // the first and the last failure of the series
}

// CallAttempts keeps the numbers whose last calls were not successful.
// A new call to one of them is delayed until the country's time has
// passed, and blacklisted after the country's highest number of
// attempts. The zero value is ready to use.
type CallAttempts struct {
	v []attempt
}

// NumberOf returns a dial string as a number: its digits, '*', '#',
// 'A' to 'D' and '+' up to a ';' (the modifiers and the spaces are not
// part of it).
//
//   - dial: the dial string.
func NumberOf(dial string) string {
	var b []byte
	for i := 0; i < len(dial) && dial[i] != ';'; i++ {
		c := dial[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if (c >= '0' && c <= '9') || c == '*' || c == '#' || c == '+' || (c >= 'A' && c <= 'D') {
			b = append(b, c)
		}
	}
	return string(b)
}

// find returns the index of a number's record, -1 for none. A record
// whose series ended is taken out.
func (a *CallAttempts) find(number string, nowMs int64, r Rules) int {
	for i, e := range a.v {
		if e.number != number {
			continue
		}
		if r.SeriesMin != 0 && nowMs-e.firstMs >= int64(r.SeriesMin)*60000 {
			a.v = append(a.v[:i], a.v[i+1:]...)
			return -1
		}
		return i
	}
	return -1
}

// verdict returns the verdict for a record.
func verdict(e attempt, nowMs int64, r Rules) Verdict {
	switch {
	case e.failures == 0:
		return Ok
	case r.RetryMax != 0 && e.failures >= r.RetryMax:
		return Blacklisted
	}
	wait := r.RetryNextS
	if e.failures <= r.RetryShort {
		wait = r.RetryFirstS
	}
	if nowMs-e.lastMs < int64(wait)*1000 {
		return Delayed
	}
	return Ok
}

// Check returns what a new call to a number can do.
//
//   - number: the number (NumberOf).
//   - nowMs: the time now.
//   - r: the rules.
func (a *CallAttempts) Check(number string, nowMs int64, r Rules) Verdict {
	if number == "" {
		return Ok
	}
	if i := a.find(number, nowMs, r); i >= 0 {
		return verdict(a.v[i], nowMs, r)
	}
	return Ok
}

// Failed notes that the call to a number was not successful.
//
//   - number: the number.
//   - nowMs: the time now.
//   - r: the rules.
func (a *CallAttempts) Failed(number string, nowMs int64, r Rules) {
	if number == "" || (r.RetryFirstS == 0 && r.RetryNextS == 0 && r.RetryMax == 0) {
		return
	}
	i := a.find(number, nowMs, r)
	if i < 0 {
		if len(a.v) >= maxNumbers {
			a.v = a.v[1:]
		}
		a.v = append(a.v, attempt{number: number, firstMs: nowMs})
		i = len(a.v) - 1
	}
	a.v[i].failures = min(a.v[i].failures+1, 255)
	a.v[i].lastMs = nowMs
}

// Succeeded notes that the call to a number was successful: a new
// series.
//
//   - number: the number.
func (a *CallAttempts) Succeeded(number string) {
	for i, e := range a.v {
		if e.number == number {
			a.v = append(a.v[:i], a.v[i+1:]...)
			return
		}
	}
}

// Listed returns the numbers that have a verdict now (Delayed or
// Blacklisted).
//
//   - v: the verdict.
//   - nowMs: the time now.
//   - r: the rules.
func (a *CallAttempts) Listed(v Verdict, nowMs int64, r Rules) []string {
	var out []string
	for i := 0; i < len(a.v); {
		n := a.v[i].number
		j := a.find(n, nowMs, r)
		if j < 0 {
			continue
		}
		if verdict(a.v[j], nowMs, r) == v {
			out = append(out, n)
		}
		i++
	}
	return out
}
