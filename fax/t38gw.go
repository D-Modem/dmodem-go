// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"math"

	"github.com/D-Modem/dmodem-go/dsp"
	"github.com/D-Modem/dmodem-go/link"
	"github.com/D-Modem/dmodem-go/t38"
)

// Gateway is a T.38 gateway (T.38 clause 6, "emitting and receiving
// gateway"): a fax machine on the audio of one call leg, and a T.38 end
// on the other leg. It is a port of dsp/t38_gateway.cpp.
//
// The gateway demodulates what the fax machine sends on the audio (CNG,
// CED, the V.21 frames, the TCF, the pages and the ECM frames on
// V.27ter, V.29 and V.17) and sends it as IFP packets. It modulates the
// IFP packets that come from the T.38 end and sends them on the audio.
// It is not a fax machine: the two ends do T.30 between them.
//
// The gateway reads the T.30 frames that go through it. In the DIS and
// the DTC it removes the V.8 bit (no V.34 across T.38), and with NoECM
// the error correction bit too. From the DCS it knows which side sends
// the pages, at which rate, and with or without ECM.
//
// From the audio to T.38: the V.21 receiver is always on. Its flags give
// the V.21 preamble indicator, each good frame goes as HDLC data with
// FCS-OK, and the end of its carrier gives a sig-end and no-signal.
// After a DCS from the audio, a fast receiver is on too (at the rate of
// the DCS: the TCF with the long training, then V.17 with the short
// training, but after a CTC). Its data goes as T.4 data or (ECM) as
// HDLC frames. CNG and CED give their indicators.
//
// From T.38 to the audio: an indicator starts the transmitter of its
// modulation, or a tone. V.21 frames stream to the audio as their
// octets come, ECM frames wait in a queue until they are whole (flags
// go out meanwhile). T.4 data waits in a bit queue: the first bits go
// out when 100 ms of them are there (zeros before them are fill bits).
// A signal that comes while another one goes out waits for it to end.
//
// The receivers get silence while the transmitter is on (T.30 is half
// duplex).
type Gateway struct {
	cfg  GatewayConfig
	st   GatewayStatus
	rate int // the sample rate
	now  int64

	// the call, from the frames
	dcsRate    int  // row of gwRates of the DCS, -1: no DCS
	ecm        bool // the DCS has ECM
	audioSends bool // the last DCS came from the audio
	audioLong  bool // the next fast signal of the audio has the long training
	t38Long    bool // and that of the T.38 end
	postCmd    bool // the command of a page went: its MCF counts the page

	// to the audio
	tx       Tx
	txKind   int
	txCount  int // samples of a tone or a gap
	nextKind int // waits for tx to end
	nextRate int
	nextLong bool
	txRate   int   // the row of the fast signal
	v21IndAt int64 // when its preamble indicator came
	ecmq     [][]byte
	ecmTx    HdlcTx
	v21End   bool // no more frames of the V.21 signal
	ecmEnd   bool
	// V.21 to the audio, as its octets come: the octets and the ends of
	// the frames (v21sFCSOK, v21sAbort)
	v21s    []int
	v21Open bool // octets of a frame in v21s, its end not yet
	vt      v21Stream
	t4q     []byte // T.4 bits, one an octet
	t4End   bool
	t4Start bool
	inFrame []byte // a frame that comes from T.38
	inLost  bool

	// from the audio
	v21      Rx
	v21Rx    HdlcRx
	fast     Rx
	ecmRx    HdlcRx
	mem      Memory
	fastOn   bool
	fastRate int  // the row of the fast receiver
	fastSig  bool // its signal goes to T.38
	flagReg  uint16
	flags    int  // flags in a row
	flagGap  int  // bits since the last flag
	audioTCF bool // the next fast signal of the audio is the TCF
	t38TCF   bool // and that of the T.38 end
	fastHdlc bool // the fast signal from the audio has ECM frames
	txHdlc   bool // and the one to the audio
	v21Sig   bool // its preamble went to T.38
	t4buf    []byte
	t4bits   int // bits of the octet that is begun
	cur      int // the octet that is begun
	cng      cngDetect
	cngSent  bool
	cedG     dsp.Goertzel
	cedE     float32
	cedN     int
	cedBlks  int
	cedSent  int // 1: the CED indicator went, 2: and its end
	lastInd  int // the last indicator sent, -1
}

// GatewayConfig is the configuration of a T.38 gateway for one call.
type GatewayConfig struct {
	// Rate is the sample rate of the audio (0: 8000).
	Rate int
	// T38Tx takes each IFP packet for the T.38 end, when it is due.
	T38Tx func(p *t38.IFP)
	// T38MaxData is the most data octets in a packet (0: 300).
	T38MaxData int
	// NoECM removes ECM from the DIS and the DTC.
	NoECM bool
	// MaxBps removes the faster modems from the DIS and the DTC: 9600
	// keeps V.29 and V.27ter, 4800 keeps V.27ter (0: no limit).
	MaxBps int
	// Log, when set, gets the steps of the gateway.
	Log func(format string, args ...any)
}

// GatewayStatus tells how a call through the gateway goes.
type GatewayStatus struct {
	Fax        bool   // a V.21 frame went through
	Done       bool   // a DCN went through
	Pages      int    // the pages that the receiver confirmed
	Bps        int    // the rate of the last DCS (0: none)
	ECM        bool   // that DCS has ECM
	AudioSends bool   // the fax machine on the audio sent it
	AudioIdent string // its TSI or CSI
	T38Ident   string // the TSI or CSI of the T.38 end
	Underruns  int    // T.4 bits that came too late (the audio got zeros for them)
}

// The frame control fields that the gateway reads, without the lowest
// bit (who sent it).
const (
	gwPriEOM = 0x9e
	gwPriMPS = 0x5e
	gwPriEOP = 0x3e
)

const (
	gwFrameMax = 270 // a frame and its FCS (ECM: 256 + 4)
	gwChunkMax = 300 // data octets in a packet
	gwPrebufMs = 100 // T.4 bits before the first one goes out
	gwEndMs    = 100 // no fast carrier: the signal ended
	gwCEDMaxMs = 4000
	gwToneMs   = 200 // a tone this long is CNG or CED
	gwGapMs    = 75  // between two signals (T.30 5.3.2.4)
)

// What goes out on the audio.
const (
	gtxNone = iota
	gtxCNG
	gtxCED
	gtxV21
	gtxFast
	gtxGap // silence between two signals
)

// The ends of the frames in the V.21 stream to the audio.
const (
	v21sFCSOK = -1
	v21sAbort = -2
)

// gwRates are the fast modulations: the rate bits of the DCS, the data
// type of T.38 and its training indicator (V.17: the short training,
// the long one is the next indicator).
var gwRates = []struct {
	mod  Mod
	bps  int
	bits uint16
	v17  bool
	data t38.DataType
	ind  t38.Indicator
}{
	{ModV17_14400, 14400, 0x8, true, t38.DataV17_14400, t38.IndV17_14400Short},
	{ModV17_12000, 12000, 0xa, true, t38.DataV17_12000, t38.IndV17_12000Short},
	{ModV17_9600, 9600, 0x9, true, t38.DataV17_9600, t38.IndV17_9600Short},
	{ModV17_7200, 7200, 0xb, true, t38.DataV17_7200, t38.IndV17_7200Short},
	{ModV29_9600, 9600, 0x1, false, t38.DataV29_9600, t38.IndV29_9600},
	{ModV29_7200, 7200, 0x3, false, t38.DataV29_7200, t38.IndV29_7200},
	{ModV27_4800, 4800, 0x2, false, t38.DataV27_4800, t38.IndV27_4800},
	{ModV27_2400, 2400, 0x0, false, t38.DataV27_2400, t38.IndV27_2400},
}

// gwRateOfBits returns the row of the rate bits v of a DCS or a CTC, -1
// if there is none.
func gwRateOfBits(v uint16) int {
	for k, r := range gwRates {
		if r.bits == v {
			return k
		}
	}
	return -1
}

// gwRateOfInd returns the row of indicator ind and whether it is the
// V.17 long training; -1 if it is not of a fast modulation.
func gwRateOfInd(ind t38.Indicator) (int, bool) {
	for k, r := range gwRates {
		if r.ind == ind || (r.v17 && r.ind+1 == ind) {
			return k, r.ind != ind
		}
	}
	return -1, false
}

// gwRateOfData returns the row of data type t, -1 if it is not of a
// fast modulation.
func gwRateOfData(t t38.DataType) int {
	for k, r := range gwRates {
		if r.data == t {
			return k
		}
	}
	return -1
}

// fifSet sets bit b (from 1) of a FIF to v. It does nothing past the end
// of the FIF.
func fifSet(fif []byte, b int, v bool) {
	if (b-1)/8 >= len(fif) {
		return
	}
	if v {
		fif[(b-1)/8] |= 1 << ((b - 1) % 8)
	} else {
		fif[(b-1)/8] &^= 1 << ((b - 1) % 8)
	}
}

// NewGateway returns a gateway for one call.
func NewGateway(cfg GatewayConfig) *Gateway {
	g := &Gateway{cfg: cfg, rate: cfg.Rate, dcsRate: -1, audioLong: true, t38Long: true,
		nextRate: -1, txRate: -1, fastRate: -1, lastInd: -1}
	if g.rate <= 0 {
		g.rate = 8000
	}
	g.cng.init(g.rate)
	g.cedG.Init(2100, g.ms(20), g.rate)
	g.v21.Init(ModV21, false, g.rate, g.v21Bit, nil)
	g.v21Rx.Init(gwFrameMax, g.v21Frame)
	g.ecmRx.Init(gwFrameMax, g.ecmFrame)
	g.ecmTx.Next = g.nextECMFrame
	return g
}

// ms returns ms milliseconds in samples.
func (g *Gateway) ms(ms int) int { return ms * g.rate / 1000 }

// log writes a step of the gateway, when GatewayConfig.Log is set.
func (g *Gateway) log(format string, args ...any) {
	if g.cfg.Log != nil {
		g.cfg.Log(format, args...)
	}
}

// Status returns how the call goes.
func (g *Gateway) Status() GatewayStatus { return g.st }

// disLimit applies the limits of the configuration to what there is of
// a DIS or DTC (d from the address on; no change to other frames): no
// V.8, no ECM, no faster modem. The same again changes nothing.
func (g *Gateway) disLimit(d []byte) {
	if len(d) < 4 || d[0] != hdlcAddr || d[2]&0xfe != fcfDIS {
		return
	}
	fif := d[3:]
	fifSet(fif, 6, false) // no V.8
	if g.cfg.NoECM {
		fifSet(fif, 27, false)
	}
	if g.cfg.MaxBps > 0 && g.cfg.MaxBps < 12000 {
		fifSet(fif, 14, false) // no V.17
	}
	if g.cfg.MaxBps > 0 && g.cfg.MaxBps < 7200 {
		fifSet(fif, 11, false) // no V.29
		fifSet(fif, 12, true)
	}
}

// frameSeen reads a whole frame on its way through (d without the FCS,
// in the T.30 bit order), from the audio or from T.38: the DIS and the
// DTC change as the configuration says, and the other frames give the
// state of the call.
func (g *Gateway) frameSeen(d []byte, fromAudio bool) {
	if len(d) < 3 || d[0] != hdlcAddr {
		return
	}
	fif := d[3:]
	g.st.Fax = true
	switch int(d[2] & 0xfe) {
	case fcfDIS: // also DTC
		g.disLimit(d)
	case fcfDCS:
		if k := gwRateOfBits(rateBits(fif)); k >= 0 {
			g.dcsRate = k
		}
		g.ecm = getBit(fif, 27) != 0
		g.audioSends = fromAudio
		// The TCF follows, then the pages (a V.17 short training after
		// the TCF of this rate).
		g.fastOn = false
		g.mem = Memory{}
		g.audioLong, g.t38Long = true, true
		g.audioTCF, g.t38TCF = fromAudio, !fromAudio
		g.startFastRx()
		g.st.Bps = 0
		if g.dcsRate >= 0 {
			g.st.Bps = gwRates[g.dcsRate].bps
		}
		g.st.ECM, g.st.AudioSends = g.ecm, fromAudio
		g.log("t38gw: DCS from the audio %v: %d bit/s, ECM %v", fromAudio, g.st.Bps, g.ecm)
	case fcfCTC:
		if k := gwRateOfBits(rateBits(fif)); k >= 0 {
			g.dcsRate = k
		}
		if fromAudio {
			g.audioLong = true
			g.startFastRx()
		} else {
			g.t38Long = true
		}
	case fcfTSI, fcfCSI:
		id := getIdent(fif)
		if fromAudio {
			g.st.AudioIdent = id
		} else {
			g.st.T38Ident = id
		}
	case fcfEOM, fcfMPS, fcfEOP, gwPriEOM, gwPriMPS, gwPriEOP:
		g.postCmd = true
	case fcfPPS:
		// Its first octet: the command after the block (NULL: the page
		// goes on).
		g.postCmd = len(fif) > 0 && fif[0] != 0
	case fcfMCF:
		if g.postCmd {
			g.st.Pages++
		}
		g.postCmd = false
	case fcfDCN:
		g.st.Done = true
	}
}

/*
 * from the audio to T.38
 */

// sendInd sends an indicator to T.38, unless it is the last one sent.
func (g *Gateway) sendInd(ind t38.Indicator) {
	if int(ind) == g.lastInd {
		return
	}
	g.lastInd = int(ind)
	if g.cfg.T38Tx != nil {
		p := t38.Indication(ind)
		g.cfg.T38Tx(&p)
	}
}

// sendData sends a data packet to T.38.
//
//   - typ: the data type.
//   - ftype: the field type of d.
//   - d: the data; no field when it is empty.
//   - end: a field without data after it; -1 for none.
func (g *Gateway) sendData(typ t38.DataType, ftype t38.FieldType, d []byte, end t38.FieldType) {
	p := t38.IFP{Data: true, Type: int(typ)}
	if len(d) > 0 {
		p.Fields = append(p.Fields, t38.Field{Type: ftype, Data: d})
	}
	if end >= 0 {
		p.Fields = append(p.Fields, t38.Field{Type: end})
	}
	if g.cfg.T38Tx != nil {
		g.cfg.T38Tx(&p)
	}
	g.lastInd = -1
}

// maxData returns the most data octets in a packet.
func (g *Gateway) maxData() int {
	if g.cfg.T38MaxData > 0 && g.cfg.T38MaxData < gwChunkMax {
		return g.cfg.T38MaxData
	}
	return gwChunkMax
}

// sendFrame sends a frame (without its FCS) to T.38 in packets of
// maxData octets, the last one with FCS-OK or FCS-BAD, with its bits in
// the T.38 order.
//
//   - typ: the data type.
//   - d: the frame.
//   - ok: the FCS was good.
func (g *Gateway) sendFrame(typ t38.DataType, d []byte, ok bool) {
	b := make([]byte, min(len(d), gwFrameMax))
	t38.Reverse(b, d[:len(b)])
	limit := g.maxData()
	for len(b) > limit {
		g.sendData(typ, t38.HdlcData, b[:limit], -1)
		b = b[limit:]
	}
	end := t38.HdlcFcsBad
	if ok {
		end = t38.HdlcFcsOK
	}
	g.sendData(typ, t38.HdlcData, b, end)
}

// v21Frame takes what came before a V.21 flag: a good frame goes to
// T.38 (its preamble first), changed by frameSeen.
func (g *Gateway) v21Frame(d []byte, whole bool) {
	if len(d) < 5 || !whole {
		return
	}
	if link.FCS16(d) != link.FCS16Good {
		if !g.v21Sig {
			return // noise, not a V.21 signal
		}
		g.log("t38gw: audio V.21 frame with a bad FCS")
		g.sendFrame(t38.DataV21, d[:len(d)-2], false)
		return
	}
	if !g.v21Sig {
		g.startV21Sig()
	}
	f := append([]byte(nil), d[:len(d)-2]...)
	g.frameSeen(f, true)
	g.sendFrame(t38.DataV21, f, true)
}

// ecmFrame takes what came before a flag on the fast modulation: an ECM
// frame to T.38.
func (g *Gateway) ecmFrame(d []byte, whole bool) {
	if !g.fastSig || len(d) < 5 || !whole || g.fastRate < 0 {
		return
	}
	g.sendFrame(gwRates[g.fastRate].data, d[:len(d)-2], link.FCS16(d) == link.FCS16Good)
}

// startV21Sig starts a V.21 signal from the audio: its preamble
// indicator to T.38. A fast signal before it ends, and a tone to the
// audio stops (the other machine is there).
func (g *Gateway) startV21Sig() {
	g.fastEndSig()
	g.sendInd(t38.IndV21Preamble)
	g.v21Sig = true
	if g.txKind == gtxCNG || g.txKind == gtxCED {
		g.txKind = gtxNone
	}
}

// v21Bit takes a V.21 bit: four flags in a row are the preamble (a fast
// signal before it ends), then the frames.
func (g *Gateway) v21Bit(bit int) {
	g.flagReg >>= 1
	if bit != 0 {
		g.flagReg |= 0x80
	}
	if g.flagGap < 100 {
		g.flagGap++
	}
	if g.flagReg&0xff == 0x7e {
		if g.flagGap == 8 {
			g.flags++
		} else {
			g.flags = 1
		}
		g.flagGap = 0
		if g.flags >= 4 && !g.v21Sig {
			g.startV21Sig()
		}
	}
	g.v21Rx.Bit(bit)
}

// t4Flush sends the T.4 octets so far to T.38. With last, they go with
// a T.4 sig-end, with the octet begun.
func (g *Gateway) t4Flush(last bool) {
	if g.fastRate < 0 {
		return
	}
	n := len(g.t4buf)
	if last && g.t4bits > 0 {
		n++
		g.t4buf = append(g.t4buf, g.t4cur())
	}
	if n > 0 || last {
		typ, end := t38.T4Data, t38.FieldType(-1)
		if last {
			typ = t38.T4SigEnd
			if n == 0 {
				end = t38.T4SigEnd
			}
		}
		g.sendData(gwRates[g.fastRate].data, typ, g.t4buf[:n], end)
	}
	g.t4buf, g.t4bits = g.t4buf[:0], 0
}

// t4cur returns the T.4 octet that is begun.
func (g *Gateway) t4cur() byte { return byte(g.cur) }

// startFastSig starts the signal of the fast receiver when it trained:
// its indicator to T.38, the data of the signal after it.
func (g *Gateway) startFastSig() {
	r := &gwRates[g.fastRate]
	// The carrier of the V.21 receiver can take this signal for its
	// own.
	g.v21EndSig()
	g.v21Rx.Reset()
	g.fastHdlc = g.ecm && !g.audioTCF
	g.audioTCF = false
	ind := r.ind
	if r.v17 && g.audioLong {
		ind++
	}
	g.sendInd(ind)
	g.fastSig = true
	g.t4buf, g.t4bits = g.t4buf[:0], 0
	g.ecmRx.Reset()
	g.log("t38gw: audio %d bit/s signal", r.bps)
}

// fastBit takes a bit of the fast modulation (the first bits start its
// signal): ECM frames, or T.4 data in octets of about 20 ms (the first
// bit at the top).
func (g *Gateway) fastBit(bit int) {
	if !g.fastSig {
		g.startFastSig()
	}
	if g.fastHdlc {
		g.ecmRx.Bit(bit)
		return
	}
	if g.t4bits == 0 {
		g.cur = 0
	}
	if bit != 0 {
		g.cur |= 0x80 >> g.t4bits
	}
	if g.t4bits++; g.t4bits == 8 {
		g.t4bits = 0
		g.t4buf = append(g.t4buf, byte(g.cur))
		chunk := min(gwRates[g.fastRate].bps/8/50, g.maxData())
		if len(g.t4buf) >= chunk {
			g.t4Flush(false)
		}
	}
}

// v21EndSig ends the V.21 signal from the audio: sig-end and no-signal.
func (g *Gateway) v21EndSig() {
	if !g.v21Sig {
		return
	}
	g.sendData(t38.DataV21, 0, nil, t38.HdlcSigEnd)
	g.sendInd(t38.IndNoSignal)
	g.v21Sig = false
	g.flags = 0
}

// fastEndSig ends the fast signal from the audio (or V.21 came in its
// place): its end to T.38, and the receiver again for the next signal
// (V.17: the short training).
func (g *Gateway) fastEndSig() {
	if !g.fastSig {
		return
	}
	if g.fastHdlc {
		g.sendData(gwRates[g.fastRate].data, 0, nil, t38.HdlcSigEnd)
	} else {
		g.t4Flush(true)
	}
	g.sendInd(t38.IndNoSignal)
	g.fastSig = false
	g.audioLong = false
	g.startFastRx()
}

// startFastRx turns the fast receiver on at the rate of the DCS when
// the audio sends the pages (else off).
func (g *Gateway) startFastRx() {
	if g.fastOn {
		g.fast.Save(&g.mem)
		g.fastOn = false
	}
	if !g.audioSends || g.dcsRate < 0 || g.st.Done {
		return
	}
	g.fastRate = g.dcsRate
	r := &gwRates[g.dcsRate]
	g.fast.Init(r.mod, r.v17 && !g.audioLong, g.rate, g.fastBit, &g.mem)
	g.fastOn = true
	g.ecmRx.Reset()
}

// restartRx starts the receivers again (after a transmission).
func (g *Gateway) restartRx() {
	g.v21.Init(ModV21, false, g.rate, g.v21Bit, nil)
	g.v21Rx.Reset()
	g.flags, g.flagReg = 0, 0
	g.startFastRx()
	g.cng.init(g.rate)
	g.cedBlks = 0
}

// tones finds CNG and CED on the audio and sends their indicators (the
// end of CED: no-signal).
func (g *Gateway) tones(x float32) {
	if g.v21Sig || g.fastSig {
		return
	}
	if !g.cngSent {
		g.cng.sample(x)
		if g.cng.runMs() >= gwToneMs {
			g.sendInd(t38.IndCNG)
			g.cngSent = true
		}
	}
	g.cedE += x * x
	g.cedN++
	if !g.cedG.Run(x) {
		return
	}
	// Most of the power of the block at 2100 Hz, and not too quiet.
	mean := g.cedE / float32(g.cedN)
	on := mean > dsp.TonePower(100) && g.cedG.Power > 0.6*mean
	g.cedE, g.cedN = 0, 0
	if on {
		if g.cedBlks++; g.cedBlks*20 >= gwToneMs && g.cedSent == 0 {
			g.sendInd(t38.IndCED)
			g.cedSent = 1
		}
		return
	}
	if g.cedSent == 1 && g.cedBlks > 0 {
		g.sendInd(t38.IndNoSignal)
	}
	if g.cedSent != 0 {
		g.cedSent = 2
	}
	g.cedBlks = 0
}

// rxSample takes an audio sample to the receivers. While a signal goes
// out they get silence (T.30 is half duplex) and keep their time: they
// are ready when it ends. While a tone goes out, all but the tone
// detectors get the audio.
func (g *Gateway) rxSample(x float32) {
	switch g.txKind {
	case gtxV21, gtxFast, gtxGap:
		x = 0
	case gtxNone:
		g.tones(x)
	}
	g.v21.Sample(x)
	if g.v21Sig && g.v21.CarrierRun < -g.ms(20) {
		g.v21EndSig()
		g.v21Rx.Reset()
	}
	if !g.fastOn {
		return
	}
	g.fast.Sample(x)
	switch {
	case !g.fastSig && g.fast.Trained && g.fast.stage == rxData:
		g.startFastSig()
	case g.fastSig && g.fast.CarrierRun < -g.ms(gwEndMs):
		g.fastEndSig()
	}
}

/*
 * from T.38 to the audio
 */

// wantTx asks for a signal on the audio: now, or after the one that
// goes out (a tone stops for it).
//
//   - kind: gtxV21 or gtxFast.
//   - r: the row of gwRates of a fast signal.
//   - longTrain: the V.17 long training.
func (g *Gateway) wantTx(kind, r int, longTrain bool) {
	g.nextKind, g.nextRate, g.nextLong = kind, r, longTrain
	switch {
	case kind == gtxV21:
		g.v21End = false
		g.v21IndAt = g.now
	case kind == gtxFast && g.ecm && !g.t38TCF:
		g.ecmEnd = false
	case kind == gtxFast:
		g.t4End, g.t4Start = false, false
	}
	if g.txKind == gtxCNG || g.txKind == gtxCED {
		g.txKind = gtxNone
	}
	if g.txKind == gtxNone {
		g.startTx()
	}
}

// startTx starts the signal that waits, on the audio. The signals of
// the receivers end.
func (g *Gateway) startTx() {
	kind := g.nextKind
	g.nextKind = gtxNone
	if kind == gtxNone {
		return
	}
	g.v21EndSig()
	g.fastEndSig()
	g.restartRx()
	g.txKind = kind
	g.txCount = 0
	switch kind {
	case gtxV21:
		// A second of flags from the indicator (some of it went while
		// the signal before went out), three at the end.
		gone := int((g.now - g.v21IndAt) * 300 / int64(g.rate))
		g.vt.start(max(300-gone, 64) / 8)
		g.tx.Init(ModV21, false, g.rate, g.v21TxBit)
	case gtxFast:
		r := &gwRates[g.nextRate]
		g.txRate = g.nextRate
		g.txHdlc = g.ecm && !g.t38TCF
		g.t38TCF = false
		g.log("t38gw: to the audio, %d bit/s, long training %v, ECM %v", r.bps, g.nextLong, g.txHdlc)
		if g.txHdlc {
			// 200 ms of flags first, as a fax machine.
			g.ecmTx.Start(gwFrameMax, r.bps/5/8*8+8, 3*8)
			g.tx.Init(r.mod, r.v17 && !g.nextLong, g.rate, g.ecmTx.Bit)
		} else {
			g.tx.Init(r.mod, r.v17 && !g.nextLong, g.rate, g.t4Bit)
		}
	}
}

// txEnded handles the end of the signal to the audio: the next one
// after a gap.
func (g *Gateway) txEnded() {
	if (g.txKind == gtxV21 || g.txKind == gtxFast) && g.nextKind != gtxNone {
		g.txKind = gtxGap
		g.txCount = 0
		return
	}
	g.txKind = gtxNone
	if g.nextKind != gtxNone {
		g.startTx()
	}
}

// nextECMFrame gives the ECM transmitter the next whole frame of the
// queue: 0 when there is none yet, -1 at the end.
func (g *Gateway) nextECMFrame(buf []byte) int {
	if len(g.ecmq) == 0 {
		if g.ecmEnd {
			return -1
		}
		return 0
	}
	n := copy(buf, g.ecmq[0])
	g.ecmq = g.ecmq[1:]
	return n
}

// t4Bit gives the next T.4 bit to the audio: zeros (fill) until enough
// bits are there, BitEnd after the last one.
func (g *Gateway) t4Bit() int {
	if !g.t4Start {
		bps := 9600
		if g.txRate >= 0 {
			bps = gwRates[g.txRate].bps
		}
		if len(g.t4q) >= gwPrebufMs*bps/1000 || g.t4End {
			g.t4Start = true
		} else {
			return 0
		}
	}
	if len(g.t4q) == 0 {
		if g.t4End {
			return BitEnd
		}
		g.st.Underruns++
		return 0
	}
	b := g.t4q[0]
	g.t4q = g.t4q[1:]
	return int(b)
}

// tone returns a sample of a tone of freq Hz at the level of CED, at
// sample t.
func (g *Gateway) tone(freq float32, t int) float32 {
	return cedRms * 1.41421 * float32(math.Sin(2*math.Pi*float64(freq)*float64(t)/float64(g.rate)))
}

// txSample returns the next audio sample: the transmitter, a tone, or
// silence.
func (g *Gateway) txSample() float32 {
	var y float32
	switch g.txKind {
	case gtxV21, gtxFast:
		y = g.tx.Sample()
		if g.tx.Done {
			g.txEnded()
		}
	case gtxCNG:
		// 1100 Hz, 0.5 s on, 3 s off
		if g.txCount%g.ms(3500) < g.ms(500) {
			y = g.tone(1100, g.txCount) * 0.5
		}
		g.txCount++
	case gtxGap:
		if g.txCount++; g.txCount >= g.ms(gwGapMs) {
			g.txEnded()
		}
	case gtxCED:
		y = g.tone(2100, g.txCount)
		if g.txCount++; g.txCount >= g.ms(gwCEDMaxMs) {
			g.txEnded()
		}
	}
	return y
}

// inReset drops the frame that comes from T.38 (a frame that streams
// to the audio is aborted).
func (g *Gateway) inReset() {
	if g.v21Open {
		g.v21s = append(g.v21s, v21sAbort)
	}
	g.v21Open = false
	g.inFrame, g.inLost = g.inFrame[:0], false
}

// v21Ready tells that the next frame can start: its end has come, or
// some of its octets (they come as fast as they go).
func (g *Gateway) v21Ready() bool {
	if len(g.v21s) >= 4 {
		return true
	}
	for _, v := range g.v21s {
		if v < 0 {
			return true
		}
	}
	return false
}

// v21Stream is the V.21 bit stream to the audio: flags, and the octets
// of the frames as they come.
type v21Stream struct {
	bits  uint32 // the unit that goes out
	n     int    // its bits
	pos   int    // the bits of it that went out
	stuff bool   // with zeros stuffed (not a flag or an abort)
	ones  int    // ones in a row in it
	frame bool   // in a frame
	crc   uint16
	flags int // flags since the start or the last frame
	lead  int // flags before the first frame
}

// start starts a stream with lead flags before the first frame.
func (v *v21Stream) start(lead int) { *v = v21Stream{lead: lead} }

// unit sets the next unit to send.
func (v *v21Stream) unit(bits uint32, n int, stuff bool) {
	v.bits, v.n, v.pos, v.stuff = bits, n, 0, stuff
}

// v21TxBit gives the next V.21 bit to the audio: flags (lead of them
// first, one at least between frames), the octets of the frames as they
// come with the stuffed zeros, and the FCS of each frame; an abort (and
// flags) when a frame has no octet in time. BitEnd after three flags,
// once the signal ended.
func (g *Gateway) v21TxBit() int {
	v := &g.vt
	for {
		if v.stuff && v.ones == 5 {
			v.ones = 0
			return 0
		}
		if v.pos < v.n {
			bit := int(v.bits>>v.pos) & 1
			v.pos++
			if v.stuff && bit != 0 {
				v.ones++
			} else {
				v.ones = 0
			}
			return bit
		}
		// The next unit: an octet of the frame, its FCS, an abort, a
		// flag, or the end.
		if v.frame {
			s := v21sAbort
			if len(g.v21s) == 0 {
				g.st.Underruns++
			} else {
				s = g.v21s[0]
				g.v21s = g.v21s[1:]
			}
			switch {
			case s >= 0:
				v.unit(uint32(s), 8, true)
				v.crc = link.FCS16Add(v.crc, byte(s))
			case s == v21sFCSOK:
				v.unit(uint32(v.crc^0xffff), 16, true)
				v.frame, v.flags = false, 0
			default:
				// An abort: seven ones and more.
				if len(g.v21s) == 0 && !g.v21End {
					g.log("t38gw: a V.21 frame from T.38 was late")
				}
				v.unit(0xff, 8, false)
				v.frame, v.flags = false, 0
			}
			continue
		}
		// Between frames: an end without a frame is dropped.
		for len(g.v21s) > 0 && g.v21s[0] < 0 {
			g.v21s = g.v21s[1:]
		}
		if v.flags >= v.lead && len(g.v21s) > 0 && g.v21Ready() {
			v.frame, v.crc, v.lead = true, 0xffff, 1
			continue
		}
		if g.v21End && len(g.v21s) == 0 && v.flags >= 3 {
			return BitEnd
		}
		v.unit(0x7e, 8, false)
		v.flags++
	}
}

// rxV21 takes V.21 data from T.38: the octets of the frames go to the
// audio as they come.
func (g *Gateway) rxV21(p *t38.IFP) {
	if g.txKind != gtxV21 && g.nextKind != gtxV21 {
		g.wantTx(gtxV21, -1, false) // its preamble was lost
	}
	for _, f := range p.Fields {
		switch f.Type {
		case t38.HdlcData:
			if len(g.inFrame)+len(f.Data) > gwFrameMax-2 {
				g.inLost = true
				break
			}
			from := len(g.inFrame)
			g.inFrame = t38Append(g.inFrame, f.Data, gwFrameMax-2)
			// The limits of the DIS on what is there of it, then its
			// new octets out.
			g.disLimit(g.inFrame)
			for _, b := range g.inFrame[from:] {
				g.v21s = append(g.v21s, int(b))
			}
			g.v21Open = true
		case t38.HdlcFcsOK, t38.HdlcFcsOKSigEnd:
			if !g.inLost && len(g.inFrame) >= 3 {
				g.frameSeen(g.inFrame, false)
				g.v21s = append(g.v21s, v21sFCSOK)
			} else if g.v21Open {
				g.v21s = append(g.v21s, v21sAbort)
			}
			g.v21Open = false
			g.inFrame, g.inLost = g.inFrame[:0], false
			if f.Type == t38.HdlcFcsOKSigEnd {
				g.v21End = true
			}
		case t38.HdlcFcsBad, t38.HdlcFcsBadSigEnd, t38.HdlcSigEnd:
			g.inReset()
			if f.Type != t38.HdlcFcsBad {
				g.v21End = true
			}
		}
	}
}

// rxFast takes fast data from T.38: T.4 bits or ECM frames, into their
// queue.
func (g *Gateway) rxFast(p *t38.IFP) {
	if g.txKind != gtxFast && g.nextKind != gtxFast {
		// Its indicator was lost.
		r := gwRateOfData(t38.DataType(p.Type))
		if r < 0 {
			return
		}
		g.wantTx(gtxFast, r, gwRates[r].v17 && g.t38Long)
		g.t38Long = false
	}
	for _, f := range p.Fields {
		switch f.Type {
		case t38.T4Data, t38.T4SigEnd:
			for b := range len(f.Data) * 8 {
				g.t4q = append(g.t4q, f.Data[b/8]>>(7-b%8)&1)
			}
			if f.Type == t38.T4SigEnd {
				g.t4End = true
			}
		case t38.HdlcData:
			if len(g.inFrame)+len(f.Data) <= gwFrameMax-2 {
				g.inFrame = t38Append(g.inFrame, f.Data, gwFrameMax-2)
			} else {
				g.inLost = true
			}
		case t38.HdlcFcsOK, t38.HdlcFcsOKSigEnd:
			if !g.inLost && len(g.inFrame) >= 3 {
				g.ecmq = append(g.ecmq, append([]byte(nil), g.inFrame...))
			}
			g.inFrame, g.inLost = g.inFrame[:0], false
			if f.Type == t38.HdlcFcsOKSigEnd {
				g.ecmEnd = true
			}
		case t38.HdlcFcsBad, t38.HdlcFcsBadSigEnd, t38.HdlcSigEnd:
			g.inFrame, g.inLost = g.inFrame[:0], false
			if f.Type != t38.HdlcFcsBad {
				g.ecmEnd = true
			}
		}
	}
}

// T38Rx takes an IFP packet that came from the T.38 end: an indicator
// starts a signal or a tone (no-signal ends one), and data goes into
// its queue.
//
//   - p: the packet.
func (g *Gateway) T38Rx(p *t38.IFP) {
	if p.Data {
		if p.Type == int(t38.DataV21) {
			g.rxV21(p)
		} else {
			g.rxFast(p)
		}
		return
	}
	switch ind := t38.Indicator(p.Type); ind {
	case t38.IndNoSignal:
		// What goes out has no more data.
		g.inReset()
		if g.txKind == gtxV21 || g.nextKind == gtxV21 {
			g.v21End = true
		}
		if g.txKind == gtxFast || g.nextKind == gtxFast {
			g.ecmEnd, g.t4End = true, true
		}
		if g.txKind == gtxCNG || g.txKind == gtxCED {
			g.txEnded()
		}
	case t38.IndCNG, t38.IndCED:
		if g.txKind == gtxNone && g.nextKind == gtxNone {
			g.txKind = gtxCNG
			if ind == t38.IndCED {
				g.txKind = gtxCED
			}
			g.txCount = 0
		}
	case t38.IndV21Preamble:
		g.inReset()
		g.wantTx(gtxV21, -1, false)
	default:
		r, long := gwRateOfInd(ind)
		if r < 0 {
			return // V.8 and V.34: not ours
		}
		g.inReset()
		if g.dcsRate >= 0 && gwRates[r].mod != gwRates[g.dcsRate].mod {
			g.log("t38gw: T.38 %d bit/s, the DCS said %d", gwRates[r].bps, gwRates[g.dcsRate].bps)
		}
		g.wantTx(gtxFast, r, long)
		g.t38Long = false
	}
}

// T38Lost tells that an IFP packet was lost (UDPTL did not get it
// back): the frame that comes from T.38 is not taken.
func (g *Gateway) T38Lost() { g.inLost = true }

// Audio takes n samples of the audio in and gives n out (16 bit
// linear). The time goes by with them, and the IFP packets that are due
// go to GatewayConfig.T38Tx.
//
//   - in: the samples from the fax machine (nil: silence).
//   - out: the samples to the fax machine (nil: none wanted).
func (g *Gateway) Audio(in, out []int16) {
	n := max(len(in), len(out))
	for i := range n {
		var x float32
		if in != nil {
			x = float32(in[i])
		}
		g.rxSample(x)
		y := g.txSample()
		if out != nil {
			out[i] = dsp.Clip16(y)
		}
		g.now++
	}
}

// cngDetect finds the CNG of a calling fax machine (1100 Hz) in blocks
// of 20 ms. It is the part of CngDetect (dsp/dsp_util.cpp) that the
// gateway uses: the time of the tone in the run that goes on.
type cngDetect struct {
	g      [4]dsp.Goertzel // 1075, 1100 and 1125 Hz; 2100 Hz (the answer tone)
	energy float32
	n, len int
	run    int // blocks on in the run
	drop   int // blocks off since
}

// init starts a detector at the sample rate, with nothing heard.
func (c *cngDetect) init(rate int) {
	*c = cngDetect{len: rate * 20 / 1000, drop: 300 / 20}
	for k, f := range []float32{1075, 1100, 1125, 2100} {
		c.g[k].Init(f, c.len, rate)
	}
}

// sample takes a sample of the line. A run ends on its second block
// off (one block is a dropout).
func (c *cngDetect) sample(x float32) {
	c.energy += x * x
	for k := range c.g {
		c.g[k].Run(x)
	}
	if c.n++; c.n < c.len {
		return
	}
	e := c.energy / float32(c.len)
	rest := e - c.g[3].Power
	t := max(c.g[0].Power, c.g[1].Power, c.g[2].Power)
	c.n, c.energy = 0, 0
	if rest > 100*100 && t > 0.6*rest {
		if c.drop > 1 {
			c.run = 0
		}
		c.drop = 0
		c.run++
		return
	}
	if c.drop++; c.drop == 2 {
		c.run = 0
	}
}

// runMs returns the ms of the tone in the run that goes on (0 when it is
// off).
func (c *cngDetect) runMs() int {
	if c.drop > 0 {
		return 0
	}
	return c.run * 20
}
