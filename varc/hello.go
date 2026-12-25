// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"math"
)

// The handshake (section 4): 300 bit/s DBPSK with a root raised cosine
// pulse, the caller's carrier at 1200 Hz and the answerer's at 2400 Hz,
// HDLC frames, and the CL, MS and ACK transaction.
//
// The receiver turns the line down by the carrier, filters it with the
// pulse, and compares each symbol with the one before. It does not
// recover the symbol clock: it reads the bits at eight phases of the
// symbol at the same time, each with its own HDLC receiver, and takes
// each frame whose FCS is correct. The handshake repeats its messages,
// so a frame that one phase reads is enough.

// The carriers and the baud of the handshake.
const (
	HelloBaud  = 300
	CallerHz   = 1200
	AnswererHz = 2400
)

const (
	helloLevel = 0.25 // the level at the centre of a symbol (4.1)
	rolloff    = 0.5
	half       = 5 // symbols of the pulse each side of its centre
	probeLevel = 0.04
	patienceS  = 4    // the answerer's patience for the ACK, s (4.6)
	bareS      = 0.8  // the far carrier with no probe: none comes, s
	unprobedS  = 6    // the most that an end waits for the probe, s
	passes     = 0.25 // an edge tone 6 dB down still passes (powers)
	quietTone  = 0.4  // a frequency with no tone, of the rate
	above      = 100  // the middle tones over the line there (20 dB)
	span       = 10   // symbols in a pulse of the transmitter
	phases     = 8    // the phases of the receiver
)

// probeTones are the probe tones (4.2), as fractions of the sample rate.
var probeTones = [7]float32{0.225, 0.375, 0.0125, 0.025, 0.45, 0.475, 0.4875}

// pulse returns the root raised cosine pulse x symbols from its centre,
// tapered with a raised cosine over its last 2 symbols each side (4.1).
func pulse(x float64) float64 {
	const a = rolloff
	t := math.Abs(x)
	if t >= half {
		return 0
	}
	var r float64
	switch {
	case t < 1e-9:
		r = 1 - a + 4*a/math.Pi
	case math.Abs(t-1/(4*a)) < 1e-9:
		r = a / math.Sqrt2 * ((1+2/math.Pi)*math.Sin(math.Pi/(4*a)) + (1-2/math.Pi)*math.Cos(math.Pi/(4*a)))
	default:
		r = (math.Sin(math.Pi*t*(1-a)) + 4*a*t*math.Cos(math.Pi*t*(1+a))) / (math.Pi * t * (1 - (4*a*t)*(4*a*t)))
	}
	taper := 1.0
	if t > half-2 {
		taper = 0.5 + 0.5*math.Cos(math.Pi*(t-(half-2))/2)
	}
	return r * taper
}

// HelloVoice is the transmitter of the handshake: bits to the shaped
// carrier.
type HelloVoice struct {
	step, turn, pace, into float32
	past                   [span]float32 // the newest first
	live                   int
	sign                   float32
	bits                   []byte
}

// Init makes a transmitter at fs samples/s on the carrier fc Hz.
func (v *HelloVoice) Init(fs, fc float32) {
	*v = HelloVoice{step: float32(2 * math.Pi * float64(fc) / float64(fs)), pace: HelloBaud / fs, into: 1, sign: 1}
}

// Bits adds bits to send after the others.
func (v *HelloVoice) Bits(b []byte) { v.bits = append(v.bits, b...) }

// Flags adds n flags to send after the others.
func (v *HelloVoice) Flags(n int) {
	for range n {
		v.bits = append(v.bits, 0, 1, 1, 1, 1, 1, 1, 0)
	}
}

// Frame adds a frame (its FCS added and its bits stuffed), then a flag.
func (v *HelloVoice) Frame(octets []byte) {
	fcs := CRC16(octets)
	o := append(append([]byte(nil), octets...), byte(fcs), byte(fcs>>8))
	ones := 0
	for _, c := range o {
		for k := range 8 {
			b := c >> k & 1
			v.bits = append(v.bits, b)
			if b != 0 {
				ones++
			} else {
				ones = 0
			}
			if ones == 5 {
				v.bits = append(v.bits, 0)
				ones = 0
			}
		}
	}
	v.Flags(1)
}

// Waiting returns the bits that wait.
func (v *HelloVoice) Waiting() int { return len(v.bits) }

// Clear sends no more bits: the last pulses end.
func (v *HelloVoice) Clear() { v.bits = v.bits[:0] }

// Silent tells that no bits wait and the last pulse has ended.
func (v *HelloVoice) Silent() bool { return len(v.bits) == 0 && v.live == 0 }

// Sample returns the next sample (full scale 1).
func (v *HelloVoice) Sample() float32 {
	if v.Silent() {
		return 0
	}
	if v.into += v.pace; v.into >= 1 {
		v.into--
		var s float32
		if len(v.bits) > 0 {
			if v.bits[0] == 0 {
				v.sign = -v.sign
			}
			v.bits = v.bits[1:]
			s = v.sign
		}
		if v.past[span-1] != 0 {
			v.live--
		}
		copy(v.past[1:], v.past[:span-1])
		v.past[0] = s
		if s != 0 {
			v.live++
		}
	}
	var y float64
	for k, p := range v.past {
		if p != 0 {
			y += float64(p) * pulse(float64(v.into)+float64(k)-half)
		}
	}
	if v.turn += v.step; v.turn > 2*math.Pi {
		v.turn -= 2 * math.Pi
	}
	return helloLevel * float32(y) * float32(math.Sin(float64(v.turn)))
}

// hdlc is one phase's HDLC receiver.
type hdlc struct {
	ones   int
	synced bool
	bits   []byte
}

// bit takes one bit, and returns the frame's octets (without the FCS)
// and true when a frame with a correct FCS ends.
//
//   - b: the bit.
//   - flags: counts the flags.
func (h *hdlc) bit(b byte, flags *uint32) ([]byte, bool) {
	if b != 0 {
		if h.ones++; h.ones >= 7 {
			h.synced = false
			h.bits = h.bits[:0]
			return nil, false
		}
		h.bits = append(h.bits, 1)
		return nil, false
	}
	switch h.ones {
	case 5: // a stuffed bit
		h.ones = 0
		return nil, false
	case 6:
		h.ones = 0
		*flags++
		var f []byte
		if h.synced && len(h.bits) >= 7 {
			h.bits = h.bits[:len(h.bits)-7]
			if len(h.bits) >= 24 && len(h.bits)%8 == 0 {
				o := make([]byte, len(h.bits)/8)
				for i, x := range h.bits {
					o[i/8] |= x << (i % 8)
				}
				n := len(o) - 2
				if fcs := CRC16(o[:n]); o[n] == byte(fcs) && o[n+1] == byte(fcs>>8) {
					f = o[:n]
				}
			}
		}
		h.bits = h.bits[:0]
		h.synced = true
		return f, f != nil
	}
	h.ones = 0
	h.bits = append(h.bits, 0)
	if len(h.bits) > 8*64 {
		h.bits = h.bits[:0]
		h.synced = false
	}
	return nil, false
}

// HelloEar is the receiver of the handshake: the frames of the far
// carrier.
type HelloEar struct {
	// Flags counts the flags received (any phase).
	Flags uint32

	fs, sps           float32
	down, summed      int
	sumR, sumI        float32
	cs, sn, dc, ds    float32 // the carrier
	h, zr, zi, yr, yi []float32
	at, yat           int
	n                 uint64
	next              [phases]float64
	hdlc              [phases]hdlc
	last              []byte
	lastAt            uint64
}

// Init makes a receiver at fs samples/s for the carrier fc Hz.
func (e *HelloEar) Init(fs, fc float32) {
	*e = HelloEar{fs: fs, down: 1, cs: 1}
	// above 8000 samples/s: the mean of each down samples turned down,
	// at 8000 samples/s
	if k := int(math.Round(float64(fs) / 8000)); k > 1 && math.Abs(float64(fs)-8000*float64(k)) < 0.5 {
		e.down = k
	}
	e.sps = fs / float32(e.down) / HelloBaud
	w := 2 * math.Pi * float64(fc) / float64(fs)
	e.dc, e.ds = float32(math.Cos(w)), float32(math.Sin(w))
	// the pulse over 3 symbols each side, as the matched filter
	l := int(math.Ceil(3 * float64(e.sps)))
	for i := -l; i <= l; i++ {
		e.h = append(e.h, float32(pulse(float64(i)/float64(e.sps))))
	}
	e.zr, e.zi = make([]float32, len(e.h)), make([]float32, len(e.h))
	ny := int(e.sps) + 4
	e.yr, e.yi = make([]float32, ny), make([]float32, ny)
	for p := range phases {
		e.next[p] = float64(p)*float64(e.sps)/phases + float64(len(e.h))
	}
}

// Sample takes one sample (full scale 1), and returns the octets of a
// frame (without the FCS) and true when a frame with a correct FCS ends
// at it.
func (e *HelloEar) Sample(x float32) ([]byte, bool) {
	// turned down by the carrier
	c, s := e.cs, e.sn
	e.cs = c*e.dc - s*e.ds
	e.sn = s*e.dc + c*e.ds
	if e.n&1023 == 0 {
		g := 1 / float32(math.Sqrt(float64(e.cs*e.cs+e.sn*e.sn)))
		e.cs *= g
		e.sn *= g
	}
	nh := len(e.h)
	if e.down > 1 {
		e.sumR += x * c
		e.sumI -= x * s
		if e.summed++; e.summed < e.down {
			return nil, false
		}
		e.zr[e.at] = e.sumR / float32(e.down)
		e.zi[e.at] = e.sumI / float32(e.down)
		e.sumR, e.sumI, e.summed = 0, 0, 0
	} else {
		e.zr[e.at] = x * c
		e.zi[e.at] = -x * s
	}
	e.at = (e.at + 1) % nh
	// the pulse's filter
	var yr, yi float32
	for i, k := 0, e.at; i < nh; i++ {
		yr += e.h[i] * e.zr[k]
		yi += e.h[i] * e.zi[k]
		if k++; k == nh {
			k = 0
		}
	}
	ny := len(e.yr)
	e.yr[e.yat], e.yi[e.yat] = yr, yi
	// the filtered value one symbol before, between two samples
	b0 := int(e.sps)
	fr := e.sps - float32(b0)
	k0, k1 := (e.yat+ny-b0)%ny, (e.yat+ny-b0-1)%ny
	pr := e.yr[k0] + (e.yr[k1]-e.yr[k0])*fr
	pi := e.yi[k0] + (e.yi[k1]-e.yi[k0])*fr
	d := yr*pr + yi*pi
	e.yat = (e.yat + 1) % ny
	var got []byte
	bit := byte(0)
	if d > 0 {
		bit = 1
	}
	for p := range phases {
		if float64(e.n) < e.next[p] {
			continue
		}
		e.next[p] += float64(e.sps)
		o, ok := e.hdlc[p].bit(bit, &e.Flags)
		if !ok {
			continue
		}
		// the same frame from another phase: once
		if bytes.Equal(o, e.last) && float64(e.n-e.lastAt) < float64(e.sps)*3 {
			continue
		}
		e.last, e.lastAt = o, e.n
		got = o
	}
	e.n++
	return got, got != nil
}

// ProbeEar is the ear for the far end's probe tones (4.2): the power of
// each tone in each tenth of a second, and from the last three, the fit
// for V.ARC/QAM that the line passes.
type ProbeEar struct {
	block, in int
	blocks    uint32
	// the 7 tones, then a frequency with none, for the noise
	step, at, re, im [8]float64
	last             [3][8]float64
	fit              int
}

// Init makes an ear at fs samples/s.
func (p *ProbeEar) Init(fs float32) {
	*p = ProbeEar{block: max(1, int(math.Round(float64(fs)/10))), fit: -1}
	for k := range 8 {
		f := quietTone
		if k < 7 {
			f = float64(probeTones[k])
		}
		p.step[k] = 2 * math.Pi * f
	}
}

// Sample takes one sample (full scale 1).
func (p *ProbeEar) Sample(x float32) {
	for k := range 8 {
		p.re[k] += float64(x) * math.Cos(p.at[k])
		p.im[k] -= float64(x) * math.Sin(p.at[k])
		if p.at[k] += p.step[k]; p.at[k] > 2*math.Pi {
			p.at[k] -= 2 * math.Pi
		}
	}
	if p.in++; p.in == p.block {
		p.tenth()
	}
}

// Fit returns the fit (0 to 3) once the probe was heard whole and
// steady, else -1.
func (p *ProbeEar) Fit() int { return p.fit }

// tenth takes a tenth of a second: its powers, then the fit by the last
// three.
func (p *ProbeEar) tenth() {
	p.last[0], p.last[1] = p.last[1], p.last[2]
	for k := range 8 {
		p.last[2][k] = p.re[k]*p.re[k] + p.im[k]*p.im[k]
		p.re[k], p.im[k] = 0, 0
	}
	p.in = 0
	p.blocks++
	if p.fit >= 0 || p.blocks < 3 {
		return
	}
	// the middle of the band in each of the three, there and steady
	least, most := math.Inf(1), 0.0
	for _, b := range p.last {
		m := (b[0] + b[1]) / 2
		least, most = min(least, m), max(most, m)
	}
	// 90 dB under a tone of the probe's level, as these powers
	tone := 0.5 * probeLevel * float64(p.block)
	if least < 1e-9*tone*tone || most > 2*least {
		return
	}
	mean := func(k int) float64 { return (p.last[0][k] + p.last[1][k] + p.last[2][k]) / 3 }
	// the two in the middle arrive alike, and well above the line's
	// noise, or it is not a probe
	if mean(0) > 8*mean(1) || mean(1) > 8*mean(0) || mean(0)+mean(1) < 2*above*mean(7) {
		return
	}
	ref := (mean(0) + mean(1)) / 2
	ok := func(k int) bool { return mean(k) >= passes*ref }
	switch {
	case ok(2) && ok(6):
		p.fit = 1
	case ok(3) && ok(5):
		p.fit = 2
	case ok(3) && ok(4):
		p.fit = 3
	default:
		p.fit = 0
	}
}

// LevelDB returns the power of tone k over the last three tenths,
// against the two tones in the middle (dB); for the log.
func (p *ProbeEar) LevelDB(k int) float64 {
	var m, ref float64
	for _, b := range p.last {
		m += b[k]
		ref += (b[0] + b[1]) / 2
	}
	return 10 * math.Log10(max(m, 1e-30)/max(ref, 1e-30))
}

// HelloState is the state of a handshake.
type HelloState int

// The states of a handshake.
const (
	HelloRunning HelloState = iota
	HelloDone
	HelloFailed
)

// The stages of the transaction.
const (
	stZeros = iota
	stFlags
	stCL
	stMS
	stReply
	stClosing
)

// Hello is the transaction of one end (4.6).
type Hello struct {
	caller    bool
	fs        float32
	own, far  Caps
	haveFar   bool
	sel       byte
	refused   bool
	stage     int
	state     HelloState
	voice     HelloVoice
	ear       HelloEar
	n, since  uint64
	probe     [7]float32
	probeOn   bool
	probeEar  ProbeEar
	measuring bool
	ready     bool
	carrierAt uint64
	why       string
}

// Init starts the handshake of the caller (caller) or the answerer at
// fs samples/s, with the capabilities own.
func (h *Hello) Init(caller bool, fs float32, own Caps) {
	*h = Hello{caller: caller, fs: fs, own: own, sel: NoMode}
	tx, rx := float32(CallerHz), float32(AnswererHz)
	if !caller {
		tx, rx = rx, tx
	}
	h.voice.Init(fs, tx)
	h.ear.Init(fs, rx)
	// 16 bits 0 for the far symbol clock, then flags (4.6)
	h.voice.Bits(make([]byte, 16))
	h.voice.Flags(1)
	h.stage = stFlags
	h.probeOn = fs <= 16000
	// the fit is only for V.ARC/QAM on a narrow line
	h.measuring = h.probeOn && own.Mod == ModQAM
	h.ready = !h.measuring
	h.own.Fit = 0
	h.probeEar.Init(fs)
}

// State returns the state of the handshake.
func (h *Hello) State() HelloState { return h.state }

// Selected returns the selected mode (when done).
func (h *Hello) Selected() byte { return h.sel }

// Far returns the far capabilities.
func (h *Hello) Far() Caps { return h.far }

// Why returns a line for the log when something occurs.
func (h *Hello) Why() string { return h.why }

// OwnFit returns the fit that this end asks for.
func (h *Hello) OwnFit() byte { return h.own.Fit }

// Probe returns the ear of the far probe (for the log).
func (h *Hello) Probe() *ProbeEar { return &h.probeEar }

// Probed tells that this end measured the far end's probe.
func (h *Hello) Probed() bool { return h.measuring && h.probeEar.Fit() >= 0 }

// received takes a message that arrived.
//
//   - m: the message, without its FCS.
func (h *Hello) received(m []byte) {
	if len(m) == 0 || m[0]>>4 != 1 {
		return
	}
	typ := m[0] & 15
	switch {
	case !h.caller && typ == MsgCL && len(m) == 1+CapsOctets && (h.stage == stFlags || h.stage == stMS):
		c, ok := DecodeCaps(m[1:])
		if !ok {
			return
		}
		h.far, h.haveFar = c, true
		h.sel = Agree(h.own, h.far)
		h.since = 0
		// the MS once this end's fit is known
		if h.stage == stFlags && h.ready {
			h.stage = stMS
		}
	case !h.caller && (typ == MsgACK || typ == MsgNAK) && len(m) == 1 && h.stage == stMS:
		h.refused = typ == MsgNAK
		h.voice.Clear()
		h.stage = stClosing
		h.why = "ACK received"
		if h.refused {
			h.why = "NAK received"
		}
	case h.caller && typ == MsgMS && len(m) == 2+CapsOctets && h.stage == stCL:
		c, ok := DecodeCaps(m[1:])
		if !ok {
			return
		}
		h.far, h.haveFar = c, true
		h.sel = Agree(h.own, h.far)
		h.refused = m[1+CapsOctets] != h.sel
		h.voice.Clear()
		h.stage = stReply
		h.why = "MS received, ACK sent"
		if h.refused {
			h.why = "MS received, NAK sent"
		}
	}
}

// Sample takes one sample in (full scale 1) and returns one out.
func (h *Hello) Sample(x float32) float32 {
	if h.state != HelloRunning {
		return 0
	}
	m, got := h.ear.Sample(x)
	h.since++
	h.n++
	if !h.ready {
		// the far probe measured; or the far carrier heard a while with
		// nothing under it; or nothing in a long time: fit 0
		h.probeEar.Sample(x)
		if h.carrierAt == 0 && (got || h.ear.Flags >= 3) {
			h.carrierAt = h.n
		}
		bare := h.carrierAt != 0 && h.n-h.carrierAt > uint64(bareS*h.fs)
		if h.probeEar.Fit() >= 0 || bare || h.n > uint64(unprobedS*h.fs) {
			h.own.Fit = byte(max(0, h.probeEar.Fit()))
			h.ready = true
			if h.haveFar {
				h.sel = Agree(h.own, h.far)
			}
		}
	}
	if got {
		h.since = 0
		h.received(m)
	}
	if h.stage == stMS && h.since > uint64(patienceS*h.fs) {
		h.why = "no ACK in 4 s: the mode starts"
		h.voice.Clear()
		h.stage = stClosing
	}
	h.speak()
	y := h.voice.Sample()
	if h.stage == stClosing && h.voice.Silent() {
		h.close()
		return 0
	}
	if h.probeOn {
		for i := range h.probe {
			if h.probe[i] += 2 * math.Pi * probeTones[i]; h.probe[i] > 2*math.Pi {
				h.probe[i] -= 2 * math.Pi
			}
			y += probeLevel * float32(math.Sin(float64(h.probe[i])))
		}
	}
	return y
}

// speak gives the voice what the stage sends next, once the bits before
// it went.
func (h *Hello) speak() {
	if h.voice.Waiting() != 0 {
		return
	}
	switch h.stage {
	case stFlags:
		switch {
		case h.caller && h.ready:
			h.stage = stCL
		case !h.caller && h.ready && h.haveFar:
			h.stage = stMS
		default:
			h.voice.Flags(1)
		}
	case stMS:
		h.voice.Frame(Message(MsgMS, &h.own, h.sel))
		h.voice.Flags(1)
	case stReply:
		h.voice.Flags(1)
		typ := byte(MsgACK)
		if h.refused {
			typ = MsgNAK
		}
		for range 3 {
			h.voice.Frame(Message(typ, nil, 0))
		}
		h.stage = stClosing
	}
	if h.stage == stCL && h.voice.Waiting() == 0 {
		h.voice.Frame(Message(MsgCL, &h.own, 0))
		h.voice.Flags(1)
	}
}

// close ends the handshake once the last message went: done, or failed
// and why.
func (h *Hello) close() {
	switch {
	case !h.haveFar:
		h.state, h.why = HelloFailed, "no capabilities from the far end"
	case h.sel == NoMode:
		h.state, h.why = HelloFailed, "no agreement"
	case h.refused:
		h.state, h.why = HelloFailed, "the far end did not agree"
	default:
		h.state = HelloDone
	}
}

// WatchSaid is what the far end said on the handshake's carrier.
type WatchSaid int

// What the far end can say.
const (
	SaidNothing WatchSaid = iota
	SaidSlowed
	SaidAgain
)

// Watch is the handshake's carrier for the rest of a call in a
// modulated mode (4.7): an ear for the far carrier and a voice on this
// end's own, for SLOWED and AGAIN.
type Watch struct {
	ear   HelloEar
	voice HelloVoice
}

// Init makes the watch of the caller or the answerer, at fs samples/s.
func (w *Watch) Init(caller bool, fs float32) {
	tx, rx := float32(CallerHz), float32(AnswererHz)
	if !caller {
		tx, rx = rx, tx
	}
	w.ear.Init(fs, rx)
	w.voice.Init(fs, tx)
}

// Hear takes one sample from the line, and returns what the far end
// said if a message ends at it (with the new speed of SLOWED).
func (w *Watch) Hear(x float32) (WatchSaid, byte) {
	f, ok := w.ear.Sample(x)
	if !ok || len(f) == 0 || f[0]>>4 != 1 {
		return SaidNothing, 0
	}
	switch {
	case f[0]&15 == MsgSLOWED && len(f) == 2:
		return SaidSlowed, f[1]
	case f[0]&15 == MsgAGAIN && len(f) == 1:
		return SaidAgain, 0
	}
	return SaidNothing, 0
}

// three says m three times, after 16 zeros and two flags for the far
// end's clock.
func (w *Watch) three(m []byte) {
	w.voice.Clear()
	w.voice.Bits(make([]byte, 16))
	w.voice.Flags(2)
	for range 3 {
		w.voice.Flags(1)
		w.voice.Frame(m)
		w.voice.Flags(1)
	}
}

// Tell says SLOWED with speed: three times, about 0.6 s.
func (w *Watch) Tell(speed byte) { w.three([]byte{0x10 | MsgSLOWED, speed}) }

// TellAgain says AGAIN: three times.
func (w *Watch) TellAgain() { w.three([]byte{0x10 | MsgAGAIN}) }

// Saying tells that a message is said.
func (w *Watch) Saying() bool { return !w.voice.Silent() }

// Say returns the next sample of what is said; 0 when nothing is.
func (w *Watch) Say() float32 {
	if w.voice.Silent() {
		return 0
	}
	return w.voice.Sample()
}
