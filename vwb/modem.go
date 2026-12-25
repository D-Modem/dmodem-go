// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/rs"
)

// The lengths of the start-up, in symbols, and the other constants.
const (
	lSync = 160 // the full-band sync of each side
	// echoTail is the longest time that we hear our own echo after we
	// sent it (184 ms: the buffers of the host in both directions, and
	// the pair). The sync of the far end is looked for only after it.
	echoTail = 32
	// lSync2 is the sync of the answerer on the default band (found
	// after the echo of the caller's own full-band sync).
	lSync2  = 48 + echoTail
	lSync3  = 24 // the sync of each side on the band of the plan
	snrFrom = 48 // the SNR is measured from this symbol of the far sync
	echoAt  = 60 // the answerer measures its echo then
	// repeatC and repeatA are the tones that carry each message bit:
	// the caller's (its low band, the best of the pair) and the
	// answerer's (its high band).
	repeatC = 2
	repeatA = 4
	txLevel = 5000 // the RMS of the full band, of 32767
	rsN     = 255
	rsK     = 239
	// qpsk is the level of each axis of a QPSK point.
	qpsk = 0.70710678
)

// ErrRate tells that the modem cannot run at the sample rate.
var ErrRate = errors.New("vwb: the sample rate is not 48000, 96000 or 192000 Hz")

// Config is the configuration of a modem.
type Config struct {
	Fs        int     // the sample rate: 48000, 96000 or 192000 Hz
	Calling   bool    // the caller (the lower band)
	MaxBits   int     // the most bits on a tone; 0 means MaxBits
	MarginDB  float32 // the margin over what the bits of a tone need; 0 means 4 dB
	Guard     int     // the tones between the bands; 0 means 4
	MaxGainDB float32 // the range of the fine gains; 0 means 2.5 dB
	Lo, Hi    int     // the band; 0 means by Fs
	TimeoutS  int     // the time without data before Failed; 0 means 60 s
}

// State is the state of a modem.
type State int

// The states of a modem.
const (
	Startup State = iota // the start-up
	Data                 // data in both directions
	Failed               // no data in time
)

// The states of the transmitter.
const (
	txSilent = iota
	txProbe
	txSync
	txSeg
	txIdle
	txMsg
	txSync3
	txData
)

// The states of the receiver.
const (
	rxProbeWait = iota // answerer: the probe of the caller
	rxEcho             // answerer: the echo of its own sync
	rxDetect           // the full-band sync of the far end
	rxTrain            // its sync: timing, H, SNR, the segue
	rxDetect2          // caller: the sync of the answerer on its band
	rxTrain2           // its sync on the default band
	rxMsg              // frames
	rxSync3            // the sync on the band of the plan
	rxData
)

// The types of the frames of the message channel.
const (
	msgIdle = 0
	msgSNR  = 1
	msgPlan = 2
	msgGo   = 3
)

// Modem is one end of V.wb.
type Modem struct {
	cfg    Config
	src    func() byte
	sink   func([]byte)
	state  State
	why    string
	log    strings.Builder
	n, cp  int // the FFT and the cyclic prefix
	s      int // the samples of a symbol
	klo    int // the band of the pair, [klo, khi)
	khi    int
	kprobe int
	split  int     // the first tone of the upper band
	scale  float32 // the amplitude of a unit tone
	fft    dsp.FFT
	interp *dsp.Interp
	xsync  []complex64 // the sync symbol, QPSK by tone
	full   Loading     // the whole band, for the sync
	ybuf   []complex64 // a window's FFT (scratch)
	vbuf   []complex64 // a symbol to send (scratch)
	xbuf   []complex64 // the points of a symbol to send (scratch)

	// The receiver: the samples of the line, then those of the far
	// clock.
	lineIn, rxHist dsp.History
	clk            Clock
	lineT          int64 // the index of the next line sample
	rxNext         int64 // the next far clock sample made
	win            int64 // the start of the next window
	adv            int   // the window starts that much before the end of the prefix
	rxState        int
	rxCount        int // windows in the state
	rxTotal        int
	detectHits     int
	detectLast     int
	detectAt       int64
	h              []complex64 // the channel, by tone
	errPow         []float32   // data: the error power of the decisions
	sigAcc         []float64
	noiseAcc       []float64
	accN           int
	snrRx          []float32 // measured, dB, by tone
	snrFar         []float32 // the far end's of our signal
	segs           int
	lost           int

	// The transmitter's samples: the answerer's on the far clock (that
	// of its receiver), the caller's on its own.
	txHist     dsp.History
	txNext     int64 // the next sample made
	txGrid     int64 // where the symbols of the answerer start
	align      bool  // the next symbol on txGrid
	txState    int
	txCount    int
	txLeft     int
	txBand     *Loading // the band of the sync and the segue
	txAfterSeg int
	probePhase float64
	// echo is the delay of our echo, modulo a symbol: the answerer
	// aligns its symbols with it, the caller sets the shift of the plan
	// from it.
	echo    int64
	shift   int   // the symbols of the answerer later by this from the sync of the plan on
	pad     int   // zeros to send first
	echoTx0 int64 // where our full-band sync started

	// The message channel: frames of a fixed number of symbols.
	msgTx, msgRx             Loading
	edge                     int // the tones of each band
	repTx, repRx             int // the tones that carry each bit
	frameSymsTx, frameSymsRx int
	framePayTx, framePayRx   int // the payload octets
	frameOut                 []byte
	whiten                   []byte // XORed on the bits of a frame
	framePos                 int
	frameSoft                []float32
	slot                     []float32
	frameRxSym               int
	txMsg                    byte
	goLeft                   int // our GOs still to send
	sentGo                   bool
	planOK                   bool // we have the plan
	farGoLeft                int  // the frames of the far end before it switches
	plan                     []byte

	// Data.
	tx, rx           Loading
	rsc              *rs.Code
	depthTx, depthRx int
	scr, dscr        uint32
	txBits           []byte // the bits that wait for symbols
	txBitPos         int
	rxOctets         []byte
	rxAcc            uint32
	rxAccN           int
	cwTotal          int64
	cwFixed          int64
	cwFailed         int64
	cwHist           []bool // the last codewords: true failed
	cwHistPos        int
	snrDB            float32
	txData, rxData   bool
	retrains         int
	sinceData        int64 // line samples without data
	cw               [rsN]byte
	out              [rsK]byte
}

// mod returns x modulo m in [0, m).
func mod(x, m int64) int64 {
	r := x % m
	if r < 0 {
		r += m
	}
	return r
}

// norm returns |z|^2.
func norm(z complex64) float32 { return real(z)*real(z) + imag(z)*imag(z) }

// polar returns the unit complex number at the angle th.
func polar(th float64) complex64 {
	s, c := math.Sincos(th)
	return complex(float32(c), float32(s))
}

// New makes a modem.
//
//   - c: its configuration.
//   - src: gives the octet to send next (0xff when there is no data).
//   - sink: takes the octets received.
func New(c Config, src func() byte, sink func([]byte)) (*Modem, error) {
	if c.Fs != 48000 && c.Fs != 96000 && c.Fs != 192000 {
		return nil, ErrRate
	}
	if c.MaxBits == 0 {
		c.MaxBits = MaxBits
	}
	if c.MarginDB == 0 {
		c.MarginDB = 4
	}
	if c.Guard == 0 {
		c.Guard = 4
	}
	if c.MaxGainDB == 0 {
		c.MaxGainDB = 2.5
	}
	if c.TimeoutS == 0 {
		c.TimeoutS = 60
	}
	m := &Modem{cfg: c, src: src, sink: sink, interp: sharedInterp()}
	m.n = 512 * c.Fs / 96000
	m.cp = m.n * 40 / 512
	m.s = m.n + m.cp
	m.adv = m.cp / 2
	m.klo = 21
	if c.Lo != 0 {
		m.klo = c.Lo
	}
	m.khi = min(193, m.n*2/5+1)
	if c.Hi != 0 {
		m.khi = c.Hi
	}
	m.kprobe = 24
	m.scale = float32(txLevel / math.Sqrt(2*float64(m.khi-m.klo)))
	m.fft.Init(m.n)
	m.ybuf = make([]complex64, m.n)
	m.vbuf = make([]complex64, m.n)
	m.xbuf = make([]complex64, m.n/2)
	// The sync symbol: QPSK from a PRBS (x^9 + x^5 + 1).
	m.xsync = make([]complex64, m.n/2)
	reg := uint32(0x1ff)
	for k := range m.xsync {
		var b [2]float32
		for j := range b {
			bit := (reg>>8 ^ reg>>4) & 1
			reg = (reg<<1 | bit) & 0x1ff
			b[j] = qpsk
			if bit != 0 {
				b[j] = -qpsk
			}
		}
		m.xsync[k] = complex(b[0], b[1])
	}
	m.full.Band(m.n, m.klo, m.khi, 2, 0)
	// The whitening of the message channel: x^15 + x^14 + 1.
	m.whiten = make([]byte, 1<<15)
	wr := uint32(1)
	for i := range m.whiten {
		b := (wr>>14 ^ wr>>13) & 1
		wr = (wr<<1 | b) & 0x7fff
		m.whiten[i] = byte(b)
	}
	// The bands of the message channel: the lowest and the highest 30%
	// of the tones. The split of the plan is always between them, so
	// that no side receives on the messages of the other while one side
	// uses the plan and the other does not yet.
	m.edge = max(16, (m.khi-m.klo)*3/10)
	var lower, upper Loading
	lower.Band(m.n, m.klo, m.klo+m.edge, 2, 4)
	upper.Band(m.n, m.khi-m.edge, m.khi, 2, 4)
	m.msgTx, m.msgRx = upper, lower
	m.repTx, m.repRx = repeatA, repeatC
	if c.Calling {
		m.msgTx, m.msgRx = lower, upper
		m.repTx, m.repRx = repeatC, repeatA
	}
	// The frames of the answerer carry the SNR, those of the caller the
	// plan.
	nt := m.khi - m.klo
	aPay, cPay := nt, 4+2*nt
	m.framePayTx, m.framePayRx = aPay, cPay
	if c.Calling {
		m.framePayTx, m.framePayRx = cPay, aPay
	}
	m.frameSymsTx = frameSyms(&m.msgTx, m.framePayTx, m.repTx)
	m.frameSymsRx = frameSyms(&m.msgRx, m.framePayRx, m.repRx)
	m.rsc, _ = rs.New(rsN, rsK)
	m.lineIn.Init(4*m.s + 4*dsp.InterpHalf)
	m.rxHist.Init(8 * m.s)
	m.txHist.Init(8 * m.s)
	m.h = make([]complex64, m.n/2)
	m.errPow = make([]float32, m.n/2)
	m.snrRx = make([]float32, m.n/2)
	m.snrFar = make([]float32, m.n/2)
	m.sigAcc = make([]float64, m.n/2)
	m.noiseAcc = make([]float64, m.n/2)
	m.cwHist = make([]bool, 32)
	m.clk.R = 1
	side := "answerer"
	if c.Calling {
		side = "caller"
	}
	m.logf("V.wb %s at %d Hz: FFT %d, prefix %d, tones %d-%d, %.1f symbols/s",
		side, c.Fs, m.n, m.cp, m.klo, m.khi-1, float64(c.Fs)/float64(m.s))
	m.restart()
	return m, nil
}

// frameSyms returns the symbols of a frame of the message channel.
//
//   - l: the band of the channel.
//   - payload: the payload octets.
//   - rep: the tones that carry each bit.
func frameSyms(l *Loading, payload, rep int) int {
	nb := 0
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] == 2 {
			nb += 2
		}
	}
	per := nb / rep
	bits := (3 + payload + 4) * 8
	return (bits + per - 1) / per
}

// interpTab is the interpolator that all modems share: its table is
// the same for all.
var interpTab *dsp.Interp

// sharedInterp returns interpTab, made at its first use.
func sharedInterp() *dsp.Interp {
	if interpTab == nil {
		interpTab = dsp.NewInterp()
	}
	return interpTab
}

// logf adds a line to the log, with the line time.
func (m *Modem) logf(format string, args ...any) {
	fmt.Fprintf(&m.log, "%.3f s: ", float64(m.lineT)/float64(m.cfg.Fs))
	fmt.Fprintf(&m.log, format, args...)
	m.log.WriteByte('\n')
}

// TakeLog returns the lines of the log since the last call.
func (m *Modem) TakeLog() string {
	s := m.log.String()
	m.log.Reset()
	return s
}

// State returns the state: the start-up, data, or failed.
func (m *Modem) State() State { return m.state }

// Connected tells that data goes in both directions.
func (m *Modem) Connected() bool { return m.state == Data }

// TxRate returns the data rate that we send, in bit/s of octets.
func (m *Modem) TxRate() int { return m.rateOf(&m.tx) }

// RxRate returns the data rate that we receive, in bit/s of octets.
func (m *Modem) RxRate() int { return m.rateOf(&m.rx) }

// TxLoading returns the tones of the plan that we send on.
func (m *Modem) TxLoading() *Loading { return &m.tx }

// RxLoading returns the tones of the plan that we receive on.
func (m *Modem) RxLoading() *Loading { return &m.rx }

// Retrains returns the start-ups after the first.
func (m *Modem) Retrains() int { return m.retrains }

// Codewords returns the codewords received: all, corrected and failed.
func (m *Modem) Codewords() (total, corrected, failed int64) {
	return m.cwTotal, m.cwFixed, m.cwFailed
}

// ClockPPM returns the clock of the receiver: far samples for each of
// ours, less 1, in ppm.
func (m *Modem) ClockPPM() float64 { return (m.clk.R - 1) * 1e6 }

// SNR returns the mean SNR in dB of the tones received in data.
func (m *Modem) SNR() float32 { return m.snrDB }

// Why returns why the modem failed.
func (m *Modem) Why() string { return m.why }

// FFTSize returns the points of the FFT.
func (m *Modem) FFTSize() int { return m.n }

// SymbolLen returns the samples of a symbol, with its cyclic prefix.
func (m *Modem) SymbolLen() int { return m.s }

// restart starts the start-up from the beginning: the caller probes,
// the answerer listens for the probe.
func (m *Modem) restart() {
	m.rxState = rxProbeWait
	if m.cfg.Calling {
		m.rxState = rxDetect
	}
	m.rxCount = 0
	m.detectHits = 0
	m.segs = 0
	m.lost = 0
	m.planOK = false
	m.farGoLeft = 0
	m.goLeft = 0
	m.echo = -1
	m.echoTx0 = -1
	m.shift = 0
	m.pad = 0
	m.txData, m.rxData = false, false
	m.frameRxSym = 0
	m.frameSoft = m.frameSoft[:0]
	if m.cfg.Calling {
		m.txSet(txProbe, 0)
	} else {
		m.txSet(txSilent, 0)
	}
	if m.state == Data {
		m.state = Startup
	}
}

// retrain starts the start-up again, unless the modem failed.
//
//   - why: the cause, for the log.
func (m *Modem) retrain(why string) {
	if m.state == Failed {
		return
	}
	m.logf("retrain: %s", why)
	m.retrains++
	m.restart()
}

// txSet sets the transmitter to the state t, for n symbols where the
// state counts them.
func (m *Modem) txSet(t, n int) {
	m.txState = t
	m.txLeft = n
	m.txCount = 0
}

// Process takes n line samples and gives n samples to send.
//
//   - in: the samples received.
//   - out: the samples to send, as many as in.
func (m *Modem) Process(in, out []int16) {
	for _, x := range in {
		m.lineIn.Push(float32(x))
	}
	// The receiver: the samples of the far clock, a window at a time.
	for {
		t := m.clk.Line(float64(m.rxNext))
		if math.Floor(t)+dsp.InterpHalf >= float64(m.lineIn.End()) {
			break
		}
		m.rxHist.Push(m.interp.At(&m.lineIn, t))
		m.rxNext++
		if m.rxNext >= m.win+int64(m.n) {
			m.window(m.win, m.ybuf)
			m.win += int64(m.s)
			m.rxSymbol(m.ybuf)
			m.rxTotal++
		}
	}
	// The transmitter: the answerer's on the far clock (that of the
	// receiver), the caller's on its own.
	for i := range out {
		var y float32
		if m.cfg.Calling {
			for m.txNext <= m.lineT {
				m.txSymbol()
			}
			y = m.txHist.At(m.lineT)
		} else {
			u := m.clk.Virt(float64(m.lineT))
			for float64(m.txNext) <= math.Floor(u)+dsp.InterpHalf {
				m.txSymbol()
			}
			y = m.interp.At(&m.txHist, u)
		}
		out[i] = int16(math.Round(float64(min(max(y, -32767), 32767))))
		m.lineT++
	}
	if m.state != Data && m.state != Failed {
		m.sinceData += int64(len(in))
		if m.sinceData > int64(m.cfg.TimeoutS)*int64(m.cfg.Fs) {
			m.state = Failed
			m.why = "no data connection in time"
			m.logf("failed: %s", m.why)
		}
	} else {
		m.sinceData = 0
	}
}

// window puts the FFT of the window of the receiver at the far sample
// at into y.
func (m *Modem) window(at int64, y []complex64) {
	for i := range m.n {
		y[i] = complex(m.rxHist.At(at+int64(i)), 0)
	}
	m.fft.Forward(y)
}
