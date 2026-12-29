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
	of := map[string]GroupDraft{}
	for _, g := range plan.Groups {
		for _, id := range g.Fans {
			of[id] = g
		}
	}
	if g := of["pump"]; g.Mode != "manual" || g.ManualPWM != 60 || len(g.Fans) != 1 {
		t.Fatalf("pump below its minimum or not alone: %+v", g)
	}
	if len(plan.Groups) != 4 || len(plan.Plan) != 4 || of["rad"].Name != "CPU / Radiator" || of["front"].Name != "Chassis (quiet)" {
		t.Fatalf("%+v", plan.Groups)
	}
	for _, g := range plan.Groups {
		if g.Curve == nil {
			continue
		}
		c := g.Curve
		for i := 1; i < len(c.Points); i++ {
			if c.Points[i].TempC <= c.Points[i-1].TempC || c.Points[i].PWM < c.Points[i-1].PWM || c.Points[i].TempC > 83 {
				t.Fatalf("%s %v", c.Name, c.Points)
			}
		}
	}
	p, err := eng.SaveProfile(plan.ProfileDraft)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := eng.SaveProfile(plan.ProfileDraft); again.ID != p.ID || len(eng.Config().Profiles) != 1 {
		t.Fatal("same game saved twice")
	}
	if err := eng.ApplyProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	c := eng.Config()
	if c.Preset != "custom" || c.ActiveProfile != p.ID || c.Fans[1].Mode != "manual" || c.Fans[0].CurveID != p.Groups[0].CurveID {
		t.Fatalf("%+v", c.Fans)
	}
	// A change through the API stays in the profile.
	next := eng.Config()
	next.Fans = append([]config.FanConfig(nil), next.Fans...)
	next.Fans[1].ManualPWM = 70
	if err := eng.UpdateConfig(&next); err != nil {
		t.Fatal(err)
	}
	if got := eng.Config().Profiles[0].Groups[1].ManualPWM; got != 70 {
		t.Fatalf("edit not kept in the profile: %+v", eng.Config().Profiles[0].Groups)
	}
	if err := eng.DeleteProfile(p.ID); err != nil || len(eng.Config().Profiles) != 0 {
		t.Fatal("not deleted")
	}
}

func TestProfilesNeedEveryFanOnceAndPumpsApart(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.cfg.Fans = []config.FanConfig{
		{ID: "rad", Kind: calib.KindCPU, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 1, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "pump", Kind: calib.KindPump, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 2, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "a", Position: "front", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 3, MaxPWM: 100, Enabled: true, CurveID: "c"},
		{ID: "b", Position: "front", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 4, MaxPWM: 100, Enabled: true, CurveID: "c"},
	}
	eng.Step(time.Now())
	d, err := eng.DraftProfile("suggested")
	if err != nil || len(d.Groups) != 3 || d.Groups[2].Name != "Front" || len(d.Groups[2].Fans) != 2 {
		t.Fatalf("%v %+v", err, d.Groups)
	}
	d.Name = "Mine"
	save := func(mut func(*ProfileDraft)) error {
		x := ProfileDraft{Name: d.Name, Groups: append([]GroupDraft(nil), d.Groups...)}
		for i := range x.Groups {
			x.Groups[i].Fans = append([]string(nil), x.Groups[i].Fans...)
		}
		mut(&x)
		_, err := eng.SaveProfile(x)
		return err
	}
	if save(func(x *ProfileDraft) { x.Groups[2].Fans = []string{"a"} }) == nil {
		t.Fatal("a fan left out was accepted")
	}
	if save(func(x *ProfileDraft) { x.Groups[2].Fans = append(x.Groups[2].Fans, "rad") }) == nil {
		t.Fatal("a fan in two groups was accepted")
	}
	if save(func(x *ProfileDraft) {
		x.Groups[2].Fans = append(x.Groups[2].Fans, "pump")
		x.Groups = []GroupDraft{x.Groups[0], x.Groups[2]}
	}) == nil {
		t.Fatal("a pump with fans was accepted")
	}
	if err := save(func(*ProfileDraft) {}); err != nil {
		t.Fatal(err)
	}
	// Custom is that profile after a behaviour.
	if err := eng.ApplyProfile(eng.Config().Profiles[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := eng.ApplyPreset("quiet"); err != nil {
		t.Fatal(err)
	}
	if err := eng.ApplyPreset("custom"); err != nil {
		t.Fatal(err)
	}
	c := eng.Config()
	if c.Fans[2].CurveID != c.Profiles[0].Groups[2].CurveID || c.Fans[3].CurveID != c.Fans[2].CurveID {
		t.Fatalf("%+v", c.Fans)
	}
}
