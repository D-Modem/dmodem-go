// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package bus

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"
)

// TestCloseExample checks the example of the specification.
func TestCloseExample(t *testing.T) {
	var buf bytes.Buffer
	if err := NewWriter(&buf).Write(&Message{Type: TClose, Call: 0x01020304, Cause: 16, Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	want := "010500000102030400000006001000026f6b"
	if got := hex.EncodeToString(buf.Bytes()); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// TestRoundTrip writes each type and reads it back.
func TestRoundTrip(t *testing.T) {
	msgs := []Message{
		{Type: THello, Role: RoleWorker, Name: "dmodem-go", Applications: "modem fax"},
		{Type: TOpen, Call: 7, Codec: PCMA, SampleRate: 8000, PacketTime: 20000, Mode: ModeData,
			App: "modem", Args: "bbs", Caller: "100", CallerName: "Ann", Dialled: "801"},
		{Type: TAudio, Call: 7, Seq: 3, Timestamp: 480, Payload: []byte{1, 2, 3}},
		{Type: TEvent, Call: 7, Kind: EvConnect, Text: "CONNECT 2400"},
		{Type: TClose, Call: 7, Cause: 16, Text: "ok"},
		{Type: TPing, Nonce: 0x0102030405060708},
	}
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for i := range msgs {
		if err := w.Write(&msgs[i]); err != nil {
			t.Fatal(err)
		}
	}
	r := NewReader(&buf)
	for i := range msgs {
		var m Message
		if err := r.Read(&m); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(m, msgs[i]) {
			t.Errorf("message %d: got %+v, want %+v", i, m, msgs[i])
		}
	}
}
