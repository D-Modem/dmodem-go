// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// Line probing (10.1.2.4 and 10.1.3.6/V.34): the signals L1 and L2, and
// the analysis of the remote's L2. This is a port of V34Probe of
// dsp/dp_v34.cpp.

// The constants of the probing.
const (
	Srate        = 9600   // the sample rate of the V.34 pump
	ProbePeriod  = 64     // L1 and L2 repeat at 150 Hz
	Level        = 2988.0 // the rms of the tones, INFO and L2
	probeHPHz    = 200    // the high pass of the probe's samples
	probeMargin  = 2      // dB over the SNR that a rate needs
	preemphMin   = 0.5    // dB: the least gain for pre-emphasis
	probeOffMin  = 0.05   // Hz: the least frequency offset that counts
	probeBandN   = 0.7    // see Probe.Analyse
	PreemphMax   = 10     // the last pre-emphasis filter
	probeJitterJ = 5      // the jitter terms of the noise fit
)

// probeTones are the tones of L1 and L2 (Table 17/V.34): the 150 Hz
// multiples without 900, 1200, 1800 and 2400 Hz, and their phases.
var probeTones = [...]struct {
	f   int
	inv bool
}{
	{150, false}, {300, true}, {450, false}, {600, false}, {750, false},
	{1050, false}, {1350, false}, {1500, false}, {1650, true}, {1950, false},
	{2100, false}, {2250, true}, {2550, false}, {2700, true}, {2850, false},
	{3000, true}, {3150, true}, {3300, true}, {3450, true}, {3600, false},
	{3750, false},
}

// ProbeSignal returns one period of L1 and L2 at the rms Level.
func ProbeSignal() [ProbePeriod]float32 {
	var p [ProbePeriod]float32
	e := 0.0
	for i := range p {
		x := 0.0
		for _, t := range probeTones {
			s := 1.0
			if t.inv {
				s = -1
			}
			x += s * math.Cos(2*math.Pi*float64(t.f)*float64(i)/Srate)
		}
		p[i] = float32(x)
		e += x * x
	}
	e = math.Sqrt(e / ProbePeriod)
	for i := range p {
		p[i] = float32(float64(p[i]) * (Level / e))
	}
	return p
}

// PreemphDB returns the gain in dB of the pre-emphasis filter index at
// v, the frequency over the symbol rate (Table 3/V.34).
func PreemphDB(index int, v float64) float64 {
	if index <= 0 || index > PreemphMax {
		return 0
	}
	// 1 to 5: a line from 0 dB at 0 to 2, 4 .. 10 dB at 1.0.
	if index <= 5 {
		return 2 * float64(index) * v
	}
	// 6 to 10: flat, then from beta at 0.8 up by gamma at 1.2; a line
	// between 0.7 and 0.8.
	beta := 0.5 * float64(index-5)
	gamma := 2 * beta
	switch {
	case v <= 0.7:
		return 0
	case v < 0.8:
		return beta * (v - 0.7) / 0.1
	}
	return beta + gamma*(v-0.8)/0.4
}

// cs has cos and sin of 2 pi i / ProbePeriod.
var cs = func() (t [2][ProbePeriod]float64) {
	for i := range ProbePeriod {
		t[0][i] = math.Cos(2 * math.Pi * float64(i) / ProbePeriod)
		t[1][i] = math.Sin(2 * math.Pi * float64(i) / ProbePeriod)
	}
	return
}()

// Probe is the receiver of the remote's L1 and L2: it detects them, and
// analyses L2 for the rates at each symbol rate.
type Probe struct {
	g          [2]dsp.Goertzel // 1050 and 3000 Hz
	blockE     float32
	blockEh    float32
	hp         [4]dsp.Biquad
	acc        [ProbePeriod]float64
	prev       [ProbePeriod]float32
	cur        [ProbePeriod]float32
	total      float64
	diff       float64
	count      int
	spec       [2][ProbePeriod/2 + 1]float64
	specE      float64
	rot        [2]float64
	dc         float64
	pairE      float64
	turn       [2]float64
	tacc       [2][26]float64
	binN       [ProbePeriod/2 + 1]float64
	periods    int
	PreemphFix int // a pre-emphasis to ask for (0 none), -1 the best

	// The results of Analyse.
	OffsetHz      float32
	SNR           float32
	ToneDB        [26]float32 // the level of each 150 Hz tone
	RateOfBaud    [NBauds]int // the most rate N at each symbol rate
	PreemphOfBaud [NBauds]int // the pre-emphasis to ask for
}

// Init clears the receiver.
func (p *Probe) Init() {
	*p = Probe{PreemphFix: -1}
	p.g[0].Init(1050, ProbePeriod, Srate)
	p.g[1].Init(3000, ProbePeriod, Srate)
	// (the sections of an 8th order Butterworth filter)
	for i, q := range [4]float32{0.50980, 0.60134, 0.89998, 2.56292} {
		p.hp[i].Highpass(probeHPHz, q, Srate)
	}
}

// HighPass returns x through the probe's high pass. A tone under the
// band that is not on a multiple of 150 Hz (the supply's hum, a ring
// signal) is different in each period: without the filter it would be
// noise in each bin.
func (p *Probe) HighPass(x float32) float32 {
	for i := range p.hp {
		x = p.hp[i].Run(x)
	}
	return x
}

// Detect takes one sample of the line (x, and xh through the high
// pass). At the end of a period it returns 1 when two of the tones of
// L1 or L2 are clearly there, else 0; at other samples -1.
func (p *Probe) Detect(x, xh float32) int {
	p.blockE += x * x
	p.blockEh += xh * xh
	p.g[0].Run(x)
	if !p.g[1].Run(x) {
		return -1
	}
	e := p.blockE / ProbePeriod
	eh := p.blockEh / ProbePeriod
	p.blockE, p.blockEh = 0, 0
	on := e > dsp.TonePower(300) && p.g[0].Power > e/60 && p.g[1].Power > e/120
	// (with a strong tone under the band: against what is above it)
	if !on && eh < e/2 {
		on = eh > dsp.TonePower(300) && p.g[0].Power > eh/60 && p.g[1].Power > eh/120
	}
	if on {
		return 1
	}
	return 0
}

// Collect takes one sample of the remote's L2, through the high pass.
func (p *Probe) Collect(x float32) {
	i := p.count % ProbePeriod
	p.acc[i] += float64(x)
	p.total += float64(x) * float64(x)
	// The noise from the differences of successive periods: an offset
	// of the sample clock does not count as noise.
	if p.count >= ProbePeriod {
		d := float64(x - p.prev[i])
		p.diff += d * d
	}
	p.prev[i] = x
	p.cur[i] = x
	p.count++
	if i == ProbePeriod-1 {
		p.period()
	}
}

// period takes a whole period of L2 (cur): its spectrum against the
// last period's, for the frequency offset, and the noise in each bin.
func (p *Probe) period() {
	const N, H = ProbePeriod, ProbePeriod / 2
	var sp [2][H + 1]float64
	e := 0.0
	for i := range N {
		e += float64(p.cur[i]) * float64(p.cur[i])
	}
	for k := 0; k <= H; k++ {
		re, im := 0.0, 0.0
		for i := range N {
			re += float64(p.cur[i]) * cs[0][(k*i)&(N-1)]
			im -= float64(p.cur[i]) * cs[1][(k*i)&(N-1)]
		}
		sp[0][k], sp[1][k] = re, im
	}
	if p.periods == 0 {
		p.turn = [2]float64{1, 0}
	} else {
		for k := 1; k < H; k++ {
			p.rot[0] += sp[0][k]*p.spec[0][k] + sp[1][k]*p.spec[1][k]
			p.rot[1] += sp[1][k]*p.spec[0][k] - sp[0][k]*p.spec[1][k]
		}
		p.dc += sp[0][0]*p.spec[0][0] + sp[0][H]*p.spec[0][H]
		p.pairE += e + p.specE
		// This period against the first: one more of the turn as the
		// pairs so far have it.
		m := math.Sqrt(p.rot[0]*p.rot[0] + p.rot[1]*p.rot[1])
		c, sn := 1.0, 0.0
		if m > 0 {
			c, sn = p.rot[0]/m, p.rot[1]/m
			t := p.turn[0]*c - p.turn[1]*sn
			p.turn[1] = p.turn[0]*sn + p.turn[1]*c
			p.turn[0] = t
		}
		p.binNoise(c, sn)
	}
	for k := 1; k <= 25; k++ {
		p.tacc[0][k] += sp[0][k]*p.turn[0] + sp[1][k]*p.turn[1]
		p.tacc[1][k] += sp[1][k]*p.turn[0] - sp[0][k]*p.turn[1]
	}
	p.spec = sp
	p.specE = e
	p.periods++
}

// binNoise adds the noise of each bin of this period to binN: the
// period before, turned by the offset (c, sn), is this period without
// noise. A phase jitter of the line (slow against the period) moves the
// period by the jitter times its quadrature: a constant, a half and a
// whole cycle of sine and cosine of it are fitted by least squares and
// taken away, since the receiver's predictor follows such a jitter.
func (p *Probe) binNoise(c, sn float64) {
	const N, H, J = ProbePeriod, ProbePeriod / 2, probeJitterJ
	var d [N]float64
	var g [J][N]float64
	var a [J][J + 1]float64
	for i := range N {
		pi := p.spec[0][0] + p.spec[0][H]
		if i&1 != 0 {
			pi = p.spec[0][0] - p.spec[0][H]
		}
		pq := 0.0
		for k := 1; k < H; k++ {
			xr := p.spec[0][k]*c - p.spec[1][k]*sn
			xi := p.spec[0][k]*sn + p.spec[1][k]*c
			co := cs[0][(k*i)&(N-1)]
			si := cs[1][(k*i)&(N-1)]
			pi += 2 * (xr*co - xi*si)
			pq += 2 * (xr*si + xi*co)
		}
		d[i] = float64(p.cur[i]) - pi/N
		pq /= N
		g[0][i] = -pq
		g[1][i] = -pq * cs[0][i>>1]
		g[2][i] = -pq * cs[1][i>>1]
		g[3][i] = -pq * cs[0][i]
		g[4][i] = -pq * cs[1][i]
	}
	for j := range J {
		for l := range J {
			for i := range N {
				a[j][l] += g[j][i] * g[l][i]
			}
		}
		for i := range N {
			a[j][J] += g[j][i] * d[i]
		}
	}
	// (Gauss; a term that the others have already: left out)
	tr := 1e-30
	for j := range J {
		tr += a[j][j]
	}
	for j := range J {
		if a[j][j] < 1e-6*tr {
			a[j] = [J + 1]float64{}
			a[j][j] = 1
		}
		for l := range J {
			if l == j {
				continue
			}
			f := a[l][j] / a[j][j]
			for i := j; i <= J; i++ {
				a[l][i] -= f * a[j][i]
			}
		}
	}
	for i := range N {
		for j := range J {
			d[i] -= a[j][J] / a[j][j] * g[j][i]
		}
	}
	// Each bin of what is left, through a Hann window (3/8 of a white
	// noise's power); the J terms took their share of a white noise.
	var dr, di [H + 1]float64
	for k := 0; k <= H; k++ {
		for i := range N {
			dr[k] += d[i] * cs[0][(k*i)&(N-1)]
			di[k] -= d[i] * cs[1][(k*i)&(N-1)]
		}
	}
	for k := 1; k < H; k++ {
		wr := dr[k]/2 - (dr[k-1]+dr[k+1])/4
		wi := di[k]/2 - (di[k-1]+di[k+1])/4
		p.binN[k] += (wr*wr + wi*wi) * 8 / 3 * N / (N - J)
	}
}

// Analyse finds from the remote's L2 the signal to noise ratio after
// equalization at each symbol rate, the rates (N, 2400 bit/s steps) that
// they allow and the best pre-emphasis. It returns the best N (1 when
// there is too little of L2).
//
//   - lineRate: the sample rate of the line (9600, or 8000: no noise
//     above 4000 Hz).
//
// A frequency offset of the line (probeOffMin or more) turns each period:
// the periods are turned back before they are compared and added, as
// the offset is for the carrier loop. When the noise in a symbol rate's
// band is much less than the line's (probeBandN), as with a hum under
// the band, the band's noise counts.
func (p *Probe) Analyse(lineRate int) int {
	periods := float64(p.count) / ProbePeriod
	noiseBW := float64(min(lineRate, Srate)) / 2
	best := 1
	p.RateOfBaud = [NBauds]int{}
	if periods < 4 {
		return 1
	}
	pt := p.total / float64(p.count)
	pn := p.diff / float64(p.count-ProbePeriod) / 2
	turn := math.Sqrt(p.rot[0]*p.rot[0] + p.rot[1]*p.rot[1])
	p.OffsetHz = 0
	if p.periods >= 4 && turn > 0 {
		p.OffsetHz = float32(math.Atan2(p.rot[1], p.rot[0]) / (2 * math.Pi) * Srate / ProbePeriod)
	}
	turned := math.Abs(float64(p.OffsetHz)) >= probeOffMin
	if turned {
		// The periods' differences with each turned back.
		pn = (p.pairE - 2.0/ProbePeriod*(p.dc+2*turn)) /
			(float64(p.periods-1) * ProbePeriod) / 2
	}
	pn = max(pn, pt*1e-6)
	p.SNR = float32(10 * math.Log10((pt-pn)/pn))
	var tone [26]float64
	for k := 1; k <= 25; k++ {
		re, im := 0.0, 0.0
		if turned {
			re = p.tacc[0][k] / float64(p.periods)
			im = p.tacc[1][k] / float64(p.periods)
		} else {
			for i := range ProbePeriod {
				m := p.acc[i] / periods
				re += m * math.Cos(2*math.Pi*float64(k*i)/ProbePeriod)
				im += m * math.Sin(2*math.Pi*float64(k*i)/ProbePeriod)
			}
		}
		tone[k] = (re*re + im*im) * 2 / (ProbePeriod * ProbePeriod)
		// (without the high pass's loss: 20 dB at 150 Hz)
		tone[k] *= 1 + math.Pow(math.Tan(math.Pi*probeHPHz/Srate)/math.Tan(math.Pi*150*float64(k)/Srate), 16)
		p.ToneDB[k] = float32(10 * math.Log10(tone[k]+1e-3))
	}
	p.PreemphOfBaud = [NBauds]int{}
	for b := range NBauds {
		n := p.analyseBaud(b, &tone, pt, pn, noiseBW)
		best = max(best, n)
	}
	return best
}

// inBand tells whether the probe tone k (150 k Hz) counts at the symbol
// rate rs on the carrier fc: not the control channel's carriers and
// their neighbours.
func inBand(k int, fc, rs float32) bool {
	f := 150 * float32(k)
	return k != 6 && k != 8 && k != 12 && k != 16 && float32(math.Abs(float64(f-fc))) <= 0.45*rs
}

// analyseBaud finds the rate and the pre-emphasis at the symbol rate b
// from the tones' power tone, the signal's power pt and the noise's pn.
// It returns the rate N (0: none).
func (p *Probe) analyseBaud(b int, tone *[26]float64, pt, pn, noiseBW float64) int {
	rs, fc := SymbolRate(b), Carrier(b, false)
	// The noise in the band, as that of a white noise of the same
	// density over the line.
	pnB := pn
	if p.periods >= 4 {
		nb, bins := 0.0, 0
		for k := 1; k <= 25; k++ {
			if float32(math.Abs(float64(150*float32(k)-fc))) <= 0.45*rs {
				nb += p.binN[k]
				bins++
			}
		}
		if bins > 0 {
			nb = nb / float64(bins) / (float64(p.periods-1) * ProbePeriod * ProbePeriod) * noiseBW / 150
			nb = max(nb, pt*1e-6)
			if nb <= probeBandN*pn {
				pnB = nb
			}
		}
	}
	// Pre-emphasis (5.4/V.34): each filter shapes the signal's
	// spectrum at the same power, and the noise stays. The one that
	// gives the best SNR after equalization (the harmonic mean of the
	// tones), when it gains preemphMin or more over none.
	snr, snr0 := 0.0, 0.0
	cnt, peBest := 0, 0
	for pe := 0; pe <= PreemphMax; pe++ {
		if p.PreemphFix >= 0 && pe != 0 && pe != p.PreemphFix {
			continue
		}
		var g [26]float64
		gm := 0.0
		cnt = 0
		for k := 1; k <= 25; k++ {
			if !inBand(k, fc, rs) {
				continue
			}
			g[k] = math.Pow(10, PreemphDB(pe, float64(150*float32(k)/rs))/10)
			gm += g[k]
			cnt++
		}
		if cnt == 0 {
			break
		}
		gm /= float64(cnt)
		inv := 0.0
		for k := 1; k <= 25; k++ {
			if !inBand(k, fc, rs) {
				continue
			}
			// the data signal's density over the noise's
			inv += 1 / (tone[k]*g[k]/gm*21*noiseBW/(float64(rs)*pnB) + 1e-9)
		}
		// (the receiver itself achieves about 40 dB)
		x := 10 * math.Log10(1/(inv/float64(cnt)+1e-4))
		switch {
		case pe == 0:
			snr, snr0 = x, x
		case p.PreemphFix > 0 || (x >= snr0+preemphMin && x > snr):
			snr = x
			peBest = pe
		}
	}
	if cnt == 0 {
		return 0
	}
	p.PreemphOfBaud[b] = peBest
	// With the 16 state code the bit error rate stays under 1e-5 from
	// 3 dB a bit a symbol + 4 dB, plus a margin for the receiver.
	n := MaxRateOfBaud[b]
	for n > 1 && snr < 3*2400.0*float64(n)/float64(rs)+4+probeMargin {
		n--
	}
	// Not even the symbol rate's least: none there.
	if n < MinRate(b) {
		n = 0
	}
	p.RateOfBaud[b] = n
	return n
}
