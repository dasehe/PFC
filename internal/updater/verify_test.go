// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package updater

import "testing"

func TestChecksumsURLOnlyTrustsOwnReleases(t *testing.T) {
	sums, name, err := checksumsURL("https://github.com/dasehe/pfc/releases/download/v1.0.0/pfc-agent-linux-amd64")
	if err != nil || name != "pfc-agent-linux-amd64" || sums != "https://github.com/dasehe/pfc/releases/download/v1.0.0/checksums.txt" {
		t.Fatalf("unexpected: %q %q %v", sums, name, err)
	}
	for _, bad := range []string{
		"http://github.com/dasehe/PFC/releases/download/v1/x",
		"https://evil.example/pfc-agent",
		"https://github.com/other/PFC/releases/download/v1/x",
		"https://github.com/dasehe/PFC/releases/download/../../../other/x",
		"https://github.com/dasehe/PFC/releases/download/v1/..",
	} {
		if _, _, err := checksumsURL(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
