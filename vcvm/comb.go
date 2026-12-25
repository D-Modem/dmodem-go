// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package vcvm is the signal set of V.cvm, data over mobile speech
// paths (clause 10 of the V.cvm draft), as dsp/vcvm.cpp of the C++
// modem.
//
// The comb: tones k * spacing (Table 10-2's N200 ... S400) at the
// signal interface's 8000, 16000 or 32000 Hz. Each symbol is a useful
// part of whole cycles of the spacing after a cyclic prefix of its end.
// Each loaded tone has a differential phase (DQPSK or 8-DPSK, Gray
// coded) and, with the amplitude loading of 10.11, a ring step of 2
// rings 6 dB apart or 4 rings 3 dB apart. The receiver takes the symbol
// timing from the cyclic prefix, follows the clock difference from the
// slope of the phase errors across the tones, and decides each tone
// from two consecutive symbols: no reference and no equalizer.
//
// The parametric mode (10.6): a pulse train whose period, one of 16
// lags, is the symbol (P20: 20 ms, lags 40 to 70 samples at 8000 Hz;
// P10: 10 ms, 20 to 35). An ACELP codec keeps it as the lag of its
// long-term predictor. The receiver takes the timing from the preamble
// (8 symbols that alternate the lowest and the highest lag) and decides
// each symbol by normalized autocorrelation. c-bar, its mean over 2 s,
// is the measure of clause 9.5 for the retrains.
package vcvm

import (
	"errors"
	"math"
	"math/cmplx"
)

// Tones is the most tones that a comb has (S200).
const Tones = 68

// ErrComb tells that a code, a rate or a symbol do not go together.
var ErrComb = errors.New("vcvm: no such comb at this rate")

// combs is Table 10-2: the spacing, the multiples of the tones, the
// useful part and the prefix in ms (the 20 ms symbol).
var combs = [9]struct {
	spacing, kmin, kmax int
	tu, tg              float64
}{
	{200, 2, 17, 15, 5}, {300, 1, 11, 10, 10}, {400, 1, 8, 15, 5},
	{200, 2, 34, 15, 5}, {300, 1, 23, 10, 10}, {400, 1, 17, 15, 5},
	{200, 2, 69, 15, 5}, {300, 1, 46, 10, 10}, {400, 1, 35, 15, 5},
}

// Comb is a comb of Table 10-2 at the rate of a signal interface.
type Comb struct {
	Code       int  // 0 N200 ... 8 S400
	Fs         int  // the rate of the interface: 8000, 16000, 32000
	Spacing    int  // Hz
	Kmin, Kmax int  // the multiples of the spacing of the tones
	Tones      int  // Kmax - Kmin + 1
	Sym22      bool // the 22.5 ms symbol (the 200 Hz combs)
	Tu, Tg     int  // the useful part and the prefix, samples
	Sps        int  // a symbol, samples
}

// Init sets the comb.
//
//   - code: 0 to 8, in the band of the rate (N at 8000, W at 16000, S
//     at 32000 Hz).
//   - fs: the rate in Hz.
//   - sym22: the 22.5 ms symbol (codes 0, 3 and 6).
func (c *Comb) Init(code, fs int, sym22 bool) error {
	bandFs := [3]int{8000, 16000, 32000}
	if code < 0 || code > 8 || fs != bandFs[code/3] || (sym22 && code%3 != 0) {
		return ErrComb
	}
	e := combs[code]
	*c = Comb{Code: code, Fs: fs, Spacing: e.spacing, Kmin: e.kmin, Kmax: e.kmax,
		Tones: e.kmax - e.kmin + 1, Sym22: sym22}
	// the 22.5 ms symbol (a 200 Hz comb): four cycles of 200 Hz and
	// 2.5 ms
	tuMs, tgMs := e.tu, e.tg
	if sym22 {
		tuMs, tgMs = 20, 2.5
	}
	c.Tu = int(math.RoundToEven(float64(fs) * tuMs / 1000))
	c.Tg = int(math.RoundToEven(float64(fs) * tgMs / 1000))
	c.Sps = c.Tu + c.Tg
	return nil
}

// Freq returns the frequency of tone i in Hz.
func (c *Comb) Freq(i int) float64 { return float64(c.Kmin+i) * float64(c.Spacing) }

// Ms returns the symbol period in ms.
func (c *Comb) Ms() float64 { return 1000 * float64(c.Sps) / float64(c.Fs) }

// Load is a loading: for each tone (the lowest first) the phase bits
// (0 not loaded, 2 DQPSK, 3 8-DPSK) and the ring bits (0 none, 1 two
// rings, 2 four).
type Load struct {
	Phase [Tones]uint8
	Ring  [Tones]uint8
}

// All loads every tone of n at the phase bits pb, with no rings.
//
//   - n: the tones.
//   - pb: the phase bits.
func (l *Load) All(n, pb int) {
	*l = Load{}
	for i := 0; i < n && i < Tones; i++ {
		l.Phase[i] = uint8(pb)
	}
}

// Loaded returns the number of loaded tones of the n tones.
func (l *Load) Loaded(n int) int {
	c := 0
	for i := 0; i < n && i < Tones; i++ {
		if l.Phase[i] != 0 {
			c++
		}
	}
	return c
}

// Bits returns the bits that a symbol of the n tones carries: the phase
// and ring bits of the loaded tones.
func (l *Load) Bits(n int) int {
	b := 0
	for i := 0; i < n && i < Tones; i++ {
		if l.Phase[i] != 0 {
			b += int(l.Phase[i]) + int(l.Ring[i])
		}
	}
	return b
}

// Gray returns the Gray code of i.
func Gray(i int) int { return i ^ i>>1 }

// Ungray returns the i whose Gray code is g.
func Ungray(g int) int {
	i := 0
	for ; g != 0; g >>= 1 {
		i ^= g
	}
	return i
}

// toneTables returns the cosine and the sine of each tone over the
// useful part, [tone*Tu+t].
func toneTables(c *Comb) (co, si []float32) {
	co = make([]float32, c.Tones*c.Tu)
	si = make([]float32, c.Tones*c.Tu)
	for k := range c.Tones {
		w := 2 * math.Pi * c.Freq(k) / float64(c.Fs)
		for t := range c.Tu {
			co[k*c.Tu+t] = float32(math.Cos(w * float64(t)))
			si[k*c.Tu+t] = float32(math.Sin(w * float64(t)))
		}
	}
	return co, si
}

// ringDB returns the step of the rings in dB for the ring bits rb.
func ringDB(rb int) float64 {
	if rb == 1 {
		return 6
	}
	return 3
}

// rings returns the number of rings for the ring bits rb.
func rings(rb int) int {
	if rb == 1 {
		return 2
	}
	return 4
}

// ringGain is g_R of 10.11: the mean power of the rings that of a tone
// without rings.
func ringGain(rb int) float64 {
	if rb == 0 {
		return 1
	}
	r := rings(rb)
	s := 0.0
	for i := range r {
		s += math.Pow(10, float64(i)*ringDB(rb)/10)
	}
	return 1 / math.Sqrt(s/float64(r))
}

// take returns the next n bits of b as a number (the first the most
// significant) and moves b on.
func take(b *[]uint8, n int) int {
	v := 0
	for range n {
		v = v<<1 | int((*b)[0]&1)
		*b = (*b)[1:]
	}
	return v
}

// CombTx is the transmitter of the comb: one symbol at a time, Sps()
// samples (16 bit scale).
type CombTx struct {
	c       Comb
	load    Load
	rms     float64        // the level
	amp     [Tones]float64 // the amplitude of the tone now
	ph      [Tones]float64 // its phase now
	ring    [Tones]int
	cos     []float32 // [tone][t] over the useful part
	sin     []float32
	scratch []float32
}

// Init sets the comb at fs, every tone DQPSK at dbfs, the tones from
// Schroeder's phases.
//
//   - code, fs, sym22: the comb (Comb.Init).
//   - dbfs: the level over the loaded tones (dBFS rms, -12 in 10.11).
func (x *CombTx) Init(code, fs int, sym22 bool, dbfs float64) error {
	if err := x.c.Init(code, fs, sym22); err != nil {
		return err
	}
	x.rms = 32767 * math.Pow(10, dbfs/20)
	x.cos, x.sin = toneTables(&x.c)
	x.scratch = make([]float32, x.c.Tu)
	// the tones start at Schroeder's phases, for a low peak factor
	for k := range x.c.Tones {
		x.ph[k] = math.Pi * float64(k*k) / float64(x.c.Tones)
	}
	var l Load
	l.All(x.c.Tones, 2)
	x.SetLoad(&l)
	return nil
}

// SetLoad sets the loading l: the loaded tones share the level, the
// rings at 0.
func (x *CombTx) SetLoad(l *Load) {
	x.load = *l
	n := x.load.Loaded(x.c.Tones)
	a := 0.0
	if n > 0 {
		a = x.rms * math.Sqrt(2/float64(n))
	}
	for k := range x.c.Tones {
		x.ring[k] = 0
		x.amp[k] = 0
		if x.load.Phase[k] != 0 {
			x.amp[k] = a * ringGain(int(x.load.Ring[k]))
		}
	}
}

// Comb returns the comb.
func (x *CombTx) Comb() *Comb { return &x.c }

// Sps returns the samples of a symbol.
func (x *CombTx) Sps() int { return x.c.Sps }

// Bits returns the bits that a data symbol takes.
func (x *CombTx) Bits() int { return x.load.Bits(x.c.Tones) }

// emit writes the symbol as the tones are now: the prefix (the end of
// the useful part), then the useful part.
func (x *CombTx) emit(out []float32) {
	tu, tg := x.c.Tu, x.c.Tg
	u := x.scratch
	clear(u)
	for k := range x.c.Tones {
		if x.amp[k] == 0 {
			continue
		}
		a := x.amp[k]
		if rb := int(x.load.Ring[k]); rb != 0 {
			a *= math.Pow(10, float64(x.ring[k])*ringDB(rb)/20)
		}
		ca, sa := float32(a*math.Cos(x.ph[k])), float32(a*math.Sin(x.ph[k]))
		co, si := x.cos[k*tu:(k+1)*tu], x.sin[k*tu:(k+1)*tu]
		for t := range tu {
			u[t] += ca*co[t] - sa*si[t]
		}
	}
	copy(out, u[tu-tg:])
	copy(out[tg:], u)
}

// Reference writes the phase reference: the tones as they are, the
// rings at 0.
func (x *CombTx) Reference(out []float32) {
	for k := range x.c.Tones {
		x.ring[k] = 0
	}
	x.emit(out)
}

// Steps writes a symbol after the phase and ring steps of each loaded
// tone (the known steps of the probing, the half turns of the control
// sequence).
//
//   - ph8: the phase step of each tone in eighths of a turn.
//   - rs: the ring step of each tone, nil for none.
//   - out: the symbol, Sps() samples.
func (x *CombTx) Steps(ph8, rs []uint8, out []float32) {
	for k := range x.c.Tones {
		if x.load.Phase[k] == 0 {
			continue
		}
		x.ph[k] = math.Mod(x.ph[k]+float64(ph8[k])*math.Pi/4, 2*math.Pi)
		if rb := int(x.load.Ring[k]); rb != 0 && rs != nil {
			x.ring[k] = (x.ring[k] + int(rs[k])) % rings(rb)
		}
	}
	x.emit(out)
}

// Data writes a data symbol from Bits() bits (0 or 1, the first the
// first phase bit of the lowest tone), Gray decoded into the phase and
// ring steps of each loaded tone.
func (x *CombTx) Data(bits []uint8, out []float32) {
	var ph8, rs [Tones]uint8
	b := bits
	for k := range x.c.Tones {
		pb := int(x.load.Phase[k])
		if pb == 0 {
			continue
		}
		q := Ungray(take(&b, pb))
		if pb == 2 {
			q *= 2
		}
		ph8[k] = uint8(q)
		if rb := int(x.load.Ring[k]); rb != 0 {
			rs[k] = uint8(Ungray(take(&b, rb)))
		}
	}
	x.Steps(ph8[:], rs[:], out)
}

// CombSym is one received symbol of the comb.
type CombSym struct {
	Start   int                // the first sample of its prefix
	NBits   int                // the bits decided
	Bits    [Tones * 5]uint8   // the decisions, as CombTx.Data takes them
	Rel     [Tones * 5]float32 // the reliability of each bit, 0 to 1
	Dphi    [Tones]float32     // the phase step in radians, without the rotation of the clock
	RatioDB [Tones]float32     // the step of the magnitude in dB
	Level   [Tones]float32     // |r|, 16 bit scale
	Ph8     [Tones]uint8       // the decided phase step in eighths
	Rs      [Tones]uint8       // the decided ring step
	Perr    [Tones]float32     // the phase error of the decision
	Tau     float32            // the timing, samples past the window
	Drift   float32            // samples a symbol
}

// CombRx is the receiver of the comb: samples in (Push), symbols out
// (Next).
type CombRx struct {
	c        Comb
	load     Load
	buf      []float32
	base     int // the absolute index of buf[0]
	locked   bool
	havePrev bool
	next     int     // the prefix of the next symbol
	tau      float64 // the timing, samples
	drift    float64
	rot      float64 // the common rotation a symbol
	prev     [Tones]complex128
	cos, sin []float32
}

// Init sets the comb at fs, every tone DQPSK, nothing received,
// unlocked.
//
//   - code, fs, sym22: the comb (Comb.Init).
func (r *CombRx) Init(code, fs int, sym22 bool) error {
	if err := r.c.Init(code, fs, sym22); err != nil {
		return err
	}
	r.cos, r.sin = toneTables(&r.c)
	var l Load
	l.All(r.c.Tones, 2)
	r.SetLoad(&l)
	r.Restart(0)
	return nil
}

// Restart drops what came: the next sample pushed is sample base, and
// the receiver is unlocked.
func (r *CombRx) Restart(base int) {
	r.buf = r.buf[:0]
	r.base = base
	r.locked, r.havePrev = false, false
}

// SetLoad sets the loading that the decisions follow.
func (r *CombRx) SetLoad(l *Load) { r.load = *l }

// Comb returns the comb.
func (r *CombRx) Comb() *Comb { return &r.c }

// Push takes samples from the line (16 bit scale).
func (r *CombRx) Push(x []float32) {
	r.buf = append(r.buf, x...)
	r.trim()
}

// Received returns the index of the next sample pushed.
func (r *CombRx) Received() int { return r.base + len(r.buf) }

// Base returns the oldest sample kept.
func (r *CombRx) Base() int { return r.base }

// NextStart returns the prefix of the next symbol (once locked).
func (r *CombRx) NextStart() int { return r.next }

// Locked tells that the symbol timing is acquired.
func (r *CombRx) Locked() bool { return r.locked }

// at returns the received sample i (absolute), 0 if it is not in the
// buffer.
func (r *CombRx) at(i int) float32 {
	i -= r.base
	if i >= 0 && i < len(r.buf) {
		return r.buf[i]
	}
	return 0
}

// trim drops what is older than two symbols before the next (before
// the lock: 12 s of it, for Acquire), once that is over 4 s.
func (r *CombRx) trim() {
	keep := r.Received() - 12*r.c.Fs
	if r.locked {
		keep = r.next - 2*r.c.Sps
	}
	if keep-r.base > 4*r.c.Fs {
		n := keep - r.base
		r.buf = append(r.buf[:0], r.buf[n:]...)
		r.base = keep
	}
}

// tone returns the useful part from the sample u against tone k.
func (r *CombRx) tone(u, k int) complex128 {
	tu := r.c.Tu
	co, si := r.cos[k*tu:(k+1)*tu], r.sin[k*tu:(k+1)*tu]
	var re, im float64
	if i := u - r.base; i >= 0 && i+tu <= len(r.buf) {
		y := r.buf[i : i+tu]
		for t := range tu {
			re += float64(y[t]) * float64(co[t])
			im -= float64(y[t]) * float64(si[t])
		}
	} else {
		for t := range tu {
			v := float64(r.at(u + t))
			re += v * float64(co[t])
			im -= v * float64(si[t])
		}
	}
	return complex(re, im)
}

// Onset returns the onset of the signal: the first sample from `from`
// (in 1 ms steps) at which 5 ms of it reach dbfs (rms); -1 if none yet.
func (r *CombRx) Onset(from int, dbfs float64) int {
	w, step := r.c.Fs/200, r.c.Fs/1000
	thr := math.Pow(32767*math.Pow(10, dbfs/20), 2) * float64(w)
	from = max(from, r.base)
	for a := from; a+w <= r.Received(); a += step {
		e := 0.0
		for t := range w {
			v := float64(r.at(a + t))
			e += v * v
		}
		if e >= thr {
			return a
		}
	}
	return -1
}

// Acquire takes the symbol timing from the cyclic prefix over 8
// symbols from the sample `from` on: the correlation of the prefix with
// the end of the useful part at each phase of the symbol, the best the
// start of the prefix. It returns false if the samples are not in yet.
//
//   - from: the first sample to look at.
//   - first: the onset of the signal: the first symbol is the one whose
//     prefix starts nearest it; -1 for the first after from.
func (r *CombRx) Acquire(from, first int) bool {
	const nSym = 8
	sps, tu, tg := r.c.Sps, r.c.Tu, r.c.Tg
	if from < r.base || r.Received() < from+(nSym+1)*sps+tu {
		return false
	}
	best, bt := -1e300, 0
	for th := range sps {
		var m, e1, e2 float64
		for s := range nSym {
			a := from + th + s*sps
			for t := range tg {
				x, y := float64(r.at(a+t)), float64(r.at(a+t+tu))
				m += x * y
				e1 += x * x
				e2 += y * y
			}
		}
		m /= math.Sqrt(e1*e2) + 1e-9
		if m > best {
			best, bt = m, th
		}
	}
	s0 := from + bt
	if first >= 0 {
		for s0+sps/2 < first {
			s0 += sps
		}
		for s0-sps/2 > first && s0-sps >= r.base {
			s0 -= sps
		}
	}
	r.StartAt(s0)
	return true
}

// StartAt sets the symbol timing as given: the next symbol (the
// reference) at the sample s0.
func (r *CombRx) StartAt(s0 int) {
	r.next = s0
	r.locked = true
	r.havePrev = false
	r.tau, r.drift, r.rot = 0, 0, 0
}

// wrap returns the angle a (radians) wrapped into [-pi, pi).
func wrap(a float64) float64 {
	a = math.Mod(a+math.Pi, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a - math.Pi
}

// lrint rounds x to the nearest integer, halves to even, as lrint().
func lrint(x float64) int { return int(math.RoundToEven(x)) }

// Next decides the next symbol: the phase and magnitude step of each
// tone against the last, decided (or known); the timing, the drift and
// the common rotation follow from the phase errors. The first symbol
// after Acquire is the reference, which gives only its levels. It
// returns false when the symbol is not in yet.
//
//   - s: the symbol.
//   - known: the transmitted phase steps in eighths (the probing),
//     which the timing then follows in place of the decisions; nil for
//     none.
func (r *CombRx) Next(s *CombSym, known []uint8) bool {
	nk := r.c.Tones
	if !r.locked || r.Received() < r.next+r.c.Sps+2 {
		return false
	}
	// the useful part, an eighth of the prefix early: the timing may
	// be half a sample off either way, and the next symbol must not
	// leak in (the shift is in the cyclic part: a constant phase a
	// tone, which the differences take off)
	u := r.next + r.c.Tg - r.c.Tg/8
	tp := r.tau + r.drift // the timing of this symbol
	var rr [Tones]complex128
	var lv, w [Tones]float64
	maxl := 0.0
	for k := range nk {
		w[k] = 2 * math.Pi * r.c.Freq(k) / float64(r.c.Fs)
		rr[k] = r.tone(u, k) * cmplx.Rect(1, w[k]*tp) * complex(2/float64(r.c.Tu), 0)
		lv[k] = cmplx.Abs(rr[k])
		maxl = max(maxl, lv[k])
	}
	*s = CombSym{Start: r.next}
	for k := range nk {
		s.Level[k] = float32(lv[k])
	}
	if !r.havePrev {
		// the reference: its tones are those of the next symbol
		r.havePrev = true
		r.prev = rr
		r.tau = tp
		r.next += r.c.Sps
		r.trim()
		return true
	}
	var sw, swx, swxx, swy, swxy float64
	nb := 0
	for k := range nk {
		z := rr[k] * cmplx.Conj(r.prev[k])
		d := wrap(cmplx.Phase(z) - r.rot)
		pb, rb := int(r.load.Phase[k]), int(r.load.Ring[k])
		var q8 int
		switch {
		case known != nil:
			q8 = int(known[k] & 7)
		case pb == 2:
			q8 = 2 * ((lrint(d/(math.Pi/2))%4 + 4) % 4)
		default:
			q8 = (lrint(d/(math.Pi/4))%8 + 8) % 8
		}
		e := wrap(d - float64(q8)*math.Pi/4)
		rdb := 20 * math.Log10((lv[k]+1e-9)/(cmplx.Abs(r.prev[k])+1e-9))
		s.Dphi[k] = float32(d)
		s.RatioDB[k] = float32(rdb)
		s.Ph8[k] = uint8(q8)
		s.Perr[k] = float32(e)
		if pb != 0 {
			m, q := 8, q8
			if pb == 2 {
				m, q = 4, q8/2
			}
			g := Gray(q)
			rel := float32(max(0, 1-math.Abs(e)/(math.Pi/float64(m))))
			for i := pb - 1; i >= 0; i-- {
				s.Bits[nb] = uint8(g >> i & 1)
				s.Rel[nb] = rel
				nb++
			}
			if rb != 0 {
				nr := rings(rb)
				st := ringDB(rb)
				dd := lrint(rdb / st)
				re := math.Abs(rdb-float64(dd)*st) / (st / 2)
				dd = (dd%nr + nr) % nr
				s.Rs[k] = uint8(dd)
				gg := Gray(dd)
				for i := rb - 1; i >= 0; i-- {
					s.Bits[nb] = uint8(gg >> i & 1)
					s.Rel[nb] = float32(max(0, 1-re))
					nb++
				}
			}
		}
		// the fit of the timing: the tones decided surely (or known),
		// strong enough to count
		var use bool
		if known != nil {
			use = lv[k] > 0.1*maxl
		} else {
			m := 8.0
			if pb == 2 {
				m = 4
			}
			use = pb != 0 && math.Abs(e) < 0.6*math.Pi/m
		}
		if use {
			wt := lv[k]
			sw += wt
			swx += wt * w[k]
			swxx += wt * w[k] * w[k]
			swy += wt * e
			swxy += wt * w[k] * e
		}
	}
	s.NBits = nb
	// e = a + b w: b the change of the timing (the window late by -b
	// samples), a a rotation common to the tones
	det := sw*swxx - swx*swx
	var a, b float64
	if sw > 0 && det > 1e-12*sw*sw {
		b = (sw*swxy - swx*swy) / det
		a = (swy - b*swx) / sw
	} else if sw > 0 {
		a = swy / sw
	}
	eps := -b // the window early by eps
	r.tau = tp + 0.5*eps
	r.drift += 0.05 * eps
	r.rot += 0.2 * a
	// the tones as the reference of the next symbol, at the timing now
	for k := range nk {
		r.prev[k] = rr[k] * cmplx.Rect(1, w[k]*(r.tau-tp))
	}
	s.Tau = float32(r.tau)
	s.Drift = float32(r.drift)
	r.next += r.c.Sps
	if r.tau > 0.5 {
		r.next++
		r.tau--
	} else if r.tau < -0.5 {
		r.next--
		r.tau++
	}
	r.trim()
	return true
}

// Clone returns a copy of the receiver with its own buffer, to try a
// timing on.
func (r *CombRx) Clone() CombRx {
	c := *r
	c.buf = append([]float32(nil), r.buf...)
	return c
}
