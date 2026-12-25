// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"math"

	"github.com/D-Modem/dmodem-go/g711"
)

// Arrived is what a receiver found: a block, or a lost one.
type Arrived struct {
	Lost   bool
	Line   []byte
	Erased []byte // nil if none known
	Layout Layout
}

// Health is what a receiver tells of its line.
type Health struct {
	Locked bool    // in step with the far transmitter
	Steady bool    // the line is measured
	SNRdB  float64 // the SNR in the band in use, when steady
}

// Sender is the transmitter of a mode: it gives the line its samples,
// and takes its blocks from the link layer.
type Sender interface {
	// Wants returns the layout of the block that the transmitter needs
	// now, and false when it needs none.
	Wants() (Layout, bool)
	// Give gives the block (l.Room octets) for the layout of Wants.
	Give(line []byte)
	// Next returns the next sample: a level (-1 to 1), or in a direct
	// mode the number that the line carries.
	Next() float64
	// Adopt uses table t under mark from the next sync.
	Adopt(mark byte, t Table)
	// Reset goes back to mark 0 from the next sync.
	Reset()
	// ID returns the mark in use, or that will be in use from the next
	// sync.
	ID() byte
	// Bps returns the payload bit/s of the table in use.
	Bps() int
	// Trim sends db below the level of the mode (0 or more).
	Trim(db float64)
}

// Receiver is the receiver of a mode: it takes the line's samples, and
// gives the link layer its blocks.
type Receiver interface {
	// Feed takes one sample off the line (see Sender.Next).
	Feed(x float64)
	// Take returns the next block found (or lost), and false when
	// there is none.
	Take() (Arrived, bool)
	// Proposal returns the table that the receiver asks for, once, and
	// false when there is none new.
	Proposal() (Table, bool)
	// Expect tells that table t is what the far end will send under
	// mark.
	Expect(mark byte, t Table)
	// ID returns the mark of the last sync, -1 when hunting.
	ID() int
	// BackOff tells that codewords failed: ask for a table with db more
	// margin.
	BackOff(db float64)
	// Remeasure measures the line again, then asks for a table with db
	// more margin.
	Remeasure(db float64)
	// Health returns what it knows of the line.
	Health() Health
	// Bps returns the payload bit/s of the table that the far end
	// uses, 0 when hunting.
	Bps() int
	// Direct tells a direct mode (7): the line's numbers are the data,
	// and the level does not change.
	Direct() bool
}

// LineKind is how the line carries the samples of a Station.
type LineKind int

// The kinds of line.
const (
	LineKindWave LineKind = iota // levels, -1 to 1
	LineKindMu                   // mu-law codewords
	LineKindALaw                 // A-law codewords
)

// The level control of the station (6.6).
const (
	fullScale   = 0.999 // the full scale of a level, as a REPORT counts it
	peakAimDB   = -4.0  // the peak to aim at
	mostTrimDB  = 60.0  // the most reduction
	peakLowDB   = -14.0 // the peak under which reduction comes back off
	failedOneIn = 25    // a lower table when one codeword in this many fails
)

// Station is one V.ARC end on one channel: a transmitter and a receiver
// of a mode, the line one sample at a time both ways, and the stream
// through the link layer (6).
type Station struct {
	// Arq is the stream to send, and the stream that arrived.
	Arq Arq
	// What went by.
	Blocks, Lost, Words, Failed, Corrected, Resets, Proposals, Levels uint64

	tx                      Sender
	rx                      Receiver
	fs                      float64
	line                    LineKind
	packer                  Packer
	unpacker                Unpacker
	now, firstSync, modeAt  uint64
	nextMark                byte
	offered                 bool
	offeredMark             byte
	offeredTable            Table
	lostRun                 uint32
	wantsReset              bool
	silentFor               uint64
	starvedSince            int64
	trouble                 int
	wordsLately, failedLate uint64
	proposedAt, weighedAt   uint64
	trimDB, floorDB         float64
	trimmedAt               uint64
	levelOwed               bool
	sq, peak                float64
	clip, heard             uint32
	reportOwed              bool
	here                    Report
	lineBuf                 []byte
}

// Init makes an end of transmitter tx and receiver rx, at fs samples a
// second on a line of kind line.
func (s *Station) Init(tx Sender, rx Receiver, fs float64, line LineKind) {
	s.fs = fs
	s.Arq.SetRate(fs)
	s.Change(tx, rx, line)
}

// Change goes to another mode on the same link, on a line of kind line:
// the stream and its numbers stay.
func (s *Station) Change(tx Sender, rx Receiver, line LineKind) {
	s.line, s.tx, s.rx = line, tx, rx
	s.packer, s.unpacker = Packer{}, Unpacker{}
	s.modeAt, s.firstSync, s.nextMark = s.now, 0, 1
	s.offered, s.lostRun, s.wantsReset = false, 0, false
	s.silentFor, s.starvedSince, s.trouble = 0, -1, 0
	s.wordsLately, s.failedLate = 0, 0
	s.proposedAt, s.weighedAt = 0, 0
	// a REPORT of the mode before is not acted on
	s.trimmedAt = max(s.now, 1)
	s.levelOwed = false
	s.sq, s.peak, s.clip, s.heard = 0, 0, 0, 0
	s.reportOwed = false
	if s.trimDB > 0 {
		s.tx.Trim(s.trimDB)
	}
}

// TrimAtLeast keeps the level db or more down from now (6 dB on one
// pair of wires, 4.8); a lower floor gives back the level held by the
// floor before.
func (s *Station) TrimAtLeast(db float64) {
	was, trim := s.floorDB, s.trimDB
	s.floorDB = db
	if trim < db || (db < was && trim <= was) {
		trim = db
	}
	if math.Abs(trim-s.trimDB) < 0.01 {
		return
	}
	s.trimDB = trim
	s.tx.Trim(trim)
}

// Loaded tells that the far end sends with the table that this end
// asked for, and this end with a table that the far end asked for.
func (s *Station) Loaded() bool { return s.HearsLoaded() && s.SendsLoaded() }

// HearsLoaded tells that the far end sends with the table that this
// end asked for.
func (s *Station) HearsLoaded() bool { return s.offered && s.rx.ID() == int(s.offeredMark) }

// SendsLoaded tells that this end sends with a table that the far end
// asked for.
func (s *Station) SendsLoaded() bool { return s.tx.ID() != 0 }

// Locked tells that the receiver is in step with the far transmitter.
func (s *Station) Locked() bool { return s.rx.ID() >= 0 }

// TxBps returns the payload bit/s that this end sends.
func (s *Station) TxBps() int { return s.tx.Bps() }

// RxBps returns the payload bit/s that this end receives.
func (s *Station) RxBps() int { return s.rx.Bps() }

// Now returns the samples since the start.
func (s *Station) Now() uint64 { return s.now }

// FirstSync returns the samples from the start of the mode to the first
// sync, 0 for none.
func (s *Station) FirstSync() uint64 { return s.firstSync }

// InMode returns the samples since the start of the mode.
func (s *Station) InMode() uint64 { return s.now - s.modeAt }

// Health returns what the receiver knows of the line.
func (s *Station) Health() Health { return s.rx.Health() }

// RxMark returns the mark of the last sync, -1 when hunting.
func (s *Station) RxMark() int { return s.rx.ID() }

// TxMark returns the mark that the transmitter uses.
func (s *Station) TxMark() byte { return s.tx.ID() }

// TrimDB returns the reduction of the level, dB.
func (s *Station) TrimDB() float64 { return s.trimDB }

// Receiver returns the receiver of the mode.
func (s *Station) Receiver() Receiver { return s.rx }

// measure adds a sample to the measure of the second, and makes the
// REPORT at its end (6.6).
//
//   - in: the sample off the line.
func (s *Station) measure(in float64) {
	v := in
	if s.line != LineKindWave {
		v = float64(g711.DecodeOctet(lawOf(s.line == LineKindALaw), byte(in))) / 32768
	}
	mag := math.Abs(v)
	s.sq += v * v
	s.peak = max(s.peak, mag)
	full := 32124.0 / 32768
	if s.line == LineKindWave {
		full = fullScale
	}
	if mag >= full {
		s.clip++
	}
	if s.heard++; s.heard < uint32(s.fs) {
		return
	}
	db2 := func(x float64) byte {
		d := 20 * math.Log10(max(x, 1e-7))
		d = min(0, max(-127.5, d))
		return byte(-2*d + 0.5)
	}
	h := s.rx.Health()
	s.here.Level = db2(math.Sqrt(s.sq / float64(s.heard)))
	s.here.Peak = db2(s.peak)
	s.here.Clipped = uint16(min(s.clip, 65535))
	s.here.SNR = 0
	if h.Steady {
		s.here.SNR = uint16(min(6553.5, max(0, h.SNRdB))*10 + 0.5)
	}
	s.here.Trim = byte(min(255, 2*s.trimDB+0.5))
	s.reportOwed = true
	s.sq, s.peak, s.clip, s.heard = 0, 0, 0, 0
}

// mindLevel follows what the far end hears: a lower level when it hears
// clipped peaks, a higher one (to the level of the mode) when it has
// much room; each change restarts the line from mark 0 (6.6).
//
//   - r: the far end's REPORT.
func (s *Station) mindLevel(r Report) {
	if s.rx.Direct() {
		return
	}
	if s.trimmedAt != 0 && s.now-s.trimmedAt < uint64(3*s.fs) {
		return
	}
	peak, level := -float64(r.Peak)/2, -float64(r.Level)/2
	change := 0.0
	switch {
	case r.Clipped > 0 || peak > -1:
		over := 3.0
		if r.Clipped > 100 {
			over = 9
		}
		change = max(0, peak-peakAimDB)
		if r.Clipped > 0 {
			change += over
		}
	case s.trimDB > 0 && peak < peakLowDB && level > -60:
		change = -min(peakAimDB-2-peak, s.trimDB)
	}
	trim := min(mostTrimDB, max(s.floorDB, s.trimDB+change))
	if math.Abs(trim-s.trimDB) < 0.5 {
		return
	}
	s.trimDB = trim
	s.trimmedAt = max(s.now, 1)
	s.tx.Trim(trim)
	s.tx.Reset()
	s.levelOwed = true
	s.Levels++
}

// afterMark returns the mark after m: 1, 2, 3, then 1 again.
func afterMark(m byte) byte {
	if m+1 >= 4 {
		return 1
	}
	return m + 1
}

// hear takes one sample off the line and what follows from it: the
// proposals of the receiver, the blocks, the recovery of the link (6.4)
// and the frames.
//
//   - in: the sample.
func (s *Station) hear(in float64) {
	rx := s.rx
	rx.Feed(in)
	if rx.ID() >= 0 && s.firstSync == 0 {
		s.firstSync = max(s.now-s.modeAt, 1)
	}
	if t, ok := rx.Proposal(); ok {
		// never the mark that arrives now (6.3)
		mark := s.nextMark
		if rx.ID() == int(s.nextMark) {
			mark = afterMark(s.nextMark)
		}
		s.nextMark = afterMark(mark)
		rx.Expect(mark, t)
		s.offered, s.offeredMark, s.offeredTable = true, mark, t
		s.proposedAt = s.now
		s.Proposals++
	}
	for {
		a, ok := rx.Take()
		if !ok {
			break
		}
		if a.Lost {
			s.Lost++
			s.lostRun++
			s.unpacker.Lost()
			continue
		}
		d := s.unpacker.Take(a.Line, &a.Layout, a.Erased)
		s.Blocks++
		s.Words += uint64(d.Words)
		s.Failed += uint64(d.Failed)
		s.Corrected += uint64(d.Corrected)
		s.wordsLately += uint64(d.Words)
		s.failedLate += uint64(d.Failed)
		s.lostRun = 0
		if d.Failed > 0 {
			s.trouble += 4
		} else {
			s.trouble = max(0, s.trouble-1)
		}
		if d.Failed*4 >= d.Words*3 {
			if s.starvedSince < 0 {
				s.starvedSince = int64(s.now)
			}
		} else {
			s.starvedSince = -1
		}
		if d.Failed > 0 && rx.Direct() {
			rx.BackOff(0)
		}
	}
	s.recover()
	if rx.ID() == 0 {
		s.wantsReset = false
	}
	for {
		f, ok := s.unpacker.Pop()
		if !ok {
			break
		}
		s.silentFor = 0
		s.frame(f)
	}
}

// recover starts the link again from mark 0 when the line fails, or
// asks for a lower table when codewords fail now and then (6.4).
func (s *Station) recover() {
	own := s.HearsLoaded()
	s.silentFor++
	restart := func(db float64) {
		s.Resets++
		s.starvedSince = -1
		s.trouble = 0
		s.offered = false
		s.wantsReset = true
		s.tx.Reset()
		s.rx.Remeasure(db)
	}
	switch {
	case s.rx.ID() > 0 && s.silentFor > uint64(s.fs*2.5):
		// no frame for 2.5 s on a table other than mark 0
		s.silentFor = 0
		db := 0.0
		if own {
			db = 3
		}
		restart(db)
	case own && s.starvedSince >= 0 && s.now-uint64(s.starvedSince) > uint64(s.fs):
		// nearly all codewords fail for 1 s
		restart(3)
	case s.trouble >= 12 && own && s.now-max(s.proposedAt, s.weighedAt) > uint64(2*s.fs):
		// codewords fail now and then: a lower table when one in
		// failedOneIn fails
		many := s.failedLate*failedOneIn >= s.wordsLately
		s.trouble = 0
		s.wordsLately, s.failedLate = 0, 0
		s.weighedAt = s.now
		if many {
			s.rx.BackOff(1.5)
		}
	}
}

// frame acts on one frame of the far end.
//
//   - f: the frame.
func (s *Station) frame(f Frame) {
	b := f.Body
	switch f.Kind {
	case KTable:
		if len(b) >= 1 && b[0] >= 1 && b[0] <= 3 && b[0] != s.tx.ID() {
			if t, ok := DecodeTable(b[1:]); ok {
				s.tx.Adopt(b[0], t)
			}
		}
	case KReset:
		if s.tx.ID() != 0 {
			s.tx.Reset()
		}
	case KReport:
		if r, ok := DecodeReport(b); ok {
			s.mindLevel(r)
		}
	case KLevel:
		s.rx.Remeasure(0)
		s.offered = false
	case KData:
		s.Arq.OnData(b)
	case KAck:
		s.Arq.OnAck(s.now, b)
	case KSqueeze:
		s.Arq.OnSqueeze(b)
	}
}

// speak returns the next sample to the line: when the transmitter wants
// a block, the urgent frames of the link, the stream, then the block.
func (s *Station) speak() float64 {
	l, ok := s.tx.Wants()
	if !ok {
		return s.tx.Next()
	}
	p := &s.packer
	if !p.UrgentWaiting() {
		if s.lostRun >= 2 || s.wantsReset {
			p.PushUrgent(KReset, nil)
		} else if s.offered && s.rx.ID() != int(s.offeredMark) {
			p.PushUrgent(KTable, append([]byte{s.offeredMark}, s.offeredTable.Encode()...))
		}
		// LEVEL on mark 0, which the far end reads at any level
		if s.levelOwed && s.tx.ID() == 0 {
			s.levelOwed = false
			p.PushUrgent(KLevel, nil)
		}
		if s.reportOwed {
			s.reportOwed = false
			p.PushUrgent(KReport, s.here.Encode())
		}
	}
	room := l.Payload
	chunk := min(max(room-16, 32), Chunk)
	live := s.rx.Health().Locked || s.SendsLoaded()
	for live && p.Backlog() < room {
		f, ok := s.Arq.NextFrame(s.now, chunk)
		if !ok {
			break
		}
		if f.Kind == KAck || f.Kind == KSqueeze {
			p.PushUrgent(f.Kind, f.Body)
		} else {
			p.Push(f.Kind, f.Body)
		}
	}
	if cap(s.lineBuf) < l.Room {
		s.lineBuf = make([]byte, l.Room)
	}
	line := s.lineBuf[:l.Room]
	p.Fill(&l, line)
	s.tx.Give(line)
	return s.tx.Next()
}

// Step takes one sample in and gives one out (see Sender.Next).
func (s *Station) Step(in float64) float64 {
	s.measure(in)
	s.hear(in)
	out := s.speak()
	s.now++
	return out
}

// Listen takes one sample in and gives none out: the transmitter waits
// (while the handshake's carrier has the line, 4.7).
func (s *Station) Listen(in float64) {
	s.measure(in)
	s.hear(in)
	s.now++
}

// SendWith sends with tx from now, at the level of the link; the frames
// in hand go on (SLOWED, 4.7).
func (s *Station) SendWith(tx Sender) {
	s.tx = tx
	if s.trimDB > 0 {
		s.tx.Trim(s.trimDB)
	}
}

// ListenWith hears with rx from now, which measures the line from the
// start.
func (s *Station) ListenWith(rx Receiver) {
	s.rx = rx
	s.unpacker = Unpacker{}
	s.offered = false
	s.lostRun, s.trouble = 0, 0
	s.starvedSince = -1
	s.wantsReset = false
	s.silentFor = 0
}
