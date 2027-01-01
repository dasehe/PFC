// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

// A dust blow-out: fans can only turn one way, so loose dust is shaken off with
// bursts of full speed. The case fans go first; then those that push air out
// keep running, to carry it away, while the coolers have theirs.

const (
	cleanDraw  = 10 * time.Second // the extraction gets going before the coolers
	cleanHigh  = 8 * time.Second
	cleanLow   = 4 * time.Second
	cleanPulse = 3
	cleanFlush = 20 * time.Second
	cleanStep  = time.Second
	// cleanLowPWM is the bottom of a burst: slow, and still turning.
	cleanLowPWM = 30
	// cleanMarginC below the emergency temperature the blow-out gives up.
	cleanMarginC = 10.0
)

// Cleaning is the progress of one blow-out.
type Cleaning struct {
	Active  bool   `json:"active"`
	Done    bool   `json:"done"`
	Stage   string `json:"stage"`
	Percent int    `json:"progress_pct"`
	Error   string `json:"error,omitempty"`
	// Unknown: no case fan says which way it blows, so all of them help.
	Unknown bool `json:"unknown_directions,omitempty"`

	powers map[string]int
	cancel context.CancelCauseFunc
}

// CleaningStatus returns a copy of the current or last blow-out.
func (e *Engine) CleaningStatus() Cleaning {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.cleaning == nil {
		return Cleaning{}
	}
	return *e.cleaning
}

// StopCleaning ends a blow-out and gives the fans back.
func (e *Engine) StopCleaning() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelCleaningLocked(errors.New("stopped by user"))
}

func (e *Engine) cancelCleaningLocked(cause error) {
	if e.cleaning != nil && e.cleaning.Active {
		e.cleaning.cancel(cause)
	}
}

// cleanPlan sorts the fans by the part they play. Pumps take none: they move
// water. A case fan of unknown direction counts as one that pushes out.
type cleanPlan struct {
	out, in, coolers []config.FanConfig
	unknown          bool
}

func planCleaning(fans []config.FanConfig) cleanPlan {
	var p cleanPlan
	marked := false
	for _, f := range fans {
		if !f.Enabled || f.Kind == calib.KindPump || f.Driver == "nouveau" || f.Driver == "amdgpu" {
			continue
		}
		switch {
		case f.Kind == calib.KindCPU || f.Radiator:
			p.coolers = append(p.coolers, f)
		case f.Airflow == airflowIntake:
			p.in, marked = append(p.in, f), true
		default:
			p.out = append(p.out, f)
			marked = marked || f.Airflow == airflowExhaust
		}
	}
	p.unknown = !marked && len(p.out) > 0
	return p
}

// StartCleaning runs one blow-out.
func (e *Engine) StartCleaning() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closed || e.cfg.Mode == config.ModeBIOS:
		return fmt.Errorf("%w: switch to Automatic first", config.ErrInvalid)
	case e.measuringLocked():
		return fmt.Errorf("%w: wait for the running test or setup to finish", config.ErrInvalid)
	case e.maxTemp >= e.cfg.CriticalTempC-cleanMarginC:
		return fmt.Errorf("%w: the machine is too hot now; try when it is idle", config.ErrInvalid)
	}
	plan := planCleaning(e.cfg.Fans)
	if len(plan.out)+len(plan.in)+len(plan.coolers) == 0 {
		return fmt.Errorf("%w: there is no fan to blow with", config.ErrInvalid)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.cleaning = &Cleaning{Active: true, Stage: "Starting", Unknown: plan.unknown, powers: map[string]int{}, cancel: cancel}
	go e.runCleaning(ctx, plan)
	return nil
}

func (e *Engine) runCleaning(ctx context.Context, plan cleanPlan) {
	wait := e.calSleep
	if wait == nil {
		wait = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	caseFans := append(append([]config.FanConfig{}, plan.out...), plan.in...)
	total := time.Duration(0)
	for _, fans := range [][]config.FanConfig{caseFans, plan.coolers} {
		if len(fans) > 0 {
			total += cleanPulse * (cleanHigh + cleanLow)
		}
	}
	if len(caseFans) > 0 {
		total += cleanDraw + cleanFlush
	}
	spent := time.Duration(0)
	var hot error
	// hold sets the powers (fans left out follow their curves) for d.
	hold := func(name string, d time.Duration, powers map[string]int) {
		e.mu.Lock()
		e.cleaning.Stage, e.cleaning.powers = name, powers
		e.mu.Unlock()
		for t := time.Duration(0); t < d && ctx.Err() == nil && hot == nil; t += cleanStep {
			wait(ctx, cleanStep)
			spent += cleanStep
			e.mu.Lock()
			e.cleaning.Percent = min(99, int(100*spent/total))
			if e.maxTemp >= e.cfg.CriticalTempC-cleanMarginC {
				hot = errors.New("stopped: the machine got warm")
			}
			e.mu.Unlock()
		}
	}
	low := func(f config.FanConfig) int { return max(cleanLowPWM, f.MinPWM) }
	// extraction: what pushes air out runs flat out and what brings it in stays
	// low, so the case empties. Before the case fans have had their bursts
	// there is none.
	extraction := func() map[string]int {
		m := map[string]int{}
		for _, f := range plan.out {
			m[f.ID] = 100
		}
		for _, f := range plan.in {
			m[f.ID] = low(f)
		}
		return m
	}
	bursts := func(name string, fans []config.FanConfig, rest func() map[string]int) {
		for range cleanPulse {
			up, down := rest(), rest()
			for _, f := range fans {
				up[f.ID], down[f.ID] = 100, low(f)
			}
			hold(name, cleanHigh, up)
			hold(name, cleanLow, down)
		}
	}

	// First the case fans shake their own dust off, all together.
	if len(caseFans) > 0 {
		bursts("Blowing the case fans", caseFans, func() map[string]int { return map[string]int{} })
	}
	// Then they empty the case while the coolers have their turn.
	if len(caseFans) > 0 {
		hold("Starting the extraction", cleanDraw, extraction())
	}
	if len(plan.coolers) > 0 {
		bursts("Blowing the coolers", plan.coolers, extraction)
	}
	if len(caseFans) > 0 {
		hold("Flushing the case", cleanFlush, extraction())
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.cleaning
	x.Active, x.Done, x.Percent = false, true, 100
	x.powers = nil
	for _, f := range e.cfg.Fans {
		delete(e.fanState, f.ID)
	}
	if err := context.Cause(ctx); err != nil {
		x.Error = err.Error()
	} else if hot != nil {
		x.Error = hot.Error()
	} else {
		x.Stage = "Done"
	}
}
