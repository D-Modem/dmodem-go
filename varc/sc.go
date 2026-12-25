// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"
	"math/cmplx"
)

// V.ARC/QAM and V.ARC/PCM as waveforms (11), as varc_sc.cpp: one carrier
// (QAM) or none (PCM, levels on one axis), built for 48000 Hz at three
// samples a symbol (16000 baud) and run at the rate of the line. A
// superframe is a sync word of 128 known symbols, then 16 groups of 248
// data symbols. The transmitter is the specification's; the receiver
// is D-Modem's.

// The plan of the single-carrier modes.
const (
	SCBuilt   = 48000.0                   // the rate the modes are built for
	SCBaud    = 16000.0                   // their baud there
	SCSps     = 3                         // their samples a symbol there
	SCSync    = 128                       // the symbols of a sync word
	SCGroup   = 248                       // the symbols of a group
	SCGroups  = 16                        // the groups of a superframe
	SCSuper   = SCSync + SCGroup*SCGroups // the symbols of a superframe
	SCDCBlock = 8                         // the symbols that share one polarity flag (PCM)
	SCLevel   = 0.2                       // the level: RMS against full scale
	SCMaxQAM  = 24                        // the most bits a point of QAM
	SCMaxPAM  = 16                        // the most bits a point of PCM
)

// The constants of the shape, the codes and the receiver.
const (
	scStartCheck   = 32      // the starting table's check octets before ChecksFor
	scHalfSpan     = 24      // the symbols of the pulse each side of its middle at rolloff 0.2 and more
	scPulseBeta    = 8.0     // the window of the pulse
	scLDPCGroups   = 8       // the groups of a block of the low-density code
	scBlockOctets  = 200     // the octets that a block holds at least
	scLDPCGapDB    = 3.0     // the gap of the low-density code, dB
	scLDPCAskLeast = 104     // the fewest data bits a frame asked for with the low-density code
	scRing         = 1 << 14 // the samples of the line kept by the receiver
	scReach        = 3 * 16  // the equaliser's reach each side of a symbol, samples
	scSyncFind     = 0.5     // the match that finds a sync word
	scSyncKeep     = 0.4     // the match that keeps one
	scSyncMisses   = 3       // sync words in a row that can be missing
	scSettle       = 3000    // symbols after the sync word before the line is measured
	scMeasure      = 4000    // the symbols measured
	scMarginDB     = 1.5     // the margin above the gap of a code, dB
	scBetter       = 3       // superframes in a row that a better table must look good for
	scTrainStep    = 0.05    // the step of the equaliser while it trains
	scSteadyStep   = 0.01    // and after
)

// scTrellisGapDB is the gap of the trellis code with no check octets and
// with those of rate 0.99, dB.
var scTrellisGapDB = [2]float64{6.0, 5.0}

// Fit is a fit of V.ARC/QAM to a narrow line (11.8): the baud and the
// carrier as fractions of the line's rate, and the rolloff.
type Fit struct{ Baud, Carrier, Rolloff float64 }

// Fits are fits 1 to 3 (4.4).
var Fits = [3]Fit{{0.4625, 0.25, 0.05}, {3.0 / 7.0, 0.25, 0.1}, {0.375, 0.2375, 0.2}}

// rrcAt returns the root raised cosine of rolloff beta at t symbols from
// its middle.
func rrcAt(t, beta float64) float64 {
	if math.Abs(t) < 1e-9 {
		return 1 + beta*(4/math.Pi-1)
	}
	if beta > 0 {
		if edge := 1 / (4 * beta); math.Abs(math.Abs(t)-edge) < 1e-9 {
			a := (1 + 2/math.Pi) * math.Sin(math.Pi/(4*beta))
			b := (1 - 2/math.Pi) * math.Cos(math.Pi/(4*beta))
			return beta / math.Sqrt2 * (a + b)
		}
	}
	num := math.Sin(math.Pi*t*(1-beta)) + 4*beta*t*math.Cos(math.Pi*t*(1+beta))
	den := math.Pi * t * (1 - (4*beta*t)*(4*beta*t))
	return num / den
}

// pamScale returns the factor that gives a ladder of bits bits a mean
// power of 1.
func pamScale(bits byte) float64 {
	m := float64(uint64(1) << bits)
	return math.Sqrt(3 / (m*m - 1))
}

// turning is a carrier: e^(i step n) for n = 0, 1, ..., made by turns.
type turning struct {
	at, by complex128
	n      uint32
}

// init starts the carrier at e^0, step radians a sample.
func (c *turning) init(step float64) { c.by, c.at, c.n = cmplx.Rect(1, step), 1, 0 }

// next returns the value now, then turns one step.
func (c *turning) next() complex128 {
	v := c.at
	c.at *= c.by
	// the turns keep the length 1
	if c.n++; c.n&1023 == 0 {
		c.at /= complex(cmplx.Abs(c.at), 0)
	}
	return v
}

// SCShape is the shape of the signal (11.1).
type SCShape struct {
	Carrier float64 // Hz at SCBuilt; 0 for PCM
	Real    bool    // PCM: levels on one axis
	Colour  byte    // the set of known symbols
	Rolloff float64 // of the root raised cosine
	Pace    float64 // its samples go by Pace times faster than at SCBuilt
}

// SCShapeQAM returns V.ARC/QAM as built.
func SCShapeQAM() SCShape { return SCShape{Carrier: 10500, Rolloff: 0.2, Pace: 1} }

// SCShapePCM returns V.ARC/PCM as built.
func SCShapePCM() SCShape { return SCShape{Real: true, Rolloff: 0.2, Pace: 1} }

// SCShapeFitted returns V.ARC/QAM with the carrier (Hz at SCBuilt) and
// the rolloff of a fit.
func SCShapeFitted(carrier, rolloff float64) SCShape {
	return SCShape{Carrier: carrier, Rolloff: rolloff, Pace: 1}
}

// leastBits returns the fewest bits a point: 1 for PCM, 2 for QAM.
func (s *SCShape) leastBits() byte {
	if s.Real {
		return 1
	}
	return 2
}

// mostBits returns the most bits a point.
func (s *SCShape) mostBits() byte {
	if s.Real {
		return SCMaxPAM
	}
	return SCMaxQAM
}

// HalfSpan returns the symbols of the pulse each side of its middle: the
// tails fall as slowly as the rolloff is small.
func (s *SCShape) HalfSpan() int {
	if s.Rolloff >= 0.2 {
		return scHalfSpan
	}
	return int(math.Ceil(scHalfSpan * 0.4 / s.Rolloff))
}

// StartTable returns the starting table.
func (s *SCShape) StartTable() Table {
	t := Table{Check: scStartCheck, Entries: []byte{s.leastBits()}}
	t.Check = ChecksFor(0.5, s.Block(t)*s.GroupBits(s.BitsOf(t))/8)
	return t
}

// BitsOf returns the bits a point of table t (plain grid).
func (s *SCShape) BitsOf(t Table) byte {
	if len(t.Entries) == 0 {
		return 0
	}
	return min(t.Entries[0], s.mostBits())
}

// frameOf returns the data bits a frame that a coded table t names.
func frameOf(t Table) int { return 8*int(t.Entries[0]) + int(t.Entries[1]&7) }

// Coded returns the data bits a frame of eight symbols of a trellis
// table t, 0 if t is not one.
func (s *SCShape) Coded(t Table) int {
	if s.Real || len(t.Entries) != 2 {
		return 0
	}
	return min(max(frameOf(t), TrellisLeast), TrellisMost)
}

// LDPC tells that t is a table of the low-density code.
func (s *SCShape) LDPC(t Table) bool { return !s.Real && len(t.Entries) == 3 && t.Entries[2] == 1 }

// LDPCFrame returns the data bits a frame of eight symbols of a table t
// of the low-density code, 0 if t is not one.
func (s *SCShape) LDPCFrame(t Table) int {
	if !s.LDPC(t) {
		return 0
	}
	return min(max(frameOf(t), CellsLeast), CellsMost)
}

// GroupBits returns the bits a group with a plain grid of bits bits.
func (s *SCShape) GroupBits(bits byte) int {
	if bits == 0 {
		return 0
	}
	// PCM: one sign in eight is the polarity flag
	if s.Real {
		return SCGroup / SCDCBlock * (SCDCBlock*int(bits) - 1)
	}
	return SCGroup * int(bits)
}

// Block returns the groups of each block of table t.
func (s *SCShape) Block(t Table) int {
	if s.LDPC(t) {
		return scLDPCGroups
	}
	per := s.GroupBits(s.BitsOf(t))
	if f := s.Coded(t); f != 0 {
		per = SCGroup / TrellisFrame * f
	}
	groups := 1
	for groups < SCGroups && groups*per/8 < scBlockOctets {
		groups *= 2
	}
	return groups
}

// BlockBits returns the data bits of a block of table t.
func (s *SCShape) BlockBits(t Table) int {
	if s.LDPC(t) {
		return CellsBlockBits(s.LDPCFrame(t))
	}
	if f := s.Coded(t); f != 0 {
		return TrellisBlockBits(f, s.Block(t)*SCGroup)
	}
	return s.Block(t) * s.GroupBits(s.BitsOf(t))
}

// Layout returns the layout of a block of table t, and false if it
// holds nothing.
func (s *SCShape) Layout(t Table) (Layout, bool) { return NewLayout(s.BlockBits(t)/8, int(t.Check)) }

// Baud returns the baud on the line.
func (s *SCShape) Baud() float64 { return SCBaud * s.Pace }

// Net returns the payload bit/s of table t.
func (s *SCShape) Net(t Table) int {
	l, ok := s.Layout(t)
	if !ok {
		return 0
	}
	frame := SCSuper / s.Baud()
	return int(float64(SCGroups/s.Block(t)*l.Payload*8) / frame)
}

// scQuarters returns the sign of each quarter of the sync word of mark
// m.
func scQuarters(m byte) [4]float64 {
	a, b := 1.0, 1.0
	if m&1 != 0 {
		a = -1
	}
	if m&2 != 0 {
		b = -1
	}
	return [4]float64{1, a, b, a * b}
}

// Sync returns the sync word of mark m: SCSync unit-power symbols.
func (s *SCShape) Sync(m byte) []complex128 {
	x := uint32(0x00C0FFEE) ^ uint32(s.Colour)*0x9E3779B9
	r := math.Sqrt(0.5)
	signs := scQuarters(m)
	out := make([]complex128, SCSync)
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		a, b := -1.0, -1.0
		if x&0x100 != 0 {
			a = 1
		}
		if x&0x200 != 0 {
			b = 1
		}
		p := complex(a*r, b*r)
		if s.Real {
			p = complex(a, 0)
		}
		out[i] = p * complex(signs[i/(SCSync/4)], 0)
	}
	return out
}

// Pulse returns the shaping filter: 2 HalfSpan taps a symbol at SCSps,
// unit power out for unit-power symbols in; for a receiver, shift
// samples later.
func (s *SCShape) Pulse(shift float64) []float64 {
	half := s.HalfSpan()
	n := int(math.Round(float64(2*half*SCSps))) | 1
	mid := float64(n / 2)
	taps := make([]float64, n)
	e := 0.0
	for i := range taps {
		taps[i] = rrcAt((float64(i)-mid+shift)/SCSps, s.Rolloff)
		e += taps[i] * taps[i]
	}
	e = math.Sqrt(e)
	taps = taps[:2*half*SCSps]
	// a Kaiser window
	wmid := float64(half * SCSps)
	norm := besselI0(scPulseBeta)
	energy := 0.0
	for i := range taps {
		r := (float64(i) - wmid + shift) / wmid
		taps[i] = taps[i] / e * besselI0(scPulseBeta*math.Sqrt(max(0, 1-r*r))) / norm
		energy += taps[i] * taps[i]
	}
	scale := math.Sqrt(SCSps / energy)
	for i := range taps {
		taps[i] *= scale
	}
	return taps
}

// Point returns the unit-power point of value on a grid of bits bits.
func (s *SCShape) Point(value uint32, bits byte) complex128 {
	if s.Real {
		return complex(float64(PamLevel(value, uint32(bits)))*pamScale(bits), 0)
	}
	return QamPoint(value, bits)
}

// Slice returns the value of the point of a grid of bits bits nearest
// to z, and that point.
func (s *SCShape) Slice(z complex128, bits byte) (uint32, complex128) {
	if !s.Real {
		return QamSlice(z, bits)
	}
	sc := pamScale(bits)
	v, level := PamSlice(real(z)/sc, uint32(bits))
	return v, complex(float64(level)*sc, 0)
}

// pointScale returns the scale of a point of a plain grid of bits bits:
// a point further than it from the nearest teaches nothing.
func (s *SCShape) pointScale(bits byte) float64 {
	if s.Real {
		return pamScale(bits)
	}
	return qamScales[bits]
}

// SCTx is the transmitter of the single-carrier modes (11.2 to 11.6).
type SCTx struct {
	shape     SCShape
	sync      [4][]complex128
	table     Table
	id        byte
	next      int // the mark from the next superframe, -1 for none
	nextTable Table
	at        int
	reader    BitReader
	wanting   bool
	queue     []complex128
	grid      *TrellisGrid
	cells     *CellGrid
	sum       float64 // the running sum of PCM's levels
	recent    recent[complex128]
	phased    []float64 // the pulse's taps of each phase of a symbol
	carrier   turning
	phase     int
	gain      float64
	trim      float64
	clipped   uint64
}

// NewSCTx returns a transmitter of shape s.
func NewSCTx(s SCShape) *SCTx {
	t := &SCTx{shape: s, next: -1, trim: 1, recent: newRecent[complex128](2 * s.HalfSpan())}
	t.table = s.StartTable()
	for m := range byte(4) {
		t.sync[m] = s.Sync(m)
	}
	t.carrier.init(2 * math.Pi * s.Carrier / SCBuilt)
	// the taps of each phase, in the order of recent
	pulse := s.Pulse(0)
	for p := range SCSps {
		for j := range t.recent.n {
			t.phased = append(t.phased, pulse[j*SCSps+p])
		}
	}
	// the real part of a complex envelope has half its power
	t.gain = SCLevel
	if !s.Real {
		t.gain *= math.Sqrt2
	}
	return t
}

// polarityBlock queues the next eight levels of PCM, inverted or not so
// that the running sum goes back towards 0.
func (t *SCTx) polarityBlock(bits byte) {
	top := uint32(1) << (bits - 1)
	sc := pamScale(bits)
	level := func(x uint32) float64 { return float64(PamLevel(x, uint32(bits))) * sc }
	var v [SCDCBlock]uint32
	total := 0.0
	for i := range v {
		// the first symbol's sign is the flag
		n := uint32(bits)
		if i == 0 {
			n--
		}
		v[i] = t.reader.Take(n)
		total += level(v[i])
	}
	flip := total*t.sum > 0 || (total == 0 && t.sum > 0)
	for _, x := range v {
		if flip {
			x ^= top
		}
		t.sum += level(x)
		t.queue = append(t.queue, complex(level(x), 0))
	}
}

// symbol returns the next symbol of the superframe.
func (t *SCTx) symbol() complex128 {
	bits := t.shape.BitsOf(t.table)
	var s complex128
	if t.at < SCSync {
		s = t.sync[t.id][t.at]
		t.sum += real(s)
	} else {
		if len(t.queue) == 0 {
			switch {
			case bits == 0:
				t.queue = append(t.queue, 0)
			case t.cells != nil:
				// a block of the low-density code: one codeword
				t.queue = append(t.queue, t.cells.Encode(&t.reader)...)
			case t.grid != nil:
				// a block is coded whole
				t.queue = append(t.queue, t.grid.Encode(&t.reader, t.shape.Block(t.table)*SCGroup)...)
			case t.shape.Real:
				t.polarityBlock(bits)
			default:
				t.queue = append(t.queue, t.shape.Point(t.reader.Take(uint32(bits)), bits))
			}
		}
		s = t.queue[0]
		t.queue = t.queue[1:]
	}
	if t.at++; t.at == SCSuper {
		t.at = 0
		if t.next >= 0 {
			t.id, t.next, t.table = byte(t.next), -1, t.nextTable
			t.grid, t.cells = nil, nil
			if f := t.shape.Coded(t.table); f != 0 {
				t.grid = NewTrellisGrid(f)
			}
			if f := t.shape.LDPCFrame(t.table); f != 0 {
				t.cells = NewCellGrid(f)
			}
			t.queue = t.queue[:0]
		}
	}
	// the next block's octets as the symbol before it goes out
	if block := t.shape.Block(t.table) * SCGroup; t.at >= SCSync && (t.at-SCSync)%block == 0 {
		t.reader.Init(nil)
		t.wanting = true
	}
	return s
}

// Wants returns the layout of the block that it needs (see Sender).
func (t *SCTx) Wants() (Layout, bool) {
	if !t.wanting {
		return Layout{}, false
	}
	return t.shape.Layout(t.table)
}

// Give takes the block of Wants (see Sender).
func (t *SCTx) Give(line []byte) {
	l, _ := t.shape.Layout(t.table)
	t.reader.Init(append([]byte(nil), line[:l.Room]...))
	t.wanting = false
}

// Next returns the next level (see Sender).
func (t *SCTx) Next() float64 {
	if t.phase == 0 {
		t.recent.push(t.symbol())
	}
	n := t.recent.n
	e := dotC(t.phased[t.phase*n:(t.phase+1)*n], t.recent.newest())
	t.phase = (t.phase + 1) % SCSps
	s := real(e)
	if !t.shape.Real {
		c := t.carrier.next()
		s = real(e)*real(c) - imag(e)*imag(c)
	}
	s *= t.gain * t.trim
	if math.Abs(s) >= 1 {
		t.clipped++
	}
	return max(-1, min(1, s))
}

// Adopt uses table tb under mark from the next superframe (see Sender).
func (t *SCTx) Adopt(mark byte, tb Table) {
	n := Table{Check: tb.Check}
	switch f, lf := t.shape.Coded(tb), t.shape.LDPCFrame(tb); {
	case lf != 0:
		// the low-density code (11.10)
		n.Entries = []byte{byte(lf / 8), byte(lf % 8), 1}
	case f != 0:
		n.Entries = []byte{byte(f / 8), byte(f % 8)}
	default:
		n.Entries = []byte{max(t.shape.BitsOf(tb), t.shape.leastBits())}
	}
	t.next, t.nextTable = int(mark&3), n
}

// Reset goes back to the starting table from the next superframe (see
// Sender).
func (t *SCTx) Reset() { t.next, t.nextTable = 0, t.shape.StartTable() }

// ID returns the mark in use, or from the next superframe (see Sender).
func (t *SCTx) ID() byte {
	if t.next >= 0 {
		return byte(t.next)
	}
	return t.id
}

// Bps returns the payload bit/s of the table of ID (see Sender).
func (t *SCTx) Bps() int {
	if t.next >= 0 {
		return t.shape.Net(t.nextTable)
	}
	return t.shape.Net(t.table)
}

// Trim sends db below the level of the mode (see Sender).
func (t *SCTx) Trim(db float64) { t.trim = math.Pow(10, -max(db, 0)/20) }

// Clipped returns the samples clipped.
func (t *SCTx) Clipped() uint64 { return t.clipped }

// The stages of the receiver.
const (
	scHunt = iota
	scTrain
	scSteady
)

// SCRx is the receiver of the single-carrier modes: D-Modem's own (11.7
// tells what it must do). It asks for the plain grid, the trellis code
// or the low-density code that carries the most.
type SCRx struct {
	// What went by.
	Losses, Syncs uint64
	// The blocks of the low-density code read, and those that did not
	// meet their checks.
	LDPCBlocks, LDPCUnread uint64

	shape   SCShape
	sync0   []complex128
	pulse   []float64
	carrier turning
	// the line at baseband, and after the matched filter
	mixed recent[complex128]
	line  []complex128
	n     int64
	stage int
	// hunting: the best match so far
	best     float64
	bestAt   int64
	bestGain complex128
	bestMark byte
	// the timing of the sync word between two samples: the best match
	// of the sample before, at and after the best one, and the shift of
	// the matched filter; hunting starts at huntFrom
	before, matchBefore, matchAfter float64
	shift                           float64
	shifts                          int
	huntFrom                        int64
	// in step
	locked  bool
	id      int
	centre  int64 // the sample of the next symbol
	symbol  int   // of the superframe
	taps    []complex128
	eqIn    []complex128 // the samples of the last equalize
	eqPower float64      // and their power
	heard   [4]complex128
	heardE  float64
	missed  int
	// the noise of each symbol measured
	noise, signal        float64
	settled, measuredN   int
	measured             float64 // the SNR measured, power ratio
	tables               [4]Table
	have                 [4]bool
	block                []uint32     // the values of the block being read
	heardBlock           []complex128 // its symbols, for the low-density code or the trellis code
	cells                *CellGrid
	cellsFrame           int
	trellis              *TrellisGrid
	trellisFrame         int
	arrived              []Arrived
	haveProposal         bool
	proposal             Table
	extraDB              float64
	askCode, askBits     byte
	proposedBits, better int
}

// NewSCRx returns a receiver of shape s.
func NewSCRx(s SCShape) *SCRx {
	r := &SCRx{shape: s, sync0: s.Sync(0), pulse: s.Pulse(0), line: make([]complex128, scRing),
		taps: make([]complex128, 2*scReach+1), eqIn: make([]complex128, 2*scReach+1), bestAt: -1}
	r.mixed = newRecent[complex128](len(r.pulse))
	r.carrier.init(2 * math.Pi * s.Carrier / SCBuilt)
	r.tables[0], r.have[0] = s.StartTable(), true
	r.matchBefore, r.matchAfter = -1, -1
	return r
}

// Ask asks from now for code (the percentage of each codeword that is
// data) and bits a symbol, as +VARC sets them; 0 for either leaves it
// to the line.
func (r *SCRx) Ask(code, bits byte) { r.askCode, r.askBits = code, bits }

// at returns the line after the matched filter at sample i.
func (r *SCRx) at(i int64) complex128 { return r.line[i&(scRing-1)] }

// Feed takes one level off the line (see Receiver).
func (r *SCRx) Feed(x float64) {
	v := complex(x, 0)
	if !r.shape.Real {
		v *= cmplx.Conj(r.carrier.next())
	}
	r.mixed.push(v)
	y := dotC(r.pulse, r.mixed.newest())
	if r.shape.Real {
		y = complex(real(y), 0)
	}
	r.line[r.n&(scRing-1)] = y
	r.n++
	if r.stage == scHunt {
		r.hunt()
		return
	}
	for r.stage != scHunt && r.n > r.centre+scReach {
		r.step()
	}
}

// hunt looks for the sync word of any mark ending at the newest sample,
// and locks to the best match once it is two symbols past.
func (r *SCRx) hunt() {
	t := r.n - 1
	if t < r.huntFrom+SCSync*SCSps+int64(len(r.pulse)) {
		return
	}
	most := 0.0
	var q [4]complex128
	e := 0.0
	for i := range SCSync {
		y := r.at(t - int64(SCSps*(SCSync-1-i)))
		q[i/(SCSync/4)] += y * cmplx.Conj(r.sync0[i])
		e += real(y)*real(y) + imag(y)*imag(y)
	}
	if e > 0 {
		for m := range byte(4) {
			s := scQuarters(m)
			c := complex(s[0], 0)*q[0] + complex(s[1], 0)*q[1] + complex(s[2], 0)*q[2] + complex(s[3], 0)*q[3]
			match := norm(c) / (e * SCSync)
			most = max(most, match)
			if match > scSyncFind && match > r.best {
				r.matchBefore, r.matchAfter = r.before, -1
				r.best, r.bestAt, r.bestMark = match, t, m
				r.bestGain = c / SCSync
			}
		}
	}
	if r.bestAt >= 0 && t == r.bestAt+1 {
		r.matchAfter = most
	}
	r.before = most
	if r.bestAt < 0 || t-r.bestAt < 2*SCSps {
		return
	}
	// the peak of the match between two samples (a parabola through
	// three): the matched filter shifted to it, and the hunt again
	if r.shifts < 2 && r.matchBefore >= 0 && r.matchAfter >= 0 {
		a, b, c := r.matchBefore, r.best, r.matchAfter
		d := 0.0
		if den := a - 2*b + c; den < 0 {
			d = 0.5 * (a - c) / den
		}
		r.shifts++
		if math.Abs(d) > 0.02 && math.Abs(d) < 1 {
			r.shift += d
			r.pulse = r.shape.Pulse(r.shift)
			r.huntFrom = r.n
			r.best, r.bestAt = 0, -1
			return
		}
	}
	// in step: the next symbol is the first of the data
	r.locked = true
	r.id = int(r.bestMark)
	r.centre = r.bestAt + SCSps
	r.symbol = SCSync
	clear(r.taps)
	r.taps[scReach] = 1 / r.bestGain
	r.missed = 0
	r.block = r.block[:0]
	r.heard, r.heardE = [4]complex128{}, 0
	r.Syncs++
	if r.stage == scHunt {
		r.stage = scTrain
		if r.measuredN > 0 {
			r.stage = scSteady
		}
	}
	if r.stage == scTrain {
		r.settled, r.noise, r.signal = 0, 0, 0
	}
	r.best, r.bestAt = 0, -1
}

// equalize returns the equaliser at the symbol whose middle is sample
// centre; its samples and their power stay for adapt.
func (r *SCRx) equalize(centre int64) complex128 {
	var z complex128
	p := 0.0
	for k := -scReach; k <= scReach; k++ {
		x := r.at(centre + int64(k))
		r.eqIn[k+scReach] = x
		z += r.taps[k+scReach] * x
		p += norm(x)
	}
	r.eqPower = p
	return z
}

// adapt moves the equaliser a step nearer, at the symbol of the last
// equalize: err is what it gave less what was sent.
func (r *SCRx) adapt(err complex128) {
	if r.eqPower <= 0 {
		return
	}
	mu := scSteadyStep
	if r.stage == scTrain {
		mu = scTrainStep
	}
	g := complex(-mu/r.eqPower, 0) * err
	for k, x := range r.eqIn {
		r.taps[k] += g * cmplx.Conj(x)
	}
}

// syncCheck ends a sync word: its mark, or a miss.
func (r *SCRx) syncCheck() {
	h := r.heard
	var m byte
	if real(h[1]*cmplx.Conj(h[0])) < 0 {
		m |= 1
	}
	if real(h[2]*cmplx.Conj(h[0])) < 0 {
		m |= 2
	}
	s := scQuarters(m)
	c := complex(s[0], 0)*h[0] + complex(s[1], 0)*h[1] + complex(s[2], 0)*h[2] + complex(s[3], 0)*h[3]
	// the match against the power of what arrived: 1 for a clean word
	// at any level
	match := 0.0
	if r.heardE > 0 {
		match = cmplx.Abs(c) / math.Sqrt(r.heardE*SCSync)
	}
	r.heard, r.heardE = [4]complex128{}, 0
	if match < scSyncKeep || !r.have[m] {
		if r.missed++; r.missed > scSyncMisses {
			r.lose()
		}
		return
	}
	r.missed = 0
	// the far end can change its level (6.6): the equaliser to the gain
	// and the phase of the word
	if g := c / SCSync; cmplx.Abs(g) > 0 {
		for i := range r.taps {
			r.taps[i] /= g
		}
	}
	r.id = int(m)
	r.Syncs++
}

// step takes one symbol of the superframe.
func (r *SCRx) step() {
	z := r.equalize(r.centre)
	if r.symbol < SCSync {
		known := r.sync0[r.symbol]
		r.heard[r.symbol/(SCSync/4)] += z * cmplx.Conj(known)
		r.heardE += norm(z)
		// the first quarter is the same for each mark
		if r.symbol < SCSync/4 {
			r.adapt(z - known)
		}
		if r.symbol == SCSync-1 {
			r.syncCheck()
		}
	} else {
		r.data(z)
	}
	if r.stage == scHunt {
		return
	}
	r.centre += SCSps
	if r.symbol++; r.symbol == SCSuper {
		r.symbol = 0
	}
}

// oddPoint returns the point of odd whole numbers (times sc) nearest
// to z: what the trellis code and the low-density code teach the
// equaliser.
func oddPoint(z complex128, sc float64) complex128 {
	odd := func(x float64) float64 { return sc * (2*math.Floor(x/(2*sc)) + 1) }
	return complex(odd(real(z)), odd(imag(z)))
}

// data takes a data symbol: its value, the equaliser, the noise.
func (r *SCRx) data(z complex128) {
	t := r.tables[r.id&3]
	bits := r.shape.BitsOf(t)
	cells := r.cellsFor(t)
	var trellis *TrellisGrid
	if cells == nil {
		trellis = r.trellisFor(t)
	}
	var p complex128
	var d float64
	coded := cells != nil || trellis != nil
	if coded {
		// the symbol is kept for the decoder, and the nearest point of
		// odd whole numbers teaches the equaliser
		sc := 0.0
		if cells != nil {
			sc = cells.Scale()
		} else {
			sc = trellis.Scale()
		}
		p = oddPoint(z, sc)
		r.heardBlock = append(r.heardBlock, z)
		d = sc * sc
	} else {
		var v uint32
		v, p = r.shape.Slice(z, bits)
		r.block = append(r.block, v)
		// a point that was not read teaches nothing
		sc := r.shape.pointScale(bits)
		d = sc * sc
	}
	err := z - p
	e := norm(err)
	if r.shape.Real {
		e = real(err) * real(err)
	}
	if e < d {
		r.adapt(err)
		switch {
		case r.id == 0 && r.stage == scTrain:
			if r.settled++; r.settled > scSettle {
				r.noise += e
				r.signal++
				if r.signal >= scMeasure {
					r.measured = r.signal / max(r.noise, 1e-12)
					r.measuredN++
					r.stage = scSteady
					r.propose()
				}
			}
		case r.stage == scSteady:
			// the noise of the line since, for a higher table when the
			// line stays better
			r.noise = r.noise*(1-1.0/4096) + e/4096
		}
	}
	held := len(r.block)
	if coded {
		held = len(r.heardBlock)
	}
	if held == r.shape.Block(t)*SCGroup {
		r.finishBlock()
	}
	if r.stage == scSteady && r.symbol == SCSuper-1 && r.noise > 0 {
		// once a superframe: is the line better than the table?
		snr := 1 / r.noise
		keep := r.measured
		r.measured = snr
		nb := r.shape.Net(r.Load())
		r.measured = keep
		if r.proposedBits > 0 && nb > r.proposedBits*13/12 {
			if r.better++; r.better >= scBetter {
				r.better = 0
				r.measured = snr
				r.propose()
			}
		} else {
			r.better = 0
		}
	}
}

// finishBlock passes the block read to the link layer.
func (r *SCRx) finishBlock() {
	t := r.tables[r.id&3]
	bits := r.shape.BitsOf(t)
	var w BitWriter
	l, ok := r.shape.Layout(t)
	switch cells, trellis := r.cellsFor(t), r.trellisFor(t); {
	case cells != nil:
		// one codeword; if it does not meet its checks, the link layer
		// is told that each octet is unknown
		noise := r.noise
		if noise <= 0 {
			noise = 1 / max(r.measured, 1e-12)
		}
		read := cells.Decode(r.heardBlock, noise, &w)
		r.heardBlock = r.heardBlock[:0]
		if !ok {
			return
		}
		a := Arrived{Line: w.Finish(l.Room), Layout: l}
		if !read {
			a.Erased = make([]byte, len(a.Line))
			for i := range a.Erased {
				a.Erased[i] = 1
			}
			r.LDPCUnread++
		}
		r.LDPCBlocks++
		r.arrived = append(r.arrived, a)
		return
	case trellis != nil:
		// the Viterbi decoder; the check octets find its errors
		trellis.Decode(r.heardBlock, r.shape.Block(t)*SCGroup, &w)
		r.heardBlock = r.heardBlock[:0]
	case r.shape.Real:
		top := uint32(1) << (bits - 1)
		for i := 0; i+SCDCBlock <= len(r.block); i += SCDCBlock {
			flip := r.block[i]&top != 0
			for k := range SCDCBlock {
				v := r.block[i+k]
				if flip {
					v ^= top
				}
				n := uint32(bits)
				if k == 0 {
					n--
				}
				w.Put(v, n)
			}
		}
	default:
		for _, v := range r.block {
			w.Put(v, uint32(bits))
		}
	}
	r.block = r.block[:0]
	if ok {
		r.arrived = append(r.arrived, Arrived{Line: w.Finish(l.Room), Layout: l})
	}
}

// lose goes back to hunting.
func (r *SCRx) lose() {
	r.locked = false
	r.stage = scHunt
	r.block, r.heardBlock = r.block[:0], r.heardBlock[:0]
	r.best, r.bestAt, r.shifts = 0, -1, 0
	r.Losses++
	r.arrived = append(r.arrived, Arrived{Lost: true})
}

// gapOf returns a gap of gapDB, with the margin and the extra margin
// asked for, as a power ratio.
func (r *SCRx) gapOf(gapDB float64) float64 {
	return math.Pow(10, (gapDB+scMarginDB+r.extraDB)/10)
}

// plainTable returns the table of a plain grid of the bits that the
// line bears with code c (the bits asked for, if any), and the bits
// that the line bears.
func (r *SCRx) plainTable(c Code, rate float64, askBits byte) (Table, float64) {
	b := math.Log2(1 + r.measured/r.gapOf(c.GapDB))
	if r.shape.Real {
		b /= 2
	}
	least, most := r.shape.leastBits(), r.shape.mostBits()
	bits := byte(max(float64(least), min(math.Floor(b), float64(most))))
	if askBits != 0 {
		bits = max(least, min(askBits, most))
	}
	t := Table{Check: 16, Entries: []byte{bits}}
	if rate > 0 {
		t.Check = ChecksFor(rate, r.shape.Block(t)*r.shape.GroupBits(bits)/8)
	}
	return t, b
}

// Load returns the table that the line bears, from what was measured.
func (r *SCRx) Load() Table {
	if r.askCode != 0 || r.askBits != 0 {
		return r.asked()
	}
	best, most := r.shape.StartTable(), -1
	consider := func(t Table) {
		if net := r.shape.Net(t); net > most {
			best, most = t, net
		}
	}
	for _, c := range Codes {
		t, _ := r.plainTable(c, c.Rate, 0)
		consider(t)
	}
	if r.shape.Real {
		return best
	}
	// the trellis code (11.6), with no check octets or with few: its
	// errors come in bursts that a weak Reed-Solomon code does not mend
	for k, rate := range []float64{1.0, 0.99} {
		f := math.Floor(8 * math.Log2(1+r.measured/r.gapOf(scTrellisGapDB[k])))
		if f < TrellisLeast {
			continue
		}
		tf := int(min(f, TrellisMost))
		t := Table{Entries: []byte{byte(tf / 8), byte(tf % 8)}}
		t.Check = ChecksFor(rate, r.shape.BlockBits(t)/8)
		consider(t)
	}
	// the low-density code (11.10), on a line good for enough bits a
	// symbol
	if f := math.Floor(8 * math.Log2(1+r.measured/r.gapOf(scLDPCGapDB))); f >= scLDPCAskLeast {
		lf := int(min(f, CellsMost))
		consider(Table{Entries: []byte{byte(lf / 8), byte(lf % 8), 1}})
	}
	return best
}

// asked returns the table that +VARC asks for: the bits a symbol and
// the code that it sets, the line's choice for the other.
func (r *SCRx) asked() Table {
	want := float64(r.askCode) / 100
	// the code nearest to the one asked for, for its margin
	near := -1
	for i, c := range Codes {
		if c.Rate > 0 && (near < 0 || math.Abs(c.Rate-want) < math.Abs(Codes[near].Rate-want)) {
			near = i
		}
	}
	best, most := r.shape.StartTable(), -1
	for i, c := range Codes {
		if r.askCode != 0 && i != near {
			continue
		}
		rate := c.Rate
		if r.askCode != 0 {
			rate = want
		}
		t, b := r.plainTable(c, rate, r.askBits)
		// bits that the line bears with this code: the most; none bears
		// them: the strongest code
		net := r.shape.Net(t)
		if r.askBits != 0 && float64(r.askBits) > b {
			net = -1000
			if c.Rate > 0 {
				net = int(-1000 * c.Rate)
			}
		}
		if net > most {
			best, most = t, net
		}
	}
	return best
}

// trellisFor returns the grid of the trellis code for table t, nil if
// t is not one.
func (r *SCRx) trellisFor(t Table) *TrellisGrid {
	f := r.shape.Coded(t)
	if f == 0 {
		return nil
	}
	if r.trellis == nil || r.trellisFrame != f {
		r.trellis, r.trellisFrame = NewTrellisGrid(f), f
	}
	return r.trellis
}

// cellsFor returns the grid of the low-density code for table t, nil
// if t is not one.
func (r *SCRx) cellsFor(t Table) *CellGrid {
	f := r.shape.LDPCFrame(t)
	if f == 0 {
		return nil
	}
	if r.cells == nil || r.cellsFrame != f {
		r.cells, r.cellsFrame = NewCellGrid(f), f
	}
	return r.cells
}

// propose asks for the table that the line bears.
func (r *SCRx) propose() {
	r.proposal, r.haveProposal = r.Load(), true
	r.proposedBits = r.shape.Net(r.proposal)
	r.noise = 1 / max(r.measured, 1e-12)
}

// Take returns the next block found or lost (see Receiver).
func (r *SCRx) Take() (Arrived, bool) {
	if len(r.arrived) == 0 {
		return Arrived{}, false
	}
	a := r.arrived[0]
	r.arrived = r.arrived[1:]
	return a, true
}

// Proposal returns the table asked for, once (see Receiver).
func (r *SCRx) Proposal() (Table, bool) {
	if !r.haveProposal {
		return Table{}, false
	}
	r.haveProposal = false
	return r.proposal, true
}

// Expect tells that the far end sends table t under mark (see
// Receiver).
func (r *SCRx) Expect(mark byte, t Table) { r.tables[mark&3], r.have[mark&3] = t, true }

// ID returns the mark of the last sync word, -1 when hunting (see
// Receiver).
func (r *SCRx) ID() int {
	if !r.locked {
		return -1
	}
	return r.id
}

// BackOff asks for a table with db more margin (see Receiver).
func (r *SCRx) BackOff(db float64) {
	r.extraDB += db
	if r.measuredN > 0 {
		r.propose()
	}
}

// Remeasure measures the line again, then asks for a table with db more
// margin (see Receiver).
func (r *SCRx) Remeasure(db float64) {
	r.extraDB += db
	if r.locked {
		r.stage = scTrain
	}
	r.measuredN, r.settled = 0, 0
	r.noise, r.signal = 0, 0
	r.haveProposal = false
}

// Health returns what it knows of the line (see Receiver).
func (r *SCRx) Health() Health {
	h := Health{Locked: r.locked, Steady: r.locked && r.stage == scSteady}
	if r.measured > 0 {
		h.SNRdB = 10 * math.Log10(r.measured)
	}
	return h
}

// Bps returns the payload bit/s of the far end's table, 0 when hunting
// (see Receiver).
func (r *SCRx) Bps() int {
	if !r.locked {
		return 0
	}
	return r.shape.Net(r.tables[r.id&3])
}

// Direct tells a modulated mode (see Receiver).
func (r *SCRx) Direct() bool { return false }
