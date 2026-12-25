// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/g729"
	"github.com/D-Modem/dmodem-go/link/h245"
)

// The encodings of an ASN.1 compiler (asn1tools of Python, aligned PER,
// the module of H.245), as in link/h245 and link/test/link_test.cpp.
var (
	v76OlcData = []byte{0x03, 0x40, 0x00, 0x00, 0x40, 0x00, 0x00, 0x40, 0xc5,
		0x01, 0x50, 0x41, 0x00, 0x7f, 0x00, 0x1c, 0x05, 0x03, 0x14, 0x01, 0x50,
		0x42, 0x00, 0x7f, 0x00, 0x1c, 0x00}
	v76OlcAudio = []byte{0x03, 0x40, 0x00, 0x01, 0x40, 0x00, 0x01, 0x35, 0x80,
		0x00, 0x41, 0x00, 0x09, 0x02, 0x26, 0xb0, 0x00, 0x42, 0x00, 0x09, 0x02,
		0x00}
	v76OlcExt = []byte{0x03, 0x40, 0x00, 0x06, 0x90, 0x31, 0x40, 0x01, 0x50,
		0x42, 0x00, 0xff, 0x00, 0x0c, 0x00, 0x30, 0x02, 0x00, 0x02, 0x50, 0x31,
		0x40, 0x01, 0x50, 0x44, 0x00, 0xff, 0x00, 0x0c, 0x00}
	v76TCS = []byte{0x02, 0x00, 0x05, 0x06, 0x00, 0x08, 0x81, 0x75, 0x00, 0x01}
)

// filler is a UI frame on DLCI 30, which no DLC has: it is dropped. It
// goes first in an exchange after another, as the first frame of a new
// transmitter can be lost.
var filler = []byte{30<<2 | 3, 0x03}

// decodeMsg decodes the message p of H.245 or stops the test.
func decodeMsg(t *testing.T, p []byte) h245.Msg {
	t.Helper()
	var m h245.Msg
	if !h245.Decode(p, &m) {
		t.Fatalf("message % x not read", p)
	}
	return m
}

// uFrame returns a U frame: its address, control octet and the user
// data of m (nil for none).
func uFrame(addr, ctrl byte, m *h245.Msg) []byte {
	f := []byte{addr, ctrl}
	if m != nil {
		f = append(f, h245.UserData(m)...)
	}
	return f
}

// findU returns the message of the first frame of out with the address
// addr and the control octet ctrl, and whether there is one.
func findU(out [][]byte, addr, ctrl byte) (h245.Msg, bool) {
	for _, f := range out {
		if len(f) < 2 || f[0] != addr || f[1] != ctrl {
			continue
		}
		var m h245.Msg
		if len(f) > 2 {
			h245.FromUserData(f[2:], &m)
		}
		return m, true
	}
	return h245.Msg{}, false
}

// countFrames returns the number of frames of out that start with f.
func countFrames(out [][]byte, f []byte) int {
	n := 0
	for _, g := range out {
		if bytes.HasPrefix(g, f) {
			n++
		}
	}
	return n
}

// audioOlc returns the OpenLogicalChannel of an audio channel: G.729
// Annex A, UNERM both ways, the audio header, channel lcn.
func audioOlc(lcn uint16) h245.Msg {
	m := h245.NewMsg(h245.Olc)
	m.LCN, m.Ch.LCN = lcn, lcn
	m.Ch.Port = 1
	m.Ch.Kind = h245.Audio
	m.Ch.Fwd.ERM, m.Ch.Rev.ERM = false, false
	m.Ch.Fwd.N401, m.Ch.Rev.N401 = 11, 11
	m.Ch.Fwd.AudioHeader, m.Ch.Rev.AudioHeader = true, true
	return m
}

// v76Responder returns a link of a caller that is the responder of
// V.76, with the owner o.
func v76Responder(t *testing.T, o Owner) *Link {
	t.Helper()
	l := &Link{}
	if testing.Verbose() {
		l.Log = func(f string, args ...any) { t.Logf(f, args...) }
	}
	if err := l.Init(o, true, Config{EC: true, Detect: true}); err != nil {
		t.Fatal(err)
	}
	l.StartV76(false)
	return l
}

// v76Transfer sends na characters from A and nb from B, and runs the
// line until they are received or maxBits went.
func v76Transfer(t *testing.T, name string, p *pair, na, nb, maxBits int) {
	t.Helper()
	da, db := testData(na), testData(nb)
	p.oa.tx, p.ob.tx = bytes.Clone(da), bytes.Clone(db)
	p.oa.rx, p.ob.rx = nil, nil
	for n := 0; n < maxBits && (len(p.ob.rx) < na || len(p.oa.rx) < nb); n += 9600 {
		p.run(9600)
	}
	if !bytes.Equal(p.ob.rx, da) || !bytes.Equal(p.oa.rx, db) {
		t.Errorf("%s: received %d/%d and %d/%d", name, len(p.ob.rx), na, len(p.oa.rx), nb)
	}
}

// TestV76 opens the data channel of the initiator (the answerer), sends
// data both ways (with bit errors too), then the responder sends its
// DISC.
func TestV76(t *testing.T) {
	cfg := Config{EC: true, Detect: true, Comp: 3}
	p := newPair(t, cfg, cfg, 30)
	p.oa.rate, p.ob.rate = 9600, 9600
	p.a.StartV76(false)
	p.b.StartV76(true)
	p.run(9600)
	if !p.oa.has(Detected) || !p.ob.has(Detected) || !p.oa.has(Up) || !p.ob.has(Up) {
		t.Fatalf("data channel not up: %v, %v", p.oa.status, p.ob.status)
	}
	if p.a.Protocol() != V76 || p.b.Protocol() != V76 || p.a.Protocol().String() != "V.76" {
		t.Fatalf("protocol %v, %v", p.a.Protocol(), p.b.Protocol())
	}
	if p.a.Config().Comp != 0 || p.b.Config().Comp != 0 {
		t.Error("compression")
	}
	v76Transfer(t, "clean", p, 20000, 15000, 9600*40)
	p.ber = 1e-4
	v76Transfer(t, "bit errors", p, 10000, 10000, 9600*60)
	p.ber = 0
	p.a.Disconnect()
	p.run(9600 * 2)
	if !p.ob.has(Released) || !p.oa.has(Released) {
		t.Errorf("not released: %v, %v", p.oa.status, p.ob.status)
	}
}

// TestV76Refused sends the frames of an initiator to the responder: an
// audio channel, a DISC on a DLC that is not open, a capability set,
// and a data channel with parameters that it cannot take. Then the
// data channel (on 63) is taken and a second one refused. The commands
// of the initiator and the responses of the responder have C/R 1.
func TestV76Refused(t *testing.T) {
	o := &testOwner{rate: 9600}
	l := v76Responder(t, o)
	audio := decodeMsg(t, v76OlcAudio)
	data := decodeMsg(t, v76OlcData)
	crc32 := decodeMsg(t, v76OlcExt)
	xid := append([]byte{0x0b, 0xbf, h245.FIV75}, v76TCS...)
	out := exchangeBits(l, [][]byte{
		uFrame(5<<2|3, 0x7f, &audio), // SABME, P 1
		uFrame(9<<2|3, 0x53, nil),    // DISC, P 1
		xid,                          // XID on DLCI 2
		uFrame(4<<2|3, 0x7f, &crc32),
	}, 8*600)
	if m, ok := findU(out, 5<<2|3, 0x1f); !ok || m.Type != h245.OlcReject || m.LCN != 2 || m.Cause != h245.TypeNotSupported {
		t.Errorf("no DM with OpenLogicalChannelReject for audio: %+v %v", m, ok)
	}
	if _, ok := findU(out, 9<<2|3, 0x1f); !ok {
		t.Error("no DM for the DISC")
	}
	if m, ok := findU(out, 0x0b, 0xbf); !ok || m.Type != h245.TcsReject || m.Seq != 5 {
		t.Errorf("no XID with TerminalCapabilitySetReject: %+v %v", m, ok)
	}
	if m, ok := findU(out, 4<<2|3, 0x1f); !ok || m.Type != h245.OlcReject || m.LCN != 7 {
		t.Errorf("no DM for a 32-bit FCS: %+v %v", m, ok)
	}
	if o.has(Up) {
		t.Fatal("up without a data channel")
	}

	out = exchangeBits(l, [][]byte{
		uFrame(63<<2|3, 0x7f, &data),
		uFrame(62<<2|3, 0x7f, &data),
	}, 8*600)
	if m, ok := findU(out, 63<<2|3, 0x73); !ok || m.Type != h245.OlcAck || m.LCN != 1 {
		t.Errorf("no UA with OpenLogicalChannelAck: %+v %v", m, ok)
	}
	if !o.has(Up) || l.Protocol() != V76 {
		t.Error("the data channel not up")
	}
	if m, ok := findU(out, 62<<2|3, 0x1f); !ok || m.Type != h245.OlcReject || m.Cause != h245.TypeNotAvailable {
		t.Errorf("a second data channel not refused: %+v %v", m, ok)
	}
}

// voiceOwner is an owner with a voice path: a tone of freq Hz for its
// speech (then the noise of a quiet room), the speech of the far end
// kept, at a rate of V.34.
type voiceOwner struct {
	testOwner
	freq           float64
	sent           int
	talk           int // the samples of tone, then quiet (-1: always tone)
	rnd            uint32
	on             bool
	opens          bool // it opens a voice channel itself
	opened, closed int
	heard          []int16
}

// newVoiceOwner returns a voice owner with a tone of freq Hz.
func newVoiceOwner(freq float64) *voiceOwner {
	return &voiceOwner{testOwner: testOwner{rate: 28800}, freq: freq, talk: -1, rnd: 1, opens: true}
}

func (o *voiceOwner) Voice() bool      { return true }
func (o *voiceOwner) VoiceOpens() bool { return o.opens }

func (o *voiceOwner) VoiceState(on bool) {
	o.on = on
	if on {
		o.opened++
	} else {
		o.closed++
	}
}

func (o *voiceOwner) VoiceIn(pcm []int16) int {
	for i := range pcm {
		if o.talk < 0 || o.sent < o.talk {
			pcm[i] = int16(8000 * math.Sin(2*math.Pi*o.freq*float64(o.sent)/8000))
		} else {
			o.rnd = o.rnd*1103515245 + 12345
			pcm[i] = int16(int(o.rnd>>16&0x7f) - 64)
		}
		o.sent++
	}
	return len(pcm)
}

func (o *voiceOwner) VoiceOut(pcm []int16) { o.heard = append(o.heard, pcm...) }

// power returns the mean square of what was heard from sample a to b.
func (o *voiceOwner) power(a, b int) float64 {
	b = min(b, len(o.heard))
	if b <= a {
		return 0
	}
	e := 0.0
	for _, v := range o.heard[a:b] {
		e += float64(v) * float64(v)
	}
	return e / float64(b-a)
}

// toneShare returns the share of the energy of what was heard (after
// the first 100 ms) at f Hz.
func (o *voiceOwner) toneShare(f float64) float64 {
	var c, s, all float64
	for i := 800; i < len(o.heard); i++ {
		v := float64(o.heard[i])
		w := 2 * math.Pi * f * float64(i) / 8000
		c += v * math.Cos(w)
		s += v * math.Sin(w)
		all += v * v
	}
	if all == 0 {
		return 0
	}
	return 2 * (c*c + s*s) / float64(len(o.heard)-800) / all
}

// voicePair is two links back to back whose owners have a voice path:
// a DSVD call, the answerer (B, 700 Hz) the initiator, the caller (A,
// 440 Hz) the responder.
type voicePair struct {
	pair
	va, vb *voiceOwner
}

// newVoicePair makes a voice pair. The initiator opens a voice channel
// if initiatorOpens, else it waits for the one of the caller.
func newVoicePair(t *testing.T, initiatorOpens bool) *voicePair {
	t.Helper()
	p := &voicePair{va: newVoiceOwner(440), vb: newVoiceOwner(700)}
	p.r = rand.New(rand.NewPCG(7, 9))
	p.vb.opens = initiatorOpens
	if testing.Verbose() {
		p.a.Log = func(f string, args ...any) { t.Logf("A: "+f, args...) }
		p.b.Log = func(f string, args ...any) { t.Logf("B: "+f, args...) }
	}
	cfg := Config{EC: true, Detect: true}
	if err := p.a.Init(p.va, true, cfg); err != nil {
		t.Fatal(err)
	}
	if err := p.b.Init(p.vb, false, cfg); err != nil {
		t.Fatal(err)
	}
	p.a.SetOnline(true)
	p.b.SetOnline(true)
	p.a.StartV76(false)
	p.b.StartV76(true)
	return p
}

// checkHeard checks that o heard about 2 s of speech.
func checkHeard(t *testing.T, name string, o *voiceOwner) {
	t.Helper()
	if n := len(o.heard); n < 15000 || n > 16100 {
		t.Errorf("%s heard %d samples in 2 s", name, n)
	}
}

// TestV76Voice opens the voice channel of the initiator on DLCI 1 beside
// the data channel: G.729 Annex A both ways at 100 frames a second of
// the line bits, each side hears the tone of the other, and the data
// still goes. The hang-up closes it.
func TestV76Voice(t *testing.T) {
	p := newVoicePair(t, true)
	p.run(28800)
	if !p.va.has(Up) || !p.vb.has(Up) || !p.va.on || !p.vb.on {
		t.Fatalf("not open: %v %v, voice %v %v", p.va.status, p.vb.status, p.va.on, p.vb.on)
	}
	p.va.heard, p.vb.heard = nil, nil
	da, db := testData(2500), testData(2000)
	p.va.tx, p.vb.tx = bytes.Clone(da), bytes.Clone(db)
	p.run(28800 * 2)
	checkHeard(t, "the caller", p.va)
	checkHeard(t, "the answerer", p.vb)
	c, a := p.va.toneShare(700), p.vb.toneShare(440)
	t.Logf("the far tone: %.0f %% (caller), %.0f %% (answerer)", 100*c, 100*a)
	if c < 0.8 || a < 0.8 {
		t.Errorf("tone shares %.2f, %.2f", c, a)
	}
	if !bytes.Equal(p.vb.rx, da) || !bytes.Equal(p.va.rx, db) {
		t.Errorf("data beside it: %d, %d", len(p.vb.rx), len(p.va.rx))
	}
	p.b.Disconnect()
	p.run(28800)
	if p.va.on || p.vb.on || p.va.closed != 1 || p.vb.closed != 1 {
		t.Errorf("the voice channel not closed: %v %v %d %d", p.va.on, p.vb.on, p.va.closed, p.vb.closed)
	}
	if !p.va.has(Released) || !p.vb.has(Released) {
		t.Error("not released")
	}
}

// TestV76VoiceResponderOpens has a voice channel that the responder
// opens 1 s after the data channel (the initiator, that of a PBX,
// waits for one). Each side hears the tone of the other. The
// initiator closes it, and the data goes on.
func TestV76VoiceResponderOpens(t *testing.T) {
	p := newVoicePair(t, false)
	p.run(14400)
	if !p.va.has(Up) || !p.vb.has(Up) || p.va.on || p.vb.on {
		t.Fatalf("want data and no voice: %v %v, voice %v %v", p.va.status, p.vb.status, p.va.on, p.vb.on)
	}
	p.run(28800 * 2)
	if !p.va.on || !p.vb.on {
		t.Fatal("the voice channel not open")
	}
	p.va.heard, p.vb.heard = nil, nil
	p.run(28800 * 2)
	if c, a := p.va.toneShare(700), p.vb.toneShare(440); c < 0.8 || a < 0.8 {
		t.Errorf("tone shares %.2f, %.2f", c, a)
	}
	p.b.CloseVoice()
	p.run(28800)
	if p.va.on || p.vb.on || p.va.closed != 1 || p.vb.closed != 1 {
		t.Errorf("the voice channel not closed: %v %v %d %d", p.va.on, p.vb.on, p.va.closed, p.vb.closed)
	}
	da, db := testData(2000), testData(2000)
	p.va.tx, p.vb.tx = bytes.Clone(da), bytes.Clone(db)
	p.run(28800 * 2)
	if !bytes.Equal(p.vb.rx, da) || !bytes.Equal(p.va.rx, db) {
		t.Errorf("the data does not go on: %d, %d", len(p.vb.rx), len(p.va.rx))
	}
}

// TestV76VoiceSilence checks the silence of G.729 Annex B (the audio
// header both ways): a side that stops talking sends a SID frame and
// little else, so its data has more of the line. The far end still
// hears 10 ms every 10 ms: comfort noise near the level of the quiet
// room, not the tone.
func TestV76VoiceSilence(t *testing.T) {
	talk, quiet := newVoicePair(t, true), newVoicePair(t, true)
	quiet.va.talk = 0
	for _, p := range []*voicePair{talk, quiet} {
		p.run(28800)
		if !p.va.on || !p.vb.on {
			t.Fatal("the voice channel not open")
		}
		p.va.heard, p.vb.heard = nil, nil
		p.va.tx = testData(20000)
		p.run(28800 * 2)
	}
	a := quiet.vb
	checkHeard(t, "the answerer (comfort noise)", a)
	// The noise of the room: uniform in -64..63, a mean square of
	// about 1365.
	e := a.power(800, len(a.heard))
	t.Logf("comfort noise %.0f (the room 1365); data %d octets (%d while talking)", e, len(a.rx), len(talk.vb.rx))
	if e < 1365/10.0 || e > 1365*10.0 {
		t.Errorf("comfort noise not within 10 dB of the room: %.0f", e)
	}
	if s := a.toneShare(440); s > 0.05 {
		t.Errorf("tone in the silence: %.2f", s)
	}
	if len(a.rx) <= len(talk.vb.rx)*3/2 {
		t.Errorf("the data does not have the line in silence: %d against %d", len(a.rx), len(talk.vb.rx))
	}
	if s := quiet.va.toneShare(700); s < 0.8 {
		t.Errorf("the other way: %.2f", s)
	}
}

// TestV76VoiceHeader checks that the responder with a voice path takes
// an audio channel with the audio header of V.75 (clause 9) both ways:
// its frames have the header and their sequence numbers. A second
// audio channel, or one in ERM, is refused. The DISC of the remote
// closes it.
func TestV76VoiceHeader(t *testing.T) {
	d := newVoiceOwner(500)
	l := v76Responder(t, d)
	m := audioOlc(3)
	erm := m
	erm.Ch.Fwd.ERM = true
	// Our speech: 3 frames, sequence numbers 0, 1 and then 4 (two
	// lost).
	enc := g729.NewEncoder()
	var speech [][]byte
	for _, seq := range []int{0, 1, 4} {
		var pcm [g729.Frame]int16
		for i := range pcm {
			pcm[i] = int16(6000 * math.Sin(2*math.Pi*500*float64(seq*80+i)/8000))
		}
		f := make([]byte, 3+g729.FrameOctets)
		f[0], f[1], f[2] = 2<<2|3, 0x03, byte(seq<<2)
		enc.EncodeOctets(pcm[:], f[3:])
		speech = append(speech, f)
	}
	out := exchangeBits(l, [][]byte{uFrame(4<<2|3, 0x7f, &erm), uFrame(2<<2|3, 0x7f, &m), uFrame(3<<2|3, 0x7f, &m)}, 8*600)
	if r, ok := findU(out, 2<<2|3, 0x73); !ok || r.Type != h245.OlcAck || r.LCN != 3 {
		t.Errorf("no UA with OpenLogicalChannelAck: %+v %v", r, ok)
	}
	if !d.on || d.opened != 1 {
		t.Fatal("the voice channel not open")
	}
	if r, ok := findU(out, 3<<2|3, 0x1f); !ok || r.Type != h245.OlcReject || r.Cause != h245.TypeNotAvailable {
		t.Errorf("a second one not refused: %+v %v", r, ok)
	}
	if r, ok := findU(out, 4<<2|3, 0x1f); !ok || r.Type != h245.OlcReject || r.Cause != h245.UnsuitableReverse {
		t.Errorf("one in ERM not refused: %+v %v", r, ok)
	}

	out = exchangeBits(l, speech, 40*600)
	if len(d.heard) != 5*g729.Frame {
		t.Errorf("heard %d samples, want 3 frames and 2 lost ones", len(d.heard))
	}
	// Our frames: the commands of the responder have C/R 0; the
	// sequence numbers of the header count up.
	n, last := 0, -1
	for _, f := range out {
		if len(f) != 3+g729.FrameOctets || f[0] != 2<<2|1 || f[1] != 0x03 {
			continue
		}
		if last >= 0 && f[2] != byte((last+1)&0x1f)<<2 {
			t.Errorf("frame %d: header %02x after %d", n, f[2], last)
		}
		last = int(f[2] >> 2)
		n++
	}
	if n <= 10 {
		t.Errorf("speech sent with the header: %d frames", n)
	}

	clc := h245.NewMsg(h245.Clc)
	clc.LCN = 3
	out = exchangeBits(l, [][]byte{uFrame(2<<2|3, 0x53, &clc)}, 4*600)
	if r, ok := findU(out, 2<<2|3, 0x73); !ok || r.Type != h245.ClcAck {
		t.Errorf("no UA with CloseLogicalChannelAck: %+v %v", r, ok)
	}
	if d.on || d.closed != 1 {
		t.Error("the voice channel not closed")
	}
}

// TestV76VoiceResponderDLCI checks 6.1.1/V.76 and 6.2.2/V.70: the
// responder that opens a voice channel itself takes DLCI 63 (its DLCIs
// count down). Its SABME (C/R 0) goes again after a DM with F 0, which
// is ignored (7.1.2.1/V.76). When the open of the initiator on DLCI 1
// crosses it, the responder gives its own up and takes that of the
// initiator.
func TestV76VoiceResponderDLCI(t *testing.T) {
	d := newVoiceOwner(500)
	l := v76Responder(t, d)
	data := decodeMsg(t, v76OlcData)
	out := exchangeBits(l, [][]byte{uFrame(0<<2|3, 0x7f, &data)}, 70*600)
	if !d.has(Up) {
		t.Fatal("the data channel not up")
	}
	if m, ok := findU(out, 63<<2|1, 0x7f); !ok || m.Type != h245.Olc || m.Ch.Kind != h245.Audio {
		t.Errorf("no voice SABME on DLCI 63: %+v %v", m, ok)
	}
	if _, ok := findU(out, 1<<2|1, 0x7f); ok {
		t.Error("a SABME on DLCI 1")
	}
	out = exchangeBits(l, [][]byte{filler, {63<<2 | 1, 0x0f}}, 60*600)
	if countFrames(out, []byte{63<<2 | 1, 0x7f}) < 1 {
		t.Error("no SABME again after a DM with F 0")
	}
	if d.on {
		t.Error("open")
	}
	a := audioOlc(5)
	out = exchangeBits(l, [][]byte{filler, uFrame(1<<2|3, 0x7f, &a)}, 8*600)
	if m, ok := findU(out, 1<<2|3, 0x73); !ok || m.Type != h245.OlcAck || m.LCN != 5 {
		t.Errorf("the crossing open not taken: %+v %v", m, ok)
	}
	if !d.on || d.opened != 1 {
		t.Error("the voice channel not open")
	}
}

// TestV76VoiceDiscAgain checks 7.3/V.76: the DISC (P 1) of our voice
// channel goes again until its answer, and a UA with F 1 ends it. The
// owner hears at once.
func TestV76VoiceDiscAgain(t *testing.T) {
	d := newVoiceOwner(500)
	d.opens = false
	l := v76Responder(t, d)
	data := decodeMsg(t, v76OlcData)
	a := audioOlc(2)
	exchangeBits(l, [][]byte{uFrame(0<<2|3, 0x7f, &data), uFrame(1<<2|3, 0x7f, &a)}, 8*600)
	if !d.on {
		t.Fatal("the voice channel not open")
	}
	l.CloseVoice()
	if d.on || d.closed != 1 {
		t.Fatal("the owner did not hear at once")
	}
	out := exchangeBits(l, nil, 130*600)
	if n := countFrames(out, []byte{1<<2 | 1, 0x53}); n < 2 {
		t.Errorf("the DISC not again: %d", n)
	}
	out = exchangeBits(l, [][]byte{filler, {1<<2 | 1, 0x73}}, 130*600)
	if n := countFrames(out, []byte{1<<2 | 1, 0x53}); n > 1 {
		t.Errorf("%d DISCs after the UA", n)
	}
	if d.closed != 1 {
		t.Errorf("closed %d times", d.closed)
	}
}

// TestV76TwoOctetAddress checks 6.1.1/V.76: a SABME with a two-octet
// address (DLCI 200) gets a DM at that address, F as P.
func TestV76TwoOctetAddress(t *testing.T) {
	l := v76Responder(t, &testOwner{rate: 9600})
	a0, a1 := byte(200>>7)<<2|2, byte(200&0x7f)<<1|1
	out := exchangeBits(l, [][]byte{{a0, a1, 0x7f}}, 8*600)
	if n := countFrames(out, []byte{a0, a1, 0x1f}); n != 1 {
		t.Errorf("%d DMs at the two-octet address", n)
	}
}

// BenchmarkV76Voice measures one second of a DSVD call at 28800 bit/s:
// G.729 Annex A both ways on the voice channel, and data both ways on
// the data channel.
func BenchmarkV76Voice(b *testing.B) {
	t := &testing.T{}
	p := newVoicePair(t, true)
	p.run(28800)
	if !p.va.on || !p.vb.on {
		b.Fatal("the voice channel not open")
	}
	data := testData(1 << 20)
	b.ResetTimer()
	for b.Loop() {
		p.va.tx, p.vb.tx = data, data
		p.run(28800)
		p.va.rx, p.vb.rx = p.va.rx[:0], p.vb.rx[:0]
		p.va.heard, p.vb.heard = p.va.heard[:0], p.vb.heard[:0]
	}
}
