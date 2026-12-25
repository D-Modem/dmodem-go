// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"errors"
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/pump"
)

// errRate is the error of a leased line pump below 7200 samples a
// second.
var errRate = errors.New("fax: the leased line needs 7200 samples a second or more")

// The pumps of the 4-wire leased line, a port of dsp/dp_4wire.cpp: V.29
// (9600, 7200 and 4800 bit/s), V.33 (14400 and 12000 bit/s), V.27ter
// (4800 and 2400 bit/s), V.26 and Bell 201 (2400 bit/s, not scrambled)
// and Bell 208 (the 4800 bit/s signal of V.27ter). Each is duplex with
// a continuous carrier.
//
// On a 4-wire circuit each direction has its own pair: the two modems
// send in the same band at the same time, and there is no echo. The
// modulations are those of fax. The transmitter sends its
// synchronizing signal (the training) and then the data for the whole
// call. The receiver finds the far end's synchronizing signal, trains
// on it and takes the data.
//
// The transmitter's rate is the highest rate of +MS in the family.
// V.29 and V.27ter have no rate signal: the receiver tries each rate of
// the family at the same time and keeps the one that fits the training
// best. V.33 sends its rate in segment 3 (8.3/V.33). A modem that sends
// faster than the far end comes down to the far end's rate.
//
// Synchronizing (10/V.29, 9/V.33): each modem starts with its own
// synchronizing signal. One that has not had the far end's 1.2 s after
// its own ended sends another. In data a receiver that loses its
// equalization (its error too large for 0.3 s) sends a synchronizing
// signal and expects one back. One that finds the far end's (its
// alternations or unmodulated carrier in the data, or the carrier gone)
// when it did not send one sends one back. A receiver that loses its
// equalization twice in 20 s at its own rate sends the next rate down
// (not below the lowest rate of +MS).

// The leased line's values.
const (
	// V.33's rate signals (Table 4A/V.33).
	v33Rate14400 = 0x8B80
	v33Rate12000 = 0x8980
	// fwResyncMs: a synchronizing signal again this long after ours
	// when the far end's has not come.
	fwResyncMs = 1200
	// fwSyncRun: the symbols in a row of alternations or unmodulated
	// carrier that show the far end's synchronizing signal in the data.
	fwSyncRun = 32
	// V.29's circuit 109 on a leased line (5.2/V.29): ON above -26
	// dBm, OFF below -31 dBm, OFF in 30 +- 9 ms.
	v29OnAmp  = 996
	v29OffAmp = 706
	v29OffMs  = 20
	// V.33's (5.2/V.33): ON above -26 dBm, OFF below -33 dBm, OFF in
	// 40 +- 10 ms.
	v33OnAmp  = 996
	v33OffAmp = 560
	v33OffMs  = 30
)

// The states of a leased line pump.
const (
	fwStart = iota // the first synchronizing signals
	fwData         // CONNECT reported
)

// fourWirePump is a pump of the 4-wire leased line.
type fourWirePump struct {
	pumpCore
	id       pump.ID
	rxMods   []Mod // the family's rates, the fastest first
	txMod    Mod
	tx       Tx
	rx       [3]Rx
	active   int // the receiver chosen, -1 for none yet
	decideAt int // when to choose (total), 0: no receiver has trained
	badSyms  int // data samples in a row with too large an error
	syncEnd  int // when ours ended (total), -1 while it goes out
	// initiated: we sent ours unasked, and the far end's answer has not
	// come.
	initiated bool
	// searching: the receivers look for the far end's signal since
	// searchSince (total).
	searching   bool
	searchSince int
	respond     bool // the far end's found: ours back once it is through
	minRate     int  // the lowest rate of +MS: no fallback below it
	drops       int  // losses of equalization at our own rate ...
	dropAt      int  // ... the first of them (total)
	connected   bool
	syncsSent   int
	mseLimit    float32 // the loss of equalization of the active rate
	reportAt    int     // the next statistics (total)
	txRate      int
	rxRate      int
	snr         float32
}

// init registers the leased line pumps.
func init() {
	pump.Register(newFourWire, pump.V29, pump.V33, pump.V27ter, pump.V26, pump.Bell201, pump.Bell208)
}

// newFourWire makes the leased line pump of cfg.ID: the transmitter at
// the highest rate of +MS in the family, the family's receivers. The
// caller and the answerer are the same.
func newFourWire(cfg *pump.Config) (pump.Pump, error) {
	p := &fourWirePump{id: cfg.ID}
	maxRate := cfg.MaxRate
	if maxRate <= 0 {
		maxRate = 33600
	}
	p.minRate = cfg.MinRate
	var name string
	switch cfg.ID {
	case pump.V29:
		name = "V29"
		p.rxMods = []Mod{ModV29_9600, ModV29_7200, ModV29_4800}
		p.txMod = pickMod(maxRate, p.rxMods)
	case pump.V33:
		name = "V33"
		p.rxMods = []Mod{ModV17_14400, ModV17_12000}
		p.txMod = pickMod(maxRate, p.rxMods)
	case pump.V27ter:
		name = "V27ter"
		p.rxMods = []Mod{ModV27_4800, ModV27_2400}
		p.txMod = pickMod(maxRate, p.rxMods)
	case pump.Bell208:
		// 8 phases at 1600 baud, scrambled: the 4800 bit/s signal of
		// V.27ter, at that rate alone.
		name = "Bell208"
		p.rxMods = []Mod{ModV27_4800}
		p.txMod = ModV27_4800
	case pump.V26, pump.Bell201:
		// 2400 bit/s alone, the data not scrambled.
		name, p.txMod = "V26", ModV26A
		if cfg.ID == pump.Bell201 {
			name, p.txMod = "Bell201", ModV26B
		}
		p.rxMods = []Mod{p.txMod}
	}
	p.setup(cfg, name)
	if p.cfg.Rate < 7200 {
		return nil, errRate
	}
	p.rxReset()
	p.state = fwStart
	p.sendSync(true)
	p.logf("create, %d bit/s", p.txMod.Bps())
	return p, nil
}

// pickMod returns the fastest of mods (the fastest first) that is not
// faster than maxRate, else the slowest.
func pickMod(maxRate int, mods []Mod) Mod {
	for _, m := range mods {
		if m.Bps() <= maxRate {
			return m
		}
	}
	return mods[len(mods)-1]
}

// Rates returns the rates of the connection.
func (p *fourWirePump) Rates() (tx, rx int) { return p.txRate, p.rxRate }

// SNR returns the receiver's signal to noise ratio in dB.
func (p *fourWirePump) SNR() float32 { return p.snr }

// limitOf returns the data error (of the constellation's power) past
// which the receiver lost its equalization: where the simulated line
// of the C++ tests begins to give bit errors with white noise alone.
func limitOf(m Mod) float32 {
	switch m {
	case ModV17_14400:
		return 0.0045
	case ModV17_12000:
		return 0.010
	case ModV29_9600:
		return 0.008
	case ModV29_7200:
		return 0.03
	case ModV29_4800:
		return 0.06
	case ModV27_4800:
		return 0.024
	}
	return 0.018 // V.26, V.27ter 2400
}

// slower takes our transmitter down to the rate of to (of the family,
// below ours, not below the lowest rate of +MS). It tells whether it
// did.
func (p *fourWirePump) slower(to Mod) bool {
	if to.Bps() >= p.txMod.Bps() || to.Bps() < p.minRate {
		return false
	}
	p.logf("down to %d bit/s", to.Bps())
	p.txMod = to
	p.drops = 0
	return true
}

// txBit returns the next bit to send: the link's once connected, else a
// one.
func (p *fourWirePump) txBit() int {
	if !p.connected {
		return 1
	}
	return p.getBit()
}

// sendSync starts our synchronizing signal (the training, then the
// data path).
//
//   - ours: we send it unasked (the far end's is the answer), else it
//     answers the far end's.
func (p *fourWirePump) sendSync(ours bool) {
	p.tx.Init(p.txMod, false, p.cfg.Rate, p.txBit)
	if p.id == pump.V33 {
		p.tx.Bridge = v33Rate12000
		if p.txMod == ModV17_14400 {
			p.tx.Bridge = v33Rate14400
		}
	}
	p.syncEnd = -1
	p.initiated = ours
	p.syncsSent++
	who := "the answer"
	if ours {
		who = "ours"
	}
	p.logf("synchronizing signal %d at %d bit/s (%s) at %d ms", p.syncsSent, p.txMod.Bps(), who,
		int64(p.total)*1000/int64(p.cfg.Rate))
}

// rxReset sets the receivers back to the search for the far end's
// synchronizing signal.
func (p *fourWirePump) rxReset() {
	for k, m := range p.rxMods {
		r := &p.rx[k]
		r.Init(m, false, p.cfg.Rate, func(bit int) { p.rxBit(k, bit) }, nil)
		switch p.id {
		case pump.V29:
			r.SetDetector(v29OnAmp, v29OffAmp, v29OffMs)
		case pump.V33:
			r.SetDetector(v33OnAmp, v33OffAmp, v33OffMs)
			w := uint16(v33Rate12000)
			if m == ModV17_14400 {
				w = v33Rate14400
			}
			r.SetBridge(w, true)
		}
	}
	p.active = -1
	p.decideAt = 0
	p.badSyms = 0
	p.searching = true
	p.searchSince = p.total
}

// rxBit takes a data bit from receiver k: to the link from the chosen
// one once connected.
func (p *fourWirePump) rxBit(k, bit int) {
	if k == p.active && p.connected {
		p.putBit(bit)
	}
}

// choose takes the receiver that fits the far end's training best, of
// those through it: the least error over V.33's rate signal, else over
// the training. It tells whether the far end's signal came unasked
// (not an answer to ours).
func (p *fourWirePump) choose() bool {
	unasked := !p.initiated
	var best float32
	pick := -1
	for k := range p.rxMods {
		r := &p.rx[k]
		if !r.InData() {
			continue
		}
		e := r.TrainErr()
		if p.id == pump.V33 {
			e = r.BridgeErr()
		}
		p.logf("receiver at %d: training error %.4f", p.rxMods[k].Bps(), e)
		if pick < 0 || e < best {
			best, pick = e, k
		}
	}
	p.active = pick
	p.decideAt = 0
	p.badSyms = 0
	p.searching = false
	p.mseLimit = limitOf(p.rxMods[pick])
	p.initiated = false
	p.logf("the far end's at %d bit/s (unasked %v)", p.rxMods[pick].Bps(), unasked)
	return unasked
}

// activeRx returns the chosen receiver, nil for none yet.
func (p *fourWirePump) activeRx() *Rx {
	if p.active < 0 {
		return nil
	}
	return &p.rx[p.active]
}

// Process takes the received samples and writes the samples to send.
// It returns Connect in the block in which both directions are up, and
// Error at the time limit of the start-up (S7) or a loss of the carrier
// in data (S10).
func (p *fourWirePump) Process(in, out []int16) pump.Status {
	ret := pump.OK
	for i, s := range in {
		y, r := p.sample(float32(s))
		out[i] = dsp.Clip16(y)
		if r != pump.OK {
			ret = r
		}
		if p.overLimit(p.state == fwData) {
			return pump.Error
		}
		p.tick()
	}
	return ret
}

// sample takes one received sample and returns the sample to send: the
// transmitter, the receivers, then the synchronizing. It returns
// Connect once both directions are up.
func (p *fourWirePump) sample(x float32) (float32, pump.Status) {
	ret := pump.OK
	y := p.tx.Sample()
	if p.syncEnd < 0 && p.tx.InData() {
		p.syncEnd = p.total
		p.logf("our synchronizing signal sent at %d ms", int64(p.total)*1000/int64(p.cfg.Rate))
	}

	// The receivers: all of them while they search, the chosen one
	// after.
	carrier := false
	for k := range p.rxMods {
		if p.active >= 0 && k != p.active {
			continue
		}
		r := &p.rx[k]
		r.Sample(x)
		carrier = carrier || r.Carrier
		if p.active < 0 && p.decideAt == 0 && r.InData() {
			// The others through the same training a little after
			// (10 ms).
			p.decideAt = p.total + p.cfg.Rate/100
		}
	}
	p.carrierTick(carrier)
	if p.active < 0 && p.decideAt != 0 && p.total >= p.decideAt {
		unasked := p.choose()
		if p.slower(p.rxMods[p.active]) {
			// The far end sends less than we do (V.33: asks for
			// less, 9/V.33).
			p.respond = false
			p.sendSync(true)
		} else if unasked && p.syncEnd >= 0 {
			// The far end's signal, unasked: one of ours back.
			p.respond = true
		}
		if p.connected {
			p.txRate, p.rxRate = p.txMod.Bps(), p.rxMods[p.active].Bps()
		}
	}
	if p.respond && p.syncEnd >= 0 {
		p.respond = false
		p.sendSync(false)
	}

	// The far end's synchronizing signal in our data, or its carrier
	// gone: the receivers search again. (The data of V.26 is not
	// scrambled: its marks are alternations, its zeros an unmodulated
	// carrier.)
	if r := p.activeRx(); r != nil && r.InData() {
		plain := p.id == pump.V26 || p.id == pump.Bell201
		if !r.Carrier || !plain && (r.AltRun() >= fwSyncRun || r.ConstRun() >= fwSyncRun) {
			p.logf("the far end synchronizes (carrier %v) at %d ms", r.Carrier, int64(p.total)*1000/int64(p.cfg.Rate))
			p.rxReset()
		}
	}

	// Our receiver lost its equalization: our signal, and the far
	// end's expected back.
	if r := p.activeRx(); r != nil && r.InData() && r.Trained {
		if r.MSE() > p.mseLimit {
			p.badSyms++
		} else {
			p.badSyms = 0
		}
		if p.badSyms > p.cfg.Rate*3/10 && p.syncEnd >= 0 {
			p.logf("equalization lost (mse %.4f) at %d ms", r.MSE(), int64(p.total)*1000/int64(p.cfg.Rate))
			if p.rxMods[p.active] == p.txMod {
				// Twice in 20 s at our own rate: the next one down.
				if p.drops == 0 || p.total-p.dropAt > 20*p.cfg.Rate {
					p.drops = 1
					p.dropAt = p.total
				} else if p.drops++; p.drops >= 2 && p.active+1 < len(p.rxMods) {
					p.slower(p.rxMods[p.active+1])
				}
			}
			p.rxReset()
			p.sendSync(true)
		}
	}

	// Ours again when the far end's has not come 1.2 s after it, or
	// 1.2 s into a search that began without ours.
	if p.syncEnd >= 0 && p.searching && p.decideAt == 0 &&
		p.total-max(p.syncEnd, p.searchSince) >= p.ms(fwResyncMs) {
		training := false
		for k := range p.rxMods {
			training = training || p.rx[k].Training()
		}
		if !training {
			p.sendSync(true)
		}
	}

	// Both directions up: CONNECT, once (a synchronizing signal later
	// keeps the call).
	r := p.activeRx()
	if !p.connected && r != nil && r.Trained && p.syncEnd >= 0 {
		p.connected = true
		p.setState(fwData)
		p.reportAt = p.total + p.cfg.Rate
		p.txRate, p.rxRate = p.txMod.Bps(), p.rxMods[p.active].Bps()
		p.logf("connect %d/%d", p.txRate, p.rxRate)
		ret = pump.Connect
	}
	if p.connected && r != nil && p.total >= p.reportAt {
		p.reportAt = p.total + p.cfg.Rate
		if r.Trained && r.Carrier {
			p.snr = -10 * float32(math.Log10(float64(r.MSE()+1e-6)))
		}
	}
	return y, ret
}
