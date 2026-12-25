// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// StartCalibrate runs an asynchronous Start/Stop PWM calibration for a fan.
func (e *Engine) StartCalibrate(fanID string) error {
	e.mu.Lock()
	var target *config.FanConfig
	for i := range e.cfg.Fans {
		if e.cfg.Fans[i].ID == fanID {
			f := e.cfg.Fans[i]
			target = &f
			break
		}
	}
	if target == nil {
		e.mu.Unlock()
		return fmt.Errorf("fan %q not found", fanID)
	}
	if e.calibrate != nil && e.calibrate.Active {
		e.mu.Unlock()
		return fmt.Errorf("calibration already running")
	}
	if e.closed || e.failSafe || e.maxTemp >= e.cfg.CriticalTempC-calibrateMarginC {
		e.mu.Unlock()
		return fmt.Errorf("temperature too high to calibrate (%.0f C)", e.maxTemp)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e.calCancel = cancel
	e.identify = nil
	e.calibrate = &CalibrateState{Active: true, FanID: fanID, Phase: "spin-up", CurrentPWM: 60}
	e.mu.Unlock()

	// pause returns early when the run is cancelled.
	pause := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}

	go func(fan config.FanConfig) {
		readRPMOnce := func() int {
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
		// Multi-sample median eliminates single-reading tach glitches (e.g. nct6798 stall spikes).
		readStableRPM := func() int {
			a := readRPMOnce()
			pause(450 * time.Millisecond)
			b := readRPMOnce()
			pause(450 * time.Millisecond)
			c := readRPMOnce()
			return median3(a, b, c)
		}
		setCal := func(phase string, pwm int, wait time.Duration) int {
			e.mu.Lock()
			if ctx.Err() != nil { // checked under the lock: no write after a cancel
				e.mu.Unlock()
				return 0
			}
			_ = e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, pwm)
			if e.calibrate != nil {
				e.calibrate.Phase = phase
				e.calibrate.CurrentPWM = pwm
			}
			e.mu.Unlock()
			pause(wait)
			rpm := readStableRPM()
			e.mu.Lock()
			if e.calibrate != nil {
				e.calibrate.CurrentRPM = rpm
			}
			e.mu.Unlock()
			return rpm
		}
		waitStopped := func(phase string) {
			zeros := 0
			for w := 0; w < 8 && ctx.Err() == nil; w++ {
				if setCal(phase, 0, 2*time.Second) == 0 {
					zeros++
					if zeros >= 2 {
						return
					}
				} else {
					zeros = 0
				}
			}
		}

		// 1. Spin up to 60% to stabilize fan
		if setCal("spin-up", 60, 4*time.Second) == 0 && setCal("spin-up", 100, 4*time.Second) == 0 {
			e.mu.Lock()
			if ctx.Err() == nil {
				cancel(errors.New("no tachometer signal: fan not connected or header without RPM"))
			}
			e.mu.Unlock()
		}

		// 2. Coarse sweep down (50% -> 0% in 5% steps, 4.5s settle)
		coarseStall := 0
		for p := 50; p >= 0; p -= 5 {
			if setCal("finding-stop-coarse", p, 4500*time.Millisecond) == 0 {
				coarseStall = p
				break
			}
		}

		// 3. Fine 1% sweep down around coarseStall
		stopPWM := coarseStall + 5
		if stopPWM > 100 {
			stopPWM = 100
		}
		setCal("re-spin", 60, 4*time.Second)
		hi := coarseStall + 7
		if hi > 60 {
			hi = 60
		}
		lo := coarseStall - 2
		if lo < 0 {
			lo = 0
		}
		for p := hi; p >= lo; p-- {
			if setCal("finding-stop-fine", p, 5*time.Second) == 0 {
				stopPWM = p + 1
				break
			}
		}

		// 4. Verify stopPWM with sustained hold (bump +1% if it stalls, up to +5%)
		minRPM := 0
		for attempt := 0; attempt <= 5 && stopPWM <= 100; attempt++ {
			r1 := setCal("verify-stop", stopPWM, 4*time.Second)
			r2 := setCal("verify-stop", stopPWM, 4*time.Second)
			if r1 > 0 && r2 > 0 {
				minRPM = r2
				break
			}
			stopPWM++
		}

		// 5. Full stop -> coarse sweep up (5% steps) to find coarseStart
		waitStopped("stopping")
		neverStops := readStableRPM() > 0 // e.g. nouveau GPUs with a hardware min RPM floor
		effMinPWM := 0
		coarseStart := 100
		startRPM := 0
		startPWM := stopPWM
		if neverStops {
			// Fan never reaches 0 RPM; use verified minimum floor PWM as EffMinPWM.
			effMinPWM = stopPWM
			startPWM = stopPWM
			startRPM = minRPM
		} else {
			for p := 10; p <= 100; p += 5 {
				if setCal("finding-start-coarse", p, 4500*time.Millisecond) > 0 {
					coarseStart = p
					break
				}
			}

			// 6. Full stop -> fine 1% sweep up around coarseStart
			waitStopped("stopping-fine")
			sLo := coarseStart - 6
			if sLo < 1 {
				sLo = 1
			}
			sHi := coarseStart + 1
			if sHi > 100 {
				sHi = 100
			}
			startPWM = coarseStart
			for p := sLo; p <= sHi; p++ {
				if setCal("finding-start-fine", p, 5*time.Second) > 0 {
					startPWM = p
					break
				}
			}

			// 7. Verify cold-start reliability at startPWM (bump +1% if it fails, up to +5%)
			for attempt := 0; attempt <= 5 && startPWM <= 100; attempt++ {
				waitStopped("verify-start-stop")
				r1 := setCal("verify-start", startPWM, 5*time.Second)
				r2 := setCal("verify-start", startPWM, 2*time.Second)
				if r1 > 0 && r2 > 0 {
					startRPM = r2
					break
				}
				startPWM++
			}
		}

		// Ensure StartPWM >= StopPWM (physical sanity guard)
		if startPWM < stopPWM {
			startPWM = stopPWM
		}

		// 8. Coarse sweep 20% -> 100% in 10% steps to find true MaxRPM and coarse EffMaxPWM plateau
		samples := make([]pwmSample, 0, 9)
		for p := 20; p <= 100; p += 10 {
			samples = append(samples, pwmSample{pwm: p, rpm: setCal("measuring-max-coarse", p, 3500*time.Millisecond)})
		}
		coarseEffMax, maxRPM := detectEffMax(samples)

		// 9. Fine 1% sweep around coarseEffMax to pinpoint exact EffMaxPWM plateau
		fineLo := coarseEffMax - 12
		if fineLo < stopPWM {
			fineLo = stopPWM
		}
		if fineLo < 5 {
			fineLo = 5
		}
		fineHi := coarseEffMax + 4
		if fineHi > 100 {
			fineHi = 100
		}
		fineSamples := make([]pwmSample, 0, fineHi-fineLo+1)
		for p := fineLo; p <= fineHi; p++ {
			fineSamples = append(fineSamples, pwmSample{pwm: p, rpm: setCal("measuring-max-fine", p, 3500*time.Millisecond)})
		}
		effMaxPWM, fineMaxRPM := detectEffMax(fineSamples)
		if fineMaxRPM > maxRPM {
			maxRPM = fineMaxRPM
		}

		// 10. On fans that never stop (e.g. nouveau GPUs), do a fine 1% sweep upward from 0%
		// to find the exact EffMinPWM where RPM actually starts climbing above the hardware floor.
		if neverStops {
			floorRPM := setCal("measuring-min-fine", 0, 4*time.Second)
			if floorRPM > 0 {
				minRPM = floorRPM
			}
			effMinPWM = 0
			for p := 1; p <= effMaxPWM && p <= 50; p++ {
				rpm := setCal("measuring-min-fine", p, 3500*time.Millisecond)
				if rpm > floorRPM+60 {
					effMinPWM = p - 1
					if effMinPWM < 0 {
						effMinPWM = 0
					}
					break
				}
			}
			stopPWM = effMinPWM
			startPWM = effMinPWM
			startRPM = minRPM
		}

		e.mu.Lock()
		defer e.mu.Unlock()
		defer cancel(nil)
		delete(e.fanState, fan.ID)
		if !drives(e.cfg.Fans, fan) {
			_ = e.hw.RestoreBIOS(fan.Driver, fan.DevicePath, fan.PWMChannel)
		}
		if ctx.Err() != nil { // aborted: keep the previous calibration
			if e.calibrate != nil {
				e.calibrate.Phase = "aborted"
				e.calibrate.Error = context.Cause(ctx).Error()
				e.calibrate.Active = false
				e.calibrate.Done = true
			}
			return
		}
		for i := range e.cfg.Fans {
			if e.cfg.Fans[i].ID == fan.ID {
				e.cfg.Fans[i].StopPWM = stopPWM
				e.cfg.Fans[i].StartPWM = startPWM
				e.cfg.Fans[i].EffMinPWM = effMinPWM
				e.cfg.Fans[i].EffMaxPWM = effMaxPWM
				e.cfg.Fans[i].MinRPM = minRPM
				e.cfg.Fans[i].MaxRPM = maxRPM
				break
			}
		}
		_ = config.Save(e.cfgPath, e.cfg)
		if e.calibrate != nil {
			e.calibrate.StopPWM = stopPWM
			e.calibrate.StartPWM = startPWM
			e.calibrate.MinRPM = minRPM
			e.calibrate.StartRPM = startRPM
			e.calibrate.MaxRPM = maxRPM
			e.calibrate.EffMinPWM = effMinPWM
			e.calibrate.EffMaxPWM = effMaxPWM
			e.calibrate.Phase = "done"
			e.calibrate.Active = false
			e.calibrate.Done = true
		}
	}(*target)

	return nil
}
