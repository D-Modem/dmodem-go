// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/D-Modem/dmodem-go/pump"
)

// The script of the half-duplex tests (as in tools/hdxpeer): the
// message sizes and the page.
const (
	hdxMsgBits  = 400
	hdxPageBits = 20000
)

// hdxPattern returns n bits of the pattern of hdxpeer from seed.
func hdxPattern(n int, seed uint32) []byte {
	v := make([]byte, n)
	r := seed | 1
	for i := range v {
		r = r*1103515245 + 12345
		v[i] = byte(r>>16) & 1
	}
	return v
}

// hdxErrors returns the bits of a message in rx from bit from on (after
// the first 0 there) that differ from want; -1 when not all of it is
// in.
func hdxErrors(rx []byte, from int, want []byte) int {
	i := from
	for i < len(rx) && rx[i] != 0 {
		i++
	}
	if i >= len(rx) || len(rx)-i-1 < len(want) {
		return -1
	}
	e := 0
	for k, w := range want {
		if rx[i+1+k] != w {
			e++
		}
	}
	return e
}

// hdxPeer is a running dmodem-hdxpeer: the C++ half-duplex V.34 modem
// on raw samples.
type hdxPeer struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.Reader
	mu  sync.Mutex
	log bytes.Buffer
	buf []byte
}

// startHdxPeer starts dmodem-hdxpeer as the caller (dial) or the
// answerer, the caller sending the page (send) or polling.
func startHdxPeer(t *testing.T, dial, send bool) *hdxPeer {
	t.Helper()
	bin := os.Getenv("DMODEM_HDXPEER")
	if bin == "" {
		t.Skip("DMODEM_HDXPEER is not set")
	}
	args := []string{"answer", "poll"}
	if dial {
		args[0] = "dial"
	}
	if send {
		args[1] = "send"
	}
	if os.Getenv("DMODEM_CPPPEER_LOG") != "" {
		args = append([]string{"-v"}, args...)
	}
	p := &hdxPeer{cmd: exec.Command(bin, args...), buf: make([]byte, 320)}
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
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		p.in.Close()
		p.cmd.Wait()
		<-logged
		if t.Failed() || testing.Verbose() {
			t.Logf("C++ half-duplex modem:\n%s", p.logText())
		}
	})
	return p
}

// logText returns what the C++ modem wrote so far.
func (p *hdxPeer) logText() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.log.String()
}

// exchange sends a block to the C++ modem and reads its block.
func (p *hdxPeer) exchange(t *testing.T, out, in []int16) {
	for i, x := range out {
		binary.LittleEndian.PutUint16(p.buf[2*i:], uint16(x))
	}
	if _, err := p.in.Write(p.buf); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(p.out, p.buf); err != nil {
		t.Fatal(err)
	}
	for i := range in {
		in[i] = int16(binary.LittleEndian.Uint16(p.buf[2*i:]))
	}
}

// goHdx is the Go side of a half-duplex test call: the modem, and the
// host that runs the script of hdxpeer.
type goHdx struct {
	h           *pump.V34Hdx
	tx          [2][]byte
	rx          [2][]byte
	primaryEnd  bool
	ups         int
	upAt        [2]int // the received bits at each of the first ups
	primaryDown int
	// the script
	ours, theirs [2][]byte
	page         []byte
	ccFrom       [2]int
	ccErr        [2]int
	pageErr      int
	seen         int // control channel ups handled
	pageSent     bool
	failed       bool
}

// GetBit gives the next bit to send (pump.HdxHost).
func (g *goHdx) GetBit(primary bool) int {
	k := 0
	if primary {
		k = 1
	}
	if len(g.tx[k]) == 0 {
		if primary && g.primaryEnd {
			return -1
		}
		return 1
	}
	b := g.tx[k][0]
	g.tx[k] = g.tx[k][1:]
	return int(b)
}

// PutBit keeps a received bit (pump.HdxHost).
func (g *goHdx) PutBit(primary bool, bit int) {
	k := 0
	if primary {
		k = 1
	}
	g.rx[k] = append(g.rx[k], byte(bit))
}

// Event counts the events (pump.HdxHost).
func (g *goHdx) Event(ev pump.HdxEvent) {
	switch ev {
	case pump.HdxCCUp:
		// (where the remote's message starts: at the event, not after
		// the block, when its first bits can be in)
		if g.ups < len(g.upAt) {
			g.upAt[g.ups] = len(g.rx[0])
		}
		g.ups++
	case pump.HdxPrimaryDown:
		g.primaryDown++
	}
}

// send queues a message on channel k: a 0, then its bits.
func (g *goHdx) send(k int, bits []byte) {
	g.tx[k] = append(g.tx[k], 0)
	g.tx[k] = append(g.tx[k], bits...)
}

// newGoHdx makes the Go side.
//
//   - caller: the Go modem calls.
//   - send: the caller sends the page (else it polls).
func newGoHdx(t *testing.T, caller, send bool) *goHdx {
	g := &goHdx{ccErr: [2]int{-1, -1}, pageErr: -1}
	seeds := [2][2]uint32{{7, 8}, {1, 2}} // [caller][message]
	other := 0
	me := 0
	if caller {
		me = 1
	} else {
		other = 1
	}
	for k := range 2 {
		g.ours[k] = hdxPattern(hdxMsgBits, seeds[me][k])
		g.theirs[k] = hdxPattern(hdxMsgBits, seeds[other][k])
	}
	g.page = hdxPattern(hdxPageBits, 11)
	cfg := pump.Config{Caller: caller}
	if testing.Verbose() {
		cfg.Log = func(f string, a ...any) { t.Logf("go: "+f, a...) }
	}
	var err error
	if g.h, err = pump.NewV34Hdx(cfg, send, g); err != nil {
		t.Fatal(err)
	}
	return g
}

// step runs the script after a block.
func (g *goHdx) step() {
	if g.ups > g.seen && g.seen < 2 {
		g.ccFrom[g.seen] = g.upAt[g.seen]
		g.send(0, g.ours[g.seen])
		g.seen = g.ups
	}
	for k := range g.seen {
		if g.ccErr[k] < 0 {
			g.ccErr[k] = hdxErrors(g.rx[0], g.ccFrom[k], g.theirs[k])
		}
	}
	if g.h.Source() && g.ccErr[0] >= 0 && !g.pageSent {
		g.pageSent = true
		for range 64 {
			g.tx[1] = append(g.tx[1], 1)
		}
		g.send(1, g.page)
		g.primaryEnd = true
		g.h.Primary()
	}
	if !g.h.Source() && g.primaryDown > 0 && !g.pageSent {
		g.pageSent = true
		g.pageErr = hdxErrors(g.rx[1], 0, g.page)
	}
}

// TestHdxCpp runs half-duplex V.34 calls between the Go modem and the
// C++ modem (tools/hdxpeer), both ways, with the caller sending and
// polling: the control channel's messages both ways twice, and a page
// on the primary channel. The line has noise, or none (digital
// silence).
func TestHdxCpp(t *testing.T) {
	for _, noise := range []float64{20, 0} {
		for _, goCalls := range []bool{true, false} {
			for _, send := range []bool{true, false} {
				name := fmt.Sprintf("go_calls_%v_caller_sends_%v_noise_%v", goCalls, send, noise)
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					runHdxCpp(t, goCalls, send, noise)
				})
			}
		}
	}
}

// runHdxCpp runs one half-duplex call between Go and C++.
//
//   - goCalls: the Go modem calls.
//   - send: the caller sends the page.
//   - noise: the line noise rms.
func runHdxCpp(t *testing.T, goCalls, send bool, noise float64) {
	p := startHdxPeer(t, !goCalls, send)
	g := newGoHdx(t, goCalls, send)
	rnd := rand.New(rand.NewPCG(5, 6))
	const n = 160
	goIn, goOut, cppIn := make([]int16, n), make([]int16, n), make([]int16, n)
	for f := 0; f < 50*30; f++ {
		if !g.failed && g.h.Process(goIn, goOut) == pump.Error {
			t.Errorf("Go: Error at %d ms", f*20)
			g.failed = true
		}
		if g.failed {
			clear(goOut)
		}
		g.step()
		lineG711(cppIn, goOut, noise, rnd)
		p.exchange(t, cppIn, goIn)
		lineG711(goIn, goIn, noise, rnd)
		log := p.logText()
		if g.ccErr[1] >= 0 && strings.Contains(log, "CC 2 ") && (g.h.Source() || g.pageSent) {
			break
		}
	}
	log := p.logText()
	if strings.Contains(log, "ERROR") {
		t.Errorf("C++: an error")
	}
	for k := range 2 {
		if g.ccErr[k] != 0 {
			t.Errorf("Go: control channel message %d: %d bit errors (-1: none)", k+1, g.ccErr[k])
		}
		if !strings.Contains(log, fmt.Sprintf("CC %d 0\n", k+1)) {
			t.Errorf("C++: control channel message %d not clean", k+1)
		}
	}
	if g.h.Source() {
		if !strings.Contains(log, "PAGE 0\n") {
			t.Errorf("C++: the page not clean")
		}
	} else if g.pageErr != 0 {
		t.Errorf("Go: the page with %d bit errors (-1: none)", g.pageErr)
	}
	t.Logf("primary channel %d bit/s, Go is the %s", g.h.Rate(), map[bool]string{true: "source", false: "recipient"}[g.h.Source()])
}
