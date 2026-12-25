// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/varc"
)

// The modulated modes of the V.ARC pump (4.7), as dp_varc.cpp: V.ARC/DMT
// at 8000 Hz, and V.ARC/QAM and V.ARC/PCM as waveforms (11): built for
// 48000 Hz and run at 8000 Hz, PCM twice as fast, QAM with the far
// end's fit (11.8). The handshake's carrier stays for the rest of the
// call (varc.Watch): an end that has read nothing of the far end for a
// while asks it with SLOWED to send slower (each sample of the mode
// then becomes 2, 4 or 8 samples of the line, or QAM goes to the next
// fit), and AGAIN makes both ends train again (ATO1). While the carrier
// says something, the modulation waits.

const (
	varcSlowest      = 3   // the most a direction is slowed (2^3); PCM one more
	varcFitSpeed     = 16  // the first speed of a fit: varc.Fits[speed-varcFitSpeed]
	varcBetweenTrain = 3.0 // the least time between two trainings, s
)

// The modulated modes.
const (
	waveDMT = iota
	waveQAM
	wavePCM
)

// varcFitOf returns the fit of a speed, nil if it is not one.
//
//   - speed: the speed of a direction.
func varcFitOf(speed byte) *varc.Fit {
	if speed < varcFitSpeed || speed-varcFitSpeed >= byte(len(varc.Fits)) {
		return nil
	}
	return &varc.Fits[speed-varcFitSpeed]
}

// varcPatience returns how long a receiver that has read nothing waits
// before it asks for a slower speed, s: by how slowed it already is.
// D-Modem's DMT receiver can take 10 s to read its first codewords on
// the starting table.
//
//   - speed: the speed of the receiver.
func varcPatience(speed byte) float64 {
	if speed >= varcFitSpeed {
		return 15 + 3
	}
	return 15 + 3*float64(int(1)<<speed)
}

// varcWave is the state of a modulated mode.
type varcWave struct {
	watch               varc.Watch
	wave                int  // waveDMT, waveQAM or wavePCM
	fit, ownFit         byte // the fits that this end sends and hears with (4.5, rule 7)
	askCode, askBits    byte // the code (percent) and the bits a symbol asked for (+VARC)
	sendsSpeed          byte
	hearsSpeed          byte
	heardOnce           bool
	unheard, readBefore uint64
	againWanted         string // AGAIN to say, and why
	againSaying         string // AGAIN said, and why
	againHeard          bool
	again               int
	againAt             uint64
}

// toDMT goes on as V.ARC/DMT at 8000 Hz from now, on the same link.
func (p *varcPump) toDMT() {
	p.wave = waveDMT
	p.sendsSpeed, p.hearsSpeed = 0, 0
	p.toModulated("V.ARC/DMT")
	p.logf("V.ARC/DMT")
}

// toWave goes on as V.ARC/QAM or V.ARC/PCM as a waveform from now, on
// the same link (11). Each direction of QAM starts with its fit.
//
//   - pcm: V.ARC/PCM; else V.ARC/QAM.
func (p *varcPump) toWave(pcm bool) {
	p.wave, p.sendsSpeed, p.hearsSpeed = wavePCM, 0, 0
	name := "V.ARC/PCM"
	if !pcm {
		p.wave, name = waveQAM, "V.ARC/QAM"
		// this end hears with the fit that it measured (4.2)
		if p.ownFit >= 1 && p.ownFit <= 3 {
			p.hearsSpeed = varcFitSpeed + p.ownFit - 1
		}
		if p.fit >= 1 && p.fit <= 3 {
			p.sendsSpeed = varcFitSpeed + p.fit - 1
		}
	}
	p.toModulated(name)
	fitted := ""
	if varcFitOf(p.sendsSpeed) != nil {
		fitted = ", fitted"
	}
	p.logf("%s at %.0f baud%s", name, p.speedBaud(p.sendsSpeed), fitted)
	p.askedBauds()
}

// toModulated starts the modulated mode of p.wave at the speeds of each
// direction.
//
//   - name: the name of the mode, for the log.
func (p *varcPump) toModulated(name string) {
	p.st.Change(p.makeTx(p.sendsSpeed), p.makeRx(p.hearsSpeed), varc.LineKindWave)
	p.direct, p.locked = false, false
	p.mode = name
	p.watch.Init(p.caller, float32(p.rate))
}

// speedBaud returns the baud of a single-carrier direction at speed; 0
// for DMT.
//
//   - speed: the speed of the direction.
func (p *varcPump) speedBaud(speed byte) float64 {
	fs := float64(p.rate)
	f := varcFitOf(speed)
	if f != nil && p.wave == waveQAM {
		return f.Baud * fs
	}
	slow := float64(int(1) << speed)
	if f != nil {
		slow = 1
	}
	switch p.wave {
	case waveQAM:
		return fs / 3 / slow
	case wavePCM:
		return 2 * fs / 3 / slow
	}
	return 0
}

// slowest returns the most that a direction of the mode is slowed.
func (p *varcPump) slowest() byte {
	if p.wave == wavePCM {
		return varcSlowest + 1
	}
	return varcSlowest
}

// speedFor returns the speed whose baud is nearest to baud, by their
// ratio; -1 for none (baud 0, or DMT).
//
//   - baud: the baud asked for.
func (p *varcPump) speedFor(baud float64) int {
	if baud <= 0 || p.speedBaud(0) <= 0 {
		return -1
	}
	var all []byte
	for s := byte(0); s <= p.slowest(); s++ {
		all = append(all, s)
	}
	if p.wave == waveQAM {
		for s := byte(varcFitSpeed); varcFitOf(s) != nil; s++ {
			all = append(all, s)
		}
	}
	best, miss := -1, 0.0
	for _, s := range all {
		if m := math.Abs(math.Log(p.speedBaud(s) / baud)); best < 0 || m < miss {
			best, miss = int(s), m
		}
	}
	return best
}

// askedBauds uses the bauds that +VARC asked for at each end (4.4):
// where each direction starts, and stays.
func (p *varcPump) askedBauds() {
	far := p.hello.Far()
	if s := p.speedFor(float64(far.Baud)); s >= 0 && byte(s) != p.sendsSpeed {
		p.sendsSpeed = byte(s)
		p.st.SendWith(p.makeTx(p.sendsSpeed))
	}
	if s := p.speedFor(float64(p.own.Baud)); s >= 0 && byte(s) != p.hearsSpeed {
		p.hearsSpeed = byte(s)
		p.st.ListenWith(p.makeRx(p.hearsSpeed))
	}
	if far.Baud != 0 || p.own.Baud != 0 {
		p.logf("bauds asked for: %.0f out, %.0f in", p.speedBaud(p.sendsSpeed), p.speedBaud(p.hearsSpeed))
	}
}

// colours returns the colours of the known symbols that this end sends
// and hears: the caller's are colour 0, the answerer's 8 (9.1).
func (p *varcPump) colours() (send, hear byte) {
	if p.caller {
		return 0, 8
	}
	return 8, 0
}

// waveShape returns the shape of a single-carrier direction at speed on
// the line, and how it goes on the line: own, the rate of a fit (0 for
// none); twice, each sample of the mode is two of the line (PCM); by,
// each sample of the mode (after twice) is so many of the line.
//
//   - speed: 0, slowed by 2^speed, or a fit.
//   - colour: the colour of its known symbols.
func (p *varcPump) waveShape(speed, colour byte) (sh varc.SCShape, own float64, twice bool, by int) {
	fs := float64(p.rate)
	slow := 1 << speed
	if f := varcFitOf(speed); f != nil {
		slow = 1
		if p.wave == waveQAM {
			own = 3 * f.Baud * fs
			sh = varc.SCShapeFitted(varc.SCBaud*f.Carrier/f.Baud, f.Rolloff)
			sh.Pace, sh.Colour = own/varc.SCBuilt, colour
			return sh, own, false, 1
		}
	}
	if p.wave == waveQAM {
		sh = varc.SCShapeQAM()
		sh.Pace = fs / varc.SCBuilt / float64(slow)
		by = slow
	} else {
		sh = varc.SCShapePCM()
		sh.Pace = 2 * fs / varc.SCBuilt / float64(slow)
		twice, by = slow == 1, max(1, slow/2)
	}
	sh.Colour = colour
	return sh, 0, twice, by
}

// makeTx returns the transmitter of the mode at speed.
//
//   - speed: 0, slowed by 2^speed, or a fit.
func (p *varcPump) makeTx(speed byte) varc.Sender {
	colour, _ := p.colours()
	if p.wave == waveDMT {
		plan := varc.DMTPlanFor(float64(p.rate))
		plan.Colour = colour
		if slow := 1 << speed; slow > 1 {
			return varc.NewFaster(varc.NewDMTTx(plan), slow, 1/float64(slow))
		}
		return varc.NewDMTTx(plan)
	}
	sh, own, twice, by := p.waveShape(speed, colour)
	var tx varc.Sender = varc.NewSCTx(sh)
	switch {
	case own > 0:
		return varc.NewFitted(tx, own, float64(p.rate))
	case twice:
		return varc.NewTwice(tx)
	case by > 1:
		return varc.NewFaster(tx, by, 1)
	}
	return tx
}

// makeRx returns the receiver of the mode at speed (see makeTx).
func (p *varcPump) makeRx(speed byte) varc.Receiver {
	_, colour := p.colours()
	if p.wave == waveDMT {
		plan := varc.DMTPlanFor(float64(p.rate))
		plan.Colour = colour
		if slow := 1 << speed; slow > 1 {
			return varc.NewSlower(varc.NewDMTRx(plan), slow, 1/float64(slow))
		}
		return varc.NewDMTRx(plan)
	}
	sh, own, twice, by := p.waveShape(speed, colour)
	sc := varc.NewSCRx(sh)
	sc.Ask(p.askCode, p.askBits)
	var rx varc.Receiver = sc
	switch {
	case own > 0:
		return varc.NewUnfitted(rx, own, float64(p.rate))
	case twice:
		return varc.NewHalf(rx)
	case by > 1:
		return varc.NewSlower(rx, by, 1)
	}
	return rx
}

// waveSample takes one sample of the line in a modulated mode and
// returns the one to send: the handshake's carrier while it says
// something, else the mode's.
//
//   - st: the station.
//   - in: the line's sample.
func (p *varcPump) waveSample(st *varc.Station, in int16) int16 {
	x := float64(in) / 32768
	p.hearWatch(st, x)
	var y float64
	if p.watch.Saying() {
		y = float64(p.watch.Say())
		st.Listen(x)
	} else {
		y = st.Step(x)
	}
	return dsp.Clip16(float32(y * 32767))
}

// askAgain asks for a training, unless one is asked for already.
//
//   - why: the reason, for the log.
func (p *varcPump) askAgain(why string) {
	if p.againWanted == "" && p.againSaying == "" {
		p.againWanted = why
	}
}

// startAgain trains the line again on the same link: a new transmitter
// and receiver at the speeds of each direction; the stream stays.
//
//   - why: the reason, for the log.
func (p *varcPump) startAgain(why string) {
	p.st.Change(p.makeTx(p.sendsSpeed), p.makeRx(p.hearsSpeed), varc.LineKindWave)
	p.watch.Init(p.caller, float32(p.rate))
	p.again++
	p.againAt = p.st.Now()
	p.logf("%s trains again (%s)", p.mode, why)
}

// hearWatch takes one sample of the handshake's carrier: SLOWED and
// AGAIN heard and obeyed; a slower speed asked for when nothing of the
// far end was read; a training asked for.
//
//   - st: the station.
//   - x: the line's sample.
func (p *varcPump) hearWatch(st *varc.Station, x float64) {
	said, asked := p.watch.Hear(float32(x))
	switch said {
	case varc.SaidAgain:
		p.againHeard = true
	case varc.SaidSlowed:
		if p.wave != waveQAM || varcFitOf(asked) == nil {
			asked = min(asked, p.slowest())
		}
		if asked != p.sendsSpeed {
			p.sendsSpeed = asked
			st.SendWith(p.makeTx(asked))
			p.logf("the far end cannot hear this end: SLOWED %d, %.0f baud", asked, p.speedBaud(asked))
		}
	}
	// heard means read: four codewords since the receiver began
	read := st.Words - st.Failed
	if read >= p.readBefore+4 {
		p.heardOnce = true
		p.unheard = 0
	} else if !p.heardOnce {
		p.unheard++
	}
	// (a baud asked for with +VARC stays)
	if float64(p.unheard) > varcPatience(p.hearsSpeed)*float64(p.rate) && p.own.Baud == 0 {
		p.unheard = 0
		// the next fit, then no fit; or slower
		next := min(p.hearsSpeed+1, p.slowest())
		if varcFitOf(p.hearsSpeed) != nil {
			next = 0
			if varcFitOf(p.hearsSpeed+1) != nil {
				next = p.hearsSpeed + 1
			}
		}
		if next != p.hearsSpeed {
			p.hearsSpeed = next
			p.readBefore = read
			st.ListenWith(p.makeRx(next))
			p.logf("nothing read of the far end: SLOWED %d asked for", next)
		}
		p.watch.Tell(next)
	}
	// AGAIN: the far end trains again, and this end does too
	soon := p.again > 0 && float64(st.Now()-p.againAt) < varcBetweenTrain*float64(p.rate)
	switch {
	case p.againHeard:
		p.againHeard = false
		if !soon {
			p.againWanted, p.againSaying = "", ""
			p.startAgain("the far end asked")
		}
	case p.againSaying != "":
		if !p.watch.Saying() {
			why := p.againSaying
			p.againSaying = ""
			p.startAgain(why)
		}
	case p.againWanted != "" && !soon && !p.watch.Saying():
		p.watch.TellAgain()
		p.logf("AGAIN said (%s)", p.againWanted)
		p.againSaying, p.againWanted = p.againWanted, ""
	}
}
