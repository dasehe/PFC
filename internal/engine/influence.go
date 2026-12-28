// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

// Thermal Impact Analysis which temperature: under a steady load each fan in turn goes
// to full power while the rest hold a middle one. Comparing with the readings
// just before and after cancels the slow drift of a warming machine.

const (
	influenceWarm  = 3 * time.Minute
	influenceHigh  = 2 * time.Minute
	influenceBase  = 90 * time.Second
	influenceRead  = 40 * time.Second // averaged at the end of each stage
	influenceMid   = 50               // power of the fans not being tried
	influencePump  = 60
	influenceLeast = 1.0 // degrees: smaller differences are not told apart
)

// FanEffect is what one fan did at full power.
type FanEffect struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Change is the difference per temperature; negative means it cools.
	Change map[string]float64 `json:"change"`
	Helps  []string           `json:"helps,omitempty"`
}

// Influence is the progress and result of one test.
type Influence struct {
	Active  bool               `json:"active"`
	Done    bool               `json:"done"`
	Stage   string             `json:"stage"`
	Percent int                `json:"progress_pct"`
	Temps   map[string]float64 `json:"temps,omitempty"`
	// Noise is how much the temperatures moved on their own between stages.
	Noise   map[string]float64 `json:"noise,omitempty"`
	Effects []FanEffect        `json:"effects,omitempty"`
	Error   string             `json:"error,omitempty"`

	powers map[string]int
	cancel context.CancelCauseFunc
}

// InfluenceStatus returns a copy of the current or last test.
func (e *Engine) InfluenceStatus() Influence {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.influence == nil {
		return Influence{}
	}
	x := *e.influence
	x.Effects = slices.Clone(x.Effects)
	return x
}

// StopInfluence ends a running test.
func (e *Engine) StopInfluence() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelInfluenceLocked(errors.New("stopped by user"))
}

func (e *Engine) cancelInfluenceLocked(cause error) {
	if e.influence != nil && e.influence.Active {
		e.influence.cancel(cause)
	}
}

// StartInfluence tries every steered fan. With load, the processor is kept
// busy; without, the user runs a game or program meanwhile.
func (e *Engine) StartInfluence(load bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closed || e.cfg.Mode == config.ModeBIOS:
		return fmt.Errorf("%w: switch to Automatic first", config.ErrInvalid)
	case e.measuringLocked():
		return fmt.Errorf("%w: wait for the running test or setup to finish", config.ErrInvalid)
	}
	var fans []config.FanConfig
	for _, f := range e.cfg.Fans {
		// Hand set fans too: they return to their speed afterwards.
		if f.Enabled && f.Driver != "nouveau" && f.Driver != "amdgpu" {
			fans = append(fans, f)
		}
	}
	if len(fans) == 0 {
		return fmt.Errorf("%w: there is no fan to try", config.ErrInvalid)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.influence = &Influence{Active: true, Stage: "Warming up", powers: basePowers(fans), cancel: cancel}
	go e.runInfluence(ctx, fans, load)
	return nil
}

func basePowers(fans []config.FanConfig) map[string]int {
	m := map[string]int{}
	for _, f := range fans {
		m[f.ID] = influenceMid
		if f.Kind == calib.KindPump {
			m[f.ID] = influencePump
		}
	}
	return m
}

// temperaturesLocked is the processor and every graphics card right now.
func (e *Engine) temperaturesLocked() map[string]float64 {
	out := map[string]float64{}
	high := func(n string, v float64) {
		if v > out[n] {
			out[n] = v
		}
	}
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			if t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower" {
				high("CPU", t.TempC)
			}
		}
	}
	for name, vm := range e.vms {
		for _, g := range vm.GPUs {
			high("GPU "+name, g.TempEdgeC)
		}
	}
	return out
}

func (e *Engine) runInfluence(ctx context.Context, fans []config.FanConfig, load bool) {
	wait := e.calSleep
	if wait == nil {
		wait = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	loadCtx, stopLoad := context.WithCancel(ctx)
	defer stopLoad()
	if load {
		burn := e.burn
		if burn == nil {
			burn = burnCPU
		}
		burn(loadCtx)
	}
	total := influenceWarm + influenceBase + time.Duration(len(fans))*(influenceHigh+influenceBase)
	spent := time.Duration(0)
	var hot error
	// stage holds the powers for d and returns the average of the last readings.
	stage := func(name string, powers map[string]int, d time.Duration) map[string]float64 {
		e.mu.Lock()
		e.influence.Stage, e.influence.powers = name, powers
		e.mu.Unlock()
		sum, n := map[string]float64{}, map[string]int{}
		for t := time.Duration(0); t < d && ctx.Err() == nil && hot == nil; t += loadStep {
			wait(ctx, loadStep)
			spent += loadStep
			e.mu.Lock()
			now := e.temperaturesLocked()
			e.influence.Temps, e.influence.Percent = now, min(99, int(100*spent/total))
			if e.maxTemp >= e.cfg.CriticalTempC-loadMarginC {
				hot = errors.New("stopped: the machine came close to the emergency temperature")
			}
			e.mu.Unlock()
			if t >= d-influenceRead {
				for k, v := range now {
					sum[k], n[k] = sum[k]+v, n[k]+1
				}
			}
		}
		for k := range sum {
			sum[k] /= float64(n[k])
		}
		return sum
	}

	base := basePowers(fans)
	stage("Warming up", base, influenceWarm)
	before := stage("Reading with every fan at a middle power", base, influenceBase)
	noise := map[string]float64{}
	var effects []FanEffect
	for _, f := range fans {
		if ctx.Err() != nil || hot != nil {
			break
		}
		powers := basePowers(fans)
		powers[f.ID] = 100
		name := f.Name
		if name == "" {
			name = f.ID
		}
		high := stage("Trying "+name+" at full power", powers, influenceHigh)
		after := stage("Back to the middle power", base, influenceBase)
		effect := FanEffect{ID: f.ID, Name: name, Change: map[string]float64{}}
		for k, v := range high {
			effect.Change[k] = math.Round((v-(before[k]+after[k])/2)*10) / 10
			noise[k] = max(noise[k], math.Round(math.Abs(after[k]-before[k])*5)/10)
		}
		effects = append(effects, effect)
		before = after
	}
	stopLoad()

	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.influence
	x.Active, x.Done, x.Percent = false, true, 100
	for _, f := range fans {
		delete(e.fanState, f.ID)
	}
	if err := context.Cause(ctx); err != nil {
		x.Error = err.Error()
		return
	}
	if hot != nil {
		x.Error = hot.Error()
	}
	for i := range effects {
		for k, v := range effects[i].Change {
			if v <= -max(influenceLeast, noise[k]) {
				effects[i].Helps = append(effects[i].Helps, k)
			}
		}
		slices.Sort(effects[i].Helps)
	}
	x.Effects, x.Noise = effects, noise
	if x.Error == "" { // remembered for the profiles of games
		helps := map[string][]string{}
		for _, fx := range effects {
			helps[fx.ID] = append([]string{}, fx.Helps...)
		}
		e.cfg.Helps = helps
		_ = config.Save(e.cfgPath, e.cfg)
	}
}
