// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package q850

import "testing"

// TestCauses checks the texts, the values of SIP's status codes and of
// Reason headers.
func TestCauses(t *testing.T) {
	for c, want := range map[int]string{17: "User busy", 31: "Normal, unspecified", 20: "Normal event",
		45: "Resource unavailable", 120: "Interworking"} {
		if got := Text(c); got != want {
			t.Errorf("Text(%d) = %q, want %q", c, got, want)
		}
	}
	for s, want := range map[int]int{486: UserBusy, 404: Unallocated, 503: TemporaryFailure, 699: Interworking, 200: None, 180: None} {
		if got := FromSIP(s); got != want {
			t.Errorf("FromSIP(%d) = %d, want %d", s, got, want)
		}
	}
	for v, want := range map[string]int{
		`SIP ;cause=200 ;text="a, b; c", Q.850 ; cause = 17 ;text="Busy"`: 17,
		`q.850;text="x";cause=16`: 16,
		`Q.850;cause=1000`:        None,
		`SIP;cause=486`:           None,
		`Q.850;cause=abc`:         None,
	} {
		if got := FromReason(v); got != want {
			t.Errorf("FromReason(%q) = %d, want %d", v, got, want)
		}
	}
}
