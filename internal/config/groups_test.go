// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import "testing"

func TestAnEarlierCustomSetupBecomesAProfileOfGroups(t *testing.T) {
	c := &Config{SchemaVersion: 2, Mode: "auto", Preset: "custom",
		Curves: []CurveConfig{{ID: "mine"}},
		Fans: []FanConfig{
			{ID: "a", Name: "A", Enabled: true, CurveID: "mine"},
			{ID: "b", Name: "B", Enabled: true, CurveID: "mine"},
			{ID: "p", Name: "P", Enabled: true, Kind: "pump", Mode: "manual", ManualPWM: 55},
		}}
	Migrate(c)
	if len(c.Profiles) != 1 || c.ActiveProfile != c.Profiles[0].ID || len(c.Profiles[0].Groups) != 2 || len(c.Profiles[0].Groups[0].Fans) != 2 {
		t.Fatalf("%+v", c.Profiles)
	}
	c.Profiles, c.ActiveProfile = nil, ""
	if Migrate(c); len(c.Profiles) != 0 {
		t.Fatal("a deleted profile came back")
	}
}
