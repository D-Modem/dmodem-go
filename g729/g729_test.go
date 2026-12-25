// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package g729

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The serial format of the vectors of the Recommendation: SYNC, the
// count of bits, then one word for each bit.
const (
	serialLen = 82
	serSync   = 0x6b21
	serBit1   = 0x0081
	serBit0   = 0x007f
)

// words returns the 16-bit little-endian words of a file (nil if it is
// not there).
func words(t *testing.T, file string) []int16 {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	w := make([]int16, len(b)/2)
	for i := range w {
		w[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return w
}

// vectorDir returns the directory of the vectors of the Recommendation
// ($DMODEM_G729_VECTORS), or skips the test.
func vectorDir(t *testing.T, probe string) string {
	t.Helper()
	dir := os.Getenv("DMODEM_G729_VECTORS")
	if dir == "" {
		t.Skip("set DMODEM_G729_VECTORS to the G.729 test vectors " +
			"(docs/specs/fetch_g729.sh of D-Modem)")
	}
	if _, err := os.Stat(filepath.Join(dir, probe)); err != nil {
		t.Skipf("no %s in %s", probe, dir)
	}
	return dir
}

// toSerial puts the parameters of a frame into the serial format.
func toSerial(prm *[Prms]int16, serial []int16) {
	serial[0] = serSync
	serial[1] = 80
	p := 2
	for i, n := range prmBits {
		for b := int(n) - 1; b >= 0; b-- {
			serial[p] = serBit0
			if prm[i]>>uint(b)&1 != 0 {
				serial[p] = serBit1
			}
			p++
		}
	}
}

// fromSerial gets the parameters of a frame from the serial format, and
// tells whether the frame is erased (a zero word).
func fromSerial(serial []int16, prm *[Prms]int16) bool {
	erased := false
	for i := 2; i < serialLen; i++ {
		erased = erased || serial[i] == 0
	}
	p := 2
	for i, n := range prmBits {
		v := 0
		for b := uint(0); b < n; b++ {
			v <<= 1
			if serial[p] == serBit1 {
				v |= 1
			}
			p++
		}
		prm[i] = int16(v)
	}
	return erased
}

// TestPack checks that the octets of a frame are its bits in order, and
// that they come back.
func TestPack(t *testing.T) {
	prm := [Prms]int16{0xa5, 0x2c3, 0x81, 1, 0x1abc, 0x9, 0x55, 0x13, 0x0f0f,
		0x6, 0x2a}
	var serial [serialLen]int16
	toSerial(&prm, serial[:])
	var oct [FrameOctets]byte
	Pack(&prm, oct[:])
	for i := 0; i < 80; i++ {
		if got, want := oct[i/8]>>(7-uint(i%8))&1 == 1, serial[2+i] == serBit1; got != want {
			t.Errorf("bit %d: %v, want %v", i, got, want)
		}
	}
	var back [Prms]int16
	Unpack(oct[:], &back)
	if back != prm {
		t.Errorf("unpacked %v, want %v", back, prm)
	}
}

// TestPackSID checks that the octets of a SID frame are its 15 bits and
// a 0, and that they come back.
func TestPackSID(t *testing.T) {
	prm := [SidPrms]int16{1, 0x15, 0x9, 0x1e}
	var oct [SidOctets]byte
	PackSID(&prm, oct[:])
	// 1 10101 1001 11110 0
	if oct != [2]byte{0xd6, 0x7c} {
		t.Errorf("packed %x, want d67c", oct)
	}
	var back [SidPrms]int16
	UnpackSID(oct[:], &back)
	if back != prm {
		t.Errorf("unpacked %v, want %v", back, prm)
	}
}

// chirp returns n samples of a tone and a chirp.
func chirp(n int) []int16 {
	in := make([]int16, n)
	for i := range in {
		t := float64(i) / 8000
		f := 300 + 400*t
		in[i] = int16(6000*math.Sin(2*math.Pi*f*t) +
			3000*math.Sin(2*math.Pi*1.7*f*t))
	}
	return in
}

// TestRoundTrip puts a tone and a chirp through the encoder and the
// decoder. What comes out is like what went in (the delay of the coder
// is 40 samples, its look-ahead). A lost frame is concealed, and a
// reset starts again.
func TestRoundTrip(t *testing.T) {
	enc, dec := NewEncoder(), NewDecoder()
	in := chirp(8000)
	var out []int16
	for i := 0; i+Frame <= len(in); i += Frame {
		var oct [FrameOctets]byte
		var pcm [Frame]int16
		if n := enc.EncodeOctets(in[i:], oct[:]); n != FrameOctets {
			t.Fatalf("frame %d: %d octets", i/Frame, n)
		}
		dec.DecodeOctets(oct[:], pcm[:])
		out = append(out, pcm[:]...)
	}
	// The energy of the signal against that of the error, once
	// settled.
	var sig, e float64
	for i := 800; i+40 < len(out); i++ {
		sig += float64(in[i]) * float64(in[i])
		d := float64(out[i+40]) - float64(in[i])
		e += d * d
	}
	if snr := 10 * math.Log10(sig/e); snr < 3 {
		t.Errorf("SNR %.1f dB, want 3 dB or more", snr)
	}

	// A lost frame: something like the last one, not silence.
	var pcm [Frame]int16
	dec.Erase(pcm[:])
	var en float64
	for _, v := range pcm {
		en += float64(v) * float64(v)
	}
	if en == 0 {
		t.Error("the concealed frame is silence")
	}

	// The same input from a reset gives the same bits.
	var a, b [FrameOctets]byte
	enc.Reset()
	enc.EncodeOctets(in, a[:])
	NewEncoder().EncodeOctets(in, b[:])
	if a != b {
		t.Errorf("after a reset %x, new %x", a, b)
	}
}

// TestDTX puts silence through the encoder with DTX: SID frames and
// nothing come out, and comfort noise comes back. Speech after it is
// speech again.
func TestDTX(t *testing.T) {
	enc, dec := NewEncoder(), NewDecoder()
	enc.SetDTX(true)
	seed := uint32(1)
	var counts [3]int
	after := 0
	var noiseIn, noiseOut float64
	for f := 0; f < 600; f++ {
		var pcm, out [Frame]int16
		for i := range pcm {
			seed = seed*1103515245 + 12345
			n := (float64(seed>>16&0x7fff)/32768 - 0.5) * 200
			tm := float64(f*Frame+i) / 8000
			v := 0.0
			// Speech-like bursts in the first and the last second.
			if f < 100 || f >= 500 {
				v = 4000 * math.Sin(2*math.Pi*220*tm) *
					(0.6 + 0.4*math.Sin(2*math.Pi*3*tm))
			}
			pcm[i] = int16(v + n)
		}
		var oct [FrameOctets]byte
		n := enc.EncodeOctets(pcm[:], oct[:])
		switch n {
		case FrameOctets:
			counts[Speech]++
			if f >= 500 {
				after++
			}
		case SidOctets:
			counts[SID]++
		case 0:
			counts[None]++
		default:
			t.Fatalf("frame %d: %d octets", f, n)
		}
		dec.DecodeOctets(oct[:n], out[:])
		if f >= 300 && f < 480 {
			for i := range pcm {
				noiseIn += float64(pcm[i]) * float64(pcm[i])
				noiseOut += float64(out[i]) * float64(out[i])
			}
		}
	}
	// Most of the silence is not sent; some SID frames describe it.
	if counts[None] <= 250 || counts[SID] <= 1 || after <= 80 {
		t.Errorf("%d none, %d SID, %d speech after the silence",
			counts[None], counts[SID], after)
	}
	// The comfort noise is about as loud as the noise (within 10 dB).
	if db := 10 * math.Log10(noiseOut/noiseIn); math.Abs(db) >= 10 {
		t.Errorf("comfort noise at %.1f dB of the noise", db)
	}

	// Without DTX every frame is speech.
	enc.SetDTX(false)
	enc.Reset()
	var zero [Frame]int16
	var oct [FrameOctets]byte
	for f := 0; f < 50; f++ {
		if n := enc.EncodeOctets(zero[:], oct[:]); n != FrameOctets {
			t.Fatalf("frame %d without DTX: %d octets", f, n)
		}
	}
}

// TestVectors checks the coder against the vectors of the
// Recommendation: each .IN through the encoder gives its .BIT, and each
// .BIT through the decoder gives its .PST, word for word.
func TestVectors(t *testing.T) {
	dir := vectorDir(t, "SPEECH.BIT")
	for _, name := range []string{"ALGTHM", "FIXED", "LSP", "PITCH", "SPEECH",
		"TAME", "TEST"} {
		in := words(t, filepath.Join(dir, name+".IN"))
		bit := words(t, filepath.Join(dir, name+".BIT"))
		frames := len(in) / Frame
		if len(bit) != frames*serialLen {
			t.Fatalf("%s: %d words in .BIT for %d frames", name, len(bit),
				frames)
		}
		enc := NewEncoder()
		bad, first := 0, 0
		for f := 0; f < frames; f++ {
			var prm [Prms]int16
			var serial [serialLen]int16
			enc.Encode(in[f*Frame:], &prm)
			toSerial(&prm, serial[:])
			for i := range serial {
				if serial[i] != bit[f*serialLen+i] {
					if bad == 0 {
						first = f
					}
					bad++
					break
				}
			}
		}
		if bad != 0 {
			t.Errorf("%s.IN: %d of %d frames differ, the first %d", name, bad,
				frames, first)
		}
	}

	for _, n := range [][2]string{{"ALGTHM", "PST"}, {"ERASURE", "PST"},
		{"FIXED", "PST"}, {"LSP", "PST"}, {"OVERFLOW", "PST"},
		{"PARITY", "PST"}, {"PITCH", "PST"}, {"SPEECH", "PST"},
		{"TAME", "PST"}, {"TEST", "pst"}} {
		bit := words(t, filepath.Join(dir, n[0]+".BIT"))
		pst := words(t, filepath.Join(dir, n[0]+"."+n[1]))
		frames := len(bit) / serialLen
		if len(pst) != frames*Frame {
			t.Fatalf("%s: %d words in .%s for %d frames", n[0], len(pst), n[1],
				frames)
		}
		dec := NewDecoder()
		bad, first := 0, 0
		for f := 0; f < frames; f++ {
			var prm [Prms]int16
			var pcm [Frame]int16
			erased := fromSerial(bit[f*serialLen:], &prm)
			dec.Decode(&prm, erased, pcm[:])
			for i := range pcm {
				if pcm[i] != pst[f*Frame+i] {
					if bad == 0 {
						first = f
					}
					bad++
					break
				}
			}
		}
		if bad != 0 {
			t.Errorf("%s.BIT: %d of %d frames differ, the first %d", n[0], bad,
				frames, first)
		}
	}
}

// toSerialB puts a frame of Annex B into the serial format: SYNC, the
// count of bits (80 speech, 16 a SID frame in octet mode, 0 none), the
// bits. It returns the length.
func toSerialB(typ Type, prm *[Prms]int16, serial []int16) int {
	serial[0] = serSync
	switch typ {
	case Speech:
		toSerial(prm, serial)
		return serialLen
	case None:
		serial[1] = 0
		return 2
	}
	serial[1] = 16
	p := 2
	for i, n := range sidBits {
		for b := int(n) - 1; b >= 0; b-- {
			serial[p] = serBit0
			if prm[i]>>uint(b)&1 != 0 {
				serial[p] = serBit1
			}
			p++
		}
	}
	serial[p] = serBit0
	return 18
}

// TestVectorsAnnexB checks Annex B against the vectors of the
// Recommendation for Annex A (its test_ab.bat): each tstseqN.bin
// through the encoder with DTX gives tstseqNa.bit frame for frame, and
// each .bit through the decoder gives its .out.
func TestVectorsAnnexB(t *testing.T) {
	dir := vectorDir(t, "tstseq1a.bit")
	for n := 1; n <= 4; n++ {
		name := "tstseq" + string(rune('0'+n))
		in := words(t, filepath.Join(dir, name+".bin"))
		bit := words(t, filepath.Join(dir, name+"a.bit"))
		enc := NewEncoder()
		enc.SetDTX(true)
		frames := len(in) / Frame
		pos, bad, first := 0, 0, 0
		var types [3]int
		for f := 0; f < frames; f++ {
			var prm [Prms]int16
			var serial [serialLen]int16
			typ := enc.Encode(in[f*Frame:], &prm)
			types[typ]++
			l := toSerialB(typ, &prm, serial[:])
			same := pos+l <= len(bit)
			for i := 0; same && i < l; i++ {
				same = serial[i] == bit[pos+i]
			}
			if !same {
				if bad == 0 {
					first = f
				}
				bad++
			}
			// Stay in step with the length of the reference frame.
			if pos+1 < len(bit) {
				pos += 2 + int(bit[pos+1])
			} else {
				pos += l
			}
		}
		if bad != 0 {
			t.Errorf("%s.bin: %d of %d frames differ, the first %d "+
				"(%d speech, %d SID, %d none)", name, bad, frames, first,
				types[Speech], types[SID], types[None])
		}
		if pos != len(bit) {
			t.Errorf("%s: %d of %d words", name, pos, len(bit))
		}
	}

	for _, n := range [][2]string{{"tstseq1a.bit", "tstseq1a.out"},
		{"tstseq2a.bit", "tstseq2a.out"}, {"tstseq3a.bit", "tstseq3a.out"},
		{"tstseq4a.bit", "tstseq4a.out"}, {"tstseq5.bit", "tstseq5a.out"},
		{"tstseq6.bit", "tstseq6a.out"}} {
		bit := words(t, filepath.Join(dir, n[0]))
		out := words(t, filepath.Join(dir, n[1]))
		dec := NewDecoder()
		pos, f, bad, first := 0, 0, 0, 0
		for pos+2 <= len(bit) {
			serial := bit[pos:]
			nb := int(serial[1])
			if pos+2+nb > len(bit) {
				t.Fatalf("%s: a frame past the end", n[0])
			}
			erased := false
			if nb != 0 {
				for i := 0; i < nb; i++ {
					erased = erased || serial[2+i] == 0
				}
			} else {
				erased = serial[0] != serSync
			}
			var prm [Prms]int16
			var pcm [Frame]int16
			typ := None
			switch nb {
			case 80:
				typ = Speech
				fromSerial(serial, &prm)
			case 15, 16:
				typ = SID
				p := 2
				for i, nbits := range sidBits {
					v := 0
					for b := uint(0); b < nbits; b++ {
						v <<= 1
						if serial[p] == serBit1 {
							v |= 1
						}
						p++
					}
					prm[i] = int16(v)
				}
			}
			dec.DecodeType(typ, prm[:], erased, pcm[:])
			same := (f+1)*Frame <= len(out)
			for i := 0; same && i < Frame; i++ {
				same = pcm[i] == out[f*Frame+i]
			}
			if !same {
				if bad == 0 {
					first = f
				}
				bad++
			}
			pos += 2 + nb
			f++
		}
		if f*Frame != len(out) {
			t.Errorf("%s: %d frames, %d samples", n[0], f, len(out))
		}
		if bad != 0 {
			t.Errorf("%s: %d of %d frames differ, the first %d", n[0], bad, f,
				first)
		}
	}
}

// TestMacSaturation checks that lMac and lMsu, which add in one 64-bit
// step, give the result and the flag of lAdd(lMult()) and
// lSub(lMult()), at the edges.
func TestMacSaturation(t *testing.T) {
	accs := []int32{0, 1, -1, max32, min32, max32 - 3, min32 + 3, 0x40000000,
		-0x40000000}
	vals := []int16{0, 1, -1, max16, min16, 2, -2, 0x4000, -0x4000}
	for _, acc := range accs {
		for _, a := range vals {
			for _, b := range vals {
				var o1, o2 fx
				if got, want := o1.lMac(acc, a, b), o2.lAdd(acc, o2.lMult(a, b)); got != want || o1.ovf != o2.ovf {
					t.Errorf("lMac(%d, %d, %d) = %d %v, want %d %v", acc, a, b,
						got, o1.ovf, want, o2.ovf)
				}
				o1, o2 = fx{}, fx{}
				if got, want := o1.lMsu(acc, a, b), o2.lSub(acc, o2.lMult(a, b)); got != want || o1.ovf != o2.ovf {
					t.Errorf("lMsu(%d, %d, %d) = %d %v, want %d %v", acc, a, b,
						got, o1.ovf, want, o2.ovf)
				}
			}
		}
	}
}
