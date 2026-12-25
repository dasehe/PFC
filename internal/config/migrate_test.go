// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import "testing"

func TestOldConfigurationBecomesAutomatic(t *testing.T) {
	c := &Config{
		Mode: "vm-assisted",
		Curves: []CurveConfig{
			{ID: "auto-host-cpu", Sources: []SensorRef{{Source: "host", SensorID: "cpu"}}},
			{ID: "auto-vm-host", Sources: []SensorRef{{Source: "host", SensorID: "cpu"}, {Source: "vm:a", SensorID: "gpu_edge"}}},
			{ID: "mine"},
		},
		Fans:        []FanConfig{{CurveID: "auto-vm-host"}, {CurveID: "mine"}},
		GPUControls: []GPUControlConfig{{CurveID: "auto-host-cpu"}},
	}
	Migrate(c)
	Migrate(c) // idempotent
	if c.Mode != ModeAuto || len(c.Curves) != 2 || c.Curves[0].ID != SystemCurveID || c.Preset != "custom" {
		t.Fatalf("%+v", c)
	}
	if s := c.Curves[0].Sources; len(s) != 2 || s[1].Source != SourceGuestGPUs {
		t.Fatalf("sources: %+v", s)
	}
	if c.Fans[0].CurveID != SystemCurveID || c.Fans[1].CurveID != "mine" || c.GPUControls[0].CurveID != SystemCurveID {
		t.Fatal("references not renamed")
	}
}
