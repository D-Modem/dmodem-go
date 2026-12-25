// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"math"
	"sort"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/rs"
)

// This file has the data mode of V.cvm (clauses 10.8, 10.9, 11, Annex
// C): the octets through the scrambler (GPC from the calling DCE, GPA
// from the answering one), the Reed-Solomon code RS(32,k), its
// interleaver (4 codewords deep, 1 in the parametric mode) and the
// mapping onto the tones or lag symbols of the loading. The receiver
// does the reverse, and the reliabilities of the decisions mark the
// erasures of the decoder. The control sequence is eight symbols of 180
// degrees on each loaded tone, or sixteen of the lowest lag. It is a
// port of dsp/vcvm_data.cpp.
//
// Phase 4 starts in each direction with the phase reference of the
// comb, sent three times (the first symbols of a codec out of silence
// are its own), or the preamble of the parametric mode. The first data
// symbol starts the first interleaver block, and the scrambler starts
// there. The scrambler is the outer layer, on the information octets:
// the descrambler then triples only the errors that the code left.

// RSN is the octets of a codeword.
const RSN = 32

// depth returns the codewords of an interleaver block for a loading.
func depth(l *Loading) int {
	if l.Kind == KindParam {
		return 1
	}
	return 4
}

// DataTx is the transmitter of the data mode.
type DataTx struct {
	l    Loading
	tap  int
	d    int
	src  func() int // the next octet, or -1 for none now (then a flag)
	code *rs.Code
	ctx  CombTx
	ptx  ParamTx
	scr  uint32
	line []byte // the octets of the block, interleaved
	pos  int    // its next bit
	sent int
}

// Init sets the transmitter for the loading l that the peer asked for,
// at fs; tap is the scrambler (dsp.ScrGPC calling, dsp.ScrGPA
// answering); src gives the next octet, or -1 for none now (an HDLC
// flag is sent). It returns an error for no loading, or one that the
// code or the signal set cannot take.
func (x *DataTx) Init(l *Loading, fs, tap int, src func() int) error {
	if l.Kind == KindNone {
		return ErrComb
	}
	code, err := rs.New(RSN, l.K())
	if err != nil {
		return err
	}
	*x = DataTx{l: *l, tap: tap, d: depth(l), src: src, code: code}
	if l.Kind == KindComb {
		if err := x.ctx.Init(l.Code, fs, l.Sym22, -12); err != nil {
			return err
		}
		x.ctx.SetLoad(&l.Load)
		return nil
	}
	return x.ptx.Init(fs, l.P10, -15)
}

// Loading returns the loading sent.
func (x *DataTx) Loading() *Loading { return &x.l }

// Sps returns the samples of a symbol.
func (x *DataTx) Sps() int {
	if x.l.Kind == KindComb {
		return x.ctx.Sps()
	}
	return x.ptx.Sps()
}

// Octets returns the information octets sent so far.
func (x *DataTx) Octets() int { return x.sent }

// grow appends n symbols to out and returns out and where they start.
func (x *DataTx) grow(out []float32, n int) ([]float32, int) {
	at := len(out)
	return append(out, make([]float32, n*x.Sps())...), at
}

// Start appends the start of phase 4 to out: the reference of the comb
// three times (the codec takes a symbol or two to follow a signal out
// of silence), or the preamble.
func (x *DataTx) Start(out []float32) []float32 {
	if x.l.Kind == KindComb {
		out, at := x.grow(out, 3)
		for i := range 3 {
			x.ctx.Reference(out[at+i*x.Sps():])
		}
		return out
	}
	out, at := x.grow(out, 8)
	x.ptx.Preamble(out[at:])
	return out
}

// block makes the next interleaver block: d codewords of k information
// octets, scrambled before the code (least significant bit first: a
// line error costs the decoder one octet, not the three that the
// descrambler would make of it), interleaved octet by octet.
func (x *DataTx) block() {
	k := x.code.K()
	x.line = make([]byte, RSN*x.d)
	cw := make([]byte, RSN)
	for c := range x.d {
		for j := range k {
			v := -1
			if x.src != nil {
				v = x.src()
			}
			o := 0x7e
			if v >= 0 {
				o = v
				x.sent++
			}
			sc := 0
			for b := range 8 {
				sc |= dsp.Scramble(&x.scr, x.tap, o>>b&1) << b
			}
			cw[j] = byte(sc)
		}
		x.code.Encode(cw[:k], cw)
		for j := range RSN {
			x.line[j*x.d+c] = cw[j]
		}
	}
	x.pos = 0
}

// bit returns the next coded bit, least significant first.
func (x *DataTx) bit() uint8 {
	if x.pos >= len(x.line)*8 {
		x.block()
	}
	b := x.line[x.pos/8] >> (x.pos % 8) & 1
	x.pos++
	return b
}

// Symbol appends one data symbol (the next coded bits) to out.
func (x *DataTx) Symbol(out []float32) []float32 {
	var bits [Tones * 5]uint8
	nb := x.l.Bits()
	for i := range nb {
		bits[i] = x.bit()
	}
	out, at := x.grow(out, 1)
	if x.l.Kind == KindComb {
		x.ctx.Data(bits[:nb], out[at:])
	} else {
		x.ptx.Data(bits[:nb], out[at:])
	}
	return out
}

// Control appends the control sequence (10.8) to out: 8 symbols of a
// half turn on each tone, or 16 of index 0 (the lowest lag).
func (x *DataTx) Control(out []float32) []float32 {
	if x.l.Kind == KindComb {
		var ph8, rr [Tones]uint8
		for k := range ph8 {
			ph8[k] = 4
		}
		out, at := x.grow(out, 8)
		for s := range 8 {
			x.ctx.Steps(ph8[:], rr[:], out[at+s*x.Sps():])
		}
		return out
	}
	out, at := x.grow(out, 16)
	for s := range 16 {
		x.ptx.Symbol(0, out[at+s*x.Sps():])
	}
	return out
}

// DataStats is what the receiver has measured of the data (for the
// renegotiation and retrain of 9.5).
type DataStats struct {
	Symbols   int
	Blocks    int
	Words     int // codewords
	Failed    int // those not decoded
	Corrected int // octets that the code corrected
	Erasures  int // octets marked
	// Sigma is the phase error of each tone, degrees rms (decision
	// directed, the last few seconds).
	Sigma [Tones]float32
	CBar  float32 // of the parametric mode
}

// held is the bits of a symbol held back, for the control sequence.
type held struct {
	bits []uint8
	rel  []float32
}

// DataRx is the receiver of the data mode.
type DataRx struct {
	l                                Loading
	tap, d                           int
	sink                             func(d []byte) // the information octets, a block at a time
	code                             *rs.Code
	crx                              CombRx
	prx                              ParamRx
	locked, confirmed, control, lost bool
	from, pos                        int
	onset                            bool
	lead                             int // the reference symbols taken
	held                             []held
	ctlRun                           int
	scr                              uint32 // the descrambler, on the decoded octets
	nbit                             int
	oct                              int
	orel                             float32
	blk                              []byte
	rel                              []float32 // the reliability of each octet
	early                            []byte    // decoded before the confirmation
	badSince                         int       // symbols since a codeword was decoded
	quiet                            int       // symbols in a row far under the level
	ref                              float64   // the level of the symbols
	lostAfter                        int       // symbols: 2 s, or 2.5 blocks
	sym                              int
	st                               DataStats
	se2                              [Tones]float64
}

// Init sets the receiver for the loading l that this DCE asked for, at
// fs; tap is the scrambler of the peer; sink takes the information
// octets. It returns an error for no loading, or one that the code or
// the signal set cannot take. The receiver starts at sample 0.
func (r *DataRx) Init(l *Loading, fs, tap int, sink func(d []byte)) error {
	if l.Kind == KindNone {
		return ErrComb
	}
	code, err := rs.New(RSN, l.K())
	if err != nil {
		return err
	}
	*r = DataRx{l: *l, tap: tap, d: depth(l), sink: sink, code: code}
	if l.Kind == KindComb {
		if err := r.crx.Init(l.Code, fs, l.Sym22); err != nil {
			return err
		}
		r.crx.SetLoad(&l.Load)
	} else if err := r.prx.Init(fs, l.P10); err != nil {
		return err
	}
	r.Start(0)
	return nil
}

// Loading returns the loading received.
func (r *DataRx) Loading() *Loading { return &r.l }

// Locked tells that the start of phase 4 was found.
func (r *DataRx) Locked() bool { return r.locked }

// Confirmed tells that the first block decoded: the signal is the data
// of the peer.
func (r *DataRx) Confirmed() bool { return r.confirmed }

// Control tells that the control sequence came (once confirmed): no
// more data, the block under way is dropped.
func (r *DataRx) Control() bool { return r.control }

// Lost tells that no codeword decoded for 2 s, or the timing was lost:
// a retrain.
func (r *DataRx) Lost() bool { return r.lost }

// Stats returns what has been measured of the data.
func (r *DataRx) Stats() *DataStats { return &r.st }

// Position returns the end of the last symbol taken.
func (r *DataRx) Position() int { return r.pos }

// Start looks for the start of phase 4 from the sample from (the
// samples pushed next are from there): all back to unlocked, the
// statistics too.
func (r *DataRx) Start(from int) {
	l, tap, d, sink, code, crx, prx := r.l, r.tap, r.d, r.sink, r.code, r.crx, r.prx
	*r = DataRx{l: l, tap: tap, d: d, sink: sink, code: code, crx: crx, prx: prx, from: from, pos: from, orel: 1}
	if l.Kind == KindComb {
		r.crx.Restart(from)
	} else {
		r.prx.Restart(from)
	}
	// 2 s without a codeword decoded, or two and a half blocks where a
	// block takes longer
	r.lostAfter = max(lrint(2000/l.SymMs()), int(2.5*RSN*8*float64(d)/float64(l.Bits()))+1)
}

// Received returns the index of the next sample pushed.
func (r *DataRx) Received() int {
	if r.l.Kind == KindComb {
		return r.crx.Received()
	}
	return r.prx.Received()
}

// Push takes samples from the line (16 bit scale) and the symbols that
// they complete.
func (r *DataRx) Push(x []float32) {
	if r.l.Kind == KindComb {
		r.crx.Push(x)
	} else {
		r.prx.Push(x)
	}
	r.run()
}

// lineBit takes a coded line bit into the octets: an octet is as
// reliable as its least reliable bit.
func (r *DataRx) lineBit(b uint8, rel float32) {
	r.oct |= int(b&1) << r.nbit
	r.orel = min(r.orel, rel)
	if r.nbit++; r.nbit == 8 {
		r.blk = append(r.blk, byte(r.oct))
		r.rel = append(r.rel, r.orel)
		r.oct, r.orel, r.nbit = 0, 1, 0
		if len(r.blk) == RSN*r.d {
			r.decodeBlock()
		}
	}
}

// decodeBlock decodes the interleaver block: each codeword with errors
// alone, then with more and more of its least reliable octets erased.
// The information octets go descrambled to the sink once the data is
// confirmed.
func (r *DataRx) decodeBlock() {
	k := r.code.K()
	nc := RSN - k
	var out []byte
	ok := 0
	cw, er := make([]byte, RSN), make([]byte, RSN)
	rl := make([]float32, RSN)
	ord := make([]int, RSN)
	for c := range r.d {
		for j := range RSN {
			cw[j], rl[j], ord[j] = r.blk[j*r.d+c], r.rel[j*r.d+c], j
		}
		// the errors alone, then the 2, 4, ... least reliable octets
		// erased (never all the check octets: a word with as many
		// erasures as checks always decodes, rightly or not)
		sort.SliceStable(ord, func(a, b int) bool { return rl[ord[a]] < rl[ord[b]] })
		n, ne := r.code.Decode(cw, nil), 0
		for e := 2; n < 0 && e <= nc-2; e += 2 {
			if rl[ord[e-1]] >= 0.5 {
				break // no octet so unsure
			}
			clear(er)
			for i := range e {
				er[ord[i]] = 1
			}
			n, ne = r.code.Decode(cw, er), e
		}
		r.st.Words++
		if n < 0 {
			r.st.Failed++
		} else {
			ok++
			r.st.Corrected += n
			r.st.Erasures += ne
		}
		for j := range k {
			o := 0
			for b := range 8 {
				o |= dsp.Descramble(&r.scr, r.tap, int(cw[j]>>b&1)) << b
			}
			out = append(out, byte(o))
		}
	}
	r.st.Blocks++
	r.blk, r.rel = r.blk[:0], r.rel[:0]
	if ok > 0 {
		r.badSince = 0
	}
	// the signal is the data of the peer once a block decodes whole
	// (two in a row of the one codeword of the parametric mode)
	if !r.confirmed {
		if ok < r.d {
			r.early = r.early[:0]
			return
		}
		r.early = append(r.early, out...)
		need := k * r.d
		if r.d == 1 {
			need *= 2
		}
		if len(r.early) < need {
			return
		}
		r.confirmed = true
		out, r.early = r.early, nil
	}
	if r.sink != nil {
		r.sink(out)
	}
}

// symbol takes the bits of a symbol, held back so that those of the
// control sequence are not taken for data.
func (r *DataRx) symbol(bits []uint8, rel []float32) {
	r.held = append(r.held, held{append([]uint8(nil), bits...), append([]float32(nil), rel...)})
	hold := 9
	if r.l.Kind == KindComb {
		hold = 3
	}
	for len(r.held) > hold {
		f := r.held[0]
		for i := range f.bits {
			r.lineBit(f.bits[i], f.rel[i])
		}
		r.held = r.held[1:]
	}
}

// level takes the level of a symbol: the signal is lost when it is 20
// dB under that of the data (silence decodes as the all-zero
// codeword), or when no codeword has decoded, for 2 s.
func (r *DataRx) level(v float64) {
	if r.ref == 0 {
		r.ref = v
	} else if v > 0.3*r.ref {
		r.ref = 0.98*r.ref + 0.02*v
	}
	if v < 0.1*r.ref {
		r.quiet++
	} else {
		r.quiet = 0
	}
	r.badSince++
	if r.confirmed && (r.quiet > r.lostAfter || r.badSince > r.lostAfter) {
		r.lost = true
	}
}

// run takes the symbols received so far: the start of phase 4, then
// the bits of each symbol to the octets, its errors and level measured,
// until the control sequence.
func (r *DataRx) run() {
	if r.control {
		return
	}
	if r.l.Kind == KindComb {
		r.runComb()
		return
	}
	if !r.locked {
		if !r.prx.Search() {
			return
		}
		r.locked = true
	}
	var s ParamSym
	for !r.control && r.prx.Next(&s) {
		r.sym++
		r.st.Symbols++
		r.pos = r.prx.NextStart()
		r.st.CBar = r.prx.CBar()
		// of the level of the data and a lag (silence decides as index
		// 0), in the data (the zero octets of an MP are runs of index 0)
		ctl := r.confirmed && s.Idx == 0 && s.C > 0.5 && float64(s.RMS) > 0.3*r.ref
		if ctl {
			r.ctlRun++
		} else {
			r.ctlRun = 0
		}
		if r.ctlRun >= 10 {
			r.control = true
			r.held = nil
			break
		}
		var b [4]uint8
		ParamBits(s.Idx, b[:])
		rel := min(1, max(0, s.Margin/0.1))
		r.symbol(b[:], []float32{rel, rel, rel, rel})
		r.level(float64(s.RMS))
	}
}

// runComb takes the symbols of a comb: the three references, then the
// data, until the control sequence.
func (r *DataRx) runComb() {
	var s CombSym
	if !r.locked {
		if !r.onset {
			o := r.crx.Onset(r.from, -35)
			if o < 0 || !r.crx.Acquire(o, o) {
				return
			}
			r.onset = true
		}
		// the three references: the last is the one
		for r.lead < 3 && r.crx.Next(&s, nil) {
			r.lead++
		}
		if r.lead < 3 {
			return
		}
		r.locked = true
		r.pos = r.crx.NextStart()
	}
	nk, nl := r.l.Tones, r.l.Loaded()
	for !r.control && r.crx.Next(&s, nil) {
		r.sym++
		r.st.Symbols++
		r.pos = r.crx.NextStart()
		match, lv := 0, 0.0
		for k := range nk {
			if r.l.Load.Phase[k] == 0 {
				continue
			}
			if s.Ph8[k] == 4 {
				match++
			}
			e := float64(s.Perr[k]) * 180 / math.Pi
			if r.sym < 20 {
				r.se2[k] = (r.se2[k]*float64(r.sym-1) + e*e) / float64(r.sym)
			} else {
				r.se2[k] = 0.98*r.se2[k] + 0.02*e*e
			}
			r.st.Sigma[k] = float32(math.Sqrt(r.se2[k]))
			lv += float64(s.Level[k])
		}
		// the control sequence: in the data, at its level (silence
		// decides as one phase step on each tone)
		need := nl
		if nl >= 8 {
			need = nl - 1
		}
		ctl := r.confirmed && lv > 0.3*r.ref && match >= need
		if ctl {
			r.ctlRun++
		} else {
			r.ctlRun = 0
		}
		if r.ctlRun >= 4 {
			r.control = true
			r.held = nil
			break
		}
		r.symbol(s.Bits[:s.NBits], s.Rel[:s.NBits])
		r.level(lv)
	}
}
