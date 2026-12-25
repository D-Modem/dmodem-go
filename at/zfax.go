// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/fax"
)

// ZyXEL's fax commands for class 6 (+FCLASS=6), a port of at_zfax of
// core/at.cpp. The engine is fax.Class2 with Class 6 (fax/class6.go).

// zfaxState has the class 6 settings of the terminal.
type zfaxState struct {
	// b is #B (0 the pages at once, 1 each one after a DC2); v is #V
	// (the resolution); t, r, l and c are #T, #R, #L and #C, kept with
	// no effect (the DTE's data is MH, 1728 pels, any length, no fill).
	b, v, t, r, l, c int
	p                string // #P: the local identity
	poll             bool   // #B2: the next call polls
}

// zfaxReset sets the class 6 settings as at the start.
func (t *Terminal) zfaxReset() { t.z = zfaxState{v: 1, l: 2} }

// resLater is the result of a command whose result comes later.
const resLater = "-"

// zfaxCommand runs a '#' command: #F (a fax call, as class 6's calls
// are), #B0 and #B1, #B2 (the next call polls), #B3 (the ring cadence
// meter, resLater), #V, #T, #R, #L, #C, and
// #P<id> (the rest of the line, or a quoted string, 25 characters at
// most). It returns a result code ("" to go on) and the rest of the
// line. The lock is held.
//
//   - s: the line after the '#'.
func (t *Terminal) zfaxCommand(s string) (string, string) {
	if s == "" {
		return ResError, ""
	}
	c := upper(s[0])
	s = s[1:]
	switch c {
	case 'F':
		return "", s
	case 'P':
		id := s
		s = ""
		if strings.HasPrefix(id, "\"") {
			id = id[1:]
			if k := strings.IndexByte(id, '"'); k >= 0 {
				id, s = id[:k], id[k+1:]
			}
		}
		if len(id) > 25 {
			return ResError, ""
		}
		t.z.p = id
		return "", s
	}
	// One digit, its highest value per command.
	vals := map[byte]struct {
		hi int
		v  *int
	}{
		'B': {1, &t.z.b}, 'V': {1, &t.z.v}, 'T': {1, &t.z.t},
		'R': {2, &t.z.r}, 'L': {2, &t.z.l}, 'C': {7, &t.z.c},
	}
	k, ok := vals[c]
	if !ok || s == "" || !digit(s[0]) || len(s) > 1 && digit(s[1]) {
		return ResError, ""
	}
	n := int(s[0] - '0')
	s = s[1:]
	switch {
	case c == 'B' && n == 2:
		t.z.poll = true
	case c == 'B' && n == 3:
		// the ring cadence meter, idle only; its OK at a character
		var now int64
		st := dmodem.Online
		t.unlocked(func() { now, st = t.nowMs(), t.M.State() })
		if st != dmodem.Idle {
			return ResError, ""
		}
		t.cadenceStart(now)
		return resLater, ""
	case n > k.hi:
		return ResError, ""
	default:
		*k.v = n
	}
	return "", s
}

// zfaxSettings sets the class 6 parts of the engine's settings: V.17 at
// most, no ECM, the data's first bit lowest, #P as the identity and
// the CIG, #V and #B (startCall takes #B2). The lock is held.
//
//   - s: the settings to change.
func (t *Terminal) zfaxSettings(s *fax.Class2Settings) {
	s.Ident, s.PI = t.z.p, t.z.p
	s.IS[0], s.IS[1], s.IS[5] = t.z.v, 5, 0
	s.BO, s.LP, s.SP = 0, 0, 0
	s.ZB = t.z.b
}

// digit tells that c is a decimal digit.
func digit(c byte) bool { return c >= '0' && c <= '9' }
