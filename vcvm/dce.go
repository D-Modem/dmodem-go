// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"fmt"
	"strings"
)

// dce is what the start-up and the modem share: the time in samples,
// the transmit queue, the samples received lately and the log.
type dce struct {
	fs    int
	t     int // samples so far, both ways
	txq   []float32
	txpos int
	hist  []float32 // received, from hbase
	hbase int
	log   strings.Builder
}

// Log returns what happened, a line an event.
func (d *dce) Log() string { return d.log.String() }

// note adds a line to the log, the time in seconds before it.
func (d *dce) note(format string, args ...any) {
	fmt.Fprintf(&d.log, "%7.3f %s\n", float64(d.t)/float64(d.fs), fmt.Sprintf(format, args...))
}

// secs returns the sample n in seconds, for the log.
func (d *dce) secs(n int) float64 { return float64(n) / float64(d.fs) }

// queued returns the sample at which what is queued to send runs out.
func (d *dce) queued() int { return d.t + len(d.txq) - d.txpos }

// silence queues ms of silence.
func (d *dce) silence(ms int) {
	d.txq = append(d.txq, make([]float32, ms*d.fs/1000)...)
}

// silenceUntil queues silence until the sample at (what is queued
// counted).
func (d *dce) silenceUntil(at int) {
	if q := d.queued(); at > q {
		d.txq = append(d.txq, make([]float32, at-q)...)
	}
}

// keep adds the received samples x to the history: when it is longer
// than most s, the last keepS s are kept.
func (d *dce) keep(x []float32, most, keepS int) {
	d.hist = append(d.hist, x...)
	if len(d.hist) > most*d.fs {
		cut := len(d.hist) - keepS*d.fs
		d.hist = append(d.hist[:0], d.hist[cut:]...)
		d.hbase += cut
	}
}

// replay gives a receiver the received samples kept from `from` on.
func (d *dce) replay(r interface{ Push(x []float32) }, from int) {
	from = max(from, d.hbase)
	if e := d.hbase + len(d.hist); from < e {
		r.Push(d.hist[from-d.hbase:])
	}
}

// send writes the next samples of the queue to out (silence where it
// runs out) and clears the queue once it has gone.
func (d *dce) send(out []float32) {
	for i := range out {
		out[i] = 0
		if d.txpos < len(d.txq) {
			out[i] = d.txq[d.txpos]
			d.txpos++
		}
	}
	if d.txpos >= len(d.txq) {
		d.txq, d.txpos = d.txq[:0], 0
	}
}
