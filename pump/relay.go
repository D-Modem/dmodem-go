// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

// The pump of a relayed call: V.150.1's modem relay, where the gateway
// of the far end ends the modulation and the host carries the octets of
// the call over IP itself (for example SPRT on a SIP line). A port of
// dsp/dp_relay.cpp. The pump moves the octets between the host
// (Config.Relay) and the link as start-stop characters (8N1), and sends
// silence.
//
// It waits for the relay to come up, gives Connect at the rates of the
// relay, then moves in each block as many characters each way as those
// rates permit in the time of the block. The characters of the DTE wait
// while the host has no room (the flow control of the far end's
// window). No relay within S7, or the end of the relay, is Error.

// RelayLine is the host's relay of a relayed call (Config.Relay).
type RelayLine interface {
	// State returns the state of the relay: 0 not up yet, 1 up (with
	// its rates each way in bit/s), -1 over.
	State() (st, tx, rx int)
	// Read reads the far end's octets into b and returns how many.
	Read(b []byte) int
	// Write gives octets to the far end and returns how many it took
	// (0: no room now).
	Write(b []byte) int
}

// The states and the limits of the relay pump.
const (
	relayWait = iota
	relayData

	relayCharBits = 10 // start, 8 data, stop
	relaySlack    = 64 // characters a block may carry over its rate
)

// relayPump is the pump of a relayed call.
type relayPump struct {
	Base
	line     RelayLine
	txCredit int64 // bits x rate
	rxCredit int64
	held     []byte // the DTE's, for which the host had no room
	over     bool
	buf      [relaySlack]byte
	tx, rx   int // the rates of the relay
}

// init registers the relay pump.
func init() { Register(newRelay, Relay) }

// newRelay makes the pump. It needs Config.Relay.
func newRelay(cfg *Config) (Pump, error) {
	if cfg.Relay == nil {
		return nil, ErrUnknownID
	}
	p := &relayPump{line: cfg.Relay}
	p.setup(cfg, "RELAY")
	p.state = relayWait
	p.logf("start, caller %v", p.caller)
	return p, nil
}

// Process sends a block of silence (the samples of the line are not
// the call's) and moves the characters of the block.
func (p *relayPump) Process(in, out []int16) Status {
	clear(out)
	p.total += len(in)
	p.count += len(in)
	st, tx, rx := p.line.State()
	if st < 0 {
		if !p.over {
			p.logf("over")
		}
		p.over = true
		return Error
	}
	if p.state == relayWait {
		switch {
		case st > 0:
			p.tx, p.rx = max(tx, 0), max(rx, 0)
			p.setState(relayData)
			return p.connectAt(p.tx, p.rx)
		case p.total >= p.timeout:
			p.logf("not up within S7")
			return Error
		}
		return OK
	}
	// (the modem had our Connect a block ago: the link is there)
	p.move(len(in))
	return OK
}

// move moves a block of n samples' worth of characters each way.
func (p *relayPump) move(n int) {
	unit := int64(relayCharBits * p.rate)
	limit := unit * relaySlack
	// the DTE's: what is held first, then new characters
	p.txCredit = min(p.txCredit+int64(p.tx*n), limit)
	for p.txCredit >= unit {
		if len(p.held) == 0 {
			c := p.dteChar()
			if c < 0 {
				// (an idle line saves no time up)
				p.txCredit = min(p.txCredit, unit)
				break
			}
			p.held = append(p.held, byte(c))
		}
		took := p.line.Write(p.held)
		if took <= 0 {
			break
		}
		p.held = p.held[:copy(p.held, p.held[took:])]
		p.txCredit -= unit * int64(took)
	}
	// the far end's
	p.rxCredit = min(p.rxCredit+int64(p.rx*n), limit)
	if k := int(p.rxCredit / unit); k > 0 {
		got := p.line.Read(p.buf[:min(k, relaySlack)])
		if got <= 0 {
			p.rxCredit = min(p.rxCredit, unit)
			return
		}
		p.toLink(string(p.buf[:got]))
		p.rxCredit -= unit * int64(got)
	}
}
