// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t45 is T.45 run-length colour encoding: a list of colour
// values (or palette indices) as runs. T.44 mode 4 uses it for the
// colour tags (one colour for each symbol of a JBIG2 mask).
//
// This is a port of dsp/t45.cpp.
package t45

// Values is a list of colour values: NComp components each, of CompLen
// octets (1, 2 or 4). Vals holds NComp numbers for each value, a value
// after another.
type Values struct {
	NComp   int
	CompLen int
	Vals    []uint32
}

// Count returns the number of colour values (NVALS).
func (v *Values) Count() int {
	if v.NComp <= 0 {
		return 0
	}
	return len(v.Vals) / v.NComp
}

// putBE appends a big-endian number of n octets.
func putBE(out []byte, v uint32, n int) []byte {
	for k := n - 1; k >= 0; k-- {
		out = append(out, byte(v>>(8*k)))
	}
	return out
}

// getBE returns the big-endian number of the octets of p.
func getBE(p []byte) uint32 {
	v := uint32(0)
	for _, b := range p {
		v = v<<8 | uint32(b)
	}
	return v
}

// Encode appends the header (NCOMP, COMPLEN, NVALS) and the runs of v to
// out and returns it. A run holds equal values that follow each other,
// 65535 at most. A run of 1 to 255 has a 1-octet RUNLEN, a longer run
// the 3-octet form.
func Encode(v *Values, out []byte) []byte {
	nc := max(v.NComp, 1)
	cl := v.CompLen
	if cl != 2 && cl != 4 {
		cl = 1
	}
	n := v.Count()
	out = putBE(append(out, byte(nc), byte(cl)), uint32(n), 4)
	same := func(i, j int) bool {
		for c := range nc {
			if v.Vals[i*nc+c] != v.Vals[j*nc+c] {
				return false
			}
		}
		return true
	}
	for i := 0; i < n; {
		run := 1
		for i+run < n && run < 65535 && same(i, i+run) {
			run++
		}
		if run <= 255 {
			out = append(out, byte(run))
		} else {
			out = putBE(append(out, 0), uint32(run), 2)
		}
		for c := range nc {
			out = putBE(out, v.Vals[i*nc+c], cl)
		}
		i += run
	}
	return out
}

// Decode returns the values of T.45 data and the octets that it used,
// or nil when it is not valid: a bad header, a run past NVALS, more than
// maxVals values or 4 * maxVals components, or data cut short.
//
//   - maxVals: the most values (0: 1 << 24).
func Decode(data []byte, maxVals int) (*Values, int) {
	if maxVals <= 0 {
		maxVals = 1 << 24
	}
	if len(data) < 6 {
		return nil, 0
	}
	nc, cl := int(data[0]), int(data[1])
	nvals := uint64(getBE(data[2:6]))
	if nc < 1 || (cl != 1 && cl != 2 && cl != 4) || nvals > uint64(maxVals) ||
		nvals*uint64(nc) > uint64(maxVals)*4 {
		return nil, 0
	}
	v := &Values{NComp: nc, CompLen: cl}
	cval := nc * cl
	pos, have := 6, uint64(0)
	c := make([]uint32, nc)
	for have < nvals {
		if pos >= len(data) {
			return nil, 0
		}
		run := uint64(data[pos])
		pos++
		if run == 0 {
			if pos+2 > len(data) {
				return nil, 0
			}
			run = uint64(getBE(data[pos : pos+2]))
			pos += 2
		}
		if pos+cval > len(data) || run > nvals-have {
			return nil, 0
		}
		for k := range nc {
			c[k] = getBE(data[pos+k*cl : pos+(k+1)*cl])
		}
		pos += cval
		for range run {
			v.Vals = append(v.Vals, c...)
		}
		have += run
	}
	return v, pos
}
