// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"strconv"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/voice"
)

// The "#" voice dialect of Rockwell and USRobotics, which came before
// V.253 (at_hash of core/at.cpp). Unimodem/V, the vgetty drivers for
// these modems and the voice programs of their time use it: #CLS=8 for
// voice mode, then #VLS, #VBS, #VSR, #VSM, #VTX, #VRX, #VTS and their
// settings. The engine of +FCLASS=8 does the work. When #CLS=8 set the
// voice mode, the result of a line taken (ATA, ATD) is VCON.

// ResVcon is the result of a line taken in the voice mode of #CLS=8.
const ResVcon = "VCON"

// hashSetting is a # setting that the modem keeps for ? only: its name
// after '#', the number of values, their range and start value. A hex
// setting is given and shown in hexadecimal.
type hashSetting struct {
	name         string
	n            int
	lo, hi, dflt int
	hex          bool
}

// hashSettings are the kept # settings (hash_settings of the C++
// modem).
var hashSettings = [...]hashSetting{
	{"VTD", 3, 0, 0xFF, 0x3F, true},     // the <DLE> report masks
	{"VSD", 1, 0, 1, 0, false},          // silence deletion
	{"VSS", 1, 0, 3, 2, false},          // silence sensitivity
	{"VSP", 1, 0, 255, 50, false},       // silence period, 100 ms
	{"BDR", 1, 0, 48, 0, false},         // the DTE's rate / 2400
	{"VSK", 1, 0, 255, 0, false},        // the skid of the buffer
	{"TL", 1, 0, 0x1FFFF, 0x8000, true}, // the transmit level
	{"RG", 1, 0, 0x1FFFF, 0x8000, true}, // the receive gain
}

// hashVSP is the index of #VSP in hashSettings: it also sets the
// silence period of +VSD.
const hashVSP = 3

// hashCommand runs a '#' command of the voice dialect. It returns the
// result code ("" to go on, resLater when the result comes later), the rest
// of the line, and false when the command is not of the dialect (the
// caller then runs ZyXEL's fax commands). The lock is held.
//
//   - s: the line after the '#'.
func (t *Terminal) hashCommand(s string) (string, string, bool) {
	u := strings.ToUpper(s)
	if hashIsZfax(u) {
		return "", s, false
	}
	var res, arg, rest string
	switch {
	case strings.HasPrefix(u, "CLS"):
		arg, rest = cutArg(s[3:], false)
		res = t.cls(arg)
	case strings.HasPrefix(u, "VLS"):
		arg, rest = cutArg(s[3:], false)
		res = t.hashVLS(arg)
	case strings.HasPrefix(u, "VBS"), strings.HasPrefix(u, "VSR"), strings.HasPrefix(u, "VSM"):
		arg, rest = cutArg(s[3:], false)
		c := u[2] // (R or M)
		if u[1] == 'B' {
			c = 'B'
		}
		res = t.hashFormat(c, arg)
	default:
		var ok bool
		if res, rest, ok = t.hashKept(s, u); !ok {
			if !strings.HasPrefix(u, "V") || len(u) < 3 {
				return "", s, false
			}
			res, rest = t.hashV(s, u)
		}
	}
	switch res {
	case ResOK:
		res = ""
	case "":
		res = resLater
	}
	return res, strings.TrimPrefix(rest, ";"), true
}

// hashIsZfax tells whether a '#' command is one of ZyXEL's fax
// commands: #F, #P, or #B, #V, #T, #R, #L, #C and a digit.
//
//   - u: the line after the '#', in upper case.
func hashIsZfax(u string) bool {
	if u == "" {
		return true
	}
	c := u[0]
	switch {
	case c == 'F':
		return len(u) < 2 || !isLetter(u[1])
	case c == 'P':
		return true
	}
	return strings.IndexByte("BVTRLC", c) >= 0 && len(u) > 1 && digit(u[1])
}

// cutArg splits the argument of a command from the rest of the line.
// The argument is "=?", "?", or '=' and the values: digits (hexadecimal
// digits when hex is true) and commas. Anything else gives an empty
// argument.
//
//   - s: the line after the command's name.
//   - hex: the values are in hexadecimal.
func cutArg(s string, hex bool) (string, string) {
	switch {
	case strings.HasPrefix(s, "=?"):
		return s[:2], s[2:]
	case strings.HasPrefix(s, "?"):
		return s[:1], s[1:]
	case strings.HasPrefix(s, "="):
		i := 1
		for i < len(s) && (s[i] == ',' || digit(s[i]) || hex && hexDigit(s[i]) >= 0) {
			i++
		}
		return s[:i], s[i:]
	}
	return "", s
}

// hexDigit returns the value of a hexadecimal digit, -1 for another
// character.
func hexDigit(c byte) int {
	switch {
	case digit(c):
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// cls runs #CLS (the +FCLASS of Rockwell and USRobotics): =? the
// modes, ? the mode, =0, =1, =2 or =8. The voice mode of #CLS=8 uses
// the dialect. It returns the result code. The lock is held.
//
//   - arg: the argument (cutArg).
func (t *Terminal) cls(arg string) string {
	switch arg {
	case "=?":
		t.sendLines([]string{"0,1,2,8"})
		return ResOK
	case "?":
		t.sendLines([]string{t.fclassText()})
		return ResOK
	case "=0", "=1", "=2", "=8":
	default:
		return ResError
	}
	t.ppOff()
	t.setClass(int(arg[1] - '0'))
	t.hashVoice = t.fclass == 8
	return ResOK
}

// setClass sets the mode of +FCLASS or #CLS. When the voice mode ends,
// the engine stops. The lock is held.
//
//   - n: the class.
func (t *Terminal) setClass(n int) {
	was := t.fclass
	t.fclass, t.hashVoice = n, false
	if was == 8 && n != 8 {
		t.voiceLeave()
	}
}

// hashVLS runs #VLS: =? the devices, ? the device, =0 or =4 the line
// (taken later by ATA or ATD; 4 has the speaker, which is the line's).
// A Go line has no handset (1), speaker or microphone. It returns the
// result code. The lock is held.
//
//   - arg: the argument (cutArg).
func (t *Terminal) hashVLS(arg string) string {
	switch arg {
	case "=?":
		t.sendLines([]string{"0,4"})
	case "?":
		t.sendLines([]string{strconv.Itoa(t.vs.hashVLS)})
	case "=0", "=4":
		t.vs.hashVLS = int(arg[1] - '0')
	default:
		return ResError
	}
	return ResOK
}

// hashFormat runs #VBS (the bits of a sample), #VSR (the rate) or #VSM
// (the coder of USRobotics), which set the format of +VSM. #VBS=8 is
// 8-bit unsigned linear (+VSM 1), =16 16-bit linear (129), =4 G.726
// (133) after #VSM=129. #VSR=7200, 8000 or 11025 where the format runs
// at that rate. #VSM=129[,8000] is the ADPCM of USRobotics. The ADPCM of
// Rockwell (#VBS=2, 3, 4 without #VSM=129) and #VSM=128 (GSM) are an
// ERROR. It returns the result code. The lock is held.
//
//   - c: 'B', 'R' or 'M'.
//   - arg: the argument (cutArg).
func (t *Terminal) hashFormat(c byte, arg string) string {
	v := &t.vs
	switch arg {
	case "=?":
		line := map[byte]string{'B': "8,16", 'R': "7200,8000,11025", 'M': "129,8000"}[c]
		if c == 'B' && v.usrADPCM {
			line = "4,8,16"
		}
		t.sendLines([]string{line})
		return ResOK
	case "?":
		var line string
		switch {
		case c == 'B':
			bits := 8
			if f := voice.FormatOf(v.cml); f != nil {
				bits = f.Bits
			}
			line = strconv.Itoa(bits)
		case c == 'R':
			line = strconv.Itoa(v.rate)
		case v.usrADPCM:
			line = "129," + strconv.Itoa(v.rate)
		default:
			line = "0"
		}
		t.sendLines([]string{line})
		return ResOK
	}
	n, k := parseSome(strings.TrimPrefix(arg, "="), 2)
	if !strings.HasPrefix(arg, "=") || k == 0 {
		return ResError
	}
	switch c {
	case 'R':
		if k > 1 || !voice.RunsAt(v.cml, n[0]) {
			return ResError
		}
		v.rate = n[0]
	case 'M':
		if n[0] != 129 || k > 1 && n[1] != 8000 {
			return ResError
		}
		v.usrADPCM, v.cml, v.rate = true, 133, 8000
	default:
		cml := map[int]int{8: 1, 16: 129}[n[0]]
		if n[0] == 4 && v.usrADPCM {
			cml = 133
		}
		if k > 1 || cml == 0 {
			return ResError
		}
		v.cml = cml
		if !voice.RunsAt(cml, v.rate) {
			v.rate = 8000
		}
	}
	return ResOK
}

// hashKept runs a kept # setting: =? its ranges, ? its values, =<values>
// new ones (all of them, each in its range). It returns the result
// code, the rest of the line, and false when s names no kept setting.
// The lock is held.
//
//   - s: the line after the '#'.
//   - u: s in upper case.
func (t *Terminal) hashKept(s, u string) (string, string, bool) {
	for i, h := range hashSettings {
		if !strings.HasPrefix(u, h.name) {
			continue
		}
		arg, rest := cutArg(s[len(h.name):], h.hex)
		show := strconv.Itoa
		if h.hex {
			show = func(x int) string { return strings.ToUpper(strconv.FormatInt(int64(x), 16)) }
		}
		kept := &t.vs.hashKept[i]
		var parts []string
		switch arg {
		case "=?":
			for range h.n {
				parts = append(parts, "("+show(h.lo)+"-"+show(h.hi)+")")
			}
		case "?":
			for k := range h.n {
				parts = append(parts, show(kept[k]))
			}
		default:
			v, ok := parseHashValues(strings.TrimPrefix(arg, "="), h)
			if !ok || !strings.HasPrefix(arg, "=") {
				return ResError, rest, true
			}
			copy(kept[:], v)
			if i == hashVSP {
				t.vs.sd[1] = v[0]
			}
			return ResOK, rest, true
		}
		t.sendLines([]string{strings.Join(parts, ",")})
		return ResOK, rest, true
	}
	return "", s, false
}

// parseHashValues returns the values of a kept # setting, and false
// when they are not good: each value given, in its range, a hex value
// in 1 to 5 digits.
//
//   - q: the values, separated by commas.
//   - h: the setting.
func parseHashValues(q string, h hashSetting) ([]int, bool) {
	parts := strings.Split(q, ",")
	if len(parts) != h.n {
		return nil, false
	}
	v := make([]int, h.n)
	for k, p := range parts {
		base := 10
		if h.hex {
			base = 16
			if len(p) > 5 {
				return nil, false
			}
		}
		// (20 bits hold the highest value of all, 0x1FFFF)
		x, err := strconv.ParseUint(p, base, 20)
		if err != nil || int(x) < h.lo || int(x) > h.hi {
			return nil, false
		}
		v[k] = int(x)
	}
	return v, true
}

// hashV runs the other #V commands as the +V commands of the same
// names: #VTX, #VRX, #VTS, #VGT, #VGR, #VRA, #VRN, #VIT and #VIP. The
// settings work in all modes, the actions in voice mode only. An action
// takes the rest of the line. It returns the result code and the rest
// of the line. The lock is held.
//
//   - s: the line after the '#'.
//   - u: s in upper case.
func (t *Terminal) hashV(s, u string) (string, string) {
	name := u[1:3]
	arg, rest := cutArg(s[3:], false)
	switch name {
	case "TX", "RX", "TR", "TS":
		if arg != "=?" {
			arg, rest = s[3:], ""
		}
	}
	return t.voiceCommand(u[:3]+strings.ToUpper(arg), s[:3]+arg, true), rest
}

// takeLine takes the line in the voice mode of #CLS=8 (ATA): the
// engine's OK comes later as VCON. It returns the result code. The lock
// is held.
func (t *Terminal) takeLine() string {
	res := t.vls(dmodem.VoiceDeviceLine)
	if res == "" {
		t.vcon = true
	}
	return res
}
