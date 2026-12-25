// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"hash/crc32"
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// scramble and descramble run the scrambler of V.34 (the GPC) on one
// bit.
func scramble(reg *uint32, bit int) int   { return dsp.Scramble(reg, dsp.ScrGPC, bit) }
func descramble(reg *uint32, bit int) int { return dsp.Descramble(reg, dsp.ScrGPC, bit) }

// startDataTx goes to data: the side of the transmitter.
func (m *Modem) startDataTx() {
	m.txData = true
	m.depthTx = m.depthFor(&m.tx)
	m.txBits = m.txBits[:0]
	m.txBitPos = 0
	m.scr = 0
	m.logf("sending data: %d bit/s, interleaver %d", m.TxRate(), m.depthTx)
	if m.rxData {
		m.state = Data
	}
}

// depthFor returns the codewords of the interleaver for the loading l:
// as many as 30 ms of the line hold (1 to 8). A deeper one would spread
// a burst over more codewords, but its delay slows V.42: its window of
// 15 frames of 128 octets waits a round trip for its acknowledgement.
func (m *Modem) depthFor(l *Loading) int {
	d := int(0.03 * float64(m.rateOf(l)) * rsN / rsK / (8.0 * rsN))
	return min(max(d, 1), 8)
}

// rateOf returns the bit/s of octets on the loading l: its bits a
// symbol less the checks of RS.
func (m *Modem) rateOf(l *Loading) int {
	return int(float64(l.Bits) * rsK / rsN * float64(m.cfg.Fs) / float64(m.s))
}

// txTones sends a symbol of x on the tones of l (at their gains), with
// its prefix.
//
//   - x: the points, by tone.
//   - l: the loading.
func (m *Modem) txTones(x []complex64, l *Loading) {
	v := m.vbuf
	clear(v)
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] == 0 {
			continue
		}
		a := x[k] * complex(m.scale*l.Gain[k], 0)
		v[k] = a
		v[m.n-k] = conj(a)
	}
	m.fft.Inverse(v)
	for _, z := range v[m.n-m.cp:] {
		m.txHist.Push(real(z))
	}
	for _, z := range v {
		m.txHist.Push(real(z))
	}
	m.txNext += int64(m.s)
}

// txZeros sends n samples of silence.
func (m *Modem) txZeros(n int) {
	for range n {
		m.txHist.Push(0)
	}
	m.txNext += int64(n)
}

// txSymbol sends the next symbol of the state of the transmitter.
func (m *Modem) txSymbol() {
	if m.align {
		// The first symbol of the answerer on the far clock: aligned.
		m.align = false
		m.txZeros(int(mod(m.txGrid-m.txNext, int64(m.s))))
	}
	// The symbols of the answerer moved by the shift of the plan.
	m.txZeros(m.pad)
	m.pad = 0
	x := m.xbuf
	m.txCount++
	switch m.txState {
	case txSilent:
		m.txZeros(m.s)
	case txProbe:
		w := 2 * math.Pi * float64(m.kprobe) / float64(m.n)
		for range m.s {
			m.txHist.Push(float32(8000 * math.Cos(m.probePhase)))
			m.probePhase = math.Mod(m.probePhase+w, 2*math.Pi)
		}
		m.txNext += int64(m.s)
	case txSync:
		if m.txBand == &m.full && m.echoTx0 < 0 {
			m.echoTx0 = m.txNext
		}
		m.txTones(m.xsync, m.txBand)
		if m.txLeft--; m.txLeft <= 0 {
			m.txSet(txSeg, 2)
		}
	case txSeg:
		for k, z := range m.xsync {
			x[k] = -z
		}
		m.txTones(x, m.txBand)
		if m.txLeft--; m.txLeft <= 0 {
			m.txSet(m.txAfterSeg, 0)
			m.framePos = 0
			m.frameOut = m.frameOut[:0]
		}
	case txIdle:
		m.txTones(m.xsync, &m.msgTx)
		if m.planOK && m.cfg.Calling {
			m.txBand = &m.msgTx
			m.txAfterSeg = txMsg
			m.txMsg = msgPlan
			m.txSet(txSeg, 2)
		}
	case txMsg:
		m.txFrameBits()
	case txSync3:
		m.txTones(m.xsync, &m.tx)
		if m.txLeft--; m.txLeft <= 0 {
			m.txSet(txData, 0)
			m.startDataTx()
		}
	case txData:
		m.txDataSymbol()
	}
}

// nextFrame makes the next frame of the message channel: our GOs
// first, else the SNR or the plan. It returns false when our last GO is
// out: the transmitter goes to the band of the plan.
func (m *Modem) nextFrame() bool {
	if len(m.frameOut) > 0 && m.goLeft == 0 && m.sentGo {
		m.sentGo = false
		m.txSet(txSync3, lSync3)
		if !m.cfg.Calling {
			m.pad = m.shift
		}
		return false
	}
	var pay []byte
	typ := m.txMsg
	switch {
	case m.goLeft > 0:
		typ = msgGo
		pay = []byte{byte(m.goLeft)}
		m.goLeft--
		m.sentGo = true
	case typ == msgSNR:
		for k := m.klo; k < m.khi; k++ {
			pay = append(pay, byte(min(255, max(0, 2*m.snrRx[k]))))
		}
	case typ == msgPlan:
		pay = m.plan
	}
	f := make([]byte, 3+m.framePayTx+4)
	f[0] = typ
	f[1], f[2] = byte(len(pay)), byte(len(pay)>>8)
	copy(f[3:], pay)
	crc := crc32.ChecksumIEEE(f[:3+m.framePayTx])
	for i := range 4 {
		f[3+m.framePayTx+i] = byte(crc >> (8 * i))
	}
	m.frameOut = m.frameOut[:0]
	for i := range len(f) * 8 {
		m.frameOut = append(m.frameOut, f[i/8]>>(i%8)&1)
	}
	m.framePos = 0
	return true
}

// txFrameBits sends a symbol of the message channel: the bits of the
// frame, each on repTx tones, QPSK; the pilots send the points of the
// sync symbol.
func (m *Modem) txFrameBits() {
	l := &m.msgTx
	if len(m.frameOut) == 0 || m.framePos >= m.frameSymsTx {
		if !m.nextFrame() {
			return
		}
	}
	nslots := 0
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] == 2 {
			nslots += 2
		}
	}
	per := nslots / m.repTx
	slot := make([]byte, nslots)
	for i := range per {
		at := m.framePos*per + i
		// (Whitened: a frame of zeros is not a train of equal symbols,
		// whose peaks would clip.)
		var bit byte
		if at < len(m.frameOut) {
			bit = m.frameOut[at]
		}
		bit ^= m.whiten[at%len(m.whiten)]
		for r := range m.repTx {
			slot[i+r*per] = bit
		}
	}
	x := m.xbuf
	clear(x)
	j := 0
	for k := l.Lo; k < l.Hi; k++ {
		switch l.Code[k] {
		case Pilot:
			x[k] = m.xsync[k]
		case 2:
			x[k] = complex(qpskLevel(slot[j]), qpskLevel(slot[j+1]))
			j += 2
		}
	}
	m.txTones(x, l)
	m.framePos++
}

// qpskLevel returns the level of a QPSK axis for the bit b.
func qpskLevel(b byte) float32 {
	if b != 0 {
		return -qpsk
	}
	return qpsk
}

// txDataSymbol sends a data symbol: the bits of the interleaved
// codewords (the octets of the source scrambled and RS coded) on the
// tones by their loading.
func (m *Modem) txDataSymbol() {
	l := &m.tx
	for len(m.txBits)-m.txBitPos < l.Bits {
		if m.txBitPos > 65536 {
			m.txBits = m.txBits[:copy(m.txBits, m.txBits[m.txBitPos:])]
			m.txBitPos = 0
		}
		m.txBlock()
	}
	x := m.xbuf
	clear(x)
	for k := l.Lo; k < l.Hi; k++ {
		c := l.Code[k]
		switch c {
		case 0:
		case Pilot:
			x[k] = m.xsync[k]
		default:
			var bits uint32
			for i := range int(c) {
				bits |= uint32(m.txBits[m.txBitPos]) << i
				m.txBitPos++
			}
			x[k] = QamMap(int(c), bits)
		}
	}
	m.txTones(x, l)
}

// txBlock adds the bits of one block of the interleaver: depthTx
// codewords of the octets of the source, scrambled and RS coded, the
// codewords interleaved octet by octet.
func (m *Modem) txBlock() {
	blk := make([]byte, m.depthTx*rsN)
	cw := m.cw[:]
	for j := range m.depthTx {
		for i := range rsK {
			o := byte(0xff)
			if m.src != nil {
				o = m.src()
			}
			var s byte
			for b := range 8 {
				s |= byte(scramble(&m.scr, int(o>>b&1)) << b)
			}
			cw[i] = s
		}
		m.rsc.Encode(cw, cw)
		for i, o := range cw {
			blk[i*m.depthTx+j] = o
		}
	}
	for _, o := range blk {
		for b := range 8 {
			m.txBits = append(m.txBits, o>>b&1)
		}
	}
}
