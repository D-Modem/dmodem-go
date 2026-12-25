// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/pump"
)

// The commands of the text telephones (V.250 6.8, a port of at_text in
// core/at.cpp):
//
//	+MV18S=<mode>,<dflt_ans_mode>,<fbk_time_enable>,<ans_msg_enable>,<probing_en>
//	        the mode chooses the pump, as +MS does (0: back to V.92 if
//	        +MS had a text pump)
//	+MV18R=<0|1>   the mode found is reported before CONNECT
//	+MV18AM="<message>"  the answer message, sent in the probes and,
//	        with <ans_msg_enable>, on answering
//	+MV18P=<2-7>   kept
//	+MBAUDOT=<rate>,<mark>,<space>,<code>  the 5-bit mode: 45 (45.45),
//	        50, 75 or 100 bit/s; the tones in Hz; 0 the figures of the
//	        US TTY, 1 those of ITA2

// mv18Pumps are the pumps of the modes of +MV18S: 1 automoding, 2
// 5-bit, 3 DTMF, 4 EDT, 5 V.21, 6 V.23, 7 Bell 103.
var mv18Pumps = [8]pump.ID{0, pump.V18, pump.Baudot, pump.DTMFText, pump.EDT,
	pump.V21Text, pump.V23Text, pump.B103Text}

// textState is what the terminal keeps for the text telephones.
type textState struct {
	set   pump.TextSettings
	mv18s [5]int
	mv18r int
	mv18p int
}

// textReset sets the text telephones as at the start (ATZ): the US TTY
// at 45.45 bit/s on 1400 and 1800 Hz, probes, no answer message, +MV18S
// off, no +MV18R report.
func (t *Terminal) textReset() {
	t.text = textState{set: pump.DefaultTextSettings, mv18p: 2}
	t.text.mv18s[4] = 1
}

// isTextPump tells that id is a text telephone pump.
func isTextPump(id pump.ID) bool {
	for _, p := range mv18Pumps[1:] {
		if p == id {
			return true
		}
	}
	return false
}

// mv18Report returns the +MV18R line for the mode that the automoding
// found (as +MV18S numbers it; 1 the own mode of V.18), "" when none.
//
//   - found: the mode that the pump reported.
func mv18Report(found pump.ID) string {
	n := map[pump.ID]int{pump.V18: 1, pump.Baudot: 2, pump.DTMFText: 3, pump.EDT: 4,
		pump.V21: 5, pump.V23: 6, pump.Bell103: 7}[found]
	if n == 0 {
		return ""
	}
	return "+MV18R: " + strconv.Itoa(n)
}

// values reads up to len(w) numbers of s, each in its range. A number
// that is left out keeps its value. It returns false (and changes
// nothing) when s is not good.
//
//   - s: the numbers, with commas.
//   - w: the values.
//   - lo, hi: the ranges.
func values(s string, w, lo, hi []int) bool {
	out := append([]int(nil), w...)
	for i := 0; i < len(w) && s != ""; i++ {
		if s[0] >= '0' && s[0] <= '9' {
			n, rest := number(s)
			if n < lo[i] || n > hi[i] {
				return false
			}
			out[i], s = n, rest
		}
		if s != "" {
			if s[0] != ',' {
				return false
			}
			s = s[1:]
		}
	}
	if s != "" {
		return false
	}
	copy(w, out)
	return true
}

// textCommand runs +MV18S, +MV18R, +MV18P, +MV18AM or +MBAUDOT. It
// returns ResError for another command.
//
//   - s: the command after the '+', in the DTE's case.
func (t *Terminal) textCommand(s string) string {
	u := strings.ToUpper(s)
	name := u
	if i := strings.IndexAny(u, "=?"); i >= 0 {
		name = u[:i]
	}
	arg := s[len(name):]
	show := func(x string) string {
		t.send([]byte("\r\n+" + name + ": " + x + "\r\n"))
		return ResOK
	}
	query, rng := arg == "?", arg == "=?"
	set := strings.HasPrefix(arg, "=") && !rng
	v := strings.TrimPrefix(arg, "=")
	ts := &t.text
	switch name {
	case "MV18S":
		switch {
		case query:
			return show(join(ts.mv18s[:]))
		case rng:
			return show("(0-7),(0-7),(0,1),(0,1),(0-2)")
		}
		w := ts.mv18s
		if !set || !values(v, w[:], []int{0, 0, 0, 0, 0}, []int{7, 7, 1, 1, 2}) {
			return ResError
		}
		ts.mv18s = w
		if w[0] != 0 {
			t.modul = mv18Pumps[w[0]]
		} else if isTextPump(t.modul) {
			t.modul = pump.V92
		}
		ts.set.AnswerMsg, ts.set.Probe = w[3] != 0, w[4] != 0
		return ResOK
	case "MV18R", "MV18P":
		x, lo, hi := &ts.mv18r, 0, 1
		if name == "MV18P" {
			x, lo, hi = &ts.mv18p, 2, 7
		}
		switch {
		case query:
			return show(strconv.Itoa(*x))
		case rng:
			return show(fmt.Sprintf("(%d-%d)", lo, hi))
		}
		w := []int{*x}
		if !set || !values(v, w, []int{lo}, []int{hi}) {
			return ResError
		}
		*x = w[0]
		return ResOK
	case "MV18AM":
		const most = 63
		switch {
		case query:
			return show("\"" + ts.set.Msg + "\"")
		case rng:
			return show(fmt.Sprintf("(%d)(32-126)", most))
		case !set:
			return ResError
		}
		if strings.HasPrefix(v, "\"") {
			v = v[1:]
			if k := strings.IndexByte(v, '"'); k >= 0 {
				v = v[:k]
			}
		}
		if len(v) > most {
			return ResError
		}
		for i := range len(v) {
			if v[i] < 32 || v[i] > 126 {
				return ResError
			}
		}
		ts.set.Msg = v
		return ResOK
	case "MBAUDOT":
		w := []int{ts.set.Baud100 / 100, ts.set.Mark, ts.set.Space, b2i(ts.set.ITA2)}
		switch {
		case query:
			return show(join(w))
		case rng:
			return show("(45,50,75,100),(300-3400),(300-3400),(0,1)")
		}
		if !set || !values(v, w, []int{45, 300, 300, 0}, []int{100, 3400, 3400, 1}) || w[1] == w[2] ||
			(w[0] != 45 && w[0] != 50 && w[0] != 75 && w[0] != 100) {
			return ResError
		}
		ts.set.Baud100 = w[0] * 100
		if w[0] == 45 {
			ts.set.Baud100 = 4545
		}
		ts.set.Mark, ts.set.Space, ts.set.ITA2 = w[1], w[2], w[3] != 0
		return ResOK
	}
	return ResError
}

// join returns the numbers of w with commas.
func join(w []int) string {
	s := make([]string, len(w))
	for i, x := range w {
		s[i] = strconv.Itoa(x)
	}
	return strings.Join(s, ",")
}

// b2i returns 1 for true, 0 for false.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cutCommand returns the extended command at the start of s and the
// rest. It ends at a ';' that is not in quotes (the rest is after it),
// or before a '+' and a letter that are not in quotes (the next
// extended command, as the C++ modem takes AT+MS=34+A8E=6), or at the
// end.
func cutCommand(s string) (cmd, rest string) {
	quoted := false
	for i := range len(s) {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case quoted:
		case s[i] == ';':
			return s[:i], s[i+1:]
		case s[i] == '+' && i > 0 && i+1 < len(s) && isLetter(s[i+1]):
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// isLetter tells that c is an ASCII letter.
func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
