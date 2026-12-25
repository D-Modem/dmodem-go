// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"fmt"
	"strconv"
	"strings"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/ebcdic"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// This file has the extended commands that only keep their values (the
// DTE interface of V.250 6.2, the reports of 6.4 to 6.6, and the kept
// fax parameters of T.31), as kept_params and at_kept of the C++
// modem, and the list of all kept parameters that AT&V shows.

// keptParam is an extended command that keeps a list of numbers.
type keptParam struct {
	name   string // the name, with its '+'
	values []int  // the values at the start
	// ranges is the answer of "=?": a group in parentheses for each
	// value, of numbers and ranges "lo-hi" separated by commas.
	ranges string
	// check, when not nil, tells that new values are good together
	// (else ERROR).
	check func(v []int) bool
	// after, when not nil, runs after a change. The lock is held.
	after func(t *Terminal)
}

// keptParams are the kept parameters that have no field of their own.
var keptParams = []keptParam{
	{"+IFC", []int{2, 2}, "(0-3),(0-2)", nil, nil},
	{"+ICF", []int{3, 3}, "(1-6),(0-3)", nil, nil},
	{"+IPR", []int{0}, "(0,300,1200,2400,4800,9600,19200,38400,57600,115200,230400,460800,921600)", nil, nil},
	{"+ILRR", []int{0}, "(0,1)", nil, nil},
	{"+IDSR", []int{0}, "(0,1)", nil, nil},
	{"+ILSD", []int{0}, "(0,1)", nil, nil},
	{"+MR", []int{0}, "(0,1)", nil, nil},
	{"+ER", []int{0}, "(0,1)", nil, nil},
	{"+DR", []int{0}, "(0,1)", nil, nil},
	// +ES=6 (8 answering): the synchronous access mode of V.80. The
	// values of a \N mode set S103.
	{"+ES", []int{3, 0, 2}, "(0-4,6),(0-4),(0-6,8)", nil, (*Terminal).ecFromES},
	// the synchronous access mode of V.80 (Table 8/V.80): <trans_idle>,
	// <framed_idle>, <framed_un_ov>, <hd_auto>, <crc_type>, <nrzi_en>,
	// <syn1>, <syn2>; and its transmit buffer (8.4): <off>, <on> (<off>
	// above <on>), <report_period>
	{"+ESA", []int{0, 0, 0, 0, 0, 0, 255, 255}, "(0-2),(0,1),(0,1),(0),(0-2),(0),(0-255),(0-255)", nil, nil},
	{"+ITF", []int{383, 128, 0}, "(1-4095),(0-4094),(0-500)", func(v []int) bool { return v[0] > v[1] }, nil},
	// the remote feature upgrade of a USRobotics Courier, the host's
	// side (link.UsrMode): <mode> 1 reads the serial number and the
	// records, 2 also enables <enable> and disables <disable> (sums of
	// Terbo 4, V.FC 8, x2 16; not one in both). The end goes to the DTE
	// as +X2UP:.
	{"+X2UP", []int{0, 16, 0}, "(0-2),(0,4,8,12,16,20,24,28),(0,4,8,12,16,20,24,28)", func(v []int) bool { return v[1]&v[2] == 0 }, nil},
	// the incoming call's type with its rings (27.007 6.11)
	{"+CRC", []int{0}, "(0,1)", nil, nil},
	// T.31 8.5: kept with no effect
	{"+FPR", []int{0}, "(0,1,2,4,8,10,18)", nil, nil},
	{"+FCL", []int{0}, "(0-255)", nil, nil},
	{"+FDD", []int{0}, "(0)", nil, nil},
	// the inactivity timer of a fax call (T.31 8.5.4, fit.go): <time>
	// in seconds (0: none), <action> 0 also +FCLASS=0 after the hang-up
	{"+FIT", []int{0, 0}, "(0-255),(0,1)", nil, nil},
	// MNP 10EC (Rockwell's): kept with no effect
	{"-SEC", []int{0}, "(0,1),(0-30)", nil, nil},
	// the transmit filter of ETC (3Com's AT+EF): its set of taps
	{"+EF", []int{dmodem.EFDefault}, "(0-10)", nil, nil},
	// EBCDIC at the DTE (ebcdic.go): <mode>, <data>, <cp>
	{"+DEBC", []int{1, 0, ebcdic.DefaultPage}, "(0-2),(0,1),(37,273,275,277,278,280,284,285,297,500,871,1047)", nil, nil},
	// D-Modem's own: the quirks of the line's equipment that the pumps
	// work around (pump.Quirks), a set of bits (1 an AVM FRITZ!Box:
	// ANSam at 2090 Hz), or their names. DMODEM_QUIRKS gives the value
	// at the start (keptReset).
	{"+QRK", []int{0}, "(0,1)", nil, nil},
}

// keptWords are the kept parameters that also take names: the function
// returns the value of the names, and false when one is not good.
var keptWords = map[string]func(s string) (int, bool){
	"+QRK": func(s string) (int, bool) {
		set, bad := pump.ParseQuirks(s)
		return int(set), len(bad) == 0
	},
}

// keptReset sets each kept parameter to its value at the start. The lock
// is held.
func (t *Terminal) keptReset() {
	t.kept = make(map[string][]int, len(keptParams))
	for _, k := range keptParams {
		t.kept[k.name] = append([]int(nil), k.values...)
	}
	// (+QRK starts at the quirks of DMODEM_QUIRKS)
	q, _ := pump.QuirksFromEnv()
	t.kept["+QRK"][0] = int(q)
}

// keptValue returns the first value of a kept parameter.
//
//   - name: the name, with its '+'.
func (t *Terminal) keptValue(name string) int { return t.kept[name][0] }

// inGroup tells that v is one of the numbers or ranges of a group of
// keptParam.ranges, without its parentheses.
func inGroup(group string, v int) bool {
	for _, item := range strings.Split(group, ",") {
		lo, hi, isRange := strings.Cut(item, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil {
				continue
			}
		}
		if v >= a && v <= b {
			return true
		}
	}
	return false
}

// keptCommand runs a kept parameter: "?", "=?" or "=<values>", where a
// value left out keeps what it was. It returns false when s names no
// kept parameter, else the result.
//
//   - s: the command with its '+' (or the '-' of -SEC), in upper case.
func (t *Terminal) keptCommand(s string) (bool, string) {
	for _, k := range keptParams {
		rest, ok := strings.CutPrefix(s, k.name)
		if !ok || (rest != "?" && !strings.HasPrefix(rest, "=")) {
			continue
		}
		switch rest {
		case "?":
			// (-SEC, Rockwell's, without its name)
			name := k.name + ": "
			if k.name == "-SEC" {
				name = ""
			}
			t.info(name + joinInts(t.kept[k.name]))
			return true, ResOK
		case "=?":
			t.info(k.name + ": " + k.ranges)
			return true, ResOK
		}
		// names in place of the value (+QRK=fritzbox)
		if words := keptWords[k.name]; words != nil && len(rest) > 1 && isLetter(rest[1]) {
			n, ok := words(rest[1:])
			if !ok {
				return true, ResError
			}
			t.kept[k.name] = []int{n}
			return true, ResOK
		}
		groups := strings.Split(strings.Trim(k.ranges, "()"), "),(")
		v := append([]int(nil), t.kept[k.name]...)
		for i, f := range strings.Split(rest[1:], ",") {
			if f == "" {
				continue
			}
			n, err := strconv.Atoi(f)
			if err != nil || i >= len(groups) || !inGroup(groups[i], n) {
				return true, ResError
			}
			// (a value past those kept adds to them: -SEC's second)
			for len(v) <= i {
				v = append(v, 0)
			}
			v[i] = n
		}
		if k.check != nil && !k.check(v) {
			return true, ResError
		}
		t.kept[k.name] = v
		if k.after != nil {
			k.after(t)
		}
		return true, ResOK
	}
	return false, ""
}

// joinInts returns numbers separated by commas.
func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

// keptItems returns the kept parameters as AT&V shows them,
// "<name>=<values>", in the order of the C++ modem. The lock is held.
func (t *Terminal) keptItems() []string {
	item := func(name string, v ...int) string { return name + "=" + joinInts(v) }
	k := func(name string) string { return item(name, t.kept[name]...) }
	return []string{
		k("+IFC"), k("+ICF"), k("+IPR"), k("+ILRR"), k("+IDSR"), k("+ILSD"),
		k("+MR"), k("+ER"), k("+DR"), k("+ES"), k("+ESA"), k("+ITF"),
		item("+A8E", t.a8e[:]...), item("+DSVD", t.dsvd), item("+ASVD", t.asvd),
		item("+DS", t.ds[:]...), item("+DS44", t.ds44[:]...), item("+DSZ", t.dsz[:]...),
		item("+B2", t.b2), k("+X2UP"), item("+CBST", t.cbst[:]...), k("+CRC"),
		item("+PCW", t.pcw), item("+PIG", t.pig), item("+FAA", t.faa), k("+FPR"),
		item("+FAR", t.far), k("+FCL"), k("+FDD"), k("+FIT"), k("-SEC"), k("+EF"), item("+CVM", t.cvm[:]...), k("+DEBC"),
		item("+VARCZ", t.varcz), item("+VARCBIS", t.varcbis[:]...), item("+VARC", t.varcAsk[:]...), k("+QRK"),
	}
}

// connectReports sends the reports of V.250 that come before CONNECT
// when +MR, +ER, +DR and +ILRR ask for them (+MCR and +MRR, +ER, +DR,
// +ILRR), each an intermediate result code. The lock is held.
//
//   - carrier: the +MS name of the modulation, "" for none.
//   - txRate, rxRate: the rates of the call.
//   - proto, comp: the error correction and the compression, as
//     CONNECT names them.
//   - compDirs: the directions of the compression, bit 0 our decoder,
//     bit 1 our encoder.
func (t *Terminal) connectReports(carrier string, txRate, rxRate int, proto, comp string, compDirs int) {
	if t.quiet() {
		return
	}
	line := func(s string) {
		if t.verbose() {
			// (each a result code of its own, 5.7.2/V.250)
			t.send([]byte("\r\n" + s + "\r\n"))
			return
		}
		t.send(append([]byte(s), byte(t.sreg[sCR])))
	}
	if t.keptValue("+MR") != 0 {
		if carrier != "" {
			line("+MCR: " + carrier)
		}
		rr := fmt.Sprintf("+MRR: %d", txRate)
		if rxRate != 0 && rxRate != txRate {
			rr += fmt.Sprintf(",%d", rxRate)
		}
		line(rr)
	}
	if t.keptValue("+ER") != 0 {
		er := "NONE"
		switch proto {
		case "LAPM", "V.76":
			er = "LAPM"
		case "MNP":
			er = "ALT"
		}
		line("+ER: " + er)
	}
	if t.keptValue("+DR") != 0 {
		d := "NONE"
		if comp == "V42bis" || comp == "V44" {
			d = map[bool]string{true: "V44", false: "V42B"}[comp == "V44"]
			switch compDirs {
			case 1:
				d += " RD"
			case 2:
				d += " TD"
			}
		}
		line("+DR: " + d)
	}
	if t.keptValue("+ILRR") != 0 && t.keptValue("+IPR") != 0 {
		line(fmt.Sprintf("+ILRR: %d", t.keptValue("+IPR")))
	}
}

// formatReports sends the reports of AT&A before CONNECT: bit 0 the
// modulation, bit 1 the protocol, bits 0 and 1 the compression, bit 2
// the transmit rate (with ATV1 only). With ATV1 they are lines between
// the header of the CONNECT result and its text, as in the C++ modem;
// with ATV0 each is a number. The lock is held.
//
//   - m: the modulation that came up.
//   - e: the Connect event.
func (t *Terminal) formatReports(m pump.ID, e dmodem.Event) {
	a, v := t.sreg[sConnFmt], t.verbose()
	if t.quiet() {
		return
	}
	line := func(words string, n int) {
		if v {
			t.send([]byte("\r\n" + words))
		} else {
			t.send([]byte(strconv.Itoa(n) + "\r\n"))
		}
	}
	if a&1 != 0 && (m != 0 || v) {
		name := pump.DPName(m)
		if name == "" {
			name = "NONE"
		}
		line("Modulation: "+name, 1000+pump.MSCode(m))
	}
	if a&2 != 0 {
		n := map[string]int{"LAPM": 77, "V.76": 77, "MNP": 78}[e.Protocol]
		if n == 0 {
			n = 76
		}
		line("Protocol: "+e.Protocol, n)
	}
	if a&3 == 3 {
		n := map[string]int{"MNP5": 66, "MNP7": 66, "V42bis": 67, "V44": 68, "ADC": 68, "ZSTD": 70}[e.Compression]
		if n == 0 {
			n = 69
		}
		line("Compression: "+e.Compression, n)
	}
	if a&4 != 0 && v && e.TxRate != 0 {
		line(fmt.Sprintf("TxRate: %d", e.TxRate), 0)
	}
}

// setEC sets S103 to the \N mode n, and +ES to its values. The lock is
// held.
//
//   - n: the \N mode (0 to 5).
func (t *Terminal) setEC(n int) {
	t.sreg[sEC] = n
	t.kept["+ES"] = append([]int(nil), ecModes[n][:]...)
}

// ecFromES sets S103 to the \N mode that has the values of +ES, if
// one has them (else S103 stays). The lock is held.
func (t *Terminal) ecFromES() {
	for n, m := range ecModes {
		if [3]int(t.kept["+ES"]) == m {
			t.sreg[sEC] = n
			return
		}
	}
}

// esValues returns the values of +ES. The lock is held.
func (t *Terminal) esValues() [3]int { return [3]int(t.kept["+ES"]) }

// syncConfig returns what +ESA, +ITF and +IFC ask of the synchronous
// access mode of V.80. The lock is held.
func (t *Terminal) syncConfig() link.SyncConfig {
	esa, itf, ifc := t.kept["+ESA"], t.kept["+ITF"], t.kept["+IFC"]
	return link.SyncConfig{
		TransIdle: esa[0], FramedIdle: esa[1], FramedUnOv: esa[2], CRC: esa[4],
		Syn1: synOctet(esa[6]), Syn2: synOctet(esa[7]), ReportPeriod: itf[2],
		DCFlow: ifc[0] == 1, ShieldDC: ifc[1] == 1,
	}
}

// synOctet returns a SYN octet of +ESA. Its range keeps it within 0 to
// 255; a value outside gives FFh, the default.
//
//   - v: the value of +ESA.
func synOctet(v int) byte {
	if v >= 0 && v <= 0xff {
		return byte(v)
	}
	return 0xff
}

// etcProfile runs AT&F5 and AT&F6, the ETC settings of 3Com's cards.
// &F5 is ETC_CELL, the cellular side: its flags, V.32bis and below
// (no V.FC, V.34 or x2), error control required (\N2), a wait of 4 s
// for a lost carrier and of 90 s for the carrier. &F6 is ETC_LAND, the
// landline side: its flags, and error control if the remote has it
// (\N3). The lock is held.
//
//   - n: 5 or 6.
func (t *Terminal) etcProfile(n int) {
	if n == 6 {
		t.sreg[sETC] = 0xB0
		t.setEC(ecAuto)
		return
	}
	t.sreg[sETC] = 0xEE
	t.modul = pump.V32bis
	t.sreg[sDP] = pump.MSCode(pump.V32bis)
	t.sreg[sAutomode] = 1
	t.setEC(2)
	t.sreg[sLoss] = 40
	t.sreg[sWait] = 90
}
