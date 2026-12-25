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

func TestStaleStateCannotTurnManualIntoTheOriginal(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "hwmon0")
	_ = os.MkdirAll(dir, 0o755)
	for k, v := range map[string]string{"name": "it8689", "pwm1": "66", "pwm1_enable": "2"} {
		_ = os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644)
	}
	state := filepath.Join(t.TempDir(), "state.json")
	enable := func() string { return readTrimmed(filepath.Join(dir, "pwm1_enable")) }

	server := NewManager(base)
	_ = server.SetStatePath(state)
	_ = server.SetPWMPercent("it8689", "hwmon0", 1, 40)

	// Someone runs "-restore" while the server keeps running and writing.
	other := NewManager(base)
	_ = other.SetStatePath(state)
	_ = other.RestoreAll()
	_ = server.SetPWMPercent("it8689", "hwmon0", 1, 40)

	// The server is killed; its ExecStopPost and the next start follow.
	post := NewManager(base)
	_ = post.SetStatePath(state)
	_ = post.RestoreAll()
	if enable() != "2" {
		t.Fatalf("not restored: %s", enable())
	}
	next := NewManager(base)
	_ = next.SetStatePath(state)
	_ = next.SetPWMPercent("it8689", "hwmon0", 1, 40)
	_ = next.RestoreBIOS("it8689", "hwmon0", 1)
	if enable() != "2" {
		t.Fatalf("manual mode was taken as the original: %s", enable())
	}
}
