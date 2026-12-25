// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// This file has the probing of V.cvm (Annex B.1, B.2): L1, L2 and L3
// sent, received and measured, and the loading of clause 9.3 from what
// was measured. It is a port of dsp/vcvm_probe.cpp.

// The symbols of the parts of the probing.
const (
	L1Syms = 30
	L2Syms = 22
	L3P20  = 40
	L3P10  = 80
)

// Probe is the parts of the probing at a rate.
type Probe struct {
	Fs     int
	Combs  uint16 // L1: bit c the comb of code c
	L2, L3 bool
	Tap    int // the scrambler of the transmitter (dsp.ScrGPC, dsp.ScrGPA)
}

// L2Code returns the comb of L2: W200 at 16000 Hz, else N200.
func (p *Probe) L2Code() int {
	if p.Fs == 16000 {
		return 3
	}
	return 0
}

// ProbeCombs returns the combs that a DCE probes with at fs (those of
// its band), as allowed: bit c the comb of code c (N200 to N400 at 8000
// Hz, W200, W300 and W400 at 16000).
func ProbeCombs(fs, allowed int) uint16 {
	var c uint16
	switch fs {
	case 8000:
		if allowed&MNarrow != 0 {
			c = 0x7
		}
	case 16000:
		if allowed&MWide != 0 {
			c |= 0x18
		}
		if allowed&MWide400 != 0 {
			c |= 0x20
		}
	}
	return c
}

// knownSteps writes the known phase steps of a symbol: two bits a tone,
// from the lowest, from the scrambler fed with ones, Gray coded as
// DQPSK.
func knownSteps(scr *uint32, tap, tones int, ph8 []uint8) {
	for k := range tones {
		b1 := dsp.Scramble(scr, tap, 1)
		b0 := dsp.Scramble(scr, tap, 1)
		ph8[k] = uint8(2 * Ungray(b1<<1|b0))
	}
}

// knownLag writes the four bits of the known lag symbol to b and
// returns its index.
func knownLag(scr *uint32, tap int, b []uint8) int {
	v := 0
	for i := range 4 {
		b[i] = uint8(dsp.Scramble(scr, tap, 1))
		v = v<<1 | int(b[i])
	}
	return Ungray(v)
}

// combPart appends a comb part to out: its reference, then n - 1
// symbols of known steps.
func combPart(code, fs int, sym22 bool, n int, scr *uint32, tap int, out []float32) []float32 {
	var tx CombTx
	if tx.Init(code, fs, sym22, -12) != nil {
		return out
	}
	sps, tones := tx.Sps(), tx.Comb().Tones
	at := len(out)
	out = append(out, make([]float32, n*sps)...)
	tx.Reference(out[at:])
	var ph8, rs [Tones]uint8
	for s := 1; s < n; s++ {
		knownSteps(scr, tap, tones, ph8[:])
		tx.Steps(ph8[:], rs[:], out[at+s*sps:])
	}
	return out
}

// paramPart appends a parametric part to out: its preamble, then n
// symbols of known lags.
func paramPart(fs int, p10 bool, n int, scr *uint32, tap int, out []float32) []float32 {
	var tx ParamTx
	if tx.Init(fs, p10, -15) != nil {
		return out
	}
	t := tx.Sps()
	at := len(out)
	out = append(out, make([]float32, (8+n)*t)...)
	tx.Preamble(out[at:])
	var b [4]uint8
	for s := range n {
		knownLag(scr, tap, b[:])
		tx.Data(b[:], out[at+(8+s)*t:])
	}
	return out
}

// ProbeSend appends the probing to out: the combs of L1, L2, the P20
// and P10 of L3, the known steps from one scrambler throughout.
func ProbeSend(p *Probe, out []float32) []float32 {
	var scr uint32
	for c := range 9 {
		if p.Combs&(1<<c) != 0 {
			out = combPart(c, p.Fs, false, L1Syms, &scr, p.Tap, out)
		}
	}
	if p.L2 {
		out = combPart(p.L2Code(), p.Fs, true, L2Syms, &scr, p.Tap, out)
	}
	if p.L3 {
		out = paramPart(p.Fs, false, L3P20, &scr, p.Tap, out)
		out = paramPart(p.Fs, true, L3P10, &scr, p.Tap, out)
	}
	return out
}

// CombMeas is what the receiver measured of a comb (Annex B.2).
type CombMeas struct {
	OK      bool // received
	Code    int
	Sym22   bool
	Tones   int
	N       int            // the symbols measured
	Sigma   [Tones]float32 // the phase error, degrees rms about its mean
	LevelDB [Tones]float32 // the mean level, dB below that of the strongest tone
	SigmaA  [Tones]float32 // the change of the magnitude, dB rms
	Errs    [Tones]int     // DQPSK decisions in error
}

// ProbeMeas is what the receiver measured of the probing.
type ProbeMeas struct {
	NComb    int
	Comb     [3]CombMeas // of L1, in order
	L2       CombMeas
	L3       bool // L3 was received (its P20 part; N10 is 0 where P10's was not found)
	N20, E20 int  // the symbols of P20 measured, in error
	N10, E10 int
	CBar     float32 // the mean c of P20
}

// The states of ProbeRx.
const (
	prIdle = iota
	prOnset
	prComb
	prL3A
	prL3B
	prDone
	prFailed
)

// probePart is one comb part of the probing.
type probePart struct {
	code  int
	sym22 bool
	n     int // symbols, with the reference
	m     *CombMeas
}

// ProbeRx is the receiver of the probing.
type ProbeRx struct {
	p        Probe
	m        ProbeMeas
	parts    []probePart // the combs of L1, then L2
	st       int
	hist     []float32 // what came, from hbase
	hbase    int
	scan     int // the search of the onset
	first    int // the expected start of the part
	end      int
	deadline int
	scr      uint32 // the scrambler of the known sequence
	pend     bool   // the known steps or lag of the next symbol taken from it already
	ph8      [Tones]uint8
	want     int
	// the comb being received
	crx                      CombRx
	part                     int
	sym                      int // its symbols so far
	acquired, onset, resolve bool
	n                        int // the symbols measured
	se, see, sa, lv, err     [Tones]float64
	// L3
	prx  ParamRx
	csum float64
}

// Init sets the receiver for the parts that p says (the combs of L1,
// L2, L3), idle until Start.
func (r *ProbeRx) Init(p *Probe) error {
	if p.Fs != 8000 && p.Fs != 16000 {
		return ErrComb
	}
	*r = ProbeRx{p: *p}
	for c := range 9 {
		if p.Combs&(1<<c) != 0 && r.m.NComb < 3 {
			cm := &r.m.Comb[r.m.NComb]
			r.m.NComb++
			cm.Code = c
			r.parts = append(r.parts, probePart{c, false, L1Syms, cm})
		}
	}
	if p.L2 {
		r.m.L2.Code, r.m.L2.Sym22 = p.L2Code(), true
		r.parts = append(r.parts, probePart{p.L2Code(), true, L2Syms, &r.m.L2})
	}
	return nil
}

// Start looks for the onset of L1 from the sample from: L3 at once where
// there are no combs; 3 s for the onset.
func (r *ProbeRx) Start(from int) {
	r.hist = r.hist[:0]
	r.hbase, r.scan = from, from
	r.scr = 0
	r.part = 0
	switch {
	case len(r.parts) > 0:
		r.st = prOnset
	case r.p.L3:
		r.st = prL3A
	default:
		r.st = prDone
	}
	r.first, r.end = from, from
	r.deadline = from + 3*r.p.Fs
	if r.st == prL3A {
		r.beginParam(false)
	}
}

// Received returns the index of the next sample pushed.
func (r *ProbeRx) Received() int { return r.hbase + len(r.hist) }

// Done tells that the probing was received.
func (r *ProbeRx) Done() bool { return r.st == prDone }

// Failed tells that the probing was not found or was lost.
func (r *ProbeRx) Failed() bool { return r.st == prFailed }

// End returns the end of the probing (of its last symbol), once done.
func (r *ProbeRx) End() int { return r.end }

// Meas returns what has been measured.
func (r *ProbeRx) Meas() *ProbeMeas { return &r.m }

// Push takes samples from the line, the next being sample Received():
// the last 3 to 4 s kept, the parts taken as they come.
func (r *ProbeRx) Push(x []float32) {
	r.hist = append(r.hist, x...)
	if len(r.hist) > 4*r.p.Fs {
		cut := len(r.hist) - 3*r.p.Fs
		r.hist = append(r.hist[:0], r.hist[cut:]...)
		r.hbase += cut
	}
	r.run()
}

// pusher is a receiver that takes samples and tells what it has.
type pusher interface {
	Received() int
	Push(x []float32)
}

// feed gives a receiver the samples of h (from hbase) that it has not
// had yet.
func feed(p pusher, h []float32, hbase int) {
	a, e := max(p.Received(), hbase), hbase+len(h)
	if a < e {
		p.Push(h[a-hbase:])
	}
}

// beginComb starts the next comb part: its receiver from a symbol
// before its expected start, its sums cleared, 2 s to receive it.
func (r *ProbeRx) beginComb() {
	pt := &r.parts[r.part]
	r.crx.Init(pt.code, r.p.Fs, pt.sym22)
	sps := r.crx.Comb().Sps
	r.crx.Restart(max(r.hbase, r.first-2*sps))
	r.acquired, r.pend, r.resolve = false, false, false
	r.sym, r.n = 0, 0
	r.se, r.see, r.sa, r.lv, r.err = [Tones]float64{}, [Tones]float64{}, [Tones]float64{}, [Tones]float64{}, [Tones]float64{}
	pt.m.Tones = r.crx.Comb().Tones
	r.deadline = r.first + 2*r.p.Fs
	r.st = prComb
}

// beginParam starts the P20 (or P10) part of L3: locked where the last
// part ended, or P20's preamble looked for where no comb came before;
// 1.5 s to receive it.
func (r *ProbeRx) beginParam(p10 bool) {
	r.prx.Init(r.p.Fs, p10)
	var pp Param
	pp.Init(r.p.Fs, p10)
	r.prx.Restart(max(r.hbase, r.first-pp.Sps/2))
	// each part where the last ends, after its preamble: the timing of
	// the comb (and P20's for P10) is surer than the search of the
	// preambles, and the lags of P10's preamble (20 and 35 samples)
	// are the edges of the alphabet, which the lower codec modes code
	// worst. Without a comb before it, P20's preamble is looked for.
	if p10 || len(r.parts) > 0 {
		r.prx.LockAt(r.first + 8*pp.Sps)
	}
	r.sym = 0
	r.pend = false
	r.deadline = r.first + 3*r.p.Fs/2
	r.csum = 0
	r.st = prL3A
	if p10 {
		r.st = prL3B
	}
}

// finishComb puts the sums of a comb part into its measurements: for
// each tone the phase error, the change of the magnitude, the level,
// the DQPSK errors.
func (r *ProbeRx) finishComb(cm *CombMeas) {
	mx := 0.0
	for k := range cm.Tones {
		mx = max(mx, r.lv[k])
	}
	cm.N = r.n
	n := float64(max(r.n, 1))
	for k := range cm.Tones {
		mu := r.se[k] / n
		cm.Sigma[k] = float32(math.Sqrt(max(0, r.see[k]/n-mu*mu)))
		cm.SigmaA[k] = float32(math.Sqrt(r.sa[k] / n))
		cm.LevelDB[k] = float32(20 * math.Log10((r.lv[k]+1e-9)/(mx+1e-9)))
		cm.Errs[k] = int(r.err[k])
	}
	cm.OK = r.n > 0
}

// resolveStart finds the first symbol of the first comb, which the
// timing of the prefix finds only to a symbol, by the onset of the
// signal: through a codec that opens up slowly the onset comes as much
// as half a symbol late, so that a few samples either way are a symbol
// either way. The symbol before, the one acquired and the one after,
// each as the start: the one whose first steps are nearest the known
// ones. It returns false while the symbols are not all in.
func (r *ProbeRx) resolveStart() bool {
	const ns = 8
	sps, nk := r.crx.Comb().Sps, r.crx.Comb().Tones
	s0 := r.crx.NextStart()
	feed(&r.crx, r.hist, r.hbase)
	if r.crx.Received() < s0+(ns+3)*sps {
		return false
	}
	best, at := 1e300, s0
	for d := -1; d <= 1; d++ {
		c0 := s0 + d*sps
		if c0 < r.crx.Base() {
			continue
		}
		c := r.crx.Clone()
		c.StartAt(c0)
		scr := r.scr
		var ph8 [Tones]uint8
		var s CombSym
		if !c.Next(&s, nil) {
			continue
		}
		e := 0.0
		for i := 1; i <= ns; i++ {
			knownSteps(&scr, r.p.Tap, nk, ph8[:])
			if !c.Next(&s, ph8[:]) {
				break
			}
			// (the start of the codec aside)
			if i >= 2 {
				for k := range nk {
					e += math.Abs(float64(s.Perr[k]))
				}
			}
		}
		if e < best {
			best, at = e, c0
		}
	}
	if at != s0 {
		r.crx.StartAt(at)
	}
	return true
}

// run takes the probing received so far: the onset of L1, the symbols
// of each comb part against the known steps, the lags of L3 against the
// known ones; prFailed or prDone at the end.
func (r *ProbeRx) run() {
	for {
		switch r.st {
		case prIdle, prDone, prFailed:
			return
		case prOnset:
			// 5 ms of the signal at -35 dBFS: over the level that the
			// receiver of the message mode takes for quiet (-40),
			// which the tail of a codec after a message may keep
			w, step := r.p.Fs/200, r.p.Fs/1000
			thr := math.Pow(32767*math.Pow(10, -35/20.0), 2) * float64(w)
			e := r.Received()
			for ; r.scan+w <= e; r.scan += step {
				s := 0.0
				for t := range w {
					v := float64(r.hist[r.scan-r.hbase+t])
					s += v * v
				}
				if s >= thr {
					break
				}
			}
			if r.scan+w > e {
				if e > r.deadline {
					r.st = prFailed
				}
				return
			}
			r.first = r.scan
			r.onset = true
			r.beginComb()
		case prComb:
			if !r.runComb() {
				return
			}
		case prL3A, prL3B:
			if !r.runParam() {
				return
			}
		}
	}
}

// runComb takes the symbols of the comb part that comes. It returns
// false when it waits for samples.
func (r *ProbeRx) runComb() bool {
	pt := &r.parts[r.part]
	feed(&r.crx, r.hist, r.hbase)
	sps := r.crx.Comb().Sps
	if !r.acquired {
		from := r.first + sps/4
		if r.onset {
			from = r.first
		}
		if !r.crx.Acquire(from, r.first) {
			if r.Received() > r.deadline {
				r.st = prFailed
			}
			return false
		}
		r.acquired = true
		r.resolve = r.onset
		r.onset = false
	}
	if r.resolve {
		if !r.resolveStart() {
			if r.Received() > r.deadline {
				r.st = prFailed
			}
			return false
		}
		r.resolve = false
	}
	nk := r.crx.Comb().Tones
	var s CombSym
	for {
		if r.sym > 0 && !r.pend {
			knownSteps(&r.scr, r.p.Tap, nk, r.ph8[:])
			r.pend = true
		}
		var known []uint8
		if r.sym > 0 {
			known = r.ph8[:]
		}
		if !r.crx.Next(&s, known) {
			return false
		}
		r.pend = false
		// the first two after the reference aside: the start of the
		// codec, the end of the last comb
		if r.sym >= 3 {
			for k := range nk {
				e := float64(s.Perr[k]) * 180 / math.Pi
				r.se[k] += e
				r.see[k] += e * e
				r.sa[k] += float64(s.RatioDB[k]) * float64(s.RatioDB[k])
				r.lv[k] += float64(s.Level[k])
				if math.Abs(float64(s.Perr[k])) > math.Pi/4 {
					r.err[k]++
				}
			}
			r.n++
		}
		if r.sym++; r.sym == pt.n {
			break
		}
	}
	r.finishComb(pt.m)
	r.first = r.crx.NextStart()
	r.end = r.first
	switch r.part++; {
	case r.part < len(r.parts):
		r.beginComb()
	case r.p.L3:
		r.beginParam(false)
	default:
		r.st = prDone
	}
	return true
}

// runParam takes the symbols of the part of L3 that comes. It returns
// false when it waits for samples.
func (r *ProbeRx) runParam() bool {
	p10 := r.st == prL3B
	feed(&r.prx, r.hist, r.hbase)
	if !r.prx.Locked() && !r.prx.Search() {
		if r.Received() > r.deadline {
			// not found: P20's part (if it came) stands, the end where
			// the part's would be
			var p20, p10p Param
			p20.Init(r.p.Fs, false)
			p10p.Init(r.p.Fs, true)
			r.end = r.first + (8+L3P10)*p10p.Sps
			if !p10 {
				r.end += (8 + L3P20) * p20.Sps
			}
			r.st = prDone
		}
		return false
	}
	n := L3P20
	if p10 {
		n = L3P10
	}
	var s ParamSym
	for r.sym < n {
		var b [4]uint8
		if !r.pend {
			r.want = knownLag(&r.scr, r.p.Tap, b[:])
			r.pend = true
		}
		if !r.prx.Next(&s) {
			return false
		}
		r.pend = false
		if p10 {
			r.m.N10++
			if s.Idx != r.want {
				r.m.E10++
			}
		} else {
			r.m.N20++
			if s.Idx != r.want {
				r.m.E20++
			}
			r.csum += float64(s.C)
		}
		r.sym++
	}
	r.first = r.prx.NextStart()
	r.end = r.first
	if !p10 {
		r.m.CBar = float32(r.csum / float64(n))
		r.m.L3 = true
		r.beginParam(true)
	} else {
		r.st = prDone
	}
	return true
}

// loadComb returns the loading of the tones of a comb and its bits a
// second; the tones whose phase error says no have none.
func loadComb(cm *CombMeas, allowed int, l *Load) float64 {
	*l = Load{}
	bits := 0
	for k := range cm.Tones {
		if cm.LevelDB[k] < -20 {
			continue // a) out of the band
		}
		s := cm.Sigma[k]
		pb := 0
		switch {
		case s <= 9 && allowed&M8DPSK != 0:
			pb = 3
		case s <= 20:
			pb = 2
		}
		if pb == 0 {
			continue
		}
		rb := 0
		if allowed&MRings != 0 {
			switch {
			case cm.SigmaA[k] <= 0.4:
				rb = 2
			case cm.SigmaA[k] <= 0.8:
				rb = 1
			}
		}
		l.Phase[k], l.Ring[k] = uint8(pb), uint8(rb)
		bits += pb + rb
	}
	ms := 20.0
	if cm.Sym22 {
		ms = 22.5
	}
	return float64(bits) * 1000 / ms
}

// combRate returns the code rate (d) from the tone symbol error ratio,
// measured (on DQPSK) or, where higher, what the phase error gives on
// the order loaded.
func combRate(cm *CombMeas, l *Load) int {
	p, n := 0.0, 0
	for k := range cm.Tones {
		if l.Phase[k] == 0 {
			continue
		}
		m := 8.0
		if l.Phase[k] == 2 {
			m = 4
		}
		sr := float64(max(cm.Sigma[k], 0.1)) * math.Pi / 180
		pred := math.Erfc(math.Pi / m / (sr * math.Sqrt2))
		meas := 0.0
		if cm.N > 0 && l.Phase[k] == 2 {
			meas = float64(cm.Errs[k]) / float64(cm.N)
		}
		p += max(pred, meas)
		n++
	}
	if n > 0 {
		p /= float64(n)
	} else {
		p = 1
	}
	switch {
	case p < 1e-3:
		return 2
	case p < 1e-2:
		return 1
	}
	return 0
}

// combAllowed tells that the comb code (sym22: its 22.5 ms symbol) is
// in the modes allowed.
func combAllowed(code int, sym22 bool, allowed int) bool {
	switch {
	case sym22 && allowed&MSym22 == 0:
		return false
	case code < 3:
		return allowed&MNarrow != 0
	case code < 5:
		return allowed&MWide != 0
	case code == 5:
		return allowed&MWide400 != 0
	}
	return false
}

// Choose returns the loading of clause 9.3 from the measurements, of
// the modes allowed (Allowed): the comb that carries the most (the
// orders and rings of its tones, its code rate) where it loads four
// tones and carries more than the parametric mode; else that mode, or
// none.
func Choose(m *ProbeMeas, allowed int) Loading {
	var best Loading
	bbps := -1.0
	cand := make([]*CombMeas, 0, 4)
	for i := range m.NComb {
		cand = append(cand, &m.Comb[i])
	}
	cand = append(cand, &m.L2)
	for _, cm := range cand {
		if !cm.OK || !combAllowed(cm.Code, cm.Sym22, allowed) {
			continue
		}
		var l Load
		if bps := loadComb(cm, allowed, &l); bps > bbps {
			bbps = bps
			best = Loading{Kind: KindComb, Code: cm.Code, Sym22: cm.Sym22, Tones: cm.Tones, Load: l,
				Rate: combRate(cm, &l)}
		}
	}
	// e) the comb where it loads four tones, unless the parametric mode
	// carries as much after the code
	var p Loading
	if allowed&MParam != 0 && m.L3 {
		// P10 where none of its 80 erred; else P20 where at most one
		// of its 40 did (one in 40 is the measurement's, not always
		// the codec mode's); the code rate from the errors
		switch {
		case m.N10 > 0 && m.E10 == 0:
			p = Loading{Kind: KindParam, P10: true, Rate: 2}
		case m.N20 > 0 && m.E20 <= 1:
			p = Loading{Kind: KindParam, Rate: 2}
			if m.E20 > 0 {
				p.Rate = 0
			}
		}
	}
	if best.Kind == KindComb && best.Loaded() >= 4 && (p.Kind != KindParam || best.CodedBps() > p.CodedBps()) {
		return best
	}
	return p
}
