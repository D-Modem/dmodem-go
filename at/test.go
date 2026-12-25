// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/v54"
)

// The DCE test commands: AT&T (V.54's loop tests with Hayes' numbers)
// and the +T commands of V.250 6.7, a port of core/at.cpp (at_ampT)
// and core/v58.cpp. Loop 3 (AT&T1, AT&T8, +TAL=1) needs AT&L1 and a
// pump of the 4-wire leased line (+MS=V29, V33, V27TC, V26, B201,
// B208).

// sTestTimer is S18: the time limit of a loop test in seconds.
const sTestTimer = 18

// unlocked runs f with the lock of the terminal let go: the modem's
// lock is taken after ours is let go, because Process takes them in
// the other order. The lock is held.
func (t *Terminal) unlocked(f func()) {
	t.mu.Unlock()
	defer t.mu.Lock()
	f()
}

// ampT runs AT&T<n>. It returns the result code ("" when the result
// comes later as an EvTest event). The lock is held.
//
//   - n: 0 the test ends; 1 loop 3, 8 with the self-test (offline, a
//     leased line); 3 loop 2 here; 4 the far end may ask for loop 2, 5
//     it may not; 6 loop 2 at the far end, 7 with the self-test.
func (t *Terminal) ampT(n int) string {
	if n == 1 || n == 8 {
		return t.loop3(n == 8, false)
	}
	timer := t.sreg[sTestTimer]
	res := ResError
	t.unlocked(func() {
		switch n {
		case 0:
			res = ResOK
			if t.M.LoopEnd() {
				res = ""
			}
		case 3:
			if t.M.LoopLocal2() == nil {
				res = ResOK
			}
		case 4, 5:
			t.M.SetLoopGrant(n == 4)
			res = ResOK
		case 6, 7:
			t.M.SetTestTimer(timer)
			if t.M.LoopRemote(n == 7, false) == nil {
				res = ""
			}
		}
	})
	return res
}

// loop3 starts loop 3 with the settings of the registers. It returns
// "" (the result comes later) or ResError. The lock is held.
//
//   - selfTest: V.52's pattern in place of the DTE's data (AT&T8).
//   - cmd: +TAL=1 (OK in place of CONNECT).
func (t *Terminal) loop3(selfTest, cmd bool) string {
	t.M.S.WaitCarrier = t.sreg[sWait]
	t.M.S.CarrierLoss = t.sreg[sLoss]
	t.M.S.Leased = t.sreg[sLeased] != 0
	timer := t.sreg[sTestTimer]
	res := ResError
	t.unlocked(func() {
		t.M.SetFaxClass(0)
		t.M.SetModulation(t.modul, false, t.minRate, t.maxRate)
		t.M.SetTestTimer(timer)
		if t.M.LoopLocal3(selfTest, cmd) == nil {
			res = ""
		}
	})
	return res
}

// testEvent takes the result of a loop test. The lock is held.
func (t *Terminal) testEvent(e dmodem.Event) {
	if e.Timer && t.online {
		return
	}
	cr, lf := byte(t.sreg[sCR]), byte(t.sreg[sLF])
	for _, l := range e.Lines {
		t.send([]byte("\r\n" + l))
		t.send([]byte{cr, lf})
	}
	if e.Text == ResConnect {
		t.online = true
		t.plusN = 0
	}
	t.result(e.Text)
}

// fixedT are the +T parameters that are 0 alone here: no circuits 140
// and 141, no front panel, point to point, no V.54 address.
var fixedT = []string{"TE140", "TE141", "TEPDL", "TEPAL", "TMODE", "TADR"}

// tNames are the names of the +T commands, the longest first where one
// starts another.
var tNames = []string{
	"TE140", "TE141", "TEPDL", "TEPAL", "TMODE", "TADR", "TERDL",
	"TALS", "TDLS", "TRDLS", "TTER", "TNUM", "TLDL", "TRDL", "TAL",
	"TSELF", "TRES",
}

// tCommand runs a +T command. It returns the result code ("" when the
// result comes later), or ResError for a name that is not one. The lock
// is held.
//
//   - u: the command after the '+', in upper case.
func (t *Terminal) tCommand(u string) string {
	name := ""
	for _, n := range tNames {
		if len(n) > len(name) && strings.HasPrefix(u, n) {
			name = n
		}
	}
	if name == "" {
		return ResError
	}
	q := u[len(name):]
	test, read := q == "=?", q == "?"
	set := strings.HasPrefix(q, "=") && !test
	line := func(s string) { t.send([]byte("\r\n+" + name + ": " + s + "\r\n")) }
	// value reads the "=<n>" of a set, at most max.
	value := func(max int) (int, bool) {
		v, ok := numbers(q[1:], 1)
		return v[0], ok && v[0] <= max
	}
	var st dmodem.LoopStatus
	var mstate dmodem.State
	t.unlocked(func() {
		st = t.M.LoopStatus()
		mstate = t.M.State()
	})
	onlineCmd := mstate == dmodem.Online && !t.online
	ph := st.Phase
	local2 := (ph == v54.Ack || ph == v54.Loop) && !st.Asked
	remote2 := ph >= v54.Prep && ph <= v54.TermOnes

	for _, f := range fixedT {
		if name != f {
			continue
		}
		switch {
		case test:
			line("(0)")
		case read:
			line("0")
		case set:
			if _, ok := value(0); !ok {
				return ResError
			}
		default:
			return ResError
		}
		return ResOK
	}

	switch name {
	case "TALS", "TDLS", "TRDLS", "TNUM", "TRES":
		// The read-only status parameters.
		if test {
			line(map[string]string{"TALS": "(0,3)", "TDLS": "(1,3,4)", "TRDLS": "(1,4)",
				"TRES": "(0-2)", "TNUM": "(0-65535),(0-65535)"}[name])
			return ResOK
		}
		if !read {
			return ResError
		}
		v := 0
		switch name {
		case "TALS":
			if ph == v54.Local3 {
				v = 3
			}
		case "TDLS":
			v = 1
			if ph == v54.Ack || ph == v54.Loop {
				v = 3
				if st.Asked {
					v = 4
				}
			}
		case "TRDLS":
			v = 1
			if remote2 {
				v = 4
			}
		case "TRES":
			v = t.tres
		case "TNUM":
			line(fmt.Sprintf("%d,%d", min(st.Ber.BitErrors, 65535), min(st.Ber.BlockErrors, 65535)))
			return ResOK
		}
		line(fmt.Sprint(v))
		return ResOK

	case "TERDL":
		switch {
		case test:
			line("(0,1)")
		case read:
			line(map[bool]string{false: "0", true: "1"}[st.Grant])
		case set:
			v, ok := value(1)
			if !ok {
				return ResError
			}
			t.unlocked(func() { t.M.SetLoopGrant(v == 1) })
		default:
			return ResError
		}
		return ResOK

	case "TSELF":
		if test {
			line("(0,1)")
			return ResOK
		}
		v, ok := value(1)
		if !set || !ok {
			return ResError
		}
		// The full test is intrusive: not with a call up.
		if v == 0 && mstate != dmodem.Idle {
			return ResError
		}
		t.tres = 2
		if v54.SelfCheck() {
			t.tres = 1
		}
		return ResOK

	case "TTER":
		b := st.Ber
		if test {
			line("(0-3),(1-65535),(1-65535),(1)")
			return ResOK
		}
		if read {
			typ, left := 0, uint32(0)
			if b.On {
				typ, left = b.Type, b.Left
			}
			line(fmt.Sprintf("%d,%d,%d,1", typ, b.BlockLen, left))
			return ResOK
		}
		if !set {
			return ResError
		}
		// +TTER=<type>,<block_length>,<blocks>[,<pattern>]
		v, ok := numbers(q[1:], 3)
		if !ok || v[0] > 3 {
			return ResError
		}
		if v[0] == 0 {
			t.unlocked(t.M.BerStop)
			return ResOK
		}
		pattern := 1
		if parts := strings.Split(q[1:], ","); len(parts) > 3 {
			p, ok := numbers(parts[3], 1)
			if !ok || p[0] > 4 {
				return ResError
			}
			pattern = p[0]
		}
		blockLen, blocks := v[1], v[2]
		if blockLen < 1 || blockLen > 65535 || blocks < 1 || blocks > 65535 {
			return ResError
		}
		// V.52's 511-bit pattern alone; a loop of ours, from the
		// online command state.
		if pattern != 1 || !onlineCmd {
			return ResError
		}
		var bl, nb uint32
		if blockLen <= 65535 && blocks <= 65535 {
			bl, nb = uint32(blockLen), uint32(blocks)
		}
		res := ResError
		t.unlocked(func() {
			if t.M.BerStart(v[0], bl, nb) {
				res = ResOK
			}
		})
		return res
	}

	// The loops: +TLDL, +TRDL, +TAL.
	if test {
		if name == "TAL" {
			line("(0,1),(0,1)")
		} else {
			line("(0,1)")
		}
		return ResOK
	}
	if read {
		on := map[string]bool{"TLDL": local2, "TRDL": remote2, "TAL": ph == v54.Local3}[name]
		line(map[bool]string{false: "0", true: "1"}[on])
		return ResOK
	}
	if name == "TAL" {
		// +TAL=<n>[,<band>]: the leased line's pumps have no bands.
		q, _, _ = strings.Cut(q, ",")
	}
	v, ok := value(1)
	if !set || !ok {
		return ResError
	}
	timer := t.sreg[sTestTimer]
	res := ResError
	switch {
	case name == "TLDL" && v == 0:
		t.unlocked(t.M.LoopEndLocal2)
		res = ResOK
	case name == "TLDL":
		t.unlocked(func() {
			if onlineCmd && t.M.LoopLocal2() == nil {
				res = ResOK
			}
		})
	case name == "TRDL" && v == 0:
		res = ResOK
		t.unlocked(func() {
			if t.M.LoopEndRemote() {
				res = ""
			}
		})
	case name == "TRDL":
		t.unlocked(func() {
			t.M.SetTestTimer(timer)
			if onlineCmd && t.M.LoopRemote(false, true) == nil {
				res = ""
			}
		})
	case v == 0:
		res = ResOK
		if ph == v54.Local3 {
			t.unlocked(func() {
				t.M.BerStop()
				if t.M.LoopEnd() {
					res = ""
				}
			})
		}
	default:
		res = t.loop3(false, true)
	}
	return res
}
