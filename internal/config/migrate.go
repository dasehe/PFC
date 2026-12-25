// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import "slices"

// Migrate brings a configuration written by an earlier version up to date.
func Migrate(c *Config) {
	if m, ok := ParseMode(c.Mode); ok {
		c.Mode = m
	}
	// The separate host and host+VM curves became one that always sees both.
	old := []string{"auto-host-cpu", "auto-vm-host"}
	var system *CurveConfig
	kept := []CurveConfig{}
	for i := range c.Curves {
		cu := c.Curves[i]
		if !slices.Contains(old, cu.ID) {
			kept = append(kept, cu)
			continue
		}
		if system == nil {
			cu.ID, cu.Name = SystemCurveID, "System (CPU + GPUs)"
			cu.Sources = slices.DeleteFunc(slices.Clone(cu.Sources), func(s SensorRef) bool { return s.Source != "host" })
			cu.Sources = append(cu.Sources, SensorRef{Source: SourceGuestGPUs})
			kept = append(kept, cu)
			system = &kept[len(kept)-1]
		}
	}
	c.Curves = kept
	rename := func(id *string) {
		if slices.Contains(old, *id) {
			*id = SystemCurveID
		}
	}
	for i := range c.Fans {
		rename(&c.Fans[i].CurveID)
	}
	for i := range c.GPUControls {
		rename(&c.GPUControls[i].CurveID)
	}
	if c.Preset == "" {
		c.Preset = "custom"
	}
	c.SchemaVersion = CurrentSchemaVersion
}
