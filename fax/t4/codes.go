// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package t4 codes fax pages: T.4 modified Huffman (MH) and modified
// READ (MR), and T.6 (MMR). Pages are bitmaps; the coders work on the
// changing elements of the rows (where the colour changes), as T.4 4.2
// does. It is a port of dsp/t4.cpp of the C++ modem.
package t4

// code is a code of the tables: a run (or a mode) and its bits as they
// go out.
type code struct {
	run  int
	bits string
}

// whiteCodes and blackCodes are T.4 Tables 1 and 2.
var whiteCodes = []code{
	{0, "00110101"}, {1, "000111"}, {2, "0111"}, {3, "1000"},
	{4, "1011"}, {5, "1100"}, {6, "1110"}, {7, "1111"},
	{8, "10011"}, {9, "10100"}, {10, "00111"}, {11, "01000"},
	{12, "001000"}, {13, "000011"}, {14, "110100"}, {15, "110101"},
	{16, "101010"}, {17, "101011"}, {18, "0100111"}, {19, "0001100"},
	{20, "0001000"}, {21, "0010111"}, {22, "0000011"}, {23, "0000100"},
	{24, "0101000"}, {25, "0101011"}, {26, "0010011"}, {27, "0100100"},
	{28, "0011000"}, {29, "00000010"}, {30, "00000011"}, {31, "00011010"},
	{32, "00011011"}, {33, "00010010"}, {34, "00010011"}, {35, "00010100"},
	{36, "00010101"}, {37, "00010110"}, {38, "00010111"}, {39, "00101000"},
	{40, "00101001"}, {41, "00101010"}, {42, "00101011"}, {43, "00101100"},
	{44, "00101101"}, {45, "00000100"}, {46, "00000101"}, {47, "00001010"},
	{48, "00001011"}, {49, "01010010"}, {50, "01010011"}, {51, "01010100"},
	{52, "01010101"}, {53, "00100100"}, {54, "00100101"}, {55, "01011000"},
	{56, "01011001"}, {57, "01011010"}, {58, "01011011"}, {59, "01001010"},
	{60, "01001011"}, {61, "00110010"}, {62, "00110011"}, {63, "00110100"},
	{64, "11011"}, {128, "10010"}, {192, "010111"}, {256, "0110111"},
	{320, "00110110"}, {384, "00110111"}, {448, "01100100"},
	{512, "01100101"}, {576, "01101000"}, {640, "01100111"},
	{704, "011001100"}, {768, "011001101"}, {832, "011010010"},
	{896, "011010011"}, {960, "011010100"}, {1024, "011010101"},
	{1088, "011010110"}, {1152, "011010111"}, {1216, "011011000"},
	{1280, "011011001"}, {1344, "011011010"}, {1408, "011011011"},
	{1472, "010011000"}, {1536, "010011001"}, {1600, "010011010"},
	{1664, "011000"}, {1728, "010011011"},
}

var blackCodes = []code{
	{0, "0000110111"}, {1, "010"}, {2, "11"}, {3, "10"}, {4, "011"},
	{5, "0011"}, {6, "0010"}, {7, "00011"}, {8, "000101"}, {9, "000100"},
	{10, "0000100"}, {11, "0000101"}, {12, "0000111"}, {13, "00000100"},
	{14, "00000111"}, {15, "000011000"}, {16, "0000010111"},
	{17, "0000011000"}, {18, "0000001000"}, {19, "00001100111"},
	{20, "00001101000"}, {21, "00001101100"}, {22, "00000110111"},
	{23, "00000101000"}, {24, "00000010111"}, {25, "00000011000"},
	{26, "000011001010"}, {27, "000011001011"}, {28, "000011001100"},
	{29, "000011001101"}, {30, "000001101000"}, {31, "000001101001"},
	{32, "000001101010"}, {33, "000001101011"}, {34, "000011010010"},
	{35, "000011010011"}, {36, "000011010100"}, {37, "000011010101"},
	{38, "000011010110"}, {39, "000011010111"}, {40, "000001101100"},
	{41, "000001101101"}, {42, "000011011010"}, {43, "000011011011"},
	{44, "000001010100"}, {45, "000001010101"}, {46, "000001010110"},
	{47, "000001010111"}, {48, "000001100100"}, {49, "000001100101"},
	{50, "000001010010"}, {51, "000001010011"}, {52, "000000100100"},
	{53, "000000110111"}, {54, "000000111000"}, {55, "000000100111"},
	{56, "000000101000"}, {57, "000001011000"}, {58, "000001011001"},
	{59, "000000101011"}, {60, "000000101100"}, {61, "000001011010"},
	{62, "000001100110"}, {63, "000001100111"},
	{64, "0000001111"}, {128, "000011001000"}, {192, "000011001001"},
	{256, "000001011011"}, {320, "000000110011"}, {384, "000000110100"},
	{448, "000000110101"}, {512, "0000001101100"}, {576, "0000001101101"},
	{640, "0000001001010"}, {704, "0000001001011"}, {768, "0000001001100"},
	{832, "0000001001101"}, {896, "0000001110010"}, {960, "0000001110011"},
	{1024, "0000001110100"}, {1088, "0000001110101"},
	{1152, "0000001110110"}, {1216, "0000001110111"},
	{1280, "0000001010010"}, {1344, "0000001010011"},
	{1408, "0000001010100"}, {1472, "0000001010101"},
	{1536, "0000001011010"}, {1600, "0000001011011"},
	{1664, "0000001100100"}, {1728, "0000001100101"},
}

// extCodes are the make-up codes of both colours (Table 3).
var extCodes = []code{
	{1792, "00000001000"}, {1856, "00000001100"}, {1920, "00000001101"},
	{1984, "000000010010"}, {2048, "000000010011"}, {2112, "000000010100"},
	{2176, "000000010101"}, {2240, "000000010110"}, {2304, "000000010111"},
	{2368, "000000011100"}, {2432, "000000011101"}, {2496, "000000011110"},
	{2560, "000000011111"},
}

// The two dimensional modes (Table 4): the vertical ones are mV0 + d,
// d from -3 to 3.
const (
	mPass  = 100
	mHoriz = 101
	mV0    = 110
	mUnc   = 120 // the uncompressed mode
)

var modeCodes = []code{
	{mPass, "0001"}, {mHoriz, "001"},
	{mV0, "1"}, {mV0 + 1, "011"}, {mV0 + 2, "000011"},
	{mV0 + 3, "0000011"}, {mV0 - 1, "010"}, {mV0 - 2, "000010"},
	{mV0 - 3, "0000010"},
	{mUnc, "0000001111"}, // the 2-D extension 111 (Table 5)
}

// runUnc is the entrance to the uncompressed mode on a one dimensional
// row (Table 5). It is in the trees of both colours, as a run of this
// length.
const runUnc = 30000

var unc1DCode = []code{{runUnc, "000000001111"}}

// eolBits is the length of an EOL, 000000000001.
const eolBits = 12

// runCode is a code as a number: its len lowest bits, the first one
// the highest.
type runCode struct {
	code uint16
	len  int
}

// codeOf returns the code of run in table t as a number (len 0 when it
// has none).
func codeOf(t []code, run int) runCode {
	var r runCode
	for _, c := range t {
		if c.run == run {
			for _, b := range c.bits {
				r.code = r.code<<1 | uint16(b-'0')
				r.len++
			}
		}
	}
	return r
}

// The MH codes by run: term[black][run] are the terminating codes
// (runs 0 to 63); makeup[black][m] is the make-up code of the run m * 64
// (m from 1 to 40; Table 3's from 1792, for both colours).
var (
	term   [2][64]runCode
	makeup [2][41]runCode
	modes  [mUnc + 1]runCode
)

// tree is a decoding tree.
type tree struct {
	next  [][2]int // 0: none
	value []int    // -1: an inner node
}

var whiteTree, blackTree, modeTree tree

// add puts the codes of a table into a decoding tree.
func (t *tree) add(codes []code) {
	if len(t.next) == 0 {
		t.next = [][2]int{{}}
		t.value = []int{-1}
	}
	for _, c := range codes {
		node := 0
		for _, b := range c.bits {
			k := int(b - '0')
			if t.next[node][k] == 0 {
				t.next[node][k] = len(t.next)
				t.next = append(t.next, [2]int{})
				t.value = append(t.value, -1)
			}
			node = t.next[node][k]
		}
		t.value[node] = c.run
	}
}

// init makes the code tables and the decoding trees.
func init() {
	for b, t := range [][]code{whiteCodes, blackCodes} {
		for r := range 64 {
			term[b][r] = codeOf(t, r)
		}
		for m := 1; m <= 40; m++ {
			if m*64 > 1728 {
				makeup[b][m] = codeOf(extCodes, m*64)
			} else {
				makeup[b][m] = codeOf(t, m*64)
			}
		}
	}
	for _, c := range modeCodes {
		modes[c.run] = codeOf(modeCodes, c.run)
	}
	whiteTree.add(whiteCodes)
	whiteTree.add(extCodes)
	whiteTree.add(unc1DCode)
	blackTree.add(blackCodes)
	blackTree.add(extCodes)
	blackTree.add(unc1DCode)
	modeTree.add(modeCodes)
}
