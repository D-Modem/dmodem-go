// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"github.com/D-Modem/dmodem-go/fax/jbig"
	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t434"
	"github.com/D-Modem/dmodem-go/link"
)

// Error correction mode (T.30 Annex A, T.4 Annex A): the page goes in
// blocks of up to 256 HDLC frames (FCD) on the fast modulation, each
// block followed by RCP and then PPS on V.21. The receiver answers MCF
// if all frames came, else PPR with a map of those to send again.

/*
 * sending
 */

// startECMPage codes the page (MMR, MR or MH, the bits of each octet
// in line order) and sends its first block.
func (m *Machine) startECMPage() {
	if m.cfg.Host && m.page == nil && !m.hostPage(m.startECMPage) {
		return
	}
	if m.bft {
		// T.434: the BINARY-DATA message as it is
		m.ecmDoc = m.page.File
		m.startECMDoc()
		return
	}
	if m.colourCoded() {
		m.ecmDoc = m.colourDoc()
		m.startECMDoc()
		return
	}
	if m.t85 {
		// T.85: the octets of the BIE as they are (its bit order is
		// the order of the frames)
		m.ecmDoc = jbig.EncodePage(m.page, jbig.T85())
		m.startECMDoc()
		return
	}
	var b t4.Bits
	switch {
	case m.mmr:
		m.page.EncodeMMR(&b, m.unc)
	case m.mr:
		k := 2
		if m.fine {
			k = 4
		}
		m.page.EncodeMR(&b, k, 0, false, true, m.unc)
	default:
		m.page.EncodeMH(&b, 0, false, true)
	}
	// The frames carry the first bit of an octet in its lowest bit.
	m.ecmDoc = make([]byte, (b.N+7)/8)
	for k := range b.N {
		if b.Get(k) != 0 {
			m.ecmDoc[k/8] |= 1 << (k % 8)
		}
	}
	m.startECMDoc()
}

// startECMDoc sends the first block of the coded page in ecmDoc.
func (m *Machine) startECMDoc() {
	m.ecmDocPos = 0
	m.ecmBlock = 0
	m.log("t30: page %d: %d rows, %d octets in ECM", m.pages+1, m.page.Rows, len(m.ecmDoc))
	m.startECMBlock()
}

// startECMBlock starts the next block of the page from ecmDocPos: up
// to 256 frames, all of them to send.
func (m *Machine) startECMBlock() {
	left := len(m.ecmDoc) - m.ecmDocPos
	n := min(max((left+m.ecmSize-1)/m.ecmSize, 1), ecmFrames)
	m.ecmFrames = n
	m.ecmLast = m.ecmDocPos+n*m.ecmSize >= len(m.ecmDoc)
	m.ecmSend = [32]byte{}
	for k := range n {
		m.ecmSend[k/8] |= 1 << (k % 8)
	}
	m.pprCount, m.rnrCount = 0, 0
	m.ecmEOR = false
	m.sendECMBurst()
}

// nextECMFrame gives the HDLC transmitter its next ECM frame: an FCD
// still to send, else RCP three times (T.4 A.1); -1 after them.
func (m *Machine) nextECMFrame(buf []byte) int {
	for m.etxFrame < m.ecmFrames && m.ecmSend[m.etxFrame/8]>>(m.etxFrame%8)&1 == 0 {
		m.etxFrame++
	}
	if m.etxFrame < m.ecmFrames {
		at := m.ecmDocPos + m.etxFrame*m.ecmSize
		buf[0], buf[1], buf[2], buf[3] = hdlcAddr, hdlcCtrl, fcfFCD, byte(m.etxFrame)
		// The last frame is padded to the size, as most receivers
		// expect; the last of a file is short (T.4 B.6: no pad
		// octets).
		d := buf[4 : 4+m.ecmSize]
		clear(d)
		n := 0
		if at < len(m.ecmDoc) {
			n = copy(d, m.ecmDoc[at:])
		}
		m.etxFrame++
		if m.bft && n > 0 {
			return 4 + n
		}
		return 4 + m.ecmSize
	}
	if m.etxRCP < 3 {
		buf[0], buf[1], buf[2] = hdlcAddr, hdlcCtrl, fcfRCP
		m.etxRCP++
		return 3
	}
	return -1
}

// sendECMBurst sends the frames of ecmSend on the page's modulation
// (V.17: the short training, but after CTC).
func (m *Machine) sendECMBurst() {
	r := &rates[m.rateIdx]
	m.etxFrame, m.etxRCP = 0, 0
	if m.v34On {
		m.sendECMBurstV34()
		return
	}
	if m.cfg.T38 {
		m.t38Start(t38TxECM)
	} else {
		// 200 ms of flags and one more first, three after the last
		// frame.
		m.ecmTx.Start(4+ecmSize, r.bps/5/8*8+8, 3*8)
		m.tx.Init(r.mod, r.family == 2 && !m.ecmLongTrain, m.cfg.Rate, m.ecmTx.Bit)
	}
	m.ecmLongTrain = false
	m.txOn = true
	m.setState(sECMTx)
	m.log("t30: ECM page %d block %d: %d frames", m.ecmPage, m.ecmBlock, m.ecmFrames)
}

// blockCommand returns the post-message command of PPS and EOR: the
// page's at its last block, else NULL.
func (m *Machine) blockCommand() byte {
	if !m.ecmLast {
		return fcfNULL
	}
	if m.priSent {
		return byte(priOf(m.lastPost)) | m.xBit
	}
	return byte(m.lastPost) | m.xBit
}

// sendPPS sends PPS: the command after the block, the page and block
// counters, and the frames in the block less one (T.30 A.4.3).
func (m *Machine) sendPPS() {
	if m.ecmLast {
		c := m.postCommand()
		if c < 0 {
			m.hostWait(WaitPost, m.sendPPS)
			return
		}
		m.lastPost = c
		// the host's interrupt: PPS-PRI-Q, at the end of the page
		// only (T.30 A.6.1)
		if m.priReq {
			m.priSent, m.priReq = true, false
		}
	}
	m.newFrames()
	m.addFrame(fcfPPS, []byte{m.blockCommand(), byte(m.ecmPage), byte(m.ecmBlock), byte(m.ecmFrames - 1)})
	m.sendFrames(sWaitPPSResp)
}

// sendCTC sends CTC, to continue to correct at the rate now (DCS bits
// 11 to 14): the frames still missing after CTR, the first burst with
// the long training.
func (m *Machine) sendCTC() {
	m.newFrames()
	m.addFrame(fcfCTC, []byte{0, byte(rates[m.rateIdx].bits << 2)})
	m.sendFrames(sWaitCTR)
}

// sendEOR sends EOR: the end of retransmission, the block's frames that
// are still missing given up, with the PPS's command. ERR comes, as MCF
// to the PPS.
func (m *Machine) sendEOR() {
	m.log("t30: EOR for block %d", m.ecmBlock)
	m.ecmEOR = true
	m.newFrames()
	m.addFrame(fcfEOR, []byte{m.blockCommand()})
	m.sendFrames(sWaitPPSResp)
}

// sendRR asks the receiver whether it is ready now (after its RNR).
func (m *Machine) sendRR() {
	m.newFrames()
	m.addFrame(fcfRR, nil)
	m.sendFrames(sWaitPPSResp)
}

// ppsResponse handles the response to our PPS, EOR or RR.
//
//   - fcf: the response.
//   - fif: its FIF (PPR: the map of the frames to send again).
func (m *Machine) ppsResponse(fcf int, fif []byte) {
	if m.ecmLast && (fcf == fcfPIP || fcf == fcfPIN) && (m.cfg.Interrupts || m.priSent) {
		// A procedure interrupt (T.30 A.6.2): ours that it took, or
		// its own (then our PPS-PRI-Q says we take it).
		f := []byte{byte(priOf(m.lastPost)) | m.xBit, byte(m.ecmPage), byte(m.ecmBlock), byte(m.ecmFrames - 1)}
		m.interrupt = 2
		m.tries, m.rnrCount = 0, 0
		if fcf == fcfPIP {
			// (the page went; EvInterrupt says so)
			m.interrupt = 1
			m.pageSent()
			m.ecmPage++
			m.pageTries = 0
			m.nextPageOrEnd()
		}
		if m.priSent {
			m.priSent = false
			m.suspend()
		} else {
			m.newFrames()
			m.addFrame(fcfPPS, f)
			m.sendFrames(sPRI)
		}
		return
	}
	if fcf == fcfPIP {
		fcf = fcfMCF // (an interrupt we do not take)
	}
	if fcf == fcfERR && m.ecmEOR {
		// our EOR taken: on as after MCF, the frames that it still
		// lacks lost
		m.ecmLost = true
		fcf = fcfMCF
	}
	if fcf == fcfMCF {
		m.priSent = false
	}
	switch {
	case fcf == fcfMCF:
		m.tries, m.rnrCount = 0, 0
		m.ecmEOR = false
		if !m.ecmLast {
			// the next block of the page
			m.ecmDocPos += m.ecmFrames * m.ecmSize
			m.ecmBlock++
			m.gapThen(responseGapMs, m.startECMBlock)
			return
		}
		// the page is through
		m.pageSent()
		m.ecmPage++
		m.pageTries = 0
		m.nextPageOrEnd()
		m.hostEvent(EvPageSent, postArg(m.lastPost))
		switch m.lastPost {
		case fcfEOP:
			if m.ecmLost {
				m.sendDCN(ErrPage)
			} else {
				m.sendDCN(OK)
			}
		case fcfEOM:
			m.cng = false
			m.setState(sCNG)
			m.startTimer(t1Ms)
		default:
			m.pageSettings()
			m.gapThen(responseGapMs, m.startECMPage)
		}
	case fcf == fcfPPR && !m.ecmEOR:
		m.tries, m.rnrCount = 0, 0
		m.ecmSend = [32]byte{}
		any := false
		for k := 0; k < m.ecmFrames && k/8 < len(fif); k++ {
			if fif[k/8]>>(k%8)&1 != 0 {
				m.ecmSend[k/8] |= 1 << (k % 8)
				any = true
			}
		}
		m.log("t30: PPR %d for block %d", m.pprCount+1, m.ecmBlock)
		switch {
		case !any:
			// nothing it lacks: ask again
			m.gapThen(responseGapMs, m.sendPPS)
		case m.pprCount+1 >= ecmPPRs:
			// The fourth PPR for the block: CTC at the next rate
			// down, as after FTT; at the lowest, EOR.
			m.pprCount++
			// (on V.34, whose rate is not CTC's: EOR)
			if k := m.fallbackRate(); k >= 0 && !m.v34On {
				m.rateIdx = k
				m.gapThen(responseGapMs, m.sendCTC)
			} else {
				m.gapThen(responseGapMs, m.sendEOR)
			}
		default:
			m.pprCount++
			m.gapThen(responseGapMs, m.sendECMBurst)
		}
	case fcf == fcfRNR:
		// Not ready: ask again, until T5 (60 s from the first RNR).
		if m.rnrCount++; m.rnrCount == 1 {
			m.t5Start = m.clock
		}
		if m.clock-m.t5Start >= int64(m.ms(t5Ms)) {
			m.sendDCN(ErrNoResponse)
		} else {
			m.gapThen(1000, m.sendRR)
		}
	case fcf == fcfCRP:
		if m.ecmEOR {
			m.gapThen(responseGapMs, m.sendEOR)
		} else {
			m.gapThen(responseGapMs, m.sendPPS)
		}
	case fcf == fcfRTN || fcf == fcfPIN:
		// not an ECM receiver after all
		m.sendDCN(ErrPage)
	}
}

/*
 * receiving
 */

// startECMRx gets ready for a block of ECM frames on the fast
// modulation (V.17: the short training, but after CTC).
func (m *Machine) startECMRx() {
	m.ecmRxHdlc.Reset()
	m.ecmRCP = 0
	m.startFast(rates[m.rateIdx].family == 2 && !m.ecmLongTrain)
	m.ecmLongTrain = false
	m.setState(sRxECM)
	m.startTimer(t2Ms * 2)
}

// ecmBlockEnd handles the end of a block (its carrier went, or RCP
// came): the command follows on V.21.
func (m *Machine) ecmBlockEnd() {
	m.stopFast()
	m.setState(sWaitPPS)
	m.startTimer(t2Ms)
}

// ecmHdlcFrame takes a frame of the ECM HDLC receiver: whole octets
// with a good FCS.
func (m *Machine) ecmHdlcFrame(d []byte, whole bool) {
	if whole && len(d) >= 5 && link.FCS16(d) == link.FCS16Good {
		m.ecmFrameIn(d[:len(d)-2])
	}
}

// ecmFrameIn takes a frame off the fast modulation, its FCS checked.
func (m *Machine) ecmFrameIn(d []byte) {
	if len(d) < 3 || d[0] != hdlcAddr {
		return
	}
	switch d[2] & 0xfe {
	case fcfFCD:
		if len(d) < 5 || m.ecmRx == nil || len(d)-4 > m.ecmSize {
			return
		}
		fn := int(d[3])
		copy(m.ecmRx[fn*ecmSize:], d[4:])
		m.ecmRxLen[fn] = len(d) - 4
	case fcfRCP:
		m.ecmRCP++
	}
}

// ecmRespond sends a response, and keeps it for the sender's RR.
func (m *Machine) ecmRespond(fcf int, fif []byte, next state) {
	m.lastResp = fcf
	m.lastRespFIF = append(m.lastRespFIF[:0], fif...)
	m.lastRespNxt = next
	m.newFrames()
	m.addFrame(fcf, fif)
	m.sendFrames(next)
}

// ecmPageEnd ends the page (PPS or EOR with MPS, EOP or EOM, or their
// PRI-Q): to the page's receiver. It returns the state after our
// answer.
//
//   - fcf2: the post-page command.
//   - pri: a PRI-Q that the host answers (EvPost 3 to 5).
func (m *Machine) ecmPageEnd(fcf2 int, pri bool) state {
	came := false
	if m.rxPage != nil && m.bft {
		m.pageOK = m.bftPage()
		came = m.pageOK
		m.rxPage = nil
	} else if p := m.rxPage; p != nil {
		switch {
		case m.colourCoded():
			p = m.colourPage()
			m.rxPage = p
		case m.t85:
			p = m.jbigPage()
			m.rxPage = p
		case m.mmr:
			p = t4.NewPage(m.width, m.fine)
			p.Decode(m.docRx, t4.CompT6, 0, false, maxRows)
			m.docRx = m.docRx[:0]
			m.rxPage = p
		default:
			m.t4rx.End()
		}
		m.pageOK = p.Rows > 0 && p.BadRows*20 < p.Rows
		m.log("t30: ECM page of %d rows, %d bad", p.Rows, p.BadRows)
		came = m.pageOK
		if m.pageOK {
			m.pages++
			if m.cfg.PageReceived != nil {
				m.cfg.PageReceived(p)
			}
		}
		m.rxPage = nil
	}
	m.ecmPage++
	// (a repeated PPS for the page's last block, after our MCF got
	// lost, is page - 1, block 0: see gotPPS)
	m.ecmBlock = 0
	if came {
		arg := postArg(fcf2)
		if pri {
			arg += 3
		}
		m.hostEvent(EvPost, arg)
	}
	switch fcf2 {
	case fcfMPS, fcfPRIMPS:
		return sRxPage
	}
	// EOP or EOM: the end of the document, and of its global T.44
	// shared data (B.4)
	if m.mrcShared != nil {
		m.mrcShared.Clear()
	}
	switch fcf2 {
	case fcfEOP, fcfPRIEOP:
		m.eopAcked = true
		return sWaitDCN
	}
	return sCED // EOM: phase B again
}

// jbigPage returns the T.85 page that came, at the width of the DCS. A
// BIE cut short gives the rows so far, with one bad row.
func (m *Machine) jbigPage() *t4.Page {
	jp, r := jbig.DecodePage(m.docRx, maxRows, m.fine)
	cut := "(cut short)"
	switch {
	case r == 0:
		cut = ""
	case r < 0:
		cut = "(no T.85 header)"
	}
	w, rows := 0, 0
	if jp != nil {
		w, rows = jp.Width, jp.Rows
	}
	m.log("t30: T.85 page of %d octets: %d by %d %s", len(m.docRx), w, rows, cut)
	m.docRx = m.docRx[:0]
	p := t4.NewPage(m.width, m.fine)
	if jp != nil {
		p.Fit(jp, 1)
	}
	if r != 0 && p.Rows > 0 {
		p.BadRows = 1
	}
	return p
}

// ecmBlockDecodes takes the frames of a block into the page. MMR, T.85,
// JPEG, T.43 and files are decoded at the end of the page. MH and MR go bit by bit as on the
// line, on a copy: a bad row asks for its frame and the one before it
// again (TRIES times at most), in map.
//
//   - last: the block ends the page.
func (m *Machine) ecmBlockDecodes(last bool, bitmap []byte) bool {
	if m.mmr || m.t85 || m.colourCoded() || m.bft {
		for k := range m.ecmRxFrames {
			m.docRx = append(m.docRx, m.ecmRx[k*ecmSize:k*ecmSize+m.ecmRxLen[k]]...)
		}
		return true
	}
	page := m.rxPage.Clone()
	rx := m.t4rx.Clone(page)
	bad := -1
	for k := 0; k < m.ecmRxFrames && !rx.Done; k++ {
		d := m.ecmRx[k*ecmSize:]
		for i := 0; i < m.ecmRxLen[k]*8 && !rx.Done; i++ {
			rx.Bit(int(d[i/8]>>(i%8)) & 1)
			if bad < 0 && page.BadRows > m.rxPage.BadRows {
				bad = k
			}
		}
	}
	if bad < 0 && last && !rx.Done {
		// its last row too: the End of ecmPageEnd
		endPage := page.Clone()
		rx.Clone(endPage).End()
		if endPage.BadRows > m.rxPage.BadRows {
			bad = m.ecmRxFrames - 1
		}
	}
	if bad >= 0 && m.ecmRxRedo < tries {
		m.log("t30: ECM block: a bad row in frame %d: PPR", bad)
		m.ecmRxRedo++
		clear(bitmap)
		for k := max(bad-1, 0); k <= bad; k++ {
			m.ecmRxLen[k] = -1
			bitmap[k/8] |= 1 << (k % 8)
		}
		return false
	}
	m.rxPage, m.t4rx = page, rx
	return true
}

// gotPPS takes a PPS (T.30 A.4.3): PPR with the map of the frames that
// are missing, else MCF and the block into the page, which ends if the
// PPS says so.
func (m *Machine) gotPPS(fif []byte) {
	if len(fif) < 4 {
		return
	}
	fcf2 := int(fif[0] & 0xfe)
	pageNo, block, n := int(fif[1]), int(fif[2]), int(fif[3])+1
	m.log("t30: PPS %02x page %d block %d, %d frames", fcf2, pageNo, block, n)
	if m.priSent && isPRI(fcf2) && (m.lastResp == fcfPIP || m.lastResp == fcfPIN) {
		// our PIP or PIN, and its PPS-PRI-Q: it takes the interrupt
		// (T.30 A.6.2)
		m.priSent = false
		m.interrupt = 1
		if m.lastResp == fcfPIN {
			m.interrupt = 2
		}
		m.stopFast()
		m.suspend()
		return
	}
	if pageNo != m.ecmPage&0xff || block != m.ecmBlock&0xff {
		// The sender missed our MCF (or PIP) to the last block: again.
		if (m.lastResp == fcfMCF || m.lastResp == fcfPIP) &&
			((pageNo == m.ecmPage&0xff && block == (m.ecmBlock-1)&0xff) ||
				(pageNo == (m.ecmPage-1)&0xff && m.ecmBlock == 0)) {
			m.ecmRespond(m.lastResp, nil, m.lastRespNxt)
			return
		}
		m.sendDCN(ErrPage)
		return
	}
	// The frame count: the block's on its first PPS, maybe only the
	// burst's on the later ones.
	m.ecmRxFrames = max(m.ecmRxFrames, n)
	bitmap := make([]byte, 32)
	missing := 0
	for k := range m.ecmRxFrames {
		// A frame of the block has the DCS's size, but for the last
		// one of the page's last block, which may be short.
		if m.ecmRxLen[k] >= 0 && m.ecmRxLen[k] != m.ecmSize &&
			(k < m.ecmRxFrames-1 || fcf2 == fcfNULL) {
			m.ecmRxLen[k] = -1
		}
		if m.ecmRxLen[k] < 0 {
			bitmap[k/8] |= 1 << (k % 8)
			missing++
		}
	}
	if missing > 0 {
		m.log("t30: %d of %d frames missing: PPR", missing, m.ecmRxFrames)
		m.ecmRespond(fcfPPR, bitmap, sRxECM)
		return
	}
	// the block to the page
	if m.rxPage != nil && !m.ecmBlockDecodes(fcf2 != fcfNULL, bitmap) {
		m.ecmRespond(fcfPPR, bitmap, sRxECM)
		return
	}
	for k := range m.ecmRxLen {
		m.ecmRxLen[k] = -1
	}
	m.ecmRxFrames = -1
	m.ecmRxRedo = 0
	m.ecmBlock++
	if fcf2 == fcfNULL {
		m.ecmRespond(fcfMCF, nil, sRxECM)
		return
	}
	// The frames came without errors: MCF, whatever the page. For a
	// PPS-PRI-Q the host (the operator) says first, T3 at most (Figure
	// 5-2p); the host's own interrupt: PIP.
	pri := isPRI(fcf2) && m.cfg.Interrupts
	next := m.ecmPageEnd(fcf2, pri)
	if pri || (m.cfg.HoldPost && m.pageOK) {
		m.priFCF, m.priNext = fcf2, next
		m.hostWait(WaitResponse, m.ecmPriResponse)
		m.startTimer(t3Ms)
		return
	}
	m.ecmPostRespond(fcf2, next, m.priReq)
}

// ecmPriResponse is the host's answer to a PPS-PRI-Q (or T3 went by):
// PIP if it asked for the interrupt, else MCF.
func (m *Machine) ecmPriResponse() { m.ecmPostRespond(m.priFCF, m.priNext, m.priReq) }

// ecmPostRespond answers the page's last PPS (its fcf2) with ECM: with
// pri PIP (PIN for a page that did not decode); after a PPS-PRI-Q the
// interrupt, else the sender's PPS-PRI-Q may follow (T.30 A.6.2). Else
// MCF. Then next.
func (m *Machine) ecmPostRespond(fcf2 int, next state, pri bool) {
	m.priReq, m.priSent = false, false
	if !pri {
		m.ecmRespond(fcfMCF, nil, next)
		return
	}
	resp := fcfPIN
	if m.pageOK && !m.priPin {
		resp = fcfPIP
	}
	m.pageOK = false
	if isPRI(fcf2) {
		m.interrupt = 1
		if resp == fcfPIN {
			m.interrupt = 2
		}
		m.ecmRespond(resp, nil, sPRI)
		return
	}
	m.priSent = true
	// (EOM: its PPS-PRI-EOM, or our DIS after T4)
	if next == sCED {
		next = sWaitDCS
	}
	m.ecmRespond(resp, nil, next)
}

// pageSent counts a page (or a file) that went.
func (m *Machine) pageSent() {
	if m.bft {
		m.files++
	} else {
		m.pages++
	}
}

// bftPage takes the octets of a page after the ones of the files so far
// (a file may take pages, a page hold files: T.30 V.4). Each whole
// BINARY-DATA message goes to PageReceived, as the File of a page. It
// returns false when the octets are not a message.
func (m *Machine) bftPage() bool {
	m.bftRx = append(m.bftRx, m.docRx...)
	m.docRx = m.docRx[:0]
	pos, ok := 0, true
	for pos < len(m.bftRx) {
		n := t434.Length(m.bftRx[pos:])
		if n == 0 {
			break // (the rest on the next page)
		}
		if n < 0 {
			m.log("t30: %d octets of no binary file", len(m.bftRx)-pos)
			pos, ok = len(m.bftRx), false
			break
		}
		m.log("t30: a binary file's message of %d octets", n)
		m.files++
		if m.cfg.PageReceived != nil {
			m.cfg.PageReceived(&t4.Page{File: append([]byte(nil), m.bftRx[pos:pos+n]...)})
		}
		pos += n
	}
	m.bftRx = append(m.bftRx[:0], m.bftRx[pos:]...)
	return ok
}
