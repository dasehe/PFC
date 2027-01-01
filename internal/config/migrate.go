// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"fmt"
	"slices"
)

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
	groupProfiles(c)
	// Installations from before the flag with fans were set up already.
	if c.SchemaVersion < 4 && len(c.Fans) > 0 {
		c.SetupDone = true
	}
	c.SchemaVersion = CurrentSchemaVersion
}

// groupProfiles turns the per fan setups of earlier versions into groups: fans
// doing the same go together, pumps apart. The setup made by hand becomes a
// profile too, so that Custom is always one.
func groupProfiles(c *Config) {
	for i := range c.Profiles {
		if p := &c.Profiles[i]; len(p.Groups) == 0 {
			p.Groups = GroupByAssignment(c.Fans, p.Fans)
			p.Fans = nil
		}
	}
	if c.SchemaVersion >= 3 || c.ActiveProfile != "" {
		return
	}
	mine := c.Custom
	if c.Preset == "custom" {
		mine = map[string]FanAssignment{}
		for _, f := range c.Fans {
			mine[f.ID] = FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
	}
	// Curves of a behaviour belong to it: nothing made by hand follows them.
	own := slices.ContainsFunc(c.Curves, func(cu CurveConfig) bool {
		return cu.Profile == "" && slices.ContainsFunc(c.Fans, func(f FanConfig) bool { return mine[f.ID].CurveID == cu.ID })
	})
	groups := GroupByAssignment(c.Fans, mine)
	if !own || len(groups) == 0 {
		return
	}
	p := CoolingProfile{ID: "p-mine", Name: "My setup", Groups: groups}
	c.Profiles = append(c.Profiles, p)
	if c.Preset == "custom" {
		c.ActiveProfile = p.ID
	}
}

// GroupByAssignment puts together the fans that do the same, pumps apart.
func GroupByAssignment(fans []FanConfig, how map[string]FanAssignment) []FanGroup {
	var groups []FanGroup
	index := map[string]int{}
	for _, f := range fans {
		a, ok := how[f.ID]
		if !ok || !f.Enabled {
			continue
		}
		mode := a.Mode
		if mode != "manual" {
			mode = "curve"
		}
		key, name := fmt.Sprintf("%s|%s|%t", mode, a.CurveID, f.Kind == "pump"), f.Name
		if mode == "manual" {
			key = fmt.Sprintf("%s|%d|%t", mode, a.ManualPWM, f.Kind == "pump")
		}
		if i, ok := index[key]; ok {
			groups[i].Fans = append(groups[i].Fans, f.ID)
			groups[i].Name = fmt.Sprintf("Group %d", i+1)
			continue
		}
		index[key] = len(groups)
		if f.Kind == "pump" {
			name = "AIO pump"
		}
		g := FanGroup{ID: fmt.Sprintf("g%d", len(groups)+1), Name: name, Fans: []string{f.ID}, Mode: mode, CurveID: a.CurveID, ManualPWM: a.ManualPWM}
		if mode == "manual" {
			g.CurveID = ""
		}
		groups = append(groups, g)
	}
	return groups
}
