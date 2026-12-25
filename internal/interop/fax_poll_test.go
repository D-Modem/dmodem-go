// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package interop

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/D-Modem/dmodem-go/fax"
	"github.com/D-Modem/dmodem-go/fax/t4"
)

// TestFaxPoll polls between the Go fax machine and the C++ one, both
// ways, with and without ECM: the poller calls, sends the DTC after
// the DIS and receives the polled machine's two pages. (Both pages are
// fine: with EOM between them, a C++ machine without D-Modem PR 371
// does not take the poller's DIS.)
func TestFaxPoll(t *testing.T) {
	for _, goPolls := range []bool{true, false} {
		for _, ecm := range []bool{false, true} {
			t.Run(fmt.Sprintf("Go polls %v ECM %v", goPolls, ecm), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				pages := []*t4.Page{faxTestPage(4, 500, true), faxTestPage(5, 300, true)}
				var args []string
				if ecm {
					args = append(args, "-e")
				}
				var got []*t4.Page
				cfg := fax.Config{ECM: ecm}
				if testing.Verbose() {
					cfg.Log = func(f string, a ...any) { t.Logf("go "+f, a...) }
				}
				if goPolls {
					args = append(args, "polled")
					for i, pg := range pages {
						path := filepath.Join(dir, fmt.Sprintf("in%d.pbm", i+1))
						writePBM(t, path, pg)
						args = append(args, path)
					}
					cfg.Sending, cfg.Host, cfg.Ident = true, true, "+1 555 0190"
					cfg.PageReceived = func(pg *t4.Page) { got = append(got, pg) }
				} else {
					args = append(args, "poll", filepath.Join(dir, "page"))
					next := 0
					cfg.Polled, cfg.Ident = true, "+1 555 0110"
					cfg.NextPage = func() *t4.Page {
						if next == len(pages) {
							return nil
						}
						next++
						return pages[next-1]
					}
				}
				p := startFaxPeer(t, args...)
				m := fax.New(cfg)
				runFaxStep(t, func(in, out []int16) bool {
					m.Process(in, out)
					if st := m.Status(); st.Waiting == fax.WaitDCS && !m.Poll() {
						t.Fatalf("no poll: %+v", st)
					}
					return m.Status().Done
				}, p, 20, func() string { return fmt.Sprintf("%+v", m.Status()) })
				s := m.Status()
				if s.Result != fax.OK || !s.Complete || !strings.HasPrefix(p.doneLine(), "DONE 1 2 ") {
					t.Fatalf("Go %+v, C++ %q", s, p.doneLine())
				}
				want := "+1 555 0210"
				if !goPolls {
					want = "+1 555 0290"
					for i := range pages {
						got = append(got, readPBM(t, filepath.Join(dir, fmt.Sprintf("page%d.pbm", i+1))))
					}
				}
				if s.RemoteIdent != want || s.ECM != ecm {
					t.Fatalf("Go %+v", s)
				}
				checkPages(t, got, pages, ecm)
			})
		}
	}
}
