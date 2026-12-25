// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

type preset struct {
	cpu, vm, gpu, pump []config.CurvePoint
	responseS          float64
}

func pt(t float64, pwm int) config.CurvePoint { return config.CurvePoint{TempC: t, PWM: pwm} }

// Presets are the one-click behaviours offered in the UI.
var presets = map[string]preset{
	"quiet": {
		cpu:       []config.CurvePoint{pt(50, 20), pt(65, 30), pt(75, 55), pt(83, 100)},
		vm:        []config.CurvePoint{pt(50, 20), pt(65, 32), pt(75, 60), pt(84, 100)},
		gpu:       []config.CurvePoint{pt(50, 15), pt(68, 30), pt(78, 60), pt(87, 100)},
		pump:      []config.CurvePoint{pt(65, 35), pt(75, 55), pt(82, 100)},
		responseS: 15,
	},
	"balanced": {
		cpu:       []config.CurvePoint{pt(45, 25), pt(60, 35), pt(72, 60), pt(82, 100)},
		vm:        []config.CurvePoint{pt(45, 25), pt(60, 35), pt(72, 65), pt(82, 100)},
		gpu:       []config.CurvePoint{pt(45, 20), pt(65, 35), pt(75, 65), pt(85, 100)},
		pump:      []config.CurvePoint{pt(60, 35), pt(70, 50), pt(80, 100)},
		responseS: 8,
	},
	"performance": {
		cpu:       []config.CurvePoint{pt(40, 40), pt(55, 55), pt(68, 80), pt(75, 100)},
		vm:        []config.CurvePoint{pt(40, 40), pt(55, 55), pt(68, 85), pt(75, 100)},
		gpu:       []config.CurvePoint{pt(40, 35), pt(55, 55), pt(68, 85), pt(78, 100)},
		pump:      []config.CurvePoint{pt(50, 60), pt(65, 80), pt(72, 100)},
		responseS: 3,
	},
}

// ApplyPreset rewrites the automatic curves and points every enabled fan at them.
// Curves made by hand are kept, just no longer assigned.
func (e *Engine) ApplyPreset(name string) error {
	p, ok := presets[name]
	if !ok {
		return fmt.Errorf("%w: unknown preset %q", config.ErrInvalid, name)
	}
	e.mu.RLock()
	var ids []string
	for _, f := range e.cfg.Fans {
		if f.Enabled {
			ids = append(ids, f.ID)
		}
	}
	e.mu.RUnlock()
	if len(ids) == 0 {
		return fmt.Errorf("%w: no fans configured yet: run the detection first", config.ErrInvalid)
	}
	e.mu.Lock()
	for i := range e.cfg.Fans {
		if f := &e.cfg.Fans[i]; f.Enabled {
			f.CurveID, f.Mode = "", "curve"
		}
	}
	e.mu.Unlock()
	e.defaultCurves(ids) // creates what is missing and assigns by fan type

	e.mu.Lock()
	defer e.mu.Unlock()
	hasVM := hasCurveID(e.cfg.Curves, "auto-vm-host")
	for i := range e.cfg.Curves {
		c := &e.cfg.Curves[i]
		var points []config.CurvePoint
		switch {
		case c.ID == "auto-host-cpu":
			points = p.cpu
		case c.ID == "auto-vm-host":
			points = p.vm
		case c.ID == "auto-pump":
			points = p.pump
		case c.ID == "auto-gpu-nouveau" || c.ID == "auto-gpu-amdgpu":
			points = p.gpu
		default:
			continue
		}
		c.Points = append([]config.CurvePoint(nil), points...)
		c.ResponseS = p.responseS
	}
	// Profiles follow the fans.
	kept := e.cfg.Profiles[:0]
	for _, pr := range e.cfg.Profiles {
		if pr.ID != "host-auto" && pr.ID != "vm-auto" {
			kept = append(kept, pr)
		}
	}
	e.cfg.Profiles = kept
	e.defaultProfiles()
	if hasVM && e.cfg.Mode == config.ModeVMAssisted {
		for i := range e.cfg.Fans {
			if f := &e.cfg.Fans[i]; f.CurveID == "auto-host-cpu" && f.Kind != calib.KindPump {
				f.CurveID = "auto-vm-host"
			}
		}
		e.cfg.ActiveProfile = "vm-auto"
	} else {
		e.cfg.ActiveProfile = "host-auto"
	}
	e.cfg.Preset = name
	e.fanState = map[string]*fanRuntimeState{}
	return config.Save(e.cfgPath, e.cfg)
}
