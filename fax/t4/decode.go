// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package t4

// The results of the reader other than a value.
const (
	endOfData = -1 // the end of the data
	noCode    = -2 // bits that are no code
	uncEntry  = -3 // the entrance to the uncompressed mode
)

// reader reads coded rows from a buffer.
type reader struct {
	data     []byte
	pos, end int // bits
	msbFirst bool
}

// bit returns the next bit, or endOfData.
func (r *reader) bit() int {
	if r.pos >= r.end {
		return endOfData
	}
	b := r.data[r.pos>>3]
	if r.msbFirst {
		b >>= 7 - r.pos&7
	} else {
		b >>= r.pos & 7
	}
	r.pos++
	return int(b & 1)
}

// code returns the value of the next code of tree t, endOfData, or
// noCode.
func (r *reader) code(t *tree) int {
	node := 0
	for {
		b := r.bit()
		if b < 0 {
			return endOfData
		}
		if node = t.next[node][b]; node == 0 {
			return noCode
		}
		if t.value[node] >= 0 {
			return t.value[node]
		}
	}
}

// runLength returns a run of one colour (make-up codes, then a
// terminating one), endOfData, noCode or uncEntry.
//
//   - black: the colour (1 black).
func (r *reader) runLength(black int) int {
	t := &whiteTree
	if black != 0 {
		t = &blackTree
	}
	run := 0
	for {
		v := r.code(t)
		if v < 0 {
			return v
		}
		if v == runUnc {
			if run != 0 {
				return noCode // not after a make-up code
			}
			return uncEntry
		}
		run += v
		if v < 64 {
			return run
		}
	}
}

// uncompressed reads the uncompressed mode (T.4 Table 5) from pel *x:
// its pels as changes into ch (*n of them; the colour at *x is that of
// their parity), to the exit code. *x is then after the last pel, and
// the colour of the next run (the tag bit) is that of the parity of *n.
// It returns false on an error.
func (r *reader) uncompressed(width int, x *int, ch []int, n *int) bool {
	add := func() bool {
		if *n > width {
			return false
		}
		ch[*n] = *x
		*n++
		return true
	}
	for {
		z, b := 0, 0
		for b = r.bit(); b == 0; b = r.bit() {
			z++
		}
		if b < 0 || z > 10 {
			return false
		}
		// z white pels, then (z < 5) a black one; 5 zeros and a 1 are
		// 5 white pels; 6 to 10 zeros, a 1 and the tag: the exit after
		// z - 6 white pels.
		whites := z
		if z > 5 {
			whites = z - 6
		}
		if *x+whites > width {
			return false
		}
		if whites != 0 && *n&1 != 0 && !add() {
			return false
		}
		*x += whites
		switch {
		case z < 5:
			if *x >= width {
				return false
			}
			if *n&1 == 0 && !add() {
				return false
			}
			*x++
		case z > 5:
			tag := r.bit()
			if tag < 0 {
				return false
			}
			if tag != *n&1 && !add() {
				return false
			}
			return true
		}
	}
}

// decode1D reads an MH row into ch. It returns the number of changes,
// or -1 on an error.
func (r *reader) decode1D(width int, ch []int) int {
	x, n, black := 0, 0, 0
	for x < width {
		run := r.runLength(black)
		if run == uncEntry {
			if !r.uncompressed(width, &x, ch, &n) {
				return -1
			}
			black = n & 1
			continue
		}
		if run < 0 {
			return -1
		}
		if x += run; x > width {
			return -1
		}
		if x < width {
			// runs of 0 one after another: ch has width + 4
			if n > width {
				return -1
			}
			ch[n] = x
			n++
		}
		black ^= 1
	}
	ch[n], ch[n+1] = width, width
	return n
}

// decode2D reads a row coded against the row above into ch. It returns
// the number of changes, or -1 on an error.
//
//   - ref, nref: the changes of the row above; ref[nref] and
//     ref[nref + 1] are the width.
func (r *reader) decode2D(width int, ref []int, nref int, ch []int) int {
	a0, colour, n, lo := -1, 0, 0, 0
	for a0 < width {
		b1, b2 := refChanges(ref, nref, a0, colour, width, &lo)
		mode := r.code(&modeTree)
		if mode < 0 {
			return -1
		}
		switch {
		case mode == mUnc:
			x := max(a0, 0)
			if !r.uncompressed(width, &x, ch, &n) {
				return -1
			}
			a0 = x
			colour = n & 1
		case mode == mPass:
			if b2 >= width {
				return -1
			}
			a0 = b2
		case mode == mHoriz:
			x := max(a0, 0)
			r1 := r.runLength(colour)
			r2 := -1
			if r1 >= 0 {
				r2 = r.runLength(colour ^ 1)
			}
			if r1 < 0 || r2 < 0 || x+r1+r2 > width {
				return -1
			}
			ch[n], ch[n+1] = x+r1, x+r1+r2
			n += 2
			a0 = x + r1 + r2
		default:
			a1 := b1 + mode - mV0
			if a1 < 0 || a1 > width || a1 < a0 {
				return -1
			}
			ch[n] = a1
			n++
			a0 = a1
			colour ^= 1
		}
		if n > width+1 {
			return -1
		}
	}
	// Changes at the right edge mean nothing.
	for n > 0 && ch[n-1] >= width {
		n--
	}
	ch[n], ch[n+1] = width, width
	return n
}

// Rx takes a page bit by bit, as it comes on the line: MH or MR with
// EOLs.
type Rx struct {
	page *Page
	mr   bool
	line Bits // the bits of the row that is coming
	// zeros counts the zeros in a row (an EOL coming); eols the EOLs
	// with nothing between them (6: RTC).
	zeros, eols int
	started     bool // the first EOL went by
	next2D      bool // MR: the tag bit after the EOL
	tagPending  bool
	// Done tells that the page has ended.
	Done bool
	// sinceEOL counts the bits since the last EOL (or the start).
	sinceEOL int
	ref      []byte // the last good row
	ch, refc []int
}

// NewRx returns a receiver that adds the rows to page as they come.
//
//   - mr: MR coding (a tag bit after each EOL).
func NewRx(page *Page, mr bool) *Rx {
	return &Rx{page: page, mr: mr, ref: make([]byte, Stride(page.Width)),
		ch: make([]int, page.Width+4), refc: make([]int, page.Width+4)}
}

// row decodes the bits of a row, between two EOLs, and adds it to the
// page. A bad row is the row above again.
//
//   - twoD: the row is coded against the row above.
func (x *Rx) row(twoD bool) {
	w := x.page.Width
	rd := reader{data: x.line.Buf, end: x.line.N, msbFirst: true}
	var n int
	if twoD {
		nref := rowChanges(x.ref, w, x.refc)
		n = rd.decode2D(w, x.refc, nref, x.ch)
	} else {
		n = rd.decode1D(w, x.ch)
	}
	if n < 0 {
		x.page.BadRows++
		if x.page.Rows > 0 {
			x.page.AddRow(nil)
		} else {
			x.page.AddRow(x.ref)
		}
		return
	}
	row := x.page.AddRow(nil)
	rowFromChanges(row, w, x.ch, n)
	copy(x.ref, row)
}

// Bit takes one bit. An EOL completes the row before it. It returns
// true once the page has ended (RTC).
func (x *Rx) Bit(bit int) bool {
	if x.Done {
		return true
	}
	x.sinceEOL++
	if x.tagPending {
		// MR: after the EOL, 1 for a one dimensional row.
		x.tagPending = false
		x.next2D = bit == 0
		return false
	}
	if bit == 0 {
		x.zeros++
		x.line.PutZeros(1)
		return false
	}
	if x.zeros >= eolBits-1 {
		// An EOL: the row before it is complete. The zeros before it
		// stay: the last code of the row may end in some, and the
		// decoder stops at the width.
		if x.started && x.line.N > 0 && !x.line.empty() {
			x.row(x.mr && x.next2D)
			x.eols = 1
		} else {
			x.eols++
		}
		x.line.reset()
		x.started = true
		x.zeros = 0
		x.sinceEOL = 0
		x.tagPending = x.mr
		if x.eols >= 6 { // RTC
			x.Done = true
			return true
		}
		return false
	}
	x.zeros = 0
	if x.started {
		x.line.Put(1, 1)
	}
	return false
}

// Started tells that the first EOL went by: the page has begun.
func (x *Rx) Started() bool { return x.started }

// End takes the end of the data without RTC (the carrier went): the
// last row.
func (x *Rx) End() {
	if !x.Done && x.started && x.line.N > 0 && !x.line.empty() {
		x.row(x.mr && x.next2D)
	}
	x.Done = true
}

// LineTooLong tells that the total coded scan line takes longer than
// T.4 3.2 permits (13 s): the receiver must disconnect.
//
//   - bps: the rate of the page in bit/s.
func (x *Rx) LineTooLong(bps int) bool { return !x.Done && x.sinceEOL > 13*bps }

// The compressions of Decode, as TIFF has them.
const (
	CompMH     = 2 // MH without EOLs, the rows byte aligned
	CompT4     = 3 // T.4 with EOLs
	CompT6     = 4 // T.6 (MMR)
	T4Opt2D    = 1 // T4Options bit 0: MR
	maxMMRWide = 32000
)

// Decode adds the rows of a coded page in a buffer to the page.
//
//   - data: the coded rows.
//   - compression: CompMH, CompT4 or CompT6.
//   - t4opts: TIFF's T4Options (T4Opt2D: MR).
//   - msbFirst: as TIFF's FillOrder 1.
//   - rows: the rows to expect (0: to the end of the data).
func (p *Page) Decode(data []byte, compression int, t4opts uint32, msbFirst bool, rows int) {
	rd := reader{data: data, end: len(data) * 8, msbFirst: msbFirst}
	w := p.Width
	if compression == CompT4 {
		// With EOLs: as on the line.
		rx := NewRx(p, t4opts&T4Opt2D != 0)
		start := p.Rows // the page's rows so far: strips
		for i := 0; i < rd.end && (rows == 0 || p.Rows-start < rows); i++ {
			if rx.Bit(rd.bit()) {
				break
			}
		}
		rx.End()
		return
	}
	ch, ref := make([]int, w+4), make([]int, w+4)
	ref[0], ref[1] = w, w // white above the first row
	nref := 0
	for y := 0; rows == 0 || y < rows; y++ {
		var n int
		if compression == CompMH {
			n = rd.decode1D(w, ch)
			rd.pos = (rd.pos + 7) / 8 * 8 // rows byte aligned
		} else {
			n = rd.decode2D(w, ref, nref, ch)
		}
		if n < 0 {
			break // the end (EOFB) or an error
		}
		row := p.AddRow(nil)
		rowFromChanges(row, w, ch, n)
		nref = rowChanges(row, w, ref)
		if rd.pos >= rd.end {
			break
		}
	}
}

// MMRDecode decodes rows of T.6 (MMR) without a page, as T.88 (JBIG2)
// 6.2.6 uses them. Rows that are not in the data (after an EOFB, the
// end, or an error) stay white. An EOFB after the last row is read
// too.
//
//   - data: the coded rows.
//   - width, rows: the size of the image.
//
// It returns the rows packed as Page.Bits, the number of rows decoded
// (-1 when width or rows is not valid), and the bytes read up to the
// byte boundary.
func MMRDecode(data []byte, width, rows int) (bits []byte, decoded, used int) {
	if width < 1 || width > maxMMRWide || rows < 0 {
		return nil, -1, 0
	}
	stride := Stride(width)
	bits = make([]byte, stride*rows)
	ch, ref := make([]int, width+4), make([]int, width+4)
	ref[0], ref[1] = width, width
	nref := 0
	rd := reader{data: data, end: len(data) * 8, msbFirst: true}
	y := 0
	for ; y < rows; y++ {
		n := rd.decode2D(width, ref, nref, ch)
		if n < 0 {
			break
		}
		rowFromChanges(bits[stride*y:], width, ch, n)
		copy(ref, ch[:n+2])
		nref = n
	}
	// an EOFB (two EOLs) after the rows
	if y == rows && rd.pos+24 <= rd.end {
		at, eofb := rd.pos, true
		for k := range 24 {
			want := 0
			if k == 11 || k == 23 {
				want = 1
			}
			if rd.bit() != want {
				eofb = false
			}
		}
		if !eofb {
			rd.pos = at
		}
	}
	return bits, y, (rd.pos + 7) / 8
}

// MMREncode encodes rows packed as Page.Bits in T.6 (MMR), padded with
// zeros to a byte boundary.
//
//   - bits: the rows.
//   - width, rows: the size of the image.
//   - eofb: an EOFB at the end.
func MMREncode(bits []byte, width, rows int, eofb bool) []byte {
	if width < 1 || width > maxMMRWide || rows < 0 {
		return nil
	}
	var out Bits
	c := newCoder(width)
	stride := Stride(width)
	for y := range rows {
		c.row2D(&out, bits[stride*y:], width, false)
	}
	if eofb {
		out.Put(1, eolBits)
		out.Put(1, eolBits)
	}
	if out.N == 0 {
		return []byte{}
	}
	return out.Bytes()
}

// Clone returns a copy of the receiver that adds its rows to page: a
// trial decode that can be thrown away.
func (x *Rx) Clone(page *Page) *Rx {
	y := *x
	y.page = page
	y.line.Buf = append([]byte(nil), x.line.Buf...)
	y.ref = append([]byte(nil), x.ref...)
	y.ch = make([]int, len(x.ch))
	y.refc = make([]int, len(x.refc))
	return &y
}
