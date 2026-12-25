// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import "github.com/D-Modem/dmodem-go/dsp"

// at8k is the converters of a pump whose modem runs at 8000 Hz on a
// line of 8000 or 9600 Hz (PEP, V.cvm): the line's samples down to
// 8000 Hz, the modem's up to the line's rate, queued to send.
type at8k struct {
	resample bool // 9600 Hz
	down, up dsp.Resampler
	tx       []float32 // at the line's rate, to send
	txPos    int
}

// init sets the converters for a line at rate (8000 or 9600 Hz). It
// returns ErrUnknownID for another rate.
func (a *at8k) init(rate int) error {
	switch rate {
	case 8000:
		return nil
	case 9600:
		a.resample = true
		if err := a.down.Init(5, 6); err != nil {
			return err
		}
		return a.up.Init(6, 5)
	}
	return ErrUnknownID
}

// in gives the 8000 Hz samples of the line's sample x (none, one or
// two) to f.
func (a *at8k) in(x float32, f func(float32)) {
	if !a.resample {
		f(x)
		return
	}
	var y [2]float32
	n := a.down.Run(x, &y)
	for k := range n {
		f(y[k])
	}
}

// send queues the modem's 8000 Hz sample y at the line's rate.
func (a *at8k) send(y float32) {
	if !a.resample {
		a.tx = append(a.tx, y)
		return
	}
	var o [2]float32
	n := a.up.Run(y, &o)
	a.tx = append(a.tx, o[:n]...)
}

// next returns the next sample to send at the line's rate, 0 when none
// is queued.
func (a *at8k) next() float32 {
	if a.txPos >= len(a.tx) {
		return 0
	}
	y := a.tx[a.txPos]
	if a.txPos++; a.txPos == len(a.tx) {
		a.tx, a.txPos = a.tx[:0], 0
	}
	return y
}
