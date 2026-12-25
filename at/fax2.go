// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax"
)

// The class 2 and 2.0 commands (T.32), a port of at_fax2 and
// fax2_param_cmd of core/at.cpp. The modem runs T.30 (fax.Class2); the
// DTE gives +FDT, +FDR, +FET and +FKS, and the settings below.

// The identity of the modem (+FMI, +FMM, +FMR; +GMI ...).
const (
	idAuthor  = dmodem.Author
	idProduct = dmodem.Product
	idVersion = dmodem.Version
)

// fax2Names maps class 2's names of the commands that 2.0 renamed to
// 2.0's.
var fax2Names = map[string]string{
	"FLID": "FLI", "FDCC": "FCC", "FDIS": "FIS", "FDCS": "FCS", "FBOR": "FBO",
	"FK": "FKS", "FPTS": "FPS", "FHNG": "FHS", "FMFR": "FMI", "FMDL": "FMM",
	"FREV": "FMR", "FCIG": "FPI", "FSPL": "FLP",
}

// fax2Ranges are the ranges of +FCC and +FIS (and +FCS): vr, br, wd,
// ln, df, ec, bf, st (MH only: the DTE's pages are MH whatever the
// line's).
const fax2Ranges = "(0,1),(0-13),(0-2),(0-2),(0),(0-2),(0),(0-7)"

// fax2Max are the highest values of +FCC and +FIS.
var fax2Max = [8]int{1, 13, 2, 2, 0, 2, 0, 7}

// fax2Defaults are +FCC and +FIS at the start: fine, 14400 bit/s, A4,
// any length, MH, no ECM, 0 ms.
var fax2Defaults = [8]int{1, 5, 0, 2, 0, 0, 0, 0}

// fax2Param is a T.32 parameter that the engine keeps but the
// interpreter checks: its values at the start and its highest values
// (T.32 Appendix I, Table I.1); the lowest is 0.
type fax2Param struct {
	n         int
	start, hi [4]int
}

// fax2Params are the checked parameters. +FFC: vrc 0 to 3, dfc 0 to 2,
// lnc 0 to 3, wdc 0 to 2.
var fax2Params = map[string]fax2Param{
	"FNR": {4, [4]int{}, [4]int{1, 1, 1, 1}},
	"FIE": {1, [4]int{}, [4]int{1}},
	"FCQ": {2, [4]int{1, 0}, [4]int{2, 2}},
	"FRQ": {2, [4]int{}, [4]int{0x64, 0xff}},
	"FCT": {1, [4]int{0x1e}, [4]int{0xff}},
	"FRY": {1, [4]int{}, [4]int{0xff}},
	"FMS": {1, [4]int{}, [4]int{5}},
	"FND": {1, [4]int{}, [4]int{1}},
	"FBU": {1, [4]int{}, [4]int{1}},
	"FPP": {1, [4]int{}, [4]int{1}},
	"FEA": {1, [4]int{}, [4]int{1}},
	"FFC": {4, [4]int{}, [4]int{3, 2, 3, 2}},
}

// fax2State has the class 2 settings of the terminal.
type fax2State struct {
	ident  string // +FLI
	cc, is [8]int // +FCC, +FIS
	bo, cr int    // +FBO, +FCR
	ps     int    // +FPS
	lp, sp int    // +FLP, +FSP
	pi     string // +FPI
	// +FSA, +FPA, +FPW: our SUB, SEP and password
	sa, pa, pw string
	ap         [3]int // +FAP
	ns         []byte // +FNS
	// other has the other +F settings that class 2 takes and gives
	// back, by name, in decimal for the checked ones.
	other map[string]string
}

// fax2Cmd is a class 2 command that a command line started.
type fax2Cmd struct {
	cmd   fax.Class2Cmd
	param int
}

// fax2Reset sets the class 2 settings as at the start.
func (t *Terminal) fax2Reset() {
	t.f2 = fax2State{cc: fax2Defaults, is: fax2Defaults, cr: 1, ps: 1, other: map[string]string{}}
}

// fax2Class tells that the terminal is in class 2 or 2.0.
func (t *Terminal) fax2Class() bool { return t.fclass == 2 || t.fclass == 20 }

// fax2Settings returns the settings for the engine. The lock is held.
func (t *Terminal) fax2Settings() fax.Class2Settings {
	s := fax.Class2Settings{Class: t.fclass, Ident: t.f2.ident, IS: t.f2.is, BO: t.f2.bo,
		LP: t.f2.lp, SP: t.f2.sp, PI: t.f2.pi, SA: t.f2.sa, PA: t.f2.pa, PW: t.f2.pw, AP: t.f2.ap,
		NS: append([]byte(nil), t.f2.ns...)}
	nr := t.fax2Values("FNR")
	for i, v := range nr[:4] {
		if v != 0 {
			s.NR |= 1 << i
		}
	}
	ffc := t.fax2Values("FFC")
	copy(s.FFC[:], ffc[:4])
	s.IE = t.fax2Values("FIE")[0]
	s.PS = t.f2.ps
	if t.ppOn() {
		s.PP = 1
	}
	if t.fclass == 6 {
		t.zfaxSettings(&s)
	}
	return s
}

// fax2Resume runs ATA (answer) or ATD after +FVO in a class 2.0 call:
// phase B again. It tells that the engine took it (its result comes
// later). The lock is held.
func (t *Terminal) fax2Resume(answer bool) bool {
	if t.fclass != 20 {
		return false
	}
	param := 0
	if answer {
		param = 1
	}
	set := t.fax2Settings()
	r := -1
	t.unlocked(func() { r = t.M.Fax2Command(fax.CmdResume, param, set) })
	if r == 1 {
		t.faxData = true
	}
	return r == 1
}

// fax2TakePS takes +FPS as the class 2 engine set it (5 after a PRI-Q)
// into the DTE's +FPS. The lock is held.
func (t *Terminal) fax2TakePS() {
	ps := -1
	t.unlocked(func() { _, _, _, ps = t.M.Fax2Info() })
	if ps >= 1 {
		t.f2.ps = ps
	}
}

// fax2Values returns the values of a checked parameter now.
func (t *Terminal) fax2Values(name string) [4]int {
	p := fax2Params[name]
	v := p.start
	if kept, ok := t.f2.other[name]; ok {
		for i, f := range strings.Split(kept, ",") {
			if i < 4 {
				v[i], _ = strconv.Atoi(f)
			}
		}
	}
	return v
}

// quotedArg returns the text of a string argument: its quotes taken
// off.
func quotedArg(s string) string {
	if strings.HasPrefix(s, "\"") {
		s = s[1:]
		if k := strings.IndexByte(s, '"'); k >= 0 {
			s = s[:k]
		}
	}
	return s
}

// isFax2 tells whether s (a command without its '+') is one of class 2:
// fax2Command runs it.
func (t *Terminal) isFax2(s string) bool {
	_, ok := t.fax2Probe(s)
	return ok
}

// fax2Probe tells whether fax2Command takes s, without running it.
func (t *Terminal) fax2Probe(s string) (string, bool) {
	i := 0
	for i < len(s) && isAlnum(s[i]) {
		i++
	}
	name := strings.ToUpper(s[:i])
	if n, ok := fax2Names[name]; ok {
		name = n
	}
	switch name {
	case "FLI", "FCC", "FIS", "FCS", "FCR", "FBO", "FPS", "FHS", "FMI", "FMM", "FMR",
		"FET", "FDT", "FDR", "FKS", "FIP", "FPI", "FSA", "FPA", "FPW", "FNS", "FAP", "FLP", "FSP":
		return name, true
	}
	if _, ok := fax2Params[name]; ok {
		return name, true
	}
	if !t.fax2Class() || len(name) < 2 || name[0] != 'F' ||
		(len(name) == 3 && strings.ContainsRune("TR", rune(name[1])) && strings.ContainsRune("SMH", rune(name[2]))) {
		return name, false
	}
	return name, true
}

// isAlnum tells whether c is a letter or a digit.
func isAlnum(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

// fax2Command runs a class 2 or 2.0 command (either's names). It returns
// its result code, and false when s is no class 2 command. The lock is
// held.
//
//   - s: the command without its '+', as typed.
func (t *Terminal) fax2Command(s string) (string, bool) {
	i := 0
	for i < len(s) && isAlnum(s[i]) {
		i++
	}
	name, arg := strings.ToUpper(s[:i]), s[i:]
	if n, ok := fax2Names[name]; ok {
		name = n
	}
	c2 := t.fax2Class()
	query := arg == "?"
	rng := arg == "=?"
	set := strings.HasPrefix(arg, "=") && !rng
	action := arg == ""
	v := strings.TrimPrefix(arg, "=")
	show := func(x string) string {
		t.send([]byte("\r\n" + x + "\r\n"))
		return ResOK
	}
	// one returns the number at v in [lo, hi].
	one := func(lo, hi int) (int, bool) {
		x, err := strconv.Atoi(v)
		return x, err == nil && x >= lo && x <= hi
	}
	switch name {
	case "FLI", "FPI", "FSA", "FPA", "FPW":
		// T.32 8.5.1.13: 20 characters at most, printable T.50.
		u := map[string]*string{"FLI": &t.f2.ident, "FPI": &t.f2.pi, "FSA": &t.f2.sa,
			"FPA": &t.f2.pa, "FPW": &t.f2.pw}[name]
		switch {
		case query:
			return show("\"" + *u + "\""), true
		case rng:
			return show("(20)(32-127)"), true
		case !set:
			return ResError, true
		}
		id := quotedArg(v)
		if len(id) > 20 {
			return ResError, true
		}
		for _, ch := range []byte(id) {
			if ch < 32 || ch > 126 {
				return ResError, true
			}
		}
		*u = id
		return ResOK, true
	case "FNS":
		switch {
		case query:
			h := make([]string, len(t.f2.ns))
			for k, b := range t.f2.ns {
				h[k] = fmt.Sprintf("%02X", b)
			}
			return show("\"" + strings.Join(h, " ") + "\""), true
		case rng:
			return show("(90)"), true
		case !set:
			return ResError, true
		}
		return t.fax2NSF(quotedArg(v)), true
	case "FAP":
		// T.32 8.5.1.12: <sub>,<sep>,<pwd>, each 0 or 1.
		switch {
		case query:
			return show(listOf(t.f2.ap[:])), true
		case rng:
			return show("(0-1),(0-1),(0-1)"), true
		case !set:
			return ResError, true
		}
		w := t.f2.ap
		for k, f := range strings.Split(v, ",") {
			if k >= 3 {
				return ResError, true
			}
			if f == "" {
				continue
			}
			x, err := strconv.Atoi(f)
			if err != nil || x < 0 || x > 1 {
				return ResError, true
			}
			w[k] = x
		}
		t.f2.ap = w
		return ResOK, true
	case "FCC", "FIS":
		u := &t.f2.cc
		if name == "FIS" {
			u = &t.f2.is
		}
		switch {
		case query:
			return show(listOf(u[:])), true
		case rng:
			return show(fax2Ranges), true
		case !set:
			return ResError, true
		}
		w := *u
		for k, f := range strings.Split(v, ",") {
			if k >= 8 {
				return ResError, true
			}
			if f == "" {
				continue
			}
			x, err := strconv.Atoi(f)
			if err != nil || x < 0 || x > fax2Max[k] {
				return ResError, true
			}
			w[k] = x
		}
		*u = w
		if name == "FCC" {
			t.f2.is = w
		}
		return ResOK, true
	case "FCS":
		switch {
		case query:
			var s [8]int
			t.unlocked(func() { s, _, _, _ = t.M.Fax2Info() })
			return show(listOf(s[:])), true
		case rng:
			return show(fax2Ranges), true
		}
		return ResError, true
	case "FCR", "FBO", "FPS", "FLP", "FSP":
		if name == "FPS" {
			// (the engine's value first: what the DTE sets now wins)
			t.fax2TakePS()
		}
		u, lo, hi := &t.f2.cr, 0, 1
		switch name {
		case "FBO":
			u, hi = &t.f2.bo, 3
		case "FPS":
			u, lo, hi = &t.f2.ps, 1, 5
		case "FLP":
			u = &t.f2.lp
		case "FSP":
			u = &t.f2.sp
		}
		switch {
		case query:
			return show(strconv.Itoa(*u)), true
		case rng:
			return show(fmt.Sprintf("(%d-%d)", lo, hi)), true
		}
		x, ok := one(lo, hi)
		if !set || !ok {
			return ResError, true
		}
		*u = x
		return ResOK, true
	case "FHS":
		if !query {
			return ResError, true
		}
		h := 0
		t.unlocked(func() { _, _, h, _ = t.M.Fax2Info() })
		h = max(h, 0)
		if t.fclass == 2 {
			return show(strconv.Itoa(h)), true
		}
		return show(fmt.Sprintf("%02X", (h/10)<<4|h%10)), true
	case "FMI", "FMM", "FMR":
		if !action && !query {
			return ResError, true
		}
		return show(map[string]string{"FMI": idAuthor, "FMM": idProduct, "FMR": idVersion}[name]), true
	case "FET":
		if rng {
			return show("(0-2)"), true
		}
		x, ok := one(0, 2)
		if !set || !ok {
			return ResError, true
		}
		t.f2cmd = &fax2Cmd{fax.CmdFET, x}
		return ResOK, true
	case "FDT":
		if !action && !set {
			return ResError, true
		}
		t.f2cmd = &fax2Cmd{fax.CmdFDT, 0}
		return ResOK, true
	case "FDR":
		// (calling, +FDR polls: +FSP=1 first)
		if !action || t.caller && t.f2.sp == 0 {
			return ResError, true
		}
		t.f2cmd = &fax2Cmd{fax.CmdFDR, 0}
		return ResOK, true
	case "FKS":
		if !action {
			return ResError, true
		}
		t.f2cmd = &fax2Cmd{fax.CmdFKS, 0}
		return ResOK, true
	case "FIP":
		// +FIP[=0] (8.3.6): the class 2 settings as at the start, the
		// class kept.
		if x, ok := one(0, 0); action || (set && ok && x == 0) {
			t.fax2Reset()
			return ResOK, true
		}
		return ResError, true
	}
	if p, ok := fax2Params[name]; ok {
		if !c2 {
			return ResError, true
		}
		return t.fax2Param(name, p, query, rng, set, v), true
	}
	// Not class 1's commands, nor names that are no +F setting.
	if !c2 || len(name) < 2 || name[0] != 'F' || name == "FCLASS" || name == "FAR" ||
		(len(name) == 3 && strings.ContainsRune("TR", rune(name[1])) && strings.ContainsRune("SMH", rune(name[2]))) {
		return "", false
	}
	// Any other setting, taken and given back.
	kept, have := t.f2.other[name]
	switch {
	case query && have:
		return show(kept), true
	case query:
		return show("0"), true
	case rng:
		return show(""), true
	case set:
		t.f2.other[name] = v
	}
	return ResOK, true
}

// fax2NSF runs +FNS=<hex> (T.32 8.5.1.6): hex octets, the spaces left
// out. Each one appends, "" empties it; 90 octets at most. The lock is
// held.
func (t *Terminal) fax2NSF(x string) string {
	x = strings.ReplaceAll(x, " ", "")
	if len(x)%2 != 0 {
		return ResError
	}
	add, err := hex.DecodeString(x)
	switch {
	case err != nil:
		return ResError
	case len(add) == 0:
		t.f2.ns = nil
	case len(t.f2.ns)+len(add) > 90:
		return ResError
	default:
		t.f2.ns = append(t.f2.ns, add...)
	}
	return ResOK
}

// fax2Param runs a checked T.32 parameter: ? its values, =? its ranges,
// =<values> checked against them (a value left out stays). Class 2.0's
// numbers are hexadecimal (T.32 6.1), class 2's decimal. The lock is
// held.
func (t *Terminal) fax2Param(name string, p fax2Param, query, rng, set bool, v string) string {
	base := 10
	if t.fclass == 20 {
		base = 16
	}
	num := func(x int) string { return strings.ToUpper(strconv.FormatInt(int64(x), base)) }
	cur := t.fax2Values(name)
	switch {
	case query:
		s := make([]string, p.n)
		for i := range s {
			s[i] = num(cur[i])
		}
		t.send([]byte("\r\n" + strings.Join(s, ",") + "\r\n"))
		return ResOK
	case rng:
		s := make([]string, p.n)
		for i := range s {
			switch p.hi[i] {
			case 0:
				s[i] = "(0)"
			case 1:
				s[i] = "(0,1)"
			default:
				s[i] = "(0-" + num(p.hi[i]) + ")"
			}
		}
		t.send([]byte("\r\n" + strings.Join(s, ",") + "\r\n"))
		return ResOK
	case !set:
		return ResError
	}
	for i, f := range strings.Split(v, ",") {
		if i >= p.n {
			return ResError
		}
		if f == "" {
			continue
		}
		x, err := strconv.ParseInt(f, base, 32)
		if err != nil || x < 0 || int(x) > p.hi[i] {
			return ResError
		}
		cur[i] = int(x)
	}
	t.f2.other[name] = listOf(cur[:p.n])
	return ResOK
}

// listOf returns numbers as a list.
func listOf(v []int) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = strconv.Itoa(x)
	}
	return strings.Join(s, ",")
}
