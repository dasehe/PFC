// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

func runWizard(t *testing.T, eng *Engine, o AutoSetupOptions) *AutoSetupState {
	t.Helper()
	if err := eng.StartAutoSetup(o); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if st := eng.AutoSetupStatus(); st.Done {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the wizard did not finish")
	return nil
}

func TestAllInOneMeasuresAgainAndAppliesTheBehaviour(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MinPWM: 20, MaxPWM: 100, RPMTable: []calib.Point{{PWM: 100, RPM: 1}}}, 40, "host")
	eng.calSleep = func(context.Context, time.Duration) {}
	eng.cfg.Preset = "custom" // a setup made by hand

	if err := eng.StartAutoSetup(AutoSetupOptions{Preset: "loud"}); err == nil {
		t.Fatal("unknown behaviour accepted")
	}
	// Without recalibrate a measured fan is left alone.
	if st := runWizard(t, eng, AutoSetupOptions{Calibrate: true}); len(st.Results) != 0 {
		t.Fatalf("measured again: %+v", st.Results)
	}
	st := runWizard(t, eng, AutoSetupOptions{Calibrate: true, Recalibrate: true, Preset: "quiet"})
	if len(st.Results) != 1 || st.Results[0].ID != "f" || st.Results[0].Detail == "" {
		t.Fatalf("report: %+v", st.Results)
	}
	cfg := eng.Config()
	if cfg.Preset != "quiet" || cfg.Fans[0].CurveID != config.SystemCurveID {
		t.Fatalf("preset %q curve %q", cfg.Preset, cfg.Fans[0].CurveID)
	}
	if err := eng.ApplyPreset("custom"); err != nil {
		t.Fatal(err)
	}
	if got := eng.Config().Fans[0].CurveID; got != "c" {
		t.Fatalf("custom setup lost: %q", got)
	}
}

func TestStoppingTheWizardKeepsTheSetup(t *testing.T) {
	for _, bios := range []bool{false, true} {
		r := newRig(t)
		eng := r.engine(config.FanConfig{MinPWM: 20, MaxPWM: 100}, 40, "host")
		entered := make(chan struct{}, 1)
		eng.calSleep = func(ctx context.Context, _ time.Duration) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-ctx.Done()
		}
		before := eng.Config().Preset
		if err := eng.StartAutoSetup(AutoSetupOptions{Calibrate: true, Recalibrate: true, Preset: "quiet"}); err != nil {
			t.Fatal(err)
		}
		<-entered
		if bios {
			if err := eng.SetMode(config.ModeBIOS); err != nil {
				t.Fatal(err)
			}
		} else {
			eng.StopAutoSetup()
		}
		for range 500 {
			if eng.AutoSetupStatus().Done {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		st, cfg := eng.AutoSetupStatus(), eng.Config()
		if !st.Done || !st.Stopped || cfg.Preset != before || cfg.Fans[0].CurveID != "c" || len(cfg.Fans[0].RPMTable) != 0 {
			t.Fatalf("bios=%v: %+v preset %q", bios, st, cfg.Preset)
		}
		if bios && (cfg.Mode != config.ModeBIOS || r.read("pwm1_enable") != "5") {
			t.Fatalf("BIOS choice overridden: %s %s", cfg.Mode, r.read("pwm1_enable"))
		}
	}
}
