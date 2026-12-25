// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package at

import (
	"math"

	dmodem "github.com/D-Modem/dmodem-go"
	"strings"
	"testing"
	"time"
)

// exact writes cmd to terminal a, runs ms of the line, and returns what
// a read.
func (p *pair) exact(t *testing.T, cmd string, ms int) string {
	t.Helper()
	p.read()
	p.outA.Reset()
	p.a.Write([]byte(cmd))
	p.run(t, time.Duration(ms)*time.Millisecond, nil)
	p.read()
	return p.outA.String()
}

// TestVoiceCommands is the script voice.txt of the C++ modem
// (core/test/scripts): the voice mode's commands with no call, then the
// line taken, tones and DTMF digits, and the line left.
func TestVoiceCommands(t *testing.T) {
	p := newPair(t)
	const ok = "\r\nOK\r\n"
	const er = "\r\nERROR\r\n"
	val := func(s string) string { return "\r\n" + s + "\r\n" + ok }
	cases := []struct {
		cmd  string
		ms   int
		want string
	}{
		{"ATE0\r", 0, "ATE0\r" + ok},
		{"AT+FCLASS=8\r", 0, ok},
		{"AT+FCLASS?\r", 0, val("8")},
		{"AT+VGT?\r", 0, val("128")},
		{"AT+VGT=?\r", 0, val("(0-128)")},
		{"AT+VGT=100\r", 0, ok},
		{"AT+VGT?\r", 0, val("100")},
		{"AT+VGR=129\r", 0, er},
		{"AT+VSM=?\r", 0, "\r\n" + strings.Join([]string{
			`0,"SIGNED PCM",8,0,(7200,8000,11025),(0),(0)`,
			`1,"UNSIGNED PCM",8,0,(7200,8000,11025),(0),(0)`,
			`4,"G.711U",8,0,(8000),(0),(0)`,
			`5,"G.711A",8,0,(8000),(0),(0)`,
			`128,"8-BIT LINEAR/D-Modem",8,0,(7200,8000,11025),(0),(0)`,
			`129,"16-BIT LINEAR/D-Modem",16,0,(7200,8000,11025),(0),(0)`,
			`130,"8-BIT ALAW/D-Modem",8,0,(8000),(0),(0)`,
			`131,"8-BIT ULAW/D-Modem",8,0,(8000),(0),(0)`,
			`132,"IMA ADPCM/D-Modem",4,0,(7200,8000,11025),(0),(0)`,
			`133,"G.726 ADPCM/D-Modem",4,0,(8000),(0),(0)`,
			`134,"ZYXEL ADPCM 2/D-Modem",2,0,(9600,8000,7200),(0),(0)`,
			`135,"ZYXEL ADPCM 3/D-Modem",3,0,(9600,8000,7200),(0),(0)`,
			`136,"ZYXEL ADPCM 4/D-Modem",4,0,(9600,8000,7200),(0),(0)`,
		}, "\r\n") + "\r\n" + ok},
		{"AT+VSM?\r", 0, val("1,8000,0,0")},
		{"AT+VSM=1,8000\r", 0, ok},
		{"AT+VSM=1,9000\r", 0, er},
		{"AT+VSM=129,11025,128,5\r", 0, ok},
		{"AT+VSM?\r", 0, val("129,11025,128,5")},
		{"AT+VSM=4,11025\r", 0, er},
		{"AT+VSM=4\r", 0, ok},
		{"AT+VSM?\r", 0, val("4,8000,0,0")},
		{"AT+VSM=2,8000\r", 0, er},
		{"AT+VSM=132,7200,256\r", 0, er},
		{"AT+VSM=132,7200,0,0\r", 0, ok},
		{"AT+VSM?\r", 0, val("132,7200,0,0")},
		{"AT+VSM=1,8000\r", 0, ok},
		{"AT+VSD=?\r", 0, val("(0-255),(0-255)")},
		{"AT+VSD=100,40\r", 0, ok},
		{"AT+VSD?\r", 0, val("100,40")},
		{"AT+VSD=100\r", 0, er},
		{"AT+VIT=10\r", 0, ok},
		{"AT+VIT?\r", 0, val("10")},
		{"AT+VNH=1\r", 0, ok},
		{"AT+VNH?\r", 0, val("0")},
		{"AT+VTD=?\r", 0, val("(0-6000)")},
		{"AT+VTD?\r", 0, val("100")},
		{"AT+VTD=6001\r", 0, er},
		{"AT+VTD=5\r", 0, ok},
		{"AT+VTD?\r", 0, val("5")},
		{"AT+VTS=?\r", 0, val("(0-4000),(0-4000),(0-6000)")},
		{"AT+VTS?\r", 0, val("933,0,150")},
		{"AT+VTS=[933,0,100]\r", 0, er},
		{"AT+VTS={5,10}\r", 0, er},
		{"AT+VTS=5\r", 0, er},
		{"AT+VTX\r", 0, er},
		{"AT+VRX\r", 0, er},
		{"AT+VCID=1\r", 0, ok},
		{"AT+VCID?\r", 0, val("1")},
		{"AT+VXX\r", 0, er},
		{"AT+VIP\r", 0, ok},
		{"AT+VGT?\r", 0, val("128")},
		{"AT+VLS?\r", 0, val("0")},
		{"AT+VLS=1\r", 100, ok},
		{"AT+VLS?\r", 0, val("1")},
		{"AT+VTS=[933,0,10]\r", 200, ok},
		// two DTMF digits with the pause between them; OK after the
		// second
		{"AT+VTS={5,10},{#,10}\r", 400, ok},
		// +VIP gave +VTD its 100 again; bare digits last +VTD (50 ms)
		{"AT+VTD?\r", 0, val("100")},
		{"AT+VTD=5\r", 0, ok},
		{"AT+VTS=1,2\r", 300, ok},
		// a hook flash: ERROR on a Go line, which has none
		{"AT+VTS=1,!\r", 0, er},
		{"AT+VLS=0\r", 0, ok},
		{"AT+VLS?\r", 0, val("0")},
		{"AT+VLS=0\r", 0, ok},
		{"AT+FCLASS=0\r", 0, ok},
		{"AT+VGT?\r", 0, er},
		{"AT+FCLASS?\r", 0, val("0")},
	}
	for _, c := range cases {
		if got := p.exact(t, c.cmd, c.ms); got != c.want {
			t.Errorf("%q: got %q, want %q", c.cmd, got, c.want)
		}
	}
}

// TestVoiceTimes checks that a tone of +VTS gives its OK after its time,
// not before.
func TestVoiceTimes(t *testing.T) {
	p := newPair(t)
	p.exact(t, "ATE0+FCLASS=8;+VLS=1\r", 40)
	if got := p.exact(t, "AT+VTS=[933,0,50]\r", 400); got != "" {
		t.Fatalf("before 0.5 s: %q", got)
	}
	if got := p.exact(t, "", 200); got != "\r\nOK\r\n" {
		t.Fatalf("after 0.5 s: %q", got)
	}
	// the commands typed while it plays run after its OK
	p.exact(t, "AT+VTS=[933,0,20]\rAT+VTD?\r", 0)
	if got := p.exact(t, "", 400); got != "\r\nOK\r\n\r\n100\r\n\r\nOK\r\n" {
		t.Fatalf("typed meanwhile: %q", got)
	}
}

// TestVoiceLineGone is TEST(Core, VoiceLineGone) of the C++ modem: the
// line ends the call in the command state, during +VRX, +VTX, +VTR and
// +VTS, and during a voice dial.
func TestVoiceLineGone(t *testing.T) {
	p := newPair(t)
	gone := func() string {
		p.read()
		p.outA.Reset()
		p.a.M.LineDropped()
		p.read()
		return p.outA.String()
	}
	taken := func(c string) string {
		if got := p.exact(t, "AT+VLS=1\r", 20); got != "\r\nOK\r\n" {
			t.Fatalf("+VLS=1: %q", got)
		}
		return p.exact(t, c, 20)
	}
	p.exact(t, "ATE0+FCLASS=8\r", 0)
	// the command state
	taken("")
	if got := gone(); got != "\x10l" {
		t.Errorf("command state: %q", got)
	}
	if got := p.exact(t, "AT+VLS?\r", 0); got != "\r\n0\r\n\r\nOK\r\n" {
		t.Errorf("+VLS? after: %q", got)
	}

	if got := taken("AT+VRX\r"); !strings.HasPrefix(got, "\r\nCONNECT") {
		t.Fatalf("+VRX: %q", got)
	}
	if got := gone(); got != "\x10l\x10\x03\r\nOK\r\n" {
		t.Errorf("+VRX: %q", got)
	}
	if got := p.exact(t, "AT\r", 0); got != "\r\nOK\r\n" {
		t.Errorf("AT after +VRX: %q", got)
	}

	if got := taken("AT+VTX\r"); got != "\r\nCONNECT\r\n" {
		t.Fatalf("+VTX: %q", got)
	}
	if got := gone(); got != "\x10l" {
		t.Errorf("+VTX: %q", got)
	}
	if got := p.exact(t, "AT\rx\x10\x10\x10~", 20); got != "" {
		t.Errorf("+VTX drain: %q", got)
	}
	if got := p.exact(t, "\x10\x03AT+VLS?\r", 40); got != "\r\nOK\r\n\r\n0\r\n\r\nOK\r\n" {
		t.Errorf("+VTX end: %q", got)
	}

	if got := taken("AT+VTR\r"); !strings.HasPrefix(got, "\r\nCONNECT") {
		t.Fatalf("+VTR: %q", got)
	}
	if got := gone(); got != "\x10l" {
		t.Errorf("+VTR: %q", got)
	}
	if got := p.exact(t, "AT\r\x10\x03\x10!", 20); got != "" {
		t.Errorf("+VTR drain: %q", got)
	}
	if got := p.exact(t, "\x10^AT\r", 40); got != "\x10\x03\r\nOK\r\n\r\nOK\r\n" {
		t.Errorf("+VTR end: %q", got)
	}

	taken("AT+VTS=[440,0,100]\r")
	if got := p.exact(t, "", 40); got != "" {
		t.Errorf("+VTS plays: %q", got)
	}
	if got := gone(); got != "\x10l\r\nERROR\r\n" {
		t.Errorf("+VTS: %q", got)
	}

	// a voice dial that the line ends
	p.exact(t, "AT+VRN=20\r", 0)
	if got := p.exact(t, "ATD5551000\r", 40); got != "" {
		t.Fatalf("ATD: %q", got)
	}
	if got := gone(); got != "\r\nERROR\r\n" {
		t.Errorf("dial: %q", got)
	}
	if got := p.exact(t, "AT+VLS?\r", 0); got != "\r\n0\r\n\r\nOK\r\n" {
		t.Errorf("+VLS? after the dial: %q", got)
	}
}

// lineTone is a tone on the line of terminal a: its frequencies, and
// its cadence of on and off ms (nil: steady; no frequencies: silence).
type lineTone struct {
	f       []float64
	cadence []int
}

// sample returns the tone's sample i at 8000 Hz, at -19 dBm0 for each
// frequency.
func (lt lineTone) sample(i int) int16 {
	if len(lt.cadence) == 2 && (i/8)%(lt.cadence[0]+lt.cadence[1]) >= lt.cadence[0] {
		return 0
	}
	v := 0.0
	for _, f := range lt.f {
		v += 2560 * math.Sin(2*math.Pi*f*float64(i)/8000)
	}
	return int16(v)
}

// dialTone writes cmd to terminal a, then runs the line with the tone
// on a's line until a reads a result or ms pass. It returns what a read
// and the ms it took.
func (p *pair) dialTone(t *testing.T, cmd string, lt lineTone, ms int) (string, int) {
	t.Helper()
	return p.feed(cmd, lt, ms, func(s string) bool { return strings.HasSuffix(s, "\r\n") })
}

// feed writes cmd to terminal a, then runs the line with the tone on
// a's line until stop is true for what a read, or ms pass. It returns
// what a read and the ms it took.
func (p *pair) feed(cmd string, lt lineTone, ms int, stop func(string) bool) (string, int) {
	p.read()
	p.outA.Reset()
	p.a.Write([]byte(cmd))
	in, out := make([]int16, 160), make([]int16, 160)
	for k := range ms / 20 {
		for i := range in {
			in[i] = lt.sample(k*160 + i)
		}
		p.a.M.Process(in, out)
		p.a.Tick()
		p.read()
		if s := p.outA.String(); stop != nil && stop(s) {
			return s, (k + 1) * 20
		}
	}
	return p.outA.String(), ms
}

// TestVoiceDial is the script voice_dial.txt of the C++ modem: ATD in
// voice mode on a line that does not tell of the answer. OK once +VRN
// has gone with no ringing tone; DTMF digits on a line taken; ATH; NO
// ANSWER at S7; the rings of a ringing tone (<DLE>r) and OK when +VRA
// has gone since the last ring; a busy tone (BUSY); the answer tones.
func TestVoiceDial(t *testing.T) {
	p := newPair(t)
	quiet := lineTone{}
	na := lineTone{[]float64{440, 480}, []int{2000, 4000}}
	eu := lineTone{[]float64{425}, []int{1000, 4000}}
	cases := []struct {
		pre    string // commands before the dial
		cmd    string
		lt     lineTone
		ms     int // the run
		want   string
		at, to int // the result in this window of ms
	}{
		{"ATE0+FCLASS=8;+VRN=1\r", "ATD5551000\r", quiet, 1500, "\r\nOK\r\n", 960, 1060},
		{"ATS11=50\r", "ATD12\r", quiet, 400, "\r\nOK\r\n", 140, 220},
		{"ATH\rAT+FCLASS?\rAT+FCLASS=8;+VRN=5;S7=2\r", "ATD5551000\r", quiet, 2500, "\r\nNO ANSWER\r\n", 1960, 2060},
		{"AT+VRN=1;+VRA=50;S7=60\r", "ATD5551000\r", na, 7600, "\x10r\x10r", 0, 7600},
		{"", "", quiet, 6000, "\r\nOK\r\n", 4900, 5100},
		{"AT+VLS=0;+VRA=30\r", "ATD5551000\r", na, 6000, "\x10r\r\nOK\r\n", 4800, 5200},
		{"AT+VLS=0;+VRA=0\r", "ATD5551000\r", eu, 2000, "\x10r\r\nOK\r\n", 1200, 1450},
		{"AT+VLS=0;+VRA=50;S7=8\r", "ATD5551000\r", eu, 9000, "\x10r\x10r\r\nNO ANSWER\r\n", 7960, 8060},
		{"AT+VRN=10\r", "ATD5551000\r", lineTone{[]float64{480, 620}, []int{500, 500}}, 5000, "\x10b\r\nBUSY\r\n", 3300, 3700},
		{"", "ATD5551000\r", lineTone{[]float64{2100}, nil}, 1000, "\x10a\r\nOK\r\n", 280, 380},
		{"AT+VLS=0\r", "ATD5551000\r", lineTone{[]float64{2225}, nil}, 1000, "\x10f\r\nOK\r\n", 280, 380},
	}
	for i, c := range cases {
		if c.pre != "" {
			if got := p.exact(t, c.pre, 0); !strings.HasSuffix(got, "OK\r\n") {
				t.Fatalf("%d: %q: %q", i, c.pre, got)
			}
		}
		got, ms := p.dialTone(t, c.cmd, c.lt, c.ms)
		if got != c.want || (c.want != "" && (ms < c.at || ms > c.to)) {
			t.Errorf("%d: %q at %d ms, want %q in %d to %d ms", i, got, ms, c.want, c.at, c.to)
		}
		if i == 0 {
			if got := p.exact(t, "AT+VLS?\r", 0); got != "\r\n1\r\n\r\nOK\r\n" {
				t.Errorf("+VLS? after the answer: %q", got)
			}
		}
	}
	if got := p.exact(t, "AT+VLS?\r", 0); got != "\r\n1\r\n\r\nOK\r\n" {
		t.Errorf("+VLS? at the end: %q", got)
	}
}

// TestVoiceEvents is TEST(Core, VoiceEvents) of the C++ modem: +VEM in
// voice mode only, +VLS=?, the tests of the actions, and +VIP.
func TestVoiceEvents(t *testing.T) {
	p := newPair(t)
	const ok = "\r\nOK\r\n"
	cases := []struct{ cmd, want string }{
		{"ATE0+VEM?\r", "ATE0+VEM?\r\r\nERROR\r\n"},
		{"AT+FCLASS=8\r", ok},
		{"AT+VLS=?\r", "\r\n0,\"\",00000000,00000000,90000000\r\n1,\"T\",0B043060,0B043060,0B043060\r\n" + ok},
		{"AT+VLS?\r", "\r\n0\r\n" + ok},
		{"AT+VEM?\r", "\r\n0\r\n" + ok},
		{"AT+VEM=?\r", "\r\n(0-1)\r\n" + ok},
		{"AT+VIP=?\r", ok},
		{"AT+VTX=?\r", ok},
		{"AT+VRX=?\r", ok},
		{"AT+VTR=?\r", ok},
		{"AT+VEM=1\r", ok},
		{"AT+VEM?\r", "\r\n1\r\n" + ok},
		{"AT+VEM=2\r", "\r\nERROR\r\n"},
		{"AT+VEM?\r", "\r\n1\r\n" + ok},
		{"AT+VIP\r", ok},
		{"AT+VEM?\r", "\r\n0\r\n" + ok},
	}
	for _, c := range cases {
		if got := p.exact(t, c.cmd, 0); got != c.want {
			t.Errorf("%q: got %q, want %q", c.cmd, got, c.want)
		}
	}
}

// TestVoiceStream checks +VRX and +VTX through the terminal: CONNECT,
// the line's samples to the DTE, the DTE's samples to the line, and the
// ends with OK.
func TestVoiceStream(t *testing.T) {
	p := newPair(t)
	p.exact(t, "ATE0+FCLASS=8;+VSM=129,8000;+VLS=1\r", 20)
	if got := p.exact(t, "AT+VRX\r", 100); !strings.HasPrefix(got, "\r\nCONNECT\r\n") || len(got) < 1000 {
		t.Fatalf("+VRX: %d octets", len(got))
	}
	if got := p.exact(t, "x", 20); !strings.HasSuffix(got, "\x10\x03\r\nOK\r\n") {
		t.Fatalf("+VRX end: %q", got[max(0, len(got)-10):])
	}
	if got := p.exact(t, "AT+VTX\r", 20); got != "\r\nCONNECT\r\n" {
		t.Fatalf("+VTX: %q", got)
	}
	samples := make([]byte, 3200)
	for i := 0; i < len(samples); i += 2 {
		samples[i], samples[i+1] = 0x00, 0x20 // 8192
	}
	p.a.Write(samples)
	p.a.Write([]byte{0x10, 0x03})
	loud := 0
	in, out := make([]int16, 160), make([]int16, 160)
	for range 20 {
		p.a.M.Process(in, out)
		p.a.Tick()
		for _, v := range out {
			if v == 8192 {
				loud++
			}
		}
	}
	p.read()
	if loud < 1590 || !strings.HasSuffix(p.outA.String(), "\r\nOK\r\n") {
		t.Fatalf("+VTX: %d samples sent, read %q", loud, p.outA.String())
	}
}

// TestVoiceCallingTone is TEST(Core, VoiceDataCallingTone) of the C++
// modem: the calling tone of a data modem (1300 Hz, 0.6 s in 2.6 s) on
// a voice call. Without +FAA, <DLE>e at most once in 4 s. With +FAA=1,
// one <DLE>e, then data mode and an adaptive answer.
func TestVoiceCallingTone(t *testing.T) {
	for _, faa := range []string{"0", "1"} {
		p := newPair(t)
		p.exact(t, "ATE0+FCLASS=8;+FAA="+faa+";+VLS=1\r", 100)
		got, _ := p.feed("", lineTone{[]float64{1300}, []int{600, 2000}}, 3*2600, nil)
		n := strings.Count(got, "\x10e")
		p.a.mu.Lock()
		fclass := p.a.fclass
		p.a.mu.Unlock()
		state := p.a.M.State()
		if faa == "1" && (n != 1 || fclass != 0 || state == dmodem.Idle) {
			t.Errorf("+FAA=1: %d <DLE>e, class %d, state %v: %q", n, fclass, state, got)
		}
		if faa == "0" && (n != 2 || fclass != 8) {
			t.Errorf("+FAA=0: %d <DLE>e, class %d: %q", n, fclass, got)
		}
	}
}

// TestVoiceFaxCall is TEST(Core, VoiceFaxCall) of the C++ modem: a
// class 1 caller to a voice call. With +FAA=1 its CNG makes the call a
// fax call (FAX, then the CONNECT of class 1). Without +FAA, the DTE
// sees <DLE>c, sets class 1 (the line stays held) and answers with ATA.
func TestVoiceFaxCall(t *testing.T) {
	for _, faa := range []string{"0", "1"} {
		p := newPair(t)
		p.a.Write([]byte("AT+FCLASS=1\r"))
		p.b.Write([]byte("AT+FCLASS=8;+FAA=" + faa + ";+VLS=1\r"))
		p.run(t, 100*time.Millisecond, nil)
		p.a.Write([]byte("ATD\r"))
		p.run(t, 8*time.Second, func() bool { return strings.Contains(p.outB.String(), "\x10c") })
		if faa == "0" {
			p.outB.Reset()
			p.b.Write([]byte("AT+FCLASS=1\r"))
			p.read()
			if got := p.outB.String(); got != "AT+FCLASS=1\r\r\nOK\r\n" {
				t.Errorf("+FCLASS=1: got %q", got)
			}
			p.b.Write([]byte("ATA\r"))
		}
		p.run(t, 10*time.Second, func() bool {
			return strings.Contains(p.outA.String(), "CONNECT") && strings.Contains(p.outB.String(), "CONNECT")
		})
		if has := strings.Contains(p.outB.String(), "FAX\r\n"); has != (faa == "1") {
			t.Errorf("+FAA=%s: FAX %v: %q", faa, has, p.outB.String())
		}
		p.b.mu.Lock()
		if p.b.fclass != 1 {
			t.Errorf("+FAA=%s: class %d", faa, p.b.fclass)
		}
		p.b.mu.Unlock()
	}
}
