// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"bytes"
	"math"
	"testing"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The tests of the start-up: INFO0 and MP, the message mode, the
// loading, the probing and two DCEs on a line. A port of
// dsp/test/vcvm_startup_test.cpp without the cases of the AMR codecs.

// pathMargin is the samples that a path adds to its delay, a margin for
// the clock difference (12 ms).
const pathMargin = 96

// path is a direction of the line, streaming: a delay (and the margin),
// a gain, the far clock ppm off (windowed sinc).
type path struct {
	gain, r, p float64
	in         []float32
	base       int
	out        []float32
}

// newPath returns a path with delay samples of delay, gain, the far
// clock ppm off.
func newPath(delay int, gain, ppm float64) *path {
	return &path{gain: gain, r: 1 + ppm*1e-6, in: make([]float32, delay), out: make([]float32, pathMargin)}
}

// push takes samples in: resampled to the far clock, through the gain,
// onto those to pull.
func (p *path) push(x []float32) {
	p.in = append(p.in, x...)
	const h = 16
	end := p.base + len(p.in)
	for int(math.Floor(p.p))+h < end {
		i := int(math.Floor(p.p))
		f, v := p.p-float64(i), 0.0
		for k := -h + 1; k <= h; k++ {
			j := i + k
			if j < p.base {
				continue
			}
			t := float64(k) - f
			s := 1.0
			if math.Abs(t) >= 1e-9 {
				s = math.Sin(math.Pi*t) / (math.Pi * t)
			}
			v += float64(p.in[j-p.base]) * s * (0.5 + 0.5*math.Cos(math.Pi*t/h))
		}
		p.out = append(p.out, float32(v*p.gain))
		p.p += p.r
	}
	if keep := int(math.Floor(p.p)) - 2*h; keep-p.base > 4096 {
		p.in = append(p.in[:0], p.in[keep-p.base:]...)
		p.base = keep
	}
}

// pull writes the next samples to y: zeros where there are none yet.
func (p *path) pull(y []float32) {
	n := copy(y, p.out)
	clear(y[n:])
	p.out = p.out[:copy(p.out, p.out[n:])]
}

// through returns a signal at fs through a path, whole, with 0.5 s of
// silence after it.
func through(x []float32, fs, delay int, gain, ppm float64) []float32 {
	p := newPath(delay, gain, ppm)
	xx := append(append([]float32(nil), x...), make([]float32, fs/2)...)
	p.push(xx)
	y := make([]float32, len(xx))
	p.pull(y)
	return y
}

// caps16 returns the default capabilities with 16000 Hz and both wide
// combs.
func caps16() Caps {
	c := DefaultCaps()
	c.Fs16, c.Wide, c.Wide400 = true, true, true
	return c
}

// TestInfo0 encodes INFO0 and decodes it back; a bad one is refused.
func TestInfo0(t *testing.T) {
	c := DefaultCaps()
	i := DefaultInfo0()
	i.Modes, i.Combs, i.QuickOffer = c.Modes(), 0x105, true
	o := i.Encode()
	if o[1] != 0xA0 || o[2] != 0xD0 {
		t.Fatalf("octets % x", o)
	}
	var j Info0
	if !j.Decode(o) || j.Combs != 0x105 || !j.QuickOffer || j.QuickAccept || !j.L2() || !j.L3() || j.Level != 6 ||
		j.V44Dict || j.Zstd {
		t.Fatalf("decoded %+v", j)
	}
	i.V44Dict = true
	if o = i.Encode(); o[2] != 0xD8 || !j.Decode(o) || !j.V44Dict || j.Zstd {
		t.Fatalf("V.44 dictionary: % x %+v", o, j)
	}
	i.V44Dict, i.Zstd = false, true
	if o = i.Encode(); o[2] != 0xD4 || !j.Decode(o) || j.V44Dict || !j.Zstd {
		t.Fatalf("zstd: % x %+v", o, j)
	}
	o[0] = 0
	if j.Decode(o) {
		t.Fatal("a bad INFO0 decoded")
	}
}

// TestMp encodes MPs (a comb, the parametric mode, none, the 22.5 ms
// symbol) and decodes them back; a short or bad one is refused.
func TestMp(t *testing.T) {
	m := Mp{Ack: true, RTT: 31, L: Loading{Kind: KindComb, Code: 1, Tones: 11, Rate: 1}}
	for k := range 11 {
		m.L.Load.Phase[k] = map[bool]uint8{true: 0, false: map[bool]uint8{true: 2, false: 3}[k < 6]}[k < 2]
		m.L.Load.Ring[k] = map[bool]uint8{true: 2, false: map[bool]uint8{true: 1, false: 0}[k >= 7]}[k >= 9]
	}
	o := m.Encode()
	if len(o) != 11 || o[0] != 0x88 || o[3] != 0x14 || o[4] != 11 || o[5] != 0x05 {
		t.Fatalf("octets % x", o)
	}
	var d Mp
	if !d.Decode(o) || !d.Ack || d.RTT != 31 || d.L.Kind != KindComb || d.L.Code != 1 || d.L.Rate != 1 ||
		d.L.Load != m.L.Load || d.L.RawBps() != m.L.RawBps() {
		t.Fatalf("decoded %+v", d)
	}
	if want := (4*2 + 5*3 + 2*1 + 2*2) * 50; m.L.RawBps() != want {
		t.Errorf("raw %d bit/s, want %d", m.L.RawBps(), want)
	}
	if d.Decode(o[:len(o)-1]) {
		t.Error("a short MP decoded")
	}
	o[4] = 12
	if d.Decode(o) {
		t.Error("an MP with the tones of another comb decoded")
	}
	m = Mp{RTT: 255, L: Loading{Kind: KindParam, P10: true, Rate: 2}}
	if o = m.Encode(); len(o) != 5 || !d.Decode(o) || d.L.Kind != KindParam || !d.L.P10 || d.L.RawBps() != 400 ||
		d.RTT != 255 {
		t.Fatalf("parametric: % x %+v", o, d)
	}
	m = Mp{RTT: 255}
	if !d.Decode(m.Encode()) || d.L.Kind != KindNone {
		t.Fatalf("none: %+v", d)
	}
	m.L = Loading{Kind: KindComb, Sym22: true, Tones: 16}
	m.L.Load.All(16, 2)
	if !d.Decode(m.Encode()) || !d.L.Sym22 || d.L.RawBps() != 1422 {
		t.Fatalf("22.5 ms: %+v %d", d.L, d.L.RawBps())
	}
}

// messages sends two messages 100 ms apart from one DCE to the other
// and returns what came.
func messages(t *testing.T, fs int, param, calling bool, ppm float64) []Msg {
	var tx MsgTx
	var rx MsgRx
	if tx.Init(fs, param, calling) != nil || rx.Init(fs, param, calling) != nil {
		t.Fatal("init")
	}
	x := make([]float32, fs/5)
	b := make([]byte, 20)
	for i := range b {
		b[i] = byte(i*37 + 1)
	}
	x = tx.Send([]byte{0x7e, 0x7d, 0x00, 0xff, 0x12}, x)
	x = append(x, make([]float32, fs/10)...)
	x = tx.Send(b, x)
	y := through(x, fs, 41, 0.5, ppm)
	pushAll(&rx, y)
	var out []Msg
	for {
		m, ok := rx.Get()
		if !ok {
			return out
		}
		out = append(out, m)
	}
}

// pushAll gives a receiver y in blocks of 160.
func pushAll(r interface{ Push([]float32) }, y []float32) {
	for i := 0; i < len(y); i += 160 {
		r.Push(y[i:min(i+160, len(y))])
	}
}

// TestMessagesClean sends the messages at both rates, in P20 and V.21,
// each way, on a clean line: both come whole and in order.
func TestMessagesClean(t *testing.T) {
	b19 := byte(19*37 + 1 - 512)
	for _, fs := range []int{8000, 16000} {
		for _, param := range []bool{true, false} {
			for _, calling := range []bool{true, false} {
				v := messages(t, fs, param, calling, 200)
				if len(v) != 2 || !v[0].OK || !v[1].OK || len(v[0].Octets) != 5 || len(v[1].Octets) != 20 ||
					v[1].Octets[19] != b19 || v[0].End >= v[1].Start {
					t.Errorf("%d Hz param %v calling %v: %+v", fs, param, calling, v)
				}
			}
		}
	}
}

// TestMessagesV21Alignments sends an MP in V.21 after silences of 27
// lengths in turn: each comes whole (the bit clock pulls in from each
// phase of the first bit).
func TestMessagesV21Alignments(t *testing.T) {
	mp := Mp{RTT: 12, L: Loading{Kind: KindComb, Tones: 16}}
	mp.L.Load.All(16, 3)
	for k := range 16 {
		mp.L.Load.Ring[k] = 2
	}
	o := mp.Encode()
	for lead := 32000; lead < 32027; lead++ {
		var tx MsgTx
		var rx MsgRx
		tx.Init(8000, false, true)
		rx.Init(8000, false, true)
		x := tx.Send(o, make([]float32, lead))
		pushAll(&rx, through(x, 8000, 480, 0.7, -100))
		g, ok := rx.Get()
		if !ok || !g.OK || !bytes.Equal(g.Octets, o) {
			t.Errorf("lead %d: %v %+v", lead, ok, g)
		}
	}
}

// fill sets c as the measurements of comb code (and sym22) with the
// phase error sigma and the amplitude error sa on each tone, at -1 dB
// and no errors.
func fill(c *CombMeas, code int, sym22 bool, sigma, sa float32) {
	var cb Comb
	cb.Init(code, []int{8000, 16000, 32000}[code/3], sym22)
	*c = CombMeas{OK: true, Code: code, Sym22: sym22, Tones: cb.Tones, N: 27}
	for k := range cb.Tones {
		c.Sigma[k], c.SigmaA[k], c.LevelDB[k] = sigma, sa, -1
	}
}

// narrow returns the measurements of a narrowband probing: each tone of
// each comb (and L2's) with the phase error sigma and the amplitude
// error sa, P20 and P10 clean.
func narrow(sigma, sa float32) ProbeMeas {
	m := ProbeMeas{NComb: 3, L3: true, N20: 40, N10: 80}
	for i := range 3 {
		fill(&m.Comb[i], i, false, sigma, sa)
	}
	fill(&m.L2, 0, true, sigma, sa)
	return m
}

// allSym22 is all the modes with the 22.5 ms symbol.
const allSym22 = MAll | MSym22

// TestLoadingOrders checks the loading for each phase and amplitude
// error: the bits of a tone, the rings and the code rate at the
// thresholds.
func TestLoadingOrders(t *testing.T) {
	m := narrow(5, 0.3)
	l := Choose(&m, allSym22)
	if l.Kind != KindComb || l.Code != 0 || l.Sym22 || l.RawBps() != 16*5*50 || l.Rate != 2 {
		t.Fatalf("5 degrees: %s", l.String())
	}
	if l = Choose(&m, allSym22&^(M8DPSK|MRings)); l.RawBps() != 1600 {
		t.Errorf("DQPSK alone: %s", l.String())
	}
	for _, c := range []struct {
		sigma, sa float32
		pb, rb    uint8
		rate      int
	}{{9, 0.8, 3, 1, -1}, {9.1, 0.81, 2, 0, 2}, {20, 1, 2, 0, 0}} {
		m = narrow(c.sigma, c.sa)
		l = Choose(&m, allSym22)
		if l.Load.Phase[0] != c.pb || l.Load.Ring[0] != c.rb || (c.rate >= 0 && l.Rate != c.rate) {
			t.Errorf("%v degrees %v dB: %s", c.sigma, c.sa, l.String())
		}
	}
}

// TestLoadingBandAndComb checks the loading in the band of a codec, for
// a noisy comb, for the 22.5 ms symbol and with measured errors.
func TestLoadingBandAndComb(t *testing.T) {
	m := narrow(5, 1)
	for _, c := range []*CombMeas{&m.Comb[0], &m.Comb[1], &m.Comb[2], &m.L2} {
		var cb Comb
		cb.Init(c.Code, 8000, c.Sym22)
		for k := range cb.Tones {
			if cb.Freq(k) > 2500 {
				c.LevelDB[k] = -25
			}
		}
	}
	if l := Choose(&m, allSym22); l.Code != 0 || l.Loaded() != 11 {
		t.Errorf("the band: %s", l.String())
	}
	m = narrow(5, 1)
	for k := range 16 {
		m.Comb[0].Sigma[k], m.L2.Sigma[k] = 25, 25
	}
	if l := Choose(&m, allSym22); l.Code != 1 || l.RawBps() != 11*3*50 {
		t.Errorf("N300: %s", l.String())
	}
	m = narrow(15, 1)
	for k := range 16 {
		m.L2.Sigma[k] = 8
	}
	if l := Choose(&m, allSym22); !l.Sym22 || l.RawBps() != 2133 {
		t.Errorf("22.5 ms: %s", l.String())
	}
	if l := Choose(&m, allSym22&^MSym22); l.Sym22 {
		t.Errorf("22.5 ms not allowed: %s", l.String())
	}
	m = narrow(5, 1)
	for k := range 16 {
		m.Comb[0].Errs[k] = 1
	}
	if l := Choose(&m, allSym22&^M8DPSK); l.Rate != 0 {
		t.Errorf("errors: %s", l.String())
	}
}

// TestLoadingParametric checks the parametric mode for three good
// tones, P10 or P20 by their errors, none for too many; the comb where
// four tones carry more.
func TestLoadingParametric(t *testing.T) {
	m := narrow(30, 1)
	for i := range 3 {
		for k := range 3 {
			m.Comb[i].Sigma[k] = 5
		}
	}
	if l := Choose(&m, allSym22); l.Kind != KindParam || !l.P10 {
		t.Fatalf("three tones: %s", l.String())
	}
	m.E10 = 2
	if l := Choose(&m, allSym22); l.Kind != KindParam || l.P10 || l.RawBps() != 200 || l.Rate != 2 {
		t.Errorf("P20: %s", l.String())
	}
	m.E20 = 1
	if l := Choose(&m, allSym22); l.Kind != KindParam || l.Rate != 0 {
		t.Errorf("P20 with an error: %s", l.String())
	}
	m.E20 = 2
	if l := Choose(&m, allSym22); l.Kind != KindNone {
		t.Errorf("P20 with two errors: %s", l.String())
	}
	m.E20 = 0
	if l := Choose(&m, allSym22&^MParam); l.Kind != KindNone {
		t.Errorf("no parametric mode: %s", l.String())
	}
	m.Comb[0].Sigma[3] = 5
	if l := Choose(&m, allSym22); l.Kind != KindComb {
		t.Errorf("four tones: %s", l.String())
	}
	m.E10 = 0
	for k := range 4 {
		m.Comb[0].Sigma[k] = 19
	}
	if l := Choose(&m, allSym22); l.Kind != KindParam || !l.P10 {
		t.Errorf("four noisy tones against P10: %s", l.String())
	}
}

// TestProbeClean sends the probing on a clean line at 8000 and 16000 Hz:
// each comb is measured with small errors, the densest is fully loaded,
// the end is where it is.
func TestProbeClean(t *testing.T) {
	const ppm = -150
	for _, fs := range []int{8000, 16000} {
		p := Probe{Fs: fs, Combs: ProbeCombs(fs, allSym22|MWide400), L2: true, L3: true, Tap: dsp.ScrGPA}
		x := ProbeSend(&p, make([]float32, fs/5))
		n := len(x) - fs/5
		y := through(x, fs, 53, 0.5, ppm)
		var rx ProbeRx
		if err := rx.Init(&p); err != nil {
			t.Fatal(err)
		}
		rx.Start(fs / 10)
		pushAll(&rx, y[fs/10:])
		if !rx.Done() {
			t.Fatalf("%d Hz: not done", fs)
		}
		want := float64(fs/5+53+pathMargin) + float64(n)*(1-ppm*1e-6)
		if e := float64(rx.End()); e < want-8 || e > want+8 {
			t.Errorf("%d Hz: end %v, want %v", fs, e, want)
		}
		m := rx.Meas()
		if m.NComb != 3 {
			t.Fatalf("%d Hz: %d combs", fs, m.NComb)
		}
		for _, c := range append([]CombMeas{}, m.Comb[0], m.Comb[1], m.Comb[2], m.L2) {
			mx := float32(0)
			for k := range c.Tones {
				mx = max(mx, c.Sigma[k])
			}
			if !c.OK || mx >= 2 || (!c.Sym22 && c.N != L1Syms-3) {
				t.Errorf("%d Hz comb %d: ok %v n %d sigma %v", fs, c.Code, c.OK, c.N, mx)
			}
		}
		if !m.L3 || m.N20 != 40 || m.N10 != 80 || m.E20+m.E10 != 0 {
			t.Errorf("%d Hz L3: %+v", fs, m)
		}
		l := Choose(m, allSym22|MWide400)
		code := 0
		if fs == 16000 {
			code = 3
		}
		if l.Kind != KindComb || l.Code != code || l.Rate != 2 || l.RawBps() != l.Tones*5*50 {
			t.Errorf("%d Hz: %s", fs, l.String())
		}
	}
}

// callResult is the outcome of the start-up of both DCEs.
type callResult struct {
	a, b Startup // calling, answering
	ok   bool
	secs float64
}

// startupCall runs the start-up of both DCEs through a line at fs, 60
// ms each way, the clocks ppm apart, and checks it: done on both, the
// loading of each the other's, the round trips.
func startupCall(t *testing.T, fs int, ppm float64, ca, cb Caps, modesA, modesB int) *callResult {
	t.Helper()
	c := &callResult{}
	k := DefaultStartupConfig()
	k.Fs, k.Own, k.Peer, k.Modes = fs, ca, cb, modesA
	if err := c.a.Init(&k); err != nil {
		t.Fatal(err)
	}
	k.Calling, k.Own, k.Peer, k.Modes = false, cb, ca, modesB
	if err := c.b.Init(&k); err != nil {
		t.Fatal(err)
	}
	ab, ba := newPath(fs*60/1000, 0.5, ppm), newPath(fs*60/1000, 0.7, -ppm)
	n := fs / 50
	ia, oa, ib, ob := make([]float32, n), make([]float32, n), make([]float32, n), make([]float32, n)
	s := 0
	for ; s < 40*fs; s += n {
		ba.pull(ia)
		c.a.Process(ia, oa)
		ab.push(oa)
		ab.pull(ib)
		c.b.Process(ib, ob)
		ba.push(ob)
		if c.a.State() != StartupRunning && c.b.State() != StartupRunning {
			break
		}
	}
	c.secs = float64(s) / float64(fs)
	c.ok = c.a.State() == StartupDone && c.b.State() == StartupDone
	if !c.ok {
		t.Errorf("not done\ncalling:\n%sanswering:\n%s", c.a.Log(), c.b.Log())
		return c
	}
	same := func(x, y *Loading) bool {
		return x.Kind == y.Kind && x.Code == y.Code && x.Sym22 == y.Sym22 && x.P10 == y.P10 && x.Rate == y.Rate &&
			x.RawBps() == y.RawBps()
	}
	if !same(c.a.RxLoading(), c.b.TxLoading()) || !same(c.b.RxLoading(), c.a.TxLoading()) {
		t.Errorf("the loadings differ\ncalling:\n%sanswering:\n%s", c.a.Log(), c.b.Log())
	}
	if d := c.a.DoneAt() - c.b.DoneAt(); d > 3*fs || d < -3*fs {
		t.Errorf("done %d samples apart", d)
	}
	for _, r := range []int{c.a.RTTMs(), c.b.RTTMs()} {
		if r < 110 || r > 260 {
			t.Errorf("round trip %d ms\ncalling:\n%sanswering:\n%s", r, c.a.Log(), c.b.Log())
		}
	}
	return c
}

// TestStartupClean runs the start-up on a clean line: P20 messages, N200
// at 4000 bit/s both ways, in under 20 s.
func TestStartupClean(t *testing.T) {
	c := startupCall(t, 8000, 100, DefaultCaps(), DefaultCaps(), MAll, MAll)
	if !c.ok {
		return
	}
	for _, s := range []*Startup{&c.a, &c.b} {
		l := s.RxLoading()
		if !s.ParamMessages() || l.Kind != KindComb || l.Code != 0 || l.RawBps() != 4000 {
			t.Errorf("%s", l.String())
		}
	}
	if c.secs >= 20 {
		t.Errorf("%.1f s", c.secs)
	}
	t.Logf("calling:\n%s", c.a.Log())
}

// TestStartupWide runs the start-up at 16000 Hz: a wide comb both ways.
func TestStartupWide(t *testing.T) {
	c := startupCall(t, 16000, 0, caps16(), caps16(), MAll, MAll)
	if !c.ok {
		return
	}
	for _, s := range []*Startup{&c.a, &c.b} {
		if l := s.RxLoading(); l.Kind != KindComb || l.Code < 3 {
			t.Errorf("%s", l.String())
		}
	}
}

// TestStartupV21Messages runs the start-up with V.21 messages (no
// parametric mode on one side), and with DQPSK alone.
func TestStartupV21Messages(t *testing.T) {
	nb := DefaultCaps()
	nb.Param = false
	c := startupCall(t, 8000, -100, DefaultCaps(), nb, MAll, MAll)
	if c.ok && (c.a.ParamMessages() || c.a.Meas().L3 || c.a.RxLoading().Code != 0) {
		t.Errorf("V.21: %s", c.a.Log())
	}
	d := startupCall(t, 8000, 0, DefaultCaps(), DefaultCaps(), MAll&^(M8DPSK|MRings), MAll)
	if d.ok && (d.a.RxLoading().RawBps() != 1600 || d.b.RxLoading().RawBps() != 1600) {
		t.Errorf("DQPSK alone: %s %s", d.a.RxLoading().String(), d.b.RxLoading().String())
	}
}
