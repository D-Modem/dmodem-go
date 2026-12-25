// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package jbig2

// Symbol dictionaries (6.5).

// dictParams are the parameters of a symbol dictionary (Table 13).
type dictParams struct {
	huff, refagg    bool
	tmpl, rtemplate int
	atx, aty        [4]int16
	ratx, raty      [2]int16
	nex, nnew       uint32
	in              []*Bitmap
	dh, dw, bmsize  *huffTable
	agginst         *huffTable
	// sample: decode as the T.88 sample software does (Annex K; refer
	// to dictDecode)
	sample bool
}

// dictRefAgg decodes one symbol of a symbol dictionary with refinement
// and aggregation (6.5.8.2): ninst instances (ninst > 1, aggregation) or
// the refinement of one symbol (ninst 1), symwidth by hcheight pels. It
// returns nil when the data is not valid.
func (d *dec) dictRefAgg(m *mqDec, in *bitIn, tcx *textCx, tp *textParams, all []*Bitmap,
	codelen uint32, ninst int32, symwidth, hcheight int64, budget *int64) *Bitmap {
	tp.syms = all // (SBSYMS grows with each new symbol)
	if ninst > 1 {
		tp.w, tp.h, tp.ninst, tp.refcorner = int(symwidth), int(hcheight), uint32(ninst), cornerTL
		return d.textDecode(m, in, tcx, tp, nil, budget)
	}
	if ninst != 1 {
		return nil
	}
	ok := true
	var id uint32
	if tp.huff {
		id = in.bits(int(max(codelen, 1)), &ok)
	} else {
		if len(tcx.id) < 1<<codelen {
			tcx.id = make([]mqCx, 1<<codelen)
		}
		id = d.iaidDecode(m, &tcx.id, codelen)
	}
	if !ok || id >= uint32(len(all)) || all[id] == nil {
		return nil
	}
	rdx, r := d.textValue(tp, m, in, tp.rdx, &tcx.rdx)
	if r != 0 {
		return nil
	}
	rdy, r := d.textValue(tp, m, in, tp.rdy, &tcx.rdy)
	if r != 0 {
		return nil
	}
	rsize := int32(0)
	if tp.huff {
		if rsize, r = tp.rsize.decode(in); r != 0 {
			return nil
		}
		d.tape.sizeNext()
	}
	return d.textRefine(tp, m, in, tcx, all[id], int(symwidth), int(hcheight), int(rdx), int(rdy), rsize)
}

// dictDecode decodes a symbol dictionary (6.5.5) from data, with the
// generic and refinement contexts gb and gr. It returns the exported
// symbols, the new symbols, and a count of the octets that are not read
// (Huffman only), or 1 if a collective MMR bitmap is not BMSIZE octets
// long: the dictionary can then be from the sample software. ok is false
// when the data is not valid.
//
// With p.sample, it decodes as the T.88 sample software (Annex K) codes:
//   - A Huffman dictionary codes each symbol of a height class with its
//     own MMR data (with or without an EOFB, to an octet boundary), in
//     the place of one collective bitmap.
//   - With refinement and aggregation (arithmetic only), the IAID codes
//     have log2(SDNUMEXSYMS) bits. Each height class has a width (IADW)
//     and a count (IAAI) of symbols that are each a refinement, then (if
//     symbols are left) one more width and an aggregation of that number
//     of instances. There is no OOB at the end of a height class.
func (d *dec) dictDecode(data []byte, p *dictParams, gb, gr *[]mqCx, budget *int64) (ex, news []*Bitmap, rest int, ok bool) {
	nin := uint32(len(p.in))
	if p.nnew > maxSymbols || p.nex > maxSymbols+nin {
		return nil, nil, 0, false
	}
	total := nin + p.nnew
	codelen := log2up(uint64(total))
	if p.sample && p.refagg {
		codelen = log2up(uint64(p.nex))
	}
	if codelen > maxSymCodeLen || (p.sample && p.refagg && p.huff) {
		// (the sample software has no Huffman refinement mode)
		return nil, nil, 0, false
	}
	in := bitIn{d: data, tape: d.tape}
	var m mqDec
	if !p.huff {
		m.init(data)
	}
	var iadh, iadw, iaex, iaai iaCx
	tcx := textCx{gr: gr}
	all := append([]*Bitmap(nil), p.in...) // SBSYMS: input and new symbols
	// for refinement and aggregation
	tp := textParams{huff: p.huff, refine: true, strips: 1, codelen: codelen,
		rtemplate: p.rtemplate, ratx: p.ratx, raty: p.raty, sample: p.sample}
	if p.huff {
		tp.symcodes = fixedCodes(total, max(codelen, 1))
		tp.fs, tp.ds, tp.dt = stdTable(6), stdTable(8), stdTable(11)
		tp.rdw, tp.rdh, tp.rdx, tp.rdy = stdTable(15), stdTable(15), stdTable(15), stdTable(15)
		tp.rsize = stdTable(1)
	}
	// value decodes a value with table t (Huffman) or ia
	value := func(t *huffTable, ia *iaCx) (int32, int) {
		if p.huff {
			return t.decode(&in)
		}
		return d.iaDecode(&m, ia)
	}
	// spend takes n pels from the budget
	spend := func(n int64) bool {
		*budget -= n + 1
		return *budget >= 0
	}
	var widths []uint32
	ndec := uint32(0)
	hcheight := int64(0)
	mmrShort := false // MMR data that is not BMSIZE long
	for ndec < p.nnew {
		symwidth, totwidth := int64(0), int64(0)
		hcfirst := ndec
		v, r := value(p.dh, &iadh)
		if r != 0 {
			return nil, nil, 0, false
		}
		if hcheight += int64(v); hcheight < 0 || hcheight > 0xffff {
			return nil, nil, 0, false
		}
		if p.sample && p.refagg {
			// the height class of the sample software
			var n int32
			v, r = d.iaDecode(&m, &iadw)
			if r == 0 {
				n, r = d.iaDecode(&m, &iaai)
			}
			if r != 0 || n < 0 || uint32(n) > p.nnew-ndec {
				return nil, nil, 0, false
			}
			symwidth = int64(v)
			for k := int32(0); k <= n; k++ {
				ninst := int32(1)
				if k == n {
					// the aggregation after the refinements
					if ndec >= p.nnew {
						break
					}
					v, r = d.iaDecode(&m, &iadw)
					if r == 0 {
						ninst, r = d.iaDecode(&m, &iaai)
					}
					if r != 0 {
						return nil, nil, 0, false
					}
					if symwidth += int64(v); ninst < 1 {
						return nil, nil, 0, false
					}
				}
				if symwidth < 0 || symwidth > 0xffff || symwidth*hcheight > MaxPels {
					return nil, nil, 0, false
				}
				var bs *Bitmap
				if k == n && ninst == 1 {
					// (one instance: an aggregation, not a
					// refinement)
					tp.w, tp.h, tp.ninst, tp.refcorner = int(symwidth), int(hcheight), 1, cornerTL
					tp.syms = all
					bs = d.textDecode(&m, &in, &tcx, &tp, nil, budget)
				} else {
					bs = d.dictRefAgg(&m, &in, &tcx, &tp, all, codelen, ninst, symwidth, hcheight, budget)
				}
				if bs == nil || !spend(int64(bs.W)*int64(bs.H)) {
					return nil, nil, 0, false
				}
				all = append(all, bs)
				ndec++
			}
			continue
		}
		for {
			v, r = value(p.dw, &iadw)
			if r == 1 {
				break
			}
			if r < 0 || ndec >= p.nnew {
				return nil, nil, 0, false
			}
			symwidth += int64(v)
			totwidth += symwidth
			if symwidth < 0 || symwidth > 0xffff || totwidth*hcheight > MaxPels {
				return nil, nil, 0, false
			}
			if !p.huff || p.refagg {
				var bs *Bitmap
				if !p.refagg {
					gp := genParams{tmpl: p.tmpl, w: int(symwidth), h: int(hcheight)}
					copy(gp.atx[:], p.atx[:])
					copy(gp.aty[:], p.aty[:])
					bs = d.genericDecode(&m, gb, &gp)
				} else {
					ninst, r := value(p.agginst, &iaai)
					if r != 0 {
						return nil, nil, 0, false
					}
					bs = d.dictRefAgg(&m, &in, &tcx, &tp, all, codelen, ninst, symwidth, hcheight, budget)
				}
				if bs == nil || !spend(int64(bs.W)*int64(bs.H)) {
					return nil, nil, 0, false
				}
				all = append(all, bs)
			} else {
				widths = append(widths, uint32(symwidth))
				all = append(all, nil)
			}
			ndec++
		}
		if !p.huff || p.refagg {
			continue
		}
		// the height class collective bitmap (6.5.9)
		bmsize, r := p.bmsize.decode(&in)
		if r != 0 || bmsize < 0 {
			return nil, nil, 0, false
		}
		if bmsize > 0 && !p.sample {
			d.tape.sizeNext()
		}
		in.align()
		at := in.octet()
		var bhc *Bitmap
		switch {
		case bmsize == 0:
			n := stride(int(totwidth)) * int(hcheight)
			if bhc = NewBitmap(int(totwidth), int(hcheight), 0); at+n > len(data) || bhc == nil {
				return nil, nil, 0, false
			}
			unpack(data[at:], bhc)
			if d.tape != nil {
				d.tape.raw(bhc)
			}
			in.pos = (at + n) * 8
		case p.sample:
			// one MMR bitmap for each symbol
			for k := hcfirst; k < ndec; k++ {
				bs, used := d.genericMMR(data[at:], int(widths[k-hcfirst]), int(hcheight))
				if bs == nil {
					return nil, nil, 0, false
				}
				at += used
				all[nin+k] = bs
			}
			in.pos = at * 8
			if !spend(totwidth * hcheight) {
				return nil, nil, 0, false
			}
			widths = widths[:0]
			continue
		default:
			if at+int(bmsize) > len(data) {
				return nil, nil, 0, false
			}
			var used int
			if bhc, used = d.genericMMR(data[at:at+int(bmsize)], int(totwidth), int(hcheight)); bhc == nil {
				return nil, nil, 0, false
			}
			mmrShort = mmrShort || used != int(bmsize)
			in.pos = (at + int(bmsize)) * 8
		}
		col := 0
		for k := hcfirst; k < ndec; k++ {
			wk := int(widths[k-hcfirst])
			all[nin+k] = crop(bhc, col, 0, wk, int(hcheight))
			col += wk
		}
		if !spend(totwidth * hcheight) {
			return nil, nil, 0, false
		}
		widths = widths[:0]
	}

	// The exported symbols (6.5.10). The runs must add up to all the
	// symbols. Some encoders (the T.88 sample software of Annex K) write
	// two runs of 0 only: then, and if the runs are not valid, all the
	// symbols are exported, as those decoders do.
	evAt := 0
	if d.tape != nil {
		evAt = len(d.tape.ev)
	}
	flags := make([]bool, total)
	cur := false
	for idx, steps := uint32(0), uint64(0); idx < total; {
		v, r := value(stdTable(1), &iaex)
		steps++
		sampleRuns := steps == 2 && idx == 0 && v == 0 && r == 0
		if sampleRuns || r != 0 || v < 0 || uint64(idx)+uint64(v) > uint64(total) || steps > 2*uint64(total)+2 {
			for i := range flags {
				flags[i] = true
			}
			// the coded data has the two runs only: the values after
			// them are not in it
			if d.tape != nil && len(d.tape.ev) > evAt+2 {
				d.tape.ev = d.tape.ev[:evAt+2]
			}
			break
		}
		if cur {
			for i := idx; i < idx+uint32(v); i++ {
				flags[i] = true
			}
		}
		idx += uint32(v)
		cur = !cur
	}
	for idx, f := range flags {
		if f {
			if all[idx] == nil {
				return nil, nil, 0, false
			}
			ex = append(ex, all[idx])
		}
	}
	news = all[nin:]
	in.align()
	if p.huff && in.octet() < len(data) {
		rest = len(data) - in.octet()
	}
	if mmrShort && rest == 0 {
		rest = 1
	}
	return ex, news, rest, true
}
