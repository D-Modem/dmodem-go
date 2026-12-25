// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
)

// This file has the statistics of a call that a pump measures, for the
// modem's ATI11 and ATI12 (Modem.CallStats). They are as dp_stats of the
// C++ modem.

// StatsHave tells which parts of a Stats are set.
type StatsHave uint32

// The parts of Stats.
const (
	HaveSNR          StatsHave = 1 << iota // SNR
	HaveLine                               // SymTx, SymRx, CarrierTx and CarrierRx
	HaveCodingTx                           // CodingTx
	HaveCodingRx                           // CodingRx
	HaveRTD                                // RTD
	HaveTimingOffset                       // TimingOffset
	HavePCM                                // PCMALaw
	HavePEP                                // PEP
	HaveNMSE                               // NMSE
	HaveNearEcho                           // NearEcho
	HaveFarEcho                            // FarEcho
	HaveFarDelay                           // FarEchoDelay
	HaveInfo                               // InfoBits
	HaveFreqOffset                         // FreqOffset
	HaveDIL                                // DigitalLoss and RobbedBits
)

// carrierDropMs is the shortest loss of the carrier in data that counts
// in Stats.CarrierLosses.
const carrierDropMs = 20

// Coding is V.34's coding of one direction.
type Coding struct {
	States    int  // the states of the trellis code
	Nonlinear bool // the non-linear encoder
	Precoding bool // the precoder
	Shaping   bool // the constellation expansion (shaping)
}

// PEPStats are the statistics of PEP (Telebit's S70 to S76).
type PEPStats struct {
	TxRate, RxRate   int   // the line rate in each direction, in bit/s
	Good, Bad        int64 // the packets accepted, and received bad
	MicroTx, MicroRx int   // the micro turns in each direction
	// TxBits and RxBits are the bits of each carrier by bin (1 to
	// 511), 0 for none or a pilot; Noise is the noise in each bin
	// (dBm0).
	TxBits, RxBits [512]uint8
	Noise          [512]float32
}

// Stats are the statistics that a pump measures in a call.
type Stats struct {
	Have StatsHave
	// ID is the modulation that came up when the pump runs more than
	// one (the V.34 pump's V.90, for example), 0 when it is the
	// pump's own.
	ID ID
	// SNR is the receiver's signal to noise ratio in dB.
	SNR float32
	// SymTx and SymRx are the symbol rates (symbols/s), CarrierTx and
	// CarrierRx the carriers (Hz) of each direction: 8000 and 0 for
	// PCM.
	SymTx, SymRx, CarrierTx, CarrierRx float32
	// CodingTx and CodingRx are V.34's coding of each direction.
	CodingTx, CodingRx Coding
	// RTD is the round trip delay in ms.
	RTD int
	// TimingOffset is the remote's symbol clock against ours in ppm
	// (more than 0: faster). FreqOffset is the received carrier off its
	// nominal frequency, in Hz.
	TimingOffset, FreqOffset float32
	// NMSE is the receiver's mean squared error over the square of the
	// minimum distance of its points.
	NMSE float32
	// NearEcho and FarEcho are the levels of the echoes that the echo
	// canceller takes away (dBm0); FarEchoDelay is the delay of the far
	// echo in ms.
	NearEcho, FarEcho float32
	FarEchoDelay      int
	// InfoBits are V.34's INFO bits as key 18 of AT#UD has them.
	InfoBits uint32
	// DigitalLoss (dB) and RobbedBits (bit 0: the first of 6 frame
	// intervals) are what the DIL of the V.90 or V.92 analogue modem
	// found of the network.
	DigitalLoss float32
	RobbedBits  int
	// CarrierLosses counts the losses of the carrier in data of
	// carrierDropMs or more that end with the carrier back.
	CarrierLosses int
	// PCMALaw is the law of the network in a PCM call (V.90, V.92).
	PCMALaw bool
	// RetrainsLocal and RetrainsRemote are the retrains that we and the
	// remote asked for; RenegsLocal and RenegsRemote the rate
	// renegotiations.
	RetrainsLocal, RetrainsRemote int
	RenegsLocal, RenegsRemote     int
	// PEP is the statistics of PEP.
	PEP PEPStats
	// V8CM and V8JM are the octets of the CM and the JM of V.8 (the
	// caller's CM, the answerer's JM), nil when V.8 did not complete.
	V8CM, V8JM []byte
}

// StatsReporter is a pump that gives its statistics. Base gives the
// SNR, the line and the counts that the pump keeps; a pump adds what it
// alone knows.
type StatsReporter interface {
	// Stats returns the statistics of the call so far.
	Stats() Stats
}

// Stats returns the statistics that the pump keeps in Base.
func (b *Base) Stats() Stats {
	s := b.stats
	if b.snr != 0 {
		s.SNR = b.snr
		s.Have |= HaveSNR
	}
	return s
}

// statLine sets the symbol rates and the carriers of each direction.
//
//   - symTx, carTx: the symbol rate (symbols/s) and the carrier (Hz)
//     that we send.
//   - symRx, carRx: the same that we receive.
func (b *Base) statLine(symTx, carTx, symRx, carRx float32) {
	b.stats.SymTx, b.stats.CarrierTx = symTx, carTx
	b.stats.SymRx, b.stats.CarrierRx = symRx, carRx
	b.stats.Have |= HaveLine
}

// statLineBoth sets the same symbol rate and carrier in each
// direction.
//
//   - sym: the symbol rate in symbols/s.
//   - car: the carrier in Hz.
func (b *Base) statLineBoth(sym, car float32) { b.statLine(sym, car, sym, car) }

// statCoding sets V.34's coding of a direction, or clears it when
// states is 0.
//
//   - rx: the receive direction, else the transmit one.
//   - c: the coding.
func (b *Base) statCoding(rx bool, c Coding) {
	have, dst := HaveCodingTx, &b.stats.CodingTx
	if rx {
		have, dst = HaveCodingRx, &b.stats.CodingRx
	}
	if c.States == 0 {
		b.stats.Have &^= have
		return
	}
	*dst = c
	b.stats.Have |= have
}

// statRTD sets the round trip delay.
//
//   - ms: the delay in ms; 0 or less is not known.
func (b *Base) statRTD(ms int) {
	if ms <= 0 {
		return
	}
	b.stats.RTD = ms
	b.stats.Have |= HaveRTD
}

// statFreqOffset sets the carrier offset of the receiver from its phase
// loop.
//
//   - dtheta: the change of the phase in radians a symbol.
//   - baud: the symbol rate in symbols/s.
func (b *Base) statFreqOffset(dtheta, baud float32) {
	b.stats.FreqOffset = dtheta * baud / (2 * math.Pi)
	b.stats.Have |= HaveFreqOffset
}

// statTimingOffset sets the remote's symbol clock against ours (more
// than 0: faster).
//
//   - dt: the samples that the remote's symbols are longer than ours.
//   - sps: the samples of our symbol; 0 or less does nothing.
func (b *Base) statTimingOffset(dt, sps float32) {
	if sps <= 0 {
		return
	}
	b.stats.TimingOffset = -1e6 * dt / sps
	b.stats.Have |= HaveTimingOffset
}

// statQam sets the carrier offset and the timing offset of a QAM
// receiver.
//
//   - rx: the receiver.
//   - baud: its symbol rate in symbols/s.
func (b *Base) statQam(rx *dsp.QamRx, baud float32) {
	b.statFreqOffset(rx.DTheta, baud)
	b.statTimingOffset(rx.TAdj, rx.Sps())
}

// statNMSE sets the receiver's normalized mean squared error.
//
//   - nmse: the mean squared error over the square of the minimum
//     distance of the points.
func (b *Base) statNMSE(nmse float32) {
	b.stats.NMSE = nmse
	b.stats.Have |= HaveNMSE
}

// carrierLossTick is carrierTick that also counts a temporary loss of
// the carrier: a loss of carrierDropMs or more that ends with the
// carrier back.
//
//   - on: the carrier is there in this sample.
//   - drop: the samples of carrierDropMs at the rate of the caller.
func (b *Base) carrierLossTick(on bool, drop int) {
	if on && b.carrierRun <= -drop {
		b.stats.CarrierLosses++
	}
	b.carrierTick(on)
}

// statRetrain counts a retrain.
//
//   - remote: the remote asked for it.
func (b *Base) statRetrain(remote bool) {
	if remote {
		b.stats.RetrainsRemote++
	} else {
		b.stats.RetrainsLocal++
	}
}

// statReneg counts a rate renegotiation.
//
//   - remote: the remote asked for it.
func (b *Base) statReneg(remote bool) {
	if remote {
		b.stats.RenegsRemote++
	} else {
		b.stats.RenegsLocal++
	}
}

// dBm0Of returns a power in the modem's linear samples as dBm0.
//
//   - pw: the mean square of the samples.
func dBm0Of(pw float32) float32 {
	return float32(10 * math.Log10(float64(pw)/dsp.DBm0Power+1e-12))
}
