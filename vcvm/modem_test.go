// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vcvm

import "testing"

// The tests of two DCEs: a call on a line, its renegotiations, retrains
// and a cut of the line. A port of the two DCE cases of
// dsp/test/vcvm_data_test.cpp without those of the AMR codecs.

// records are 4 octet records: a sequence number and its check.
type records struct {
	next, pos             int
	good, bad, last, back int
	part                  []byte
}

// source returns the next octet of the records: the two octets of the
// sequence number, its check, 0xA5.
func (r *records) source() int {
	s := r.next
	v := [4]int{s >> 8 & 255, s & 255, (s*37 + 11) & 255, 0xA5}[r.pos]
	if r.pos++; r.pos == 4 {
		r.pos = 0
		r.next = (r.next + 1) & 0xffff
	}
	return v
}

// sink takes received octets: each whole record is counted good (and
// back, if out of order) or bad.
func (r *records) sink(d []byte) {
	r.part = append(r.part, d...)
	i := 0
	for ; i+4 <= len(r.part); i += 4 {
		p := r.part[i:]
		s := int(p[0])<<8 | int(p[1])
		if p[3] == 0xA5 && int(p[2]) == (s*37+11)&255 {
			r.good++
			if r.last >= 0 && s <= r.last {
				r.back++
			}
			r.last = s
		} else {
			r.bad++
		}
	}
	r.part = r.part[i:]
}

// pair is two DCEs and their records: a sends from aSrc to bSink, b
// from bSrc to aSink.
type pair struct {
	a, b                     Modem
	aSrc, bSink, bSrc, aSink records
}

// logs returns the logs of both DCEs, the calling one first.
func (p *pair) logs() string { return "calling:\n" + p.a.Log() + "answering:\n" + p.b.Log() }

// runPair runs a call of p of secs at 8000 Hz through the line, the clocks
// ppm apart, 50 ms each way; hook is called each 20 ms with the time
// and mutes both directions when it returns true.
func runPair(t *testing.T, p *pair, secs, ppm float64, hook func(at float64) bool) *pair {
	t.Helper()
	const fs = 8000
	for _, r := range []*records{&p.aSrc, &p.bSink, &p.bSrc, &p.aSink} {
		r.last = -1
	}
	k := ModemConfig{Startup: DefaultStartupConfig(), NoRetrainTime: true}
	k.Startup.Fs = fs
	if err := p.a.Init(&k, p.aSrc.source, p.aSink.sink); err != nil {
		t.Fatal(err)
	}
	k.Startup.Calling = false
	if err := p.b.Init(&k, p.bSrc.source, p.bSink.sink); err != nil {
		t.Fatal(err)
	}
	ab, ba := newPath(fs*50/1000, 0.5, ppm), newPath(fs*50/1000+3, 0.7, -ppm)
	n := fs / 50
	ia, oa, ib, ob := make([]float32, n), make([]float32, n), make([]float32, n), make([]float32, n)
	for s := 0; s < int(secs*fs); s += n {
		ba.pull(ia)
		p.a.Process(ia, oa)
		mute := hook(float64(s) / fs)
		if mute {
			clear(oa)
		}
		ab.push(oa)
		ab.pull(ib)
		p.b.Process(ib, ob)
		if mute {
			clear(ob)
		}
		ba.push(ob)
		if p.a.State() == ModemFailed || p.b.State() == ModemFailed {
			break
		}
	}
	return p
}

// never is a hook that does nothing.
func never(float64) bool { return false }

// TestModemClean runs a call on a clean line: connected, the records
// through both ways without errors or renegotiations.
func TestModemClean(t *testing.T) {
	p := runPair(t, &pair{}, 40, 100, never)
	if !p.a.Connected() || !p.b.Connected() {
		t.Fatalf("not connected\n%s", p.logs())
	}
	// 4000 bit/s at rate 7/8, 3500 coded, from about 18 s
	if p.bSink.good <= 18*3500/32 || p.aSink.good <= 18*3500/32 {
		t.Errorf("records %d and %d\n%s", p.bSink.good, p.aSink.good, p.logs())
	}
	if p.bSink.bad+p.aSink.bad != 0 || p.bSink.back+p.aSink.back != 0 {
		t.Errorf("bad %d, back %d", p.bSink.bad+p.aSink.bad, p.bSink.back+p.aSink.back)
	}
	if p.a.Renegotiations()+p.b.Renegotiations() != 0 {
		t.Errorf("renegotiations\n%s", p.logs())
	}
}

// TestModemRenegotiate has the calling DCE ask for a renegotiation 25 s
// into the call: one on each side, and the data goes on after it.
func TestModemRenegotiate(t *testing.T) {
	p := &pair{}
	asked, before := false, 0
	runPair(t, p, 50, 0, func(at float64) bool {
		if at >= 25 && !asked {
			asked, before = true, p.bSink.good
			p.a.Renegotiate()
		}
		return false
	})
	if p.a.Renegotiations() != 1 || p.b.Renegotiations() != 1 || !p.a.Connected() || !p.b.Connected() {
		t.Fatalf("renegotiations %d and %d\n%s", p.a.Renegotiations(), p.b.Renegotiations(), p.logs())
	}
	if p.bSink.good <= before+15*3500/32 || p.bSink.bad+p.aSink.bad != 0 {
		t.Errorf("records %d (%d before), bad %d", p.bSink.good, before, p.bSink.bad+p.aSink.bad)
	}
}

// TestModemRetrain has the answering DCE ask for a retrain 25 s into
// the call: one on each side, both connected after it.
func TestModemRetrain(t *testing.T) {
	p := &pair{}
	asked := false
	runPair(t, p, 70, 0, func(at float64) bool {
		if at >= 25 && !asked {
			asked = true
			p.b.Retrain()
		}
		return false
	})
	if p.a.Retrains() != 1 || p.b.Retrains() != 1 || !p.a.Connected() || !p.b.Connected() {
		t.Fatalf("retrains %d and %d\n%s", p.a.Retrains(), p.b.Retrains(), p.logs())
	}
}

// TestModemLineCut cuts the line for 3 s both ways: both renegotiate
// (or, the signal lost, retrain) and connect again.
func TestModemLineCut(t *testing.T) {
	p := runPair(t, &pair{}, 75, 0, func(at float64) bool { return at >= 25 && at < 28 })
	if p.a.Renegotiations()+p.a.Retrains() < 1 || p.b.Renegotiations()+p.b.Retrains() < 1 ||
		!p.a.Connected() || !p.b.Connected() {
		t.Fatalf("not connected again\n%s", p.logs())
	}
	if p.bSink.back+p.aSink.back != 0 {
		t.Errorf("records out of order: %d", p.bSink.back+p.aSink.back)
	}
}
