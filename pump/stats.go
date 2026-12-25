// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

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
)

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
	// (more than 0: faster).
	TimingOffset float32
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
