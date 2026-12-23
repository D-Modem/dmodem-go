// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"sync"

	"github.com/D-Modem/dmodem-go/dsp"
)

// V.FC's data mode (D-Modem's own; DETAILS.md tells where it comes
// from): 8 symbol frames of b bits on V.34's symbol rates, some frames
// one bit short; per symbol 2 bits that turn the quadrant z
// differentially, q uncoded bits, then 2 or 3 bits for the shell mapper
// of V.34; V.32's 8 state code or a 32 state one, a step every symbol.

// vfcPoints holds the quarter-plane points: the points of index i's two
// subsets at 2i and 2i + 1, on the lattice of x + y odd.
var vfcPoints = [256][2]int8{
	{0, 1}, {-2, 1}, {0, -3}, {2, 1}, {-4, 1}, {-2, -3}, {4, 1}, {2, -3},
	{-4, -3}, {-2, 5}, {4, -3}, {2, 5}, {0, 5}, {-6, 1}, {-4, 5}, {6, 1},
	{4, 5}, {-6, -3}, {0, -7}, {6, -3}, {-8, 1}, {-2, -7}, {-4, -7}, {2, -7},
	{4, -7}, {-6, 5}, {8, 1}, {6, 5}, {-8, -3}, {2, 9}, {8, -3}, {-2, 9},
	{0, 9}, {-6, -7}, {-8, 5}, {6, -7}, {8, 5}, {-10, 1}, {-4, 9}, {10, 1},
	{4, 9}, {-10, -3}, {-8, -7}, {10, -3}, {8, -7}, {-6, 9}, {0, -11}, {6, 9},
	{-4, -11}, {-10, 5}, {4, -11}, {-2, -11}, {-12, 1}, {2, -11}, {-8, 9}, {10, 5},
	{8, 9}, {-10, -7}, {12, 1}, {10, -7}, {-12, -3}, {-6, -11}, {12, -3}, {6, -11},
	{-12, 5}, {-2, 13}, {0, 13}, {2, 13}, {12, 5}, {-10, 9}, {-8, -11}, {10, 9},
	{-4, 13}, {-14, 1}, {4, 13}, {14, 1}, {8, -11}, {-14, -3}, {-12, -7}, {-6, 13},
	{12, -7}, {6, 13}, {-12, 9}, {14, -3}, {0, -15}, {-14, 5}, {12, 9}, {-10, -11},
	{-8, 13}, {10, -11}, {8, 13}, {14, 5}, {-4, -15}, {-2, -15}, {4, -15}, {2, -15},
	{-16, 1}, {-14, -7}, {16, 1}, {14, -7}, {-16, -3}, {-6, -15}, {-12, -11}, {6, -15},
	{12, -11}, {-10, 13}, {16, -3}, {10, 13}, {-16, 5}, {-14, 9}, {16, 5}, {14, 9},
	{-8, -15}, {-2, 17}, {0, 17}, {2, 17}, {8, -15}, {-14, -11}, {-16, -7}, {14, -11},
	{-4, 17}, {18, 1}, {4, 17}, {-18, 1}, {16, -7}, {-6, 17}, {12, 13}, {6, 17},
	{-12, 13}, {10, -15}, {-16, 9}, {-10, -15}, {16, 9}, {-18, -3}, {-8, 17}, {18, -3},
	{8, 17}, {-18, 5}, {0, -19}, {18, 5}, {-12, -15}, {-14, 13}, {12, -15}, {-2, -19},
	{-16, -11}, {2, -19}, {-4, -19}, {14, 13}, {4, -19}, {-18, -7}, {16, -11}, {18, -7},
	{-20, 1}, {-10, 17}, {20, 1}, {10, 17}, {-20, -3}, {-6, -19}, {20, -3}, {6, -19},
	{-20, 5}, {-18, 9}, {-16, 13}, {18, 9}, {-8, -19}, {-14, -15}, {8, -19}, {14, -15},
	{16, 13}, {-18, -11}, {20, 5}, {-2, 21}, {-12, 17}, {2, 21}, {12, 17}, {18, -11},
	{0, 21}, {-10, -19}, {-20, -7}, {10, -19}, {20, -7}, {-6, 21}, {-4, 21}, {6, 21},
	{4, 21}, {-22, 1}, {-20, 9}, {-14, 17}, {-16, -15}, {14, 17}, {16, -15}, {22, 1},
	{20, 9}, {-22, -3}, {-12, -19}, {-18, 13}, {-8, 21}, {18, 13}, {8, 21}, {22, -3},
	{12, -19}, {-22, 5}, {-20, -11}, {22, 5}, {20, -11}, {-22, -7}, {0, -23}, {-2, -23},
	{-16, 17}, {2, -23}, {-4, -23}, {22, -7}, {4, -23}, {-10, 21}, {16, 17}, {10, 21},
	{-20, 13}, {-18, -15}, {20, 13}, {18, -15}, {-24, 1}, {-14, -19}, {24, 1}, {14, -19},
	{-24, -3}, {-22, 9}, {-12, 21}, {-6, -23}, {12, 21}, {6, -23}, {24, -3}, {22, 9},
	{-8, -23}, {-22, -11}, {8, -23}, {22, -11}, {-24, 5}, {-18, 17}, {24, 5}, {18, 17},
	{-16, -19}, {-10, -23}, {16, -19}, {-2, 25}, {-24, -7}, {2, 25}, {-20, -15}, {10, -23},
	{0, 25}, {-14, 21}, {20, -15}, {14, 21}, {24, -7}, {-22, 13}, {-4, 25}, {22, 13},
}

// vfcLabel holds the subset c by the encoder state's low bit and z: c >>
// 2 is the table, c & 3 the quarter turns.
var vfcLabel = [8]int{0, 5, 6, 1, 2, 7, 4, 3}

// The encoder's taps, one per bit of state | z << 5: V.32's 8 state
// code, and the 32 state one.
var (
	vfcTaps8  = [7]uint16{0x0064, 0x0101, 0x0002, 0x0000, 0x0000, 0x0082, 0x0103}
	vfcTaps32 = [7]uint16{0x0070, 0x0101, 0x0002, 0x0004, 0x000a, 0x008a, 0x0103}
)

// vfcShellBits holds the shell mapping bits of each symbol of a frame,
// 2 bits a symbol from the low ones, by k.
var vfcShellBits = [8]uint16{0xaaaa, 0xaaab, 0xaaaf, 0xaabf, 0xaaff, 0xabff, 0xafff, 0xbfff}

// vfcMax holds the highest rate of V.FC at each symbol rate, in units of
// 2400 bit/s (above it a frame's points leave the table).
var vfcMax = [NBauds]int{8, 10, 10, 11, 12, 12}

// VFCMaxN returns the highest rate of V.FC at the symbol rate baud, in
// units of 2400 bit/s (0 for a bad baud).
func VFCMaxN(baud int) int {
	if baud >= 0 && baud < NBauds {
		return vfcMax[baud]
	}
	return 0
}

// vfcSubset returns the subset of a symbol from the encoder state st
// and the quadrant z.
func vfcSubset(st, z int) int { return vfcLabel[st&1+2*(z&3)] }

// vfcNext returns the next state of the code of states (8 or 32) from
// the state st and the quadrant z. A state has 5 bits for both codes.
// The Viterbi decoder calls it for each branch: it reads a table.
func vfcNext(states, st, z int) int {
	k := 0
	if states == 32 {
		k = 1
	}
	return int(vfcNextTab[k][st&0x1f|(z&3)<<5])
}

// vfcNextTab holds vfcNext of the 8 state code (row 0) and of the 32
// state one (row 1), by st | z << 5.
var vfcNextTab = func() (t [2][128]uint8) {
	for k, tap := range []*[7]uint16{&vfcTaps8, &vfcTaps32} {
		for u := range 128 {
			var b uint16
			for i := 0; i < 7; i++ {
				if (u>>i)&1 != 0 {
					b ^= tap[i]
				}
			}
			n := int(b >> 5)
			t[k][u] = uint8((int(b) ^ ((n >> 2) & n & 3)) & 0x1f)
		}
	}
	return t
}()

// vfcPoint returns the point of the subset c and the index i.
func vfcPoint(c, i int) (int, int) {
	v := vfcPoints[2*i+c>>2]
	return rotate(int(v[0]), int(v[1]), c&3)
}

// vfcEdge is the largest |x| and |y| of vfcLookup.
const vfcEdge = 26

// vfcLookup holds index << 3 | subset of each point (x, y), by (x +
// vfcEdge, y + vfcEdge); -1 where there is none.
var (
	vfcLookup     [2*vfcEdge + 1][2*vfcEdge + 1]int16
	vfcLookupOnce sync.Once
)

// makeVFCLookup fills vfcLookup from the table and its turns.
func makeVFCLookup() {
	for i := range vfcLookup {
		for j := range vfcLookup[i] {
			vfcLookup[i][j] = -1
		}
	}
	for i := 0; i < 128; i++ {
		for c := 0; c < 8; c++ {
			x, y := vfcPoint(c, i)
			vfcLookup[x+vfcEdge][y+vfcEdge] = int16(i<<3 | c)
		}
	}
}

// VFCInit sets the parameters of V.FC's data mode.
//
//   - baud: the index of the symbol rate.
//   - n: the data rate in units of 2400 bit/s, 6 to VFCMaxN(baud).
//   - states: 8 or 32, the states of the trellis code.
//
// It returns ErrRate when the rate is not allowed.
func (p *Params) VFCInit(baud, n, states int) error {
	*p = Params{}
	if baud < 0 || baud >= NBauds || n < 6 || n > vfcMax[baud] {
		return ErrRate
	}
	// 8R/S = 8 n a / c bits a frame (S = 2400 a / c).
	num, den := 8*n*Bauds[baud].C, Bauds[baud].A
	for i := den; i > 1; i-- {
		if num%i == 0 && den%i == 0 {
			num /= i
			den /= i
			break
		}
	}
	p.B = (num + den - 1) / den
	p.Q = (p.B - 32) / 8
	p.vfcK = p.B - 32 - 8*p.Q
	p.K = 16 + p.vfcK
	for p.M = 4; math.Pow(float64(p.M), 8) < math.Ldexp(1, p.K); p.M++ {
	}
	// The short frames: num / den = b - shorts / cycle.
	if num%den != 0 {
		longs := den - (p.B*den - num)
		p.vfcPat = (1<<(den-longs) - 1) << longs
	}
	p.Rate = 2400 * n
	p.VFC = true
	p.States = 8
	if states == 32 {
		p.States = 32
	}
	p.NLGain = 1
	if !p.shellTables() {
		return ErrRate
	}
	var ringp [maxRings]float64
	for m := 0; m < p.M; m++ {
		s := 0.0
		for i := 0; i < 2<<p.Q; i++ {
			v := vfcPoints[m<<(p.Q+1)+i]
			s += float64(int(v[0])*int(v[0]) + int(v[1])*int(v[1]))
		}
		ringp[m] = s / float64(int(2)<<p.Q)
	}
	pw := p.shellPower(ringp[:], p.K)
	if p.vfcPat != 0 {
		sh, l := 0, 0
		for i := p.vfcPat; i != 0; i >>= 1 {
			sh += i & 1
			l++
		}
		pw = (float64(l-sh)*pw + float64(sh)*p.shellPower(ringp[:], p.K-1)) / float64(l)
	}
	// The same power as the 4 point training signals.
	p.G = float32(math.Sqrt(2 / pw))
	p.pw = pw
	return nil
}

// vfcFrame makes the 8 symbols of the next V.FC frame.
func (t *DataTx) vfcFrame(scr *uint32, tap int) {
	p := &t.P
	bits := &t.bits
	var by, sb [8]int
	bb, pat := p.B, vfcShellBits[p.vfcK]
	// The pattern from its low bit, the first frame short.
	if t.vfcSh&1 != 0 {
		bb--
		pat -= 0x4000
	}
	t.vfcSh >>= 1
	if t.vfcSh == 0 {
		t.vfcSh = p.vfcPat
	}
	t.frameBits(bits[:bb])
	for i := 0; i < bb; i++ {
		bits[i] = byte(dsp.Scramble(scr, tap, int(bits[i])))
	}
	var r0 uint32
	n, k := 0, 0
	for j := 0; j < 8; j++ {
		for i := 0; i < p.Q+2; i++ {
			by[j] |= int(bits[n]) << i
			n++
		}
		sb[j] = int(pat & 3)
		pat >>= 2
		for i := 0; i < sb[j]; i++ {
			r0 |= uint32(bits[n]) << k
			n++
			k++
		}
	}
	m := p.ShellMap(r0)
	for j := 0; j < 8; j++ {
		t.z = (t.z + by[j]) & 3
		idx := (by[j]>>2)&(1<<p.Q-1) | m[j]<<p.Q
		x, y := vfcPoint(vfcSubset(t.state, t.z), idx)
		t.state = vfcNext(p.States, t.state, t.z)
		t.sym[j] = dsp.Cplx{Re: p.G * float32(x), Im: p.G * float32(y)}
	}
}

// vfcSubsets finds the nearest point of each subset to (u, v) among the
// points in use, in the units of the constellation: its distance
// squared and index << 3 | subset (or -1).
func (p *Params) vfcSubsets(u, v float32, dist *[8]float32, pt *[8]int) {
	lim, edge := p.M<<p.Q, vfcEdge-4
	x0 := min(max(int(math.RoundToEven(float64(u))), -edge), edge)
	y0 := min(max(int(math.RoundToEven(float64(v))), -edge), edge)
	for i := 0; i < 8; i++ {
		dist[i], pt[i] = 1e30, -1
	}
	for dx := -4; dx <= 4; dx++ {
		for dy := -4; dy <= 4; dy++ {
			x, y := x0+dx, y0+dy
			e := int(vfcLookup[x+vfcEdge][y+vfcEdge])
			if e < 0 || e>>3 >= lim {
				continue
			}
			fx, fy := u-float32(x), v-float32(y)
			if dd := fx*fx + fy*fy; dd < dist[e&7] {
				dist[e&7], pt[e&7] = dd, e
			}
		}
	}
}

// vfcDecode sends the bits of the frame of the 8 decided symbols in e to
// Put: the shell demapping, the differential decoding of z, and
// descrambling.
func (r *DataRx) vfcDecode(scr *uint32, tap int) {
	p := &r.P
	bits := &r.bits
	var m [8]int
	pat := vfcShellBits[p.vfcK]
	if r.vfcSh&1 != 0 {
		pat -= 0x4000
	}
	r.vfcSh >>= 1
	if r.vfcSh == 0 {
		r.vfcSh = p.vfcPat
	}
	for j := 0; j < 8; j++ {
		m[j] = (r.e[j] & 511) >> p.Q
	}
	r0 := p.ShellDemap(&m)
	n, k := 0, 0
	for j := 0; j < 8; j++ {
		zz := r.e[j] >> 9
		by, sb := (zz-r.z)&3, int(pat&3)
		r.z = zz
		by |= (r.e[j] & (1<<p.Q - 1)) << 2
		pat >>= 2
		for i := 0; i < p.Q+2; i++ {
			bits[n] = byte(by>>i) & 1
			n++
		}
		for i := 0; i < sb; i++ {
			bits[n] = byte(r0>>k) & 1
			n++
			k++
		}
	}
	for i := 0; i < n; i++ {
		bits[i] = byte(dsp.Descramble(scr, tap, int(bits[i])))
	}
	if r.Put != nil {
		r.Put(bits[:n])
	}
}

// vfcSymbol takes the equalized symbol z, in units of the training
// points. It returns the tentative decision, for the adaptation.
func (r *DataRx) vfcSymbol(z dsp.Cplx, scr *uint32, tap int) dsp.Cplx {
	p := &r.P
	u, v := z.Re/p.G, z.Im/p.G
	var d [8]float32
	var pt [8]int
	best, x, y := float32(1e30), 1, 0
	vfcLookupOnce.Do(makeVFCLookup)
	p.vfcSubsets(u, v, &d, &pt)
	for i := 0; i < 8; i++ {
		if pt[i] >= 0 && d[i] < best {
			best = d[i]
			x, y = vfcPoint(i, pt[i]>>3)
		}
	}
	if out, ok := r.vvit.step(p.States, &d, &pt); ok {
		r.e[r.pos] = out
		r.pos++
		if r.pos == 8 {
			r.vfcDecode(scr, tap)
			r.pos = 0
		}
	}
	return dsp.Cplx{Re: p.G * float32(x), Im: p.G * float32(y)}
}

// vfcViterbi is the Viterbi decoder of V.FC's 2D trellis code, tb
// symbols behind. Its input is the best point of each subset (index <<
// 3 | subset, or -1) and its metric. Its output is z << 9 | index of the
// symbol tb - 1 back on the best path.
type vfcViterbi struct {
	tb     int
	metric [32]float32
	prev   [][32]uint8
	got    [][32]int
	t, n   int
}

// newVFCViterbi returns a decoder tb symbols behind.
func newVFCViterbi(tb int) *vfcViterbi {
	return &vfcViterbi{tb: tb, prev: make([][32]uint8, tb), got: make([][32]int, tb)}
}

// init clears the paths: from any state, since a receiver turned by a
// quarter turn sees another start state's code sequence.
func (v *vfcViterbi) init() {
	v.metric = [32]float32{}
	v.t, v.n = 0, 0
}

// step decodes one symbol of the code of states (8 or 32). It returns
// true and the symbol tb - 1 back, or false while the paths fill.
func (v *vfcViterbi) step(states int, d *[8]float32, pt *[8]int) (int, bool) {
	var m2 [32]float32
	tt := v.t
	for s := range m2 {
		m2[s] = noPath
	}
	for s := 0; s < 32; s++ {
		if v.metric[s] >= 1e29 {
			continue
		}
		for z := 0; z < 4; z++ {
			c, ns := vfcSubset(s, z), vfcNext(states, s, z)
			if m := v.metric[s] + d[c]; pt[c] >= 0 && m < m2[ns] {
				m2[ns] = m
				v.prev[tt][ns] = uint8(s)
				v.got[tt][ns] = z<<9 | pt[c]>>3
			}
		}
	}
	best, bs := m2[0], 0
	for s := 1; s < 32; s++ {
		if m2[s] < best {
			best, bs = m2[s], s
		}
	}
	for s := 0; s < 32; s++ {
		v.metric[s] = m2[s] - best
	}
	v.t = (tt + 1) % v.tb
	v.n++
	if v.n < v.tb {
		return 0, false
	}
	s := bs
	for k := 0; k < v.tb-1; k++ {
		s = int(v.prev[tt][s])
		tt = (tt + v.tb - 1) % v.tb
	}
	return v.got[tt][s], true
}

// SetQuadrant sets the differential state of the transmitter: the
// quadrant of the last point sent before the data. V.FC's data goes on
// from the last point of the training.
//
//   - z: the quadrant, 0 to 3.
func (t *DataTx) SetQuadrant(z int) { t.z = z & 3 }

// SetQuadrant sets the differential state of the receiver: the quadrant
// of the last point received before the data.
//
//   - z: the quadrant, 0 to 3.
func (r *DataRx) SetQuadrant(z int) { r.z = z & 3 }
