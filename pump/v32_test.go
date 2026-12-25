// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// v32Frame is the frame of the V.32 test calls in samples (5 ms): the
// near echo comes back one frame late, within the echo canceller's
// 128 taps.
const v32Frame = 40

// v32Line is a 2-wire test line between two V.32 pumps: each side hears
// the other after a delay, its own signal as a near echo, and white
// noise, all through G.711. With far set, each side also hears its own
// signal farDelay samples late: the echo of the hybrid at the other end
// of the network.
type v32Line struct {
	rng      *rand.Rand
	noise    float64 // the rms of the noise
	echo     float32 // the gain of the near echo
	far      float32 // the gain of the far echo
	farDelay int     // its delay in samples
	// the signals sent, for the far echo: one ring for each side
	sentA, sentC []int16
	sentAt       int
	// the samples on their way, one queue for each direction
	toA, toC []int16
	oct      []byte
}

// newV32Line makes a line.
//
//   - noise: the rms of the noise.
//   - echo: the gain of the near echo.
//   - delay: the delay from side to side in samples (and one frame).
func newV32Line(noise float64, echo float32, delay int) *v32Line {
	return &v32Line{
		rng: rand.New(rand.NewPCG(3, 4)), noise: noise, echo: echo,
		toA: make([]int16, delay), toC: make([]int16, delay), oct: make([]byte, v32Frame),
	}
}

// pass takes the two frames sent and fills the two frames received.
func (l *v32Line) pass(aIn, cIn, aOut, cOut []int16) {
	l.toA = append(l.toA, cOut...)
	l.toC = append(l.toC, aOut...)
	l.mix(aIn, l.toA[:len(aIn)], aOut, l.sentA)
	l.mix(cIn, l.toC[:len(cIn)], cOut, l.sentC)
	l.sentAt += len(aOut)
	l.toA = append(l.toA[:0], l.toA[len(aIn):]...)
	l.toC = append(l.toC[:0], l.toC[len(cIn):]...)
}

// withFarEcho adds a far echo to the line.
//
//   - gain: the gain of the far echo.
//   - delay: its delay in samples.
func (l *v32Line) withFarEcho(gain float32, delay int) *v32Line {
	l.far, l.farDelay = gain, delay
	l.sentA, l.sentC = make([]int16, delay+v32Frame), make([]int16, delay+v32Frame)
	return l
}

// mix makes one received frame from the far signal, the near echo of
// own, the far echo of own (sent keeps own for it) and the noise.
func (l *v32Line) mix(dst, far, own, sent []int16) {
	for i := range dst {
		x := float64(far[i]) + float64(l.echo*float32(own[i]))
		if sent != nil {
			k := l.sentAt + i
			x += float64(l.far * float32(sent[(k+len(sent)-l.farDelay)%len(sent)]))
			sent[k%len(sent)] = own[i]
		}
		if l.noise > 0 {
			x += l.rng.NormFloat64() * l.noise
		}
		dst[i] = int16(max(-32768, min(32767, x)))
	}
	g711.Encode(g711.ULaw, l.oct, dst)
	g711.Decode(g711.ULaw, dst, l.oct)
}

// v32Call is one test call between two V.32 pumps.
type v32Call struct {
	t          *testing.T
	c, a       *end
	cp, ap     *v32Pump
	line       *v32Line
	cOut, aOut []int16
	connected  int
	frame      int
}

// newV32Call makes the two pumps of a V.32 call. cfg, when not nil, can
// change their configuration.
func newV32Call(t *testing.T, id ID, line *v32Line, cfg func(c *Config)) *v32Call {
	k := newLineCall(t, id, line, cfg)
	k.cp, k.ap = k.c.p.(*v32Pump), k.a.p.(*v32Pump)
	return k
}

// newLineCall makes the two pumps of a call of the modulation id on a
// 2-wire line. cfg, when not nil, can change their configuration.
func newLineCall(t *testing.T, id ID, line *v32Line, cfg func(c *Config)) *v32Call {
	k := &v32Call{t: t, line: line, cOut: make([]int16, v32Frame), aOut: make([]int16, v32Frame)}
	mk := func(caller bool) *end {
		e := &end{in: make([]int16, v32Frame)}
		e.rx.Deliver = func(b byte) { e.got = append(e.got, b) }
		c := Config{ID: id, Caller: caller, Source: &e.tx, Sink: &e.rx, Timeout: 30, Runtime: &Runtime{}}
		if cfg != nil {
			cfg(&c)
		}
		if testing.Verbose() {
			side := "A"
			if caller {
				side = "C"
			}
			c.Log = func(f string, args ...any) { t.Logf(side+" "+f, args...) }
		}
		p, err := New(c)
		if err != nil {
			t.Fatal(err)
		}
		e.p = p
		return e
	}
	k.c, k.a = mk(true), mk(false)
	return k
}

// framesPerSec is the number of frames in a second.
const framesPerSec = 8000 / v32Frame

// step runs one frame of the call. It fails the test on an error.
func (k *v32Call) step() {
	k.frame++
	for _, x := range []struct {
		e   *end
		out []int16
	}{{k.c, k.cOut}, {k.a, k.aOut}} {
		switch st := x.e.p.Process(x.e.in, x.out); st {
		case Error, ChangeDP:
			k.t.Fatalf("%s %v: status %v at %d ms", side(x.e == k.c), x.e.p.Name(), st, k.frame*1000/framesPerSec)
		case Connect:
			k.connected++
			x.e.st = Connect
		}
	}
	k.line.pass(k.a.in, k.c.in, k.aOut, k.cOut)
}

// connect runs the call until both pumps connect.
func (k *v32Call) connect() {
	for k.connected < 2 {
		if k.frame > framesPerSec*30 {
			k.t.Fatalf("connected %d of 2 after 30 s", k.connected)
		}
		k.step()
	}
}

// exchange sends a message each way and runs the call until both
// arrive, then checks them.
func (k *v32Call) exchange(n int) {
	k.t.Helper()
	msg1 := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog. "), n)
	msg2 := bytes.Repeat([]byte("0123456789abcdefghijklmnopqrstuvwxyz\r\n"), n)
	k.c.got, k.a.got = nil, nil
	k.c.tx.Write(msg1)
	k.a.tx.Write(msg2)
	for end := k.frame + framesPerSec*20; k.frame < end; {
		k.step()
		if k.c.tx.Pending() == 0 && k.a.tx.Pending() == 0 &&
			len(k.a.got) >= len(msg1) && len(k.c.got) >= len(msg2) {
			break
		}
	}
	if !bytes.Equal(k.a.got, msg1) {
		k.t.Errorf("answerer got %d bytes, want %d: %q", len(k.a.got), len(msg1), k.a.got[:min(len(k.a.got), 60)])
	}
	if !bytes.Equal(k.c.got, msg2) {
		k.t.Errorf("caller got %d bytes, want %d: %q", len(k.c.got), len(msg2), k.c.got[:min(len(k.c.got), 60)])
	}
}

// rates checks the rates of both sides.
func (k *v32Call) rates(want int) {
	k.t.Helper()
	ct, cr := k.c.p.Rates()
	at, ar := k.a.p.Rates()
	if ct != want || cr != want || at != want || ar != want {
		k.t.Errorf("rates caller %d/%d, answerer %d/%d, want %d", ct, cr, at, ar, want)
	}
}

// TestV32 runs V.32 and V.32bis calls on lines with an echo, noise and
// a delay, with each rate.
func TestV32(t *testing.T) {
	cases := []struct {
		name  string
		id    ID
		noise float64
		echo  float32
		rate  int
		cfg   func(c *Config)
		noTCM bool
	}{
		{"clean", V32bis, 0, 0, 14400, nil, false},
		{"echo", V32bis, 0, 0.3, 14400, nil, false},
		{"noise 40 dB", V32bis, 20, 0.2, 14400, nil, false},
		{"noise 30 dB", V32bis, 63, 0.2, 14400, nil, false},
		{"noise 23 dB", V32bis, 140, 0.2, 14400, nil, false},
		{"noise 20 dB", V32bis, 200, 0, 12000, nil, false},
		{"noise 17 dB", V32bis, 280, 0, 9600, nil, false},
		{"max 12000", V32bis, 0, 0.1, 12000, func(c *Config) { c.MaxRate = 12000 }, false},
		{"max 7200", V32bis, 0, 0.1, 7200, func(c *Config) { c.MaxRate = 7200 }, false},
		{"max 4800", V32bis, 0, 0.1, 4800, func(c *Config) { c.MaxRate = 4800 }, false},
		{"V.32", V32, 20, 0.1, 9600, nil, false},
		{"V.32 no trellis", V32, 20, 0.1, 9600, nil, true},
		{"V.32 4800", V32, 0, 0.1, 4800, func(c *Config) { c.MaxRate = 4800 }, false},
		{"terbo clean", V32Terbo, 0, 0.1, 19200, nil, false},
		{"terbo 40 dB", V32Terbo, 20, 0.2, 19200, nil, false},
		{"terbo 27 dB", V32Terbo, 90, 0.2, 16800, nil, false},
		{"terbo 23 dB", V32Terbo, 140, 0.2, 14400, nil, false},
		{"terbo max 16800", V32Terbo, 0, 0.1, 16800, func(c *Config) { c.MaxRate = 16800 }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newV32Call(t, tc.id, newV32Line(tc.noise, tc.echo, 160), tc.cfg)
			if tc.noTCM {
				k.cp.noTCM, k.ap.noTCM = true, true
				k.cp.caps, k.ap.caps = k.cp.offeredCaps(), k.ap.offeredCaps()
			}
			k.connect()
			k.rates(tc.rate)
			if tc.noTCM && !k.cp.txRate.uncoded() {
				t.Errorf("rate %04X has the trellis code", k.cp.txRate.bits)
			}
			k.exchange(10)
			if tc.echo > 0 && tc.noise <= 140 && k.cp.ec.Off() {
				t.Errorf("the caller's echo canceller is off")
			}
		})
	}
}

// TestV32FarEcho runs V.32bis on a line with a near echo and a far
// echo of -15 dB, 200 ms late: the far echo canceller of each side must
// find the far echo and take it away, and the near canceller must stay
// on, for data at 14400 bit/s. (Without the far canceller the call
// fails on this line.)
func TestV32FarEcho(t *testing.T) {
	k := newV32Call(t, V32bis, newV32Line(5, 0.3, 160).withFarEcho(0.18, 1600), nil)
	k.connect()
	k.rates(14400)
	for _, p := range []*v32Pump{k.cp, k.ap} {
		if !p.fec.FarOn || p.fec.Bypass || p.ec.Off() {
			t.Errorf("%s: far echo found %v, far canceller off %v, near canceller off %v",
				side(p.caller), p.fec.FarOn, p.fec.Bypass, p.ec.Off())
		}
	}
	k.exchange(10)
}

// TestV32Renegotiate runs a rate renegotiation and a retrain in data,
// started by either side, and sends data after each.
func TestV32Renegotiate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller bool
		retr   bool
		rate   int
	}{
		{"caller renegotiates", true, false, 9600},
		{"answerer renegotiates", false, false, 9600},
		{"caller retrains", true, true, 14400},
		{"answerer retrains", false, true, 14400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newV32Call(t, V32bis, newV32Line(20, 0.2, 160), nil)
			p := k.ap
			if tc.caller {
				p = k.cp
			}
			if tc.retr {
				p.retrainAt = p.ms(1000)
			} else {
				p.renegAt, p.renegTo = p.ms(1000), 9600
			}
			k.connect()
			k.rates(14400)
			k.exchange(4)
			// Past the renegotiation or retrain.
			for range framesPerSec * 8 {
				k.step()
			}
			if tc.retr && (k.cp.retrains != 1 || k.ap.retrains != 1) {
				t.Errorf("retrains: caller %d, answerer %d", k.cp.retrains, k.ap.retrains)
			}
			if !tc.retr && (k.cp.renegs != 1 || k.ap.renegs != 1) {
				t.Errorf("renegotiations: caller %d, answerer %d", k.cp.renegs, k.ap.renegs)
			}
			if !k.cp.inData() || !k.ap.inData() {
				t.Fatalf("not in data: caller state %d, answerer %d", k.cp.state, k.ap.state)
			}
			k.rates(tc.rate)
			k.exchange(10)
		})
	}
}

// TestZyX runs calls in ZyXEL's ZyX modes: each rate, and the peer
// markers of S115 1 between ZyX, V.32bis and a modem without them.
func TestZyX(t *testing.T) {
	// peer sets S115 1 on the sides that the test names.
	peer := func(caller, answerer bool) func(c *Config) {
		return func(c *Config) { c.ZyxPeer = (c.Caller && caller) || (!c.Caller && answerer) }
	}
	cases := []struct {
		name   string
		id, ai ID // the caller's and the answerer's modulations
		noise  float64
		rate   int
		cfg    func(c *Config)
		dp     ID // the modulation that came up
	}{
		{"clean", ZyX, ZyX, 0, 19200, nil, ZyX},
		{"40 dB", ZyX, ZyX, 20, 19200, nil, ZyX},
		{"27 dB", ZyX, ZyX, 100, 16800, nil, ZyX},
		{"23 dB", ZyX, ZyX, 140, 14400, nil, ZyX},
		{"20 dB", ZyX, ZyX, 200, 12000, nil, ZyX},
		{"max 16800", ZyX, ZyX, 0, 16800, func(c *Config) { c.MaxRate = 16800 }, ZyX},
		{"max 9600", ZyX, ZyX, 0, 9600, func(c *Config) { c.MaxRate = 9600 }, ZyX},
		{"max 7200", ZyX, ZyX, 0, 7200, func(c *Config) { c.MaxRate = 7200 }, ZyX},
		{"markers", ZyX, ZyX, 20, 19200, peer(true, true), ZyX},
		{"markers V.32bis", V32bis, V32bis, 20, 19200, peer(true, true), ZyX},
		{"caller markers only", ZyX, V32bis, 20, 14400, peer(true, false), V32bis},
		{"answerer markers only", V32bis, ZyX, 20, 14400, peer(false, true), V32bis},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newV32Call(t, tc.id, newV32Line(tc.noise, 0.2, 160), func(c *Config) {
				if !c.Caller {
					c.ID = tc.ai
				}
				if tc.cfg != nil {
					tc.cfg(c)
				}
			})
			k.connect()
			k.rates(tc.rate)
			for _, p := range []*v32Pump{k.cp, k.ap} {
				id := p.id
				if s := p.Stats().ID; s != 0 {
					id = s
				}
				if id != tc.dp {
					t.Errorf("%s: %v came up, want %v", side(p.caller), id, tc.dp)
				}
			}
			k.exchange(10)
		})
	}
}

// TestZyXRetrain runs a retrain and a rate renegotiation in ZyX, and
// sends data after each.
func TestZyXRetrain(t *testing.T) {
	for _, tc := range []struct {
		name string
		retr bool
		rate int
	}{
		{"renegotiation", false, 12000},
		{"retrain", true, 19200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newV32Call(t, ZyX, newV32Line(20, 0.2, 160), nil)
			if tc.retr {
				k.cp.retrainAt = k.cp.ms(1000)
			} else {
				k.ap.renegAt, k.ap.renegTo = k.ap.ms(1000), 12000
			}
			k.connect()
			k.rates(19200)
			k.exchange(4)
			for range framesPerSec * 8 {
				k.step()
			}
			if !k.cp.inData() || !k.ap.inData() {
				t.Fatalf("not in data: caller state %d, answerer %d", k.cp.state, k.ap.state)
			}
			k.rates(tc.rate)
			k.exchange(10)
		})
	}
}
