// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
)

func runWizard(t *testing.T, eng *Engine, o AutoSetupOptions) *AutoSetupState {
	t.Helper()
	if err := eng.StartAutoSetup(o); err != nil {
		t.Fatal(err)
	}
	for range 3000 /* slow shared runners */ {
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
	if cfg.Preset != "quiet" || cfg.Fans[0].CurveID != "quiet-system" {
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
		for range 3000 /* slow shared runners */ {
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

func TestFirstSetupAndTuningToTheMachine(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	r.write("temp1_input", "44000")
	cfg := config.DefaultConfig()
	cfg.Mode, cfg.FirstSetup, cfg.Fans, cfg.Curves = config.ModeBIOS, true, nil, nil
	eng := New(cfg, filepath.Join(r.base, "config.json"), hwmon.NewManager(r.base))
	eng.calSleep = func(context.Context, time.Duration) {}
	if eng.SetupDone() {
		t.Fatal("a new installation is not set up")
	}
	if err := eng.StartAutoSetup(AutoSetupOptions{Calibrate: true, Recalibrate: true, ResetLimits: true, Preset: "balanced"}); err != nil {
		t.Fatal(err)
	}
	for range 3000 /* slow shared runners */ {
		if st := eng.AutoSetupStatus(); st != nil && st.Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := eng.Config()
	if !got.SetupDone || got.Mode != config.ModeAuto || got.Preset != "balanced" || len(got.Fans) != 1 || len(got.Fans[0].RPMTable) == 0 {
		t.Fatalf("first setup: done=%v mode=%s preset=%q fans=%+v", got.SetupDone, got.Mode, got.Preset, got.Fans)
	}
	// Resting at 44 C: quiet may wait longer, performance reacts sooner.
	for name, knee := range map[string]float64{"quiet": 54, "balanced": 51, "performance": 47} {
		if got.Knees[name] != knee {
			t.Fatalf("knees %v", got.Knees)
		}
		if err := eng.ApplyPreset(name); err != nil {
			t.Fatal(err)
		}
		for _, c := range eng.Config().Curves {
			if c.ID == name+"-system" && c.Points[0].TempC != knee {
				t.Fatalf("%s: curve %+v", name, c.Points)
			}
		}
	}
	// A hot or cold reading never moves a curve far from the standard one.
	if low, high := kneeFor(presets["quiet"], 10), kneeFor(presets["quiet"], 90); low != 45 || high != 58 {
		t.Fatalf("limits %v %v", low, high)
	}
	if !eng.SetupDone() {
		t.Fatal("the setup completed and was not noted")
	}
}

func TestMeasuringOnlyKeepsHandSetLimits(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MinPWM: 33, MaxPWM: 90}, 40, "host")
	eng.cfg.Preset = "custom"
	eng.calSleep = func(context.Context, time.Duration) {}
	runWizard(t, eng, AutoSetupOptions{Calibrate: true, Recalibrate: true})
	if f := eng.Config().Fans[0]; f.MinPWM != 33 || f.MaxPWM != 90 || f.CurveID != "c" || eng.Config().Preset != "custom" {
		t.Fatalf("custom setup changed: %+v", f)
	}
	runWizard(t, eng, AutoSetupOptions{Calibrate: true, Recalibrate: true, ResetLimits: true, Preset: "quiet"})
	if f := eng.Config().Fans[0]; f.MinPWM != 0 || f.MaxPWM != 100 {
		t.Fatalf("limits kept: %+v", f)
	}
}

func TestBehaviourCurvesStayApartFromCustomOnes(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.cfg.Fans[0].Driver, eng.cfg.Preset = "coretemp", "custom"
	eng.cfg.Curves = append(eng.cfg.Curves, config.CurveConfig{ID: "auto-system", Name: "System (CPU + GPUs)", Points: []config.CurvePoint{{TempC: 40, PWM: 25}}})
	if err := eng.ApplyPreset("quiet"); err != nil {
		t.Fatal(err)
	}
	cfg := eng.Config()
	names := map[string]string{}
	for _, c := range cfg.Curves {
		names[c.ID] = c.Name
	}
	for id, name := range map[string]string{"quiet-system": "Quiet · CPU + GPUs", "balanced-system": "Balanced · CPU + GPUs", "performance-pump": "Performance · Pump"} {
		if names[id] != name {
			t.Fatalf("curves %v", names)
		}
	}
	if _, old := names["auto-system"]; old || cfg.Fans[0].CurveID != "quiet-system" {
		t.Fatalf("old curve kept or not followed: %v %s", names, cfg.Fans[0].CurveID)
	}
	// Back to the hand made setup, then to Custom from a setup without one.
	if err := eng.ApplyPreset("custom"); err != nil || eng.Config().Fans[0].CurveID != "c" {
		t.Fatalf("custom setup lost: %v", err)
	}
	if err := eng.ApplyPreset("balanced"); err != nil {
		t.Fatal(err)
	}
	eng.cfg.Custom = nil
	if err := eng.ApplyPreset("custom"); err != nil {
		t.Fatal(err)
	}
	cfg = eng.Config()
	if cfg.Fans[0].CurveID != "mine-system" {
		t.Fatalf("custom follows %s", cfg.Fans[0].CurveID)
	}
	for _, c := range cfg.Curves {
		if c.ID == "mine-system" && (c.Profile != "" || c.Points[1].PWM != 35) {
			t.Fatalf("not a copy of balanced: %+v", c)
		}
	}
}

func TestDeclaredConnectorsSetTheKind(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.cfg.Preset = "custom"
	eng.calSleep = func(context.Context, time.Duration) {}
	for _, step := range []struct {
		o    AutoSetupOptions
		kind string
		min  int
	}{
		{AutoSetupOptions{Declared: true, Pumps: []string{"nct6798-pwm1"}}, calib.KindPump, 35},
		{AutoSetupOptions{}, calib.KindPump, 35}, // not asked: stays
		{AutoSetupOptions{Declared: true, CPUFans: []string{"nct6798-pwm1"}}, calib.KindCPU, 35},
		{AutoSetupOptions{Declared: true}, calib.KindFan, 0},
	} {
		step.o.Calibrate, step.o.Recalibrate = true, true
		runWizard(t, eng, step.o)
		if f := eng.Config().Fans[0]; f.Kind != step.kind || f.MinPWM != step.min || len(f.RPMTable) == 0 {
			t.Fatalf("%+v: kind %q min %d table %d", step.o, f.Kind, f.MinPWM, len(f.RPMTable))
		}
	}
}

// Nobody has said which connector is the pump yet: none may stop.
func TestFirstSetupStopsNoFan(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	cfg := config.DefaultConfig()
	cfg.Mode, cfg.FirstSetup, cfg.Fans, cfg.Curves = config.ModeBIOS, true, nil, nil
	eng := New(cfg, filepath.Join(r.base, "config.json"), hwmon.NewManager(r.base))
	lowest := 255
	eng.calSleep = func(context.Context, time.Duration) {
		if v, err := strconv.Atoi(r.read("pwm1")); err == nil {
			lowest = min(lowest, v)
		}
	}
	if eng.SetupDone() {
		t.Fatal("a new installation is not set up")
	}
	if err := eng.StartAutoSetup(AutoSetupOptions{Calibrate: true, Recalibrate: true, ResetLimits: true, Preset: "balanced"}); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if st := eng.AutoSetupStatus(); st != nil && st.Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f := eng.Config().Fans[0]
	if lowest < 76 || f.Kind != calib.KindFan || f.MinPWM != 30 || f.StopPWM != 0 || !strings.Contains(f.Calibration, "without stopping") {
		t.Fatalf("lowest %d, %+v", lowest, f)
	}
}
