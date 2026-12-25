// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package v110 is V.110's rate adaption on a 64 kbit/s channel (an ISDN
// B-channel), a port of dsp/v110.cpp: a user rate of 600 to 38400 bit/s
// in frames of 80 bits at an intermediate rate of 8, 16, 32 or 64 kbit/s
// (RA1), that rate in the first 1, 2, 4 or 8 bits of each octet of the
// channel (RA2); 56000 bit/s in 7 bits of each octet, with no frames.
//
// A frame (V.110 5.1.2.1) has octet 0 all zeros, then nine octets that
// each start with a one (the alignment pattern). They carry 48 D bits
// (the user's), E1 to E7 (E1 to E3 tell the user rate in its
// intermediate rate) and the status bits S and X (0 is ON). The first
// bit of an octet of the channel is its most significant (I.460, RFC
// 4040). User rates under 4800 repeat each bit (Table 6a-c). 7200, 14400
// and 28800 (N x 3600), and 12000 and 24000 (N x 12000), keep some D
// bits as fill (Table 6d, 6f). 300 bit/s (asynchronous) goes on 600 with
// each bit twice.
package v110

// Fill is how the bits of a user rate fill the 48 D bits of a frame.
type Fill int

// The fills.
const (
	Repeat  Fill = iota // each bit Rate.Repeat times (600 to 4800)
	Nx3600              // 36 of them, Table 6d
	Nx12000             // 30 of them, Table 6f
	Octet56             // 56000: no frames, 7 bits an octet
)

// Rate is a user rate of V.110.
type Rate struct {
	User     int  // the rate that the link sees
	IR       int  // the intermediate rate (64000 for 56000, which has no frames)
	E123     byte // E1, E2, E3 in bits 0, 1, 2
	Fill     Fill
	Repeat   int // (Repeat) the copies of each D bit
	UserBits int // the user's bits in a frame
}

// E1-E3 (Table 5/V.110), E1 in bit 0.
const (
	e600     = 0x1
	e1200    = 0x2
	e2400    = 0x3
	eNx4800  = 0x6
	eNx3600  = 0x5
	eNx12000 = 0x4
)

// rates are the user rates of V.110.
var rates = [...]Rate{
	{300, 8000, e600, Repeat, 16, 3},
	{600, 8000, e600, Repeat, 8, 6},
	{1200, 8000, e1200, Repeat, 4, 12},
	{2400, 8000, e2400, Repeat, 2, 24},
	{4800, 8000, eNx4800, Repeat, 1, 48},
	{7200, 16000, eNx3600, Nx3600, 1, 36},
	{9600, 16000, eNx4800, Repeat, 1, 48},
	{12000, 32000, eNx12000, Nx12000, 1, 30},
	{14400, 32000, eNx3600, Nx3600, 1, 36},
	{19200, 32000, eNx4800, Repeat, 1, 48},
	{24000, 64000, eNx12000, Nx12000, 1, 30},
	{28800, 64000, eNx3600, Nx3600, 1, 36},
	{38400, 64000, eNx4800, Repeat, 1, 48},
	{56000, 64000, 0, Octet56, 1, 0},
}

// masks tell which of the 48 D bits carry the user's (1) and which are
// fill (0), for each fill.
var masks = func() (m [3][48]byte) {
	// runs of user bits and of fill in turn, the user's first
	runs := [3][]int{
		{48},
		{10, 2, 2, 2, 2, 2, 14, 2, 2, 2, 2, 2, 4},
		{10, 2, 2, 2, 2, 2, 1, 3, 10, 2, 2, 2, 2, 2, 1, 3},
	}
	for f, r := range runs {
		at := 0
		for i, n := range r {
			for k := 0; k < n && at < 48; k++ {
				m[f][at] = byte(1 - i&1)
				at++
			}
		}
	}
	return m
}()

// ByUser returns the rate of a user rate, nil when V.110 has none.
func ByUser(user int) *Rate {
	for i := range rates {
		if rates[i].User == user {
			return &rates[i]
		}
	}
	return nil
}

// Found returns the rate whose frames come at the intermediate rate ir
// with E1-E3 e123 (300 bit/s is never found: its frames are 600's), nil
// for none.
func Found(ir int, e123 byte) *Rate {
	for i := range rates {
		r := &rates[i]
		if r.IR == ir && r.E123 == e123 && r.User != 300 && r.Fill != Octet56 {
			return r
		}
	}
	return nil
}

// Frame is the fields of one frame.
type Frame struct {
	D [48]byte
	E [7]byte // E1 .. E7
	S byte    // S1, S3, S4, S6, S8, S9: 0 when all ON
	X byte    // X: 0 when both ON
}

// Bits writes the 80 bits of the frame f into b, the first sent first.
// Octets 1 to 9 have a one, then 6 D bits and S or X; octet 5 has E1-E7.
func (f *Frame) Bits(b *[80]byte) {
	sx := [10]int{0, 1, 2, 1, 1, 0, 1, 2, 1, 1}
	clear(b[:8])
	d := 0
	for o := 1; o < 10; o++ {
		p := b[o*8 : o*8+8]
		p[0] = 1
		if o == 5 {
			copy(p[1:], f.E[:])
			continue
		}
		copy(p[1:7], f.D[d:d+6])
		d += 6
		p[7] = f.S
		if sx[o] == 2 {
			p[7] = f.X
		}
	}
}

// Adapt puts the user's bits in frames and takes them out (Tables 6a
// to 6f).
type Adapt struct {
	rate  *Rate
	count int // the frames made, modulo 4
}

// Init starts the adaption of the rate r, its frames counted from 0.
func (a *Adapt) Init(r *Rate) { *a = Adapt{rate: r} }

// mask returns the use of the D bits of the rate.
func (a *Adapt) mask() *[48]byte {
	switch a.rate.Fill {
	case Nx3600:
		return &masks[1]
	case Nx12000:
		return &masks[2]
	}
	return &masks[0]
}

// ToFrame makes the next frame f: its D bits and E1-E3 from
// Rate.UserBits bits of user, E4-E6 ones, E7 one but 0 in each fourth
// frame at 600 bit/s (the multiframe of Table 5/V.110, Note 2).
func (a *Adapt) ToFrame(f *Frame, user []byte) {
	m := a.mask()
	u := 0
	for i := range f.D {
		switch {
		case a.rate.Fill == Repeat:
			f.D[i] = user[i/a.rate.Repeat]
		case m[i] != 0:
			f.D[i] = user[u]
			u++
		default:
			f.D[i] = 1
		}
	}
	for i := range 3 {
		f.E[i] = a.rate.E123 >> i & 1
	}
	for i := 3; i < 7; i++ {
		f.E[i] = 1
	}
	if a.rate.E123 == e600 && a.count == 3 {
		f.E[6] = 0
	}
	a.count = (a.count + 1) & 3
}

// FromFrame takes the user's bits of f into user (Rate.UserBits of
// them, the first copy of each repeated one).
func (a *Adapt) FromFrame(user []byte, f *Frame) {
	if a.rate.Fill == Repeat {
		for i := range a.rate.UserBits {
			user[i] = f.D[i*a.rate.Repeat]
		}
		return
	}
	m := a.mask()
	u := 0
	for i := range f.D {
		if m[i] != 0 {
			user[u] = f.D[i]
			u++
		}
	}
}

// Sync finds frames in the bits of an intermediate rate (V.110 5.1.2.3,
// 5.1.2.4): in sync after three good alignment patterns in a row, out of
// sync after three bad ones in a row.
type Sync struct {
	win       [80]byte // the last 80 bits, the oldest at head
	head      int
	filled    int
	phase     int // bits since the end of the last frame; -1: hunting
	good, bad int
	synced    bool
	frame     Frame
}

// Init starts the hunt, with nothing seen.
func (s *Sync) Init() { *s = Sync{phase: -1} }

// Synced tells that frames are found.
func (s *Sync) Synced() bool { return s.synced }

// Frame returns the last frame that Put ended.
func (s *Sync) Frame() *Frame { return &s.frame }

// aligned tells that the last 80 bits are eight zeros, then a one in
// each eighth bit.
func (s *Sync) aligned() bool {
	for i := range 80 {
		b := s.win[(s.head+i)%80]
		if i < 8 && b != 0 || i >= 8 && i%8 == 0 && b != 1 {
			return false
		}
	}
	return true
}

// decode takes the fields of the last 80 bits into the frame.
func (s *Sync) decode() {
	var b [80]byte
	for i := range b {
		b[i] = s.win[(s.head+i)%80]
	}
	d := 0
	var sb, xb byte
	for o := 1; o < 10; o++ {
		p := b[o*8 : o*8+8]
		if o == 5 {
			copy(s.frame.E[:], p[1:])
			continue
		}
		copy(s.frame.D[d:d+6], p[1:7])
		d += 6
		if o == 2 || o == 7 {
			xb |= p[7]
		} else {
			sb |= p[7]
		}
	}
	s.frame.S, s.frame.X = sb, xb
}

// Put takes one bit. It tells that the bit ends a frame in sync
// (Frame).
func (s *Sync) Put(bit byte) bool {
	s.win[s.head] = bit & 1
	s.head = (s.head + 1) % 80
	if s.filled < 80 {
		if s.filled++; s.filled < 80 {
			return false
		}
	}
	if s.phase < 0 {
		// hunting: a pattern starts the count of good ones
		if s.aligned() {
			s.phase, s.good, s.bad = 0, 1, 0
		}
		return false
	}
	if s.phase++; s.phase < 80 {
		return false
	}
	s.phase = 0
	switch {
	case s.aligned():
		s.bad = 0
		if !s.synced {
			if s.good++; s.good >= 3 {
				s.synced = true
			}
		}
	case !s.synced:
		// not three in a row: hunt again from here
		s.phase, s.good = -1, 0
		return false
	default:
		if s.bad++; s.bad >= 3 {
			s.synced, s.phase, s.good, s.bad = false, -1, 0, 0
			return false
		}
	}
	if !s.synced {
		return false
	}
	s.decode()
	return true
}

// RA2Octet returns the first k bits of b (k 1, 2, 4 or 8) in an octet,
// the first sent in the most significant bit, the rest ones (RA2).
func RA2Octet(b []byte, k int) byte {
	o := byte(0xff)
	for i := range k {
		if b[i] == 0 {
			o &^= 0x80 >> i
		}
	}
	return o
}
