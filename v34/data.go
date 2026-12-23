// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

import (
	"math"
	"sync"

	"github.com/D-Modem/dmodem-go/dsp"
)

// syncPattern is 0x5FEE, least significant bit first: the superframe
// inversions of Y0 (9.6.3.4/V.34).
var syncPattern = [16]int{0, 1, 1, 1, 0, 1, 1, 1, 1, 1, 1, 1, 1, 0, 1, 0}

// TB is the decoding delay of the Viterbi decoder, in 4D symbols.
const TB = 32

// Nonlinear is the non-linear encoder (9.7/V.34) on a point s in units
// of the training points (mean energy 2): x'(n) = (1 + z/6 + z^2/120)
// x(n), with z = theta |x(n)|^2 over the mean energy.
func Nonlinear(s dsp.Cplx, theta float32) dsp.Cplx {
	z := theta * (s.Re*s.Re + s.Im*s.Im) / 2
	return s.Scale(1 + z/6 + z*z/120)
}

// NonlinearInv is the inverse of Nonlinear. The gain depends on |x|
// alone, so it finds the magnitude r with r phi(r) = |w| by Newton's
// method; the direction is that of w.
func NonlinearInv(w dsp.Cplx, theta float32) dsp.Cplx {
	m := math.Sqrt(float64(w.Re)*float64(w.Re) + float64(w.Im)*float64(w.Im))
	a, r := float64(theta)/2.0, m
	if m <= 0 || theta <= 0 {
		return w
	}
	for i := 0; i < 8; i++ {
		r2 := r * r
		f := r*(1+a*r2/6+a*a*r2*r2/120) - m
		df := 1 + a*r2/2 + a*a*r2*r2/24
		r -= f / df
		if math.Abs(f) < 1e-9 {
			break
		}
	}
	return w.Scale(float32(r / m))
}

// sframe is the superframe state that the transmitter and the receiver
// share: the 4D symbols in the half data frame, and the place in the
// sync pattern.
type sframe struct {
	half, pat, v0 int
}

// start sets the pattern at its bit 2J - 2, for the first 4D symbol of
// the data signal.
func (s *sframe) start(j int) {
	s.half = 0
	s.pat = 2*j - 2
	s.v0 = 0
	if s.pat >= 0 { // (V.FC has no superframes: J is 0)
		s.v0 = syncPattern[s.pat]
	}
}

// next moves on by one 4D symbol: v0 inverts the first 4D symbol of
// each half data frame.
func (s *sframe) next(p *Params) {
	s.half++
	if s.half >= 2*p.P {
		s.half = 0
		s.pat++
		if s.pat >= 2*p.J {
			s.pat = 0
		}
		s.v0 = syncPattern[s.pat]
	} else {
		s.v0 = 0
	}
}

// frameSize returns the bits and shell mapping bits of the next mapping
// frame: a low frame has one bit less (8.2/V.34). sbc is the switching
// counter.
func (p *Params) frameSize(sbc *int) (bb, kk int) {
	bb, kk = p.B, p.K
	*sbc += p.R
	if *sbc >= p.P {
		*sbc -= p.P
	} else if bb > 12 {
		bb--
		kk--
	}
	return bb, kk
}

// auxFrame tells whether the auxiliary channel has a bit in the next
// mapping frame (8.3/V.34). abc is the multiplexing counter.
func (p *Params) auxFrame(abc *int) bool {
	if !p.Aux {
		return false
	}
	*abc += p.W
	if *abc >= p.P {
		*abc -= p.P
		return true
	}
	return false
}

// DataTx is the transmitter of the data mode: framing, shell mapping,
// differential encoding, the trellis code, superframe sync, the
// precoder and the non-linear encoder.
type DataTx struct {
	P Params
	// Get fills its argument with the next data bits. With no Get,
	// the data is ones.
	Get func(bits []byte)
	// AuxGet returns the next bit of the auxiliary channel. With no
	// AuxGet, ones (an idle channel).
	AuxGet func() int
	// B1Left is the mapping frames of B1 still to send: ones in place
	// of the data.
	B1Left int
	sbc    int
	abc    int
	z      int
	state  int
	sf     sframe
	pc     precoder
	sym    [8]dsp.Cplx
	bits   [maxB]byte // the frame's bits (here, as Get would move them to the heap)
	pos    int
	vfcSh  int
}

// Init starts the transmitter with the parameters p: the differential,
// trellis and precoder states from zero, the superframe pattern from
// its bit 2J - 2, and a new mapping frame at the first symbol.
func (t *DataTx) Init(p *Params) {
	get, aux := t.Get, t.AuxGet
	*t = DataTx{P: *p, Get: get, AuxGet: aux}
	t.sf.start(p.J)
	t.pos = 8
	// V.FC: its first frame is a short one.
	if p.vfcPat != 0 {
		t.vfcSh = 1
	}
}

// frameBits fills bits with the next data bits: ones while B1 has
// frames to send.
func (t *DataTx) frameBits(bits []byte) {
	for i := range bits {
		bits[i] = 1
	}
	if t.B1Left <= 0 && t.Get != nil {
		t.Get(bits)
	}
}

// encodeFrame makes the 8 symbols of the next mapping frame (section
// 9/V.34) from its scrambled bits.
//
//   - scr: the scrambler's register.
//   - tap: the scrambler's tap (dsp.ScrGPC or dsp.ScrGPA).
func (t *DataTx) encodeFrame(scr *uint32, tap int) {
	p := &t.P
	bits := &t.bits
	var m [8]int
	var ib [4]int
	var qb [8]int
	bb, kk := p.frameSize(&t.sbc)
	// An auxiliary channel bit in I1(i,0) of this frame (8.3/V.34): one
	// primary channel bit less, the auxiliary bit not scrambled.
	if p.auxFrame(&t.abc) {
		t.frameBits(bits[:bb-1])
		for i := 0; i < bb-1; i++ {
			bits[i] = byte(dsp.Scramble(scr, tap, int(bits[i])))
		}
		copy(bits[kk+1:bb], bits[kk:bb-1])
		bits[kk] = 1
		if t.AuxGet != nil {
			bits[kk] = byte(t.AuxGet() & 1)
		}
	} else {
		t.frameBits(bits[:bb])
		for i := 0; i < bb; i++ {
			bits[i] = byte(dsp.Scramble(scr, tap, int(bits[i])))
		}
	}
	if t.B1Left > 0 {
		t.B1Left--
	}
	n := 0
	if p.K != 0 {
		var r0 uint32
		for i := 0; i < kk; i++ {
			r0 |= uint32(bits[n]) << i
			n++
		}
		for i := 0; i < 4; i++ {
			ib[i] = int(bits[n]) | int(bits[n+1])<<1 | int(bits[n+2])<<2
			n += 3
			for j := 0; j < 2; j++ {
				v := 0
				for k := 0; k < p.Q; k++ {
					v |= int(bits[n]) << k
					n++
				}
				qb[2*i+j] = v
			}
		}
		m = p.ShellMap(r0)
	} else {
		// 9.3.2/V.34: 3 I bits in the first b - 8 4D symbols, 2 in the
		// others.
		for i := 0; i < 4; i++ {
			ib[i] = int(bits[n]) | int(bits[n+1])<<1
			n += 2
			if i < bb-8 {
				ib[i] |= int(bits[n]) << 2
				n++
			}
		}
	}
	for i := 0; i < 4; i++ {
		var lab [2]int
		u0, c0 := 0, 0
		t.z = (t.z + ib[i]>>1) & 3
		// In the order of Table 11/V.34.
		for k := 0; k < 2; k++ {
			v := quarter[m[2*i+k]<<p.Q+qb[2*i+k]]
			rot := t.z
			if k == 1 {
				c0 ^= t.pc.cParity()
				u0 = (t.state ^ t.sf.v0 ^ c0) & 1
				rot = t.z + 2*(ib[i]&1) + u0
			} else {
				c0 = t.pc.cParity()
			}
			x, y := rotate(int(v[0]), int(v[1]), rot)
			s := &t.sym[2*i+k]
			if p.Precode {
				px, py := t.pc.p[0], t.pc.p[1]
				// y(n) = u(n) + c(n)
				x += int(t.pc.c[0])
				y += int(t.pc.c[1])
				p.push(&t.pc, x, y)
				*s = dsp.Cplx{Re: p.G * (float32(x) - float32(px)/128.0),
					Im: p.G * (float32(y) - float32(py)/128.0)}
			} else {
				*s = dsp.Cplx{Re: p.G * float32(x), Im: p.G * float32(y)}
			}
			if p.Theta > 0 {
				*s = Nonlinear(*s, p.Theta).Scale(p.NLGain)
			}
			lab[k] = SubsetLabel(x, y)
		}
		t.state = TrellisNext(p.States, t.state, ConvIn(lab[0], lab[1]))
		t.sf.next(p)
	}
}

// Symbol returns the next data symbol, in units of the training
// points; a new mapping frame comes every 8 symbols.
//
//   - scr: the scrambler's register.
//   - tap: the scrambler's tap (dsp.ScrGPC or dsp.ScrGPA).
func (t *DataTx) Symbol(scr *uint32, tap int) dsp.Cplx {
	if t.pos >= 8 {
		if t.P.VFC {
			t.vfcFrame(scr, tap)
		} else {
			t.encodeFrame(scr, tap)
		}
		t.pos = 0
	}
	t.pos++
	return t.sym[t.pos-1]
}

// lookup holds rotation << 9 | index of each odd point with |x|, |y| <=
// 45, by ((x + 45) / 2, (y + 45) / 2); -1 where there is none.
var (
	lookup     [46][46]int16
	lookupOnce sync.Once
)

// makeLookup fills lookup from the quarter superconstellation and its
// rotations.
func makeLookup() {
	for i := range lookup {
		for j := range lookup[i] {
			lookup[i][j] = -1
		}
	}
	for i := 0; i < 416; i++ {
		for k := 0; k < 4; k++ {
			x, y := rotate(int(quarter[i][0]), int(quarter[i][1]), k)
			lookup[(x+45)/2][(y+45)/2] = int16(k<<9 | i)
		}
	}
}

// lookupAt returns the lookup entry of (x, y), or -1 outside the
// superconstellation.
func lookupAt(x, y int) int {
	if x < -45 || x > 45 || y < -45 || y > 45 {
		return -1
	}
	return int(lookup[(x+45)/2][(y+45)/2])
}

// Decide returns the nearest point of the constellation in use to z (in
// units of the training points): its rotation << 9 | index, and its
// coordinates.
func (p *Params) Decide(z dsp.Cplx) (e, px, py int) {
	u, v := z.Re/p.G, z.Im/p.G
	best := float32(1e9)
	x0 := 2*int(math.Floor(float64(u/2))) + 1
	y0 := 2*int(math.Floor(float64(v/2))) + 1
	lim := p.M << p.Q
	e = -1
	for dx := -2; dx <= 2; dx += 2 {
		for dy := -2; dy <= 2; dy += 2 {
			x, y := x0+dx, y0+dy
			l := lookupAt(x, y)
			if l < 0 || l&511 >= lim {
				continue
			}
			fx, fy := u-float32(x), v-float32(y)
			if dd := fx*fx + fy*fy; dd < best {
				best, e, px, py = dd, l, x, y
			}
		}
	}
	if e < 0 {
		// Far outside: the outermost points nearby.
		s := 45 / max(float32(math.Abs(float64(u))), float32(math.Abs(float64(v))))
		if s < 1 {
			return p.Decide(dsp.Cplx{Re: z.Re * s * 0.9, Im: z.Im * s * 0.9})
		}
		return 0, 1, 1
	}
	return e, px, py
}

// subsetCosets holds, for each 2D subset label, the two residues (x mod
// 8, y mod 8) of its points.
var subsetCosets = func() (c struct{ rx, ry [8][2]int }) {
	var n [8]int
	for i := 0; i < 16; i++ {
		l := subsetTab[i]
		c.rx[l][n[l]] = 2*(i%4) + 1
		c.ry[l][n[l]] = 2*(i/4) + 1
		n[l]++
	}
	return c
}()

// cosetNearest returns the point of residue r (mod 8) nearest to u: the
// lower of two at the same distance.
func cosetNearest(u float32, r int) int {
	return r + 8*int(float32(math.Ceil(float64((u-float32(r))/8-0.5))))
}

// subsetCosetsNearest finds the nearest point of each 2D subset to (u,
// v): the nearer of the nearest points of its two residues. valid tells
// whether a point is in use. It returns false when one of the 16 is not
// (the caller then searches).
func subsetCosetsNearest(u, v float32, valid func(x, y int) bool, dist *[8]float32, pt *[8]int32) bool {
	var px, py [8][2]int
	for i := 0; i < 8; i++ {
		for j := 0; j < 2; j++ {
			px[i][j] = cosetNearest(u, subsetCosets.rx[i][j])
			py[i][j] = cosetNearest(v, subsetCosets.ry[i][j])
			if !valid(px[i][j], py[i][j]) {
				return false
			}
		}
	}
	for i := 0; i < 8; i++ {
		ax, ay := u-float32(px[i][0]), v-float32(py[i][0])
		bx, by := u-float32(px[i][1]), v-float32(py[i][1])
		d0, d1 := ax*ax+ay*ay, bx*bx+by*by
		// On a tie, the first in the search's order: x, then y.
		first0 := px[i][0] < px[i][1] || (px[i][0] == px[i][1] && py[i][0] < py[i][1])
		k := 1
		if d0 < d1 || (d0 == d1 && first0) {
			k = 0
		}
		dist[i] = d1
		if k == 0 {
			dist[i] = d0
		}
		pt[i] = pack(px[i][k], py[i][k])
	}
	return true
}

// SubsetNearestGrid finds the nearest point of each 2D subset to (u, v)
// on the grid of odd coordinates up to lim, from the residues of the
// subsets. It returns false when a point that it needs is past lim.
func SubsetNearestGrid(u, v float32, lim int, dist *[8]float32, pt *[8]int32) bool {
	x0 := 2*int(math.Floor(float64(u/2))) + 1
	y0 := 2*int(math.Floor(float64(v/2))) + 1
	if x0 < -lim+6 || x0 > lim-6 || y0 < -lim+6 || y0 > lim-6 {
		return false
	}
	return subsetCosetsNearest(u, v, func(x, y int) bool {
		return x >= -lim && x <= lim && y >= -lim && y <= lim
	}, dist, pt)
}

// subsetPoints finds the nearest point of each 2D subset to (u, v) (in
// units of the grid): among the points in use, or with precoding on the
// whole grid.
func (p *Params) subsetPoints(u, v float32, dist *[8]float32, pt *[8]int32) {
	x0 := 2*int(math.Floor(float64(u/2))) + 1
	y0 := 2*int(math.Floor(float64(v/2))) + 1
	lim, edge := p.M<<p.Q, 45
	if p.Precode {
		edge = 261
	}
	inUse := func(x, y int) bool {
		if p.Precode {
			return true
		}
		l := lookupAt(x, y)
		return l >= 0 && l&511 < lim
	}
	// Inside: each subset's nearest point is the nearer of the nearest
	// points of its two residues, if all of them are in use.
	if x0 >= -edge+6 && x0 <= edge-6 && y0 >= -edge+6 && y0 <= edge-6 &&
		subsetCosetsNearest(u, v, inUse, dist, pt) {
		return
	}
	// Outside: a search from the edge.
	x0 = min(max(x0, -edge), edge)
	y0 = min(max(y0, -edge), edge)
	for i := 0; i < 8; i++ {
		dist[i] = 1e30
		pt[i] = pack(1, 1)
	}
	for dx := -6; dx <= 6; dx += 2 {
		for dy := -6; dy <= 6; dy += 2 {
			x, y := x0+dx, y0+dy
			if !inUse(x, y) {
				continue
			}
			l := SubsetLabel(x, y)
			fx, fy := u-float32(x), v-float32(y)
			if dd := fx*fx + fy*fy; dd < dist[l] {
				dist[l] = dd
				pt[l] = pack(x, y)
			}
		}
	}
}

// DataRx is the receiver of the data mode: the Viterbi decoder,
// superframe sync, the precoder's copy, the differential decoder,
// shell demapping and descrambling.
type DataRx struct {
	P Params
	// Put takes the received data bits.
	Put func(bits []byte)
	// AuxPut takes a received bit of the auxiliary channel.
	AuxPut func(bit int)
	// B1Left is the mapping frames of B1 still to come: ones go to Put,
	// whatever they decode to.
	B1Left int
	sbc    int
	abc    int
	z      int
	e      [8]int // rotation << 9 | point index (V.FC: z << 9 | index)
	pos    int
	vit    *Viterbi4d
	sf     sframe
	half2  bool // the first 2D symbol of a 4D one is in da, ca
	da     [8]float32
	ca     [8]int32
	pc     precoder
	vvit   *vfcViterbi
	vfcSh  int
	bits   [maxB]byte // the frame's bits (here, as Put would move them to the heap)
}

// Init starts the receiver with the parameters p (those of the
// remote's transmitter).
func (r *DataRx) Init(p *Params) {
	put, aux, vit, vvit := r.Put, r.AuxPut, r.vit, r.vvit
	*r = DataRx{P: *p, Put: put, AuxPut: aux, vit: vit, vvit: vvit}
	lookupOnce.Do(makeLookup)
	if r.vit == nil {
		r.vit = NewViterbi4d(TB)
	}
	if r.vvit == nil {
		r.vvit = newVFCViterbi(TB)
	}
	r.ViterbiInit()
	if p.vfcPat != 0 {
		r.vfcSh = 1
	}
	r.vvit.init()
}

// ViterbiInit starts the Viterbi decoder and the superframe pattern
// again, as at the start of the data signal. The encoder starts at
// state 0, but a receiver turned by 90, 180 or 270 degrees sees the
// code sequence of another start state: the decoder starts from any.
func (r *DataRx) ViterbiInit() {
	r.vit.Init(-1)
	r.sf.start(r.P.J)
}

// decodeFrame sends the bits of the mapping frame of the 8 decided
// points in e to Put: shell demapping, the differential decoding of the
// rotations, and descrambling.
func (r *DataRx) decodeFrame(scr *uint32, tap int) {
	p := &r.P
	bits := &r.bits
	var m [8]int
	n := 0
	bb, kk := p.frameSize(&r.sbc)
	for i := 0; i < 8; i++ {
		m[i] = (r.e[i] & 511) >> p.Q
	}
	if p.K != 0 {
		r0 := p.ShellDemap(&m)
		for i := 0; i < kk; i++ {
			bits[n] = byte(r0>>i) & 1
			n++
		}
	}
	for i := 0; i < 4; i++ {
		re, ro := r.e[2*i]>>9, r.e[2*i+1]>>9
		i32, rel := (re-r.z)&3, (ro-re)&3
		r.z = re
		bits[n], bits[n+1] = byte(rel>>1), byte(i32&1)
		n += 2
		if p.K != 0 || i < bb-8 {
			bits[n] = byte(i32 >> 1)
			n++
		}
		for j := 0; j < 2 && p.K != 0; j++ {
			v := r.e[2*i+j] & (1<<p.Q - 1)
			for k := 0; k < p.Q; k++ {
				bits[n] = byte(v>>k) & 1
				n++
			}
		}
	}
	// The auxiliary channel's bit in I1(i,0) (8.3/V.34): out of the
	// primary channel's bits, not scrambled.
	if p.auxFrame(&r.abc) {
		if r.AuxPut != nil {
			r.AuxPut(int(bits[kk]))
		}
		copy(bits[kk:n-1], bits[kk+1:n])
		n--
	}
	for i := 0; i < n; i++ {
		bits[i] = byte(dsp.Descramble(scr, tap, int(bits[i])))
	}
	// B1 is ones (10.1.3.10/V.34): the first frames' bits as the
	// remote's change to data left them.
	if r.B1Left > 0 {
		r.B1Left--
		for i := 0; i < n; i++ {
			bits[i] = 1
		}
	}
	if r.Put != nil {
		r.Put(bits[:n])
	}
}

// point takes a decided channel output point y(n). With precoding it
// takes u(n) = y(n) - c(n), as the transmitter's precoder had it.
func (r *DataRx) point(pt int32, scr *uint32, tap int) {
	x, y := unpack(pt)
	if r.P.Precode {
		cx, cy := int(r.pc.c[0]), int(r.pc.c[1])
		r.P.push(&r.pc, x, y)
		x, y = int(int16(x-cx)), int(int16(y-cy))
	}
	r.e[r.pos] = max(lookupAt(x, y), 0)
	r.pos++
	if r.pos == 8 {
		r.decodeFrame(scr, tap)
		r.pos = 0
	}
}

// Symbol takes the equalized symbol z, in units of the training points
// (with precoding: equalized to 1 + H(z)). It returns the tentative
// decision, for the adaptation of the equalizer.
//
//   - scr: the descrambler's register.
//   - tap: the remote's scrambler tap.
func (r *DataRx) Symbol(z dsp.Cplx, scr *uint32, tap int) dsp.Cplx {
	p := &r.P
	if p.VFC {
		return r.vfcSymbol(z, scr, tap)
	}
	u, v := z.Re/p.G, z.Im/p.G
	var ret dsp.Cplx
	if p.Precode {
		// z is y(n) plus noise: the nearest point of the grid.
		yu := 2*float32(math.Floor(float64(u/2))) + 1
		yv := 2*float32(math.Floor(float64(v/2))) + 1
		yu = min(max(yu, -261), 261)
		yv = min(max(yv, -261), 261)
		ret = dsp.Cplx{Re: p.G * yu, Im: p.G * yv}
	} else {
		_, x, y := p.Decide(z)
		ret = dsp.Cplx{Re: p.G * float32(x), Im: p.G * float32(y)}
	}
	if !r.half2 {
		p.subsetPoints(u, v, &r.da, &r.ca)
		r.half2 = true
		return ret
	}
	var db [8]float32
	var cb [8]int32
	p.subsetPoints(u, v, &db, &cb)
	r.half2 = false
	out, got := r.vit.Step(p.States, r.sf.v0, &r.da, &r.ca, &db, &cb)
	// The superframe inversions, as the transmitter.
	r.sf.next(p)
	if got {
		r.point(out[0], scr, tap)
		r.point(out[1], scr, tap)
	}
	return ret
}
