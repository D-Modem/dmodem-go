// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import "math"

// bitsFor returns the most bits that a tone at the SNR db can carry
// with the margin of the configuration.
func (m *Modem) bitsFor(db float32) int {
	b := 0
	for c := 1; c <= m.cfg.MaxBits; c++ {
		if float64(db) >= 10*math.Log10(float64(snrNeeded(c)))+float64(m.cfg.MarginDB) {
			b = c
		}
	}
	return b
}

// makePlan makes the plan of the caller from the SNR of both
// directions: the split that gives the slower direction the most bits,
// the bits and gain of each tone, and 8 pilots in each band.
func (m *Modem) makePlan() {
	// The lower band: ours to the answerer (its SNR, snrFar); the
	// upper: its to us (ours, snrRx).
	loSum := make([]int, m.khi+1)
	upSum := make([]int, m.khi+1)
	for k := m.klo; k < m.khi; k++ {
		loSum[k+1] = loSum[k] + m.bitsFor(m.snrFar[k])
		upSum[k+1] = upSum[k] + m.bitsFor(m.snrRx[k])
	}
	best, bestMin := (m.klo+m.khi)/2, -1
	for s := m.klo + m.edge + m.cfg.Guard; s <= m.khi-m.edge; s++ {
		lo := loSum[s-m.cfg.Guard] - loSum[m.klo]
		up := upSum[m.khi] - upSum[s]
		if v := min(lo, up); v > bestMin {
			best, bestMin = s, v
		}
	}
	m.split = best
	// Our echo and the symbols of the answerer are apart by two times
	// the delay of the pair (it aligned its own at its receiver): its
	// symbols move by half of that, so that the echo of each side comes
	// as much before the symbols of the far end.
	m.shift = 0
	if m.echo >= 0 {
		s := int64(m.s)
		far := mod(m.win-int64(m.cp)+int64(m.adv), s)
		o := mod(far-m.echo+s/2, s) - s/2
		m.shift = int(mod(-(o / 2), s))
		m.logf("our echo %d before the answerer's symbols: they move by %d", o, m.shift)
	}
	m.fill(&m.tx, m.klo, m.split-m.cfg.Guard, m.snrFar)
	m.fill(&m.rx, m.split, m.khi, m.snrRx)
	m.logf("plan: split at tone %d; sending %s; receiving %s", m.split, &m.tx, &m.rx)
	m.plan = m.planBytes()
}

// fill sets the loading of one band of the plan: the bits of each tone
// from its SNR, 8 pilots through the band (each on a good tone near its
// place), and the fine gains that give the tones the same margin
// within MaxGainDB, the power of the tones in use kept.
//
//   - l: the loading.
//   - lo, hi: the band, [lo, hi).
//   - snr: the SNR of each tone in dB.
func (m *Modem) fill(l *Loading, lo, hi int, snr []float32) {
	l.Band(m.n, lo, hi, 0, 0)
	for k := lo; k < hi; k++ {
		l.Code[k] = uint8(m.bitsFor(snr[k]))
	}
	for i := range 8 {
		at := lo + ((2*i+1)*(hi-lo))/16
		pick, bs := at, float32(-100)
		for k := max(lo, at-4); k <= min(hi-1, at+4); k++ {
			if snr[k] > bs && l.Code[k] != Pilot {
				bs, pick = snr[k], k
			}
		}
		l.Code[pick] = Pilot
	}
	maxG := float64(m.cfg.MaxGainDB)
	sum, used := 0.0, 0
	for k := lo; k < hi; k++ {
		c := l.Code[k]
		var g float32
		switch c {
		case 0:
		case Pilot:
			g = 1
		default:
			need := float64(snrNeeded(int(c))) * math.Pow(10, float64(m.cfg.MarginDB)/10)
			have := math.Pow(10, float64(snr[k])/10)
			gdb := min(max(10*math.Log10(need/have), -maxG), maxG)
			g = float32(math.Pow(10, gdb/20))
		}
		l.Gain[k] = g
		if c != 0 {
			sum += float64(g) * float64(g)
			used++
		}
	}
	norm := 1.0
	if used > 0 {
		norm = math.Sqrt(float64(used) / sum)
	}
	for k := lo; k < hi; k++ {
		g := &l.Gain[k]
		if *g == 0 {
			continue
		}
		db := min(max(20*math.Log10(float64(*g)*norm), -maxG), maxG)
		// (As the octets of the plan carry it: 0.1 dB.)
		*g = float32(math.Pow(10, math.Round(db*10)/200))
	}
	l.Count()
}

// planBytes returns the octets of the plan of the caller: the split,
// the guard, the shift of the answerer (2 octets), then for each tone of
// the band the code of the lower band (caller to answerer) or of the
// upper band, then their gains (128 + steps of 0.1 dB).
func (m *Modem) planBytes() []byte {
	b := []byte{byte(m.split - m.klo), byte(m.cfg.Guard), byte(m.shift), byte(m.shift >> 8)}
	lo, up := &m.rx, &m.tx
	if m.cfg.Calling {
		lo, up = &m.tx, &m.rx
	}
	band := func(k int) *Loading {
		if k < m.split {
			return lo
		}
		return up
	}
	for k := m.klo; k < m.khi; k++ {
		b = append(b, band(k).Code[k])
	}
	for k := m.klo; k < m.khi; k++ {
		g := band(k).Gain[k]
		var v byte
		if g > 0 {
			v = byte(min(max(int(math.Round(200*math.Log10(float64(g))))+128, 1), 255))
		}
		b = append(b, v)
	}
	return b
}

// planFrom sets the side of the answerer from the octets of the plan.
// It returns false if they make no sense.
//
//   - b: the octets.
func (m *Modem) planFrom(b []byte) bool {
	nt := m.khi - m.klo
	if len(b) != 4+2*nt {
		return false
	}
	shift := int(b[2]) | int(b[3])<<8
	if shift >= m.s {
		return false
	}
	split, guard := m.klo+int(b[0]), int(b[1])
	if split < m.klo+m.edge+guard || split > m.khi-m.edge {
		return false
	}
	var lo, up Loading
	lo.Band(m.n, m.klo, split-guard, 0, 0)
	up.Band(m.n, split, m.khi, 0, 0)
	for k := m.klo; k < m.khi; k++ {
		c, gv := b[4+k-m.klo], b[4+nt+k-m.klo]
		if c > MaxBits && c != Pilot {
			return false
		}
		l := &up
		if k < split {
			l = &lo
		}
		if k >= l.Hi {
			continue
		}
		l.Code[k] = c
		l.Gain[k] = 0
		if gv != 0 {
			l.Gain[k] = float32(math.Pow(10, float64(int(gv)-128)/200))
		}
	}
	lo.Count()
	up.Count()
	m.split, m.shift = split, shift
	m.rx, m.tx = lo, up
	m.logf("plan received: split at tone %d; sending %s; receiving %s", m.split, &m.tx, &m.rx)
	return true
}
