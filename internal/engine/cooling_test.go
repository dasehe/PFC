// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

func TestAGameProfileSetsEachFanItsWay(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.cfg.Fans = []config.FanConfig{
		{ID: "rad", Name: "Radiator", Kind: calib.KindCPU, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 1, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "pump", Name: "Pump", Kind: calib.KindPump, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 2, MinPWM: 60, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "rear", Name: "Rear", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 3, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "front", Name: "Front", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 4, MaxPWM: 100, Enabled: true, CurveID: "c"},
	}
	eng.cfg.Preset, eng.cfg.Helps = "custom", map[string][]string{"front": {}}
	eng.Step(time.Now())
	game := sessions.Session{Name: "Crimson Desert"}
	for i := range 600 {
		game.Samples = append(game.Samples, sessions.Sample{T: int64(i * 2), Temps: map[string]float64{"CPU": 68 + float64(i%8), "Hottest": 68 + float64(i%8)}})
	}
	plan, err := eng.PlanProfile("Crimson Desert", "balanced", []sessions.Session{game})
	if err != nil {
		t.Fatal(err)
	}
	if a := plan.Fans["pump"]; a.Mode != "manual" || a.ManualPWM != 60 {
		t.Fatalf("pump below its minimum: %+v", a)
	}
	if plan.Fans["rad"].CurveID != "cp-crimson-desert-radiator" || plan.Fans["rear"].CurveID != "cp-crimson-desert-chassis" || plan.Fans["front"].CurveID != "cp-crimson-desert-quiet-chassis" || len(plan.Curves) != 3 || len(plan.Plan) != 4 {
		t.Fatalf("%+v", plan.Fans)
	}
	for _, c := range plan.Curves {
		for i := 1; i < len(c.Points); i++ {
			if c.Points[i].TempC <= c.Points[i-1].TempC || c.Points[i].PWM < c.Points[i-1].PWM || c.Points[i].TempC > 83 {
				t.Fatalf("%s %v", c.Name, c.Points)
			}
		}
	}
	p, err := eng.SaveProfile(plan.Name, plan.Fans, plan.Curves)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := eng.SaveProfile("crimson desert", plan.Fans, plan.Curves); again.ID != p.ID || len(eng.Config().Profiles) != 1 {
		t.Fatal("same game saved twice")
	}
	if err := eng.ApplyProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	c := eng.Config()
	if c.Preset != "custom" || c.ActiveProfile != p.ID || c.Fans[1].Mode != "manual" || c.Fans[0].CurveID != "cp-crimson-desert-radiator" {
		t.Fatalf("%+v", c.Fans)
	}
	// An edit while it is in use stays in it.
	next := eng.Config()
	next.Fans = append([]config.FanConfig(nil), next.Fans...)
	next.Fans[1].ManualPWM = 70
	if err := eng.UpdateConfig(&next); err != nil {
		t.Fatal(err)
	}
	if got := eng.Config().Profiles[0].Fans["pump"].ManualPWM; got != 70 {
		t.Fatalf("edit not kept in the profile: %d", got)
	}
	// Back to the setup made by hand, and to a behaviour and Custom again.
	if err := eng.LeaveProfile(); err != nil || eng.Config().Fans[0].CurveID != "c" || eng.Config().ActiveProfile != "" {
		t.Fatalf("hand made setup lost: %v %s", err, eng.Config().Fans[0].CurveID)
	}
	if err := eng.DeleteProfile(p.ID); err != nil || len(eng.Config().Profiles) != 0 {
		t.Fatal("not deleted")
	}
	for _, cu := range eng.Config().Curves {
		if cu.ID == "cp-crimson-desert-radiator" {
			t.Fatal("its curves stayed")
		}
	}
}
