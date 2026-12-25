// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package vwb

import (
	"hash/crc32"
	"math"
)

// rxSymbol takes one window of the receiver (y its FFT), by the state
// of the receiver.
func (m *Modem) rxSymbol(y []complex64) {
	m.rxCount++
	switch m.rxState {
	case rxProbeWait:
		m.rxProbe(y)
	case rxEcho:
		if m.rxCount == echoAt {
			m.measureEcho()
		}
		// (The sync of the caller is looked for once our own has gone
		// by: we would find its echo.)
		if m.txState == txSilent && m.txCount > echoTail && m.rxCount > echoAt {
			m.rxState = rxDetect
			m.rxCount = 0
			m.detectHits = 0
		}
	case rxDetect:
		m.rxDetectSync()
	case rxTrain:
		m.rxKnown(y, &m.full, true)
		if m.rxCount > lSync+120 {
			m.retrain("no segue")
		}
	case rxDetect2:
		// (Meanwhile our own full-band sync: its echo, after which the
		// sync of the answerer is looked for.)
		if m.rxCount == echoAt-(lSync+2) {
			m.measureEcho()
		}
		if m.rxCount >= echoTail && m.rxCount%2 == 0 {
			before := m.win
			if m.acquire(&m.msgRx, 0, 0) {
				m.logf("the answerer's sync found")
				m.rxState = rxTrain2
				m.rxCount = 0
				m.segs = 0
			} else {
				m.win = before
			}
		}
		if m.rxCount > 600 {
			m.retrain("no sync from the answerer")
		}
	case rxTrain2:
		m.rxKnown(y, &m.msgRx, false)
		if m.rxCount > 2000 {
			m.retrain("no segue to the messages")
		}
	case rxMsg:
		m.rxMessage(y)
		if m.rxCount > 3000 {
			m.retrain("no plan")
		}
	case rxSync3:
		m.rxKnown(y, &m.rx, false)
		if m.rxCount >= lSync3 {
			m.startDataRx()
		}
	case rxData:
		m.rxDataSymbol(y)
	}
}

// rxProbe listens for the probe of the caller: its tone 20 dB over the
// others for 6 windows. Then the answerer sends its full-band sync.
//
//   - y: the FFT of the window.
func (m *Modem) rxProbe(y []complex64) {
	p, o, n := norm(y[m.kprobe]), float32(0), 0
	for k := m.klo; k < m.khi; k++ {
		if k-m.kprobe > 2 || m.kprobe-k > 2 {
			o += norm(y[k])
			n++
		}
	}
	o = o/float32(max(n, 1)) + 1e-3
	if p > 100*o && p > 1e6 {
		m.detectHits++
	} else {
		m.detectHits = 0
	}
	if m.detectHits >= 6 {
		m.logf("probe heard: sync on the whole band")
		m.txSet(txSync, lSync)
		m.txBand = &m.full
		m.txAfterSeg = txSilent
		m.echoTx0 = -1
		m.rxState = rxEcho
		m.rxCount = 0
	}
}

// rxDetectSync looks for the full-band sync of the far end: two finds
// that agree.
func (m *Modem) rxDetectSync() {
	if m.rxCount >= 4 && m.rxCount%2 == 0 {
		before := m.win
		if m.acquire(&m.full, m.kprobe-2, m.kprobe+2) {
			d := mod(m.win-m.detectAt+int64(m.s/2), int64(m.s)) - int64(m.s/2)
			if m.detectHits > 0 && d >= -3 && d <= 3 {
				m.detectHits++
			} else {
				m.detectHits = 1
			}
			m.detectAt = m.win
			m.detectLast = m.rxCount
			if m.cfg.Calling && m.detectHits == 1 {
				m.txSet(txSilent, 0)
			}
		} else {
			m.win = before
			m.detectHits = 0
		}
		if m.detectHits >= 2 {
			m.logf("sync found")
			m.rxState = rxTrain
			m.rxCount = 0
			m.segs = 0
			m.accN = 0
			clear(m.sigAcc)
			clear(m.noiseAcc)
		}
	}
	if !m.cfg.Calling && m.rxCount > 600 {
		m.retrain("no sync from the caller")
	}
	// The probe of the caller again if what it found went away.
	if m.cfg.Calling && m.txState == txSilent && m.rxCount-m.detectLast > 60 {
		m.txSet(txProbe, 0)
	}
}

// measureEcho finds our own full-band sync (sent from echoTx0 on)
// where we hear it: its delay, modulo a symbol.
func (m *Modem) measureEcho() {
	keep := m.win
	if m.echoTx0 >= 0 && m.acquire(&m.full, m.kprobe-2, m.kprobe+2) {
		start := m.win - int64(m.cp) + int64(m.adv)
		m.echo = mod(start-m.echoTx0, int64(m.s))
		m.logf("echo: %d samples (modulo a symbol)", m.echo)
	} else {
		m.echo = 0
		if m.cfg.Calling {
			m.echo = -1
		}
		m.logf("echo: not found")
	}
	m.win = keep
}

// acquire finds the window that best holds a symbol of the known kind
// on the tones of l (except those from maskLo to maskHi) in what the
// receiver has. It sets win to the next such window, with the main path
// of the channel adv into it, and tells that a sync symbol is there at
// all.
//
//   - l: the band of the sync.
//   - maskLo, maskHi: the tones left out (the probe's).
func (m *Modem) acquire(l *Loading, maskLo, maskHi int) bool {
	first := m.rxNext - int64(m.n) - int64(m.s)
	if first < 0 {
		return false
	}
	y := m.ybuf
	// The peak of the main path is as wide as the band is narrow.
	tones := 0
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] != 0 {
			tones++
		}
	}
	wide := min(max(m.n/(2*max(tones, 1)), 2), 32)
	var bestQ float32
	var bestP int64
	bestM := 0
	for p := first; p <= m.rxNext-int64(m.n); p += 16 {
		m.window(p, y)
		for k := range m.n {
			on := k < m.n/2 && k >= l.Lo && k < l.Hi && l.Code[k] != 0 && !(k >= maskLo && k <= maskHi)
			if on {
				y[k] *= conj(m.xsync[k])
			} else {
				y[k] = 0
			}
		}
		m.fft.Inverse(y)
		var tot, mx float32
		mi := 0
		for i, v := range y {
			e := norm(v)
			tot += e
			if e > mx {
				mx, mi = e, i
			}
		}
		var pk float32
		for d := -wide; d <= wide; d++ {
			pk += norm(y[mod(int64(mi+d), int64(m.n))])
		}
		var q float32
		if tot > 0 {
			q = pk / tot
		}
		if q > bestQ {
			bestQ, bestP, bestM = q, p, mi
		}
	}
	if bestQ < 0.3 {
		return false
	}
	d := mod(int64(bestM-m.adv+m.n/2), int64(m.n)) - int64(m.n/2)
	w := bestP + d
	for w+int64(m.n) <= m.rxNext {
		w += int64(m.s)
	}
	for w-int64(m.s)+int64(m.n) > m.rxNext {
		w -= int64(m.s)
	}
	m.win = w
	return true
}

// conj returns the complex conjugate of z.
func conj(z complex64) complex64 { return complex(real(z), -imag(z)) }

// track runs the timing loop on the tones of l (its pilots alone, or
// all the tones that it uses, all with the points of the sync symbol
// times sign): the slope of their phases against H X. The phases of y
// are then less that slope and their mean.
//
//   - y: the FFT of the window.
//   - l: the loading.
//   - pilotsOnly: only the pilots carry the sync symbol (data).
//   - sign: 1 for the sync symbol, -1 for the segue.
func (m *Modem) track(y []complex64, l *Loading, pilotsOnly bool, sign float32) {
	var sw, sk, sp, skk, skp float64
	for k := l.Lo; k < l.Hi; k++ {
		c := l.Code[k]
		if c == 0 || (pilotsOnly && c != Pilot) {
			continue
		}
		hx := m.h[k] * m.xsync[k] * complex(l.Gain[k]*sign, 0)
		e := y[k] * conj(hx)
		w := float64(norm(hx))
		ph := math.Atan2(float64(imag(e)), float64(real(e)))
		fk := float64(k)
		sw += w
		sk += w * fk
		sp += w * ph
		skk += w * fk * fk
		skp += w * fk * ph
	}
	if sw <= 0 {
		return
	}
	den := sw*skk - sk*sk
	if den <= 0 {
		return
	}
	slope := (sw*skp - sk*sp) / den
	theta := (sp - slope*sk) / sw
	e := min(max(-slope*float64(m.n)/(2*math.Pi), -2), 2)
	// Known symbols on all tones: a fast loop. Pilots alone (data): a
	// slow one, the clock is found already (and its noise is less in
	// the rate of the window, which our own echo would feel).
	if pilotsOnly {
		m.clk.Loop(float64(m.rxNext), e, m.s, 0.05, 0.002)
	} else {
		m.clk.Loop(float64(m.rxNext), e, m.s, 0.3, 0.05)
	}
	// The lateness of this window taken out of it: the decisions, the
	// estimate of the channel and the SNR without the lag of the loop.
	for k := range m.n / 2 {
		y[k] *= polar(-(theta + slope*float64(k)))
	}
}

// rxKnown takes a window of known symbols on the tones of l (the sync
// symbol, or its negative, the segue): the channel (the first 4
// averaged, then followed), the timing, the SNR from snrFrom on when
// train, and two segues in a row: the next phase.
//
//   - y: the FFT of the window.
//   - l: the loading of the sync.
//   - train: measure the SNR (the full-band sync).
func (m *Modem) rxKnown(y []complex64, l *Loading, train bool) {
	xAt := func(k int) complex64 { return m.xsync[k] * complex(l.Gain[k], 0) }
	if m.rxCount <= 4 {
		for k := l.Lo; k < l.Hi; k++ {
			if l.Code[k] == 0 {
				continue
			}
			v := y[k] / xAt(k)
			if m.rxCount == 1 {
				m.h[k] = v
			} else {
				m.h[k] += (v - m.h[k]) / complex(float32(m.rxCount), 0)
			}
		}
		return
	}
	rho := m.knownCorr(y, l)
	sign := float32(1)
	if rho < 0 {
		sign = -1
	}
	m.track(y, l, false, sign)
	acc := train && m.rxCount >= snrFrom && sign > 0
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] == 0 {
			continue
		}
		v := complex(sign, 0) * y[k] / xAt(k)
		h := &m.h[k]
		if acc {
			m.sigAcc[k] += float64(norm(*h))
			m.noiseAcc[k] += float64(norm(v - *h))
		}
		*h += (v - *h) * 0.0625
	}
	if acc {
		m.accN++
	}
	if rho < -0.5 {
		m.segs++
	} else {
		m.segs = 0
		if rho < 0.3 {
			m.lost++
		} else {
			m.lost = 0
		}
		if m.lost > 16 {
			m.retrain("sync lost in the start-up")
			return
		}
	}
	if m.segs < 2 {
		return
	}
	m.segs = 0
	m.lost = 0
	switch m.rxState {
	case rxTrain:
		m.segueTrain()
	case rxTrain2:
		m.logf("segue: messages")
		m.rxState = rxMsg
		m.rxCount = 0
		m.frameRxSym = 0
		m.frameSoft = m.frameSoft[:0]
	}
}

// segueTrain ends the full-band sync of the far end: the SNR of each
// tone from it. The caller then sends its own full-band sync; the
// answerer aligns its symbols with those of the caller and sends its
// sync on its message band, then its SNR frames.
func (m *Modem) segueTrain() {
	mean, n := 0.0, 0
	for k := m.klo; k < m.khi; k++ {
		var db float32
		if m.accN > 0 {
			db = float32(10 * math.Log10(m.sigAcc[k]/(m.noiseAcc[k]+1e-9)))
		}
		m.snrRx[k] = db
		mean += float64(db)
		n++
	}
	m.logf("segue: SNR measured over %d symbols, mean %.1f dB, clock %+.1f ppm",
		m.accN, mean/float64(max(n, 1)), m.ClockPPM())
	if m.cfg.Calling {
		// Our turn: the full-band sync, then the idle symbols of the
		// default band; the sync of the answerer to find on its band,
		// on our clock (it follows ours).
		m.txSet(txSync, lSync)
		m.txBand = &m.full
		m.txAfterSeg = txIdle
		m.echoTx0 = -1
		m.clk.SetPPM(float64(m.rxNext), 0, m.s)
		m.rxState = rxDetect2
		m.rxCount = -(lSync + 2)
		return
	}
	// The sync of the caller is over: on its clock, our symbols aligned
	// with its symbols at our receiver.
	farStart := m.win - int64(m.cp) + int64(m.adv)
	m.txGrid = mod(farStart-max(m.echo, 0), int64(m.s))
	m.align = true
	m.txSet(txSync, lSync2)
	m.txBand = &m.msgTx
	m.txAfterSeg = txMsg
	m.txMsg = msgSNR
	m.rxState = rxTrain2
	m.rxCount = 100
}

// knownCorr returns Re sum y conj(H X) / sum |H X|^2 on the tones of l
// (X at their gains): about 1 for the sync symbol, -1 for the segue.
func (m *Modem) knownCorr(y []complex64, l *Loading) float32 {
	var c, p float32
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] == 0 {
			continue
		}
		hx := m.h[k] * m.xsync[k] * complex(l.Gain[k], 0)
		c += real(y[k] * conj(hx))
		p += norm(hx)
	}
	if p > 0 {
		return c / p
	}
	return 0
}

// pilotCorr follows the channel on the pilots of l and returns their
// correlation with the sync symbol (about 1 while in sync).
//
//   - y: the FFT of the window.
//   - l: the loading.
//   - mu: the step of the channel's estimate.
func (m *Modem) pilotCorr(y []complex64, l *Loading, mu float32) float32 {
	var pc, pp float32
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] != Pilot {
			continue
		}
		g := complex(l.Gain[k], 0)
		hx := m.h[k] * m.xsync[k] * g
		pc += real(y[k] * conj(hx))
		pp += norm(hx)
		v := y[k] / (m.xsync[k] * g)
		m.h[k] += (v - m.h[k]) * complex(mu, 0)
	}
	if pp > 0 {
		return pc / pp
	}
	return 0
}

// rxMessage takes a window of the frames of the far end: the timing on
// the pilots, the copies of each bit weighed by the SNR of their tones,
// and the bits of a frame once its last symbol is in.
//
//   - y: the FFT of the window.
func (m *Modem) rxMessage(y []complex64) {
	l := &m.msgRx
	m.track(y, l, true, 1)
	// (In the message bands the pilots have gain 1.)
	if rho := m.pilotCorr(y, l, 0.0625); rho < 0.3 {
		m.lost++
	} else {
		m.lost = 0
	}
	if m.lost >= 16 {
		m.retrain("pilots lost in the messages")
		return
	}
	slot := m.slot[:0]
	for k := l.Lo; k < l.Hi; k++ {
		if l.Code[k] != 2 {
			continue
		}
		h := &m.h[k]
		z := y[k] / *h
		w := float32(math.Pow(10, float64(min(m.snrRx[k], 40))/10))
		slot = append(slot, real(z)*w, imag(z)*w)
		// The channel followed on the decisions.
		d := complex64(complex(float32(qpsk), float32(qpsk)))
		if real(z) < 0 {
			d = complex(-qpsk, imag(d))
		}
		if imag(z) < 0 {
			d = complex(real(d), -qpsk)
		}
		*h += (y[k]/d - *h) * 0.03
	}
	m.slot = slot
	per := len(slot) / m.repRx
	for i := range per {
		var s float32
		for r := range m.repRx {
			s += slot[i+r*per]
		}
		m.frameSoft = append(m.frameSoft, s)
	}
	if m.frameRxSym++; m.frameRxSym < m.frameSymsRx {
		return
	}
	f := make([]byte, len(m.frameSoft)/8)
	for i := range len(f) * 8 {
		if (m.frameSoft[i] < 0) != (m.whiten[i%len(m.whiten)] != 0) {
			f[i/8] |= 1 << (i % 8)
		}
	}
	m.frameSoft = m.frameSoft[:0]
	m.frameRxSym = 0
	m.rxFrame(f)
	if m.farGoLeft > 0 {
		if m.farGoLeft--; m.farGoLeft == 0 {
			m.logf("the far end switches to the plan")
			m.rxState = rxSync3
			m.rxCount = 0
			// The symbols of the answerer that much later from now on.
			if m.cfg.Calling {
				m.win += int64(m.shift)
			}
		}
	}
}

// rxFrame takes a frame of the far end, its CRC checked.
//
//   - f: the octets of the frame.
func (m *Modem) rxFrame(f []byte) {
	pay := m.framePayRx
	if len(f) < 3+pay+4 {
		return
	}
	crc := uint32(f[3+pay]) | uint32(f[4+pay])<<8 | uint32(f[5+pay])<<16 | uint32(f[6+pay])<<24
	if crc32.ChecksumIEEE(f[:3+pay]) != crc {
		m.logf("frame: bad CRC")
		return
	}
	n := int(f[1]) | int(f[2])<<8
	if n > pay {
		return
	}
	p := f[3 : 3+n]
	switch f[0] {
	case msgSNR:
		if !m.cfg.Calling || m.planOK || n != m.khi-m.klo {
			break
		}
		for k := m.klo; k < m.khi; k++ {
			m.snrFar[k] = float32(p[k-m.klo]) / 2
		}
		m.makePlan()
		m.planOK = true
	case msgPlan:
		if m.cfg.Calling || m.planOK {
			break
		}
		if m.planFrom(p) {
			m.planOK = true
			m.goLeft = 2
		}
	case msgGo:
		if n < 1 || !m.planOK || m.farGoLeft != 0 {
			break
		}
		m.logf("GO %d from the far end", p[0])
		m.farGoLeft = int(p[0])
		if m.cfg.Calling && m.goLeft == 0 {
			m.goLeft = 2
		}
	}
}

// startDataRx goes to data on the band of the plan: the side of the
// receiver.
func (m *Modem) startDataRx() {
	m.rxState = rxData
	m.rxCount = 0
	m.rxData = true
	m.depthRx = m.depthFor(&m.rx)
	m.rxOctets = m.rxOctets[:0]
	m.rxAcc, m.rxAccN = 0, 0
	m.dscr = 0
	clear(m.cwHist)
	s, n := 0.0, 0
	for k := m.rx.Lo; k < m.rx.Hi; k++ {
		if c := m.rx.Code[k]; c != 0 && c != Pilot {
			s += float64(m.snrRx[k])
			n++
		}
	}
	m.snrDB = 0
	if n > 0 {
		m.snrDB = float32(s / float64(n))
	}
	m.logf("receiving data: %d bit/s, interleaver %d; clock %+.1f ppm", m.RxRate(), m.depthRx, m.ClockPPM())
	if m.txData {
		m.state = Data
	}
}

// rxDataSymbol takes a data window: the timing on the pilots, each tone
// sliced (the channel followed on the decisions), the bits to octets,
// codewords and the octets for the sink. A loss of sync (the pilots,
// the codewords) retrains.
//
//   - y: the FFT of the window.
func (m *Modem) rxDataSymbol(y []complex64) {
	l := &m.rx
	m.track(y, l, true, 1)
	rho := m.pilotCorr(y, l, 0.03)
	for k := l.Lo; k < l.Hi; k++ {
		c := l.Code[k]
		if c == 0 || c == Pilot {
			continue
		}
		g := complex(l.Gain[k], 0)
		h := &m.h[k]
		z := y[k] / (*h * g)
		bits := QamSlice(int(c), z)
		d := QamMap(int(c), bits)
		if norm(d) > 0.04 {
			*h += (y[k]/(d*g) - *h) * 0.01
		}
		ev := &m.errPow[k]
		if m.rxCount == 1 {
			*ev = norm(z - d)
		} else {
			*ev += (norm(z-d) - *ev) * 0.01
		}
		for i := range int(c) {
			m.rxAcc |= (bits >> i & 1) << m.rxAccN
			if m.rxAccN++; m.rxAccN == 8 {
				m.rxOctets = append(m.rxOctets, byte(m.rxAcc))
				m.rxAcc, m.rxAccN = 0, 0
			}
		}
	}
	if m.rxCount%1000 == 200 {
		m.logDataSNR(l)
	}
	if rho < 0.3 {
		m.lost++
	} else {
		m.lost = 0
	}
	if m.lost >= 8 {
		m.retrain("pilots lost")
		return
	}
	m.rxCodewords()
}

// logDataSNR sets the SNR in data from the decisions of the tones, and
// logs it with the worst tone and the codewords.
//
//   - l: the receive loading.
func (m *Modem) logDataSNR(l *Loading) {
	sum, n, worst := 0.0, 0, 0
	wdb := float32(100)
	for k := l.Lo; k < l.Hi; k++ {
		c := l.Code[k]
		if c == 0 || c == Pilot {
			continue
		}
		db := float32(-10 * math.Log10(float64(m.errPow[k]+1e-9)))
		sum += float64(db)
		n++
		if db < wdb {
			wdb, worst = db, k
		}
	}
	m.snrDB = 0
	if n > 0 {
		m.snrDB = float32(sum / float64(n))
	}
	m.logf("data: SNR %.1f dB, the worst tone %d at %.1f dB (needs %.1f); codewords %d, %d corrected, %d failed",
		m.snrDB, worst, wdb, 10*math.Log10(float64(snrNeeded(int(l.Code[worst])))),
		m.cwTotal, m.cwFixed, m.cwFailed)
}

// rxCodewords takes the blocks of interleaved codewords that are in:
// each codeword corrected, descrambled and given to the sink. Half of
// the last 32 codewords failed retrains.
func (m *Modem) rxCodewords() {
	block := m.depthRx * rsN
	for len(m.rxOctets) >= block {
		fails := 0
		for j := range m.depthRx {
			cw := m.cw[:]
			for i := range cw {
				cw[i] = m.rxOctets[i*m.depthRx+j]
			}
			r := m.rsc.Decode(cw, nil)
			m.cwTotal++
			switch {
			case r < 0:
				m.cwFailed++
				fails++
			case r > 0:
				m.cwFixed++
			}
			m.cwHist[m.cwHistPos%len(m.cwHist)] = r < 0
			m.cwHistPos++
			for i := range m.out {
				var o byte
				for b := range 8 {
					o |= byte(descramble(&m.dscr, int(cw[i]>>b&1)) << b)
				}
				m.out[i] = o
			}
			if m.sink != nil {
				m.sink(m.out[:])
			}
		}
		m.rxOctets = m.rxOctets[:copy(m.rxOctets, m.rxOctets[block:])]
		bad := 0
		for _, f := range m.cwHist {
			if f {
				bad++
			}
		}
		if fails > 0 && bad >= 16 {
			m.retrain("codewords failing")
			return
		}
	}
}
