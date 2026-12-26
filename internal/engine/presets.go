// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/dasehe/pfc/internal/config"
)

type preset struct {
	system, gpu, pump []config.CurvePoint
	responseS         float64
	// How fast fans follow: percent per second up and down, and how much the
	// temperature must fall before they slow.
	up, down, hysteresis float64
	// margin is how far above the resting temperature fans begin to speed up.
	margin float64
}

func pt(t float64, pwm int) config.CurvePoint { return config.CurvePoint{TempC: t, PWM: pwm} }

// Presets are the one-click behaviours offered in the UI.
var presets = map[string]preset{
	"quiet": {
		system:    []config.CurvePoint{pt(50, 20), pt(65, 30), pt(75, 55), pt(83, 100)},
		gpu:       []config.CurvePoint{pt(50, 15), pt(68, 30), pt(78, 60), pt(87, 100)},
		pump:      []config.CurvePoint{pt(65, 35), pt(75, 55), pt(82, 100)},
		responseS: 15,
		up:        5, down: 2, hysteresis: 4, margin: 10,
	},
	"balanced": {
		system:    []config.CurvePoint{pt(45, 25), pt(60, 35), pt(72, 60), pt(82, 100)},
		gpu:       []config.CurvePoint{pt(45, 20), pt(65, 35), pt(75, 65), pt(85, 100)},
		pump:      []config.CurvePoint{pt(60, 35), pt(70, 50), pt(80, 100)},
		responseS: 8,
		up:        10, down: 3, hysteresis: 3, margin: 7,
	},
	"performance": {
		system:    []config.CurvePoint{pt(40, 40), pt(55, 55), pt(68, 80), pt(75, 100)},
		gpu:       []config.CurvePoint{pt(40, 35), pt(55, 55), pt(68, 85), pt(78, 100)},
		pump:      []config.CurvePoint{pt(50, 60), pt(65, 80), pt(72, 100)},
		responseS: 3,
		up:        25, down: 3, hysteresis: 2, margin: 3,
	},
}

// behaviour summarizes what decides how fans react, to notice hand edits.
func behaviour(c *config.Config) string {
	type fan struct {
		ID, Mode, Curve string
		Manual          int
	}
	var fans []fan
	for _, f := range c.Fans {
		mode := f.Mode
		if mode == "" {
			mode = "curve"
		}
		fans = append(fans, fan{f.ID, mode, f.CurveID, f.ManualPWM})
	}
	data, _ := json.Marshal(struct {
		F []fan
		C []config.CurveConfig
	}{fans, c.Curves})
	return string(data)
}

// ApplyPreset switches behaviour. A preset rewrites the automatic curves and
// points every enabled fan at them; "custom" goes back to the hand made setup.
func (e *Engine) ApplyPreset(name string) error {
	if name == "custom" {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i := range e.cfg.Fans {
			f := &e.cfg.Fans[i]
			if a, ok := e.cfg.Custom[f.ID]; ok {
				f.Mode, f.CurveID, f.ManualPWM = a.Mode, a.CurveID, a.ManualPWM
			}
		}
		e.cfg.Preset, e.cfg.Custom = "custom", nil
		e.fanState = map[string]*fanRuntimeState{}
		return config.Save(e.cfgPath, e.cfg)
	}
	p, ok := presets[name]
	if !ok {
		return fmt.Errorf("%w: unknown behaviour %q", config.ErrInvalid, name)
	}
	e.mu.Lock()
	var ids []string
	for _, f := range e.cfg.Fans {
		if f.Enabled {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) == 0 {
		e.mu.Unlock()
		return fmt.Errorf("%w: no fans configured yet: run the detection first", config.ErrInvalid)
	}
	if e.cfg.Preset == "custom" {
		e.cfg.Custom = map[string]config.FanAssignment{}
		for _, f := range e.cfg.Fans {
			e.cfg.Custom[f.ID] = config.FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
	}
	for i := range e.cfg.Fans {
		if f := &e.cfg.Fans[i]; f.Enabled {
			f.CurveID, f.Mode = "", "curve"
		}
	}
	e.mu.Unlock()
	e.defaultCurves(ids) // creates what is missing and assigns by fan type

	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.Curves {
		c := &e.cfg.Curves[i]
		var points []config.CurvePoint
		switch c.ID {
		case config.SystemCurveID:
			points = p.system
		case "auto-pump":
			points = p.pump
		case "auto-gpu-nouveau", "auto-gpu-amdgpu":
			points = p.gpu
		default:
			continue
		}
		c.Points = append([]config.CurvePoint(nil), points...)
		if knee, ok := e.cfg.Knees[name]; ok && c.ID == config.SystemCurveID {
			c.Points[0].TempC = knee
		}
		c.ResponseS, c.HysteresisC, c.RampUpPctPerS, c.RampDnPctPerS = p.responseS, p.hysteresis, p.up, p.down
	}
	e.cfg.Preset = name
	e.fanState = map[string]*fanRuntimeState{}
	return config.Save(e.cfgPath, e.cfg)
}

// kneeFor places the first point of a behaviour's system curve just above the
// temperature the machine rests at, within a safe distance of the standard one.
func kneeFor(p preset, resting float64) float64 {
	base := p.system[0].TempC
	return math.Round(min(max(resting+p.margin, base-5), base+8))
}
