// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"github.com/D-Modem/dmodem-go/internal/hooks"
	"github.com/D-Modem/dmodem-go/v34"
)

// Modem-on-hold of V.92 (9.10/V.92), as V34Moh of dsp/dp_v34.cpp: the
// remote's MH sequences and our answers to them, and our own request.
//
// A modem asks for a hold as it starts a retrain: its tone, then MHreq
// on the control channel in place of the reversal. The other modem
// answers with MHack (and the time T1 it grants, Table 33/V.92) or
// MHnack. On hold, the held modem sends ANSam until the other comes back
// with V.8 as the call modem, or T1 ends the call. After an MHnack the
// asking modem sends MHfrr (a fast reconnect: phase 1 again) or MHcda
// (a cleardown).

// The MH sequences (Table 32/V.92).
const (
	mhReq  = 0x3
	mhAck  = 0x5
	mhNack = 0x7
	mhClrd = 0x9
	mhCDA  = 0xB
	mhFRR  = 0xD
)

// mhLen is the length of an MH sequence up to the end of its CRC.
const mhLen = 36

// mohPart is the state of modem-on-hold.
type mohPart struct {
	v92    bool // V.92 is offered (as the digital modem)
	v92On  bool // and the analogue modem's INFO0a has it too
	mohT1  int  // the T1 code that we grant, 0: we deny a hold
	evMH   bool // an MH sequence came in
	mhSig  int
	mhInfo int
	mhSeen int // when
	// mohResp is our answer to the remote's sequence; mohDrop ends the
	// call after its MHcda that follows our MHnack.
	mohResp int
	mohDrop bool
	// mohAckEnd is the end of our first MHack (-1: not yet): T1
	// counts from it.
	mohAckEnd int
	// mohEnd is when the hold ends the call (0: not on hold, -1: no
	// limit).
	mohEnd int
	// Our own request: MHreq, then MHfrr or MHcda; how long we hold
	// the remote, and the T1 code of its MHack.
	mohReq     int
	mohReqHold int
	mohReqT1   int
	mohReqAt   int // test: ours this far into the data mode (0: none)
	mohReqN    int
	mohPoll    int // samples since the pump last looked at Runtime.MohReq
	linkPoll   int // the same for Runtime.LinkReq
	mohAns     int // mohBack: samples of the remote's ANSam
	// mohBacked: we took the remote back from our hold (no quick
	// connect then); until the data mode
	mohBacked bool
}

// mohInit sets the part up when the pump is made.
func (p *v34Pump) mohInit(cfg *Config) {
	p.v92 = cfg.ID == V92
	p.mohT1 = p.rt.MohT1
	if p.mohT1 < 0 || p.mohT1 > 13 {
		p.mohT1 = 5
	}
	p.mohAckEnd = -1
	p.mohReqAt = p.ms(hooks.V92MohReqMs)
	p.mohReqHold = hooks.V92MohReqHold
}

// mohT1Secs returns the T1 of Table 33/V.92 in seconds (0: no limit; a
// code outside 1 to 13: 60 s).
func mohT1Secs(code int) int {
	t := [...]int{0, 10, 20, 30, 40, 60, 120, 180, 240, 360, 480, 720, 960, 0}
	if code > 0 && code < 14 {
		return t[code]
	}
	return 60
}

// mhName returns the name of an MH sequence, for the log.
func mhName(sig int) string {
	switch sig {
	case mhReq:
		return "MHreq"
	case mhAck:
		return "MHack"
	case mhNack:
		return "MHnack"
	case mhClrd:
		return "MHclrd"
	case mhCDA:
		return "MHcda"
	case mhFRR:
		return "MHfrr"
	}
	return "MH?"
}

// makeMH puts an MH sequence in cctx: fill, sync, the signal and its
// information (4 bits each, first bit first as in Table 32/V.92), CRC,
// fill.
func (p *v34Pump) makeMH(sig, info int) {
	b := v34.InfoStart(p.cctx.b[:0])
	for i := 3; i >= 0; i-- {
		b = append(b, byte(sig>>i&1))
	}
	for i := 3; i >= 0; i-- {
		b = append(b, byte(info>>i&1))
	}
	p.cctx.b = v34.InfoEnd(b)
	p.cctx.pos = 0
}

// mhCheck looks for an MH sequence in the last bits of the control
// channel (h, hn bits so far).
func (p *v34Pump) mhCheck(h *[ccHist]byte, hn int) {
	if hn < mhLen {
		return
	}
	var f [mhLen]byte
	lastBits(f[:], h, hn, mhLen)
	for i := 4; i < 12; i++ {
		if f[i] != byte(0x72>>(11-i)&1) {
			return
		}
	}
	if !v34.InfoCRCOK(f[:], 20) {
		return
	}
	p.evMH = true
	p.mhSig = int(f[12])<<3 | int(f[13])<<2 | int(f[14])<<1 | int(f[15])
	p.mhInfo = int(f[16])<<3 | int(f[17])<<2 | int(f[18])<<1 | int(f[19])
	p.mhSeen = p.total
}

// mhEvent takes an MH sequence of the remote: in a retrain (a hold
// begins so: its tone, then MH sequences in place of the reversal),
// while we answer one, or as the answer to ours.
func (p *v34Pump) mhEvent() {
	inRetrain := p.retraining && !p.prxOn &&
		(p.state == rtSilence || (p.state >= p2aInfo0 && p.state <= p2cWaitInfo1))
	if !p.connected || !(p.v92 || p.v92aOn) {
		return
	}
	if p.state == mohReq {
		// the answer to ours (Table 34/V.92)
		switch {
		case p.mohReq == mhReq && p.mhSig == mhAck:
			p.mohReqT1 = p.mhInfo
			p.logf("MHack, T1 %d s: the remote on hold for %d s", mohT1Secs(p.mhInfo), p.mohReqHold)
			// then our silence (9.10.2.1/V.92), longer than the
			// start-up of a retrain can take
			p.ccSilence()
			p.setTx(v34TxSilence)
			p.moveDeadline(1000*p.mohReqHold+60000, 0)
			p.setState(mohHeld)
		case p.mohReq == mhReq && p.mhSig == mhNack:
			// denied: a fast reconnect (or a cleardown, with a hold
			// time of 0)
			p.mohReq = mhFRR
			if p.mohReqHold == 0 {
				p.mohReq = mhCDA
			}
			p.logf("MHnack: %s", mhName(p.mohReq))
			p.makeMH(p.mohReq, p.mohReq)
			p.ccSend()
			p.count = 0
		}
		return
	}
	if !inRetrain && p.state != mohResp {
		return
	}
	switch p.mhSig {
	case mhReq:
		if p.state == mohResp {
			break
		}
		if p.mohT1 != 0 {
			p.mohRespond(mhAck)
		} else {
			p.mohRespond(mhNack)
		}
	case mhClrd:
		if p.state != mohResp || p.mohResp != mhCDA {
			p.mohRespond(mhCDA)
		}
	case mhFRR:
		// its fast reconnect: ANSam, phase 1 (9.10.2.3/V.92)
		if p.state != mohResp || p.mohResp == mhNack {
			p.logf("MHfrr: fast reconnect")
			p.mohHold(10)
		}
	case mhCDA:
		// after our MHnack it would rather clear down
		if p.state == mohResp && p.mohResp == mhNack {
			p.logf("MHcda: cleardown")
			p.mohDrop = true
		}
	}
}

// mohRespond answers the remote's MH sequence with sig (MHack with our
// T1 code, MHnack or MHcda), repeated in mohResp.
func (p *v34Pump) mohRespond(sig int) {
	extra := ""
	if sig == mhAck {
		extra = " (on hold)"
	}
	p.logf("%s: %s%s", mhName(p.mhSig), mhName(sig), extra)
	p.mohResp = sig
	p.mohDrop = false
	p.mohAckEnd = -1
	p.makeMH(sig, p.mohInfoOf(sig))
	p.ccSend()
	p.rtBlocks, p.rtHeard, p.quietBlocks = 0, false, 0
	p.setState(mohResp)
}

// mohInfoOf returns the information of our answer sig: our T1 code for
// MHack, else the signal again.
func (p *v34Pump) mohInfoOf(sig int) int {
	if sig == mhAck {
		return p.mohT1
	}
	return sig
}

// v8Restart starts phase 1 from scratch (9.10.2.1/V.92: what earlier
// phase 1 signals said does not count).
//
//   - caller: we are the call modem now.
func (p *v34Pump) v8Restart(caller bool) {
	p.caller = caller
	p.opts.caller = caller
	p.pcm, p.v90aOn, p.v92aOn = false, false, false
	p.dp = 0
	p.ok, p.cj, p.sync = false, false, false
	p.bits, p.zeros = 0, 0
	p.rx, p.last, p.remote = p.rx[:0], p.last[:0], p.remote[:0]
	p.evQC, p.qcN, p.qcDone = false, -1, false
	p.aaBlocks = 0
	p.ansPeak, p.ansGone = 0, 0
	p.ccSilence()
	p.cctx.pos = len(p.cctx.b)
	if caller {
		// CM on V.21's channel 1, JM on 2
		p.v21.Init(v8JMLow, v8JMHigh, v8FskBaud, v34Srate)
	} else {
		p.v21.Init(v8CMLow, v8CMHigh, v8FskBaud, v34Srate)
	}
}

// mohHold puts us on hold (or does a fast reconnect): ANSam, and phase 1
// as the answer modem when the remote comes back, or the end of the
// call after secs (0: no limit).
func (p *v34Pump) mohHold(secs int) {
	// T1 from the end of our first MHack (9.10.2.1/V.92)
	from := p.total
	if p.mohResp == mhAck && p.mohAckEnd >= 0 {
		from = p.mohAckEnd
	}
	p.logf("on hold, ANSam for %d s, from %d ms ago", secs, (p.total-from)*1000/v34Srate)
	p.mohEnd = -1
	limit := 86400 * v34Srate
	if secs != 0 {
		p.mohEnd = from + secs*v34Srate
		limit = p.mohEnd - p.total
	}
	p.v8Restart(false)
	p.sign = 1
	p.setTx(v34TxAnsam)
	// the start-up after it as after a retrain
	p.moveDeadline(60000, limit)
	p.setState(v8aAnsam)
}

// mohBack takes the remote back from our hold (after its MHack to our
// MHreq): phase 1 from scratch as the call modem, once its ANSam is
// there.
func (p *v34Pump) mohBack() {
	p.logf("taking the remote back from hold")
	p.mohBacked = true
	p.v8Restart(true)
	p.setTx(v34TxSilence)
	p.mohAns = 0
	p.moveDeadline(90000, 0)
	p.setState(mohBackState)
}

// mohRequest asks for a hold of ours (9.10.2.1/V.92): out of data mode
// as for a retrain, tone B, then MHreq; the remote on hold for holdSecs
// (at most its T1) if it grants it.
func (p *v34Pump) mohRequest(holdSecs int) {
	p.retrain("modem-on-hold request")
	p.mohReq = mhReq
	p.mohReqHold = holdSecs
	p.mohReqT1 = 0
	p.ccTone()
	p.setState(mohReq)
}

// linkReqPoll starts the retrain or the rate renegotiation that the
// modem asks for (Runtime.LinkReq), looked for once a block in the data
// mode, as the request of a hold is. A retrain goes from any data mode
// (11.4/V.34, 9.5.2/V.90). A renegotiation is that of V.34 or V.90 (the
// most that we receive from the error of the data mode, within the
// highest rate), the upstream one of V.92 as the digital modem, or that
// of V.90 as the analogue modem.
func (p *v34Pump) linkReqPoll() {
	if p.linkPoll++; p.linkPoll < 160 {
		return
	}
	p.linkPoll = 0
	r := p.rt.LinkReq
	if !p.connected || p.retraining || p.renegotiating || (r != 1 && r != 2) ||
		(p.state != v34Data && p.state != v92Run && p.state != v90aData) {
		return
	}
	p.rt.LinkReq = 0
	const why = "the DTE's"
	switch {
	case r == 1:
		p.retrain(why)
	case p.state == v92Run:
		p.logf("V.92 renegotiation (%s)", why)
		p.v92u.RnReq = true
	case p.state == v90aData:
		p.v90aReneg(2, why)
	default:
		n := max(min(p.renegRate(0), p.rateCap()), p.rateFloor())
		if p.pcmTx {
			p.v90Renegotiate(why, n, false)
		} else {
			p.renegotiate(why, n)
		}
	}
}

// mohReqTest starts our own request: the DTE's (+PMHR), which the pump
// looks for once a block, or a test's (hooks.V92MohReqMs into the data
// mode).
func (p *v34Pump) mohReqTest() {
	inData := p.connected && (p.v92 || p.v92aOn) && !p.retraining &&
		(p.state == v34Data || p.state == v92Run || p.state == v90aData)
	if p.mohPoll++; p.mohPoll >= 160 {
		p.mohPoll = 0
		if inData && p.rt.MohReq > 0 {
			secs := p.rt.MohReq
			p.rt.MohReq = 0
			p.mohRequest(secs)
			return
		}
	}
	if p.mohReqAt == 0 || !p.connected || !(p.v92 || p.v92aOn) || p.retraining ||
		(p.state != v34Data && p.state != v92Run && p.state != v90aData) {
		return
	}
	if p.mohReqN++; p.mohReqN >= p.mohReqAt {
		p.mohReqAt = 0
		p.mohRequest(p.mohReqHold)
	}
}

// mohStep runs one sample of the states of modem-on-hold.
//
//   - c: the samples in the state.
func (p *v34Pump) mohStep(c int) Status {
	switch p.state {
	case mohReq:
		return p.mohReqStep(c)
	case mohHeld:
		// silent until we take the remote back, within its T1: it
		// sends ANSam meanwhile
		t1 := mohT1Secs(p.mohReqT1)
		if c >= p.ms(1000*p.mohReqHold) || (t1 != 0 && p.mohReqT1 != 13 && c >= p.ms(1000*t1-2000)) {
			p.mohBack()
		}
	case mohBackState:
		// its ANSam there 200 ms: V.8 as the call modem; none in 5 s:
		// it has gone (it sends ANSam all through its T1)
		p.mohAns = count(p.ansPeak > 300 && p.ansGone == 0, p.mohAns)
		switch {
		case p.mohAns >= p.ms(200):
			p.logf("back from hold: ANSam, V.8 as the call modem")
			p.ansPeak = 0
			p.envSum, p.env15Re, p.env15Im, p.envCos, p.envSin, p.envN = 0, 0, 0, 0, 0, 0
			p.ansAt = p.total - p.ms(200)
			p.setState(v8cListen)
		case c >= p.ms(5000):
			p.fail = "back from hold: no ANSam"
			return Error
		}
	case mohResp:
		return p.mohRespStep(c)
	}
	return OK
}

// mohReqStep runs one sample of our request: tone B for 600 ms, then
// the sequence, repeated until the answer (9.10.1.1/V.92).
func (p *v34Pump) mohReqStep(c int) Status {
	if c >= p.ms(600) && !p.ccBusy() {
		p.makeMH(p.mohReq, p.mohReq)
		p.ccSend()
	}
	switch {
	case p.mohReq == mhReq:
		// The remote took our tone for a retrain's: its tone reversed,
		// or its INFO0a. That retrain then, at once.
		if !p.rtHeard {
			// (one before its tone is the data's end)
			p.evRev = false
		}
		if p.evRev || p.rtInfo0 == 1 {
			p.logf("the remote retrains instead of answering MHreq")
			p.mohReq = 0
			if p.caller {
				p.setState(p2cB)
			} else {
				p.setState(p2aA)
			}
			p.ccTone()
			return OK
		}
		// none in 2 s and a round trip: a retrain
		if c >= p.ms(600+2000)+p.rtd {
			return p.retrain("no answer to MHreq")
		}
	case p.mohReq == mhCDA:
		if c >= p.ms(500) {
			p.fail = "cleared down"
			return Error
		}
	case c >= p.ms(300):
		// MHfrr: then ANSam (9.10.2.3/V.92), phase 1 as the answer
		// modem
		p.mohResp = mhNack
		p.mohHold(10)
	}
	return OK
}

// mohRespStep runs one sample of our answer to the remote's sequence,
// repeated back to back (9.10.1/V.92).
func (p *v34Pump) mohRespStep(c int) Status {
	if !p.ccBusy() {
		if p.mohResp == mhAck && p.mohAckEnd < 0 {
			p.mohAckEnd = p.total
		}
		p.makeMH(p.mohResp, p.mohInfoOf(p.mohResp))
		p.ccSend()
	}
	if p.mohDrop {
		p.fail = "MHcda"
		return Error
	}
	switch p.mohResp {
	case mhAck:
		// then its tone for 100 ms or silence for 2 s: on hold
		// (9.10.2.1/V.92)
		switch {
		case p.rtBlocks >= 15 || p.quietBlocks >= 300:
			if p.mohT1 == 13 {
				p.mohHold(0)
			} else {
				p.mohHold(mohT1Secs(p.mohT1))
			}
		case p.total-p.mhSeen >= p.ms(35000):
			p.fail = "on hold: nothing after MHack"
			return Error
		}
	case mhCDA:
		// until its tone, silence, or no MHclrd for 200 ms
		if p.rtBlocks >= 15 || p.quietBlocks >= 30 || p.total-p.mhSeen >= p.ms(200) {
			p.fail = "cleared down"
			return Error
		}
	case mhNack:
		// MHcda or MHfrr within 10 s
		if c >= p.ms(12000) {
			p.fail = "nothing after MHnack"
			return Error
		}
	}
	return OK
}
