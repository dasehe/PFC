// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"slices"
	"strings"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
)

// Every behaviour has its own curves, named after it, made by the setup:
// one for the fans, one for pumps and one per host GPU driver. Custom has the
// user's curves and never uses those.

var behaviourTitle = map[string]string{"quiet": "Quiet", "balanced": "Balanced", "performance": "Performance"}

func gpuDriver(driver string) bool { return driver == "nouveau" || driver == "amdgpu" }

// curveKind says which of a behaviour's curves a fan follows.
func curveKind(f config.FanConfig) string {
	switch {
	case f.Kind == calib.KindPump:
		return "pump"
	case gpuDriver(f.Driver):
		return "gpu-" + f.Driver
	}
	return "system"
}

func kindTitle(kind string) string {
	if driver, ok := strings.CutPrefix(kind, "gpu-"); ok {
		return driver + " GPU"
	}
	if kind == "pump" {
		return "Pump"
	}
	return "CPU + GPUs"
}

// legacyCurve is one made before behaviours had their own, or the factory one.
func legacyCurve(id string) bool { return strings.HasPrefix(id, "auto-") || id == "default-quiet" }

// buildProfileCurves makes the curves of the behaviours that are missing. Those
// there stay as they are, unless remake: the setup repeated. Sources chosen are
// kept. Callers hold e.mu.
func (e *Engine) buildProfileCurves(snap *hwmon.Snapshot, remake bool) {
	cpu := ""
	for _, t := range snap.Temps {
		if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && (cpu == "" || t.Channel == 1) {
			cpu = t.ID
			if t.Channel == 1 {
				break
			}
		}
	}
	if cpu == "" && len(snap.Temps) > 0 {
		cpu = snap.Temps[0].ID
	}
	var host []config.SensorRef
	if cpu != "" {
		host = []config.SensorRef{{Source: "host", SensorID: cpu}}
	}
	sources := map[string][]config.SensorRef{
		"system": append(slices.Clone(host), config.SensorRef{Source: config.SourceGuestGPUs}),
		"pump":   host,
	}
	for _, f := range e.cfg.Fans {
		if kind := curveKind(f); strings.HasPrefix(kind, "gpu-") {
			for _, t := range snap.Temps {
				if t.DevicePath == f.DevicePath {
					sources[kind] = []config.SensorRef{{Source: "host", SensorID: t.ID}}
					break
				}
			}
		}
	}
	// What was chosen for the single curve of older versions carries over.
	for _, c := range e.cfg.Curves {
		if kind, ok := strings.CutPrefix(c.ID, "auto-"); ok && len(c.Sources) > 0 {
			sources[kind] = c.Sources
		}
	}
	for _, name := range []string{"quiet", "balanced", "performance"} {
		p := presets[name]
		for _, kind := range []string{"system", "pump", "gpu-nouveau", "gpu-amdgpu"} {
			id := name + "-" + kind
			i := slices.IndexFunc(e.cfg.Curves, func(c config.CurveConfig) bool { return c.ID == id })
			if i < 0 {
				if len(sources[kind]) == 0 {
					continue
				}
				e.cfg.Curves = append(e.cfg.Curves, config.CurveConfig{ID: id, CombineMode: "max", Sources: slices.Clone(sources[kind])})
				i = len(e.cfg.Curves) - 1
			} else if !remake {
				continue
			}
			c := &e.cfg.Curves[i]
			points := p.system
			switch {
			case kind == "pump":
				points = p.pump
			case kind != "system":
				points = p.gpu
			}
			c.Name, c.Profile = behaviourTitle[name]+" · "+kindTitle(kind), name
			c.Points = slices.Clone(points)
			if knee, ok := e.cfg.Knees[name]; ok && kind == "system" {
				c.Points[0].TempC = knee
			}
			c.ResponseS, c.HysteresisC, c.RampUpPctPerS, c.RampDnPctPerS = p.responseS, p.hysteresis, p.up, p.down
		}
	}
}

// followBehaviour puts a fan on the curve a behaviour made for it.
func followBehaviour(c *config.Config, f *config.FanConfig, name string) {
	for _, id := range []string{name + "-" + curveKind(*f), name + "-system"} {
		if hasCurveID(c.Curves, id) {
			f.CurveID = id
			return
		}
	}
}

// detachProfileCurves leaves Custom with curves of its own: a fan still on one
// made for a behaviour gets a copy of it, to be changed freely.
func detachProfileCurves(c *config.Config) {
	own := func(id string) string {
		i := slices.IndexFunc(c.Curves, func(x config.CurveConfig) bool { return x.ID == id })
		if i < 0 || c.Curves[i].Profile == "" {
			return id
		}
		kind := strings.TrimPrefix(id, c.Curves[i].Profile+"-")
		mine := "mine-" + kind
		if !hasCurveID(c.Curves, mine) {
			cp := c.Curves[i]
			cp.ID, cp.Name, cp.Profile = mine, "Mine · "+kindTitle(kind), ""
			cp.Sources, cp.Points = slices.Clone(cp.Sources), slices.Clone(cp.Points)
			c.Curves = append(c.Curves, cp)
		}
		return mine
	}
	for i := range c.Fans {
		c.Fans[i].CurveID = own(c.Fans[i].CurveID)
	}
	for i := range c.GPUControls {
		c.GPUControls[i].CurveID = own(c.GPUControls[i].CurveID)
	}
}

// dropLegacyCurves removes old automatic curves nothing follows any more.
func dropLegacyCurves(c *config.Config) {
	used := map[string]bool{}
	for _, f := range c.Fans {
		used[f.CurveID] = true
	}
	for _, a := range c.Custom {
		used[a.CurveID] = true
	}
	for _, g := range c.GPUControls {
		used[g.CurveID] = true
	}
	c.Curves = slices.DeleteFunc(c.Curves, func(x config.CurveConfig) bool { return legacyCurve(x.ID) && !used[x.ID] })
}
