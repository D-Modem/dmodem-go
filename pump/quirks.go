// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"os"
	"strconv"
	"strings"
)

// Quirks is a set of quirks of the line's equipment that the pumps work
// around (AT+QRK, DMODEM_QUIRKS), one bit for each quirk.
type Quirks int

// The quirks.
const (
	// QuirkFritzBox: an AVM FRITZ!Box between an analogue or ISDN port
	// and VoIP. It replaces ANSam from 2094 Hz to 2106 Hz with a plain
	// 2100 Hz tone, so our ANSam is at 2090 Hz (ansamHz).
	QuirkFritzBox Quirks = 1 << iota
	// QuirksAll has all the bits that are quirks.
	QuirksAll = QuirkFritzBox
)

// quirkNames gives the name (lower case) of each quirk.
var quirkNames = []struct {
	name string
	bit  Quirks
}{{"fritzbox", QuirkFritzBox}}

// quirkWord returns the bit of one word: a name of quirkNames (any
// case), or a number whose bits are all quirks. It returns 0 when the
// word is neither.
//
//   - w: the word.
func quirkWord(w string) Quirks {
	if w[0] >= '0' && w[0] <= '9' {
		v, err := strconv.ParseUint(w, 0, 16)
		// (each bit a quirk: checked before the conversion)
		if err != nil || v == 0 || v&^uint64(QuirksAll) != 0 {
			return 0
		}
		return Quirks(v)
	}
	for _, q := range quirkNames {
		if strings.EqualFold(w, q.name) {
			return q.bit
		}
	}
	return 0
}

// ParseQuirks returns the set of quirks in s: names (any case) or
// numbers, with a comma, a space or a '+' between them ("fritzbox",
// "1"). The words that are not quirks go into bad, and the set leaves
// them out.
//
//   - s: the text.
func ParseQuirks(s string) (set Quirks, bad []string) {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(", +\t", r) }) {
		if b := quirkWord(w); b != 0 {
			set |= b
		} else {
			bad = append(bad, w)
		}
	}
	return set, bad
}

// QuirksFromEnv returns the set of quirks in the environment variable
// DMODEM_QUIRKS (0 when it is not set), the default of AT+QRK, and the
// words of it that are not quirks.
func QuirksFromEnv() (Quirks, []string) {
	return ParseQuirks(os.Getenv("DMODEM_QUIRKS"))
}

// The frequencies of our ANSam. DSP_V8_ANSAM_HZ can set one in V.25's
// tolerance of the answer tone (2100 Hz +- 15 Hz). With the FRITZ!Box
// quirk it is below the router's 2094 Hz to 2106 Hz, and in what the
// interop modems identify.
const (
	ansamHzMin      = 2085
	ansamHzMax      = 2115
	ansamHzFritzBox = 2090
)

// ansamHz returns the frequency of our ANSam in Hz, in this order:
//  1. DSP_V8_ANSAM_HZ, from ansamHzMin to ansamHzMax. A value out of
//     that range is not used.
//  2. ansamHzFritzBox with QuirkFritzBox.
//  3. 2100 Hz, as V.8 specifies.
//
// Parameters:
//   - q: the quirks of the call.
//   - log: when not nil, it gets the choice (the answerer, which sends
//     ANSam).
func ansamHz(q Quirks, log func(format string, args ...any)) int {
	hz := v8AnsHz
	e := os.Getenv("DSP_V8_ANSAM_HZ")
	asked, _ := strconv.Atoi(e)
	switch {
	case asked >= ansamHzMin && asked <= ansamHzMax:
		hz = asked
	case q&QuirkFritzBox != 0:
		hz = ansamHzFritzBox
	}
	if log == nil {
		return hz
	}
	if e != "" && hz != asked {
		log("DSP_V8_ANSAM_HZ=%s is not %d to %d Hz: not used", e, ansamHzMin, ansamHzMax)
	}
	if hz != v8AnsHz {
		log("ANSam at %d Hz", hz)
	}
	return hz
}
