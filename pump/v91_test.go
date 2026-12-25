// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package pump

import (
	"math/rand/v2"
	"testing"

	"github.com/D-Modem/dmodem-go/internal/hooks"
)

// TestGoToGoV91 connects two Go pumps with V.91: both with +MS=V91, and
// a V91 caller to a V90 answerer (which offers V.91 with S117 0). A
// silent end makes both go to V.34 (8.3/V.91).
func TestGoToGoV91(t *testing.T) {
	cases := []struct {
		name     string
		answerer ID
		mute     bool   // the answerer sends nothing in V.91
		want     string // the modulation of the connection
	}{
		{"V91 to V91", V91, false, "V91"},
		{"V91 to V90", V90, false, "V91"},
		{"V91 to V92", V92, false, "V91"},
		{"escape to V.34", V91, true, "V34"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// (the hooks are global: these cases run one by one)
			hooks.V91.Mute[0] = tc.mute
			defer func() { hooks.V91.Mute[0] = false }()
			l := &line{rng: rand.New(rand.NewPCG(3, 4)), oct: make([]byte, 160)}
			var c, a *end
			runCallSetup(t, V91, l, 0, func(ce, ae *end) {
				c, a = ce, ae
				if tc.answerer != V91 {
					ae.cfg.ID = tc.answerer
					ae.remake(t, 0)
				}
			})
			if c.p.Name() != tc.want || a.p.Name() != tc.want {
				t.Fatalf("modulation: caller %s, answerer %s; want %s", c.p.Name(), a.p.Name(), tc.want)
			}
			tx, rx := c.p.Rates()
			if tc.want == "V91" && (tx < 56000 || rx < 56000) {
				t.Errorf("rates %d/%d, want 56000 or more", tx, rx)
			}
		})
	}
}
