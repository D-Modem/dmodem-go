// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import "math"

// Param is an alphabet of the parametric mode (Table 10-3).
type Param struct {
	Fs  int     // 8000 or 16000
	P10 bool    // the 10 ms symbol
	Sps int     // the symbol, samples
	Lag [16]int // samples at Fs
}

// Init sets the alphabet.
//
//   - fs: 8000 or 16000 Hz.
//   - p10: the 10 ms symbol, else the 20 ms one.
func (p *Param) Init(fs int, p10 bool) error {
	if fs != 8000 && fs != 16000 {
		return ErrComb
	}
	m := fs / 8000
	*p = Param{Fs: fs, P10: p10, Sps: 160 * m}
	if p10 {
		p.Sps = 80 * m
	}
	for i := range 16 {
		if p10 {
			p.Lag[i] = (20 + i) * m
		} else {
			p.Lag[i] = (40 + 2*i) * m
		}
	}
	return nil
}

// ParamTx is the transmitter of the parametric mode.
type ParamTx struct {
	p    Param
	h    []float32 // the band-pass pulse
	fir  []float32 // its delay line
	pos  int
	tilt float32 // the state of the one-pole filter
	gain [16]float32
}

// Init sets the alphabet, the band-pass pulse and the gain of each lag
// for a symbol at dbfs.
//
//   - fs, p10: the alphabet (Param.Init).
//   - dbfs: the level, dBFS rms over a symbol (-15).
func (x *ParamTx) Init(fs int, p10 bool, dbfs float64) error {
	if err := x.p.Init(fs, p10); err != nil {
		return err
	}
	// the band-pass pulse: 300 Hz to the top of the band under a
	// Hamming window, 33 taps at 8000 Hz
	n := 33 * fs / 8000
	top := 7000.0
	if fs == 8000 {
		top = 3400
	}
	x.h = make([]float32, n)
	for i := range n {
		k := float64(i - n/2)
		sinc := func(fc float64) float64 {
			if k == 0 {
				return 2 * fc / float64(fs)
			}
			return math.Sin(2*math.Pi*fc/float64(fs)*k) / (math.Pi * k)
		}
		x.h[i] = float32((sinc(top) - sinc(300)) * (0.54 - 0.46*math.Cos(2*math.Pi*float64(i)/float64(n-1))))
	}
	// the gain of each lag: its symbol at dbfs rms, measured in the
	// steady state of a train of it
	want := 32767 * math.Pow(10, dbfs/20)
	y := make([]float32, x.p.Sps)
	for i := range 16 {
		x.gain[i] = 1
		x.reset()
		for range 4 {
			x.Symbol(i, y)
		}
		e := 0.0
		for _, v := range y {
			e += float64(v) * float64(v)
		}
		x.gain[i] = float32(want / (math.Sqrt(e/float64(x.p.Sps)) + 1e-9))
	}
	x.reset()
	return nil
}

// reset clears the filters.
func (x *ParamTx) reset() {
	x.fir = make([]float32, len(x.h))
	x.pos = 0
	x.tilt = 0
}

// Sps returns the samples of a symbol.
func (x *ParamTx) Sps() int { return x.p.Sps }

// step returns an excitation sample through the tilt and the pulse.
func (x *ParamTx) step(e float32) float32 {
	x.tilt = e + 0.7*x.tilt
	n := len(x.h)
	x.fir[x.pos] = x.tilt
	y := 0.0
	for i := range n {
		y += float64(x.h[i]) * float64(x.fir[(x.pos-i+n)%n])
	}
	x.pos = (x.pos + 1) % n
	return float32(y)
}

// Symbol writes a symbol of index i: a pulse every Lag[i] samples,
// through the tilt and the band-pass pulse.
//
//   - i: the index, 0 to 15.
//   - out: the symbol, Sps() samples.
func (x *ParamTx) Symbol(i int, out []float32) {
	i &= 15
	l := x.p.Lag[i]
	for m := range x.p.Sps {
		e := float32(0)
		if m%l == 0 {
			e = x.gain[i]
		}
		out[m] = x.step(e)
	}
}

// Data writes the symbol of 4 bits (the first the most significant),
// Gray coded onto the index.
func (x *ParamTx) Data(bits []uint8, out []float32) {
	b := bits
	x.Symbol(Ungray(take(&b, 4)), out)
}

// Preamble writes the preamble: 8 symbols, index 0 and 15 in turn.
func (x *ParamTx) Preamble(out []float32) {
	for s := range 8 {
		i := 0
		if s&1 != 0 {
			i = 15
		}
		x.Symbol(i, out[s*x.p.Sps:])
	}
}

// ParamRx is the receiver of the parametric mode.
type ParamRx struct {
	p        Param
	buf      []float32
	base     int
	locked   bool
	next     int
	searched int
	cs       []float32 // the last 2 s of c
	csn, csi int
	fit      [3]float32 // the fit of the timing at -1, 0, +1
	fitn     int
}

// Init sets the alphabet; nothing received, unlocked, the history of
// c-bar cleared.
//
//   - fs, p10: the alphabet (Param.Init).
func (r *ParamRx) Init(fs int, p10 bool) error {
	if err := r.p.Init(fs, p10); err != nil {
		return err
	}
	n := 100
	if p10 {
		n = 200
	}
	r.cs = make([]float32, n)
	r.csn, r.csi = 0, 0
	r.Restart(0)
	r.searched = 0
	return nil
}

// Restart drops what came: the next sample pushed is sample base, the
// preamble looked for from there.
func (r *ParamRx) Restart(base int) {
	r.buf = r.buf[:0]
	r.base, r.searched = base, base
	r.locked = false
	r.fitn = 0
}

// Push takes samples from the line (16 bit scale).
func (r *ParamRx) Push(x []float32) {
	r.buf = append(r.buf, x...)
	r.trim()
}

// Received returns the index of the next sample pushed.
func (r *ParamRx) Received() int { return r.base + len(r.buf) }

// Locked tells that the preamble was found (or LockAt).
func (r *ParamRx) Locked() bool { return r.locked }

// NextStart returns the first sample of the next symbol (once locked).
func (r *ParamRx) NextStart() int { return r.next }

// at returns the received sample i (absolute), 0 if it is not in the
// buffer.
func (r *ParamRx) at(i int) float32 {
	i -= r.base
	if i >= 0 && i < len(r.buf) {
		return r.buf[i]
	}
	return 0
}

// trim drops what is older than two symbols before the next (before
// the lock: the point of the search or the last 12 s), less 8 symbols,
// once that is over 4 s.
func (r *ParamRx) trim() {
	keep := min(r.searched-2*r.p.Sps, r.Received()-12*r.p.Fs)
	if r.locked {
		keep = r.next - 2*r.p.Sps
	}
	keep -= 8 * r.p.Sps
	if keep-r.base > 4*r.p.Fs {
		n := keep - r.base
		r.buf = append(r.buf[:0], r.buf[n:]...)
		r.base = keep
	}
}

// corr returns the normalized autocorrelation of [a, b) at the lag l
// (10.6.5).
func (r *ParamRx) corr(a, b, l int) float32 {
	var xy, xx, yy float64
	for m := a; m+l < b; m++ {
		x, y := float64(r.at(m)), float64(r.at(m+l))
		xy += x * y
		xx += x * x
		yy += y * y
	}
	return float32(xy / (math.Sqrt(xx*yy) + 1e-9))
}

// decide returns the symbol from a: the lag of the greatest c, the
// smallest within 0.02 of it; its c, its margin over the next best and
// the index of the next best.
func (r *ParamRx) decide(a int) (d int, c, margin float32, second int) {
	var cs [16]float32
	best := float32(-2)
	// the symbol but its first sixteenth (1.25 ms of P20), where the
	// predictor of the codec goes over to the new lag
	a0 := a + r.p.Sps/16
	for i := range 16 {
		cs[i] = r.corr(a0, a+r.p.Sps, r.p.Lag[i])
		best = max(best, cs[i])
	}
	for d < 15 && cs[d] < best-0.02 {
		d++
	}
	other := float32(-2)
	second = 1
	if d != 0 {
		second = 0
	}
	for i := range 16 {
		if i != d && cs[i] > other {
			other, second = cs[i], i
		}
	}
	return d, cs[d], cs[d] - other, second
}

// Search looks for the preamble in what has come: 8 windows, 0, 15, 0,
// 15 ... by c at the two lags. It returns true once it is found (the
// next symbol is the first after it).
func (r *ParamRx) Search() bool {
	t, l0, l15 := r.p.Sps, r.p.Lag[0], r.p.Lag[15]
	step := r.p.Fs / 4000
	if r.locked {
		return true
	}
	r.searched = max(r.searched, r.base+8*t)
	// whole windows (their edges set the timing); one of the six
	// inside may be weak (the codec's), not wrong: the first and the
	// last are strong, so that the preamble is not found a symbol
	// early or late
	score := func(e int) float32 {
		sc := float32(0)
		weak := 0
		for w := 7; w >= 0; w-- {
			a := e - (8-w)*t
			c0, c1 := r.corr(a, a+t, l0), r.corr(a, a+t, l15)
			cw, co := c0, c1
			if w&1 != 0 {
				cw, co = c1, c0
			}
			if cw < co {
				return -1
			}
			if cw < 0.5 || cw < co+0.1 {
				if w == 0 || w == 7 {
					return -1
				}
				if weak++; weak > 1 {
					return -1
				}
			}
			sc += cw
		}
		return sc
	}
	for e := r.searched; e <= r.Received(); e += step {
		r.searched = e
		if score(e) < 0 {
			continue
		}
		// the best end within a quarter symbol of the first
		if r.Received() < e+t/4 {
			return false
		}
		bs, be := float32(-1), e
		for x := e; x <= e+t/4; x++ {
			if sc := score(x); sc > bs {
				bs, be = sc, x
			}
		}
		r.LockAt(be)
		return true
	}
	return false
}

// LockAt locks without the search: the next symbol starts at the sample
// at (the timing known otherwise, as P10's after P20's in L3).
func (r *ParamRx) LockAt(at int) {
	r.next = at
	r.locked = true
	r.fitn = 0
	r.fit = [3]float32{}
}

// ParamSym is one received symbol of the parametric mode.
type ParamSym struct {
	Idx    int     // the index
	C      float32 // the normalized autocorrelation of the decided lag
	Margin float32 // its margin over the next best lag
	RMS    float32 // the level of the symbol (16 bit scale)
	Second int     // the index of the next best lag
}

// Next decides the next symbol. Its c goes into the history of c-bar,
// and the timing moves a sample when the fit of 8 symbols is better
// there. It returns false when the symbol is not in yet.
func (r *ParamRx) Next(s *ParamSym) bool {
	t := r.p.Sps
	if !r.locked || r.Received() < r.next+t+1 {
		return false
	}
	e := 0.0
	for m := r.next; m < r.next+t; m++ {
		v := float64(r.at(m))
		e += v * v
	}
	s.RMS = float32(math.Sqrt(e / float64(t)))
	s.Idx, s.C, s.Margin, s.Second = r.decide(r.next)
	r.cs[r.csi] = s.C
	r.csi = (r.csi + 1) % len(r.cs)
	r.csn = min(r.csn+1, len(r.cs))
	// the timing: the c of the decided lag a sample either side, over
	// 8 symbols, against here
	l := r.p.Lag[s.Idx]
	r.fit[0] += r.corr(r.next-1, r.next-1+t, l)
	r.fit[1] += s.C
	r.fit[2] += r.corr(r.next+1, r.next+1+t, l)
	r.next += t
	if r.fitn++; r.fitn == 8 {
		if r.fit[0] > r.fit[1]*1.002 && r.fit[0] > r.fit[2] {
			r.next--
		} else if r.fit[2] > r.fit[1]*1.002 {
			r.next++
		}
		r.fit = [3]float32{}
		r.fitn = 0
	}
	r.trim()
	return true
}

// ParamBits writes the 4 bits of the symbol idx (the first the most
// significant): the Gray code of the index.
func ParamBits(idx int, b []uint8) {
	g := Gray(idx & 15)
	for i := range 4 {
		b[i] = uint8(g >> (3 - i) & 1)
	}
}

// CBar returns c-bar: the mean of the decided c over the last 2 s (0
// before any).
func (r *ParamRx) CBar() float32 {
	if r.csn == 0 {
		return 0
	}
	s := 0.0
	for i := range r.csn {
		s += float64(r.cs[i])
	}
	return float32(s / float64(r.csn))
}
