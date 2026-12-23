// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package async

import (
	"bytes"
	"testing"
)

// TestLoop sends bytes through Tx into Rx with idle bits around them.
func TestLoop(t *testing.T) {
	var tx Tx
	var got []byte
	rx := Rx{Deliver: func(b byte) { got = append(got, b) }}
	want := []byte("Hello, D-Modem!\x00\xff")
	bits := make([]byte, 7)
	tx.GetBits(bits)
	rx.PutBits(bits)
	tx.Write(want)
	for range 40 {
		tx.GetBits(bits)
		rx.PutBits(bits)
	}
	if !bytes.Equal(got, want) || rx.Errors != 0 {
		t.Fatalf("got %q (%d errors), want %q", got, rx.Errors, want)
	}
}
