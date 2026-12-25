// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/D-Modem/dmodem-go/link/compress"
)

// testOwner is the modem core of a test: a queue of characters to send,
// the characters received, and the changes of the link.
type testOwner struct {
	tx     []byte
	rx     []byte
	status []Status
	rate   int
	// slow, when not 0, takes at most slow characters at each write.
	slow int
	// hstBps is the rate of the change to HST (0: none); hstTurns
	// counts the turns of its channels.
	hstBps, hstTurns int
	// syncCmds are the in-band commands of V.80 that came.
	syncCmds []SyncCommand
	// usr are the reports of the remote feature upgrade.
	usr []UsrReport
}

func (o *testOwner) ReadChars(buf []byte) int {
	n := copy(buf, o.tx)
	o.tx = o.tx[n:]
	return n
}

func (o *testOwner) WriteChars(buf []byte) int {
	n := len(buf)
	if o.slow > 0 {
		n = min(n, o.slow)
	}
	o.rx = append(o.rx, buf[:n]...)
	return n
}

func (o *testOwner) Status(s Status) { o.status = append(o.status, s) }
func (o *testOwner) TxRate() int     { return o.rate }
func (o *testOwner) TxBuffered() int { return len(o.tx) }
func (o *testOwner) HST(bps int)     { o.hstBps = bps }
func (o *testOwner) HSTTurn()        { o.hstTurns++ }

func (o *testOwner) UsrFeature(r UsrReport) { o.usr = append(o.usr, r) }

// has tells whether the owner heard the change s.
func (o *testOwner) has(s Status) bool {
	for _, x := range o.status {
		if x == s {
			return true
		}
	}
	return false
}

// pair is two links back to back, with a line that can flip bits.
type pair struct {
	a, b   Link
	oa, ob testOwner
	r      *rand.Rand
	ber    float64 // the bit error rate of the line
	// delay is the bits on the line in each direction.
	ab, ba []byte
}

// newPair makes two links: a is the caller.
func newPair(t *testing.T, ca, cb Config, delay int) *pair {
	t.Helper()
	p := &pair{r: rand.New(rand.NewPCG(7, 9))}
	p.oa.rate, p.ob.rate = 2400, 2400
	if testing.Verbose() {
		p.a.Log = func(f string, args ...any) { t.Logf("A: "+f, args...) }
		p.b.Log = func(f string, args ...any) { t.Logf("B: "+f, args...) }
	}
	if err := p.a.Init(&p.oa, true, ca); err != nil {
		t.Fatal(err)
	}
	if err := p.b.Init(&p.ob, false, cb); err != nil {
		t.Fatal(err)
	}
	p.a.SetOnline(true)
	p.b.SetOnline(true)
	p.a.Start(true, ca.Detect, false)
	p.b.Start(true, cb.Detect, false)
	p.ab = make([]byte, delay)
	p.ba = make([]byte, delay)
	for i := range delay {
		p.ab[i], p.ba[i] = 1, 1
	}
	return p
}

// run moves n bits each way, in blocks of 24 bits (10 ms at 2400 bit/s).
func (p *pair) run(n int) {
	buf := make([]byte, 24)
	for i := 0; i < n; i += len(buf) {
		p.a.GetBits(buf)
		p.ab = append(p.ab, p.noise(buf)...)
		p.b.GetBits(buf)
		p.ba = append(p.ba, p.noise(buf)...)
		p.b.PutBits(p.ab[:len(buf)])
		p.ab = p.ab[len(buf):]
		p.a.PutBits(p.ba[:len(buf)])
		p.ba = p.ba[len(buf):]
	}
}

// noise returns a copy of bits with errors at the bit error rate.
func (p *pair) noise(bits []byte) []byte {
	out := bytes.Clone(bits)
	if p.ber > 0 {
		for i := range out {
			if p.r.Float64() < p.ber {
				out[i] ^= 1
			}
		}
	}
	return out
}

// testData returns n bytes of text with some random parts.
func testData(n int) []byte {
	r := rand.New(rand.NewPCG(3, 4))
	var b bytes.Buffer
	for b.Len() < n {
		if r.IntN(3) == 0 {
			for range 40 {
				b.WriteByte(byte(r.IntN(256)))
			}
		} else {
			b.WriteString("The quick brown fox jumps over the lazy dog. ")
		}
	}
	return b.Bytes()[:n]
}

// TestLinkZstdRetry checks the offer without zstd: the answerer passes
// over an XID command with zstd, as an older V.42 does (the USRobotics
// Courier). After its first XID goes unanswered, the caller offers the
// rest again without zstd, and the link comes up with V.44.
func TestLinkZstdRetry(t *testing.T) {
	ca := DefaultConfig()
	ca.Comp42, ca.Comp44, ca.Zstd = 3, 3, true
	cb := ca
	cb.Zstd = false
	p := newPair(t, ca, cb, 30)
	var logA []string
	p.a.Log = func(f string, args ...any) { logA = append(logA, fmt.Sprintf(f, args...)) }
	p.b.lapm.ignoreZstd = true
	for range 40 {
		if p.oa.has(Up) && p.ob.has(Up) {
			break
		}
		p.run(2400)
	}
	if !p.oa.has(Up) || !p.ob.has(Up) {
		t.Fatalf("not up: A %v, B %v", p.oa.status, p.ob.status)
	}
	if ca, cb := p.a.Compression(), p.b.Compression(); ca != "V44" || cb != "V44" {
		t.Errorf("compression %s/%s, want V44", ca, cb)
	}
	if !slices.Contains(logA, "ec: XID unanswered: offered without zstd.") {
		t.Errorf("no offer without zstd in the log of A: %q", logA)
	}
}

// TestLink runs two links with LAPM, MNP or plain characters over a
// clean line and a noisy line, with and without compression, and sends
// data both ways.
func TestLink(t *testing.T) {
	mnpOnly := Config{MNP: true, MNP5: true}
	mnp7 := Config{MNP: true, MNP5: true, MNP7: true}
	mnp7Only := Config{MNP: true, MNP7: true}
	v44 := DefaultConfig()
	v44.Comp42, v44.Comp44 = 3, 3
	v44Small := v44
	v44Small.V44Codewords, v44Small.V44MaxString, v44Small.V44History = 256, 32, 512
	v44Only := v44
	v44Only.Comp42 = 0
	v44Preset := v44
	v44Preset.V44Preset = true
	zstd := v44
	zstd.Zstd = true
	zstdDict := zstd
	zstdDict.ZstdDict = compress.ZstdDictID
	// A window of 1 kB, with no dictionary: that of V.cvm does not fit
	// in it (the link then falls back to V.44, as the C++ modem does).
	zstdSmall := zstd
	zstdSmall.ZstdWindow = 10
	zstdSmallDict := zstdDict
	zstdSmallDict.ZstdWindow = 10
	cases := []struct {
		name  string
		ca    Config
		cb    Config
		ber   float64
		proto Protocol
		comp  string
	}{
		{"V42bis", DefaultConfig(), DefaultConfig(), 0, LAPM, "V42bis"},
		{"no compression", Config{EC: true, Detect: true, FCS32: true}, DefaultConfig(), 0, LAPM, "NONE"},
		{"FCS-16", Config{EC: true, Detect: true, Comp: 3}, DefaultConfig(), 0, LAPM, "V42bis"},
		{"noisy line", DefaultConfig(), DefaultConfig(), 1e-4, LAPM, "V42bis"},
		{"no detection", Config{EC: true, Comp: 3, FCS32: true}, Config{EC: true, Comp: 3, FCS32: true}, 0, LAPM, "V42bis"},
		{"V44", v44, v44, 0, LAPM, "V44"},
		{"V44 noisy line", v44, v44, 1e-4, LAPM, "V44"},
		{"V44 small", v44Small, v44, 0, LAPM, "V44"},
		{"V44 answerer small", v44, v44Small, 0, LAPM, "V44"},
		{"V44 to V42bis", v44, DefaultConfig(), 0, LAPM, "V42bis"},
		{"V42bis to V44", DefaultConfig(), v44, 0, LAPM, "V42bis"},
		{"V44 only to V42bis", v44Only, DefaultConfig(), 0, LAPM, "NONE"},
		{"V44 with MNP only", v44, mnpOnly, 0, MNP, "MNP5"},
		{"V44 preset dictionary", v44Preset, v44Preset, 1e-4, LAPM, "V44"},
		{"ZSTD", zstd, zstd, 0, LAPM, "ZSTD"},
		{"ZSTD noisy line", zstdDict, zstdDict, 1e-4, LAPM, "ZSTD"},
		{"ZSTD dictionary", zstdDict, zstdDict, 0, LAPM, "ZSTD"},
		{"ZSTD dictionary on one side", zstdDict, zstd, 0, LAPM, "ZSTD"},
		{"ZSTD small window", zstdSmall, zstd, 0, LAPM, "ZSTD"},
		{"ZSTD small window against a dictionary", zstdSmall, zstdDict, 0, LAPM, "ZSTD"},
		{"ZSTD dictionary larger than the window", zstdSmallDict, zstdSmallDict, 0, LAPM, "V44"},
		{"ZSTD to V44", zstd, v44, 0, LAPM, "V44"},
		{"V44 to ZSTD", v44, zstd, 0, LAPM, "V44"},
		{"ZSTD to V42bis", zstd, DefaultConfig(), 0, LAPM, "V42bis"},
		{"ZSTD with MNP only", zstd, mnpOnly, 0, MNP, "MNP5"},
		{"answerer without error correction", DefaultConfig(), Config{}, 0, None, "NONE"},
		{"caller without error correction", Config{}, DefaultConfig(), 0, None, "NONE"},
		{"MNP 5", mnpOnly, mnpOnly, 0, MNP, "MNP5"},
		{"MNP 7", mnp7, mnp7, 0, MNP, "MNP7"},
		{"MNP 7 noisy line", mnp7, mnp7, 1e-4, MNP, "MNP7"},
		{"MNP 7 octets noisy line", Config{MNP: true, MNPMode: 2, MNP7: true}, mnp7, 1e-4, MNP, "MNP7"},
		{"MNP 7 only to MNP 5", mnp7, mnpOnly, 0, MNP, "MNP5"},
		{"MNP 5 to MNP 7", mnpOnly, mnp7, 0, MNP, "MNP5"},
		{"MNP 7 only", mnp7Only, mnp7, 0, MNP, "MNP7"},
		{"MNP 7 only to MNP 5 only", mnp7Only, mnpOnly, 0, MNP, "NONE"},
		{"MNP 7 with V42bis", Config{MNP: true, MNPFirst: true, MNPV42bis: true, Comp: 3, MNP7: true}, Config{MNP: true, MNP7: true, Comp: 3}, 0, MNP, "V42bis"},
		{"MNP V42bis", Config{MNP: true, MNPV42bis: true, Comp: 3}, Config{MNP: true, Comp: 3}, 0, MNP, "V42bis"},
		{"MNP octets", Config{MNP: true, MNPMode: 2}, mnpOnly, 0, MNP, "NONE"},
		{"MNP small", Config{MNP: true, MNPK: 2, MNPInfo: 64}, mnpOnly, 0, MNP, "NONE"},
		{"MNP noisy line", mnpOnly, mnpOnly, 1e-4, MNP, "MNP5"},
		{"MNP octets noisy line", Config{MNP: true, MNPMode: 2, MNP5: true}, mnpOnly, 1e-4, MNP, "MNP5"},
		{"answerer with MNP only", DefaultConfig(), mnpOnly, 0, MNP, "MNP5"},
		{"caller with MNP only", mnpOnly, DefaultConfig(), 0, MNP, "MNP5"},
		{"X.75", Config{B2: B2X75}, Config{B2: B2X75}, 0, X75, "NONE"},
		{"X.75 noisy line", Config{B2: B2X75}, Config{B2: B2X75}, 1e-4, X75, "NONE"},
		{"V.120", Config{B2: B2V120}, Config{B2: B2V120}, 0, V120, "NONE"},
		{"V.120 noisy line", Config{B2: B2V120}, Config{B2: B2V120}, 1e-4, V120, "NONE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPair(t, tc.ca, tc.cb, 30)
			p.ber = tc.ber
			// The handshake (MNP is tried for some seconds before the
			// plain characters), then the data.
			for range 20 {
				if p.oa.has(Up) && p.ob.has(Up) {
					break
				}
				p.run(2400)
			}
			if !p.oa.has(Up) || !p.ob.has(Up) {
				t.Fatalf("not up: A %v, B %v", p.oa.status, p.ob.status)
			}
			if p.a.Protocol() != tc.proto || p.b.Protocol() != tc.proto {
				t.Fatalf("protocol %v/%v, want %v", p.a.Protocol(), p.b.Protocol(), tc.proto)
			}
			if ca, cb := p.a.Compression(), p.b.Compression(); ca != tc.comp || cb != tc.comp {
				t.Errorf("compression %s/%s, want %s", ca, cb, tc.comp)
			}
			da, db := testData(5000), testData(3000)
			p.oa.tx = bytes.Clone(da)
			p.ob.tx = bytes.Clone(db)
			for range 100 {
				p.run(2400)
				if bytes.HasSuffix(p.ob.rx, da) && bytes.Equal(p.oa.rx, db) {
					break
				}
			}
			// An answerer without V.42 gives the ODPs of the caller to
			// its DTE as characters, as the C++ modem does.
			if tc.proto == None && !tc.cb.EC && !tc.cb.MNP {
				if !bytes.HasSuffix(p.ob.rx, da) {
					t.Errorf("B received %d bytes, not ending with the %d sent", len(p.ob.rx), len(da))
				}
			} else if !bytes.Equal(p.ob.rx, da) {
				t.Errorf("B received %d of %d bytes, equal prefix %v", len(p.ob.rx), len(da), bytes.HasPrefix(da, p.ob.rx))
			}
			if !bytes.Equal(p.oa.rx, db) {
				t.Errorf("A received %d of %d bytes", len(p.oa.rx), len(db))
			}
			sa := p.a.Stats()
			t.Logf("A: %+v", sa)
			// The hang-up: DISC, then UA (LAPM); LD (MNP).
			if tc.proto != None {
				p.a.Disconnect()
				p.run(2400)
				if !p.oa.has(Released) || !p.ob.has(Released) {
					t.Errorf("not released: A %v, B %v", p.oa.status, p.ob.status)
				}
			}
		})
	}
}

// TestSlowDTE checks that a DTE that takes few characters at a time
// gets all the data: LAPM holds the rest and tells the remote that it
// is busy.
func TestSlowDTE(t *testing.T) {
	p := newPair(t, DefaultConfig(), DefaultConfig(), 30)
	p.run(2400 * 3)
	p.ob.slow = 3
	da := testData(4000)
	p.oa.tx = bytes.Clone(da)
	for range 100 {
		p.run(2400)
		if len(p.ob.rx) == len(da) {
			break
		}
	}
	if !bytes.Equal(p.ob.rx, da) {
		t.Fatalf("B received %d of %d bytes", len(p.ob.rx), len(da))
	}
}

// TestDeadRemote checks that LAPM releases the call when the remote
// stops answering (N400).
func TestDeadRemote(t *testing.T) {
	p := newPair(t, DefaultConfig(), DefaultConfig(), 30)
	p.run(2400 * 3)
	p.oa.tx = testData(2000)
	p.b.Stop()
	p.run(2400 * 60)
	if !p.oa.has(Released) || !p.a.Stats().Failed {
		t.Fatalf("A not released: %v %+v", p.oa.status, p.a.Stats())
	}
}

// BenchmarkLink measures one second of a 2400 bit/s link with data
// both ways: LAPM with V.42bis, MNP with MNP 5, and X.75.
func BenchmarkLink(b *testing.B) {
	for _, bc := range []struct {
		name string
		cfg  Config
	}{
		{"LAPM", DefaultConfig()},
		{"MNP", Config{MNP: true, MNP5: true}},
		{"X.75", Config{B2: B2X75}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			t := &testing.T{}
			p := newPair(t, bc.cfg, bc.cfg, 30)
			for range 10 {
				p.run(2400)
			}
			if !p.oa.has(Up) {
				b.Fatal("not up")
			}
			data := testData(1 << 20)
			b.ResetTimer()
			for b.Loop() {
				p.oa.tx = data
				p.run(2400)
				p.ob.rx = p.ob.rx[:0]
			}
		})
	}
}
