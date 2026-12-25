// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAMDCurveCommitsAndResets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fan_curve")
	_ = os.WriteFile(path, []byte("OD_FAN_CURVE:\nOD_RANGE:\nFAN_CURVE(hotspot temp): 25C 100C\nFAN_CURVE(fan speed): 20% 100%\n"), 0o644)
	for mode, want := range map[string]string{"manual": "c\n", "auto": "c\n"} {
		if err := applyAMDCurve(path, mode, 5); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Fatalf("%s: last write %q", mode, got)
		}
		_ = os.WriteFile(path, []byte("x"), 0o644)
	}
}
