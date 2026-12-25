// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
)

// TestPoll has a calling machine, paced by its host, poll an answering
// machine that has a document: the DIS with bit 9, the CIG, SEP, PWD
// and the DTC, then the pages from the answerer to the caller. The
// second page is standard: EOM, and the poller's DIS (the DTC's octet)
// in phase B again. Each side sends an NSF (NSC, NSS) that the other
// keeps.
func TestPoll(t *testing.T) {
	for _, ecm := range []bool{false, true} {
		pages := []*t4.Page{textPage(1, 300, true), textPage(2, 200, false)}
		next := 0
		var got []*t4.Page
		poller := Config{Sending: true, Host: true, Ident: "111", ECM: ecm, Sep: "77", Pwd: "secret",
			NSF: []byte{0xb5, 0x00, 0x01}, PollIdent: "333",
			PageReceived: func(p *t4.Page) { got = append(got, p) }}
		polled := Config{Ident: "222", ECM: ecm, Polled: true, TakeSep: true, TakePwd: true,
			NSF: []byte{0xb5, 0x00, 0x02},
			NextPage: func() *t4.Page {
				if next == len(pages) {
					return nil
				}
				next++
				return pages[next-1]
			}}
		if testing.Verbose() {
			poller.Log = func(f string, a ...any) { t.Logf("poller "+f, a...) }
			polled.Log = func(f string, a ...any) { t.Logf("polled "+f, a...) }
		}
		a, b := New(poller), New(polled)
		const n = 160
		ain, aout := make([]int16, n), make([]int16, n)
		bin, bout := make([]int16, n), make([]int16, n)
		polls := 0
		for f := 0; f < 50*300 && !(a.Status().Done && b.Status().Done); f++ {
			a.Process(ain, aout)
			b.Process(bin, bout)
			if st := a.Status(); st.Waiting == WaitDCS {
				if !st.RemotePoll || !a.Poll() {
					t.Fatalf("no poll: %+v", st)
				}
				polls++
			}
			copy(bin, aout)
			copy(ain, bout)
		}
		sa, sb := a.Status(), b.Status()
		if sa.Result != OK || sb.Result != OK || polls != 1 || !sa.Complete || !sb.Complete {
			t.Fatalf("ECM %v: poller %+v, polled %+v, %d polls", ecm, sa, sb, polls)
		}
		// (the polled one has the poller's CSI of the DIS after EOM,
		// which came after its CIG)
		if sa.RemoteIdent != "222" || sb.RemoteIdent != "111" || sb.RemoteSep != "77" || sb.RemotePwd != "secret" {
			t.Errorf("idents: poller %+v, polled %+v", sa, sb)
		}
		if !bytes.Equal(sa.RemoteNSF, polled.NSF) || !bytes.Equal(sa.RemoteNSS, polled.NSF) ||
			!bytes.Equal(sb.RemoteNSC, poller.NSF) {
			t.Errorf("NSF %x NSS %x NSC %x", sa.RemoteNSF, sa.RemoteNSS, sb.RemoteNSC)
		}
		if len(got) != len(pages) {
			t.Fatalf("ECM %v: %d pages", ecm, len(got))
		}
		for i, p := range got {
			if p.Rows != pages[i].Rows || !bytes.Equal(p.Bits, pages[i].Bits) {
				t.Errorf("page %d differs", i)
			}
		}
	}
}
