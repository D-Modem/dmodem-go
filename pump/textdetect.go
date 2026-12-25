// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import "github.com/D-Modem/dmodem-go/dsp"

// The detectors of V.18's automoding: they find the remote's text mode
// from its characters, its signals and its tones.

// detect runs the detectors of automoding on x. It returns the status of
// found when a remote's mode is found, else OK. While a message probe
// goes out (and just after) they decide nothing (its echo is no
// remote); a mark probe hears only its answer; our own CI, TXP and XCI
// make their channels deaf.
func (p *textPump) detect(x float32) Status {
	d := textDetect{
		probingTone: p.state == txtProbe && p.probe >= prV21,
		ownText:     p.txOn || p.deaf > 0,
		// answering: CI or XCI heard, TXP (or CM) expected next
		v18Wait: p.state == txtAns || p.state == txtTxpGap || p.state == txtTxpOut,
	}
	if p.deaf > 0 {
		p.deaf--
	}
	if r, ok := p.detectBaudot(x, &d); ok {
		return r
	}
	// DTMF: a digit (B.3/V.18).
	if p.dDtmf.Sample(x) == dsp.DtmfOn && !d.ownText && !d.probingTone && !d.v18Wait {
		r := p.found(tmDTMF, false)
		// The detector goes on in data; the digit is the start of the
		// first character (held until the CONNECT is out).
		p.ddet = p.dDtmf
		p.dtmfDigit(p.dDtmf.Key, true)
		return r
	}
	if r, ok := p.detectCh1(x, &d); ok {
		return r
	}
	if r, ok := p.detectCh2(x, &d); ok {
		return r
	}
	if r, ok := p.detectV23(x, &d); ok {
		return r
	}
	return p.detectTones(x, &d)
}

// textDetect is what one sample of detect knows of the state.
type textDetect struct {
	probingTone bool // a carrier probe goes out
	ownText     bool // our text goes out, or just went
	v18Wait     bool // answering: TXP expected
}

// mayFind tells that the detectors can decide a mode that a carrier
// probe pr (or none) belongs to.
func (d *textDetect) mayFind(p *textPump, pr int) bool {
	return !d.v18Wait && (!d.probingTone || p.probe == pr)
}

// detectBaudot finds the 5-bit mode: a good character, at the rate that
// its edges fit. It returns the status and true when it decides.
func (p *textPump) detectBaudot(x float32, d *textDetect) (Status, bool) {
	p.dBaudot.Run(x)
	dec := p.dBaudot.LastDec
	on := p.dBaudot.Carrier && !d.ownText && !p.sigOn
	v := p.uBaudot.Run(dec, on)
	v2 := -1
	if p.rateAlt != 0 {
		v2 = p.uBaudot2.Run(dec, on)
		p.rf.run(dec, on)
	}
	if d.probingTone || d.v18Wait {
		return OK, false
	}
	if v >= 0 {
		if c := baudotChar(v, &p.rxShiftAuto, p.set.ITA2); c != 0 {
			p.hold(c)
		}
		if v&0x1F != 0 && (p.rateAlt == 0 || p.rf.best() == 0) {
			return p.found(tmBaudot, false), true
		}
	}
	if v2 >= 0 {
		if c := baudotChar(v2, &p.rxShiftAuto2, p.set.ITA2); c != 0 && len(p.held2) < heldMax {
			p.held2 = append(p.held2, c)
		}
		if v2&0x1F != 0 && p.rf.best() == 1 {
			// The characters of the other rate, at its rate.
			p.set.Baud100 = p.rateAlt
			p.held = append(p.held[:0], p.held2...)
			p.rxShiftAuto = p.rxShiftAuto2
			return p.found(tmBaudot, false), true
		}
	}
	return OK, false
}

// detectCh1 runs channel 1 of V.21: EDT at 110 bit/s; at 300 bit/s the
// CI and TXP of V.18, or else (characters that are neither) a V.21 text
// telephone; or a steady V.21 mark. It returns the status and true when
// it decides.
func (p *textPump) detectCh1(x float32, d *textDetect) (Status, bool) {
	c1 := &p.ch[rxCh1]
	bit := c1.dem.Run(x)
	on := c1.dem.Carrier && !d.ownText && !(p.sigOn && p.caller)
	dec := c1.dem.LastDec
	v := p.uEDT.Run(dec, on)
	if on {
		p.ch1On++
		if dec != p.ch1Prev {
			if p.ch1Run > p.rate/1000 {
				p.ch1Runs++
				p.ch1Min = min(p.ch1Min, p.ch1Run)
			}
			p.ch1Run, p.ch1Prev = 0, dec
		} else {
			p.ch1Run++
		}
	} else {
		p.ch1On, p.ch1Run, p.ch1Runs = 0, 0, 0
		p.ch1Min = 1 << 30
		c1.reset()
		p.ch1Other, p.ch1Txp = 0, 0
		p.ch1Last = -1
	}
	fast := p.ch1Runs >= 3 && p.ch1Min < p.rate*6/1000
	if on && bit >= 0 {
		c := c1.uart.put(bit)
		c1.put(c)
		if c >= 0 {
			ci := p.ch1Last == 0 && c&0x1F == 0x01
			p.ch1Txp = txpCount(p.ch1Txp, c)
			if p.ch1Txp == 3 && !p.caller && d.v18Wait {
				// 5.2.2.2: TXP, ours after 75 ms.
				p.setState(txtTxpGap)
				return OK, true
			}
			if ci && !p.caller && !d.v18Wait && p.state != txtProbe {
				// 5.2.2: CI, our answer tone.
				p.setState(txtAns)
				return OK, true
			}
			if c == 0 || ci || p.ch1Txp > 0 {
				p.ch1Other = 0
			} else {
				p.ch1Other++
			}
			p.ch1Last = c
			if !p.caller && p.ch1Other >= 3 && d.mayFind(p, prV21) {
				return p.found(tmV21, false), true
			}
		}
	}
	markMs := 1500
	if p.probe == prV21 && p.state == txtProbe {
		markMs = 400
	}
	if !p.caller && d.mayFind(p, prV21) && dec != 0 && p.ch1Runs == 0 && p.ch1On >= p.ms(markMs) {
		return p.found(tmV21, false), true
	}
	if p.caller && !p.sigOn && dec != 0 && p.ch1Runs == 0 && p.ch1On >= p.ms(1500) {
		// 5.1.10.2: a V.21 text telephone in its answer mode.
		return p.found(tmV21, false), true
	}
	if v >= 0 && !fast && !d.probingTone && !d.v18Wait {
		if c := v & 0x7F; evenParity(c) == v&0xFF && c != 0 {
			p.hold(byte(c))
			return p.found(tmEDT, false), true
		}
	}
	return OK, false
}

// txpCount returns the characters of "TXP" heard in a row after c.
//
//   - n: the count before c.
//   - c: the character.
func txpCount(n, c int) int {
	if n < 3 && c&0x7F == int("TXP"[n]) {
		return n + 1
	}
	return b2i(c&0x7F == 'T')
}

// detectCh2 runs channel 2 of V.21: TXP (calling: the mode of V.18), or
// 1650 Hz (a V.21 text telephone answering; answering, one calling). It
// returns the status and true when it decides.
func (p *textPump) detectCh2(x float32, d *textDetect) (Status, bool) {
	c2 := &p.ch[rxCh2]
	bit := c2.dem.Run(x)
	on := c2.dem.Carrier && !d.ownText && !(p.sigOn && !p.caller)
	p.ch2On++
	if !on {
		p.ch2On = 0
		c2.reset()
		p.ch2Txp = 0
	} else if bit >= 0 {
		c := c2.uart.put(bit)
		c2.put(c)
		if c >= 0 {
			if p.ch2Txp = txpCount(p.ch2Txp, c); p.ch2Txp == 3 && p.caller {
				// 5.1.3.2
				return p.found(tmV18, true), true
			}
		}
	}
	ms := 400
	if p.caller {
		ms = 500
	}
	if p.ch2On >= p.ms(ms) && d.mayFind(p, prV21) {
		// 5.1.5 (or 5.1.3.3), 5.2.9
		return p.found(tmV21, true), true
	}
	return OK, false
}

// detectV23 runs the forward channel of V.23 (the markers of XCI) and
// the other channel receivers. It returns the status and true when it
// decides.
func (p *textPump) detectV23(x float32, d *textDetect) (Status, bool) {
	cf := &p.ch[rxV23F]
	bit := cf.dem.Run(x)
	switch {
	case !p.xciOn && cf.dem.Carrier && bit >= 0:
		c := cf.uart.put(bit)
		cf.put(c)
		if c >= 0 {
			p.xciFF++
			if c != 0xFF {
				p.xciFF = 0
			}
		}
		if p.xciFF >= 2 && !p.caller {
			p.xciFF, p.xciSeen = 0, 1
			if !d.v18Wait && p.state != txtProbe {
				// 5.2.2: XCI, our answer tone.
				p.setState(txtAns)
				return OK, true
			}
		}
	case !cf.dem.Carrier:
		cf.reset()
		p.xciFF = 0
	}
	for _, i := range [...]int{rxV23B, rxB103L, rxB103H} {
		p.ch[i].run(x, !d.ownText)
	}
	if p.xciSeen != 0 {
		if p.xciSeen++; p.xciSeen > p.ms(4000) {
			p.xciSeen = 0
		}
	}
	return OK, false
}

// detectTones runs the tones in blocks of 20 ms: 390 and 1300 Hz of
// V.23, 1270 and 2225 Hz of Bell 103, the answer tone and the calling
// tone. It returns the status of found when it decides, else OK.
func (p *textPump) detectTones(x float32, d *textDetect) Status {
	if !p.caller {
		p.bell.Run(x)
		if p.bell.Found() && !d.ownText && !d.v18Wait && d.probingTone && p.probe == prB103 {
			return p.found(tmB103, false)
		}
	}
	g := &p.g
	for i := 1; i < len(g); i++ {
		g[i].Run(x)
	}
	p.blkEnergy += x * x
	if !g[g390].Run(x) {
		return OK
	}
	// A tone has most of the power of its block (another tone leaks
	// some into its filter).
	mean := p.blkEnergy / float32(g[g390].Len)
	level := max(dsp.TonePower(100), 0.5*mean)
	silent := mean < dsp.TonePower(100)
	p.blkEnergy = 0
	pw := func(i int) float32 { return g[i].Power }
	// (1270 and 1300 Hz have a quarter of their power in the filter of
	// the other)
	b390 := pw(g390) > level && pw(g390) > 4*(pw(g300)+pw(g500))
	b1300 := pw(g1300) > level && pw(g1300) > 4*(pw(g1100)+pw(g1500)+pw(g2100)) && pw(g1300) > 2*pw(g1270)
	b2225 := pw(g2225) > level && pw(g2225) > 4*(pw(g2050)+pw(g2100))
	b1270 := pw(g1270) > level && pw(g1270) > 4*(pw(g1070)+pw(g1500)) && pw(g1270) > 2*pw(g1300)
	b2100 := pw(g2100) > level && pw(g2100) > 4*(pw(g2225)+pw(g1650)+pw(g1300)+pw(g1500))
	b980 := pw(g980) > level && pw(g980) > 4*(pw(g1180)+pw(g1300)+pw(g2100))
	count := func(n *int, on bool) {
		*n++
		if !on || d.ownText {
			*n = 0
		}
	}
	count(&p.v23bBlocks, b390)
	count(&p.v23fBlocks, b1300 && !p.xciOn)
	count(&p.b2225Blocks, b2225)
	count(&p.b1270Blocks, b1270)
	count(&p.ansBlocks, b2100)
	p.ansGone++
	if p.ansBlocks != 0 {
		p.ansGone = 0
	}
	blocks := func(ms int) int { return ms / 20 }
	if !p.caller && p.state == txtListen && !d.ownText {
		p.callingTone((b1300 && p.xciSeen == 0) || b980, silent)
	}
	b2225Min := blocks(1000)
	if p.caller {
		b2225Min = blocks(500)
	}
	switch {
	case !p.caller && p.v23bBlocks >= blocks(300) && d.mayFind(p, prV23):
		return p.found(tmV23, false)
	case p.caller && p.xciOn && p.v23bBlocks >= blocks(3000):
		// 5.1.7: a V.23 terminal calls us back.
		return p.found(tmV23, false)
	case p.v23fBlocks >= blocks(1700) && p.xciSeen == 0 && d.mayFind(p, prV23):
		// 5.1.6, 5.2.11
		return p.found(tmV23, true)
	case p.b2225Blocks >= b2225Min && d.mayFind(p, prB103):
		// 5.1.4, 5.2.8
		return p.found(tmB103, true)
	}
	b1270n := p.bell.blocks
	if p.caller {
		b1270n = p.b1270Blocks
	}
	if b1270n >= blocks(700) && d.mayFind(p, prB103) {
		// 5.1.11, 5.2.7
		return p.found(tmB103, false)
	}
	if p.caller && p.state == txtListen && p.ansBlocks >= blocks(txtAnsMs) {
		// 5.1.3: an answer tone, our TXP after it.
		p.sigOn, p.xciOn = false, false
		p.setState(txtAnsGap)
	}
	return OK
}

// callingTone follows a V.25 calling tone at the answerer (1300 or 980
// Hz, 470 to 730 ms) and the silence after it (5.2.4.2, 5.2.10/V.18):
// 1 s of silence after it starts the probes at once.
//
//   - tone: the block holds the calling tone.
//   - silent: the block is silent.
func (p *textPump) callingTone(tone, silent bool) {
	if tone {
		p.ctBlocks++
		p.ctQuiet = -1
		return
	}
	if p.ctBlocks != 0 {
		p.ctQuiet = -1
		if p.ctBlocks >= 24 && p.ctBlocks <= 36 {
			p.ctQuiet = 0
		}
	}
	p.ctBlocks = 0
	if p.ctQuiet >= 0 {
		p.ctQuiet++
		if !silent {
			p.ctQuiet = -1
		}
	}
	if p.ctQuiet >= 50 {
		p.ctQuiet = -1
		p.probeNow = p.set.Probe
	}
}
