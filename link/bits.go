// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import "math/bits"

// The FCS registers before a frame, and after a whole good frame with
// its FCS (8.1.1.6/V.42).
const (
	fcs16Init = 0xffff
	fcs16Good = 0xf0b8
	fcs32Init = 0xffffffff
	fcs32Good = 0xdebb20e3
)

// The FCS tables: the change of each register for each octet value.
// FCS-16 is x^16 + x^12 + x^5 + 1 with the register reflected (0x8408);
// FCS-32 is the IEEE 802.3 polynomial reflected (0xedb88320).
var fcs16Table, fcs32Table = makeFCSTables()

// makeFCSTables makes the FCS tables bit by bit.
func makeFCSTables() (t16 [256]uint16, t32 [256]uint32) {
	for i := range 256 {
		f16, f32 := uint16(i), uint32(i)
		for range 8 {
			if f16&1 != 0 {
				f16 = f16>>1 ^ 0x8408
			} else {
				f16 >>= 1
			}
			if f32&1 != 0 {
				f32 = f32>>1 ^ 0xedb88320
			} else {
				f32 >>= 1
			}
		}
		t16[i], t32[i] = f16, f32
	}
	return
}

// fcs16Add returns the FCS-16 after one more octet c.
func fcs16Add(fcs uint16, c byte) uint16 {
	return fcs>>8 ^ fcs16Table[byte(fcs)^c]
}

// FCS16Add returns the FCS-16 after one more octet c, for a frame that
// is sent as its octets come (start with 0xffff, send the complement).
func FCS16Add(fcs uint16, c byte) uint16 { return fcs16Add(fcs, c) }

// fcs32Add returns the FCS-32 after one more octet c.
func fcs32Add(fcs uint32, c byte) uint32 {
	return fcs>>8 ^ fcs32Table[byte(fcs)^c]
}

// reverse returns c with its bits in the opposite order. The line sends
// the least significant bit of a character first, and a bitQueue holds
// the first bit on the line as the most significant.
func reverse(c byte) byte { return bits.Reverse8(c) }

// bitQueue holds bits in line order: the oldest at position n-1 of
// data, the newest at position 0.
type bitQueue struct {
	n    int
	data uint64
}

// clear empties the queue.
func (q *bitQueue) clear() { q.n, q.data = 0, 0 }

// put adds the k low bits of b (the first on the line the most
// significant of them) after the bits in the queue.
func (q *bitQueue) put(b uint32, k int) {
	q.data = q.data<<k | uint64(b)
	q.n += k
}

// take removes the oldest bit and returns it.
func (q *bitQueue) take() byte {
	q.n--
	return byte(q.data >> q.n & 1)
}

// peekOctet returns the 8 oldest bits (there are 8 or more) without
// removing them: the oldest in the most significant bit.
func (q *bitQueue) peekOctet() byte { return byte(q.data >> (q.n - 8)) }

// putChar adds a start-stop character: the start bit, the 8 data bits
// with the least significant first, and the stop bit.
func (q *bitQueue) putChar(c byte) { q.put(uint32(reverse(c))<<1|1, 10) }

// takeChar removes a start-stop character from the queue: the marks
// before its start bit, then its 10 bits.
//
//   - deletedStop: a space where the stop bit should be is the start bit
//     of the next character, whose sender deleted the stop bit (an
//     overspeed sender, V.14), so it stays in the queue.
//
// It returns false while the queue has no whole character.
func (q *bitQueue) takeChar(deletedStop bool) (byte, bool) {
	for q.n > 0 && q.data>>(q.n-1)&1 != 0 {
		q.n--
	}
	if q.n < 10 {
		return 0, false
	}
	c := reverse(byte(q.data >> (q.n - 9)))
	if deletedStop && q.data>>(q.n-10)&1 == 0 {
		q.n -= 9
	} else {
		q.n -= 10
	}
	return c, true
}

// unit is a framer of the link layer: what it does each time the bit
// loops of bitFramer need more bits to send, or have received a bit.
type unit interface {
	// txFill queues more bits to send. It returns false when it has
	// none.
	txFill() bool
	// txIdle fills buf when txFill has nothing, and returns the number
	// of bits that it filled.
	txIdle(buf []byte) int
	// rxScan looks at the received bits after each new one.
	rxScan()
	// rxDone is the end of a block of received bits.
	rxDone()
}

// bitFramer is what the framers share: the link and the bit queues of
// each direction.
type bitFramer struct {
	link   *Link
	tx, rx bitQueue
}

// framerStart starts a call: the link, empty queues.
func (b *bitFramer) framerStart(l *Link) {
	b.link = l
	b.tx.clear()
	b.rx.clear()
}

// txIdle is the default of unit.txIdle: no bits.
func (b *bitFramer) txIdle([]byte) int { return 0 }

// rxDone is the default of unit.rxDone: nothing.
func (b *bitFramer) rxDone() {}

// getBits fills buf with the bits to send of the framer u, one bit in
// each byte, and returns the number of bits that it filled.
func getBits(u unit, b *bitFramer, buf []byte) int {
	for i := 0; i < len(buf); {
		if b.tx.n == 0 {
			if u.txFill() {
				continue
			}
			return i + u.txIdle(buf[i:])
		}
		buf[i] = b.tx.take()
		i++
	}
	return len(buf)
}

// putBits gives the received bits in buf, one bit in each byte, to the
// framer u.
func putBits(u unit, b *bitFramer, buf []byte) {
	for _, bit := range buf {
		b.rx.put(uint32(bit&1), 1)
		u.rxScan()
	}
	u.rxDone()
}

// FCS16 returns the HDLC frame check sequence register after the
// octets of p, from fcs16Init. A frame sends it inverted after its
// octets, low octet first; over a frame and its FCS it is FCS16Good.
func FCS16(p []byte) uint16 {
	fcs := uint16(fcs16Init)
	for _, c := range p {
		fcs = fcs16Add(fcs, c)
	}
	return fcs
}

// FCS16Good is FCS16 over a whole good frame with its FCS.
const FCS16Good = fcs16Good
