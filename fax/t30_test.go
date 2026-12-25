// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/g711"
)

// textPage makes a page that looks like text: rows of short black
// runs, with white lines between the rows of text.
//
//   - seed: the pseudo random seed.
//   - rows: the rows of the page.
//   - fine: 196 lines an inch.
func textPage(seed int64, rows int, fine bool) *t4.Page {
	rnd := rand.New(rand.NewSource(seed))
	p := t4.NewPage(t4.Width, fine)
	row := make([]byte, t4.Stride(t4.Width))
	for y := range rows {
		clear(row)
		if y%24 < 16 {
			for x := 100 + rnd.Intn(20); x < t4.Width-100; x += 4 + rnd.Intn(20) {
				for k := range 1 + rnd.Intn(4) {
					row[(x+k)>>3] |= 0x80 >> ((x + k) & 7)
				}
			}
		}
		p.AddRow(row)
	}
	return p
}

// faxCall runs a call between two machines through G.711 mu-law, with
// white noise, until both are done. It returns the status of each and
// the pages that the receiver got.
//
//   - snd, rcv: the configurations; the call sets Sending, NextPage
//     and PageReceived.
//   - pages: the pages to send.
//   - noise: the rms of the noise on each direction.
func faxCall(t *testing.T, snd, rcv Config, pages []*t4.Page, noise float64) (Status, Status, []*t4.Page) {
	t.Helper()
	var got []*t4.Page
	next := 0
	snd.Sending = true
	snd.NextPage = func() *t4.Page {
		if next >= len(pages) {
			return nil
		}
		next++
		return pages[next-1]
	}
	rcv.PageReceived = func(p *t4.Page) { got = append(got, p) }
	if testing.Verbose() {
		snd.Log = func(f string, a ...any) { t.Logf("snd "+f, a...) }
		rcv.Log = func(f string, a ...any) { t.Logf("rcv "+f, a...) }
	}
	a, b := New(snd), New(rcv)
	rnd := rand.New(rand.NewSource(9))
	const n = 160
	ain, aout := make([]int16, n), make([]int16, n)
	bin, bout := make([]int16, n), make([]int16, n)
	oct := make([]byte, n)
	line := func(dst, src []int16) {
		g711.Encode(g711.ULaw, oct, src)
		g711.Decode(g711.ULaw, dst, oct)
		for i, x := range dst {
			dst[i] = int16(max(-32768, min(32767, float64(x)+noise*rnd.NormFloat64())))
		}
	}
	for f := 0; f < 50*600; f++ {
		a.Process(ain, aout)
		b.Process(bin, bout)
		line(bin, aout)
		line(ain, bout)
		if a.Status().Done && b.Status().Done {
			break
		}
	}
	return a.Status(), b.Status(), got
}

// TestGoToGo sends documents between two Go fax machines: each rate
// family, with and without ECM, in MH, MR, MMR and T.85 (with ECM when
// both have it), fine and standard,
// a receiver that takes only V.27ter, and V.34 half-duplex (with a
// machine that has no V.34 at the other end too).
func TestGoToGo(t *testing.T) {
	cases := []struct {
		name     string
		snd, rcv Config
		bps      int // 0: any rate
		mmr, mr  bool
		noise    float64
	}{
		{"V.17 MR", Config{}, Config{}, 14400, false, true, 0},
		{"V.17 MH", Config{MHOnly: true}, Config{}, 14400, false, false, 0},
		{"V.29", Config{MaxBps: 9600}, Config{}, 9600, false, true, 0},
		{"V.27ter", Config{}, Config{Modems: ModemV27}, 4800, false, true, 0},
		{"ECM MMR", Config{ECM: true}, Config{ECM: true, NoT85: true}, 14400, true, false, 0},
		{"ECM MR", Config{ECM: true, NoMMR: true, NoT85: true}, Config{ECM: true, MaxBps: 9600}, 9600, false, true, 0},
		{"ECM V.29 MMR", Config{ECM: true}, Config{ECM: true, MaxBps: 9600}, 9600, true, false, 0},
		{"ECM noisy", Config{ECM: true}, Config{ECM: true}, 0, true, false, 600},
		{"ECM sender only", Config{ECM: true}, Config{}, 14400, false, true, 0},
		{"V.34", Config{ECM: true, V34: true}, Config{ECM: true, V34: true}, 0, true, false, 0},
		{"V.34 at 24000", Config{ECM: true, V34: true, V34MaxBps: 24000}, Config{ECM: true, V34: true}, 24000, true, false, 0},
		{"V.34 noisy", Config{ECM: true, V34: true}, Config{ECM: true, V34: true}, 0, true, false, 200},
		{"V.34 sender only", Config{ECM: true, V34: true}, Config{ECM: true}, 14400, true, false, 0},
		{"V.34 receiver only", Config{ECM: true}, Config{ECM: true, V34: true}, 14400, true, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pages := []*t4.Page{textPage(1, 1100, true), textPage(2, 500, false), textPage(3, 1000, true)}
			c.snd.Ident, c.rcv.Ident = "+1 555 0100", "+1 555 0199"
			s, r, got := faxCall(t, c.snd, c.rcv, pages, max(c.noise, 30))
			if s.Result != OK || r.Result != OK || !s.Complete || !r.Complete {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			// (T.85 in place of MMR when both have it)
			t85 := c.snd.ECM && c.rcv.ECM && !c.snd.NoT85 && !c.rcv.NoT85
			mmr := c.mmr && !t85
			if (c.bps != 0 && s.Bps != c.bps) || r.MMR != mmr || s.MMR != mmr || r.MR != c.mr || r.ECM != (c.snd.ECM && c.rcv.ECM) ||
				r.T85 != t85 || s.T85 != t85 ||
				s.V34 != (c.snd.V34 && c.rcv.V34) || r.V34 != s.V34 || (s.V34 && c.noise == 0 && s.Bps < 24000) {
				t.Fatalf("sender %+v, receiver %+v", s, r)
			}
			if r.RemoteIdent != "+1 555 0100" || s.RemoteIdent != "+1 555 0199" {
				t.Fatalf("idents %q %q", r.RemoteIdent, s.RemoteIdent)
			}
			if len(got) != len(pages) {
				t.Fatalf("%d pages, want %d", len(got), len(pages))
			}
			for i, p := range got {
				if p.Rows != pages[i].Rows || p.Fine != pages[i].Fine {
					t.Fatalf("page %d: %d rows fine %v, want %d %v", i, p.Rows, p.Fine, pages[i].Rows, pages[i].Fine)
				}
				if s.ECM && !bytes.Equal(p.Bits, pages[i].Bits) {
					t.Fatalf("page %d differs", i)
				}
				if p.BadRows != 0 {
					t.Logf("page %d: %d bad rows", i, p.BadRows)
				}
			}
		})
	}
}

// BenchmarkCall measures a whole call of one fine page at 14400 bit/s
// in MR, both machines and the line. It gives the time for each second
// of the call.
func BenchmarkCall(b *testing.B) {
	pages := []*t4.Page{textPage(1, 1100, true)}
	const n = 160
	var frames int
	for b.Loop() {
		next := false
		a := New(Config{Sending: true, NextPage: func() *t4.Page {
			if next {
				return nil
			}
			next = true
			return pages[0]
		}})
		r := New(Config{})
		ain, aout, bin, bout := make([]int16, n), make([]int16, n), make([]int16, n), make([]int16, n)
		frames = 0
		for !a.Status().Done || !r.Status().Done {
			a.Process(ain, aout)
			r.Process(bin, bout)
			copy(bin, aout)
			copy(ain, bout)
			frames++
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/(float64(frames)/50), "ns/call-s")
}
