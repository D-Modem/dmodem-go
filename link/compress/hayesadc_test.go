// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/rand/v2"
	"os"
	"testing"
)

// newAdc returns a Hayes ADC coder, ready for a stream.
func newAdc() *HayesAdc {
	a := new(HayesAdc)
	a.Init()
	return a
}

// adcTake returns all the output of a.
func adcTake(a *HayesAdc) []byte {
	var v []byte
	buf := make([]byte, 64)
	for n := a.Out(buf); n > 0; n = a.Out(buf) {
		v = append(v, buf[:n]...)
	}
	return v
}

// adcEncFrame encodes one frame: each character, then the flush.
func adcEncFrame(e *HayesAdc, in []byte) []byte {
	for _, c := range in {
		e.Encode(c)
	}
	e.FlushEncoder()
	return adcTake(e)
}

// adcDecFrame decodes one received frame.
func adcDecFrame(d *HayesAdc, in []byte) []byte {
	var v []byte
	for _, c := range in {
		d.Decode(c)
		v = append(v, adcTake(d)...)
	}
	d.FlushDecoder()
	return append(v, adcTake(d)...)
}

// TestAdcFirmwareVectors encodes the frames of the firmware's vectors:
// for each connection a new encoder, the output the same as the
// firmware's octet for octet, and the decoder gives back each frame.
func TestAdcFirmwareVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/hayes_adc_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var conns []struct {
		Name   string
		Frames []struct{ In, Out string }
	}
	if err := json.Unmarshal(data, &conns); err != nil {
		t.Fatal(err)
	}
	frames := 0
	for _, c := range conns {
		enc, dec := newAdc(), newAdc()
		for i, f := range c.Frames {
			in, _ := hex.DecodeString(f.In)
			want, _ := hex.DecodeString(f.Out)
			if got := adcEncFrame(enc, in); !bytes.Equal(got, want) {
				t.Errorf("%s frame %d: %x", c.Name, i, got)
			}
			if got := adcDecFrame(dec, want); !bytes.Equal(got, in) {
				t.Errorf("%s frame %d decoded: %x", c.Name, i, got)
			}
			frames++
		}
	}
	if frames != 43 {
		t.Errorf("%d frames", frames)
	}
}

// TestAdcRoundTrip sends texts in frames of 128 characters: random
// octets, long runs (more than 15 and more than 30 equal characters),
// many FAh, and a small alphabet. The stream continues from frame to
// frame.
func TestAdcRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	var texts [][]byte
	v := make([]byte, 6000)
	for i := range v {
		v[i] = byte(r.Uint32())
	}
	texts = append(texts, v)
	v = nil
	for _, n := range []int{4, 15, 16, 17, 30, 31, 32, 45, 200, 3, 1} {
		v = append(v, bytes.Repeat([]byte{byte('A' + n%7)}, n)...)
	}
	texts = append(texts, v)
	v = bytes.Repeat([]byte{0xfa}, 500)
	for i := range 300 {
		c := byte(0xfa)
		if i%3 == 0 {
			c = byte(r.Uint32())
		}
		v = append(v, c)
	}
	texts = append(texts, v)
	small := []byte{'a', 'b', ' ', '\r', '\n', 0xfa, 0x03, 0xff, 0x00}
	v = make([]byte, 20000)
	for i := range v {
		v[i] = small[r.IntN(len(small))]
	}
	texts = append(texts, v)

	for _, text := range texts {
		enc, dec := newAdc(), newAdc()
		var back []byte
		wire := 0
		for i := 0; i < len(text); i += 128 {
			f := adcEncFrame(enc, text[i:min(len(text), i+128)])
			wire += len(f)
			back = append(back, adcDecFrame(dec, f)...)
		}
		if !bytes.Equal(back, text) {
			t.Errorf("%d octets: not the same", len(text))
		}
		t.Logf("adc: %d octets -> %d octets", len(text), wire)
	}
}

// TestAdcDecoderReset checks that FAh 00h and FAh 01h set the decoder's
// model to its initial values: it then decodes what a new encoder codes.
func TestAdcDecoderReset(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	pick := func(n int, alphabet string) []byte {
		v := make([]byte, n)
		for i := range v {
			v[i] = alphabet[r.IntN(len(alphabet))]
		}
		return v
	}
	for _, second := range []byte{0x00, 0x01} {
		enc, dec := newAdc(), newAdc()
		a, b := pick(400, "etaoin shrdlu"), pick(300, "zyxwvu 0123")
		if got := adcDecFrame(dec, adcEncFrame(enc, a)); !bytes.Equal(got, a) {
			t.Fatalf("first frame: %x", got)
		}
		fb := append([]byte{0xfa, second}, adcEncFrame(newAdc(), b)...)
		if got := adcDecFrame(dec, fb); !bytes.Equal(got, b) {
			t.Errorf("after FAh %02x: %x", second, got)
		}
	}
}

// TestAdcEscapeNotSplit checks that the encoder never ends its output
// between FAh and the octet after it, for any size of Out.
func TestAdcEscapeNotSplit(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	enc := newAdc()
	for range 2000 {
		enc.Encode(byte(r.Uint32()))
	}
	enc.FlushEncoder()
	buf := make([]byte, 7)
	pieces := 0
	for {
		n := enc.Out(buf[:1+r.IntN(7)])
		if n == 0 {
			break
		}
		if buf[n-1] == 0xfa && enc.Pending() != 0 {
			t.Fatalf("FAh at the end with %d octets left", enc.Pending())
		}
		pieces++
	}
	if pieces < 100 {
		t.Errorf("%d pieces", pieces)
	}
}

// BenchmarkAdcEncode measures the ADC encoder on benchText.
func BenchmarkAdcEncode(b *testing.B) { benchEncode(b, func() Coder { return newAdc() }) }

// BenchmarkAdcDecode measures the ADC decoder on benchText.
func BenchmarkAdcDecode(b *testing.B) { benchDecode(b, func() Coder { return newAdc() }) }
