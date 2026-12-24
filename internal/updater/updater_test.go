// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package updater

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.9.2-dev", "v0.9.2", -1},
		{"v0.9.2", "v0.9.2-dev", 1},
		{"v0.8.6", "v0.9.2", -1},
		{"v0.9.2", "v0.8.6", 1},
		{"v0.10.0-dev", "v0.9.2", 1},
		{"v0.9.1-dev", "v0.9.2-dev", -1},
		{"v0.9.2", "v0.9.2", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if !IsMinorOrMajorDiff("v0.9.2", "v0.8.6") {
		t.Errorf("expected minor diff for v0.9.2 vs v0.8.6")
	}
	if IsMinorOrMajorDiff("v0.9.2", "v0.9.1-dev") {
		t.Errorf("did not expect minor diff for v0.9.2 vs v0.9.1-dev")
	}
}
