// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strconv"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
)

// This file has the commands of ZyXEL's type 2 security (the modem's
// zsec.go): *G the type, *Hn= the user passwords, *HS= the supervisory
// password, *V the table; *S the secondary channel; and the call back
// after a correct password of *G4 or *G5.

// callBackDelay is the time from the hang-up to the call back, in
// samples (2 s).
const callBackDelay = 2 * 8000

// zsecState is what the terminal keeps of ZyXEL's security.
type zsecState struct {
	typ   int                      // AT*G: 0, or 3 to 5
	user  [dmodem.ZSecSlots]string // AT*H0= to AT*H9=
	super string                   // AT*HS=: guards *V and the changes
	sec   int                      // AT*S: the secondary channel
	// callBack is the number to call back, and callBackAt when (the
	// modem's clock in samples; 0 until the call is over)
	callBack   string
	callBackAt int64
}

// zyxelStar tells that s (after a '*') is one of ZyXEL's star commands:
// *G, *V, *S, *HS and *Hn= (*H0 to *H2 without '=' are MNP 10's).
func zyxelStar(s string) bool {
	if s == "" {
		return false
	}
	switch upper(s[0]) {
	case 'G', 'V', 'S':
		return true
	case 'H':
		return len(s) > 1 && (upper(s[1]) == 'S' || (s[1] >= '0' && s[1] <= '9' && len(s) > 2 && s[2] == '='))
	}
	return false
}

// unlocked tells whether arg opens the table: the supervisory password
// before a comma, when one is set. It returns arg without it.
func (z *zsecState) unlocked(arg string) (string, bool) {
	if z.super == "" {
		return arg, true
	}
	pw, rest, ok := strings.Cut(arg, ",")
	if !ok || pw != z.super {
		return arg, false
	}
	return rest, true
}

// digitArg returns the optional digit at the start of s (0 when none)
// and the rest of s.
func digitArg(s string) (int, string) {
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		return int(s[0] - '0'), s[1:]
	}
	return 0, s
}

// starCommand runs one of ZyXEL's star commands: *S0, *S1; *G0, *G3 to
// *G5 (*G1 and *G2, type 1, are ZyXEL to ZyXEL only: ERROR);
// *V[=<super>] the table: *G, then each slot that is set, with its
// password and its stored number; *Hn=[<super>,]<password> a user
// password ("" empties the slot); *HS=[<old>,]<password> the
// supervisory password. It returns the result and the rest of the line.
// The lock is held.
//
//   - s: the command after the '*'.
func (t *Terminal) starCommand(s string) (string, string) {
	z := &t.zsec
	c := upper(s[0])
	switch c {
	case 'S', 'G':
		v, rest := digitArg(s[1:])
		if c == 'S' && v <= 1 {
			z.sec = v
			return ResOK, rest
		}
		if c == 'G' && v != 1 && v != 2 && v <= 5 {
			z.typ = v
			return ResOK, rest
		}
		return ResError, ""
	case 'V':
		rest, arg := s[1:], ""
		if strings.HasPrefix(rest, "=") {
			arg, rest = textArg(rest[1:])
			arg += ","
		}
		if _, ok := z.unlocked(arg); !ok {
			return ResError, ""
		}
		lines := []string{"*G" + strconv.Itoa(z.typ)}
		for i, u := range z.user {
			if u != "" || t.stored[i] != "" {
				lines = append(lines, strconv.Itoa(i)+": "+u+" "+t.stored[i])
			}
		}
		t.sendLines(lines)
		return ResOK, rest
	}
	// *HS= and *Hn=
	if len(s) < 3 || s[2] != '=' {
		return ResError, ""
	}
	arg, rest := textArg(s[3:])
	arg, ok := z.unlocked(arg)
	if !ok || len(arg) > dmodem.ZSecPwMax || strings.Contains(arg, ",") {
		return ResError, ""
	}
	if upper(s[1]) == 'S' {
		z.super = arg
	} else {
		z.user[s[1]-'0'] = arg
	}
	return ResOK, rest
}

// zsecRegisters gives the security to the modem for the next call. The
// lock is held.
func (t *Terminal) zsecRegisters() {
	t.M.S.Security, t.M.S.Passwords, t.M.S.Stored = t.zsec.typ, t.zsec.user, t.stored
	t.M.S.V34Aux = t.zsec.sec == 1
	if cr, bs := t.sreg[sCR], t.sreg[sBS]; cr >= 0 && cr <= 0xff && bs >= 0 && bs <= 0xff {
		t.M.S.CR, t.M.S.BS = byte(cr), byte(bs)
	}
}

// callBackTick makes the call back once its time comes and the line is
// free. It tells whether the call starts: the caller then calls
// startCall. The lock is held.
//
//   - now: the modem's clock in samples.
//   - idle: the modem has no call.
func (t *Terminal) callBackTick(now int64, idle bool) bool {
	z := &t.zsec
	if z.callBack == "" || !idle || t.online {
		return false
	}
	if z.callBackAt == 0 {
		z.callBackAt = now + callBackDelay
		return false
	}
	if now < z.callBackAt {
		return false
	}
	t.dialStr = z.callBack
	z.callBack, z.callBackAt = "", 0
	return true
}

// callBackCancel cancels a call back that waits (ATH, ATZ).
func (t *Terminal) callBackCancel() { t.zsec.callBack, t.zsec.callBackAt = "", 0 }
