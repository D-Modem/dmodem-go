// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// toneVoice is a voice path of the Go modem for the tests: a tone on
// the microphone, and the far speech recorded.
type toneVoice struct {
	hz   float64
	ph   float64
	open bool
	ear  []int16
}

// VoiceState records the state of the voice channel.
func (v *toneVoice) VoiceState(on bool) { v.open = on }

// Mic gives the tone, as loud as the C++ peer's.
func (v *toneVoice) Mic(pcm []int16) int {
	for i := range pcm {
		pcm[i] = int16(math.Round(8000 * math.Sin(v.ph)))
		v.ph = math.Mod(v.ph+2*math.Pi*v.hz/8000, 2*math.Pi)
	}
	return len(pcm)
}

// Ear records the far speech.
func (v *toneVoice) Ear(pcm []int16) { v.ear = append(v.ear, pcm...) }

// share returns the share of the power of the last second of the far
// speech that is in the tone hz.
func (v *toneVoice) share(hz float64) float64 {
	x := v.ear[max(0, len(v.ear)-8000):]
	var c, s, all float64
	for i, y := range x {
		a := 2 * math.Pi * hz * float64(i) / 8000
		c += float64(y) * math.Cos(a)
		s += float64(y) * math.Sin(a)
		all += float64(y) * float64(y)
	}
	if all == 0 {
		return 0
	}
	return 2 * (c*c + s*s) / float64(len(x)) / all
}

// earRe finds the C++ peer's reports of the far speech.
var earRe = regexp.MustCompile(`(?m)^EAR ([0-9.]+)$`)

// TestPeerV61 runs V.61 between the Go modem and the C++ modem, each as
// the caller and as the answerer: data alone (no voice path) at the
// rate of the line, and voice plus data with a tone on each microphone
// (4800 bit/s, each side hears the other's tone). Then the caller's
// text at the answerer and the answerer's at the caller.
func TestPeerV61(t *testing.T) {
	for _, voice := range []bool{false, true} {
		for _, goCalls := range []bool{true, false} {
			name := "C++ calls"
			if goCalls {
				name = "Go calls"
			}
			if voice {
				name += ", voice"
			}
			t.Run(name, func(t *testing.T) {
				var opts []string
				gv := &toneVoice{hz: 440}
				if voice {
					opts = []string{"-V", "700,440"}
				}
				c := newPeerCallWith(t, pump.V61, pump.V61, goCalls, `\N3`, opts, func(cfg *dmodem.Config) {
					if voice {
						cfg.Voice = gv
					}
				})
				c.until(30, func() bool { return c.online && c.p.connectLine() != "" })
				line := c.p.connectLine()
				t.Logf("C++: %s", line)
				want := "14400 14400"
				if voice {
					want = "4800 4800"
				}
				if !strings.HasSuffix(line, want) {
					t.Errorf("C++ connect %q, want the rates %s", line, want)
				}
				callWrite := func(s string) { c.m.Write([]byte(s)) }
				ansWrite := func(s string) { c.p.dte.Write([]byte(s)) }
				callGot := func() string { return string(c.toGo) }
				ansGot := func() string { return string(c.toCpp) }
				if !goCalls {
					callWrite, ansWrite = ansWrite, callWrite
					callGot, ansGot = ansGot, callGot
				}
				callWrite("hello answerer\r\n")
				c.until(10, func() bool { return strings.Contains(ansGot(), "hello answerer") })
				ansWrite("hello caller\r\n")
				c.until(10, func() bool { return strings.Contains(callGot(), "hello caller") })
				if !voice {
					return
				}
				c.run(3)
				if !gv.open || !strings.Contains(c.p.logText(), "VOICE ON") {
					t.Fatalf("voice open: Go %v, C++ %v", gv.open, strings.Contains(c.p.logText(), "VOICE ON"))
				}
				if s := gv.share(700); s < 0.85 {
					t.Errorf("Go hears the C++ tone at %.3f", s)
				}
				m := earRe.FindAllStringSubmatch(c.p.logText(), -1)
				if len(m) == 0 {
					t.Fatalf("no EAR report of the C++ peer")
				}
				if s, _ := strconv.ParseFloat(m[len(m)-1][1], 64); s < 0.85 {
					t.Errorf("C++ hears the Go tone at %.3f", s)
				}
			})
		}
	}
}

// TestPeerV61Renegotiate has the C++ modem renegotiate the rate down to
// 9600 bit/s in data (clause 11), as the caller and as the answerer:
// the Go modem hears its preamble and answers it without a retrain, and
// the text goes both ways after it.
func TestPeerV61Renegotiate(t *testing.T) {
	for _, goCalls := range []bool{true, false} {
		name, who := "C++ calls", "c"
		if goCalls {
			name, who = "Go calls", "a"
		}
		t.Run(name, func(t *testing.T) {
			c := newPeerCallWith(t, pump.V61, pump.V61, goCalls, `\N3`, nil, nil, "DSP_V61_RENEG=2000:9600"+who)
			c.until(30, func() bool { return c.online && c.p.connectLine() != "" })
			c.until(10, func() bool { return strings.Contains(c.goLog.String(), "renegotiated, 9600/9600") })
			if strings.Contains(c.goLog.String(), "retrain 1") {
				t.Errorf("the Go modem retrained")
			}
			c.m.Write([]byte("hello C++\r\n"))
			c.until(10, func() bool { return strings.Contains(string(c.toCpp), "hello C++") })
			c.p.dte.Write([]byte("hello Go\r\n"))
			c.until(10, func() bool { return strings.Contains(string(c.toGo), "hello Go") })
		})
	}
}
