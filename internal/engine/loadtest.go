// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/dasehe/pfc/internal/config"
)

// A load test fits a curve to the machine: it reads the curve's temperature at
// rest, then with every processor core busy and the curve's fans at a medium
// and at full power, and proposes points from those three readings.

const (
	loadRest   = 45 * time.Second
	loadMedium = 3 * time.Minute
	loadFull   = 2 * time.Minute
	loadStep   = 3 * time.Second

	loadMediumPWM = 60
	// loadMarginC below the emergency temperature the load is eased.
	loadMarginC = 8.0
)

// LoadTest is the progress and outcome of one test.
type LoadTest struct {
	Active  bool    `json:"active"`
	Done    bool    `json:"done"`
	CurveID string  `json:"curve_id"`
	Phase   string  `json:"phase"`
	Percent int     `json:"progress_pct"`
	TempC   float64 `json:"temp_c"`
	// The three settled readings of the curve's temperature.
	RestC   float64             `json:"rest_c"`
	MediumC float64             `json:"medium_c"`
	FullC   float64             `json:"full_c"`
	Points  []config.CurvePoint `json:"points,omitempty"`
	Note    string              `json:"note,omitempty"`
	Error   string              `json:"error,omitempty"`

	fans   []string
	power  int // duty of those fans while the test runs
	cancel context.CancelCauseFunc
}

// LoadTestStatus returns a copy of the current or last test.
func (e *Engine) LoadTestStatus() LoadTest {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.loadTest == nil {
		return LoadTest{}
	}
	return *e.loadTest
}

// StopLoadTest ends a running test and gives the fans back to their curves.
func (e *Engine) StopLoadTest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelLoadTestLocked(errors.New("stopped by user"))
}

func (e *Engine) cancelLoadTestLocked(cause error) {
	if e.loadTest != nil && e.loadTest.Active {
		e.loadTest.cancel(cause)
	}
}

// StartLoadTest measures the temperature of curve (its sources and how they
// combine) while driving the fans listed.
func (e *Engine) StartLoadTest(curve config.CurveConfig, fans []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closed || e.cfg.Mode == config.ModeBIOS:
		return fmt.Errorf("%w: switch to Automatic first", config.ErrInvalid)
	case e.measuringLocked():
		return fmt.Errorf("%w: wait for the running test or setup to finish", config.ErrInvalid)
	case !slices.ContainsFunc(e.cfg.Fans, func(f config.FanConfig) bool { return f.Enabled && slices.Contains(fans, f.ID) }):
		return fmt.Errorf("%w: tick which fans follow this curve first", config.ErrInvalid)
	}
	now, ok := e.curveTempLocked(curve)
	if !ok {
		return fmt.Errorf("%w: the curve reads no temperature right now", config.ErrInvalid)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.loadTest = &LoadTest{Active: true, CurveID: curve.ID, Phase: "rest", TempC: now, power: 30, fans: slices.Clone(fans), cancel: cancel}
	go e.runLoadTest(ctx, curve)
	return nil
}

// loadPower is the duty a running test asks of a fan.
func (e *Engine) loadPower(id string) (int, bool) {
	t := e.loadTest
	if t == nil || !t.Active || !slices.Contains(t.fans, id) {
		return 0, false
	}
	return t.power, true
}

func (e *Engine) curveTempLocked(curve config.CurveConfig) (float64, bool) {
	host := map[string]float64{}
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			host[t.ID] = t.TempC
		}
	}
	return resolveCurveTemp(curve, host, e.vms)
}

// burnCPU keeps every core busy until ctx ends.
func burnCPU(ctx context.Context) {
	for range runtime.NumCPU() {
		go func() {
			// Hashing keeps a core about as hot as heavy real work does; a
			// plain arithmetic loop leaves most of it idle.
			buf := make([]byte, 16<<10)
			for ctx.Err() == nil {
				for range 2_000 {
					sum := sha256.Sum256(buf)
					copy(buf, sum[:])
				}
			}
		}()
	}
}

func (e *Engine) runLoadTest(ctx context.Context, curve config.CurveConfig) {
	wait := e.calSleep
	if wait == nil {
		wait = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	burn := e.burn
	if burn == nil {
		burn = burnCPU
	}
	loadCtx, stopLoad := context.WithCancel(ctx)
	defer stopLoad()

	total, spent := loadRest+loadMedium+loadFull, time.Duration(0)
	// phase holds the fans at power for d and returns the settled temperature:
	// the average of the last readings. It ends early near the critical one.
	phase := func(name string, power int, d time.Duration) (float64, bool) {
		e.mu.Lock()
		e.loadTest.Phase, e.loadTest.power = name, power
		e.mu.Unlock()
		var last []float64
		hot := false
		for t := time.Duration(0); t < d && !hot; t += loadStep {
			wait(ctx, loadStep)
			if ctx.Err() != nil {
				return 0, false
			}
			e.mu.Lock()
			v, ok := e.curveTempLocked(curve)
			hot = e.maxTemp >= e.cfg.CriticalTempC-loadMarginC
			if ok {
				last = append(last, v)
				if len(last) > 5 {
					last = last[1:]
				}
				e.loadTest.TempC = v
			}
			spent += loadStep
			e.loadTest.Percent = min(99, int(100*spent/total))
			e.mu.Unlock()
		}
		if len(last) == 0 {
			return 0, false
		}
		sum := 0.0
		for _, v := range last {
			sum += v
		}
		return math.Round(sum/float64(len(last))*10) / 10, hot
	}

	rest, _ := phase("rest", 30, loadRest)
	var medium, full float64
	note := ""
	if ctx.Err() == nil {
		burn(loadCtx)
		var hot bool
		medium, hot = phase("load", loadMediumPWM, loadMedium)
		if hot {
			note = "The machine came close to the emergency temperature: cooling was raised early. "
		}
		var stillHot bool
		if full, stillHot = phase("load, full speed", 100, loadFull); stillHot {
			note = "Even at full speed it came close to the emergency temperature: check the cooling. "
		}
	}
	stopLoad()

	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.loadTest
	t.Active, t.Done, t.Percent = false, true, 100
	for _, id := range t.fans {
		delete(e.fanState, id) // back to the curve without the old smoothing
	}
	if err := context.Cause(ctx); err != nil {
		t.Error = err.Error()
		return
	}
	if rest <= 0 || medium <= 0 || full <= 0 {
		t.Error = "the temperature could not be read during the test"
		return
	}
	t.RestC, t.MediumC, t.FullC = rest, medium, full
	t.Points = fitCurve(rest, medium, full, e.cfg.CriticalTempC)
	if medium-rest < 4 {
		note += "This temperature barely moves under processor load, so the fans will react little to it."
	}
	t.Note = note
}

// fitCurve places quiet power at rest, 60 % where the machine settles under
// load and full power a little above that, always below the emergency point.
func fitCurve(rest, medium, full, critical float64) []config.CurvePoint {
	top := critical - 3
	temps := []float64{rest + 2, rest + 0.4*(medium-rest), medium, medium + max(6, medium-full)}
	for i := range temps {
		temps[i] = math.Round(temps[i])
		if i > 0 {
			temps[i] = max(temps[i], temps[i-1]+2)
		}
	}
	for i := len(temps) - 1; i >= 0; i-- {
		temps[i] = min(temps[i], top-float64(2*(len(temps)-1-i)))
	}
	return []config.CurvePoint{pt(temps[0], 25), pt(temps[1], 35), pt(temps[2], 60), pt(temps[3], 100)}
}
