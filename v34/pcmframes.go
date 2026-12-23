// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// The modes of PcmFrames: the data frames that the encoder of V90Tx
// takes in phase 4 and in the data mode.
const (
	PcmTRN  = iota // TRN2d: ones, 360 frames
	PcmSeq         // the host's sequence (MP), again until acknowledged
	PcmEd          // Ed: 2 frames of zeros
	PcmSil         // silence after Ed (CPs asked for it)
	PcmB1          // B1d: 48 frames of ones on the data constellations
	PcmData        // the data
)

// PcmSeqMax is the most bits of a sequence of PcmFrames.
const PcmSeqMax = 400

// PcmHost is the host of PcmFrames: what changes with the modem (V.90's
// digital modem, V.92's PCM upstream).
type PcmHost interface {
	// FsReinit is called before each frame: the encoder goes on other
	// constellations (and D) when they changed.
	FsReinit(t *V90Tx)
	// FsDataCP returns the constellations of the data mode.
	FsDataCP() *V90Cp
	// FsSeqNext puts the next sequence into the frames' Seq (first:
	// after TRN2d).
	FsSeqNext(first bool)
	// FsAcked tells that the remote acknowledged our sequence.
	FsAcked() bool
	// FsSilence tells that silence follows Ed.
	FsSilence() bool
	// FsData puts the data bits into b.
	FsData(b []byte)
	// FsSeqFrame is called when a frame of the sequence went out,
	// FsToEd before Ed, FsEdEnd at the end of Ed.
	FsSeqFrame()
	FsToEd()
	FsEdEnd()
}

// PcmFrames makes the data frames of D bits for V90Tx (its GetFrame is
// the method value of Frame) in the order of phase 4: TRN2d, the
// sequence until the remote acknowledges it, Ed, then B1d and the data
// (or silence).
type PcmFrames struct {
	Host  PcmHost
	Mode  int
	Count int // frames in the mode
	D     int // bits per frame
	// Seq is the sequence, one bit each, in whole frames.
	Seq     []byte
	SeqPos  int
	SeqAck  bool // the sequence acknowledges the remote's
	AckSent bool // one that did went out
}

// Start starts the frames in the mode mode, with D bits per frame.
//
//   - mode: the first mode (PcmTRN, or PcmSeq after a renegotiation).
//   - d: the bits per frame.
func (f *PcmFrames) Start(mode, d int) {
	f.Mode, f.Count, f.D = mode, 0, d
	f.AckSent = false
}

// Frame puts the next frame into bits. It returns true at the end of Ed:
// the encoder starts again after it.
//
//   - t: the transmitter.
//   - bits: the frame; its capacity holds 48 bits.
func (f *PcmFrames) Frame(t *V90Tx, bits []byte) bool {
	h := f.Host
	h.FsReinit(t)
	if f.Mode == PcmB1 && f.Count == 0 {
		// B1d on the data mode's constellations, from cleared
		// scrambler, signs and shaping filter
		cp := h.FsDataCP()
		f.D = cp.Drn + 20
		t.Enc.Init(cp, f.D, &t.Lin)
	}
	b := bits[:f.D]
	f.Count++
	last := false
	switch f.Mode {
	case PcmTRN:
		fill(b, 1)
		// TRN2d: 2160 symbols
		if f.Count >= 360 {
			f.Mode = PcmSeq
			h.FsSeqNext(true)
		}
	case PcmSeq:
		// (a new D after Rt may not divide the sequence)
		n := copy(b, f.Seq[min(f.SeqPos, len(f.Seq)):])
		fill(b[n:], 0)
		f.SeqPos += f.D
		h.FsSeqFrame()
		if f.SeqPos < len(f.Seq) {
			break
		}
		if f.SeqAck {
			f.AckSent = true
		}
		if f.AckSent && h.FsAcked() {
			h.FsToEd()
			f.Mode, f.Count = PcmEd, 0
		} else {
			h.FsSeqNext(false)
		}
	case PcmEd:
		fill(b, 0)
		if f.Count >= 2 {
			last = true
			f.Count = 0
			if h.FsSilence() {
				f.Mode = PcmSil
				t.SilReq = true
			} else {
				f.Mode = PcmB1
			}
			h.FsEdEnd()
		}
	case PcmSil:
		fill(b, 0)
	case PcmB1:
		fill(b, 1)
		if f.Count >= 48 {
			f.Mode = PcmData
		}
	case PcmData:
		h.FsData(b)
	}
	return last
}

// fill sets each byte of b to v.
func fill(b []byte, v byte) {
	for i := range b {
		b[i] = v
	}
}
