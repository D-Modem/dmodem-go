// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"math/bits"
	"slices"
	"sort"

	"github.com/D-Modem/dmodem-go/g711"
)

// V.ARC/PCM locked to G.711 (10), as varc_locked.cpp: each sample is one
// codeword of the sender's law. The sync word is in the signs. The
// starting table is one bit a sample (the sign) and steps through the
// 128 sizes, so that the receiver learns what each codeword arrives as.
// The receiver then selects a set of codewords that arrive apart: 2 to
// 128 of them, a power of 2.

// The plan of V.ARC/PCM locked.
const (
	LockedSync       = 48                // the samples of a sync word
	LockedBlock      = 952               // the samples of a block
	LockedOctetsABit = LockedBlock / 8   // the octets of a block for each bit a sample
	LockedMost       = 7                 // the most bits a sample
	LockedFewest     = 3                 // the fewest bits a sample that the mode is worth
	LockedSyncSize   = 0x2A              // bits 0 to 6 of each codeword of a sync word
	lockedFull       = 48                // check octets at the start and after an erasure
	lockedLight      = 0                 // check octets after lockedClean clean blocks
	lockedClean      = 40                // clean blocks before the light code
	lockedHole       = 8                 // silence codewords in a row that are a hole
	lockedMissed     = 4                 // sync words that can be missing in a row
	lockedSlack      = 4                 // wrong signs in a sync word where one is expected
	lockedLearnt     = 8                 // blocks of the starting table before a set is selected
	lockedSeen       = 3                 // arrivals that a codeword needs to go in a set
	lockedClear      = 3.0               // how far apart two codewords of a set arrive, against their spread
	lockedWays       = 4                 // the most levels of one codeword before it "moves"
	lockedSyncMask   = 1<<LockedSync - 1 // the signs of a sync word
)

// LockedSyncWord returns the signs of the sync word of mark m: 48 bits,
// the first sign in bit 47 (1 is positive).
//
//   - m: the mark (0 to 3).
func LockedSyncWord(m byte) uint64 {
	x := 0x9E3779B97F4A7C15 ^ uint64(m)*0xBF58476D1CE4E5B9
	for range 4 {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
	}
	return x >> 16
}

// LockedSize returns bits 0 to 6 of the codeword at place of a block of
// the starting table: each size once in 128 places.
//
//   - place: the place in the block (0 to LockedBlock-1).
func LockedSize(place int) byte { return byte((place + place/128) * 53 % 128) }

// LockedLayout returns the layout of a block of b bits a sample and
// check octets a codeword (16 when check does not fit).
func LockedLayout(b int, check byte) Layout {
	l, ok := NewLayout(LockedOctetsABit*b, int(check))
	if !ok {
		l, _ = NewLayout(LockedOctetsABit*b, 16)
	}
	return l
}

// LockedBps returns the payload bit/s of b bits a sample and check
// octets, at 8000 codewords a second (8 superframes).
func LockedBps(b int, check byte) int { return LockedLayout(b, check).Payload * 8 * 8 }

// LockedSet returns the set of table t: its codewords, lowest first; nil
// if the table is not a set.
func LockedSet(t Table) []byte {
	if len(t.Entries) != 32 {
		return nil
	}
	var s []byte
	for c := range 256 {
		if t.Entries[c>>3]>>(c&7)&1 != 0 {
			s = append(s, byte(c))
		}
	}
	if n := len(s); n < 2 || n > 1<<LockedMost || n&(n-1) != 0 {
		return nil
	}
	return s
}

// LockedTable returns the table of set s with check octets.
func LockedTable(check byte, s []byte) Table {
	t := Table{Check: check, Entries: make([]byte, 32)}
	for _, c := range s {
		t.Entries[c>>3] |= 1 << (c & 7)
	}
	return t
}

// bitsOf returns the bits a sample of a set of n codewords.
func bitsOf(n int) int {
	if n < 2 {
		return 0
	}
	return bits.Len(uint(n)) - 1
}

// LockedTx is the transmitter of V.ARC/PCM locked: the codewords of the
// sender's law.
type LockedTx struct {
	id      byte
	next    int // the mark from the next sync, -1 for none
	at      int
	wanting bool
	block   []byte
	sets    [4][]byte
	check   [4]byte
}

// NewLockedTx returns a transmitter on the starting table.
func NewLockedTx() *LockedTx {
	return &LockedTx{next: -1, wanting: true, check: [4]byte{lockedFull, lockedFull, lockedFull, lockedFull}}
}

// bitsOfMark returns the bits a sample under mark m: 1 for the starting
// table.
func (t *LockedTx) bitsOfMark(m byte) int {
	if s := t.sets[m&3]; m&3 != 0 && s != nil {
		return bitsOf(len(s))
	}
	return 1
}

// bit returns bit place of the block, each octet from its bit 0; with
// no block, 1 and 0 in turn.
func (t *LockedTx) bit(place int) uint32 {
	o := place / 8
	if o >= len(t.block) {
		return uint32(1 - place%2)
	}
	return uint32(t.block[o] >> (place % 8) & 1)
}

// Wants returns the layout of the block that it needs (see Sender).
func (t *LockedTx) Wants() (Layout, bool) {
	if !t.wanting {
		return Layout{}, false
	}
	return LockedLayout(t.bitsOfMark(t.id), t.check[t.id&3]), true
}

// Give takes the block of Wants (see Sender).
func (t *LockedTx) Give(line []byte) {
	l := LockedLayout(t.bitsOfMark(t.id), t.check[t.id&3])
	t.block = append(t.block[:0], line[:l.Room]...)
	t.wanting = false
}

// Next returns the next codeword (see Sender).
func (t *LockedTx) Next() float64 { return float64(t.NextOctet()) }

// NextOctet returns the next codeword.
func (t *LockedTx) NextOctet() byte {
	var o byte
	if t.at < LockedSync {
		sign := byte(LockedSyncWord(t.id) >> (LockedSync - 1 - t.at) & 1)
		o = sign<<7 | LockedSyncSize
	} else {
		place := t.at - LockedSync
		if s := t.sets[t.id&3]; t.id == 0 || s == nil {
			o = byte(t.bit(place))<<7 | LockedSize(place)
		} else {
			b := bitsOf(len(s))
			var which uint32
			for i := range b {
				which |= t.bit(place*b+i) << i
			}
			o = s[which]
		}
	}
	if t.at++; t.at == LockedSync+LockedBlock {
		t.at = 0
		if t.next >= 0 {
			t.id, t.next = byte(t.next), -1
		}
		t.block = t.block[:0]
		t.wanting = true
	}
	return o
}

// Adopt uses table tb under mark from the next sync (see Sender).
func (t *LockedTx) Adopt(mark byte, tb Table) {
	if mark &= 3; mark == 0 {
		t.next = 0
		return
	}
	s := LockedSet(tb)
	if s == nil {
		return
	}
	t.sets[mark], t.check[mark], t.next = s, tb.Check, int(mark)
}

// Reset goes back to mark 0 from the next sync (see Sender).
func (t *LockedTx) Reset() { t.next = 0 }

// ID returns the mark in use, or from the next sync (see Sender).
func (t *LockedTx) ID() byte {
	if t.next >= 0 {
		return byte(t.next)
	}
	return t.id
}

// Bps returns the payload bit/s of the mark of ID (see Sender).
func (t *LockedTx) Bps() int {
	m := t.ID() & 3
	return LockedBps(t.bitsOfMark(m), t.check[m])
}

// Trim does nothing: the codewords are the data (see Sender).
func (t *LockedTx) Trim(float64) {}

// seenWord is what one codeword of the far end arrived as.
type seenWord struct {
	times            uint32
	sum, least, most float64
	ways             []float64
	moves            bool
}

// add counts one more arrival at level x.
func (s *seenWord) add(x float64) {
	if s.times == 0 {
		s.least, s.most = x, x
	}
	s.times++
	s.sum += x
	s.least, s.most = min(s.least, x), max(s.most, x)
	if s.moves || slices.Contains(s.ways, x) {
		return
	}
	if len(s.ways) == lockedWays {
		s.moves, s.ways = true, nil
	} else {
		s.ways = append(s.ways, x)
	}
}

// mean returns the mean level.
func (s *seenWord) mean() float64 {
	if s.times == 0 {
		return 0
	}
	return s.sum / float64(s.times)
}

// spread returns how far it moves: 0 for one of a few levels.
func (s *seenWord) spread() float64 {
	if !s.moves {
		return 0
	}
	return (s.most - s.least) / 2
}

// lockedPoint is a level where a codeword of a set arrives.
type lockedPoint struct {
	at    float64
	which int
}

// lockedSlicer is where each codeword of a set arrives, and how near a
// sample must be.
type lockedSlicer struct {
	at   []lockedPoint
	near float64
	bits int
}

// slice returns the codeword of the set nearest x, and true when x is
// too far from it.
func (sl *lockedSlicer) slice(x float64) (int, bool) {
	i := sort.Search(len(sl.at), func(i int) bool { return sl.at[i].at >= x })
	var p lockedPoint
	switch {
	case i < len(sl.at) && i > 0:
		if x-sl.at[i-1].at < sl.at[i].at-x {
			p = sl.at[i-1]
		} else {
			p = sl.at[i]
		}
	case i < len(sl.at):
		p = sl.at[i]
	case i > 0:
		p = sl.at[i-1]
	}
	return p.which, math.Abs(x-p.at) > sl.near
}

// LockedRx is the receiver of V.ARC/PCM locked: it learns what each
// codeword of the far end arrives as, and selects the set.
type LockedRx struct {
	// What went by.
	Blocks, Erased, Losses uint64

	levels       [256]float64
	quiet        float64
	signs        uint64
	inBlock      bool
	block        []float64
	hole         []bool
	between      int
	id           int
	missed       int
	arrived      []Arrived
	seen         [256]seenWord
	learnt       int
	most         int
	askedSet     []byte
	hopeless     bool
	haveProposal bool
	proposal     Table
	slicers      [4]lockedSlicer
	check        [4]byte
	asked        byte
	clean        int
}

// NewLockedRx returns the receiver of a line in A-law (alaw) or mu-law.
func NewLockedRx(alaw bool) *LockedRx {
	r := &LockedRx{id: -1, most: LockedMost, asked: lockedFull,
		check: [4]byte{lockedFull, lockedFull, lockedFull, lockedFull},
		block: make([]float64, 0, LockedBlock), hole: make([]bool, LockedBlock)}
	law := lawOf(alaw)
	for c := range 256 {
		r.levels[c] = float64(g711.DecodeOctet(law, byte(c)))
	}
	if alaw {
		r.quiet = r.levels[0xD5]
	} else {
		r.quiet = r.levels[0xFF]
	}
	return r
}

// word returns the mark of the last 48 signs if they are its sync word
// with no more than slack wrong, -1 for none.
func (r *LockedRx) word(slack int) int {
	s := r.signs & lockedSyncMask
	for m := range byte(4) {
		if bits.OnesCount64(s^LockedSyncWord(m)) <= slack {
			return int(m)
		}
	}
	return -1
}

// found starts the block that follows a sync word of mark.
func (r *LockedRx) found(mark int) {
	r.id, r.missed, r.inBlock, r.between = mark, 0, true, 0
	r.block = r.block[:0]
}

// lockedHeard is a codeword that can go in a set.
type lockedHeard struct {
	least, most, spread float64
	c                   byte
}

// selectSet returns the largest set of codewords that arrive apart, a
// power of 2 of them (at most 2^most).
func (r *LockedRx) selectSet() []byte {
	var heard []lockedHeard
	for c := range r.seen {
		s := &r.seen[c]
		// never one that arrives as silence: a hole looks like it
		if s.times < lockedSeen || (s.least <= r.quiet && r.quiet <= s.most) {
			continue
		}
		heard = append(heard, lockedHeard{s.least, s.most, s.spread(), byte(c)})
	}
	sort.SliceStable(heard, func(i, j int) bool {
		if heard[i].least != heard[j].least {
			return heard[i].least < heard[j].least
		}
		return heard[i].most < heard[j].most
	})
	var kept []lockedHeard
	for _, h := range heard {
		if n := len(kept); n == 0 || h.least > kept[n-1].most+lockedClear*(h.spread+kept[n-1].spread) {
			kept = append(kept, h)
		}
	}
	want := 1 << min(r.most, LockedMost)
	if len(kept) < want {
		want = 0
		if len(kept) > 0 {
			want = 1 << bitsOf(len(kept))
		}
	}
	gap := func(i int) float64 {
		if i+1 < len(kept) {
			return kept[i+1].least - kept[i].most
		}
		return math.MaxFloat64
	}
	for len(kept) > want {
		// one of the closest pair: the one nearer its other neighbour
		closest := 0
		for i := 1; i+1 < len(kept); i++ {
			if gap(i) < gap(closest) {
				closest = i
			}
		}
		below, above := math.MaxFloat64, gap(closest+1)
		if closest > 0 {
			below = gap(closest - 1)
		}
		if below >= above {
			closest++
		}
		kept = slices.Delete(kept, closest, closest+1)
	}
	s := make([]byte, len(kept))
	for i, h := range kept {
		s[i] = h.c
	}
	slices.Sort(s)
	return s
}

// choose selects the set, and asks for it if it is new.
func (r *LockedRx) choose() {
	s := r.selectSet()
	if len(s) < 1<<LockedFewest {
		r.hopeless = true
		return
	}
	r.hopeless = false
	if !slices.Equal(s, r.askedSet) {
		r.askedSet = s
		r.proposal, r.haveProposal = LockedTable(r.asked, s), true
	}
}

// code asks for check octets on the set in use.
func (r *LockedRx) code(check byte) {
	if r.asked == check {
		return
	}
	r.asked = check
	if r.askedSet != nil {
		r.proposal, r.haveProposal = LockedTable(check, r.askedSet), true
	}
}

// finish ends a block: its bits, its erasures, and what it says of the
// line.
func (r *LockedRx) finish() {
	// a hole: lockedHole silence codewords or more in a row
	run := 0
	for i, x := range r.block {
		r.hole[i] = false
		if x == r.quiet {
			run++
		} else {
			run = 0
		}
		if run == lockedHole {
			for k := i + 1 - lockedHole; k <= i; k++ {
				r.hole[k] = true
			}
		} else if run > lockedHole {
			r.hole[i] = true
		}
	}
	mark := r.id & 3
	sl := &r.slicers[mark]
	start := mark == 0 || sl.bits == 0
	b := 1
	if !start {
		b = sl.bits
	}
	a := Arrived{Line: make([]byte, LockedOctetsABit*b), Erased: make([]byte, LockedOctetsABit*b)}
	var bad uint64
	for place, x := range r.block {
		gone := r.hole[place]
		var which int
		wrong := gone
		if start {
			// the sign is the bit; the size tells what that
			// codeword arrives as
			sign := 0
			if x >= 0 {
				sign = 1
			}
			if !gone {
				r.seen[sign<<7|int(LockedSize(place))].add(x)
			}
			which = sign
		} else {
			var far bool
			which, far = sl.slice(x)
			wrong = gone || far
		}
		for i := range b {
			k := place*b + i
			a.Line[k/8] |= byte(which>>i&1) << (k % 8)
			if wrong {
				a.Erased[k/8] = 1
			}
		}
		if wrong {
			bad++
		}
	}
	r.Blocks++
	r.Erased += bad
	if bad > 0 {
		r.clean = 0
		r.code(lockedFull)
	} else if r.clean++; r.clean >= lockedClean {
		r.code(lockedLight)
	}
	if mark == 0 {
		if r.learnt++; r.learnt >= lockedLearnt && r.learnt%lockedLearnt == 0 {
			r.choose()
		}
	}
	a.Layout = LockedLayout(b, r.check[mark])
	r.block = r.block[:0]
	r.arrived = append(r.arrived, a)
}

// Feed takes one codeword off the line (see Receiver).
func (r *LockedRx) Feed(x float64) { r.FeedOctet(byte(x)) }

// FeedOctet takes one codeword off the line.
func (r *LockedRx) FeedOctet(octet byte) {
	x := r.levels[octet]
	r.signs <<= 1
	if x >= 0 {
		r.signs |= 1
	}
	if r.inBlock {
		if r.block = append(r.block, x); len(r.block) == LockedBlock {
			r.inBlock = false
			r.finish()
			r.between = LockedSync
		}
		return
	}
	if r.between > 0 {
		// the sync word after a block
		if r.between--; r.between > 0 {
			return
		}
		switch m := r.word(lockedSlack); {
		case m >= 0:
			r.found(m)
		case r.missed < lockedMissed:
			// a hole where the word is: the block is still where it
			// would be
			r.missed++
			r.inBlock = true
			r.block = r.block[:0]
		default:
			r.Losses++
			r.id = -1
			r.arrived = append(r.arrived, Arrived{Lost: true})
		}
		return
	}
	// hunting: a sync word with all its signs right
	if m := r.word(0); m >= 0 {
		r.found(m)
	}
}

// Take returns the next block found or lost (see Receiver).
func (r *LockedRx) Take() (Arrived, bool) {
	if len(r.arrived) == 0 {
		return Arrived{}, false
	}
	a := r.arrived[0]
	r.arrived = r.arrived[1:]
	return a, true
}

// Proposal returns the table asked for, once (see Receiver).
func (r *LockedRx) Proposal() (Table, bool) {
	if !r.haveProposal {
		return Table{}, false
	}
	r.haveProposal = false
	return r.proposal, true
}

// Expect tells that the far end sends table t under mark: the slicer of
// its set (see Receiver).
func (r *LockedRx) Expect(mark byte, t Table) {
	mark &= 3
	s := LockedSet(t)
	if mark == 0 || s == nil {
		return
	}
	var sl lockedSlicer
	spread := 0.0
	for w, c := range s {
		seen := &r.seen[c]
		spread = max(spread, seen.spread())
		if seen.moves {
			sl.at = append(sl.at, lockedPoint{seen.mean(), w})
		} else {
			for _, x := range seen.ways {
				sl.at = append(sl.at, lockedPoint{x, w})
			}
		}
	}
	sort.SliceStable(sl.at, func(i, j int) bool { return sl.at[i].at < sl.at[j].at })
	// a sample further than this from its codeword is an erasure
	gap := math.MaxFloat64
	for i := 0; i+1 < len(sl.at); i++ {
		if sl.at[i].which != sl.at[i+1].which {
			gap = min(gap, sl.at[i+1].at-sl.at[i].at)
		}
	}
	sl.near = min(1.5*spread+1e-9, gap/2)
	sl.bits = bitsOf(len(s))
	r.slicers[mark] = sl
	r.check[mark] = t.Check
}

// ID returns the mark of the last sync, -1 when hunting (see Receiver).
func (r *LockedRx) ID() int { return r.id }

// lessBits asks for a set of one bit a sample less than the last.
func (r *LockedRx) lessBits() { r.most = max(r.AskedBits()-1, 1) }

// BackOff asks for the full code first, then for a bit a sample less
// when db is more than 0 (see Receiver).
func (r *LockedRx) BackOff(db float64) {
	if r.asked != lockedFull {
		r.clean = 0
		r.code(lockedFull)
	} else if db > 0 && r.most > 1 && r.askedSet != nil {
		r.lessBits()
		r.choose()
	}
}

// Remeasure learns the line again (see Receiver).
func (r *LockedRx) Remeasure(db float64) {
	if db > 0 && r.askedSet != nil {
		r.lessBits()
	}
	r.seen = [256]seenWord{}
	r.learnt = 0
	r.askedSet = nil
	r.asked = lockedFull
	r.clean = 0
}

// AskedBits returns the bits a sample of the set last asked for, 0 for
// none.
func (r *LockedRx) AskedBits() int { return bitsOf(len(r.askedSet)) }

// Hopeless tells that the line is learnt and has no set of LockedFewest
// bits.
func (r *LockedRx) Hopeless() bool { return r.hopeless }

// Health returns what it knows of the line: the number of levels as an
// SNR (see Receiver).
func (r *LockedRx) Health() Health {
	h := Health{Locked: r.id >= 0}
	h.Steady = h.Locked && r.askedSet != nil
	if h.Locked {
		h.SNRdB = 8 + 6.02*float64(r.AskedBits())
	}
	return h
}

// Bps returns the payload bit/s of the far end's table, 0 when hunting
// (see Receiver).
func (r *LockedRx) Bps() int {
	if r.id < 0 {
		return 0
	}
	mark := r.id & 3
	b := 1
	if mark != 0 {
		b = max(r.slicers[mark].bits, 1)
	}
	return LockedBps(b, r.check[mark])
}

// Direct tells a direct mode (see Receiver).
func (r *LockedRx) Direct() bool { return true }
