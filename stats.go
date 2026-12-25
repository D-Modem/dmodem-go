// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package dmodem

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/pump"
)

// Cause is why a call ended, for the statistics (ATI11).
type Cause int

// The causes. CauseNone is a call that has not ended, or that ended
// with no cause known.
const (
	CauseNone            Cause = iota
	CauseLocalHangup           // the DTE or the host hung up
	CauseRemoteCleardown       // the remote's link let go
	CauseLineDropped           // the host lost the line
	CauseCarrierLost           // the carrier went in data mode
	CauseNoDialtone            // call progress heard no dial tone
	CauseBusy                  // call progress heard a busy tone
	CauseNoAnswer              // the remote did not answer in time
	CauseTrainingFailed        // the handshake failed
	CauseProtocolFailure       // the link failed
	CauseNoCarrier             // no carrier came
	CauseSit                   // call progress heard a special information tone
	CauseAnyKey                // a character of the DTE ended the handshake
	CauseDteReset              // ATZ ended the call
	CauseDtrOff                // the DTE dropped DTR
	CauseSecurity              // the security check failed
)

// String returns the words of the cause, as ATI11 shows them.
func (c Cause) String() string {
	switch c {
	case CauseLocalHangup, CauseAnyKey, CauseDteReset, CauseDtrOff:
		return "Local hangup"
	case CauseRemoteCleardown:
		return "Remote cleardown"
	case CauseLineDropped:
		return "Line dropped"
	case CauseCarrierLost:
		return "Carrier lost"
	case CauseNoDialtone:
		return "No dial tone"
	case CauseBusy:
		return "Busy"
	case CauseNoAnswer:
		return "No answer"
	case CauseTrainingFailed:
		return "Training failed"
	case CauseProtocolFailure:
		return "Protocol failure"
	case CauseNoCarrier:
		return "No carrier"
	case CauseSit:
		return "Special information tone"
	case CauseSecurity:
		return "Security check"
	}
	return "None"
}

// callStats are the statistics of the last call (or of this one), as
// CallStats of the C++ modem.
type callStats struct {
	call, fax, connected, ended bool
	// start, up and end are the clocks of the start, of the
	// connection and of the end.
	start, up, end int64
	dp             pump.ID // the modulation that came up
	// tx0 and rx0 are the rates at the connection, tx1 and rx1 at the
	// end.
	tx0, rx0, tx1, rx1 int
	cause              Cause
	// rxPow and txPow are the sums of the squares of the samples in
	// data mode, samples their number.
	rxPow, txPow float64
	samples      int64
	// txPow0 and samples0 are the same for the first second of the
	// data mode (V.59's initialTxPower).
	txPow0   float64
	samples0 int64
	// line is the pump's statistics at the end (pump.StatsReporter).
	line pump.Stats
	// proto and comp are the error correction and the compression.
	proto, comp string
	// caller tells that we made the call.
	caller bool
	// txHist and rxHist are the rates of the call in each direction
	// (rateHistory at most).
	txHist, rxHist []int
	// linkStats and linkCfg are the link's counts and configuration.
	linkStats link.Stats
	linkCfg   link.Config
}

// statsStart clears the statistics for a new call. The lock is held.
func (m *Modem) statsStart() {
	m.stats = callStats{call: true, start: m.clock, caller: m.caller}
}

// statsFax notes that the call is a fax call, up from now. The lock is
// held.
func (m *Modem) statsFax() {
	m.stats.fax = true
	m.statsConnect()
}

// EndCause returns why the last call ended (CauseNone while a call
// runs, or before the first call).
func (m *Modem) EndCause() Cause {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stats.ended {
		return CauseNone
	}
	return m.stats.cause
}

// setCause keeps the cause of the end of the call: the first one only.
// The lock is held.
//
//   - c: the cause.
func (m *Modem) setCause(c Cause) {
	if m.stats.call && !m.stats.ended && m.stats.cause == CauseNone {
		m.stats.cause = c
	}
}

// statsConnect notes the connection of the call. The lock is held.
func (m *Modem) statsConnect() {
	if m.stats.connected {
		return
	}
	m.stats.connected = true
	m.stats.up = m.clock
	if m.pump != nil && !m.stats.fax {
		m.stats.dp = m.cur
		if r, ok := m.pump.(pump.StatsReporter); ok {
			if id := r.Stats().ID; id != 0 {
				m.stats.dp = id
			}
		}
		m.stats.tx0, m.stats.rx0 = m.pump.Rates()
		m.rateHistoryAdd(m.stats.tx0, m.stats.rx0)
	}
}

// statsPower adds a block of samples in data mode to the powers. The
// lock is held.
//
//   - in, out: the received samples and the samples sent.
func (m *Modem) statsPower(in, out []int16) {
	if !m.stats.connected || m.stats.ended || m.stats.fax || m.state != Online {
		return
	}
	for i := range in {
		m.stats.rxPow += float64(in[i]) * float64(in[i])
		m.stats.txPow += float64(out[i]) * float64(out[i])
	}
	if m.stats.samples < 8000 {
		for _, v := range out {
			m.stats.txPow0 += float64(v) * float64(v)
		}
		m.stats.samples0 += int64(len(out))
	}
	m.stats.samples += int64(len(in))
	if m.pump != nil {
		m.rateHistoryAdd(m.pump.Rates())
	}
}

// statsSnap keeps what the pump and the link measured so far. The lock
// is held.
func (m *Modem) statsSnap() {
	if m.pump == nil {
		return
	}
	if r, ok := m.pump.(pump.StatsReporter); ok {
		m.stats.line = r.Stats()
		if m.stats.line.ID != 0 {
			m.stats.dp = m.stats.line.ID
		}
	}
	m.stats.tx1, m.stats.rx1 = m.pump.Rates()
	m.stats.proto, m.stats.comp = m.link.Protocol().String(), m.link.Compression()
	m.stats.linkStats, m.stats.linkCfg = m.link.Stats(), m.link.Config()
}

// statsEnd notes the end of the call. The lock is held.
//
//   - reason: the reason of EvDisconnect, for the cause when none was
//     set.
func (m *Modem) statsEnd(reason string) {
	if !m.stats.call || m.stats.ended {
		return
	}
	if m.stats.connected {
		m.statsSnap()
	}
	switch {
	case m.stats.cause != CauseNone:
	case reason == "HANGUP":
		m.stats.cause = CauseLocalHangup
	case m.stats.connected && !m.stats.fax:
		m.stats.cause = CauseCarrierLost
	case !m.stats.fax:
		m.stats.cause = CauseTrainingFailed
	}
	m.stats.ended = true
	m.stats.end = m.clock
	m.nationalEnd()
}

// dBm0 returns a power as dBm0.
//
//   - sum: the sum of the squares of the samples.
//   - n: the number of samples.
func dBm0(sum float64, n int64) float64 {
	return 10 * math.Log10(sum/float64(n)/dsp.DBm0Power+1e-9)
}

// CallStats returns the lines of ATI11 (and ATI6): the statistics of the
// last call, or of this one, a label padded to 36 columns and the value
// on each line; "No Previous Call" before the first call. They are as
// those of the C++ modem.
func (m *Modem) CallStats() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.stats
	if !st.call {
		return []string{"No Previous Call"}
	}
	if st.connected && !st.ended {
		// (this call: the pump's and the link's figures now)
		m.statsSnap()
		st = m.stats
	}
	var out []string
	row := func(label, value string) {
		out = append(out, fmt.Sprintf("%-36s%s", label, value))
	}
	number := func(label string, n int64) { row(label, strconv.FormatInt(n, 10)) }
	decibels := func(label string, db float64) { row(label, fmt.Sprintf("%.1f", db)) }
	row("Description", "Status")
	row("-----------", "------")
	switch {
	case st.fax:
		row("Last Connection", map[bool]string{true: "Fax", false: "None"}[st.connected])
	case !st.connected:
		row("Last Connection", "None")
	default:
		m.lineStats(row, number, decibels, &st)
	}
	if st.connected {
		end := m.clock
		if st.ended {
			end = st.end
		}
		s := (end - st.up) / 8000
		row("Call Duration", fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60))
	}
	if st.ended {
		row("Call Termination Cause", st.cause.String())
	}
	return out
}

// lineStats adds the rows of a data call that came up to CallStats. The
// lock is held.
//
//   - row, number, decibels: add a row of text, of a number and of a
//     level in dB.
//   - st: the statistics of the call.
func (m *Modem) lineStats(row func(label, value string), number func(string, int64),
	decibels func(string, float64), st *callStats) {
	d := &st.line
	row("Last Connection", st.dp.String())
	number("Initial Transmit Carrier Rate", int64(st.tx0))
	number("Initial Receive Carrier Rate", int64(st.rx0))
	number("Final Transmit Carrier Rate", int64(st.tx1))
	number("Final Receive Carrier Rate", int64(st.rx1))
	if d.Have&pump.HaveLine != 0 {
		carrier := func(hz float32) string {
			if hz > 0 {
				return strconv.Itoa(int(math.Round(float64(hz))))
			}
			return "PCM"
		}
		row("Symbol Rate (Tx/Rx)", fmt.Sprintf("%d/%d",
			int(math.Round(float64(d.SymTx))), int(math.Round(float64(d.SymRx)))))
		row("Carrier Frequency (Hz, Tx/Rx)", carrier(d.CarrierTx)+"/"+carrier(d.CarrierRx))
	}
	row("Protocol Negotiation Result", st.proto)
	row("Data Compression Result", st.comp)
	if d.Have&(pump.HaveCodingTx|pump.HaveCodingRx) != 0 {
		// each direction's V.34 coding, "-" for one without (PCM)
		both := func(what func(c pump.Coding) string) string {
			tx, rx := "-", "-"
			if d.Have&pump.HaveCodingTx != 0 {
				tx = what(d.CodingTx)
			}
			if d.Have&pump.HaveCodingRx != 0 {
				rx = what(d.CodingRx)
			}
			return tx + "/" + rx
		}
		on := func(v bool) string { return map[bool]string{true: "ON", false: "OFF"}[v] }
		row("Trellis Code (Tx/Rx)", both(func(c pump.Coding) string { return fmt.Sprintf("%dS-4D", c.States) }))
		row("Nonlinear Encoding (Tx/Rx)", both(func(c pump.Coding) string { return on(c.Nonlinear) }))
		row("Precoding (Tx/Rx)", both(func(c pump.Coding) string { return on(c.Precoding) }))
		row("Shaping (Tx/Rx)", both(func(c pump.Coding) string { return on(c.Shaping) }))
	}
	if d.Have&pump.HaveSNR != 0 {
		decibels("Estimated SNR (dB)", float64(d.SNR))
	}
	if st.samples > 0 {
		rx := dBm0(st.rxPow, st.samples)
		// the noise that the SNR implies, as Lucent's modems give it:
		// the received power less the SNR
		if d.Have&pump.HaveSNR != 0 {
			decibels("Estimated Noise Level (dBm0)", rx-float64(d.SNR))
		}
		decibels("Receive Signal Power Level (dBm0)", rx)
		decibels("Transmit Signal Power Level (dBm0)", dBm0(st.txPow, st.samples))
	}
	if d.Have&pump.HaveRTD != 0 {
		number("Round Trip Delay (ms)", int64(d.RTD))
	}
	if d.Have&pump.HaveNearEcho != 0 {
		decibels("Near Echo Level (dBm0)", float64(d.NearEcho))
	}
	if d.Have&pump.HaveFarEcho != 0 {
		decibels("Far Echo Level (dBm0)", float64(d.FarEcho))
	}
	if d.Have&pump.HaveFreqOffset != 0 {
		// (no "-0.0")
		f := float64(d.FreqOffset)
		if math.Abs(f) < 0.05 {
			f = 0
		}
		row("Carrier Frequency Offset (Hz)", strconv.FormatFloat(f, 'f', 1, 64))
	}
	if d.Have&pump.HaveTimingOffset != 0 {
		number("Timing Offset (ppm)", int64(math.Round(float64(d.TimingOffset))))
	}
	if d.Have&pump.HavePCM != 0 {
		row("PCM Encoding", map[bool]string{true: "A-law", false: "u-law"}[d.PCMALaw])
	}
	if d.Have&pump.HaveDIL != 0 {
		decibels("Digital Loss (dB)", float64(d.DigitalLoss))
		row("Robbed Bit Frames", robbedFrames(d.RobbedBits))
	}
	ls := m.link.Stats()
	number("Characters Sent", int64(ls.TxChars))
	number("Characters Received", int64(ls.RxChars))
	if p := st.proto; p != link.None.String() {
		number("Transmit Frame Count", int64(ls.TxFrames))
		number("Transmit Frame Error Count", int64(ls.TxAgain))
		number("Receive Frame Count", int64(ls.RxFrames))
		number("Receive Frame Error Count", int64(ls.RxErrors))
	}
	if d.Have&pump.HavePEP != 0 {
		// Telebit's S70 and S72, S74 and S75
		e := &d.PEP
		row("PEP Line Rate (Tx/Rx)", fmt.Sprintf("%d/%d", e.TxRate, e.RxRate))
		number("PEP Packets Accepted", e.Good)
		number("PEP Packets Received Bad", e.Bad)
		row("PEP Micro Turns (Tx/Rx)", fmt.Sprintf("%d/%d", e.MicroTx, e.MicroRx))
	}
	number("Retrains by Local Modem", int64(d.RetrainsLocal))
	number("Retrains Requested by Remote Modem", int64(d.RetrainsRemote))
	number("Rate Renegotiation by Local Modem", int64(d.RenegsLocal))
	number("Rate Renegotiation by Remote Modem", int64(d.RenegsRemote))
}

// PEPStats returns the lines of ATI12: the carriers of the last PEP call
// (Telebit's S71, S73 and S76), a line for each carrier that is used
// either way or measured: its bin, its frequency, its bits each way and
// the noise of the line there; "No PEP Call" without one.
func (m *Modem) PEPStats() []string {
	m.mu.Lock()
	if m.stats.connected && !m.stats.ended {
		m.statsSnap()
	}
	st := m.stats
	m.mu.Unlock()
	d := &st.line
	if !st.call || d.Have&pump.HavePEP == 0 {
		return []string{"No PEP Call"}
	}
	out := []string{"Bin   Hz      Tx  Rx  Noise (dBm0)"}
	e := &d.PEP
	for k := 1; k < len(e.TxBits); k++ {
		if e.TxBits[k] == 0 && e.RxBits[k] == 0 && e.Noise[k] == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%-6d%-8.1f%-4d%-4d%.1f",
			k, float64(k)*7.8125, e.TxBits[k], e.RxBits[k], e.Noise[k]))
	}
	return out
}

// VCVMReport returns what the V.cvm pump reports of the connection of
// this call (+CVM?, S44, S45); its On is false before one.
func (m *Modem) VCVMReport() pump.VCVMReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rt.VCVM
}

// robbedFrames returns the frame intervals whose least significant bit
// the network robs, as ATI11 shows them: "1,3" or "None".
//
//   - bits: bit k is frame interval k+1 of 6.
func robbedFrames(bits int) string {
	var s []string
	for j := range 6 {
		if bits&(1<<j) != 0 {
			s = append(s, strconv.Itoa(j+1))
		}
	}
	if s == nil {
		return "None"
	}
	return strings.Join(s, ",")
}
