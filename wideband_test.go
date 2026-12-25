// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// TestWideband runs two Go modems on a bare pair at 96000 Hz: V.wb
// comes up whatever the modulation, with no call progress, LAPM and
// V.42bis on top, and data goes both ways byte for byte.
func TestWideband(t *testing.T) {
	const fs, blk = 96000, 1920 // 20 ms blocks
	var toA, toC []byte
	var connects []string
	ev := func(e Event) {
		if e.Kind == EvConnect {
			connects = append(connects, e.Text)
		}
	}
	a := New(Config{SampleRate: fs, Modulation: pump.V34, OnEvent: ev, OnData: func(b []byte) { toA = append(toA, b...) }})
	c := New(Config{SampleRate: fs, Modulation: pump.V34, OnEvent: ev, OnData: func(b []byte) { toC = append(toC, b...) }})
	a.Answer()
	c.Dial()
	ai, ao, ci, co := make([]int16, blk), make([]int16, blk), make([]int16, blk), make([]int16, blk)
	rng := rand.New(rand.NewSource(1))
	step := func() {
		a.Process(ai, ao)
		c.Process(ci, co)
		for i := range blk {
			ai[i] = co[i] + int16(rng.NormFloat64()*5)
			ci[i] = ao[i] + int16(rng.NormFloat64()*5)
		}
	}
	for f := 0; f < 15*50 && !(a.State() == Online && c.State() == Online); f++ {
		step()
	}
	if a.State() != Online || c.State() != Online {
		t.Fatalf("no connection: answerer %v, caller %v", a.State(), c.State())
	}
	if len(connects) != 2 || !strings.Contains(connects[0], "148656") || !strings.Contains(connects[0], "VWB") {
		t.Errorf("CONNECT: %q", connects)
	}
	msgA := bytes.Repeat([]byte("To the answerer over V.wb with LAPM. "), 3000)
	msgC := bytes.Repeat([]byte("To the caller over V.wb with LAPM! "), 3000)
	c.Write(msgA)
	a.Write(msgC)
	for f := 0; f < 20*50 && (len(toA) < len(msgA) || len(toC) < len(msgC)); f++ {
		step()
	}
	if !bytes.Equal(toA, msgA) || !bytes.Equal(toC, msgC) {
		t.Errorf("data: the answerer got %d of %d bytes, the caller %d of %d", len(toA), len(msgA), len(toC), len(msgC))
	}
}
