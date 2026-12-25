// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"bytes"
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/varc"
	"github.com/D-Modem/dmodem-go/vcvm"
)

// V.8 (ANSam, CM, JM and CJ) is the start of the V.34 pump, as in
// dsp/dp_v34.cpp of the C++ modem. The octets of the messages are those
// of Tables 2 to 6/V.8.

// The CM and JM octets (Tables 3 to 6/V.8).
const (
	v8Mod1V34        = 0x40 // in the first modulation octet
	v8Mod1HDX        = 0x80 // V.34 half-duplex
	v8CallfSend      = 0x81 // the call function: T.30 sending
	v8CallfPoll      = 0xA1 // and T.30 receiving (a poll)
	v8Mod1PCM        = 0x20 // a PCM modem availability octet follows
	v8CatMod         = 0x05 // the category tags (bits 0 to 4)
	v8CatAccess      = 0x0D
	v8CatPCM         = 0x07
	v8CatCallf       = 0x01 // the call function (Table 3/V.8)
	v8AccessDigital  = 0x80
	v8AccessCallCell = 0x20 // the call DCE on a cellular link
	v8CatProt        = 0x0A // the protocol category (Table 6/V.8)
	v8ProtLAPM       = 0x20 // prot0's option bits 100: LAPM
	v8PCMAnalogue    = 0x20 // V.90 and V.92 analogue modem
	v8PCMDigital     = 0x40 // V.90 and V.92 digital modem
	v8PCMV91         = 0x80
	v8Mod2V32        = 0x01 // in the first extension octet
	v8Mod2V22        = 0x02
	v8Mod3V23        = 0x04 // in the second extension octet (duplex)
	v8Mod3V21        = 0x80
)

// The messages, from their sync octet on.
var (
	// v8Msg is our CM or JM: a V-series data call; V.34, V.32bis,
	// V.22bis, V.23 (duplex) and V.21; LAPM; PSTN access. A JM has the
	// modulations that both modems have.
	v8Msg = []byte{0xe0, 0xc1, 0x45, 0x13, 0x94, 0x2a, 0x0d}
	// v8FaxMsg is a fax call's (V.34 half-duplex): the call function
	// (filled in), V.34 half-duplex; V.17, V.29 and V.27ter, V.21;
	// PSTN access.
	v8FaxMsg = []byte{0xe0, 0x81, 0x85, 0xd4, 0x90, 0x0d}
	// v8X2cMsg is the CM of x2's client (as the Courier's): V.34
	// alone, no protocol octet, PSTN access.
	v8X2cMsg = []byte{0xe0, 0xc1, 0x45, 0x10, 0x10, 0x0d}
)

// The levels of the V.8 signals.
const (
	v34Level   = 2988.0             // the tones, INFO sequences and L2: about 2990 rms
	v34ToneAmp = v34Level * 1.41421 // the peak of a tone at that level
	ansamAmp   = 3200.0             // ANSam's peak
	v34Srate   = 9600               // the pump's own sample rate
	v8FskBaud  = 300                // V.8 on V.21
	v8AnsHz    = 2100               // the answer tone
	v8AmHz     = 15                 // ANSam's amplitude modulation
	v8RevMs    = 450                // ANSam's phase reversals
	v8CMHigh   = 1180               // CM and CJ on V.21 channel 1 (space)
	v8CMLow    = 980                // (mark)
	v8JMHigh   = 1850               // JM on V.21 channel 2 (space)
	v8JMLow    = 1650               // (mark)
	v8AAHz     = 1800               // a V.32 caller's AA tone
	v8AAMinAmp = 300                // its least amplitude
)

// bitQ is a queue of bits to send, one bit in each byte, in time order.
type bitQ struct {
	b   []byte
	pos int
}

// reset empties the queue.
func (q *bitQ) reset() { q.b, q.pos = q.b[:0], 0 }

// put appends the nbits low bits of val, least significant first.
func (q *bitQ) put(val uint32, nbits int) {
	for i := 0; i < nbits && len(q.b) < 256; i++ {
		q.b = append(q.b, byte(val>>i)&1)
	}
}

// putOctet appends a V.8 octet: a start bit, the octet from its least
// significant bit, and a stop bit.
func (q *bitQ) putOctet(c byte) {
	q.put(0, 1)
	q.put(uint32(c), 8)
	q.put(1, 1)
}

// makeCJ sets the queue to CJ: three zero octets, framed.
func (q *bitQ) makeCJ() {
	q.reset()
	for i := 0; i < 3; i++ {
		q.putOctet(0)
	}
}

// done tells that all the bits went out.
func (q *bitQ) done() bool { return q.pos >= len(q.b) }

// v8Opts are the modes that the V.8 messages offer. Most of them come
// with later parts of the port; V.8 itself handles their octets.
type v8Opts struct {
	caller  bool
	hdx     bool // V.34 half-duplex for a fax machine
	hdxSend bool // the fax caller sends (else it polls)
	x2c     bool // x2's client
	v90     bool // V.90 as the digital modem
	v90a    bool // V.90 as the analogue modem
	v91     bool
	// vcvm offers V.cvm: its information field (vcvmCaps) in the
	// message, V.22 and V.21 its fallback, nothing above V.22.
	vcvm     bool
	vcvmCaps vcvm.Caps
	// varc offers V.ARC (VARC, VARCQ or VARCP): its block in the
	// message beside the other modulations, 0 for none. V.ARC goes
	// before V.34 when both have it.
	varc ID
	// varcWires sets the bit of one pair of wires in V.ARC's block.
	varcWires bool
	// low is the low speed modulation that V.8 runs for alone (a
	// forced V.21 caller that heard ANSam), 0 for none.
	low ID
	// only is set when automode is off: the CM and the JM have the
	// modulation alone, no slower one.
	only bool
}

// v8Part is V.8 in the V.34 pump: ANSam and V.8's transmitter, the
// receiver of CM, JM, CJ and V.92's QC frames, and the choice of the
// modulation.
type v8Part struct {
	opts  v8Opts
	ansam dsp.Osc
	amOsc dsp.Osc
	sign  float32 // ANSam's phase
	fsk   FskBitTx
	tx    bitQ
	// repeat sends the message again when it is done.
	repeat bool
	// jmFlip turns the carrier over at each repeat (x2's server's JM):
	// jmNeg is set while it is turned.
	jmFlip bool
	jmNeg  bool
	// The receiver.
	v21         FskDemod
	sr          uint32 // the bit window, newest in bit 19
	sync        bool
	bits        int
	rx, last    []byte
	ok          bool // two identical CM or JM
	zeros       int  // zero octets in a row (CJ)
	cj          bool
	remote      []byte
	own         []byte // our CM or JM, for the statistics
	dp          ID     // the modulation agreed in V.8 when not V.34
	qcN         int    // bits of a QC frame after its sync, -1: none
	evQC        bool   // a QC frame came
	qcFrame     uint16 // the last one
	qcLAPM      bool
	adaptive    bool // a fax call's CM is told (Fax)
	blkE, cmE   float32
	blkN, quiet int
	ansLo       dsp.Osc
	lp1, lp2    dsp.Cplx
	envSum      float64
	env15Re     float64
	env15Im     float64
	envCos      float64
	envSin      float64
	ansPeak     float32
	ansGone     int
	envN        int
	aa          dsp.Goertzel
	aaBlocks    int
	srate       int
}

// init sets up V.8 at the sample rate srate.
func (v *v8Part) init(opts v8Opts, srate int) {
	v.opts = opts
	v.srate = srate
	v.ansam.SetFreq(v8AnsHz, srate)
	v.amOsc.SetFreq(v8AmHz, srate)
	v.sign = 1
	v.ansLo.SetFreq(-v8AnsHz, srate)
	v.aa.Init(v8AAHz, srate/50, srate)
	v.qcN = -1
	if opts.caller {
		// CM goes out on V.21 channel 1, JM comes on channel 2.
		v.v21.Init(v8JMLow, v8JMHigh, v8FskBaud, srate)
	} else {
		v.v21.Init(v8CMLow, v8CMHigh, v8FskBaud, srate)
	}
}

// remoteCat returns the remote's octet of a V.8 category (tag in the
// low 5 bits), or -1.
func (v *v8Part) remoteCat(tag int) int {
	for i := 1; i < len(v.remote); i++ {
		if int(v.remote[i])&0x1F == tag {
			return int(v.remote[i])
		}
	}
	return -1
}

// remoteMod returns the remote's modulation octet k (0: the first, 1
// and 2: its extension octets), 0 when it has none.
func (v *v8Part) remoteMod(k int) int {
	j := -1
	for i := 1; i < len(v.remote); i++ {
		c := int(v.remote[i])
		switch {
		case c&0x1F == v8CatMod:
			j = 0
		case j >= 0 && c&0x18 == 0x10:
			j++
		default:
			j = -1
		}
		if j == k {
			return c
		}
	}
	return 0
}

// faxCall tells whether the remote's CM is a fax call's: its call
// function (Table 3/V.8) is to send or receive a fax (T.30).
func (v *v8Part) faxCall() bool {
	c := v.remoteCat(v8CatCallf)
	return c >= 0 && (c>>5 == 4 || c>>5 == 5)
}

// remoteV34 tells whether V.34 is in the remote's CM or JM.
func (v *v8Part) remoteV34() bool {
	c := v.remoteCat(v8CatMod)
	return c >= 0 && c&v8Mod1V34 != 0
}

// v90Both tells that both ends offer the two ends of V.90 (D-Modem on
// a digital line offers both): the caller is then the analogue modem.
func (v *v8Part) v90Both() bool {
	c := v.remoteCat(v8CatPCM)
	return v.opts.v90 && v.opts.v90a && c >= 0 && c&v8PCMAnalogue != 0 && c&v8PCMDigital != 0
}

// v90 tells that V.90 runs with us as the digital modem.
func (v *v8Part) v90() bool {
	c := v.remoteCat(v8CatPCM)
	return v.opts.v90 && c >= 0 && c&v8PCMAnalogue != 0 && !v.v91() && !(v.v90Both() && v.opts.caller)
}

// v90a tells that V.90 runs with us as the analogue modem.
func (v *v8Part) v90a() bool {
	c := v.remoteCat(v8CatPCM)
	return v.opts.v90a && c >= 0 && c&v8PCMDigital != 0 && !v.v91() && !(v.v90Both() && !v.opts.caller)
}

// v91 tells that V.91 runs: both offer it, and the remote is not an
// analogue V.90 modem alone.
func (v *v8Part) v91() bool {
	c := v.remoteCat(v8CatPCM)
	return v.opts.v91 && c >= 0 && c&v8PCMV91 != 0 && (c&v8PCMAnalogue == 0 || c&v8PCMDigital != 0)
}

// v8vcvm tells that both offer V.cvm: its information field in our
// options and in the remote's CM or JM.
func (v *v8Part) v8vcvm() bool {
	if !v.opts.vcvm {
		return false
	}
	_, ok := vcvm.V8Find(v.remote)
	return ok
}

// varcFlags returns the flags of V.ARC's block in V.8 and V.8 bis: the
// modulation of the mode, and the bit of one pair of wires.
//
//   - id: the mode of V.ARC offered (VARC, VARCQ or VARCP).
//   - wires: the bit of one pair of wires.
func varcFlags(id ID, wires bool) byte {
	mod := byte(varc.ModDMT)
	switch id {
	case VARCQ:
		mod = byte(varc.ModQAM)
	case VARCP:
		mod = byte(varc.ModPCM)
	}
	if wires {
		mod |= varc.V8TwoWire
	}
	return mod
}

// v8varcWires returns " (the far end set to one pair of wires)" when
// the remote's V.ARC block has that bit, else "" (for the log).
func (v *v8Part) v8varcWires() string {
	if f, ok := varc.V8Find(v.remote); ok && v.opts.varc != 0 && f&varc.V8TwoWire != 0 {
		return " (the far end set to one pair of wires)"
	}
	return ""
}

// v8varc tells that both offer V.ARC: its block in our options and in
// the remote's CM or JM.
func (v *v8Part) v8varc() bool {
	if v.opts.varc == 0 {
		return false
	}
	_, ok := varc.V8Find(v.remote)
	return ok
}

// choice returns the modulation of a JM without V.34 (the answerer
// chose what both have): the best of it, or 0 for none.
func (v *v8Part) choice() ID {
	m2, m3 := v.remoteMod(1), v.remoteMod(2)
	if v.opts.low != 0 {
		var ok bool
		switch v.opts.low {
		case V21:
			ok = m3&v8Mod3V21 != 0
		case V23:
			ok = m3&v8Mod3V23 != 0
		default:
			ok = m2&v8Mod2V22 != 0
		}
		if ok {
			return v.opts.low
		}
		return 0
	}
	switch {
	case v.v8vcvm():
		return VCVM
	case v.v8varc():
		return v.opts.varc
	case m2&v8Mod2V32 != 0:
		return V32bis
	case m2&v8Mod2V22 != 0:
		return V22bis
	case m3&v8Mod3V23 != 0:
		return V23
	case m3&v8Mod3V21 != 0:
		return V21
	}
	return 0
}

// makeMsg sets the queue to our CM (caller) or JM (answerer). A JM
// repeats what both modems have.
func (v *v8Part) makeMsg() {
	o := &v.opts
	q := &v.tx
	put := func(c int) {
		q.putOctet(byte(c))
		if len(v.own) < 64 {
			v.own = append(v.own, byte(c))
		}
	}
	v.own = v.own[:0]
	msg := v8Msg
	switch {
	case o.hdx:
		msg = v8FaxMsg
	case o.x2c && o.caller:
		msg = v8X2cMsg
	}
	callf := 0
	if o.hdx {
		switch {
		case !o.caller:
			callf = v.remoteCat(v8CatCallf)
		case o.hdxSend:
			callf = v8CallfSend
		default:
			callf = v8CallfPoll
		}
	}
	pcm := 0
	if o.v90 {
		pcm |= v8PCMDigital
	}
	if o.v91 {
		pcm |= v8PCMV91
	}
	if o.v90a {
		pcm |= v8PCMAnalogue
	}
	q.reset()
	q.put(0x3FF, 10)
	// In a JM what both have: V.90 when the CM had its other end, V.91
	// when it had V.91.
	if !o.caller {
		c := max(v.remoteCat(v8CatPCM), 0)
		if c&v8PCMAnalogue == 0 {
			pcm &^= v8PCMDigital
		}
		if c&v8PCMDigital == 0 {
			pcm &^= v8PCMAnalogue
		}
		if c&v8PCMV91 == 0 {
			pcm &^= v8PCMV91
		}
	}
	k := -1
	for i, b := range msg {
		c := int(b)
		if callf > 0 && c&0x1F == v8CatCallf {
			c = callf
		}
		// The modulation octets: in a JM what the CM has too.
		switch {
		case c&0x1F == v8CatMod:
			k = 0
		case k >= 0 && c&0x18 == 0x10:
			k++
		default:
			k = -1
		}
		if !o.caller && k >= 0 {
			mask := 0x18
			if k == 0 {
				mask = 0x1F
			}
			c &= v.remoteMod(k) | mask
		}
		// For a low speed modulation alone: only its bit.
		if o.low != 0 {
			switch k {
			case 0:
				c &^= v8Mod1V34
			case 1:
				c = 0x10
				if o.low == V22 || o.low == V22bis {
					c |= v8Mod2V22
				}
			case 2:
				c = 0x10
				if o.low == V23 {
					c |= v8Mod3V23
				} else if o.low == V21 {
					c |= v8Mod3V21
				}
			}
		}
		// Automode off: no V.32bis, V.22bis, V.23 or V.21.
		if o.only && o.low == 0 && !o.vcvm && !o.hdx && k >= 1 {
			c = 0x10
		}
		// V.cvm: V.22 and V.21 its fallback, nothing above V.22.
		if o.vcvm {
			switch k {
			case 0:
				c &^= v8Mod1V34
			case 1:
				c &^= v8Mod2V32
			case 2:
				c &^= v8Mod3V23
			}
		}
		if pcm != 0 && c&0x1F == v8CatMod {
			c |= v8Mod1PCM
		}
		if pcm&(v8PCMDigital|v8PCMV91) != 0 && c&0x1F == v8CatAccess {
			c |= v8AccessDigital
		}
		// A JM's protocol octet: only for a CM that asks for LAPM
		// (Table 6/V.8, 7.4/V.8).
		if !o.caller && c&0x1F == v8CatProt {
			if r := v.remoteCat(v8CatProt); r < 0 || r&0xE0 != v8ProtLAPM {
				continue
			}
		}
		// A JM's b5 of the PSTN access octet: the CM's b5, and nothing
		// else (7.4/V.8).
		if !o.caller && c&0x1F == v8CatAccess {
			r := v.remoteCat(v8CatAccess)
			c &^= v8AccessCallCell
			if r >= 0 {
				c |= r & v8AccessCallCell
			}
		}
		if i == 0 {
			q.putOctet(byte(c)) // (the sync octet)
		} else {
			put(c)
		}
	}
	if pcm != 0 {
		put(v8CatPCM | pcm)
	}
	// The information field of V.cvm (Annex A/V.cvm); in a JM where the
	// CM had it.
	if o.vcvm && (o.caller || v.v8vcvm()) {
		for _, c := range vcvm.V8NS(&o.vcvmCaps) {
			put(int(c))
		}
	}
	// V.ARC's block (3.3 of the specification); in a JM where the CM
	// had it.
	if o.varc != 0 && (o.caller || v.v8varc()) {
		mod := varcFlags(o.varc, o.varcWires)
		for _, c := range varc.V8Block(mod) {
			put(int(c))
		}
	}
	v.repeat = true
}

// rxBit takes one bit of the V.21 receiver: V.92's QC frames, CM or JM
// (two identical in a row: ok, remote), and CJ.
func (v *v8Part) rxBit(bit int) {
	v.sr = v.sr>>1 | uint32(bit)<<19
	// V.92's QC1a before CM (Table 2/V.92): ten ones, 0101010101, then
	// a frame of ten bits, twice.
	if v.qcN >= 0 {
		v.qcN++
		if v.qcN == 10 {
			f := uint16(v.sr >> 10)
			v.qcN = -1
			if f&1 == 0 && f>>9 == 1 {
				// (sent twice; the first may come before the
				// receiver has the carrier)
				if !v.evQC {
					v.evQC = true
					v.qcLAPM = (f>>3)&1 != 0
				}
				v.qcFrame = f
			}
		}
	}
	// Its sync, 0101010101, after the ten ones.
	if v.sr&0xFFFC0 == 0xAABC0 && v.qcN < 0 {
		v.qcN = 0
		return
	}
	// Ten ones, then the CM or JM sync octet framed.
	if v.sr == 0xF03FF {
		if v.sync && len(v.rx) > 1 && !v.ok {
			if bytes.Equal(v.rx, v.last) {
				v.ok = true
				v.remote = append(v.remote[:0], v.rx...)
			}
			v.last = append(v.last[:0], v.rx...)
		}
		v.sync = true
		v.bits = 0
		v.rx = append(v.rx[:0], 0xE0)
		return
	}
	if !v.sync {
		return
	}
	v.bits++
	if v.bits >= 10 && v.sr&0x80400 == 0x80000 {
		c := byte(v.sr >> 11)
		v.bits = 0
		if c == 0 {
			v.zeros++
			if v.zeros >= 3 {
				v.cj = true
			}
		} else {
			v.zeros = 0
		}
		if len(v.rx) < 64 {
			v.rx = append(v.rx, c)
		}
	} else if v.bits == 9 && v.zeros == 2 && v.sr&0xFF800 == 0 {
		// CJ's third zero octet without its stop bit: the HSF modem
		// drops its carrier right after the last data bit.
		v.cj = true
	}
}

// quietRun watches the line while JM goes out (the answerer), in 10 ms
// blocks: the loudest block is the CM's, and quiet counts the blocks in
// a row 30 dB under it.
func (v *v8Part) quietRun(x float32) {
	v.blkE += x * x
	v.blkN++
	if v.blkN < v.srate/100 {
		return
	}
	if v.blkE > v.cmE {
		v.cmE = v.blkE
	}
	if v.blkE < v.cmE*1e-3 {
		v.quiet++
	} else {
		v.quiet = 0
	}
	v.blkE, v.blkN = 0, 0
}

// ansAnalyse takes one sample of the answer tone (the caller): its
// envelope, and the 15 Hz component of the envelope (ANSam).
func (v *v8Part) ansAnalyse(x float32) {
	a := 1 / (0.004 * float32(v.srate))
	z := v.ansLo.NextCplx().Scale(x)
	v.lp1.Re += a * (z.Re - v.lp1.Re)
	v.lp1.Im += a * (z.Im - v.lp1.Im)
	v.lp2.Re += a * (v.lp1.Re - v.lp2.Re)
	v.lp2.Im += a * (v.lp1.Im - v.lp2.Im)
	e := float32(math.Sqrt(float64(v.lp2.Pow())))
	if e > v.ansPeak {
		v.ansPeak = e
	}
	if e < v.ansPeak/3 {
		v.ansGone++
	} else {
		v.ansGone = 0
	}
	w := 2 * float32(math.Pi) * v8AmHz * float32(v.envN) / float32(v.srate)
	c, s := float64(float32(math.Cos(float64(w)))), float64(float32(math.Sin(float64(w))))
	v.envSum += float64(e)
	v.env15Re += float64(e) * c
	v.env15Im += float64(e) * s
	v.envCos += c
	v.envSin += s
	v.envN++
}

// ansAmDepth returns the depth of the 15 Hz modulation (0.2 for
// ANSam), from the envelope less its mean.
func (v *v8Part) ansAmDepth() float32 {
	if v.envSum <= 0 || v.envN <= 0 {
		return 0
	}
	m := v.envSum / float64(v.envN)
	re, im := v.env15Re-m*v.envCos, v.env15Im-m*v.envSin
	return float32(2 * math.Sqrt(re*re+im*im) / v.envSum)
}

// ansamSample returns the next sample of ANSam: 15 Hz, 20% amplitude
// modulation, phase reversals every 450 ms.
//
//   - count: the samples since ANSam began.
func (v *v8Part) ansamSample(count int) float32 {
	if count != 0 && count%dsp.MsToSamples(v8RevMs, v.srate) == 0 {
		v.sign = -v.sign
	}
	return v.sign * ansamAmp * (1 + 0.2*v.amOsc.Next()) * v.ansam.Next()
}

// fskSample returns the next sample of the message on V.21.
func (v *v8Part) fskSample() float32 {
	y := v.fsk.Sample(func() int {
		if v.tx.done() && v.repeat {
			v.tx.pos = 0
			if v.jmFlip {
				v.jmNeg = !v.jmNeg
			}
		}
		if v.tx.done() {
			return 1
		}
		v.tx.pos++
		return int(v.tx.b[v.tx.pos-1])
	})
	if v.jmNeg {
		return -y
	}
	return y
}

// startFsk starts the message on V.21: channel 1 for the caller,
// channel 2 for the answerer.
func (v *v8Part) startFsk() {
	if v.opts.caller {
		v.fsk.Init(v8CMLow, v8CMHigh, v34ToneAmp, v8FskBaud, v.srate)
	} else {
		v.fsk.Init(v8JMLow, v8JMHigh, v34ToneAmp, v8FskBaud, v.srate)
	}
	v.fsk.SetPhase(1)
}

// rxSample takes one received sample in V.8: the V.21 receiver, the
// answer tone analysis of the caller, and the AA tone of a V.32 caller.
//
//   - listen: the caller analyses the answer tone.
//   - jm: the answerer sends JM (it watches for the end of CM).
func (v *v8Part) rxSample(x float32, listen, jm bool) {
	if bit := v.v21.Run(x); bit >= 0 && v.v21.Carrier {
		v.rxBit(bit)
	}
	if jm {
		v.quietRun(x)
	}
	if listen {
		v.ansAnalyse(x)
	}
	if v.aa.Run(x) {
		if v.aa.Power > v8AAMinAmp*v8AAMinAmp/2 {
			v.aaBlocks++
		} else {
			v.aaBlocks = 0
		}
	}
}
