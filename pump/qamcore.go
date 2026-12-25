// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import "github.com/D-Modem/dmodem-go/dsp"

// qamRxUser is the pump of a qamRxCore: it takes the symbols and the
// changes of the carrier.
type qamRxUser interface {
	// rxSymbol takes one received symbol (rx.Z).
	rxSymbol()
	// carrierCame and carrierWent take the changes of the carrier
	// detector to ON and to OFF.
	carrierCame()
	carrierWent()
}

// qamRxCore is the part of a QAM receiver that the V.26 ter, V.26 bis
// and V.61 pumps share: the receiver, its carrier detector and the
// sample through them.
type qamRxCore struct {
	rx      dsp.QamRx
	carrier dsp.CarrierDetect
	// dropWatch tells that the pump is in data: the receiver holds
	// through a short drop of the line signal (Base.drop).
	dropWatch bool
}

// qamRx takes one received sample (the echo cancelled). It sets the
// hold of a drop, gives a symbol to u when one is done and the changes
// of the carrier to u, and counts the carrier in b.
//
//   - u: the pump.
//   - b: the pump's Base.
//   - x: the sample.
func (c *qamRxCore) qamRx(u qamRxUser, b *Base, x float32) {
	c.rx.Hold = b.drop.Run(x, b.rate, c.dropWatch)
	if c.rx.Sample(x) {
		u.rxSymbol()
	}
	switch c.carrier.Run(c.rx.Power) {
	case 1:
		u.carrierCame()
	case -1:
		u.carrierWent()
	}
	b.carrierTick(c.carrier.On)
}

// qamRxReset starts the receiver again and frees the gain.
func (c *qamRxCore) qamRxReset() {
	c.rx.Reset()
	c.rx.AgcHold = false
}
