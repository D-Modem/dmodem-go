// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package v34

// SyncFrameMax is the most bits of a frame that SyncFrames takes.
const SyncFrameMax = 3000

// V90JaMax is the most bits of a DIL descriptor.
const V90JaMax = 2800

// The kinds of frames of SyncFrames.
const (
	SyncDil90 = iota // V.90's Ja: its length at bit 50
	SyncCP90         // V.90's CP and CPt: their length at bit 129
	SyncDil92        // V.92's Ja: its length at bit 50
	SyncCP92         // V.92's CPt, CPu, CPus and SUVu (CPus and SUVu: 51 bits)
)

// The results of SyncFrames.Add and SyncFrames.Bit.
const (
	SyncNone      = 0  // the frame goes on
	SyncGood      = 1  // a frame with a good CRC
	SyncBadCRC    = -1 // a frame with a bad CRC
	SyncBadLength = -2 // a header that gives no length the frame may have
)

// SyncFrames finds and collects the frames of V.90 that start with the
// sync of MP (17 ones and a zero) and have their length in their
// header: Ja (the DIL descriptor) and CP.
type SyncFrames struct {
	Kind int
	max  int    // the longest frame taken
	sr   uint32 // Bit's last bits, the newest in bit 0
	// B has the frame from its sync on, Len its length when known.
	B   [SyncFrameMax]byte
	n   int // bits in B: 0 while there is no frame
	Len int
}

// Init clears the frames, for frames of the kind kind of at most maxLen
// bits.
//
//   - kind: SyncDil90, SyncCP90, SyncDil92 or SyncCP92.
//   - maxLen: the most bits of a frame (at most SyncFrameMax).
func (f *SyncFrames) Init(kind, maxLen int) {
	*f = SyncFrames{Kind: kind, max: min(maxLen, SyncFrameMax)}
}

// Start begins a frame: its sync goes into B.
func (f *SyncFrames) Start() {
	for i := range 17 {
		f.B[i] = 1
	}
	f.B[17] = 0
	f.n = 18
	f.Len = 0
}

// Busy tells that a frame is in progress.
func (f *SyncFrames) Busy() bool { return f.n != 0 }

// Drop drops the frame in progress.
func (f *SyncFrames) Drop() { f.n = 0 }

// Frame returns the last frame that Add returned (Len bits).
func (f *SyncFrames) Frame() []byte { return f.B[:f.Len] }

// Bit takes a bit. While no frame is in progress, it looks for the sync
// in the bits; then it is Add.
//
//   - x: the bit, 0 or 1.
func (f *SyncFrames) Bit(x int) int {
	f.sr = f.sr<<1 | uint32(x&1)
	if f.n == 0 {
		if f.sr&0x3FFFF == 0x3FFFE {
			f.Start()
		}
		return SyncNone
	}
	return f.Add(x)
}

// Add takes a bit of the frame that Start began. It returns SyncGood
// when the frame ends with a good CRC (Len bits in B), SyncBadCRC when
// it ends with a bad one, SyncBadLength when its header gives no length
// that it may have (the frame is dropped), and SyncNone until then.
//
//   - x: the bit, 0 or 1.
func (f *SyncFrames) Add(x int) int {
	f.B[f.n] = byte(x & 1)
	f.n++
	cp := f.Kind == SyncCP90 || f.Kind == SyncCP92
	switch {
	case (f.Kind == SyncDil90 || f.Kind == SyncDil92) && f.n == 50:
		if f.Kind == SyncDil90 {
			f.Len = V90DilLength(f.B[:f.n])
		} else {
			f.Len = V92DilLength(f.B[:f.n])
		}
		if f.Len <= 50 || f.Len > f.max {
			f.n = 0
			return SyncBadLength
		}
	case f.Kind == SyncCP92 && f.n == 19 && f.B[18] != 0,
		f.Kind == SyncCP92 && f.n == 21 && f.B[18] == 0 && Field(f.B[:], 19, 2) == 2:
		// SUVu and CPus
		f.Len = 51
	case cp && f.n == 129 && f.Len == 0:
		f.Len = V90CpLength(f.B[:f.n])
		if f.Len <= 129 || f.Len > f.max {
			f.n = 0
			return SyncBadLength
		}
	}
	if f.Len != 0 && f.n == f.Len {
		f.n = 0
		if frameCRCOK(f.B[:f.Len], f.Len-16) {
			return SyncGood
		}
		return SyncBadCRC
	}
	if f.n >= f.max {
		f.n = 0
	}
	return SyncNone
}
