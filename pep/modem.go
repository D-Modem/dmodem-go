// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pep

import (
	"fmt"
	"math"
	"math/cmplx"
	"os"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
)

// The modem's constants, as the C++ modem has them.
const (
	// refRMS is 0 dBR (-9 dBm0): the comb's 511 carriers at -27 dBR
	// each come to about that.
	refRMS = 5700
	// toneGain is the timing tones' level against a comb carrier's:
	// -3 dBR against -27.
	toneGain = 15.85
	// phaseGain is the phase epochs' level: -28 dBR.
	phaseGain = 0.891
	// The start-up's comb epochs, noise windows and phase epochs.
	combs  = 4
	noises = 3
	phases = 2
	// A turn: silence, then the two tones (samples), then a comb epoch
	// and the packets.
	turnGap = 160
	preLen  = 256
	// wOff is the window's place in an epoch: the middle of the guard.
	wOff = TGuard / 2
	// echoGap: the input is ours again this long after our signal.
	echoGap = 80
	// noiseGap: the noise is measured from this long after it.
	noiseGap = 240
	// The quiet level's rise a block, and how far above it the line
	// is in use.
	floorRise = 1.002
	busy      = 10
	// No turn of the far side's this long after ours: ours again (the
	// caller's shorter, so that the two do not collide again).
	waitCaller   = 4800
	waitAnswerer = 7200
	// The tones' detector: blocks of 128 samples (the tones on its
	// bins 23 and 27), hops of 32.
	blk       = 128
	hop       = 32
	tonesOn   = 0.6
	tonesOff  = 0.35
	tonesHits = 3
	// Micro turns: 24 ms of tones, then short epochs of 64 samples and
	// 56 of guard; one of the comb, msData of one packet; carriers 125
	// Hz apart at odd multiples of 62.5 Hz (bins 8, 24, 40 ...), at 16
	// times the power, so 2 bits more than the loading's there.
	preShort   = 192
	msN        = 64
	msG        = 56
	msEp       = msN + msG
	msW        = 28
	msData     = 3
	msStep     = 16
	msLo       = 2
	msHi       = 26
	msBoost    = 4
	msLen      = (1 + msData) * msEp
	msScanLo   = -32
	msScanHi   = 128
	msScanStp  = 4
	msCoherent = 0.8
	// A packet's header and CRC (octets); the window of its sequence
	// numbers.
	hdr      = 7
	overhead = hdr + 2
	window   = 64
	// The control stream's loading record: 'L' and 10 bits a carrier.
	loadLen = 1 + (Carriers*10+7)/8
	// maxPower is a carrier's most power against the comb's (+6 dB).
	maxPower = 4
)

// The packet types.
const (
	pkFill = 0
	pkData = 1
	pkCtrl = 2
)

// msBin returns the bin of short bin j.
func msBin(j int) int { return j*msStep + msStep/2 }

// polar returns e^(i x) as a complex64.
func polar(x float64) complex64 {
	s, c := math.Sincos(x)
	return complex(float32(c), float32(s))
}

// c128 widens z.
func c128(z complex64) complex128 { return complex128(z) }

// conj returns the conjugate of z.
func conj(z complex64) complex64 { return complex(real(z), -imag(z)) }

// scale multiplies z by the real s.
func scale(z complex64, s float32) complex64 { return complex(real(z)*s, imag(z)*s) }

// State is the modem's state.
type State int

// The states.
const (
	StartUp State = iota // the start-up
	Data                 // both ways on their own loadings
	Failed               // given up
)

// Config sets up a modem.
type Config struct {
	Calling  bool
	MaxBits  int     // the most bits of a carrier (MaxBits)
	MarginDB float32 // over the SNR that a carrier's bits need
	TurnMax  int     // packets a turn at most
	Micro    bool    // micro turns when little is to go
	Timeout  int     // nothing received so long (s): Failed
}

// DefaultConfig returns the C++ modem's defaults for a caller or an
// answerer.
func DefaultConfig(calling bool) Config {
	return Config{Calling: calling, MaxBits: MaxBits, MarginDB: 3,
		TurnMax: 10, Micro: true, Timeout: 60}
}

// Source gives up to len(buf) octets to send: how many (0 none now).
type Source func(buf []byte) int

// Sink takes octets received, in order.
type Sink func(p []byte)

// The receiver's states.
type rxState int

const (
	rxOff    rxState = iota // sending, or just sent
	rxTones                 // the start-up's tone epoch
	rxComb                  // its comb
	rxNoise                 // the silence after it
	rxPhase                 // the caller's phase epochs (answerer)
	rxPre                   // a turn's tones
	rxSync                  // its comb epoch
	rxEpochs                // its packets (or the answerer's phase)
	rxMicro                 // a micro turn's, if it is one
)

// The start-up's phases.
type phase int

const (
	phASend   phase = iota // answerer: its tones and comb
	phAListen              // noise, then the caller's
	phCListen              // caller: the answerer's tones and comb, noise
	phCSend                // its tones, comb, phase epochs
	phCWait6               // the answerer's phase turn
	phLink                 // turns of packets
)

// out is a packet kept until acknowledged (or received out of order).
type out struct {
	typ byte
	pay []byte
}

// Modem is a PEP modem: 8000 Hz samples in and out.
type Modem struct {
	cfg    Config
	src    Source
	sink   Sink
	state  State
	ph     phase
	why    string
	log    strings.Builder
	fft    dsp.FFT
	interp *dsp.Interp
	comb   []complex64 // the comb's points, by bin
	scale  float32     // a unit point's amplitude

	// Samples.
	t        int64 // the next one's index
	in       dsp.History
	out      []float32 // to send
	txEnd    int64     // when what was queued ends
	firstEnd int64
	farHeard bool

	// The receiver.
	rx        rxState
	rxFrom    int64 // listen from this sample on
	rxScan    int64 // the next block to look at
	hits      int
	at        float64 // the next epoch's start
	r         float64 // far samples per ours
	rxLeft    int     // epochs to come
	rxGot     int     // of the turn's, decoded
	rxFinalOn bool    // the turn on the final loading
	h         []complex64
	nacc      []float64 // noise power by bin
	dist      []float64 // the comb's unsteadiness by bin
	noiseDB   []float32
	phaseAcc  []complex64
	maskFar   []uint8 // the far side's 2 bit carriers
	maskBoth  []uint8 // the link's
	heard     int64   // the last good packet's sample
	waitUntil int64   // no turn by then: ours again
	floor     float64 // the quiet line's block energy
	snrDB     float32
	rtd       float64

	// Loadings.
	link             Loading // 2 bits both ways
	txFinal, rxFinal Loading
	haveTxFinal      bool
	txFinalOn        bool
	rxFinalSeen      bool

	// Packets.
	txSeq, txBase byte
	outq          map[byte]*out // sent, not acknowledged
	ctrlOut       []byte
	rxBase        byte
	rxq           map[byte]*out // out of order
	ctrlIn        []byte
	pkGood, pkBad int64
	pkAgain       int64
	turnsTx       int
	turnsRx       int
	microTx       int
	microRx       int
	bands, masks  bool // DSP_PEP_BANDS, DSP_PEP_MASKS
}

// New returns a modem for c, its data from src, what comes to sink.
func New(c Config, src Source, sink Sink) *Modem {
	m := &Modem{cfg: c, src: src, sink: sink, r: 1,
		outq: map[byte]*out{}, rxq: map[byte]*out{},
		bands: os.Getenv("DSP_PEP_BANDS") != "",
		masks: os.Getenv("DSP_PEP_MASKS") != ""}
	m.fft.Init(N)
	m.interp = sharedInterp()
	m.in.Init(8 * 8192)
	m.scale = float32(refRMS * math.Sqrt(math.Pow(10, -2.7)/2))
	// The comb: every carrier at -27 dBR, Newman's phases (a low peak
	// to mean ratio).
	m.comb = make([]complex64, Carriers+1)
	for k := 1; k <= Carriers; k++ {
		m.comb[k] = polar(math.Pi * float64((k-1)*(k-1)) / Carriers)
	}
	m.h = make([]complex64, Carriers+1)
	m.link.Clear()
	m.txFinal.Clear()
	m.rxFinal.Clear()
	if c.Calling {
		m.ph = phCListen
		m.rx = rxTones
	} else {
		m.ph = phASend
		m.txStartTonesComb(combs, 0, nil)
		m.firstEnd = m.txEnd
		m.logf("answerer: tones and comb")
	}
	return m
}

// interpTab is the interpolator's table, made once.
var interpTab *dsp.Interp

// sharedInterp returns the interpolator, which all modems share.
func sharedInterp() *dsp.Interp {
	if interpTab == nil {
		interpTab = dsp.NewInterp()
	}
	return interpTab
}

// logf adds a line to the log, after the side and the time.
func (m *Modem) logf(format string, a ...any) {
	side := "a"
	if m.cfg.Calling {
		side = "c"
	}
	fmt.Fprintf(&m.log, "%s %.3f ", side, float64(m.t)/FS)
	fmt.Fprintf(&m.log, format, a...)
	m.log.WriteByte('\n')
}

// TakeLog returns the log since the last call.
func (m *Modem) TakeLog() string {
	s := m.log.String()
	m.log.Reset()
	return s
}

// fail gives up, for why.
func (m *Modem) fail(why string) {
	if m.state == Failed {
		return
	}
	m.state = Failed
	m.why = why
	m.logf("failed: %s", why)
}

// State returns the start-up, data, or given up.
func (m *Modem) State() State { return m.state }

// Connected tells whether both ways are on their own loadings.
func (m *Modem) Connected() bool { return m.state == Data }

// Why returns why the modem failed.
func (m *Modem) Why() string { return m.why }

// FarHeard tells whether the far side's start-up tones were heard.
func (m *Modem) FarHeard() bool { return m.farHeard }

// Now returns the samples run so far.
func (m *Modem) Now() int64 { return m.t }

// FirstEnd returns when the answerer's first tones and comb end.
func (m *Modem) FirstEnd() int64 { return m.firstEnd }

// SNRDB returns the mean SNR of the carriers received (dB).
func (m *Modem) SNRDB() float32 { return m.snrDB }

// RTD returns the round trip's delay (samples) between the turns.
func (m *Modem) RTD() float64 { return m.rtd }

// ClockPPM returns the far side's sample clock against ours, less 1,
// in ppm.
func (m *Modem) ClockPPM() float64 { return (m.r - 1) * 1e6 }

// TxLoading returns our loading to send with.
func (m *Modem) TxLoading() *Loading { return &m.txFinal }

// RxLoading returns the far side's loading.
func (m *Modem) RxLoading() *Loading { return &m.rxFinal }

// PacketsGood returns the packets taken.
func (m *Modem) PacketsGood() int64 { return m.pkGood }

// PacketsBad returns the packets received bad.
func (m *Modem) PacketsBad() int64 { return m.pkBad }

// PacketsAgain returns the packets we sent again.
func (m *Modem) PacketsAgain() int64 { return m.pkAgain }

// TurnsTx returns our turns sent.
func (m *Modem) TurnsTx() int { return m.turnsTx }

// TurnsRx returns the far side's turns received.
func (m *Modem) TurnsRx() int { return m.turnsRx }

// MicroTx returns our micro turns.
func (m *Modem) MicroTx() int { return m.microTx }

// MicroRx returns the far side's micro turns.
func (m *Modem) MicroRx() int { return m.microRx }

// Process runs the samples in from the line, and puts as many to it
// in out.
func (m *Modem) Process(in, outp []int16) {
	for i := range in {
		var y float32
		if len(m.out) > 0 {
			y = m.out[0]
			m.out = m.out[1:]
		}
		outp[i] = int16(math.Round(float64(max(-32767, min(32767, y)))))
		m.in.Push(float32(in[i]))
		m.t++
		if m.state == Failed {
			continue
		}
		m.rxRun()
		if m.ph == phLink && len(m.out) == 0 && m.rx == rxPre &&
			m.hits == 0 && m.t > m.waitUntil {
			m.logf("no turn from the far side: ours again")
			m.txTurn()
		}
		if m.ph == phLink && m.heard != 0 &&
			m.t-m.heard > int64(m.cfg.Timeout)*FS {
			m.fail("no packets")
		}
	}
}

// waitTurn returns how long to wait for the far side's turn.
func (m *Modem) waitTurn() int64 {
	if m.cfg.Calling {
		return waitCaller
	}
	return waitAnswerer
}

// ---------------------------------------------------------------------
// The transmitter.

// queued marks the end of what was queued; the receiver listens again
// after its echo.
func (m *Modem) queued() {
	m.txEnd = m.t + int64(len(m.out))
	m.rx = rxOff
	m.rxFrom = m.txEnd + echoGap
}

// gap queues n samples of silence.
func (m *Modem) gap(n int) {
	m.out = append(m.out, make([]float32, n)...)
}

// txSamples queues x (by bin, 0 to 511) as n samples: the IFFT's 1024
// again and again (an epoch's guard is its first samples after them).
func (m *Modem) txSamples(x []complex64, n int) {
	a := make([]complex64, N)
	copy(a[1:Carriers+1], x[1:Carriers+1])
	m.fft.Inverse(a)
	for i := range n {
		m.out = append(m.out, 2*m.scale*real(a[i%N]))
	}
	m.queued()
}

// txEpochTones queues the two timing tones for n samples, in phase at
// the start.
func (m *Modem) txEpochTones(n int) {
	x := make([]complex64, Carriers+1)
	x[Tone1], x[Tone2] = toneGain, toneGain
	m.txSamples(x, n)
}

// txEpochComb queues a comb epoch of n samples: every carrier times
// sign and gain, those of mask (if any) negated.
func (m *Modem) txEpochComb(sign, gain float32, mask []uint8, n int) {
	x := make([]complex64, Carriers+1)
	for k := 1; k <= Carriers; k++ {
		s := gain
		if mask != nil && mask[k] != 0 {
			s = -s
		}
		x[k] = scale(m.comb[k], s*sign)
	}
	m.txSamples(x, n)
}

// putBits returns the next b bits of oct from pos (the first bit the
// least significant), and the new pos.
func putBits(oct []byte, pos, b int) (uint32, int) {
	var v uint32
	nbits := len(oct) * 8
	for j := range b {
		if pos < nbits && oct[pos/8]>>(pos%8)&1 != 0 {
			v |= 1 << j
		}
		pos++
	}
	return v, pos
}

// getBits stores the b bits of v into oct from pos, and returns the
// new pos.
func getBits(oct []byte, pos, b int, v uint32) int {
	nbits := len(oct) * 8
	for j := range b {
		if pos < nbits && v>>j&1 != 0 {
			oct[pos/8] |= 1 << (pos % 8)
		}
		pos++
	}
	return pos
}

// txEpochData queues an epoch (n samples) of a packet's octets on l,
// carrier by carrier up; the pilots at the comb's level.
func (m *Modem) txEpochData(l *Loading, oct []byte, n int) {
	x := make([]complex64, Carriers+1)
	pos := 0
	for k := 1; k <= Carriers; k++ {
		b := int(l.Bits[k])
		if b == Pilot {
			x[k] = m.comb[k]
			continue
		}
		if b == 0 {
			continue
		}
		var v uint32
		v, pos = putBits(oct, pos, b)
		x[k] = scale(tbMap(b, v), l.Gain[k])
	}
	m.txSamples(x, n)
}

// microBits returns the bits of a micro turn's carriers (by short bin,
// msLo to msHi) on l: 2 more than l's at its bin, 6 at most, none
// where it has none.
func microBits(l *Loading) []uint8 {
	b := make([]uint8, msHi+1)
	for j := msLo; j <= msHi; j++ {
		lb := l.Bits[msBin(j)]
		if lb != 0 && lb != Pilot {
			b[j] = uint8(min(MaxBits, int(lb)+2))
		}
	}
	return b
}

// microOctets returns the octets of a micro turn's packet on l.
func microOctets(l *Loading) int {
	n := 0
	for _, v := range microBits(l) {
		n += int(v)
	}
	return n * msData / 8
}

// txShort queues a short epoch of x (only the bins of msBin): the
// IFFT's first msEp samples (its period is 128).
func (m *Modem) txShort(x []complex64) {
	a := make([]complex64, N)
	for j := 0; msBin(j) <= Carriers; j++ {
		a[msBin(j)] = x[msBin(j)]
	}
	m.fft.Inverse(a)
	for i := range msEp {
		m.out = append(m.out, 2*m.scale*real(a[i]))
	}
	m.queued()
}

// txMicro queues a micro turn of the packet oct (microOctets(l) long):
// the gap, the tones, the short comb, its data epochs.
func (m *Modem) txMicro(l *Loading, oct []byte) {
	b := microBits(l)
	m.gap(turnGap)
	m.txEpochTones(preShort)
	x := make([]complex64, Carriers+1)
	for j := msLo; j <= msHi; j++ {
		x[msBin(j)] = scale(m.comb[msBin(j)], msBoost)
	}
	m.txShort(x)
	pos := 0
	for range msData {
		clear(x)
		for j := msLo; j <= msHi; j++ {
			k, nb := msBin(j), int(b[j])
			if nb == 0 {
				continue
			}
			var v uint32
			v, pos = putBits(oct, pos, nb)
			x[k] = scale(tbMap(nb, v), l.Gain[k]*msBoost)
		}
		m.txShort(x)
	}
}

// txStartTonesComb queues the start-up's tones, n comb epochs, and np
// phase epochs of mask (180 degrees on its carriers).
func (m *Modem) txStartTonesComb(n, np int, mask []uint8) {
	m.txEpochTones(Epoch)
	for i := range n {
		sign := float32(-1)
		if i&1 != 0 {
			sign = 1
		}
		m.txEpochComb(sign, 1, nil, Epoch)
	}
	for range np {
		m.txEpochComb(1, phaseGain, mask, Epoch)
	}
}

// makePacket returns a packet in cap octets, scrambled.
//
//   - typ, seq: its type and sequence number.
//   - pay: its payload.
//   - left: the epochs after it in the turn.
func (m *Modem) makePacket(typ, seq byte, pay []byte, left byte, cap int) []byte {
	n := len(pay)
	p := make([]byte, cap)
	p[0] = typ<<6 | byte(n>>8&0x0f)
	p[1] = byte(n)
	p[2] = seq
	p[3] = left
	p[4] = m.rxBase
	var amap uint16
	for i := range 16 {
		if _, ok := m.rxq[m.rxBase+1+byte(i)]; ok {
			amap |= 1 << i
		}
	}
	p[5] = byte(amap)
	p[6] = byte(amap >> 8)
	copy(p[hdr:], pay)
	c := crc16(p[:hdr+n])
	p[hdr+n] = byte(c >> 8)
	p[hdr+n+1] = byte(c)
	scramble(p)
	return p
}

// txTurn queues our turn: what the far side has not acknowledged
// again, then control octets, then data (on our own loading once we
// have it), up to TurnMax packets; one packet of nothing at least.
func (m *Modem) txTurn() {
	l := &m.link
	if m.txFinalOn {
		l = &m.txFinal
	}
	cap := l.Octets()
	room := cap - overhead
	if room < 1 {
		m.fail("no carriers")
		return
	}
	type pk struct {
		typ, seq byte
		pay      []byte
	}
	var ps []pk
	// Little to send (nothing again, no control, the source's data
	// short of a micro packet): a micro turn of it.
	mcap := 0
	if m.txFinalOn && m.haveTxFinal && m.cfg.Micro {
		mcap = microOctets(&m.txFinal)
	}
	var first []byte
	pulled := false
	if mcap > overhead && len(m.outq) == 0 && len(m.ctrlOut) == 0 &&
		seqDiff(m.txSeq, m.txBase) < window-1 {
		mroom := mcap - overhead
		first = make([]byte, room)
		n := 0
		if m.src != nil {
			n = max(m.src(first[:mroom]), 0)
		}
		first = first[:n]
		pulled = true
		if n < mroom {
			var typ, sq byte = pkFill, 0
			var d []byte
			if n > 0 {
				sq = m.txSeq
				m.txSeq++
				m.outq[sq] = &out{pkData, first}
				typ, d = pkData, first
			}
			m.txMicro(&m.txFinal, m.makePacket(typ, sq, d, 0, mcap))
			m.turnsTx++
			m.microTx++
			m.waitUntil = m.txEnd + m.waitTurn()
			m.hits = 0
			return
		}
	}
	// Again, oldest first.
	for i := 0; i < window && len(ps) < m.cfg.TurnMax; i++ {
		s := m.txBase + byte(i)
		o, ok := m.outq[s]
		if !ok || len(o.pay) > room {
			continue
		}
		ps = append(ps, pk{o.typ, s, o.pay})
		m.pkAgain++
	}
	// New.
	for len(ps) < m.cfg.TurnMax && seqDiff(m.txSeq, m.txBase) < window-1 {
		o := &out{}
		switch {
		case len(m.ctrlOut) > 0:
			n := min(room, len(m.ctrlOut))
			o.typ = pkCtrl
			o.pay = append([]byte(nil), m.ctrlOut[:n]...)
			m.ctrlOut = m.ctrlOut[n:]
		case m.txFinalOn && m.src != nil:
			// What the micro turn's test took first, topped up.
			have := 0
			if pulled {
				o.pay = first
				have = len(first)
				pulled = false
			}
			o.pay = append(o.pay, make([]byte, room-have)...)
			n := have + max(0, m.src(o.pay[have:room]))
			if n <= 0 {
				goto send
			}
			o.pay = o.pay[:n]
			o.typ = pkData
		default:
			goto send
		}
		ps = append(ps, pk{o.typ, m.txSeq, o.pay})
		m.outq[m.txSeq] = o
		m.txSeq++
	}
send:
	if len(ps) == 0 {
		ps = append(ps, pk{pkFill, 0, nil})
	}
	m.gap(turnGap)
	m.txEpochTones(preLen)
	sign := float32(1)
	if m.txFinalOn {
		sign = -1
	}
	m.txEpochComb(sign, 1, nil, TEpoch)
	for i, p := range ps {
		m.txEpochData(l, m.makePacket(p.typ, p.seq, p.pay,
			byte(len(ps)-1-i), cap), TEpoch)
	}
	m.turnsTx++
	m.waitUntil = m.txEnd + m.waitTurn()
	m.hits = 0
}

// ---------------------------------------------------------------------
// The receiver.

// rxRun does the next sample's work: the state's, while it has what it
// needs.
func (m *Modem) rxRun() {
	for {
		before := m.rx
		switch m.rx {
		case rxOff:
			if m.t < m.rxFrom || len(m.out) > 0 {
				return
			}
			m.rxScan = m.rxFrom
			m.hits = 0
			if m.ph == phASend {
				m.nacc = make([]float64, Carriers+1)
				m.at = float64(m.txEnd + noiseGap)
				m.rx = rxNoise
				break
			}
			if m.ph == phCSend {
				m.ph = phCWait6
			}
			m.rx = rxPre
		case rxTones, rxPre:
			if m.t < m.rxScan+blk {
				return
			}
			m.scanTones()
		case rxComb:
			if m.t < int64(m.at)+combs*Epoch+2*Guard {
				return
			}
			m.rxCombEpochs()
		case rxNoise:
			if m.t < int64(m.at)+noises*N {
				return
			}
			m.rxNoise()
		case rxPhase:
			if m.t < int64(m.at+phases*Epoch*m.r)+2*Guard {
				return
			}
			m.rxPhaseEpochs()
		case rxSync:
			if m.t < int64(m.at)+TEpoch+2*Guard {
				return
			}
			m.rxTurnSync()
		case rxEpochs:
			if m.t < int64(m.at)+TEpoch+2*Guard {
				return
			}
			m.rxTurnEpoch()
		case rxMicro:
			if m.t < int64(m.at)+msScanHi+msLen+2*Guard {
				return
			}
			if m.rxMicro() {
				m.rxTurnEnd()
			} else {
				m.rx = rxSync
			}
		}
		if m.rx == before && m.rx != rxTones && m.rx != rxPre {
			return
		}
		if m.state == Failed {
			return
		}
	}
}

// scanTones looks at the block at rxScan for the timing tones, and
// moves on a hop.
func (m *Modem) scanTones() {
	on, ratio, e := m.tonesFound(m.rxScan)
	// The line's quiet level, followed down at once and up slowly;
	// well above it, the far side is in a turn whose tones we missed:
	// ours waits for it.
	if m.floor <= 0 || e < m.floor {
		m.floor = e
	} else {
		m.floor = min(e, m.floor*floorRise)
	}
	if m.ph == phLink && e > busy*m.floor {
		m.waitUntil = max(m.waitUntil, m.rxScan+blk+m.waitTurn())
	}
	if m.hits < tonesHits {
		if on {
			m.hits++
		} else {
			m.hits = 0
		}
	} else if ratio < tonesOff {
		// The tones ended in this block: what follows them starts
		// about at its middle.
		m.at = float64(m.rxScan + blk/2 - 37)
		m.hits = 0
		if m.rx == rxTones {
			m.rx = rxComb
			m.farHeard = true
		} else if m.rxFinal.Total > 0 && m.ph == phLink {
			// A micro turn, if the far side may send one.
			m.rx = rxMicro
		} else {
			m.rx = rxSync
		}
	}
	m.rxScan += hop
}

// tonesFound tells whether most of the power of the block of blk
// samples at at is in the two tones; it returns the share and the
// block's energy too.
func (m *Modem) tonesFound(at int64) (bool, float32, float64) {
	var a, b complex64
	e := 0.0
	for n := range blk {
		x := m.in.At(at + int64(n))
		e += float64(x) * float64(x)
		a += scale(tonesTab[0][n], x)
		b += scale(tonesTab[1][n], x)
	}
	if e < 100.0*blk {
		return false, 0, e
	}
	ratio := float32(2 * float64(norm(a)+norm(b)) / (blk * e))
	return ratio > tonesOn, ratio, e
}

// tonesTab are the detector's phasors of bins 23 and 27 of blk.
var tonesTab [2][blk]complex64

// init makes tonesTab.
func init() {
	for n := range blk {
		tonesTab[0][n] = complex64(cmplx.Rect(1, float64(float32(-2*math.Pi*23*float64(n)/blk))))
		tonesTab[1][n] = complex64(cmplx.Rect(1, float64(float32(-2*math.Pi*27*float64(n)/blk))))
	}
}

// window returns the FFT (bins 0 to 511) of the epoch at line time at,
// as an epoch on time gives it, on the far clock of r of our samples
// to its one.
func (m *Modem) windowR(at float64, y []complex64, r float64) {
	a := make([]complex64, N)
	for n := range N {
		a[n] = complex(m.interp.At(&m.in, at+float64(wOff+n)*r), 0)
	}
	m.fft.Forward(a)
	for k := 0; k <= Carriers; k++ {
		y[k] = a[k] * wOffRot[k]
	}
}

// window is windowR on the far clock.
func (m *Modem) window(at float64, y []complex64) { m.windowR(at, y, m.r) }

// wOffRot takes the window's place in the guard out of each bin.
var wOffRot [Carriers + 1]complex64

// init makes wOffRot.
func init() {
	for k := range wOffRot {
		wOffRot[k] = polar(-2 * math.Pi * float64(k) * wOff / N)
	}
}

// windowShort returns the short epoch at line time at: its bins of
// msBin (the rest 0), at a long epoch's scale.
func (m *Modem) windowShort(at float64, y []complex64) {
	var s [msN]float32
	for n := range msN {
		s[n] = m.interp.At(&m.in, at+float64(msW+n)*m.r)
	}
	clear(y)
	for j := msLo; j <= msHi; j++ {
		var c complex64
		for n := range msN {
			c += scale(polar(-2*math.Pi*(float64(j)+0.5)*float64(n+msW)/msN), s[n])
		}
		y[msBin(j)] = scale(c, N/msN)
	}
}

// rxMicro decodes a micro turn's packet at about at, if it is one: the
// short comb's timing against our channel, the data epochs on rxFinal.
// It tells whether the CRC is right (then the packet is taken, the
// turn over).
func (m *Modem) rxMicro() bool {
	y := make([]complex64, Carriers+1)
	// fit returns the short comb's coherence with the window from at,
	// and the mean phase step as samples late.
	fit := func(at float64) (float64, float64) {
		m.windowShort(at, y)
		var sum complex128
		e := 0.0
		var prev complex64
		for j := msLo; j <= msHi; j++ {
			k := msBin(j)
			c := y[k] * conj(m.comb[k]*m.h[k])
			if j > msLo {
				sum += c128(c * conj(prev))
			}
			e += float64(norm(c))
			prev = c
		}
		d := cmplx.Phase(sum) * msN / (2 * math.Pi)
		if e > 0 {
			return cmplx.Abs(sum) / e, d
		}
		return 0, d
	}
	// The tones' end is only about where the comb starts: the best of
	// a scan, then its timing refined.
	at, best := m.at, 0.0
	for o := msScanLo; o <= msScanHi; o += msScanStp {
		if q, _ := fit(m.at + float64(o)); q > best {
			best, at = q, m.at+float64(o)
		}
	}
	if best < msCoherent {
		return false
	}
	for range 3 {
		_, d := fit(at)
		at -= d
		if math.Abs(d) < 0.05 {
			break
		}
	}
	// The common phase from the comb.
	m.windowShort(at, y)
	var cp complex128
	for j := msLo; j <= msHi; j++ {
		k := msBin(j)
		cp += c128(y[k] * conj(scale(m.comb[k]*m.h[k], msBoost)))
	}
	rot := polar(-cmplx.Phase(cp))
	b := microBits(&m.rxFinal)
	oct := make([]byte, microOctets(&m.rxFinal))
	pos := 0
	for e := range msData {
		m.windowShort(at+float64((1+e)*msEp)*m.r, y)
		for j := msLo; j <= msHi; j++ {
			k, nb := msBin(j), int(b[j])
			if nb == 0 {
				continue
			}
			z := y[k] / m.h[k] * rot / complex(m.rxFinal.Gain[k]*msBoost, 0)
			pos = getBits(oct, pos, nb, tbSlice(nb, z))
		}
	}
	scramble(oct)
	// Not a micro packet: no count of a bad one (the long turn's comb
	// is tried next).
	bad := m.pkBad
	if !m.rxPacket(oct) {
		m.pkBad = bad
		return false
	}
	m.microRx++
	m.rxGot = 1
	if !m.rxFinalSeen {
		m.rxFinalSeen = true
		m.checkUp()
	}
	m.logf("turn: micro at %.2f (%+.2f)", at, at-m.at)
	return true
}

// combFit returns a comb epoch's lateness (samples): the slope of its
// phase over the carriers, against h's if h is not nil. If c is not
// nil, it gets the epoch with the comb taken out.
func (m *Modem) combFit(y, h, c []complex64) float64 {
	var s complex128
	var prev complex64
	for k := 1; k <= Carriers; k++ {
		v := y[k] * conj(m.comb[k])
		if c != nil {
			c[k] = v
		}
		if h != nil {
			v *= conj(h[k])
		}
		if k >= 2 {
			s += c128(v * conj(prev))
		}
		prev = v
	}
	return cmplx.Phase(s) * N / (2 * math.Pi)
}

// rxCombEpochs measures the start-up's comb (combs epochs from about
// at): its timing, the far clock against ours, the channel.
func (m *Modem) rxCombEpochs() {
	y := make([]complex64, Carriers+1)
	a0, r := m.at, 1.0
	// Twice: first from the epochs after the first (the tones before
	// it), then from all on the first fit's grid.
	for pass := range 2 {
		var sj, sd, sjj, sjd float64
		n := 0
		j0 := 1
		if pass > 0 {
			j0 = 0
		}
		for j := j0; j < combs; j++ {
			m.windowR(a0+float64(j*Epoch)*r, y, r)
			d := m.combFit(y, nil, nil)
			fj := float64(j)
			sj += fj
			sd += d
			sjj += fj * fj
			sjd += fj * d
			n++
		}
		fn := float64(n)
		slope := (fn*sjd - sj*sd) / (fn*sjj - sj*sj)
		d0 := (sd - slope*sj) / fn
		a0 -= d0
		r *= 1 - slope/(Epoch*r)
	}
	m.at, m.r = a0, r
	// The channel: the epochs' mean, their signs (- + - +) taken out.
	cs := make([][]complex64, combs)
	clear(m.h)
	for j := range combs {
		cs[j] = make([]complex64, Carriers+1)
		m.window(m.at+float64(j*Epoch)*m.r, y)
		sg := float32(-1)
		if j&1 != 0 {
			sg = 1
		}
		for k := 1; k <= Carriers; k++ {
			c := scale(y[k]*conj(m.comb[k]), sg)
			cs[j][k] = c
			m.h[k] += c / combs
		}
	}
	// Each epoch's own phase and timing against the mean taken out
	// before its spread is counted.
	for j := range combs {
		c := cs[j]
		var sb complex128
		for k := 2; k <= Carriers; k++ {
			sb += c128(c[k] * conj(m.h[k]) * conj(c[k-1]*conj(m.h[k-1])))
		}
		slope := cmplx.Phase(sb)
		var sa complex128
		for k := 1; k <= Carriers; k++ {
			sa += c128(c[k]*conj(m.h[k])) * cmplx.Rect(1, -slope*float64(k))
		}
		a := cmplx.Phase(sa)
		for k := 1; k <= Carriers; k++ {
			c[k] *= polar(-(a + slope*float64(k)))
		}
	}
	clear(m.h)
	for j := range combs {
		for k := 1; k <= Carriers; k++ {
			m.h[k] += cs[j][k] / combs
		}
	}
	d := make([]float64, Carriers+1)
	for k := 1; k <= Carriers; k++ {
		for j := range combs {
			d[k] += float64(norm(cs[j][k]-m.h[k])) / (combs - 1)
		}
	}
	// Smoothed over 9 carriers: few epochs make a rough measure.
	m.dist = smooth9(d, false)
	m.logf("comb at %.2f, far clock %+.1f ppm", m.at, (m.r-1)*1e6)
	if m.ph == phCListen {
		m.nacc = make([]float64, Carriers+1)
		m.at += combs*Epoch*m.r + noiseGap
		m.rx = rxNoise
	} else {
		m.phaseAcc = make([]complex64, Carriers+1)
		m.at += combs * Epoch * m.r
		m.rx = rxPhase
	}
}

// smooth9 returns v (by carrier) as the mean of the 9 carriers about
// each; skipTones leaves the timing tones' carriers out of the means.
func smooth9(v []float64, skipTones bool) []float64 {
	s := make([]float64, Carriers+1)
	for k := 1; k <= Carriers; k++ {
		sum, n := 0.0, 0
		for i := k - 4; i <= k+4; i++ {
			if i < 1 || i > Carriers || (skipTones && (i == Tone1 || i == Tone2)) {
				continue
			}
			sum += v[i]
			n++
		}
		s[k] = sum / float64(n)
	}
	return s
}

// rxNoise measures the noise by carrier in noises windows of silence
// from at; then the caller sends its tones, comb and phase epochs, and
// the answerer listens for them.
func (m *Modem) rxNoise() {
	y := make([]complex64, N)
	for i := range noises {
		w := int64(m.at) + int64(i*N)
		for n := range N {
			y[n] = complex(m.in.At(w+int64(n)), 0)
		}
		m.fft.Forward(y)
		for k := 1; k <= Carriers; k++ {
			m.nacc[k] += float64(norm(y[k])) / noises
		}
	}
	// Smoothed over 9 carriers as the comb's unsteadiness is, with a
	// floor: the receiver's own quantisation.
	m.nacc = smooth9(m.nacc, true)
	for k := 1; k <= Carriers; k++ {
		m.nacc[k] = max(m.nacc[k], N)
	}
	if m.ph == phASend {
		m.ph = phAListen
		m.rxScan = int64(m.at) + noises*N
		m.rx = rxTones
		m.hits = 0
		return
	}
	// The caller: its SNRs are the answerer's way's.
	m.setNoiseDB()
	m.maskFar = m.capable(2)
	n := 0
	for _, b := range m.maskFar {
		n += int(b)
	}
	m.logf("caller: %d carriers for 2 bits the answerer's way; tones, comb and phases", n)
	m.ph = phCSend
	m.txStartTonesComb(combs, phases, m.maskFar)
}

// setNoiseDB counts the noise by bin against the channel.
func (m *Modem) setNoiseDB() {
	m.noiseDB = make([]float32, Carriers+1)
	for k := 1; k <= Carriers; k++ {
		m.noiseDB[k] = float32(10 * math.Log10(m.noise(k)/
			float64(max(1e-9, norm(m.h[k])))))
	}
}

// rxPhaseEpochs takes, at the answerer, the caller's phase epochs: the
// carriers it can take 2 bits on our way. Those we can take them on its
// way too are the link's: our turn of them.
func (m *Modem) rxPhaseEpochs() {
	y := make([]complex64, Carriers+1)
	for p := range phases {
		m.window(m.at+float64(p*Epoch)*m.r, y)
		m.accPhase(y)
	}
	m.setNoiseDB()
	ours := m.capable(2)
	m.maskBoth = make([]uint8, Carriers+1)
	n := 0
	for k := 1; k <= Carriers; k++ {
		if m.phaseBit(k) && ours[k] != 0 {
			m.maskBoth[k] = 1
			n++
		}
	}
	m.logf("answerer: %d carriers for 2 bits both ways", n)
	m.startLink()
	m.gap(turnGap)
	m.txEpochTones(preLen)
	m.txEpochComb(1, 1, nil, TEpoch)
	for range phases {
		m.txEpochComb(1, phaseGain, m.maskBoth, TEpoch)
	}
	m.waitUntil = m.txEnd + waitAnswerer
}

// accPhase adds a phase epoch y, against our channel, to phaseAcc.
func (m *Modem) accPhase(y []complex64) {
	for k := 1; k <= Carriers; k++ {
		m.phaseAcc[k] += y[k] * conj(m.comb[k]*m.h[k])
	}
}

// rxTurnSync takes a turn's comb epoch at about at: its timing against
// our channel, its sign (which loading the turn's packets are on), the
// channel brought up to date.
func (m *Modem) rxTurnSync() {
	y := make([]complex64, Carriers+1)
	c := make([]complex64, Carriers+1)
	m.window(m.at, y)
	d0 := m.combFit(y, m.h, nil)
	d := d0
	m.at -= d
	for range 4 {
		m.window(m.at, y)
		d = m.combFit(y, m.h, c)
		m.at -= d
		if math.Abs(d) < 0.02 {
			break
		}
	}
	var s complex128
	for k := 1; k <= Carriers; k++ {
		s += c128(c[k] * conj(m.h[k]))
	}
	sign := float32(1)
	if real(s) < 0 {
		sign = -1
	}
	// The round trip: from the end of our last turn to the start of
	// this one, less its silence.
	if m.txEnd > 0 {
		rt := m.at - preLen - turnGap - float64(m.txEnd)
		if rt > 0 && rt < 4*FS {
			if m.rtd > 0 {
				m.rtd = 0.8*m.rtd + 0.2*rt
			} else {
				m.rtd = rt
			}
		}
	}
	what := "link"
	if sign < 0 {
		what = "final"
	}
	m.logf("turn: comb at %.2f (%+.2f %+.2f), %s", m.at, d0, d, what)
	m.rxFinalOn = sign < 0
	for k := 1; k <= Carriers; k++ {
		m.h[k] = scale(m.h[k], 0.5) + scale(c[k], 0.5*sign)
	}
	m.at += TEpoch * m.r
	m.rxLeft = m.cfg.TurnMax
	if m.ph == phCWait6 {
		m.rxLeft = phases
	}
	m.rxGot = 0
	m.phaseAcc = make([]complex64, Carriers+1)
	m.rx = rxEpochs
}

// decode returns the octets of the points z on l (the first bit the
// least significant) and, if dec is not nil, the points decided in it
// (the pilots' the comb's).
func (m *Modem) decode(z []complex64, l *Loading, dec []complex64) []byte {
	oct := make([]byte, l.Octets())
	pos := 0
	if dec != nil {
		clear(dec)
	}
	for k := 1; k <= Carriers; k++ {
		b := int(l.Bits[k])
		if b == Pilot {
			if dec != nil {
				dec[k] = m.comb[k]
			}
			continue
		}
		if b == 0 {
			continue
		}
		g := l.Gain[k]
		v := tbSlice(b, z[k]/complex(g, 0))
		if dec != nil {
			dec[k] = scale(tbMap(b, v), g)
		}
		pos = getBits(oct, pos, b, v)
	}
	return oct
}

// rxTurnEpoch takes one of a turn's epochs at about at: a packet (or
// the answerer's phase epoch); its timing and the channel followed by
// its points.
func (m *Modem) rxTurnEpoch() {
	y := make([]complex64, Carriers+1)
	z := make([]complex64, Carriers+1)
	dec := make([]complex64, Carriers+1)
	m.window(m.at, y)
	// Nothing there: the turn is over.
	e, h := 0.0, 0.0
	for k := 1; k <= Carriers; k++ {
		e += float64(norm(y[k]))
		h += float64(norm(m.h[k]))
	}
	if e < 0.1*h {
		m.logf("turn: nothing at %.2f (%.3f)", m.at, e/h)
		m.rxTurnEnd()
		return
	}
	if m.ph == phCWait6 {
		m.accPhase(y)
		m.at += TEpoch * m.r
		if m.rxLeft--; m.rxLeft <= 0 {
			// The answerer's word is the link's: on every carrier
			// we can tell its phase on (1 bit).
			m.maskBoth = make([]uint8, Carriers+1)
			bpsk := m.capable(1)
			n := 0
			for k := 1; k <= Carriers; k++ {
				if bpsk[k] != 0 && m.phaseBit(k) {
					m.maskBoth[k] = 1
					n++
				}
			}
			m.logf("caller: %d carriers for 2 bits both ways", n)
			m.startLink()
			m.txTurn()
		}
		return
	}
	l := &m.link
	if m.rxFinalOn {
		l = &m.rxFinal
	}
	// The timing and phase from the decisions (twice: first those of
	// the carriers of 4 bits or fewer, then all).
	dt, ph := 0.0, 0.0
	var oct []byte
	for it := range 3 {
		for k := 1; k <= Carriers; k++ {
			z[k] = y[k] / m.h[k] * polar(-ph-2*math.Pi*float64(k)*dt/N)
		}
		oct = m.decode(z, l, dec)
		if it == 2 {
			break
		}
		// The phase errors' line over the carriers, by least squares
		// weighted by the points' power.
		var sw, sk, skk, se, ske float64
		for k := 1; k <= Carriers; k++ {
			dk := dec[k]
			b := l.Bits[k]
			if norm(dk) == 0 || (it == 0 && b > 4 && b != Pilot) {
				continue
			}
			er := cmplx.Phase(c128(z[k] * conj(dk)))
			if math.Abs(er) > 0.6 {
				continue
			}
			w, fk := float64(norm(dk)), float64(k)
			sw += w
			sk += w * fk
			skk += w * fk * fk
			se += w * er
			ske += w * fk * er
		}
		den := sw*skk - sk*sk
		if sw <= 0 || math.Abs(den) < 1e-9 {
			break
		}
		slope := (sw*ske - sk*se) / den
		icpt := (se - slope*sk) / sw
		dt += slope * N / (2 * math.Pi)
		ph += icpt
	}
	// The channel and the clock followed.
	var errp, sig float64
	rot := polar(ph)
	for k := 1; k <= Carriers; k++ {
		dk := dec[k]
		if norm(dk) == 0 {
			continue
		}
		q := z[k] / dk
		m.h[k] *= rot * (1 + 0.1*(q-1))
		errp += float64(norm(z[k] - dk))
		sig += float64(norm(dk))
	}
	if sig > 0 && errp > 0 {
		m.snrDB = float32(10 * math.Log10(sig/errp))
	}
	if m.bands {
		m.logBands(z, dec, dt, ph)
	}
	// Late by dt: the next window earlier, the far clock faster.
	m.r -= 0.05 * dt / TEpoch
	m.at -= 0.5 * dt
	m.rxGot++
	scramble(oct)
	ok := m.rxPacket(oct)
	m.at += TEpoch * m.r
	if ok {
		m.rxLeft = int(oct[3])
		if m.rxFinalOn && !m.rxFinalSeen {
			m.rxFinalSeen = true
			m.checkUp()
		}
	} else {
		m.rxLeft--
	}
	if m.rxLeft <= 0 {
		m.rxTurnEnd()
	}
}

// logBands logs an epoch's SNR by 64 bins (DSP_PEP_BANDS).
func (m *Modem) logBands(z, dec []complex64, dt, ph float64) {
	var s strings.Builder
	for b0 := 1; b0 <= Carriers; b0 += 64 {
		var e2, s2 float64
		for k := b0; k < b0+64 && k <= Carriers; k++ {
			if norm(dec[k]) == 0 {
				continue
			}
			e2 += float64(norm(z[k] - dec[k]))
			s2 += float64(norm(dec[k]))
		}
		v := 0.0
		if s2 > 0 && e2 > 0 {
			v = 10 * math.Log10(s2/e2)
		}
		fmt.Fprintf(&s, " %.0f", v)
	}
	m.logf("epoch %d: dt %+.3f ph %+.3f SNR by 64 bins:%s", m.rxGot, dt, ph, s.String())
}

// rxPacket takes a packet's octets (descrambled) if its CRC is right:
// its acknowledgements, its payload in order. It tells whether it was
// taken.
func (m *Modem) rxPacket(oct []byte) bool {
	if len(oct) < overhead {
		m.pkBad++
		return false
	}
	n := int(oct[0]&0x0f)<<8 | int(oct[1])
	typ := oct[0] >> 6
	if hdr+n+2 > len(oct) || typ > pkCtrl {
		m.pkBad++
		return false
	}
	if crc16(oct[:hdr+n]) != uint16(oct[hdr+n])<<8|uint16(oct[hdr+n+1]) {
		m.pkBad++
		return false
	}
	m.pkGood++
	m.heard = m.t
	// What the far side has.
	ack := oct[4]
	amap := uint16(oct[5]) | uint16(oct[6])<<8
	if inWindow(ack, m.txBase) || ack == m.txBase+window {
		for m.txBase != ack {
			delete(m.outq, m.txBase)
			m.txBase++
		}
	}
	for i := range 16 {
		if amap>>i&1 != 0 {
			delete(m.outq, ack+1+byte(i))
		}
	}
	for m.txBase != m.txSeq {
		if _, ok := m.outq[m.txBase]; ok {
			break
		}
		m.txBase++
	}
	if typ == pkFill {
		return true
	}
	seq := oct[2]
	if _, dup := m.rxq[seq]; !inWindow(seq, m.rxBase) || dup {
		return true
	}
	m.rxq[seq] = &out{typ, append([]byte(nil), oct[hdr:hdr+n]...)}
	for {
		o, ok := m.rxq[m.rxBase]
		if !ok {
			break
		}
		if o.typ == pkData {
			if m.sink != nil && len(o.pay) > 0 {
				m.sink(o.pay)
			}
		} else {
			m.ctrlInput(o.pay)
		}
		delete(m.rxq, m.rxBase)
		m.rxBase++
	}
	return true
}

// phaseBit returns the phase epochs' bit of carrier k: 180 degrees,
// clearly.
func (m *Modem) phaseBit(k int) bool {
	want := phases * phaseGain * float64(norm(m.h[k]))
	return float64(real(m.phaseAcc[k])) < -0.5*want
}

// rxTurnEnd ends the far side's turn: ours.
func (m *Modem) rxTurnEnd() {
	m.logf("turn: %d epochs, packets %d good %d bad in all, SNR %.1f dB, out %d",
		m.rxGot, m.pkGood, m.pkBad, m.snrDB, len(m.outq))
	m.turnsRx++
	m.rx = rxOff
	m.rxFrom = m.t
	m.txTurn()
}

// ---------------------------------------------------------------------
// The start-up's decisions.

// NoiseDBm0 returns carrier k's noise, dBm0 in its bin's band. A tone
// of amplitude a is a bin of a N / 2, its power a^2 / 2, so a bin's
// power p is the line's 2 p / N^2.
func (m *Modem) NoiseDBm0(k int) float32 {
	if m.nacc == nil || k < 1 || k > Carriers {
		return 0
	}
	return float32(10 * math.Log10(2*m.noise(k)/(N*N)/dsp.DBm0Power+1e-12))
}

// noise returns carrier k's noise: the silence's, or the comb's own
// unsteadiness if more.
func (m *Modem) noise(k int) float64 {
	d := 0.0
	if m.dist != nil {
		d = m.dist[k]
	}
	return max(m.nacc[k], d)
}

// capable returns, by bin, whether a carrier takes b bits at the comb's
// power with the margin, from our channel and noise.
func (m *Modem) capable(b int) []uint8 {
	mask := make([]uint8, Carriers+1)
	need := float64(tbSNRNeeded(b) * float32(math.Pow(10, float64(m.cfg.MarginDB)/10)))
	for k := 1; k <= Carriers; k++ {
		if k == Tone1 || k == Tone2 {
			continue
		}
		if float64(norm(m.h[k]))/m.noise(k) >= need {
			mask[k] = 1
		}
	}
	return mask
}

// gainCode returns the loading record's code of a power (dB): -8 dB
// and 0.25 dB a step, 0 to 63.
func gainCode(db float64) int {
	return min(63, max(0, int(math.Round((db+8)/0.25))))
}

// codeGain returns the amplitude of a loading record's power code.
func codeGain(code int) float32 {
	return float32(math.Pow(10, (-8+0.25*float64(code))/20))
}

// allocate returns the bits of each carrier our way and its power by
// Hughes-Hartogs: the next bits always on the carrier where they cost
// the least power, until the comb's power is spent; the powers rounded
// to the loading record's 0.25 dB steps.
func (m *Modem) allocate() Loading {
	var l Loading
	l.Clear()
	margin := float32(math.Pow(10, float64(m.cfg.MarginDB)/10))
	snr := make([]float32, Carriers+1)
	step := make([]int, Carriers+1)
	pw := make([]float32, Carriers+1)
	nsteps := 1
	for nsteps < len(steps) && steps[nsteps] <= m.cfg.MaxBits {
		nsteps++
	}
	need := func(k, s int) float32 { return tbSNRNeeded(steps[s]) * margin / snr[k] }
	var q bitQueue
	for k := 1; k <= Carriers; k++ {
		if k == Tone1 || k == Tone2 {
			continue
		}
		snr[k] = float32(float64(norm(m.h[k])) / m.noise(k))
		if nsteps > 1 && need(k, 1) <= maxPower {
			q.push(need(k, 1)/float32(steps[1]), k)
		}
	}
	budget := float32(Carriers - 2)
	for q.len() > 0 {
		k := q.pop()
		s := step[k] + 1
		p := need(k, s)
		dp := p - pw[k]
		if dp > budget {
			break
		}
		budget -= dp
		pw[k] = p
		step[k] = s
		if s+1 < nsteps && need(k, s+1) <= maxPower {
			q.push((need(k, s+1)-p)/float32(steps[s+1]-steps[s]), k)
		}
	}
	for k := 1; k <= Carriers; k++ {
		if s := step[k]; s != 0 {
			code := gainCode(float64(10 * float32(math.Log10(float64(pw[k])))))
			l.Bits[k] = uint8(steps[s])
			l.Gain[k] = codeGain(code)
		}
	}
	l.count()
	return l
}

// bitQueue is a priority queue of carriers by the power of their next
// bit, the least first (ties: the lower carrier first, as a
// std::priority_queue of pairs with std::greater has them).
type bitQueue struct {
	cost []float32
	k    []int
}

// len returns the entries.
func (q *bitQueue) len() int { return len(q.k) }

// less orders entries i and j.
func (q *bitQueue) less(i, j int) bool {
	if q.cost[i] != q.cost[j] {
		return q.cost[i] < q.cost[j]
	}
	return q.k[i] < q.k[j]
}

// swap swaps entries i and j.
func (q *bitQueue) swap(i, j int) {
	q.cost[i], q.cost[j] = q.cost[j], q.cost[i]
	q.k[i], q.k[j] = q.k[j], q.k[i]
}

// push adds carrier k at cost c.
func (q *bitQueue) push(c float32, k int) {
	q.cost = append(q.cost, c)
	q.k = append(q.k, k)
	for i := len(q.k) - 1; i > 0; {
		p := (i - 1) / 2
		if !q.less(i, p) {
			break
		}
		q.swap(i, p)
		i = p
	}
}

// pop removes the least entry and returns its carrier.
func (q *bitQueue) pop() int {
	k := q.k[0]
	n := len(q.k) - 1
	q.swap(0, n)
	q.cost, q.k = q.cost[:n], q.k[:n]
	for i := 0; ; {
		l, r, s := 2*i+1, 2*i+2, i
		if l < n && q.less(l, s) {
			s = l
		}
		if r < n && q.less(r, s) {
			s = r
		}
		if s == i {
			break
		}
		q.swap(i, s)
		i = s
	}
	return k
}

// loadBytes returns l as the loading record: 'L', then for each
// carrier from 1 its bits (4) and its power code (6), the first bit the
// least significant.
func loadBytes(l *Loading) []byte {
	b := make([]byte, loadLen)
	b[0] = 'L'
	pos := 8
	for k := 1; k <= Carriers; k++ {
		code := 0
		if g := l.Gain[k]; g > 0 {
			code = gainCode(20 * math.Log10(float64(g)))
		}
		pos = getBits(b, pos, 4, uint32(l.Bits[k]))
		pos = getBits(b, pos, 6, uint32(code))
	}
	return b
}

// loadFrom reads the loading record b into l; it tells whether b is
// one.
func loadFrom(b []byte, l *Loading) bool {
	if len(b) < loadLen || b[0] != 'L' {
		return false
	}
	l.Clear()
	pos := 8
	for k := 1; k <= Carriers; k++ {
		var bits, code uint32
		bits, pos = putBits(b, pos, 4)
		code, pos = putBits(b, pos, 6)
		if bits == Pilot {
			continue
		}
		if bits > MaxBits {
			return false
		}
		l.Bits[k] = uint8(bits)
		if bits != 0 {
			l.Gain[k] = codeGain(int(code))
		}
	}
	l.count()
	return true
}

// startLink starts the link on the carriers of 2 bits both ways; our
// loading for the far side's way to us goes first.
func (m *Modem) startLink() {
	m.link.uniform(m.maskBoth, 2)
	if m.masks {
		var s strings.Builder
		for k := 1; k <= Carriers; k++ {
			if m.maskBoth[k] != 0 && m.maskBoth[k-1] == 0 {
				fmt.Fprintf(&s, " %d", k)
			} else if m.maskBoth[k] == 0 && m.maskBoth[k-1] != 0 {
				fmt.Fprintf(&s, "-%d", k-1)
			}
		}
		m.logf("mask:%s", s.String())
	}
	m.rxFinal = m.allocate()
	var sn, sd float64
	for k := 40; k < 400; k++ {
		h := float64(norm(m.h[k]))
		sn += 10 * math.Log10(h/m.nacc[k])
		sd += 10 * math.Log10(h/max(1e-9, m.dist[k]))
	}
	m.logf("SNR 40-400: silence %.1f dB, comb %.1f dB", sn/360, sd/360)
	m.logf("link: %s; the far side's to us: %s", m.link.String(), m.rxFinal.String())
	m.ctrlOut = append(m.ctrlOut, loadBytes(&m.rxFinal)...)
	m.ph = phLink
	m.heard = m.t
}

// ctrlInput takes control octets received in order: a loading record
// is ours to send with from our next turn on.
func (m *Modem) ctrlInput(p []byte) {
	m.ctrlIn = append(m.ctrlIn, p...)
	if len(m.ctrlIn) < loadLen {
		return
	}
	if loadFrom(m.ctrlIn[:loadLen], &m.txFinal) {
		m.haveTxFinal, m.txFinalOn = true, true
		m.logf("our loading: %s", m.txFinal.String())
		m.checkUp()
	} else {
		m.logf("a bad loading record")
	}
	m.ctrlIn = m.ctrlIn[loadLen:]
}

// checkUp goes to data when both ways are on their own loadings.
func (m *Modem) checkUp() {
	if m.state == StartUp && m.txFinalOn && m.rxFinalSeen {
		m.state = Data
		m.logf("data: %d bit/s out, %d in (lines' rates)", m.TxRate(), m.RxRate())
	}
}

// TxRate returns our line rate: bit/s of the packets' octets.
func (m *Modem) TxRate() int { return m.txFinal.Total * FS / TEpoch }

// RxRate returns the far side's line rate.
func (m *Modem) RxRate() int { return m.rxFinal.Total * FS / TEpoch }

// TurnOctets returns the payload of our longest turn (octets).
func (m *Modem) TurnOctets() int {
	return max(0, m.txFinal.Octets()-overhead) * m.cfg.TurnMax
}

// DuplexRate returns the data's rate one way (rx: the far side's) when
// both send all they can: a turn's payload each way over the time of
// both turns.
func (m *Modem) DuplexRate(rx bool) int {
	l := &m.txFinal
	if rx {
		l = &m.rxFinal
	}
	pay := int64(max(0, l.Octets()-overhead)) * 8 * int64(m.cfg.TurnMax)
	turn := int64(turnGap + preLen + TEpoch + m.cfg.TurnMax*TEpoch)
	return int(pay * FS / (2*turn + int64(m.rtd)))
}
