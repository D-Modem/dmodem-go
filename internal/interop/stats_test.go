// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	dmodem "github.com/D-Modem/dmodem-go"
	"github.com/D-Modem/dmodem-go/pump"
)

// TestPeerStats runs a V.34 call between the Go modem and the C++ modem
// and checks the statistics of the Go modem (ATI11) near the end of the
// call: the modulation, the line, the coding, the SNR, the
// offsets and the characters that each side sent.
func TestPeerStats(t *testing.T) {
	msgs := [2][]byte{payload(2000, 1), payload(1500, 2)}
	var lines []string
	peerOnline = func(m *dmodem.Modem, frames int) {
		if frames%25 == 0 {
			lines = m.CallStats()
		}
	}
	defer func() { peerOnline = nil }()
	p := startPeer(t, "answer", "+MS=V34")
	res := runPeer(t, dmodem.Config{Modulation: pump.V34}, true, p, msgs[0], msgs[1], 60*time.Second, 0)
	if !bytes.Equal(res.toCpp, msgs[0]) || !bytes.Equal(res.toGo, msgs[1]) {
		t.Fatalf("C++ got %d of %d bytes, Go got %d of %d", len(res.toCpp), len(msgs[0]), len(res.toGo), len(msgs[1]))
	}
	t.Logf("Go:\n%s", strings.Join(lines, "\n"))
	row := func(label string) string {
		for _, l := range lines {
			if len(l) >= 36 && strings.TrimRight(l[:36], " ") == label {
				return l[36:]
			}
		}
		t.Errorf("no row %q", label)
		return ""
	}
	if got := row("Last Connection"); got != "V.34" {
		t.Errorf("last connection %q", got)
	}
	if got := row("Characters Sent"); got != strconv.Itoa(len(msgs[0])) {
		t.Errorf("characters sent %s, want %d", got, len(msgs[0]))
	}
	if got := row("Characters Received"); got != strconv.Itoa(len(msgs[1])) {
		t.Errorf("characters received %s, want %d", got, len(msgs[1]))
	}
	if got := row("Trellis Code (Tx/Rx)"); !strings.HasSuffix(got, "S-4D") {
		t.Errorf("trellis code %q", got)
	}
	if snr, err := strconv.ParseFloat(row("Estimated SNR (dB)"), 64); err != nil || snr < 20 {
		t.Errorf("SNR %v (%v), want 20 dB at least on a clean line", snr, err)
	}
	row("Symbol Rate (Tx/Rx)")
	row("Round Trip Delay (ms)")
	if f, err := strconv.ParseFloat(row("Carrier Frequency Offset (Hz)"), 64); err != nil || f < -1 || f > 1 {
		t.Errorf("carrier offset %v (%v), want about 0 Hz on a clean line", f, err)
	}
	if ppm, err := strconv.Atoi(row("Timing Offset (ppm)")); err != nil || ppm < -50 || ppm > 50 {
		t.Errorf("timing offset %v (%v), want about 0 ppm on a clean line", ppm, err)
	}
}
