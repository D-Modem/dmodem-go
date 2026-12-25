// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// HdlcBitEnd is the bit that HdlcTx gives after its closing flags.
const HdlcBitEnd = -1

// HdlcTx sends HDLC frames on a transmitter's bit source (a fax
// modem's, V.8bis's): flags,
// the frames that Next gives with their FCS and the stuffed zeros, a
// flag between them, then closing flags. It is a port of HdlcTx of
// dsp/fax_hdlc.h.
type HdlcTx struct {
	// Next puts the next frame in buf (len(buf) octets at most) and
	// returns its length: 0 when there is none yet (a flag goes out and
	// it is asked again after it), -1 when there are no more.
	Next func(buf []byte) int

	buf                []byte // the frame and its FCS
	len, pos, bit      int    // going out: octet, bit
	ones               int    // ones in a row in it
	flagBit            int    // of the flag going out
	flags              int    // flag bits since a frame
	minFlags, closeLen int    // before a frame, at the end
	closing            bool
}

// Start begins a transmission.
//
//   - max: the longest frame, without the FCS.
//   - lead: the flag bits before the first frame (whole flags, so up to
//     7 more).
//   - close: the flag bits after the last frame.
func (h *HdlcTx) Start(max, lead, close int) {
	if cap(h.buf) < max+2 {
		h.buf = make([]byte, max+2)
	}
	h.buf = h.buf[:max+2]
	h.len, h.pos, h.bit, h.ones = 0, 0, 0, 0
	h.flagBit, h.flags = 0, 0
	h.minFlags, h.closeLen = lead, close
	h.closing = false
}

// Closing tells that Close was called (or Next had no more frames).
func (h *HdlcTx) Closing() bool { return h.closing }

// Close ends the frames: the closing flags follow, counted from the end
// of the frame that goes out.
func (h *HdlcTx) Close() { h.closing = true }

// Bit returns the next bit to send, HdlcBitEnd after the closing flags.
func (h *HdlcTx) Bit() int {
	// a stuffed zero, also after the last bit of the FCS
	if h.ones == 5 {
		h.ones = 0
		return 0
	}
	if h.pos < h.len {
		bit := int(h.buf[h.pos]>>h.bit) & 1
		if h.bit++; h.bit == 8 {
			h.bit = 0
			if h.pos++; h.pos == h.len {
				// one flag at least to the next frame
				h.flags, h.flagBit, h.minFlags = 0, 0, 8
			}
		}
		if bit != 0 {
			h.ones++
		} else {
			h.ones = 0
		}
		return bit
	}
	// At a flag boundary: the next frame, the end, or a flag.
	if h.flagBit == 0 {
		if !h.closing && h.flags >= h.minFlags {
			n := h.Next(h.buf[:len(h.buf)-2])
			if n > 0 {
				crc := FCS16(h.buf[:n]) ^ 0xffff
				h.buf[n], h.buf[n+1] = byte(crc), byte(crc>>8)
				h.len = n + 2
				h.pos, h.bit, h.ones = 0, 0, 0
				return h.Bit()
			}
			if n < 0 {
				h.closing = true
			}
		}
		if h.closing && h.flags >= h.closeLen {
			return HdlcBitEnd
		}
	}
	bit := (0x7e >> h.flagBit) & 1
	h.flagBit = (h.flagBit + 1) & 7
	h.flags++
	return bit
}

// HdlcRx takes HDLC frames from a receiver's bits: it takes out the
// flags, the stuffed zeros and the aborts, and at each flag gives Frame
// the octets before it. It is a port of HdlcRx of dsp/fax_hdlc.h.
type HdlcRx struct {
	// Frame gets the octets before a flag (with the FCS); whole when
	// they were a whole number of octets and not longer than the
	// buffer.
	Frame func(d []byte, whole bool)

	buf   []byte
	n     int // the octets in
	nbits int // the bits of the next octet
	ones  int // ones in a row
	over  bool
	b     uint16
}

// Init sets the longest frame (with its FCS) and resets the receiver.
func (h *HdlcRx) Init(max int, frame func(d []byte, whole bool)) {
	h.buf = make([]byte, max)
	h.Frame = frame
	h.Reset()
}

// Reset drops what came.
func (h *HdlcRx) Reset() {
	h.ones = 0
	h.clear()
}

// Idle tells that no bits came since the last flag (or abort, or the
// reset).
func (h *HdlcRx) Idle() bool { return h.n == 0 && h.nbits == 0 && !h.over }

// clear drops the frame that is coming.
func (h *HdlcRx) clear() {
	h.n, h.nbits, h.over, h.b = 0, 0, false, 0
}

// Bit takes a received bit.
func (h *HdlcRx) Bit(bit int) {
	if bit != 0 {
		if h.ones++; h.ones > 6 { // idle or abort
			h.clear()
			return
		}
	} else {
		switch h.ones {
		case 6: // a flag: its 0111111 went in already
			h.Frame(h.buf[:h.n], h.nbits == 7 && !h.over)
			h.ones = 0
			h.clear()
			return
		case 5: // a stuffed zero
			h.ones = 0
			return
		}
		h.ones = 0
	}
	h.b |= uint16(bit) << h.nbits
	if h.nbits++; h.nbits == 8 {
		if h.n < len(h.buf) {
			h.buf[h.n] = byte(h.b)
			h.n++
		} else {
			h.over = true
		}
		h.nbits, h.b = 0, 0
	}
}
