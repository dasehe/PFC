// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"testing"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

// Two front intakes against a rear fan and a three fan radiator on top.
func TestIntakesAreRaisedToKeepAirComingIn(t *testing.T) {
	table := []calib.Point{{PWM: 0, RPM: 0}, {PWM: 100, RPM: 1500}}
	fans := []config.FanConfig{
		{ID: "front1", Airflow: "intake", Enabled: true, RPMTable: table},
		{ID: "front2", Airflow: "intake", Enabled: true, RPMTable: table},
		{ID: "rear", Airflow: "exhaust", Enabled: true},
		{ID: "rad", Airflow: "exhaust", FanCount: 3, Radiator: true, Enabled: true},
		{ID: "pump", Enabled: true},
	}
	rpm := map[string]int{"front1": 300, "front2": 300, "rear": 300, "rad": 1000, "pump": 2000}
	a := airflowOf(fans, rpm)
	if a.In != 600 || a.Out != 300+1800 || a.Balance != "negative" {
		t.Fatalf("%+v", a)
	}
	// 2100 out needs 2310 in: 77 % on both intakes.
	if d, short := intakeFloor(fans, rpm, 1.1, 100); short || d < 76 || d > 78 {
		t.Fatalf("%d %v", d, short)
	}
	if d, short := intakeFloor(fans, rpm, 1.1, 0); !short || d != defaultIntake {
		t.Fatalf("limit: %d %v", d, short)
	}
	rpm["rad"], rpm["front1"], rpm["front2"] = 200, 500, 500
	if a := airflowOf(fans, rpm); a.Balance != "positive" {
		t.Fatalf("%+v", a)
	}
	if airflowOf([]config.FanConfig{{ID: "x", Enabled: true}}, rpm) != nil {
		t.Fatal("balance of a case nobody described")
	}
}

func TestEachGoalIsSimulatedBeforeChoosing(t *testing.T) {
	table := []calib.Point{{PWM: 0, RPM: 0}, {PWM: 100, RPM: 1500}}
	cfg := config.DefaultConfig()
	cfg.IntakeLimit = 100
	cfg.Fans = []config.FanConfig{
		{ID: "front", Airflow: "intake", FanCount: 2, Enabled: true, RPMTable: table},
		{ID: "rear", Airflow: "exhaust", Enabled: true, RPMTable: table},
		{ID: "rad", Airflow: "exhaust", FanCount: 3, Radiator: true, Kind: calib.KindCPU, Enabled: true, RPMTable: table},
	}
	e := &Engine{cfg: cfg}
	e.lastStatus.Fans = []FanStatus{{ID: "front", RPM: 300, TargetPWM: 20}, {ID: "rear", RPM: 300, TargetPWM: 20}, {ID: "rad", RPM: 1000, TargetPWM: 66}}
	got := map[string]AirflowOption{}
	for _, o := range e.AirflowOptions() {
		got[o.Goal] = o
	}
	if got[""].Balance != "negative" || got["dust"].Balance != "positive" || got["balanced"].Balance == "negative" {
		t.Fatalf("%+v", got)
	}
	if got["dust"].IntakePct <= got["balanced"].IntakePct || got["cooling"].Out <= got["balanced"].Out {
		t.Fatalf("%+v", got)
	}
}
