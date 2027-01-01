// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

func TestAutoTuneSlowsFansUntilItCostsADegree(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 60, "host")
	table := []calib.Point{{PWM: 0, RPM: 0}, {PWM: 100, RPM: 1500}}
	eng.cfg.Fans = []config.FanConfig{
		{ID: "rad", Name: "Radiator", Kind: calib.KindCPU, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 1, MaxPWM: 100, Enabled: true, CurveID: "c", RPMTable: table},
		{ID: "pump", Kind: calib.KindPump, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 2, MinPWM: 35, MaxPWM: 100, Enabled: true, CurveID: "c"},
	}
	// A machine where the radiator stops mattering above 50 %.
	eng.burn = func(context.Context) {}
	eng.calSleep = func(context.Context, time.Duration) {
		duty := 80
		eng.mu.RLock()
		if eng.autotune != nil {
			duty = eng.autotune.powers["rad"]
		}
		eng.mu.RUnlock()
		temp := 65.0
		if duty < 50 {
			temp += float64(50-duty) * 0.4
		}
		r.write("temp1_input", strconv.Itoa(int(temp*1000)))
		eng.Step(time.Now())
	}
	eng.Step(time.Now())
	if err := eng.StartAutoTune("balanced", true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for eng.AutoTuneStatus().Active && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	x := eng.AutoTuneStatus()
	if !x.Done || x.Error != "" || x.Draft == nil || len(x.Groups) != 2 {
		t.Fatalf("%+v", x)
	}
	for _, g := range x.Groups {
		if g.Name == "CPU / Radiator" && (g.Pct != 50 || g.RPM != 750) {
			t.Fatalf("radiator: %+v", g)
		}
	}
	p, err := eng.SaveProfile(*x.Draft)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Groups) != 2 || len(eng.Config().Profiles) != 1 || eng.Config().Fans[0].CurveID != "c" {
		t.Fatalf("saving must not apply it: %+v", eng.Config().Fans[0])
	}
}

// A machine still drifting upwards, whose fans change nothing: every speed can
// be lowered all the way.
func TestAutoTuneIsNotFooledByDrift(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 60, "host")
	eng.cfg.Fans = []config.FanConfig{{ID: "a", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 1, MaxPWM: 100, Enabled: true, CurveID: "c"}}
	temp := 60.0
	eng.burn = func(context.Context) {}
	eng.calSleep = func(context.Context, time.Duration) {
		temp += 0.05 // 1.25 degrees over a step: more than the threshold
		r.write("temp1_input", strconv.Itoa(int(temp*1000)))
		eng.Step(time.Now())
	}
	eng.Step(time.Now())
	if err := eng.StartAutoTune("balanced", true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for eng.AutoTuneStatus().Active && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	x := eng.AutoTuneStatus()
	if x.Error != "" || len(x.Groups) != 1 || x.Groups[0].Pct != 30 {
		t.Fatalf("%+v", x)
	}
}
