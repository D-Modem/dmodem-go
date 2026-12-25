// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

// HayesAdc is Hayes ADC (Adaptive Data Compression) in one direction (an
// encoder or a decoder), as the Hayes V-series Smartmodem 9600 (firmware
// 1.4, ROM bank 10) has it.
//
// ADC is an adaptive order-0 rank code in 4-bit units (nibbles), with a
// run-length rule:
//
//   - The model keeps a rank for each of the 256 octet values and a
//     count for each rank. A coded character moves up past the first of
//     the 16 ranks above it that has a smaller count.
//   - A rank r goes out as 1, 2 or 3 nibbles: r < t1 one nibble r;
//     t1 <= r <= t2 the octet (r + off) mod 256; r > t2 the nibble 15,
//     then the octet r. Each 128 coded characters, the coder calculates
//     t1, t2 and off again from the counts, and halves the counts.
//   - After three equal characters, the next equal ones are only
//     counted. The count goes out as one nibble (15: one more follows).
//   - Two nibbles make one octet, high nibble first. The octet FAh goes
//     out as FAh 03h. A frame ends on an octet boundary: a pad nibble 15
//     and then FAh FFh. FAh 00h or FAh 01h sets the decoder's model to
//     its initial values.
//
// The model continues from frame to frame for the whole connection. The
// comments give the firmware routine that each function copies.
type HayesAdc struct {
	// The model: count by rank, rank by character, character by rank.
	count, rank, char [256]byte
	tick              int  // characters until the next recalculation
	t1, t2, off       byte // the thresholds
	prev              byte // the last coded character
	run               int  // the run counter (-2: no run)
	half              bool // the encoder has a high nibble that waits
	hi                byte // that nibble (decoder: the partial rank)
	state             int  // decoder: 0 first nibble, 1 second, 2 escape
	esc               bool // decoder: an FAh was received
	encoder           bool // Out keeps FAh with its second octet
	out               [adcOutRoom]byte
	ohead, olen       int // the output ring
}

// The limits of the ADC output.
const (
	// AdcMaxPerChar is the most octets that one Encode can add (a count
	// nibble, an escape of 3 nibbles, FAh doubled).
	AdcMaxPerChar = 4
	// AdcMaxFlush is the most octets that FlushEncoder can add.
	AdcMaxFlush = 3
)

const (
	adcOutRoom  = 512  // the size of the output ring
	adcEsc      = 0xfa // starts a two-octet code
	adcEscData  = 0x03 // after adcEsc: the data octet FAh
	adcEscEnd   = 0xff // after adcEsc: the end of a frame
	adcTick     = 0x80 // characters between two recalculations
	adcNoRun    = -2   // the run counter with no run
	adcEscNibbl = 15   // the escape nibble, and the pad nibble
)

var _ Coder = (*HayesAdc)(nil)

// Init starts a new stream: the initial model, no nibble that waits, the
// decoder at its first nibble, and no output (7B2Ah).
func (a *HayesAdc) Init() {
	a.modelInit()
	a.half, a.hi, a.state, a.esc, a.encoder = false, 0, 0, false, false
	a.ohead, a.olen = 0, 0
}

// modelInit sets the model's initial values (7B2Ah, 7BA7h): rank r is
// character r, all counts 0, t1 4, t2 BFh, off 3Ch, and no run.
func (a *HayesAdc) modelInit() {
	for i := range a.count {
		a.count[i] = 0
		a.rank[i] = byte(i)
		a.char[i] = byte(i)
	}
	a.tick = adcTick
	a.t1, a.t2, a.off = 4, 0xbf, 0x3c
	a.prev = 0
	a.run = adcNoRun
}

// recalc finds t1, t2 and off from the counts (6EFCh). For e = 0 to 15,
// it compares count[e] with the 8-bit sum (with wrap) of the next 16
// counts from the bottom rank up. The first e with a smaller count[e]
// gives k = max(e-1, 0). No such e gives k = 15. Then t1 = k,
// t2 = 255 - 16k and off = 15k.
func (a *HayesAdc) recalc() {
	var low byte
	k := 15
	for e := 0; e < 16; e++ {
		var total byte
		for range 16 {
			low--
			total += a.count[low]
		}
		if a.count[e] < total {
			k = max(e-1, 0)
			break
		}
	}
	a.t1 = byte(k)
	a.t2 = ^byte(k << 4)
	a.off = byte(k<<4 - k)
}

// update changes the model after the character c is coded (6EF1h).
// Each 128 characters it calculates the thresholds again and halves all
// counts (6F76h). Then c's count goes up, and c moves past the first of
// the 16 ranks above it with a smaller count.
//
// Parameters:
//   - c: the coded character.
func (a *HayesAdc) update(c byte) {
	if a.tick--; a.tick == 0 {
		a.tick = adcTick
		a.recalc()
		for i := range a.count {
			a.count[i] >>= 1
		}
	}
	r := int(a.rank[c])
	a.count[r]++
	n := a.count[r]
	for j := max(r-16, 0); j < r; j++ {
		if a.count[j] >= n {
			continue
		}
		// Swap c with the character at rank j.
		cj := a.char[j]
		a.count[r], a.count[j] = a.count[j], n
		a.char[r], a.rank[cj] = cj, byte(r)
		a.char[j], a.rank[c] = c, byte(j)
		return
	}
}

// putRaw adds one octet to the output ring as it is. The octet is lost
// if the ring is full: the caller takes the output after each character.
//
// Parameters:
//   - b: the octet.
func (a *HayesAdc) putRaw(b byte) {
	if a.olen == adcOutRoom {
		return
	}
	a.out[(a.ohead+a.olen)%adcOutRoom] = b
	a.olen++
}

// putOctet adds one octet of code to the output, FAh as FAh 03h (6880h).
//
// Parameters:
//   - b: the octet.
func (a *HayesAdc) putOctet(b byte) {
	a.putRaw(b)
	if b == adcEsc {
		a.putRaw(adcEscData)
	}
}

// nibble adds one nibble of code. A high nibble waits for the low one
// (684Ch).
//
// Parameters:
//   - n: the nibble (the low 4 bits).
func (a *HayesAdc) nibble(n byte) {
	if !a.half {
		a.hi, a.half = n&0x0f, true
		return
	}
	a.putOctet(a.hi<<4 | n&0x0f)
	a.half = false
}

// code sends the rank code of c (67F0h): one nibble, an octet (6863h),
// or the nibble 15 and an octet. Then it updates the model.
//
// Parameters:
//   - c: the character.
func (a *HayesAdc) code(c byte) {
	r := a.rank[c]
	switch {
	case r < a.t1:
		a.nibble(r)
	case r <= a.t2:
		v := r + a.off
		a.nibble(v >> 4)
		a.nibble(v)
	default:
		a.nibble(adcEscNibbl)
		a.nibble(r >> 4)
		a.nibble(r)
	}
	a.update(c)
}

// Encode takes one character from the DTE (67C8h). The coder codes the
// first three equal characters and only counts the next ones. A count of
// 15 goes out at once and the count starts again. A different character
// sends the count first.
//
// Parameters:
//   - ch: the character.
//
// Returns 0.
func (a *HayesAdc) Encode(ch byte) int {
	a.encoder = true
	if ch == a.prev {
		a.run++
		switch {
		case a.run <= 0:
			a.code(ch)
		case a.run == 15:
			a.nibble(adcEscNibbl)
			a.run = 0
		}
		return 0
	}
	if a.run >= 0 {
		a.nibble(byte(a.run))
	}
	a.run = adcNoRun
	a.prev = ch
	a.code(ch)
	return 0
}

// FlushEncoder ends a frame on an octet boundary (6818h). A nibble that
// waits goes out with the count, or else with a pad nibble 15 and
// FAh FFh. A count alone goes out with the pad nibble and FAh FFh.
// Nothing goes out if nothing waits.
//
// Returns 0.
func (a *HayesAdc) FlushEncoder() int {
	a.encoder = true
	switch {
	case a.half:
		a.half = false
		if a.run >= 0 {
			a.putOctet(a.hi<<4 | byte(a.run))
			a.run = adcNoRun
			return 0
		}
		a.putEnd(a.hi)
	case a.run >= 0:
		a.putEnd(byte(a.run))
		a.run = adcNoRun
	}
	return 0
}

// putEnd adds the last octet of a frame (the nibble n and the pad
// nibble) and then FAh FFh.
//
// Parameters:
//   - n: the high nibble of the last octet.
func (a *HayesAdc) putEnd(n byte) {
	a.putRaw(n<<4 | adcEscNibbl)
	a.putRaw(adcEsc)
	a.putRaw(adcEscEnd)
}

// outChar sends one decoded character to the output and updates the
// model (6B19h).
//
// Parameters:
//   - c: the character.
func (a *HayesAdc) outChar(c byte) {
	if c == a.prev {
		a.run++
	} else {
		a.prev, a.run = c, adcNoRun
	}
	a.putRaw(c)
	a.update(c)
}

// decNibble takes one nibble of code (6AA2h): a count after three equal
// characters, or else the first, second or third nibble of a rank.
//
// Parameters:
//   - n: the nibble.
func (a *HayesAdc) decNibble(n byte) {
	if a.state == 0 && a.run >= 0 {
		a.run = adcNoRun
		if n == adcEscNibbl {
			a.run = 0
		}
		for range n {
			a.putRaw(a.prev)
		}
		return
	}
	switch a.state {
	case 0:
		if n < a.t1 {
			a.outChar(a.char[n])
			return
		}
		a.hi, a.state = n<<4, 1
	case 1:
		if v := (a.hi | n) - a.off; v <= a.t2 {
			a.state = 0
			a.outChar(a.char[v])
			return
		}
		a.hi, a.state = n<<4, 2
	default:
		a.state = 0
		a.outChar(a.char[a.hi|n])
	}
}

// Decode takes one octet of a received frame (6B39h, the rules for FAh
// at 6B8Dh). FAh 03h is the octet FAh. FAh FFh drops a code that is not
// complete. FAh 00h or 01h sets the model to its initial values (7B13h).
// The decoder ignores another octet after FAh.
//
// Parameters:
//   - ch: the octet.
//
// Returns 0.
func (a *HayesAdc) Decode(ch byte) int {
	switch {
	case a.esc:
		a.esc = false
		switch {
		case ch == adcEscData:
			ch = adcEsc
		case ch == adcEscEnd:
			a.state = 0
			if a.run >= 1 {
				a.run = adcNoRun
			}
			return 0
		case ch < 0x02:
			a.modelInit()
			a.state = 0
			return 0
		default:
			return 0
		}
	case ch == adcEsc:
		a.esc = true
		return 0
	}
	a.decNibble(ch >> 4)
	a.decNibble(ch & 0x0f)
	return 0
}

// FlushDecoder ends a received frame. An FAh at the end of a frame has
// no second octet: each frame starts without one.
//
// Returns 0.
func (a *HayesAdc) FlushDecoder() int {
	a.esc = false
	return 0
}

// Out moves up to len(buf) octets of the output into buf. The encoder
// gives an FAh only with the octet after it, so that a frame never ends
// between the two.
//
// Parameters:
//   - buf: the destination.
//
// Returns the number of octets.
func (a *HayesAdc) Out(buf []byte) int {
	k := min(len(buf), a.olen)
	if a.encoder && k > 0 && k < a.olen &&
		a.out[(a.ohead+k-1)%adcOutRoom] == adcEsc {
		k--
	}
	for i := range k {
		buf[i] = a.out[(a.ohead+i)%adcOutRoom]
	}
	a.ohead = (a.ohead + k) % adcOutRoom
	a.olen -= k
	return k
}

// Pending returns the number of octets in the output that Out did not
// give yet.
func (a *HayesAdc) Pending() int { return a.olen }
