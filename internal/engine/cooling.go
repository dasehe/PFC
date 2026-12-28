// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

// A cooling profile is a named Custom setup: what every fan and pump does, each
// with its own curve or speed. A game gets one built from its recordings.

// FanPlan is what a proposed profile does with one fan, in words.
type FanPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Does string `json:"does"`
}

// ProfilePlan is a proposed profile, ready to be saved.
type ProfilePlan struct {
	Name   string                          `json:"name"`
	Goal   string                          `json:"goal"`
	Fans   map[string]config.FanAssignment `json:"fans"`
	Curves []config.CurveConfig            `json:"curves"`
	Plan   []FanPlan                       `json:"plan"`
}

type goalStyle struct {
	pump, radiatorLow, radiatorMid int
	chassis                        int // when nothing was learnt
	response, hysteresis, up, down float64
}

var styles = map[string]goalStyle{
	"quiet":       {pump: 45, radiatorLow: 40, radiatorMid: 60, chassis: 35, response: 45, hysteresis: 3, up: 5, down: 2},
	"balanced":    {pump: 55, radiatorLow: 40, radiatorMid: 65, chassis: 45, response: 30, hysteresis: 3, up: 10, down: 2},
	"performance": {pump: 75, radiatorLow: 50, radiatorMid: 80, chassis: 65, response: 10, hysteresis: 2, up: 25, down: 3},
}

func slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	if s := strings.Trim(b.String(), "-"); s != "" {
		return s
	}
	return "profile"
}

// rising makes a curve's temperatures strictly grow and stay under top.
func rising(top float64, points ...config.CurvePoint) []config.CurvePoint {
	for i := range points {
		points[i].TempC = math.Round(points[i].TempC)
		if i > 0 {
			points[i].TempC = max(points[i].TempC, points[i-1].TempC+2)
			points[i].PWM = max(points[i].PWM, points[i-1].PWM)
		}
	}
	for i := len(points) - 1; i >= 0; i-- {
		points[i].TempC = min(points[i].TempC, top-float64(2*(len(points)-1-i)))
	}
	return points
}

// PlanProfile builds a profile for a game from its recordings and what is known
// about each fan.
func (e *Engine) PlanProfile(name, goal string, recordings []sessions.Session) (ProfilePlan, error) {
	style, ok := styles[goal]
	if !ok {
		return ProfilePlan{}, fmt.Errorf("%w: unknown goal %q", config.ErrInvalid, goal)
	}
	var cpu, hot []float64
	for _, s := range recordings {
		for _, x := range s.Samples {
			if v, ok := x.Temps["CPU"]; ok {
				cpu = append(cpu, v)
			}
			if v, ok := x.Temps[sessions.Hottest]; ok {
				hot = append(hot, v)
			}
		}
	}
	if len(hot) < 60 {
		return ProfilePlan{}, fmt.Errorf("%w: record at least a few minutes first", config.ErrInvalid)
	}
	if len(cpu) == 0 {
		cpu = hot
	}
	slices.Sort(cpu)
	slices.Sort(hot)
	at := func(v []float64, p float64) float64 { return v[int(math.Round(p*float64(len(v)-1)))] }
	// Power learnt for the whole case, when PFC tried speeds in a recording.
	learnt := 0
	for _, p := range sessions.Propose(recordings) {
		if p.Goal == goal && p.PredictedC > 0 {
			learnt = p.PowerPct
		}
	}

	e.mu.RLock()
	defer e.mu.RUnlock()
	top := e.cfg.CriticalTempC - 2
	cpuSensor := ""
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && (cpuSensor == "" || t.Channel == 1) {
				cpuSensor = t.ID
			}
		}
	}
	id := slug(name)
	out := ProfilePlan{Name: strings.TrimSpace(name), Goal: goal, Fans: map[string]config.FanAssignment{}, Curves: []config.CurveConfig{}, Plan: []FanPlan{}}
	added := map[string]bool{}
	curve := func(suffix, title string, sources []config.SensorRef, points []config.CurvePoint) string {
		cid := "cp-" + id + "-" + suffix
		if !added[cid] {
			added[cid] = true
			out.Curves = append(out.Curves, config.CurveConfig{ID: cid, Name: out.Name + " · " + title, CombineMode: "max", Sources: sources, Points: points,
				ResponseS: style.response, HysteresisC: style.hysteresis, RampUpPctPerS: style.up, RampDnPctPerS: style.down})
		}
		return cid
	}
	describe := func(points []config.CurvePoint) string {
		var parts []string
		for _, p := range points {
			parts = append(parts, fmt.Sprintf("%.0f° → %d %%", p.TempC, p.PWM))
		}
		return strings.Join(parts, ", ")
	}
	for _, f := range e.cfg.Fans {
		if !f.Enabled || f.Driver == "nouveau" || f.Driver == "amdgpu" {
			continue // a card on the host keeps what it has
		}
		label := f.Name
		if label == "" {
			label = f.ID
		}
		var a config.FanAssignment
		does := ""
		switch {
		case f.Kind == calib.KindPump:
			pct := min(100, max(style.pump, f.MinPWM, calib.PumpFloor))
			a = config.FanAssignment{Mode: "manual", ManualPWM: pct}
			does = fmt.Sprintf("Fixed at %d %%: pumps barely change temperatures, and a steady one is not noticed", pct)
		case f.Kind == calib.KindCPU && cpuSensor != "":
			knee := at(cpu, .9)
			if goal == "quiet" {
				knee += 2
			} else if goal == "performance" {
				knee = at(cpu, .5)
			}
			points := rising(top, pt(knee-5, style.radiatorLow), pt(knee+4, style.radiatorMid), pt(knee+10, 100))
			a = config.FanAssignment{Mode: "curve", CurveID: curve("radiator", "Radiator", []config.SensorRef{{Source: "host", SensorID: cpuSensor}}, points)}
			does = "Follows the processor: " + describe(points)
		default:
			power, why := style.chassis, ""
			if learnt > 0 {
				power = learnt
				why = " (measured while recording)"
			}
			sources := []config.SensorRef{{Source: config.SourceGuestGPUs}}
			if cpuSensor != "" {
				sources = append([]config.SensorRef{{Source: "host", SensorID: cpuSensor}}, sources...)
			}
			suffix, title := "chassis", "Chassis"
			var points []config.CurvePoint
			if helps, tried := e.cfg.Helps[f.ID]; tried && len(helps) == 0 {
				suffix, title = "quiet-chassis", "Chassis (quiet)"
				points = rising(top, pt(at(hot, .9), 30), pt(top-5, 60), pt(top, 100))
				why = " (Thermal Impact Analysis found it cools nothing measurable)"
			} else {
				mid := 25 + (power-25)/2
				points = rising(top, pt(at(hot, .1)+3, 25), pt(at(hot, .5), max(25, mid)), pt(at(hot, .9)+2, max(30, power)), pt(at(hot, .9)+12, 100))
			}
			a = config.FanAssignment{Mode: "curve", CurveID: curve(suffix, title, sources, points)}
			does = "Follows processor and card: " + describe(points) + why
		}
		out.Fans[f.ID] = a
		out.Plan = append(out.Plan, FanPlan{ID: f.ID, Name: label, Kind: f.Kind, Does: does})
	}
	if len(out.Fans) == 0 {
		return ProfilePlan{}, fmt.Errorf("%w: there is no fan to set", config.ErrInvalid)
	}
	return out, nil
}

// SaveProfile stores a profile (replacing one of the same name) with its
// curves. Without fans given, it takes what each fan does now.
func (e *Engine) SaveProfile(name string, fans map[string]config.FanAssignment, curves []config.CurveConfig) (config.CoolingProfile, error) {
	name = strings.TrimSpace(config.CleanName(name))
	if name == "" {
		return config.CoolingProfile{}, fmt.Errorf("%w: the profile needs a name", config.ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	next := *e.cfg
	next.Curves = slices.Clone(e.cfg.Curves)
	for _, c := range curves {
		c.Profile = ""
		if i := slices.IndexFunc(next.Curves, func(x config.CurveConfig) bool { return x.ID == c.ID }); i >= 0 {
			if next.Curves[i].Profile != "" {
				return config.CoolingProfile{}, fmt.Errorf("%w: %q belongs to a behaviour", config.ErrInvalid, c.ID)
			}
			next.Curves[i] = c
		} else {
			next.Curves = append(next.Curves, c)
		}
	}
	if fans == nil {
		fans = map[string]config.FanAssignment{}
		for _, f := range next.Fans {
			fans[f.ID] = config.FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
	}
	p := config.CoolingProfile{ID: "p-" + strconv.FormatInt(time.Now().UnixMilli(), 36), Name: name, Fans: fans}
	next.Profiles = slices.Clone(e.cfg.Profiles)
	if i := slices.IndexFunc(next.Profiles, func(x config.CoolingProfile) bool { return strings.EqualFold(x.Name, name) }); i >= 0 {
		p.ID = next.Profiles[i].ID
		next.Profiles[i] = p
	} else {
		next.Profiles = append(next.Profiles, p)
	}
	if err := config.Validate(&next); err != nil {
		return config.CoolingProfile{}, err
	}
	*e.cfg = next
	return p, config.Save(e.cfgPath, e.cfg)
}

// ApplyProfile puts every fan as the profile says. It is a Custom setup: the
// hand made one in use before is kept and comes back with ApplyPreset("custom").
func (e *Engine) ApplyProfile(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := slices.IndexFunc(e.cfg.Profiles, func(x config.CoolingProfile) bool { return x.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: no such profile", config.ErrInvalid)
	}
	switch {
	case e.cfg.Preset == "custom" && e.cfg.ActiveProfile == "":
		// Leaving a setup made by hand: keep it.
		e.cfg.Custom = map[string]config.FanAssignment{}
		for _, f := range e.cfg.Fans {
			e.cfg.Custom[f.ID] = config.FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
	}
	p := e.cfg.Profiles[i]
	for k := range e.cfg.Fans {
		f := &e.cfg.Fans[k]
		if a, ok := p.Fans[f.ID]; ok {
			f.Mode, f.CurveID, f.ManualPWM = a.Mode, a.CurveID, a.ManualPWM
		}
	}
	// Fans the profile does not speak of must not stay on a behaviour's curve.
	detachProfileCurves(e.cfg)
	e.cfg.Preset, e.cfg.ActiveProfile = "custom", p.ID
	e.fanState = map[string]*fanRuntimeState{}
	return config.Save(e.cfgPath, e.cfg)
}

// LeaveProfile goes back to the setup made by hand.
func (e *Engine) LeaveProfile() error {
	e.mu.Lock()
	for k := range e.cfg.Fans {
		f := &e.cfg.Fans[k]
		if a, ok := e.cfg.Custom[f.ID]; ok {
			f.Mode, f.CurveID, f.ManualPWM = a.Mode, a.CurveID, a.ManualPWM
		}
	}
	detachProfileCurves(e.cfg)
	e.cfg.Preset, e.cfg.ActiveProfile, e.cfg.Custom = "custom", "", nil
	e.fanState = map[string]*fanRuntimeState{}
	defer e.mu.Unlock()
	return config.Save(e.cfgPath, e.cfg)
}

// DeleteProfile removes a saved profile. Its fans keep what they do now.
func (e *Engine) DeleteProfile(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := len(e.cfg.Profiles)
	e.cfg.Profiles = slices.DeleteFunc(e.cfg.Profiles, func(x config.CoolingProfile) bool { return x.ID == id })
	if len(e.cfg.Profiles) == n {
		return fmt.Errorf("%w: no such profile", config.ErrInvalid)
	}
	if e.cfg.ActiveProfile == id {
		e.cfg.ActiveProfile = ""
	}
	// Its own curves go with it, unless something still follows them.
	used := map[string]bool{}
	for _, f := range e.cfg.Fans {
		used[f.CurveID] = true
	}
	for _, a := range e.cfg.Custom {
		used[a.CurveID] = true
	}
	for _, p := range e.cfg.Profiles {
		for _, a := range p.Fans {
			used[a.CurveID] = true
		}
	}
	for _, g := range e.cfg.GPUControls {
		used[g.CurveID] = true
	}
	e.cfg.Curves = slices.DeleteFunc(e.cfg.Curves, func(c config.CurveConfig) bool { return strings.HasPrefix(c.ID, "cp-") && !used[c.ID] })
	return config.Save(e.cfgPath, e.cfg)
}

// followActiveProfile keeps the profile in use as the user edits its fans.
func followActiveProfile(c *config.Config) {
	if c.Preset != "custom" {
		return
	}
	for i := range c.Profiles {
		if c.Profiles[i].ID != c.ActiveProfile {
			continue
		}
		fans := map[string]config.FanAssignment{}
		for _, f := range c.Fans {
			fans[f.ID] = config.FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
		c.Profiles[i].Fans = fans
	}
}
