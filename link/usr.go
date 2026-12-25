// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import "strings"

// This file has the side of the host of the remote feature upgrade of
// the USRobotics Courier (+X2UP). Once LAPM is up, the host asks for the
// serial number and the six feature records of the Courier in UI
// commands of type 0x0a. In UsrChange it also sets and clears bits of
// record 2 (the protocols, as ATC8 shows them), then reads the records
// again to see whether the Courier kept the change. The end goes to the
// owner (UsrOwner). The timers count the bits that we send.

// The constants of the exchange.
const (
	UsrUIType     = 0x0a // the first octet of the information field
	UsrRecords    = 6    // the feature records
	UsrRecFeature = 2    // the record of the protocols (ATC8)
	UsrBitTerbo   = 3    // the bit of V.32terbo (the value 4)
	UsrBitVFC     = 4    // the bit of V.FC and V.34 (8)
	UsrBitX2      = 5    // the bit of x2, and V.90 in the later builds (16)
	// UsrSwitched are the features that the host can switch: Terbo,
	// V.FC and x2.
	UsrSwitched = 1<<(UsrBitTerbo-1) | 1<<(UsrBitVFC-1) | 1<<(UsrBitX2-1)
	// UsrSerialMax is the longest serial number that we keep.
	UsrSerialMax = 24
)

// usrMsg is the second octet of the information field.
type usrMsg byte

const (
	usrMsgRecords    usrMsg = 0
	usrMsgAskRecords usrMsg = 1
	usrMsgSetBit     usrMsg = 2
	usrMsgAskSerial  usrMsg = 3
	usrMsgSerial     usrMsg = 4
	usrMsgClearBit   usrMsg = 5
)

// usrSelector returns the selector octet of a set or a clear: the
// record in the high nibble, the bit (1 to 8) in the low nibble.
//
//   - record: the record, 1 to 6.
//   - bit: the bit, 1 to 8.
func usrSelector(record, bit int) byte { return byte(record&0x0f)<<4 | byte(bit&0x0f) }

// UsrMode is what the host does in the exchange.
type UsrMode int

const (
	UsrOff    UsrMode = 0 // no exchange
	UsrQuery  UsrMode = 1 // read the serial number and the records
	UsrChange UsrMode = 2 // also enable and disable features
)

// UsrResult is the end of the exchange.
type UsrResult int

const (
	UsrNoReply  UsrResult = iota // the remote did not answer (not a Courier)
	UsrQueried                   // the records were read (UsrQuery)
	UsrAlready                   // the features were as asked already
	UsrEnabled                   // features were enabled, as asked
	UsrDisabled                  // features were disabled, as asked
	UsrChanged                   // features were enabled and others disabled
	UsrRefused                   // the changes were sent, the records did not take them (S30)
)

// usrResultNames are the names of the results, as the DTE sees them.
var usrResultNames = [...]string{"NO REPLY", "QUERIED", "ALREADY", "ENABLED", "DISABLED", "CHANGED", "REFUSED"}

// String returns the name of the result as the DTE sees it.
func (r UsrResult) String() string {
	if r >= 0 && int(r) < len(usrResultNames) {
		return usrResultNames[r]
	}
	return "?"
}

// UsrReport is the end of the exchange.
type UsrReport struct {
	Result UsrResult
	// Serial is the serial number: the printable octets as they came.
	Serial string
	// Before and After are the records of the first answer and of the
	// last one (index 0 is record 1). They are valid when HasRecords.
	HasRecords    bool
	Before, After [UsrRecords]byte
}

// Line returns the line of the report to the DTE:
// +X2UP: <result>,"<serial>",<features before>,<after>. The features are
// record 2, as ATC8 and ATY14 show it, in decimal.
func (r UsrReport) Line() string {
	var b strings.Builder
	b.WriteString("+X2UP: " + r.Result.String() + `,"` + r.Serial + `"`)
	if r.HasRecords {
		b.WriteString("," + dec3(r.Before[UsrRecFeature-1]) + "," + dec3(r.After[UsrRecFeature-1]))
	}
	return b.String()
}

// dec3 returns v in decimal with three digits at least.
func dec3(v byte) string {
	return string([]byte{'0' + v/100, '0' + v/10%10, '0' + v%10})
}

// UsrOwner is an Owner that takes the end of the exchange. The report
// of an Owner without it is dropped.
type UsrOwner interface {
	// UsrFeature takes the end of the exchange.
	UsrFeature(r UsrReport)
}

// usrStep is the step of the exchange.
type usrStep int

const (
	usrIdle usrStep = iota
	usrWait
	usrSerial
	usrRecords
	usrSet
	usrCheck
)

// The times of the exchange, in milliseconds, and the asks before no
// reply.
const (
	usrStartMs = 1000 // from LAPM up to the first ask
	usrReplyMs = 3000 // for an answer
	usrSetMs   = 1500 // from the set to the check
	usrTries   = 3
	usrNoRate  = 28800 // the rate of the timers when the pump's is not known
)

// usrFeature is the side of the host of the exchange.
type usrFeature struct {
	link    *Link
	mode    UsrMode
	step    usrStep
	timer   int // bits to go (0: none)
	tries   int
	enable  byte // the features to enable
	disable byte // and to disable
	want    byte // record 2 as it is to be, in UsrSwitched
	done    bool // once in a call
	rep     UsrReport
}

// init sets the exchange for a call.
//
//   - l: the link.
//   - mode: what the host does.
//   - enable, disable: in UsrChange, the features (values of record 2)
//     to enable and to disable, each within UsrSwitched. A feature in
//     both is enabled.
func (u *usrFeature) init(l *Link, mode UsrMode, enable, disable byte) {
	*u = usrFeature{link: l, mode: mode}
	u.enable = enable & UsrSwitched
	u.disable = disable & UsrSwitched &^ u.enable
}

// running tells that the exchange goes on.
func (u *usrFeature) running() bool { return u.step != usrIdle }

// start begins the exchange once LAPM is up. It does nothing in UsrOff,
// or when the exchange was done already in this call.
func (u *usrFeature) start() {
	if u.mode == UsrOff || u.step != usrIdle || u.done {
		return
	}
	u.rep = UsrReport{}
	u.step = usrWait
	u.timer = u.msBits(usrStartMs)
	u.link.logf("x2up: LAPM is up, the host begins.")
}

// msBits returns the bits that we send in ms milliseconds.
func (u *usrFeature) msBits(ms int) int {
	rate := u.link.owner.TxRate()
	if rate <= 0 {
		rate = usrNoRate
	}
	return rate * ms / 1000
}

// send queues the message m in a UI command.
//
//   - m: the message.
//   - sel: the selector octet, or -1 for none.
func (u *usrFeature) send(m usrMsg, sel int) {
	info := []byte{UsrUIType, byte(m)}
	if sel >= 0 && sel <= 0xff {
		info = append(info, byte(sel))
		u.link.logf("x2up: sent message %d, selector %02x.", m, sel)
	} else {
		u.link.logf("x2up: sent message %d.", m)
	}
	u.link.lapm.txUI(info)
}

// ask sends the message m and starts the timer for its answer.
func (u *usrFeature) ask(m usrMsg) {
	u.send(m, -1)
	u.timer = u.msBits(usrReplyMs)
}

// askFirst goes to the step s and sends its first ask m.
func (u *usrFeature) askFirst(s usrStep, m usrMsg) {
	u.step, u.tries = s, 1
	u.ask(m)
}

// clock counts the bits that went out.
func (u *usrFeature) clock(bits int) {
	if u.timer == 0 {
		return
	}
	if u.timer -= bits; u.timer > 0 {
		return
	}
	u.timer = 0
	u.next()
}

// retry asks m again while tries are left and tells whether it did.
func (u *usrFeature) retry(m usrMsg) bool {
	if u.tries >= usrTries {
		return false
	}
	u.tries++
	u.ask(m)
	return true
}

// next does the next action of the step when the timer ran out.
func (u *usrFeature) next() {
	switch u.step {
	case usrWait:
		u.askFirst(usrSerial, usrMsgAskSerial)
	case usrSerial:
		// no serial number: the records all the same
		if !u.retry(usrMsgAskSerial) {
			u.askFirst(usrRecords, usrMsgAskRecords)
		}
	case usrRecords:
		if !u.retry(usrMsgAskRecords) {
			u.finish(UsrNoReply)
		}
	case usrSet:
		u.askFirst(usrCheck, usrMsgAskRecords)
	case usrCheck:
		if !u.retry(usrMsgAskRecords) {
			u.finish(UsrRefused)
		}
	}
}

// rx takes the information field of a UI frame.
func (u *usrFeature) rx(info []byte) {
	n := len(info)
	if n < 2 || info[0] != UsrUIType {
		u.link.logf("x2up: UI frame of %d octets passed over.", n)
		return
	}
	m := usrMsg(info[1])
	if m == usrMsgSerial && n >= 3 {
		u.rxSerial(info[3:min(n, 3+int(info[2]))])
		return
	}
	if m != usrMsgRecords || n < 2+UsrRecords {
		u.link.logf("x2up: message %d (%d octets) passed over.", info[1], n)
		return
	}
	// records 6 down to 1
	var recs [UsrRecords]byte
	for i := range recs {
		recs[i] = info[2+UsrRecords-1-i]
	}
	u.link.logf("x2up: records %03d,%03d,%03d,%03d,%03d,%03d.", recs[0], recs[1], recs[2], recs[3], recs[4], recs[5])
	u.rep.After = recs
	switch u.step {
	case usrRecords:
		u.rxFirstRecords(recs)
	case usrCheck:
		u.rxCheck(recs)
	}
}

// rxSerial takes the serial number: the printable octets, '?' for the
// others.
func (u *usrFeature) rxSerial(sn []byte) {
	b := make([]byte, 0, min(len(sn), UsrSerialMax))
	for _, c := range sn[:min(len(sn), UsrSerialMax)] {
		if c < 0x20 || c >= 0x7f {
			c = '?'
		}
		b = append(b, c)
	}
	u.rep.Serial = string(b)
	u.link.logf("x2up: serial number %s.", u.rep.Serial)
	if u.step == usrSerial {
		u.askFirst(usrRecords, usrMsgAskRecords)
	}
}

// rxFirstRecords takes the first answer of records: the end in
// UsrQuery or when nothing is to change, else the sets and clears.
func (u *usrFeature) rxFirstRecords(recs [UsrRecords]byte) {
	u.rep.Before, u.rep.HasRecords = recs, true
	have := recs[UsrRecFeature-1]
	on, off := u.enable&^have, u.disable&have
	u.want = (have | u.enable) &^ u.disable
	switch {
	case u.mode == UsrQuery:
		u.finish(UsrQueried)
	case on == 0 && off == 0:
		u.finish(UsrAlready)
	default:
		u.sendBits(on, usrMsgSetBit)
		u.sendBits(off, usrMsgClearBit)
		u.step = usrSet
		u.timer = u.msBits(usrSetMs)
	}
}

// sendBits sends the message m (a set or a clear) for each bit of v in
// record 2.
func (u *usrFeature) sendBits(v byte, m usrMsg) {
	for b := 1; b <= 8; b++ {
		if v&(1<<(b-1)) != 0 {
			u.send(m, int(usrSelector(UsrRecFeature, b)))
		}
	}
}

// rxCheck takes the records after the change: whether the Courier kept
// it.
func (u *usrFeature) rxCheck(recs [UsrRecords]byte) {
	sw := u.enable | u.disable
	have := u.rep.Before[UsrRecFeature-1]
	on, off := u.enable&^have != 0, u.disable&have != 0
	switch {
	case recs[UsrRecFeature-1]&sw != u.want&sw:
		u.finish(UsrRefused)
	case on && off:
		u.finish(UsrChanged)
	case on:
		u.finish(UsrEnabled)
	default:
		u.finish(UsrDisabled)
	}
}

// finish ends the exchange and gives the report to the owner.
func (u *usrFeature) finish(r UsrResult) {
	u.step, u.timer, u.done = usrIdle, 0, true
	u.rep.Result = r
	u.link.logf("x2up: %s.", r)
	if o, ok := u.link.owner.(UsrOwner); ok {
		o.UsrFeature(u.rep)
	}
}
