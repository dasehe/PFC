// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/config"
)

func finished(eng *Engine) LoadTest {
	for range 3000 {
		if st := eng.LoadTestStatus(); st.Done {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	return eng.LoadTestStatus()
}

func TestLoadTestFitsACurveToTheReadings(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	curve := eng.Config().Curves[0]
	now := time.Now()
	eng.Step(now)
	loaded := false
	eng.burn = func(context.Context) { loaded = true }
	// The fake machine: 40 C at rest, 70 under load at 60 %, 62 at full speed.
	eng.calSleep = func(context.Context, time.Duration) {
		temp := "40000"
		if loaded {
			temp = "70000"
			if eng.LoadTestStatus().Phase == "load, full speed" {
				temp = "62000"
			}
		}
		r.write("temp1_input", temp)
		now = now.Add(loadStep)
		eng.Step(now)
	}
	if err := eng.StartLoadTest(curve, []string{"nobody"}); err == nil {
		t.Fatal("started without fans")
	}
	if err := eng.StartLoadTest(curve, []string{"f"}); err != nil {
		t.Fatal(err)
	}
	st := finished(eng)
	if st.Error != "" || st.RestC != 40 || st.MediumC != 70 || st.FullC != 62 {
		t.Fatalf("%+v", st)
	}
	want := []config.CurvePoint{pt(42, 25), pt(52, 35), pt(70, 60), pt(78, 100)}
	for i, p := range want {
		if st.Points[i] != p {
			t.Fatalf("points %v, want %v", st.Points, want)
		}
	}
}

func TestLoadTestStopsAndStaysBelowCritical(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.Step(time.Now())
	eng.burn = func(context.Context) {}
	eng.calSleep = func(ctx context.Context, _ time.Duration) { <-ctx.Done() }
	if err := eng.StartLoadTest(eng.Config().Curves[0], []string{"f"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartCalibrate("f"); err == nil {
		t.Fatal("calibrating during a load test")
	}
	eng.StopLoadTest()
	if st := finished(eng); st.Active || st.Error == "" || st.Points != nil {
		t.Fatalf("%+v", st)
	}
	points := fitCurve(70, 84, 80, 85)
	for i := 1; i < len(points); i++ {
		if points[i].TempC <= points[i-1].TempC || points[i].TempC > 82 {
			t.Fatalf("%v", points)
		}
	}
}

func TestNoFanIsDrivenByHandDuringALoadTest(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.Step(time.Now())
	eng.burn = func(context.Context) {}
	eng.calSleep = func(ctx context.Context, _ time.Duration) { <-ctx.Done() }
	if err := eng.StartLoadTest(eng.Config().Curves[0], []string{"f"}); err != nil {
		t.Fatal(err)
	}
	if st := eng.LoadTestStatus(); st.TempC != 50 {
		t.Fatalf("first reading %v", st.TempC)
	}
	eng.StartIdentify("nct6798", "hwmon0", 1, 100, time.Second, time.Now())
	if eng.Status().Identify != nil {
		t.Fatal("identify accepted during a load test")
	}
	eng.StopLoadTest()
	finished(eng)
}
