// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

// This file has ZyXEL's type 2 security (AT*G3 to AT*G5), a port of
// core/zyxel_sec.h of the C++ modem, from the U-1496S 5.06B firmware.
// After CONNECT the answerer sends "PassWord:" to the remote and echoes
// '*' for each character. The password has 1 to 8 characters and S3
// (CR) ends it. It must be one of the 10 user passwords (AT*H0= to
// AT*H9=), with case. A wrong password sends "\r\nError..., try
// again\r\n" and asks again. The third wrong one hangs up. Then:
//
//   - *G3: "\r\nCorrect\r\n", and the data passes.
//   - *G4: "\r\nCorrect\r\n", a hang-up, and a call to the stored number
//     of the slot of the password (AT&Zn=).
//   - *G5: "\r\nCall back phone number:", up to 26 characters (S5 erases
//     one) that S3 ends; a hang-up and a call to them.
//
// The data of the DTE and of the remote waits while the security holds
// it. The AT terminal makes the call back (EvCallBack).

// EvCallBack tells that ZyXEL's security hangs up to call back: Text is
// the number. EvDisconnect follows.
const EvCallBack EventKind = 11

// The limits of ZyXEL's security.
const (
	ZSecSlots     = 10 // the user passwords, *H0 to *H9
	ZSecPwMax     = 8  // the characters of a password
	ZSecNumberMax = 26 // the characters of a number to call back
	zsecTries     = 3
)

// zsecStep is the step of the security in a call.
type zsecStep int

const (
	zsecOff zsecStep = iota
	zsecPassword
	zsecNumber
	zsecDone
)

// zsecEnd is how the security ends.
type zsecEnd int

const (
	zsecNone       zsecEnd = iota
	zsecPass               // the data passes
	zsecFail               // three wrong passwords: a hang-up
	zsecCallStored         // a hang-up and a call to the stored number
	zsecCallNumber         // a hang-up and a call to the number given
)

// zyxelSec is ZyXEL's type 2 security of a call. It has no I/O: the
// modem gives it the characters of the remote (feed) and sends what it
// puts in out (read).
type zyxelSec struct {
	typ    int // AT*G: 3 to 5 run the security
	user   [ZSecSlots]string
	step   zsecStep
	out    []byte // what the remote must get
	end    zsecEnd
	slot   int // the slot of the password, -1 for none
	number string
	tries  int
	buf    []byte
}

// on tells that the security runs on an answered call.
func (z *zyxelSec) on() bool { return z.typ >= 3 && z.typ <= 5 }

// holds tells that the data waits (that of the remote and of the DTE).
func (z *zyxelSec) holds() bool { return z.step != zsecOff }

// start begins the security of a call: the prompt.
//
//   - typ: AT*G.
//   - user: the user passwords.
func (z *zyxelSec) start(typ int, user [ZSecSlots]string) {
	*z = zyxelSec{typ: typ, user: user, slot: -1}
	z.prompt()
}

// stop ends the security: the call is over.
func (z *zyxelSec) stop() {
	z.step = zsecOff
	z.out, z.buf = nil, nil
}

// read takes up to len(buf) characters of out and returns how many.
func (z *zyxelSec) read(buf []byte) int {
	n := copy(buf, z.out)
	z.out = z.out[n:]
	return n
}

// feed takes one character of the remote.
//
//   - c: the character.
//   - cr, bs: S3 and S5.
func (z *zyxelSec) feed(c, cr, bs byte) {
	switch z.step {
	case zsecPassword:
		z.passwordChar(c, cr)
	case zsecNumber:
		z.numberChar(c, cr, bs)
	}
}

// match returns the slot whose password is pw, or -1. An empty slot
// matches nothing.
func (z *zyxelSec) match(pw string) int {
	for i, u := range z.user {
		if u != "" && u == pw {
			return i
		}
	}
	return -1
}

// prompt asks for the password: a new try.
func (z *zyxelSec) prompt() {
	z.out = append(z.out, "PassWord:"...)
	z.buf = z.buf[:0]
	z.step = zsecPassword
}

// wrong takes a wrong password or a number that is too long: a new try,
// or the end after the third.
func (z *zyxelSec) wrong() {
	if z.tries++; z.tries >= zsecTries {
		z.end, z.step = zsecFail, zsecDone
		return
	}
	z.out = append(z.out, "\r\nError..., try again\r\n"...)
	z.prompt()
}

// finish ends the security with e, after the text msg to the remote.
func (z *zyxelSec) finish(e zsecEnd, msg string) {
	z.out = append(z.out, msg...)
	z.end, z.step = e, zsecDone
}

// passwordChar takes one character of the password.
//
//   - c: the character.
//   - cr: S3, the end of the password.
func (z *zyxelSec) passwordChar(c, cr byte) {
	if c != cr {
		if len(z.buf) == ZSecPwMax {
			z.wrong()
			return
		}
		z.buf = append(z.buf, c)
		z.out = append(z.out, '*')
		return
	}
	z.slot = z.match(string(z.buf))
	z.buf = z.buf[:0]
	switch {
	case z.slot < 0:
		z.wrong()
	case z.typ == 5:
		z.out = append(z.out, "\r\nCall back phone number:"...)
		z.step = zsecNumber
	case z.typ == 4:
		z.finish(zsecCallStored, "\r\nCorrect\r\n")
	default:
		z.finish(zsecPass, "\r\nCorrect\r\n")
	}
}

// numberChar takes one character of the number to call back.
//
//   - c: the character.
//   - cr: S3, the end of the number.
//   - bs: S5, which erases the last character.
func (z *zyxelSec) numberChar(c, cr, bs byte) {
	switch {
	case c == bs:
		if len(z.buf) > 0 {
			z.buf = z.buf[:len(z.buf)-1]
			z.out = append(z.out, bs)
		}
	case c == cr:
		z.number = string(z.buf)
		z.buf = z.buf[:0]
		z.end, z.step = zsecCallNumber, zsecDone
	case len(z.buf) == ZSecNumberMax:
		z.wrong()
	default:
		z.buf = append(z.buf, c)
		z.out = append(z.out, c)
	}
}

// zsecStart begins the security of an answered call at CONNECT, when
// AT*G asks for it. The lock is held.
func (m *Modem) zsecStart() {
	z := &m.zsec
	z.typ = m.S.Security
	if m.caller || !z.on() || m.loop3 {
		return
	}
	m.logf("security (*G%d): the password", z.typ)
	z.start(m.S.Security, m.S.Passwords)
}

// zsecPoll ends the security once the remote has its last characters:
// the data passes, or a hang-up (and a call back). The lock is held.
func (m *Modem) zsecPoll() {
	z := &m.zsec
	if z.step != zsecDone || len(z.out) != 0 || m.link.TxPending() || m.state != Online || m.endAt != 0 {
		return
	}
	end, slot := z.end, z.slot
	z.stop()
	switch end {
	case zsecPass:
		m.logf("security: password %d correct", slot)
	case zsecFail:
		m.logf("security: three wrong passwords, hanging up")
		m.hangup(CauseSecurity, "NO CARRIER")
	case zsecCallStored, zsecCallNumber:
		number := z.number
		if end == zsecCallStored {
			number = m.S.Stored[slot]
		}
		m.logf("security: password %d correct, call back to '%s'", slot, number)
		if number == "" {
			m.logf("security: no stored number (AT&Z%d=)", slot)
		} else {
			m.event(Event{Kind: EvCallBack, Text: number})
		}
		m.hangup(CauseLocalHangup, "NO CARRIER")
	}
}
