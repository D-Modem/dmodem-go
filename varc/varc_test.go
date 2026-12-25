// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/g711"
)

// stream returns n random octets from seed.
func stream(seed uint64, n int) []byte {
	g := rand.New(rand.NewPCG(seed, 1))
	v := make([]byte, n)
	for i := range v {
		v[i] = byte(g.Uint32())
	}
	return v
}

// TestV8Block checks the block with flags 0 in a V.8 menu (3.2) and
// the receiver's find.
func TestV8Block(t *testing.T) {
	want := []byte{0x0F, 0x51, 0xD0, 0xD7, 0xD7, 0x57, 0x12, 0x50, 0x50, 0x51, 0x93, 0xD3, 0xD2, 0x94, 0x10, 0x10, 0x10}
	if b := V8Block(0); !bytes.Equal(b, want) {
		t.Fatalf("block % X, want % X", b, want)
	}
	cm := []byte{0xE0, 0xC1, 0x05, 0x10, 0x10, 0x4A, 0x34}
	if _, ok := V8Find(cm); ok {
		t.Fatal("found a block in a CM with none")
	}
	cm = append(cm, V8Block(2)...)
	if f, ok := V8Find(cm); !ok || f != 2 {
		t.Fatalf("find: %d %v", f, ok)
	}
}

// TestCLAndAgreement checks the CL of a mu-law caller and its FCS
// (4.4), and the agreement (4.5).
func TestCLAndAgreement(t *testing.T) {
	c := DefaultCaps()
	c.Line = LineULaw
	m := Message(MsgCL, &c, 0)
	want := []byte{0x12, 0x0C, 0x00, 0x01, 0x40, 0x1F, 0x00, 0x40, 0x1F, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(m, want) {
		t.Fatalf("CL % X, want % X", m, want)
	}
	if fcs := CRC16(m); fcs != 0x6D18 {
		t.Fatalf("FCS %04X", fcs)
	}
	d, ok := DecodeCaps(m[1:])
	if !ok || d.Line != LineULaw || d.RxRate != 8000 {
		t.Fatalf("decode %+v %v", d, ok)
	}
	if s := Agree(c, d); s != SelDirect {
		t.Fatalf("agree %02X", s)
	}
	d.Line = LineALaw
	if s := Agree(c, d); s != 0 {
		t.Fatalf("A-law against mu-law: %02X", s)
	}
	w1, w2 := DefaultCaps(), DefaultCaps()
	w1.RxRate, w1.TxRate = 44100, 44100
	w2.RxRate, w2.TxRate = 48000, 48000
	if s := Agree(w1, w2); s != NoMode {
		t.Fatalf("44100 against 48000: %02X", s)
	}
	w2.RxRate, w2.TxRate = 44100, 44100
	if s := Agree(w1, w2); s != SelTwoWire {
		t.Fatalf("two sound cards: %02X", s)
	}
}

// TestFramingExamples checks the examples of 5.1, 5.4, 5.5, 6.2 and
// 6.9.
func TestFramingExamples(t *testing.T) {
	l, ok := NewLayout(G711Block, 48)
	if !ok || len(l.Len) != 4 || l.Len[0] != 238 || l.Payload != 760 {
		t.Fatalf("layout %+v", l)
	}
	if _, ok := NewLayout(20, 10); ok {
		t.Fatal("layout 20, 10 is valid")
	}
	z := make([]byte, 16)
	Scramble(z)
	mask := []byte{0xBF, 0x03, 0x82, 0x09, 0x0C, 0x36, 0x28, 0xB4, 0xF3, 0xBA, 0x29, 0x9C, 0xF5, 0x4A, 0x3F, 0xBC}
	if !bytes.Equal(z, mask) {
		t.Fatalf("mask % X", z)
	}
	if f := frame(KAck, []byte{0, 0, 0, 0}); !bytes.Equal(f, []byte{4, 4, 0, 0, 0, 0, 0, 0x7B, 0xB9, 0xB2, 0xF2}) {
		t.Fatalf("ACK frame % X", f)
	}
	tb := Table{Check: 48, Entries: []byte{8}}
	e := tb.Encode()
	if !bytes.Equal(e, []byte{0x30, 0x01, 0x00, 0x01, 0x08}) {
		t.Fatalf("table % X", e)
	}
	if u, ok := DecodeTable(e); !ok || u.Check != 48 || !bytes.Equal(u.Entries, tb.Entries) {
		t.Fatalf("decode %+v", u)
	}
	if c := ChecksFor(0.75, 765); c != 64 {
		t.Fatalf("ChecksFor(0.75, 765) = %d", c)
	}
	if c := ChecksFor(0.25, 1000); c != 188 {
		t.Fatalf("ChecksFor(0.25, 1000) = %d", c)
	}
}

// TestSyncWords checks the first and last octets of the sync words of
// V.ARC/G.711 (7.1) and the first samples of V.ARC/L16 (7.6).
func TestSyncWords(t *testing.T) {
	ends := [4][2]byte{{0xC7, 0x9F}, {0x81, 0x7B}, {0x4B, 0xE0}, {0x14, 0x8D}}
	for m, e := range ends {
		s := G711SyncWord(byte(m))
		if s[0] != e[0] || s[47] != e[1] {
			t.Fatalf("mark %d: %02X .. %02X", m, s[0], s[47])
		}
	}
	first := []uint16{0x4BB2, 0x9D8A, 0xA446, 0x1EA1, 0xCFB9, 0xCBEA, 0x481C, 0x6C8F}
	s := L16SyncWord(0)
	for i, f := range first {
		if uint16(s[i]) != f {
			t.Fatalf("L16 sample %d: %04X", i, uint16(s[i]))
		}
	}
	for m := range byte(4) {
		for i, v := range L16SyncWord(m) {
			if v == 0 {
				t.Fatalf("L16 mark %d sample %d is 0", m, i)
			}
		}
	}
}

// TestPackerUnpacker checks that frames that cross blocks arrive whole
// and in order, and that erasures and errors up to the power of the
// code are corrected.
func TestPackerUnpacker(t *testing.T) {
	l, _ := NewLayout(G711Block, 48)
	var p Packer
	var u Unpacker
	var sent, got [][]byte
	for i := range 40 {
		sent = append(sent, stream(uint64(i), 50+37*i))
		p.Push(KData, sent[i])
	}
	line, er := make([]byte, G711Block), make([]byte, G711Block)
	g := rand.New(rand.NewPCG(7, 7))
	for range 60 {
		p.Fill(&l, line)
		clear(er)
		for range 40 {
			er[g.IntN(G711Block)] = 1
		}
		for k := range er {
			if er[k] != 0 {
				line[k] ^= 0x5A
			}
		}
		if d := u.Take(line, &l, er); d.Failed != 0 {
			t.Fatalf("failed %d", d.Failed)
		}
		for {
			f, ok := u.Pop()
			if !ok {
				break
			}
			if f.Kind != KData {
				t.Fatalf("kind %d", f.Kind)
			}
			got = append(got, f.Body)
		}
	}
	if len(got) != len(sent) {
		t.Fatalf("%d frames, want %d", len(got), len(sent))
	}
	for i := range sent {
		if !bytes.Equal(got[i], sent[i]) {
			t.Fatalf("frame %d differs", i)
		}
	}
}

// TestArqThroughLoss checks that the stream arrives whole through a
// channel that loses one frame in ten.
func TestArqThroughLoss(t *testing.T) {
	var a, b Arq
	a.SetRate(8000)
	b.SetRate(8000)
	data := stream(3, 200000)
	var out []byte
	a.Write(data)
	g := rand.New(rand.NewPCG(11, 11))
	type timed struct {
		at uint64
		f  Frame
	}
	var ab, ba []timed
	var now uint64
	for i := 0; i < 4000 && len(out) < len(data); i++ {
		now += 1000
		for k := 0; k < 4; k++ {
			f, ok := a.NextFrame(now, 700)
			if !ok {
				break
			}
			if g.IntN(10) != 0 {
				ab = append(ab, timed{now + 2000, f})
			}
		}
		for {
			f, ok := b.NextFrame(now, 700)
			if !ok {
				break
			}
			if g.IntN(10) != 0 {
				ba = append(ba, timed{now + 2000, f})
			}
		}
		for len(ab) > 0 && ab[0].at <= now {
			b.OnData(ab[0].f.Body)
			ab = ab[1:]
		}
		for len(ba) > 0 && ba[0].at <= now {
			a.OnAck(now, ba[0].f.Body)
			ba = ba[1:]
		}
		out = append(out, b.Read()...)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("%d of %d octets", len(out), len(data))
	}
	if a.Resent == 0 {
		t.Fatal("nothing sent again")
	}
}

// directPair runs two ends back to back for 30 s with streams each way
// from 2 s, and lost packets of 160 samples now and then from 12 s. It
// returns the rate of the first end at 11 s each way, the least rate
// after 12 s, and whether both streams arrived whole.
//
//   - s: the two ends.
//   - quiet: what the line carries in a lost packet.
//   - fix: changes what the line carries (mu-law's other zero).
func directPair(t *testing.T, s [2]*Station, quiet float64, fix func(float64) float64) (lightTx, lightRx, least int, loadedAt uint64) {
	d0, d1 := stream(1, 60000), stream(2, 40000)
	var r0, r1 []byte
	x := [2]float64{quiet, quiet}
	g := rand.New(rand.NewPCG(5, 5))
	var drop [2]int
	least = math.MaxInt
	for n := uint64(0); n < 8000*30; n++ {
		if n == 8000*2 {
			s[0].Arq.Write(d0)
			s[1].Arq.Write(d1)
		}
		if n > 8000*12 {
			least = min(least, s[0].TxBps())
		}
		y := [2]float64{s[0].Step(x[1]), s[1].Step(x[0])}
		for k := range 2 {
			if n > 8000*12 && n%160 == 0 && g.IntN(200) == 0 {
				drop[k] = 160
			}
			x[k] = fix(y[k])
			if drop[k] > 0 {
				drop[k]--
				x[k] = quiet
			}
		}
		if loadedAt == 0 && s[0].Loaded() && s[1].Loaded() {
			loadedAt = n
		}
		r1 = append(r1, s[0].Arq.Read()...)
		r0 = append(r0, s[1].Arq.Read()...)
		if n == 8000*11 {
			lightTx, lightRx = s[0].TxBps(), s[1].RxBps()
		}
	}
	if !bytes.Equal(r0, d0) || !bytes.Equal(r1, d1) {
		t.Fatalf("streams: %d of %d, %d of %d", len(r0), len(d0), len(r1), len(d1))
	}
	return lightTx, lightRx, least, loadedAt
}

// TestG711Stations checks two V.ARC/G.711 ends back to back: they load
// the line, go to the light code, go back to the full code after lost
// packets, and carry a stream each way.
func TestG711Stations(t *testing.T) {
	for _, alaw := range []bool{false, true} {
		s := [2]*Station{NewG711Station(alaw, 8000), NewG711Station(alaw, 8000)}
		quiet, light := 0xFF, 56832
		if alaw {
			quiet, light = 0xD5, 60928
		}
		fix := func(v float64) float64 {
			if !alaw && v == 0x7F {
				return 0xFF
			}
			return v
		}
		tx, rx, _, at := directPair(t, s, float64(quiet), fix)
		if at == 0 || at >= 8000 {
			t.Fatalf("alaw %v: loaded at %d", alaw, at)
		}
		if tx != light || rx != light {
			t.Fatalf("alaw %v: light code %d/%d, want %d", alaw, tx, rx, light)
		}
		if b := s[0].TxBps(); b != 48640 {
			t.Fatalf("alaw %v: after lost packets %d", alaw, b)
		}
	}
}

// TestL16Stations checks two V.ARC/L16 ends back to back: the light
// code on a clean line, the full code again after lost packets, and
// the two streams whole.
func TestL16Stations(t *testing.T) {
	var s [2]*Station
	for i := range s {
		s[i] = &Station{}
		s[i].Init(NewL16Tx(), NewL16Rx(), 8000, LineKindWave)
	}
	tx, rx, least, at := directPair(t, s, 0, func(v float64) float64 { return v })
	if at == 0 || tx <= 120000 || tx != rx || least >= tx {
		t.Fatalf("loaded at %d, light %d/%d, least %d", at, tx, rx, least)
	}
}

// TestHello checks the handshake of two mu-law ends: both done, V.ARC/
// G.711 selected, in less than 2 s.
func TestHello(t *testing.T) {
	c := DefaultCaps()
	c.Line = LineULaw
	var h [2]Hello
	h[0].Init(true, 8000, c)
	h[1].Init(false, 8000, c)
	var x [2]float32
	law := func(y float32) float32 {
		return float32(g711.DecodeOctet(g711.ULaw, g711.EncodeSM(g711.ULaw, int32(y*32767)))) / 32768
	}
	n := 0
	for ; n < 8000*10; n++ {
		y0, y1 := h[0].Sample(x[1]), h[1].Sample(x[0])
		x[0], x[1] = law(y0), law(y1)
		if h[0].State() != HelloRunning && h[1].State() != HelloRunning {
			break
		}
	}
	for i := range h {
		if h[i].State() != HelloDone || h[i].Selected() != SelDirect {
			t.Fatalf("end %d: state %d, mode %02X, %s", i, h[i].State(), h[i].Selected(), h[i].Why())
		}
	}
	if n >= 8000*2 {
		t.Fatalf("%d samples", n)
	}
}

// TestProbeFit checks the fit of lines with some gains of the 7 tones.
func TestProbeFit(t *testing.T) {
	fit := func(gain [7]float64, noise float64) int {
		var e ProbeEar
		e.Init(8000)
		g := rand.New(rand.NewPCG(3, 3))
		for n := range 8000 {
			x := 0.0
			if noise > 0 {
				x = g.NormFloat64() * noise
			}
			for k := range 7 {
				x += gain[k] * 0.04 * math.Sin(2*math.Pi*float64(probeTones[k])*float64(n)+float64(k))
			}
			e.Sample(float32(x))
		}
		return e.Fit()
	}
	cases := []struct {
		g     [7]float64
		noise float64
		want  int
	}{
		{[7]float64{1, 1, 1, 1, 1, 1, 1}, 1e-4, 1},
		{[7]float64{1, 1, 0.25, 1, 1, 1, 1}, 1e-4, 2},
		{[7]float64{1, 1, 0.25, 1, 1, 0.1, 0.1}, 1e-4, 3},
		{[7]float64{1, 1, 0.1, 0.1, 0.1, 0.05, 0.05}, 1e-4, 0},
		{[7]float64{1, 1, 0.65, 1, 1, 1, 0.65}, 1e-4, 1},
		{[7]float64{}, 1e-3, -1},
	}
	for i, c := range cases {
		if f := fit(c.g, c.noise); f != c.want {
			t.Errorf("case %d: fit %d, want %d", i, f, c.want)
		}
	}
}

// BenchmarkG711Stations runs two V.ARC/G.711 ends back to back, with
// a stream one way: the cost of one codeword each way.
func BenchmarkG711Stations(b *testing.B) {
	s := [2]*Station{NewG711Station(false, 8000), NewG711Station(false, 8000)}
	data := stream(9, 1<<20)
	x := [2]byte{0xFF, 0xFF}
	for b.Loop() {
		if s[0].Arq.Pending() < 4096 {
			s[0].Arq.Write(data[:4096])
		}
		y0, y1 := s[0].G711Step(x[1]), s[1].G711Step(x[0])
		x[0], x[1] = y0, y1
		s[1].Arq.Read()
	}
}
