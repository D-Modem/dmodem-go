// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/g711"
)

// faxPeer is a running dmodem-faxpeer: the C++ fax machine on raw
// samples.
type faxPeer struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.Reader
	mu   sync.Mutex
	done string // the DONE line, "" before it
	log  bytes.Buffer
}

// startFaxPeer starts dmodem-faxpeer with the arguments args.
func startFaxPeer(t *testing.T, args ...string) *faxPeer {
	t.Helper()
	bin := os.Getenv("DMODEM_FAXPEER")
	if bin == "" {
		t.Skip("DMODEM_FAXPEER is not set")
	}
	if testing.Verbose() {
		args = append([]string{"-v"}, args...)
	}
	p := &faxPeer{cmd: exec.Command(bin, args...)}
	var err error
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if p.out, err = p.cmd.StdoutPipe(); err != nil {
		t.Fatal(err)
	}
	stderr, err := p.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	logged := make(chan struct{})
	go func() {
		defer close(logged)
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			p.mu.Lock()
			p.log.WriteString(s.Text() + "\n")
			if strings.HasPrefix(s.Text(), "DONE ") {
				p.done = s.Text()
			}
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		p.in.Close()
		p.cmd.Wait()
		<-logged
		if t.Failed() || testing.Verbose() {
			t.Logf("C++ fax machine:\n%s", p.log.String())
		}
	})
	return p
}

// doneLine returns the DONE line of the C++ machine, "" if none yet.
func (p *faxPeer) doneLine() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done
}

// faxTestPage makes a page that looks like text, from a seed.
//
//   - seed: the pseudo random seed.
//   - rows: the rows of the page.
//   - fine: 196 lines an inch.
func faxTestPage(seed uint64, rows int, fine bool) *t4.Page {
	rnd := rand.New(rand.NewPCG(seed, 1))
	p := t4.NewPage(t4.Width, fine)
	row := make([]byte, t4.Stride(t4.Width))
	for y := range rows {
		clear(row)
		if y%24 < 16 {
			for x := 100 + rnd.IntN(20); x < t4.Width-100; x += 4 + rnd.IntN(20) {
				for k := range 1 + rnd.IntN(4) {
					row[(x+k)>>3] |= 0x80 >> ((x + k) & 7)
				}
			}
		}
		p.AddRow(row)
	}
	return p
}

// writePBM writes a page as a P4 PBM file, as dmodem-faxpeer reads it:
// a P6 PPM or P5 PGM file for a colour or grey page.
func writePBM(t *testing.T, path string, p *t4.Page) {
	t.Helper()
	var b bytes.Buffer
	if p.Comps != 0 {
		magic := "P5" // grey
		if p.Comps == 3 {
			magic = "P6"
		}
		fmt.Fprintf(&b, "%s\n%d %d\n255\n", magic, p.Width, p.Rows)
		b.Write(p.Pix[:p.Width*p.Rows*p.Comps])
	} else {
		b.WriteString("P4\n")
		if p.Fine {
			b.WriteString("# fine\n")
		}
		fmt.Fprintf(&b, "%d %d\n", p.Width, p.Rows)
		b.Write(p.Bits[:t4.Stride(p.Width)*p.Rows])
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readPBM reads a P4 PBM, P5 PGM or P6 PPM file that dmodem-faxpeer
// wrote. A grey or colour page has its samples, dithered into its rows.
func readPBM(t *testing.T, path string) *t4.Page {
	t.Helper()
	d, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(bytes.NewReader(d))
	magic, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	comps := map[string]int{"P5\n": 1, "P6\n": 3}[magic]
	fine, w, h, maxval := false, 0, 0, 0
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if strings.HasPrefix(line, "#") {
			fine = fine || strings.Contains(line, "fine")
		} else if n, _ := fmt.Sscanf(line, "%d %d", &w, &h); n == 2 {
			break
		}
	}
	if comps != 0 {
		if _, err := fmt.Fscanf(r, "%d\n", &maxval); err != nil || maxval != 255 {
			t.Fatalf("%s: maximum %d, %v", path, maxval, err)
		}
		pix := make([]byte, w*h*comps)
		if _, err := io.ReadFull(r, pix); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		p := t4.NewPage(w, true)
		p.SetPix(pix, comps, w, h)
		return p
	}
	p := t4.NewPage(w, fine)
	row := make([]byte, t4.Stride(w))
	for range h {
		if _, err := io.ReadFull(r, row); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		p.AddRow(row)
	}
	return p
}

// runFax runs a call between the Go machine m and the C++ machine p,
// through G.711 mu-law with noise, until both are done or 10 minutes
// of line time pass.
func runFax(t *testing.T, m *fax.Machine, p *faxPeer, noise float64) {
	t.Helper()
	runFaxStep(t, func(in, out []int16) bool {
		m.Process(in, out)
		return m.Status().Done
	}, p, noise, func() string { return fmt.Sprintf("%+v", m.Status()) })
}

// runFaxStep runs a call between a Go side and the C++ machine p, as
// runFax does.
//
//   - step: runs the Go side for a frame and tells if it is done.
//   - p: the C++ machine.
//   - noise: the rms of the noise on the line.
//   - state: the Go side's state, for the failure message.
func runFaxStep(t *testing.T, step func(in, out []int16) bool, p *faxPeer, noise float64, state func() string) {
	t.Helper()
	const n = 160
	rnd := rand.New(rand.NewPCG(7, 7))
	goIn, goOut := make([]int16, n), make([]int16, n)
	buf := make([]byte, 2*n)
	toCpp := make([]int16, n)
	for f := 0; f < 50*600; f++ {
		done := step(goIn, goOut)
		lineG711(toCpp, goOut, noise, rnd)
		for i, x := range toCpp {
			binary.LittleEndian.PutUint16(buf[2*i:], uint16(x))
		}
		if _, err := p.in.Write(buf); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(p.out, buf); err != nil {
			t.Fatal(err)
		}
		for i := range goIn {
			goIn[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
		}
		lineG711(goIn, goIn, noise, rnd)
		if done && p.doneLine() != "" {
			return
		}
	}
	t.Fatalf("the call did not end: Go %s, C++ %q", state(), p.doneLine())
}

// lineG711 puts src through mu-law and adds noise of rms noise.
func lineG711(dst, src []int16, noise float64, rnd *rand.Rand) {
	oct := make([]byte, len(src))
	g711.Encode(g711.ULaw, oct, src)
	g711.Decode(g711.ULaw, dst, oct)
	for i, x := range dst {
		dst[i] = int16(max(-32768, min(32767, float64(x)+noise*rnd.NormFloat64())))
	}
}

// faxCases are the settings of both machines for the fax interop
// tests.
var faxCases = []struct {
	name    string
	goCfg   fax.Config
	cppArgs []string
	ecm     bool
	noise   float64 // 0: 20
	v34     bool    // the pages go on V.34 half-duplex
}{
	{"V.17 MR", fax.Config{}, nil, false, 0, false},
	{"V.17 MH", fax.Config{MHOnly: true}, []string{"-h"}, false, 0, false},
	{"V.29", fax.Config{MaxBps: 9600}, []string{"-b", "9600"}, false, 0, false},
	{"V.27ter", fax.Config{Modems: fax.ModemV27}, []string{"-m", "1"}, false, 0, false},
	{"ECM T.85", fax.Config{ECM: true}, []string{"-e"}, true, 0, false},
	{"ECM MMR", fax.Config{ECM: true, NoT85: true}, []string{"-e"}, true, 0, false},
	{"ECM MMR C++", fax.Config{ECM: true}, []string{"-e", "-j"}, true, 0, false},
	{"ECM MR", fax.Config{ECM: true, NoMMR: true, NoT85: true}, []string{"-e"}, true, 0, false},
	{"ECM noisy", fax.Config{ECM: true}, []string{"-e"}, true, 600, false},
	{"V.34", fax.Config{ECM: true, V34: true}, []string{"-e", "-3"}, true, 0, true},
	{"V.34 noisy", fax.Config{ECM: true, V34: true}, []string{"-e", "-3"}, true, 200, true},
	{"V.34 Go only", fax.Config{ECM: true, V34: true}, []string{"-e"}, true, 0, false},
	{"V.34 C++ only", fax.Config{ECM: true}, []string{"-e", "-3"}, true, 0, false},
}

// wantT85 tells that the pages of a case go in T.85: with ECM when both
// machines have it.
func wantT85(ecm bool, goCfg fax.Config, cppArgs []string) bool {
	return ecm && !goCfg.NoT85 && !slices.Contains(cppArgs, "-j")
}

// checkCoding fails the test when the Go status or the DONE line of the
// C++ machine tells another coding than T.85 when it should be T.85
// (the DONE line has MR and MMR, not T.85).
func checkCoding(t *testing.T, s fax.Status, p *faxPeer, t85 bool) {
	t.Helper()
	f := strings.Fields(p.doneLine())
	if s.T85 != t85 || (t85 && (s.MMR || s.MR || len(f) < 7 || f[5] != "0" || f[6] != "0")) {
		t.Fatalf("T.85 %v, want %v; Go %+v, C++ %q", s.T85, t85, s, p.doneLine())
	}
}

// cppV34 tells that the C++ machine's DONE line says V.34 half-duplex.
func cppV34(p *faxPeer) bool {
	f := strings.Fields(p.doneLine())
	return len(f) > 7 && f[7] != "0"
}

// faxPages are the pages of each fax interop call: fine, standard and
// fine.
func faxPages() []*t4.Page {
	return []*t4.Page{faxTestPage(1, 1100, true), faxTestPage(2, 500, false), faxTestPage(3, 300, true)}
}

// checkPages checks the received pages against the sent ones: the same
// rows, and with ECM the same bits.
func checkPages(t *testing.T, got, want []*t4.Page, ecm bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d pages, want %d", len(got), len(want))
	}
	for i, p := range got {
		if p.Rows != want[i].Rows || p.Fine != want[i].Fine || p.Width != want[i].Width {
			t.Fatalf("page %d: %dx%d fine %v, want %dx%d %v", i+1, p.Width, p.Rows, p.Fine,
				want[i].Width, want[i].Rows, want[i].Fine)
		}
		n := t4.Stride(p.Width) * p.Rows
		if ecm && !bytes.Equal(p.Bits[:n], want[i].Bits[:n]) {
			t.Fatalf("page %d differs", i+1)
		}
	}
}

// TestFaxGoToCpp sends three pages from the Go fax machine to the C++
// one.
func TestFaxGoToCpp(t *testing.T) {
	for _, c := range faxCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			p := startFaxPeer(t, append(c.cppArgs, "receive", filepath.Join(dir, "page"))...)
			pages, next := faxPages(), 0
			cfg := c.goCfg
			cfg.Sending, cfg.Ident = true, "+1 555 0100"
			cfg.NextPage = func() *t4.Page {
				if next == len(pages) {
					return nil
				}
				next++
				return pages[next-1]
			}
			if testing.Verbose() {
				cfg.Log = func(f string, a ...any) { t.Logf("go "+f, a...) }
			}
			m := fax.New(cfg)
			runFax(t, m, p, cmp.Or(c.noise, 20))
			s := m.Status()
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			if s.RemoteIdent != "+1 555 0299" || s.ECM != c.ecm || s.V34 != c.v34 || cppV34(p) != c.v34 {
				t.Fatalf("Go %+v", s)
			}
			checkCoding(t, s, p, wantT85(c.ecm, c.goCfg, c.cppArgs))
			var got []*t4.Page
			for i := range pages {
				got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
			}
			checkPages(t, got, pages, c.ecm)
		})
	}
}

// TestFaxCppToGo sends three pages from the C++ fax machine to the Go
// one.
func TestFaxCppToGo(t *testing.T) {
	for _, c := range faxCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pages := faxPages()
			args := append([]string{}, c.cppArgs...)
			args = append(args, "send")
			for i, pg := range pages {
				path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
				writePBM(t, path, pg)
				args = append(args, path)
			}
			p := startFaxPeer(t, args...)
			var got []*t4.Page
			cfg := c.goCfg
			cfg.Ident = "+1 555 0199"
			cfg.PageReceived = func(pg *t4.Page) { got = append(got, pg) }
			if testing.Verbose() {
				cfg.Log = func(f string, a ...any) { t.Logf("go "+f, a...) }
			}
			m := fax.New(cfg)
			runFax(t, m, p, cmp.Or(c.noise, 20))
			s := m.Status()
			if s.Result != fax.OK || !strings.HasPrefix(p.doneLine(), "DONE 1 3 ") {
				t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
			}
			if s.RemoteIdent != "+1 555 0200" || s.ECM != c.ecm || s.V34 != c.v34 || cppV34(p) != c.v34 {
				t.Fatalf("Go %+v", s)
			}
			checkCoding(t, s, p, wantT85(c.ecm, c.goCfg, c.cppArgs))
			checkPages(t, got, pages, c.ecm)
		})
	}
}
