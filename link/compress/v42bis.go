// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package compress has the data compression of the link layer: V.42bis.
//
// It is the Go form of link/v42bis.cpp of the C++ modem. The two give
// the same octets for the same input.
package compress

// The limits of V.42bis.
const (
	V42bisMaxCodewords = 2048 // N2 that the modem offers
	V42bisMaxString    = 34   // N7 that the modem offers
	V42bisStringRoom   = 250  // the largest N7 (6.4) that the coder holds
	V42bisMinCodewords = 512  // the minimum and default of P1 (5.1)
	V42bisMinString    = 6    // the minimum and default of P2 (5.1)
)

// The control codewords (compressed mode) and the command codes (after
// the escape character, transparent mode) of Table 2.
const (
	cwETM    = 0
	cwFLUSH  = 1
	cwSTEPUP = 2
	cmdECM   = 0
	cmdEID   = 1
	cmdRESET = 2
)

const (
	n6         = 3        // control codewords: a root is n6 + ordinal
	n5         = n6 + 256 // the first codeword of a longer string
	escapeStep = 51       // the step of the escape character (9.2 b)
	// The compressibility estimate: bits for the last window characters
	// as codewords, starting at what they cost as characters. Compressed
	// mode below toCompressed, transparent mode above toTransparent.
	window        = 256
	estStart      = window * 8
	toCompressed  = estStart - 11
	toTransparent = estStart
	outRoom       = 1024 // the size of the output queue
)

// node is one entry of the dictionary: the last character of its
// string, its parent (the string one character shorter), its first
// dependant and its next sibling.
type node struct {
	ch                  byte
	parent, child, next uint16
}

// V42bis is one direction of V.42bis: an encoder or a decoder. Each has
// its own dictionary.
//
// The encoder matches strings the same way in both modes. In
// transparent mode each character goes out when it joins a string; in
// compressed mode a string goes out as its codeword when it ends. It
// changes modes on an estimate of what the last 256 characters cost as
// codewords, and never sends RESET.
//
// The decoder repeats the string matching of the encoder in transparent
// mode, so that both dictionaries stay the same, and gives each
// character as soon as it knows it.
type V42bis struct {
	compressed  bool // the mode: compressed, else transparent
	escape      bool // decoder: after the escape character
	updateAt    uint16
	nextFree    uint16
	lastMatched uint16
	lastAdded   uint16
	cwSize      uint
	threshold   uint16
	escapeChar  byte
	maxString   int
	dictSize    int
	dict        []node
	bitLen      uint
	bitData     uint32
	flushedLen  int
	strLen      int
	str         [V42bisStringRoom]byte
	cmpLast     uint16 // the estimate of the encoder
	cmpBits     uint32
	rawBits     uint32
	out         [outRoom]byte // the output queue, a ring
	olen, ohead int
}

// estimate returns the estimate after one codeword of size bits stood
// for n more characters: it loses n/window of itself and gains the
// codeword.
func estimate(est uint16, n int, size uint) uint16 {
	return uint16(int(est) + int(size) - int(est)*n/window)
}

// Init makes the dictionary and starts the coder in the initial state,
// with no statistics and no output.
//
//   - dictSize: N2, the number of codewords.
//   - maxString: N7, the longest string.
//
// It returns false if a value is out of range.
func (v *V42bis) Init(dictSize, maxString int) bool {
	v.Exit()
	if dictSize < V42bisMinCodewords || dictSize > 65535 ||
		maxString < V42bisMinString || maxString > V42bisStringRoom {
		return false
	}
	v.dict = make([]node, dictSize)
	v.dictSize = dictSize
	v.maxString = maxString
	v.dictInit()
	v.rawBits, v.cmpBits = 0, 0
	v.olen, v.ohead = 0, 0
	return true
}

// Config sets the parameters that XID agreed (5.1), before any data.
// The values can only be smaller than those of Init. It returns false,
// and changes nothing, if a value is out of range.
func (v *V42bis) Config(dictSize, maxString int) bool {
	if dictSize < V42bisMinCodewords || dictSize > v.dictSize ||
		maxString < V42bisMinString || maxString > V42bisStringRoom {
		return false
	}
	v.dictSize = dictSize
	v.maxString = maxString
	return true
}

// CInit is C-INIT in the call (5.2: a re-establishment, a destructive
// break): the initial state with the agreed parameters, and the output
// not taken yet discarded.
func (v *V42bis) CInit() {
	if !v.Ready() {
		return
	}
	v.dictInit()
	v.olen, v.ohead = 0, 0
}

// Exit frees the dictionary and discards the output.
func (v *V42bis) Exit() {
	v.dict = nil
	v.dictSize = 0
	v.olen, v.ohead = 0, 0
}

// Ready tells that Init was done.
func (v *V42bis) Ready() bool { return v.dict != nil }

// RawBits and CmpBits are the statistics of the encoder: the bits
// before and after the compression.
func (v *V42bis) RawBits() uint32 { return v.rawBits }

// CmpBits: see RawBits.
func (v *V42bis) CmpBits() uint32 { return v.cmpBits }

// dictInit sets the initial state of 6.2 and 7.2, the same for the
// encoder and the decoder: each tree has its root only, C1 = N5, C2 = 9,
// C3 = 512, transparent mode, escape character 0, no string, no
// update, the estimate at its start. The statistics and the output stay.
func (v *V42bis) dictInit() {
	for i := range v.dict[:v.dictSize] {
		var ch byte
		if i >= n6 && i < n5 {
			ch = byte(i - n6)
		}
		v.dict[i] = node{ch: ch}
	}
	v.nextFree = n5
	v.cwSize = 9
	// C3 - 1, the largest codeword of C2 bits: C3 does not fit 16 bits
	// when C2 is 16.
	v.threshold = 1<<9 - 1
	v.compressed = false
	v.escape = false
	v.escapeChar = 0
	v.updateAt, v.lastMatched, v.lastAdded = 0, 0, 0
	v.strLen, v.flushedLen = 0, 0
	v.bitLen, v.bitData = 0, 0
	v.cmpLast = estStart
}

// matchChar returns the codeword of the string at + ch, 0 if the
// dictionary does not have it. At 0 is the empty string, whose
// extensions are the roots.
func (v *V42bis) matchChar(at uint16, ch byte) uint16 {
	if at == 0 {
		return n6 + uint16(ch)
	}
	for c := v.dict[at].child; c != 0; c = v.dict[c].next {
		if v.dict[c].ch == ch {
			return c
		}
	}
	return 0
}

// addChar adds the string at + ch to the dictionary (6.4) at codeword
// C1, unless it is there. It becomes the excluded entry. Then node
// recovery (6.5) moves C1, wrapping from N2 to N5, to the next entry
// that is empty or a leaf, and detaches a leaf there from its parent.
// It returns the codeword of the new entry, 0 if none.
func (v *V42bis) addChar(at uint16, ch byte) uint16 {
	if v.matchChar(at, ch) != 0 {
		return 0
	}
	cw := v.nextFree
	v.dict[cw] = node{ch: ch, parent: at, next: v.dict[at].child}
	v.dict[at].child = cw
	v.lastAdded = cw

	for {
		v.nextFree++
		if int(v.nextFree) >= v.dictSize {
			v.nextFree = n5
		}
		if v.dict[v.nextFree].child == 0 {
			break
		}
	}
	r := &v.dict[v.nextFree]
	if r.parent != 0 {
		link := &v.dict[r.parent].child
		for *link != v.nextFree {
			link = &v.dict[*link].next
		}
		*link = r.next
		r.parent, r.next = 0, 0
	}
	return cw
}

// recvData does the string matching (6.3) of the data character ch,
// the same for the encoder and for the decoder in transparent mode (8).
// First the update pending from the last string is made with ch (6.4,
// 7.6); then ch extends the current string if the dictionary has that
// string and it is not the excluded entry.
//
// It returns 1 if ch joined the string; 2 if it joined and the string
// has N7 characters now (it ends with no update, 6.4 a); 0 if the
// string ends before ch. After 0 the caller ends the string and matches
// ch again.
func (v *V42bis) recvData(ch byte) int {
	if v.updateAt != 0 {
		v.addChar(v.updateAt, ch)
		v.updateAt = 0
	}
	at := v.matchChar(v.lastMatched, ch)
	if at == 0 {
		v.updateAt = v.lastMatched
		return 0
	}
	if at == v.lastAdded {
		v.lastAdded = 0
		return 0
	}
	v.lastMatched = at
	v.strLen++
	if v.strLen >= v.maxString {
		return 2
	}
	return 1
}

// Encode takes one character from the DTE (7.3). It returns the number
// of octets that it put in the output.
func (v *V42bis) Encode(ch byte) int {
	before := v.olen
	var r int
	for r = v.recvData(ch); r == 0; r = v.recvData(ch) {
		v.sendString()
		v.testMode()
	}
	// The escape character procedure (9.2) as ch joins its string; in
	// transparent mode ch goes out now.
	if !v.compressed {
		v.sendData(ch)
		if ch == v.escapeChar {
			v.sendData(cmdEID)
		}
	}
	if ch == v.escapeChar {
		v.escapeChar += escapeStep
	}
	if r == 2 {
		v.sendString()
	}
	v.testMode()
	return v.olen - before
}

// sendString passes on the current string (7.5) and ends it: in
// compressed mode as its codeword; in transparent mode its characters
// are out already. Its characters not counted yet count as one codeword
// of the current size in the estimate and the statistics.
func (v *V42bis) sendString() {
	if n := v.strLen - v.flushedLen; n > 0 {
		size := v.cwSize
		if v.compressed {
			v.sendCW(v.lastMatched)
		}
		v.cmpLast = estimate(v.cmpLast, n, size)
		v.rawBits += uint32(8 * n)
		v.cmpBits += uint32(size)
	}
	v.lastMatched = 0
	v.strLen, v.flushedLen = 0, 0
}

// testMode is the compressibility test (7.8): to compressed mode when
// the estimate is below toCompressed, to transparent mode when it is
// above toTransparent. A change ends the current string in the mode
// that it leaves; the string becomes the pending update (7.8.1 a,
// 7.8.2 b).
func (v *V42bis) testMode() {
	if !v.compressed && v.cmpLast >= toCompressed ||
		v.compressed && v.cmpLast <= toTransparent {
		return
	}
	if v.lastMatched != 0 {
		v.updateAt = v.lastMatched
	}
	v.sendString()
	if !v.compressed {
		// The escape character, then ECM; the first codeword starts
		// at bit 1 of the next octet (7.8.1, 7.5).
		v.sendData(v.escapeChar)
		v.sendData(cmdECM)
		v.compressed = true
	} else {
		// ETM and zeros to the octet boundary (7.8.2, 7.5).
		v.sendCW(cwETM)
		v.alignBits()
		v.lastAdded = 0
		v.compressed = false
	}
}

// sendCW sends the codeword cw in C2 bits (7.4), after the STEPUPs that
// it needs.
func (v *V42bis) sendCW(cw uint16) {
	for cw > v.threshold {
		v.bitData |= cwSTEPUP << v.bitLen
		v.bitLen += v.cwSize
		v.cwSize++
		v.threshold = v.threshold<<1 | 1
		v.sendBits()
	}
	v.bitData |= uint32(cw) << v.bitLen
	v.bitLen += v.cwSize
	v.sendBits()
}

// alignBits adds zeros up to the octet boundary (after FLUSH and ETM,
// 7.5) and sends the last octet.
func (v *V42bis) alignBits() {
	v.bitLen = (v.bitLen + 7) &^ 7
	v.sendBits()
}

// sendBits sends the whole octets of the bit reservoir, bit 1 first
// (Figure 3).
func (v *V42bis) sendBits() {
	for v.bitLen >= 8 {
		v.sendData(byte(v.bitData))
		v.bitData >>= 8
		v.bitLen -= 8
	}
}

// FlushEncoder is C-FLUSH (7.9, 5.7): the DTE has no more data now. In
// compressed mode the partial string goes as its codeword, then FLUSH
// and zeros to the octet boundary. It returns the number of octets that
// it put in the output.
func (v *V42bis) FlushEncoder() int {
	before := v.olen
	if !v.compressed {
		// The characters are out already: they count as a string, but
		// the string matching goes on.
		if n := v.strLen - v.flushedLen; n > 0 {
			v.cmpLast = estimate(v.cmpLast, n, v.cwSize)
			v.rawBits += uint32(8 * n)
			v.cmpBits += uint32(v.cwSize)
			v.flushedLen = v.strLen
		}
		return 0
	}
	sent := v.lastMatched != 0
	if sent {
		v.updateAt = v.lastMatched
		v.sendString()
	}
	if sent || v.bitLen != 0 {
		v.sendCW(cwFLUSH)
		v.alignBits()
	}
	return v.olen - before
}

// Decode takes one octet of a received frame (8). The characters that
// it gives go to the output. It returns their number, or -1 on C-ERROR
// (5.8).
func (v *V42bis) Decode(ch byte) int {
	if v.compressed {
		return v.decodeCompressed(ch)
	}
	// Transparent mode: a command code after the escape character.
	if v.escape {
		v.escape = false
		switch ch {
		case cmdECM:
			// Compressed mode from the next octet; the current string
			// is the update pending for the first codeword (7.8.1 a).
			if v.lastMatched != 0 {
				v.updateAt = v.lastMatched
			}
			v.lastMatched = 0
			v.strLen = 0
			v.compressed = true
			return 0
		case cmdEID:
			ch = v.escapeChar
			v.escapeChar += escapeStep
		case cmdRESET:
			v.dictInit()
			return 0
		default:
			return -1 // reserved (5.8 d)
		}
	} else if ch == v.escapeChar {
		v.escape = true
		return 0
	}
	// A data character: matched as the encoder did, then out.
	for {
		r := v.recvData(ch)
		if r != 1 {
			v.lastMatched = 0
			v.strLen = 0
		}
		if r != 0 {
			break
		}
	}
	v.sendData(ch)
	return 1
}

// decodeCompressed is Decode in compressed mode. A codeword has 9 bits
// or more, so no more than one ends in one octet.
func (v *V42bis) decodeCompressed(ch byte) int {
	v.bitData |= uint32(ch) << v.bitLen
	v.bitLen += 8
	if v.bitLen < v.cwSize {
		return 0
	}
	cw := uint16(v.bitData) & v.threshold
	v.bitData >>= v.cwSize
	v.bitLen -= v.cwSize
	switch cw {
	case cwETM:
		// Transparent mode from the next octet; an update pending
		// from the last codeword waits for the first character
		// (7.8.2 b).
		v.compressed = false
		v.lastMatched = 0
		v.strLen = 0
		v.lastAdded = 0
		v.bitData, v.bitLen = 0, 0
		return 0
	case cwFLUSH:
		// The rest of the octet is padding (7.5, 7.9 c).
		v.bitData, v.bitLen = 0, 0
		return 0
	case cwSTEPUP:
		// No further than N1 (5.8 a).
		if int(v.threshold) >= v.dictSize-1 {
			return -1
		}
		v.cwSize++
		v.threshold = v.threshold<<1 | 1
		return 0
	}
	// A string: not past the dictionary, nor an empty entry (5.8 b, c).
	if int(cw) >= v.dictSize || cw >= n5 && v.dict[cw].parent == 0 {
		return -1
	}
	// Spelled from the leaf up into the end of str.
	pos := V42bisStringRoom
	for at := cw; ; at = v.dict[at].parent {
		pos--
		v.str[pos] = v.dict[at].ch
		if at < n5 {
			break
		}
	}
	// The last string and the first character of this one (8, 6.4);
	// C-ERROR if node recovery took this entry.
	if v.updateAt != 0 {
		v.addChar(v.updateAt, v.str[pos])
		v.updateAt = 0
		if cw >= n5 && v.dict[cw].parent == 0 {
			return -1
		}
	}
	n := V42bisStringRoom - pos
	if n < v.maxString {
		v.updateAt = cw
	}
	// Out; the escape character cycles on its own (9.2 b).
	for ; pos < V42bisStringRoom; pos++ {
		c := v.str[pos]
		v.sendData(c)
		if c == v.escapeChar {
			v.escapeChar += escapeStep
		}
	}
	return n
}

// FlushDecoder is the end of a received frame. The decoder holds no
// characters back, so it does nothing; it returns 0.
func (v *V42bis) FlushDecoder() int { return 0 }

// sendData puts one octet (encoder) or character (decoder) at the end
// of the output queue. It drops it if the queue is full; the callers
// take the output before each Encode and Decode, which queue much less.
func (v *V42bis) sendData(c byte) {
	if v.olen >= outRoom {
		return
	}
	v.out[(v.ohead+v.olen)%outRoom] = c
	v.olen++
}

// Out takes up to len(buf) octets from the front of the output queue
// into buf. It returns their number.
func (v *V42bis) Out(buf []byte) int {
	n := min(len(buf), v.olen)
	for i := range n {
		buf[i] = v.out[v.ohead]
		v.ohead = (v.ohead + 1) % outRoom
	}
	v.olen -= n
	return n
}

// HasOut tells that output waits.
func (v *V42bis) HasOut() bool { return v.olen > 0 }
