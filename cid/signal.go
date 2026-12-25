// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package cid

import "github.com/D-Modem/dmodem-go/pump"

// The tones of the FSK caller ID, in Hz.
const (
	Bell202Mark  = 1200
	Bell202Space = 2200
	V23Mark      = 1300
	V23Space     = 2100
)

// Signal returns the message msg as FSK at 1200 bit/s, as a sender
// puts it on the line at 8000 Hz: 50 ms of silence, the channel seizure
// (300 bits of 0101...), 180 marks, the octets in 8N1, 10 marks and 50
// ms of silence. The level is about -13 dBm.
//
//   - msg: a whole message (see Build).
//   - mark, space: the tones in Hz (Bell202Mark and Bell202Space, or
//     V23Mark and V23Space).
func Signal(msg []byte, mark, space float32) []int16 {
	bits := make([]int, 0, 300+180+10*len(msg)+10)
	for i := range 300 {
		bits = append(bits, i&1)
	}
	for range 180 {
		bits = append(bits, 1)
	}
	for _, b := range msg {
		bits = append(bits, 0)
		for k := range 8 {
			bits = append(bits, int(b>>k)&1)
		}
		bits = append(bits, 1)
	}
	for range 10 {
		bits = append(bits, 1)
	}
	x := make([]int16, 400, 400+len(bits)*20/3+400)
	var tx pump.FskBitTx
	tx.Init(mark, space, 6000, 1200, 8000)
	tx.SetPhase(1)
	at := 0
	for {
		y := tx.Sample(func() int {
			if at < len(bits) {
				at++
				return bits[at-1]
			}
			return -1
		})
		if tx.Ended {
			break
		}
		x = append(x, int16(y))
	}
	return append(x, make([]int16, 400)...)
}
