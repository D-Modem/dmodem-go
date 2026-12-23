// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/async"
	"github.com/D-Modem/dmodem-go/g711"
)

// end is one side of a test call: a pump with async framing.
type end struct {
	p   Pump
	tx  async.Tx
	rx  async.Rx
	got []byte
	st  Status
	in  []int16
	cfg Config
}

// newEnd makes one side of a test call.
func newEnd(t *testing.T, id ID, caller bool) *end {
	e := &end{in: make([]int16, 160)}
	e.rx.Deliver = func(b byte) { e.got = append(e.got, b) }
	// (automode on, as the modem has it by default)
	e.cfg = Config{ID: id, Caller: caller, Source: &e.tx, Sink: &e.rx, Timeout: 30,
		Runtime: &Runtime{V32Automode: true}}
	if testing.Verbose() {
		side := "A "
		if caller {
			side = "C "
		}
		e.cfg.Log = func(f string, args ...any) { t.Logf(side+f, args...) }
	}
	p, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.p = p
	return e
}

// handOver replaces the pump with the one that its ChangeDP asked for,
// as the modem does.
func (e *end) handOver(t *testing.T) {
	e.cfg.ID = e.cfg.Runtime.Requested
	p, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.p = p
}

// line is the channel between the two sides: G.711 mu-law, a delay of
// one frame and white noise of the given rms.
type line struct {
	rng   *rand.Rand
	noise float64
	oct   []byte
}

// pass sends one frame from src into dst.
func (l *line) pass(dst, src []int16) {
	for i, s := range src {
		dst[i] = s
		if l.noise > 0 {
			dst[i] = int16(max(-32768, min(32767, float64(s)+l.rng.NormFloat64()*l.noise)))
		}
	}
	g711.Encode(g711.ULaw, l.oct, dst)
	g711.Decode(g711.ULaw, dst, l.oct)
}

// exchange takes the frames that the caller and the answerer sent, and
// fills the frames that they receive.
func (l *line) exchange(cIn, aIn, cOut, aOut []int16) {
	l.pass(aIn, cOut)
	l.pass(cIn, aOut)
}

// callLine is the channel of a test call.
type callLine interface {
	exchange(cIn, aIn, cOut, aOut []int16)
}

// runCall runs two pumps against each other until both connect, then
// sends data both ways and checks it.
func runCall(t *testing.T, id ID, noise float64, wantTx int) {
	t.Helper()
	runCallLine(t, id, &line{rng: rand.New(rand.NewPCG(1, 2)), noise: noise, oct: make([]byte, 160)}, wantTx)
}

// runCallLine is runCall on the line l.
func runCallLine(t *testing.T, id ID, l callLine, wantTx int) {
	t.Helper()
	runCallSetup(t, id, l, wantTx, nil)
}

// runCallSetup is runCallLine with a change to the two sides before the
// call starts.
//
//   - setup: when not nil, it gets the caller and the answerer.
func runCallSetup(t *testing.T, id ID, l callLine, wantTx int, setup func(c, a *end)) {
	t.Helper()
	c, a := newEnd(t, id, true), newEnd(t, id, false)
	if setup != nil {
		setup(c, a)
	}
	cOut, aOut := make([]int16, 160), make([]int16, 160)
	connected, upAt := 0, -1
	msg1 := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. "), 4)
	msg2 := bytes.Repeat([]byte("0123456789abcdefghijklmnopqrstuvwxyz\r\n"), 4)
	for frame := range 50 * 40 {
		cs := c.p.Process(c.in, cOut)
		as := a.p.Process(a.in, aOut)
		for _, x := range []struct {
			e *end
			s Status
		}{{c, cs}, {a, as}} {
			switch x.s {
			case Error:
				t.Fatalf("%v: status %v at frame %d", x.e.p.Name(), x.s, frame)
			case ChangeDP:
				x.e.handOver(t)
			case Connect:
				connected++
				x.e.st = Connect
				if connected == 2 {
					upAt = frame
				}
			}
		}
		// The data 200 ms after both are up: the side up first can get
		// the last bits of the other's handshake as data (HST's rate
		// request), and start-stop framing needs idle ones after them.
		if upAt >= 0 && frame == upAt+10 {
			c.tx.Write(msg1)
			a.tx.Write(msg2)
		}
		l.exchange(c.in, a.in, cOut, aOut)
		if connected == 2 && c.tx.Pending() == 0 && a.tx.Pending() == 0 &&
			bytes.Contains(a.got, msg1) && bytes.Contains(c.got, msg2) {
			break
		}
	}
	if connected != 2 {
		t.Fatalf("connected %d of 2", connected)
	}
	if tx, _ := c.p.Rates(); wantTx != 0 && tx != wantTx {
		t.Errorf("caller rate %d, want %d", tx, wantTx)
	}
	// Start-stop data can have bits of the end of the handshake before
	// it (V.FC, HST): the message must be whole after them.
	if !bytes.Contains(a.got, msg1) {
		t.Errorf("answerer got %q", a.got)
	}
	if !bytes.Contains(c.got, msg2) {
		t.Errorf("caller got %q", c.got)
	}
}

// TestGoToGo connects two Go pumps of each modulation.
func TestGoToGo(t *testing.T) {
	cases := []struct {
		id    ID
		noise float64
		rate  int
	}{
		{V21, 0, 300}, {Bell103, 0, 300}, {V22, 0, 1200}, {V22bis, 0, 2400},
		{V22bis, 100, 2400}, {V21, 300, 300},
		{V32bis, 0, 14400}, {V32, 0, 9600}, {V32bis, 30, 14400},
		// V.8, which agrees on V.34
		{V34, 0, 33600},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%v_noise%v", tc.id, tc.noise), func(t *testing.T) {
			runCall(t, tc.id, tc.noise, tc.rate)
		})
	}
}

// BenchmarkData measures one second of a call in data mode, both sides
// (50 frames of 20 ms each): divide by 2 for one call of a PBX. V90 is
// the digital and the analogue modem.
func BenchmarkData(b *testing.B) {
	for _, id := range []ID{V21, V22, V22bis, V32bis, V34, V90, VFC, HST} {
		b.Run(id.String(), func(b *testing.B) { benchData(b, id) })
	}
}

// benchData connects two pumps of id and measures one second of data.
func benchData(b *testing.B, id ID) {
	t := &testing.T{}
	c, a := newEnd(t, id, true), newEnd(t, id, false)
	cOut, aOut := make([]int16, 160), make([]int16, 160)
	for c.st != Connect || a.st != Connect {
		if c.p.Process(c.in, cOut) == Connect {
			c.st = Connect
		}
		if a.p.Process(a.in, aOut) == Connect {
			a.st = Connect
		}
		copy(a.in, cOut)
		copy(c.in, aOut)
	}
	b.ReportAllocs()
	for b.Loop() {
		for range 50 {
			c.p.Process(c.in, cOut)
			a.p.Process(a.in, aOut)
			copy(a.in, cOut)
			copy(c.in, aOut)
		}
	}
}
