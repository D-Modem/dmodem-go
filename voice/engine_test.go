// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package voice

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/cid"
	"github.com/D-Modem/dmodem-go/dsp"
)

// dteBuf is the DTE's side of a test: the octets that it sends.
type dteBuf struct{ b []byte }

// Next gives the next octet of b.
func (d *dteBuf) Next() (byte, bool) {
	if len(d.b) == 0 {
		return 0, false
	}
	c := d.b[0]
	d.b = d.b[1:]
	return c, true
}

// rig is an engine with its settings, its DTE, and what it gave.
type rig struct {
	set  Settings
	e    *Engine
	dte  dteBuf
	got  bytes.Buffer // the octets to the DTE
	sent []int16      // the samples to the line
	st   []Status     // the statuses, in turn
}

// newRig returns a rig at 8000 Hz with 16-bit linear samples. It takes
// the OK of the start.
func newRig(t *testing.T) *rig {
	r := &rig{set: Settings{CML: 129, Rate: 8000}}
	r.e = NewEngine(8000, &r.set)
	r.run(nil, 160)
	if len(r.st) != 1 || r.st[0] != StatusOK {
		t.Fatalf("start: %v", r.st)
	}
	r.reset()
	return r
}

// reset forgets what the rig got.
func (r *rig) reset() { r.got.Reset(); r.sent, r.st = nil, nil }

// run gives x (padded with silence to n samples at least) to the engine,
// 160 samples at a time.
func (r *rig) run(x []int16, n int) {
	x = append(x, make([]int16, max(0, n-len(x)))...)
	out := make([]int16, 160)
	for k := 0; k < len(x); k += 160 {
		in := make([]int16, 160)
		copy(in, x[k:])
		b, st := r.e.Process(in, out, &r.dte)
		r.got.Write(b)
		r.sent = append(r.sent, out...)
		if st != StatusNone {
			r.st = append(r.st, st)
		}
	}
}

// tone returns ms of the tones f at amplitude a each, at 8000 Hz.
func tone(ms int, a float64, f ...float64) []int16 {
	x := make([]int16, ms*8)
	for i := range x {
		v := 0.0
		for _, g := range f {
			v += a * math.Sin(2*math.Pi*g*float64(i)/8000)
		}
		x[i] = int16(v)
	}
	return x
}

// TestEngineRx checks the receive state: CONNECT, then the samples of
// the line in 16-bit linear, a <DLE> doubled, and the end on an octet
// from the DTE with <DLE><ETX> and OK.
func TestEngineRx(t *testing.T) {
	r := newRig(t)
	r.e.Command(CmdRx)
	x := make([]int16, 320)
	for i := range x {
		x[i] = int16(i * 3)
	}
	x[200] = 0x1010
	r.run(x, 320)
	if len(r.st) != 1 || r.st[0] != StatusConnect {
		t.Fatalf("statuses %v", r.st)
	}
	// The first block is the CONNECT's: the samples start with the
	// second.
	var want []byte
	for _, v := range x[160:] {
		b := []byte{byte(v), byte(uint16(v) >> 8)}
		for _, c := range b {
			want = append(want, c)
			if c == DLE {
				want = append(want, DLE)
			}
		}
	}
	if !bytes.Equal(r.got.Bytes(), want) {
		t.Fatalf("got % X\nwant % X", r.got.Bytes()[:16], want[:16])
	}
	r.reset()
	r.dte.b = []byte{'x'}
	r.run(nil, 160)
	if b := r.got.Bytes(); !bytes.HasSuffix(b, []byte{DLE, ETX}) || len(r.st) != 1 || r.st[0] != StatusOK {
		t.Fatalf("end: % X, %v", b[len(b)-4:], r.st)
	}
}

// TestEngineTx checks the transmit state: the DTE's samples to the line
// (<DLE><DLE> an octet 0x10), an underrun as silence, and <DLE><ETX>
// ending it with OK.
func TestEngineTx(t *testing.T) {
	r := newRig(t)
	r.e.Command(CmdTx)
	var in []byte
	var want []int16
	for i := range 300 {
		v := int16(i*7 - 1000)
		if i == 5 {
			v = 0x1010
		}
		want = append(want, v)
		for _, c := range []byte{byte(v), byte(uint16(v) >> 8)} {
			in = append(in, c)
			if c == DLE {
				in = append(in, DLE)
			}
		}
	}
	r.dte.b = append(in, DLE, ETX)
	r.run(nil, 480)
	if len(r.st) != 2 || r.st[0] != StatusConnect || r.st[1] != StatusOK {
		t.Fatalf("statuses %v", r.st)
	}
	// At the same rate, the line sample n is the DTE sample n-1.
	for n := 1; n < 300; n++ {
		if r.sent[n] != want[n-1] {
			t.Fatalf("sample %d: %d, want %d", n, r.sent[n], want[n-1])
		}
	}
	for _, v := range r.sent[302:] {
		if v != 0 {
			t.Fatal("no silence after the end")
		}
	}
}

// TestEngineDuplex checks that in the duplex state <DLE><ETX> is passed
// over and <DLE>^ ends both ways, with <DLE><ETX> to the DTE.
func TestEngineDuplex(t *testing.T) {
	r := newRig(t)
	r.e.Command(CmdDuplex)
	r.dte.b = []byte{1, 0, DLE, ETX, 2, 0}
	r.run(nil, 320)
	if len(r.st) != 1 || !r.e.Streaming() {
		t.Fatalf("<DLE><ETX> ended it: %v", r.st)
	}
	r.reset()
	r.dte.b = []byte{DLE, '^'}
	r.run(nil, 160)
	if !bytes.HasSuffix(r.got.Bytes(), []byte{DLE, ETX}) || len(r.st) != 1 || r.st[0] != StatusOK || r.e.Streaming() {
		t.Fatalf("end: %v, streaming %v", r.st, r.e.Streaming())
	}
}

// TestEngineRates checks the resampling: 11025 samples a second from the
// DTE and to the DTE for 8000 of the line.
func TestEngineRates(t *testing.T) {
	r := newRig(t)
	r.set.Rate = 11025
	r.e.Command(CmdRx)
	r.run(tone(1020, 3000, 440), 8160)
	if n := r.got.Len() / 2; n < 11000 || n > 11050 {
		t.Fatalf("rx: %d samples for 1 s", n)
	}
	r.e.Command(CmdTx)
	r.reset()
	r.dte.b = make([]byte, 2*11025)
	r.run(nil, 8160)
	if len(r.dte.b) > 2*100 {
		t.Fatalf("tx: %d octets left of 1 s", len(r.dte.b))
	}
}

// TestEngineTones checks a beep of two tones and a DTMF digit of +VTS:
// their time, OK at the end, and the digit that a detector hears.
func TestEngineTones(t *testing.T) {
	r := newRig(t)
	r.set.Tone1, r.set.Tone2, r.set.ToneTime = 1000, 0, 10
	r.e.Command(CmdBeep)
	r.run(nil, 960)
	if len(r.st) != 1 || r.st[0] != StatusOK {
		t.Fatalf("beep: %v", r.st)
	}
	// (the last sample of the tone: 1000 Hz is 0 at each fourth)
	on := 0
	for i, v := range r.sent {
		if v != 0 {
			on = i + 1
		}
	}
	if on < 795 || on > 800 {
		t.Fatalf("beep: %d samples on", on)
	}
	r.reset()
	r.set.DTMF, r.set.ToneTime = '7', 10
	r.e.Command(CmdDTMF)
	r.run(nil, 1120)
	var d dsp.DtmfDetect
	d.Init(8000, 205)
	key := byte(0)
	for _, v := range r.sent {
		if d.Sample(float32(v)) == dsp.DtmfOn {
			key = d.Key
		}
	}
	if key != '7' || len(r.st) != 1 {
		t.Fatalf("dtmf: key %q, %v", key, r.st)
	}
	// A key that is not DTMF: OK at once.
	r.reset()
	r.set.DTMF = 'x'
	r.e.Command(CmdDTMF)
	r.run(nil, 160)
	if len(r.st) != 1 || r.st[0] != StatusOK {
		t.Fatalf("bad key: %v", r.st)
	}
}

// TestEngineEvents checks the events of the line in the command state:
// DTMF with its repeats and its end, a busy tone, an answer tone, and a
// fax machine's CNG.
func TestEngineEvents(t *testing.T) {
	r := newRig(t)
	var g dsp.DtmfGen
	g.Set('5', 8000, false)
	x := make([]int16, 1600) // 200 ms of '5'
	for i := range x {
		x[i] = int16(g.Next())
	}
	r.run(x, 2400)
	got := r.got.String()
	if !strings.HasPrefix(got, "\x105\x105") || !strings.HasSuffix(got, "\x10~") {
		t.Fatalf("dtmf: %q", got)
	}

	cases := []struct {
		name string
		x    []int16
		want string
	}{
		{"busy", nil, "\x10b"},
		{"answer", tone(1000, 3000, 2100), "\x10a"},
		{"bell answer", tone(1000, 3000, 2225), "\x10f"},
		{"cng", append(tone(500, 3000, 1100), make([]int16, 4000)...), "\x10c"},
	}
	for range 4 {
		cases[0].x = append(cases[0].x, tone(500, 3000, 480, 620)...)
		cases[0].x = append(cases[0].x, make([]int16, 4000)...)
	}
	for _, c := range cases {
		r := newRig(t)
		r.run(c.x, len(c.x)+800)
		if r.got.String() != c.want {
			t.Errorf("%s: %q, want %q", c.name, r.got.String(), c.want)
		}
	}
}

// TestEngineType2 is TEST(Core, CallerIdOnTheCall) of the C++ modem at
// the level of the engine: the CPE alerting signal, our DTMF A after
// it, then the FSK message, reported as a <DLE>X packet; with caller
// ID off, no acknowledgement.
func TestEngineType2(t *testing.T) {
	cas := append(tone(80, 4000, 2130, 2750), make([]int16, 1600)...)
	msg := cid.Signal(cid.Build(cid.TypeMDMF, cid.Param{Type: cid.ParamNumber, Value: "5551000"},
		cid.Param{Type: cid.ParamName, Value: "BOB"}), cid.Bell202Mark, cid.Bell202Space)
	key := func(x []int16) byte {
		var d dsp.DtmfDetect
		d.Init(8000, 205)
		for _, v := range x {
			if d.Sample(float32(v)) == dsp.DtmfOn {
				return d.Key
			}
		}
		return ' '
	}
	for _, format := range []int{1, 0} {
		r := newRig(t)
		r.set.CID = format
		r.run(cas, len(cas))
		k := key(r.sent)
		r.reset()
		r.run(msg, len(msg))
		got := r.got.String()
		if format == 1 && (k != 'A' || !strings.Contains(got, "\x10XNMBR = 5551000\r\nNAME = BOB\r\n\x10.")) {
			t.Errorf("on: key %q, report %q", k, got)
		}
		if format == 0 && (k != ' ' || got != "") {
			t.Errorf("off: key %q, report %q", k, got)
		}
	}
}

// BenchmarkEngine runs one second of the duplex state with the
// detectors of the events.
func BenchmarkEngine(b *testing.B) {
	set := Settings{CML: 129, Rate: 8000}
	in, out := tone(20, 3000, 440), make([]int16, 160)
	var dte dteBuf
	e := NewEngine(8000, &set)
	e.Command(CmdDuplex)
	b.ResetTimer()
	for range b.N {
		for range 50 {
			dte.b = make([]byte, 320)
			e.Process(in, out, &dte)
		}
	}
}
