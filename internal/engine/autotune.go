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

// AutoTune looks for the slowest speeds that still cool: under a steady load
// each group of fans is slowed step by step for as long as that costs under a
// degree. The result is a new profile; nothing in use is changed.

const (
	// Warming up lasts until the temperature stops moving, within these.
	tuneWarm    = 2 * time.Minute
	tuneWarmMax = 9 * time.Minute
	tuneSteady  = 0.3 // degrees between readings half a minute apart, twice running
	tuneHold    = 75 * time.Second
	tuneRead    = 30 * time.Second // averaged at the end of each step
	tuneStart   = 80
	// tuneGain is the degrees a step must buy to be worth its noise.
	tuneGain   = 1.0
	tuneTarget = 80.0 // temperature it tries not to pass
	// tuneMarginC below the emergency temperature a step counts as too hot.
	tuneMarginC = 3.0
)

var tuneSteps = []int{65, 50, 40, 30}

// TunedGroup is what AutoTune found for one group.
type TunedGroup struct {
	Name string `json:"name"`
	Pct  int    `json:"pct"`
	RPM  int    `json:"rpm"`
	Note string `json:"note,omitempty"`
}

// TunedStep is one slower speed tried: how hot it ran and what it cost.
type TunedStep struct {
	Group string  `json:"group"`
	Pct   int     `json:"pct"`
	TempC float64 `json:"temp_c"`
	CostC float64 `json:"cost_c"`
	Kept  bool    `json:"kept"`
}

// AutoTune is the progress and result of one run.
type AutoTune struct {
	Active  bool               `json:"active"`
	Done    bool               `json:"done"`
	Stage   string             `json:"stage"`
	Percent int                `json:"progress_pct"`
	Temps   map[string]float64 `json:"temps,omitempty"`
	Groups  []TunedGroup       `json:"groups,omitempty"`
	Steps   []TunedStep        `json:"steps,omitempty"`
	Draft   *ProfileDraft      `json:"draft,omitempty"`
	Error   string             `json:"error,omitempty"`

	powers map[string]int
	cancel context.CancelCauseFunc
}

// AutoTuneStatus returns a copy of the current or last run.
func (e *Engine) AutoTuneStatus() AutoTune {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.autotune == nil {
		return AutoTune{}
	}
	x := *e.autotune
	x.Groups, x.Steps = slices.Clone(x.Groups), slices.Clone(x.Steps)
	return x
}

// StopAutoTune ends a run and gives the fans back.
func (e *Engine) StopAutoTune() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelAutoTuneLocked(errors.New("stopped by user"))
}

func (e *Engine) cancelAutoTuneLocked(cause error) {
	if e.autotune != nil && e.autotune.Active {
		e.autotune.cancel(cause)
	}
}

// StartAutoTune starts from the groups of a profile: one of the user's (its
// id) or one made by the setup (its name). With load the processor is kept
// busy; without, the user runs what should be cooled.
func (e *Engine) StartAutoTune(base string, load bool) error {
	var draft ProfileDraft
	var err error
	if _, factory := presets[base]; factory || base == "" || base == "custom" {
		draft, err = e.DraftProfile("suggested")
	} else {
		draft, err = e.ProfileByID(base)
	}
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closed || e.cfg.Mode == config.ModeBIOS:
		return fmt.Errorf("%w: switch to Automatic first", config.ErrInvalid)
	case e.measuringLocked():
		return fmt.Errorf("%w: wait for the running test or setup to finish", config.ErrInvalid)
	case !slices.ContainsFunc(draft.Groups, func(g GroupDraft) bool { return !e.pumpGroupLocked(g) }):
		return fmt.Errorf("%w: there is no fan to tune", config.ErrInvalid)
	}
	powers := map[string]int{}
	for _, g := range draft.Groups {
		level := tuneStart
		if e.pumpGroupLocked(g) {
			level = g.ManualPWM
			if g.Mode != "manual" {
				level = 60
			}
		}
		for _, id := range g.Fans {
			powers[id] = level
		}
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.autotune = &AutoTune{Active: true, Stage: "Warming up", powers: powers, cancel: cancel}
	go e.runAutoTune(ctx, draft, load)
	return nil
}

func (e *Engine) pumpGroupLocked(g GroupDraft) bool {
	return slices.ContainsFunc(e.cfg.Fans, func(f config.FanConfig) bool { return f.Kind == calib.KindPump && slices.Contains(g.Fans, f.ID) })
}

func (e *Engine) runAutoTune(ctx context.Context, draft ProfileDraft, load bool) {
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

	// Case fans first: they matter least, so the coolers are tried with them low.
	var order []int
	var floor []int
	e.mu.RLock()
	critical := e.cfg.CriticalTempC
	for i, g := range draft.Groups {
		least := 0
		for _, f := range e.cfg.Fans {
			if slices.Contains(g.Fans, f.ID) {
				least = max(least, f.MinPWM, f.StopPWM+5)
			}
		}
		floor = append(floor, least)
		if !e.pumpGroupLocked(g) {
			order = append(order, i)
		}
	}
	cooler := func(g GroupDraft) bool {
		return slices.ContainsFunc(e.cfg.Fans, func(f config.FanConfig) bool {
			return (f.Kind == calib.KindCPU || f.Radiator) && slices.Contains(g.Fans, f.ID)
		})
	}
	slices.SortStableFunc(order, func(a, b int) int {
		x, y := cooler(draft.Groups[a]), cooler(draft.Groups[b])
		switch {
		case x == y:
			return 0
		case y:
			return -1
		}
		return 1
	})
	e.mu.RUnlock()

	total := tuneWarm + time.Duration(len(order)*len(tuneSteps))*tuneHold
	spent := time.Duration(0)
	var failed error
	// hold keeps the present powers for d and returns the settled temperatures.
	hold := func(stage string, d time.Duration) map[string]float64 {
		e.mu.Lock()
		e.autotune.Stage = stage
		e.mu.Unlock()
		sum, n := map[string]float64{}, map[string]int{}
		for t := time.Duration(0); t < d && ctx.Err() == nil && failed == nil; t += loadStep {
			wait(ctx, loadStep)
			spent += loadStep
			e.mu.Lock()
			now := e.temperaturesLocked()
			e.autotune.Temps, e.autotune.Percent = now, min(99, int(100*spent/total))
			if e.failSafe {
				failed = errors.New("stopped: the machine reached the emergency temperature")
			}
			e.mu.Unlock()
			if t >= d-tuneRead {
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
	record := func(step TunedStep) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.autotune.Steps = append(e.autotune.Steps, step)
	}
	set := func(i, level int) {
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, id := range draft.Groups[i].Fans {
			e.autotune.powers[id] = level
		}
	}
	hottest := func(t map[string]float64) float64 {
		out := 0.0
		for _, v := range t {
			out = max(out, v)
		}
		return out
	}
	tooHot := min(tuneTarget, critical-tuneMarginC)

	before := hold("Warming up", tuneWarm)
	// Measuring a rise against a machine still heating would blame the fans.
	for warmed, still := tuneWarm, 0; warmed < tuneWarmMax && still < 2 && ctx.Err() == nil && failed == nil; warmed += tuneRead {
		next := hold("Waiting for the temperature to settle", tuneRead)
		moved := 0.0
		for k, v := range next {
			moved = max(moved, math.Abs(v-before[k]))
		}
		before = next
		if moved < tuneSteady {
			still++
		} else {
			still = 0
		}
	}
	// However long the warm up took, the bar counts what is left.
	total = spent + time.Duration(len(order)*len(tuneSteps))*tuneHold
	warmed := spent
	found := map[int]int{}
	notes := map[int]string{}
	for _, i := range order {
		name := draft.Groups[i].Name
		level := tuneStart
		// Already hot: see whether full power buys anything.
		if hottest(before) > tooHot {
			set(i, 100)
			full := hold("Trying "+name+" at 100 %", tuneHold)
			if hottest(before)-hottest(full) >= tuneGain {
				level, before = 100, full
				notes[i] = fmt.Sprintf("full power: it stays above %.0f °C", tooHot)
			}
			set(i, level)
		}
		for _, step := range tuneSteps {
			if ctx.Err() != nil || failed != nil || notes[i] != "" {
				break
			}
			next := max(step, floor[i])
			if next >= level {
				break
			}
			set(i, next)
			after := hold(fmt.Sprintf("Trying %s at %d %%", name, next), tuneHold)
			// What going back to the old speed would buy.
			costOver := func(reference map[string]float64) float64 {
				worse := math.Inf(-1)
				for k, v := range after {
					worse = max(worse, v-reference[k])
				}
				return worse
			}
			result := TunedStep{Group: name, Pct: next, TempC: math.Round(hottest(after)*10) / 10}
			cost := costOver(before)
			if cost >= tuneGain || hottest(after) > tooHot {
				// Compare with the old speed once more: a machine still
				// warming must not be blamed on the fans.
				set(i, level)
				back := hold(fmt.Sprintf("Checking %s at %d %%", name, level), tuneHold)
				cost = costOver(back)
				if cost >= tuneGain || hottest(after) > max(tooHot, hottest(back)+tuneGain) {
					result.CostC = math.Round(cost*10) / 10
					record(result)
					before = back
					break
				}
				set(i, next)
			}
			result.CostC, result.Kept = math.Round(cost*10)/10, true
			record(result)
			level, before = next, after
		}
		found[i] = level
		spent = max(spent, warmed+time.Duration((slices.Index(order, i)+1)*len(tuneSteps))*tuneHold)
	}
	stopLoad()

	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.autotune
	x.Active, x.Done, x.Percent = false, true, 100
	for id := range x.powers {
		delete(e.fanState, id)
	}
	if err := context.Cause(ctx); err != nil {
		x.Error = err.Error()
		return
	}
	if failed != nil {
		x.Error = failed.Error()
		return
	}
	out := draft
	out.ID, out.Name = "", "AutoTune "+time.Now().Format("2 Jan 15:04")
	s := styles["balanced"]
	at := max(40, hottest(before))
	for i := range out.Groups {
		g := &out.Groups[i]
		pct, tuned := found[i]
		result := TunedGroup{Name: g.Name, Pct: pct, Note: notes[i]}
		if !tuned {
			result.Pct, result.Note = x.powers[g.Fans[0]], "pump, left steady"
			g.Mode, g.ManualPWM, g.AutoSensors, g.Curve = "manual", result.Pct, false, nil
		} else {
			low := max(25, floor[i])
			// The found speed holds the temperature of the load; above it the
			// fans go on to full power.
			points := rising(critical-2, pt(at-20, min(low, pct)), pt(at-8, (min(low, pct)+pct)/2), pt(at+1, pct), pt(max(at+12, critical-5), 100))
			g.Mode, g.ManualPWM, g.AutoSensors = "curve", 0, true
			g.Curve = &config.CurveConfig{CombineMode: "max", Sources: e.autoSensorsLocked(g.Fans), Points: points,
				ResponseS: s.response, HysteresisC: s.hysteresis, RampUpPctPerS: s.up, RampDnPctPerS: s.down}
		}
		if k := slices.IndexFunc(e.cfg.Fans, func(f config.FanConfig) bool { return slices.Contains(g.Fans, f.ID) }); k >= 0 {
			result.RPM = calib.Interpolate(e.cfg.Fans[k].RPMTable, result.Pct)
		}
		x.Groups = append(x.Groups, result)
	}
	for k, v := range before {
		before[k] = math.Round(v)
	}
	x.Temps, x.Draft, x.Stage = before, &out, "Done"
}
