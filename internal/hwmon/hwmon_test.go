// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package hwmon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverAndSetPWM(t *testing.T) {
	tmp := t.TempDir()
	hw0 := filepath.Join(tmp, "hwmon0")
	if err := os.MkdirAll(hw0, 0o755); err != nil {
		t.Fatal(err)
	}

	write := func(name, val string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(hw0, name), []byte(val), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("name", "nct6798\n")
	write("temp1_input", "42500\n")
	write("temp1_label", "SYSTIN\n")
	write("fan1_input", "1150\n")
	write("pwm1", "128\n")
	write("pwm1_enable", "2\n")

	mgr := NewManager(tmp)
	snap, err := mgr.Discover()
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(snap.Temps) != 1 || snap.Temps[0].TempC != 42.5 {
		t.Fatalf("unexpected temps: %+v", snap.Temps)
	}
	if len(snap.Fans) != 1 || snap.Fans[0].RPM != 1150 || snap.Fans[0].PWM != 128 {
		t.Fatalf("unexpected fans: %+v", snap.Fans)
	}

	if err := mgr.SetPWMPercent("nct6798", "hwmon0", 1, 50); err != nil {
		t.Fatalf("SetPWMPercent failed: %v", err)
	}
	if got := readTrimmed(filepath.Join(hw0, "pwm1_enable")); got != "1" {
		t.Fatalf("expected pwm1_enable=1, got %q", got)
	}
	if got := readTrimmed(filepath.Join(hw0, "pwm1")); got != "127" {
		t.Fatalf("expected pwm1=127, got %q", got)
	}

	if err := mgr.RestoreBIOS("nct6798", "hwmon0", 1); err != nil {
		t.Fatalf("RestoreBIOS failed: %v", err)
	}
	if got := readTrimmed(filepath.Join(hw0, "pwm1_enable")); got != "2" {
		t.Fatalf("expected pwm1_enable=2, got %q", got)
	}
}
