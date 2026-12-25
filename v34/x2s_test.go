// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"fmt"
	"strings"
	"testing"
)

// x2sCase is a call of x2sCall: the line's delay (octets), the phase of
// its robbed bit (-1 none), the ends that model the I-modem, the mask
// at the start.
type x2sCase struct {
	delay, rb     int
	origIM, ansIM bool
	mask          uint16
}

// x2sCases are the cases of pcm_golden.cpp.
var x2sCases = []x2sCase{
	{0, -1, false, false, X2SMask0}, {400, -1, false, false, X2SMask0},
	{160, 3, false, false, X2SMask0}, {80, -1, true, false, X2SMask0},
	{80, -1, false, true, X2SMask0}, {80, 5, false, true, X2SMask0},
	{80, -1, false, false, 0x40}, {80, 2, false, false, 0x40},
}

// x2sCall runs a call between two ends of symmetric x2, as
// pcm_golden.cpp, and returns its line of results.
func x2sCall(k x2sCase) string {
	var e [2]X2Sym
	seed := [2]uint32{5, 9}
	hin := [2]uint32{2166136261, 2166136261}
	nin := [2]int{}
	ho := [2]uint32{2166136261, 2166136261}
	at, fail := [2]int{-1, -1}, [2]int{-1, -1}
	im := [2]bool{k.origIM, k.ansIM}
	var q [2][]byte
	for i := range e {
		i := i
		e[i].Init(i == 0)
		e[i].Mask = k.mask
		e[i].IModem = im[i]
		if im[i] {
			e[i].DMMark = 0x01
		}
		e[i].GetBits = func(b []byte) {
			for j := range b {
				b[j] = byte(rnd16(&seed[i])>>7) & 1
			}
		}
		e[i].PutBits = func(b []byte) {
			for _, x := range b {
				hin[i] = fnv(hin[i], int(x))
			}
			nin[i] += len(b)
		}
		q[i] = make([]byte, k.delay, k.delay+1)
		for j := range q[i] {
			q[i][j] = 0xff
		}
	}
	mark := func(i, n, ev int) {
		if ev == X2SConnect && at[i] < 0 {
			at[i] = n
		}
		if ev == X2SFail && fail[i] < 0 {
			fail[i] = n
		}
	}
	end := -1
	for n := 0; n < 40000 && (end < 0 || n < end); n++ {
		for i := range e {
			o, ev := e[i].Tx()
			mark(i, n, ev)
			if e[i].Data() {
				ho[i] = fnv(ho[i], int(o))
			}
			if k.rb >= 0 && n%6 == k.rb {
				o |= 1
			}
			q[i] = append(q[i], o)
		}
		for i := range e {
			o := q[1-i][0]
			q[1-i] = q[1-i][1:]
			mark(i, n, e[i].Rx(o))
		}
		if end < 0 && ((at[0] >= 0 && at[1] >= 0) || fail[0] >= 0 || fail[1] >= 0) {
			end = n + 3000
		}
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	var sb strings.Builder
	for i := range e {
		x := &e[i]
		fmt.Fprintf(&sb, " %d %d %d %d %d %d %d %d %d %d %d %d", at[i], fail[i], x.Rate, x.Map,
			x.OwnMap, x.Mask, b2i(x.DMPeer), b2i(x.Scr), x.Sent, ho[i], hin[i], nin[i])
	}
	return sb.String()
}

// TestGoldenX2Sym compares calls of symmetric x2 with the C++ modem's.
func TestGoldenX2Sym(t *testing.T) {
	n := 0
	for _, l := range pcmGolden(t) {
		if l[0] != "x2s" {
			continue
		}
		c := atoi(t, l[1])
		got := strings.TrimSpace(x2sCall(x2sCases[c]))
		if want := strings.Join(l[2:], " "); got != want {
			t.Errorf("case %d:\n got %s\nwant %s", c, got, want)
		}
		n++
	}
	if n != len(x2sCases) {
		t.Fatalf("%d cases", n)
	}
}
