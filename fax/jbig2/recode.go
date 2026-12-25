// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

import (
	"bytes"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/t45"
)

// The recoder: each segment decoded, then coded again from its tape.

// replay is the encoder side of a tape: the encoder's contexts for each
// of the decoder's contexts.
type replay struct {
	ia map[any]*iaCx
	cx map[any]*[]mqCx
}

// cxOf returns the encoder's contexts for the decoder's contexts of
// event e.
func (r *replay) cxOf(e *tapeEv) *[]mqCx {
	c := r.cx[e.cx]
	if c == nil {
		v := append([]mqCx(nil), e.cx0...)
		c = &v
		r.cx[e.cx] = c
	}
	return c
}

// mq encodes the arithmetic coding event e with enc. It returns false if
// e is not such an event.
func (r *replay) mq(enc *mqEnc, e *tapeEv) bool {
	switch e.kind {
	case tapeInt:
		ia := r.ia[e.cx]
		if ia == nil {
			ia = new(iaCx)
			r.ia[e.cx] = ia
		}
		iaEncode(enc, ia, e.v, e.oob)
	case tapeIAID:
		cx := r.cxOf(e)
		if len(*cx) < 1<<e.n {
			*cx = append(*cx, make([]mqCx, 1<<e.n-len(*cx))...)
		}
		iaidEncode(enc, *cx, e.n, uint32(e.v))
	case tapeGen:
		genericEncode(enc, r.cxOf(e), e.gp, e.bm)
	case tapeRef:
		refineEncode(enc, r.cxOf(e), e.rp, e.bm)
	default:
		return false
	}
	return true
}

// replayMMR returns the MMR coding of the bitmap of event e: with an
// EOFB if the decoder read one (the octets that it read are the size of
// the data with an EOFB).
func replayMMR(e *tapeEv) []byte {
	if e.bm.W == 0 || e.bm.H == 0 {
		return nil
	}
	bits := pack(e.bm)
	data := t4.MMREncode(bits, e.bm.W, e.bm.H, false)
	if len(data) != int(e.n) {
		if eofb := t4.MMREncode(bits, e.bm.W, e.bm.H, true); len(eofb) == int(e.n) {
			data = eofb
		}
	}
	return data
}

// block returns the octets of the events from ev[*i]: tapeAlign, then
// one tapeMMR or the events from tapeSub to tapeSubEnd. *i goes to the
// last of these events. It returns false if the events are not such a
// block.
func (r *replay) block(ev []tapeEv, i *int) ([]byte, bool) {
	k := *i
	if k < len(ev) && ev[k].kind == tapeAlign {
		k++
	}
	if k >= len(ev) {
		return nil, false
	}
	if ev[k].kind == tapeMMR {
		*i = k
		return replayMMR(&ev[k]), true
	}
	if ev[k].kind != tapeSub {
		return nil, false
	}
	var sub mqEnc
	sub.init()
	for k++; k < len(ev) && ev[k].kind != tapeSubEnd; k++ {
		if !r.mq(&sub, &ev[k]) {
			return nil, false
		}
	}
	if k >= len(ev) {
		return nil, false
	}
	*i = k
	return sub.flush(nil, false), true
}

// putOctets appends a whole number of octets to b.
func putOctets(b *bitOut, d []byte) {
	b.align()
	b.buf = append(b.buf, d...)
	b.n += 8 * len(d)
}

// replayTape codes the events of tape t again, to o. The arithmetic data
// ends with the marker octet 0xAC if marker. It returns false when the
// tape is not valid.
func replayTape(t *tape, marker bool, o []byte) ([]byte, bool) {
	r := replay{ia: map[any]*iaCx{}, cx: map[any]*[]mqCx{}}
	var enc mqEnc
	var b bitOut
	mq := false
	for i := 0; i < len(t.ev); i++ {
		e := &t.ev[i]
		switch e.kind {
		case tapeInt, tapeIAID, tapeGen, tapeRef:
			if !mq {
				enc.init()
				mq = true
			}
			r.mq(&enc, e)
		case tapeHuff:
			if !e.size {
				e.tab.encode(&b, e.v, e.oob)
				break
			}
			// code the data first: its size is the value
			i++
			d, ok := r.block(t.ev, &i)
			if !ok {
				return nil, false
			}
			e.tab.encode(&b, int32(len(d)), false)
			putOctets(&b, d)
		case tapeBits:
			b.put(uint32(e.v), int(e.n))
		case tapeAlign:
			b.align()
		case tapeMMR:
			putOctets(&b, replayMMR(e))
		case tapeRaw:
			putOctets(&b, pack(e.bm))
		default:
			return nil, false
		}
	}
	o = append(o, b.buf...)
	if mq {
		o = enc.flush(o, marker)
	}
	return o, true
}

// recodeData returns the data of a segment coded again from its tape t.
func recodeData(t *tape, d []byte) ([]byte, bool) {
	at, end := t.at, t.end
	if !t.coded || at > end || end > len(d) {
		return append([]byte(nil), d...), true
	}
	marker := end-at >= 2 && d[end-2] == 0xff && d[end-1] == 0xac
	o, ok := replayTape(t, marker, append([]byte(nil), d[:at]...))
	if !ok {
		return nil, false
	}
	if !t.hasT45 {
		return append(o, d[end:]...), true
	}
	// the colour section of a text region, and SBCOLSECTSIZE
	cs := t45.Encode(t.t45, nil)
	return put32(append(o, cs...), uint32(len(cs))+4), true
}

// Recode decodes the JBIG2 data in (a file of D.4, or the segments of
// D.3) and codes it again: the same segments, with the same parameters
// and the same coding decisions (values, symbol bitmaps, region
// bitmaps), coded by the coders of the encoder. If the coders make the
// same octets as the coders that made in, the result is the same as in.
// It returns the new data and the number of segments with coded data,
// or false if in does not decode (or has a segment of unknown length).
func Recode(in []byte) ([]byte, uint32, bool) {
	st := state{segs: map[uint32]*segment{}, pageState: map[uint32]*pageState{}}
	var pages []*Page
	budget := int64(16 * MaxPels)
	var out []byte
	p := 0
	random := false
	if len(in) >= 9 && bytes.Equal(in[:8], fileID) {
		p = 9
		if in[8]&2 == 0 {
			p += 4
		}
		random = in[8]&1 == 0
		if p > len(in) {
			return nil, 0, false
		}
		out = append(out, in[:p]...)
	}
	// the headers, and where the data of each one is
	type head struct {
		s        segment
		dlen     uint32
		at, hlen int // its header in in
	}
	var heads []head
	var dataAt []int
	for p < len(in) {
		s, dlen, hlen, ok := headerParse(in[p:])
		if !ok || dlen == 0xffffffff {
			return nil, 0, false // (no unknown lengths)
		}
		h := head{s, dlen, p, hlen}
		p += hlen
		if !random {
			if uint64(dlen) > uint64(len(in)-p) {
				return nil, 0, false
			}
			dataAt = append(dataAt, p)
			p += int(dlen)
		}
		heads = append(heads, h)
		if s.typ == segEndOfFile || len(heads) > 65536 {
			break
		}
	}
	if random {
		for _, h := range heads {
			if uint64(h.dlen) > uint64(len(in)-p) {
				return nil, 0, false
			}
			dataAt = append(dataAt, p)
			p += int(h.dlen)
		}
	}
	// each segment decoded and coded again
	recoded := uint32(0)
	datas := make([][]byte, len(heads))
	for i, h := range heads {
		t := &tape{}
		t.clear()
		s := new(segment)
		*s = h.s
		st.segs[s.number] = s
		st.tape = t
		data := in[dataAt[i] : dataAt[i]+int(h.dlen)]
		ok := st.segDecode(&pages, s, data, -1, &budget)
		st.tape = nil
		if !ok {
			return nil, 0, false
		}
		if datas[i], ok = recodeData(t, data); !ok {
			return nil, 0, false
		}
		if t.coded {
			recoded++
		}
	}
	// the headers (each with its new data length) and the data
	for i, h := range heads {
		out = append(out, in[h.at:h.at+h.hlen-4]...)
		out = put32(out, uint32(len(datas[i])))
		if !random {
			out = append(out, datas[i]...)
		}
	}
	if random {
		for _, d := range datas {
			out = append(out, d...)
		}
	}
	return out, recoded, true
}

// SymCodesDecode decodes the code lengths of a symbol ID Huffman table
// (T.88 7.4.3.1.7) of nsyms symbols. It returns them and the octets read,
// or -1. (For the tests.)
func SymCodesDecode(d []byte, nsyms uint32) ([]uint8, int) {
	in := bitIn{d: d}
	t := symCodesParse(&in, nsyms)
	if t == nil {
		return nil, -1
	}
	lens := make([]uint8, len(t.lines))
	for i, l := range t.lines {
		lens[i] = l.plen
	}
	return lens, in.octet()
}

// SymCodesEncode encodes a symbol ID Huffman table of code lengths lens.
// (For the tests.)
func SymCodesEncode(lens []uint8) []byte {
	var b bitOut
	putSymCodes(&b, lens)
	return b.buf
}
