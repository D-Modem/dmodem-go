// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/varc"
)

// The modulated modes of the V.ARC pump (4.7), as dp_varc.cpp: V.ARC/DMT
// at 8000 Hz. The handshake's carrier stays for the rest of the call
// (varc.Watch): an end that has read nothing of the far end for a while
// asks it with SLOWED to send slower (each sample of the mode then
// becomes 2, 4 or 8 samples of the line), and AGAIN makes both ends
// train again (ATO1). While the carrier says something, the modulation
// waits.

const (
	varcSlowest      = 3   // the most a direction is slowed (2^3)
	varcBetweenTrain = 3.0 // the least time between two trainings, s
)

// varcPatience returns how long a receiver that has read nothing waits
// before it asks for a slower speed, s: by how slowed it already is.
// D-Modem's DMT receiver can take 10 s to read its first codewords on
// the starting table.
//
//   - speed: the speed of the receiver (0 to varcSlowest).
func varcPatience(speed byte) float64 { return 15 + 3*float64(int(1)<<speed) }

// varcWave is the state of a modulated mode.
type varcWave struct {
	watch               varc.Watch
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
	p.sendsSpeed, p.hearsSpeed = 0, 0
	p.st.Change(p.makeTx(0), p.makeRx(0), varc.LineKindWave)
	p.direct = false
	p.mode = "V.ARC/DMT"
	p.watch.Init(p.caller, float32(p.rate))
	p.logf("V.ARC/DMT")
}

// makeTx returns the transmitter of V.ARC/DMT at speed: the caller's
// known points are colour 0, the answerer's 8 (9.1).
//
//   - speed: 0, or slowed by 2^speed.
func (p *varcPump) makeTx(speed byte) varc.Sender {
	plan := varc.DMTPlanFor(float64(p.rate))
	if !p.caller {
		plan.Colour = 8
	}
	tx := varc.NewDMTTx(plan)
	if slow := 1 << speed; slow > 1 {
		return varc.NewFaster(tx, slow, 1/float64(slow))
	}
	return tx
}

// makeRx returns the receiver of V.ARC/DMT at speed (see makeTx).
func (p *varcPump) makeRx(speed byte) varc.Receiver {
	plan := varc.DMTPlanFor(float64(p.rate))
	if p.caller {
		plan.Colour = 8
	}
	rx := varc.NewDMTRx(plan)
	if slow := 1 << speed; slow > 1 {
		return varc.NewSlower(rx, slow, 1/float64(slow))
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
		if asked = min(asked, varcSlowest); asked != p.sendsSpeed {
			p.sendsSpeed = asked
			st.SendWith(p.makeTx(asked))
			p.logf("the far end cannot hear this end: SLOWED %d", asked)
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
	if float64(p.unheard) > varcPatience(p.hearsSpeed)*float64(p.rate) {
		p.unheard = 0
		next := min(p.hearsSpeed+1, varcSlowest)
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
