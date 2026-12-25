// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math/rand"
	"testing"
)

// newVWBEnd makes one side of a V.wb call at the sample rate fs.
func newVWBEnd(t *testing.T, caller bool, fs int) *end {
	t.Helper()
	e := &end{}
	e.rx.Deliver = func(b byte) { e.got = append(e.got, b) }
	e.cfg = Config{ID: VWB, Caller: caller, Rate: fs, Source: &e.tx, Sink: &e.rx, Timeout: 30, Runtime: &Runtime{}}
	p, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.p = p
	return e
}

// TestVWB runs two V.wb pumps on a short line at 96000 Hz (a delay of
// one block, the hybrid at -15 dB, noise 60 dB under the signal): both
// connect at 148656 bit/s, and text goes both ways through the link's
// characters.
func TestVWB(t *testing.T) {
	t.Parallel()
	const fs, blk = 96000, 480
	c, a := newVWBEnd(t, true, fs), newVWBEnd(t, false, fs)
	rng := rand.New(rand.NewSource(1))
	cOut, aOut := make([]int16, blk), make([]int16, blk)
	cIn, aIn := make([]int16, blk), make([]int16, blk)
	msg := [2][]byte{bytes.Repeat([]byte("From the caller over V.wb. "), 400),
		bytes.Repeat([]byte("From the answerer over V.wb. "), 400)}
	sent := false
	for f := 0; f < 15*fs/blk; f++ {
		for _, e := range []struct {
			e       *end
			in, out []int16
		}{{c, cIn, cOut}, {a, aIn, aOut}} {
			switch st := e.e.p.Process(e.in, e.out); st {
			case Error:
				t.Fatalf("%s: error at %d ms", side(e.e == c), f*blk*1000/fs)
			case Connect:
				e.e.st = Connect
			}
		}
		// The far signal one block late, the hybrid's leak, the noise.
		for i := range blk {
			n := func() float64 { return rng.NormFloat64() * 5 }
			cIn[i] = clip(float64(aOut[i]) + 0.18*float64(cOut[i]) + n())
			aIn[i] = clip(float64(cOut[i]) + 0.18*float64(aOut[i]) + n())
		}
		if c.st == Connect && a.st == Connect && !sent {
			sent = true
			c.tx.Write(msg[0])
			a.tx.Write(msg[1])
		}
		if sent && len(a.got) >= len(msg[0]) && len(c.got) >= len(msg[1]) {
			break
		}
	}
	if c.st != Connect || a.st != Connect {
		t.Fatalf("connected: caller %v, answerer %v", c.st, a.st)
	}
	for _, e := range []*end{c, a} {
		if tx, rx := e.p.Rates(); tx != 148656 || rx != 148656 {
			t.Errorf("%s: rates %d/%d", side(e.cfg.Caller), tx, rx)
		}
	}
	if !bytes.Contains(a.got, msg[0]) || !bytes.Contains(c.got, msg[1]) {
		t.Errorf("text: the answerer got %d bytes, the caller %d", len(a.got), len(c.got))
	}
}

// TestVWBNarrow checks that the pump refuses the rates of the voice
// band.
func TestVWBNarrow(t *testing.T) {
	if _, err := New(Config{ID: VWB, Rate: 8000, Runtime: &Runtime{}}); err == nil {
		t.Error("V.wb at 8000 Hz")
	}
}

// clip returns v limited to 16 bits.
func clip(v float64) int16 { return int16(max(-32767, min(32767, v))) }
