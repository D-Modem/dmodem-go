// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package async frames bytes as asynchronous characters: a start bit
// (0), 8 data bits with the least significant bit first, and a stop bit
// (1). A modem with no error correction sends its data in this form.
package async

import "sync"

// Tx is a BitSource: it takes bytes from a queue and gives their bits.
// It gives ones (the idle state) when the queue is empty.
type Tx struct {
	mu    sync.Mutex
	queue []byte
	cur   uint16 // the bits of the character in flight, LSB first
	left  int    // the bits of cur not sent yet
}

// Write adds bytes to the queue. It does not block and never fails.
func (t *Tx) Write(b []byte) (int, error) {
	t.mu.Lock()
	t.queue = append(t.queue, b...)
	t.mu.Unlock()
	return len(b), nil
}

// Pending returns the number of bytes not sent yet.
func (t *Tx) Pending() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.queue)
}

// GetBits fills bits with the next bits to send.
func (t *Tx) GetBits(bits []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range bits {
		if t.left == 0 {
			if len(t.queue) == 0 {
				bits[i] = 1
				continue
			}
			// The start bit, the data bits and the stop bit.
			t.cur = uint16(t.queue[0])<<1 | 1<<9
			t.queue = t.queue[1:]
			t.left = 10
		}
		bits[i] = byte(t.cur & 1)
		t.cur >>= 1
		t.left--
	}
}

// Rx is a BitSink: it finds the characters in the received bits and
// gives their bytes to a callback.
type Rx struct {
	// Deliver gets each byte that has a correct stop bit.
	Deliver func(b byte)
	// Errors counts the characters with no stop bit (framing errors).
	Errors int

	n   int // -1 idle, else the number of the next bit, 0 to 8
	cur uint16
	on  bool
}

// PutBits takes received bits.
func (r *Rx) PutBits(bits []byte) {
	if !r.on {
		r.n, r.on = -1, true
	}
	for _, b := range bits {
		switch {
		case r.n < 0:
			if b == 0 {
				r.n, r.cur = 0, 0
			}
		case r.n < 8:
			r.cur |= uint16(b&1) << r.n
			r.n++
		default:
			if b != 0 {
				if r.Deliver != nil {
					r.Deliver(byte(r.cur))
				}
			} else {
				r.Errors++
			}
			r.n = -1
		}
	}
}
