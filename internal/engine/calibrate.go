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

// StopCalibrate aborts a running calibration, keeping the previous results.
func (e *Engine) StopCalibrate() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelCalibrateLocked(errors.New("stopped by user"))
}

func (e *Engine) cancelCalibrateLocked(cause error) {
	if e.calibrate != nil && e.calibrate.Active && e.calCancel != nil {
		e.calCancel(cause)
	}
}

// StartCalibrate measures one fan or pump in the background.
func (e *Engine) StartCalibrate(fanID string) error { return e.startCalibrate(fanID, false) }

// startCalibrate with gentle never takes the fan below the floor of a pump.
func (e *Engine) startCalibrate(fanID string, gentle bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var fan *config.FanConfig
	for i := range e.cfg.Fans {
		if e.cfg.Fans[i].ID == fanID {
			f := e.cfg.Fans[i]
			fan = &f
			break
		}
	}
	switch {
	case fan == nil:
		return fmt.Errorf("fan %q not found", fanID)
	case e.calibrate != nil && e.calibrate.Active:
		return fmt.Errorf("calibration already running")
	case e.loadTest != nil && e.loadTest.Active, e.influence != nil && e.influence.Active:
		return fmt.Errorf("a load test is running")
	case e.cfg.Mode == config.ModeBIOS:
		return fmt.Errorf("the motherboard controls the fans in BIOS mode: switch to Automatic first")
	case e.closed || e.failSafe || e.maxTemp >= e.cfg.CriticalTempC-calibrateMarginC:
		return fmt.Errorf("temperature too high to calibrate (%.0f C)", e.maxTemp)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.calCancel = cancel
	e.identify = nil
	e.calibrate = &CalibrateState{Active: true, FanID: fanID, Kind: fan.Kind, Phase: "max", CurrentPWM: 100}
	go e.runCalibrate(ctx, cancel, *fan, gentle)
	return nil
}

func (e *Engine) runCalibrate(ctx context.Context, cancel context.CancelCauseFunc, fan config.FanConfig, gentle bool) {
	defer cancel(nil)
	rpm := func() int {
		snap, err := e.hw.Discover()
		if err != nil {
			return 0
		}
		for _, f := range snap.Fans {
			if f.Driver == fan.Driver && f.DevicePath == fan.DevicePath && f.PWMChannel == fan.PWMChannel {
				return f.RPM
			}
		}
		return 0
	}
	sleep := e.calSleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	careful := gentle && !calib.NeverStops(fan.Kind)
	kind := fan.Kind
	if careful {
		kind = calib.KindPump
	}
	res, err := calib.Run(ctx, calib.Fan{
		Read:  rpm,
		Sleep: sleep,
		Set: func(duty int) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			if ctx.Err() != nil { // checked under the lock: no write after a cancel
				return context.Cause(ctx)
			}
			e.calibrate.CurrentPWM = duty
			return e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, duty)
		},
		Progress: func(phase string, pct, duty, speed int) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.calibrate.Phase, e.calibrate.Progress, e.calibrate.CurrentPWM, e.calibrate.CurrentRPM = phase, pct, duty, speed
		},
	}, kind)

	e.mu.Lock()
	defer e.mu.Unlock()
	cal := e.calibrate
	cal.Active, cal.Done = false, true
	delete(e.fanState, fan.ID)
	delete(e.floors, fan.ID)
	if !drives(e.cfg.Fans, fan) || e.cfg.Mode == config.ModeBIOS {
		_ = e.hw.RestoreBIOS(fan.Driver, fan.DevicePath, fan.PWMChannel)
	}
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	if err != nil { // keep the previous calibration
		cal.Phase, cal.Error = "aborted", err.Error()
		if !e.closed && drives(e.cfg.Fans, fan) && e.cfg.Mode != config.ModeBIOS {
			_ = e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, 100) // until the next tick
		}
		return
	}
	summary := res.Summary()
	if careful {
		res.Kind = calib.KindFan
		summary = fmt.Sprintf("%d-%d RPM, measured down to %d%% without stopping it: run All-in-one for the rest", res.MinRPM, res.MaxRPM, calib.PumpFloor)
	}
	effMin, effMax := res.EffMin, res.EffMax
	if effMin < 5 {
		effMin = 0
	}
	if effMax > 92 { // too close to the top to be worth rescaling
		effMax = 100
	}
	for i := range e.cfg.Fans {
		f := &e.cfg.Fans[i]
		if f.ID != fan.ID {
			continue
		}
		f.StopPWM, f.StartPWM, f.MinRPM, f.MaxRPM = res.StopPWM, res.StartPWM, res.MinRPM, res.MaxRPM
		f.EffMinPWM, f.EffMaxPWM, f.LearnedFloor = effMin, effMax, 0
		f.RPMTable, f.Calibration = res.Table, summary
		if calib.NeverStops(res.Kind) {
			f.EffMinPWM, f.EffMaxPWM = 0, 100
			if f.MinPWM < calib.PumpFloor {
				f.MinPWM = calib.PumpDefaultMin
			}
			f.MinPWM = max(f.MinPWM, res.SafeMinimum())
		}
	}
	_ = config.Save(e.cfgPath, e.cfg)
	cal.Phase, cal.Progress = "done", 100
	cal.StopPWM, cal.StartPWM, cal.MinRPM, cal.StartRPM, cal.MaxRPM = res.StopPWM, res.StartPWM, res.MinRPM, res.StartRPM, res.MaxRPM
	cal.EffMinPWM, cal.EffMaxPWM = effMin, effMax
	cal.Summary, cal.ErrorPct, cal.NoisyTach, cal.Table = res.Summary(), res.ErrorPct, res.NoisyTach, res.Table
}
