// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

import "testing"

func TestBuildDiagnosis(t *testing.T) {
	// Gigabyte B550 with 0 PWM should recommend install_it87_dkms.
	r := BuildDiagnosis("linux", "Gigabyte Technology Co., Ltd.", "B550 GAMING X V2", "7.0.14-34-pve", 10, 0, false)
	if len(r.Actions) == 0 {
		t.Fatalf("expected recommended actions for Gigabyte with 0 PWM")
	}
	foundDKMS := false
	for _, a := range r.Actions {
		if a.ID == "install_it87_dkms" && a.Recommended {
			foundDKMS = true
		}
	}
	if !foundDKMS {
		t.Fatalf("expected install_it87_dkms to be recommended, got %+v", r.Actions)
	}

	// Host with PWM channels already working should be Ready.
	ok := BuildDiagnosis("linux", "ASUSTeK COMPUTER INC.", "ROG STRIX B550-F", "6.8.12", 17, 7, true)
	if ok.PWMCount != 7 || len(ok.Actions) != 0 {
		t.Fatalf("expected ready report with no actions, got %+v", ok)
	}

	// Whitelist check rejects arbitrary IDs.
	if _, err := RunAction(t.Context(), "rm_rf_root"); err == nil {
		t.Fatalf("expected error for non-whitelisted action")
	}
}
