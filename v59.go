// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// This file has V.59's managed objects for the diagnostics of the last
// call, as +TMO (V.250 6.9) reads them. It is a port of v59.cpp of the
// C++ modem.
//
// Each object has a name and a tag of four hexadecimal digits. The two
// high digits are its high-level object (V90Diag 09, CnxDiag 2C ...).
// The two low digits are the object in it. 40 to 5F are the "common"
// objects that each modulation's high-level object can have
// (txDataHistory 4C: 094C for V.90, 0C4C for V.34). The objects are
// kept from the start of a call to the start of the next one (ATZ
// clears them). An object that does not apply to the last call is NULL.
//
// The forms of +TMO (the blanks are gone, the case does not matter):
//
//	+TMO                the last +TMO again (the AT terminal keeps it)
//	+TMO<level>[N]=?    the objects as tags (N: as names): 0 all, 1 the
//	                    high-level ones, 2 the mid-level ones, 3 the
//	                    low-level ones; 4 gives "(0,1)"
//	+TMO<tag>           four digits: that object; two digits: each object
//	                    of that high-level object ("ALL" after it: the same)
//	+TMO<name>[ALL]     an object by name, or each object of a high-level one
//	+TMO<high><name>    the object of that high-level object
//
// Each object is a line <tag>{<value>} or <name>{<value>}, as the
// request named it.

// v59Null is the value of an object that does not apply.
const v59Null = "NULL"

// v59High is a high-level object: its tag (the high digits), its name,
// and a short name for a modulation's ("" for none).
type v59High struct {
	tag         int
	name, alias string
}

// v59Highs are the high-level objects that the modem has.
var v59Highs = []v59High{
	{0x00, "ModemIdentity", ""}, {0x01, "ModemCapability", ""}, {0x02, "ModeSelected", ""},
	{0x07, "V8Diag", "V8"}, {0x09, "V90Diag", "V90"}, {0x0A, "V91Diag", "V91"},
	{0x0B, "V92ModDiag", "V92"}, {0x0C, "V34Diag", "V34"}, {0x0D, "V32Diag", "V32"},
	{0x0E, "V22Diag", "V22"}, {0x0F, "V23Diag", "V23"}, {0x10, "V21Diag", "V21"},
	{0x15, "V34HdxDiag", "V34H"}, {0x16, "V17Diag", "V17"}, {0x17, "V29faxDiag", "V29"},
	{0x18, "V27tfaxDiag", "V27T"}, {0x23, "V18Diag", "V18"}, {0x26, "NSMDiag", "NSM"},
	{0x2C, "CnxDiag", ""}, {0x2E, "CallProgress", ""}, {0x2F, "ErrorControl", ""},
	{0x30, "Compression", ""}, {0x31, "DTEDCE", ""},
}

// v59Obj is an object: its high-level object, its tag and its name.
type v59Obj struct {
	high, tag int
	name      string
}

// v59Common are the common objects of each modulation's high-level
// object, by their low digits.
var v59Common = map[int]string{
	0x45: "initialTxPower", 0x47: "txPower", 0x48: "txSymbolRate", 0x49: "rxSymbolRate",
	0x4A: "txCarrierFreq", 0x4B: "rxCarrierFreq", 0x4C: "txDataHistory", 0x4D: "rxDataHistory",
	0x4E: "rxLevelEstimate", 0x4F: "noiseEstimate", 0x51: "nearEchoEstimate",
	0x52: "farEchoEstimate", 0x53: "roundTripDelay", 0x55: "rBSPattern", 0x56: "digitalPadLoss",
}

// v59Objs are the objects, in the order of V.59's clauses. The objects
// of ModemCapability are the mode objects of the modulations and the
// protocols, which are also in their own high-level objects.
var v59Objs = buildV59Objs()

// buildV59Objs makes v59Objs from the lists of each clause: a mode
// object (low digits 00), the common objects by their low digits, and
// the objects of their own.
func buildV59Objs() []v59Obj {
	var objs []v59Obj
	add := func(high, tag int, name string) { objs = append(objs, v59Obj{high, tag, name}) }
	// a modulation's high-level object: its mode object, its common
	// objects, then its own
	mod := func(high int, mode string, common []int, own ...any) {
		add(high, high<<8, mode)
		for _, low := range common {
			add(high, high<<8|low, v59Common[low])
		}
		for i := 0; i < len(own); i += 2 {
			add(high, high<<8|own[i].(int), own[i+1].(string))
		}
	}
	// 6.5
	for i, n := range []string{"manufacturer", "model", "firmwareVersion", "diagnosticVersion", "multimediaMode"} {
		add(0x00, i+1, n)
	}
	// 6.6
	for _, m := range []struct {
		tag  int
		name string
	}{{0x0900, "modeV90"}, {0x0A00, "modeV91"}, {0x0B00, "modeV92"}, {0x0C00, "modeV34"},
		{0x0D00, "modeV32B"}, {0x0E00, "modeV22B"}, {0x0F00, "modeV23"}, {0x1000, "modeV21"},
		{0x1500, "modeV34H"}, {0x1600, "modeV17"}, {0x1700, "modeV29"}, {0x1800, "modeV27T"},
		{0x2300, "modeV18"}, {0x0101, "otherModMode"}, {0x2F00, "modeV42"}, {0x3000, "modeV42B"},
		{0x300A, "modeV44"}, {0x0102, "otherProtMode"}} {
		add(0x01, m.tag, m.name)
	}
	// 6.7 and 6.8.1
	add(0x02, 0x0201, "modulationHistory")
	add(0x07, 0x0702, "cm")
	add(0x07, 0x0703, "jm")
	add(0x07, 0x0704, "v8Result")
	// 6.8.3 to 6.8.10 (6.8.4's table numbers the common objects one
	// off from 6.4's tags: these are 6.4's)
	full := []int{0x45, 0x47, 0x48, 0x49, 0x4A, 0x4B, 0x4C, 0x4D, 0x4E, 0x4F, 0x51, 0x52, 0x53}
	mod(0x09, "modeV90", append(full, 0x55, 0x56), 0x07, "codecLaw")
	mod(0x0A, "modeV91", []int{0x45, 0x47, 0x4C, 0x4D, 0x4F, 0x55}, 0x04, "localCodecLaw", 0x05, "remoteCodecLaw")
	mod(0x0B, "modeV92", []int{0x45, 0x47}, 0x48, "v92SymbolRate")
	for _, low := range []int{0x4C, 0x4D, 0x4E, 0x4F, 0x51, 0x52, 0x53, 0x55, 0x56} {
		add(0x0B, 0x0B00|low, v59Common[low])
	}
	for _, o := range []struct {
		low  int
		name string
	}{{0x07, "localCodecLaw"}, {0x08, "remoteCodecLaw"}, {0x10, "sP1Enable"}, {0x11, "lastCallSP1"},
		{0x20, "cWDEnable"}, {0x21, "mOHEnable"}, {0x22, "lastMOHaction"}, {0x23, "mOHTimeout"},
		{0x24, "lastMOHduration"}} {
		add(0x0B, 0x0B00|o.low, o.name)
	}
	mod(0x0C, "modeV34", full)
	mod(0x0D, "modeV32B", []int{0x45, 0x47, 0x4C, 0x4D, 0x4E, 0x4F, 0x51, 0x52, 0x53})
	mod(0x0E, "modeV22B", []int{0x45, 0x47})
	add(0x0E, 0x0E4C, "dataRateHistory")
	add(0x0E, 0x0E4E, "rxLevelEstimate")
	add(0x0E, 0x0E4F, "noiseEstimate")
	mod(0x0F, "modeV23", []int{0x45, 0x47}, 0x01, "duplex", 0x02, "transmitDataRate", 0x03, "receiveDataRate")
	add(0x0F, 0x0F4E, "rxLevelEstimate")
	mod(0x10, "modeV21", []int{0x45, 0x47, 0x4E})
	// 6.8.11 to 6.8.15
	mod(0x15, "modeV34H", nil)
	mod(0x16, "modeV17", nil)
	mod(0x17, "modeV29", nil)
	mod(0x18, "modeV27T", nil)
	mod(0x23, "modeV18", []int{0x45, 0x47, 0x4E})
	// 6.8.18: the modulations that V.59 has no object for
	add(0x26, 0x2601, "proprietaryMode")
	// 6.9
	for _, o := range []struct {
		low  int
		name string
	}{{1, "txCarrier"}, {2, "rxCarrier"}, {3, "carrierLosses"}, {4, "renegRequests"},
		{5, "renegSuccesses"}, {6, "retrainRequests"}, {7, "retrainSuccesses"}, {9, "duration"},
		{0xA, "caller"}} {
		add(0x2C, 0x2C00|o.low, o.name)
	}
	// 6.11
	add(0x2E, 0x2E01, "callProgressResult")
	add(0x2E, 0x2E02, "callTerminate")
	// 6.12
	for i, n := range []string{"modeV42", "protocolNegotiation", "v42featureNegotiation",
		"txFrameSize", "rxFrameSize", "txWindow", "rxWindow", "linkTimeout", "framesSentAck",
		"framesRetransmitted", "framesReceivedAck", "framesReceivedDiscard", "txErrors",
		"rxErrors", "txThroughput", "rxThroughput"} {
		add(0x2F, 0x2F00|i, n)
	}
	for _, o := range []struct {
		low  int
		name string
	}{{0x00, "modeV42B"}, {0x01, "compressionNegotiationResult"}, {0x02, "v42bisCompressionActive"},
		{0x03, "v42bisDictionarySize"}, {0x04, "v42bisStringLength"}, {0x0A, "modeV44"},
		{0x0B, "v44CompressionActive"}, {0x0C, "v44EncoderDictionarySize"},
		{0x0E, "v44EncoderStringLength"}, {0x0F, "v44DecoderDictionarySize"},
		{0x11, "v44DecoderStringLength"}} {
		add(0x30, 0x3000|o.low, o.name)
	}
	// 6.13
	for i, n := range []string{"txFlowControl", "rxFlowControl", "protocol", "txSpeed", "rxSpeed",
		"txThroughput", "rxThroughput", "txErrors", "rxErrors"} {
		add(0x31, 0x3101+i, n)
	}
	return objs
}

// v59Pumps are the pumps of the modulations' high-level objects.
var v59Pumps = map[int]pump.ID{
	0x09: pump.V90, 0x0A: pump.V91, 0x0B: pump.V92, 0x0C: pump.V34, 0x0D: pump.V32bis,
	0x0E: pump.V22bis, 0x0F: pump.V23, 0x10: pump.V21, 0x23: pump.V18,
}

// v59Others are the modulations of otherModMode that the modem has.
const v59Others = "K56flex;x2;V.32terbo;ZyX;V.26ter;V.26bis;V.29FastPOS;HST;Bell103;Bell212A;V.cvm;V.ARC;V.wb"

// v59Code returns the index of v in a table of V.59's codes, -1 when it
// is not there.
//
//   - v: the value, rounded to an integer.
//   - table: the values of the codes.
func v59Code(v float32, table []int) int {
	r := roundInt(float64(v))
	for i, t := range table {
		if r == t {
			return i
		}
	}
	return -1
}

// v59SymbolRates and v59Carriers are Tables 1 and 2 of V.59.
var (
	v59SymbolRates = []int{8000, 3429, 3000, 3200, 2800, 2743, 2400, 1600, 1200, 600}
	v59Carriers    = []int{1200, 1600, 1646, 1680, 1700, 1800, 1829, 1867, 1920, 1959, 2000, 2400}
)

// v59Level returns a level with its unit, one decimal ("-14.8dBm0").
func v59Level(db float64) string { return strconv.FormatFloat(db, 'f', 1, 64) + "dBm0" }

// v59Hex returns a number in upper case hexadecimal.
func v59Hex(v int) string { return strings.ToUpper(strconv.FormatInt(int64(v), 16)) }

// v59Report has what the values of the objects come from: the last
// call and the settings of the AT terminal.
type v59Report struct {
	st     callStats
	tx, rx int // the rates now
	now    int64
	env    DiagEnv
	sync   int // the sub-mode of V.80 now (link.Link.SyncMode)
}

// highNow returns the high-level object of the last call's modulation
// (0x26, NSMDiag, for one that V.59 has none for), -1 when there was no
// data connection.
func (r *v59Report) highNow() int {
	st := &r.st
	if !st.call || !st.connected || st.fax {
		return -1
	}
	if h := modInfos[st.dp].v59High; h != 0 {
		return h
	}
	return 0x26
}

// up tells that the last call had a data connection.
func (r *v59Report) up() bool { return r.st.call && r.st.connected && !r.st.fax }

// seconds returns the time that the call was up.
func (r *v59Report) seconds() float64 {
	end := r.now
	if r.st.ended {
		end = r.st.end
	}
	return float64(end-r.st.up) / 8000
}

// mode returns Table 5's code of a mode object (tag xx00, or 300A).
//
//   - tag: the tag.
func (r *v59Report) mode(tag int) int {
	e := &r.env
	switch tag {
	case 0x2F00:
		// \N3 (the default), \N2 and \N4 (V.42 too), the others none
		switch e.EC {
		case 3:
			return 1
		case 2, 4:
			return 2
		}
		return 3
	case 0x3000, 0x300A:
		on := map[int]bool{0x3000: e.DS, 0x300A: e.DS44}[tag]
		if e.Comp&2 != 0 && on {
			return 1
		}
		return 3
	}
	high := tag >> 8
	if high >= 0x15 && high <= 0x18 {
		// the fax modulations: there in fax mode
		return 2
	}
	dp, ok := v59Pumps[high]
	switch {
	case !ok:
		return 0
	case high == 0x23:
		// V.18: there when +MV18S asks for it
		return 2
	case e.DP == dp || (dp == pump.V32bis && e.DP == pump.V32) || (dp == pump.V22bis && e.DP == pump.V22):
		return 1
	case e.Automode:
		return 2
	}
	return 3
}

// value returns the value of an object, v59Null when it does not apply
// to the last call.
//
//   - tag: the tag.
func (r *v59Report) value(tag int) string {
	st, e := &r.st, &r.env
	d := &st.line
	up := r.up()
	ec := up && st.ec()
	lapm := st.proto == link.LAPM.String()
	l, cfg := &st.linkStats, &st.linkCfg
	boolean := func(b bool) string { return map[bool]string{true: "TRUE", false: "FALSE"}[b] }
	num := func(v uint64, most uint64) string { return strconv.FormatUint(min(v, most), 10) }
	orNull := func(ok bool, f func() string) string {
		if !ok {
			return v59Null
		}
		return f()
	}
	octets := func(b []byte) string {
		s := make([]string, len(b))
		for i, v := range b {
			s[i] = fmt.Sprintf("%02X", v)
		}
		return strings.Join(s, ";")
	}
	txInfo, rxInfo, txWin, rxWin, mnpInfo, mnpK := cfg.Frames()
	pick := func(a, b int) string { return strconv.Itoa(map[bool]int{true: a, false: b}[lapm]) }

	switch tag {
	// 6.5: the identity, V.59's version (1), what the modem does
	// (Table 4: data, T.30's fax, its Annex F, V.253's voice, V.70's
	// DSVD, V.80, V.18)
	case 0x0001:
		return Author
	case 0x0002:
		return Product
	case 0x0003:
		return Version
	case 0x0004:
		return "1"
	case 0x0005:
		return v59Hex(0x01 | 0x02 | 0x08 | 0x10 | 0x20 | 0x100 | 0x200)
	// 6.6: the modes besides V.59's
	case 0x0101:
		return v59Others
	case 0x0102:
		return "MNP4;MNP5;zstd"
	// 6.7: the modulation that the call came up with
	case 0x0201:
		return orNull(up, func() string {
			if n := modInfos[st.dp].v59Name; n != "" {
				return n
			}
			if n := pump.DPName(st.dp); n != "" {
				return n
			}
			return v59Null
		})
	// 6.8.1: CM and JM as they went; Table 6: a common mode, or none
	// (the call came up without V.8)
	case 0x0702, 0x0703:
		b := map[bool][]byte{true: d.V8CM, false: d.V8JM}[tag == 0x0702]
		return orNull(st.call && len(b) > 0, func() string { return octets(b) })
	case 0x0704:
		switch {
		case !st.call:
			return v59Null
		case len(d.V8CM) > 0 && len(d.V8JM) > 0:
			return map[bool]string{true: "0", false: "1"}[up]
		case up:
			return "2"
		}
		return v59Null
	// 6.8.18
	case 0x2601:
		return orNull(up && r.highNow() == 0x26 && pump.DPName(st.dp) != "", func() string { return pump.DPName(st.dp) })
	// 6.9 (the analogue modem of V.90 and V.92 sends V.34 when its
	// direction is not PCM)
	case 0x2C01, 0x2C02:
		n := pump.DPName(st.dp)
		if !up || n == "" {
			return v59Null
		}
		if tag == 0x2C01 && (st.dp == pump.V90 || st.dp == pump.V92) && d.Have&pump.HaveLine != 0 &&
			roundInt(float64(d.SymTx)) != 8000 {
			return "V34"
		}
		return n
	case 0x2C03:
		return orNull(up, func() string { return num(uint64(d.CarrierLosses), 255) })
	case 0x2C04, 0x2C05:
		return orNull(up, func() string { return num(uint64(d.RenegsLocal+d.RenegsRemote), 255) })
	case 0x2C06, 0x2C07:
		return orNull(up, func() string { return num(uint64(d.RetrainsLocal+d.RetrainsRemote), 255) })
	case 0x2C09:
		return orNull(st.call && st.connected, func() string {
			s := int(r.seconds())
			return fmt.Sprintf("%02dH%02dM%02dS", s/3600, s/60%60, s%60)
		})
	case 0x2C0A:
		return orNull(st.call, func() string { return boolean(st.caller) })
	// 6.11: Table 16, the progress of the call; Table 17, why it ended
	case 0x2E01:
		switch {
		case !st.call:
			return "0"
		case st.connected:
			return "40"
		}
		switch st.cause {
		case CauseNoDialtone:
			return "1"
		case CauseBusy:
			return "4"
		case CauseTrainingFailed, CauseProtocolFailure:
			return map[bool]string{true: "7", false: "6"}[len(d.V8CM) > 0 || len(d.V8JM) > 0]
		case CauseNone:
			return v59Null
		}
		return "2"
	case 0x2E02:
		// (ATZ ended it: that much is kept)
		if !st.call && st.cause == CauseDteReset {
			return "90"
		}
		if !st.call || !st.ended {
			return v59Null
		}
		return st.cause.v59Terminate()
	// 6.12: Table 18, the error correction; its frames; the counts
	case 0x2F01:
		return orNull(up, func() string {
			if c, ok := map[string]string{link.LAPM.String(): "1", link.MNP.String(): "2"}[st.proto]; ok {
				return c
			}
			return "0"
		})
	case 0x2F02:
		return orNull(up && lapm, func() string { return v59Hex(r.v42Features()) })
	case 0x2F03:
		return orNull(ec, func() string { return pick(txInfo, mnpInfo) })
	case 0x2F04:
		return orNull(ec, func() string { return pick(rxInfo, mnpInfo) })
	case 0x2F05:
		return orNull(ec, func() string { return pick(txWin, mnpK) })
	case 0x2F06:
		return orNull(ec, func() string { return pick(rxWin, mnpK) })
	case 0x2F07:
		return orNull(ec, func() string { return num(uint64(l.Timeouts), 511) })
	case 0x2F08:
		return orNull(ec, func() string { return num(uint64(l.TxFrames), 65535) })
	case 0x2F09:
		return orNull(ec, func() string { return num(uint64(l.TxAgain), 65535) })
	case 0x2F0A:
		return orNull(ec, func() string { return num(uint64(l.RxFrames), 65535) })
	case 0x2F0B, 0x2F0D:
		return orNull(ec, func() string { return num(uint64(l.RxErrors), 65535) })
	case 0x2F0C:
		return orNull(ec, func() string { return num(uint64(l.Naks), 65535) })
	// the characters of the DTE in each direction over the time that
	// the call was up, in bit/s
	case 0x2F0E, 0x2F0F, 0x3106, 0x3107:
		s := r.seconds()
		if !up || (tag>>8 == 0x2F && !ec) || s <= 0 {
			return v59Null
		}
		chars := map[bool]uint32{true: l.RxChars, false: l.TxChars}[tag&1 != 0]
		return num(uint64(roundInt(float64(chars)*8/s)), 16777215)
	// Table 20: what was agreed; Tables 21 and 22: the directions of
	// each (P0: V.42bis's from the initiator, the caller; V.44's from
	// us)
	case 0x3001:
		if !up {
			return v59Null
		}
		switch st.comp {
		case "V42bis":
			return map[bool]string{true: "2", false: "1"}[e.DS44]
		case "V44":
			return map[bool]string{true: "3", false: "4"}[e.DS]
		case "NONE":
			return "0"
		}
		return "5"
	case 0x3002, 0x300B:
		if !up {
			return v59Null
		}
		v44 := tag == 0x300B
		if st.comp != map[bool]string{true: "V44", false: "V42bis"}[v44] {
			return "0"
		}
		rx, tx := cfg.Comp&1, cfg.Comp>>1&1
		if v44 || st.caller {
			return strconv.Itoa(tx | rx<<1)
		}
		return strconv.Itoa(rx | tx<<1)
	case 0x3003, 0x3004:
		return orNull(up && st.comp == "V42bis", func() string {
			return strconv.Itoa(map[bool]int{true: cfg.DictSize, false: cfg.MaxString}[tag == 0x3003])
		})
	case 0x300C, 0x300F, 0x300E, 0x3011:
		return orNull(up && st.comp == "V44", func() string {
			return strconv.Itoa(map[bool]int{true: cfg.DictSize, false: cfg.MaxString}[tag == 0x300C || tag == 0x300F])
		})
	// 6.13: &H's flow control in each direction, +ICF's framing,
	// +IPR's rate (NULL: found from the DTE), the characters lost
	case 0x3101, 0x3102:
		var s []string
		if e.Flow == 1 || e.Flow == 3 {
			s = append(s, map[bool]string{true: "133", false: "106"}[tag == 0x3101])
		}
		if e.Flow == 2 || e.Flow == 3 {
			s = append(s, "XON/XOFF")
		}
		if len(s) == 0 {
			return "None"
		}
		return strings.Join(s, ";")
	case 0x3103:
		if up && r.sync != 0 {
			return map[bool]string{true: "V.80 framed", false: "V.80 transparent"}[r.sync == 2]
		}
		if e.ICF[0] < 1 || e.ICF[0] > 6 {
			return "Auto"
		}
		f := []byte([]string{"8N2", "8?1", "8N1", "7N2", "7?1", "7N1"}[e.ICF[0]-1])
		if f[1] == '?' {
			f[1] = "OEMS"[e.ICF[1]&3]
		}
		return string(f)
	case 0x3104, 0x3105:
		return orNull(e.IPR != 0, func() string { return strconv.Itoa(e.IPR) })
	case 0x3108:
		// (the modem keeps all that the DTE sends)
		return orNull(up, func() string { return "0" })
	case 0x3109:
		return orNull(up, func() string { return num(uint64(l.RxLost), 65535) })
	// V.92's own objects: call waiting (+PCW 2 ignores it) and
	// modem-on-hold (+PMH); the pump keeps no record of quick connect
	// and of the holds
	case 0x0B20:
		return boolean(e.PCW != 2)
	case 0x0B21:
		return boolean(e.MohOff == 0)
	case 0x0B10, 0x0B11, 0x0B22, 0x0B23, 0x0B24:
		return v59Null
	}
	if tag&0xFF == 0 || tag == 0x300A {
		return strconv.Itoa(r.mode(tag))
	}
	return r.modValue(tag)
}

// modValue returns the value of an object of a modulation's high-level
// object: NULL when it is not that of the last call.
//
//   - tag: the tag.
func (r *v59Report) modValue(tag int) string {
	st := &r.st
	d := &st.line
	if tag>>8 != r.highNow() {
		return v59Null
	}
	line, pcm := d.Have&pump.HaveLine != 0, d.Have&pump.HavePCM != 0
	code := func(ok bool, v float32, table []int) string {
		if c := v59Code(v, table); ok && c >= 0 {
			return strconv.Itoa(c)
		}
		return v59Null
	}
	switch tag & 0xFF {
	case 0x45:
		if st.samples0 == 0 {
			return v59Null
		}
		return v59Level(dBm0(st.txPow0, st.samples0))
	case 0x47:
		if st.samples == 0 {
			return v59Null
		}
		return v59Level(dBm0(st.txPow, st.samples))
	case 0x48:
		return code(line, d.SymTx, v59SymbolRates)
	case 0x49:
		return code(line, d.SymRx, v59SymbolRates)
	case 0x4A:
		return code(line, d.CarrierTx, v59Carriers)
	case 0x4B:
		return code(line, d.CarrierRx, v59Carriers)
	case 0x4C:
		// (V.22bis's dataRateHistory: one rate both ways)
		return v59History(st.txHist)
	case 0x4D:
		return v59History(st.rxHist)
	case 0x4E:
		if st.samples == 0 {
			return v59Null
		}
		return v59Level(dBm0(st.rxPow, st.samples))
	case 0x4F:
		// the noise of the receiver: its level less its SNR
		if st.samples == 0 || d.Have&pump.HaveSNR == 0 {
			return v59Null
		}
		return v59Level(dBm0(st.rxPow, st.samples) - float64(d.SNR))
	case 0x51:
		if d.Have&pump.HaveNearEcho == 0 {
			return v59Null
		}
		return v59Level(float64(d.NearEcho))
	case 0x52:
		if d.Have&pump.HaveFarEcho == 0 {
			return v59Null
		}
		return v59Level(float64(d.FarEcho))
	case 0x53:
		if d.Have&pump.HaveRTD == 0 {
			return v59Null
		}
		return strconv.Itoa(d.RTD) + "ms"
	case 0x55:
		// Table 3: bit n, the frame interval n + 1 of 6 robbed
		if d.Have&pump.HaveDIL == 0 {
			return v59Null
		}
		return v59Hex(d.RobbedBits & 0x3F)
	case 0x56:
		if d.Have&pump.HaveDIL == 0 {
			return v59Null
		}
		return strconv.FormatFloat(float64(d.DigitalLoss), 'f', 1, 64) + "dB"
	}
	switch tag {
	// the codec of V.90 (TRUE A-law), V.91 and V.92 (one law on a call)
	case 0x0907, 0x0A04, 0x0A05, 0x0B07, 0x0B08:
		if !pcm {
			return v59Null
		}
		return map[bool]string{true: "TRUE", false: "FALSE"}[d.PCMALaw]
	case 0x0B48:
		return code(line, d.SymTx, v59SymbolRates)
	// V.23: duplex, and Table 13's rate in each direction
	case 0x0F01:
		return "TRUE"
	case 0x0F02, 0x0F03:
		rate := map[bool]int{true: r.tx, false: r.rx}[tag == 0x0F02]
		if c, ok := map[int]string{1200: "0", 600: "1", 75: "2"}[rate]; ok {
			return c
		}
	}
	return v59Null
}

// v59History returns a rate history as V.59 has it: the rates separated
// by ';', NULL for none.
func v59History(h []int) string {
	if len(h) == 0 {
		return v59Null
	}
	s := make([]string, len(h))
	for i, v := range h {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, ";")
}

// v42Features returns Table 19's BIT STRING of V.42's features: the
// normal procedure (bit 2), TEST frames answered (3), the FCS in use (4
// 16 bits, 5 32 bits), the detection phase (6); the fallback with no
// error control of our role (8 disconnect, 9 V.14 buffered, 10 direct).
func (r *v59Report) v42Features() int {
	cfg := &r.st.linkCfg
	f := 1<<2 | 1<<3
	f |= map[bool]int{true: 1 << 5, false: 1 << 4}[cfg.FCS32]
	if cfg.Detect {
		f |= 1 << 6
	}
	// (+ES's fallback of our role: Table 20/V.250)
	es := r.env.ES
	fb := map[bool]int{true: es[1], false: es[2]}[r.st.caller]
	drop := map[bool]bool{true: fb >= 2, false: fb >= 4}[r.st.caller]
	direct := map[bool]bool{true: fb == 1, false: fb == 0 || fb == 3}[r.st.caller]
	switch {
	case drop:
		f |= 1 << 8
	case direct:
		f |= 1 << 10
	default:
		f |= 1 << 9
	}
	return f
}

// v59Terminate returns Table 17/V.59's code for the cause of the end of
// a call.
func (c Cause) v59Terminate() string {
	switch c {
	case CauseLocalHangup, CauseAnyKey, CauseDteReset:
		return "90"
	case CauseDtrOff:
		return "32"
	case CauseRemoteCleardown:
		return "65"
	case CauseLineDropped:
		return "46"
	case CauseCarrierLost:
		return "53"
	case CauseNoDialtone:
		return "47"
	case CauseBusy:
		return "51"
	case CauseNoAnswer:
		return "44"
	case CauseTrainingFailed:
		return "54"
	case CauseProtocolFailure:
		return "80"
	}
	return "0"
}

// TMO runs +TMO (V.250 6.9) and returns its lines; false for ERROR.
// See the top of this file for the forms.
//
//   - arg: what follows +TMO, without blanks. The AT terminal gives the
//     last one again for an empty +TMO.
//   - env: the settings of the AT terminal.
func (m *Modem) TMO(arg string, env DiagEnv) ([]string, bool) {
	a := strings.ToUpper(arg)
	if a == "" {
		return nil, false
	}
	st, tx, rx := m.lastStats()
	r := &v59Report{st: st, tx: tx, rx: rx, now: m.Clock(), env: env, sync: m.SyncMode()}
	tag4 := func(t int) string { return fmt.Sprintf("%04X", t) }
	show := func(o v59Obj, names bool) string {
		n := tag4(o.tag)
		if names {
			n = o.name
		}
		return n + "{" + r.value(o.tag) + "}"
	}
	showHigh := func(high int, names bool) []string {
		var out []string
		for _, o := range v59Objs {
			if o.high == high {
				out = append(out, show(o, names))
			}
		}
		return out
	}

	// <level>[N]=?
	if lv, ok := strings.CutSuffix(a, "=?"); ok {
		return v59List(lv)
	}
	a = strings.TrimSuffix(a, "ALL")
	if a == "" {
		return nil, false
	}
	// a tag: four digits one object, two digits its high-level object
	if a[0] >= '0' && a[0] <= '9' {
		t, err := strconv.ParseUint(a, 16, 16)
		if err != nil {
			return nil, false
		}
		switch len(a) {
		case 2:
			for _, h := range v59Highs {
				if h.tag == int(t) {
					return showHigh(h.tag, false), true
				}
			}
		case 4:
			for _, o := range v59Objs {
				if o.tag == int(t) {
					return []string{show(o, false)}, true
				}
			}
		}
		return nil, false
	}
	if o, ok := r.find(a, -1); ok {
		return []string{show(o, true)}, true
	}
	// a high-level object (ALL), or one of its objects after it: the
	// longest name that fits
	best, bestN := -1, 0
	for _, h := range v59Highs {
		for _, n := range []string{h.name, h.alias} {
			if n == "" || len(n) <= bestN || !strings.HasPrefix(a, strings.ToUpper(n)) {
				continue
			}
			if rest := a[len(n):]; rest == "" {
				best, bestN = h.tag, len(n)
			} else if _, ok := r.find(rest, h.tag); ok {
				best, bestN = h.tag, len(n)
			}
		}
	}
	switch {
	case best < 0:
		return nil, false
	case bestN == len(a):
		return showHigh(best, true), true
	}
	o, _ := r.find(a[bestN:], best)
	return []string{show(o, true)}, true
}

// find returns an object by its name. With no high-level object, it is
// the last call's modulation's when there are several.
//
//   - name: the name, in upper case.
//   - high: the high-level object, -1 for any.
func (r *v59Report) find(name string, high int) (v59Obj, bool) {
	var first *v59Obj
	for i := range v59Objs {
		o := &v59Objs[i]
		if !strings.EqualFold(o.name, name) {
			continue
		}
		switch {
		case high >= 0:
			if o.high == high {
				return *o, true
			}
		case o.high == r.highNow():
			return *o, true
		case first == nil && o.high != 0x01:
			first = o
		}
	}
	if first == nil {
		return v59Obj{}, false
	}
	return *first, true
}

// v59List returns the answer of +TMO<level>[N]=?.
//
//   - lv: the level, with N for names.
func v59List(lv string) ([]string, bool) {
	lv, names := strings.CutSuffix(lv, "N")
	level := 0
	if lv != "" {
		if len(lv) > 1 || lv[0] < '0' || lv[0] > '4' {
			return nil, false
		}
		level = int(lv[0] - '0')
	}
	if level == 4 {
		if names {
			return nil, false
		}
		return []string{"+TMO: (0,1)"}, true
	}
	var list []string
	if level <= 1 {
		for _, h := range v59Highs {
			list = append(list, map[bool]string{true: h.name, false: fmt.Sprintf("%02X", h.tag)}[names])
		}
	}
	if level != 1 {
		// each object once (ModemCapability's are the modulations'
		// too); initialTxPower and txPower are the low-level ones
		for _, o := range v59Objs {
			if o.high == 0x01 && o.tag>>8 != 0x01 {
				continue
			}
			low := o.tag&0xFF == 0x45 || o.tag&0xFF == 0x47
			if (level == 2 && low) || (level == 3 && !low) {
				continue
			}
			list = append(list, map[bool]string{true: o.name, false: fmt.Sprintf("%04X", o.tag)}[names])
		}
	}
	return []string{"+TMO: (" + strings.Join(list, ",") + ")"}, true
}
