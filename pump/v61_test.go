// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// testVoice is a voice path for the tests: a sine (or silence) on the
// microphone, and the far speech recorded.
type testVoice struct {
	hz   float64 // the microphone's tone, 0 for silence
	ph   float64
	open bool
	ear  []int16
}

// VoiceState records the state of the voice channel.
func (v *testVoice) VoiceState(on bool) { v.open = on }

// Mic gives the tone at about -10 dB of full scale.
func (v *testVoice) Mic(pcm []int16) int {
	for i := range pcm {
		if v.hz > 0 {
			pcm[i] = int16(10000 * math.Sin(v.ph))
			v.ph += 2 * math.Pi * v.hz / 8000
		} else {
			pcm[i] = 0
		}
	}
	return len(pcm)
}

// Ear records the far speech.
func (v *testVoice) Ear(pcm []int16) { v.ear = append(v.ear, pcm...) }

// toneShare returns the share of the power of the last second of the
// far speech that is in the tone hz.
func (v *testVoice) toneShare(hz float32) float64 {
	x := v.ear[max(0, len(v.ear)-8000):]
	if len(x) == 0 {
		return 0
	}
	var g dsp.Goertzel
	g.Init(hz, len(x), 8000)
	var e float64
	for _, s := range x {
		g.Run(float32(s))
		e += float64(s) * float64(s)
	}
	if e == 0 {
		return 0
	}
	return float64(g.Power) / (e / float64(len(x)))
}

// v61Pumps returns the two V.61 pumps of a call.
func v61Pumps(k *v32Call) (c, a *v61Pump) { return k.c.p.(*v61Pump), k.a.p.(*v61Pump) }

// newV61Call makes a V.61 call on a line with the noise rms noise.
// voice, when not nil, gives each side's voice path; set, when not nil,
// changes the pumps before the call starts.
func newV61Call(t *testing.T, noise float64, voice func(caller bool) VoicePath, set func(c, a *v61Pump)) *v32Call {
	k := newLineCall(t, V61, newV32Line(noise, 0.2, 160), func(c *Config) {
		if voice != nil {
			c.Voice = voice(c.Caller)
		}
	})
	if set != nil {
		set(v61Pumps(k))
	}
	return k
}

// TestV61Data runs V.61 calls without a voice path (data alone) on
// lines with an echo and noise, at each symbol rate, and checks the
// rate.
func TestV61Data(t *testing.T) {
	for _, tc := range []struct {
		name  string
		noise float64
		w2800 bool
		max   int
		rate  int
	}{
		{"clean", 0, false, 0, 14400},
		{"noise 30 dB", 63, false, 0, 14400},
		{"noise 22 dB", 160, false, 0, 9600},
		{"2800 baud", 20, true, 0, 14400},
		{"max 7200", 20, false, 7200, 7200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newLineCall(t, V61, newV32Line(tc.noise, 0.2, 160), func(c *Config) { c.MaxRate = tc.max })
			cp, ap := v61Pumps(k)
			cp.want2800 = tc.w2800
			k.connect()
			if tc.rate != 9600 {
				k.rates(tc.rate)
			} else if tx, _ := k.c.p.Rates(); tx < 9600 || tx > 12000 {
				t.Errorf("caller rate %d", tx)
			}
			want := 3000
			if tc.w2800 {
				want = 2800
			}
			if cp.baud != want || ap.baud != want {
				t.Errorf("symbol rates %d, %d, want %d", cp.baud, ap.baud, want)
			}
			k.exchange(10)
		})
	}
}

// TestV61Voice runs V.61 calls with a tone on each microphone: data at
// 4800 bit/s, and each side hears the other's tone, at both symbol
// rates.
func TestV61Voice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		noise float64
		w2800 bool
		share float64 // the least share of the far tone in the speech
	}{
		{"30 dB", 63, false, 0.85},
		// (G.711's own noise comes on top of the line's here.)
		{"20 dB", 200, false, 0.8},
		{"2800 baud", 63, true, 0.85},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vc, va := &testVoice{hz: 440}, &testVoice{hz: 700}
			k := newV61Call(t, tc.noise, func(caller bool) VoicePath {
				if caller {
					return vc
				}
				return va
			}, func(c, a *v61Pump) { c.want2800 = tc.w2800 })
			k.connect()
			k.rates(4800)
			k.exchange(4)
			for range framesPerSec * 2 {
				k.step()
			}
			if !vc.open || !va.open {
				t.Fatalf("voice open: caller %v, answerer %v", vc.open, va.open)
			}
			sc, sa := vc.toneShare(700), va.toneShare(440)
			t.Logf("far tone shares: caller %.3f, answerer %.3f", sc, sa)
			if sc < tc.share || sa < tc.share {
				t.Errorf("far tone shares: caller %.3f, answerer %.3f", sc, sa)
			}
		})
	}
}

// TestV61SilenceDataAlone gives the answerer a silent microphone: it
// sends data alone between the caller's speech frames, so the caller
// receives much faster than the 4800 bit/s of the connection, and
// hears nothing of a tone.
func TestV61SilenceDataAlone(t *testing.T) {
	vc, va := &testVoice{hz: 440}, &testVoice{}
	k := newV61Call(t, 10, func(caller bool) VoicePath {
		if caller {
			return vc
		}
		return va
	}, nil)
	k.connect()
	k.exchange(30)
	cp, ap := v61Pumps(k)
	if ap.framesD < 4*ap.framesAD {
		t.Errorf("answerer frames: %d with speech, %d data alone", ap.framesAD, ap.framesD)
	}
	if cp.framesD > cp.framesAD/10 {
		t.Errorf("caller frames: %d with speech, %d data alone", cp.framesAD, cp.framesD)
	}
	if s := va.toneShare(440); s < 0.85 {
		t.Errorf("answerer hears the caller's tone at %.2f", s)
	}
}

// TestV61Control sends the bits marked * in Table 6 inverted, with
// speech one way and data alone the other: the receivers do not check
// them (Note 4), so no control segment fails and there is no retrain.
func TestV61Control(t *testing.T) {
	vc, va := &testVoice{hz: 440}, &testVoice{}
	k := newV61Call(t, 10, func(caller bool) VoicePath {
		if caller {
			return vc
		}
		return va
	}, func(c, a *v61Pump) { c.ctAlt, a.ctAlt = true, true })
	k.connect()
	k.exchange(20)
	cp, ap := v61Pumps(k)
	if cp.retrains+ap.retrains != 0 || cp.rxBadCtrl+ap.rxBadCtrl != 0 {
		t.Errorf("retrains %d %d, bad control segments %d %d", cp.retrains, ap.retrains, cp.rxBadCtrl, ap.rxBadCtrl)
	}
}

// TestV61Words runs the rate signal's cases: B13 and B14 of word 1 set
// (ignored in reception, Note 1 of Table 10), and an R3 with all the
// common rates (the caller takes the fastest).
func TestV61Words(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(c, a *v61Pump)
	}{
		{"reserved bits", func(c, a *v61Pump) { c.reservedTest, a.reservedTest = true, true }},
		{"R3 with all rates", func(c, a *v61Pump) { a.r3All = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := newV61Call(t, 10, nil, tc.set)
			k.connect()
			k.rates(14400)
			k.exchange(4)
		})
	}
}

// TestV61Cleardown has the caller's R2 call for a cleardown: the
// answerer trains again with an R3 that calls for one too, and neither
// connects.
func TestV61Cleardown(t *testing.T) {
	var mu sync.Mutex
	var log strings.Builder
	k := newLineCall(t, V61, newV32Line(10, 0.2, 160), func(c *Config) {
		c.Log = func(f string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			log.WriteString(strings.TrimSpace(fmt.Sprintf(f, args...)) + "\n")
		}
	})
	cp, _ := v61Pumps(k)
	cp.clearTest = true
	ends := 0
	for i := 0; i < framesPerSec*20 && ends < 2; i++ {
		for _, x := range []struct {
			e   *end
			out []int16
		}{{k.c, k.cOut}, {k.a, k.aOut}} {
			if x.e.st == Error {
				continue
			}
			switch st := x.e.p.Process(x.e.in, x.out); st {
			case Connect:
				t.Fatalf("%s connected", side(x.e == k.c))
			case Error:
				x.e.st = Error
				ends++
			}
		}
		k.line.pass(k.a.in, k.c.in, k.aOut, k.cOut)
	}
	if ends != 2 {
		t.Fatalf("%d of 2 ended", ends)
	}
	for _, want := range []string{"no common rate in 0991: cleardown", "R3 0991: cleardown"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("no %q in the log", want)
		}
	}
}

// TestV61Renegotiate runs a rate renegotiation and a retrain in data,
// started by either side, and sends data after each.
func TestV61Renegotiate(t *testing.T) {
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
			k := newV61Call(t, 10, nil, nil)
			cp, ap := v61Pumps(k)
			p := ap
			if tc.caller {
				p = cp
			}
			if tc.retr {
				p.retrainAt = p.ms(1000)
			} else {
				p.renegAt, p.renegTo = p.ms(1000), 9600
			}
			k.connect()
			k.rates(14400)
			k.exchange(4)
			for range framesPerSec * 8 {
				k.step()
			}
			if tc.retr && (cp.retrains != 1 || ap.retrains != 1) {
				t.Errorf("retrains: caller %d, answerer %d", cp.retrains, ap.retrains)
			}
			if !tc.retr && (cp.renegs != 1 || ap.renegs != 1 || cp.retrains+ap.retrains != 0) {
				t.Errorf("renegotiations %d %d, retrains %d %d", cp.renegs, ap.renegs, cp.retrains, ap.retrains)
			}
			if !cp.inData() || !ap.inData() {
				t.Fatalf("not in data: caller state %d, answerer %d", cp.state, ap.state)
			}
			k.rates(tc.rate)
			k.exchange(10)
		})
	}
}

// TestV61Audio sends a tone through the audio path at each symbol rate
// alone (no line): the speech comes back with its tone.
func TestV61Audio(t *testing.T) {
	for _, baud := range []int{3000, 2800} {
		var tx dsp.V61AudioTx
		var rx dsp.V61AudioRx
		tx.Init(baud)
		rx.Init(baud)
		v := &testVoice{hz: 1000}
		var in [1]int16
		var out [4]int16
		for range baud * 2 {
			for n := tx.Wanted(); n > 0; n-- {
				v.Mic(in[:])
				tx.Push(in[0])
			}
			n := rx.Push(tx.Next(), out[:])
			v.Ear(out[:n])
		}
		if s := v.toneShare(1000); s < 0.95 {
			t.Errorf("%d baud: tone share %.3f", baud, s)
		}
		if n := len(v.ear); n < 15900 || n > 16000 {
			t.Errorf("%d baud: %d samples out of 2 s", baud, n)
		}
	}
}

// BenchmarkV61Data measures one second of a V.61 call in data mode with
// speech, both sides.
func BenchmarkV61Data(b *testing.B) {
	vc, va := &testVoice{hz: 440}, &testVoice{hz: 700}
	k := newV61Call(&testing.T{}, 10, func(caller bool) VoicePath {
		if caller {
			return vc
		}
		return va
	}, nil)
	k.connect()
	b.ResetTimer()
	for range b.N {
		for range framesPerSec {
			k.step()
		}
	}
}
