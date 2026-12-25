// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"fmt"
	"testing"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/g711"
)

// priDoc is the document of the procedure interrupt tests: a standard
// page, then a fine one.
func priDoc() []*t4.Page {
	return []*t4.Page{textPage(11, 300, false), textPage(12, 300, true)}
}

// priCall runs a call of priDoc from a to b on G.711 (ports of
// pri_call of dsp/test/fax_test.cpp). It returns the status of each
// and the pages that each received.
//
//   - aInt, bInt: Config.Interrupts of each.
//   - ecm: both with ECM.
//   - swap: each machine also has the document to send and a sink, for
//     the roles swapped after an interrupt.
//   - step: runs before each 20 ms with the machines and their status.
func priCall(t *testing.T, aInt, bInt, ecm, swap bool,
	step func(a, b *Machine, sa, sb Status)) (Status, Status, [2][]*t4.Page) {
	t.Helper()
	var got [2][]*t4.Page
	source := func() func() *t4.Page {
		doc, next := priDoc(), 0
		return func() *t4.Page {
			if next == len(doc) {
				return nil
			}
			next++
			return doc[next-1]
		}
	}
	ca := Config{Sending: true, Ident: "+1 555 0100", ECM: ecm, Interrupts: aInt, NextPage: source()}
	cb := Config{Ident: "+1 555 0199", ECM: ecm, Interrupts: bInt,
		PageReceived: func(p *t4.Page) { got[1] = append(got[1], p) }}
	if swap {
		ca.PageReceived = func(p *t4.Page) { got[0] = append(got[0], p) }
		cb.NextPage = source()
	}
	if testing.Verbose() {
		ca.Log = func(f string, x ...any) { t.Logf("a "+f, x...) }
		cb.Log = func(f string, x ...any) { t.Logf("b "+f, x...) }
	}
	a, b := New(ca), New(cb)
	const n = 160
	ab, ba := make([]int16, n), make([]int16, n)
	oa, ob := make([]int16, n), make([]int16, n)
	oct := make([]byte, n)
	law := func(dst, src []int16) {
		g711.Encode(g711.ULaw, oct, src)
		g711.Decode(g711.ULaw, dst, oct)
	}
	var sa, sb Status
	for f := 0; f < 50*900; f++ {
		step(a, b, sa, sb)
		a.Process(ba, oa)
		b.Process(ab, ob)
		law(ab, oa)
		law(ba, ob)
		sa, sb = a.Status(), b.Status()
		if sa.Result != Running && sb.Result != Running {
			break
		}
	}
	return sa, sb, got
}

// samePages tells that the pages are those of priDoc, row for row.
func samePages(got []*t4.Page) error {
	want := priDoc()
	if len(got) != len(want) {
		return fmt.Errorf("%d pages, want %d", len(got), len(want))
	}
	for i, p := range got {
		if p.Rows != want[i].Rows || p.Fine != want[i].Fine {
			return fmt.Errorf("page %d: %d rows fine %v", i+1, p.Rows, p.Fine)
		}
	}
	return nil
}

// TestPRISenderAsks: the sender asks for a procedure interrupt
// (PRI-MPS or PRI-EOM after page 1; T.30 5.3.6.1.6, .7, Figure 5-2). A
// receiver with interrupts whose host takes it answers PIP: both stop
// (WaitResume, interrupt 1), then phase B again (the receiver answers)
// and page 2. One without interrupts answers MCF; one whose host does
// not answer answers MCF after T3. Each time both pages come. The same
// with ECM (A.6: PPS-PRI-Q).
func TestPRISenderAsks(t *testing.T) {
	for run := range 6 {
		mode, ecm := run%3, run >= 3
		t.Run(fmt.Sprintf("mode %d ECM %v", mode, ecm), func(t *testing.T) {
			asked, stopped, waited := false, false, false
			var tick, tWait, tResp int
			sa, sb, got := priCall(t, false, mode != 1, ecm, false, func(a, b *Machine, xa, xb Status) {
				tick++
				if !asked {
					a.Interrupt(false)
					asked = true
				}
				if xb.Waiting == WaitResponse {
					if !waited {
						tWait = tick
					}
					waited = true
					if mode == 0 {
						b.Interrupt(false)
						b.Resume()
					}
				} else if waited && tResp == 0 {
					tResp = tick
				}
				if xa.Waiting == WaitResume && xb.Waiting == WaitResume {
					if xa.Interrupt != 1 || xb.Interrupt != 1 || xb.Pages != 1 {
						t.Errorf("stopped: a %+v, b %+v", xa, xb)
					}
					stopped = true
					b.Restart(true)
					a.Restart(false)
				}
			})
			if sa.ECM != ecm || stopped != (mode == 0) || waited != (mode != 1) {
				t.Errorf("ECM %v stopped %v waited %v", sa.ECM, stopped, waited)
			}
			if mode == 2 {
				// T3: 8 s
				if d := (tResp - tWait) * 20; d < 7900 || d > 8100 {
					t.Errorf("T3 took %d ms", d)
				}
			}
			if sa.Result != OK || sb.Result != OK || sb.Pages != 2 || sa.Interrupt != 0 {
				t.Fatalf("a %+v, b %+v", sa, sb)
			}
			if err := samePages(got[1]); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestPRIRolesSwap: the roles swap at a procedure interrupt (T.32
// 8.3.2.4: +FVO, then ATA on the side that sent). The first sender
// answers and receives in ECM: it gets the ECM block's buffer then.
func TestPRIRolesSwap(t *testing.T) {
	asked, stopped := false, false
	sa, sb, got := priCall(t, false, true, true, true, func(a, b *Machine, xa, xb Status) {
		if !asked {
			a.Interrupt(false)
			asked = true
		}
		if xb.Waiting == WaitResponse {
			b.Interrupt(false)
			b.Resume()
		}
		if !stopped && xa.Waiting == WaitResume && xb.Waiting == WaitResume {
			stopped = true
			a.Restart(true)
			b.Restart(false)
		}
	})
	if !stopped || !sa.ECM || sa.Result != OK || sb.Result != OK || sa.Pages < 1 || len(got[0]) < 1 {
		t.Fatalf("stopped %v: a %+v, b %+v", stopped, sa, sb)
	}
}

// TestPRIReceiverAsks: the receiver asks (PIP after page 1). A sender
// with interrupts answers PRI-EOM and both stop, then phase B again
// and page 2; one without interrupts goes on as after MCF. Asked after
// page 1, the PIP goes after page 2 (EOP): the DCN of a sender without
// interrupts gives interrupt 3. The same with ECM (PIP to PPS-Q, then
// the sender's PPS-PRI-Q).
func TestPRIReceiverAsks(t *testing.T) {
	for run := range 6 {
		mode, ecm := run%3, run >= 3
		aInt := mode == 1
		t.Run(fmt.Sprintf("mode %d ECM %v", mode, ecm), func(t *testing.T) {
			asked, stopped := false, false
			sa, sb, got := priCall(t, aInt, false, ecm, false, func(a, b *Machine, xa, xb Status) {
				if !asked && (mode < 2 || xa.Pages == 1) {
					b.Interrupt(false)
					asked = true
				}
				if xa.Waiting == WaitResume && xb.Waiting == WaitResume {
					if xa.Interrupt != 1 || xb.Interrupt != 1 {
						t.Errorf("stopped: a %+v, b %+v", xa, xb)
					}
					stopped = true
					b.Restart(true)
					a.Restart(false)
				}
			})
			want := 0
			if mode == 2 {
				want = 3
			}
			if sa.ECM != ecm || stopped != aInt || sb.Interrupt != want {
				t.Errorf("ECM %v stopped %v interrupt %d", sa.ECM, stopped, sb.Interrupt)
			}
			if sa.Result != OK || sb.Result != OK || sb.Pages != 2 {
				t.Fatalf("a %+v, b %+v", sa, sb)
			}
			if err := samePages(got[1]); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestDoubleSided: T.30 bits 113 and 114 (Notes 66 to 68). The
// sender's mode goes in the DCS when the receiver's DIS has it
// (alternate: bit 113; continuous: bit 114, which the DIS sets with
// 113), else the pages go as single-sided; both sides report the mode.
func TestDoubleSided(t *testing.T) {
	for _, k := range []struct{ a, b, want int }{{1, 1, 1}, {1, 2, 1}, {2, 2, 2}, {2, 1, 0}, {1, 0, 0}, {0, 2, 0}} {
		var got []*t4.Page
		ca := Config{Ident: "1", Duplex: k.a}
		cb := Config{Ident: "2", Duplex: k.b}
		sa, sb, pages := faxCall(t, ca, cb, priDoc(), 0)
		got = pages
		if sa.Result != OK || sb.Result != OK || len(got) != 2 {
			t.Fatalf("%d %d: a %+v, b %+v", k.a, k.b, sa, sb)
		}
		if sa.Duplex != k.want || sb.Duplex != k.want {
			t.Errorf("%d %d: duplex %d %d, want %d", k.a, k.b, sa.Duplex, sb.Duplex, k.want)
		}
	}
}

// TestRecordingLength: Table 2/T.30, bits 19 and 20. Our DIS says
// unlimited (or A4, or A4 and B4, as RecLength says), and the DCS
// chooses the longest that the DIS offers.
func TestRecordingLength(t *testing.T) {
	for rec, want := range []int{2, 0, 1} {
		sa, sb, _ := faxCall(t, Config{Ident: "1"}, Config{Ident: "2", RecLength: rec}, priDoc(), 0)
		if sa.Result != OK || sa.Length != want || sb.Length != want || sa.RemoteLength != want {
			t.Errorf("RecLength %d: a %+v, b %+v", rec, sa, sb)
		}
	}
}
