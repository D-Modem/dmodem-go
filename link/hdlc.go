// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// flag is the HDLC flag, 01111110.
const flag = 0x7e

const (
	rxLookahead = 18 // the bits that the receiver needs for a step: an octet, two inserted zeros, a flag
	minFrame    = 4  // address, control, FCS-16
	minFrame32  = 6  // address, control, FCS-32
	rxFrameRoom = 5 + 2048 + 4
)

// The FCSs that the receiver accepts (a mask).
const (
	rxFCS16 = 1
	rxFCS32 = 2
)

// Frame is one HDLC frame: address, control and information, without
// the FCS.
type Frame struct {
	next  *Frame // the frame lists of LAPM are rings
	count int    // the octets sent or received so far
	size  int    // the octets to send
	fcs   uint16
	buf   []byte
	// fcs32 tells that a received frame came with an FCS-32.
	fcs32 bool
}

// framer sends and receives the frames of an HDLC link (LAPM).
type framer interface {
	// nextTxFrame returns the next frame to send, nil for none (flags).
	nextTxFrame() *Frame
	// txComplete tells that f is out on the line.
	txComplete(f *Frame)
	// rxComplete gives a good frame: f.count octets without the FCS,
	// in a buffer that the next frame uses again.
	rxComplete(f *Frame)
}

// onesRun is a table for an octet on the line (its first bit the most
// significant) after a run of ones: the run of ones at its end, or
// noFast when a run in it reaches five ones before its last bit (then a
// zero is added or removed in it, or it holds a flag or an abort).
var onesRun = makeOnesRun()

const noFast = 0xff

// makeOnesRun makes onesRun[ones before][octet].
func makeOnesRun() (t [5][256]byte) {
	for r := range 5 {
		for o := range 256 {
			ones, fast := r, true
			for i := 7; i >= 0; i-- {
				if ones == 5 {
					fast = false
				}
				if o>>i&1 != 0 {
					ones++
				} else {
					ones = 0
				}
			}
			if fast {
				t[r][o] = byte(ones)
			} else {
				t[r][o] = noFast
			}
		}
	}
	return
}

// Hdlc sends and receives HDLC frames (8.1/V.42): flags, zero insertion,
// FCS-16 or FCS-32.
type Hdlc struct {
	bitFramer
	fr        framer
	txOn      bool
	txFrame   *Frame
	rxFrame   Frame
	rxBuf     [rxFrameRoom]byte
	txFCS32   bool // the FCS of the frames that start from now on
	txFrame32 bool // the FCS of the frame going out
	txReg32   uint32
	txLeft32  int // the FCS-32 octets still to send
	rxFCS     int
	rxReg32   uint32
	rxError   bool
	rxOnes    int
	txOnes    int
}

// start starts a call: no framer (flags out, received frames dropped),
// the receiver hunting for a flag, no bit timer.
func (h *Hdlc) start(l *Link) {
	h.framerStart(l)
	h.fr = nil
	h.txOn = false
	h.txFrame = nil
	h.txOnes = 0
	h.txFCS32, h.txFrame32 = false, false
	h.txLeft32 = 0
	h.rxFCS = rxFCS16
	h.rxFrame = Frame{buf: h.rxBuf[:], size: len(h.rxBuf)}
	h.frameReset()
	h.rxError = true
	h.rxOnes = 0
	l.setTimer(0, timerNone)
}

// setFramer sets the framer. tx tells that its frames go out (else only
// flags).
func (h *Hdlc) setFramer(f framer, tx bool) { h.fr, h.txOn = f, tx }

// enableTx sets whether the frames of the framer go out.
func (h *Hdlc) enableTx(tx bool) { h.txOn = tx }

// setTxFCS32 sets the FCS of the frames that start from now on: FCS-32,
// else FCS-16.
func (h *Hdlc) setTxFCS32(on bool) { h.txFCS32 = on }

// setRxFCS sets the FCSs that a received frame can have (rxFCS16,
// rxFCS32). With both, a frame is good if either is (8.10.2/V.42).
func (h *Hdlc) setRxFCS(mask int) { h.rxFCS = mask }

// frameReset empties the received frame for the next one.
func (h *Hdlc) frameReset() {
	h.rxFrame.count = 0
	h.rxFrame.fcs = fcs16Init
	h.rxReg32 = fcs32Init
}

// putByte queues the octet in, least significant bit first, with a 0
// after each fifth 1 in a row (the run goes on from the octet before).
func (h *Hdlc) putByte(in byte) {
	line := reverse(in)
	// No run of five ones before the last bit: the 8 bits as they are
	// (and a zero after a fifth 1 that is the last bit).
	if run := onesRun[h.txOnes][line]; run != noFast {
		if run == 5 {
			h.tx.put(uint32(line)<<1, 9)
			h.txOnes = 0
		} else {
			h.tx.put(uint32(line), 8)
			h.txOnes = int(run)
		}
		return
	}
	for range 8 {
		b := uint32(in & 1)
		in >>= 1
		h.tx.put(b, 1)
		if b == 0 {
			h.txOnes = 0
		} else if h.txOnes++; h.txOnes == 5 {
			h.tx.put(0, 1)
			h.txOnes = 0
		}
	}
}

// txFill queues the next unit. Between frames it is a flag, after which
// the next frame of the framer starts. In a frame it is the next octet,
// then the FCS (the complement of the register, its least significant
// octet first); then the framer hears that the frame is out.
func (h *Hdlc) txFill() bool {
	f := h.txFrame
	if f == nil {
		h.tx.put(flag, 8)
		if h.fr != nil && h.txOn {
			if f = h.fr.nextTxFrame(); f != nil {
				h.txFrame = f
				f.count = 0
				f.fcs = fcs16Init
				h.txFrame32 = h.txFCS32
				h.txReg32 = fcs32Init
				h.txLeft32 = 0
				h.link.stats.TxFrames++
			}
		}
		return true
	}
	if f.count < f.size {
		c := f.buf[f.count]
		f.count++
		if h.txFrame32 {
			h.txReg32 = fcs32Add(h.txReg32, c)
		} else {
			f.fcs = fcs16Add(f.fcs, c)
		}
		h.putByte(c)
		return true
	}
	if h.txFrame32 {
		// One octet at a time: the queue is not large enough for all.
		if h.txLeft32 == 0 {
			h.txReg32 = ^h.txReg32
			h.txLeft32 = 4
		}
		h.putByte(byte(h.txReg32))
		h.txReg32 >>= 8
		if h.txLeft32--; h.txLeft32 != 0 {
			return true
		}
	} else {
		fcs := ^f.fcs
		h.putByte(byte(fcs))
		h.putByte(byte(fcs >> 8))
	}
	h.txOnes = 0
	h.txFrame = nil
	h.fr.txComplete(f)
	return true
}

// rxScan is one step of the receiver when 18 bits are in: 8 bit
// positions while it hunts, else the bits of one octet (8 data bits and
// the zeros removed among them). A flag ends the step and the frame
// before it; six 1s abort the frame; an octet past the buffer drops the
// frame.
func (h *Hdlc) rxScan() {
	if h.rx.n < rxLookahead {
		return
	}
	var octet byte
	n := 0 // data bits, or positions while hunting
	// In a frame: the next 8 bits as one octet when they have no run of
	// five ones before the last one and no flag starts in them.
	if !h.rxError && h.rxOnes < 5 {
		line := h.rx.peekOctet()
		if run := onesRun[h.rxOnes][line]; run != noFast &&
			byte(h.rx.data>>(h.rx.n-15+int(run))) != flag {
			h.rx.n -= 8
			h.rxOnes = int(run)
			octet = reverse(line)
			n = 8
		}
	}
	for n < 8 {
		if !h.rxError && h.rxOnes == 5 {
			// The bit after five 1s: an inserted 0, else an abort.
			h.rxOnes = 0
			if h.rx.take() != 0 {
				h.rxError = true
			}
			continue
		}
		if h.rx.peekOctet() == flag {
			h.rx.n -= 8
			if !h.rxError {
				h.frameEnd(n)
			}
			h.frameReset()
			h.rxError = false
			h.rxOnes = 0
			return
		}
		b := h.rx.take()
		if !h.rxError {
			if b != 0 {
				h.rxOnes++
			} else {
				h.rxOnes = 0
			}
			octet |= b << n
		}
		n++
	}
	if h.rxError {
		return
	}
	f := &h.rxFrame
	if f.count == f.size {
		h.link.logf("hdlc: rx frame overflow.")
		h.rxError = true
		return
	}
	f.buf[f.count] = octet
	f.count++
	f.fcs = fcs16Add(f.fcs, octet)
	if h.rxFCS&rxFCS32 != 0 {
		h.rxReg32 = fcs32Add(h.rxReg32, octet)
	}
}

// frameEnd ends the received frame at a flag. A good frame goes to the
// framer without its FCS; a frame with a bad FCS is counted; the rest
// are dropped.
//
//   - bits: the data bits after the last whole octet.
func (h *Hdlc) frameEnd(bits int) {
	f := &h.rxFrame
	if f.count == 0 {
		return
	}
	if bits != 0 {
		h.link.logf("hdlc: rx frame of %d octets and %d bits.", f.count, bits)
		return
	}
	ok32 := h.rxFCS&rxFCS32 != 0 && f.count >= minFrame32 && h.rxReg32 == fcs32Good
	ok16 := h.rxFCS&rxFCS16 != 0 && f.count >= minFrame && f.fcs == fcs16Good
	least := minFrame32
	if h.rxFCS&rxFCS16 != 0 {
		least = minFrame
	}
	if f.count < least {
		h.link.logf("hdlc: rx frame too short (%d octets).", f.count)
		return
	}
	if !ok32 && !ok16 {
		h.link.logf("hdlc: rx frame fcs error (%d octets).", f.count)
		if h.fr != nil {
			h.link.stats.RxErrors++
			if e, ok := h.fr.(interface{ rxError() }); ok {
				e.rxError()
			}
		}
		return
	}
	if h.fr != nil {
		h.link.stats.RxFrames++
		f.fcs32 = ok32
		if ok32 {
			f.count -= 4
		} else {
			f.count -= 2
		}
		h.fr.rxComplete(f)
	}
}
