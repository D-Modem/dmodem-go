// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/voice"
)

// The commands of the voice mode (+FCLASS=8, V.253), a port of at_voice
// and at_VSM of core/at.cpp. The modem has the engine (voicemode.go).

// voiceSettings are the values of the +V commands (voice_info of the
// C++ modem), and the state of the DTE's octets in voice mode.
type voiceSettings struct {
	cml, rate    int                       // +VSM: the format and the rate
	scs, sel     int                       // +VSM: the silence settings, kept for ?
	gt, gr       int                       // +VGT, +VGR
	it           int                       // +VIT
	sd           [2]int                    // +VSD
	em           int                       // +VEM
	td           int                       // +VTD: the time of a +VTS element that gives none, 10 ms
	ra, rn       int                       // +VRA (100 ms), +VRN (s)
	tone1, tone2 int                       // +VTS? : the last tone's frequencies
	dur          int                       // and its time, 10 ms
	dtmf         byte                      // the last DTMF digit
	busy         bool                      // the engine or a voice dial has the DTE's octets until it reports
	in           []byte                    // the DTE's octets that wait for the engine
	stream       bool                      // a stream runs: the octets are its samples
	hashVLS      int                       // #VLS: the device (0 or 4: the line)
	usrADPCM     bool                      // #VSM=129: #VBS=4 is G.726
	hashKept     [len(hashSettings)][3]int // the kept # settings
}

// voiceInit sets the defaults of the voice settings (+VIP).
func (t *Terminal) voiceInit() {
	v := &t.vs
	v.cml, v.rate, v.scs, v.sel = 1, 8000, 0, 0
	v.gt, v.gr, v.it = 128, 128, 0
	v.sd = [2]int{128, 50}
	v.em, v.td, v.ra, v.rn = 0, 100, 50, 10
	v.tone1, v.tone2, v.dur, v.dtmf = 933, 0, 150, 0
	v.hashVLS, v.usrADPCM = 0, false
	for i, h := range hashSettings {
		v.hashKept[i] = [3]int{h.dflt, h.dflt, h.dflt}
	}
}

// voiceSetting is a +V command with values: its name after "+V", the
// values, and their ranges.
type voiceSetting struct {
	name   string
	get    func(t *Terminal) []int
	set    func(t *Terminal, v []int)
	lo, hi []int
}

// one returns a voiceSetting of one value at p.
func one(name string, p func(t *Terminal) *int, hi int) voiceSetting {
	return voiceSetting{name,
		func(t *Terminal) []int { return []int{*p(t)} },
		func(t *Terminal, v []int) { *p(t) = v[0] },
		[]int{0}, []int{hi}}
}

// voiceSettingsTable are the +V commands with values (voice_settings of
// the C++ modem). +VNH is taken and stays 0. +VLS runs as it is set.
var voiceSettingsTable = []voiceSetting{
	{"NH", func(*Terminal) []int { return []int{0} }, func(*Terminal, []int) {}, []int{0}, []int{1}},
	one("GT", func(t *Terminal) *int { return &t.vs.gt }, 128),
	one("GR", func(t *Terminal) *int { return &t.vs.gr }, 128),
	one("IT", func(t *Terminal) *int { return &t.vs.it }, 255),
	{"SD", func(t *Terminal) []int { return t.vs.sd[:] }, func(t *Terminal, v []int) { copy(t.vs.sd[:], v) },
		[]int{0, 0}, []int{255, 255}},
	{"LS", nil, nil, []int{0}, []int{15}},
	one("EM", func(t *Terminal) *int { return &t.vs.em }, 1),
	one("TD", func(t *Terminal) *int { return &t.vs.td }, 6000),
	one("RA", func(t *Terminal) *int { return &t.vs.ra }, 255),
	one("RN", func(t *Terminal) *int { return &t.vs.rn }, 255),
}

// voiceDevices are the lines of +VLS=? (V.253 10.2.4.2): the label and
// the events in the transmit, receive and command states. On hook (0):
// caller ID and RING. On the line (1), in all states: DTMF, CNG, CT,
// loop current interruption, ringing, busy, and the answer tones. A Go
// line has no handset.
var voiceDevices = []string{
	`0,"",00000000,00000000,90000000`,
	`1,"T",0B043060,0B043060,0B043060`,
}

// voiceNames are the names after "+V" of the commands of the voice mode
// that voiceCommand runs.
const voiceNames = ",NH,GT,GR,IT,SD,LS,EM,TD,RA,RN,SM,IP,TX,RX,TR,TS,"

// voiceCommand runs a +V command other than +VCID and +VRID, or a #V
// command of the dialect of Rockwell and USRobotics with the same
// meaning. The +V commands are in voice mode only. The settings of #V
// work in any mode, and the times of #VTS are in 100 ms. It returns the
// result code ("" when the result comes later). The lock is held.
//
//   - u: the command in upper case after the '+' or '#'.
//   - s: the command as the DTE typed it (for +VTS).
//   - hash: a #V command.
func (t *Terminal) voiceCommand(u, s string, hash bool) string {
	if (t.fclass != 8 && !hash) || len(u) < 3 {
		return ResError
	}
	name, arg := u[1:3], u[3:]
	if name == "SM" {
		if hash {
			return ResError
		}
		return t.vsm(arg)
	}
	for _, vs := range voiceSettingsTable {
		if vs.name != name {
			continue
		}
		if hash && strings.Contains(",LS,EM,NH,SD,TD,", ","+name+",") {
			return ResError
		}
		return t.voiceValues(vs, arg, hash)
	}
	if t.fclass != 8 {
		return ResError
	}
	switch name {
	case "IP", "TX", "RX", "TR":
		if arg == "=?" {
			// an action's test (6.3.3.1.2/V.253): OK, as it has no values
			return ResOK
		}
		if arg != "" {
			return ResError
		}
	}
	switch name {
	case "IP":
		t.voiceInit()
		return ResOK
	case "TX", "RX", "TR":
		cmd := map[string]voice.Cmd{"TX": voice.CmdTx, "RX": voice.CmdRx, "TR": voice.CmdDuplex}[name]
		return t.voiceRun(func() bool { return t.M.VoiceCommand(cmd) })
	case "TS":
		return t.vts(s[3:], hash)
	}
	return ResError
}

// voiceRun gives the settings to the modem and runs f, which starts a
// command of the engine. The DTE's octets wait for the engine until it
// reports. It returns "" (the result comes later), or ERROR when f
// fails. The lock is held.
//
//   - f: the command; false when it cannot run.
func (t *Terminal) voiceRun(f func() bool) string {
	var ok bool
	t.voiceUnlocked(func() { ok = f() })
	if !ok {
		return ResError
	}
	t.vs.busy = true
	return ""
}

// voiceUnlocked gives the settings to the modem (those of the engine,
// and +FAA for the handover of a calling tone), then runs f, without the
// lock. The lock is held.
//
//   - f: what runs on the modem.
func (t *Terminal) voiceUnlocked(f func()) {
	set, faa := t.voiceEngineSettings(), t.faa != 0
	t.unlocked(func() {
		t.M.VoiceSet(set)
		t.M.SetAdaptive(faa)
		f()
	})
}

// voiceEngineSettings returns the settings that the modem and the
// engine read. The lock is held.
func (t *Terminal) voiceEngineSettings() voice.Settings {
	return voice.Settings{CML: t.vs.cml, Rate: t.vs.rate, DTMF: t.vs.dtmf,
		Tone1: t.vs.tone1, Tone2: t.vs.tone2, ToneTime: t.vs.dur, CID: t.cid,
		RingAfter: t.vs.ra, RingNever: t.vs.rn}
}

// voiceValues runs =?, ? or =<values> of a +V setting. +VLS=n takes
// the line (1, its OK from the engine) or leaves it (0). It returns the
// result code. The lock is held.
//
//   - vs: the setting.
//   - arg: the command after its name.
//   - hash: #V's forms: "+Vxx=lo-hi" and "+Vxx=values".
func (t *Terminal) voiceValues(vs voiceSetting, arg string, hash bool) string {
	device := vs.name == "LS"
	head := ""
	if hash {
		head = "+V" + vs.name + "="
	}
	switch {
	case device && arg == "=?":
		t.sendLines(voiceDevices)
	case arg == "=?":
		// V.253 6.3.3.4.3: each range in parentheses
		var r []string
		for i := range vs.lo {
			f := "(%d-%d)"
			if hash {
				f = "%d-%d"
			}
			r = append(r, fmt.Sprintf(f, vs.lo[i], vs.hi[i]))
		}
		t.sendLines([]string{head + strings.Join(r, ",")})
	case arg == "?":
		// V.253 6.3.3.2.2: the values only
		var v []int
		if device {
			t.unlocked(func() { v = []int{t.M.VoiceDevice()} })
		} else {
			v = vs.get(t)
		}
		t.sendLines([]string{head + joinInts(v)})
	case strings.HasPrefix(arg, "="):
		v, ok := parseInts(arg[1:], len(vs.lo))
		if !ok {
			return ResError
		}
		for i := range v {
			if v[i] < vs.lo[i] || v[i] > vs.hi[i] {
				return ResError
			}
		}
		if device {
			return t.vls(v[0])
		}
		vs.set(t, v)
	default:
		return ResError
	}
	return ResOK
}

// vls runs +VLS=n: 0 leaves the line, 1 takes it (the engine's OK comes
// later). It returns the result code. The lock is held.
//
//   - n: the device.
func (t *Terminal) vls(n int) string {
	var r int
	t.voiceUnlocked(func() { r = t.M.VoiceSetDevice(n) })
	switch r {
	case 1:
		t.vs.busy = true
		return ""
	case 0:
		return ResOK
	}
	return ResError
}

// vsm runs +VSM (V.253 10.2.8): =? lists the formats, ? gives the
// setting, =<cml>[,<vsr>[,<scs>[,<sel>]]] sets it. A rate left out is
// 8000, or the first rate of the format. <scs> and <sel> are taken (0
// to 255) and kept for ?: the modem compresses no silence. It returns
// the result code. The lock is held.
//
//   - arg: the command after "VSM".
func (t *Terminal) vsm(arg string) string {
	switch {
	case arg == "=?":
		var lines []string
		for _, f := range voice.Formats {
			var r []string
			for _, x := range f.Rates {
				r = append(r, strconv.Itoa(x))
			}
			lines = append(lines, fmt.Sprintf(`%d,"%s",%d,0,(%s),(0),(0)`, f.CML, f.Label, f.Bits, strings.Join(r, ",")))
		}
		t.sendLines(lines)
	case arg == "?":
		t.sendLines([]string{joinInts([]int{t.vs.cml, t.vs.rate, t.vs.scs, t.vs.sel})})
	case strings.HasPrefix(arg, "="):
		v, n := parseSome(arg[1:], 4)
		if n == 0 {
			return ResError
		}
		f := voice.FormatOf(v[0])
		if f == nil {
			return ResError
		}
		if n < 2 {
			v[1] = f.Rates[0]
			if voice.RunsAt(v[0], 8000) {
				v[1] = 8000
			}
		}
		if !voice.RunsAt(v[0], v[1]) || v[2] > 255 || v[3] > 255 {
			return ResError
		}
		t.vs.cml, t.vs.rate, t.vs.scs, t.vs.sel = v[0], v[1], v[2], v[3]
	default:
		return ResError
	}
	return ResOK
}

// vts runs +VTS (V.253 10.1.3): ? gives the tone settings, =? their
// ranges, =<string> plays it. The string has elements separated by
// commas, each a DTMF digit (0-9, *, #, A-D), ! (a hook flash), {s,d}
// the digit or flash s for d times 10 ms, or [f1,f2,d] a tone of f1 and
// f2 Hz (0 to 4000, 0: none) for d times 10 ms (0 to 6000). An empty
// field is 0 for a frequency, no digit (silence) for s, and +VTD for d.
// The modem checks all of the string before any of it plays. A Go line
// has no hook flash: ! is an ERROR. It returns the result code. The
// lock is held.
//
//   - arg: the command after "VTS", as the DTE typed it.
//   - hash: #VTS: the times are in 100 ms (as vgetty's drivers for
//     Rockwell and USRobotics count), and the old "+VTS=" forms.
func (t *Terminal) vts(arg string, hash bool) string {
	switch {
	case arg == "?" && hash:
		t.sendLines([]string{"+VTS=" + joinInts([]int{t.vs.tone1, t.vs.tone2, t.vs.dur})})
		return ResOK
	case arg == "?":
		t.sendLines([]string{joinInts([]int{t.vs.tone1, t.vs.tone2, t.vs.dur})})
		return ResOK
	case arg == "=?" && hash:
		t.sendLines([]string{"+VTS=0-4000,0-4000,0-6000"})
		return ResOK
	case arg == "=?":
		t.sendLines([]string{"(0-4000),(0-4000),(0-6000)"})
		return ResOK
	}
	q, ok := strings.CutPrefix(arg, "=")
	if !ok {
		return ResError
	}
	unit := 1
	if hash {
		unit = 10
	}
	tones, ok := parseVTS(q, t.vs.td, unit)
	if !ok {
		return ResError
	}
	if res := t.voiceRun(func() bool { return t.M.VoiceTones(tones) }); res != "" {
		return res
	}
	// (as the elements play: each sets the time, a tone its
	// frequencies, a digit the digit)
	for _, e := range tones {
		t.vs.dur = e.D
		if e.DTMF != 0 {
			t.vs.dtmf = e.DTMF
		} else {
			t.vs.tone1, t.vs.tone2 = e.F1, e.F2
		}
	}
	return ""
}

// parseVTS returns the elements of a +VTS string, and false when it is
// not good. A pause of 50 ms goes between two digits, so that the same
// digit twice is two digits to the far end's receiver.
//
//   - q: the string.
//   - td: +VTD (0: 100).
//   - unit: the 10 ms in a time of the string (10 for #VTS's 100 ms).
func parseVTS(q string, td, unit int) ([]dmodem.VoiceTone, bool) {
	if td == 0 {
		td = 100
	}
	var tones []dmodem.VoiceTone
	// num reads a number at the start of q, -1 when there is none.
	num := func() int {
		n := 0
		k := 0
		for k < len(q) && q[k] >= '0' && q[k] <= '9' && n <= 100000 {
			n = n*10 + int(q[k]-'0')
			k++
		}
		if k == 0 {
			return -1
		}
		q = q[k:]
		return n
	}
	digit := func() byte {
		if q != "" && dtmfKey(upper(q[0])) {
			c := upper(q[0])
			q = q[1:]
			return c
		}
		return 0
	}
	for {
		e := dmodem.VoiceTone{D: td}
		switch {
		case strings.HasPrefix(q, "["):
			q = q[1:]
			v := [3]int{0, 0, td}
			for i := 0; i < 3 && !strings.HasPrefix(q, "]"); i++ {
				if i > 0 {
					if !strings.HasPrefix(q, ",") {
						return nil, false
					}
					q = q[1:]
				}
				if n := num(); n >= 0 {
					v[i] = n
					if i == 2 {
						v[i] *= unit
					}
				}
			}
			if !strings.HasPrefix(q, "]") || v[0] > 4000 || v[1] > 4000 || v[2] > 6000 {
				return nil, false
			}
			q = q[1:]
			e.F1, e.F2, e.D = v[0], v[1], v[2]
		case strings.HasPrefix(q, "{"):
			q = q[1:]
			if c := digit(); c != 0 {
				e.DTMF = c
			} else if strings.HasPrefix(q, "!") {
				q, e.Flash = q[1:], true
			}
			if strings.HasPrefix(q, ",") {
				q = q[1:]
				if n := num(); n >= 0 {
					if n*unit > 6000 {
						return nil, false
					}
					e.D = n * unit
				}
			}
			if !strings.HasPrefix(q, "}") {
				return nil, false
			}
			q = q[1:]
		case q != "" && q[0] == '!':
			q, e.Flash = q[1:], true
		default:
			if e.DTMF = digit(); e.DTMF == 0 {
				return nil, false
			}
		}
		// (a Go line has no hook flash)
		if e.Flash {
			return nil, false
		}
		if e.DTMF != 0 && len(tones) > 0 && tones[len(tones)-1].DTMF != 0 {
			tones = append(tones, dmodem.VoiceTone{D: 5})
		}
		tones = append(tones, e)
		if q == "" {
			return tones, true
		}
		if q[0] != ',' {
			return nil, false
		}
		q = q[1:]
	}
}

// dtmfKey tells whether c (in upper case) is a DTMF digit.
func dtmfKey(c byte) bool {
	return c >= '0' && c <= '9' || c == '*' || c == '#' || c >= 'A' && c <= 'D'
}

// parseInts returns n numbers separated by commas, and false when s is
// not that.
//
//   - s: the text.
//   - n: the count of numbers.
func parseInts(s string, n int) ([]int, bool) {
	v, k := parseSome(s, n)
	return v, k == n && k > 0
}

// parseSome returns up to n numbers separated by commas from s, and how
// many there were (0 when s is not good). The values past those given
// are 0.
//
//   - s: the text.
//   - n: the most numbers.
func parseSome(s string, n int) ([]int, int) {
	v := make([]int, n)
	if s == "" {
		return v, 0
	}
	parts := strings.Split(s, ",")
	if len(parts) > n {
		return v, 0
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 || p[0] == '+' {
			return v, 0
		}
		v[i] = x
	}
	return v, len(parts)
}

// voiceRead gives the voice engine the DTE's next octet. The modem
// calls it with its lock held; it takes ours.
func (t *Terminal) voiceRead() (byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.vs.busy || len(t.vs.in) == 0 {
		return 0, false
	}
	c := t.vs.in[0]
	t.vs.in = t.vs.in[1:]
	return c, true
}

// voiceEvent takes a result of the voice mode. After a result other
// than CONNECT, the DTE's octets are commands again: those that wait
// run. The lock is held.
//
//   - res: the result.
func (t *Terminal) voiceEvent(res string) {
	if t.vcon && res != ResRing {
		// #CLS=8: the OK of a line taken is VCON
		if res == ResOK {
			res = ResVcon
		}
		t.vcon = false
	}
	if res == ResConnect {
		t.vs.stream = true
	} else {
		t.vs.busy, t.vs.stream = false, false
		if len(t.vs.in) > 0 {
			t.pending = append(t.vs.in, t.pending...)
			t.vs.in = nil
		}
	}
	t.result(res)
}

// voiceDial runs ATD in voice mode. It returns the result code ("" when
// it comes later). The lock is held.
//
//   - number: the dial string.
func (t *Terminal) voiceDial(number string) string {
	var r, dev int
	dtmf, wait := max(t.sreg[sDTMF], t.cty.Rules.DTMFMinMs), t.sreg[sWait]
	if w := t.cty.Rules.WaitMaxS; w != 0 && wait > w {
		wait = w
	}
	t.voiceUnlocked(func() {
		dev = t.M.VoiceDevice()
		r = t.M.VoiceDial(number, dtmf, wait)
	})
	switch r {
	case 1:
		t.vs.busy = true
		// #CLS=8: the answer's OK is VCON (not that of digits on a
		// line already taken)
		t.vcon = t.hashVoice && dev == dmodem.VoiceDeviceNone
		return ""
	case 0:
		return ResOK
	}
	return ResError
}

// voiceCall takes the handover of +FAA in voice mode: a fax call (FAX,
// then class 1) or a data call (data mode, then an adaptive answer that
// gives DATA). The next Tick answers the held call. The lock is held.
//
//   - kind: FAX or DATA.
func (t *Terminal) voiceCall(kind string) {
	t.vs.busy, t.vs.stream = false, false
	if len(t.vs.in) > 0 {
		t.pending = append(t.vs.in, t.pending...)
		t.vs.in = nil
	}
	t.fclass, t.hashVoice, t.vcon = 0, false, false
	if kind == ResFax {
		t.fclass = 1
		t.result(ResFax)
	}
	t.voiceAnswer, t.voiceFax = true, kind == ResFax
}

// voiceLeave stops the engine when the voice mode ends. The lock is
// held.
func (t *Terminal) voiceLeave() {
	t.unlocked(t.M.VoiceStop)
	t.vs.busy, t.vs.stream, t.vs.in = false, false, nil
}
