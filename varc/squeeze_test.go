// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package varc

import (
	"bytes"
	"testing"
)

// zPair is two ends' compression with the frames between them, which
// can be lost, and a line each way that delivers in order.
type zPair struct {
	s      [2]Squeeze
	now    uint64
	line   [2][]byte
	got    [2][]byte
	deaf   bool
	frames int
	// drop, when set, loses frame b of end k
	drop func(k int, b []byte) bool
}

// tick runs a tenth of a second: the frames each way, then the lines.
func (p *zPair) tick() {
	p.now += 801
	var b [2][]byte
	var said [2]bool
	for k := range 2 {
		if b[k], said[k] = p.s[k].Say(p.now, 8000); said[k] {
			p.frames++
		}
	}
	for k := range 2 {
		if said[k] && !p.deaf && (p.drop == nil || !p.drop(k, b[k])) {
			p.line[1-k] = append(p.line[1-k], p.s[1-k].Hear(b[k])...)
		}
	}
	for k := range 2 {
		p.got[1-k] = append(p.got[1-k], p.s[1-k].Read(p.line[k])...)
		p.line[k] = nil
	}
}

// write writes d at end k.
func (p *zPair) write(k int, d []byte) { p.line[k] = append(p.line[k], p.s[k].Write(d)...) }

// TestSqueezeAgrees checks that each pair of ends agrees on the best
// method that both have, while the stream runs, and then says nothing
// more.
func TestSqueezeAgrees(t *testing.T) {
	for _, c := range []struct{ a, b, each byte }{
		{ZAll, ZAll, ZLZ}, {ZAll, ZV44 | ZV42bis, ZV44}, {ZV42bis, ZAll, ZV42bis}, {ZLZ, ZLZ, ZLZ},
	} {
		var p zPair
		p.s[0].Offer(c.a)
		p.s[1].Offer(c.b)
		var sent [2][]byte
		for i := range 80 {
			// written before, while and after they agree
			d := text(300+7*i, uint64(i))
			p.write(0, d)
			sent[0] = append(sent[0], d...)
			d = d[:len(d)/2]
			p.write(1, d)
			sent[1] = append(sent[1], d...)
			p.tick()
		}
		for range 5 {
			p.tick()
		}
		if !bytes.Equal(p.got[1], sent[0]) || !bytes.Equal(p.got[0], sent[1]) {
			t.Fatalf("%d/%d: streams %d of %d, %d of %d", c.a, c.b, len(p.got[1]), len(sent[0]), len(p.got[0]), len(sent[1]))
		}
		for k := range 2 {
			if p.s[k].MethodOut() != c.each || p.s[k].MethodIn() != c.each || p.s[k].Broken() {
				t.Fatalf("%d/%d: end %d %s out, %s in", c.a, c.b, k, SqueezeName(p.s[k].MethodOut()), SqueezeName(p.s[k].MethodIn()))
			}
		}
		if p.s[0].CodedOut*2 >= p.s[0].PlainOut {
			t.Fatalf("%d/%d: %d coded as %d", c.a, c.b, p.s[0].PlainOut, p.s[0].CodedOut)
		}
		// once agreed, nothing more to say
		before := p.frames
		for i := range 50 {
			p.write(0, text(50, uint64(i)))
			p.tick()
		}
		if p.frames != before {
			t.Fatalf("%d/%d: %d frames after the agreement", c.a, c.b, p.frames-before)
		}
	}
}

// TestSqueezeLostFrames checks that lost SQUEEZE frames cost time and
// nothing else.
func TestSqueezeLostFrames(t *testing.T) {
	var p zPair
	p.s[0].Offer(ZLZ)
	p.s[1].Offer(ZLZ)
	var sent []byte
	for i := range 120 {
		// most frames lost, at each stage
		p.deaf = i%7 != 0
		d := text(200, uint64(i))
		p.write(0, d)
		sent = append(sent, d...)
		p.tick()
	}
	p.deaf = false
	for range 10 {
		p.tick()
	}
	if !bytes.Equal(p.got[1], sent) || p.s[0].MethodOut() != ZLZ || p.s[0].Held() != 0 {
		t.Fatalf("%d of %d, %s, %d held", len(p.got[1]), len(sent), SqueezeName(p.s[0].MethodOut()), p.s[0].Held())
	}
}

// TestSqueezeLostAnswer checks that when the one frame that tells end 0
// that end 1 knows its method is lost, end 0 asks again and end 1
// answers (12.1).
func TestSqueezeLostAnswer(t *testing.T) {
	var p zPair
	p.s[0].Offer(ZLZ)
	p.s[1].Offer(ZLZ)
	dropped := false
	p.drop = func(k int, b []byte) bool {
		// end 1's first frame with Heard: lost
		heard := len(b) >= SqueezeBody && !bytes.Equal(b[11:19], bytes.Repeat([]byte{0xFF}, 8))
		if k == 1 && heard && !dropped {
			dropped = true
			return true
		}
		return false
	}
	var sent []byte
	for i := range 40 {
		d := text(200, uint64(i))
		p.write(0, d)
		sent = append(sent, d...)
		p.tick()
	}
	if !dropped || !bytes.Equal(p.got[1], sent) || p.s[0].MethodOut() != ZLZ || p.s[0].Held() != 0 {
		t.Fatalf("dropped %v, %d of %d, %s, %d held", dropped, len(p.got[1]), len(sent), SqueezeName(p.s[0].MethodOut()), p.s[0].Held())
	}
}

// TestSqueezeNone checks no common method, and a far end without
// compression: the stream as it is, and the far end is not asked for
// ever.
func TestSqueezeNone(t *testing.T) {
	w := []byte("plain")
	var p zPair
	p.s[0].Offer(ZV44)
	p.s[1].Offer(ZLZ)
	for range 21 {
		p.write(0, w)
		p.tick()
	}
	if len(p.got[1]) != 5*21 || p.s[0].MethodOut() != 0 || p.s[1].MethodIn() != 0 {
		t.Fatalf("nothing in common: %d octets, %s", len(p.got[1]), SqueezeName(p.s[0].MethodOut()))
	}
	var q zPair
	q.s[0].Offer(ZAll)
	for range 400 {
		q.write(0, w)
		q.tick()
	}
	if len(q.got[1]) != 5*400 {
		t.Fatalf("no far compression: %d octets", len(q.got[1]))
	}
	before := q.frames
	for range 100 {
		q.tick()
	}
	if q.frames != before {
		t.Fatalf("%d frames after 30 s", q.frames-before)
	}
}
