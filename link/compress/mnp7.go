// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package compress

// MNP7 is MNP 7 data compression (Enhanced Data Compression) in one
// direction: an encoder or a decoder. It is the compression of MNP's LR
// parameter 9 value 2, as the Microcom QX/12K firmware (rev 1.3) has
// it. It is a port of link/mnp7.cpp of the C++ modem.
//
// Each previous character (a first-order Markov model) has one adaptive
// binary Huffman tree, and all trees come from one pool of 1000 nodes.
// A character that its tree does not have yet goes as the escape of the
// tree and 8 literal bits. After three equal characters, a 4-bit count
// follows. The codes fill each octet from its least significant bit,
// and the stream goes on from one frame to the next. The nodes are in
// the order of the firmware's pool, and the escape code gets bit 8 of
// the firmware's address of a node (mnp7Addr): thus the output is that
// of the firmware, bit for bit.
type MNP7 struct {
	pool  [mnp7Nodes]mnp7Node
	free  uint16      // the first free node (0: none)
	tab   [256]uint16 // the root of the tree of each previous character (0: none)
	ctx   byte        // the previous character
	recl  byte        // the tree that the last reclaim removed
	path  []byte      // (the bits of a deep path, reused)
	obuf  [2048]byte
	ohead int
	olen  int

	// The encoder: the last character, its run, the bits of the octet
	// being filled.
	last  byte
	run   int
	acc   uint32
	nbits int

	// The decoder: its state, the node, the literal or the count, its
	// bits, the run.
	state int
	cur   uint16
	lit   byte
	n     int
	drun  int
}

// mnp7Node is one node of the pool: the sibling list (prev, next), the
// parent, and two entries (value: mnp7Leaf + the character for a leaf,
// a reference to a node, 0 for none; weight). The prev of a free node
// is the next free node. A reference is mnp7Ref + the index of the
// node; the firmware has the address of the node there.
type mnp7Node struct {
	prev, next, parent uint16
	v, w               [2]uint16
}

const (
	mnp7Nodes     = 1000   // the nodes of the pool (as the firmware)
	mnp7Leaf      = 0x100  // a leaf: 0x100 + the character
	mnp7Ref       = 0x8000 // a node: 0x8000 + its index
	mnp7Pool      = 0xA214 // the address of the first node
	mnp7FirstPage = 16     // the nodes in the page of the first node
	mnp7PerPage   = 18     // the nodes in each page after it
	mnp7NodeSize  = 14     // the octets of a node
	mnp7MaxWeight = 0x2000 // a root weight that rescales all trees
	mnp7Run       = 3      // the count goes after this many equal characters
	mnp7RunMax    = 15     // a count of 15 tells that another count follows
)

// The states of the decoder (0x9886).
const (
	mnp7DStart = iota
	mnp7DLiteral
	mnp7DTree
	mnp7DFF
	mnp7DLast
	mnp7DCount
)

// mnp7Addr returns the address of node i: 14 octets each, none across
// a page of 256 octets (0x8FD7).
//
//   - i: the index of the node, 0 to mnp7Nodes-1.
func mnp7Addr(i int) uint16 {
	if i < mnp7FirstPage {
		return uint16(mnp7Pool + i*mnp7NodeSize)
	}
	i -= mnp7FirstPage
	return uint16(0xA300 + i/mnp7PerPage*0x100 + i%mnp7PerPage*mnp7NodeSize)
}

// mnp7IsLeaf tells whether the entry value v is a leaf.
func mnp7IsLeaf(v uint16) bool { return v>>8 == 1 }

// mnp7Slot returns the entry of p that holds the value c.
func mnp7Slot(p *mnp7Node, c uint16) int {
	if p.v[0] == c {
		return 0
	}
	return 1
}

// node returns the node of the reference r.
func (m *MNP7) node(r uint16) *mnp7Node { return &m.pool[r&^mnp7Ref] }

// setParent gives the node of the entry value v the parent p. (The
// firmware writes into its ROM for a leaf or none: no effect.)
func (m *MNP7) setParent(v, p uint16) {
	if v&mnp7Ref != 0 {
		m.node(v).parent = p
	}
}

// clear empties a node, but keeps its prev (the free link).
func (n *mnp7Node) clear() {
	n.next, n.parent = 0, 0
	n.v, n.w = [2]uint16{}, [2]uint16{}
}

// Init starts a new stream: the free list from the last node down
// (0x8FD7), no trees, no run, no bits (0x1C4F, 0x1C7E).
func (m *MNP7) Init() {
	var prev uint16
	for i := range m.pool {
		m.pool[i].clear()
		m.pool[i].prev = prev
		prev = mnp7Ref | uint16(i)
	}
	m.free = prev
	m.tab = [256]uint16{}
	m.ctx, m.recl, m.last = 0, 0, 0
	m.run, m.acc, m.nbits = 0, 0, 0
	m.state, m.cur, m.lit, m.n, m.drun = mnp7DStart, 0, 0, 0, 0
	m.ohead, m.olen = 0, 0
}

// newTree makes the first tree of the previous character: a root with
// c (weight 1) and an empty entry (0x91A7). It makes none when no node
// is free.
func (m *MNP7) newTree(c byte) {
	if m.free == 0 {
		return
	}
	n := m.node(m.free)
	m.tab[m.ctx] = m.free
	m.free = n.prev
	n.prev = 0
	n.clear()
	n.v[0], n.w[0] = mnp7Leaf|uint16(c), 1
}

// add puts c into entry 1 of the last node: there if it is not a leaf
// (weight 1), else that leaf and c go into a new node after it
// (0x91DF).
func (m *MNP7) add(last uint16, c byte) {
	l := m.node(last)
	if !mnp7IsLeaf(l.v[1]) {
		l.v[1], l.w[1] = mnp7Leaf|uint16(c), 1
		return
	}
	if m.free == 0 {
		return
	}
	a := m.free
	n := m.node(a)
	m.free = n.prev
	l.next = a
	n.v[0], n.w[0] = l.v[1], l.w[1]
	l.v[1] = a
	n.prev, n.next, n.parent = last, 0, last
	n.v[1], n.w[1] = mnp7Leaf|uint16(c), 0
	m.update(a, 1)
}

// update counts entry k of node x once more: the entry moves up the
// sibling list past the entries with less weight, then the same for
// the entry of each parent. At the root, all trees are rescaled when a
// weight reached mnp7MaxWeight, else the two entries of x go in order
// (0x9249).
func (m *MNP7) update(x uint16, k int) {
	cur, ent := x, k
	for {
		m.node(cur).w[ent]++
		w := m.node(cur).w[ent]
		for {
			c := m.node(cur)
			if c.prev == 0 {
				break
			}
			p := m.node(c.prev)
			var j int
			switch {
			case p.w[0] < w:
				j = 0
			case p.w[1] < w:
				j = 1
			default:
				j = -1
			}
			if j < 0 {
				break
			}
			m.setParent(p.v[j], cur)
			m.setParent(c.v[ent], c.prev)
			p.v[j], c.v[ent] = c.v[ent], p.v[j]
			p.w[j], c.w[ent] = c.w[ent], p.w[j]
			cur, ent = c.prev, j
		}
		c := m.node(cur)
		if c.prev == 0 || c.parent == 0 {
			if c.w[0] >= mnp7MaxWeight || c.w[1] >= mnp7MaxWeight {
				m.rescaleAll()
			} else {
				m.nodeOrder(x)
			}
			return
		}
		par := c.parent
		ent = mnp7Slot(m.node(par), cur)
		cur = par
	}
}

// nodeOrder puts the entry of x with the larger weight first (0x9307).
func (m *MNP7) nodeOrder(x uint16) {
	n := m.node(x)
	if n.w[0] < n.w[1] {
		n.v[0], n.v[1] = n.v[1], n.v[0]
		n.w[0], n.w[1] = n.w[1], n.w[0]
	}
}

// freeTree gives the tree of ctx back to the free list, from its root
// (0x9628).
func (m *MNP7) freeTree(ctx byte) {
	a := m.tab[ctx]
	m.tab[ctx] = 0
	for a != 0 {
		n := m.node(a)
		nxt := n.next
		n.prev = m.free
		m.free = a
		n.clear()
		a = nxt
	}
}

// rescaleAll rescales each tree, from the previous character 255 down
// (0x932E).
func (m *MNP7) rescaleAll() {
	for ctx := 255; ctx >= 0; ctx-- {
		if m.tab[ctx] != 0 {
			m.rescaleTree(byte(ctx))
		}
	}
}

// lastNode returns the last node of the list from root.
func (m *MNP7) lastNode(root uint16) uint16 {
	a := root
	for m.node(a).next != 0 {
		a = m.node(a).next
	}
	return a
}

// rescaleTree rescales one tree. From the last node up, the weight of
// each leaf is halved, the sum of each node goes to the entry of its
// parent, and a node with an entry of weight 0 is removed. Then the
// sibling order is made again, by passes until one swaps nothing
// (0x9355 to 0x9625).
func (m *MNP7) rescaleTree(ctx byte) {
	last := m.lastNode(m.tab[ctx])
	x := last
	var sum uint16
	for x != 0 {
		n := m.node(x)
		pprev, nnext, par := n.prev, n.next, n.parent
		for k := range 2 {
			if mnp7IsLeaf(n.v[k]) {
				n.w[k] >>= 1
			}
		}
		s := n.w[0] + n.w[1]
		sum = s
		pe := 0
		if par != 0 {
			p := m.node(par)
			pe = mnp7Slot(p, x)
			p.w[pe] = s
		} else if s == 0 {
			m.freeTree(ctx)
			return
		}
		var surv int
		switch {
		case n.w[0] == 0:
			surv = 1
		case n.w[1] == 0:
			surv = 0
		default:
			x = pprev
			continue
		}
		switch {
		case s == 0:
			m.node(par).v[pe] = 0
		case par != 0:
			m.node(par).v[pe] = n.v[surv]
			m.setParent(n.v[surv], par)
		case nnext != 0:
			m.setParent(n.v[surv], par)
		default:
			// The root alone: its entry of weight 0 is emptied.
			n.v[1-surv] = 0
			m.nodeOrder(last)
			return
		}
		if nnext != 0 {
			m.node(nnext).prev = pprev
		} else {
			last = pprev
		}
		if pprev != 0 {
			m.node(pprev).next = nnext
		} else {
			m.tab[ctx] = nnext
		}
		n.prev = m.free
		m.free = x
		n.clear()
		x = pprev
	}
	if sum == 0 {
		m.freeTree(ctx)
		return
	}
	for swapped := true; swapped; {
		swapped = false
		x = last
		for {
			n := m.node(x)
			p := n.prev
			if p == 0 {
				break
			}
			pn := m.node(p)
			// The larger entry of x (equal: entry 1), the smaller of
			// p (equal: entry 0).
			kx, kp := 1, 0
			if n.w[1] < n.w[0] {
				kx = 0
			}
			if pn.w[1] < pn.w[0] {
				kp = 1
			}
			if pn.w[kp] < n.w[kx] {
				swapped = true
				m.swapEntries(x, kx, p, kp)
				kx, kp = 1-kx, 1-kp
				if pn.w[kp] < n.w[kx] {
					m.swapEntries(x, kx, p, kp)
				}
			}
			if swapped {
				// The weights of the parents again (the firmware
				// does that of p only when its parent is before it).
				q := m.node(n.parent)
				q.w[mnp7Slot(q, x)] = n.w[0] + n.w[1]
				if pn.prev != 0 && pn.prev == pn.parent {
					r := m.node(pn.parent)
					r.w[mnp7Slot(r, p)] = pn.w[0] + pn.w[1]
				}
			}
			x = p
		}
	}
	m.nodeOrder(last)
}

// swapEntries swaps entry kx of x and entry kp of p, and sets the
// parents of their nodes (0x952A).
func (m *MNP7) swapEntries(x uint16, kx int, p uint16, kp int) {
	n, pn := m.node(x), m.node(p)
	m.setParent(n.v[kx], p)
	m.setParent(pn.v[kp], x)
	n.v[kx], pn.v[kp] = pn.v[kp], n.v[kx]
	n.w[kx], pn.w[kp] = pn.w[kp], n.w[kx]
}

// reclaim frees nodes when none is free: all trees are rescaled, then
// trees are removed in turn after the last one removed, until a node
// is free (0x965B).
func (m *MNP7) reclaim() {
	m.rescaleAll()
	for m.free == 0 {
		c := m.recl
		for {
			c++
			if m.tab[c] != 0 {
				break
			}
		}
		m.recl = c
		m.freeTree(c)
	}
}

// bits adds the n low bits of v to the output, the least significant
// first, from the least significant bit of each octet (0x976F).
func (m *MNP7) bits(v uint32, n int) {
	m.acc |= (v & (1<<n - 1)) << m.nbits
	m.nbits += n
	for m.nbits >= 8 {
		m.outChar(byte(m.acc), 1)
		m.acc >>= 8
		m.nbits -= 8
	}
}

// putPath adds the path from the root to node x: 0 for entry 0, 1 for
// entry 1, the bit of the root first (0x9819).
func (m *MNP7) putPath(x uint16) {
	m.path = m.path[:0]
	for a := x; m.node(a).parent != 0; a = m.node(a).parent {
		b := byte(1)
		if m.node(m.node(a).parent).v[0] == a {
			b = 0
		}
		m.path = append(m.path, b)
	}
	// In words of up to 24 bits, from the root.
	for i := len(m.path); i > 0; {
		n := min(i, 24)
		var w uint32
		for j := range n {
			w |= uint32(m.path[i-1-j]) << j
		}
		m.bits(w, n)
		i -= n
	}
}

// literal adds the 8 bits of c, and one 0 bit after 0xFF (0x9859).
func (m *MNP7) literal(c byte) {
	m.bits(uint32(c), 8)
	if c == 0xFF {
		m.bits(0, 1)
	}
}

// escape adds the escape at the last node x: 1 when its entry 1 is
// empty, else the path to x, 1, and bit 8 of entry 1 as the firmware
// has it (0x97E7).
func (m *MNP7) escape(x uint16) {
	n := m.node(x)
	if n.v[1]>>8 == 0 {
		m.bits(1, 1)
		return
	}
	m.putPath(x)
	m.bits(1, 1)
	// Bit 8 of the value: 1 for a leaf, else of the node's address.
	b := uint16(1)
	if v := n.v[1]; v&mnp7Ref != 0 {
		b = mnp7Addr(int(v&^mnp7Ref)) >> 8 & 1
	}
	m.bits(uint32(b), 1)
}

// put codes c in the tree of the previous character: its code (and the
// tree is updated), or the escape and c as a literal (and c is added).
// With no tree, a literal alone (and a new tree) (0x96FE).
func (m *MNP7) put(c byte) {
	root := m.tab[m.ctx]
	if root == 0 {
		m.literal(c)
		m.newTree(c)
		m.ctx = c
		return
	}
	want := mnp7Leaf | uint16(c)
	a, last := root, root
	for a != 0 {
		n := m.node(a)
		for k := range 2 {
			if n.v[k] == want {
				// The path, k, and a 0 after entry 1 of the last
				// node (0x97FA).
				m.putPath(a)
				m.bits(uint32(k), 1)
				if k == 1 && n.next == 0 {
					m.bits(0, 1)
				}
				m.update(a, k)
				m.ctx = c
				return
			}
		}
		last = a
		a = n.next
	}
	m.escape(last)
	m.literal(c)
	m.add(last, c)
	m.ctx = c
}

// flush ends the codes (0x979A): a count held; then, if there is
// something, the escape of the tree and 1 bits to the end of the octet
// and one more octet of 1 bits (the literal 0xFF and a 1 for the
// decoder: the sync mark).
func (m *MNP7) flush() {
	if m.run >= mnp7Run {
		m.bits(uint32(m.run-mnp7Run), 4)
		m.run = 0
	}
	if m.nbits == 0 && m.run == 0 {
		return
	}
	m.run = 0
	if m.tab[m.ctx] != 0 {
		m.escape(m.lastNode(m.tab[m.ctx]))
	}
	m.bits(0xFFFF, 16-m.nbits)
}

// makeRoom does the flush and the reclaim when no node is free
// (0x1D44).
func (m *MNP7) makeRoom() {
	if m.free != 0 {
		return
	}
	if m.run != 0 || m.nbits != 0 {
		m.flush()
	}
	m.reclaim()
}

// Encode takes one character. The first three of a run go as
// characters, the rest are counted (a count when another character
// comes, or at 15 more) (0x96C0). It returns 0; Out gives the output.
func (m *MNP7) Encode(c byte) int {
	m.makeRoom()
	if c == m.last {
		m.run++
		if m.run > mnp7Run {
			if m.run-mnp7Run == mnp7RunMax {
				m.run = mnp7Run
				m.bits(mnp7RunMax, 4)
			}
			return 0
		}
	} else {
		if m.run >= mnp7Run {
			m.bits(uint32(m.run-mnp7Run), 4)
		}
		m.run, m.last = 1, c
	}
	m.put(c)
	return 0
}

// FlushEncoder ends the codes when the DTE has no more characters. It
// returns 0.
func (m *MNP7) FlushEncoder() int {
	m.makeRoom()
	m.flush()
	return 0
}

// decChar gives a decoded character to the output and returns the next
// state: after three equal characters, a count is next (0x9920).
func (m *MNP7) decChar(c byte) int {
	m.outChar(c, 1)
	if c != m.ctx {
		m.ctx, m.drun = c, 1
		return mnp7DStart
	}
	if m.drun == 0 {
		m.drun = 1
		return mnp7DStart
	}
	m.drun++
	if m.drun == mnp7Run {
		m.n = 0
		return mnp7DCount
	}
	return mnp7DStart
}

// decLeaf decodes entry k of the current node, a leaf, and updates the
// tree (0x997A).
func (m *MNP7) decLeaf(k int) int {
	c := byte(m.node(m.cur).v[k])
	m.update(m.cur, k)
	return m.decChar(c)
}

// decLiteral decodes a literal: it is added at the node of the escape,
// or makes a new tree (0x990D).
func (m *MNP7) decLiteral() int {
	if m.cur != 0 {
		m.add(m.cur, m.lit)
	} else {
		m.newTree(m.lit)
	}
	return m.decChar(m.lit)
}

// Decode takes one octet of the stream, its least significant bit
// first (0x9874). The sync mark drops the rest of its octet and, when
// no node is free, reclaims (0x9961). It returns 0, or -1 on a bad
// state; Out gives the output.
func (m *MNP7) Decode(c byte) int {
	for i := range 8 {
		b := int(c>>i) & 1
		s := m.state
		if s == mnp7DStart {
			m.cur = m.tab[m.ctx]
			s = mnp7DLiteral
			if m.cur != 0 {
				s = mnp7DTree
			}
			m.n = 0
		}
		switch s {
		case mnp7DLiteral:
			m.lit = m.lit>>1 | byte(b<<7)
			switch {
			case m.n < 7:
				m.n++
			case m.lit == 0xFF:
				s = mnp7DFF
			default:
				s = m.decLiteral()
			}
		case mnp7DTree:
			n := m.node(m.cur)
			v := n.v[b]
			switch {
			case mnp7IsLeaf(v):
				if b == 0 || n.next != 0 {
					s = m.decLeaf(b)
				} else {
					s = mnp7DLast
				}
			case v>>8 == 0:
				// The escape.
				s, m.n = mnp7DLiteral, 0
			default:
				m.cur = v
			}
		case mnp7DFF:
			if b != 0 {
				// The sync mark.
				m.drun = 0
				if m.free == 0 {
					m.reclaim()
				}
				m.state = mnp7DStart
				return 0
			}
			s = m.decLiteral()
		case mnp7DLast:
			if b != 0 {
				s, m.n = mnp7DLiteral, 0
			} else {
				s = m.decLeaf(1)
			}
		case mnp7DCount:
			m.lit = m.lit>>1 | byte(b<<7)
			if m.n < 3 {
				m.n++
				break
			}
			k := int(m.lit >> 4)
			m.outChar(m.ctx, k)
			if k == mnp7RunMax {
				m.n = 0
			} else {
				m.drun, s = 0, mnp7DStart
			}
		default:
			return -1
		}
		m.state = s
	}
	return 0
}

// FlushDecoder does nothing: the stream goes on over the frames.
func (m *MNP7) FlushDecoder() int { return 0 }

// outChar adds n copies of c to the output (those that do not fit are
// lost).
func (m *MNP7) outChar(c byte, n int) {
	for ; n > 0 && m.olen < len(m.obuf); n-- {
		m.obuf[(m.ohead+m.olen)%len(m.obuf)] = c
		m.olen++
	}
}

// Out moves the output into buf and returns its length.
func (m *MNP7) Out(buf []byte) int {
	k := 0
	for k < len(buf) && m.olen > 0 {
		run := min(m.olen, len(buf)-k, len(m.obuf)-m.ohead)
		copy(buf[k:], m.obuf[m.ohead:m.ohead+run])
		k += run
		m.ohead = (m.ohead + run) % len(m.obuf)
		m.olen -= run
	}
	return k
}
