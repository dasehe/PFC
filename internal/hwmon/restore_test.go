// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package hwmon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOriginalModeSurvivesProcessRestart(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "hwmon0")
	_ = os.MkdirAll(dir, 0o755)
	for k, v := range map[string]string{"name": "nct6798", "pwm1": "128", "pwm1_enable": "5"} {
		_ = os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644)
	}
	state := filepath.Join(t.TempDir(), "state.json")

	first := NewManager(base)
	if err := first.SetStatePath(state); err != nil {
		t.Fatal(err)
	}
	if err := first.SetPWMPercent("nct6798", "hwmon0", 1, 40); err != nil {
		t.Fatal(err)
	}

	// The process dies; "pfc-server -restore" runs.
	second := NewManager(base)
	if err := second.SetStatePath(state); err != nil {
		t.Fatal(err)
	}
	if err := second.RestoreAll(); err != nil {
		t.Fatal(err)
	}
	if got := readTrimmed(filepath.Join(dir, "pwm1_enable")); got != "5" {
		t.Fatalf("expected mode 5, got %s", got)
	}
}
