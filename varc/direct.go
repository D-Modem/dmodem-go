// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"

	"github.com/D-Modem/dmodem-go/g711"
)

// The direct modes (section 7): the numbers of the line are the data.
// V.ARC/G.711 (7.1 to 7.4) sends G.711 codewords, V.ARC/L16 (7.6) 16-bit
// linear samples. Each sends superframes of a sync word of its mark and
// a block of codewords. The two have one transmitter and one receiver
// here, which a profile sets apart.

// The constants of V.ARC/G.711.
const (
	G711Sync   = 48   // the codewords of a sync word
	G711Block  = 952  // the codewords of a block
	G711Fill   = 0x55 // the codeword when there is no block
	G711Hole   = 8    // codewords of silence in a row: a hole
	G711Missed = 4    // sync words that may be lost to silence
	G711Clean  = 40   // clean blocks before the light code
	G711Full   = 48   // the check octets of the full code
)

// The constants of V.ARC/L16.
const (
	L16Sync   = 64
	L16Block  = 2000
	L16Octets = 2 * L16Block
	L16Full   = 48
	L16Light  = 0
	// L16Fill is the sample when there is no block: not 0, which is a
	// hole.
	L16Fill = 0x0101
)

// profile is what sets a direct mode apart.
type profile struct {
	sync, block int // the samples of a sync word and of a block
	octets      int // the octets of a block
	full        byte
	entry       byte // the entry of its tables: bits a sample
	fill        int32
	snr         float64
	words       [4][]int32 // the sync word of each mark
	// layout returns the layout with p check octets.
	layout func(p byte) Layout
	// bps returns the payload bit/s with p check octets.
	bps func(p byte) int
	// out returns the line's number of a value.
	out func(v int32) float64
	// sample returns value i of a block.
	sample func(b []byte, i int) int32
}

// G711SyncWord returns the sync word of mark m (0 to 3).
func G711SyncWord(m byte) []byte {
	x := 0x3C5AA5C3 ^ uint32(m)*0x9E3779B9
	out := make([]byte, 0, G711Sync)
	for len(out) < G711Sync {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		if o := byte(x >> 8); o != 0xFF && o != 0x7F && o != 0xD5 && o != 0x55 {
			out = append(out, o)
		}
	}
	return out
}

// L16SyncWord returns the sync word of mark m (0 to 3).
func L16SyncWord(m byte) []int16 {
	x := 0xA5C33C5A ^ uint32(m)*0x9E3779B9
	out := make([]int16, L16Sync)
	for n := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		v := int16(uint16(x >> 8))
		if v == 0 {
			v = 0x5A5A
		}
		out[n] = v
	}
	return out
}

// g711Layout returns the layout of V.ARC/G.711 with p check octets.
func g711Layout(p byte) Layout {
	l, _ := NewLayout(G711Block, int(p))
	return l
}

// l16Layout returns the layout of V.ARC/L16 with p check octets (the
// full code if p does not give one).
func l16Layout(p byte) Layout {
	if l, ok := NewLayout(L16Octets, int(p)); ok {
		return l
	}
	l, _ := NewLayout(L16Octets, L16Full)
	return l
}

// g711Profile and l16Profile are the two direct modes.
var g711Profile, l16Profile = func() (*profile, *profile) {
	g := &profile{
		sync: G711Sync, block: G711Block, octets: G711Block, full: G711Full, entry: 8, fill: G711Fill, snr: 50,
		layout: g711Layout,
		// (a block each 1000 codewords: 8 a second)
		bps:    func(p byte) int { return g711Layout(p).Payload * 8 * 8 },
		out:    func(v int32) float64 { return float64(v) },
		sample: func(b []byte, i int) int32 { return int32(b[i]) },
	}
	l := &profile{
		sync: L16Sync, block: L16Block, octets: L16Octets, full: L16Full, entry: 16, fill: L16Fill, snr: 90,
		layout: l16Layout,
		bps:    func(p byte) int { return l16Layout(p).Payload * 8 * 8000 / (L16Sync + L16Block) },
		out:    func(v int32) float64 { return float64(v) / 32768 },
		sample: func(b []byte, i int) int32 { return int32(int16(uint16(b[2*i])<<8 | uint16(b[2*i+1]))) },
	}
	for m := range byte(4) {
		for _, o := range G711SyncWord(m) {
			g.words[m] = append(g.words[m], int32(o))
		}
		for _, v := range L16SyncWord(m) {
			l.words[m] = append(l.words[m], int32(v))
		}
	}
	return g, l
}()

// DirectTx is the transmitter of a direct mode: sync words and blocks.
type DirectTx struct {
	pr      *profile
	id      byte
	next    int // the mark from the next sync, -1 for none
	at      int
	wanting bool
	block   []byte
	check   [4]byte
}

// NewG711Tx returns the transmitter of V.ARC/G.711.
func NewG711Tx() *DirectTx { return newDirectTx(g711Profile) }

// NewL16Tx returns the transmitter of V.ARC/L16.
func NewL16Tx() *DirectTx { return newDirectTx(l16Profile) }

// newDirectTx returns the transmitter of profile pr.
func newDirectTx(pr *profile) *DirectTx {
	t := &DirectTx{pr: pr, next: -1, wanting: true, block: make([]byte, pr.octets)}
	t.check = [4]byte{pr.full, pr.full, pr.full, pr.full}
	return t
}

// Wants implements Sender.
func (t *DirectTx) Wants() (Layout, bool) {
	if !t.wanting {
		return Layout{}, false
	}
	return t.pr.layout(t.check[t.id&3]), true
}

// Give implements Sender: a block of the mode's octets.
func (t *DirectTx) Give(line []byte) {
	copy(t.block, line)
	t.wanting = false
}

// NextValue returns the next codeword (V.ARC/G.711) or sample
// (V.ARC/L16).
func (t *DirectTx) NextValue() int32 {
	pr := t.pr
	var v int32
	switch {
	case t.at < pr.sync:
		v = pr.words[t.id&3][t.at]
	case t.wanting:
		v = pr.fill
	default:
		v = pr.sample(t.block, t.at-pr.sync)
	}
	if t.at++; t.at == pr.sync+pr.block {
		t.at = 0
		if t.next >= 0 {
			t.id = byte(t.next)
			t.next = -1
		}
		t.wanting = true
	}
	return v
}

// Next implements Sender: the codeword, or the sample at full scale 1.
func (t *DirectTx) Next() float64 { return t.pr.out(t.NextValue()) }

// Adopt implements Sender.
func (t *DirectTx) Adopt(mark byte, tb Table) {
	mark &= 3
	if mark != 0 {
		t.check[mark] = tb.Check
	}
	t.next = int(mark)
}

// Reset implements Sender.
func (t *DirectTx) Reset() { t.next = 0 }

// ID implements Sender.
func (t *DirectTx) ID() byte {
	if t.next >= 0 {
		return byte(t.next)
	}
	return t.id
}

// Bps implements Sender.
func (t *DirectTx) Bps() int { return t.pr.bps(t.check[t.id&3]) }

// Check returns the check octets of the mark in use now.
func (t *DirectTx) Check() byte { return t.check[t.id&3] }

// Trim implements Sender: a direct mode has no level to change.
func (t *DirectTx) Trim(float64) {}

// DirectRx is the receiver of a direct mode: sync words, blocks,
// erasures and its table.
type DirectRx struct {
	// What went by.
	Blocks, Erased, Losses, Syncs uint64

	pr           *profile
	alaw         bool
	quiet        int32
	blind        bool // mu-law: each 0xFF an erasure
	light        byte
	recent       []int32
	recentAt     int // the oldest in recent
	inBlock      bool
	block        []int32
	between      int
	id           int
	missed       int
	arrived      []Arrived
	proposed     bool
	haveProposal bool
	proposal     Table
	check        [4]byte
	asked        byte
	clean        int
}

// NewG711Rx returns the receiver of V.ARC/G.711 on a line in A-law
// (alaw) or mu-law.
func NewG711Rx(alaw bool) *DirectRx {
	r := newDirectRx(g711Profile)
	r.alaw = alaw
	r.quiet, r.blind, r.light = 0xFF, true, 16
	if alaw {
		r.quiet, r.blind, r.light = 0xD5, false, 0
	}
	for i := range r.recent {
		r.recent[i] = r.quiet
	}
	return r
}

// NewL16Rx returns the receiver of V.ARC/L16.
func NewL16Rx() *DirectRx {
	r := newDirectRx(l16Profile)
	r.light = L16Light
	return r
}

// newDirectRx returns the receiver of profile pr.
func newDirectRx(pr *profile) *DirectRx {
	r := &DirectRx{pr: pr, id: -1, asked: pr.full, recent: make([]int32, pr.sync)}
	r.check = [4]byte{pr.full, pr.full, pr.full, pr.full}
	r.block = make([]int32, 0, pr.block)
	return r
}

// Feed implements Receiver: the codeword, or the sample at full scale
// 1.
func (r *DirectRx) Feed(x float64) {
	if r.pr == g711Profile {
		r.FeedValue(int32(byte(x)))
		return
	}
	v := math.Round(x * 32768)
	r.FeedValue(int32(min(32767, max(-32768, v))))
}

// word returns the mark of the sync word that the last values are, -1
// for none.
func (r *DirectRx) word() int {
	n := r.pr.sync
	newest := r.recent[(r.recentAt+n-1)%n]
	for m := range 4 {
		w := r.pr.words[m]
		if w[n-1] != newest {
			continue
		}
		i := 0
		for i < n && r.recent[(r.recentAt+i)%n] == w[i] {
			i++
		}
		if i == n {
			return m
		}
	}
	return -1
}

// ask makes the table of p check octets the proposal.
func (r *DirectRx) ask(p byte) {
	r.proposal = Table{Check: p, Entries: []byte{r.pr.entry}}
	r.haveProposal = true
}

// strong asks for the full code, if that is not what was asked for
// last.
func (r *DirectRx) strong() {
	r.clean = 0
	if r.asked != r.pr.full {
		r.asked = r.pr.full
		r.ask(r.pr.full)
	}
}

// found takes a sync word of mark: a block follows.
func (r *DirectRx) found(mark int) {
	r.id = mark
	r.missed = 0
	r.inBlock = true
	r.block = r.block[:0]
	r.between = 0
	r.Syncs++
	if !r.proposed {
		r.proposed = true
		r.ask(r.pr.full)
	}
}

// finish takes a whole block: its octets, its erasures, the table it
// asks for, the block to Take.
func (r *DirectRx) finish() {
	pr := r.pr
	per := pr.octets / pr.block // octets a value
	a := Arrived{Erased: make([]byte, pr.octets), Line: make([]byte, pr.octets)}
	run := 0
	hole := false
	erase := func(i int) {
		for k := range per {
			a.Erased[per*i+k] = 1
		}
	}
	for i, v := range r.block {
		if per == 2 {
			a.Line[2*i], a.Line[2*i+1] = byte(uint16(v)>>8), byte(v)
		} else {
			a.Line[i] = byte(v)
		}
		if v == r.quiet {
			run++
		} else {
			run = 0
		}
		hole = hole || run >= G711Hole
		switch {
		case r.blind && v == r.quiet:
			erase(i)
		case run == G711Hole:
			for k := i + 1 - G711Hole; k <= i; k++ {
				erase(k)
			}
		case run > G711Hole:
			erase(i)
		}
	}
	r.Blocks++
	for _, e := range a.Erased {
		r.Erased += uint64(e)
	}
	if hole {
		r.strong()
	} else if r.clean++; r.clean >= G711Clean && r.asked != r.light {
		r.asked = r.light
		r.ask(r.light)
	}
	a.Layout = pr.layout(r.check[max(r.id, 0)&3])
	r.block = r.block[:0]
	r.arrived = append(r.arrived, a)
}

// FeedValue takes one codeword (V.ARC/G.711) or sample (V.ARC/L16) off
// the line.
func (r *DirectRx) FeedValue(v int32) {
	// mu-law's other zero is read as silence (7.2)
	if r.blind && v == 0x7F {
		v = 0xFF
	}
	n := r.pr.sync
	r.recent[r.recentAt] = v
	r.recentAt = (r.recentAt + 1) % n
	if r.inBlock {
		r.block = append(r.block, v)
		if len(r.block) == r.pr.block {
			r.inBlock = false
			r.finish()
			r.between = n
		}
		return
	}
	if r.between > 0 {
		if r.between--; r.between > 0 {
			return
		}
		if m := r.word(); m >= 0 {
			r.found(m)
			return
		}
		quiet := false
		for _, x := range r.recent {
			quiet = quiet || x == r.quiet
		}
		if quiet && r.missed < G711Missed {
			// a sync word lost to silence: the block follows
			r.missed++
			r.inBlock = true
			r.block = r.block[:0]
		} else {
			r.Losses++
			r.id = -1
			r.arrived = append(r.arrived, Arrived{Lost: true})
		}
		return
	}
	if m := r.word(); m >= 0 {
		r.found(m)
	}
}

// Take implements Receiver.
func (r *DirectRx) Take() (Arrived, bool) {
	if len(r.arrived) == 0 {
		return Arrived{}, false
	}
	a := r.arrived[0]
	r.arrived = r.arrived[1:]
	return a, true
}

// Proposal implements Receiver.
func (r *DirectRx) Proposal() (Table, bool) {
	if !r.haveProposal {
		return Table{}, false
	}
	r.haveProposal = false
	return r.proposal, true
}

// Expect implements Receiver.
func (r *DirectRx) Expect(mark byte, t Table) {
	if mark&3 != 0 {
		r.check[mark&3] = t.Check
	}
}

// ID implements Receiver.
func (r *DirectRx) ID() int { return r.id }

// BackOff implements Receiver: ask for the full code again.
func (r *DirectRx) BackOff(float64) { r.strong() }

// Remeasure implements Receiver: the light code is not asked for until
// the blocks are clean again.
func (r *DirectRx) Remeasure(float64) {
	r.asked = r.light
	r.strong()
}

// Health implements Receiver.
func (r *DirectRx) Health() Health {
	if r.id < 0 {
		return Health{}
	}
	return Health{Locked: true, Steady: true, SNRdB: r.pr.snr}
}

// Bps implements Receiver.
func (r *DirectRx) Bps() int {
	if r.id < 0 {
		return 0
	}
	return r.pr.bps(r.check[r.id&3])
}

// Direct implements Receiver.
func (r *DirectRx) Direct() bool { return true }

// NewG711Station returns a V.ARC/G.711 end on a line in A-law (alaw) or
// mu-law at fs samples a second (8000 on a G.711 line).
func NewG711Station(alaw bool, fs float64) *Station {
	kind := LineKindMu
	if alaw {
		kind = LineKindALaw
	}
	s := &Station{}
	s.Init(NewG711Tx(), NewG711Rx(alaw), fs, kind)
	return s
}

// G711Step takes one codeword in and gives one out.
func (s *Station) G711Step(in byte) byte { return byte(s.Step(float64(in))) }

// lawOf returns the G.711 law of a line in A-law (alaw) or mu-law.
func lawOf(alaw bool) g711.Law {
	if alaw {
		return g711.ALaw
	}
	return g711.ULaw
}
