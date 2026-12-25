// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package country

import (
	"slices"
	"testing"
)

// TestFind checks the countries by code and by name, the countries of
// the tones only, and the tones' other names.
func TestFind(t *testing.T) {
	if len(Sets) != 72 || len(toneTable) != 192 {
		t.Fatalf("%d sets, %d tones", len(Sets), len(toneTable))
	}
	c := Default()
	if c.Name != "USA" || c.P.DialPause != 2 || c.P.HookFlash != 50 || c.Tones == nil ||
		c.Tones.Name != "UNITED_STATES_OF_AMERICA" || c.Rules.RetryMax != 0 {
		t.Errorf("default %+v", c)
	}
	if c, ok := ByCode(0); !ok || c.Name != "JAPAN" || c.Rules.WaitMaxS != 120 {
		t.Errorf("code 0: %v %+v", ok, c)
	}
	if _, ok := ByCode(0x999); ok {
		t.Error("code 999 found")
	}
	if c, ok := ByName("united kingdom"); !ok || c.Name != "UK" || c.TonesOnly || c.Rules.OnhookMinMs != 1500 {
		t.Errorf("united kingdom: %v %+v", ok, c)
	}
	if c, ok := ByName("Albania"); !ok || !c.TonesOnly || c.DisplayName() != "ALBANIA (USA line)" ||
		c.Tones.Busy.Cadence[0] != 0.5 {
		t.Errorf("Albania: %v %+v", ok, c)
	}
	if _, ok := ByName("Atlantis"); ok {
		t.Error("Atlantis found")
	}
	if FindTones("hong-kong") == nil || FindTones("us").Dial.F2 != 440 {
		t.Error("tones by another name")
	}
	if g, _ := ByName("GERMANY"); g.Rules.RetryFirstS != 30 || g.Code != 0x42 {
		t.Errorf("Germany %+v", g)
	}
}

// TestCallAttempts checks the repeated call attempts by the rules of
// Bulgaria: the short and the long waits, the highest number, the end
// of a series, a successful call and the lists.
func TestCallAttempts(t *testing.T) {
	r := RulesFor("BULGARIA")
	var a CallAttempts
	n := NumberOf("T 555-1234;more")
	if n != "5551234" {
		t.Fatalf("NumberOf %q", n)
	}
	now := int64(1000)
	a.Failed(n, now, r)
	if v := a.Check(n, now+4000, r); v != Delayed {
		t.Errorf("4 s after 1 failure: %v", v)
	}
	if v := a.Check(n, now+5000, r); v != Ok {
		t.Errorf("5 s after 1 failure: %v", v)
	}
	a.Failed(n, now, r)
	a.Failed(n, now, r)
	// three failures: past retry_short (2), 60 s
	if v := a.Check(n, now+30000, r); v != Delayed {
		t.Errorf("30 s after 3 failures: %v", v)
	}
	if got := a.Listed(Delayed, now+30000, r); !slices.Equal(got, []string{n}) {
		t.Errorf("delayed %q", got)
	}
	for range 9 {
		a.Failed(n, now, r)
	}
	if v := a.Check(n, now+120000, r); v != Blacklisted {
		t.Errorf("12 failures: %v", v)
	}
	// the series ends after 120 minutes
	if v := a.Check(n, now+120*60000, r); v != Ok {
		t.Errorf("a new series: %v", v)
	}
	a.Failed("1", now, r)
	a.Succeeded("1")
	if a.Check("1", now, r) != Ok || len(a.Listed(Delayed, now, r)) != 0 {
		t.Error("a successful call")
	}
	// no rules: nothing kept
	var b CallAttempts
	b.Failed(n, now, RulesFor("USA"))
	if b.Check(n, now, RulesFor("USA")) != Ok {
		t.Error("USA delayed")
	}
}
