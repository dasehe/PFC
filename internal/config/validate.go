// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const (
	MinCriticalC = 40.0
	MaxCriticalC = 110.0
	maxNameRunes = 128
)

// ErrInvalid marks a configuration rejected by Validate.
var ErrInvalid = errors.New("invalid configuration")

// Names reach HTML, attributes and inline handlers in the Web UI, so characters
// that could break out of any of them are swapped for harmless look-alikes.
var nameReplacer = strings.NewReplacer("<", "\u2039", ">", "\u203a", `"`, "\u201d", "'", "\u2019", "`", "\u2019", "&", "\uff06", `\`, "\uff3c")

// CleanName sanitizes a user or guest supplied label.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxNameRunes {
		s = string(r[:maxNameRunes])
	}
	return nameReplacer.Replace(s)
}

// Sanitize cleans every free-text field of the configuration.
func Sanitize(c *Config) {
	clean := func(fields ...*string) {
		for _, f := range fields {
			*f = CleanName(*f)
		}
	}
	for i := range c.Fans {
		f := &c.Fans[i]
		clean(&f.ID, &f.Name, &f.Driver, &f.Mode, &f.CurveID, &f.Kind, &f.Calibration)
	}
	for i := range c.VMs {
		clean(&c.VMs[i].Name, &c.VMs[i].OS)
	}
	for i := range c.GPUControls {
		g := &c.GPUControls[i]
		clean(&g.ID, &g.Name, &g.Mode, &g.CurveID)
	}
	for i := range c.Curves {
		cu := &c.Curves[i]
		clean(&cu.ID, &cu.Name, &cu.CombineMode)
		for j := range cu.Sources {
			clean(&cu.Sources[j].Source, &cu.Sources[j].SensorID)
		}
	}
	for k, v := range c.UIPrefs.SensorAliases {
		c.UIPrefs.SensorAliases[k] = CleanName(v)
	}
}

// Validate rejects values that would make cooling unsafe or meaningless.
func Validate(c *Config) error {
	switch c.AirflowGoal {
	case "", "dust", "balanced", "cooling":
	default:
		return fmt.Errorf("%w: unknown airflow goal %q", ErrInvalid, c.AirflowGoal)
	}
	if c.IntakeLimit < 0 || c.IntakeLimit > 100 {
		return fmt.Errorf("%w: intake limit must be 0..100", ErrInvalid)
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
	}
	pct := func(v int) bool { return v >= 0 && v <= 100 }
	if _, ok := ParseMode(c.Mode); !ok {
		return bad("unknown mode %q", c.Mode)
	}
	if c.CriticalTempC < MinCriticalC || c.CriticalTempC > MaxCriticalC {
		return bad("critical_temp_c must be between %.0f and %.0f", MinCriticalC, MaxCriticalC)
	}
	for _, f := range c.Fans {
		if !pct(f.MinPWM) || !pct(f.MaxPWM) || !pct(f.ManualPWM) || !pct(f.StartPWM) || !pct(f.StopPWM) {
			return bad("fan %q: PWM values must be 0..100", f.ID)
		}
		if f.Kind != "" && f.Kind != "fan" && f.Kind != "pump" && f.Kind != "cpu" {
			return bad("fan %q: unknown kind %q", f.ID, f.Kind)
		}
		switch f.Position {
		case "", "front", "bottom", "side", "top", "rear", "inside":
		default:
			return bad("fan %q: unknown position %q", f.ID, f.Position)
		}
		if f.Slot < 0 || f.Slot > 7 {
			return bad("fan %q: unknown place in the case", f.ID)
		}
		if f.Airflow != "" && f.Airflow != "intake" && f.Airflow != "exhaust" {
			return bad("fan %q: airflow must be intake or exhaust", f.ID)
		}
		if f.FanCount < 0 || f.FanCount > 12 {
			return bad("fan %q: between 1 and 12 fans per connector", f.ID)
		}
		if f.MaxPWM > 0 && f.MinPWM > f.MaxPWM {
			return bad("fan %q: min_pwm is above max_pwm", f.ID)
		}
	}
	pumps := map[string]bool{}
	for _, f := range c.Fans {
		pumps[f.ID] = f.Kind == "pump"
	}
	for _, p := range c.Profiles {
		used := map[string]bool{}
		for _, g := range p.Groups {
			if g.Mode != "curve" && g.Mode != "manual" {
				return bad("group %q: follow a curve or hold a speed", g.Name)
			}
			if !pct(g.ManualPWM) {
				return bad("group %q: speed must be 0..100", g.Name)
			}
			for i, id := range g.Fans {
				if used[id] {
					return bad("profile %q: a fan is in two groups", p.Name)
				}
				used[id] = true
				if pumps[id] != pumps[g.Fans[0]] && i > 0 {
					return bad("group %q: a pump cannot share a group with fans", g.Name)
				}
			}
		}
	}
	for _, cu := range c.Curves {
		if cu.ResponseS < 0 || cu.ResponseS > 120 {
			return bad("curve %q: response must be 0..120 s", cu.ID)
		}
		if len(cu.Points) == 0 {
			return bad("curve %q has no points", cu.ID)
		}
		for _, p := range cu.Points {
			if !pct(p.PWM) || p.TempC < -40 || p.TempC > 150 {
				return bad("curve %q: point out of range", cu.ID)
			}
		}
	}
	return nil
}

// Clone returns a deep copy, safe to read or modify without the engine lock.
func (c *Config) Clone() Config {
	var out Config
	data, err := json.Marshal(c)
	if err != nil || json.Unmarshal(data, &out) != nil {
		return *c
	}
	return out
}
