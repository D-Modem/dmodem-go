// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// V.91 (05/99): two digital modems on a 4-wire digital connection (here
// two D-Modems on a G.711 call), PCM both ways at 28 000 to 62 667
// bit/s. A port of dsp/v91.cpp.
//
// Both modems run the same start-up after V.8 (8.2.1/V.91), and both
// always ask for the default DIL (Table 5/V.91):
//
//	Ez     24 times -Ucode 66
//	INFO   62 bits, coded differentially into the signs of Ucode 66,
//	       again and again; INFO' (bit 28) once the remote's INFO is in
//	Eu     12 zeros as INFO: the default DIL follows, its first symbol
//	       is data frame interval 0
//	J      when the remote asks for a DIL of its own (Table 12/V.90),
//	       then PHIL (scrambled ones) and Em (12 scrambled zeros) as
//	       Eu: we send the DIL that it asks for
//	DIL    as 8.4.1/V.90
//	SCR    scrambled ones, until the remote's DIL is analysed
//	CP     our constellations (Table 4/V.91, the layout of CP in V.90),
//	       CP' once the remote's is in, then Es (12 scrambled zeros)
//	       and B1 (two data frames of ones)
//	data   the V.90 encoder with Sr = 0 and S = 6: K bits through the
//	       modulus encoder, 6 sign bits coded differentially
//
// The receiver learns from the remote's DIL which codes come through,
// and how (robbed bits, a pad or another G.711 law on the way show
// there). The codes that arrive distinguishable, with both signs, are
// the constellation that it asks for in CP. The received values decode
// data by their nearest DIL value. We never ask for or grant the
// transparent mode: through a 16-bit linear interface the mu-law codes
// +0 and -0 are one.

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/g711"
)

const (
	v91InfoUcode = 66   // INFO, J, PHIL, SCR, CP: its sign
	v91InfoBits  = 62   // the bits of INFO
	v91CPMax     = 1024 // the most bits of our CP
)

// v91ms returns the symbols of ms milliseconds.
func v91ms(ms int) int { return ms * 8 }

// The events of V91.Sample.
const (
	V91None    = iota
	V91Connect // data mode both ways, the first time
	V91Escape  // go to V.34 phase 2 (8.3/V.91)
	V91Fail    // cleardown, or a retrain that failed
)

// v91DefaultDIL returns the default DIL (Table 5/V.91).
func v91DefaultDIL() V90DilDesc {
	var d V90DilDesc
	d.N = 125
	d.LSP, d.LTP = 12, 12
	for i := range 12 {
		d.SP[i] = byte(int(0x0FC0)>>i) & 1
		d.TP[i] = byte(int(0x0FFF)>>i) & 1
	}
	for i := range 8 {
		d.H[i] = 1
	}
	// 124 0 123 1 122 2 ... 62
	for i := 0; i < 125; i++ {
		if i&1 != 0 {
			d.Ucode[i] = byte(i / 2)
		} else {
			d.Ucode[i] = byte(124 - i/2)
		}
	}
	return d
}

// v91DilWalk steps through the symbols of a DIL (8.4.1/V.90): the
// segment and the symbol in it. The transmitter of a DIL and the
// receiver that records it share it.
type v91DilWalk struct {
	seg, k int
}

// at returns the code and the sign (1: positive) of the next symbol of
// d, and steps on.
//
//   - d: the DIL.
func (w *v91DilWalk) at(d *V90DilDesc) (code int, pos bool) {
	u := int(d.Ucode[w.seg])
	c := u >> 4
	code = d.Ref[c]
	if d.TP[w.k%d.LTP] != 0 {
		code = u
	}
	pos = d.SP[w.k%d.LSP] != 0
	if w.k++; w.k >= (d.H[c]+1)*6 {
		w.k = 0
		w.seg++
	}
	return code, pos
}

//
// The data mode encoder and decoder
//

// V91Enc is the data mode encoder of V.91 (5.4/V.90 with Sr = 0 and
// S = 6): K bits through the modulus encoder, 6 sign bits coded
// differentially.
type V91Enc struct {
	K     int
	M     [6]int
	ucode [6][128]byte // label -> Ucode, the largest first
	lin   *[128]int16
	scr   uint32
	last  int // the last sign
}

// Init sets the encoder up for the constellations of cp (the remote's
// CP). It returns false when they cannot carry K = D - 6 bits: the
// encoder then sends silence.
//
//   - cp: the remote's CP.
//   - D: the bits of a data frame.
//   - lin: the linear value of each Ucode.
func (e *V91Enc) Init(cp *V90Cp, D int, lin *[128]int16) bool {
	*e = V91Enc{lin: lin, M: [6]int{1, 1, 1, 1, 1, 1}}
	if !cp.Usable(D, 6) {
		return false
	}
	e.K = D - 6
	for i := range 6 {
		m := &cp.Mask[cp.Con[i]]
		e.M[i] = 0
		for u := 127; u >= 0; u-- {
			if m[u] != 0 {
				e.ucode[i][e.M[i]] = byte(u)
				e.M[i]++
			}
		}
	}
	return true
}

// Frame encodes a data frame of 6 linear values. All bits are
// scrambled, the control channel bits not.
//
//   - bits: the 6 sign bits, then the K bits; only the K bits with cc.
//   - cc: 6 control channel bits, or nil.
//   - out: the 6 values.
func (e *V91Enc) Frame(bits, cc []byte, out *[6]int16) {
	var d [48]byte
	S := 6
	if cc != nil {
		S = 0
	}
	for i := 0; i < S+e.K; i++ {
		d[i] = byte(dsp.Scramble(&e.scr, dsp.ScrGPC, int(bits[i])))
	}
	var r uint64
	for i := e.K - 1; i >= 0; i-- {
		r = r<<1 | uint64(d[S+i])
	}
	for i := range 6 {
		m := uint64(e.M[i])
		mag := e.lin[e.ucode[i][r%m]]
		r /= m
		// 5.4.5.1/V.90 with Sr = 0
		if cc != nil {
			e.last ^= int(cc[i])
		} else {
			e.last ^= int(d[i])
		}
		out[i] = signed(mag, e.last != 0)
	}
}

// V91Dec is the decoder for the constellations of our own CP.
type V91Dec struct {
	K      int
	M      [6]int
	label  [6][128]int // Ucode -> label, -1: none
	scr    uint32
	last   int
	Errors int // frames off the constellation
}

// Init sets the decoder up for the constellations of cp (our CP). It
// returns false when a constellation is empty.
//
//   - cp: our CP.
//   - D: the bits of a data frame.
func (d *V91Dec) Init(cp *V90Cp, D int) bool {
	*d = V91Dec{K: D - 6}
	for i := range 6 {
		m := &cp.Mask[cp.Con[i]]
		for u := 127; u >= 0; u-- {
			d.label[i][u] = -1
			if m[u] != 0 {
				d.label[i][u] = d.M[i]
				d.M[i]++
			}
		}
		if d.M[i] == 0 {
			return false
		}
	}
	return true
}

// Frame decodes a data frame. It returns the bits it wrote, or -1 for
// a frame that cannot be one (counted in Errors; its bits are still
// written).
//
//   - u, s: the Ucodes and the signs (1: positive) of the 6 symbols.
//   - bits: gets the bits (K + 6, or K with cc).
//   - cc: gets the 6 control channel bits, or nil.
func (d *V91Dec) Frame(u, s *[6]int, bits, cc []byte) int {
	var r uint64
	var db [48]byte
	S, bad := 6, false
	if cc != nil {
		S = 0
	}
	for i := 5; i >= 0; i-- {
		l := d.label[i][u[i]&127]
		if l < 0 {
			bad, l = true, 0
		}
		r = r*uint64(d.M[i]) + uint64(l)
	}
	if r>>d.K != 0 {
		bad = true
	}
	for i := range 6 {
		b := byte(s[i] ^ d.last)
		d.last = s[i]
		if cc != nil {
			cc[i] = b
		} else {
			db[i] = b
		}
	}
	for i := 0; i < d.K; i++ {
		db[S+i] = byte(r>>i) & 1
	}
	for i := 0; i < S+d.K; i++ {
		bits[i] = byte(dsp.Descramble(&d.scr, dsp.ScrGPC, int(db[i])))
	}
	if bad {
		d.Errors++
		return -1
	}
	return S + d.K
}

// V91Map is what the receiver learnt from the DIL: for each data frame
// interval, the received values of the codes that come through
// distinguishably.
type V91Map struct {
	n     [6]int
	val   [6][256]int16 // sorted
	ucode [6][256]byte
	sign  [6][256]byte
	ok    [6][128]byte // the usable Ucodes
}

// Decode returns the Ucode and the sign nearest to a received value,
// and its distance (1 << 20 when the interval has no codes). It uses a
// binary search in the sorted values.
//
//   - i: the data frame interval.
//   - x: the received value.
func (m *V91Map) Decode(i int, x int16) (u, s, dist int) {
	n := m.n[i]
	if n == 0 {
		return 0, 0, 1 << 20
	}
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi) / 2
		if m.val[i][mid] < x {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	b := lo
	if lo > 0 && abs(int(x)-int(m.val[i][lo-1])) < abs(int(m.val[i][lo])-int(x)) {
		b = lo - 1
	}
	return int(m.ucode[i][b]), int(m.sign[i][b]), abs(int(x) - int(m.val[i][b]))
}

// abs returns the magnitude of v.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

//
// The modem
//

// The segments of the transmitter.
const (
	v91TEz = iota
	v91TInfo
	v91TEu
	v91TPhil
	v91TEm
	v91TDil
	v91TScr
	v91TCP
	v91TEs
	v91TB1
	v91TData
)

// The stages of the receiver.
const (
	v91RInfo = iota
	v91RJ
	v91REm
	v91RDil
	v91RCP
	v91REs
	v91RB1
	v91RData
)

// V91Opts are the settings of V91 that only the tests change.
type V91Opts struct {
	// RetrainMs, when above 0, makes us retrain this far into the
	// data mode, once.
	RetrainMs int
	// Mute makes us send nothing (both modems then go to V.34).
	Mute bool
}

// V91 is the V.91 modem from the end of V.8 on, at 8000 Hz.
type V91 struct {
	law    g711.Law
	lin    [128]int16 // Ucode -> linear, ours
	caller bool
	wantCC bool // we ask for the control channel
	maxK   int  // the most bits we take (64 000 bit/s needs 42)
	opts   V91Opts
	leased bool // a 4-wire leased circuit (8.8/V.91): no V.8, no escape to V.34

	// GetBits and PutBits are the link's data bits; Logf the messages.
	GetBits func([]byte)
	PutBits func([]byte)
	Logf    func(format string, args ...any)

	n          int // symbols since the start
	phaseStart int // of the last INFO exchange
	// Connected tells that the data mode came up once.
	Connected  bool
	retraining bool
	retrainAt  int // our test retrain, in symbols
	// RetrainsLocal and RetrainsRemote count the retrains of each end.
	RetrainsLocal, RetrainsRemote int

	// transmitter
	tx          int
	tn          int    // symbols of the segment
	t           int    // the differential encoder: the last sign
	tscr        uint32 // PHIL, SCR, CP, Es
	tb          []byte // INFO or CP bits
	tbpos       int
	infoAckSent bool
	cpAckSent   bool
	dil         V90DilDesc // the DIL we send
	dw          v91DilWalk
	enc         V91Enc
	out         [6]int16
	opos        int
	tframes     int // data frames sent
	ccseq       [96]byte
	bits        [48]byte // a data frame's bits

	// receiver
	rx              int
	rk              int // symbols since the remote's Eu or Em
	rs              int // the last sign received
	rscr            uint32
	ib              [v91InfoBits]byte // the last bits, the oldest first
	sinceInfo       int
	zeros           int
	gotInfo         bool
	gotInfoAck      bool
	peerDefault     bool
	peerCC          bool
	peerAlaw        bool
	peerTransparent int
	haveJ           bool
	rdil            V90DilDesc // the DIL we ask for
	rw              v91DilWalk
	obs             [6][128][2]int16
	seen            [6][128][2]byte
	Map             V91Map
	cpTx            V90Cp // our CP: what the remote sends us
	// CpRx is the remote's CP: what we send.
	CpRx     V90Cp
	OurDrn   int // our CP's rate: (OurDrn + 20) * 8000 / 6 bit/s
	cpReady  bool
	fr       SyncFrames // J, then CP
	cpPad    int        // the fill after a CP frame still to come
	gotCP    bool
	gotCPAck bool
	gotEs    bool
	esn      int
	sync     uint32 // the last bits, the newest in bit 0
	dec      V91Dec
	ru, rsg  [6]int
	rpos     int
	bframes  int
	rframes  int
	errWin   int
	errN     int
	lastX    int16 // the last value received
	same     int   // how many in a row (in data mode)
}

// logf sends a message to Logf.
func (v *V91) logf(format string, args ...any) {
	if v.Logf != nil {
		v.Logf("v91: "+format, args...)
	}
}

// RateTx returns the rate we send at in bit/s.
func (v *V91) RateTx() int { return (v.CpRx.Drn + 20) * 8000 / 6 }

// RateRx returns the rate we receive at in bit/s.
func (v *V91) RateRx() int { return (v.OurDrn + 20) * 8000 / 6 }

// Init sets the modem up at the start of V.91 (after V.8).
//
//   - law: the network's G.711 law.
//   - caller: the calling side.
//   - maxK: the most bits through the modulus encoder (1 to 41; other
//     values mean 41).
//   - wantCC: we ask for the control channel.
//   - leased: a 4-wire leased circuit with no V.8 before (8.8/V.91):
//     INFO at once (8.2.1.2/V.91).
//   - opts: the test settings.
func (v *V91) Init(law g711.Law, caller bool, maxK int, wantCC, leased bool, opts V91Opts) {
	get, put, logf := v.GetBits, v.PutBits, v.Logf
	*v = V91{GetBits: get, PutBits: put, Logf: logf}
	v.law = law
	for i := range v.lin {
		v.lin[i] = V90UcodeLinear(law, i)
	}
	v.caller = caller
	v.maxK = 41
	if maxK > 0 && maxK <= 41 {
		v.maxK = maxK
	}
	v.wantCC = wantCC
	v.opts = opts
	v.rdil = v91DefaultDIL()
	// The control channel sequence (Table 3/V.91): no cleardown or
	// retrain asked for, no secondary channel; the CRC covers bits 0
	// to 77.
	b := make([]byte, 0, len(v.ccseq))
	for _, c := range "0111011111111010" {
		b = append(b, byte(c-'0'))
	}
	b = putBits(b, 0, 8+27+27)
	b = putBitsMSB(b, CRCBits(b[:78], 0xFFFF), 16)
	b = putBits(b, 0, 2)
	copy(v.ccseq[:], b)
	if opts.RetrainMs > 0 {
		v.retrainAt = v91ms(opts.RetrainMs)
	}
	v.leased = leased
	v.rx = v91RInfo
	// (Ez follows the silence of V.8; a leased circuit's start-up has
	// neither)
	if leased {
		v.txSegment(v91TInfo)
	} else {
		v.txSegment(v91TEz)
	}
	law1 := "mu-law"
	if law == g711.ALaw {
		law1 = "A-law"
	}
	v.logf("start, %s, %s, leased %v", side91(caller), law1, leased)
}

// side91 returns the name of the side for the log.
func side91(caller bool) string {
	if caller {
		return "caller"
	}
	return "answerer"
}

// bit returns 1 when on, else 0.
func bit(on bool) uint32 {
	if on {
		return 1
	}
	return 0
}

// makeInfo makes INFO (Table 6/V.91): the default DIL, our law.
//
//   - ack: INFO' (the remote's INFO is in).
func (v *V91) makeInfo(ack bool) {
	b := make([]byte, 0, v91InfoBits)
	b = putBits(b, 0xF, 4)
	b = putBits(b, 0x4E, 8) // 01110010 in time order
	b = putBits(b, 0, 14)
	b = putBits(b, 0, 1)                       // 26: the default DIL
	b = putBits(b, bit(v.wantCC), 1)           // 27: the control channel
	b = putBits(b, bit(ack), 1)                // 28
	b = putBits(b, 0, 4+5+1)                   // 33:37 no maximum power
	b = putBits(b, bit(v.law == g711.ALaw), 1) // 39
	b = putBits(b, 0, 2)                       // 40: no transparent mode
	b = putBitsMSB(b, CRCBits(b[12:], 0xFFFF), 16)
	v.tb = putBits(b, 0xF, 4)
	v.tbpos = 0
}

// makeCP makes our CP (Table 4/V.91) from cpTx, filled to whole data
// frames.
//
//   - ack: CP' (the remote's CP is in).
func (v *V91) makeCP(ack bool) {
	b := make([]byte, 0, v91CPMax)
	b = putBits(b, 0x1FFFF, 17)
	b = putBits(b, 0, 2) // 18: no transparent mode
	b = putBits(b, 1, 1) // 19
	b = putBits(b, uint32(v.OurDrn), 5)
	b = putBits(b, 0, 8)
	b = putBits(b, bit(ack), 1) // 33
	// 34:102 zeros and start bits
	b = putBits(b, 0, 103-len(b))
	for i := range 4 {
		b = putBits(b, uint32(v.cpTx.Con[i]), 4)
	}
	b = putBits(b, 0, 1)
	b = putBits(b, uint32(v.cpTx.Con[4]), 4)
	b = putBits(b, uint32(v.cpTx.Con[5]), 4)
	b = putBits(b, 0, 8) // 128:135
	for j := 0; j < v.cpTx.NCon; j++ {
		for c := range 8 {
			b = append(b, 0)
			b = append(b, v.cpTx.Mask[j][16*c:16*c+16]...)
		}
	}
	b = append(b, 0)
	b = appendFrameCRC(b)
	b = append(b, 0)
	for len(b)%6 != 0 {
		b = append(b, 0)
	}
	v.tb = b
	v.tbpos = 0
}

// txSegment starts the segment s of the transmitter, from its first
// symbol.
//
//   - s: the segment.
func (v *V91) txSegment(s int) {
	v.tx = s
	v.tn = 0
	switch s {
	case v91TInfo:
		v.t = 0
		v.makeInfo(false)
		v.infoAckSent = false
		v.phaseStart = v.n
	case v91TPhil, v91TScr:
		v.tscr = 0
		v.t = 0
	case v91TDil:
		v.dw = v91DilWalk{}
		if v.dil.N == 0 {
			v.txSegment(v91TScr)
			return
		}
	case v91TCP:
		v.makeCP(false)
		v.cpAckSent = false
	case v91TB1:
		v.opos = 6
	case v91TData:
		v.tframes = 0
	}
	v.logf("tx segment %d at %d", s, v.n)
}

// signSample returns a bit as the sign of Ucode 66, coded
// differentially.
//
//   - b: the bit.
func (v *V91) signSample(b int) int16 {
	v.t ^= b & 1
	return signed(v.lin[v91InfoUcode], v.t != 0)
}

// scrSample returns a bit scrambled (GPC), then as signSample.
//
//   - b: the bit.
func (v *V91) scrSample(b int) int16 {
	return v.signSample(dsp.Scramble(&v.tscr, dsp.ScrGPC, b))
}

// dilSample returns the next symbol of the DIL that the remote asked
// for (8.4.1/V.90); SCR follows it.
func (v *V91) dilSample() int16 {
	code, pos := v.dw.at(&v.dil)
	if v.dw.seg >= v.dil.N {
		v.txSegment(v91TScr)
	}
	return signed(v.lin[code], pos)
}

// dataFrame makes the next frame of B1 or of data into out.
func (v *V91) dataFrame() {
	if v.tx == v91TB1 && v.tn == 2 {
		v.txSegment(v91TData)
	}
	if v.tx == v91TB1 {
		for i := range v.bits {
			v.bits[i] = 1
		}
		v.tn++
		v.enc.Frame(v.bits[:], nil, &v.out)
		return
	}
	cc := v.peerCC && v.tframes%64 == 0
	nb := v.enc.K
	var c6 []byte
	if cc {
		c6 = make([]byte, 6)
		for i := range 6 {
			c6[i] = v.ccseq[(v.tframes/64*6+i)%96]
		}
	} else {
		nb += 6
	}
	if v.GetBits != nil {
		v.GetBits(v.bits[:nb])
	} else {
		for i := range nb {
			v.bits[i] = 1
		}
	}
	v.tframes++
	v.enc.Frame(v.bits[:], c6, &v.out)
}

// txSample returns the next linear sample to send. It goes on from
// segment to segment as the receiver's progress allows.
func (v *V91) txSample() int16 {
	var x int16
	switch v.tx {
	case v91TEz:
		x = -v.lin[v91InfoUcode]
		if v.tn++; v.tn == 24 {
			v.txSegment(v91TInfo)
		}
	case v91TInfo:
		x = v.signSample(int(v.tb[v.tbpos]))
		if v.tbpos++; v.tbpos == len(v.tb) {
			switch {
			case v.infoAckSent:
				// INFO' is out: the DIL that the remote asked for
				switch {
				case v.peerDefault:
					v.dil = v91DefaultDIL()
					v.txSegment(v91TEu)
				case v.haveJ:
					v.txSegment(v91TEm)
				default:
					v.txSegment(v91TPhil)
				}
			case v.gotInfo:
				v.makeInfo(true)
				v.infoAckSent = true
			default:
				v.tbpos = 0
			}
		}
	case v91TEu:
		x = v.signSample(0)
		if v.tn++; v.tn == 12 {
			v.txSegment(v91TDil)
		}
	case v91TPhil:
		x = v.scrSample(1)
		if v.haveJ {
			v.txSegment(v91TEm)
		}
	case v91TEm:
		x = v.scrSample(0)
		if v.tn++; v.tn == 12 {
			v.txSegment(v91TDil)
		}
	case v91TDil:
		x = v.dilSample()
	case v91TScr:
		x = v.scrSample(1)
		if v.tn++; v.tn%6 == 0 && v.cpReady {
			v.txSegment(v91TCP)
		}
	case v91TCP:
		x = v.scrSample(int(v.tb[v.tbpos]))
		if v.tbpos++; v.tbpos == len(v.tb) {
			v.tbpos = 0
			switch {
			case v.cpAckSent && (v.gotCPAck || v.gotEs):
				v.txSegment(v91TEs)
			case v.gotCP && !v.cpAckSent:
				v.makeCP(true)
				v.cpAckSent = true
			}
		}
	case v91TEs:
		x = v.scrSample(0)
		if v.tn++; v.tn == 12 {
			if !v.enc.Init(&v.CpRx, v.CpRx.Drn+20, &v.lin) {
				v.logf("the remote's CP does not work")
			}
			v.txSegment(v91TB1)
		}
	case v91TB1, v91TData:
		if v.opos >= 6 {
			v.dataFrame()
			v.opos = 0
		}
		x = v.out[v.opos]
		v.opos++
	}
	return x
}

//
// The receiver
//

// rxRestart sets the receiver back to waiting for INFO: what it learnt
// of the remote's start-up is forgotten.
func (v *V91) rxRestart() {
	v.rx = v91RInfo
	v.gotInfo, v.gotInfoAck, v.haveJ = false, false, false
	v.fr.Drop()
	v.gotCP, v.gotCPAck, v.gotEs = false, false, false
	v.cpReady = false
	v.cpPad = 0
	v.sinceInfo, v.zeros = 0, 0
	v.rw = v91DilWalk{}
	v.seen = [6][128][2]byte{}
}

// v91Syn is the sync of INFO (bits 4 to 11).
var v91Syn = [8]byte{0, 1, 1, 1, 0, 0, 1, 0}

// infoBit takes a bit (decoded differentially) into the window of
// INFO. It returns true at the end of a good INFO frame.
//
//   - b: the bit.
func (v *V91) infoBit(b int) bool {
	copy(v.ib[:], v.ib[1:])
	v.ib[v91InfoBits-1] = byte(b)
	v.sinceInfo++
	v.zeros++
	if b != 0 {
		v.zeros = 0
	}
	for i := range 4 {
		if v.ib[i] == 0 || v.ib[58+i] == 0 {
			return false
		}
	}
	if [8]byte(v.ib[4:12]) != v91Syn {
		return false
	}
	crc := CRCBits(v.ib[12:42], 0xFFFF)
	for i := range 16 {
		if uint32(v.ib[42+i]) != (crc>>(15-i))&1 {
			return false
		}
	}
	v.sinceInfo, v.zeros = 0, 0
	return true
}

// dilRecord takes a received symbol of the DIL that we asked for: the
// value that each code and sign arrives as in each data frame interval
// (seen 2: not the same each time).
//
//   - x: the received value.
func (v *V91) dilRecord(x int16) {
	i := v.rk % 6
	code, pos := v.rw.at(&v.rdil)
	sg := 0
	if pos {
		sg = 1
	}
	switch {
	case v.seen[i][code][sg] == 0:
		v.seen[i][code][sg] = 1
		v.obs[i][code][sg] = x
	case v.obs[i][code][sg] != x:
		v.seen[i][code][sg] = 2
	}
}

// choose sets from the remote's DIL the codes that come through, our CP
// and the decoder. It returns false when too few come through.
func (v *V91) choose() bool {
	bits, prod := 0.0, 1.0
	v.Map = V91Map{}
	v.cpTx = V90Cp{}
	m := &v.Map
	for i := range 6 {
		// Both signs seen, the same each time and different, and
		// neither value taken by another code: where codes arrive as
		// one (robbed bits, a pad), one of them.
		for u := 127; u >= 0; u-- {
			m.ok[i][u] = 0
			o := &v.obs[i][u]
			if v.seen[i][u][0] != 1 || v.seen[i][u][1] != 1 || o[0] == o[1] {
				continue
			}
			clash := false
			for w := u + 1; w < 128 && !clash; w++ {
				if m.ok[i][w] == 0 {
					continue
				}
				for s := range 2 {
					for s2 := range 2 {
						if v.obs[i][w][s2] == o[s] {
							clash = true
						}
					}
				}
			}
			if !clash {
				m.ok[i][u] = 1
			}
		}
		// the decoding table, sorted by the received value
		for u := range 128 {
			for s := 0; s < 2 && m.ok[i][u] != 0; s++ {
				k := m.n[i]
				m.n[i]++
				val := v.obs[i][u][s]
				for k > 0 && m.val[i][k-1] > val {
					m.val[i][k], m.ucode[i][k], m.sign[i][k] = m.val[i][k-1], m.ucode[i][k-1], m.sign[i][k-1]
					k--
				}
				m.val[i][k], m.ucode[i][k], m.sign[i][k] = val, byte(u), byte(s)
			}
		}
		if m.n[i] == 0 {
			return false
		}
		bits += math.Log2(float64(m.n[i] / 2))
		// one constellation for each distinct set
		j := 0
		for j < v.cpTx.NCon && v.cpTx.Mask[j] != m.ok[i] {
			j++
		}
		if j == v.cpTx.NCon {
			v.cpTx.Mask[j] = m.ok[i]
			v.cpTx.NCon++
		}
		v.cpTx.Con[i] = j
		prod *= float64(m.n[i] / 2)
	}
	K := int(bits)
	for K > 0 && prod < float64(uint64(1)<<K) {
		K--
	}
	v.logf("DIL: %d %d %d %d %d %d codes, %d constellations, K %d",
		m.n[0]/2, m.n[1]/2, m.n[2]/2, m.n[3]/2, m.n[4]/2, m.n[5]/2, v.cpTx.NCon, K)
	K = min(K, v.maxK)
	if K < 15 {
		return false
	}
	v.OurDrn = K - 14
	v.cpTx.Drn = v.OurDrn
	if !v.dec.Init(&v.cpTx, v.OurDrn+20) {
		return false
	}
	v.cpReady = true
	return true
}

// syncBit puts a bit into the sync register and starts a frame of the
// kind kind (in fr) at a sync (17 ones, then the start bit). It
// returns true when a frame is in progress and b is one of its bits.
//
//   - b: the descrambled bit.
//   - kind, maxLen: the frame, as SyncFrames.Init.
func (v *V91) syncBit(b, kind, maxLen int) bool {
	v.sync = v.sync<<1 | uint32(b)
	if v.fr.Busy() {
		return true
	}
	if v.sync&0x3FFFF == 0x3FFFE {
		v.fr.Init(kind, maxLen)
		v.fr.Start()
	}
	return false
}

// cpBit takes a descrambled bit of CP. It returns true at the end of
// the fill after a CP frame.
//
//   - b: the bit.
func (v *V91) cpBit(b int) bool {
	// the fill after a frame, to a multiple of 6 bits
	if v.cpPad != 0 {
		v.sync = v.sync<<1 | uint32(b)
		v.cpPad--
		return v.cpPad == 0
	}
	if !v.syncBit(b, SyncCP90, v91CPMax-8) {
		return false
	}
	switch v.fr.Add(b) {
	case SyncGood:
	case SyncBadCRC:
		v.logf("CP with a bad CRC")
		return false
	default:
		return false
	}
	var c V90Cp
	if c.Parse(v.fr.Frame()) != nil {
		return false
	}
	if !v.gotCP {
		v.logf("CP: drn %d, %d constellations, ack %d", c.Drn, c.NCon, c.Ack)
	}
	// One that our encoder cannot use is no CP: the timeouts of 8.3
	// follow.
	if !c.Usable(c.Drn+20, 6) {
		v.logf("the remote's CP does not work")
	} else {
		v.CpRx = c
		v.gotCP = true
		if c.Ack != 0 {
			v.gotCPAck = true
		}
	}
	v.cpPad = (v.fr.Len+1+5)/6*6 - v.fr.Len
	return false
}

// dataSymbol takes a symbol of B1 or of data.
//
//   - x: the received value.
func (v *V91) dataSymbol(x int16) {
	var dist int
	v.ru[v.rpos], v.rsg[v.rpos], dist = v.Map.Decode(v.rk%6, x)
	if dist != 0 {
		v.errN++
	}
	if v.rpos++; v.rpos < 6 {
		return
	}
	v.rpos = 0
	var b [48]byte
	if v.rx == v91RB1 {
		v.dec.Frame(&v.ru, &v.rsg, b[:], nil)
		if v.bframes++; v.bframes == 2 {
			v.rx = v91RData
			v.rframes = 0
			v.logf("rx data at %d", v.n)
		}
		return
	}
	var c6 []byte
	nb := v.dec.K
	if v.wantCC && v.rframes%64 == 0 {
		c6 = make([]byte, 6)
	} else {
		nb += 6
	}
	if v.dec.Frame(&v.ru, &v.rsg, b[:], c6) < 0 {
		v.errN++
	}
	v.rframes++
	if v.PutBits != nil {
		v.PutBits(b[:nb])
	}
}

// infoIn takes a good INFO frame in the window. It returns V91Fail for
// a remote that wants the transparent mode or nothing.
func (v *V91) infoIn() int {
	ack := v.ib[28] != 0
	if !v.gotInfo {
		v.logf("INFO: default DIL %v, control channel %d, A-law %d, transparent %d",
			v.ib[26] == 0, v.ib[27], v.ib[39], v.ib[40])
	}
	v.gotInfo = true
	v.peerDefault = v.ib[26] == 0
	v.peerCC = v.ib[27] != 0
	v.peerAlaw = v.ib[39] != 0
	v.peerTransparent = int(v.ib[40]) | int(v.ib[41])<<1
	if ack && !v.gotInfoAck {
		v.gotInfoAck = true
		v.logf("INFO' at %d", v.n)
		if !v.peerDefault {
			// J follows, scrambled from zero
			v.rx = v91RJ
			v.rscr = 0
			v.sync = 0
			v.fr.Drop()
		}
	}
	if v.peerTransparent&2 != 0 {
		v.logf("the remote wants transparent mode or nothing")
		return V91Fail
	}
	return V91None
}

// rxSample takes a received sample through the stages of the receiver.
// It returns V91Escape or V91Fail to give up, else V91None.
//
//   - x: the received value.
func (v *V91) rxSample(x int16) int {
	s := 0
	if x > 0 {
		s = 1
	}
	b := s ^ v.rs
	v.rs = s
	switch v.rx {
	case v91RInfo:
		if v.infoBit(b) {
			if r := v.infoIn(); r != V91None {
				return r
			}
		} else if v.gotInfo && v.peerDefault && v.sinceInfo == 12 && v.zeros >= 12 {
			v.logf("Eu at %d", v.n)
			v.rx = v91RDil
			v.rk = 0
			return V91None
		}
	case v91RJ:
		d := dsp.Descramble(&v.rscr, dsp.ScrGPC, b)
		if !v.syncBit(d, SyncDil90, SyncFrameMax) {
			break
		}
		switch v.fr.Add(d) {
		case SyncBadLength:
			v.logf("J does not make sense")
			return V91Escape
		case SyncBadCRC:
			v.logf("J with a bad CRC")
			return V91Escape
		case SyncGood:
			var dd V90DilDesc
			if dd.Parse(v.fr.Frame()) != nil {
				return V91Escape
			}
			v.dil = dd
			v.haveJ = true
			v.logf("J: a DIL of %d segments", dd.N)
			v.rx = v91REm
			v.zeros = 0
		}
	case v91REm:
		// PHIL (ones), then Em
		d := dsp.Descramble(&v.rscr, dsp.ScrGPC, b)
		v.zeros++
		if d != 0 {
			v.zeros = 0
		}
		if v.zeros == 12 {
			v.logf("Em at %d", v.n)
			v.rx = v91RDil
			v.rk = 0
			return V91None
		}
	case v91RDil:
		v.dilRecord(x)
		if v.rw.seg >= v.rdil.N {
			if !v.choose() {
				v.logf("the DIL leaves too little")
				return V91Escape
			}
			v.rx = v91RCP
			v.fr.Drop()
			v.cpPad = 0
			v.sync = 0
		}
	case v91RCP:
		if v.cpBit(dsp.Descramble(&v.rscr, dsp.ScrGPC, b)) {
			v.rx = v91REs
			v.esn = 0
		}
	case v91REs:
		// after a CP frame: Es, or the next CP
		d := dsp.Descramble(&v.rscr, dsp.ScrGPC, b)
		v.sync = v.sync<<1 | uint32(d)
		if d != 0 {
			v.rx = v91RCP
		} else if v.esn++; v.esn == 12 {
			v.gotEs = true
			v.logf("Es at %d (data frame interval %d)", v.n, (v.rk+1)%6)
			v.rx = v91RB1
			v.rpos, v.bframes = 0, 0
		}
	case v91RB1, v91RData:
		v.dataSymbol(x)
		// the remote's retrain: its INFO
		if v.infoBit(b) {
			v.logf("the remote retrains")
			v.RetrainsRemote++
			v.rxRestart()
			v.gotInfo = true
			v.peerDefault = v.ib[26] == 0
			v.peerCC = v.ib[27] != 0
			v.retraining = true
			v.txSegment(v91TInfo)
		}
	}
	if v.rx >= v91RDil {
		v.rk++
	}
	return V91None
}

// retrain starts a retrain from our side: INFO again, the receiver
// restarted.
//
//   - why: the reason, for the log.
func (v *V91) retrain(why string) {
	v.logf("retrain: %s", why)
	v.RetrainsLocal++
	v.retraining = true
	v.rxRestart()
	v.txSegment(v91TInfo)
}

// Sample runs one symbol both ways. It returns V91Connect the first
// time the data mode is up both ways, V91Escape or V91Fail to give up
// (also on the timeouts of 8.3/V.91), else V91None. Too many decoding
// errors start a retrain.
//
//   - x: the received sample.
func (v *V91) Sample(x int16) (y int16, ev int) {
	y = v.txSample()
	if v.opts.Mute {
		y = 0
	}
	r := v.rxSample(x)
	v.n++
	// A leased circuit has no V.34 to escape to (8.3 is for the calls
	// of V.8): the call ends, and starts again.
	if r == V91Escape && v.leased {
		r = V91Fail
	}
	if r != V91None {
		return y, r
	}
	if v.tx == v91TData && v.rx == v91RData {
		return y, v.dataStep(x)
	}
	// A leased circuit's far end can come up at any time: INFO until
	// its own comes, then 10 s to data.
	if v.leased && !v.Connected && !v.gotInfo {
		v.phaseStart = v.n
	}
	if v.leased && !v.Connected && v.n-v.phaseStart > v91ms(10000) {
		v.logf("start-up timeout (INFO' %v)", v.gotInfoAck)
		return y, V91Fail
	}
	// 8.3: no INFO' in 1.5 s, no B1 in 10 s
	if !v.leased && !v.retraining && !v.Connected &&
		((!v.gotInfoAck && v.n-v.phaseStart > v91ms(1500)) || v.n-v.phaseStart > v91ms(10000)) {
		v.logf("start-up timeout (INFO' %v)", v.gotInfoAck)
		return y, V91Escape
	}
	if (v.retraining || v.Connected) && v.n-v.phaseStart > v91ms(10000) {
		v.logf("retrain timeout")
		return y, V91Fail
	}
	return y, V91None
}

// dataStep runs the checks of the data mode on a symbol: the connect,
// the loss of the remote's signal, the decoding errors and our test
// retrain.
//
//   - x: the received sample.
func (v *V91) dataStep(x int16) int {
	if v.retraining {
		v.retraining = false
		v.logf("retrained")
	}
	if !v.Connected {
		v.Connected = true
		v.errWin = v.n
		if v.retrainAt != 0 {
			v.retrainAt += v.n
		}
		return V91Connect
	}
	// The remote's signal is gone (a cut circuit's idle code, or
	// silence): the scrambled data never stays on one value for 6 ms.
	// INFO again; the call ends when no INFO comes back in 10 s.
	if x == v.lastX {
		v.same++
	} else {
		v.same = 0
	}
	v.lastX = x
	if v.same >= v91ms(6) {
		v.same = 0
		v.retrain("no signal")
		return V91None
	}
	// poor decoding: a retrain
	if v.n-v.errWin >= v91ms(1000) {
		if v.errN > v91ms(1000)/20 {
			v.logf("%d errors, %d frames", v.errN, v.dec.Errors)
			v.retrain("decoding errors")
		}
		v.errWin = v.n
		v.errN = 0
	}
	if v.retrainAt != 0 && v.n >= v.retrainAt {
		v.retrainAt = 0
		v.retrain("test")
	}
	return V91None
}
