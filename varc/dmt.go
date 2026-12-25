// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"math/cmplx"
	"sort"

	"github.com/D-Modem/dmodem-go/dsp"
)

// V.ARC/DMT (section 9), the multicarrier mode, a port of
// dsp/varc_dmt.cpp: symbols of n samples with a guard of n/16 in front,
// 33 to a superframe (a sync symbol and 32 data symbols), a QAM point or
// a known point on each carrier, and a table of bits for each carrier
// that the receiver selects from what it measures. The transmitter is
// the specification's; the receiver is D-Modem's.

// The constants of V.ARC/DMT.
const (
	DMTTables      = 4    // the marks that a sync symbol tells apart
	DMTSpread      = 48   // the points of the starting table, each on many carriers
	DMTStartCheck  = 64   // the check octets of the starting table
	DMTLoadedCheck = 16   // the check octets of a loaded table
	DMTGroupOctets = 200  // the octets that a group of symbols holds at least
	DMTLevel       = 0.16 // the level: RMS against full scale
	DMTGapDB       = 8.0  // the margin under the Shannon bound, dB
)

// The receiver's constants.
const (
	dmtSettle     = 12   // symbols after the first sync before it measures
	dmtMeasure    = 64   // symbols that it measures over
	dmtSyncFind   = 0.5  // the match that finds the sync symbol
	dmtSyncKeep   = 0.35 // the match that keeps it
	dmtSyncMisses = 3    // superframes of missed syncs before it hunts again
	dmtBetter     = 4    // superframes that a better table must look good for
	dmtSteerStep  = 0.6  // the lateness that moves the window, samples
)

// DMTPlan is the shape of the signal at one sample rate (9.1).
type DMTPlan struct {
	FS      float64
	N       int  // samples of a symbol's body
	CP      int  // samples of its guard
	Symbols int  // data symbols in a superframe
	Colour  byte // the set of known points
}

// DMTPlanFor returns the plan for fs samples a second.
func DMTPlanFor(fs float64) DMTPlan {
	n := 4096
	switch {
	case fs < 30000:
		n = 512
	case fs < 60000:
		n = 1024
	case fs < 120000:
		n = 2048
	}
	return DMTPlan{FS: fs, N: n, CP: n / 16, Symbols: 32}
}

// Half returns the carriers there are numbers for (0 is DC).
func (p *DMTPlan) Half() int { return p.N / 2 }

// Span returns the samples from one symbol to the next.
func (p *DMTPlan) Span() int { return p.N + p.CP }

// Top returns the highest carrier that can have bits.
func (p *DMTPlan) Top() int { return p.Half() * 43 / 50 }

// IsPilot tells a carrier that always carries its known point.
func IsPilot(k int) bool { return k%32 == 16 }

// Superframe returns the samples of a superframe.
func (p *DMTPlan) Superframe() int { return (p.Symbols + 1) * p.Span() }

// Spread returns for each carrier which point of the starting table it
// carries, -1 for none.
func (p *DMTPlan) Spread() []int {
	s := make([]int, p.Half())
	for i := range s {
		s[i] = -1
	}
	turn := 0
	for k := 2; k < p.Half() && k <= p.Top(); k++ {
		if !IsPilot(k) {
			s[k] = turn % DMTSpread
			turn++
		}
	}
	return s
}

// StartTable returns the starting table (mark 0).
func (p *DMTPlan) StartTable() Table {
	t := Table{Check: DMTStartCheck, Entries: make([]byte, p.Half())}
	seen := 0
	for k, v := range p.Spread() {
		if seen == DMTSpread {
			break
		}
		if v >= 0 {
			t.Entries[k] = 2
			seen++
		}
	}
	return t
}

// TableBits returns the bits of all the carriers of a table.
func TableBits(t *Table) int {
	b := 0
	for _, e := range t.Entries {
		b += int(e)
	}
	return b
}

// Group returns the data symbols in each group of table t.
func (p *DMTPlan) Group(t *Table) int {
	total := TableBits(t)
	g := 1
	for g < p.Symbols && g*total/8 < DMTGroupOctets {
		g *= 2
	}
	return g
}

// Layout returns the layout of a group of table t, and false if it
// holds nothing.
func (p *DMTPlan) Layout(t *Table) (Layout, bool) {
	return NewLayout(p.Group(t)*TableBits(t)/8, int(t.Check))
}

// Net returns the payload bit/s of table t.
func (p *DMTPlan) Net(t *Table) int {
	l, ok := p.Layout(t)
	if !ok {
		return 0
	}
	groups := float64(p.Symbols / p.Group(t))
	return int(groups * float64(l.Payload) * 8 * p.FS / float64(p.Superframe()))
}

// Known returns the known points: a row for each sync sequence
// (DMTTables), then a row for each data symbol; Half points a row.
func (p *DMTPlan) Known() [][]complex128 {
	x := 0x5EEDA5C1 ^ uint32(p.Colour)*0x9E3779B9
	r := math.Sqrt(0.5)
	rows := make([][]complex128, DMTTables+p.Symbols)
	for i := range rows {
		rows[i] = make([]complex128, p.Half())
		for k := range rows[i] {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			re, im := -r, -r
			if x&0x100 != 0 {
				re = r
			}
			if x&0x200 != 0 {
				im = r
			}
			rows[i][k] = complex(re, im)
		}
	}
	return rows
}

// DMTTx is the transmitter of V.ARC/DMT (9.2 to 9.4).
type DMTTx struct {
	plan      DMTPlan
	fft       dsp.FFT
	known     [][]complex128
	spread    []int
	table     Table
	id        byte
	next      int
	nextTable Table
	symbol    int
	reader    BitReader
	wanting   bool
	out       []float64
	cursor    int
	scale     float64
	trim      float64
	buf       []complex64
	clipped   uint64
}

// NewDMTTx returns a transmitter of plan p.
func NewDMTTx(p DMTPlan) *DMTTx {
	t := &DMTTx{plan: p, known: p.Known(), spread: p.Spread(), table: p.StartTable(), next: -1, wanting: true, trim: 1}
	t.fft.Init(p.N)
	t.buf = make([]complex64, p.N)
	// each carrier and its image: two units of power
	t.scale = DMTLevel / math.Sqrt(2*float64(p.Half()-1))
	return t
}

// Wants implements Sender.
func (t *DMTTx) Wants() (Layout, bool) {
	if !t.wanting {
		return Layout{}, false
	}
	return t.plan.Layout(&t.table)
}

// Give implements Sender.
func (t *DMTTx) Give(line []byte) {
	l, _ := t.plan.Layout(&t.table)
	t.reader.Init(line[:l.Room])
	t.wanting = false
}

// build makes the samples of the next symbol: guard and body.
func (t *DMTTx) build() {
	n, half := t.plan.N, t.plan.Half()
	row := DMTTables + t.symbol - 1
	if t.symbol == 0 {
		row = int(t.id)
	}
	spreading := t.symbol > 0 && t.id == 0
	var spoken [DMTSpread]complex128
	if spreading {
		for i := range spoken {
			spoken[i] = QamPoint(t.reader.Take(2), 2)
		}
	}
	clear(t.buf)
	for k := 1; k < half; k++ {
		var bits byte
		if k < len(t.table.Entries) {
			bits = t.table.Entries[k]
		}
		var x complex128
		switch {
		case spreading && t.spread[k] >= 0:
			x = spoken[t.spread[k]] * t.known[row][k]
		case !spreading && t.symbol > 0 && bits > 0:
			x = QamPoint(t.reader.Take(uint32(bits)), bits)
		default:
			x = t.known[row][k]
		}
		t.buf[k] = complex64(x)
		t.buf[n-k] = complex64(cmplx.Conj(x))
	}
	t.fft.Inverse(t.buf)
	t.out = t.out[:0]
	t.cursor = 0
	for i := n - t.plan.CP; i < n; i++ {
		t.out = append(t.out, float64(real(t.buf[i])))
	}
	for i := range n {
		t.out = append(t.out, float64(real(t.buf[i])))
	}
	for i, s := range t.out {
		s *= t.scale * t.trim
		if math.Abs(s) >= 1 {
			t.clipped++
			s = math.Copysign(1, s)
		}
		t.out[i] = s
	}
	// a group's octets are asked for after its last symbol; a new table
	// starts with a superframe
	done, group := t.symbol, t.plan.Group(&t.table)
	if t.symbol++; t.symbol > t.plan.Symbols {
		t.symbol = 0
		if t.next >= 0 {
			t.id, t.table, t.next = byte(t.next), t.nextTable, -1
		}
	}
	if done > 0 && done%group == 0 {
		t.reader.Init(nil)
		t.wanting = true
	}
}

// Next implements Sender: a level.
func (t *DMTTx) Next() float64 {
	if t.cursor >= len(t.out) {
		t.build()
	}
	t.cursor++
	return t.out[t.cursor-1]
}

// Adopt implements Sender.
func (t *DMTTx) Adopt(mark byte, tb Table) {
	e := make([]byte, t.plan.Half())
	copy(e, tb.Entries)
	for k := range e {
		if k == 0 || IsPilot(k) {
			e[k] = 0
		}
		e[k] = min(e[k], MaxBits)
	}
	t.nextTable = Table{Check: tb.Check, Entries: e}
	t.next = int(mark & 3)
}

// Reset implements Sender.
func (t *DMTTx) Reset() {
	t.nextTable = t.plan.StartTable()
	t.next = 0
}

// ID implements Sender.
func (t *DMTTx) ID() byte {
	if t.next >= 0 {
		return byte(t.next)
	}
	return t.id
}

// Bps implements Sender: the rate of the table that ID names.
func (t *DMTTx) Bps() int {
	if t.next >= 0 {
		return t.plan.Net(&t.nextTable)
	}
	return t.plan.Net(&t.table)
}

// Trim implements Sender.
func (t *DMTTx) Trim(db float64) { t.trim = math.Pow(10, -max(0, db)/20) }

// Clipped returns the samples that were at full scale.
func (t *DMTTx) Clipped() uint64 { return t.clipped }

// The stages of the receiver.
const (
	dmtHunt = iota
	dmtFrame
	dmtTrain
	dmtSteady
)

// DMTRx is the receiver of V.ARC/DMT: D-Modem's own (9.5 tells what it
// must do).
type DMTRx struct {
	// What went by.
	Losses, Syncs uint64

	plan   DMTPlan
	fft    dsp.FFT
	known  [][]complex128
	spread []int
	hist   dsp.History
	stage  int
	// hunting: the guard against the end of its body, a guard's sum,
	// folded onto a span
	prod, pow, foldC, foldP []float64
	sumC, sumP              float64
	hunted                  int64
	// framing and after
	nextStart          int64
	symbol             int // of the superframe: 0 is the sync
	searched, missed   int
	locked, refined    bool
	id                 int
	h, h0              []complex128
	noise, measured    []float64
	trained, measuredN int
	rows               [][]float64
	tables             [DMTTables]Table
	have               [DMTTables]bool
	writer             BitWriter
	inGroup            int
	arrived            []Arrived
	haveProposal       bool
	proposal           Table
	gapDB              float64
	remeasure          bool
	meanSNRdB          float64
	proposed, better   int
	buf                []complex64
	x                  []complex128
	z                  []complex128
}

// NewDMTRx returns a receiver of plan p.
func NewDMTRx(p DMTPlan) *DMTRx {
	r := &DMTRx{plan: p, known: p.Known(), spread: p.Spread(), gapDB: DMTGapDB}
	r.fft.Init(p.N)
	r.buf = make([]complex64, p.N)
	r.hist.Init(4 * p.Span())
	r.tables[0] = p.StartTable()
	r.have[0] = true
	half := p.Half()
	r.h, r.h0 = make([]complex128, half), make([]complex128, half)
	r.x, r.z = make([]complex128, half), make([]complex128, half)
	r.noise, r.measured = make([]float64, half), make([]float64, half)
	for i := range r.noise {
		r.noise[i] = 1
	}
	r.huntAgain()
	return r
}

// huntAgain goes back to the hunt for the rhythm of guard and body.
func (r *DMTRx) huntAgain() {
	r.stage = dmtHunt
	r.locked = false
	span := r.plan.Span()
	r.prod, r.pow = make([]float64, r.plan.CP), make([]float64, r.plan.CP)
	r.foldC, r.foldP = make([]float64, span), make([]float64, span)
	r.sumC, r.sumP = 0, 0
	r.hunted = 0
	r.refined = false
	r.writer.Finish(0)
	r.inGroup = 0
}

// hunt takes sample at of the hunt: the guard's match folded onto a
// span; after five spans, the start of the symbols if the match is
// good.
func (r *DMTRx) hunt(at int64) {
	n, cp, span := int64(r.plan.N), int64(r.plan.CP), int64(r.plan.Span())
	x, y := float64(r.hist.At(at)), float64(r.hist.At(at-n))
	j := at % cp
	c, p := x*y, (x*x+y*y)/2
	r.sumC += c - r.prod[j]
	r.sumP += p - r.pow[j]
	r.prod[j], r.pow[j] = c, p
	f := at % span
	r.foldC[f] = 0.75*r.foldC[f] + r.sumC
	r.foldP[f] = 0.75*r.foldP[f] + r.sumP
	if r.hunted++; r.hunted < 5*span || r.hunted%span != 0 {
		return
	}
	best := 0
	for i := 1; i < len(r.foldC); i++ {
		if r.foldC[i] > r.foldC[best] {
			best = i
		}
	}
	// a signal, and a guard that copies its body
	if r.foldP[best] < 1e-6*float64(cp) || r.foldC[best] < 0.6*r.foldP[best] {
		return
	}
	// the sum ends at the last sample of a body: the next symbol starts
	// one later; the window starts half a guard into it
	start := int64(best) + 1 + cp/2
	from := at + 1 - span
	r.nextStart = from + ((start-from)%span+span)%span
	r.stage = dmtFrame
	r.searched = 0
}

// syncMatch returns how well the carriers of y match sync row (0 to 1),
// by the change from each carrier to the next, which a smooth channel
// keeps.
func (r *DMTRx) syncMatch(y []complex64, row int) float64 {
	kn := r.known[row]
	var num, prev complex128
	den := 0.0
	for k := 1; k <= r.plan.Top(); k++ {
		z := complex128(y[k]) * cmplx.Conj(kn[k])
		if k > 1 {
			num += z * cmplx.Conj(prev)
			den += cmplx.Abs(z) * cmplx.Abs(prev)
		}
		prev = z
	}
	if den <= 0 {
		return 0
	}
	return cmplx.Abs(num) / den
}

// bestSync returns the sync row that y matches best, and the match.
func (r *DMTRx) bestSync(y []complex64) (int, float64) {
	best, m := 0, 0.0
	for row := range DMTTables {
		if v := r.syncMatch(y, row); v > m {
			best, m = row, v
		}
	}
	return best, m
}

// drift returns the samples that a channel z is late against a channel
// h, by the turn from each carrier to the next: good to half a symbol.
func drift(z, h []complex128, top, n int) float64 {
	var turn complex128
	for k := 3; k <= top; k++ {
		turn += z[k] * cmplx.Conj(h[k]) * cmplx.Conj(z[k-1]*cmplx.Conj(h[k-1]))
	}
	return -cmplx.Phase(turn) * float64(n) / (2 * math.Pi)
}

// rotate returns e^(i 2 pi k d / n): a delay of d samples on carrier k.
func rotate(k int, d float64, n int) complex128 {
	return cmplx.Rect(1, 2*math.Pi*float64(k)*d/float64(n))
}

// track takes the channel from the sync symbol y of row, and the timing
// by the slope of its phase against the first one. It returns true
// when the channel was far from the one held (the far transmitter
// started again), and was taken as it is with the window placed again.
func (r *DMTRx) track(y []complex64, row int) bool {
	half, top, n := r.plan.Half(), r.plan.Top(), r.plan.N
	kn := r.known[row]
	z := r.z
	for k := 1; k < half; k++ {
		z[k] = complex128(y[k]) / kn[k]
	}
	// the move since the last sync, on the channel held
	moved := drift(z, r.h, top, n)
	miss, held := 0.0, 0.0
	var turn complex128
	for k := 2; k <= top; k++ {
		h := r.h[k] * rotate(k, -moved, n)
		d := z[k] - h
		miss += real(d)*real(d) + imag(d)*imag(d)
		held += real(h)*real(h) + imag(h)*imag(h)
		turn += z[k] * cmplx.Conj(z[k-1])
	}
	if miss > 0.1*held {
		shift := int64(math.Round(-cmplx.Phase(turn)*float64(n)/(2*math.Pi) - float64(r.plan.CP)/3))
		r.nextStart += shift
		for k := 1; k < half; k++ {
			r.h[k] = z[k] * rotate(k, float64(shift), n)
		}
		copy(r.h0, r.h)
		return true
	}
	for k := 1; k < half; k++ {
		r.h[k] *= rotate(k, -moved, n)
		r.h[k] += 0.5 * (z[k] - r.h[k])
	}
	// against the first channel: roughly by the turns, then by the
	// slope of what is left
	rough := drift(r.h, r.h0, top, n)
	num, den := 0.0, 0.0
	for k := 2; k <= top; k++ {
		w := norm(r.h[k]) / r.noise[k]
		num += w * float64(k) * cmplx.Phase(r.h[k]*cmplx.Conj(r.h0[k])*rotate(k, rough, n))
		den += w * float64(k*k)
	}
	late := rough
	if den > 0 {
		late -= num / den * float64(n) / (2 * math.Pi)
	}
	if math.Abs(late) < dmtSteerStep {
		return false
	}
	d := math.Round(late)
	r.nextStart += int64(d)
	for k := 1; k < half; k++ {
		r.h[k] *= rotate(k, d, n)
	}
	return false
}

// norm returns |z|^2.
func norm(z complex128) float64 { return real(z)*real(z) + imag(z)*imag(z) }

// restartMeasure starts the measure of the line again.
func (r *DMTRx) restartMeasure() {
	r.trained, r.measuredN = 0, 0
	r.rows = r.rows[:0]
	clear(r.measured)
}

// takeSymbol takes the next symbol: framing, sync, or data.
func (r *DMTRx) takeSymbol() {
	n := r.plan.N
	start := r.nextStart
	for i := range n {
		r.buf[i] = complex(r.hist.At(r.nextStart+int64(i)), 0)
	}
	r.nextStart += int64(r.plan.Span())
	r.fft.Forward(r.buf)
	y := r.buf
	switch {
	case r.stage == dmtFrame:
		r.frame(y, start)
	case r.symbol == 0:
		r.sync(y)
	default:
		r.demodulate(y)
		if r.symbol++; r.symbol > r.plan.Symbols {
			r.symbol = 0
		}
	}
}

// frame looks for the first sync symbol in y, which started at start.
func (r *DMTRx) frame(y []complex64, start int64) {
	n, half := r.plan.N, r.plan.Half()
	best, m := r.bestSync(y)
	// a sync symbol has power on all its carriers: a tone, with an
	// eighth of the power on one carrier, is not one
	total, most := 0.0, 0.0
	for k := 1; k < half; k++ {
		p := norm(complex128(y[k]))
		total += p
		most = max(most, p)
	}
	if m < dmtSyncFind || 8*most > total {
		if r.searched++; r.searched > 3*(r.plan.Symbols+1) {
			r.huntAgain()
		}
		return
	}
	kn := r.known[best]
	mean := 0.0
	var turn complex128
	for k := 1; k < half; k++ {
		r.h[k] = complex128(y[k]) / kn[k]
		mean += norm(r.h[k])
		if k >= 2 {
			turn += r.h[k] * cmplx.Conj(r.h[k-1])
		}
	}
	mean /= float64(half)
	// the guard's match is good to a few samples; the channel tells
	// where the window must start: with the signal a third of a guard
	// into it
	if !r.refined {
		r.refined = true
		delay := -cmplx.Phase(turn) * float64(n) / (2 * math.Pi)
		shift := int64(math.Round(delay - float64(r.plan.CP)/3))
		if shift != 0 && start+shift > r.hist.End()-3*int64(r.plan.Span()) {
			r.nextStart = start + shift
			return
		}
	}
	for k := range r.noise {
		r.noise[k] = max(1e-12, mean*0.01)
	}
	copy(r.h0, r.h)
	r.id = best
	r.locked = true
	r.Syncs++
	r.missed = 0
	r.stage = dmtTrain
	r.restartMeasure()
	r.symbol = 1
	r.inGroup = 0
	r.writer.Finish(0)
}

// sync takes the sync symbol of a superframe.
func (r *DMTRx) sync(y []complex64) {
	best, m := r.bestSync(y)
	switch {
	case m >= dmtSyncKeep:
		r.id = best
		r.missed = 0
		r.Syncs++
		if r.track(y, best) && r.stage == dmtTrain {
			r.trained, r.measuredN = 0, 0
			r.rows = r.rows[:0]
		}
		if best == 0 && r.remeasure {
			r.remeasure = false
			r.stage = dmtTrain
			r.restartMeasure()
		}
	case r.missed+1 < dmtSyncMisses:
		r.missed++
		// a sync missed while measuring: measure again
		if r.stage == dmtTrain {
			r.restartMeasure()
		}
	default:
		r.Losses++
		r.arrived = append(r.arrived, Arrived{Lost: true})
		r.huntAgain()
		return
	}
	// a line that looks good for a twelfth more bits, superframe after
	// superframe, is asked for them
	if r.stage == dmtSteady && r.proposed > 0 {
		t := r.Load()
		if TableBits(&t)*12 >= r.proposed*13 {
			if r.better++; r.better >= dmtBetter {
				r.better = 0
				r.propose()
			}
		} else {
			r.better = 0
		}
	}
	r.symbol = 1
	r.inGroup = 0
	r.writer.Finish(0)
}

// demodulate takes a data symbol: its bits, the channel and the noise.
func (r *DMTRx) demodulate(y []complex64) {
	half := r.plan.Half()
	kn := r.known[DMTTables+r.symbol-1]
	have := r.have[r.id]
	t := &r.tables[r.id]
	x := r.x
	if r.id == 0 {
		// the starting table: each point on many carriers
		var acc [DMTSpread]complex128
		var nrm [DMTSpread]float64
		for k := 1; k < half; k++ {
			s := r.spread[k]
			if s < 0 {
				continue
			}
			g := r.h[k] * kn[k]
			acc[s] += cmplx.Conj(g) * complex128(y[k]) / complex(r.noise[k], 0)
			nrm[s] += norm(g) / r.noise[k]
		}
		var p [DMTSpread]complex128
		for i := range p {
			var z complex128
			if nrm[i] > 0 {
				z = acc[i] / complex(nrm[i], 0)
			}
			var v uint32
			v, p[i] = QamSlice(z, 2)
			r.writer.Put(v, 2)
		}
		for k := 1; k < half; k++ {
			x[k] = kn[k]
			if s := r.spread[k]; s >= 0 {
				x[k] = p[s] * kn[k]
			}
		}
	} else {
		for k := 1; k < half; k++ {
			var bits byte
			if have && k < len(t.Entries) {
				bits = t.Entries[k]
			}
			if bits > 0 && norm(r.h[k]) > 0 {
				v, pt := QamSlice(complex128(y[k])/r.h[k], bits)
				r.writer.Put(v, uint32(bits))
				x[k] = pt
			} else {
				x[k] = kn[k]
			}
		}
	}
	// the noise and the channel, by the points decided
	measuring := false
	if r.stage == dmtTrain && have {
		r.trained++
		measuring = r.trained > dmtSettle
	}
	var rowEq []float64
	if measuring {
		rowEq = make([]float64, half)
	}
	// a symbol that was not read (a click, the far end starting again)
	// does not move the channel or the noise
	errSum, sig := 0.0, 0.0
	for k := 2; k <= r.plan.Top(); k++ {
		hx := r.h[k] * x[k]
		errSum += norm(complex128(y[k]) - hx)
		sig += norm(hx)
	}
	read := errSum < 0.25*sig
	snrSum, snrN := 0.0, 0
	for k := 1; k < half; k++ {
		e := complex128(y[k]) - r.h[k]*x[k]
		en := norm(e)
		if read {
			r.noise[k] = max(1e-15, 0.9*r.noise[k]+0.1*en)
			if have {
				r.h[k] += 0.05 * e * cmplx.Conj(x[k])
			}
		}
		g := norm(r.h[k])
		eq := 1.0
		if g > 0 {
			eq = en / g
		}
		if measuring {
			rowEq[k] = eq
		} else if r.stage == dmtSteady && have && read {
			r.measured[k] = max(1e-12, r.measured[k]+(eq-r.measured[k])/64)
		}
		if have && k >= 2 && k <= r.plan.Top() && g > 0 {
			snrSum += 10 * math.Log10(max(1e-3, g/r.noise[k]))
			snrN++
		}
	}
	if snrN > 0 {
		r.meanSNRdB = snrSum / float64(snrN)
	}
	if measuring {
		r.rows = append(r.rows, rowEq)
		if r.measuredN++; r.measuredN == dmtMeasure {
			r.finishMeasure()
		}
	}
	// the group's octets after its last symbol
	if !have {
		if r.symbol == r.plan.Symbols {
			r.arrived = append(r.arrived, Arrived{Lost: true})
			r.writer.Finish(0)
		}
		return
	}
	if r.inGroup++; r.inGroup < r.plan.Group(t) {
		return
	}
	r.inGroup = 0
	l, ok := r.plan.Layout(t)
	if !ok {
		r.writer.Finish(0)
		return
	}
	r.arrived = append(r.arrived, Arrived{Layout: l, Line: r.writer.Finish(l.Room)})
}

// Feed implements Receiver: a level.
func (r *DMTRx) Feed(x float64) {
	r.hist.Push(float32(x))
	if r.stage == dmtHunt {
		r.hunt(r.hist.End() - 1)
		return
	}
	for r.stage != dmtHunt && r.hist.End() >= r.nextStart+int64(r.plan.N) {
		r.takeSymbol()
	}
}

// Take implements Receiver.
func (r *DMTRx) Take() (Arrived, bool) {
	if len(r.arrived) == 0 {
		return Arrived{}, false
	}
	a := r.arrived[0]
	r.arrived = r.arrived[1:]
	return a, true
}

// SNRdB returns the SNR of carrier k, dB.
func (r *DMTRx) SNRdB(k int) float64 { return -10 * math.Log10(r.measured[k]) }

// Load returns the table that the line bears, from what was measured:
// of the codes, the one that gives the most payload.
func (r *DMTRx) Load() Table {
	extra := r.gapDB - DMTGapDB
	var best Table
	most := -1
	for _, c := range Codes {
		gap := math.Pow(10, (c.GapDB+extra)/10)
		t := Table{Check: DMTLoadedCheck, Entries: make([]byte, r.plan.Half())}
		for k := 1; k <= r.plan.Top() && k < r.plan.Half(); k++ {
			if IsPilot(k) {
				continue
			}
			b := math.Floor(math.Log2(1 + 1/r.measured[k]/gap))
			t.Entries[k] = byte(max(0, min(b, MaxBits)))
		}
		if c.Rate > 0 {
			t.Check = ChecksFor(c.Rate, r.plan.Group(&t)*TableBits(&t)/8)
		}
		if net := r.plan.Net(&t); net > most {
			most, best = net, t
		}
	}
	return best
}

// finishMeasure sets the noise of each carrier from the symbols
// measured: the mean over the three quarters of them with the least
// noise, so that a few symbols that were not read do not count (9.5).
func (r *DMTRx) finishMeasure() {
	type ranked struct {
		sum float64
		i   int
	}
	by := make([]ranked, len(r.rows))
	for i, row := range r.rows {
		for k := 2; k <= r.plan.Top(); k++ {
			by[i].sum += row[k]
		}
		by[i].i = i
	}
	sort.SliceStable(by, func(a, b int) bool { return by[a].sum < by[b].sum })
	keep := max(1, len(by)*3/4)
	clear(r.measured)
	for _, b := range by[:keep] {
		for k, v := range r.rows[b.i] {
			r.measured[k] += v
		}
	}
	for k := range r.measured {
		r.measured[k] = max(1e-12, r.measured[k]/float64(keep))
	}
	r.rows = r.rows[:0]
	r.stage = dmtSteady
	r.propose()
}

// propose makes a table from what was measured the proposal.
func (r *DMTRx) propose() {
	r.proposal = r.Load()
	r.haveProposal = true
	r.proposed = TableBits(&r.proposal)
	r.better = 0
}

// Proposal implements Receiver.
func (r *DMTRx) Proposal() (Table, bool) {
	if !r.haveProposal {
		return Table{}, false
	}
	r.haveProposal = false
	return r.proposal, true
}

// Expect implements Receiver.
func (r *DMTRx) Expect(mark byte, t Table) {
	mark &= 3
	if mark == 0 {
		return
	}
	e := make([]byte, r.plan.Half())
	copy(e, t.Entries)
	r.tables[mark] = Table{Check: t.Check, Entries: e}
	r.have[mark] = true
}

// ID implements Receiver.
func (r *DMTRx) ID() int {
	if !r.locked {
		return -1
	}
	return r.id
}

// BackOff implements Receiver.
func (r *DMTRx) BackOff(db float64) {
	r.gapDB += db
	if r.stage == dmtSteady {
		r.propose()
	}
}

// Remeasure implements Receiver.
func (r *DMTRx) Remeasure(db float64) {
	r.gapDB += db
	r.remeasure = true
}

// Health implements Receiver.
func (r *DMTRx) Health() Health {
	h := Health{Locked: r.locked, Steady: r.locked && r.stage == dmtSteady}
	if h.Steady {
		h.SNRdB = r.meanSNRdB
	}
	return h
}

// Bps implements Receiver.
func (r *DMTRx) Bps() int {
	if !r.locked || !r.have[r.id] {
		return 0
	}
	return r.plan.Net(&r.tables[r.id])
}

// Direct implements Receiver.
func (r *DMTRx) Direct() bool { return false }
