// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import "math/bits"

// MNP5 is MNP 5 data compression in one direction: an encoder or a
// decoder. It is the compression of MNP's LR parameter 9; V.42 does not
// have it. It is a port of link/mnp5.cpp of the C++ modem.
//
// Run-length coding: after three equal characters, a count of the
// characters after them (0 to 250) follows. Adaptive frequency coding:
// the characters are ranked by how often they came, and each one is
// sent as the code of its rank: a 3-bit header h and a body of h bits
// (1 bit for h = 0). Rank 255 has one more 0 bit after it, and eleven
// 1 bits are the flush. A count is coded as a rank, but it does not
// change the ranking. The codes fill each octet from its most
// significant bit, and the stream goes on from one frame to the next.
type MNP5 struct {
	char  [256]byte // the characters by rank
	rank  [256]byte // the ranks by character
	count [256]byte // the counts by rank

	first bool // no run yet
	runCh byte
	run   int

	// The encoder: the bits not out yet (the low bits of acc), and
	// whether codes were made after the last flush. The decoder: the
	// bits not parsed yet.
	acc   uint32
	bits  int
	dirty bool

	obuf        [1024]byte
	ohead, olen int
}

const (
	mnp5Flush    = 0x7ff // eleven 1 bits
	mnp5FlushLen = 11
	mnp5MaxCount = 250 // the longest count after the first three of a run
)

// Init starts a new stream: rank r is character r, all counts 0, no
// run, no bits.
func (m *MNP5) Init() {
	for i := range 256 {
		m.char[i], m.rank[i], m.count[i] = byte(i), byte(i), 0
	}
	m.first, m.runCh, m.run = true, 0, 0
	m.acc, m.bits, m.dirty = 0, 0, false
	m.ohead, m.olen = 0, 0
}

// rankUp counts one more of the character at rank r: it moves up past
// those with smaller counts. All counts are halved when the top count
// reaches 255.
func (m *MNP5) rankUp(r int) {
	m.count[r]++
	for r > 0 && m.count[r] > m.count[r-1] {
		m.count[r], m.count[r-1] = m.count[r-1], m.count[r]
		m.char[r], m.char[r-1] = m.char[r-1], m.char[r]
		m.rank[m.char[r]] = byte(r)
		m.rank[m.char[r-1]] = byte(r - 1)
		r--
	}
	if m.count[0] == 255 {
		for i := range m.count {
			m.count[i] >>= 1
		}
	}
}

// outChar adds n copies of c to the output (those that do not fit are
// lost).
func (m *MNP5) outChar(c byte, n int) {
	for ; n > 0 && m.olen < len(m.obuf); n-- {
		m.obuf[(m.ohead+m.olen)%len(m.obuf)] = c
		m.olen++
	}
}

// put adds the k low bits of b to the output, the most significant
// first.
func (m *MNP5) put(b uint32, k int) {
	m.acc = m.acc<<k | b
	m.bits += k
	for m.bits >= 8 {
		m.bits -= 8
		m.outChar(byte(m.acc>>m.bits), 1)
	}
	m.acc &= 1<<m.bits - 1
}

// putValue adds the code of v (a rank or a count): the header h (the
// place of the highest bit of v, 0 for 0 and 1) and the body (v without
// that bit; one more 0 bit for 255).
func (m *MNP5) putValue(v int) {
	if v < 2 {
		m.put(uint32(v), 4)
		return
	}
	h := bits.Len(uint(v)) - 1
	code := uint32(h)<<h | uint32(v-1<<h)
	if v == 255 {
		m.put(code<<1, 3+h+1)
	} else {
		m.put(code, 3+h)
	}
}

// putChar adds the code of the rank of c, then moves c up.
func (m *MNP5) putChar(c byte) {
	r := int(m.rank[c])
	m.putValue(r)
	m.rankUp(r)
}

// Encode takes one character. The first three of a run go as
// characters, the rest as a count (when another character comes, or at
// 250). It returns 0; Out gives the output.
func (m *MNP5) Encode(c byte) int {
	m.dirty = true
	switch {
	case m.first:
		m.first = false
		m.runCh, m.run = c, 1
		m.putChar(c)
	case c == m.runCh:
		m.run++
		if m.run-3 == mnp5MaxCount {
			m.putValue(mnp5MaxCount)
			m.first, m.run = true, 0
		} else if m.run <= 3 {
			m.putChar(c)
		}
	default:
		if m.run >= 3 {
			m.putValue(m.run - 3)
		}
		m.runCh, m.run = c, 1
		m.putChar(c)
	}
	return 0
}

// FlushEncoder ends the codes when the DTE has no more characters: the
// count of a run of three or more, the flush, and 1 bits to the end of
// the octet. It does nothing when no character came after the last
// flush. It returns 0.
func (m *MNP5) FlushEncoder() int {
	if !m.dirty {
		return 0
	}
	m.dirty = false
	if m.run >= 3 {
		m.putValue(m.run - 3)
	}
	m.put(mnp5Flush, mnp5FlushLen)
	if m.bits != 0 {
		m.put(1<<(8-m.bits)-1, 8-m.bits)
	}
	m.first, m.run = true, 0
	return 0
}

// token decodes one value: a count after three equal characters, else
// a rank (whose character then moves up).
func (m *MNP5) token(v int) {
	if m.first {
		m.first = false
		m.runCh, m.run = m.char[v], 1
		m.outChar(m.runCh, 1)
		m.rankUp(v)
		return
	}
	if m.run >= 3 {
		m.outChar(m.runCh, v)
		m.first, m.run = true, 0
		return
	}
	c := m.char[v]
	if c == m.runCh {
		m.run++
	} else {
		m.runCh, m.run = c, 1
	}
	m.outChar(c, 1)
	m.rankUp(v)
}

// Decode takes one octet of the stream and decodes each whole code in
// the bits held. The flush drops the rest of its octet. It returns 0;
// Out gives the output.
func (m *MNP5) Decode(c byte) int {
	m.acc = m.acc<<8 | uint32(c)
	m.bits += 8
	for m.bits >= 3 {
		h := int(m.acc>>(m.bits-3)) & 7
		blen := max(h, 1)
		if m.bits < 3+blen {
			break
		}
		v := int(m.acc>>(m.bits-3-blen)) & (1<<blen - 1)
		if h != 0 {
			v += 1 << h
		}
		n := 3 + blen
		if v == 255 {
			if m.bits < 11 {
				break
			}
			if m.acc>>(m.bits-11)&1 != 0 {
				// The flush: the rest of its octet is padding.
				m.bits = 0
				if m.run > 3 {
					m.outChar(m.runCh, m.run-3)
				}
				m.first, m.run = true, 0
				break
			}
			n = 11
		}
		m.bits -= n
		m.token(v)
	}
	m.acc &= 1<<m.bits - 1
	return 0
}

// FlushDecoder does nothing: the stream goes on over the frames. It
// returns 0.
func (m *MNP5) FlushDecoder() int { return 0 }

// Out moves up to len(buf) octets of output into buf and returns their
// number.
func (m *MNP5) Out(buf []byte) int {
	k := 0
	for k < len(buf) && m.olen > 0 {
		buf[k] = m.obuf[m.ohead]
		k++
		m.ohead = (m.ohead + 1) % len(m.obuf)
		m.olen--
	}
	return k
}
