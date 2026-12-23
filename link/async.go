// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// rxHeld is the number of received characters that wait for one write
// to the DTE.
const rxHeld = 256

// asyncFramer sends and receives start-stop characters, for a call with
// no error correction: a start bit, 8 data bits with the least
// significant first, a stop bit.
type asyncFramer struct {
	bitFramer
	held  [rxHeld]byte
	nHeld int
}

// start starts a call: empty queues, no bit timer.
func (a *asyncFramer) start(l *Link) {
	a.framerStart(l)
	a.nHeld = 0
	l.setTimer(0, timerNone)
}

// txFill queues the next character of the DTE. It returns false if the
// DTE has none.
func (a *asyncFramer) txFill() bool {
	var c [1]byte
	if a.link.readChars(c[:]) != 1 {
		return false
	}
	a.tx.putChar(c[0])
	return true
}

// txIdle fills buf with marks (the idle state) while the DTE has no
// data, and returns len(buf).
func (a *asyncFramer) txIdle(buf []byte) int {
	for i := range buf {
		buf[i] = 1
	}
	return len(buf)
}

// rxScan takes each received character when its stop bit comes. The
// characters wait for rxDone, or go to the DTE when rxHeld wait.
func (a *asyncFramer) rxScan() {
	for {
		c, ok := a.rx.takeChar(true)
		if !ok {
			return
		}
		a.held[a.nHeld] = c
		if a.nHeld++; a.nHeld == rxHeld {
			a.rxDone()
		}
	}
}

// rxDone gives the waiting characters to the DTE in one write. Those
// that the DTE does not take are lost and counted.
func (a *asyncFramer) rxDone() {
	if a.nHeld == 0 {
		return
	}
	if w := a.link.writeChars(a.held[:a.nHeld]); w < a.nHeld {
		a.link.stats.RxLost += uint32(a.nHeld - max(w, 0))
	}
	a.nHeld = 0
}
